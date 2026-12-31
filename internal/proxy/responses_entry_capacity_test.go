package proxy

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/store"
)

// waitForEntryBodyWriteCalls waits for the background entry body writer to
// observe at least want writes. The entry body is now written by an
// asynchronous bounded writer, so a test that injects a failure on the Nth
// chunk must synchronize with the goroutine instead of assuming the write
// happened before writeBody returned.
func waitForEntryBodyWriteCalls(t *testing.T, calls *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := calls.Load(); got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("responsesEntryWriteBody calls = %d, want at least %d", calls.Load(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestResponsesEntryWriteBodyNoSpaceAbortsRecording covers the #107-B minimum
// for the local Responses entry: an ENOSPC/EDQUOT write failure is classified as
// a capacity event, closes and removes the half-written entry cassette (so the
// finaliser has nothing to rewrite), leaves the client response alone, and does
// not index a truncated trace.
func TestResponsesEntryWriteBodyNoSpaceAbortsRecording(t *testing.T) {
	for _, tc := range []struct {
		name  string
		errno syscall.Errno
	}{
		{name: "ENOSPC", errno: syscall.ENOSPC},
		{name: "EDQUOT", errno: syscall.EDQUOT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := newTestStore(t.TempDir())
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
						RequestID: "req-entry-nospace",
						Time:      time.Now().UTC(),
						Method:    http.MethodPost,
					},
				},
			}
			entry := &responsesEntryRecorder{recorder: rec, logInfo: info, startedAt: time.Now()}
			// Production always writes the header before the body; doing so also
			// starts the async body writer after the synchronous header bytes.
			entry.writeHeader(http.StatusOK, http.Header{"Content-Type": {"application/json"}})

			previousWrite := responsesEntryWriteBody
			var calls atomic.Int32
			responsesEntryWriteBody = func(f *os.File, data []byte) (int, error) {
				if calls.Add(1) == 2 {
					return 0, &os.PathError{Op: "write", Path: f.Name(), Err: tc.errno}
				}
				return f.Write(data)
			}
			t.Cleanup(func() { responsesEntryWriteBody = previousWrite })

			// First chunk lands on disk; the second fails mid-response. The body
			// is written by the background writer, so wait for the first chunk
			// before enqueueing the failure-inducing second one.
			entry.writeBody([]byte("first chunk"))
			waitForEntryBodyWriteCalls(t, &calls, 1)
			if info.File == nil {
				t.Fatal("first chunk unexpectedly aborted the entry recording")
			}
			entry.writeBody([]byte("second chunk"))
			// Finalization waits for the async body writer and turns the failed
			// chunk into the same capacity event / cassette removal the old
			// synchronous chunk write produced immediately.
			entry.finalize(http.StatusOK)
			waitForEntryBodyWriteCalls(t, &calls, 2)
			if got := calls.Load(); got != 2 {
				t.Fatalf("write calls = %d, want 2", got)
			}

			if info.File != nil {
				t.Fatal("writeBody kept the failed recording attached")
			}
			if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
				t.Fatalf("failed entry write left a partial cassette (stat err = %v)", statErr)
			}
			if info.Header.Meta.Error == "" || !strings.Contains(info.Header.Meta.Error, "responses entry response body") {
				t.Fatalf("Meta.Error = %q, want the entry body write failure", info.Header.Meta.Error)
			}

			// Later writes and finalize must be no-ops for the abandoned cassette.
			entry.writeBody([]byte("third chunk"))
			entry.writeHeader(http.StatusOK, http.Header{})
			if got := calls.Load(); got != 2 {
				t.Fatalf("write calls after abort = %d, want 2", got)
			}
			entry.finalize(http.StatusOK)
			if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
				t.Fatalf("finalize resurrected an aborted entry cassette (stat err = %v)", statErr)
			}
			if err := filepath.Walk(recordDir, func(p string, fi os.FileInfo, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if !fi.IsDir() && strings.HasSuffix(p, ".http") {
					return errors.New("unexpected cassette left behind: " + p)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			page, err := st.ListSystemEvents(store.SystemEventFilter{Category: "capacity", Page: 1, PageSize: 20})
			if err != nil {
				t.Fatalf("ListSystemEvents() error = %v", err)
			}
			// The entry header has no trace id before the trace is indexed (the
			// production shape), so the event uses the trace-free fingerprint.
			const fingerprint = "recorder.capacity:write_no_space"
			found := false
			for _, event := range page.Items {
				if event.Fingerprint != fingerprint {
					continue
				}
				found = true
				if event.Severity != "error" || event.TraceID != "" {
					t.Fatalf("capacity event = %+v, want error without a trace id", event)
				}
				if event.Title != "Recording stopped: write_no_space" {
					t.Fatalf("capacity event title = %q", event.Title)
				}
				if !strings.Contains(event.Message, path) {
					t.Fatalf("capacity event message lacks the cassette path: %q", event.Message)
				}
			}
			if !found {
				t.Fatalf("no %s capacity event; got %+v", fingerprint, page.Items)
			}
			// A clean ENOSPC/EDQUOT abort keeps the capacity event as the single
			// owner; no generic write-failure event is added.
			failurePage, err := st.ListSystemEvents(store.SystemEventFilter{Category: "recording_write_failed", Page: 1, PageSize: 10})
			if err != nil {
				t.Fatalf("ListSystemEvents(recording_write_failed) error = %v", err)
			}
			if len(failurePage.Items) != 0 {
				t.Fatalf("no-space abort wrote generic failure events: %+v", failurePage.Items)
			}
		})
	}
}

