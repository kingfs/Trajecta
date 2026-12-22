package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
)

// chaosProxy builds a proxy whose only upstream is a stub, with the given fault-injection
// rules, and reports how many requests reached the upstream.
func chaosProxy(t *testing.T, rules []config.ChaosRule) (*httptest.Server, func() int) {
	t.Helper()

	var (
		mu   sync.Mutex
		hits int
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(upstream.Close)

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{{
			ID:             "chaos-target",
			Enabled:        boolPtr(true),
			Priority:       100,
			ModelDiscovery: router.ModelDiscoveryStaticOnly,
			StaticModels:   []string{"gpt-5"},
			Upstream: config.UpstreamConfig{
				BaseURL:        upstream.URL + "/v1",
				ApiKey:         "placeholder-key",
				ProviderPreset: "openai",
				APIType:        "chat_completions",
			},
		}},
	}
	cfg.Debug.OutputDir = t.TempDir()
	cfg.Debug.MaskKey = true
	cfg.Chaos.Enabled = true
	cfg.Chaos.Rules = rules
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return hits
	}
}

func postChaosChat(t *testing.T, srv *httptest.Server) (*http.Response, string) {
	t.Helper()
	body := `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post /v1/chat/completions error = %v", err)
	}
	payload, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read response body error = %v", err)
	}
	return resp, string(payload)
}

// TestChaosActionIsCaseInsensitive pins the end-to-end effect of normalizing the configured
// action.
//
// The proxy compares the action with an exact string, so `action: ERROR` used to mark the rule
// as hit and then fall through both branches: the request was forwarded to the upstream and the
// operator's fault injection silently did not happen (a probe with `action: "erorr"` returned
// 200 and the stub upstream received it).
func TestChaosActionIsCaseInsensitive(t *testing.T) {
	t.Parallel()

	srv, hits := chaosProxy(t, []config.ChaosRule{{Model: "*", Rate: 1, Action: "ERROR", StatusCode: 503, Message: "injected"}})
	resp, payload := postChaosChat(t, srv)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", resp.StatusCode, payload)
	}
	if got := hits(); got != 0 {
		t.Fatalf("upstream hits = %d, want the injected error to answer instead of forwarding", got)
	}
	if resp.Header.Get("X-Trajecta-Chaos") != "injected" {
		t.Fatalf("X-Trajecta-Chaos = %q, want injected", resp.Header.Get("X-Trajecta-Chaos"))
	}
	if !strings.Contains(payload, "chaos_injected") {
		t.Fatalf("body = %s, want the chaos_injected error code", payload)
	}
}

// TestChaosStatusCodeOutOfRangeCannotPanicTheHandler pins the robustness fallback for a status
// code net/http refuses to write.
//
// `status_code: 1000` reached WriteHeader through the ordinary upstream response path, and
// net/http panicked while serving the request ("invalid WriteHeader code 1000"); the client saw
// a torn connection (EOF) instead of an error response. Load rejects such a rule now, and this
// case builds the Config in code - the way an embedded user or a test would - so the fallback
// is what keeps the handler alive.
func TestChaosStatusCodeOutOfRangeCannotPanicTheHandler(t *testing.T) {
	t.Parallel()

	for _, code := range []int{1000, 99, -1} {
		srv, hits := chaosProxy(t, []config.ChaosRule{{Model: "*", Rate: 1, Action: "error", StatusCode: code, Message: "injected"}})
		resp, payload := postChaosChat(t, srv)
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("status_code %d: status = %d, want the 500 fallback; body=%s", code, resp.StatusCode, payload)
		}
		if got := hits(); got != 0 {
			t.Fatalf("status_code %d: upstream hits = %d, want the injected error to answer", code, got)
		}
		if !strings.Contains(payload, "chaos_injected") {
			t.Fatalf("status_code %d: body = %s, want the chaos_injected error code", code, payload)
		}
	}
}

// chaosChatProxy builds a proxy with one Chat Completions target and an
// injectable upstream handler. It is returned with the handler for direct
// ServeHTTP tests, the proxy server, the upstream hit counter and the trace
// output directory.
func chaosChatProxy(t *testing.T, rules []config.ChaosRule, upstreamHandler http.HandlerFunc) (*Handler, *httptest.Server, func() int, string) {
	t.Helper()

	var (
		mu   sync.Mutex
		hits int
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		upstreamHandler(w, r)
	}))
	t.Cleanup(upstream.Close)

	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		ResponsesServer: config.ResponsesServerConfig{},
		Upstreams: []config.UpstreamTargetConfig{{
			ID:             "chaos-chat",
			Enabled:        boolPtr(true),
			Priority:       100,
			ModelDiscovery: router.ModelDiscoveryStaticOnly,
			StaticModels:   []string{"gpt-5"},
			Upstream: config.UpstreamConfig{
				BaseURL:        upstream.URL + "/v1",
				ApiKey:         "placeholder-key",
				ProviderPreset: "openai",
				APIType:        "chat_completions",
				Mode:           "responses_server",
				Capabilities:   config.UpstreamCapabilitiesConfig{ChatCompletions: boolPtr(true)},
			},
		}},
	}
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	cfg.Chaos.Enabled = true
	cfg.Chaos.Rules = rules
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return handler, srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return hits
	}, outputDir
}

func chatOKHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"id":"chatcmpl_chaos","model":"gpt-5","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
}

func countRecordedHTTPFiles(t *testing.T, root string) int {
	t.Helper()
	count := 0
	if err := walkRecordedHTTPFiles(root, func(string) bool {
		count++
		return false
	}); err != nil {
		t.Fatalf("walkRecordedHTTPFiles(%q) error = %v", root, err)
	}
	return count
}

// TestChaosDelayCancelsPassThroughWithoutUpstream pins that the chaos delay
// waits on the request context instead of time.Sleep. A client that goes away
// during the delay must release the handler immediately, leave no upstream
// attempt and no stale cassette behind.
func TestChaosDelayCancelsPassThroughWithoutUpstream(t *testing.T) {
	started := make(chan time.Duration, 1)
	oldSleeper := sleepForRetry
	sleepForRetry = func(ctx context.Context, delay time.Duration) bool {
		started <- delay
		<-ctx.Done()
		return false
	}
	t.Cleanup(func() { sleepForRetry = oldSleeper })

	handler, _, hits, outputDir := chaosChatProxy(t, []config.ChaosRule{
		{Model: "gpt-5", Rate: 1, Action: "delay", Delay: 5 * time.Second},
	}, chatOKHandler)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`))
	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(rec, req)
	}()

	select {
	case delay := <-started:
		if delay != 5*time.Second {
			cancel()
			t.Fatalf("chaos delay = %s, want 5s", delay)
		}
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("handler did not reach the chaos delay")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not return after the client canceled during the chaos delay")
	}
	if got := hits(); got != 0 {
		t.Fatalf("upstream hits = %d, want 0 after canceling during the chaos delay", got)
	}
	if got := countRecordedHTTPFiles(t, outputDir); got != 0 {
		t.Fatalf("cassettes = %d, want 0 when the client cancels during the chaos delay", got)
	}
}

