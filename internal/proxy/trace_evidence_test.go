package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// traceEvidenceChatResponse is the smallest chat completion the usage sniffer
// accepts, so a recorded exchange always has a body to time.
const traceEvidenceChatResponse = `{"id":"chatcmpl-evidence","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// recordTraceEvidence runs one request through a handler and returns the parsed
// prelude of the cassette it recorded.
func recordTraceEvidence(t *testing.T, cfg *config.Config, path, body string) *recordfile.ParsedPrelude {
	t.Helper()
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true

	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	proxyServer := httptest.NewServer(handler)
	t.Cleanup(proxyServer.Close)

	req, err := http.NewRequest(http.MethodPost, proxyServer.URL+path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := proxyServer.Client().Do(req)
	if err != nil {
		t.Fatalf("client.Do() error = %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	recordPath := findRecordedHTTP(t, outputDir)
	parsed, err := waitForRecordedPrelude(recordPath, time.Second)
	if err != nil {
		t.Fatalf("waitForRecordedPrelude(%q) error = %v", recordPath, err)
	}
	return parsed
}

func chatEvidenceConfig(upstreamURL string) *config.Config {
	return &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			{
				ID:             "openai-primary",
				Enabled:        boolPtr(true),
				ModelDiscovery: router.ModelDiscoveryStaticOnly,
				StaticModels:   []string{"gpt-5", "gpt-5-2026-01-01", "abc"},
				ModelAliases:   map[string]string{"abc": "gpt-5-2026-01-01"},
				Upstream: config.UpstreamConfig{
					BaseURL:        upstreamURL + "/v1",
					ProviderPreset: "openai",
				},
			},
		},
	}
}

func newChatEvidenceUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, traceEvidenceChatResponse)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestTraceEvidencePlainPassThroughLedger pins the pass-through ledger: nothing
// was rewritten, so the ledger carries the byte counts and a digest and no
// transform entries, and the phase breakdown is measured.
func TestTraceEvidencePlainPassThroughLedger(t *testing.T) {
	upstream := newChatEvidenceUpstream(t)
	body := `{"model":"gpt-5","messages":[{"role":"user","content":"hello"}]}`

	parsed := recordTraceEvidence(t, chatEvidenceConfig(upstream.URL), "/v1/chat/completions", body)

	ledger := parsed.Header.Meta.Transform
	if ledger == nil {
		t.Fatal("transform ledger missing from the prelude")
	}
	if ledger.Alias != nil || ledger.Protocol != nil || ledger.Mask != nil {
		t.Fatalf("pass-through ledger = %+v, want no transform entries", ledger)
	}
	if ledger.StreamOptionsInjected {
		t.Fatal("stream_options_injected = true, want false")
	}
	if ledger.ClientBytes != len(body) || ledger.WireBytes != len(body) {
		t.Fatalf("lengths = %d/%d, want %d/%d", ledger.ClientBytes, ledger.WireBytes, len(body), len(body))
	}
	if want := sha256Hex([]byte(body)); ledger.WireSHA256 != want {
		t.Fatalf("wire_sha256 = %q, want %q", ledger.WireSHA256, want)
	}

	phase := parsed.Header.Meta.PhaseTimings
	if phase == nil {
		t.Fatal("phase_timings missing from the prelude")
	}
	if phase.FirstByteMs == nil || *phase.FirstByteMs != parsed.Header.Meta.TTFTMs {
		t.Fatalf("first_byte_ms = %v, want ttft_ms %d", phase.FirstByteMs, parsed.Header.Meta.TTFTMs)
	}
	if phase.UpstreamMs == nil {
		t.Fatal("upstream_ms missing, want the dispatch-to-first-byte phase")
	}
	if phase.StreamMs == nil || *phase.StreamMs != 0 {
		t.Fatalf("stream_ms = %v, want 0 for a non-streamed response", phase.StreamMs)
	}
	// No pre-selection limiter is configured, so there was no queue and the
	// phase must be omitted rather than reported as 0 ms.
	if phase.QueueMs != nil {
		t.Fatalf("queue_ms = %v, want omitted without a limiter", *phase.QueueMs)
	}
	if phase.RouteMs == nil {
		t.Fatal("route_ms missing, want the selection phase")
	}
}

// TestTraceEvidenceAliasLedger pins the alias entry: from is the requested
// model, to is the wire model, and the cassette still records the post-alias
// body rather than the client's original.
func TestTraceEvidenceAliasLedger(t *testing.T) {
	upstream := newChatEvidenceUpstream(t)
	body := `{"model":"abc","messages":[{"role":"user","content":"hello"}]}`

	parsed := recordTraceEvidence(t, chatEvidenceConfig(upstream.URL), "/v1/chat/completions", body)

	ledger := parsed.Header.Meta.Transform
	if ledger == nil || ledger.Alias == nil {
		t.Fatalf("transform.alias missing: %+v", ledger)
	}
	if ledger.Alias.From != "abc" || ledger.Alias.To != "gpt-5-2026-01-01" {
		t.Fatalf("alias = %+v, want abc -> gpt-5-2026-01-01", ledger.Alias)
	}
	if ledger.ClientBytes != len(body) {
		t.Fatalf("client_bytes = %d, want the client's original length %d", ledger.ClientBytes, len(body))
	}
	if parsed.Header.Meta.Model != "gpt-5-2026-01-01" {
		t.Fatalf("recorded model = %q, want the wire model", parsed.Header.Meta.Model)
	}
}

// TestTraceEvidenceMaskLedger pins the mask entry: rule names and a count, the
// same-length stand-in on the wire, and the client body in the cassette.
func TestTraceEvidenceMaskLedger(t *testing.T) {
	upstream := newChatEvidenceUpstream(t)
	body := `{"model":"gpt-5","messages":[{"role":"user","content":"key ` + testOpenAIProjectKey + `"}]}`

	cfg := chatEvidenceConfig(upstream.URL)
	cfg.SecretMasking.Enabled = true

	parsed := recordTraceEvidence(t, cfg, "/v1/chat/completions", body)

	ledger := parsed.Header.Meta.Transform
	if ledger == nil || ledger.Mask == nil {
		t.Fatalf("transform.mask missing: %+v", ledger)
	}
	if ledger.Mask.Count < 1 {
		t.Fatalf("mask.count = %d, want at least 1", ledger.Mask.Count)
	}
	found := false
	for _, rule := range ledger.Mask.Rules {
		if rule == "openai.project_key" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mask.rules = %v, want openai.project_key", ledger.Mask.Rules)
	}
	// The stand-in is the same length as the value it replaces, so the wire body
	// is the same size as the client body while the digest differs.
	if ledger.WireBytes != ledger.ClientBytes {
		t.Fatalf("wire_bytes = %d, want %d (equal-length stand-in)", ledger.WireBytes, ledger.ClientBytes)
	}
	if ledger.WireSHA256 == sha256Hex([]byte(body)) {
		t.Fatal("wire_sha256 equals the client digest; the wire body was not the masked one")
	}
	// The cassette keeps the client exchange verbatim: the recorded request body
	// is the client body, not the masked wire body.
	if parsed.Header.Layout.ReqBodyLen != int64(len(body)) {
		t.Fatalf("recorded request body = %d bytes, want the client body %d", parsed.Header.Layout.ReqBodyLen, len(body))
	}
}
