package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
)

func waitForSystemEvent(t *testing.T, st *store.Store, category string, timeout time.Duration) store.SystemEvent {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		page, err := st.ListSystemEvents(store.SystemEventFilter{Category: category, Page: 1, PageSize: 10})
		if err != nil {
			t.Fatalf("ListSystemEvents(%s) error = %v", category, err)
		}
		if len(page.Items) > 0 {
			return page.Items[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s system event appeared within %s", category, timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func decodeProxyFailureDetails(t *testing.T, event store.SystemEvent) map[string]any {
	t.Helper()
	var details map[string]any
	if err := json.Unmarshal(event.DetailsJSON, &details); err != nil {
		t.Fatalf("decode event details (%s): %v", event.DetailsJSON, err)
	}
	return details
}

// TestLocalResponsesEntryPrepareFailureFailsClosed guards P4: when the local
// Responses entry cassette cannot be prepared, the client must not receive a
// successful response with no trace. The request fails with the documented
// internal error envelope, no upstream or local runtime work is done, and the
// failure is visible as a system event with the request identity and path.
func TestLocalResponsesEntryPrepareFailureFailsClosed(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			chatUpstream.target("chat-backend", 100, matrixModel),
		},
	}
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}

	// A regular file as the recorder output root makes the per-request
	// MkdirAll fail with ENOTDIR even when tests run as root (a chmod'd
	// directory would still be writable for uid 0).
	blockedPath := filepath.Join(t.TempDir(), "blocked-output")
	if err := os.WriteFile(blockedPath, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocked output) error = %v", err)
	}
	handler.recorder.OutputDir = blockedPath

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/responses",
		bytes.NewBufferString(`{"model":"`+matrixModel+`","input":"ping"}`))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-Request-Id", "p4-request-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("client.Do() error = %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"internal_error"`) {
		t.Fatalf("error body = %s, want internal_error envelope", body)
	}
	if got := chatUpstream.callCount(); got != 0 {
		t.Fatalf("chat upstream calls = %d, want 0: the local runtime must not run when its entry recording cannot be prepared", got)
	}
	if cassettes := findCassettes(t, outputDir); len(cassettes) != 0 {
		t.Fatalf("cassettes recorded despite the prepare failure: %v", cassettes)
	}

	event := waitForSystemEvent(t, st, recorder.CategoryRecordingPrepareFailed, 2*time.Second)
	details := decodeProxyFailureDetails(t, event)
	if details["stage"] != "responses_entry" {
		t.Fatalf("event stage = %v, want responses_entry", details["stage"])
	}
	if details["endpoint"] != "/v1/responses" {
		t.Fatalf("event endpoint = %v, want /v1/responses", details["endpoint"])
	}
	if details["request_id"] != "p4-request-1" || details["client_request_id"] != "p4-request-1" {
		t.Fatalf("event request identity = %v / %v, want p4-request-1", details["request_id"], details["client_request_id"])
	}
	if reason, _ := details["reason"].(string); reason == "" {
		t.Fatalf("event reason is empty: %+v", details)
	}
}

