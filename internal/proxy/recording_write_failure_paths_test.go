package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/limit"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
)

type recordingWriteErrno struct {
	name        string
	errno       syscall.Errno
	category    string
	fingerprint string
}

// One table for the three filesystem failure modes every residual response
// write path must classify: full disk, over quota, and a non-capacity EIO.
var recordingWriteErrnos = []recordingWriteErrno{
	{name: "ENOSPC", errno: syscall.ENOSPC, category: "capacity", fingerprint: "recorder.capacity:write_no_space"},
	{name: "EDQUOT", errno: syscall.EDQUOT, category: "capacity", fingerprint: "recorder.capacity:write_no_space"},
	{name: "EIO", errno: syscall.EIO, category: "recording_write_failed", fingerprint: "recording.write_failed"},
}

func otherRecordingWriteCategory(category string) string {
	if category == "capacity" {
		return "recording_write_failed"
	}
	return "capacity"
}

// injectResponseCassetteFailure makes the Nth direct response-cassette write
// fail with errno. The returned counter is atomic because request handlers run
// on their own goroutine under httptest.Server.
func injectResponseCassetteFailure(t *testing.T, failAt int, errno syscall.Errno) *atomic.Int32 {
	t.Helper()
	previous := responseCassetteWrite
	var calls atomic.Int32
	responseCassetteWrite = func(f *os.File, data []byte) (int, error) {
		if n := int(calls.Add(1)); n == failAt {
			return 0, &os.PathError{Op: "write", Path: f.Name(), Err: errno}
		}
		return f.Write(data)
	}
	t.Cleanup(func() { responseCassetteWrite = previous })
	return &calls
}

