package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func seedFilterOptionTrace(t *testing.T, st *store.Store, dir, name string, meta recordfile.MetaData) string {
	t.Helper()
	if meta.RequestID == "" {
		meta.RequestID = "req_" + name
	}
	if meta.Method == "" {
		meta.Method = "POST"
	}
	if meta.URL == "" {
		meta.URL = "https://api.openai.com/v1/chat/completions"
	}
	if meta.StatusCode == 0 {
		meta.StatusCode = 200
	}
	path := filepath.Join(dir, name+".http")
	if err := os.WriteFile(path, []byte("# trajecta/v3\n"), 0o600); err != nil {
		t.Fatalf("write cassette %s: %v", name, err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, recordfile.RecordHeader{Version: "LLM_PROXY_V3", Meta: meta}, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", name, err)
	}
	return traceID
}

func newTraceFilterOptionsTestHandler(t *testing.T, st *store.Store) http.HandlerFunc {
	t.Helper()
	reads := query.NewListReadService(query.ListReadOptions{
		Store:    st,
		Location: func() *time.Location { return time.UTC },
	})
	return traceFilterOptionsAPIHandler(reads)
}

func TestTraceFilterOptionsAPIReturnsWindowedFacets(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:          "ch-1",
		Name:        "Channel One",
		BaseURL:     "https://one.invalid/v1",
		HeadersJSON: "{}",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}

	now := time.Now().UTC()
	seedFilterOptionTrace(t, st, dir, "one", recordfile.MetaData{
		Time:              now.Add(-1 * time.Hour),
		Model:             "GPT-4o",
		Provider:          "openai",
		ChannelID:         "ch-1",
		ClientHarness:     "claude-code",
		ClientHarnessName: "Claude Code",
	})
	seedFilterOptionTrace(t, st, dir, "two", recordfile.MetaData{
		Time:              now.Add(-1 * time.Hour),
		Model:             "claude-3",
		Provider:          "anthropic",
		ChannelID:         "ch-2",
		ClientHarness:     "codex-cli",
		ClientHarnessName: "Codex CLI",
	})
	seedFilterOptionTrace(t, st, dir, "old", recordfile.MetaData{
		Time:              now.Add(-8 * 24 * time.Hour),
		Model:             "old-model",
		Provider:          "old",
		ChannelID:         "ch-old",
		ClientHarness:     "old-harness",
		ClientHarnessName: "Old Harness",
	})
	seedFilterOptionTrace(t, st, dir, "child", recordfile.MetaData{
		Time:              now.Add(-1 * time.Hour),
		Model:             "child-model",
		Provider:          "child",
		ChannelID:         "ch-hidden",
		ClientHarness:     "hidden-harness",
		ClientHarnessName: "Hidden",
		ExchangeKind:      "model",
	})

	handler := newTraceFilterOptionsTestHandler(t, st)

	request := func(target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", target, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" && got != "application/json" {
			t.Fatalf("GET %s Content-Type = %q, want JSON", target, got)
		}
		return rec
	}

	sevenRec := request("/api/traces/filter-options?window=7d")
	var seven query.TraceFilterOptions
	if err := json.Unmarshal(sevenRec.Body.Bytes(), &seven); err != nil {
		t.Fatalf("decode 7d response: %v; body = %s", err, sevenRec.Body.String())
	}
	if seven.Window != "7d" {
		t.Fatalf("window = %q, want 7d", seven.Window)
	}
	assertMonitorFacetOptions(t, "7d channels", seven.Channels,
		query.TraceFilterOption{Value: "ch-1", Label: "Channel One", Count: 1},
		query.TraceFilterOption{Value: "ch-2", Label: "ch-2", Count: 1},
	)
	assertMonitorFacetOptions(t, "7d models", seven.Models,
		query.TraceFilterOption{Value: "claude-3", Label: "claude-3", Count: 1},
		query.TraceFilterOption{Value: "gpt-4o", Label: "GPT-4o", Count: 1},
	)
	assertMonitorFacetOptions(t, "7d providers", seven.Providers,
		query.TraceFilterOption{Value: "anthropic", Label: "anthropic", Count: 1},
		query.TraceFilterOption{Value: "openai", Label: "openai", Count: 1},
	)
	assertMonitorFacetOptions(t, "7d harnesses", seven.Harnesses,
		query.TraceFilterOption{Value: "claude-code", Label: "Claude Code", Count: 1},
		query.TraceFilterOption{Value: "codex-cli", Label: "Codex CLI", Count: 1},
	)
	assertMonitorFacetOptions(t, "7d observations", seven.Observations,
		query.TraceFilterOption{Value: "unparsed", Label: "unparsed", Count: 2},
	)

	allRec := request("/api/traces/filter-options")
	var all query.TraceFilterOptions
	if err := json.Unmarshal(allRec.Body.Bytes(), &all); err != nil {
		t.Fatalf("decode all response: %v; body = %s", err, allRec.Body.String())
	}
	if all.Window != "all" {
		t.Fatalf("window = %q, want all", all.Window)
	}
	assertMonitorFacetOptions(t, "all channels", all.Channels,
		query.TraceFilterOption{Value: "ch-1", Label: "Channel One", Count: 1},
		query.TraceFilterOption{Value: "ch-2", Label: "ch-2", Count: 1},
		query.TraceFilterOption{Value: "ch-old", Label: "ch-old", Count: 1},
	)
	assertMonitorFacetOptions(t, "all models", all.Models,
		query.TraceFilterOption{Value: "claude-3", Label: "claude-3", Count: 1},
		query.TraceFilterOption{Value: "gpt-4o", Label: "GPT-4o", Count: 1},
		query.TraceFilterOption{Value: "old-model", Label: "old-model", Count: 1},
	)
	assertMonitorFacetOptions(t, "all observations", all.Observations,
		query.TraceFilterOption{Value: "unparsed", Label: "unparsed", Count: 3},
	)
}

