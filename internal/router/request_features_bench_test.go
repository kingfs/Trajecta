package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/config"
)

// responsesProbeBenchSetup builds the same shape as a /v1/responses request on
// a deployment with a native Responses channel and a Chat Completions fallback:
// the token/model resolution and the availability probes all inspect the same
// body, which is where the request-scoped envelope cache removes repeated wire
// parses.
func responsesProbeBenchSetup(b *testing.B) (*Router, []byte) {
	b.Helper()
	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		{
			ID: "native-responses", Enabled: &enabled, Priority: 100,
			ModelDiscovery: ModelDiscoveryStaticOnly, StaticModels: []string{"shared"},
			Upstream: config.UpstreamConfig{BaseURL: "https://native.example/v1", APIType: "responses"},
		},
		{
			ID: "chat-fallback", Enabled: &enabled, Priority: 90,
			ModelDiscovery: ModelDiscoveryStaticOnly, StaticModels: []string{"shared"},
			Upstream: config.UpstreamConfig{BaseURL: "https://chat.example/v1", APIType: "chat_completions"},
		},
	}}
	r, err := New(cfg)
	if err != nil {
		b.Fatal(err)
	}
	if err := r.Initialize(); err != nil {
		b.Fatal(err)
	}
	var body strings.Builder
	body.WriteString(`{"model":"shared","stream":false,"input":[`)
	for i := 0; i < 1200; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		body.WriteString(`{"role":"user","content":"Please inspect the repository layout and summarize the routing behaviour in detail."}`)
	}
	body.WriteString(`]}`)
	return r, []byte(body.String())
}

func responsesProbeBenchRequest() *http.Request {
	return httptest.NewRequest(http.MethodPost, "http://proxy.local/v1/responses", nil)
}

// BenchmarkResponsesProbeSequence measures the /v1/responses probe sequence the
// forwarding path runs before recording: model resolution, the chat-backend
// probe, native availability/presence probes and the real selection. With the
// request-scoped cache the whole sequence shares one envelope parse.
func BenchmarkResponsesProbeSequence(b *testing.B) {
	r, body := responsesProbeBenchSetup(b)
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := WithRequestParseCache(responsesProbeBenchRequest())
		_ = ResolveRequestModelForRequest(req, "/v1/responses", body)
		chatReq := req.Clone(req.Context())
		chatReq.URL.Path = "/v1/chat/completions"
		chatReq.URL.RawPath = ""
		_ = r.HasSelectableNativeCandidateWithBody(chatReq, body)
		_ = r.HasSelectableNativeResponsesCandidateWithBody(req, body)
		_ = r.HasNativeResponsesTargetWithBody(req, body)
		sel, err := r.SelectWithBody(req, body)
		if err != nil || sel == nil {
			b.Fatalf("SelectWithBody() error = %v", err)
		}
		r.Release(sel)
	}
}
