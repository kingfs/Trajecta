package recorder

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kingfs/Trajecta/internal/cassettepath"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/redaction"
	responsesaudit "github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/harness"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"github.com/kingfs/Trajecta/pkg/usage"
)

type PromptTokenDetails = recordfile.PromptTokenDetails
type UsageInfo = recordfile.UsageInfo
type LayoutInfo = recordfile.LayoutInfo
type MetaData = recordfile.MetaData
type RecordHeader = recordfile.RecordHeader
type RecordEvent = recordfile.RecordEvent

type LogInfo struct {
	File   *os.File
	Path   string
	Header RecordHeader
	Events []RecordEvent

	// PendingBody is the optional bounded asynchronous writer currently
	// receiving the response body. While it is non-nil, the response body is
	// still being written by its background goroutine: callers must Wait or
	// Abort it (through the Recorder helpers) before reading, closing or
	// removing File. UpdateLogFile and the abort paths enforce that order.
	PendingBody *AsyncBodyWriter

	// Usage is the canonical usage snapshot for the exchange. Header.Usage is
	// the cassette/DB projection; new consumers should read this field.
	Usage usage.Usage

	// MinimalCassette omits derived routing/harness/usage/timeline data from
	// the prelude while the full LogInfo.Header still feeds the database index.
	MinimalCassette bool

	// MaskAudit carries the credential replacements of this exchange, with the
	// original and the stand-in, for the credential mask audit table.
	//
	// It is a sibling of Events rather than one of them on purpose: Events is
	// serialized into the cassette prelude, and these values must never be. It is
	// only ever populated by the request path that actually masked something, so
	// a re-index of the same file from disk - which sees the prelude and not the
	// pair - cannot duplicate or invent a row.
	MaskAudit []store.CredentialMaskAuditRecord

	// finalizeObserver is the optional in-process observer attached to the
	// request context when this cassette was prepared; see finalize_observer.go.
	finalizeObserver *FinalizeObserver
	finalizeNotified bool
}

// CollectEvents reports whether this recording should build prelude events.
// A minimal cassette drops every event from its prelude, so the proxy skips
// constructing them and writes the index-relevant routing fields straight into
// the header instead.
func (info *LogInfo) CollectEvents() bool {
	return info != nil && !info.MinimalCassette
}

// AddEvents appends events only for a recording that will serialize them.
func (info *LogInfo) AddEvents(events ...RecordEvent) {
	if info == nil || info.MinimalCassette || len(events) == 0 {
		return
	}
	info.Events = append(info.Events, events...)
}

type PrepareOptions struct {
	SiteURL                        string
	SelectedUpstreamID             string
	SelectedUpstreamProviderPreset string
	RoutingPolicy                  string
	RoutingScore                   float64
	RoutingCandidateCount          int
	RoutingFailureReason           string
	ExchangeID                     string
	ExchangeKind                   string
	ExchangeRole                   string
	ParentExchangeID               string
	SequenceIndex                  int
	TraceID                        string
	ResponseID                     string
	MinimalCassette                bool
	// WireModel is the model the forwarded body actually names (post alias).
	// When set, the recorder skips re-parsing the body just to learn it: the
	// forwarding path already resolved it, and the parse is pure overhead on
	// every recorded request. Callers that do not know it leave it empty and
	// keep the extraction fallback.
	WireModel string
}

type Recorder struct {
	OutputDir string
	MaskKey   bool
	store     *store.Store
	finalizer *asyncFinalizer
	audit     *asyncMaskAuditWriter
	// eventBus is the optional durable event bus. When set, completed
	// recordings publish their mask.audit event instead of writing the audit
	// rows from the finalize worker; the in-process audit queue stays as the
	// fallback for publish failures and for deployments without a bus.
	eventBusMu sync.RWMutex
	eventBus   queue.EventBus
	// pendingAudit holds the counters of the durable mask-audit pending worker
	// (batches, records, failures, retries and the last observed queue depth).
	pendingAudit maskAuditPendingCounters
	// bodyMu guards the set of async body writers created for this recorder so
	// Close can stop any writer a caller forgot to wait on or abort.
	bodyMu      sync.Mutex
	bodyWriters map[*AsyncBodyWriter]struct{}
	// capacity is the per-recorder free-space observer: a short-lived statfs
	// cache plus the normal/near/hard/recovering alert state machine. It only
	// warns or refuses; it never deletes a recording.
	capacity capacityGuard
}

