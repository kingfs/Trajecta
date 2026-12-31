package recorder

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kingfs/Trajecta/internal/redaction"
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

// The recording write path goes through these seams so tests can inject a
// no-space error without having to fill the test machine's disk. Production
// uses the standard library calls.
var (
	openFileFunc  = os.OpenFile
	writeFileFunc = func(f *os.File, p []byte) (int, error) { return f.Write(p) }
	copyFileFunc  = func(dst *os.File, src *os.File) (int64, error) { return io.Copy(dst, src) }
)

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

const (
	capacityReasonFreeSpaceUnknown = "free_space_unknown"
	capacityReasonLowDiskSpace     = "low_disk_space"
	capacityReasonResponseTooLarge = "response_body_too_large"
	capacityReasonWriteNoSpace     = "write_no_space"
)

// capacityError marks a recording stopped by an explicit operator budget or by
// a filesystem that cannot accept the bytes. The caller writes a system event;
// the recording is refused rather than truncated, because a cassette is the
// evidence of record.
type capacityError struct {
	reason string
	detail string
	// err keeps the underlying filesystem error so errors.Is(err,
	// syscall.ENOSPC) still answers for callers that inspect the cause.
	err error
}

func (e *capacityError) Error() string {
	return fmt.Sprintf("recording refused by capacity policy: %s (%s)", e.reason, e.detail)
}

func (e *capacityError) Unwrap() error {
	return e.err
}

// capacityState values are the free-space state machine states. recovering is
// the sample-level transition state after the filesystem climbed back above the
// warning band: the recovery event is written once, on entering it, and the next
// normal sample clears it to normal without a second event.
type capacityState string

const (
	capacityStateNormal     capacityState = "normal"
	capacityStateNear       capacityState = "near"
	capacityStateHard       capacityState = "hard"
	capacityStateRecovering capacityState = "recovering"
	capacityStateUnknown    capacityState = "unknown"
)

const (
	// capacityCacheTTL bounds how often the request path calls statfs. A sample
	// is reused for this long, so N requests inside the window cost one probe.
	capacityCacheTTL = 5 * time.Second
	// capacityAlertInterval throttles a repeated alert while the state has not
	// changed. State transitions always write immediately. The interval is
	// deliberately much longer than the cache TTL: the cache saves the statfs
	// call, this saves the synchronous system-event write.
	capacityAlertInterval = 5 * time.Minute
)

// capacityManualCleanupHint is included in pressure events so an operator knows
// what to do next. Capacity pressure never deletes existing recordings; only
// the explicit operator command does.
const capacityManualCleanupHint = "existing cassettes are kept; reclaim space manually with `trajecta db cleanup retention` (dry run unless --apply)"

type capacityAlert struct {
	fingerprint string
	severity    string
	title       string
	message     string
}

type capacityObservation struct {
	state     capacityState
	available int64
	err       error
	dir       string
	minFree   int64
	alert     *capacityAlert
}

// capacityGuard is the per-Recorder free-space observer: a short-lived sample
// cache plus the normal/near/hard/recovering state machine that decides when an
// advisory event is worth writing. It only ever warns or refuses; it never
// deletes a recording.
type capacityGuard struct {
	mu          sync.Mutex
	now         func() time.Time // nil means time.Now; tests inject a fake clock
	minFree     int64
	dir         string
	available   int64
	sampleErr   error
	sampledAt   time.Time
	hasSample   bool
	state       capacityState
	lastAlertAt time.Time
}

func (g *capacityGuard) timeNow() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// reset forgets the cached sample and transition state (used when the
// free-space check is disabled so a later re-enable starts from a fresh
// observation). It never touches any file or event.
func (g *capacityGuard) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.minFree = 0
	g.dir = ""
	g.available = 0
	g.sampleErr = nil
	g.sampledAt = time.Time{}
	g.hasSample = false
	g.state = capacityStateNormal
	g.lastAlertAt = time.Time{}
}

