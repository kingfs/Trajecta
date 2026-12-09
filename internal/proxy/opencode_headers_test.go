package proxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/upstream"
	pkgupstream "github.com/kingfs/Trajecta/pkg/upstream"
)

// openCodeDialTransport dials the test server for every address, so a request
// whose URL names opencode.ai reaches the local handler without DNS or TLS. The
// host is what decides whether OpenCode's client identity headers apply, so the
// URL has to keep its real host.
func openCodeDialTransport(server *httptest.Server) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}
}

func TestSendUpstreamRequestDerivesOpenCodeSession(t *testing.T) {
	t.Parallel()

	var received http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	original := httptest.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", nil)
	original.Header.Set("X-Session-Id", "conversation-1")

	handler := &Handler{transport: openCodeDialTransport(server)}
	target := &router.Target{Upstream: upstream.ResolvedUpstream{
		BaseURL:        "http://opencode.ai/inference/go/openai/v1",
		APIKey:         "oc_sk_test",
		ProviderPreset: "opencode_go",
		ProtocolFamily: upstream.ProtocolFamilyOpenAICompatible,
		RoutingProfile: upstream.RoutingProfileOpenAIDefault,
	}}
	resp, err := handler.sendUpstreamRequestWithPath(original, target, []byte(`{"model":"glm-5.3"}`), "", nil)
	if err != nil {
		t.Fatalf("sendUpstreamRequestWithPath: %v", err)
	}
	defer resp.Body.Close()

	sessionID := received.Get(pkgupstream.OpenCodeSessionHeader)
	if sessionID == "" {
		t.Fatal("x-opencode-session was not sent")
	}
	if got := received.Get("x-opencode-client"); got != "cli" {
		t.Fatalf("x-opencode-client = %q, want cli", got)
	}
	if got := received.Get("User-Agent"); got != "opencode/latest/2.4.4/cli" {
		t.Fatalf("User-Agent = %q, want OpenCode's client identity", got)
	}
	for _, name := range []string{"x-opencode-session-id", "x-session-id", "x-session-affinity"} {
		if got := received.Get(name); got != sessionID {
			t.Fatalf("%s = %q, want %q", name, got, sessionID)
		}
	}
}

func TestSendUpstreamRequestLeavesOtherUpstreamsAlone(t *testing.T) {
	t.Parallel()

	var received http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	original := httptest.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", nil)
	handler := &Handler{transport: openCodeDialTransport(server)}
	target := &router.Target{Upstream: upstream.ResolvedUpstream{
		BaseURL:        "http://api.openai.com/v1",
		APIKey:         "sk-test",
		ProviderPreset: "openai",
		ProtocolFamily: upstream.ProtocolFamilyOpenAICompatible,
		RoutingProfile: upstream.RoutingProfileOpenAIDefault,
	}}
	resp, err := handler.sendUpstreamRequestWithPath(original, target, []byte(`{"model":"gpt-test"}`), "", nil)
	if err != nil {
		t.Fatalf("sendUpstreamRequestWithPath: %v", err)
	}
	defer resp.Body.Close()

	if got := received.Get(pkgupstream.OpenCodeSessionHeader); got != "" {
		t.Fatalf("x-opencode-session = %q, want none for a non-OpenCode upstream", got)
	}
}

func TestApplyResponsesServerChatHeadersDerivesOpenCodeSession(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodPost, "http://trajecta.local/v1/responses", nil)
	selection := &router.Selection{Target: &router.Target{Upstream: upstream.ResolvedUpstream{
		BaseURL:        "https://opencode.ai/inference/go/openai/v1",
		APIKey:         "oc_sk_test",
		ProviderPreset: "opencode_go",
		ProtocolFamily: upstream.ProtocolFamilyOpenAICompatible,
		RoutingProfile: upstream.RoutingProfileOpenAIDefault,
	}}}
	applyResponsesServerChatHeaders(req, selection, []byte(`{"model":"glm-5.3"}`))

	if got := req.Header.Get(pkgupstream.OpenCodeSessionHeader); got == "" {
		t.Fatal("x-opencode-session was not set on the local runtime's chat request")
	}
	if got := req.Header.Get("x-opencode-client"); got != "cli" {
		t.Fatalf("x-opencode-client = %q, want cli", got)
	}
}