func New(outputDir string, maskKey bool, st *store.Store) *Recorder {
	r := &Recorder{
		OutputDir: outputDir,
		MaskKey:   maskKey,
		store:     st,
	}
	r.finalizer = newAsyncFinalizer(r.finalizeWithEvents, DefaultFinalizeWorkers, DefaultFinalizeQueueDepth)
	r.audit = newAsyncMaskAuditWriter(r.persistMaskAudit, DefaultAuditWorkers, DefaultAuditQueueDepth)
	return r
}

// SubmitLogFile finalises a completed recording on the background finalize
// queue and returns as soon as it is queued, so the proxy's request goroutine
// does not wait for the cassette rewrite. A full queue finalises inline instead
// of dropping the recording, so the return value still reports a real failure.
//
// The recording must not be touched after this call: ownership passes to the
// worker, exactly as it did to the synchronous call this replaces.
func (r *Recorder) SubmitLogFile(info *LogInfo) error {
	if r == nil {
		return nil
	}
	if r.finalizer == nil {
		return r.finalizeWithEvents(info)
	}
	return r.finalizer.submit(info)
}

// StartFinalizeWorkers starts the background finalizers. Nothing is queued
// before this call: SubmitLogFile falls back to the inline path until then, so a
// caller that never starts them keeps today's behaviour.
func (r *Recorder) StartFinalizeWorkers() {
	if r == nil {
		return
	}
	if r.finalizer != nil {
		r.finalizer.start()
	}
	if r.audit != nil {
		r.audit.start()
	}
}

// SubmitMaskAudit hands one exchange's credential replacements to the audit side
// queue. The write is off the request goroutine and off the cassette finalizer:
// it writes the audit rows and their notification together, retries a transient
// failure, and otherwise leaves the recording untouched.
//
// Before StartFinalizeWorkers, or when the queue is at its bound, the batch is
// written inline so a caller that never opted into the workers - every test and
// short-lived tool - still gets its rows.
func (r *Recorder) SubmitMaskAudit(records []store.CredentialMaskAuditRecord) error {
	if r == nil || len(records) == 0 {
		return nil
	}
	if r.audit == nil {
		return r.persistMaskAudit(records)
	}
	return r.audit.submit(records)
}

func (r *Recorder) persistMaskAudit(records []store.CredentialMaskAuditRecord) error {
	if r == nil || r.store == nil {
		return nil
	}
	// The pending-aware writer claims the durable pending rows and skips a
	// duplicate whose final row already exists, so the in-process fallback can
	// race the event consumer safely.
	_, err := r.store.ApplyCredentialMaskAuditRecords(records)
	return err
}

// tracePathSegment turns an untrusted value into a path below the trace root.
//
// The model name is read from the request body, so it is client input on a
// filesystem path, and it used to be joined in raw. A NUL byte made os.MkdirAll
// fail with `invalid argument`, which lost the whole trace - the cassette was
// never written and only an ERROR line remained - and a `..` component escaped
// the trace root because filepath.Join cleans the result, so a request could
// create directories anywhere the process can write.
//
// Slashes are kept because a model slug such as `qwen/qwen3.6-35b-a3b` nests
// legitimately, but an empty, `.` or `..` component is path structure rather than
// a name and is dropped, control characters and backslashes (a separator on
// Windows) are removed, colons are replaced with underscores (a site host is
// normally "host:port", and a colon makes the directory unportable and
// unrestorable from a bundle), and the result is bounded so an over-long model
// name cannot fail the mkdir with ENAMETOOLONG.
func tracePathSegment(value string, limit int) string {
	parts := strings.Split(value, "/")
	safe := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Map(func(r rune) rune {
			switch {
			case r < 0x20, r == 0x7f:
				return -1
			case r == '\\':
				return '_'
			default:
				return r
			}
		}, part)
		part = strings.Trim(part, " ")
		part = cassettepath.SanitizeSegment(part)
		if part == "" || part == "." || part == ".." {
			continue
		}
		safe = append(safe, part)
	}
	if len(safe) == 0 {
		return "unknown-model"
	}
	joined := strings.Join(safe, "/")
	if limit > 0 && len(joined) > limit {
		joined = joined[:limit]
		// Truncating can leave a trailing separator or a partial rune, neither of
		// which belongs in a path component.
		joined = strings.TrimRight(joined, "/")
		for joined != "" && !utf8.ValidString(joined) {
			joined = joined[:len(joined)-1]
		}
		joined = strings.TrimRight(joined, "/")
		if joined == "" {
			return "unknown-model"
		}
	}
	return joined
}

