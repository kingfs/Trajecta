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
	"syscall"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func capacityEventsByFingerprint(t *testing.T, st *store.Store) map[string]store.SystemEvent {
	t.Helper()
	page, err := st.ListSystemEvents(store.SystemEventFilter{Category: "capacity", Page: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	events := make(map[string]store.SystemEvent, len(page.Items))
	for _, event := range page.Items {
		events[event.Fingerprint] = event
	}
	return events
}

func requireCapacityEvent(t *testing.T, st *store.Store, fingerprint string) store.SystemEvent {
	t.Helper()
	events := capacityEventsByFingerprint(t, st)
	event, ok := events[fingerprint]
	if !ok {
		t.Fatalf("capacity event %q missing; got fingerprints %v", fingerprint, sortedKeys(events))
	}
	return event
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
	body := []byte(`{"model":"gpt-4o","messages":[]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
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
				const traceID = "trace-prepare-nospace"
				info, err := rec.PrepareLogFileWithOptionsAndBody(req, PrepareOptions{SiteURL: "https://api.openai.com", TraceID: traceID}, body)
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
				event := requireCapacityEvent(t, st, "recorder.capacity:write_no_space:"+traceID)
				if event.Severity != "error" || event.TraceID != traceID {
					t.Fatalf("write_no_space event = %+v, want error for trace %q", event, traceID)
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

				const traceID = "trace-finalize-nospace"
				rec := New(recordDir, false, st)
				err = rec.UpdateLogFile(&LogInfo{
					File: file,
					Path: path,
					Header: RecordHeader{
						Version: "LLM_PROXY_V3",
						Meta: MetaData{
							RequestID: "req-finalize-nospace",
							TraceID:   traceID,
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
				event := requireCapacityEvent(t, st, "recorder.capacity:write_no_space:"+traceID)
				if event.Severity != "error" || event.TraceID != traceID {
					t.Fatalf("write_no_space event = %+v, want error for trace %q", event, traceID)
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
	classified := rec.recordWriteFailure("trace-wrap", "mkdir", "/output", wrapped)
	if !isCapacityReason(classified, capacityReasonWriteNoSpace) {
		t.Fatalf("wrapped ENOSPC = %v, want write_no_space capacityError", classified)
	}
	if !errors.Is(classified, syscall.ENOSPC) {
		t.Fatalf("wrapped ENOSPC lost its cause: %v", classified)
	}
	if got := requireCapacityEvent(t, st, "recorder.capacity:write_no_space:trace-wrap"); !strings.Contains(got.Message, "/output") {
		t.Fatalf("event message = %q, want the path", got.Message)
	}

	ioErr := &os.PathError{Op: "write", Path: "/output", Err: syscall.EIO}
	plain := rec.recordWriteFailure("trace-eio", "write", "/output", ioErr)
	if plain != ioErr {
		t.Fatalf("non-capacity error = %v, want the original error", plain)
	}
	if events := capacityEventsByFingerprint(t, st); len(events) != 1 {
		t.Fatalf("non-capacity error wrote an extra capacity event: %v", sortedKeys(events))
	}
}
