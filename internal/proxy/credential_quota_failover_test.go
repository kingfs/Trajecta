package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
)

// TestCredentialPoolFailsOverOnOpenRouterQuota pins the end-to-end contract:
// the provider plugin decides that a 402 is a spent key, the proxy retries the
// same request on the next key without showing the client an error, and later
// requests skip the rested key instead of colliding with it again.
func TestCredentialPoolFailsOverOnOpenRouterQuota(t *testing.T) {
	var (
		mu  sync.Mutex
		seq []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		seq = append(seq, key)
		mu.Unlock()
		switch key {
		case "Bearer sk-one":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"This request would exceed your available credits.","metadata":{"limit_source":"openrouter_credits","remedy_hint":"Add credits"}}}`))
		case "Bearer sk-two":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		default:
			t.Errorf("unexpected authorization header %q", key)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(upstream.Close)

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	enabled := true
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{{
			ID:             "openrouter-main",
			Enabled:        &enabled,
			Priority:       100,
			ModelDiscovery: router.ModelDiscoveryStaticOnly,
			StaticModels:   []string{"shared"},
			Upstream: config.UpstreamConfig{
				BaseURL:        upstream.URL + "/api/v1",
				ApiKey:         "sk-primary",
				ProviderPreset: "openrouter",
				APIType:        "chat_completions",
			},
			Credentials: []config.CredentialConfig{
				{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
				{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
			},
		}},
	}
	cfg.Debug.OutputDir = t.TempDir()
	cfg.Debug.MaskKey = true
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	proxySrv := newStubProxyServer(t, handler)

	request := func() *http.Response {
		t.Helper()
		resp, err := http.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
			strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			t.Fatalf("POST /v1/chat/completions error = %v", err)
		}
		return resp
	}

	resp := request()
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first response status = %d, body = %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("first response body = %s, want the backup key's success", body)
	}

	mu.Lock()
	firstSeq := append([]string(nil), seq...)
	mu.Unlock()
	if len(firstSeq) != 2 || firstSeq[0] != "Bearer sk-one" || firstSeq[1] != "Bearer sk-two" {
		t.Fatalf("first request keys = %v, want [sk-one sk-two]", firstSeq)
	}

	// The next request must skip the spent key completely: no wasted 402.
	seq = nil
	resp = request()
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second response status = %d, body = %s", resp.StatusCode, body)
	}
	mu.Lock()
	secondSeq := append([]string(nil), seq...)
	mu.Unlock()
	if len(secondSeq) != 1 || secondSeq[0] != "Bearer sk-two" {
		t.Fatalf("second request keys = %v, want only the active backup key", secondSeq)
	}

	// The runtime queue must expose the first key as cooling and the second as
	// the planted active key for the Monitor.
	statuses := handler.router.CredentialRuntimeStatuses()
	byCredential := map[string]router.CredentialRuntimeStatus{}
	for _, status := range statuses {
		byCredential[status.CredentialID] = status
	}
	if !byCredential["default"].RestUntil.After(time.Now()) || byCredential["default"].RestReason == "" {
		t.Fatalf("rested key status = %+v, want an active cooldown and reason", byCredential["default"])
	}
	if !byCredential["backup"].Active || !byCredential["backup"].RestUntil.IsZero() {
		t.Fatalf("backup key status = %+v, want active without a cooldown", byCredential["backup"])
	}
}

// TestCredentialPoolDoesNotTreatOpenRouterInFlightBudgetAsSpent pins the plugin
// override: an in-flight spending-budget 402 is transient (the key may still
// have credits), so it must not put the key into a quota cooldown even though
// the generic 402 default would.
func TestCredentialPoolDoesNotTreatOpenRouterInFlightBudgetAsSpent(t *testing.T) {
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"code":402,"message":"wait for in-flight requests","metadata":{"reason":"in_flight_budget_exhausted","limit_source":"openrouter_in_flight_budget"}}}`))
	}))
	t.Cleanup(upstream.Close)

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{{
		ID:             "openrouter-main",
		Enabled:        &enabled,
		ModelDiscovery: router.ModelDiscoveryStaticOnly,
		StaticModels:   []string{"shared"},
		Upstream: config.UpstreamConfig{
			BaseURL:        upstream.URL + "/api/v1",
			ProviderPreset: "openrouter",
			APIType:        "chat_completions",
		},
		Credentials: []config.CredentialConfig{
			{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
			{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
		},
	}}}
	cfg.Debug.OutputDir = t.TempDir()
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	proxySrv := newStubProxyServer(t, handler)
	resp, err := http.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("POST error = %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if calls == 0 {
		t.Fatal("upstream was never called")
	}
	for _, status := range handler.router.CredentialRuntimeStatuses() {
		if !status.RestUntil.IsZero() {
			t.Fatalf("in-flight budget put %q into quota cooldown: %+v", status.CredentialID, status)
		}
	}
}

