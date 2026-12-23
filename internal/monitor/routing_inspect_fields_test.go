package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/upstream"
)

// TestRoutingInspectReportsCandidateWeightPriorityAndFallbackOrder pins the
// additive inspect fields: each candidate reports the channel's weight and
// priority (including priority 0, a legitimate default tier), and the plan's
// fallbacks_considered is the same ordered list as candidates (the router
// copies one slice into both) so the UI has a single source for the fallback
// order.
func TestRoutingInspectReportsCandidateWeightPriorityAndFallbackOrder(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	want := map[string]struct {
		priority int
		weight   float64
	}{
		"primary": {priority: 200, weight: 2.5},
		"backup":  {priority: 100, weight: 1.25},
		"zero":    {priority: 0, weight: 0.75},
	}
	for _, channel := range []store.ChannelConfigRecord{
		{
			ID:             "primary",
			Name:           "Primary",
			BaseURL:        "https://primary.example/v1",
			ProviderPreset: "openai",
			APIType:        upstream.APITypeChatCompletions,
			Priority:       200,
			Weight:         2.5,
			Enabled:        true,
		},
		{
			ID:             "backup",
			Name:           "Backup",
			BaseURL:        "https://backup.example/v1",
			ProviderPreset: "openai",
			APIType:        upstream.APITypeChatCompletions,
			Priority:       100,
			Weight:         1.25,
			Enabled:        true,
		},
		{
			ID:             "zero",
			Name:           "Zero priority",
			BaseURL:        "https://zero.example/v1",
			ProviderPreset: "openai",
			APIType:        upstream.APITypeChatCompletions,
			Priority:       0,
			Weight:         0.75,
			Enabled:        true,
		},
	} {
		if _, err := st.UpsertChannelConfig(channel); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", channel.ID, err)
		}
		if _, err := st.UpsertChannelModel(channel.ID, store.ChannelModelRecord{Model: "gpt-5", Source: "manual", Enabled: true}); err != nil {
			t.Fatalf("UpsertChannelModel(%s) error = %v", channel.ID, err)
		}
	}

	handler := routingInspectAPIHandler(st, newInspectRouter(t, st))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/routing/inspect", strings.NewReader(`{"endpoint":"chat_completions","model":"gpt-5"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("inspect status = %d body = %s", rr.Code, rr.Body.String())
	}
	var resp routingInspectResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode inspect response: %v", err)
	}
	if resp.Result == nil {
		t.Fatalf("inspect returned no result: error = %q", resp.Error)
	}
	if len(resp.Result.Candidates) != len(want) {
		t.Fatalf("candidates = %+v, want one per channel", resp.Result.Candidates)
	}
	for _, candidate := range resp.Result.Candidates {
		expected, ok := want[candidate.CandidateID]
		if !ok {
			t.Fatalf("unexpected candidate %q in %+v", candidate.CandidateID, resp.Result.Candidates)
		}
		if candidate.Priority != expected.priority || candidate.Weight != expected.weight {
			t.Fatalf("candidate %q priority/weight = %d/%v, want %d/%v", candidate.CandidateID, candidate.Priority, candidate.Weight, expected.priority, expected.weight)
		}
	}

	// The raw JSON must carry the new fields so an external consumer receives
	// them, including a legitimate priority of 0, and fallbacks_considered
	// must not be a second/divergent list.
	raw := rr.Body.String()
	for _, field := range []string{`"weight":2.5`, `"priority":200`, `"weight":1.25`, `"priority":100`, `"weight":0.75`, `"priority":0`} {
		if !strings.Contains(raw, field) {
			t.Fatalf("inspect response missing %s: %s", field, raw)
		}
	}
	fallbacks := resp.Result.Plan.FallbacksConsidered
	if len(fallbacks) != len(resp.Result.Candidates) {
		t.Fatalf("fallbacks_considered has %d entries, candidates has %d; want the same list", len(fallbacks), len(resp.Result.Candidates))
	}
	for index := range fallbacks {
		if fallbacks[index] != resp.Result.Candidates[index] {
			t.Fatalf("fallbacks_considered[%d] = %+v, candidates[%d] = %+v; want the same ordered list", index, fallbacks[index], index, resp.Result.Candidates[index])
		}
	}
}

// TestRoutingInspectResponseDecodesLegacyCandidates pins backward
// compatibility: an inspect response produced before weight/priority were
// added must still unmarshal into the current response types, leaving the new
// fields at their zero values.
func TestRoutingInspectResponseDecodesLegacyCandidates(t *testing.T) {
	legacy := `{
		"request": {"endpoint": "responses", "model": "gpt-5"},
		"result": {
			"plan": {
				"client_entrypoint": "responses",
				"requested_model": "gpt-5",
				"execution_mode": "proxy_pass",
				"upstream_endpoint": "responses",
				"selected_candidate_id": "primary",
				"selected_route_target_id": "primary",
				"selected_channel_id": "primary",
				"reason": "selected",
				"fallbacks_considered": [
					{"candidate_id": "primary", "route_target_id": "primary", "selectable": true, "reason": "selected", "rank": 1, "health_state": "healthy"}
				]
			},
			"candidates": [
				{"candidate_id": "primary", "route_target_id": "primary", "selectable": true, "reason": "selected", "rank": 1, "health_state": "healthy"}
			]
		}
	}`
	var resp routingInspectResponse
	if err := json.Unmarshal([]byte(legacy), &resp); err != nil {
		t.Fatalf("decode legacy inspect response: %v", err)
	}
	if resp.Result == nil || len(resp.Result.Candidates) != 1 {
		t.Fatalf("legacy response decoded as %+v, want one candidate", resp)
	}
	candidate := resp.Result.Candidates[0]
	if candidate.CandidateID != "primary" || !candidate.Selectable || candidate.Reason != "selected" {
		t.Fatalf("legacy candidate = %+v", candidate)
	}
	if candidate.Weight != 0 || candidate.Priority != 0 {
		t.Fatalf("legacy candidate weight/priority = %v/%v, want zero defaults", candidate.Weight, candidate.Priority)
	}
}