// PrepareLogFileWithOptionsAndBody prepares the cassette for one exchange. The
// caller passes the request body it already read for routing/masking; the
// recorder never reads req.Body itself, so the recorded body and the wire body
// cannot diverge.
func (r *Recorder) PrepareLogFileWithOptionsAndBody(req *http.Request, opts PrepareOptions, bodyBytes []byte) (*LogInfo, error) {
	modelName := strings.TrimSpace(opts.WireModel)
	if modelName == "" && len(bodyBytes) > 0 {
		if parsedReq, err := llm.ParseRequestForPath(req.URL.Path, opts.SiteURL, bodyBytes); err == nil && parsedReq.Model != "" {
			modelName = parsedReq.Model
		} else {
			var payload struct {
				Model string `json:"model"`
				Name  string `json:"name"`
			}
			if json.Unmarshal(bodyBytes, &payload) == nil && payload.Model != "" {
				modelName = payload.Model
			} else if payload.Name != "" {
				modelName = payload.Name
			}
		}
	}
	if modelName == "" {
		modelName = "unknown-model"
	}
	if modelName == "unknown-model" && strings.HasSuffix(req.URL.Path, "/models") {
		modelName = "list_models"
	}
	if modelName == "unknown-model" {
		if inferred := llm.ModelFromPath(req.URL.Path); inferred != "" {
			modelName = inferred
		}
	}

	u, _ := url.Parse(opts.SiteURL)
	siteHost := "unknown"
	if u != nil {
		siteHost = u.Host
	}

	now := time.Now()
	semantics := llm.ClassifyHTTPRequest(req, opts.SiteURL)
	dirPath := filepath.Join(
		r.OutputDir,
		tracePathSegment(siteHost, 128),
		tracePathSegment(modelName, 200),
		now.Format("2006"),
		now.Format("01"),
		now.Format("02"),
	)
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		return nil, r.recordWriteFailure(opts.TraceID, "mkdir", dirPath, err)
	}
	if err := r.ensureFreeSpace(dirPath); err != nil {
		// ensureFreeSpace already wrote the state-machine event for a low or
		// unreadable filesystem; writing another one here would double count.
		return nil, err
	}

	fileName := fmt.Sprintf("%s_%d.http", now.Format("20060102_150405"), now.Nanosecond())
	logPath := filepath.Join(dirPath, fileName)

	f, err := openFileFunc(logPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, r.recordWriteFailure(opts.TraceID, "open", logPath, err)
	}

	originalHeaders := map[string]string{}
	if r.MaskKey {
		for _, name := range []string{"Authorization", "api-key", "x-api-key", "x-goog-api-key"} {
			if value := req.Header.Get(name); value != "" {
				originalHeaders[name] = value
				switch name {
				case "Authorization":
					req.Header.Set(name, "Bearer fake-key-logging")
				default:
					req.Header.Set(name, "fake-key-logging")
				}
			}
		}
	}
	reqDump, err := httputil.DumpRequest(req, false)
	if r.MaskKey {
		for name, value := range originalHeaders {
			req.Header.Set(name, value)
		}
	}
	if err != nil {
		return nil, r.abortRecordingFile(opts.TraceID, logPath, f, "dump request", err).err
	}

	nHead, err := writeFileFunc(f, reqDump)
	if err != nil {
		return nil, r.abortRecordingFile(opts.TraceID, logPath, f, "write request headers", err).err
	}

	nBody, err := writeFileFunc(f, bodyBytes)
	if err != nil {
		return nil, r.abortRecordingFile(opts.TraceID, logPath, f, "write request body", err).err
	}

	header := RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: MetaData{
			RequestID:                      fmt.Sprintf("%d", now.UnixNano()),
			RequestAuditID:                 requestAuditIDFromRequest(req),
			ClientRequestID:                req.Header.Get("X-Client-Request-Id"),
			ExchangeID:                     opts.ExchangeID,
			ExchangeKind:                   opts.ExchangeKind,
			ExchangeRole:                   opts.ExchangeRole,
			ParentExchangeID:               opts.ParentExchangeID,
			SequenceIndex:                  opts.SequenceIndex,
			TraceID:                        opts.TraceID,
			ResponseID:                     opts.ResponseID,
			Time:                           now,
			Model:                          modelName,
			Provider:                       semantics.Provider,
			Operation:                      semantics.Operation,
			Endpoint:                       semantics.Endpoint,
			URL:                            redaction.DisplayURL(req.URL.String()),
			Method:                         req.Method,
			ClientIP:                       req.RemoteAddr,
			SelectedUpstreamID:             opts.SelectedUpstreamID,
			SelectedUpstreamBaseURL:        redaction.DisplayURL(opts.SiteURL),
			SelectedUpstreamProviderPreset: opts.SelectedUpstreamProviderPreset,
			RoutingPolicy:                  opts.RoutingPolicy,
			RoutingScore:                   opts.RoutingScore,
			RoutingCandidateCount:          opts.RoutingCandidateCount,
			RoutingFailureReason:           opts.RoutingFailureReason,
		},
		Layout: LayoutInfo{
			ReqHeaderLen: int64(nHead),
			ReqBodyLen:   int64(nBody),
		},
	}

	// Classify the client harness from the request headers and URL exactly
	// once, here, while the original request is still in hand. The
	// classification is metadata only: neither the recorded request nor the
	// bytes sent upstream are touched. The same facts are mirrored into the
	// `harness.detected` prelude event below, so a human reading the cassette
	// can see why the row was labelled without opening the index.
	events := []RecordEvent(nil)
	if detection := detectClientHarness(req, opts.ExchangeKind); !detection.Empty() {
		header.Meta.ClientHarness = detection.ID
		header.Meta.ClientHarnessName = detection.Name
		header.Meta.ClientHarnessVersion = detection.Version
		header.Meta.ClientHarnessKind = detection.Kind
		header.Meta.ClientHarnessConfidence = detection.Confidence
		header.Meta.ClientHarnessTags = detection.Tags
		if !opts.MinimalCassette {
			events = append(events, harnessDetectedEvent(detection, now))
		}
	} else if len(detection.Tags) > 0 {
		// The SDK/capability labels survive even when no product signature
		// matched, so a plain SDK trace still says what shape of request it was.
		header.Meta.ClientHarnessTags = detection.Tags
	}

	observer, hasObserver := finalizeObserverFromRequest(req)
	var observerPtr *FinalizeObserver
	if hasObserver {
		observerPtr = &observer
		if opts.ExchangeKind == "model" {
			if observer.ModelPrepared != nil {
				observer.ModelPrepared()
			}
		} else if observer.Prepared != nil {
			observer.Prepared()
		}
	}

	return &LogInfo{
		File:             f,
		Path:             logPath,
		Header:           header,
		Events:           events,
		MinimalCassette:  opts.MinimalCassette,
		finalizeObserver: observerPtr,
	}, nil
}

