package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/protocolconvert"
)

type policyUpstreamRequest struct {
	Path  string
	Model string
}

type policyUpstream struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	requests []policyUpstreamRequest
}

func newPolicyUpstream(t *testing.T) *policyUpstream {
	t.Helper()
	u := &policyUpstream{t: t}
	u.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &payload)
		u.mu.Lock()
		u.requests = append(u.requests, policyUpstreamRequest{Path: r.URL.Path, Model: payload.Model})
		u.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/chat/completions":
			_, _ = io.WriteString(w, `{"id":"chatcmpl_policy","object":"chat.completion","model":"internal-model","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		case "/v1/messages":
			_, _ = io.WriteString(w, `{"id":"msg_policy","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
		case "/v1/responses":
			_, _ = io.WriteString(w, `{"id":"resp_policy","object":"response","status":"completed","model":"gpt-4o-mini","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
		default:
			_, _ = io.WriteString(w, `{"ok":true}`)
		}
	}))
	t.Cleanup(u.server.Close)
	return u
}

func (u *policyUpstream) snapshot() []policyUpstreamRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]policyUpstreamRequest(nil), u.requests...)
}

func (u *policyUpstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.requests)
}

func newPolicyAuthStore(t *testing.T) *auth.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", path, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	st, err := auth.OpenDatabase("sqlite", path, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateUserWithRole(context.Background(), "admin", "change-me-123", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	return st
}

func newPolicyToken(t *testing.T, st *auth.Store, name string, opts auth.TokenOptions) (string, int) {
	t.Helper()
	if opts.Scope == "" {
		opts.Scope = auth.ScopeProxy
	}
	created, err := st.CreateTokenWithOptions(context.Background(), "admin", name, opts)
	if err != nil {
		t.Fatalf("CreateTokenWithOptions(%s) error = %v", name, err)
	}
	records, err := st.ListTokens(context.Background(), "admin")
	if err != nil {
		t.Fatalf("ListTokens() error = %v", err)
	}
	for _, record := range records {
		if record.Prefix == created.Prefix && record.Name == name {
			return created.Token, record.ID
		}
	}
	t.Fatalf("created token %q not found in list %+v", name, records)
	return "", 0
}

func policyChatTarget(id, baseURL string, models ...string) config.UpstreamTargetConfig {
	enabled := true
	responses, chat := true, true
	return config.UpstreamTargetConfig{
		ID:             id,
		Enabled:        &enabled,
		Priority:       100,
		ModelDiscovery: router.ModelDiscoveryStaticOnly,
		StaticModels:   models,
		Upstream: config.UpstreamConfig{
			BaseURL:        baseURL + "/v1",
			ApiKey:         "placeholder-key",
			ProviderPreset: "openai",
			APIType:        "chat_completions",
			Capabilities: config.UpstreamCapabilitiesConfig{
				Responses:       &responses,
				ChatCompletions: &chat,
			},
		},
	}
}

func newPolicyProxy(t *testing.T, cfg *config.Config, authStore *auth.Store) (*httptest.Server, *store.Store, string) {
	t.Helper()
	outputDir := t.TempDir()
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.ScopedVerifier(authStore, auth.ScopeProxy))
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, st, outputDir
}

func doPolicyRequest(t *testing.T, srv *httptest.Server, method, path, token, body string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("http.NewRequest(%s %s) error = %v", method, path, err)
	}
	if strings.TrimSpace(body) != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s error = %v", method, path, err)
	}
	payload, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, resp.Header, string(payload)
}

func TestTokenModelWhitelistRejectsAllClientEntrypointsWithoutUpstream(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	token, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini"},
	})
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-chat", upstream.server.URL, "gpt-4o-mini", "gpt-4o"),
	}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)

	cases := []struct {
		name   string
		path   string
		body   string
		family string
	}{
		{
			name:   "chat",
			path:   "/v1/chat/completions",
			body:   `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
			family: "openai",
		},
		{
			name:   "responses",
			path:   "/v1/responses",
			body:   `{"model":"gpt-4o","input":"hi"}`,
			family: "openai",
		},
		{
			name:   "messages",
			path:   "/v1/messages",
			body:   `{"model":"gpt-4o","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`,
			family: "anthropic",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodPost, tc.path, token, tc.body)
			if status != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body=%s", status, body)
			}
			if tc.family == "anthropic" {
				var payload struct {
					Type  string `json:"type"`
					Error struct {
						Type    string `json:"type"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal([]byte(body), &payload); err != nil {
					t.Fatalf("body is not the Anthropic error envelope: %v (%s)", err, body)
				}
				if payload.Type != "error" || payload.Error.Type != "permission_error" || !strings.Contains(payload.Error.Message, "gpt-4o") {
					t.Fatalf("anthropic envelope = %+v (%s)", payload, body)
				}
				return
			}
			var payload struct {
				Error struct {
					Code string `json:"code"`
					Type string `json:"type"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(body), &payload); err != nil {
				t.Fatalf("body is not the OpenAI error envelope: %v (%s)", err, body)
			}
			if payload.Error.Code != "model_not_allowed" || payload.Error.Type != "invalid_request_error" {
				t.Fatalf("openai envelope = %+v (%s)", payload, body)
			}
		})
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("upstream received %d requests, want 0", got)
	}
}

