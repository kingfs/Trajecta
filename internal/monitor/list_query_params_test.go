package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// listQueryTrace is one seeded trace for the list query-parameter tests. Every
// column the list can sort by is distinct, so a page boundary cannot hide a
// wrong order behind a tie.
type listQueryTrace struct {
	name       string
	status     string
	isStream   bool
	durationMs int64
	tokens     int
	model      string
	endpoint   string
	sessionID  string
	recordedAt time.Time
}

func seedListQueryTraces(t *testing.T) string {
	t.Helper()
	outputDir := t.TempDir()
	base := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	traces := []listQueryTrace{
		{name: "alpha", status: "200 OK", isStream: true, durationMs: 900, tokens: 40, model: "gpt-alpha", endpoint: "/v1/chat/completions", sessionID: "sess-a", recordedAt: base},
		{name: "bravo", status: "201 Created", isStream: false, durationMs: 120, tokens: 900, model: "claude-bravo", endpoint: "/v1/messages", sessionID: "sess-b", recordedAt: base.Add(time.Minute)},
		{name: "charlie", status: "400 Bad Request", isStream: true, durationMs: 2500, tokens: 10, model: "gpt-charlie", endpoint: "/v1/responses", sessionID: "sess-c", recordedAt: base.Add(2 * time.Minute)},
		{name: "delta", status: "429 Too Many Requests", isStream: false, durationMs: 40, tokens: 500, model: "gemini-delta", endpoint: "/v1beta/models", sessionID: "sess-d", recordedAt: base.Add(3 * time.Minute)},
	}
	for _, trace := range traces {
		writeTraceFixture(t, outputDir, trace.name+".http", buildRecordFixtureWithStatusHeadersAndMutator(t, trace.endpoint, trace.isStream, trace.status, nil,
			`{"model":"`+trace.model+`","messages":[{"role":"user","content":"hi"}]}`,
			`{"choices":[{"message":{"content":"ok"}}]}`,
			func(header *recordfile.RecordHeader) {
				header.Meta.RequestID = "req-" + trace.name
				header.Meta.Time = trace.recordedAt
				header.Meta.Model = trace.model
				header.Meta.Provider = "openai_compatible"
				header.Meta.Operation = "chat_completions"
				header.Meta.Endpoint = trace.endpoint
				header.Meta.DurationMs = trace.durationMs
				header.Meta.ExchangeKind = "entry"
				header.Usage.TotalTokens = trace.tokens
			}))
	}
	return outputDir
}

func TestListAPIHandlerFiltersByStatusCodeAndStream(t *testing.T) {
	t.Parallel()

	outputDir := seedListQueryTraces(t)
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	syncStore(t, st)

	list := func(query string) listResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/traces?page=1&page_size=50"+query, nil)
		rr := httptest.NewRecorder()
		listAPIHandler(st).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /api/traces%s status = %d, body=%s", query, rr.Code, rr.Body.String())
		}
		var payload listResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("json.Unmarshal(%s) error = %v", query, err)
		}
		return payload
	}
	names := func(payload listResponse) []string {
		out := make([]string, 0, len(payload.Items))
		for _, item := range payload.Items {
			out = append(out, item.Model)
		}
		return out
	}
	assertOnly := func(query string, want ...string) {
		t.Helper()
		payload := list(query)
		got := names(payload)
		if len(got) != len(want) {
			t.Fatalf("GET /api/traces%s = %v, want %v", query, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("GET /api/traces%s = %v, want %v", query, got, want)
			}
		}
		if payload.Stats.TotalRequest != len(want) {
			t.Fatalf("GET /api/traces%s stats.total_request = %d, want %d (the counters must agree with the page)", query, payload.Stats.TotalRequest, len(want))
		}
	}

	assertOnly("&status_code=429", "gemini-delta")
	assertOnly("&status_code=200", "gpt-alpha")
	assertOnly("&status_code=418")
	// `is_stream` is tri-state: `1` and `0` select one side, absent keeps both.
	assertOnly("&is_stream=1", "gpt-charlie", "gpt-alpha")
	assertOnly("&is_stream=0", "gemini-delta", "claude-bravo")
	assertOnly("", "gemini-delta", "gpt-charlie", "claude-bravo", "gpt-alpha")
	// The two filters combine with each other.
	assertOnly("&status_code=400&is_stream=1", "gpt-charlie")
	assertOnly("&status_code=400&is_stream=0")
}