// observe returns the current free-space observation, reusing the cached sample
// while it is fresh. At most one alert is returned per call and only when the
// state changed or the throttle window expired.
func (g *capacityGuard) observe(dir string, minFree int64, now time.Time) capacityObservation {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.minFree != minFree {
		// A policy change starts a fresh observation; carrying a cached sample
		// or transition state across it would alert on the wrong budget.
		g.minFree = minFree
		g.dir = dir
		g.hasSample = false
		g.state = capacityStateNormal
		g.lastAlertAt = time.Time{}
	} else if g.dir != dir {
		// The recorder's per-day output directory rolls over at midnight. It is
		// still the same recorder and filesystem, so re-sample but keep the
		// alert state: a rollover must not reset the throttle or re-alert.
		g.dir = dir
		g.hasSample = false
	}
	freshSample := false
	if !g.hasSample || now.Sub(g.sampledAt) >= capacityCacheTTL {
		available, err := freeBytesFunc(dir)
		g.available = available
		g.sampleErr = err
		g.sampledAt = now
		g.hasSample = true
		freshSample = true
	}

	obs := capacityObservation{
		available: g.available,
		err:       g.sampleErr,
		dir:       dir,
		minFree:   minFree,
	}
	obs.state = observeCapacityState(obs.available, obs.err, minFree)
	// State transitions and alerts are evaluated only on a fresh sample: a
	// cached sample repeats the same observation and must not consume a
	// transition (for example clearing recovering -> normal) or re-check the
	// throttle window.
	if freshSample {
		obs.alert = g.nextAlertLocked(obs, now)
	}
	return obs
}

func observeCapacityState(available int64, err error, minFree int64) capacityState {
	switch {
	case err != nil:
		// An unreadable filesystem must not silently disable the budget.
		return capacityStateUnknown
	case available < minFree:
		return capacityStateHard
	case available < minFree+minFree/10:
		return capacityStateNear
	default:
		return capacityStateNormal
	}
}

// nextAlertLocked advances the state machine and returns the alert that should
// be written, if any. The caller holds g.mu.
func (g *capacityGuard) nextAlertLocked(obs capacityObservation, now time.Time) *capacityAlert {
	previous := g.state
	if previous == "" {
		previous = capacityStateNormal
	}
	throttledRepeat := func() bool {
		return previous == obs.state && now.Sub(g.lastAlertAt) < capacityAlertInterval
	}

	var alert *capacityAlert
	switch obs.state {
	case capacityStateNormal:
		g.state = capacityStateNormal
		switch previous {
		case capacityStateNear, capacityStateHard, capacityStateUnknown:
			g.state = capacityStateRecovering
			alert = capacityRecoveryAlert(obs)
		}
		// previous recovering -> normal: one clean sample after the recovery
		// event, no second event.
	case capacityStateNear:
		g.state = capacityStateNear
		if !throttledRepeat() {
			alert = capacityNearAlert(obs)
		}
	case capacityStateHard:
		g.state = capacityStateHard
		if !throttledRepeat() {
			alert = capacityHardAlert(obs)
		}
	case capacityStateUnknown:
		g.state = capacityStateUnknown
		if !throttledRepeat() {
			alert = capacityUnknownAlert(obs)
		}
	}
	if alert != nil {
		g.lastAlertAt = now
	}
	return alert
}

func capacityNearAlert(obs capacityObservation) *capacityAlert {
	return &capacityAlert{
		fingerprint: "recorder.capacity:approaching_low_disk",
		severity:    "warning",
		title:       "Recording disk space is close to min_free_bytes",
		message: fmt.Sprintf("dir=%s available=%d min_free_bytes=%d; %s",
			obs.dir, obs.available, obs.minFree, capacityManualCleanupHint),
	}
}