// TestChaosDelayRunsOncePerClientRequest pins that a retried request does not
// pay the configured delay once per attempt. The first upstream attempt fails
// with a retryable status and the second succeeds; the chaos delay must be
// waited exactly once across both attempts.
func TestChaosDelayRunsOncePerClientRequest(t *testing.T) {
	const chaosDelay = 777 * time.Millisecond
	var (
		mu      sync.Mutex
		slept   []time.Duration
		attempt int
	)
	oldSleeper := sleepForRetry
	sleepForRetry = func(ctx context.Context, delay time.Duration) bool {
		mu.Lock()
		slept = append(slept, delay)
		mu.Unlock()
		return true
	}
	t.Cleanup(func() { sleepForRetry = oldSleeper })

	_, srv, hits, _ := chaosChatProxy(t, []config.ChaosRule{
		{Model: "gpt-5", Rate: 1, Action: "delay", Delay: chaosDelay},
	}, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempt++
		n := attempt
		mu.Unlock()
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"message":"try again","type":"api_error"}}`)
			return
		}
		chatOKHandler(w, r)
	})

	postChaosChatBody := `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(postChaosChatBody))
	if err != nil {
		t.Fatalf("post /v1/chat/completions error = %v", err)
	}
	payload, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 after retry; body=%s", resp.StatusCode, payload)
	}
	if got := hits(); got != 2 {
		t.Fatalf("upstream hits = %d, want 2 (one retry)", got)
	}
	mu.Lock()
	defer mu.Unlock()
	delayCount := 0
	for _, d := range slept {
		if d == chaosDelay {
			delayCount++
		}
	}
	if delayCount != 1 {
		t.Fatalf("chaos delay slept %d times, want once per client request (slept=%v)", delayCount, slept)
	}
}