// detectClientHarness classifies the client behind one recorded exchange.
//
// Child exchanges of the local Responses runtime (`ExchangeKind == "model"`)
// are upstream calls minted by this process: their headers carry no client
// product and their body is a conversion of the client request, so classifying
// them would attribute the child to the client. Only client-visible traffic -
// pass-through requests and the local entry exchange - is classified.
func detectClientHarness(req *http.Request, exchangeKind string) harness.Detection {
	if req == nil || exchangeKind == "model" {
		return harness.Detection{}
	}
	return harness.Detect(req)
}

// harnessDetectedEvent is the durable record of a classification. Evidence is a
// list of signal names, never their values: the event ends up in the cassette
// prelude and must not become a second copy of a prompt or a header.
func harnessDetectedEvent(detection harness.Detection, at time.Time) RecordEvent {
	attributes := map[string]interface{}{"harness": detection.ID}
	if detection.Name != "" {
		attributes["name"] = detection.Name
	}
	if detection.Version != "" {
		attributes["version"] = detection.Version
	}
	if detection.Kind != "" {
		attributes["kind"] = detection.Kind
	}
	if detection.Confidence != "" {
		attributes["confidence"] = detection.Confidence
	}
	if len(detection.Tags) > 0 {
		attributes["tags"] = detection.Tags
	}
	if len(detection.Evidence) > 0 {
		attributes["evidence"] = detection.Evidence
	}
	return RecordEvent{Type: "harness.detected", Time: at, Attributes: attributes}
}