// TestLocalResponsesChaosErrorPrepareFailureFailsClosed guards the #41 + #43
// integration: when a local chaos `error` rule matches but the entry cassette
// cannot be prepared, the request must fail closed with the recording contract
// (500 internal_error + recording_prepare_failed), not answer with only the
// synthetic chaos envelope. This combination is the cross-PR case the
// individual suites cannot observe.
func TestLocalResponsesChaosErrorPrepareFailureFailsClosed(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			chatUpstream.target("chat-backend", 100, matrixModel),
		},
	}
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	cfg.Chaos.Enabled = true
	cfg.Chaos.Rules = []config.ChaosRule{{
		Model:      matrixModel,
		Rate:       1,
		Action:     "error",
		StatusCode: http.StatusServiceUnavailable,
		Message:    "local chaos injected",
	}}
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}

	blockedPath := filepath.Join(t.TempDir(), "blocked-output")
	if err := os.WriteFile(blockedPath, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocked output) error = %v", err)
	}
	handler.recorder.OutputDir = blockedPath

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/responses",
		bytes.NewBufferString(`{"model":"`+matrixModel+`","input":"ping"}`))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-Request-Id", "mf1-request-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("client.Do() error = %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 internal_error; body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"internal_error"`) {
		t.Fatalf("error body = %s, want internal_error envelope", body)
	}
	if strings.Contains(string(body), "chaos_injected") || resp.Header.Get("X-Trajecta-Chaos") != "" {
		t.Fatalf("failure answered as chaos injection instead of fail-closed recording error; headers=%v body=%s", resp.Header, body)
	}
	if got := chatUpstream.callCount(); got != 0 {
		t.Fatalf("chat upstream calls = %d, want 0: neither the local runtime nor any upstream may run", got)
	}
	if cassettes := findCassettes(t, outputDir); len(cassettes) != 0 {
		t.Fatalf("cassettes recorded despite the prepare failure: %v", cassettes)
	}

	event := waitForSystemEvent(t, st, recorder.CategoryRecordingPrepareFailed, 2*time.Second)
	details := decodeProxyFailureDetails(t, event)
	if details["stage"] != "responses_entry" {
		t.Fatalf("event stage = %v, want responses_entry", details["stage"])
	}
	if details["endpoint"] != "/v1/responses" {
		t.Fatalf("event endpoint = %v, want /v1/responses", details["endpoint"])
	}
	if details["request_id"] != "mf1-request-1" || details["client_request_id"] != "mf1-request-1" {
		t.Fatalf("event request identity = %v / %v, want mf1-request-1", details["request_id"], details["client_request_id"])
	}
	if reason, _ := details["reason"].(string); reason == "" {
		t.Fatalf("event reason is empty: %+v", details)
	}
}

// TestSelectionFailurePrepareErrorStillRecordsEvent covers the auxiliary
// failure paths that already return an error to the client: a selection
// failure whose trace row cannot be recorded must not fail silently either.
func TestSelectionFailurePrepareErrorStillRecordsEvent(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			chatUpstream.target("chat-backend", 100, matrixModel),
		},
	}
	cfg.Debug.OutputDir = outputDir
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	blockedPath := filepath.Join(t.TempDir(), "blocked-output")
	if err := os.WriteFile(blockedPath, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocked output) error = %v", err)
	}
	handler.recorder.OutputDir = blockedPath
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	resp, err := http.Post(server.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"unlisted-model","messages":[]}`))
	if err != nil {
		t.Fatalf("Post() error = %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 model_not_enabled/unknown", resp.StatusCode)
	}
	event := waitForSystemEvent(t, st, recorder.CategoryRecordingPrepareFailed, 2*time.Second)
	details := decodeProxyFailureDetails(t, event)
	if details["stage"] != "selection_failure" {
		t.Fatalf("event stage = %v, want selection_failure", details["stage"])
	}
}

// TestPassThroughPrepareFailureFailsClosedWithEvent pins the pass-through half
// of the unified recording failure semantics: like the local Responses entry, a
// request whose cassette cannot be prepared fails closed with the internal error
// envelope, is not sent upstream, and leaves a recording_prepare_failed event.
func TestPassThroughPrepareFailureFailsClosedWithEvent(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			chatUpstream.target("chat-backend", 100, matrixModel),
		},
	}
	cfg.Debug.OutputDir = outputDir
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	blockedPath := filepath.Join(t.TempDir(), "blocked-output")
	if err := os.WriteFile(blockedPath, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocked output) error = %v", err)
	}
	handler.recorder.OutputDir = blockedPath
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	resp, err := http.Post(server.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"`+matrixModel+`","messages":[]}`))
	if err != nil {
		t.Fatalf("Post() error = %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"internal_error"`) {
		t.Fatalf("error body = %s, want internal_error envelope", body)
	}
	if got := chatUpstream.callCount(); got != 0 {
		t.Fatalf("upstream calls = %d, want 0: the request must not be forwarded without a recording", got)
	}
	if cassettes := findCassettes(t, outputDir); len(cassettes) != 0 {
		t.Fatalf("cassettes recorded despite the prepare failure: %v", cassettes)
	}
	event := waitForSystemEvent(t, st, recorder.CategoryRecordingPrepareFailed, 2*time.Second)
	details := decodeProxyFailureDetails(t, event)
	if details["stage"] != "proxy_pass" {
		t.Fatalf("event stage = %v, want proxy_pass", details["stage"])
	}
	if details["endpoint"] != "/v1/chat/completions" {
		t.Fatalf("event endpoint = %v, want /v1/chat/completions", details["endpoint"])
	}
}

