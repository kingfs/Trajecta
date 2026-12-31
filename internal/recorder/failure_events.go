package recorder

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/redaction"
	"github.com/kingfs/Trajecta/internal/store"
)

// Recording failure event categories. A cassette is the evidence of record, so
// a failure to start, finalise or enqueue parsing for one is operator-visible in
// system_events instead of existing only as a log line.
const (
	CategoryRecordingPrepareFailed      = "recording_prepare_failed"
	CategoryRecordingFinalizeFailed     = "recording_finalize_failed"
	CategoryRecordingParseEnqueueFailed = "recording_parse_enqueue_failed"
)

// One fingerprint per category coalesces repeated failures into a single inbox
// row that accumulates occurrence_count. A broken output filesystem would
// otherwise write one event per request and bury every other operator signal.
const (
	fingerprintRecordingPrepareFailed      = "recording.prepare_failed"
	fingerprintRecordingFinalizeFailed     = "recording.finalize_failed"
	fingerprintRecordingParseEnqueueFailed = "recording.parse_enqueue_failed"
)

// IsCapacityError reports whether a recording failure was classified by the
// recorder's capacity guard. Capacity-classified failures already write their
// own `capacity` system event, so the generic recording_* helpers skip them:
// the capacity event is the single owner of capacity alerts.
func IsCapacityError(err error) bool {
	var capacity *capacityError
	return errors.As(err, &capacity)
}

// RecordPrepareFailure makes a failed attempt to start a cassette recording
// visible to operators. stage names the caller that failed (for example
// responses_entry or proxy_pass); the request id is the Responses request-audit
// id when present, else the client-supplied X-Client-Request-Id, else a fresh
// event id. The details carry the request path and redacted reason, never a
// request body or header value. A capacity-classified cause is skipped because
// the capacity guard already recorded the single capacity event.
func (r *Recorder) RecordPrepareFailure(req *http.Request, stage string, cause error) {
	if r == nil || r.store == nil || cause == nil {
		return
	}
	if IsCapacityError(cause) {
		return
	}
	stage = strings.TrimSpace(stage)
	if stage == "" {
		stage = "unknown"
	}
	endpoint := ""
	clientRequestID := ""
	clientIP := ""
	if req != nil {
		if req.URL != nil {
			endpoint = req.URL.Path
		}
		if req.Header != nil {
			clientRequestID = strings.TrimSpace(req.Header.Get("X-Client-Request-Id"))
		}
		clientIP = strings.TrimSpace(req.RemoteAddr)
	}
	requestID := strings.TrimSpace(requestAuditIDFromRequest(req))
	if requestID == "" {
		requestID = clientRequestID
	}
	if requestID == "" {
		requestID = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	reason := redaction.MetadataText(cause.Error())
	_, _ = r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: fingerprintRecordingPrepareFailed,
		Source:      "recorder",
		Category:    CategoryRecordingPrepareFailed,
		Severity:    "error",
		Title:       "Recording prepare failed",
		Message:     fmt.Sprintf("stage=%s endpoint=%s request_id=%s: %s", stage, endpoint, requestID, reason),
		DetailsJSON: marshalRecordingFailureDetails(map[string]any{
			"stage":             stage,
			"endpoint":          endpoint,
			"request_id":        requestID,
			"client_request_id": clientRequestID,
			"reason":            reason,
			"client_ip":         clientIP,
		}),
	})
}

// finalizeWithEvents runs UpdateLogFile and records any finalise failure as a
// system event. Both the inline path and the async finalizer workers call it,
// so a failed prelude rewrite or trace-index upsert cannot stay log-only.
func (r *Recorder) finalizeWithEvents(info *LogInfo) error {
	err := r.UpdateLogFile(info)
	if err != nil {
		if info != nil && info.Header.Meta.Error == "" {
			// A capacity or finalization failure has no client-visible error
			// text otherwise; surface the redacted cause to the in-process
			// observer so a caller can tell "no trace" apart from "no error".
			info.Header.Meta.Error = redaction.MetadataText(err.Error())
		}
		// A failed finalization still answers an observer waiting on this
		// recording; the trace id is absent and the notification's Error carries
		// whatever the recording had at that point.
		r.notifyFinalized(info, info.Header.Meta.TraceID)
		// A failed async body write is owned by AbortIncompleteRecording, which
		// already wrote the single capacity or recording_write_failed event;
		// adding recording_finalize_failed here would double-report it.
		var bodyFailure *bodyWriteAbortError
		if !errors.As(err, &bodyFailure) {
			r.recordFinalizeFailure(info, err)
		}
	}
	return err
}

