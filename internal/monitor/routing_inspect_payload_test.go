package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/routeplan"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/upstream"
)

// routingInspectJSON is the wire view of the inspector response: the fields the
// Explain funnel reads, decoded as raw JSON so a field that exists only in the Go
// struct fails the test.
type routingInspectJSON struct {
	Request      map[string]json.RawMessage `json:"request"`
	Result       *routingInspectResultJSON  `json:"result"`
	Error        string                     `json:"error"`
	StickyDryRun *bool                      `json:"sticky_dry_run"`
}

type routingInspectResultJSON struct {
	Plan       routeplan.RoutePlan          `json:"plan"`
	Candidates []map[string]json.RawMessage `json:"candidates"`
}

// The channel page's Explain funnel renders one row per candidate: who was
// dropped and by which rule, who was selectable, its score, and which one won.
// Every one of those facts has to be in the candidate JSON; a dry run also has to
// say that it never looked at the sticky binding, because a real trace of the
// same request can record a sticky HIT this endpoint cannot show.
func TestRoutingInspectPayloadCarriesEveryContractField(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	supported := 1
	for _, channel := range []struct{ id, model string }{
		{"primary", "shared"},
		{"secondary", "shared"},
		// Declares another model: kept in the candidate list as the unfiltered
		// explanation of why it cannot serve this request.
		{"other", "different"},
	} {
		if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
			ID: channel.id, Name: channel.id, BaseURL: "https://" + channel.id + ".invalid/v1",
			ProviderPreset: "openai", APIType: upstream.APITypeChatCompletions,
			ProtocolFamily: upstream.ProtocolFamilyOpenAICompatible, HeadersJSON: "{}", Enabled: true,
		}); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", channel.id, err)
		}
		if _, err := st.UpsertChannelModel(channel.id, store.ChannelModelRecord{
			Model: channel.model, Source: "manual", Enabled: true, SupportsChatCompletions: &supported,
		}); err != nil {
			t.Fatalf("UpsertChannelModel(%s) error = %v", channel.id, err)
		}
	}

	payload := inspectRoutingPayload(t, st, `{"endpoint":"chat_completions","model":"shared","stream":true,"tools":true}`)
	if payload.StickyDryRun == nil || !*payload.StickyDryRun {
		t.Fatalf("sticky_dry_run = %v, want an explicit true: the dry run never reads or writes the binding", payload.StickyDryRun)
	}
	if payload.Result == nil {
		t.Fatalf("inspect returned no result: %s", payload.Error)
	}
	if len(payload.Result.Candidates) != 3 {
		t.Fatalf("candidates = %d, want one row per channel: %+v", len(payload.Result.Candidates), payload.Result.Candidates)
	}

	required := []string{
		"candidate_id", "selectable", "selected", "reason",
		"health_state", "model_health_state", "circuit_open", "available_at",
		"filter_reason", "routing_score",
	}
	selectedRows := 0
	selectedChannel := ""
	for _, candidate := range payload.Result.Candidates {
		for _, key := range required {
			if _, ok := candidate[key]; !ok {
				t.Fatalf("candidate is missing %q: %s", key, mustJSON(t, candidate))
			}
		}
		var (
			id           string
			selectable   bool
			selected     bool
			filterReason string
			routingScore float64
		)
		_ = json.Unmarshal(candidate["candidate_id"], &id)
		_ = json.Unmarshal(candidate["selectable"], &selectable)
		_ = json.Unmarshal(candidate["selected"], &selected)
		_ = json.Unmarshal(candidate["filter_reason"], &filterReason)
		_ = json.Unmarshal(candidate["routing_score"], &routingScore)
		if selected {
			selectedRows++
			selectedChannel = id
		}
		if id == "other" {
			if selectable || filterReason != "unsupported_model" {
				t.Fatalf("other candidate = %s, want selectable=false with filter_reason unsupported_model", mustJSON(t, candidate))
			}
			if routingScore != 0 {
				t.Fatalf("a filtered candidate must not report a routing score: %s", mustJSON(t, candidate))
			}
			continue
		}
		if !selectable || filterReason != "" {
			t.Fatalf("candidate %q = %s, want selectable with no filter reason", id, mustJSON(t, candidate))
		}
		// The score is the expected cost the selection order compares; the funnel
		// ranks by it, so a selectable candidate without one is unusable.
		if routingScore <= 0 {
			t.Fatalf("candidate %q routing_score = %v, want the expected cost", id, routingScore)
		}
	}
	if selectedRows != 1 {
		t.Fatalf("selected candidates = %d, want exactly one", selectedRows)
	}
	if selectedChannel != payload.Result.Plan.SelectedCandidateID {
		t.Fatalf("selected candidate = %q, plan says %q", selectedChannel, payload.Result.Plan.SelectedCandidateID)
	}
}

// An unknown model keeps the documented rejection, and the rejected candidate
// still explains itself with the raw filter rule rather than an empty row.
func TestRoutingInspectUnknownModelStaysADocumentedRejection(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	supported := 1
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "chan", Name: "chan", BaseURL: "https://chan.invalid/v1", ProviderPreset: "openai",
		APIType: upstream.APITypeChatCompletions, ProtocolFamily: upstream.ProtocolFamilyOpenAICompatible,
		HeadersJSON: "{}", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if _, err := st.UpsertChannelModel("chan", store.ChannelModelRecord{
		Model: "declared", Source: "manual", Enabled: true, SupportsChatCompletions: &supported,
	}); err != nil {
		t.Fatalf("UpsertChannelModel() error = %v", err)
	}

	payload := inspectRoutingPayload(t, st, `{"endpoint":"chat_completions","model":"undeclared"}`)
	if payload.Result == nil {
		t.Fatalf("inspect returned no result: %s", payload.Error)
	}
	if payload.Error == "" {
		t.Fatal("an unknown model must be rejected with an error message")
	}
	if payload.Result.Plan.Reason != routeplan.ReasonModelNotMatched {
		t.Fatalf("plan reason = %q, want %q", payload.Result.Plan.Reason, routeplan.ReasonModelNotMatched)
	}
	if payload.Result.Plan.SelectedCandidateID != "" {
		t.Fatalf("unknown model selected %q", payload.Result.Plan.SelectedCandidateID)
	}
	if len(payload.Result.Candidates) != 1 {
		t.Fatalf("candidates = %+v, want the declaring channel", payload.Result.Candidates)
	}
	var filterReason string
	var selected bool
	_ = json.Unmarshal(payload.Result.Candidates[0]["filter_reason"], &filterReason)
	_ = json.Unmarshal(payload.Result.Candidates[0]["selected"], &selected)
	if filterReason != "unsupported_model" || selected {
		t.Fatalf("candidate = %s, want filter_reason unsupported_model and selected=false", mustJSON(t, payload.Result.Candidates[0]))
	}
}

func inspectRoutingPayload(t *testing.T, st *store.Store, body string) routingInspectJSON {
	t.Helper()
	handler := routingInspectAPIHandler(st, newInspectRouter(t, st))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/routing/inspect", strings.NewReader(body)))
	if rr.Code != http.StatusOK {
		t.Fatalf("inspect status = %d body=%s", rr.Code, rr.Body.String())
	}
	var payload routingInspectJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode inspect response: %v", err)
	}
	return payload
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	return string(encoded)
}
