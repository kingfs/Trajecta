package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func findingGroupsFixture(t *testing.T, key string) (store.LogEntry, *store.Store) {
	t.Helper()
	outputDir := t.TempDir()
	reqBody := `{"model":"gpt-5.1","messages":[{"role":"user","content":"first ` + key + `"},{"role":"user","content":"second ` + key + `"}]}`
	resBody := `{"id":"resp_1","object":"chat.completion","model":"gpt-5.1","choices":[{"message":{"role":"assistant","content":"ok"}}]}`
	content := buildRecordFixtureWithStatusHeadersAndMutator(t, "/v1/chat/completions", false, "200 OK", nil, reqBody, resBody,
		func(header *recordfile.RecordHeader) {
			header.Meta.Provider = llm.ProviderOpenAICompatible
			header.Meta.Operation = llm.OperationChatCompletions
			header.Meta.Endpoint = "/v1/chat/completions"
			header.Meta.Model = "gpt-5.1"
		})
	writeTraceFixture(t, outputDir, "finding-groups.http", content)
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { st.Close() })
	syncStore(t, st)
	page, err := st.ListRoutingPage(1, 10, store.ListFilter{})
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("ListRoutingPage() = %v, %v", page.Items, err)
	}
	return page.Items[0], st
}

func decodeFindingList(t *testing.T, rr *httptest.ResponseRecorder) findingListResponse {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	var payload findingListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode findings: %v", err)
	}
	return payload
}

func TestFindingRuleNormalizesAnalyzerAndXIRNames(t *testing.T) {
	cases := map[string]string{
		"Credential: env.url_credential":     "env.url_credential",
		"Sensitive data: env.url_credential": "env.url_credential",
		"Personal data: chinese_id":          "pii.chinese_id",
		"Personal data: mobile":              "pii.cn_mobile",
		"Sensitive data: pii.chinese_id":     "pii.chinese_id",
	}
	for title, want := range cases {
		if got := findingRule(title); got != want {
			t.Errorf("findingRule(%q) = %q, want %q", title, got, want)
		}
	}
}

// The same value in two request nodes is two analyzer findings but one issue.
func TestTraceFindingsGroupsAnalyzerOccurrences(t *testing.T) {
	key := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	entry, st := findingGroupsFixture(t, key)
	findings := []observe.Finding{
		{
			ID: "finding-a", TraceID: entry.ID, Category: "credential_leak", Severity: observe.SeverityHigh,
			Confidence: 0.9, Title: "Credential: openai.legacy_key", Description: "same rule",
			EvidencePath:    "trace#" + entry.ID + "#node#node-a#path#$.messages[0].content",
			EvidenceExcerpt: "…[redacted]…", NodeID: "node-a", MatchHash: "shared-hash",
			Detector: "credential", DetectorVersion: "0.2.0",
		},
		{
			ID: "finding-b", TraceID: entry.ID, Category: "credential_leak", Severity: observe.SeverityHigh,
			Confidence: 0.9, Title: "Credential: openai.legacy_key", Description: "same rule",
			EvidencePath:    "trace#" + entry.ID + "#node#node-b#path#$.messages[1].content",
			EvidenceExcerpt: "…[redacted]…", NodeID: "node-b", MatchHash: "shared-hash",
			Detector: "credential", DetectorVersion: "0.2.0",
		},
	}
	if err := st.SaveFindings(entry.ID, findings); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/findings?category=credential_leak", nil)
	handleTraceFindings(rr, req, st, entry, nil, nil)
	payload := decodeFindingList(t, rr)
	if len(payload.Items) != 1 {
		t.Fatalf("items = %d, want 1 grouped issue: %+v", len(payload.Items), payload.Items)
	}
	group := payload.Items[0]
	if group.OccurrenceCount != 2 || len(group.Locations) != 2 {
		t.Fatalf("occurrence_count = %d locations = %d, want 2 and 2: %+v", group.OccurrenceCount, len(group.Locations), group)
	}
	if group.Source != "analyzer" {
		t.Errorf("representative source = %q, want analyzer", group.Source)
	}
}

// XIR detections are advisory and not persisted, but they still group by the
// match hash and their synthetic id must remain locatable.
func TestTraceFindingsGroupsXIRDetectionsAndLocates(t *testing.T) {
	key := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	entry, st := findingGroupsFixture(t, key)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/findings?category=secret_leak", nil)
	handleTraceFindings(rr, req, st, entry, nil, nil)
	payload := decodeFindingList(t, rr)
	if len(payload.Items) != 1 {
		t.Fatalf("items = %d, want 1 grouped XIR issue: %+v", len(payload.Items), payload.Items)
	}
	group := payload.Items[0]
	if group.OccurrenceCount != 2 || len(group.Locations) != 2 {
		t.Fatalf("occurrence_count = %d locations = %d, want 2 and 2: %+v", group.OccurrenceCount, len(group.Locations), group)
	}
	if group.Source != "xir" {
		t.Fatalf("representative source = %q, want xir", group.Source)
	}
	locateID := group.Locations[0].FindingID
	if !strings.HasPrefix(locateID, "xir:") {
		t.Fatalf("location id = %q, want an xir synthetic id", locateID)
	}
	locateRR := httptest.NewRecorder()
	locateReq := httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/findings/"+locateID+"/locate", nil)
	traceAPIHandlerWithSuppression(st, nil, nil).ServeHTTP(locateRR, locateReq)
	if locateRR.Code != http.StatusOK {
		t.Fatalf("locate status = %d body=%s", locateRR.Code, locateRR.Body.String())
	}
	var located findingLocateResponse
	if err := json.Unmarshal(locateRR.Body.Bytes(), &located); err != nil {
		t.Fatalf("decode locate: %v", err)
	}
	if located.Anchor == "" {
		t.Fatalf("locate = %+v, want a conversation anchor", located)
	}
}