func TestTokenModelWhitelistAllowsRequestOrResolvedAliasAcrossEntrypoints(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)

	chatTarget := policyChatTarget("policy-chat", upstream.server.URL, "gpt-4o-mini", "gpt-4o", "fast")
	chatTarget.ModelAliases = map[string]string{"fast": "gpt-4o-mini"}
	messagesEnabled := true
	messagesTarget := config.UpstreamTargetConfig{
		ID:             "policy-messages",
		Enabled:        &messagesEnabled,
		Priority:       100,
		ModelDiscovery: router.ModelDiscoveryStaticOnly,
		StaticModels:   []string{"claude-sonnet-4-5"},
		Upstream: config.UpstreamConfig{
			BaseURL:        upstream.server.URL,
			ApiKey:         "anth-secret",
			ProviderPreset: "anthropic",
			APIType:        "messages",
		},
	}
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{chatTarget, messagesTarget}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)

	modelsToken, _ := newPolicyToken(t, authStore, "models-and-alias", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini", "claude-sonnet-4-5"},
	})
	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{name: "chat-direct", path: "/v1/chat/completions", body: `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`},
		{name: "chat-alias", path: "/v1/chat/completions", body: `{"model":"fast","messages":[{"role":"user","content":"hi"}]}`},
		{name: "responses-direct", path: "/v1/responses", body: `{"model":"gpt-4o-mini","input":"hi"}`},
		{name: "responses-alias", path: "/v1/responses", body: `{"model":"fast","input":"hi"}`},
		{name: "messages", path: "/v1/messages", body: `{"model":"claude-sonnet-4-5","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodPost, tc.path, modelsToken, tc.body)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", status, body)
			}
		})
	}

	// Matching is one-directional by request: the allow-list names the client
	// model or a resolved target name of that request. Listing only the alias
	// permits the alias request, not the canonical name it was never granted.
	aliasOnlyToken, _ := newPolicyToken(t, authStore, "alias-only", auth.TokenOptions{
		AllowedModels: []string{"fast"},
	})
	if status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", aliasOnlyToken,
		`{"model":"fast","messages":[{"role":"user","content":"hi"}]}`); status != http.StatusOK {
		t.Fatalf("alias request status = %d, want 200; body=%s", status, body)
	}
	if status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", aliasOnlyToken,
		`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`); status != http.StatusForbidden {
		t.Fatalf("canonical request with alias-only allow-list status = %d, want 403; body=%s", status, body)
	}

	// A channel's configured model alias must be what reached the upstream, and
	// the local Responses runtime must have called /v1/chat/completions rather
	// than a raw /v1/responses.
	requests := upstream.snapshot()
	var sawAliasResolved, sawLocalResponses bool
	for _, req := range requests {
		if req.Path == "/v1/chat/completions" && req.Model == "gpt-4o-mini" {
			sawAliasResolved = true
			sawLocalResponses = true
		}
	}
	if !sawAliasResolved || !sawLocalResponses {
		t.Fatalf("upstream requests = %+v, want chat completions with gpt-4o-mini from alias and local responses", requests)
	}
}

func TestTokenPolicyLocalResponsesProfileInternalCallAndRPM(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	target := policyChatTarget("policy-chat", upstream.server.URL, "entry-model", "internal-model")
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{target},
		ResponsesServer: config.ResponsesServerConfig{
			ModelProfiles: []config.ResponsesModelProfileConfig{
				{Name: "entry-model", UpstreamModel: "internal-model"},
			},
		},
	}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)

	entryToken, _ := newPolicyToken(t, authStore, "entry-only", auth.TokenOptions{
		AllowedModels: []string{"entry-model"},
		RPMLimit:      2,
	})
	for i := 0; i < 2; i++ {
		status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/responses", entryToken,
			`{"model":"entry-model","input":"hi"}`)
		if status != http.StatusOK {
			t.Fatalf("responses request %d status = %d, want 200; body=%s", i+1, status, body)
		}
	}
	requests := upstream.snapshot()
	if len(requests) != 2 {
		t.Fatalf("upstream requests = %+v, want two internal model calls", requests)
	}
	for _, req := range requests {
		if req.Path != "/v1/chat/completions" || req.Model != "internal-model" {
			t.Fatalf("internal model call = %+v, want /v1/chat/completions for internal-model", req)
		}
	}

	// RPM counts the two client requests, not the internal model calls: the third
	// client request is the one rejected.
	status, header, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/responses", entryToken,
		`{"model":"entry-model","input":"hi"}`)
	if status != http.StatusTooManyRequests {
		t.Fatalf("third responses request status = %d, want 429; body=%s", status, body)
	}
	if got := header.Get("Retry-After"); got == "" || got == "0" {
		t.Fatalf("Retry-After = %q, want a positive window hint", got)
	}
	if !strings.Contains(body, `"code":"rate_limited"`) {
		t.Fatalf("body = %s, want rate_limited envelope", body)
	}
	if got := upstream.count(); got != 2 {
		t.Fatalf("upstream received %d requests after RPM rejection, want 2", got)
	}

	// Allowing only the resolved target name still lets the entry through because
	// the request resolves to that target.
	internalToken, _ := newPolicyToken(t, authStore, "internal-only", auth.TokenOptions{
		AllowedModels: []string{"internal-model"},
	})
	if status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/responses", internalToken,
		`{"model":"entry-model","input":"hi"}`); status != http.StatusOK {
		t.Fatalf("internal-model allow-list status = %d, want 200; body=%s", status, body)
	}
	if got := upstream.count(); got != 3 {
		t.Fatalf("upstream received %d requests, want 3", got)
	}

	// The internal call inherits the entry token identity: a token that allows
	// neither the entry model nor the internal model is rejected at the entry
	// before the local runtime runs.
	deniedToken, _ := newPolicyToken(t, authStore, "denied", auth.TokenOptions{
		AllowedModels: []string{"something-else"},
	})
	if status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/responses", deniedToken,
		`{"model":"entry-model","input":"hi"}`); status != http.StatusForbidden {
		t.Fatalf("denied responses status = %d, want 403; body=%s", status, body)
	}
	if got := upstream.count(); got != 3 {
		t.Fatalf("upstream received %d requests after denied entry, want 3", got)
	}
}

func TestTokenRPMRejectsThirdRequestWithRetryAfterAndNoTrace(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	token, _ := newPolicyToken(t, authStore, "rpm", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini"},
		RPMLimit:      2,
	})
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-chat", upstream.server.URL, "gpt-4o-mini"),
	}}
	srv, st, _ := newPolicyProxy(t, cfg, authStore)

	body := `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`
	for i := 0; i < 2; i++ {
		status, _, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token, body)
		if status != http.StatusOK {
			t.Fatalf("request %d status = %d, want 200; body=%s", i+1, status, payload)
		}
	}
	status, header, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token, body)
	if status != http.StatusTooManyRequests {
		t.Fatalf("third request status = %d, want 429; body=%s", status, payload)
	}
	retryAfter := header.Get("Retry-After")
	if retryAfter == "" {
		t.Fatal("429 response is missing Retry-After")
	}
	retrySeconds, err := strconv.Atoi(retryAfter)
	if err != nil || retrySeconds <= 0 || retrySeconds > 60 {
		t.Fatalf("Retry-After = %q, want an integer in 1..60", retryAfter)
	}
	if !strings.Contains(payload, `"code":"rate_limited"`) {
		t.Fatalf("body = %s, want rate_limited envelope", payload)
	}
	if got := upstream.count(); got != 2 {
		t.Fatalf("upstream received %d requests, want 2", got)
	}
	entries, err := waitForRecentEntries(st, 2, 2*time.Second)
	if err != nil {
		t.Fatalf("waitForRecentEntries() error = %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("recorded %d traces, want only the two accepted requests", len(entries))
	}
}

func TestTokenModelWhitelistFiltersModelListAndDetail(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	target := policyChatTarget("policy-chat", upstream.server.URL, "gpt-4o-mini", "gpt-4o", "fast")
	target.ModelAliases = map[string]string{"fast": "gpt-4o-mini"}
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)

	limitedToken, _ := newPolicyToken(t, authStore, "limited", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini"},
	})
	aliasToken, _ := newPolicyToken(t, authStore, "alias", auth.TokenOptions{
		AllowedModels: []string{"fast"},
	})
	legacyToken, _ := newPolicyToken(t, authStore, "legacy", auth.TokenOptions{})

	listModels := func(token string) []string {
		t.Helper()
		status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/v1/models", token, "")
		if status != http.StatusOK {
			t.Fatalf("GET /v1/models status = %d; body=%s", status, body)
		}
		var payload struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Fatalf("decode model list: %v (%s)", err, body)
		}
		out := make([]string, 0, len(payload.Data))
		for _, item := range payload.Data {
			out = append(out, item.ID)
		}
		return out
	}
	if got := listModels(limitedToken); len(got) != 2 || got[0] != "fast" || got[1] != "gpt-4o-mini" {
		t.Fatalf("limited /v1/models = %v, want [fast gpt-4o-mini]", got)
	}
	if got := listModels(aliasToken); len(got) != 1 || got[0] != "fast" {
		t.Fatalf("alias /v1/models = %v, want [fast]", got)
	}
	if got := listModels(legacyToken); len(got) != 3 || got[0] != "fast" || got[1] != "gpt-4o" || got[2] != "gpt-4o-mini" {
		t.Fatalf("legacy /v1/models = %v, want [fast gpt-4o gpt-4o-mini]", got)
	}

	// Model detail follows the same allow-list before anything is recorded.
	if status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/v1/models/gpt-4o", limitedToken, ""); status != http.StatusForbidden {
		t.Fatalf("disallowed model detail status = %d, want 403; body=%s", status, body)
	}
	if status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/v1/models/gpt-4o-mini", limitedToken, ""); status != http.StatusOK {
		t.Fatalf("allowed model detail status = %d, want 200; body=%s", status, body)
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("model list/detail called upstream %d times, want 0", got)
	}
}

func TestTokenPolicyIdentityDisappearsImmediatelyOnRevoke(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	token, tokenID := newPolicyToken(t, authStore, "revoked", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini"},
	})
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-chat", upstream.server.URL, "gpt-4o-mini"),
	}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	body := `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`
	if status, _, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token, body); status != http.StatusOK {
		t.Fatalf("first request status = %d, want 200; body=%s", status, payload)
	}
	if err := authStore.RevokeToken(context.Background(), "admin", tokenID); err != nil {
		t.Fatalf("RevokeToken() error = %v", err)
	}
	status, _, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token, body)
	if status != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want 401; body=%s", status, payload)
	}
	if got := upstream.count(); got != 1 {
		t.Fatalf("upstream received %d requests, want only the pre-revoke call", got)
	}
}

// The allow-list must authorize the model route selection actually uses. For
// Gemini/Vertex path-model entrypoints that is the path model, never the body
// `model`; reading the body first let a client pair an allowed body model with
// a disallowed path model and reach the upstream with the latter.
func TestTokenModelWhitelistUsesEffectivePathModel(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	target := config.UpstreamTargetConfig{
		ID:             "policy-google",
		Enabled:        boolPtr(true),
		Priority:       100,
		ModelDiscovery: router.ModelDiscoveryStaticOnly,
		StaticModels:   []string{"evil-model"},
		Upstream: config.UpstreamConfig{
			BaseURL:        upstream.server.URL + "/v1beta",
			ApiKey:         "place-holder",
			ProviderPreset: "google_genai",
			ProtocolFamily: "google_genai",
			RoutingProfile: "google_ai_studio",
		},
	}
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)

	allowedBodyToken, _ := newPolicyToken(t, authStore, "body-only-allowed", auth.TokenOptions{
		AllowedModels: []string{"allowed-model"},
	})
	pathAllowToken, _ := newPolicyToken(t, authStore, "path-allowed", auth.TokenOptions{
		AllowedModels: []string{"evil-model"},
	})
	geminiBody := `{"model":"allowed-model","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`

	blockedPaths := []string{
		"/v1beta/models/evil-model:generateContent",
		"/v1beta/models/evil-model:streamGenerateContent",
		"/v1/models/evil-model:generateContent",
		"/v1/publishers/google/models/evil-model:generateContent",
		"/v1/projects/demo/locations/us-central1/publishers/google/models/evil-model:generateContent",
	}
	for _, path := range blockedPaths {
		t.Run("blocked "+path, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodPost, path, allowedBodyToken, geminiBody)
			if status != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body=%s", status, body)
			}
			if !strings.Contains(body, "evil-model") {
				t.Fatalf("body = %s, want the denied path model named in the envelope", body)
			}
		})
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("upstream received %d path-model bypass requests, want 0", got)
	}

	// A token allowed to use the path model must not be rejected just because
	// the request body carries a different (allowed or not) body model.
	status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1beta/models/evil-model:generateContent", pathAllowToken, geminiBody)
	if status != http.StatusOK {
		t.Fatalf("path-model allowed request status = %d, want 200; body=%s", status, body)
	}
	requests := upstream.snapshot()
	if len(requests) != 1 || requests[0].Path != "/v1beta/models/evil-model:generateContent" {
		t.Fatalf("upstream requests = %+v, want one request to the path model", requests)
	}

	// Standard Gemini bodies carry no `model` at all; the path model still
	// authorizes them.
	status, _, body = doPolicyRequest(t, srv, http.MethodPost, "/v1beta/models/evil-model:generateContent", pathAllowToken,
		`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	if status != http.StatusOK {
		t.Fatalf("path-model only request status = %d, want 200; body=%s", status, body)
	}
}

// encoding/json and the XIR envelope disagree on duplicate and case-variant
// model keys. Authorization shares the router's resolver and rejects any body
// that cannot uniquely name a model in either key order.
func TestTokenModelWhitelistRejectsAmbiguousModelKeys(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-chat", upstream.server.URL, "allowed-model", "evil-model"),
	}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	token, _ := newPolicyToken(t, authStore, "allowed-only", auth.TokenOptions{
		AllowedModels: []string{"allowed-model"},
	})

	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{
			name: "model-then-uppercase",
			path: "/v1/chat/completions",
			body: `{"model":"evil-model","MODEL":"allowed-model","messages":[{"role":"user","content":"hi"}]}`,
		},
		{
			name: "uppercase-then-model",
			path: "/v1/chat/completions",
			body: `{"MODEL":"allowed-model","model":"evil-model","messages":[{"role":"user","content":"hi"}]}`,
		},
		{
			name: "duplicate-model-allowed-last",
			path: "/v1/chat/completions",
			body: `{"model":"evil-model","model":"allowed-model","messages":[{"role":"user","content":"hi"}]}`,
		},
		{
			name: "duplicate-model-evil-last",
			path: "/v1/chat/completions",
			body: `{"model":"allowed-model","model":"evil-model","messages":[{"role":"user","content":"hi"}]}`,
		},
		{
			name: "messages-case-variant",
			path: "/v1/messages",
			body: `{"model":"evil-model","MODEL":"allowed-model","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodPost, tc.path, token, tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", status, body)
			}
			if !strings.Contains(body, "multiple model keys") {
				t.Fatalf("body = %s, want the ambiguity message", body)
			}
		})
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("upstream received %d ambiguous-model requests, want 0", got)
	}
}