func requestAuditIDFromRequest(req *http.Request) string {
	if req == nil {
		return ""
	}
	id, _ := responsesaudit.RequestAuditIDFromContext(req.Context())
	return id
}

// RoutingDetail carries the routing facts that ApplyRoutingDetailFromEvents
// mirrors from prelude events. The proxy fills it directly from the selection
// and its decision so a minimal cassette - which builds and serializes no events
// at all - indexes the same routing columns as a full-prelude cassette.
type RoutingDetail struct {
	SelectedUpstreamID       string
	RouteTargetID            string
	ChannelID                string
	CredentialID             string
	StickyStatus             string
	StickyPreviousUpstreamID string
	FailureReason            string
}

// ApplyRoutingDetail writes one selection/decision's routing facts onto the
// meta header with the same precedence the event mirror uses: the selected
// target fills empty columns, the last non-empty value wins for the routing
// identity and sticky state, and the failure reason only fills an empty column.
func ApplyRoutingDetail(meta *MetaData, detail RoutingDetail) {
	if meta == nil {
		return
	}
	setIfEmpty(&meta.SelectedUpstreamID, detail.SelectedUpstreamID)
	setLastNonEmpty(&meta.RouteTargetID, detail.RouteTargetID)
	setLastNonEmpty(&meta.ChannelID, detail.ChannelID)
	setLastNonEmpty(&meta.CredentialID, detail.CredentialID)
	setLastNonEmpty(&meta.StickyStatus, detail.StickyStatus)
	setLastNonEmpty(&meta.StickyPreviousUpstreamID, detail.StickyPreviousUpstreamID)
	setIfEmpty(&meta.RoutingFailureReason, detail.FailureReason)
}

// ApplyRoutingDetailFromEvents mirrors the routing facts the Monitor's routing
// summary aggregates out of the prelude events and into the meta header.
//
// The summary used to get those facts by opening every cassette in its window and
// parsing the prelude, at one random seek per trace - measured at 57 ms on the
// deployment's rotational disk, which made the default "today" window take 49 s.
// The events remain the durable, replayable record; this copies the handful of
// values the summary groups by into the indexed row. The proxy fills in the
// columns it already knows (the selected upstream and the failure reason) and
// this only supplies them when it did not.
//
// A request can emit several routing events - one selection per retry attempt, a
// sticky decision, a filter rejection - but the row holds one value each. The
// last event that carries a value wins, so the recorded facts describe the
// outcome the request finished with rather than an attempt it abandoned. That is
// a deliberate narrowing: the summary now reports one decision per request
// instead of counting every event, which is also why it no longer counts a
// request twice when `routing.selection` and `routing.selected` agree.
func ApplyRoutingDetailFromEvents(events []RecordEvent, meta *MetaData) {
	if meta == nil {
		return
	}
	for _, event := range events {
		switch {
		case event.Type == "routing.selection" || event.Type == "routing.selected":
			// The meta header already carries the dispatched upstream when the
			// proxy wrote it; this is the reconstruction path used when a row is
			// rebuilt from the cassette alone.
			setIfEmpty(&meta.SelectedUpstreamID, eventStringAttr(event.Attributes, "upstream_id"))
			setLastNonEmpty(&meta.RouteTargetID, eventStringAttr(event.Attributes, "route_target_id"))
			setLastNonEmpty(&meta.ChannelID, eventStringAttr(event.Attributes, "channel_id"))
			setLastNonEmpty(&meta.CredentialID, eventStringAttr(event.Attributes, "credential_id"))
		case event.Type == "routing.filtered":
			setIfEmpty(&meta.RoutingFailureReason, eventStringAttr(event.Attributes, "routing_failure_reason"))
		case event.Type == "routing.retry_queue_saturated":
			setIfEmpty(&meta.RoutingFailureReason, "retry_queue_saturated")
		case strings.HasPrefix(event.Type, "routing.sticky."):
			status := strings.TrimPrefix(event.Type, "routing.sticky.")
			if attrStatus := eventStringAttr(event.Attributes, "sticky_status"); attrStatus != "" {
				status = attrStatus
			}
			setLastNonEmpty(&meta.StickyStatus, status)
			setLastNonEmpty(&meta.StickyPreviousUpstreamID, eventStringAttr(event.Attributes, "previous_upstream_id"))
			// A sticky decision repeats the selected identity, so it is also a
			// valid source when a trace recorded sticky state without a
			// `routing.selection` event.
			setLastNonEmpty(&meta.RouteTargetID, eventStringAttr(event.Attributes, "route_target_id"))
			setLastNonEmpty(&meta.ChannelID, eventStringAttr(event.Attributes, "channel_id"))
			setLastNonEmpty(&meta.CredentialID, eventStringAttr(event.Attributes, "credential_id"))
		}
	}
}

