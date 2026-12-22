package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/recorder"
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

			resp := doMatrixRequest(t, server.URL, protocolResponses, matrixModel, false)
			if resp.status != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", resp.status, tt.wantStatus, resp.body)
			}
			if tt.wantErrorContain != "" && !strings.Contains(resp.body, tt.wantErrorContain) {
				t.Fatalf("body = %q, want %q", resp.body, tt.wantErrorContain)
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
		})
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