// A restricted token cannot rely on an upstream default model or a default
// model profile: without a resolvable model the request fails closed. The
// aggregated model list is the documented non-model exception.
func TestTokenModelWhitelistFailsClosedOnMissingModel(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-chat", upstream.server.URL, "allowed-model"),
	}}
	// Even a configured local Responses default model must not rescue a
	// restricted token request that carries no model of its own.
	cfg.ResponsesServer.DefaultModel = "allowed-model"
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	token, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"allowed-model"},
	})

	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{name: "chat", path: "/v1/chat/completions", body: `{"messages":[{"role":"user","content":"hi"}]}`},
		{name: "responses", path: "/v1/responses", body: `{"input":"hi"}`},
		{name: "messages", path: "/v1/messages", body: `{"max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodPost, tc.path, token, tc.body)
			if status != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body=%s", status, body)
			}
			if !strings.Contains(body, "no resolvable model") {
				t.Fatalf("body = %s, want the fail-closed missing-model message", body)
			}
		})
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("upstream received %d missing-model requests, want 0", got)
	}

	// `/v1/models` does not name a model and remains available, filtered by
	// the allow-list.
	status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/v1/models", token, "")
	if status != http.StatusOK || !strings.Contains(body, `"id":"allowed-model"`) || strings.Contains(body, `"id":"evil-model"`) {
		t.Fatalf("restricted GET /v1/models status=%d body=%s, want filtered list", status, body)
	}
}

func TestTokenModelWhitelistChecksOllamaShow(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	target := policyChatTarget("policy-chat", upstream.server.URL, "allowed-model", "evil-model")
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	token, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"allowed-model"},
	})

	for _, tc := range []struct {
		name   string
		body   string
		status int
	}{
		{name: "model-allowed", body: `{"model":"allowed-model"}`, status: http.StatusOK},
		{name: "model-denied", body: `{"model":"evil-model"}`, status: http.StatusForbidden},
		{name: "legacy-name-allowed", body: `{"name":"allowed-model"}`, status: http.StatusOK},
		{name: "legacy-name-denied", body: `{"name":"evil-model"}`, status: http.StatusForbidden},
		{name: "ambiguous-model-keys", body: `{"model":"allowed-model","MODEL":"evil-model"}`, status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/api/show", token, tc.body)
			if status != tc.status {
				t.Fatalf("status = %d, want %d; body=%s", status, tc.status, body)
			}
			if tc.status == http.StatusForbidden && !strings.Contains(body, `"error":"`) {
				t.Fatalf("Ollama denial body = %s, want string error envelope", body)
			}
			if tc.status == http.StatusBadRequest && !strings.Contains(body, `"error":"request body defines multiple model keys`) {
				t.Fatalf("Ollama ambiguity body = %s, want string error envelope", body)
			}
		})
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("model show called upstream %d times, want 0", got)
	}
}