// setIfEmpty fills a column the proxy owns only when it left it blank.
func setIfEmpty(dst *string, value string) {
	if *dst == "" && value != "" {
		*dst = value
	}
}

// setLastNonEmpty keeps the most recent value, so a retried request records the
// attempt it finished with.
func setLastNonEmpty(dst *string, value string) {
	if value != "" {
		*dst = value
	}
}

func eventStringAttr(attrs map[string]interface{}, key string) string {
	if attrs == nil {
		return ""
	}
	value, ok := attrs[key]
	if !ok || value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case fmt.Stringer:
		return strings.TrimSpace(typed.String())
	default:
		return ""
	}
}

// minimalCassetteHeader keeps the identity/layout metadata a reader needs to
// find and parse the raw exchange, and drops routing/harness/usage/error
// duplication that the database already indexes. The full Header is still used
// for the index row; this copy is only what the cassette prelude serializes.
func minimalCassetteHeader(header RecordHeader) RecordHeader {
	meta := header.Meta
	meta.ClientIP = ""
	meta.SelectedUpstreamID = ""
	meta.SelectedUpstreamBaseURL = ""
	meta.SelectedUpstreamProviderPreset = ""
	meta.RoutingPolicy = ""
	meta.RoutingScore = 0
	meta.RoutingCandidateCount = 0
	meta.RoutingFailureReason = ""
	meta.RouteTargetID = ""
	meta.ChannelID = ""
	meta.CredentialID = ""
	meta.StickyStatus = ""
	meta.StickyPreviousUpstreamID = ""
	meta.ClientHarness = ""
	meta.ClientHarnessName = ""
	meta.ClientHarnessVersion = ""
	meta.ClientHarnessKind = ""
	meta.ClientHarnessConfidence = ""
	meta.ClientHarnessTags = nil
	meta.DurationMs = 0
	meta.TTFTMs = 0
	meta.Error = ""
	return RecordHeader{
		Version: header.Version,
		Meta:    meta,
		Layout:  header.Layout,
	}
}