// TestHandlerPreferLocalRuntimeBuildFailureFallsBackToNative guards P9: a lazy
// local runtime build failure must not turn a request into a 502 when a
// selectable native Responses target can serve it under prefer_local_server.
// Without a native fallback (or under local_server_only) the existing 502
// local_responses_unavailable contract stays intact.
func TestHandlerPreferLocalRuntimeBuildFailureFallsBackToNative(t *testing.T) {
	tests := []struct {
		name             string
		strategy         string
		includeNative    bool
		wantStatus       int
		wantNativeCalls  int32
		wantChatCalls    int32
		wantErrorContain string
	}{
		{
			name:            "prefer_local_falls_back_to_native",
			strategy:        "prefer_local_server",
			includeNative:   true,
			wantStatus:      http.StatusOK,
			wantNativeCalls: 1,
			wantChatCalls:   0,
		},
		{
			name:             "prefer_local_without_native_stays_502",
			strategy:         "prefer_local_server",
			includeNative:    false,
			wantStatus:       http.StatusBadGateway,
			wantErrorContain: "local_responses_unavailable",
		},
		{
			name:             "local_server_only_does_not_fall_back",
			strategy:         "local_server_only",
			includeNative:    true,
			wantStatus:       http.StatusBadGateway,
			wantErrorContain: "local_responses_unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outputDir := t.TempDir()
			st, err := newTestStore(outputDir)
			if err != nil {
				t.Fatalf("newTestStore() error = %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			if err := st.SaveAppSettingJSON(context.Background(), "routing.settings", map[string]string{"responses_strategy": tt.strategy}); err != nil {
				t.Fatalf("SaveAppSettingJSON() error = %v", err)
			}

			chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
			cfg := &config.Config{
				Upstreams: []config.UpstreamTargetConfig{
					chatUpstream.target("chat-backend", 100, matrixModel),
				},
			}
			var nativeUpstream *matrixUpstream
			if tt.includeNative {
				nativeUpstream = newMatrixUpstream(t, protocolResponses)
				cfg.Upstreams = append(cfg.Upstreams, nativeUpstream.target("native-responses", 200, matrixModel))
			}
			// Same broken optional provider configuration that makes the lazy
			// local runtime build fail while pure proxy traffic keeps working.
			cfg.Tools.WebSearch.Enabled = true
			cfg.Tools.WebSearch.Provider = ""
			cfg.Debug.OutputDir = outputDir
			cfg.Debug.MaskKey = true

			handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
			if err != nil {
				t.Fatalf("NewHandlerWithAuth() error = %v", err)
			}
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)

			var nativeHealthBefore router.Snapshot
			if tt.wantStatus == http.StatusOK {
				nativeHealthBefore = snapshotForTarget(t, handler, "native-responses")
			}
			resp := doMatrixRequest(t, server.URL, protocolResponses, matrixModel, false)
			if resp.status != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", resp.status, tt.wantStatus, resp.body)
			}
			if tt.wantErrorContain != "" && !strings.Contains(resp.body, tt.wantErrorContain) {
				t.Fatalf("body = %q, want %q", resp.body, tt.wantErrorContain)
			}
			// The build failure cause stays in the log; the client sees the
			// stable message and error code, not internal provider details.
			if strings.Contains(resp.body, "provider is disabled") || strings.Contains(resp.body, "build web_search") {
				t.Fatalf("client body leaks the local runtime build cause: %s", resp.body)
			}
			if got := chatUpstream.callCount(); got != tt.wantChatCalls {
				t.Fatalf("chat upstream calls = %d, want %d", got, tt.wantChatCalls)
			}
			if nativeUpstream != nil {
				if got := nativeUpstream.callCount(); got != tt.wantNativeCalls {
					t.Fatalf("native upstream calls = %d, want %d", got, tt.wantNativeCalls)
				}
				if tt.wantStatus == http.StatusOK {
					path, _, _, _, _ := nativeUpstream.snapshot()
					if path != "/v1/responses" {
						t.Fatalf("native upstream path = %q, want /v1/responses", path)
					}
				}
			}
			if tt.wantStatus != http.StatusOK {
				return
			}

			recordPath := waitForRecordedHTTPByEndpoint(t, outputDir, "/v1/responses", time.Second)
			parsed, err := waitForRecordedPrelude(recordPath, time.Second)
			if err != nil {
				t.Fatalf("waitForRecordedPrelude(%q) error = %v", recordPath, err)
			}
			plan := routePlanAttrsFromPrelude(t, parsed)
			if plan["execution_mode"] != "proxy_pass" {
				t.Fatalf("route plan execution_mode = %v, want proxy_pass (native fallback)", plan["execution_mode"])
			}
			if plan["strategy"] != "prefer_local_server" {
				t.Fatalf("route plan strategy = %v, want prefer_local_server", plan["strategy"])
			}
			if healthAfter := snapshotForTarget(t, handler, "native-responses"); healthAfter.HealthState != nativeHealthBefore.HealthState || healthAfter.ErrorRate != nativeHealthBefore.ErrorRate {
				t.Fatalf("native target health changed across a successful fallback: before=%+v after=%+v", nativeHealthBefore, healthAfter)
			}
		})
	}
}