func capacityHardAlert(obs capacityObservation) *capacityAlert {
	return &capacityAlert{
		fingerprint: "recorder.capacity:" + capacityReasonLowDiskSpace,
		severity:    "error",
		title:       "Recording stopped: " + capacityReasonLowDiskSpace,
		message: fmt.Sprintf("dir=%s available=%d min_free_bytes=%d; %s",
			obs.dir, obs.available, obs.minFree, capacityManualCleanupHint),
	}
}

func capacityUnknownAlert(obs capacityObservation) *capacityAlert {
	return &capacityAlert{
		fingerprint: "recorder.capacity:" + capacityReasonFreeSpaceUnknown,
		severity:    "error",
		title:       "Recording stopped: " + capacityReasonFreeSpaceUnknown,
		message:     fmt.Sprintf("dir=%s error=%v min_free_bytes=%d", obs.dir, obs.err, obs.minFree),
	}
}

func capacityRecoveryAlert(obs capacityObservation) *capacityAlert {
	return &capacityAlert{
		fingerprint: "recorder.capacity:recovered",
		severity:    "info",
		title:       "Recording disk space recovered",
		message:     fmt.Sprintf("dir=%s available=%d min_free_bytes=%d", obs.dir, obs.available, obs.minFree),
	}
}

// ensureFreeSpace refuses to start a recording when the output filesystem is
// below trace.min_free_bytes. Refusing is the documented degradation: the tail
// of a cassette is never dropped. It also drives the advisory state machine so
// the operator sees near-threshold, hard-stop and recovery events instead of one
// synchronous event per request.
func (r *Recorder) ensureFreeSpace(dir string) error {
	minFree, _ := CapacityLimits()
	if minFree <= 0 {
		// Zero keeps the historical behaviour: no probe and no event.
		r.capacity.reset()
		return nil
	}
	obs := r.capacity.observe(dir, minFree, r.capacity.timeNow())
	r.recordCapacityAlert(obs.alert)
	if obs.err != nil {
		// An unreadable filesystem must not silently disable the budget.
		return &capacityError{
			reason: capacityReasonFreeSpaceUnknown,
			detail: fmt.Sprintf("dir=%s: %v", dir, obs.err),
			err:    obs.err,
		}
	}
	if obs.available < minFree {
		return &capacityError{
			reason: capacityReasonLowDiskSpace,
			detail: fmt.Sprintf("dir=%s available=%d min_free_bytes=%d", dir, obs.available, minFree),
		}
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
	// Defensive: UpdateLogFile waits for the body writer before reaching this
	// check, but never close a file while a background body writer may still
	// reference it.
	r.AbortBodyWriter(info)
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
		reason: capacityReasonResponseTooLarge,
		detail: detail,
	}
}

// recordCapacityAlert writes one state-machine alert. A missing store is
// tolerated: the recorder can run without an index in tests. A write error is
// logged but does not rewind the state machine: the state and throttle window
// have already advanced, so the alert is retried on the next transition or
// window expiry (the same best-effort boundary as recordCapacityEvent).
func (r *Recorder) recordCapacityAlert(alert *capacityAlert) {
	if r == nil || r.store == nil || alert == nil {
		return
	}
	if _, err := r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: alert.fingerprint,
		Source:      "recorder",
		Category:    "capacity",
		Severity:    alert.severity,
		Title:       alert.title,
		Message:     alert.message,
	}); err != nil {
		slog.Warn("Failed to write capacity alert event", "fingerprint", alert.fingerprint, "error", err)
	}
}

// recordCapacityEvent makes a per-incident refusal operator-visible: a trace
// whose response exceeded the body budget, or a write that hit a full or
// over-quota filesystem. A missing store is tolerated.
func (r *Recorder) recordCapacityEvent(traceID string, cause error) {
	if r == nil || r.store == nil || cause == nil {
		return
	}
	var capacity *capacityError
	if !errors.As(cause, &capacity) {
		return
	}
	fingerprint := "recorder.capacity:" + capacity.reason
	if traceID != "" {
		fingerprint += ":" + traceID
	}
	if _, err := r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: fingerprint,
		Source:      "recorder",
		Category:    "capacity",
		Severity:    "error",
		Title:       "Recording stopped: " + capacity.reason,
		Message:     capacity.detail,
		TraceID:     traceID,
	}); err != nil {
		slog.Warn("Failed to write capacity event", "fingerprint", fingerprint, "error", err)
	}
}