func (r *Recorder) UpdateLogFile(info *LogInfo) error {
	if info == nil || info.File == nil {
		// A recording without an open file is abandoned: never leave its body
		// writer running after the file is gone.
		r.AbortBodyWriter(info)
		r.notifyFinalized(info, "")
		return nil
	}
	// The response body may still be draining in its dedicated writer
	// goroutine. The cassette rewrite below copies the file from disk, so wait
	// for the writer before touching it; a body write failure must discard the
	// incomplete recording instead of indexing a short body.
	if bodyWriter := info.PendingBody; bodyWriter != nil {
		stage := bodyWriter.Stage()
		if err := r.WaitBodyWriter(info); err != nil {
			return r.abortPendingBodyFailure(info, stage, err)
		}
	}
	// Enforce the response budget before any finalisation work. On rejection
	// the guard closes the recording file and removes the record-first file,
	// so the deferred Close below belongs to the successful path only.
	if err := r.ensureResponseBodyWithinLimit(info); err != nil {
		r.recordCapacityEvent(info.Header.Meta.TraceID, err)
		return err
	}
	defer info.File.Close()

	var events []RecordEvent
	if !info.MinimalCassette {
		events = recordfile.BuildEvents(info.Header)
		if len(info.Events) > 0 {
			events = append(events, info.Events...)
		}
		// Mirror the aggregated routing facts into the meta header before it is
		// marshalled: the header is what the index row and the cassette prelude are
		// both built from, so deriving it here keeps the write path and the
		// `Sync` re-index of the same file in agreement without a second parser.
		// A minimal cassette builds no events; its proxy already wrote the same
		// routing fields straight into Header.Meta (ApplyRoutingDetail) before
		// submitting the recording, and here only the stripped prelude copy is
		// serialized.
		ApplyRoutingDetailFromEvents(events, &info.Header.Meta)
	}
	preludeHeader := info.Header
	preludeEvents := events
	if info.MinimalCassette {
		preludeHeader = minimalCassetteHeader(info.Header)
		preludeEvents = nil
	}
	prelude, err := recordfile.MarshalPrelude(preludeHeader, preludeEvents)
	if err != nil {
		return err
	}

	// The cassette is written record-first and the prelude can only be prepended
	// once the exchange is complete, so finalising it means rewriting the file.
	// Stream the record through a temporary file in the same directory and rename
	// it over the original: a recording is as large as the response body it holds,
	// and neither of those should have to fit in memory or be briefly visible as a
	// truncated file.
	requestHead, err := prependPrelude(info, prelude)
	if err != nil {
		return r.finalizeRecordingError(info, err)
	}

	if r.store != nil {
		// The grouping identifiers come from the request header block alone, which
		// prependPrelude read back while the record was still available.
		grouping, err := store.ExtractGroupingInfoFromRequestHeaders(requestHead)
		if err != nil {
			return err
		}
		// The trace index row and the durable "this trace has mask audit rows to
		// write" pending rows commit together. Everything after this point (event
		// publish, in-process audit queue, pending worker) is only a way to drain
		// that ledger; losing a broker event can delay the audit rows, not lose
		// them.
		maskAuditRecords := r.credentialMaskAuditRecords(info)
		traceID, err := r.store.UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits(info.Path, info.Header, grouping, maskAuditRecords)
		if err != nil {
			return err
		}
		// The index row exists now, so the in-process observer can report the
		// trace id before the best-effort audit and parse enqueue work below.
		r.notifyFinalized(info, traceID)
		// The credential mask audit is handed off here rather than while the request
		// is in flight because the trace id does not exist until the row above is
		// indexed, and the audit list has to be able to join a replacement back to
		// its recording. With a durable event bus configured it is published to
		// mask.audit and the consumer writes the rows; without one (or when the
		// publish fails) it goes to the in-process audit side queue: the audit row
		// and its event are derived facts, and a slow or briefly unavailable
		// database must not hold this cassette's finalize worker (or the next
		// recording's) behind them.
		//
		// Best effort, like the parse job: the trace is already recorded and
		// indexed, and its pending audit rows are durable, so a failure to publish
		// or drain the audit must not turn a completed exchange into an error. The
		// pending worker keeps retrying the same rows.
		r.writeCredentialMaskAudit(traceID, maskAuditRecords)
		if err := r.store.EnqueueParseJob(traceID); err != nil {
			slog.Warn("Trace parse job enqueue failed", "trace_id", traceID, "path", info.Path, "error", err)
			r.recordParseEnqueueFailure(traceID, info, err)
		}
	} else {
		r.notifyFinalized(info, "")
	}

	return nil
}