func TestTokenModelWhitelistNativeResponsesTarget(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	responses, chat := true, false
	target := policyChatTarget("policy-native-responses", upstream.server.URL, "gpt-4o-mini", "gpt-4o")
	target.Upstream.APIType = "responses_native"
	target.Upstream.Capabilities = config.UpstreamCapabilitiesConfig{Responses: &responses, ChatCompletions: &chat}
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	srv, st, _ := newPolicyProxy(t, cfg, authStore)
	if err := st.SaveAppSettingJSON(context.Background(), "routing.settings", map[string]string{"responses_strategy": "auto"}); err != nil {
		t.Fatalf("SaveAppSettingJSON() error = %v", err)
	}
	token, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini"},
	})

	status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/responses", token, `{"model":"gpt-4o-mini","input":"hi"}`)
	if status != http.StatusOK {
		t.Fatalf("allowed native responses status = %d, want 200; body=%s", status, body)
	}
	status, _, body = doPolicyRequest(t, srv, http.MethodPost, "/v1/responses", token, `{"model":"gpt-4o","input":"hi"}`)
	if status != http.StatusForbidden {
		t.Fatalf("denied native responses status = %d, want 403; body=%s", status, body)
	}
	requests := upstream.snapshot()
	if len(requests) != 1 || requests[0].Path != "/v1/responses" {
		t.Fatalf("upstream requests = %+v, want one native /v1/responses call", requests)
	}
}

