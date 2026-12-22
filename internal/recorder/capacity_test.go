package recorder

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func systemEventsByFingerprint(t *testing.T, st *store.Store, category string) map[string]store.SystemEvent {
	t.Helper()
	page, err := st.ListSystemEvents(store.SystemEventFilter{Category: category, Page: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("ListSystemEvents(category=%s) error = %v", category, err)
	}
	events := make(map[string]store.SystemEvent, len(page.Items))
	for _, event := range page.Items {
		events[event.Fingerprint] = event
	}
	return events
}

func capacityEventsByFingerprint(t *testing.T, st *store.Store) map[string]store.SystemEvent {
	t.Helper()
	return systemEventsByFingerprint(t, st, "capacity")
}

func requireEvent(t *testing.T, st *store.Store, category, fingerprint string) store.SystemEvent {
	t.Helper()
	events := systemEventsByFingerprint(t, st, category)
	event, ok := events[fingerprint]
	if !ok {
		t.Fatalf("%s event %q missing; got fingerprints %v", category, fingerprint, sortedKeys(events))
	}
	return event
}

func requireCapacityEvent(t *testing.T, st *store.Store, fingerprint string) store.SystemEvent {
	t.Helper()
	return requireEvent(t, st, "capacity", fingerprint)
}

func sortedKeys(events map[string]store.SystemEvent) []string {
	keys := make([]string, 0, len(events))
	for key := range events {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func listFilesUnder(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, relative)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	sort.Strings(files)
	return files
}

func prepareGuardTestRequest(t *testing.T, rec *Recorder) error {
	t.Helper()
	return prepareGuardTestRecording(rec)
}

func prepareGuardTestRecording(rec *Recorder) error {
	body := []byte(`{"model":"gpt-4o","messages":[]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, body)
	if info != nil && info.File != nil {
		_ = info.File.Close()
	}
	return err
}

// TestCapacityGuardCachesAndThrottlesStateAlerts covers A-lite: one statfs per
// cache window, one event per state transition or throttle window, recovery and
// low-disk events, and no deletion of existing cassettes.
func TestCapacityGuardCachesAndThrottlesStateAlerts(t *testing.T) {
	storeDir := t.TempDir()
	st, err := newTestStore(storeDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	SetCapacityLimits(1000, 0)
	t.Cleanup(func() { SetCapacityLimits(0, 0) })

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	free := int64(1050) // above the hard floor (1000), inside the 110% warning band
	probes := 0
	stubFreeBytes(t, func(string) (int64, error) {
		probes++
		return free, nil
	})

	recordDir := t.TempDir()
	sentinel := filepath.Join(recordDir, "existing-cassette.http")
	if err := os.WriteFile(sentinel, []byte("existing evidence"), 0o600); err != nil {
		t.Fatalf("stage sentinel cassette: %v", err)
	}
	rec := New(recordDir, false, st)
	rec.capacity.now = func() time.Time { return now }

	// First request enters the near state: one probe, one warning event.
	if err := prepareGuardTestRequest(t, rec); err != nil {
		t.Fatalf("near-threshold recording refused: %v", err)
	}
	if probes != 1 {
		t.Fatalf("free-space probes = %d after first request, want 1", probes)
	}
	near := requireCapacityEvent(t, st, "recorder.capacity:approaching_low_disk")
	if near.Severity != "warning" || near.OccurrenceCount != 1 {
		t.Fatalf("near event = %+v, want warning with occurrence 1", near)
	}

	// A burst inside the cache window costs no extra probe and no extra event.
	for i := 0; i < 5; i++ {
		now = now.Add(500 * time.Millisecond)
		if err := prepareGuardTestRequest(t, rec); err != nil {
			t.Fatalf("near-threshold recording refused during burst: %v", err)
		}
	}
	if probes != 1 {
		t.Fatalf("free-space probes = %d inside the cache window, want 1", probes)
	}
	near = requireCapacityEvent(t, st, "recorder.capacity:approaching_low_disk")
	if near.OccurrenceCount != 1 {
		t.Fatalf("near event occurrence = %d inside the cache window, want 1", near.OccurrenceCount)
	}

	// Past the cache TTL the probe refreshes, but the unchanged state stays
	// throttled: still one event occurrence.
	now = now.Add(3500 * time.Millisecond) // t0 + 6s: sample expired (5s), alert window (5m) not
	if err := prepareGuardTestRequest(t, rec); err != nil {
		t.Fatalf("near-threshold recording refused after TTL: %v", err)
	}
	if probes != 2 {
		t.Fatalf("free-space probes = %d after TTL, want 2", probes)
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:approaching_low_disk").OccurrenceCount; got != 1 {
		t.Fatalf("near event occurrence = %d after TTL refresh, want 1 (throttled)", got)
	}

	// Past the throttle window the still-near state alerts once more; the upsert
	// accumulates on the same row rather than adding a row per request.
	now = now.Add(capacityAlertInterval)
	if err := prepareGuardTestRequest(t, rec); err != nil {
		t.Fatalf("near-threshold recording refused after throttle window: %v", err)
	}
	if probes != 3 {
		t.Fatalf("free-space probes = %d after throttle window, want 3", probes)
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:approaching_low_disk").OccurrenceCount; got != 2 {
		t.Fatalf("near event occurrence = %d after throttle window, want 2", got)
	}

	// Dropping below the hard floor enters hard: recording is refused and one
	// error event is written; existing cassettes are untouched.
	free = 900
	now = now.Add(capacityCacheTTL)
	beforeHard := listFilesUnder(t, recordDir)
	if err := prepareGuardTestRequest(t, rec); err == nil {
		t.Fatal("recording accepted below min_free_bytes")
	} else if !isCapacityReason(err, capacityReasonLowDiskSpace) {
		t.Fatalf("low-disk error = %v, want capacityError reason low_disk_space", err)
	}
	hard := requireCapacityEvent(t, st, "recorder.capacity:low_disk_space")
	if hard.Severity != "error" || hard.OccurrenceCount != 1 {
		t.Fatalf("hard event = %+v, want error with occurrence 1", hard)
	}

	// Repeated hard-state requests keep failing closed but do not write an event
	// per request, and never delete anything already in the output directory.
	for i := 0; i < 3; i++ {
		now = now.Add(capacityCacheTTL)
		if err := prepareGuardTestRequest(t, rec); err == nil {
			t.Fatalf("request %d accepted below min_free_bytes", i)
		}
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:low_disk_space").OccurrenceCount; got != 1 {
		t.Fatalf("hard event occurrence = %d during throttle window, want 1", got)
	}
	afterHard := listFilesUnder(t, recordDir)
	for _, file := range beforeHard {
		if _, statErr := os.Stat(filepath.Join(recordDir, file)); statErr != nil {
			t.Fatalf("capacity pressure removed existing cassette %q: %v", file, statErr)
		}
	}
	for _, file := range afterHard {
		if strings.HasSuffix(file, ".http") {
			if _, statErr := os.Stat(filepath.Join(recordDir, file)); statErr != nil {
				t.Fatalf("hard-state refusal left or removed unexpected cassette %q: %v", file, statErr)
			}
		}
	}

	// Space comes back above the warning band: one recovery event, recording is
	// allowed again, and the next normal sample clears the recovering state
	// without a second event.
	free = 5000
	now = now.Add(capacityCacheTTL)
	if err := prepareGuardTestRequest(t, rec); err != nil {
		t.Fatalf("recording refused after free space recovered: %v", err)
	}
	recovered := requireCapacityEvent(t, st, "recorder.capacity:recovered")
	if recovered.Severity != "info" || recovered.OccurrenceCount != 1 {
		t.Fatalf("recovery event = %+v, want info with occurrence 1", recovered)
	}
	if rec.capacity.state != capacityStateRecovering {
		t.Fatalf("capacity state after recovery = %q, want recovering", rec.capacity.state)
	}
	now = now.Add(capacityCacheTTL)
	if err := prepareGuardTestRequest(t, rec); err != nil {
		t.Fatalf("recording refused on the clean sample after recovery: %v", err)
	}
	if rec.capacity.state != capacityStateNormal {
		t.Fatalf("capacity state after clean sample = %q, want normal", rec.capacity.state)
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:recovered").OccurrenceCount; got != 1 {
		t.Fatalf("recovery event occurrence = %d after clean sample, want 1", got)
	}

	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("sentinel cassette disappeared: %v", err)
	}
}

func isCapacityReason(err error, reason string) bool {
	var capacity *capacityError
	return errors.As(err, &capacity) && capacity.reason == reason
}

// TestCapacityGuardUnreadableFreeSpaceFailsClosedAndWarns pins that an
// unreadable statfs still refuses the recording (never fail-open), writes one
// throttled capacity event, and recovers once the filesystem is readable again.
func TestCapacityGuardUnreadableFreeSpaceFailsClosedAndWarns(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	SetCapacityLimits(1, 0)
	t.Cleanup(func() { SetCapacityLimits(0, 0) })

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	freeErr := os.ErrPermission
	stubFreeBytes(t, func(string) (int64, error) { return 0, freeErr })

	rec := New(t.TempDir(), false, st)
	rec.capacity.now = func() time.Time { return now }

	err = prepareGuardTestRequest(t, rec)
	if err == nil {
		t.Fatal("recording accepted when free space could not be measured")
	}
	if !isCapacityReason(err, capacityReasonFreeSpaceUnknown) {
		t.Fatalf("unreadable free-space error = %v, want capacityError reason free_space_unknown", err)
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("unreadable free-space error lost its cause: %v", err)
	}
	unknown := requireCapacityEvent(t, st, "recorder.capacity:free_space_unknown")
	if unknown.Severity != "error" || unknown.OccurrenceCount != 1 {
		t.Fatalf("unknown event = %+v, want error with occurrence 1", unknown)
	}
	if files := listFilesUnder(t, rec.OutputDir); len(files) != 0 {
		t.Fatalf("unreadable free space left files behind: %v", files)
	}

	// Repeated failures inside the throttle window stay fail-closed without a
	// second event occurrence.
	now = now.Add(capacityCacheTTL)
	if err := prepareGuardTestRequest(t, rec); err == nil {
		t.Fatal("recording accepted on repeated unreadable free space")
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:free_space_unknown").OccurrenceCount; got != 1 {
		t.Fatalf("unknown event occurrence = %d inside throttle window, want 1", got)
	}

	// Once statfs works again, one recovery event is written.
	freeErr = nil
	stubFreeBytes(t, func(string) (int64, error) { return 5000, nil })
	now = now.Add(capacityCacheTTL)
	if err := prepareGuardTestRequest(t, rec); err != nil {
		t.Fatalf("recording refused after free space became readable: %v", err)
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:recovered").OccurrenceCount; got != 1 {
		t.Fatalf("recovery event occurrence = %d, want 1", got)
	}
}

// TestCapacityGuardZeroLimitsKeepHistoricalBehaviour pins that trace.* defaults
// of 0 do not probe statfs and write no capacity events.
func TestCapacityGuardZeroLimitsKeepHistoricalBehaviour(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	SetCapacityLimits(0, 0)
	t.Cleanup(func() { SetCapacityLimits(0, 0) })

	probes := 0
	stubFreeBytes(t, func(string) (int64, error) {
		probes++
		return 0, errors.New("freeBytesFunc must not be called when min_free_bytes is 0")
	})
	rec := New(t.TempDir(), false, st)
	if err := prepareGuardTestRequest(t, rec); err != nil {
		t.Fatalf("PrepareLogFile refused with zero limits: %v", err)
	}
	if probes != 0 {
		t.Fatalf("free-space probes = %d with min_free_bytes=0, want 0", probes)
	}
	if events := capacityEventsByFingerprint(t, st); len(events) != 0 {
		t.Fatalf("zero limits wrote capacity events: %v", sortedKeys(events))
	}
}

// TestPrepareWriteNoSpaceIsClassifiedAndCleaned covers B for the prepare path:
// ENOSPC/EDQUOT at open or at either write step becomes a capacity event, returns
// a capacityError that still unwraps to the filesystem error, and leaves no
// partial cassette behind.
func TestPrepareWriteNoSpaceIsClassifiedAndCleaned(t *testing.T) {
	for _, tc := range []struct {
		name  string
		errno syscall.Errno
	}{
		{name: "ENOSPC", errno: syscall.ENOSPC},
		{name: "EDQUOT", errno: syscall.EDQUOT},
	} {
		for _, stage := range []string{"open", "headers", "body"} {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				SetCapacityLimits(0, 0)
				t.Cleanup(func() { SetCapacityLimits(0, 0) })

				st, err := newTestStore(t.TempDir())
				if err != nil {
					t.Fatalf("newTestStore() error = %v", err)
				}
				t.Cleanup(func() { _ = st.Close() })

				if stage == "open" {
					previousOpen := openFileFunc
					openFileFunc = func(name string, _ int, _ os.FileMode) (*os.File, error) {
						return nil, &os.PathError{Op: "open", Path: name, Err: tc.errno}
					}
					t.Cleanup(func() { openFileFunc = previousOpen })
				} else {
					previousWrite := writeFileFunc
					failOn := 1
					if stage == "body" {
						failOn = 2
					}
					calls := 0
					writeFileFunc = func(f *os.File, p []byte) (int, error) {
						calls++
						if calls == failOn {
							return 0, &os.PathError{Op: "write", Path: f.Name(), Err: tc.errno}
						}
						return f.Write(p)
					}
					t.Cleanup(func() { writeFileFunc = previousWrite })
				}

				rec := New(t.TempDir(), false, st)
				body := []byte(`{"model":"gpt-4o","messages":[]}`)
				req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
				if err != nil {
					t.Fatalf("NewRequest() error = %v", err)
				}
				// Production prepare callers do not set TraceID (it is assigned
				// when the trace is indexed), so the event fingerprint has no
				// trace suffix. See TestWriteNoSpaceWithKnownTraceUsesSuffix for
				// the optional suffix.
				info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, body)
				if err == nil {
					if info != nil && info.File != nil {
						_ = info.File.Close()
					}
					t.Fatal("PrepareLogFile accepted a recording whose write failed")
				}
				if !isCapacityReason(err, capacityReasonWriteNoSpace) {
					t.Fatalf("prepare error = %v, want capacityError reason write_no_space", err)
				}
				if !errors.Is(err, tc.errno) {
					t.Fatalf("prepare error lost the underlying %v: %v", tc.errno, err)
				}
				if files := listFilesUnder(t, rec.OutputDir); len(files) != 0 {
					t.Fatalf("failed prepare left files behind: %v", files)
				}
				event := requireCapacityEvent(t, st, "recorder.capacity:write_no_space")
				if event.Severity != "error" || event.TraceID != "" {
					t.Fatalf("write_no_space event = %+v, want error without a trace id", event)
				}
				if !strings.Contains(event.Message, rec.OutputDir) {
					t.Fatalf("write_no_space event message lacks the path: %q", event.Message)
				}
			})
		}
	}
}

// TestFinalizeWriteNoSpaceIsClassifiedAndCleaned covers B for the finalize
// rewrite: a no-space failure while writing the prelude or copying the record
// removes the incomplete cassette (and never leaves the rewrite temp file),
// writes a capacity event, and returns the classified error.
func TestFinalizeWriteNoSpaceIsClassifiedAndCleaned(t *testing.T) {
	for _, tc := range []struct {
		name  string
		errno syscall.Errno
	}{
		{name: "ENOSPC", errno: syscall.ENOSPC},
		{name: "EDQUOT", errno: syscall.EDQUOT},
	} {
		for _, stage := range []string{"prelude", "copy"} {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				SetCapacityLimits(0, 0)
				t.Cleanup(func() { SetCapacityLimits(0, 0) })

				st, err := newTestStore(t.TempDir())
				if err != nil {
					t.Fatalf("newTestStore() error = %v", err)
				}
				t.Cleanup(func() { _ = st.Close() })

				recordDir := t.TempDir()
				path := filepath.Join(recordDir, "trace.http")
				payload := "POST /v1/chat/completions HTTP/1.1\r\nHost: api.openai.com\r\nContent-Length: 2\r\n\r\n{}"
				if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
					t.Fatalf("stage record: %v", err)
				}
				file, err := os.OpenFile(path, os.O_RDWR, 0o600)
				if err != nil {
					t.Fatalf("open staged record: %v", err)
				}

				if stage == "prelude" {
					previousWrite := writeFileFunc
					writeFileFunc = func(f *os.File, _ []byte) (int, error) {
						return 0, &os.PathError{Op: "write", Path: f.Name(), Err: tc.errno}
					}
					t.Cleanup(func() { writeFileFunc = previousWrite })
				} else {
					previousCopy := copyFileFunc
					copyFileFunc = func(*os.File, *os.File) (int64, error) {
						return 0, &os.PathError{Op: "write", Path: path, Err: tc.errno}
					}
					t.Cleanup(func() { copyFileFunc = previousCopy })
				}

				rec := New(recordDir, false, st)
				err = rec.UpdateLogFile(&LogInfo{
					File: file,
					Path: path,
					Header: RecordHeader{
						Version: "LLM_PROXY_V3",
						Meta: MetaData{
							RequestID: "req-finalize-nospace",
							Time:      time.Now().UTC(),
							Method:    http.MethodPost,
						},
						Layout: LayoutInfo{ResBodyLen: int64(len(payload))},
					},
				})
				if err == nil {
					t.Fatal("UpdateLogFile accepted a finalize whose write failed")
				}
				if !isCapacityReason(err, capacityReasonWriteNoSpace) {
					t.Fatalf("finalize error = %v, want capacityError reason write_no_space", err)
				}
				if !errors.Is(err, tc.errno) {
					t.Fatalf("finalize error lost the underlying %v: %v", tc.errno, err)
				}
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Fatalf("failed finalize left an incomplete cassette (stat err = %v)", statErr)
				}
				if files := listFilesUnder(t, recordDir); len(files) != 0 {
					t.Fatalf("failed finalize left files behind: %v", files)
				}
				event := requireCapacityEvent(t, st, "recorder.capacity:write_no_space")
				if event.Severity != "error" || event.TraceID != "" {
					t.Fatalf("write_no_space event = %+v, want error without a trace id", event)
				}
				if !strings.Contains(event.Message, path) {
					t.Fatalf("write_no_space event message lacks the path: %q", event.Message)
				}
			})
		}
	}
}

// TestRecordWriteFailureClassifiesOnlyNoSpace pins the helper used for the
// mkdir/open branches: wrapped ENOSPC/EDQUOT classify, other I/O errors pass
// through unchanged without a capacity event.
func TestRecordWriteFailureClassifiesOnlyNoSpace(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rec := New(t.TempDir(), false, st)

	wrapped := fmt.Errorf("mkdir output: %w", &os.PathError{Op: "mkdir", Path: "/output", Err: syscall.ENOSPC})
	classified := rec.recordWriteFailure("", "mkdir", "/output", wrapped)
	if !isCapacityReason(classified, capacityReasonWriteNoSpace) {
		t.Fatalf("wrapped ENOSPC = %v, want write_no_space capacityError", classified)
	}
	if !errors.Is(classified, syscall.ENOSPC) {
		t.Fatalf("wrapped ENOSPC lost its cause: %v", classified)
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:write_no_space"); !strings.Contains(got.Message, "/output") {
		t.Fatalf("event message = %q, want the path", got.Message)
	}

	ioErr := &os.PathError{Op: "write", Path: "/output", Err: syscall.EIO}
	plain := rec.recordWriteFailure("", "write", "/output", ioErr)
	if plain != ioErr {
		t.Fatalf("non-capacity error = %v, want the original error", plain)
	}
	if events := capacityEventsByFingerprint(t, st); len(events) != 1 {
		t.Fatalf("non-capacity error wrote an extra capacity event: %v", sortedKeys(events))
	}
}

// TestWriteNoSpaceWithoutTraceCoalesces pins the production shape of a write
// failure: prepare/finalize callers do not know a trace id yet, so an explicit
// trace is absent and repeated write_no_space failures merge into one capacity
// event (occurrence_count accumulates) instead of one row per request.
func TestWriteNoSpaceWithoutTraceCoalesces(t *testing.T) {
	SetCapacityLimits(0, 0)
	t.Cleanup(func() { SetCapacityLimits(0, 0) })

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	previousWrite := writeFileFunc
	writeFileFunc = func(f *os.File, _ []byte) (int, error) {
		return 0, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC}
	}
	t.Cleanup(func() { writeFileFunc = previousWrite })

	rec := New(t.TempDir(), false, st)
	body := []byte(`{"model":"gpt-4o","messages":[]}`)
	for i := 0; i < 2; i++ {
		req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest() error = %v", err)
		}
		if _, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com"}, body); err == nil {
			t.Fatalf("prepare %d accepted a recording whose write failed", i)
		}
		if files := listFilesUnder(t, rec.OutputDir); len(files) != 0 {
			t.Fatalf("prepare %d left files behind: %v", i, files)
		}
	}

	events := capacityEventsByFingerprint(t, st)
	if len(events) != 1 {
		t.Fatalf("capacity events = %v, want exactly the trace-free write_no_space row", sortedKeys(events))
	}
	event, ok := events["recorder.capacity:write_no_space"]
	if !ok {
		t.Fatalf("events = %v, want recorder.capacity:write_no_space", sortedKeys(events))
	}
	if event.OccurrenceCount != 2 {
		t.Fatalf("occurrence count = %d, want 2 coalesced failures", event.OccurrenceCount)
	}
	if event.TraceID != "" {
		t.Fatalf("trace id = %q, want empty for a production prepare failure", event.TraceID)
	}
	if !strings.Contains(event.Message, rec.OutputDir) {
		t.Fatalf("event message = %q, want the cassette path", event.Message)
	}
}

// TestWriteNoSpaceWithKnownTraceUsesSuffix keeps the optional trace suffix
// covered: a caller that already knows a trace id gets a per-trace event, while
// production callers that do not set PreparedOptions.TraceID use the coalesced
// trace-free row above.
func TestWriteNoSpaceWithKnownTraceUsesSuffix(t *testing.T) {
	SetCapacityLimits(0, 0)
	t.Cleanup(func() { SetCapacityLimits(0, 0) })

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	previousWrite := writeFileFunc
	writeFileFunc = func(f *os.File, _ []byte) (int, error) {
		return 0, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC}
	}
	t.Cleanup(func() { writeFileFunc = previousWrite })

	rec := New(t.TempDir(), false, st)
	body := []byte(`{"model":"gpt-4o","messages":[]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	const traceID = "trace-explicit-nospace"
	if _, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com", TraceID: traceID}, body); err == nil {
		t.Fatal("prepare accepted a recording whose write failed")
	}
	event := requireCapacityEvent(t, st, "recorder.capacity:write_no_space:"+traceID)
	if event.TraceID != traceID {
		t.Fatalf("event trace id = %q, want %q", event.TraceID, traceID)
	}
	if _, exists := capacityEventsByFingerprint(t, st)["recorder.capacity:write_no_space"]; exists {
		t.Fatal("trace-bearing failure also wrote the trace-free fingerprint")
	}
}

// TestAbortIncompleteRecordingReportsNonCapacityAndCleanupFailures covers M-1
// at the recorder boundary: EIO/EROFS-style write failures and failed removals
// are visible as `recording_write_failed` events (with logs at the entry caller
// and at the capacity guard for DB errors), while a clean ENOSPC abort keeps
// its single capacity event.
func TestAbortIncompleteRecordingReportsNonCapacityAndCleanupFailures(t *testing.T) {
	t.Run("non-capacity EIO cleans the partial file and writes a failure event", func(t *testing.T) {
		SetCapacityLimits(0, 0)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })
		st, err := newTestStore(t.TempDir())
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })

		recordDir := t.TempDir()
		rec := New(recordDir, false, st)
		path := filepath.Join(recordDir, "entry.http")
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			t.Fatalf("stage partial recording: %v", err)
		}
		if _, err := f.Write([]byte("partial exchange")); err != nil {
			t.Fatalf("write partial recording: %v", err)
		}
		info := &LogInfo{
			File: f,
			Path: path,
			Header: RecordHeader{
				Version: "LLM_PROXY_V3",
				Meta: MetaData{
					RequestID: "req-abort-eio",
					Time:      time.Now().UTC(),
					Method:    http.MethodPost,
				},
			},
		}
		cause := &os.PathError{Op: "write", Path: path, Err: syscall.EIO}
		err = rec.AbortIncompleteRecording(info, "write responses entry response body", cause)
		if err == nil || !errors.Is(err, syscall.EIO) {
			t.Fatalf("AbortIncompleteRecording() error = %v, want the EIO cause", err)
		}
		var capacity *capacityError
		if errors.As(err, &capacity) {
			t.Fatalf("non-capacity failure was classified as capacity: %v", err)
		}
		if info.File != nil {
			t.Fatal("AbortIncompleteRecording kept LogInfo.File attached")
		}
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("EIO abort left the partial cassette behind (stat err = %v)", statErr)
		}
		if events := capacityEventsByFingerprint(t, st); len(events) != 0 {
			t.Fatalf("non-capacity failure wrote capacity events: %v", sortedKeys(events))
		}
		event := requireEvent(t, st, "recording_write_failed", "recording.write_failed")
		if event.Severity != "error" || event.TraceID != "" {
			t.Fatalf("write-failure event = %+v, want error without a trace id", event)
		}
		for _, want := range []string{path, "write responses entry response body", "request_id=req-abort-eio"} {
			if !strings.Contains(event.Message, want) {
				t.Fatalf("write-failure event message = %q, want %q", event.Message, want)
			}
		}
	})

	for _, tc := range []struct {
		name           string
		errno          syscall.Errno
		expectCapacity bool
	}{
		{name: "ENOSPC", errno: syscall.ENOSPC, expectCapacity: true},
		{name: "EIO", errno: syscall.EIO, expectCapacity: false},
	} {
		t.Run(tc.name+"/failed cleanup is reported and not hidden", func(t *testing.T) {
			SetCapacityLimits(0, 0)
			t.Cleanup(func() { SetCapacityLimits(0, 0) })
			st, err := newTestStore(t.TempDir())
			if err != nil {
				t.Fatalf("newTestStore() error = %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })

			recordDir := t.TempDir()
			rec := New(recordDir, false, st)
			// os.Remove refuses a non-empty directory: this exercises the
			// cleanup-failure path without relying on permissions or root.
			path := filepath.Join(recordDir, "cannot-remove.http")
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(path, "child"), []byte("x"), 0o600); err != nil {
				t.Fatalf("write child: %v", err)
			}
			handle, err := os.OpenFile(filepath.Join(recordDir, "handle"), os.O_RDWR|os.O_CREATE, 0o600)
			if err != nil {
				t.Fatalf("open handle: %v", err)
			}
			info := &LogInfo{
				File: handle,
				Path: path,
				Header: RecordHeader{
					Version: "LLM_PROXY_V3",
					Meta:    MetaData{RequestID: "req-cleanup-failure", Time: time.Now().UTC(), Method: http.MethodPost},
				},
			}
			cause := &os.PathError{Op: "write", Path: path, Err: tc.errno}
			err = rec.AbortIncompleteRecording(info, "write test", cause)
			if err == nil {
				t.Fatal("AbortIncompleteRecording() error = nil, want the failure and cleanup error")
			}
			if !errors.Is(err, tc.errno) {
				t.Fatalf("error = %v, want underlying %v", err, tc.errno)
			}
			if !strings.Contains(err.Error(), "remove") {
				t.Fatalf("error = %v, want the failed removal reported", err)
			}
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("cleanup failure was hidden: path disappeared (%v)", statErr)
			}
			if info.File != nil {
				t.Fatal("AbortIncompleteRecording kept LogInfo.File attached")
			}
			if tc.expectCapacity {
				if !isCapacityReason(err, capacityReasonWriteNoSpace) {
					t.Fatalf("error = %v, want write_no_space capacityError", err)
				}
				capacity := requireCapacityEvent(t, st, "recorder.capacity:write_no_space")
				if !strings.Contains(capacity.Message, "remove") {
					t.Fatalf("capacity event message = %q, want the failed removal", capacity.Message)
				}
			} else if events := capacityEventsByFingerprint(t, st); len(events) != 0 {
				t.Fatalf("non-capacity cleanup failure wrote capacity events: %v", sortedKeys(events))
			}
			failure := requireEvent(t, st, "recording_write_failed", "recording.write_failed")
			for _, want := range []string{path, "cleanup:", "remove"} {
				if !strings.Contains(failure.Message, want) {
					t.Fatalf("write-failure event message = %q, want %q", failure.Message, want)
				}
			}
		})
	}
}