// abortPendingBodyFailure discards a recording whose asynchronous response-body
// writer failed. It reuses the synchronous write-failure cleanup and event
// classification (ENOSPC/EDQUOT -> capacity event, everything else ->
// recording_write_failed) and wraps the result so finalizeWithEvents does not
// add a duplicate recording_finalize_failed event.
func (r *Recorder) abortPendingBodyFailure(info *LogInfo, stage string, cause error) error {
	if stage == "" {
		stage = "write response body to cassette"
	}
	if info.Header.Meta.Error == "" {
		info.Header.Meta.Error = stage + ": " + cause.Error()
	}
	abortErr := r.AbortIncompleteRecording(info, stage, cause)
	if abortErr == nil {
		abortErr = cause
	}
	slog.Error("Failed to write response body to cassette",
		"stage", stage,
		"path", redaction.MetadataText(info.Path),
		"error", redaction.MetadataText(cause.Error()),
		"abort_error", redaction.MetadataText(fmt.Sprint(abortErr)),
	)
	return &bodyWriteAbortError{err: abortErr}
}

// credentialMaskAuditRecords prepares the per-exchange audit records with the
// detection time the final rows and the pending ledger both keep. The trace id
// is filled by the store once the cassette has been indexed.
func (r *Recorder) credentialMaskAuditRecords(info *LogInfo) []store.CredentialMaskAuditRecord {
	if info == nil || len(info.MaskAudit) == 0 {
		return nil
	}
	records := make([]store.CredentialMaskAuditRecord, 0, len(info.MaskAudit))
	for _, record := range info.MaskAudit {
		if record.DetectedAt.IsZero() {
			record.DetectedAt = info.Header.Meta.Time
		}
		if record.DetectedAt.IsZero() {
			record.DetectedAt = time.Now().UTC()
		}
		records = append(records, record)
	}
	return records
}

// writeCredentialMaskAudit hands the credential replacements of one exchange to
// the durable mask.audit event stream, or to the audit side queue when no event
// bus is configured. The pending rows were already committed with the trace
// index, so both paths are drains of that ledger rather than the source of truth.
//
// It fills in the trace id, which only exists once the cassette is indexed; the
// detection time was captured with the pending rows. Nothing is submitted when
// the exchange masked nothing, which is the common case.
func (r *Recorder) writeCredentialMaskAudit(traceID string, prepared []store.CredentialMaskAuditRecord) {
	if len(prepared) == 0 {
		return
	}
	records := make([]store.CredentialMaskAuditRecord, 0, len(prepared))
	for _, record := range prepared {
		record.TraceID = traceID
		records = append(records, record)
	}
	if bus := r.getEventBus(); bus != nil {
		if err := r.publishMaskAuditEvent(bus, traceID, records); err == nil {
			return
		} else {
			slog.Warn("Credential mask audit event publish failed, falling back to in-process audit queue",
				"trace_id", traceID, "count", len(records), "error", err)
		}
	}
	if err := r.SubmitMaskAudit(records); err != nil {
		slog.Warn("Credential mask audit write failed", "trace_id", traceID, "count", len(records), "error", err)
	}
}

// prependPrelude rewrites the cassette at info.Path as prelude followed by the
// record it already holds, and returns the request header block it read back on
// the way. The record is copied with io.Copy through a temporary file in the same
// directory and renamed into place, so the memory cost is the copy buffer rather
// than the recording, and a reader sees either the previous complete file or the
// new one instead of the truncated window a rewrite in place would expose.
func prependPrelude(info *LogInfo, prelude []byte) ([]byte, error) {
	tmp, err := os.CreateTemp(filepath.Dir(info.Path), ".cassette-rewrite-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	discard := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	// Cassettes are private by default: the trace directory is 0700 and each
	// cassette is 0600. A finalize rewrite must not widen those permissions to
	// whatever an older deployment happened to use.
	if chmodErr := tmp.Chmod(0o600); chmodErr != nil {
		discard()
		return nil, chmodErr
	}

	if _, err := writeFileFunc(tmp, prelude); err != nil {
		discard()
		return nil, err
	}
	if _, err := info.File.Seek(0, io.SeekStart); err != nil {
		discard()
		return nil, err
	}
	if _, err := copyFileFunc(tmp, info.File); err != nil {
		discard()
		return nil, err
	}

	var requestHead []byte
	if headLen := info.Header.Layout.ReqHeaderLen; headLen > 0 {
		requestHead = make([]byte, headLen)
		if _, err := tmp.ReadAt(requestHead, int64(len(prelude))); err != nil {
			discard()
			return nil, err
		}
	}

	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := os.Rename(tmpPath, info.Path); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	return requestHead, nil
}