func requireRecordingWriteFailureEvent(t *testing.T, st *store.Store, tc recordingWriteErrno, stage string) {
	t.Helper()
	event := waitForSystemEvent(t, st, tc.category, 2*time.Second)
	if event.Fingerprint != tc.fingerprint {
		t.Fatalf("event fingerprint = %q, want %q", event.Fingerprint, tc.fingerprint)
	}
	if event.Severity != "error" {
		t.Fatalf("event severity = %q, want error", event.Severity)
	}
	for _, want := range []string{stage, ".http"} {
		if !strings.Contains(event.Message, want) {
			t.Fatalf("event message = %q, want %q", event.Message, want)
		}
	}
	page, err := st.ListSystemEvents(store.SystemEventFilter{Category: tc.category, Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListSystemEvents(%s) error = %v", tc.category, err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("%s events = %d, want exactly 1: %+v", tc.category, len(page.Items), page.Items)
	}
	other, err := st.ListSystemEvents(store.SystemEventFilter{Category: otherRecordingWriteCategory(tc.category), Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListSystemEvents(other) error = %v", err)
	}
	if len(other.Items) != 0 {
		t.Fatalf("unexpected %s events: %+v", otherRecordingWriteCategory(tc.category), other.Items)
	}
}

func requireNoCassettesOrIndexedRows(t *testing.T, st *store.Store, outputDir string) {
	t.Helper()
	if cassettes := findCassettes(t, outputDir); len(cassettes) != 0 {
		t.Fatalf("failed response write left cassettes behind: %v", cassettes)
	}
	page, err := st.ListRoutingPage(1, 20, store.ListFilter{})
	if err != nil {
		t.Fatalf("ListRoutingPage() error = %v", err)
	}
	if page.Total != 0 {
		t.Fatalf("failed response write indexed %d trace rows: %+v", page.Total, page.Items)
	}
}

func newChatPassThroughHandler(t *testing.T, outputDir string, st *store.Store, upstream *matrixUpstream) *Handler {
	t.Helper()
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
	return handler
}

// TestPassThroughResponseWriteFailureAbortsCassette covers the pass-through
// response separator/header/body writes: an ENOSPC/EDQUOT/EIO write never
// indexes a truncated cassette, removes the partial file, records exactly one
// owner event, and leaves the client response intact.
func TestPassThroughResponseWriteFailureAbortsCassette(t *testing.T) {
	stages := []struct {
		name   string
		failAt int
		stage  string
	}{
		{name: "separator", failAt: 1, stage: "write response separator to cassette"},
		{name: "header", failAt: 2, stage: "write response header to cassette"},
		{name: "body", failAt: 3, stage: "write response body to cassette"},
	}
	for _, tc := range recordingWriteErrnos {
		for _, stage := range stages {
			t.Run(tc.name+"/"+stage.name, func(t *testing.T) {
				outputDir := t.TempDir()
				st, err := newTestStore(outputDir)
				if err != nil {
					t.Fatalf("newTestStore() error = %v", err)
				}
				t.Cleanup(func() { _ = st.Close() })

				upstream := newMatrixUpstream(t, protocolChatCompletions)
				handler := newChatPassThroughHandler(t, outputDir, st, upstream)
				server := httptest.NewServer(handler)
				t.Cleanup(server.Close)

				calls := injectResponseCassetteFailure(t, stage.failAt, tc.errno)
				resp := doMatrixRequest(t, server.URL, protocolChatCompletions, matrixModel, false)
				if resp.status != http.StatusOK {
					t.Fatalf("client status = %d, want 200; body=%s", resp.status, resp.body)
				}
				if resp.body != matrixJSONBody(protocolChatCompletions) {
					t.Fatalf("client body = %q, want %q", resp.body, matrixJSONBody(protocolChatCompletions))
				}
				if int(calls.Load()) < stage.failAt {
					t.Fatalf("response write calls = %d, want at least %d", calls.Load(), stage.failAt)
				}
				if got := upstream.callCount(); got != 1 {
					t.Fatalf("upstream calls = %d, want 1", got)
				}
				requireRecordingWriteFailureEvent(t, st, tc, stage.stage)
				requireNoCassettesOrIndexedRows(t, st, outputDir)
			})
		}
	}
}

// TestPassThroughUpstreamReadErrorKeepsCassettePrefix pins the other side of
// the distinction: an upstream read error is not a cassette write failure, so
// the valid prefix cassette is kept and indexed with Meta.Error instead of
// being deleted.
func TestPassThroughUpstreamReadErrorKeepsCassettePrefix(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"partial"`)
		// Return without satisfying Content-Length: the proxy sees an upstream
		// read error while copying the body, not a local cassette write failure.
	}))
	t.Cleanup(upstreamServer.Close)

	enabled := true
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			{
				ID:             "chat-backend",
				Enabled:        &enabled,
				Priority:       100,
				ModelDiscovery: router.ModelDiscoveryStaticOnly,
				StaticModels:   []string{matrixModel},
				Upstream: config.UpstreamConfig{
					BaseURL:        upstreamServer.URL + "/v1",
					ApiKey:         "test-key",
					ProviderPreset: "openai",
					APIType:        "chat_completions",
				},
			},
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

	resp := doMatrixRequest(t, server.URL, protocolChatCompletions, matrixModel, false)
	if resp.status != http.StatusOK {
		t.Fatalf("client status = %d, want 200 (headers were already sent); body=%s", resp.status, resp.body)
	}

	recordPath := waitForRecordedHTTPByEndpoint(t, outputDir, "/v1/chat/completions", 2*time.Second)
	if _, err := os.Stat(recordPath); err != nil {
		t.Fatalf("upstream read error removed the valid prefix cassette: %v", err)
	}
	parsed, err := waitForRecordedPrelude(recordPath, 2*time.Second)
	if err != nil {
		t.Fatalf("waitForRecordedPrelude(%q) error = %v", recordPath, err)
	}
	if !strings.Contains(parsed.Header.Meta.Error, "failed to copy response body") {
		t.Fatalf("recorded Meta.Error = %q, want the upstream read/copy failure", parsed.Header.Meta.Error)
	}
	for _, category := range []string{"capacity", "recording_write_failed"} {
		page, err := st.ListSystemEvents(store.SystemEventFilter{Category: category, Page: 1, PageSize: 10})
		if err != nil {
			t.Fatalf("ListSystemEvents(%s) error = %v", category, err)
		}
		if len(page.Items) != 0 {
			t.Fatalf("upstream read error wrote %s events: %+v", category, page.Items)
		}
	}
	page, err := st.ListRoutingPage(1, 20, store.ListFilter{})
	if err != nil {
		t.Fatalf("ListRoutingPage() error = %v", err)
	}
	if page.Total != 1 {
		t.Fatalf("indexed trace rows = %d, want 1 for the kept prefix cassette", page.Total)
	}
}

// TestSyntheticCountTokensWriteFailureAbortsCassette covers the direct cassette
// writes of the synthetic Anthropic count_tokens response. The failure keeps
// the existing 500 internal_error answer for the client and removes the partial
// cassette instead of leaving it orphaned.
func TestSyntheticCountTokensWriteFailureAbortsCassette(t *testing.T) {
	stages := []struct {
		name   string
		failAt int
		stage  string
	}{
		{name: "separator", failAt: 1, stage: "write synthetic count_tokens response separator"},
		{name: "header", failAt: 2, stage: "write synthetic count_tokens response header"},
		{name: "body", failAt: 3, stage: "write synthetic count_tokens response body"},
	}
	for _, tc := range recordingWriteErrnos {
		for _, stage := range stages {
			t.Run(tc.name+"/"+stage.name, func(t *testing.T) {
				outputDir := t.TempDir()
				st, err := newTestStore(outputDir)
				if err != nil {
					t.Fatalf("newTestStore() error = %v", err)
				}
				t.Cleanup(func() { _ = st.Close() })

				enabled := true
				cfg := &config.Config{
					Upstreams: []config.UpstreamTargetConfig{
						{
							ID:             "openai-primary",
							Enabled:        &enabled,
							Priority:       100,
							ModelDiscovery: router.ModelDiscoveryStaticOnly,
							StaticModels:   []string{"glm-5.1"},
							Upstream: config.UpstreamConfig{
								BaseURL:        "https://api.openai.com/v1",
								ProviderPreset: "openai",
							},
						},
					},
				}
				cfg.Debug.OutputDir = outputDir
				cfg.Debug.MaskKey = true
				handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
				if err != nil {
					t.Fatalf("NewHandlerWithAuth() error = %v", err)
				}

				calls := injectResponseCassetteFailure(t, stage.failAt, tc.errno)
				body := `{"model":"glm-5.1","messages":[{"role":"user","content":[{"type":"text","text":"hello count tokens"}]}]}`
				req := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens?beta=true", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("client status = %d, want 500; body=%s", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "failed to record count_tokens response") {
					t.Fatalf("client body = %q, want the stable count_tokens recording error", rec.Body.String())
				}
				if int(calls.Load()) < stage.failAt {
					t.Fatalf("response write calls = %d, want at least %d", calls.Load(), stage.failAt)
				}
				requireRecordingWriteFailureEvent(t, st, tc, stage.stage)
				requireNoCassettesOrIndexedRows(t, st, outputDir)
			})
		}
	}
}

// TestSyntheticModelInfoWriteFailureAbortsCassette covers the model-info /
// model-list direct writes. The client response is written first and must stay
// intact while the partial cassette is removed.
func TestSyntheticModelInfoWriteFailureAbortsCassette(t *testing.T) {
	stages := []struct {
		name   string
		failAt int
		stage  string
	}{
		{name: "separator", failAt: 1, stage: "write synthetic model-info response separator"},
		{name: "header", failAt: 2, stage: "write synthetic model-info response header"},
		{name: "body", failAt: 3, stage: "write synthetic model-info response body"},
	}
	for _, tc := range recordingWriteErrnos {
		for _, stage := range stages {
			t.Run(tc.name+"/"+stage.name, func(t *testing.T) {
				handler, st, outputDir, called := newEntrypointShortcutHandler(t)
				calls := injectResponseCassetteFailure(t, stage.failAt, tc.errno)

				req := httptest.NewRequest(http.MethodGet, "/v1/models/gpt-5", nil)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("client status = %d, want 200; body=%s", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), `"id":"gpt-5"`) {
					t.Fatalf("client body = %q, want the model detail payload", rec.Body.String())
				}
				if len(*called) != 0 {
					t.Fatalf("upstream was called: %v", *called)
				}
				if int(calls.Load()) < stage.failAt {
					t.Fatalf("response write calls = %d, want at least %d", calls.Load(), stage.failAt)
				}
				requireRecordingWriteFailureEvent(t, st, tc, stage.stage)
				requireNoCassettesOrIndexedRows(t, st, outputDir)
			})
		}
	}
}

// TestSelectionFailureWriteFailureAbortsCassette covers the direct writes of
// the selection-failure row. The client still receives the selection error
// envelope, while the partial cassette is removed and the failure is owned by a
// single event.
func TestSelectionFailureWriteFailureAbortsCassette(t *testing.T) {
	stages := []struct {
		name   string
		failAt int
		stage  string
	}{
		{name: "separator", failAt: 1, stage: "write selection-failure response separator"},
		{name: "header", failAt: 2, stage: "write selection-failure response header"},
		{name: "body", failAt: 3, stage: "write selection-failure response body"},
	}
	for _, tc := range recordingWriteErrnos {
		for _, stage := range stages {
			t.Run(tc.name+"/"+stage.name, func(t *testing.T) {
				outputDir := t.TempDir()
				st, err := newTestStore(outputDir)
				if err != nil {
					t.Fatalf("newTestStore() error = %v", err)
				}
				t.Cleanup(func() { _ = st.Close() })

				upstream := newMatrixUpstream(t, protocolChatCompletions)
				handler := newChatPassThroughHandler(t, outputDir, st, upstream)
				calls := injectResponseCassetteFailure(t, stage.failAt, tc.errno)

				req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
					strings.NewReader(`{"model":"unlisted-model","messages":[]}`))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusNotFound {
					t.Fatalf("client status = %d, want 404; body=%s", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "model_") {
					t.Fatalf("client body = %q, want the model selection error envelope", rec.Body.String())
				}
				if got := upstream.callCount(); got != 0 {
					t.Fatalf("upstream calls = %d, want 0", got)
				}
				if int(calls.Load()) < stage.failAt {
					t.Fatalf("response write calls = %d, want at least %d", calls.Load(), stage.failAt)
				}
				requireRecordingWriteFailureEvent(t, st, tc, stage.stage)
				requireNoCassettesOrIndexedRows(t, st, outputDir)
			})
		}
	}
}

// TestLimitRejectionWriteFailureAbortsCassette covers the direct writes of the
// pre-selection limit rejection row. The client still receives 429 rate_limited
// while the partial cassette is removed and the failure is classified once.
func TestLimitRejectionWriteFailureAbortsCassette(t *testing.T) {
	stages := []struct {
		name   string
		failAt int
		stage  string
	}{
		{name: "separator", failAt: 1, stage: "write limit-rejection response separator"},
		{name: "header", failAt: 2, stage: "write limit-rejection response header"},
		{name: "body", failAt: 3, stage: "write limit-rejection response body"},
	}
	for _, tc := range recordingWriteErrnos {
		for _, stage := range stages {
			t.Run(tc.name+"/"+stage.name, func(t *testing.T) {
				handler, st, outputDir, called := newEntrypointShortcutHandler(t)
				handler.limiter = limit.New(limit.Config{MaxConcurrent: 1})
				lease, reason := handler.limiter.Acquire(context.Background(), "global")
				if reason != limit.RejectNone || lease == nil {
					t.Fatalf("setup Acquire() = (%v, %v), want a held lease", lease, reason)
				}
				defer lease.Release()

				calls := injectResponseCassetteFailure(t, stage.failAt, tc.errno)
				req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
					strings.NewReader(`{"model":"gpt-5","messages":[]}`))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusTooManyRequests {
					t.Fatalf("client status = %d, want 429; body=%s", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "rate_limited") {
					t.Fatalf("client body = %q, want the rate_limited error envelope", rec.Body.String())
				}
				if len(*called) != 0 {
					t.Fatalf("upstream was called: %v", *called)
				}
				if int(calls.Load()) < stage.failAt {
					t.Fatalf("response write calls = %d, want at least %d", calls.Load(), stage.failAt)
				}
				requireRecordingWriteFailureEvent(t, st, tc, stage.stage)
				requireNoCassettesOrIndexedRows(t, st, outputDir)
			})
		}
	}
}

// TestResponsesEntryWriteHeaderFailureAbortsCassette covers the local
// Responses entry writer's separator/header writes. A failed header write
// closes and removes the partial entry cassette and makes subsequent body and
// finalize calls no-ops, so nothing truncated is indexed.
func TestResponsesEntryWriteHeaderFailureAbortsCassette(t *testing.T) {
	stages := []struct {
		name   string
		failAt int
		stage  string
	}{
		{name: "separator", failAt: 1, stage: "write responses entry response separator"},
		{name: "header", failAt: 2, stage: "write responses entry response header"},
	}
	for _, tc := range recordingWriteErrnos {
		for _, stage := range stages {
			t.Run(tc.name+"/"+stage.name, func(t *testing.T) {
				outputDir := t.TempDir()
				st, err := newTestStore(outputDir)
				if err != nil {
					t.Fatalf("newTestStore() error = %v", err)
				}
				t.Cleanup(func() { _ = st.Close() })
				recordDir := t.TempDir()
				rec := recorder.New(recordDir, false, st)

				path := filepath.Join(recordDir, "entry.http")
				file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
				if err != nil {
					t.Fatalf("stage entry cassette: %v", err)
				}
				info := &recorder.LogInfo{
					File: file,
					Path: path,
					Header: recorder.RecordHeader{
						Version: "LLM_PROXY_V3",
						Meta: recorder.MetaData{
							RequestID: "req-entry-header",
							Time:      time.Now().UTC(),
							Method:    http.MethodPost,
						},
					},
				}
				entry := &responsesEntryRecorder{recorder: rec, logInfo: info, startedAt: time.Now()}

				calls := injectResponseCassetteFailure(t, stage.failAt, tc.errno)
				entry.writeHeader(http.StatusOK, http.Header{"Content-Type": {"application/json"}})

				if info.File != nil {
					t.Fatal("writeHeader kept the failed recording attached")
				}
				if int(calls.Load()) != stage.failAt {
					t.Fatalf("response write calls = %d, want exactly %d", calls.Load(), stage.failAt)
				}
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Fatalf("failed entry header left a partial cassette (stat err = %v)", statErr)
				}
				if !strings.Contains(info.Header.Meta.Error, stage.stage) {
					t.Fatalf("Meta.Error = %q, want %q", info.Header.Meta.Error, stage.stage)
				}

				// Later writes/finalize must not resurrect or touch the aborted cassette.
				entry.writeBody([]byte("body"))
				entry.finalize(http.StatusOK)
				if int(calls.Load()) != stage.failAt {
					t.Fatalf("aborted entry recorder wrote again (calls=%d)", calls.Load())
				}
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Fatalf("finalize resurrected the aborted entry cassette (stat err = %v)", statErr)
				}
				requireRecordingWriteFailureEvent(t, st, tc, stage.stage)
				page, err := st.ListRoutingPage(1, 20, store.ListFilter{})
				if err != nil {
					t.Fatalf("ListRoutingPage() error = %v", err)
				}
				if page.Total != 0 {
					t.Fatalf("aborted entry header indexed %d trace rows", page.Total)
				}
			})
		}
	}
}

// TestModelCallResponseWriteFailureAbortsCassette covers the local Responses
// model-call response separator/header/body writes (non-stream and stream):
// the incomplete exchange cassette is removed and classified once. This path is
// not an entry cassette, so the write failure fails the model call closed
// instead of indexing a truncated exchange.
func TestModelCallResponseWriteFailureAbortsCassette(t *testing.T) {
	stages := []struct {
		name   string
		failAt int
		stage  string
	}{
		{name: "separator", failAt: 1, stage: "write chat completion response separator"},
		{name: "header", failAt: 2, stage: "write chat completion response header"},
		{name: "body", failAt: 3, stage: "write chat completion response body"},
	}
	for _, tc := range recordingWriteErrnos {
		for _, stream := range []bool{false, true} {
			for _, stage := range stages {
				name := fmt.Sprintf("%s/stream=%v/%s", tc.name, stream, stage.name)
				t.Run(name, func(t *testing.T) {
					outputDir := t.TempDir()
					st, err := newTestStore(outputDir)
					if err != nil {
						t.Fatalf("newTestStore() error = %v", err)
					}
					t.Cleanup(func() { _ = st.Close() })
					recordDir := t.TempDir()
					rec := recorder.New(recordDir, false, st)

					path := filepath.Join(recordDir, "model.http")
					file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
					if err != nil {
						t.Fatalf("stage model cassette: %v", err)
					}
					info := &recorder.LogInfo{
						File: file,
						Path: path,
						Header: recorder.RecordHeader{
							Version: "LLM_PROXY_V3",
							Meta: recorder.MetaData{
								RequestID: "req-model-write",
								Time:      time.Now().UTC(),
								Method:    http.MethodPost,
								Provider:  llm.ProviderOpenAICompatible,
								Endpoint:  "/v1/chat/completions",
							},
						},
					}

					calls := injectResponseCassetteFailure(t, stage.failAt, tc.errno)
					header := http.Header{"Content-Type": {"application/json"}}
					body := matrixJSONBody(protocolChatCompletions)
					if stream {
						header.Set("Content-Type", "text/event-stream")
						body = matrixStreamBody(protocolChatCompletions)
					}
					resp := &http.Response{
						Proto:      "HTTP/1.1",
						Status:     "200 OK",
						StatusCode: http.StatusOK,
						Header:     header,
						Body:       io.NopCloser(strings.NewReader(body)),
					}

					var callErr error
					if stream {
						_, _, callErr = recordResponsesServerChatStreamResponse(rec, info, resp, time.Now(), nil, nil)
					} else {
						_, _, callErr = recordResponsesServerChatResponse(rec, info, resp, time.Now(), nil)
					}
					if callErr == nil {
						t.Fatal("response write failure returned nil error")
					}
					if !errors.Is(callErr, tc.errno) {
						t.Fatalf("error = %v, want underlying %v", callErr, tc.errno)
					}
					if got := recorder.IsCapacityError(callErr); got != (tc.category == "capacity") {
						t.Fatalf("IsCapacityError(%v) = %v, want %v", callErr, got, tc.category == "capacity")
					}
					if info.File != nil {
						t.Fatal("model call response write failure kept the recording attached")
					}
					if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
						t.Fatalf("model call response write failure left a partial cassette (stat err = %v)", statErr)
					}
					if int(calls.Load()) < stage.failAt {
						t.Fatalf("response write calls = %d, want at least %d", calls.Load(), stage.failAt)
					}
					requireRecordingWriteFailureEvent(t, st, tc, stage.stage)
					page, err := st.ListRoutingPage(1, 20, store.ListFilter{})
					if err != nil {
						t.Fatalf("ListRoutingPage() error = %v", err)
					}
					if page.Total != 0 {
						t.Fatalf("failed model-call response write indexed %d trace rows", page.Total)
					}
				})
			}
		}
	}
}