func TestListAPIHandlerRejectsUnknownSort(t *testing.T) {
	t.Parallel()

	outputDir := seedListQueryTraces(t)
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	syncStore(t, st)

	req := httptest.NewRequest(http.MethodGet, "/api/traces?page=1&page_size=50&sort=provider", nil)
	rr := httptest.NewRecorder()
	listAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/traces?sort=provider status = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if payload.Code != "invalid_sort" {
		t.Fatalf("code = %q, want invalid_sort (body=%s)", payload.Code, rr.Body.String())
	}
	if payload.Error == "" {
		t.Fatal("the 400 carries no message naming the accepted columns")
	}

	// An unknown `order` is the same kind of mistake and must not be ignored
	// either.
	req = httptest.NewRequest(http.MethodGet, "/api/traces?page=1&page_size=50&sort=time&order=sideways", nil)
	rr = httptest.NewRecorder()
	listAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/traces?order=sideways status = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
}

func TestListAPIHandlerSortsBeforeThePageWindow(t *testing.T) {
	t.Parallel()

	outputDir := seedListQueryTraces(t)
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	syncStore(t, st)

	page := func(query string, pageNumber int) []string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/traces?page_size=2&page="+strconv.Itoa(pageNumber)+query, nil)
		rr := httptest.NewRecorder()
		listAPIHandler(st).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /api/traces%s status = %d, body=%s", query, rr.Code, rr.Body.String())
		}
		var payload listResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("json.Unmarshal(%s) error = %v", query, err)
		}
		out := make([]string, 0, len(payload.Items))
		for _, item := range payload.Items {
			out = append(out, item.Model)
		}
		return out
	}

	// Duration ascending: 40 (delta), 120 (bravo), 900 (alpha), 2500 (charlie).
	first := page("&sort=duration", 1)
	second := page("&sort=duration", 2)
	if want := []string{"gemini-delta", "claude-bravo"}; !equalStrings(first, want) {
		t.Fatalf("sort=duration page 1 = %v, want %v", first, want)
	}
	if want := []string{"gpt-alpha", "gpt-charlie"}; !equalStrings(second, want) {
		t.Fatalf("sort=duration page 2 = %v, want %v", second, want)
	}

	// The `order` spelling of the same direction, and the descending sign.
	if got := page("&sort=duration&order=desc", 1); !equalStrings(got, []string{"gpt-charlie", "gpt-alpha"}) {
		t.Fatalf("sort=duration&order=desc page 1 = %v", got)
	}
	if got := page("&sort=-duration", 1); !equalStrings(got, []string{"gpt-charlie", "gpt-alpha"}) {
		t.Fatalf("sort=-duration page 1 = %v", got)
	}

	// The default order is unchanged: newest first.
	if got := page("", 1); !equalStrings(got, []string{"gemini-delta", "gpt-charlie"}) {
		t.Fatalf("default page 1 = %v, want newest first", got)
	}
}

func TestFindingListAPIHandlerFiltersByDetector(t *testing.T) {
	t.Parallel()

	outputDir := seedListQueryTraces(t)
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	syncStore(t, st)
	entry, err := st.GetByRequestID("req-alpha")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if err := st.SaveFindings(entry.ID, []observe.Finding{
		{ID: "f-shell", Category: "dangerous_command", Severity: observe.SeverityHigh, Title: "shell", Detector: "dangerous_shell", DetectorVersion: "0.1.0"},
		{ID: "f-credential", Category: "credential_leak", Severity: observe.SeverityHigh, Title: "credential", Detector: "credential.regex", DetectorVersion: "0.1.0"},
	}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/findings?detector=credential.regex", nil)
	rr := httptest.NewRecorder()
	findingListAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/findings?detector=... status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var payload findingListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if payload.Total != 1 || len(payload.Items) != 1 || payload.Items[0].ID != "f-credential" {
		t.Fatalf("payload = %+v total=%d, want the credential finding only", payload.Items, payload.Total)
	}
	if payload.Detector != "credential.regex" {
		t.Fatalf("detector echo = %q, want the active facet", payload.Detector)
	}
}

func TestAboutExposesProxyBaseURL(t *testing.T) {
	t.Parallel()

	payload := buildAbout(AboutOptions{Build: BuildInfo{Version: "v3.3.1"}, ProxyBaseURL: "http://localhost:8080"})
	if payload.ProxyBaseURL != "http://localhost:8080" {
		t.Fatalf("proxy_base_url = %q, want the proxy listener address", payload.ProxyBaseURL)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if _, ok := decoded["proxy_base_url"]; !ok {
		t.Fatalf("about payload has no proxy_base_url key: %s", raw)
	}
}

func equalStrings(got []string, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
