package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func findingGroupsFixture(t *testing.T, key string) (store.LogEntry, *store.Store) {
	t.Helper()
	return findingGroupsBodyFixture(t, `{"model":"gpt-5.1","messages":[{"role":"user","content":"first `+key+`"},{"role":"user","content":"second `+key+`"}]}`)
}

// findingGroupsBodyFixture indexes one chat request with an arbitrary history,
// so a test can control how many places a value appears in.
func findingGroupsBodyFixture(t *testing.T, reqBody string) (store.LogEntry, *store.Store) {
	t.Helper()
	outputDir := t.TempDir()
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

// findingGroupsParsedFixture runs the real parse worker over the fixture, so
// the analyzer plane is populated exactly as it is in production.
func findingGroupsParsedFixture(t *testing.T, key string) (store.LogEntry, *store.Store) {
	t.Helper()
	entry, st := findingGroupsFixture(t, key)
	runtime, err := detector.NewRuntime(context.Background(), nil)
	if err != nil {
		t.Fatalf("detector.NewRuntime() error = %v", err)
	}
	if err := observeworker.NewParser(st, observeworker.Options{Detectors: runtime, AutoScan: true}).HandleTrace(context.Background(), entry.ID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}
	return entry, st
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
			EvidenceExcerpt: "…[redacted]…", NodeID: "node-a", Matched: []byte(key),
			Detector: "credential", DetectorVersion: "0.2.0",
		},
		{
			ID: "finding-b", TraceID: entry.ID, Category: "credential_leak", Severity: observe.SeverityHigh,
			Confidence: 0.9, Title: "Credential: openai.legacy_key", Description: "same rule",
			EvidencePath:    "trace#" + entry.ID + "#node#node-b#path#$.messages[1].content",
			EvidenceExcerpt: "…[redacted]…", NodeID: "node-b", Matched: []byte(key),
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
	// The anchor must name a node the conversation renders. The audit
	// projection calls a content part `$.messages[0].parts[0]` while the stored
	// observation calls it `$.messages[0].content`, so returning the detection
	// path itself would leave the reader on a button that jumps nowhere.
	observation, err := observeworker.ReparseTrace(context.Background(), st, nil, entry.ID)
	if err != nil {
		t.Fatalf("ReparseTrace() error = %v", err)
	}
	known := make(map[string]bool, 8)
	for _, node := range observe.TraceNodes(observation) {
		known[node.ID] = true
	}
	if !known[located.Anchor] {
		t.Fatalf("anchor %q does not name an observation node; nodes = %v", located.Anchor, known)
	}
}

// One value in one message is one occurrence, not four: the projection copies a
// message's text onto the message node, and the advisory XIR plane reports the
// same bytes a third time. The card must count the places a reader can go, so
// the two messages must produce two locations and no more.
func TestTraceFindingsCountsOneValuePerPlace(t *testing.T) {
	key := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	entry, st := findingGroupsParsedFixture(t, key)

	persisted, err := st.ListFindings(entry.ID, store.FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	if len(persisted) != 2 {
		t.Fatalf("persisted findings = %d, want 2 (one per message): %+v", len(persisted), persisted)
	}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/findings", nil)
	handleTraceFindings(rr, req, st, entry, nil, nil)
	payload := decodeFindingList(t, rr)
	if len(payload.Items) != 1 {
		t.Fatalf("items = %d, want 1 issue: %+v", len(payload.Items), payload.Items)
	}
	group := payload.Items[0]
	if group.Source != "analyzer" {
		t.Fatalf("representative source = %q, want analyzer", group.Source)
	}
	if group.OccurrenceCount != 2 || len(group.Locations) != 2 {
		t.Fatalf("occurrence_count = %d locations = %d, want 2 and 2: %+v", group.OccurrenceCount, len(group.Locations), group)
	}
	for _, location := range group.Locations {
		if location.Source != "analyzer" {
			t.Fatalf("location %+v came from %q; the analyzer already proved this value", location, location.Source)
		}
		if !strings.HasSuffix(location.NodePath, ".content") {
			t.Fatalf("location node_path = %q, want the content part, not the message container", location.NodePath)
		}
	}
}

// A category filter must not resurrect the advisory copy of a value the default
// view already attributes to the analyzer: filter the cards, not the rows the
// duplicate check needs.
func TestTraceFindingsFilterKeepsTheGroupedViewConsistent(t *testing.T) {
	key := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	entry, st := findingGroupsParsedFixture(t, key)

	cases := []struct {
		query     string
		wantItems int
		wantLocs  int
	}{
		{"category=credential_leak", 1, 2},
		{"severity=high", 1, 2},
		// The value was detected as a credential; the advisory plane reported
		// it as secret_leak, but its card is the analyzer's.
		{"category=secret_leak", 0, 0},
	}
	for _, tc := range cases {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/findings?"+tc.query, nil)
		handleTraceFindings(rr, req, st, entry, nil, nil)
		payload := decodeFindingList(t, rr)
		if len(payload.Items) != tc.wantItems || payload.Total != tc.wantItems {
			t.Fatalf("%s: items = %d total = %d, want %d", tc.query, len(payload.Items), payload.Total, tc.wantItems)
		}
		if tc.wantItems > 0 && len(payload.Items[0].Locations) != tc.wantLocs {
			t.Fatalf("%s: locations = %d, want %d", tc.query, len(payload.Items[0].Locations), tc.wantLocs)
		}
	}
}

// The synthetic XIR id carries a JSON path. A decoded `/` inside it must not
// turn the locate route into a 404.
func TestTraceFindingLocateAcceptsAPathWithSlash(t *testing.T) {
	key := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	entry, st := findingGroupsFixture(t, key)
	findingID := "xir:secretmask.path:0:$.messages[0]/odd"
	locateURL := "/api/traces/" + entry.ID + "/findings/" + url.PathEscape(findingID) + "/locate"
	rr := httptest.NewRecorder()
	traceAPIHandlerWithSuppression(st, nil, nil).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, locateURL, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rr.Code, rr.Body.String())
	}
	var located findingLocateResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &located); err != nil {
		t.Fatalf("decode locate: %v", err)
	}
	if located.FindingID != findingID {
		t.Fatalf("finding_id = %q, want %q", located.FindingID, findingID)
	}
}