// TestLifecycleFailureFilterSkipsCapacityErrors pins the contract the recording
// lifecycle events (recording_*_failed) rely on: every capacity-policy error this package
// returns is matched by errors.As(*capacityError), so lifecycle events can skip
// them and leave the capacity event as the single owner. Non-capacity errors
// still match no capacity type and keep their own lifecycle event.
func TestLifecycleFailureFilterSkipsCapacityErrors(t *testing.T) {
	SetCapacityLimits(0, 0)
	t.Cleanup(func() { SetCapacityLimits(0, 0) })
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rec := New(t.TempDir(), false, st)

	rec.capacity.now = func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }
	SetCapacityLimits(1000, 0)
	stubFreeBytes(t, func(string) (int64, error) { return 500, nil })
	lowDisk := rec.ensureFreeSpace(t.TempDir())

	stubFreeBytes(t, func(string) (int64, error) { return 0, os.ErrPermission })
	rec.capacity.reset()
	unknown := rec.ensureFreeSpace(t.TempDir())

	writeNoSpace := newWriteCapacityError("write", "/output/trace.http", &os.PathError{Op: "write", Path: "/output/trace.http", Err: syscall.ENOSPC})
	both := []struct {
		name string
		err  error
	}{
		{name: "low_disk_space", err: lowDisk},
		{name: "free_space_unknown", err: unknown},
		{name: "write_no_space", err: writeNoSpace},
	}
	SetCapacityLimits(0, 10)
	tooLargePath := filepath.Join(t.TempDir(), "too-large.http")
	if err := os.WriteFile(tooLargePath, []byte("partial"), 0o600); err != nil {
		t.Fatalf("stage over-limit recording: %v", err)
	}
	both = append(both, struct {
		name string
		err  error
	}{
		name: "response_body_too_large",
		err: rec.ensureResponseBodyWithinLimit(&LogInfo{
			Path:   tooLargePath,
			Header: RecordHeader{Layout: LayoutInfo{ResBodyLen: 100}},
		}),
	})

	for _, tc := range both {
		var capacity *capacityError
		if tc.err == nil || !errors.As(tc.err, &capacity) {
			t.Fatalf("%s: errors.As(*capacityError) = false for %v", tc.name, tc.err)
		}
	}
	var capacity *capacityError
	if errors.As(errors.New("write: input/output error"), &capacity) {
		t.Fatal("non-capacity error matched *capacityError")
	}
}