// TestChaosErrorIsInjectedOnLocalResponsesPath pins that the local Responses
// runtime obeys the same chaos rules as pass-through: an error rule answers
// with the protocol error envelope, contacts no upstream, and appears on the
// recorded entry trace with a chaos.injected event.
func TestChaosErrorIsInjectedOnLocalResponsesPath(t *testing.T) {
	handler, _, hits, outputDir := chaosChatProxy(t, []config.ChaosRule{
		{Model: "gpt-5", Rate: 1, Action: "error", StatusCode: http.StatusServiceUnavailable, Message: "local injected"},
	}, chatOKHandler)

	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5","input":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	resp := rec.Result()
	payload, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", resp.StatusCode, payload)
	}
	if got := resp.Header.Get("X-Trajecta-Chaos"); got != "injected" {
		t.Fatalf("X-Trajecta-Chaos = %q, want injected", got)
	}
	if ct := resp.Header.Get("Content-Type"); ct != proxyErrorContentType() {
		t.Fatalf("Content-Type = %q, want %q", ct, proxyErrorContentType())
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("decode chaos envelope %q: %v", payload, err)
	}
	if envelope.Error.Code != "chaos_injected" || envelope.Error.Message != "local injected" {
		t.Fatalf("chaos envelope = %+v, want code chaos_injected and message %q", envelope.Error, "local injected")
	}
	if got := hits(); got != 0 {
		t.Fatalf("upstream hits = %d, want 0 for a locally injected chaos error", got)
	}

	recordPath := waitForRecordedHTTPByEndpoint(t, outputDir, "/v1/responses", time.Second)
	parsed, err := waitForRecordedPrelude(recordPath, time.Second)
	if err != nil {
		t.Fatalf("waitForRecordedPrelude(%q) error = %v", recordPath, err)
	}
	if parsed.Header.Meta.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("recorded status = %d, want 503", parsed.Header.Meta.StatusCode)
	}
	if !strings.Contains(parsed.Header.Meta.Error, "local injected") {
		t.Fatalf("recorded Meta.Error = %q, want it to carry the chaos message", parsed.Header.Meta.Error)
	}
	if !hasRecordEvent(parsed.Events, "chaos.injected") {
		t.Fatalf("recorded events missing chaos.injected: %+v", parsed.Events)
	}
	if !hasRecordEvent(parsed.Events, "responses.entry.completed") {
		t.Fatalf("recorded events missing responses.entry.completed: %+v", parsed.Events)
	}
	content, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read entry cassette: %v", err)
	}
	if !strings.Contains(string(content), "X-Trajecta-Chaos: injected") || !strings.Contains(string(content), "chaos_injected") {
		t.Fatalf("entry cassette missing the injected chaos response:\n%s", string(content))
	}
	if got := countRecordedHTTPFiles(t, outputDir); got != 1 {
		t.Fatalf("cassettes = %d, want only the entry cassette when chaos answers locally", got)
	}
}