// A negative or non-numeric start is a malformed id, not a locate at 0.
func TestLocateXIRFindingRejectsMalformedIDs(t *testing.T) {
	entry, st := findingGroupsFixture(t, "sk-"+strings.Repeat("A", 20)+"T3BlbkFJ"+strings.Repeat("B", 20))
	for _, id := range []string{
		"xir:rule:-1:$.messages[0]",
		"xir:rule:notanumber:$.messages[0]",
		"xir:rule:0:",
		"xir:rule",
	} {
		if _, ok := locateXIRFinding(context.Background(), st, entry, id); ok {
			t.Fatalf("locateXIRFinding(%q) accepted a malformed id", id)
		}
	}
}

// The requirement the audit read exists for: one sensitive value is one card,
// with one clickable place per occurrence - not one card per occurrence, and not
// one card per detector artifact. A second value is its own card.
func TestTraceFindingsOneValueOneCardManyPlaces(t *testing.T) {
	keyA := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	keyB := "sk-" + strings.Repeat("C", 20) + "T3BlbkFJ" + strings.Repeat("D", 20)
	reqBody := `{"model":"gpt-5.1","messages":[` +
		`{"role":"user","content":"a ` + keyA + `"},` +
		`{"role":"user","content":"b ` + keyA + `"},` +
		`{"role":"user","content":"c ` + keyA + `"},` +
		`{"role":"user","content":"d ` + keyB + `"}]}`
	entry, st := findingGroupsBodyFixture(t, reqBody)
	runtime, err := detector.NewRuntime(context.Background(), nil)
	if err != nil {
		t.Fatalf("detector.NewRuntime() error = %v", err)
	}
	if err := observeworker.NewParser(st, observeworker.Options{Detectors: runtime, AutoScan: true}).HandleTrace(context.Background(), entry.ID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	rr := httptest.NewRecorder()
	handleTraceFindings(rr, httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/findings", nil), st, entry, runtime, nil)
	payload := decodeFindingList(t, rr)
	if len(payload.Items) != 2 {
		t.Fatalf("cards = %d, want 2 (one per value): %+v", len(payload.Items), payload.Items)
	}
	// The first card is keyA (it appears first in the history): three places,
	// each with its own clickable location id.
	byCount := map[int]findingView{}
	for _, item := range payload.Items {
		byCount[item.OccurrenceCount] = item
	}
	three, ok := byCount[3]
	if !ok {
		t.Fatalf("no card with 3 occurrences: %+v", payload.Items)
	}
	if len(three.Locations) != 3 {
		t.Fatalf("locations = %d, want 3", len(three.Locations))
	}
	seen := map[string]bool{}
	for _, location := range three.Locations {
		if location.FindingID == "" || seen[location.FindingID] {
			t.Fatalf("location = %+v, want one distinct id per place", location)
		}
		seen[location.FindingID] = true
	}
	if _, ok := byCount[1]; !ok {
		t.Fatalf("the second value must be its own single-place card: %+v", payload.Items)
	}
}