func snapshotForTarget(t *testing.T, handler *Handler, targetID string) router.Snapshot {
	t.Helper()
	for _, snapshot := range handler.router.Snapshots() {
		if snapshot.ID == targetID {
			return snapshot
		}
	}
	t.Fatalf("no router snapshot for target %q", targetID)
	return router.Snapshot{}
}

// TestLocalRuntimeBuildFailureIsNotCached pins that a failed lazy build only
// affects the request that triggered it: after the optional provider config is
// fixed, the same handler builds the runtime and serves the next request
// locally.
func TestLocalRuntimeBuildFailureIsNotCached(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			chatUpstream.target("chat-backend", 100, matrixModel),
		},
	}
	cfg.Tools.WebSearch.Enabled = true
	cfg.Tools.WebSearch.Provider = ""
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	first := doMatrixRequest(t, server.URL, protocolResponses, matrixModel, false)
	if first.status != http.StatusBadGateway {
		t.Fatalf("first status = %d, want 502; body=%s", first.status, first.body)
	}
	if !strings.Contains(first.body, "local_responses_unavailable") {
		t.Fatalf("first body = %q, want local_responses_unavailable", first.body)
	}
	if got := chatUpstream.callCount(); got != 0 {
		t.Fatalf("chat upstream calls after failed build = %d, want 0", got)
	}

	// Repair the optional provider configuration; the failure must not have
	// been cached by localResponsesHandler.
	cfg.Tools.WebSearch.Enabled = false

	second := doMatrixRequest(t, server.URL, protocolResponses, matrixModel, false)
	if second.status != http.StatusOK {
		t.Fatalf("second status = %d, want 200 after fixing config; body=%s", second.status, second.body)
	}
	if got := chatUpstream.callCount(); got != 1 {
		t.Fatalf("chat upstream calls after recovery = %d, want 1", got)
	}
	recordPath := waitForRecordedHTTPByEndpoint(t, outputDir, "/v1/responses", time.Second)
	parsed, err := waitForRecordedPrelude(recordPath, time.Second)
	if err != nil {
		t.Fatalf("waitForRecordedPrelude(%q) error = %v", recordPath, err)
	}
	if mode := routePlanAttrsFromPrelude(t, parsed)["execution_mode"]; mode != "responses_server" {
		t.Fatalf("route plan execution_mode = %v, want responses_server after recovery", mode)
	}
}

