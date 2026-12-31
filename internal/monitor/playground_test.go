package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/usage"
)

type playgroundFakeRunner struct {
	calls   int
	handler func(w http.ResponseWriter, r *http.Request, principal auth.Principal)
}

func (f *playgroundFakeRunner) ServeTrusted(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	f.calls++
	if f.handler != nil {
		f.handler(w, r, principal)
	}
}

func postPlayground(t *testing.T, mux *http.ServeMux, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/playground/run", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func newPlaygroundTestMux(t *testing.T, runner PlaygroundRunner, opts ...RouteOptions) *http.ServeMux {
	t.Helper()
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var opt RouteOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	opt.PlaygroundRunner = runner
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st, opt)
	return mux
}

func TestPlaygroundRunRequiresAuthentication(t *testing.T) {
	t.Parallel()

	runner := &playgroundFakeRunner{}
	mux := newPlaygroundTestMux(t, runner, RouteOptions{
		AuthVerifier:        rejectingTokenVerifier{},
		MonitorAuthVerifier: rejectingTokenVerifier{},
	})

	rr := postPlayground(t, mux, `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"hi"}`)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/playground/run without credentials = %d, want 401; body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "trace_id") {
		t.Fatalf("unauthenticated response leaked playground payload: %s", rr.Body.String())
	}
	if runner.calls != 0 {
		t.Fatalf("unauthenticated request reached the proxy runner %d times, want 0", runner.calls)
	}
}

func TestPlaygroundRunRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	runner := &playgroundFakeRunner{}
	mux := newPlaygroundTestMux(t, runner)

	getReq := httptest.NewRequest(http.MethodGet, "/api/playground/run", nil)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/playground/run = %d, want 405", getRec.Code)
	}

	cases := []struct {
		name string
		body string
	}{
		{name: "malformed json", body: `{"protocol":`},
		{name: "missing protocol", body: `{"model":"gpt-5","user_prompt":"hi"}`},
		{name: "unknown protocol", body: `{"protocol":"gemini","model":"gpt-5","user_prompt":"hi"}`},
		{name: "missing model", body: `{"protocol":"chat_completions","model":"  ","user_prompt":"hi"}`},
		{name: "model too long", body: `{"protocol":"chat_completions","model":"` + strings.Repeat("m", playgroundMaxModelLen+1) + `","user_prompt":"hi"}`},
		{name: "missing user prompt", body: `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"   "}`},
		{name: "negative max tokens", body: `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"hi","max_tokens":-1}`},
		{name: "max tokens over limit", body: `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"hi","max_tokens":32769}`},
		{name: "prompt too long", body: `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"` + strings.Repeat("a", playgroundMaxPromptChars+1) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := postPlayground(t, mux, tc.body)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("POST /api/playground/run = %d, want 400; body=%s", rr.Code, rr.Body.String())
			}
			if strings.Contains(rr.Body.String(), "trace_id") {
				t.Fatalf("validation failure returned a playground envelope: %s", rr.Body.String())
			}
		})
	}
	if runner.calls != 0 {
		t.Fatalf("invalid requests reached the proxy runner %d times, want 0", runner.calls)
	}
}

