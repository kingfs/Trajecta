package recorder

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// TestAbortIncompleteRecordingRedactsFailureMetadata pins the #41-aligned
// metadata boundary for recording write failures: path and error text in the
// capacity / recording_write_failed events must not carry credential-shaped
// values, while the operation, request id and redaction marker stay visible.
func TestAbortIncompleteRecordingRedactsFailureMetadata(t *testing.T) {
	for _, tc := range []struct {
		name        string
		errno       syscall.Errno
		category    string
		fingerprint string
	}{
		{name: "write_failed", errno: syscall.EIO, category: "recording_write_failed", fingerprint: "recording.write_failed"},
		{name: "capacity", errno: syscall.ENOSPC, category: "capacity", fingerprint: "recorder.capacity:write_no_space"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			SetCapacityLimits(0, 0)
			t.Cleanup(func() { SetCapacityLimits(0, 0) })
			st, err := newTestStore(t.TempDir())
			if err != nil {
				t.Fatalf("newTestStore() error = %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })

			recordDir := t.TempDir()
			rec := New(recordDir, false, st)
			path := filepath.Join(recordDir, "api_key=sk-leak-secret.http")
			f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				t.Fatalf("stage partial recording: %v", err)
			}
			info := &LogInfo{
				File: f,
				Path: path,
				Header: RecordHeader{
					Version: "LLM_PROXY_V3",
					Meta: MetaData{
						RequestID: "req-redact",
						Time:      time.Now().UTC(),
						Method:    http.MethodPost,
					},
				},
			}
			cause := fmt.Errorf("write failed for Authorization: Bearer sk-live-token: %w",
				&os.PathError{Op: "write", Path: path, Err: tc.errno})
			abortErr := rec.AbortIncompleteRecording(info, "write redaction test", cause)
			if abortErr == nil || !errors.Is(abortErr, tc.errno) {
				t.Fatalf("AbortIncompleteRecording() error = %v, want underlying %v", abortErr, tc.errno)
			}
			if info.File != nil {
				t.Fatal("AbortIncompleteRecording kept LogInfo.File attached")
			}
			if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
				t.Fatalf("abort left the partial cassette behind (stat err = %v)", statErr)
			}

			event := requireEvent(t, st, tc.category, tc.fingerprint)
			for _, leaked := range []string{"sk-leak-secret", "sk-live-token"} {
				if strings.Contains(event.Message, leaked) {
					t.Fatalf("event message leaked %q: %s", leaked, event.Message)
				}
			}
			wants := []string{"REDACTED", "write redaction test"}
			if tc.category == "recording_write_failed" {
				wants = append(wants, "request_id=req-redact", "cassette=", "stage=write redaction test")
			}
			for _, want := range wants {
				if !strings.Contains(event.Message, want) {
					t.Fatalf("event message = %q, want %q", event.Message, want)
				}
			}

			otherCategory := "recording_write_failed"
			if tc.category == otherCategory {
				otherCategory = "capacity"
			}
			other, err := st.ListSystemEvents(store.SystemEventFilter{Category: otherCategory, Page: 1, PageSize: 20})
			if err != nil {
				t.Fatalf("ListSystemEvents(%s) error = %v", otherCategory, err)
			}
			if len(other.Items) != 0 {
				t.Fatalf("unexpected %s events: %+v", otherCategory, other.Items)
			}
		})
	}
}
