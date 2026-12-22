package recorder

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// newFailureInfo prepares one cassette and then points its path at a directory
// that does not exist, so finalisation fails while preparing the recording
// itself succeeded. That is the shape of a disk or directory failure after the
// exchange was already recorded.
func newFailureInfo(t *testing.T, rec *Recorder) *LogInfo {
	t.Helper()
	body := []byte(`{"model":"gpt-4o","messages":[]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{
		SiteURL: "https://api.openai.com",
	}, body)
	if err != nil {
		t.Fatalf("PrepareLogFileWithOptionsAndBody() error = %v", err)
	}
	info.Path = filepath.Join(filepath.Dir(info.Path), "missing-finalize-dir", "recording.http")
	return info
}

func decodeFailureDetails(t *testing.T, event store.SystemEvent) map[string]any {
	t.Helper()
	var details map[string]any
	if err := json.Unmarshal(event.DetailsJSON, &details); err != nil {
		t.Fatalf("decode event details (%s): %v", event.DetailsJSON, err)
	}
	return details
}

func TestFinalizeFailureWritesSystemEventAndCoalesces(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rec := New(t.TempDir(), false, st)
	first := newFailureInfo(t, rec)
	if err := rec.SubmitLogFile(first); err == nil {
		t.Fatal("SubmitLogFile() succeeded for an unwritable cassette path")
	}
	page, err := st.ListSystemEvents(store.SystemEventFilter{Category: CategoryRecordingFinalizeFailed, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("finalize failure events = %d, want 1", len(page.Items))
	}
	event := page.Items[0]
	// A production finalize failure happens before the trace row exists, so
	// there is no trace id to attach; the request id and cassette path are the
	// correlation keys.
	if event.TraceID != "" {
		t.Fatalf("event TraceID = %q, want empty for a pre-index finalize failure", event.TraceID)
	}
	details := decodeFailureDetails(t, event)
	if details["trace_id"] != "" {
		t.Fatalf("event trace_id = %v, want empty for a pre-index finalize failure", details["trace_id"])
	}
	if details["cassette_path"] != first.Path {
		t.Fatalf("event cassette_path = %v, want %q", details["cassette_path"], first.Path)
	}
	if details["request_id"] != first.Header.Meta.RequestID {
		t.Fatalf("event request_id = %v, want %q", details["request_id"], first.Header.Meta.RequestID)
	}
	if reason, _ := details["reason"].(string); reason == "" {
		t.Fatalf("event reason is empty: %+v", details)
	}
	if !strings.Contains(event.Message, first.Path) {
		t.Fatalf("event message %q does not name the cassette path", event.Message)
	}
	if strings.Contains(event.Message, "trace_id=") {
		t.Fatalf("event message %q renders an empty trace_id", event.Message)
	}

	// A second failure of the same kind must coalesce into the same row rather
	// than writing one event per request.
	second := newFailureInfo(t, rec)
	if err := rec.SubmitLogFile(second); err == nil {
		t.Fatal("second SubmitLogFile() succeeded for an unwritable cassette path")
	}
	page, err = st.ListSystemEvents(store.SystemEventFilter{Category: CategoryRecordingFinalizeFailed, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("finalize failure events after repeat = %d, want 1 coalesced row", len(page.Items))
	}
	if page.Items[0].OccurrenceCount != 2 {
		t.Fatalf("event occurrence_count = %d, want 2", page.Items[0].OccurrenceCount)
	}
}

func TestAsyncFinalizerFailureWritesSystemEvent(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rec := New(t.TempDir(), false, st)
	rec.StartFinalizeWorkers()
	t.Cleanup(func() { _ = rec.Close(context.Background()) })

	info := newFailureInfo(t, rec)
	if err := rec.SubmitLogFile(info); err != nil {
		t.Fatalf("SubmitLogFile() error = %v, want the failure to be handled by the async worker", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		page, listErr := st.ListSystemEvents(store.SystemEventFilter{Category: CategoryRecordingFinalizeFailed, Page: 1, PageSize: 10})
		if listErr != nil {
			t.Fatalf("ListSystemEvents() error = %v", listErr)
		}
		if len(page.Items) == 1 {
			details := decodeFailureDetails(t, page.Items[0])
			if details["cassette_path"] != info.Path {
				t.Fatalf("event cassette_path = %v, want %q", details["cassette_path"], info.Path)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("async finalizer failure did not write a system event within 3s (events=%d)", len(page.Items))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestParseEnqueueFailureWritesSystemEvent(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rec := New(t.TempDir(), false, st)
	body := []byte(`{"model":"gpt-4o","messages":[]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, body)
	if err != nil {
		t.Fatalf("PrepareLogFileWithOptionsAndBody() error = %v", err)
	}
	if _, err := st.TransferExec(context.Background(), "DROP TABLE parse_jobs"); err != nil {
		t.Fatalf("DROP TABLE parse_jobs error = %v", err)
	}
	if err := rec.SubmitLogFile(info); err != nil {
		t.Fatalf("SubmitLogFile() error = %v, want the trace to stay recorded when only the parse enqueue fails", err)
	}

	page, err := st.ListSystemEvents(store.SystemEventFilter{Category: CategoryRecordingParseEnqueueFailed, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("parse enqueue failure events = %d, want 1", len(page.Items))
	}
	event := page.Items[0]
	if event.TraceID == "" {
		t.Fatal("parse enqueue failure event has no trace id")
	}
	if !strings.Contains(event.Message, "trace_id="+event.TraceID) {
		t.Fatalf("parse enqueue failure message %q does not carry trace id %q", event.Message, event.TraceID)
	}
	details := decodeFailureDetails(t, event)
	if details["cassette_path"] != info.Path {
		t.Fatalf("event cassette_path = %v, want %q", details["cassette_path"], info.Path)
	}
	if details["request_id"] != info.Header.Meta.RequestID {
		t.Fatalf("event request_id = %v, want %q", details["request_id"], info.Header.Meta.RequestID)
	}
	if reason, _ := details["reason"].(string); reason == "" {
		t.Fatalf("event reason is empty: %+v", details)
	}
}

// TestCapacityFailuresStayOwnedByCapacityEvent pins the single-owner rule for
// the #107 merge: a capacity-classified failure already writes its own capacity
// event, so the generic recording_prepare_failed / recording_finalize_failed
// events must not duplicate it.
func TestCapacityFailuresStayOwnedByCapacityEvent(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	stubFreeBytes(t, func(string) (int64, error) { return 100, nil })
	SetCapacityLimits(1<<62, 0)
	t.Cleanup(func() { SetCapacityLimits(0, 0) })

	rec := New(t.TempDir(), false, st)
	body := []byte(`{"model":"gpt-4o","messages":[]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	_, err = rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, body)
	if err == nil {
		t.Fatal("PrepareLogFileWithOptionsAndBody() accepted a recording under the free-space budget")
	}
	if !IsCapacityError(err) {
		t.Fatalf("low-disk error = %v, want a capacityError", err)
	}
	rec.RecordPrepareFailure(req, "proxy_pass", err)
	if page, listErr := st.ListSystemEvents(store.SystemEventFilter{Category: CategoryRecordingPrepareFailed, Page: 1, PageSize: 10}); listErr != nil {
		t.Fatalf("ListSystemEvents() error = %v", listErr)
	} else if len(page.Items) != 0 {
		t.Fatalf("low-disk prepare failure also wrote recording_prepare_failed: %+v", page.Items)
	}

	// Now make finalize fail by exceeding trace.response_body_limit_bytes. The
	// capacity guard owns that refusal too.
	SetCapacityLimits(0, 10)
	info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, body)
	if err != nil {
		t.Fatalf("PrepareLogFileWithOptionsAndBody() error = %v", err)
	}
	info.Header.Layout.ResBodyLen = 100
	if err := rec.SubmitLogFile(info); err == nil {
		t.Fatal("SubmitLogFile() accepted a response over the byte budget")
	}
	if page, listErr := st.ListSystemEvents(store.SystemEventFilter{Category: CategoryRecordingFinalizeFailed, Page: 1, PageSize: 10}); listErr != nil {
		t.Fatalf("ListSystemEvents() error = %v", listErr)
	} else if len(page.Items) != 0 {
		t.Fatalf("over-limit finalize failure also wrote recording_finalize_failed: %+v", page.Items)
	}
	if page, listErr := st.ListSystemEvents(store.SystemEventFilter{Category: "capacity", Page: 1, PageSize: 10}); listErr != nil {
		t.Fatalf("ListSystemEvents(capacity) error = %v", listErr)
	} else if len(page.Items) == 0 {
		t.Fatal("capacity guard wrote no capacity event")
	}
}