func TestPlaygroundRunBuildsEachProtocolRequest(t *testing.T) {
	t.Parallel()

	type capturedRequest struct {
		path   string
		body   map[string]any
		header http.Header
	}
	captured := make(chan capturedRequest, 3)
	runner := &playgroundFakeRunner{}
	runner.handler = func(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode forwarded body: %v", err)
		}
		captured <- capturedRequest{path: r.URL.Path, body: body, header: r.Header.Clone()}
		if observer, ok := recorder.FinalizeObserverFromContext(r.Context()); ok {
			observer.Prepared()
			go func() {
				time.Sleep(10 * time.Millisecond)
				if observer.Finalized != nil {
					observer.Finalized(recorder.FinalizeNotification{
						TraceID:            "trace-1",
						SelectedUpstreamID: "upstream-1",
						StatusCode:         200,
						DurationMs:         42,
						TTFTMs:             7,
						Usage:              usage.Usage{InputTokens: 3, OutputTokens: 4, TotalTokens: 7},
					})
				}
			}()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}
	mux := newPlaygroundTestMux(t, runner)

	cases := []struct {
		name                 string
		body                 string
		wantPath             string
		wantStream           bool
		wantAnthropicVersion bool
		check                func(t *testing.T, body map[string]any)
	}{
		{
			name:     "chat completions",
			body:     `{"protocol":"chat_completions","model":"gpt-5","system_prompt":"be brief","user_prompt":"hello","max_tokens":64}`,
			wantPath: "/v1/chat/completions",
			check: func(t *testing.T, body map[string]any) {
				if body["model"] != "gpt-5" || body["stream"] != false {
					t.Fatalf("body = %v, want model gpt-5 and stream false", body)
				}
				if body["max_tokens"] != float64(64) {
					t.Fatalf("max_tokens = %v, want 64", body["max_tokens"])
				}
				messages, _ := body["messages"].([]any)
				if len(messages) != 2 {
					t.Fatalf("messages = %v, want system + user", body["messages"])
				}
			},
		},
		{
			name:       "responses",
			body:       `{"protocol":"responses","model":"gpt-5.1","system_prompt":"be brief","user_prompt":"hello","stream":true,"max_tokens":32}`,
			wantPath:   "/v1/responses",
			wantStream: true,
			check: func(t *testing.T, body map[string]any) {
				if body["model"] != "gpt-5.1" || body["stream"] != true {
					t.Fatalf("body = %v, want model gpt-5.1 and stream true", body)
				}
				if body["max_output_tokens"] != float64(32) {
					t.Fatalf("max_output_tokens = %v, want 32", body["max_output_tokens"])
				}
				input, _ := body["input"].([]any)
				if len(input) != 2 {
					t.Fatalf("input = %v, want system + user", body["input"])
				}
			},
		},
		{
			name:                 "anthropic messages",
			body:                 `{"protocol":"anthropic_messages","model":"claude-sonnet-4-5","system_prompt":"be brief","user_prompt":"hello"}`,
			wantPath:             "/v1/messages",
			wantAnthropicVersion: true,
			check: func(t *testing.T, body map[string]any) {
				if body["model"] != "claude-sonnet-4-5" || body["system"] != "be brief" {
					t.Fatalf("body = %v, want model and system", body)
				}
				if body["max_tokens"] != float64(playgroundDefaultAnthropicMaxTokens) {
					t.Fatalf("max_tokens = %v, want default %d", body["max_tokens"], playgroundDefaultAnthropicMaxTokens)
				}
				messages, _ := body["messages"].([]any)
				if len(messages) != 1 {
					t.Fatalf("messages = %v, want one user message", body["messages"])
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := postPlayground(t, mux, tc.body)
			if rr.Code != http.StatusOK {
				t.Fatalf("POST /api/playground/run = %d, want 200; body=%s", rr.Code, rr.Body.String())
			}
			var envelope map[string]any
			if err := json.Unmarshal(rr.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode response: %v; body=%s", err, rr.Body.String())
			}
			if envelope["trace_id"] != "trace-1" {
				t.Fatalf("trace_id = %v, want trace-1; body=%s", envelope["trace_id"], rr.Body.String())
			}
			if envelope["selected_upstream_id"] != "upstream-1" {
				t.Fatalf("selected_upstream_id = %v, want upstream-1", envelope["selected_upstream_id"])
			}
			if envelope["duration_ms"] != float64(42) || envelope["ttft_ms"] != float64(7) {
				t.Fatalf("timing = duration:%v ttft:%v, want 42/7", envelope["duration_ms"], envelope["ttft_ms"])
			}
			request := <-captured
			if request.path != tc.wantPath {
				t.Fatalf("forwarded path = %q, want %q", request.path, tc.wantPath)
			}
			if ua := request.header.Get("User-Agent"); ua != "trajecta-playground" {
				t.Fatalf("User-Agent = %q, want trajecta-playground", ua)
			}
			if tc.wantAnthropicVersion && request.header.Get("anthropic-version") == "" {
				t.Fatalf("anthropic-version header missing: %v", request.header)
			}
			if tc.wantStream && request.header.Get("Accept") != "text/event-stream" {
				t.Fatalf("Accept = %q, want text/event-stream", request.header.Get("Accept"))
			}
			tc.check(t, request.body)
		})
	}
	if runner.calls != len(cases) {
		t.Fatalf("runner calls = %d, want %d", runner.calls, len(cases))
	}
}

func TestPlaygroundRunStreamsSSEWithTrailingMetadata(t *testing.T) {
	t.Parallel()

	runner := &playgroundFakeRunner{}
	runner.handler = func(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "999")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		observer, _ := recorder.FinalizeObserverFromContext(r.Context())
		observer.Prepared()
		observer.Finalized(recorder.FinalizeNotification{
			TraceID:            "trace-stream",
			SelectedUpstreamID: "upstream-stream",
			StatusCode:         200,
			DurationMs:         88,
			TTFTMs:             12,
			Usage:              usage.Usage{InputTokens: 5, OutputTokens: 6, TotalTokens: 11},
			MaskAudit: []store.CredentialMaskAuditRecord{
				{Rule: "openai-key", Vendor: "openai", Kind: "api_key"},
				{Rule: "openai-key", Vendor: "openai", Kind: "api_key"},
				{Rule: "bearer", Vendor: "generic", Kind: "token"},
			},
		})
	}
	mux := newPlaygroundTestMux(t, runner)

	rr := postPlayground(t, mux, `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"hi","stream":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/playground/run = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	body := rr.Body.String()
	if !strings.Contains(body, `data: {"choices":[{"delta":{"content":"hi"}}]}`) {
		t.Fatalf("upstream SSE event missing from body: %s", body)
	}
	marker := "event: playground.meta\ndata: "
	index := strings.LastIndex(body, marker)
	if index < 0 {
		t.Fatalf("trailing playground.meta event missing: %s", body)
	}
	dataLine := body[index+len(marker):]
	if end := strings.Index(dataLine, "\n"); end >= 0 {
		dataLine = dataLine[:end]
	}
	var meta struct {
		TraceID            string                   `json:"trace_id"`
		SelectedUpstreamID string                   `json:"selected_upstream_id"`
		DurationMs         int64                    `json:"duration_ms"`
		TTFTMs             int64                    `json:"ttft_ms"`
		Usage              usage.Usage              `json:"usage"`
		SecretMasking      playgroundMaskingSummary `json:"secret_masking"`
		OK                 bool                     `json:"ok"`
		Status             int                      `json:"status"`
	}
	if err := json.Unmarshal([]byte(dataLine), &meta); err != nil {
		t.Fatalf("decode playground.meta: %v; data=%s", err, dataLine)
	}
	if meta.TraceID != "trace-stream" || meta.SelectedUpstreamID != "upstream-stream" || !meta.OK || meta.Status != 200 {
		t.Fatalf("meta = %+v, want trace/upstream/ok/status", meta)
	}
	if meta.DurationMs != 88 || meta.TTFTMs != 12 || meta.Usage.TotalTokens != 11 {
		t.Fatalf("meta timing/usage = %+v", meta)
	}
	if !meta.SecretMasking.Triggered || meta.SecretMasking.Count != 3 || len(meta.SecretMasking.Rules) != 2 {
		t.Fatalf("secret_masking = %+v, want 3 replacements in 2 rules", meta.SecretMasking)
	}
}

func TestCollectPlaygroundMetadataMergesEntryAndModelExchange(t *testing.T) {
	t.Parallel()

	ch := make(chan recorder.FinalizeNotification, 4)
	ch <- recorder.FinalizeNotification{
		TraceID:            "child-trace",
		ExchangeKind:       "model",
		SelectedUpstreamID: "upstream-model",
		Usage:              usage.Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
		MaskAudit:          []store.CredentialMaskAuditRecord{{Rule: "openai-key", Vendor: "openai", Kind: "api_key"}},
	}
	ch <- recorder.FinalizeNotification{
		TraceID:      "entry-trace",
		ExchangeKind: "entry",
		DurationMs:   321,
		TTFTMs:       45,
		Usage:        usage.Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
	}
	meta := collectPlaygroundMetadata(ch, true, nil, context.Background())
	if meta.TraceID != "entry-trace" {
		t.Fatalf("trace_id = %q, want entry-trace", meta.TraceID)
	}
	if meta.SelectedUpstreamID != "upstream-model" {
		t.Fatalf("selected_upstream_id = %q, want upstream-model from child exchange", meta.SelectedUpstreamID)
	}
	if meta.DurationMs != 321 || meta.TTFTMs != 45 || meta.Usage.TotalTokens != 12 {
		t.Fatalf("meta = %+v", meta)
	}
	if !meta.SecretMasking.Triggered || meta.SecretMasking.Count != 1 {
		t.Fatalf("secret_masking = %+v, want child audit merged", meta.SecretMasking)
	}
}

func TestCollectPlaygroundMetadataWaitsForModelChild(t *testing.T) {
	t.Parallel()

	ch := make(chan recorder.FinalizeNotification, 4)
	modelDone := make(chan struct{})
	ch <- recorder.FinalizeNotification{
		TraceID:      "entry-trace",
		ExchangeKind: "entry",
		DurationMs:   100,
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		ch <- recorder.FinalizeNotification{
			TraceID:            "child-trace",
			ExchangeKind:       "model",
			SelectedUpstreamID: "upstream-model",
			Usage:              usage.Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
			MaskAudit:          []store.CredentialMaskAuditRecord{{Rule: "openai-key", Vendor: "openai", Kind: "api_key"}},
		}
		close(modelDone)
	}()

	meta := collectPlaygroundMetadata(ch, true, modelDone, context.Background())
	if meta.TraceID != "entry-trace" {
		t.Fatalf("trace_id = %q, want entry-trace", meta.TraceID)
	}
	if meta.SelectedUpstreamID != "upstream-model" {
		t.Fatalf("selected_upstream_id = %q, want the child's upstream", meta.SelectedUpstreamID)
	}
	if meta.Usage.TotalTokens != 12 {
		t.Fatalf("usage = %+v, want child usage", meta.Usage)
	}
	if !meta.SecretMasking.Triggered || meta.SecretMasking.Count != 1 {
		t.Fatalf("secret_masking = %+v, want child audit", meta.SecretMasking)
	}
}

func TestCollectPlaygroundMetadataReturnsWithoutWaitingWhenNoChildren(t *testing.T) {
	t.Parallel()

	ch := make(chan recorder.FinalizeNotification, 4)
	ch <- recorder.FinalizeNotification{TraceID: "entry-trace", ExchangeKind: "entry"}
	start := time.Now()
	meta := collectPlaygroundMetadata(ch, true, nil, context.Background())
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("collectPlaygroundMetadata waited %v with no model children", elapsed)
	}
	if meta.TraceID != "entry-trace" {
		t.Fatalf("trace_id = %q, want entry-trace", meta.TraceID)
	}
}

func TestCollectPlaygroundMetadataUsesFinalSuccessfulModelAttempt(t *testing.T) {
	t.Parallel()

	ch := make(chan recorder.FinalizeNotification, 8)
	ch <- recorder.FinalizeNotification{
		TraceID:      "entry-trace",
		ExchangeKind: "entry",
		StatusCode:   200,
		Usage:        usage.Usage{InputTokens: 8, OutputTokens: 3, TotalTokens: 11},
	}
	ch <- recorder.FinalizeNotification{
		TraceID:            "child-a",
		ExchangeKind:       "model",
		StatusCode:         429,
		SelectedUpstreamID: "upstream-a",
		Error:              "rate limited",
		MaskAudit:          []store.CredentialMaskAuditRecord{{Rule: "first-attempt", Vendor: "openai", Kind: "api_key"}},
	}
	ch <- recorder.FinalizeNotification{
		TraceID:            "child-b",
		ExchangeKind:       "model",
		StatusCode:         200,
		SelectedUpstreamID: "upstream-b",
		MaskAudit:          []store.CredentialMaskAuditRecord{{Rule: "final-attempt", Vendor: "openai", Kind: "api_key"}},
	}

	meta := collectPlaygroundMetadata(ch, true, nil, context.Background())
	if meta.TraceID != "entry-trace" {
		t.Fatalf("trace_id = %q, want entry-trace", meta.TraceID)
	}
	if meta.SelectedUpstreamID != "upstream-b" {
		t.Fatalf("selected_upstream_id = %q, want the final successful upstream-b", meta.SelectedUpstreamID)
	}
	if meta.TraceError != "" {
		t.Fatalf("trace_error = %q, want empty for a successful retry", meta.TraceError)
	}
	if !meta.SecretMasking.Triggered || meta.SecretMasking.Count != 1 || len(meta.SecretMasking.Rules) != 1 {
		t.Fatalf("secret_masking = %+v, want only the final attempt", meta.SecretMasking)
	}
	if meta.SecretMasking.Rules[0].Rule != "final-attempt" {
		t.Fatalf("masking rule = %q, want final-attempt", meta.SecretMasking.Rules[0].Rule)
	}
}

func TestCollectPlaygroundMetadataReportsFinalFailedModelAttempt(t *testing.T) {
	t.Parallel()

	ch := make(chan recorder.FinalizeNotification, 8)
	ch <- recorder.FinalizeNotification{TraceID: "entry-trace", ExchangeKind: "entry", StatusCode: 200}
	ch <- recorder.FinalizeNotification{
		TraceID:            "child-a",
		ExchangeKind:       "model",
		StatusCode:         429,
		SelectedUpstreamID: "upstream-a",
		Error:              "rate limited",
	}
	ch <- recorder.FinalizeNotification{
		TraceID:            "child-b",
		ExchangeKind:       "model",
		StatusCode:         502,
		SelectedUpstreamID: "upstream-b",
		Error:              "bad gateway",
		MaskAudit:          []store.CredentialMaskAuditRecord{{Rule: "final-failure", Vendor: "openai", Kind: "api_key"}},
	}

	meta := collectPlaygroundMetadata(ch, true, nil, context.Background())
	if meta.SelectedUpstreamID != "upstream-b" || meta.TraceError != "bad gateway" {
		t.Fatalf("meta = %+v, want final failed upstream-b and its error", meta)
	}
	if meta.SecretMasking.Count != 1 || meta.SecretMasking.Rules[0].Rule != "final-failure" {
		t.Fatalf("secret_masking = %+v, want only the final failed attempt", meta.SecretMasking)
	}
}

func TestPlaygroundRunSeparatesTrailingMetadataFromUnterminatedStream(t *testing.T) {
	t.Parallel()

	runner := &playgroundFakeRunner{}
	runner.handler = func(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// Upstream ends without a blank line after its last event.
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"hi"}}]}`))
		observer, _ := recorder.FinalizeObserverFromContext(r.Context())
		observer.Prepared()
		observer.Finalized(recorder.FinalizeNotification{TraceID: "trace-stream", ExchangeKind: "proxy", SelectedUpstreamID: "upstream-stream", StatusCode: 200})
	}
	mux := newPlaygroundTestMux(t, runner)

	rr := postPlayground(t, mux, `{"protocol":"chat_completions","model":"gpt-5","user_prompt":"hi","stream":true}`)
	body := rr.Body.String()
	if !strings.Contains(body, "\n\nevent: playground.meta\ndata: ") {
		t.Fatalf("playground.meta is not separated from the unterminated upstream event: %q", body)
	}
}