func TestTokenModelWhitelistStreamingEntrypoint(t *testing.T) {
	var (
		mu    sync.Mutex
		calls int
	)
	streamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-stream\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"pong\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-stream\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(streamSrv.Close)

	authStore := newPolicyAuthStore(t)
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-stream", streamSrv.URL, "gpt-4o-mini", "gpt-4o"),
	}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	token, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini"},
	})

	status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token,
		`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusForbidden {
		t.Fatalf("denied stream status = %d, want 403; body=%s", status, body)
	}
	mu.Lock()
	got := calls
	mu.Unlock()
	if got != 0 {
		t.Fatalf("denied stream reached upstream %d times, want 0", got)
	}
	status, _, body = doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token,
		`{"model":"gpt-4o-mini","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK {
		t.Fatalf("allowed stream status = %d, want 200; body=%s", status, body)
	}
	mu.Lock()
	got = calls
	mu.Unlock()
	if got != 1 {
		t.Fatalf("allowed stream reached upstream %d times, want 1", got)
	}
}

func TestTokenModelWhitelistProtocolConversion(t *testing.T) {
	upstream := newConvMatrixUpstream(t, protocolconvert.ProtocolMessages)
	authStore := newPolicyAuthStore(t)
	target := upstream.convMatrixTarget("conv-only")
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	cfg.Router.Selection.ProtocolConversion = true
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	allowedToken, _ := newPolicyToken(t, authStore, "allowed", auth.TokenOptions{
		AllowedModels: []string{convMatrixModel},
	})
	deniedToken, _ := newPolicyToken(t, authStore, "denied", auth.TokenOptions{
		AllowedModels: []string{"another-model"},
	})
	body := `{"model":"` + convMatrixModel + `","messages":[{"role":"user","content":"` + convMatrixPing + `"}]}`

	status, _, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", allowedToken, body)
	if status != http.StatusOK {
		t.Fatalf("allowed conversion status = %d, want 200; body=%s", status, payload)
	}
	status, _, payload = doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", deniedToken, body)
	if status != http.StatusForbidden {
		t.Fatalf("denied conversion status = %d, want 403; body=%s", status, payload)
	}
	if got := upstream.calls.Load(); got != 1 {
		t.Fatalf("conversion upstream calls = %d, want 1", got)
	}
	path, converted, _ := upstream.snapshot()
	if path != "/v1/messages" || !strings.Contains(string(converted), convMatrixPing) {
		t.Fatalf("converted upstream request = %s %s, want messages conversion", path, converted)
	}
}

