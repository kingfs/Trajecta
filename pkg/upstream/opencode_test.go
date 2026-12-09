package upstream

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/xir"
)

func TestIsOpenCodeGateway(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://opencode.ai/inference/openai/v1", true},
		{"https://opencode.ai/inference/go/openai/v1", true},
		{"https://opencode.ai/inference/go/anthropic", true},
		{"https://opencode.ai/zen/go/v1", true},
		{"https://api.opencode.ai/v1", true},
		{"https://opencode.ai.", true},
		{"https://example.com/v1", false},
		{"https://notopencode.ai/v1", false},
		{"", false},
		{"not a url", false},
	} {
		if got := IsOpenCodeGateway(tc.url); got != tc.want {
			t.Errorf("IsOpenCodeGateway(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestOpenCodeSessionIDKeepsClientSession(t *testing.T) {
	header := http.Header{}
	header.Set(OpenCodeSessionHeader, "ses_client_123")
	if got := OpenCodeSessionID(header, []byte(`{"model":"x"}`)); got != "ses_client_123" {
		t.Fatalf("OpenCodeSessionID = %q, want the client's own id", got)
	}
}

func TestOpenCodeSessionIDDerivesFromSessionHeader(t *testing.T) {
	first := http.Header{}
	first.Set("X-Session-Id", "conversation-1")
	second := http.Header{}
	second.Set("X-Session-Id", "conversation-1")
	other := http.Header{}
	other.Set("X-Session-Id", "conversation-2")

	id := OpenCodeSessionID(first, nil)
	if !strings.HasPrefix(id, openCodeSessionPrefix) {
		t.Fatalf("OpenCodeSessionID = %q, want the %q prefix", id, openCodeSessionPrefix)
	}
	if OpenCodeSessionID(second, nil) != id {
		t.Fatal("the same session signal must derive the same id")
	}
	if OpenCodeSessionID(other, nil) == id {
		t.Fatal("different session signals must derive different ids")
	}
	if strings.Contains(id, "conversation-1") {
		t.Fatalf("derived id %q leaks the raw session signal", id)
	}
}

func TestOpenCodeSessionIDFallsBackToBodyHash(t *testing.T) {
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"ping"}]}`)
	first := OpenCodeSessionID(nil, body)
	second := OpenCodeSessionID(http.Header{}, body)
	if first != second {
		t.Fatalf("identical stateless requests must share a session: %q != %q", first, second)
	}
	if !strings.HasPrefix(first, openCodeSessionPrefix) {
		t.Fatalf("OpenCodeSessionID = %q, want the %q prefix", first, openCodeSessionPrefix)
	}
	if OpenCodeSessionID(nil, []byte(`{"model":"other"}`)) == first {
		t.Fatal("different bodies must derive different ids")
	}
}

func TestApplyOpenCodeHeaders(t *testing.T) {
	header := http.Header{}
	ApplyOpenCodeHeaders(header, "https://opencode.ai/inference/go/openai/v1", []byte(`{"model":"glm-5.3"}`))
	if got := header.Get("User-Agent"); got != openCodeUserAgent {
		t.Errorf("User-Agent = %q, want %q", got, openCodeUserAgent)
	}
	if got := header.Get("x-opencode-client"); got != "cli" {
		t.Errorf("x-opencode-client = %q, want cli", got)
	}
	if got := header.Get("Accept"); got != "*/*" {
		t.Errorf("Accept = %q, want */*", got)
	}
	sessionID := header.Get(OpenCodeSessionHeader)
	if sessionID == "" {
		t.Fatal("x-opencode-session is empty")
	}
	for _, name := range []string{"x-opencode-session-id", "x-session-id", "x-session-affinity"} {
		if got := header.Get(name); got != sessionID {
			t.Errorf("%s = %q, want %q", name, got, sessionID)
		}
	}
}

func TestApplyOpenCodeHeadersKeepsClientValues(t *testing.T) {
	header := http.Header{}
	header.Set("User-Agent", "my-agent/1.0")
	header.Set("Accept", "text/event-stream")
	header.Set(OpenCodeSessionHeader, "ses_client")
	ApplyOpenCodeHeaders(header, "https://opencode.ai/inference/go/openai/v1", nil)
	if got := header.Get("User-Agent"); got != "my-agent/1.0" {
		t.Errorf("User-Agent = %q, want the client's value", got)
	}
	if got := header.Get("Accept"); got != "text/event-stream" {
		t.Errorf("Accept = %q, want the client's value", got)
	}
	if got := header.Get(OpenCodeSessionHeader); got != "ses_client" {
		t.Errorf("x-opencode-session = %q, want the client's value", got)
	}
}

func TestApplyOpenCodeHeadersIgnoresOtherHosts(t *testing.T) {
	header := http.Header{}
	ApplyOpenCodeHeaders(header, "https://api.openai.com/v1", []byte(`{}`))
	if len(header) != 0 {
		t.Fatalf("headers = %v, want none for a non-OpenCode upstream", header)
	}
}

func TestOpenCodePresets(t *testing.T) {
	for _, id := range []string{"opencode", "opencode_go"} {
		preset, ok := LookupPreset(id)
		if !ok {
			t.Fatalf("LookupPreset(%q) not found", id)
		}
		if preset.Kind != KindRelay {
			t.Errorf("%s Kind = %q, want %q", id, preset.Kind, KindRelay)
		}
		if preset.Auth.Mode != AuthModeAPIKey || preset.Auth.Header != "Authorization" || preset.Auth.Scheme != "Bearer" {
			t.Errorf("%s Auth = %+v, want bearer", id, preset.Auth)
		}
		if preset.Models.ListPath != "/models" {
			t.Errorf("%s Models.ListPath = %q, want /models", id, preset.Models.ListPath)
		}
		if preset.Headers["User-Agent"] != openCodeUserAgent {
			t.Errorf("%s User-Agent = %q, want %q", id, preset.Headers["User-Agent"], openCodeUserAgent)
		}
		if preset.Headers["x-opencode-client"] != "cli" {
			t.Errorf("%s x-opencode-client = %q, want cli", id, preset.Headers["x-opencode-client"])
		}
		for _, protocol := range []xir.Protocol{xir.ProtocolChatCompletions, xir.ProtocolResponses, xir.ProtocolMessages, xir.ProtocolGemini} {
			if preset.Endpoints[protocol] == "" {
				t.Errorf("%s has no %s endpoint", id, protocol)
			}
		}
	}

	goPreset, _ := LookupPreset("opencode_go")
	for protocol, want := range map[xir.Protocol]string{
		xir.ProtocolChatCompletions: "https://opencode.ai/inference/go/openai/v1",
		xir.ProtocolResponses:       "https://opencode.ai/inference/go/openai/v1",
		xir.ProtocolMessages:        "https://opencode.ai/inference/go/anthropic",
		xir.ProtocolGemini:          "https://opencode.ai/inference/go/google/v1beta",
	} {
		if got := goPreset.Endpoints[protocol]; got != want {
			t.Errorf("opencode_go %s endpoint = %q, want %q", protocol, got, want)
		}
	}

	zenPreset, _ := LookupPreset("opencode")
	for protocol, want := range map[xir.Protocol]string{
		xir.ProtocolChatCompletions: "https://opencode.ai/inference/openai/v1",
		xir.ProtocolResponses:       "https://opencode.ai/inference/openai/v1",
		xir.ProtocolMessages:        "https://opencode.ai/inference/anthropic",
		xir.ProtocolGemini:          "https://opencode.ai/inference/google/v1beta",
	} {
		if got := zenPreset.Endpoints[protocol]; got != want {
			t.Errorf("opencode %s endpoint = %q, want %q", protocol, got, want)
		}
	}
}

func TestOpenCodePresetAlias(t *testing.T) {
	hyphen, ok := LookupPreset("opencode-go")
	if !ok {
		t.Fatal(`LookupPreset("opencode-go") not found`)
	}
	underscore, ok := LookupPreset("opencode_go")
	if !ok {
		t.Fatal(`LookupPreset("opencode_go") not found`)
	}
	if hyphen.ID != underscore.ID {
		t.Fatalf("alias resolved to %q, want %q", hyphen.ID, underscore.ID)
	}
}

func TestOpenCodeSessionIDKeepsClientSessionIDHeader(t *testing.T) {
	header := http.Header{}
	header.Set("x-opencode-session-id", "ses_client_id")
	if got := OpenCodeSessionID(header, nil); got != "ses_client_id" {
		t.Fatalf("OpenCodeSessionID = %q, want the client's session id header", got)
	}
}