// TestLocalRuntimeModelCallPrepareFailureReturnsStableError guards M-3: when
// the local runtime's internal Chat Completions exchange cannot be recorded,
// the client gets the stable 500 internal_error envelope and generic message,
// the raw filesystem cause stays in the log and recording_prepare_failed event,
// and no upstream call is made.
func TestLocalRuntimeModelCallPrepareFailureReturnsStableError(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "non_stream"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			outputDir := t.TempDir()
			st, err := newTestStore(outputDir)
			if err != nil {
				t.Fatalf("newTestStore() error = %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })

			chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
			cfg := &config.Config{
				Upstreams: []config.UpstreamTargetConfig{
					chatUpstream.target("chat-backend", 100, matrixModel),
				},
			}
			cfg.Debug.OutputDir = outputDir
			cfg.Debug.MaskKey = true
			handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
			if err != nil {
				t.Fatalf("NewHandlerWithAuth() error = %v", err)
			}
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)

			// Block only the model-call site directory (the upstream host), so
			// the entry cassette prepares normally while the internal chat
			// completion recording fails.
			parsedURL, err := url.Parse(chatUpstream.server.URL)
			if err != nil {
				t.Fatalf("url.Parse(%q) error = %v", chatUpstream.server.URL, err)
			}
			blockedHostPath := filepath.Join(outputDir, strings.ReplaceAll(parsedURL.Host, ":", "_"))
			if err := os.WriteFile(blockedHostPath, []byte("not a directory"), 0o600); err != nil {
				t.Fatalf("WriteFile(blocked host dir) error = %v", err)
			}

			resp := doMatrixRequest(t, server.URL, protocolResponses, matrixModel, stream)
			if resp.status != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", resp.status, resp.body)
			}
			if !strings.Contains(resp.body, `"internal_error"`) || !strings.Contains(resp.body, "Failed to prepare recording for this request") {
				t.Fatalf("body = %q, want stable internal_error envelope", resp.body)
			}
			if strings.Contains(resp.body, outputDir) || strings.Contains(resp.body, "not a directory") {
				t.Fatalf("client body leaks the internal recording cause: %s", resp.body)
			}
			if got := chatUpstream.callCount(); got != 0 {
				t.Fatalf("chat upstream calls = %d, want 0 when the internal model-call recording cannot be prepared", got)
			}
			event := waitForSystemEvent(t, st, recorder.CategoryRecordingPrepareFailed, 3*time.Second)
			details := decodeProxyFailureDetails(t, event)
			if details["stage"] != "responses_model_call" {
				t.Fatalf("event stage = %v, want responses_model_call", details["stage"])
			}
			if reason, _ := details["reason"].(string); !strings.Contains(reason, outputDir) {
				t.Fatalf("event reason = %q, want the raw filesystem cause with the blocked path", reason)
			}
		})
	}
}

// TestLocalRuntimeBuildFailureFallbackHealthUnavailable pins the fallback's
// native-health edge: when the native Responses target is circuit-open, the
// build failure still returns 502 local_responses_unavailable (it cannot fall
// back), but it carries the normal Retry-After / health headers and the stable
// client message.
func TestLocalRuntimeBuildFailureFallbackHealthUnavailable(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SaveAppSettingJSON(context.Background(), "routing.settings", map[string]string{"responses_strategy": "prefer_local_server"}); err != nil {
		t.Fatalf("SaveAppSettingJSON() error = %v", err)
	}

	chatUpstream := newMatrixUpstream(t, protocolChatCompletions)
	nativeUpstream := newMatrixUpstream(t, protocolResponses)
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			chatUpstream.target("chat-backend", 100, matrixModel),
			nativeUpstream.target("native-responses", 200, matrixModel),
		},
	}
	cfg.Tools.WebSearch.Enabled = true
	cfg.Tools.WebSearch.Provider = ""
	cfg.Router.Selection.FailureThreshold = 1
	cfg.Router.Selection.OpenWindow = 30 * time.Second
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	// Open the native target's circuit with one failed selection completion.
	body := []byte(`{"model":"` + matrixModel + `","input":"ping"}`)
	selectReq := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	selectReq.Header.Set("Content-Type", "application/json")
	selection, err := handler.router.SelectWithBody(router.WithNativeResponsesPathRequirement(selectReq), body)
	if err != nil {
		t.Fatalf("router.SelectWithBody() error = %v", err)
	}
	if selection.Target.ID != "native-responses" {
		t.Fatalf("selected target = %q, want native-responses to open its circuit", selection.Target.ID)
	}
	handler.router.Complete(selection, router.Outcome{Success: false, StatusCode: http.StatusBadGateway})
	health := snapshotForTarget(t, handler, "native-responses")
	modelHealth := health.ModelHealth[strings.ToLower(matrixModel)]
	if health.HealthState != router.HealthOpen && modelHealth.HealthState != router.HealthOpen {
		t.Fatalf("native channel/model health after failure = %q/%q, want open", health.HealthState, modelHealth.HealthState)
	}

	clientReq, err := http.NewRequest(http.MethodPost, server.URL+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	clientReq.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(clientReq)
	if err != nil {
		t.Fatalf("client.Do() error = %v", err)
	}
	respBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body=%s", resp.StatusCode, respBody)
	}
	if !strings.Contains(string(respBody), "local_responses_unavailable") {
		t.Fatalf("body = %q, want local_responses_unavailable", respBody)
	}
	if strings.Contains(string(respBody), "provider is disabled") || strings.Contains(string(respBody), "build web_search") {
		t.Fatalf("client body leaks the local runtime build cause: %s", respBody)
	}
	if got := chatUpstream.callCount(); got != 0 {
		t.Fatalf("chat upstream calls = %d, want 0", got)
	}
	if got := nativeUpstream.callCount(); got != 0 {
		t.Fatalf("native upstream calls = %d, want 0 while its circuit is open", got)
	}
	if got := resp.Header.Get("Retry-After"); got == "" {
		t.Fatalf("response has no Retry-After header for an open native fallback; headers=%v", resp.Header)
	}
	if got := resp.Header.Get("X-Trajecta-Health"); got != "open" {
		t.Fatalf("X-Trajecta-Health = %q, want open", got)
	}
}