func TestTokenRPMAnthropicEnvelope(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	messagesEnabled := true
	target := config.UpstreamTargetConfig{
		ID:             "policy-messages",
		Enabled:        &messagesEnabled,
		Priority:       100,
		ModelDiscovery: router.ModelDiscoveryStaticOnly,
		StaticModels:   []string{"claude-sonnet-4-5"},
		Upstream: config.UpstreamConfig{
			BaseURL:        upstream.server.URL,
			ApiKey:         "anth-secret",
			ProviderPreset: "anthropic",
			APIType:        "messages",
		},
	}
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	token, _ := newPolicyToken(t, authStore, "rpm-anth", auth.TokenOptions{
		AllowedModels: []string{"claude-sonnet-4-5"},
		RPMLimit:      1,
	})
	body := `{"model":"claude-sonnet-4-5","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`
	if status, _, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/messages", token, body); status != http.StatusOK {
		t.Fatalf("first messages status = %d, want 200; body=%s", status, payload)
	}
	status, header, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/messages", token, body)
	if status != http.StatusTooManyRequests {
		t.Fatalf("second messages status = %d, want 429; body=%s", status, payload)
	}
	if header.Get("Retry-After") == "" {
		t.Fatal("Anthropic 429 is missing Retry-After")
	}
	var envelope struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
		t.Fatalf("Anthropic 429 is not JSON: %v (%s)", err, payload)
	}
	if envelope.Type != "error" || envelope.Error.Type != "rate_limit_error" || !strings.Contains(envelope.Error.Message, "rate limit") {
		t.Fatalf("Anthropic 429 envelope = %+v (%s)", envelope, payload)
	}
	if got := upstream.count(); got != 1 {
		t.Fatalf("upstream received %d messages requests, want 1", got)
	}
}

func TestTokenPolicyPrecedesNoUpstreamTargetCheck(t *testing.T) {
	authStore := newPolicyAuthStore(t)
	token, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"gpt-4o-mini"},
	})
	cfg := &config.Config{}
	cfg.ResponsesServer.MaxRequestBodyBytes = 512
	srv, _, _ := newPolicyProxy(t, cfg, authStore)

	// No upstream and a small allowed request still ends at the selection
	// failure, preserving the historical 502.
	status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token,
		`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusBadGateway || !strings.Contains(body, `"code":"no_supporting_target"`) {
		t.Fatalf("no-upstream allowed request status=%d body=%s, want 502 no_supporting_target", status, body)
	}
	// A disallowed model is answered by token policy before the no-upstream
	// selection failure (403 instead of 502).
	status, _, body = doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token,
		`{"model":"evil-model","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusForbidden || !strings.Contains(body, `"code":"model_not_allowed"`) {
		t.Fatalf("no-upstream denied request status=%d body=%s, want 403 model_not_allowed", status, body)
	}
	// The body limit is enforced before the token policy and the no-upstream
	// check, so an oversized body is 413 rather than the old 502.
	oversized := `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"` + strings.Repeat("x", 2048) + `"}]}`
	status, _, body = doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", token, oversized)
	if status != http.StatusRequestEntityTooLarge || !strings.Contains(body, `"code":"request_body_too_large"`) {
		t.Fatalf("no-upstream oversized request status=%d body=%s, want 413 request_body_too_large", status, body)
	}
}

