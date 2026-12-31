package monitor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/proxy"
	"github.com/kingfs/Trajecta/internal/router"
)

// newPlaygroundProxyMux wires the real proxy handler behind the Monitor route
// with one static upstream pointing at upstreamURL, so the playground tests
// exercise routing, masking and the recorder rather than a fake runner.
func newPlaygroundProxyMux(t *testing.T, upstreamURL, outputDir string) (*http.ServeMux, func()) {
	t.Helper()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	enabled := true
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{{
			ID:             "upstream-a",
			Enabled:        &enabled,
			Priority:       100,
			ModelDiscovery: router.ModelDiscoveryStaticOnly,
			StaticModels:   []string{"gpt-5"},
			Upstream: config.UpstreamConfig{
				BaseURL:        upstreamURL + "/v1",
				ApiKey:         "placeholder-key",
				ProviderPreset: "openai",
				APIType:        "chat_completions",
			},
		}},
	}
	cfg.Debug.OutputDir = outputDir
	cfg.Trace.OutputDir = outputDir
	handler, err := proxy.NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("proxy.NewHandlerWithAuth() error = %v", err)
	}
	// These tests exercise the real proxy and recorder, but keep finalization
	// inline: two concurrent finalize workers writing to the test SQLite store
	// can race with SQLITE_BUSY on schema-heavy CI hosts, which is unrelated to
	// the playground contract. Async finalize ordering is covered by the
	// playgroundModelTracker and observer unit tests.
	mux := http.NewServeMux()
	RegisterRoutes(mux, st, RouteOptions{
		AuthVerifier:        auth.AllowAnonymousForTest(),
		MonitorAuthVerifier: auth.AllowAnonymousForTest(),
		PlaygroundRunner:    handler,
	})
	cleanup := func() {
		_ = handler.FinalizeRecordings(context.Background())
		_ = handler.Close()
		_ = st.Close()
	}
	return mux, cleanup
}

func cassetteFiles(t *testing.T, outputDir string) []string {
	t.Helper()
	var files []string
	err := filepath.Walk(outputDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !info.IsDir() && strings.HasSuffix(path, ".http") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk output dir: %v", err)
	}
	return files
}

func TestPlaygroundRunThroughProxyRecordsNonStreamTrace(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-5","choices":[{"index":0,"message":{"role":"assistant","content":"hello from upstream"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`))
	}))
	t.Cleanup(upstream.Close)

	outputDir := t.TempDir()
	mux, cleanup := newPlaygroundProxyMux(t, upstream.URL, outputDir)
	t.Cleanup(cleanup)

	rr := postPlayground(t, mux, `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"ping"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/playground/run = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var envelope struct {
		OK                 bool           `json:"ok"`
		Status             int            `json:"status"`
		TraceID            string         `json:"trace_id"`
		SelectedUpstreamID string         `json:"selected_upstream_id"`
		DurationMs         int64          `json:"duration_ms"`
		TTFTMs             int64          `json:"ttft_ms"`
		Usage              map[string]any `json:"usage"`
		Response           map[string]any `json:"response"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body=%s", err, rr.Body.String())
	}
	if !envelope.OK || envelope.Status != http.StatusOK {
		t.Fatalf("envelope ok/status = %v/%d; body=%s", envelope.OK, envelope.Status, rr.Body.String())
	}
	if envelope.TraceID == "" {
		t.Fatalf("trace_id is empty; body=%s", rr.Body.String())
	}
	if envelope.SelectedUpstreamID != "upstream-a" {
		t.Fatalf("selected_upstream_id = %q, want upstream-a", envelope.SelectedUpstreamID)
	}
	if envelope.DurationMs < 0 || envelope.TTFTMs < 0 {
		t.Fatalf("timing = duration:%d ttft:%d", envelope.DurationMs, envelope.TTFTMs)
	}
	if envelope.Usage["total_tokens"] != float64(7) {
		t.Fatalf("usage = %v, want total_tokens 7", envelope.Usage)
	}
	choices, _ := envelope.Response["choices"].([]any)
	if len(choices) != 1 {
		t.Fatalf("response = %v, want one choice", envelope.Response)
	}

	files := cassetteFiles(t, outputDir)
	if len(files) == 0 {
		t.Fatal("no .http cassette was recorded")
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read cassette: %v", err)
	}
	if !strings.Contains(string(raw), "LLM_PROXY_V3") || !strings.Contains(string(raw), "hello from upstream") {
		t.Fatalf("cassette does not contain the finalized recording: %.200s", string(raw))
	}

	// The trace detail endpoint resolves the returned id immediately.
	detailReq := httptest.NewRequest(http.MethodGet, "/api/traces/"+envelope.TraceID, nil)
	detailRec := httptest.NewRecorder()
	mux.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/traces/%s = %d, want 200; body=%s", envelope.TraceID, detailRec.Code, detailRec.Body.String())
	}
}

