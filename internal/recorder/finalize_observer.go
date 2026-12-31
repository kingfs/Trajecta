package recorder

import (
	"context"
	"net/http"
	"strings"

	"github.com/kingfs/Trajecta/internal/redaction"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/usage"
)

// FinalizeNotification is the snapshot a finalize observer receives once one
// recorded exchange has been indexed. It exists for in-process callers - the
// Monitor playground is the first one - that need the trace id and the outcome
// of a request they just sent through the proxy without reading the index
// afterwards.
//
// The snapshot carries only facts that are already stored on the recording; it
// never includes the request or response body, and MaskAudit keeps the
// replacement pairs internal (callers must summarize them, not echo them).
type FinalizeNotification struct {
	TraceID                 string
	ExchangeKind            string
	SelectedUpstreamID      string
	SelectedUpstreamBaseURL string
	Model                   string
	Provider                string
	Endpoint                string
	StatusCode              int
	DurationMs              int64
	TTFTMs                  int64
	Usage                   usage.Usage
	MaskAudit               []store.CredentialMaskAuditRecord
	CassettePath            string
	Error                   string
}

// FinalizeObserver is the pair of hooks a caller may attach to a request
// context. Prepared fires synchronously when a recording is created (so a
// caller that has not seen it can skip waiting); Finalized fires once per
// recording when its cassette has been indexed, or with an empty trace id when
// finalization failed. Callbacks run on the request goroutine (Prepared) or a
// finalize worker (Finalized), so they must be non-blocking and must not panic.
type FinalizeObserver struct {
	// Prepared fires synchronously when a client-facing recording is created
	// (so a caller that has not seen it can skip waiting).
	Prepared func()
	// ModelPrepared fires synchronously when an internal model-call child
	// recording is created. A caller that collects metadata from a local
	// Responses request uses this to wait for all child recordings, not only
	// the entry recording: the entry is submitted last but the finalize queue
	// runs workers concurrently, so the child may finish after the entry.
	ModelPrepared func()
	Finalized     func(FinalizeNotification)
}

type finalizeObserverContextKey struct{}

// WithFinalizeObserver attaches observer to ctx. The proxy reads it from the
// request context when it prepares a cassette, so the observer travels with
// the request without changing the proxy's call signatures.
func WithFinalizeObserver(ctx context.Context, observer FinalizeObserver) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, finalizeObserverContextKey{}, observer)
}

// FinalizeObserverFromContext returns the observer attached to ctx.
func FinalizeObserverFromContext(ctx context.Context) (FinalizeObserver, bool) {
	if ctx == nil {
		return FinalizeObserver{}, false
	}
	observer, ok := ctx.Value(finalizeObserverContextKey{}).(FinalizeObserver)
	return observer, ok
}

func finalizeObserverFromRequest(req *http.Request) (FinalizeObserver, bool) {
	if req == nil {
		return FinalizeObserver{}, false
	}
	return FinalizeObserverFromContext(req.Context())
}

// NotifyFinalizeFailure reports a recording that could not be prepared at all
// to the request's observer. Prepare failures never produce a LogInfo, so the
// normal UpdateLogFile notification path cannot answer a caller that is waiting
// for a trace id; without this, a request that already prepared and discarded
// an earlier retry attempt would wait out the caller's whole finalize timeout.
func NotifyFinalizeFailure(req *http.Request, cause error) {
	observer, ok := finalizeObserverFromRequest(req)
	if !ok || observer.Finalized == nil {
		return
	}
	message := ""
	if cause != nil {
		message = redaction.MetadataText(cause.Error())
	}
	observer.Finalized(FinalizeNotification{
		ExchangeKind: "entry",
		StatusCode:   http.StatusInternalServerError,
		Error:        message,
	})
}

func usageFromHeader(info UsageInfo) usage.Usage {
	result := usage.Usage{
		InputTokens:  info.PromptTokens,
		OutputTokens: info.CompletionTokens,
		TotalTokens:  info.TotalTokens,
	}
	if info.PromptTokenDetails != nil {
		result.CacheReadTokens = info.PromptTokenDetails.CachedTokens
	}
	return result.Normalize()
}

// notifyFinalized reports one finished recording to its observer, at most
// once. It is safe to call from the finalize worker goroutine and from the
// failure path that runs after an early finalize error.
func (r *Recorder) notifyFinalized(info *LogInfo, traceID string) {
	if info == nil || info.finalizeObserver == nil || info.finalizeNotified {
		return
	}
	info.finalizeNotified = true
	observer := info.finalizeObserver
	if observer.Finalized == nil {
		return
	}
	meta := info.Header.Meta
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		traceID = strings.TrimSpace(meta.TraceID)
	}
	u := info.Usage
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.TotalTokens == 0 {
		u = usageFromHeader(info.Header.Usage)
	}
	maskAudit := append([]store.CredentialMaskAuditRecord(nil), info.MaskAudit...)
	observer.Finalized(FinalizeNotification{
		TraceID:                 traceID,
		ExchangeKind:            meta.ExchangeKind,
		SelectedUpstreamID:      meta.SelectedUpstreamID,
		SelectedUpstreamBaseURL: meta.SelectedUpstreamBaseURL,
		Model:                   meta.Model,
		Provider:                meta.Provider,
		Endpoint:                meta.Endpoint,
		StatusCode:              meta.StatusCode,
		DurationMs:              meta.DurationMs,
		TTFTMs:                  meta.TTFTMs,
		Usage:                   u,
		MaskAudit:               maskAudit,
		CassettePath:            info.Path,
		Error:                   meta.Error,
	})
}