// TestHandlerRecordingFinalizeAndParseEvents guards P17/P18 on both the
// pass-through and local Responses entry paths: a response that was already
// produced keeps its status, while a finalize or parse-enqueue failure writes
// the matching system event with the trace/request/cassette identity.
func TestHandlerRecordingFinalizeAndParseEvents(t *testing.T) {
	tests := []struct {
		name         string
		entrypoint   protocolKind
		dropTable    string
		wantCategory string
	}{
		{
			name:         "pass_through_parse_enqueue_failure",
			entrypoint:   protocolChatCompletions,
			dropTable:    "parse_jobs",
			wantCategory: recorder.CategoryRecordingParseEnqueueFailed,
		},
		{
			name:         "pass_through_finalize_failure",
			entrypoint:   protocolChatCompletions,
			dropTable:    "logs",
			wantCategory: recorder.CategoryRecordingFinalizeFailed,
		},
		{
			name:         "local_entry_parse_enqueue_failure",
			entrypoint:   protocolResponses,
			dropTable:    "parse_jobs",
			wantCategory: recorder.CategoryRecordingParseEnqueueFailed,
		},
		{
			name:         "local_entry_finalize_failure",
			entrypoint:   protocolResponses,
			dropTable:    "logs",
			wantCategory: recorder.CategoryRecordingFinalizeFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outputDir := t.TempDir()
			st, err := newTestStore(outputDir)
			if err != nil {
				t.Fatalf("newTestStore() error = %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })

			upstream := newMatrixUpstream(t, protocolChatCompletions)
			cfg := &config.Config{
				Upstreams: []config.UpstreamTargetConfig{
					upstream.target("chat-backend", 100, matrixModel),
				},
			}
			cfg.Debug.OutputDir = outputDir
			cfg.Debug.MaskKey = true
			handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
			if err != nil {
				t.Fatalf("NewHandlerWithAuth() error = %v", err)
			}
			server := httptest.NewServer(handler)
			t.Cleanup(server.Close)

			if _, err := st.TransferExec(context.Background(), "DROP TABLE "+tt.dropTable); err != nil {
				t.Fatalf("DROP TABLE %s error = %v", tt.dropTable, err)
			}

			resp := doMatrixRequest(t, server.URL, tt.entrypoint, matrixModel, false)
			if resp.status != http.StatusOK {
				t.Fatalf("status = %d, want 200 (client response must keep its semantics); body=%s", resp.status, resp.body)
			}
			if got := upstream.callCount(); got != 1 {
				t.Fatalf("upstream calls = %d, want 1", got)
			}

			event := waitForSystemEvent(t, st, tt.wantCategory, 3*time.Second)
			details := decodeProxyFailureDetails(t, event)
			if path, _ := details["cassette_path"].(string); path == "" {
				t.Fatalf("event has no cassette_path: %+v", details)
			}
			if requestID, _ := details["request_id"].(string); requestID == "" {
				t.Fatalf("event has no request_id: %+v", details)
			}
			if reason, _ := details["reason"].(string); reason == "" {
				t.Fatalf("event has no reason: %+v", details)
			}
			if tt.wantCategory == recorder.CategoryRecordingParseEnqueueFailed && event.TraceID == "" {
				t.Fatal("parse enqueue failure event has no trace id")
			}
		})
	}
}