// TestCapacityGuardConcurrentRequestsThrottleStateEvents pins the state machine
// under concurrent request goroutines: one cached statfs observation and one
// state-transition event, while every request past the hard floor still fails
// closed.
func TestCapacityGuardConcurrentRequestsThrottleStateEvents(t *testing.T) {
	const workers = 32
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	t.Run("near allows every request with one probe and one event", func(t *testing.T) {
		SetCapacityLimits(1000, 0)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })
		st, err := newTestStore(t.TempDir())
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })

		var probes atomic.Int64
		stubFreeBytes(t, func(string) (int64, error) {
			probes.Add(1)
			return 1050, nil
		})
		rec := New(t.TempDir(), false, st)
		rec.capacity.now = func() time.Time { return fixedNow }
		dir := t.TempDir()

		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- rec.ensureFreeSpace(dir)
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Errorf("ensureFreeSpace() = %v, want nil in the near band", err)
			}
		}
		if got := probes.Load(); got != 1 {
			t.Fatalf("free-space probes = %d under concurrency, want 1", got)
		}
		near := requireCapacityEvent(t, st, "recorder.capacity:approaching_low_disk")
		if near.OccurrenceCount != 1 {
			t.Fatalf("near event occurrence = %d under concurrency, want 1", near.OccurrenceCount)
		}
	})

	t.Run("hard fails closed every request but writes one state event", func(t *testing.T) {
		SetCapacityLimits(1000, 0)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })
		st, err := newTestStore(t.TempDir())
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })

		var probes atomic.Int64
		stubFreeBytes(t, func(string) (int64, error) {
			probes.Add(1)
			return 500, nil
		})
		recordDir := t.TempDir()
		rec := New(recordDir, false, st)
		rec.capacity.now = func() time.Time { return fixedNow }

		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- prepareGuardTestRecording(rec)
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err == nil {
				t.Error("prepare accepted a recording below min_free_bytes under concurrency")
				continue
			}
			if !isCapacityReason(err, capacityReasonLowDiskSpace) {
				t.Errorf("error = %v, want capacityError reason low_disk_space", err)
			}
		}
		if got := probes.Load(); got != 1 {
			t.Fatalf("free-space probes = %d under concurrency, want 1", got)
		}
		hard := requireCapacityEvent(t, st, "recorder.capacity:low_disk_space")
		if hard.OccurrenceCount != 1 {
			t.Fatalf("hard event occurrence = %d under concurrency, want 1", hard.OccurrenceCount)
		}
		if files := listFilesUnder(t, recordDir); len(files) != 0 {
			t.Fatalf("hard-state requests left files behind: %v", files)
		}
	})
}