func TestPlaygroundRunReturnsErrorEnvelopeForUpstreamFailure(t *testing.T) {
	t.Parallel()

	runner := &playgroundFakeRunner{}
	runner.handler = func(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"code":"no_upstream","message":"no upstream target"}}`))
		observer, _ := recorder.FinalizeObserverFromContext(r.Context())
		observer.Prepared()
		observer.Finalized(recorder.FinalizeNotification{TraceID: "trace-fail", StatusCode: 502, Error: "no upstream target"})
	}
	mux := newPlaygroundTestMux(t, runner)

	rr := postPlayground(t, mux, `{"protocol":"chat_completions","model":"missing","user_prompt":"hi"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/playground/run = %d, want 200 envelope; body=%s", rr.Code, rr.Body.String())
	}
	var envelope struct {
		OK       bool   `json:"ok"`
		Status   int    `json:"status"`
		TraceID  string `json:"trace_id"`
		Error    string `json:"error"`
		Response any    `json:"response"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body=%s", err, rr.Body.String())
	}
	if envelope.OK || envelope.Status != http.StatusBadGateway || envelope.TraceID != "trace-fail" {
		t.Fatalf("envelope = %+v, want ok=false status=502 trace=fail", envelope)
	}
	if envelope.Error != "no upstream target" {
		t.Fatalf("error = %q, want no upstream target", envelope.Error)
	}
}