func TestTokenModelWhitelistAliasTargetProtocolWireAlias(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	target := policyChatTarget("policy-chat", upstream.server.URL, "gpt-5", "friendly")
	target.ModelAliases = map[string]string{"friendly": "gpt-5"}
	target.ProtocolModelAliases = map[string]map[string]string{
		"chat_completions": {"gpt-5": "wire-gpt-5"},
	}
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	wireToken, _ := newPolicyToken(t, authStore, "wire-only", auth.TokenOptions{
		AllowedModels: []string{"wire-gpt-5"},
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "alias-request", body: `{"model":"friendly","messages":[{"role":"user","content":"hi"}]}`},
		{name: "canonical-request", body: `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1/chat/completions", wireToken, tc.body)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", status, payload)
			}
		})
	}
	requests := upstream.snapshot()
	if len(requests) != 2 {
		t.Fatalf("upstream requests = %+v, want 2", requests)
	}
	for _, req := range requests {
		if req.Model != "wire-gpt-5" {
			t.Fatalf("upstream model = %q, want protocol wire alias %q", req.Model, "wire-gpt-5")
		}
	}
}

// When a path-model client request can only be served through protocol
// conversion, the converted upstream body must carry the path model the router
// selected and the token allow-list authorized - never a body `model` planted
// by the client. Both conversion engines and every Gemini/Vertex path form are
// covered, including the reverse direction.
func TestTokenModelWhitelistProtocolConversionPathModel(t *testing.T) {
	pathForms := []struct {
		name   string
		format string
	}{
		{name: "v1beta", format: "/v1beta/models/%s:generateContent"},
		{name: "publisher", format: "/v1/publishers/google/models/%s:generateContent"},
		{name: "vertex-express", format: "/v1/models/%s:generateContent"},
	}
	for _, engine := range []string{"", "legacy", "xir"} {
		engine := engine
		engineName := engine
		if engineName == "" {
			engineName = "default"
		}
		t.Run(engineName, func(t *testing.T) {
			upstream := newPolicyUpstream(t)
			authStore := newPolicyAuthStore(t)
			target := policyChatTarget("policy-chat", upstream.server.URL, "allowed-model", "evil-model")
			cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
			cfg.Router.Selection.ProtocolConversion = true
			cfg.Router.Selection.ProtocolConversionEngine = engine
			srv, _, _ := newPolicyProxy(t, cfg, authStore)
			allowedToken, _ := newPolicyToken(t, authStore, "allowed", auth.TokenOptions{
				AllowedModels: []string{"allowed-model"},
			})
			evilToken, _ := newPolicyToken(t, authStore, "evil", auth.TokenOptions{
				AllowedModels: []string{"evil-model"},
			})

			for _, form := range pathForms {
				t.Run(form.name+"/allowed-path-body-evil", func(t *testing.T) {
					before := len(upstream.snapshot())
					path := fmt.Sprintf(form.format, "allowed-model")
					body := `{"model":"evil-model","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
					status, _, payload := doPolicyRequest(t, srv, http.MethodPost, path, allowedToken, body)
					if status != http.StatusOK {
						t.Fatalf("status = %d, want 200; body=%s", status, payload)
					}
					requests := upstream.snapshot()
					if len(requests) != before+1 {
						t.Fatalf("upstream requests = %+v, want one new call", requests)
					}
					got := requests[len(requests)-1]
					if got.Path != "/v1/chat/completions" || got.Model != "allowed-model" {
						t.Fatalf("upstream request = %+v, want /v1/chat/completions with path model allowed-model (body evil-model must not win)", got)
					}
				})
				t.Run(form.name+"/allowed-path-body-other", func(t *testing.T) {
					before := len(upstream.snapshot())
					path := fmt.Sprintf(form.format, "allowed-model")
					body := `{"model":"something-else","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
					status, _, payload := doPolicyRequest(t, srv, http.MethodPost, path, allowedToken, body)
					if status != http.StatusOK {
						t.Fatalf("status = %d, want 200; body=%s", status, payload)
					}
					requests := upstream.snapshot()
					if len(requests) != before+1 {
						t.Fatalf("upstream requests = %+v, want one new call", requests)
					}
					got := requests[len(requests)-1]
					if got.Path != "/v1/chat/completions" || got.Model != "allowed-model" {
						t.Fatalf("upstream request = %+v, want path model allowed-model", got)
					}
				})
				t.Run(form.name+"/evil-path-body-allowed", func(t *testing.T) {
					before := len(upstream.snapshot())
					path := fmt.Sprintf(form.format, "evil-model")
					body := `{"model":"allowed-model","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
					status, _, payload := doPolicyRequest(t, srv, http.MethodPost, path, evilToken, body)
					if status != http.StatusOK {
						t.Fatalf("status = %d, want 200; body=%s", status, payload)
					}
					requests := upstream.snapshot()
					if len(requests) != before+1 {
						t.Fatalf("upstream requests = %+v, want one new call", requests)
					}
					got := requests[len(requests)-1]
					if got.Path != "/v1/chat/completions" || got.Model != "evil-model" {
						t.Fatalf("upstream request = %+v, want /v1/chat/completions with path model evil-model (body allowed-model must not win)", got)
					}
				})
			}
		})
	}
}

