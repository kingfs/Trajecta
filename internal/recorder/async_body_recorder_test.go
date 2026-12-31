package recorder

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// prepareAsyncBodyRecording stages a valid request record plus the synchronous
// response separator/header, leaving the response body to the async writer.
func prepareAsyncBodyRecording(t *testing.T, rec *Recorder) *LogInfo {
	t.Helper()
	reqBody := []byte(`{"model":"gpt-4o","messages":[]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, reqBody)
	if err != nil {
		t.Fatalf("PrepareLogFileWithOptionsAndBody() error = %v", err)
	}
	t.Cleanup(func() {
		if info.File != nil {
			_ = info.File.Close()
		}
	})
	const responseHead = "\nHTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	n, err := info.File.Write([]byte(responseHead))
	if err != nil {
		t.Fatalf("write staged response header: %v", err)
	}
	info.Header.Layout.ResHeaderLen = int64(n)
	info.Header.Layout.IsStream = false
	info.Header.Meta.StatusCode = http.StatusOK
	return info
}

func TestUpdateLogFileWaitsForAsyncBodyWriterBeforeRewrite(t *testing.T) {
	rec := New(t.TempDir(), false, nil)
	info := prepareAsyncBodyRecording(t, rec)

	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWriter := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseWriter()
	var blockOnce sync.Once
	writeFn := func(f *os.File, data []byte) (int, error) {
		blockOnce.Do(func() {
			close(firstStarted)
			<-release
		})
		return f.Write(data)
	}
	writer := rec.BeginBodyWriter(info, "write response body to cassette", writeFn)
	if writer == nil {
		t.Fatal("BeginBodyWriter() returned nil")
	}
	if _, err := writer.Write([]byte("first-")); err != nil {
		t.Fatalf("Write(first) error = %v", err)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background body writer never started")
	}
	if _, err := writer.Write([]byte("second")); err != nil {
		t.Fatalf("Write(second) error = %v", err)
	}
	info.Header.Layout.ResBodyLen = int64(len("first-second"))

	done := make(chan error, 1)
	go func() { done <- rec.UpdateLogFile(info) }()
	select {
	case err := <-done:
		t.Fatalf("UpdateLogFile returned before the async body writer finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	releaseWriter()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("UpdateLogFile() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("UpdateLogFile did not return after the body writer finished")
	}
	if info.PendingBody != nil {
		t.Fatal("UpdateLogFile left the pending body writer attached")
	}

	content, err := os.ReadFile(info.Path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	const wantTail = "\nHTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\nfirst-second"
	if !bytes.HasSuffix(content, []byte(wantTail)) {
		t.Fatalf("cassette does not end with the synchronous header followed by the complete ordered body (tail=%q)", tailBytes(content, 160))
	}
	if _, err := recordfile.ParsePrelude(content); err != nil {
		t.Fatalf("ParsePrelude() error = %v", err)
	}
}

func tailBytes(content []byte, limit int) string {
	if len(content) <= limit {
		return string(content)
	}
	return string(content[len(content)-limit:])
}

func TestUpdateLogFileAbortsWhenAsyncBodyWriterFails(t *testing.T) {
	cases := []struct {
		name        string
		errno       syscall.Errno
		category    string
		fingerprint string
	}{
		{name: "ENOSPC", errno: syscall.ENOSPC, category: "capacity", fingerprint: "recorder.capacity:write_no_space"},
		{name: "EDQUOT", errno: syscall.EDQUOT, category: "capacity", fingerprint: "recorder.capacity:write_no_space"},
		{name: "EIO", errno: syscall.EIO, category: "recording_write_failed", fingerprint: "recording.write_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := newTestStore(t.TempDir())
			if err != nil {
				t.Fatalf("newTestStore() error = %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })

			rec := New(t.TempDir(), false, st)
			info := prepareAsyncBodyRecording(t, rec)
			writer := rec.BeginBodyWriter(info, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
				return 0, &os.PathError{Op: "write", Path: f.Name(), Err: tc.errno}
			})
			if writer == nil {
				t.Fatal("BeginBodyWriter() returned nil")
			}
			if _, err := writer.Write([]byte("payload")); err != nil {
				t.Fatalf("Write() error = %v", err)
			}
			info.Header.Layout.ResBodyLen = int64(len("payload"))

			// SubmitLogFile finalises inline until the workers are started, so
			// this exercises the same UpdateLogFile path a finalize worker runs.
			err = rec.SubmitLogFile(info)
			if err == nil {
				t.Fatal("SubmitLogFile() succeeded despite a failed async body write")
			}
			if !errors.Is(err, tc.errno) {
				t.Fatalf("SubmitLogFile() error = %v, want the underlying %v", err, tc.errno)
			}
			if got := IsCapacityError(err); got != (tc.category == "capacity") {
				t.Fatalf("IsCapacityError(%v) = %v, want %v", err, got, tc.category == "capacity")
			}
			if info.File != nil {
				t.Fatal("failed async body write left LogInfo.File attached")
			}
			if info.PendingBody != nil {
				t.Fatal("failed async body write left PendingBody attached")
			}
			if files := listFilesUnder(t, rec.OutputDir); len(files) != 0 {
				t.Fatalf("failed async body write left cassette files behind: %v", files)
			}

			events := systemEventsByFingerprint(t, st, tc.category)
			event, ok := events[tc.fingerprint]
			if !ok {
				t.Fatalf("%s event %q missing; got %v", tc.category, tc.fingerprint, sortedKeys(events))
			}
			if event.Severity != "error" {
				t.Fatalf("event severity = %q, want error", event.Severity)
			}
			for _, want := range []string{"write response body to cassette", ".http", tc.errno.Error()} {
				if !strings.Contains(event.Message, want) {
					t.Fatalf("event message = %q, want %q", event.Message, want)
				}
			}
			// The owning capacity/recording_write_failed event must be the only
			// owner: no second finalize/prepare failure event.
			for _, absent := range []string{"capacity", "recording_write_failed", CategoryRecordingFinalizeFailed, CategoryRecordingPrepareFailed} {
				if absent == tc.category {
					continue
				}
				page, err := st.ListSystemEvents(store.SystemEventFilter{Category: absent, Page: 1, PageSize: 20})
				if err != nil {
					t.Fatalf("ListSystemEvents(%s) error = %v", absent, err)
				}
				if len(page.Items) != 0 {
					t.Fatalf("unexpected %s events: %+v", absent, page.Items)
				}
			}

			page, err := st.ListRoutingPage(1, 20, store.ListFilter{})
			if err != nil {
				t.Fatalf("ListRoutingPage() error = %v", err)
			}
			if page.Total != 0 {
				t.Fatalf("failed async body write indexed %d trace rows: %+v", page.Total, page.Items)
			}
		})
	}
}

func TestAbortIncompleteRecordingStopsPendingBodyWriterBeforeClose(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rec := New(t.TempDir(), false, st)
	info := prepareAsyncBodyRecording(t, rec)

	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWriter := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseWriter()
	var calls atomic.Int32
	var blockOnce sync.Once
	writer := rec.BeginBodyWriter(info, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
		calls.Add(1)
		blockOnce.Do(func() {
			close(firstStarted)
			<-release
		})
		return f.Write(data)
	})
	if writer == nil {
		t.Fatal("BeginBodyWriter() returned nil")
	}
	if _, err := writer.Write([]byte("first")); err != nil {
		t.Fatalf("Write(first) error = %v", err)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background body writer never started")
	}
	if _, err := writer.Write([]byte("queued")); err != nil {
		t.Fatalf("Write(queued) error = %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rec.AbortIncompleteRecording(info, "write response body to cassette",
			&os.PathError{Op: "write", Path: info.Path, Err: syscall.EIO})
	}()
	// AbortIncompleteRecording stops the writer before closing/removing the file;
	// the in-flight write is allowed to finish first.
	waitForAsyncBodyState(t, writer, asyncBodyAborted)
	releaseWriter()
	var abortErr error
	select {
	case abortErr = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("AbortIncompleteRecording did not return after the writer stopped")
	}
	if !errors.Is(abortErr, syscall.EIO) {
		t.Fatalf("AbortIncompleteRecording() error = %v, want EIO", abortErr)
	}
	if info.File != nil || info.PendingBody != nil {
		t.Fatalf("abort left file=%v pending=%v attached", info.File != nil, info.PendingBody != nil)
	}
	if _, err := os.Stat(info.Path); !os.IsNotExist(err) {
		t.Fatalf("aborted cassette still exists (stat err = %v)", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("low-level write calls = %d, want 1 (queued chunk discarded, no write after close)", got)
	}
	if _, err := writer.Write([]byte("late")); !errors.Is(err, ErrBodyWriterAborted) {
		t.Fatalf("Write after abort error = %v, want ErrBodyWriterAborted", err)
	}
	requireEvent(t, st, "recording_write_failed", "recording.write_failed")
}

func TestRecorderCloseStopsTrackedPendingBodyWriter(t *testing.T) {
	rec := New(t.TempDir(), false, nil)
	info := prepareAsyncBodyRecording(t, rec)

	written := make(chan struct{})
	var once sync.Once
	writer := rec.BeginBodyWriter(info, "write response body to cassette", func(f *os.File, data []byte) (int, error) {
		n, err := f.Write(data)
		once.Do(func() { close(written) })
		return n, err
	})
	if writer == nil {
		t.Fatal("BeginBodyWriter() returned nil")
	}
	if _, err := writer.Write([]byte("partial")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	select {
	case <-written:
	case <-time.After(2 * time.Second):
		t.Fatal("background body writer never wrote the chunk")
	}

	// The writer is now idle and tracked by the recorder. Close must stop it so
	// shutdown cannot leak the goroutine or write after the file is closed.
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := writer.Write([]byte("after-close")); !errors.Is(err, ErrBodyWriterAborted) {
		t.Fatalf("Write after Close error = %v, want ErrBodyWriterAborted", err)
	}
	if err := writer.Wait(); !errors.Is(err, ErrBodyWriterAborted) {
		t.Fatalf("Wait() after Close error = %v, want ErrBodyWriterAborted", err)
	}
}