// TestCredentialPoolAllKeysQuotaAnswers429 pins the exhausted-pool contract on
// the request that spends the last key: both keys are cooled in one round, the
// client gets the retryable 429 code with a hint instead of a generic 502, and
// the next request fails fast without contacting the upstream again.
func TestCredentialPoolAllKeysQuotaAnswers429(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		calls = append(calls, key)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"code":402,"message":"Insufficient credits.","metadata":{"limit_source":"openrouter_credits","resets_at":"2030-01-02T03:04:05Z"}}}`))
	}))
	t.Cleanup(upstream.Close)

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{{
		ID:             "openrouter-main",
		Enabled:        &enabled,
		ModelDiscovery: router.ModelDiscoveryStaticOnly,
		StaticModels:   []string{"shared"},
		Upstream: config.UpstreamConfig{
			BaseURL:        upstream.URL + "/api/v1",
			ProviderPreset: "openrouter",
			APIType:        "chat_completions",
		},
		Credentials: []config.CredentialConfig{
			{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
			{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
		},
	}}}
	cfg.Debug.OutputDir = t.TempDir()
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	proxySrv := newStubProxyServer(t, handler)

	post := func() (*http.Response, string) {
		t.Helper()
		resp, err := http.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
			strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			t.Fatalf("POST /v1/chat/completions error = %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(body)
	}

	resp, body := post()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("first status = %d, body = %s, want 429", resp.StatusCode, body)
	}
	if !strings.Contains(body, "all_credentials_quota_exhausted") {
		t.Fatalf("first body = %s, want all_credentials_quota_exhausted", body)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("first response carries no Retry-After header")
	}
	mu.Lock()
	firstCalls := append([]string(nil), calls...)
	mu.Unlock()
	if len(firstCalls) != 2 || firstCalls[0] != "Bearer sk-one" || firstCalls[1] != "Bearer sk-two" {
		t.Fatalf("first request upstream calls = %v, want one attempt per key", firstCalls)
	}

	resp, body = post()
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "all_credentials_quota_exhausted") {
		t.Fatalf("second status = %d, body = %s, want fast 429 all_credentials_quota_exhausted", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != len(firstCalls) {
		t.Fatalf("second request contacted upstream again: %v", calls)
	}
}

// TestCredentialPoolFailsOverOnOpenCodeGoUsageLimit pins the other prioritized
// provider hook end to end: a 429 carrying GoUsageLimitError cools the current
// key with the reset hint parsed from the message, and the same request
// succeeds on the next key without the client seeing the 429.
func TestCredentialPoolFailsOverOnOpenCodeGoUsageLimit(t *testing.T) {
	var (
		mu  sync.Mutex
		seq []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		seq = append(seq, key)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch key {
		case "Bearer sk-one":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"type":"GoUsageLimitError","message":"5 hour limit reached. Resets in 2hr 15min."},"metadata":{"limitName":"5 hour"}}`))
		case "Bearer sk-two":
			_, _ = w.Write([]byte(`{"id":"chatcmpl-go","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		default:
			t.Errorf("unexpected authorization header %q", key)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(upstream.Close)

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{{
		ID:             "opencode-go-main",
		Enabled:        &enabled,
		ModelDiscovery: router.ModelDiscoveryStaticOnly,
		StaticModels:   []string{"shared"},
		Upstream: config.UpstreamConfig{
			BaseURL:        upstream.URL + "/inference/go/openai/v1",
			ProviderPreset: "opencode_go",
			APIType:        "chat_completions",
		},
		Credentials: []config.CredentialConfig{
			{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
			{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
		},
	}}}
	cfg.Debug.OutputDir = t.TempDir()
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	proxySrv := newStubProxyServer(t, handler)

	post := func() (*http.Response, string) {
		t.Helper()
		resp, err := http.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
			strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			t.Fatalf("POST /v1/chat/completions error = %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(body)
	}

	resp, body := post()
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"ok"`) {
		t.Fatalf("first status = %d, body = %s, want backup key success", resp.StatusCode, body)
	}
	mu.Lock()
	firstSeq := append([]string(nil), seq...)
	mu.Unlock()
	if len(firstSeq) != 2 || firstSeq[0] != "Bearer sk-one" || firstSeq[1] != "Bearer sk-two" {
		t.Fatalf("first request keys = %v, want [sk-one sk-two]", firstSeq)
	}
	byCredential := map[string]router.CredentialRuntimeStatus{}
	for _, status := range handler.router.CredentialRuntimeStatuses() {
		byCredential[status.CredentialID] = status
	}
	rested := byCredential["default"]
	if rested.RestReason != "OpenCode Go 5-hour usage limit reached" {
		t.Fatalf("rested reason = %q, want the 5-hour limit reason", rested.RestReason)
	}
	remaining := time.Until(rested.RestUntil)
	if remaining < 2*time.Hour || remaining > 2*time.Hour+20*time.Minute {
		t.Fatalf("rest remaining = %v, want about 2h15m parsed from the message", remaining)
	}
	if !byCredential["backup"].Active {
		t.Fatalf("backup status = %+v, want active", byCredential["backup"])
	}

	mu.Lock()
	seq = nil
	mu.Unlock()
	resp, body = post()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second status = %d, body = %s, want 200", resp.StatusCode, body)
	}
	mu.Lock()
	secondSeq := append([]string(nil), seq...)
	mu.Unlock()
	if len(secondSeq) != 1 || secondSeq[0] != "Bearer sk-two" {
		t.Fatalf("second request keys = %v, want only the active backup key", secondSeq)
	}
}

