package proxy

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/store"
)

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
						TraceID:   "trace-entry-nospace",
						Time:      time.Now().UTC(),
						Method:    http.MethodPost,
					},
				},
			}
			entry := &responsesEntryRecorder{recorder: rec, logInfo: info, startedAt: time.Now()}

			previousWrite := responsesEntryWriteBody
			calls := 0
			responsesEntryWriteBody = func(f *os.File, data []byte) (int, error) {
				calls++
				if calls == 2 {
					return 0, &os.PathError{Op: "write", Path: f.Name(), Err: tc.errno}
				}
				return f.Write(data)
			}
			t.Cleanup(func() { responsesEntryWriteBody = previousWrite })

			// First chunk lands on disk; the second fails mid-response.
			entry.writeBody([]byte("first chunk"))
			if calls != 1 || info.File == nil {
				t.Fatalf("first chunk was not recorded before the injected failure (calls=%d)", calls)
			}
			entry.writeBody([]byte("second chunk"))
			if calls != 2 {
				t.Fatalf("write calls = %d, want 2", calls)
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
			if calls != 2 {
				t.Fatalf("write calls after abort = %d, want 2", calls)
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
			const fingerprint = "recorder.capacity:write_no_space:trace-entry-nospace"
			found := false
			for _, event := range page.Items {
				if event.Fingerprint != fingerprint {
					continue
				}
				found = true
				if event.Severity != "error" || event.TraceID != "trace-entry-nospace" {
					t.Fatalf("capacity event = %+v, want error for trace trace-entry-nospace", event)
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
		})
	}
}
