package httpmonitor_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/app/dto"
	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/transport/httpmonitor"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// diff is the executable form of "only add fields": every legacy key must
// exist in the new payload with the same JSON type; extra keys are reported but
// allowed.
type diff struct {
	Missing     []string
	TypeChanged []string
	Extra       []string
}

func compareJSON(t *testing.T, legacy, current map[string]any) diff {
	t.Helper()
	var result diff
	compareMaps(t, "", legacy, current, &result)
	return result
}

func compareMaps(t *testing.T, prefix string, legacy, current map[string]any, result *diff) {
	t.Helper()
	keys := make([]string, 0, len(legacy))
	for key := range legacy {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		wanted, ok := current[key]
		if !ok {
			result.Missing = append(result.Missing, path)
			continue
		}
		if jsonType(wanted) != jsonType(legacy[key]) {
			result.TypeChanged = append(result.TypeChanged, fmt.Sprintf("%s: %s -> %s", path, jsonType(legacy[key]), jsonType(wanted)))
			continue
		}
		if legacyMap, ok := legacy[key].(map[string]any); ok {
			if currentMap, ok := wanted.(map[string]any); ok {
				compareMaps(t, path, legacyMap, currentMap, result)
			}
		}
	}
	currentKeys := make([]string, 0, len(current))
	for key := range current {
		if _, ok := legacy[key]; !ok {
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			currentKeys = append(currentKeys, path)
		}
	}
	sort.Strings(currentKeys)
	result.Extra = append(result.Extra, currentKeys...)
}

func jsonType(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func openDiffStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, dir
}