// TestCredentialPoolFailsOverInsideLocalResponsesRuntime pins the local
// Responses path: its internal Chat Completions call classifies the provider
// failure, cools the spent key, and retries on the next key without exposing
// the intermediate 402 to the Responses client.
func TestCredentialPoolFailsOverInsideLocalResponsesRuntime(t *testing.T) {
	var (
		mu  sync.Mutex
		seq []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		seq = append(seq, key)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch key {
		case "Bearer sk-one":
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"Insufficient credits.","metadata":{"limit_source":"openrouter_credits"}}}`))
		case "Bearer sk-two":
			_, _ = w.Write([]byte(`{"id":"chatcmpl-local","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		default:
			t.Errorf("unexpected authorization header %q", key)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(upstream.Close)

	enabled := true
	target := entrypointTestTarget("openrouter-local", 100, upstream.URL+"/api/v1", "chat_completions", "shared")
	target.Upstream.ProviderPreset = "openrouter"
	target.Upstream.Capabilities = config.UpstreamCapabilitiesConfig{
		Responses:       &enabled,
		ChatCompletions: &enabled,
	}
	target.Credentials = []config.CredentialConfig{
		{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
		{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
	}
	proxySrv := entrypointTestProxy(t, target)

	status, body := postEntrypoint(t, proxySrv, "/v1/responses", `{"model":"shared","input":"hi"}`)
	if status != http.StatusOK {
		t.Fatalf("first status = %d, body = %s, want 200 from the local Responses runtime", status, body)
	}
	if !strings.Contains(body, `"object":"response"`) || !strings.Contains(body, "pong") {
		t.Fatalf("first body = %s, want a Responses payload containing the backup key's answer", body)
	}
	mu.Lock()
	firstSeq := append([]string(nil), seq...)
	mu.Unlock()
	if len(firstSeq) != 2 || firstSeq[0] != "Bearer sk-one" || firstSeq[1] != "Bearer sk-two" {
		t.Fatalf("first request keys = %v, want [sk-one sk-two] across the local runtime retry", firstSeq)
	}

	mu.Lock()
	seq = nil
	mu.Unlock()
	status, body = postEntrypoint(t, proxySrv, "/v1/responses", `{"model":"shared","input":"hi again"}`)
	if status != http.StatusOK {
		t.Fatalf("second status = %d, body = %s, want 200", status, body)
	}
	mu.Lock()
	secondSeq := append([]string(nil), seq...)
	mu.Unlock()
	if len(secondSeq) != 1 || secondSeq[0] != "Bearer sk-two" {
		t.Fatalf("second request keys = %v, want only the active backup key", secondSeq)
	}
}

func newCredentialProxyForTargets(t *testing.T, targets ...config.UpstreamTargetConfig) (*httptest.Server, *Handler) {
	t.Helper()
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.Config{Upstreams: targets}
	cfg.Router.Selection.Policy = router.PolicyFirstAvailable
	cfg.Debug.OutputDir = t.TempDir()
	cfg.Debug.MaskKey = true
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	return newStubProxyServer(t, handler), handler
}

func openRouterCredentialTarget(id string, priority int, baseURL string) config.UpstreamTargetConfig {
	enabled := true
	target := entrypointTestTarget(id, priority, baseURL, "chat_completions", "shared")
	target.Upstream.ProviderPreset = "openrouter"
	target.Credentials = []config.CredentialConfig{
		{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
		{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
	}
	return target
}

func TestCredentialPoolLocalResponsesAllQuotaAnswers429(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"code":402,"message":"Insufficient credits.","metadata":{"limit_source":"openrouter_credits","resets_at":"2030-01-02T03:04:05Z"}}}`))
	}))
	t.Cleanup(upstream.Close)

	enabled := true
	target := openRouterCredentialTarget("openrouter-local", 100, upstream.URL+"/api/v1")
	target.Upstream.Capabilities = config.UpstreamCapabilitiesConfig{
		Responses:       &enabled,
		ChatCompletions: &enabled,
	}
	proxySrv := entrypointTestProxy(t, target)

	post := func() (*http.Response, string) {
		t.Helper()
		resp, err := http.Post(proxySrv.URL+"/v1/responses", "application/json",
			strings.NewReader(`{"model":"shared","input":"hi"}`))
		if err != nil {
			t.Fatalf("POST /v1/responses error = %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(body)
	}

	resp, body := post()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("first status = %d, body = %s, want 429", resp.StatusCode, body)
	}
	if !strings.Contains(body, "all_credentials_quota_exhausted") {
		t.Fatalf("first body = %s, want all_credentials_quota_exhausted", body)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("first response carries no Retry-After header")
	}
	mu.Lock()
	firstCalls := append([]string(nil), calls...)
	mu.Unlock()
	if len(firstCalls) != 2 || firstCalls[0] != "Bearer sk-one" || firstCalls[1] != "Bearer sk-two" {
		t.Fatalf("first request upstream calls = %v, want one attempt per key", firstCalls)
	}

	resp, body = post()
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "all_credentials_quota_exhausted") {
		t.Fatalf("second status = %d, body = %s, want fast 429 all_credentials_quota_exhausted", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != len(firstCalls) {
		t.Fatalf("second request contacted upstream again: %v", calls)
	}
}

func TestCredentialPoolLocalResponsesTriesEveryKeyInRound(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		calls = append(calls, key)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if key != "Bearer sk-three" {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"Insufficient credits.","metadata":{"limit_source":"openrouter_credits"}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"chatcmpl-third","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"third key worked"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(upstream.Close)

	enabled := true
	target := openRouterCredentialTarget("openrouter-local", 100, upstream.URL+"/api/v1")
	target.Upstream.Capabilities = config.UpstreamCapabilitiesConfig{
		Responses:       &enabled,
		ChatCompletions: &enabled,
	}
	target.Credentials = append(target.Credentials, config.CredentialConfig{ID: "third", ApiKey: "sk-three", Enabled: &enabled})
	proxySrv := entrypointTestProxy(t, target)

	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequest(http.MethodPost, proxySrv.URL+"/v1/responses",
		strings.NewReader(`{"model":"shared","input":"hi"}`))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /v1/responses error = %v (three-key round must not sleep between quota failures)", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "third key worked") {
		t.Fatalf("status = %d, body = %s, want the third key success", resp.StatusCode, body)
	}
	mu.Lock()
	gotCalls := append([]string(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 3 || gotCalls[0] != "Bearer sk-one" || gotCalls[1] != "Bearer sk-two" || gotCalls[2] != "Bearer sk-three" {
		t.Fatalf("upstream calls = %v, want all three keys in one round", gotCalls)
	}
}

func TestCredentialPoolMixedQuotaAndTransientRetriesHealthyChannel(t *testing.T) {
	var (
		mu     sync.Mutex
		aCalls int
		bCalls int
	)
	aUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		aCalls++
		call := aCalls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if call == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"temporary upstream failure"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"chatcmpl-recovered","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(aUpstream.Close)
	bUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		bCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"type":"GoUsageLimitError","message":"5 hour limit reached. Resets in 2hr 15min."},"metadata":{"limitName":"5 hour"}}`))
	}))
	t.Cleanup(bUpstream.Close)

	enabled := true
	healthy := entrypointTestTarget("transient", 200, aUpstream.URL+"/v1", "chat_completions", "shared")
	healthy.Upstream.ProviderPreset = "openai"
	quotaPool := entrypointTestTarget("quota-pool", 100, bUpstream.URL+"/inference/go/openai/v1", "chat_completions", "shared")
	quotaPool.Upstream.ProviderPreset = "opencode_go"
	quotaPool.Credentials = []config.CredentialConfig{
		{ID: "default", ApiKey: "sk-b1", Enabled: &enabled},
		{ID: "backup", ApiKey: "sk-b2", Enabled: &enabled},
	}
	proxySrv := entrypointTestProxy(t, healthy, quotaPool)

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("POST /v1/chat/completions error = %v (mixed quota/transient round must keep retrying the transient channel)", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "recovered") {
		t.Fatalf("status = %d, body = %s, want healthy channel retry success", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if aCalls != 2 || bCalls != 2 {
		t.Fatalf("upstream calls = healthy %d, quota %d, want healthy retried once per pool key attempted once", aCalls, bCalls)
	}
}

func TestCredentialPoolMixedQuotaAndTransientRetriesWhenQuotaIsNonTransient(t *testing.T) {
	var (
		mu     sync.Mutex
		aCalls int
		bCalls int
	)
	aUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		aCalls++
		call := aCalls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if call == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"temporary upstream failure"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"chatcmpl-recovered","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(aUpstream.Close)
	bUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		bCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"code":402,"message":"Insufficient credits.","metadata":{"limit_source":"openrouter_credits"}}}`))
	}))
	t.Cleanup(bUpstream.Close)

	healthy := entrypointTestTarget("transient", 200, aUpstream.URL+"/v1", "chat_completions", "shared")
	healthy.Upstream.ProviderPreset = "openai"
	quotaPool := openRouterCredentialTarget("quota-pool", 100, bUpstream.URL+"/api/v1")
	proxySrv := entrypointTestProxy(t, healthy, quotaPool)

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("POST /v1/chat/completions error = %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "recovered") {
		t.Fatalf("status = %d, body = %s, want healthy channel retry success", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if aCalls != 2 || bCalls != 2 {
		t.Fatalf("upstream calls = healthy %d, quota %d, want healthy retried once per pool key attempted once", aCalls, bCalls)
	}
}

func TestCredentialPoolFailsOverOnOpenRouter403Credits(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		calls = append(calls, key)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if key == "Bearer sk-one" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"message":"Insufficient credits.","metadata":{"reason":"insufficient_credits","limit_source":"openrouter_credits"}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"chatcmpl-403","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(upstream.Close)

	proxySrv, handler := newCredentialProxyForTargets(t, openRouterCredentialTarget("openrouter-main", 100, upstream.URL+"/api/v1"))
	resp, err := http.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("POST error = %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("status = %d, body = %s, want backup success after 403 credits", resp.StatusCode, body)
	}
	mu.Lock()
	gotCalls := append([]string(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 || gotCalls[0] != "Bearer sk-one" || gotCalls[1] != "Bearer sk-two" {
		t.Fatalf("upstream calls = %v, want [sk-one sk-two]", gotCalls)
	}
	byCredential := map[string]router.CredentialRuntimeStatus{}
	for _, status := range handler.router.CredentialRuntimeStatuses() {
		byCredential[status.CredentialID] = status
	}
	if !byCredential["default"].RestUntil.After(time.Now()) {
		t.Fatalf("403 credits did not cool the key: %+v", byCredential["default"])
	}
}

func TestCredentialPoolClassifiesLongErrorBody(t *testing.T) {
	longMessage := strings.Repeat("x", 9000)
	var (
		mu    sync.Mutex
		calls []string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		calls = append(calls, key)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if key == "Bearer sk-one" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"` + longMessage + `","metadata":{"limit_source":"openrouter_in_flight_budget","retry_after_seconds":1}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"chatcmpl-long","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(upstream.Close)

	proxySrv, handler := newCredentialProxyForTargets(t, openRouterCredentialTarget("openrouter-long", 100, upstream.URL+"/api/v1"))
	resp, err := http.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("POST error = %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("status = %d, body = %s, want backup success", resp.StatusCode, body)
	}
	mu.Lock()
	gotCalls := append([]string(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 || gotCalls[0] != "Bearer sk-one" || gotCalls[1] != "Bearer sk-two" {
		t.Fatalf("upstream calls = %v, want [sk-one sk-two]", gotCalls)
	}
	for _, status := range handler.router.CredentialRuntimeStatuses() {
		if status.CredentialID == "default" && !status.RestUntil.IsZero() {
			t.Fatalf("long in-flight-budget 402 was misclassified as key exhaustion: %+v", status)
		}
	}
}

func TestCredentialPoolRetriesOpenRouterInFlightBudget(t *testing.T) {
	var (
		mu     sync.Mutex
		calls  []string
		counts = map[string]int{}
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		calls = append(calls, key)
		counts[key]++
		count := counts[key]
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if count == 1 {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"In-flight budget exhausted.","metadata":{"reason":"in_flight_budget_exhausted","limit_source":"openrouter_in_flight_budget","retry_after_seconds":1}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"chatcmpl-inflight","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(upstream.Close)

	proxySrv, _ := newCredentialProxyForTargets(t, openRouterCredentialTarget("openrouter-inflight", 100, upstream.URL+"/api/v1"))
	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Post(proxySrv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("POST error = %v (in-flight budget should be retried after its hint)", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("status = %d, body = %s, want retry success after in-flight budget", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) < 3 {
		t.Fatalf("upstream calls = %v, want both keys attempted and one retried", calls)
	}
	if calls[0] != "Bearer sk-one" || calls[1] != "Bearer sk-two" {
		t.Fatalf("first round keys = %v, want [sk-one sk-two]", calls[:2])
	}
}

func TestCredentialPoolPreferLocalFallsBackToNativeWhenChatKeysRested(t *testing.T) {
	var (
		mu         sync.Mutex
		chatCalls  int
		nativeHits int
	)
	chatUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		chatCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-x","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"chat-ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(chatUpstream.Close)
	nativeUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		nativeHits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_native","object":"response","status":"completed","model":"shared","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"native-ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(nativeUpstream.Close)

	chatTarget := openRouterCredentialTarget("chat-pool", 100, chatUpstream.URL+"/api/v1")
	nativeTarget := entrypointTestTarget("native", 200, nativeUpstream.URL+"/v1", "responses", "shared")

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SaveAppSettingJSON(context.Background(), "routing.settings", map[string]string{"responses_strategy": "prefer_local_server"}); err != nil {
		t.Fatalf("SaveAppSettingJSON() error = %v", err)
	}
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{chatTarget, nativeTarget}}
	cfg.Router.Selection.Policy = router.PolicyFirstAvailable
	cfg.Debug.OutputDir = t.TempDir()
	cfg.Debug.MaskKey = true
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	// Mark both chat keys quota-rested without failing health: this is the state
	// after the health window heals while a provider cooldown still runs.
	for _, id := range []string{"chat-pool:default", "chat-pool:backup"} {
		if !handler.router.MarkCredentialQuotaExhausted(id, time.Now().Add(time.Hour), "credit", "spent") {
			t.Fatalf("MarkCredentialQuotaExhausted(%q) returned false", id)
		}
	}
	proxySrv := httptest.NewServer(handler)
	t.Cleanup(proxySrv.Close)

	status, body := postEntrypoint(t, proxySrv, "/v1/responses", `{"model":"shared","input":"hi"}`)
	mu.Lock()
	hits, calls := nativeHits, chatCalls
	mu.Unlock()
	if status != http.StatusOK || !strings.Contains(body, "native-ok") || hits != 1 || calls != 0 {
		t.Fatalf("responses prefer_local with all chat keys quota-rested: status=%d body=%s native_hits=%d chat_calls=%d, want native fallback 200", status, body, hits, calls)
	}
}

func TestCredentialPoolQuotaExhausted429IsNotRetriedAsTransient(t *testing.T) {
	var (
		mu     sync.Mutex
		aCalls int
		bCalls int
	)
	aUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		aCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"model not found"}}`))
	}))
	t.Cleanup(aUpstream.Close)
	bUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		bCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"insufficient_quota","message":"quota exhausted"}}`))
	}))
	t.Cleanup(bUpstream.Close)

	enabled := true
	// Lower cost for the 404 target so the pooled target's quota-exhausted keys
	// are the last attempts of the round.
	notFound := entrypointTestTarget("not-found", 100, aUpstream.URL+"/v1", "chat_completions", "shared")
	notFound.Weight = 10
	quotaPool := entrypointTestTarget("quota-pool", 100, bUpstream.URL+"/v1", "chat_completions", "shared")
	quotaPool.Weight = 1
	quotaPool.Upstream.ProviderPreset = "openai"
	quotaPool.Credentials = []config.CredentialConfig{
		{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
		{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
	}
	proxySrv := entrypointTestProxy(t, notFound, quotaPool)

	status, body := postEntrypoint(t, proxySrv, "/v1/chat/completions", `{"model":"shared","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusBadGateway || !strings.Contains(body, "upstream_error") {
		t.Fatalf("status = %d body = %s, want 502 upstream_error after the round", status, body)
	}
	mu.Lock()
	gotA, gotB := aCalls, bCalls
	mu.Unlock()
	if gotA != 1 || gotB != 2 {
		t.Fatalf("upstream calls = not-found %d, quota-pool %d, want 1 and 2 (no extra backoff round for quota-exhausted 429s)", gotA, gotB)
	}
}