func (r *Recorder) recordFinalizeFailure(info *LogInfo, cause error) {
	if r == nil || r.store == nil || info == nil || cause == nil {
		return
	}
	if IsCapacityError(cause) {
		return
	}
	meta := info.Header.Meta
	// Finalize failures happen while the prelude is being rewritten or before
	// the trace row exists, so production almost always has no trace id yet.
	// Carry it only when a caller already knows one; the request id and
	// cassette path are what operators can correlate.
	traceID := strings.TrimSpace(meta.TraceID)
	requestID := strings.TrimSpace(meta.RequestID)
	reason := redaction.MetadataText(cause.Error())
	cassettePath := redaction.MetadataText(info.Path)
	message := fmt.Sprintf("cassette=%s request_id=%s: %s", cassettePath, requestID, reason)
	if traceID != "" {
		message = fmt.Sprintf("cassette=%s trace_id=%s request_id=%s: %s", cassettePath, traceID, requestID, reason)
	}
	_, _ = r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: fingerprintRecordingFinalizeFailed,
		Source:      "recorder",
		Category:    CategoryRecordingFinalizeFailed,
		Severity:    "error",
		Title:       "Recording finalize failed",
		Message:     message,
		TraceID:     traceID,
		Model:       strings.TrimSpace(meta.Model),
		DetailsJSON: marshalRecordingFailureDetails(map[string]any{
			"stage":             "finalize",
			"cassette_path":     cassettePath,
			"trace_id":          traceID,
			"request_id":        requestID,
			"client_request_id": strings.TrimSpace(meta.ClientRequestID),
			"request_audit_id":  strings.TrimSpace(meta.RequestAuditID),
			"endpoint":          meta.Endpoint,
			"model":             meta.Model,
			"reason":            reason,
		}),
	})
}

// recordParseEnqueueFailure makes a trace whose cassette and index row were
// written but whose parse job could not be queued visible. The trace is already
// indexed at this point, so the event carries the trace id.
func (r *Recorder) recordParseEnqueueFailure(traceID string, info *LogInfo, cause error) {
	if r == nil || r.store == nil || info == nil || cause == nil {
		return
	}
	meta := info.Header.Meta
	traceID = strings.TrimSpace(traceID)
	requestID := strings.TrimSpace(meta.RequestID)
	reason := redaction.MetadataText(cause.Error())
	cassettePath := redaction.MetadataText(info.Path)
	message := fmt.Sprintf("cassette=%s request_id=%s: %s", cassettePath, requestID, reason)
	if traceID != "" {
		message = fmt.Sprintf("trace_id=%s cassette=%s request_id=%s: %s", traceID, cassettePath, requestID, reason)
	}
	_, _ = r.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: fingerprintRecordingParseEnqueueFailed,
		Source:      "recorder",
		Category:    CategoryRecordingParseEnqueueFailed,
		Severity:    "error",
		Title:       "Trace parse job enqueue failed",
		Message:     message,
		TraceID:     traceID,
		Model:       strings.TrimSpace(meta.Model),
		DetailsJSON: marshalRecordingFailureDetails(map[string]any{
			"stage":             "parse_enqueue",
			"cassette_path":     cassettePath,
			"trace_id":          traceID,
			"request_id":        requestID,
			"client_request_id": strings.TrimSpace(meta.ClientRequestID),
			"request_audit_id":  strings.TrimSpace(meta.RequestAuditID),
			"endpoint":          meta.Endpoint,
			"model":             meta.Model,
			"reason":            reason,
		}),
	})
}

func marshalRecordingFailureDetails(details map[string]any) json.RawMessage {
	encoded, err := json.Marshal(details)
	if err != nil {
		return nil
	}
	return encoded
}