// newWriteCapacityError classifies a filesystem write failure as a capacity
// event when the underlying error means "no space left" (ENOSPC, EDQUOT, or the
// platform equivalent). The detail carries the operation, path and errno only:
// never any recorded request or response bytes.
func newWriteCapacityError(op, path string, cause error) *capacityError {
	if cause == nil || !isNoSpaceError(cause) {
		return nil
	}
	return &capacityError{
		reason: capacityReasonWriteNoSpace,
		detail: redaction.MetadataText(fmt.Sprintf("%s %s: %v", op, path, cause)),
		err:    cause,
	}
}

// recordWriteFailure classifies a write failure and writes the capacity event
// when it was caused by a full or over-quota filesystem. Other failures are
// returned unchanged for the caller's own failure path.
func (r *Recorder) recordWriteFailure(traceID, op, path string, cause error) error {
	if capErr := newWriteCapacityError(op, path, cause); capErr != nil {
		r.recordCapacityEvent(traceID, capErr)
		return capErr
	}
	return cause
}

// closeAndRemovePartial closes the recording handle and removes the incomplete
// file. A missing file is fine: the failure may have happened before the file
// was created.
func closeAndRemovePartial(path string, f *os.File) error {
	if f != nil {
		_ = f.Close()
	}
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// recordingAbort is the outcome of aborting an incomplete recording. It keeps
// the classified result separate from the cleanup error so callers can decide
// whether a generic write-failure event is needed in addition to the capacity
// event (a capacity failure is owned by the capacity event; a non-capacity
// failure or a failed cleanup is not).
type recordingAbort struct {
	err        error
	capacity   *capacityError
	cleanupErr error
}

// abortRecordingFile closes and removes an incomplete recording. A no-space
// failure is classified as a capacity event (with the trace, path and errno);
// any other write failure still removes the partial file, because a truncated
// recording must never be presented as a cassette, and is returned unchanged.
func (r *Recorder) abortRecordingFile(traceID, path string, f *os.File, op string, cause error) recordingAbort {
	cleanupErr := closeAndRemovePartial(path, f)
	capErr := newWriteCapacityError(op, path, cause)
	if capErr == nil {
		result := cause
		if cleanupErr != nil {
			result = errors.Join(cause, fmt.Errorf("remove incomplete recording %s: %w", path, cleanupErr))
		}
		return recordingAbort{err: result, cleanupErr: cleanupErr}
	}
	if cleanupErr != nil {
		capErr.detail += redaction.MetadataText(fmt.Sprintf("; remove %s: %v", path, cleanupErr))
	}
	r.recordCapacityEvent(traceID, capErr)
	return recordingAbort{err: capErr, capacity: capErr, cleanupErr: cleanupErr}
}

// finalizeRecordingError handles a failure while rewriting a recording into its
// final cassette form. A no-space failure means the filesystem cannot hold the
// rewrite; the incomplete recording is closed and removed (never left as a
// half cassette) and recorded as a capacity event. Other finalize failures keep
// their existing behaviour and are returned unchanged.
func (r *Recorder) finalizeRecordingError(info *LogInfo, cause error) error {
	if info == nil || cause == nil || newWriteCapacityError("finalize", info.Path, cause) == nil {
		return cause
	}
	r.AbortBodyWriter(info)
	abort := r.abortRecordingFile(info.Header.Meta.TraceID, info.Path, info.File, "finalize", cause)
	info.File = nil
	return abort.err
}

const (
	categoryRecordingWriteFailed    = "recording_write_failed"
	fingerprintRecordingWriteFailed = "recording.write_failed"
)

// recordRecordingWriteFailure makes a write failure that is not owned by the
// capacity event operator-visible: non-no-space write errors and failures to
// remove the partial recording. A plain ENOSPC/EDQUOT abort with a successful
// cleanup writes only the capacity event (the single owner of capacity-classified
// failures); anything else additionally writes `recording_write_failed` so an
// EIO/EROFS failure or a leftover partial file is never silent.
func (r *Recorder) recordRecordingWriteFailure(info *LogInfo, op string, cause error, abort recordingAbort) {
	if r == nil || r.store == nil || info == nil || cause == nil {
		return
	}
	if op == "" {
		op = "write"
	}
	// Match the #41 metadata redaction boundary: a failure message is operator
	// metadata, not a place for a credential or token-shaped value that happened
	// to be in a path or filesystem error.
	cassettePath := redaction.MetadataText(info.Path)
	reason := redaction.MetadataText(cause.Error())
	if abort.cleanupErr != nil {
		reason += fmt.Sprintf("; cleanup: remove %s: %s", cassettePath, redaction.MetadataText(abort.cleanupErr.Error()))
	}
	message := fmt.Sprintf("stage=%s cassette=%s", op, cassettePath)
	// Production callers usually do not have a trace id yet (it is assigned
	// when the trace is indexed); the path and request id correlate the failure
	// until then. Include the trace in the message only when a caller knows one.
	traceID := info.Header.Meta.TraceID
	if traceID != "" {
		message += " trace_id=" + traceID
	}
	if requestID := info.Header.Meta.RequestID; requestID != "" {
		message += " request_id=" + requestID
	}
	message += ": " + reason
	if _, err := r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: fingerprintRecordingWriteFailed,
		Source:      "recorder",
		Category:    categoryRecordingWriteFailed,
		Severity:    "error",
		Title:       "Recording write failed",
		Message:     message,
		TraceID:     traceID,
	}); err != nil {
		slog.Warn("Failed to write recording write-failure event", "fingerprint", fingerprintRecordingWriteFailed, "error", err)
	}
}

