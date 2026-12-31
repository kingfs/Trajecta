package proxy

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
)

// hotPathBenchHandler builds a proxy with a native Responses target and a
// Chat Completions target serving the same model, so one /v1/responses request
// exercises the local-backend probe, the native availability/presence probes,
// route selection and recording.
func hotPathBenchHandler(b *testing.B, minimal bool, stream bool) *httptest.Server {
	b.Helper()
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.Cleanup(func() { slog.SetDefault(oldLogger) })

	const usageJSON = `{"id":"resp_1","status":"completed","model":"shared","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			for i := 0; i < 24; i++ {
				_, _ = io.WriteString(w, `data: {"type":"response.output_text.delta","delta":"token"}`+"\n\n")
			}
			_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, usageJSON)
	}))
	b.Cleanup(upstream.Close)

	outputDir := b.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })

	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		{
			ID:             "native-responses",
			Enabled:        &enabled,
			Priority:       100,
			ModelDiscovery: router.ModelDiscoveryStaticOnly,
			StaticModels:   []string{"shared"},
			Upstream: config.UpstreamConfig{
				BaseURL:        upstream.URL + "/v1",
				ProviderPreset: "openai",
				APIType:        "responses",
			},
		},
		{
			ID:             "chat-fallback",
			Enabled:        &enabled,
			Priority:       90,
			ModelDiscovery: router.ModelDiscoveryStaticOnly,
			StaticModels:   []string{"shared"},
			Upstream: config.UpstreamConfig{
				BaseURL:        upstream.URL + "/v1",
				ProviderPreset: "openai",
				APIType:        "chat_completions",
			},
		},
	}}
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	cfg.Trace.MinimalCassette = minimal

	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		b.Fatal(err)
	}
	server := httptest.NewServer(handler)
	b.Cleanup(server.Close)
	return server
}

func runHotPathBenchRequests(b *testing.B, server *httptest.Server, body string) {
	b.Helper()
	client := server.Client()
	payload := []byte(body)
	for i := 0; i < b.N; i++ {
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/responses", bytes.NewReader(payload))
		if err != nil {
			b.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			b.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			b.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	}
}

func BenchmarkHandlerResponsesHotPath(b *testing.B) {
	body := `{"model":"shared","input":"hello"}`
	for _, tc := range []struct {
		name    string
		minimal bool
	}{
		{name: "full_prelude", minimal: false},
		{name: "minimal_cassette", minimal: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			server := hotPathBenchHandler(b, tc.minimal, false)
			b.ReportAllocs()
			b.ResetTimer()
			runHotPathBenchRequests(b, server, body)
		})
	}
}

func BenchmarkHandlerResponsesStream(b *testing.B) {
	body := `{"model":"shared","input":"hello","stream":true}`
	for _, tc := range []struct {
		name    string
		minimal bool
	}{
		{name: "full_prelude", minimal: false},
		{name: "minimal_cassette", minimal: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			server := hotPathBenchHandler(b, tc.minimal, true)
			b.ReportAllocs()
			b.ResetTimer()
			runHotPathBenchRequests(b, server, body)
		})
	}
}
