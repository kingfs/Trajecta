package recorder

import (
	"fmt"
	"os"
	"sync/atomic"

	"github.com/kingfs/Trajecta/internal/store"
)

// Capacity limits are process-wide because the recorder is constructed in
// several places (server, tests) and the operator sets them once at startup
// from trace.min_free_bytes / trace.response_body_limit_bytes.
type capacityLimits struct {
	minFreeBytes           int64
	responseBodyLimitBytes int64
}

var currentCapacityLimits atomic.Pointer[capacityLimits]

// freeBytesFunc reports the free space on the filesystem holding a directory.
// It is a variable so the guard tests can simulate a filesystem instead of
// depending on the real free space of the machine they happen to run on.
var freeBytesFunc = freeBytes

// SetCapacityLimits applies trace.min_free_bytes and
// trace.response_body_limit_bytes. A zero value disables that check, which is
// the historical behaviour.
func SetCapacityLimits(minFreeBytes, responseBodyLimitBytes int64) {
	currentCapacityLimits.Store(&capacityLimits{minFreeBytes: minFreeBytes, responseBodyLimitBytes: responseBodyLimitBytes})
}

// CapacityLimits returns the configured limits (both zero when unset).
func CapacityLimits() (minFreeBytes int64, responseBodyLimitBytes int64) {
	limits := currentCapacityLimits.Load()
	if limits == nil {
		return 0, 0
	}
	return limits.minFreeBytes, limits.responseBodyLimitBytes
}

// capacityError marks a recording stopped by an explicit operator budget. The
// caller writes a system event; the recording is refused rather than truncated,
// because a cassette is the evidence of record.
type capacityError struct {
	reason string
	detail string
}

func (e *capacityError) Error() string {
	return fmt.Sprintf("recording refused by capacity policy: %s (%s)", e.reason, e.detail)
}

// ensureFreeSpace refuses to start a recording when the output filesystem is
// below trace.min_free_bytes. Refusing is the documented degradation: the tail
// of a cassette is never dropped.
func (r *Recorder) ensureFreeSpace(dir string) error {
	minFree, _ := CapacityLimits()
	if minFree <= 0 {
		return nil
	}
	available, err := freeBytesFunc(dir)
	if err != nil {
		// An unreadable filesystem must not silently disable the budget.
		return &capacityError{reason: "free_space_unknown", detail: err.Error()}
	}
	if available < minFree {
		return &capacityError{
			reason: "low_disk_space",
			detail: fmt.Sprintf("available=%d min_free_bytes=%d", available, minFree),
		}
	}
	// Approaching the budget is worth an operator warning even though recording
	// still succeeds; the refusal event is reserved for the hard stop.
	if available < minFree+minFree/10 {
		r.recordCapacityWarning(dir, available, minFree)
	}
	return nil
}

// ensureResponseBodyWithinLimit refuses a response larger than
// trace.response_body_limit_bytes and removes the record-first file, so the
// cassette tree never holds a recording that contradicts the policy. The
// recording file is closed before it is removed because some platforms refuse
// to unlink an open file; UpdateLogFile therefore only defers Close on the
// successful path.
func (r *Recorder) ensureResponseBodyWithinLimit(info *LogInfo) error {
	_, bodyLimit := CapacityLimits()
	if bodyLimit <= 0 || info == nil {
		return nil
	}
	if info.Header.Layout.ResBodyLen <= bodyLimit {
		return nil
	}
	detail := fmt.Sprintf("res_body_len=%d limit_bytes=%d", info.Header.Layout.ResBodyLen, bodyLimit)
	if info.File != nil {
		_ = info.File.Close()
	}
	if info.Path != "" {
		if err := os.Remove(info.Path); err != nil && !os.IsNotExist(err) {
			// Do not hide a left-behind recording behind a misleading "removed"
			// message: the event and the returned error both carry the reason.
			detail += fmt.Sprintf("; remove %s: %v", info.Path, err)
		}
	}
	return &capacityError{
		reason: "response_body_too_large",
		detail: detail,
	}
}

// recordCapacityEvent makes the refusal operator-visible. A missing store is
// tolerated: the recorder can run without an index in tests.
func (r *Recorder) recordCapacityEvent(traceID string, cause error) {
	if r == nil || r.store == nil || cause == nil {
		return
	}
	capacity, ok := cause.(*capacityError)
	if !ok {
		return
	}
	fingerprint := "recorder.capacity:" + capacity.reason
	if traceID != "" {
		fingerprint += ":" + traceID
	}
	_, _ = r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: fingerprint,
		Source:      "recorder",
		Category:    "capacity",
		Severity:    "error",
		Title:       "Recording stopped: " + capacity.reason,
		Message:     capacity.detail,
		TraceID:     traceID,
	})
}

// recordCapacityWarning is the "getting close" signal: recording continues, but
// the System page shows that the output filesystem is near the configured
// budget. The fingerprint coalesces repeats from the same window.
func (r *Recorder) recordCapacityWarning(dir string, available, minFree int64) {
	if r == nil || r.store == nil {
		return
	}
	_, _ = r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: "recorder.capacity:approaching_low_disk",
		Source:      "recorder",
		Category:    "capacity",
		Severity:    "warning",
		Title:       "Recording disk space is close to min_free_bytes",
		Message:     fmt.Sprintf("dir=%s available=%d min_free_bytes=%d", dir, available, minFree),
	})
}