// lockedLogBuffer collects slog output in a concurrency-safe way so the test can
// assert the writeBody failure is logged even when the recording itself is gone.
type lockedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestResponsesEntryWriteBodyNonCapacityFailureIsObservable covers M-1: an
// EIO/EROFS-style write failure deletes the partial entry cassette, logs the
// failure, and writes a `recording_write_failed` system event (the capacity
// event is reserved for ENOSPC/EDQUOT). It also pins the production empty trace
// id on the event.
func TestResponsesEntryWriteBodyNonCapacityFailureIsObservable(t *testing.T) {
	st, err := newTestStore(t.TempDir())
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
				RequestID: "req-entry-eio",
				Time:      time.Now().UTC(),
				Method:    http.MethodPost,
			},
		},
	}
	entry := &responsesEntryRecorder{recorder: rec, logInfo: info, startedAt: time.Now()}
	entry.writeHeader(http.StatusOK, http.Header{"Content-Type": {"application/json"}})

	var logs lockedLogBuffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	previousWrite := responsesEntryWriteBody
	var calls atomic.Int32
	responsesEntryWriteBody = func(f *os.File, data []byte) (int, error) {
		if calls.Add(1) == 2 {
			return 0, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.EIO}
		}
		return f.Write(data)
	}
	t.Cleanup(func() { responsesEntryWriteBody = previousWrite })

	// First chunk lands on disk; the second fails mid-response with EIO.
	entry.writeBody([]byte("first chunk"))
	waitForEntryBodyWriteCalls(t, &calls, 1)
	if info.File == nil {
		t.Fatal("first chunk unexpectedly aborted the entry recording")
	}
	entry.writeBody([]byte("second chunk"))
	// Finalization drains the async body writer and surfaces the EIO failure.
	entry.finalize(http.StatusOK)
	waitForEntryBodyWriteCalls(t, &calls, 2)
	if got := calls.Load(); got != 2 {
		t.Fatalf("write calls = %d, want 2", got)
	}

	if info.File != nil {
		t.Fatal("writeBody kept the failed recording attached")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("EIO entry write left a partial cassette (stat err = %v)", statErr)
	}
	if info.Header.Meta.Error == "" || !strings.Contains(info.Header.Meta.Error, "responses entry response body") {
		t.Fatalf("Meta.Error = %q, want the entry body write failure", info.Header.Meta.Error)
	}

	// Non-capacity: no capacity event; the failure has its own event.
	capacityPage, err := st.ListSystemEvents(store.SystemEventFilter{Category: "capacity", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListSystemEvents(capacity) error = %v", err)
	}
	if len(capacityPage.Items) != 0 {
		t.Fatalf("non-capacity write failure wrote capacity events: %+v", capacityPage.Items)
	}
	page, err := st.ListSystemEvents(store.SystemEventFilter{Category: "recording_write_failed", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListSystemEvents(recording_write_failed) error = %v", err)
	}
	const fingerprint = "recording.write_failed"
	found := false
	for _, event := range page.Items {
		if event.Fingerprint != fingerprint {
			continue
		}
		found = true
		if event.Severity != "error" || event.TraceID != "" {
			t.Fatalf("write-failure event = %+v, want error without a trace id", event)
		}
		if event.Title != "Recording write failed" {
			t.Fatalf("write-failure event title = %q", event.Title)
		}
		for _, want := range []string{path, "write responses entry response body", "request_id=req-entry-eio"} {
			if !strings.Contains(event.Message, want) {
				t.Fatalf("write-failure event message = %q, want %q", event.Message, want)
			}
		}
	}
	if !found {
		t.Fatalf("no %s event; got %+v", fingerprint, page.Items)
	}

	logged := logs.String()
	for _, want := range []string{"Failed to write responses entry response body", path, "abort_error="} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log output = %q, want %q", logged, want)
		}
	}

	// The abandoned entry cassette is not resurrected by finalize.
	entry.finalize(http.StatusOK)
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("finalize resurrected an aborted entry cassette (stat err = %v)", statErr)
	}
	if err := filepath.Walk(recordDir, func(p string, fi os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !fi.IsDir() && strings.HasSuffix(p, ".http") {
			return errors.New("unexpected cassette left behind: " + p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