func addTrace(t *testing.T, st *store.Store, dir string, index int) string {
	t.Helper()
	request := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	response := `{"choices":[{"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
	requestHead := "POST /v1/chat/completions HTTP/1.1\r\nHost: alpha.invalid\r\nContent-Length: 0\r\n\r\n"
	responseHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	recorded := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC).Add(time.Duration(index) * time.Second)
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: fmt.Sprintf("req-diff-%d", index), Time: recorded, Method: "POST", URL: "/v1/chat/completions",
			Provider: "openai", Model: "gpt-4o", StatusCode: 200, DurationMs: 10, TTFTMs: 3,
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHead)), ReqBodyLen: int64(len(request)),
			ResHeaderLen: int64(len(responseHead)), ResBodyLen: int64(len(response)),
		},
		Usage: recordfile.UsageInfo{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5},
	}
	prelude, err := recordfile.MarshalPrelude(header, nil)
	if err != nil {
		t.Fatalf("MarshalPrelude: %v", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("diff-%03d.http", index))
	if err := os.WriteFile(path, append(prelude, []byte(requestHead+request+"\n"+responseHead+response)...), 0o600); err != nil {
		t.Fatalf("write cassette: %v", err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLog: %v", err)
	}
	return traceID
}

type testProvider struct {
	st *store.Store
}

func (p testProvider) TraceDetail(ctx context.Context, id string) (map[string]any, dto.TraceDetail, error) {
	entry, err := p.st.GetByID(id)
	if err != nil {
		return nil, dto.TraceDetail{}, err
	}
	detail, err := query.LoadTraceDetail(ctx, p.st, cassette.NewReader(cassette.ReaderOptions{}), entry)
	if err != nil {
		return nil, dto.TraceDetail{}, err
	}
	legacyJSON, err := monitor.TraceDetailJSON(p.st, nil, id)
	if err != nil {
		return nil, dto.TraceDetail{}, err
	}
	var legacy map[string]any
	if err := json.Unmarshal(legacyJSON, &legacy); err != nil {
		return nil, dto.TraceDetail{}, err
	}
	return legacy, detail, nil
}

func TestTraceDetailNoFieldLoss(t *testing.T) {
	st, dir := openDiffStore(t)
	mux := http.NewServeMux()
	mux.Handle("GET /api/traces/{id}", httpmonitor.NewTraceDetailHandler(testProvider{st: st}, nil))

	missing := 0
	added := 0
	for index := 0; index < 100; index++ {
		traceID := addTrace(t, st, dir, index)
		legacyRaw, err := monitor.TraceDetailJSON(st, nil, traceID)
		if err != nil {
			t.Fatalf("trace %d: legacy detail: %v", index, err)
		}
		var legacy map[string]any
		if err := json.Unmarshal(legacyRaw, &legacy); err != nil {
			t.Fatalf("trace %d: decode legacy: %v", index, err)
		}
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/"+traceID, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("trace %d: v2 status = %d, body = %s", index, recorder.Code, recorder.Body.String())
		}
		var current map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &current); err != nil {
			t.Fatalf("trace %d: decode v2: %v", index, err)
		}
		result := compareJSON(t, legacy, current)
		if len(result.Missing) > 0 || len(result.TypeChanged) > 0 {
			t.Fatalf("trace %d: field loss: missing=%v type_changed=%v", index, result.Missing, result.TypeChanged)
		}
		missing += len(result.Missing)
		added += len(result.Extra)
	}
	if added == 0 {
		t.Fatal("v2 payload added no fields across 100 traces; the merge is not active")
	}
}

type testListProvider struct {
	st *store.Store
}

func (p testListProvider) TraceList(ctx context.Context, values url.Values, page, pageSize int) (query.TraceListLegacyResponse, error) {
	return query.LoadTraceListLegacy(ctx, p.st, nil, page, pageSize, query.ParseListFilter(values))
}

// TestTraceListNoFieldLoss is Task 1.37's executable parity check: the
// app/query list payload must keep every key the Monitor's list response has.
func TestTraceListNoFieldLoss(t *testing.T) {
	st, dir := openDiffStore(t)
	for index := 0; index < 100; index++ {
		addTrace(t, st, dir, index)
	}

	legacyMux := http.NewServeMux()
	legacyMux.HandleFunc("/api/traces", monitor.TraceListLegacy(st))
	legacyRecorder := httptest.NewRecorder()
	legacyMux.ServeHTTP(legacyRecorder, httptest.NewRequest(http.MethodGet, "/api/traces?page_size=100", nil))
	if legacyRecorder.Code != http.StatusOK {
		t.Fatalf("legacy status = %d, body = %s", legacyRecorder.Code, legacyRecorder.Body.String())
	}
	var legacy map[string]any
	if err := json.Unmarshal(legacyRecorder.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("decode legacy: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /api/traces", httpmonitor.NewTraceListHandler(testListProvider{st: st}, nil))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces?page_size=100", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("new status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var current map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &current); err != nil {
		t.Fatalf("decode new: %v", err)
	}
	result := compareJSON(t, legacy, current)
	if len(result.Missing) > 0 || len(result.TypeChanged) > 0 {
		t.Fatalf("field loss: missing=%v type_changed=%v", result.Missing, result.TypeChanged)
	}
	legacyItems, _ := legacy["items"].([]any)
	currentItems, _ := current["items"].([]any)
	if len(legacyItems) != len(currentItems) || len(currentItems) != 100 {
		t.Fatalf("items = %d, legacy = %d, want 100", len(currentItems), len(legacyItems))
	}
}

type testModelProvider struct {
	st *store.Store
}

func (p testModelProvider) ModelList(ctx context.Context, window, q string) (query.ModelListLegacyResponse, error) {
	return query.LoadModelListLegacy(ctx, p.st, window, q)
}

// TestModelListNoFieldLoss is Task 1.38's parity check for GET /api/models.
func TestModelListNoFieldLoss(t *testing.T) {
	st, dir := openDiffStore(t)
	for index := 0; index < 100; index++ {
		addTrace(t, st, dir, index)
	}
	legacyMux := http.NewServeMux()
	legacyMux.HandleFunc("/api/models", monitor.ModelListLegacy(st))
	legacyRecorder := httptest.NewRecorder()
	legacyMux.ServeHTTP(legacyRecorder, httptest.NewRequest(http.MethodGet, "/api/models?window=all", nil))
	if legacyRecorder.Code != http.StatusOK {
		t.Fatalf("legacy status = %d, body = %s", legacyRecorder.Code, legacyRecorder.Body.String())
	}
	var legacy map[string]any
	if err := json.Unmarshal(legacyRecorder.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("decode legacy: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /api/models", httpmonitor.NewModelListHandler(testModelProvider{st: st}, nil))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/models?window=all", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("new status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var current map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &current); err != nil {
		t.Fatalf("decode new: %v", err)
	}
	result := compareJSON(t, legacy, current)
	if len(result.Missing) > 0 || len(result.TypeChanged) > 0 {
		t.Fatalf("field loss: missing=%v type_changed=%v", result.Missing, result.TypeChanged)
	}
}

type testChannelProvider struct {
	st *store.Store
}

func (p testChannelProvider) ChannelList(ctx context.Context, window string) (query.ChannelListLegacyResponse, error) {
	return query.LoadChannelListLegacy(ctx, p.st, window, nil)
}

// TestChannelListNoFieldLoss is Task 1.38's parity check for GET /api/channels
// and pins the header redaction the list must keep.
func TestChannelListNoFieldLoss(t *testing.T) {
	st, _ := openDiffStore(t)
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "ch-diff", Name: "Diff", BaseURL: "https://api.example/v1",
		ProviderPreset: "openai", APIType: "chat_completions",
		HeadersJSON: `{"Authorization":"Bearer secret","X-Test":"visible"}`,
		Enabled:     true, Priority: 10, Weight: 1,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig: %v", err)
	}
	legacyMux := http.NewServeMux()
	legacyMux.HandleFunc("/api/channels", monitor.ChannelListLegacy(st))
	legacyRecorder := httptest.NewRecorder()
	legacyMux.ServeHTTP(legacyRecorder, httptest.NewRequest(http.MethodGet, "/api/channels?window=all", nil))
	if legacyRecorder.Code != http.StatusOK {
		t.Fatalf("legacy status = %d, body = %s", legacyRecorder.Code, legacyRecorder.Body.String())
	}
	var legacy map[string]any
	if err := json.Unmarshal(legacyRecorder.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("decode legacy: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /api/channels", httpmonitor.NewChannelListHandler(testChannelProvider{st: st}, nil))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/channels?window=all", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("new status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var current map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &current); err != nil {
		t.Fatalf("decode new: %v", err)
	}
	result := compareJSON(t, legacy, current)
	if len(result.Missing) > 0 || len(result.TypeChanged) > 0 {
		t.Fatalf("field loss: missing=%v type_changed=%v", result.Missing, result.TypeChanged)
	}
	items, _ := current["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	item, _ := items[0].(map[string]any)
	headers, _ := item["headers"].(map[string]any)
	if headers["Authorization"] != "***" || headers["X-Test"] != "visible" {
		t.Fatalf("headers = %#v, want Authorization masked and X-Test visible", headers)
	}
}