// AbortIncompleteRecording closes and removes a recording whose write failed and
// clears LogInfo.File so the finaliser treats it as abandoned rather than
// trying to rewrite a half cassette. A no-space failure is classified as a
// capacityError and written to the capacity system events (reason, path and
// errno only). Non-capacity write failures and cleanup failures also write a
// `recording_write_failed` event so an EIO/EROFS failure or a partial file that
// could not be removed is never silent. The returned error carries the
// classified capacity error or the original failure (joined with cleanup
// errors when removal failed) so the caller can log/report it.
func (r *Recorder) AbortIncompleteRecording(info *LogInfo, op string, cause error) error {
	if info == nil {
		return cause
	}
	// Stop the async body writer before closing or removing the file: a
	// background write racing the close would either hit a closed descriptor or
	// leak its goroutine. Abort is idempotent and unblocks a Write waiting on
	// backpressure.
	r.AbortBodyWriter(info)
	if cause == nil {
		return nil
	}
	abort := r.abortRecordingFile(info.Header.Meta.TraceID, info.Path, info.File, op, cause)
	info.File = nil
	if info.Header.Meta.Error == "" {
		prefix := op
		if prefix == "" {
			prefix = "record"
		}
		info.Header.Meta.Error = prefix + ": " + cause.Error()
	}
	// The recording was abandoned, so no UpdateLogFile will run for it. Answer
	// any attached in-process observer now; otherwise a caller that was told a
	// recording was prepared would wait for its full finalize timeout.
	r.notifyFinalized(info, "")
	if abort.capacity == nil || abort.cleanupErr != nil {
		r.recordRecordingWriteFailure(info, op, cause, abort)
	}
	return abort.err
}