func TestTraceFilterOptionsAPIEmptyWindowReturnsArrays(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	handler := newTraceFilterOptionsTestHandler(t, st)
	req := httptest.NewRequest(http.MethodGet, "/api/traces/filter-options?window=7d", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode response: %v; body = %s", err, rec.Body.String())
	}
	if string(raw["window"]) != `"7d"` {
		t.Fatalf("window = %s, want \"7d\"", raw["window"])
	}
	for _, key := range []string{"channels", "models", "providers", "harnesses", "observations"} {
		if string(raw[key]) != "[]" {
			t.Fatalf("%s = %s, want [] (non-null empty array)", key, raw[key])
		}
	}
}

func TestTraceFilterOptionsAPIRejectsNonGETAndUnsavedStore(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	handler := newTraceFilterOptionsTestHandler(t, st)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req := httptest.NewRequest(method, "/api/traces/filter-options", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405; body = %s", method, rec.Code, rec.Body.String())
		}
	}

	unconfigured := traceFilterOptionsAPIHandler(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/traces/filter-options", nil)
	rec := httptest.NewRecorder()
	unconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("nil list service status = %d, want 500", rec.Code)
	}
	if !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("error body is not JSON: %s", rec.Body.String())
	}
}

func TestTraceFilterOptionsRouteBeatsTraceSubtree(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mux := http.NewServeMux()
	mux.HandleFunc("/api/traces/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	mux.HandleFunc("/api/traces/filter-options", newTraceFilterOptionsTestHandler(t, st))

	req := httptest.NewRequest(http.MethodGet, "/api/traces/filter-options?window=7d", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/traces/filter-options status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/traces/0123456789abcdef", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusTeapot {
		t.Fatalf("GET trace detail status = %d, want the subtree handler", rec.Code)
	}
}

func assertMonitorFacetOptions(t *testing.T, name string, got []query.TraceFilterOption, want ...query.TraceFilterOption) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %+v, want %+v", name, got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("%s[%d] = %+v, want %+v (full: %+v)", name, index, got[index], want[index], got)
		}
	}
}