func TestPlaygroundRunThroughProxyRecordsStreamTrace(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"stream":true`) {
			t.Errorf("upstream request body = %s, want stream true", string(body))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-2\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hel\"}}]}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-2\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"lo\"}}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(upstream.Close)

	outputDir := t.TempDir()
	mux, cleanup := newPlaygroundProxyMux(t, upstream.URL, outputDir)
	t.Cleanup(cleanup)

	rr := postPlayground(t, mux, `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"ping","stream":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/playground/run = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	body := rr.Body.String()
	if !strings.Contains(body, `"content":"Hel"`) || !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("upstream SSE frames missing: %s", body)
	}
	marker := "event: playground.meta\ndata: "
	index := strings.LastIndex(body, marker)
	if index < 0 {
		t.Fatalf("trailing playground.meta frame missing: %s", body)
	}
	dataLine := body[index+len(marker):]
	if end := strings.Index(dataLine, "\n"); end >= 0 {
		dataLine = dataLine[:end]
	}
	var meta struct {
		TraceID            string         `json:"trace_id"`
		SelectedUpstreamID string         `json:"selected_upstream_id"`
		Usage              map[string]any `json:"usage"`
		OK                 bool           `json:"ok"`
		Status             int            `json:"status"`
	}
	if err := json.Unmarshal([]byte(dataLine), &meta); err != nil {
		t.Fatalf("decode playground.meta: %v; data=%s", err, dataLine)
	}
	if meta.TraceID == "" || meta.SelectedUpstreamID != "upstream-a" || !meta.OK || meta.Status != http.StatusOK {
		t.Fatalf("stream metadata = %+v", meta)
	}
	if meta.Usage["total_tokens"] != float64(5) {
		t.Fatalf("stream usage = %v, want total_tokens 5", meta.Usage)
	}
	if len(cassetteFiles(t, outputDir)) == 0 {
		t.Fatal("no .http cassette was recorded for the stream")
	}
}

func TestPlaygroundRunResponsesLocalRuntimeMergesEntryAndChildMetadata(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-local","object":"chat.completion","model":"gpt-5","choices":[{"index":0,"message":{"role":"assistant","content":"local hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`))
	}))
	t.Cleanup(upstream.Close)

	outputDir := t.TempDir()
	mux, cleanup := newPlaygroundProxyMux(t, upstream.URL, outputDir)
	t.Cleanup(cleanup)

	rr := postPlayground(t, mux, `{"protocol":"responses","model":"gpt-5","user_prompt":"ping"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/playground/run = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var envelope struct {
		OK                 bool           `json:"ok"`
		TraceID            string         `json:"trace_id"`
		SelectedUpstreamID string         `json:"selected_upstream_id"`
		Usage              map[string]any `json:"usage"`
		Response           map[string]any `json:"response"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body=%s", err, rr.Body.String())
	}
	if !envelope.OK || envelope.TraceID == "" {
		t.Fatalf("envelope = %+v, want ok with trace id; body=%s", envelope, rr.Body.String())
	}
	if envelope.SelectedUpstreamID != "upstream-a" {
		t.Fatalf("selected_upstream_id = %q, want upstream-a from the local model-call child", envelope.SelectedUpstreamID)
	}
	if envelope.Usage["total_tokens"] != float64(7) {
		t.Fatalf("usage = %v, want total_tokens 7", envelope.Usage)
	}
	if files := cassetteFiles(t, outputDir); len(files) < 2 {
		t.Fatalf("cassettes = %d, want the entry and local model-call recordings", len(files))
	}

	detailReq := httptest.NewRequest(http.MethodGet, "/api/traces/"+envelope.TraceID, nil)
	detailRec := httptest.NewRecorder()
	mux.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/traces/%s = %d, want 200; body=%s", envelope.TraceID, detailRec.Code, detailRec.Body.String())
	}
}