// TestChaosDelayAppliesToLocalResponsesPath pins that the local Responses
// entry waits out a chaos delay (once, via the request context) and then
// executes the request normally; canceling during the delay stops it before
// the local runtime or any upstream is reached.
func TestChaosDelayAppliesToLocalResponsesPath(t *testing.T) {
	t.Run("delay then local execution", func(t *testing.T) {
		const chaosDelay = 333 * time.Millisecond
		var (
			mu    sync.Mutex
			slept []time.Duration
		)
		oldSleeper := sleepForRetry
		sleepForRetry = func(ctx context.Context, delay time.Duration) bool {
			mu.Lock()
			slept = append(slept, delay)
			mu.Unlock()
			return true
		}
		t.Cleanup(func() { sleepForRetry = oldSleeper })

		handler, _, hits, outputDir := chaosChatProxy(t, []config.ChaosRule{
			{Model: "gpt-5", Rate: 1, Action: "delay", Delay: chaosDelay},
		}, chatOKHandler)

		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5","input":"hi"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		resp := rec.Result()
		payload, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", resp.StatusCode, payload)
		}
		if got := hits(); got != 1 {
			t.Fatalf("upstream hits = %d, want 1 after the local chaos delay", got)
		}
		mu.Lock()
		defer mu.Unlock()
		delayCount := 0
		for _, d := range slept {
			if d == chaosDelay {
				delayCount++
			}
		}
		if delayCount != 1 {
			t.Fatalf("chaos delay slept %d times, want once (slept=%v)", delayCount, slept)
		}
		waitForRecordedHTTPByEndpoint(t, outputDir, "/v1/responses", time.Second)
	})

	t.Run("cancel stops local execution", func(t *testing.T) {
		started := make(chan struct{}, 1)
		oldSleeper := sleepForRetry
		sleepForRetry = func(ctx context.Context, delay time.Duration) bool {
			started <- struct{}{}
			<-ctx.Done()
			return false
		}
		t.Cleanup(func() { sleepForRetry = oldSleeper })

		handler, _, hits, outputDir := chaosChatProxy(t, []config.ChaosRule{
			{Model: "gpt-5", Rate: 1, Action: "delay", Delay: 5 * time.Second},
		}, chatOKHandler)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5","input":"hi"}`))
		req = req.WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			handler.ServeHTTP(rec, req)
		}()

		select {
		case <-started:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("local Responses handler did not reach the chaos delay")
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("local Responses handler did not return after canceling during the chaos delay")
		}
		if got := hits(); got != 0 {
			t.Fatalf("upstream hits = %d, want 0 after canceling during the local chaos delay", got)
		}
		if got := countRecordedHTTPFiles(t, outputDir); got != 0 {
			t.Fatalf("cassettes = %d, want 0 when the local delay is canceled before execution", got)
		}
	})
}

// TestWaitForChaosHonorsContext pins the context-aware wait itself: an already
// canceled context returns immediately, a context canceled during the wait
// interrupts it, and a zero delay still refuses to proceed on a canceled
// request.
func TestWaitForChaosHonorsContext(t *testing.T) {
	if !waitForChaos(context.Background(), 0) {
		t.Fatal("waitForChaos with a live context and zero delay = false, want true")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if waitForChaos(canceled, time.Hour) {
		t.Fatal("waitForChaos with a canceled context = true, want false")
	}
	if waitForChaos(canceled, 0) {
		t.Fatal("waitForChaos with a canceled context and zero delay = true, want false")
	}

	ctx, cancelTimeout := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelTimeout()
	start := time.Now()
	if waitForChaos(ctx, time.Hour) {
		t.Fatal("waitForChaos with a context that times out during the delay = true, want false")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("waitForChaos returned after %s, want it to stop at the context deadline", elapsed)
	}
}
