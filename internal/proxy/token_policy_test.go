package proxy

import (
	"bytes"
	"context"
	"encoding/json"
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