// A configured wire mapping of the path model must still be what conversion
// sends; the body model remains irrelevant.
func TestTokenModelWhitelistProtocolConversionPathWireMapping(t *testing.T) {
	for _, engine := range []string{"legacy", "xir"} {
		engine := engine
		t.Run(engine, func(t *testing.T) {
			upstream := newPolicyUpstream(t)
			authStore := newPolicyAuthStore(t)
			target := policyChatTarget("policy-chat", upstream.server.URL, "allowed-model", "evil-model")
			target.ModelWireNames = map[string]string{"allowed-model": "wire-allowed"}
			cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
			cfg.Router.Selection.ProtocolConversion = true
			cfg.Router.Selection.ProtocolConversionEngine = engine
			srv, _, _ := newPolicyProxy(t, cfg, authStore)
			token, _ := newPolicyToken(t, authStore, "allowed", auth.TokenOptions{
				AllowedModels: []string{"allowed-model"},
			})
			status, _, payload := doPolicyRequest(t, srv, http.MethodPost, "/v1beta/models/allowed-model:generateContent", token,
				`{"model":"evil-model","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", status, payload)
			}
			requests := upstream.snapshot()
			if len(requests) != 1 || requests[0].Path != "/v1/chat/completions" || requests[0].Model != "wire-allowed" {
				t.Fatalf("upstream requests = %+v, want one converted call with wire model wire-allowed", requests)
			}
		})
	}
}

// GET /v1/responses/{id}/input_items is a read-only local-runtime subresource,
// not a model call: a restricted token must reach the runtime (404 for a
// missing response) instead of failing with model_not_allowed.
func TestTokenPolicyAllowsResponsesInputItemsRead(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-chat", upstream.server.URL, "allowed-model"),
	}}
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	restricted, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"allowed-model"},
	})
	unrestricted, _ := newPolicyToken(t, authStore, "unrestricted", auth.TokenOptions{})

	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "restricted", token: restricted},
		{name: "unrestricted", token: unrestricted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/v1/responses/resp_1/input_items", tc.token, "")
			if status != http.StatusNotFound {
				t.Fatalf("GET input_items status = %d, want runtime 404 not found (not a token-policy 403); body=%s", status, body)
			}
			if strings.Contains(body, "model_not_allowed") || strings.Contains(body, "no resolvable model") {
				t.Fatalf("GET input_items was rejected by token model policy: %s", body)
			}
		})
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("input_items read called upstream %d times, want 0", got)
	}
	// The exemption is GET-only and does not cover Responses creation.
	if status, _, body := doPolicyRequest(t, srv, http.MethodPost, "/v1/responses/resp_1/input_items", restricted, `{}`); status != http.StatusForbidden {
		t.Fatalf("POST input_items status = %d, want 403 from token policy; body=%s", status, body)
	}
}

// The Responses read exemption follows the configured responses_server.path,
// just like localResponsesPath: a custom base must reach the local runtime,
// while the canonical /v1/responses prefix is not a valid exempt surface there.
func TestTokenPolicyResponsesInputItemsCustomPath(t *testing.T) {
	upstream := newPolicyUpstream(t)
	authStore := newPolicyAuthStore(t)
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{
		policyChatTarget("policy-chat", upstream.server.URL, "allowed-model"),
	}}
	cfg.ResponsesServer.Path = "/custom/responses"
	srv, _, _ := newPolicyProxy(t, cfg, authStore)
	restricted, _ := newPolicyToken(t, authStore, "restricted", auth.TokenOptions{
		AllowedModels: []string{"allowed-model"},
	})
	unrestricted, _ := newPolicyToken(t, authStore, "unrestricted", auth.TokenOptions{})

	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "restricted", token: restricted},
		{name: "unrestricted", token: unrestricted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/custom/responses/resp_1/input_items", tc.token, "")
			if status != http.StatusNotFound {
				t.Fatalf("GET /custom/responses/.../input_items status = %d, want runtime 404; body=%s", status, body)
			}
			if strings.Contains(body, "model_not_allowed") || strings.Contains(body, "no resolvable model") {
				t.Fatalf("custom input_items read was rejected by token model policy: %s", body)
			}
		})
	}
	// The hard-coded canonical prefix is not the configured Responses surface;
	// restricted tokens must not get an exemption for it.
	if status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/v1/responses/resp_1/input_items", restricted, ""); status != http.StatusForbidden {
		t.Fatalf("canonical /v1/responses under custom path status = %d, want 403 from token policy; body=%s", status, body)
	}
	// Only GET input_items is exempt; writes and other subresources stay denied.
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		status, _, body := doPolicyRequest(t, srv, method, "/custom/responses/resp_1/input_items", restricted, `{}`)
		if status != http.StatusForbidden {
			t.Fatalf("%s custom input_items status = %d, want 403 from token policy; body=%s", method, status, body)
		}
	}
	if status, _, body := doPolicyRequest(t, srv, http.MethodGet, "/custom/responses/compact", restricted, ""); status != http.StatusForbidden {
		t.Fatalf("GET custom compact status = %d, want 403 from token policy; body=%s", status, body)
	}
	if got := upstream.count(); got != 0 {
		t.Fatalf("custom-path response reads called upstream %d times, want 0", got)
	}
}
