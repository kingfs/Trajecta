package observeworker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/detector"
	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/projectid"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/resources"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/xirobserve"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// RuntimeSettings is the live queue policy shared by the parser, the backfill
// planner and the Monitor API. The parser reads it once per delivery, so a PATCH
// takes effect without a restart; the holder is an atomic pointer because the
// API and the workers are different goroutines.
type RuntimeSettings struct {
	value atomic.Pointer[store.AnalysisQueueSettings]
}

// NewRuntimeSettings wraps one policy snapshot.
func NewRuntimeSettings(settings store.AnalysisQueueSettings) *RuntimeSettings {
	holder := &RuntimeSettings{}
	holder.Set(settings)
	return holder
}

// Get returns the current policy, never nil.
func (r *RuntimeSettings) Get() store.AnalysisQueueSettings {
	if r == nil {
		return store.DefaultAnalysisQueueSettings()
	}
	if current := r.value.Load(); current != nil {
		return store.NormalizeAnalysisQueueSettings(*current)
	}
	return store.DefaultAnalysisQueueSettings()
}

// Set replaces the policy. The caller validates it first.
func (r *RuntimeSettings) Set(settings store.AnalysisQueueSettings) {
	if r == nil {
		return
	}
	normalized := store.NormalizeAnalysisQueueSettings(settings)
	r.value.Store(&normalized)
}

// parseRetryDelay is how long the queue waits before redelivering a parse that
// failed but still has attempts left.
const parseRetryDelay = time.Second

// Options configures a Parser. The fresh and historical lanes no longer have a
// polling interval or batch size here: messages arrive from the queue, and the
// backfill consumption pace is owned by the job queue runner.
type Options struct {
	// Settings, when set, overrides the default policy and is shared with the
	// Monitor so the queue can be tuned while it runs.
	Settings  *RuntimeSettings
	Registry  *observe.Registry
	Detectors *detector.Runtime
	// AutoScan runs the observation detectors after a successful parse. It is
	// normally cfg.Analysis.AutoScanFindings.
	AutoScan bool
	// ParserEngine selects the observation parser: "xir" (default) or
	// "observe" (cfg.Analysis.ParserEngine).
	ParserEngine string
}

// Parser processes parse messages from the queue. One message names one trace;
// the ledger row is read by trace id, so duplicate deliveries are harmless and a
// terminal row is ignored.
type Parser struct {
	store    *store.Store
	registry *observe.Registry
	settings *RuntimeSettings
	// detectors is the published detection-plugin snapshot. When autoScan is
	// set, the parser runs the enabled observation detectors over the freshly
	// stored observation and persists their findings, so the findings surfaces
	// cover normal traffic instead of waiting for a manual reanalysis.
	detectors *detector.Runtime
	autoScan  bool
	// parserEngine selects the observation parser: "xir" (default) or
	// "observe". The XIR engine falls back to observe when it reports
	// ErrUnsupported (client entry exchanges).
	parserEngine string
	// locks serializes deliveries for the same trace inside this process. Fresh
	// and backfill messages for one trace can be delivered concurrently; the
	// second one is acknowledged and dropped.
	locks keyedMutex
}

// NewParser builds the trace parse handler used by the queue consumer.
func NewParser(st *store.Store, opts Options) *Parser {
	settings := opts.Settings
	if settings == nil {
		settings = NewRuntimeSettings(store.DefaultAnalysisQueueSettings())
	}
	registry := opts.Registry
	if registry == nil {
		registry = observe.NewDefaultRegistry()
	}
	return &Parser{
		store:        st,
		registry:     registry,
		settings:     settings,
		detectors:    opts.Detectors,
		autoScan:     opts.AutoScan,
		parserEngine: normalizeParserEngine(opts.ParserEngine),
	}
}

// Settings exposes the holder so the Monitor can read and replace the policy.
func (p *Parser) Settings() *RuntimeSettings {
	if p == nil {
		return nil
	}
	return p.settings
}

// keyedMutex is a per-trace TryLock. A message that loses the race is an
// at-least-once duplicate, not an error: the handler acknowledges it so NATS
// does not redeliver it forever.
type keyedMutex struct {
	mu   sync.Mutex
	held map[string]struct{}
}

func (m *keyedMutex) TryLock(key string) (func(), bool) {
	m.mu.Lock()
	if m.held == nil {
		m.held = make(map[string]struct{})
	}
	if _, busy := m.held[key]; busy {
		m.mu.Unlock()
		return nil, false
	}
	m.held[key] = struct{}{}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.held, key)
		m.mu.Unlock()
	}, true
}

// HandleTrace processes one delivery for traceID. Returning nil acknowledges
// the message; a retryable failure is wrapped with queue.RetryAfter so NATS
// redelivers it, and a context cancellation leaves the message unacknowledged.
func (p *Parser) HandleTrace(ctx context.Context, traceID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p == nil || p.store == nil {
		return errors.New("parse worker store is nil")
	}
	if err := ctx.Err(); err != nil {
		// Shutdown already began: leave the message unacknowledged without
		// touching the ledger row.
		return err
	}
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		// Nothing to resolve. Acknowledging is the only way to keep a malformed
		// message from redelivering forever.
		return nil
	}
	release, ok := p.locks.TryLock(traceID)
	if !ok {
		// Another delivery for this trace is already in flight in this process.
		// The row is still owned by the other handler, so acknowledge this
		// duplicate; the first delivery settles the ledger row.
		return nil
	}
	defer release()

	settings := p.settings.Get()
	job, err := p.store.GetParseJobByTraceID(traceID)
	if err != nil {
		if errors.Is(err, store.ErrParseJobNotFound) {
			// No ledger row: the trace was cleaned up or the message is stale.
			return nil
		}
		return fmt.Errorf("load parse job for trace %s: %w", traceID, err)
	}
	if isTerminalParseStatus(job.Status) {
		// A duplicate delivery, or a reparse that has not been re-enqueued.
		// Never parse a terminal trace from a stale message: a reparse or
		// backfill re-enqueues it, which moves the row back to queued.
		return nil
	}
	if job.Attempts >= settings.ParseMaxAttempts {
		// The previous delivery incremented attempts and died before settling
		// the row (a crash or forced restart). The retry budget is already
		// spent, so record the failure instead of parsing again.
		if err := p.store.MarkParseJobFailed(job.ID, "parse retry budget exhausted"); err != nil {
			return fmt.Errorf("mark parse job %d failed: %w", job.ID, err)
		}
		slog.Warn("Parse job exhausted its attempts before starting", "trace_id", traceID, "job_id", job.ID, "attempts", job.Attempts)
		return nil
	}
	// StartParseJob increments attempts and returns the row this delivery owns.
	started, err := p.store.StartParseJob(job.ID)
	if err != nil {
		if errors.Is(err, store.ErrParseJobNotRunnable) {
			// The row changed between the read and the start (another process
			// settled it, or a re-enqueue moved it). A terminal row is done; a
			// non-terminal row (for example a new delivery claimed it) should be
			// retried.
			current, readErr := p.store.GetParseJobByTraceID(traceID)
			if readErr != nil {
				if errors.Is(readErr, store.ErrParseJobNotFound) {
					return nil
				}
				return readErr
			}
			if isTerminalParseStatus(current.Status) {
				return nil
			}
			return err
		}
		return fmt.Errorf("start parse job %d: %w", job.ID, err)
	}
	return p.processJob(ctx, started, settings.ParseMaxAttempts)
}

func isTerminalParseStatus(status string) bool {
	switch status {
	case "parsed", "degraded", "failed":
		return true
	default:
		return false
	}
}

// processJob parses one started job. The ledger row is already running and its
// attempts value is the token the failure paths pass back to the store.
//
// A failure is requeued while the job still has attempts left: a corrupt
// cassette fails deterministically, but a database hiccup does not, and one
// transient error must not bury a trace for good.
func (p *Parser) processJob(ctx context.Context, job store.ParseJobRecord, maxAttempts int) error {
	if err := ctx.Err(); err != nil {
		// Cancelled between StartParseJob and the parse: release the attempt and
		// leave the message unacknowledged.
		return p.failJob(ctx, job, maxAttempts, err)
	}
	obs, err := ReparseTraceWithEngine(ctx, p.store, p.registry, p.parserEngine, job.TraceID)
	if err != nil {
		return p.failJob(ctx, job, maxAttempts, err)
	}
	sessionID, err := p.store.SessionIDForTrace(job.TraceID)
	if err != nil {
		return p.failJob(ctx, job, maxAttempts, err)
	}
	// The observation and the two indexes derived from it are one unit: a crash
	// between them used to leave a trace that looked parsed but had no resources
	// and no project, with nothing that would retry it. Findings stay outside
	// this transaction; a detector failure must not roll the observation back.
	if err := p.store.SaveObservationAndDerived(ctx, obs, StoreResourceAccesses(obs), sessionID, projectRecordFor(obs)); err != nil {
		return p.failJob(ctx, job, maxAttempts, err)
	}
	// The session rollup is derived from the rows just committed; a failure is a
	// read-model gap, not a reason to reparse the cassette.
	if err := p.store.RebuildSessionProject(sessionID); err != nil {
		slog.Warn("Session project rollup failed", "trace_id", job.TraceID, "session_id", sessionID, "error", err)
	}
	p.scanFindings(ctx, job, obs)
	// The observation transaction has already promoted the row to parsed; this
	// keeps the explicit terminal write in one place and is a no-op when the row
	// no longer matches the delivery token.
	if err := p.store.MarkParseJobDone(job.ID, job.Attempts); err != nil {
		return err
	}
	return nil
}

// failJob settles a failed attempt.
//
// An interrupted parse is released without counting the attempt and returned as
// a context error so the queue leaves the message unacknowledged (NATS then
// redelivers it). Any other failure is recorded through RequeueOrFailParseJob:
// queued means redeliver after a short delay, while failed and stale are
// terminal for this delivery and are acknowledged. A failed row has already
// written its operator-visible system event.
func (p *Parser) failJob(ctx context.Context, job store.ParseJobRecord, maxAttempts int, cause error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		// Shutdown interrupted the parse, not the trace. Put the row back without
		// counting an attempt; the unacknowledged message is redelivered.
		if releaseErr := p.store.ReleaseParseJob(job.ID, job.Attempts); releaseErr != nil {
			slog.Warn("Release parse job failed", "job_id", job.ID, "error", releaseErr)
		}
		return ctxErr
	}
	status, markErr := p.store.RequeueOrFailParseJob(job.ID, job.Attempts, maxAttempts, cause.Error())
	if markErr != nil {
		slog.Warn("Record parse job failure failed", "job_id", job.ID, "error", markErr)
		// The ledger row is still running; redeliver so the next attempt can
		// settle it instead of dropping the trace.
		return cause
	}
	switch status {
	case "failed":
		slog.Warn("Parse job failed after exhausting attempts", "trace_id", job.TraceID, "job_id", job.ID, "attempts", job.Attempts, "error", cause)
		return nil
	case "stale":
		// A re-enqueue or a newer delivery owns the row now. Acknowledge this
		// delivery; the owner is responsible for settling the ledger.
		return nil
	default:
		return queue.RetryAfter(cause, parseRetryDelay)
	}
}

// scanFindings runs the observation detectors over a freshly parsed exchange.
// It also persists an empty result, so a reparse replaces stale findings. A
// failure here does not fail or requeue the parse job: the observation and
// derived indexes are already committed. The job is marked degraded and an
// operator-visible event is recorded; a later successful scan repairs it.
func (p *Parser) scanFindings(ctx context.Context, job store.ParseJobRecord, obs observe.TraceObservation) {
	if !p.autoScan || p.detectors == nil {
		return
	}
	snap := p.detectors.Snapshot()
	if snap == nil {
		return
	}
	findings, err := snap.Runner().Analyze(ctx, obs)
	if err == nil {
		err = p.store.SaveFindings(obs.TraceID, findings)
	}
	if err != nil {
		p.recordFindingsFailure(job, err)
	}
}

// recordFindingsFailure keeps the "parsed" trace honest. The observation is
// already committed, so the job is not requeued: the job is marked degraded
// instead, and an operator-visible event says which detector run failed.
func (p *Parser) recordFindingsFailure(job store.ParseJobRecord, cause error) {
	slog.Warn("Auto findings scan failed", "trace_id", job.TraceID, "job_id", job.ID, "error", cause)
	if _, err := p.store.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: "parse:findings_failed:" + job.TraceID,
		Source:      "parse_worker",
		Category:    "analysis",
		Severity:    "warning",
		Title:       "Findings scan failed",
		Message:     cause.Error(),
		TraceID:     job.TraceID,
		JobID:       fmt.Sprintf("%d", job.ID),
	}); err != nil {
		slog.Warn("Record findings failure event failed", "trace_id", job.TraceID, "error", err)
	}
	if err := p.store.MarkParseJobDegraded(job.ID, job.Attempts, cause.Error()); err != nil {
		slog.Warn("Mark parse job degraded failed", "job_id", job.ID, "error", err)
	}
}

// projectRecordFor adapts the project declaration to the write shape without
// making the store depend on projectid.
func projectRecordFor(obs observe.TraceObservation) *store.ProjectRecord {
	outcome := projectid.Extract(obs)
	switch {
	case outcome.Declaration != nil:
		return &store.ProjectRecord{
			Root:          outcome.Declaration.Root,
			RootKey:       outcome.Declaration.Key,
			Source:        string(outcome.Declaration.Source),
			MultipleRoots: outcome.Declaration.MultipleRoots,
		}
	case len(outcome.Rejections) > 0:
		// Keep the reason, not just the absence of a project: a harness that
		// changed its prompt format must be distinguishable from traffic that
		// declares nothing at all.
		rejection := outcome.Rejections[0]
		return &store.ProjectRecord{
			Rejected: true,
			Source:   string(rejection.Source),
			Reason:   string(rejection.Reason),
			Evidence: rejection.Evidence,
		}
	default:
		return nil
	}
}

// PersistObservationAndDerived writes an observation together with the two
// indexes derived from it - the resources it named and the project it declared
// - in one store transaction, then refreshes the session project rollup.
//
// This is the same atomic unit the parse worker commits. Every path that
// rewrites an observation (reanalysis) must use this instead of SaveObservation
// followed by PersistTraceDerivations: a split write can leave the terminal
// parse_jobs row (status=parsed, updated_at=now) without its trace_projects
// row, and the historical sweep's terminal watermark would treat that trace as
// already settled and never re-derive it.
func PersistObservationAndDerived(ctx context.Context, st *store.Store, traceID string, obs observe.TraceObservation) error {
	if st == nil {
		return errors.New("trace store is nil")
	}
	sessionID, err := st.SessionIDForTrace(traceID)
	if err != nil {
		return err
	}
	if err := st.SaveObservationAndDerived(ctx, obs, StoreResourceAccesses(obs), sessionID, projectRecordFor(obs)); err != nil {
		return err
	}
	return st.RebuildSessionProject(sessionID)
}

// PersistTraceDerivations writes only the indexes derived from one parsed
// exchange: the resources it named and the project it declared. It is for
// paths that deliberately do not rewrite the observation (a findings-only
// rescan). Observation writers use PersistObservationAndDerived so the
// terminal parse job and its attribution commit atomically.
func PersistTraceDerivations(st *store.Store, traceID string, obs observe.TraceObservation) error {
	if err := st.SaveTraceResources(traceID, StoreResourceAccesses(obs)); err != nil {
		return err
	}
	return PersistTraceProject(st, traceID, obs)
}

// PersistTraceProject records the project one trace declared and refreshes its
// session's rollup.
//
// A trace that declares nothing still replaces its row with nothing: the parse
// may be a reparse of an older cassette, and a declaration the extractor no
// longer finds must not survive as a stale project.
func PersistTraceProject(st *store.Store, traceID string, obs observe.TraceObservation) error {
	sessionID, err := st.SessionIDForTrace(traceID)
	if err != nil {
		return err
	}
	if err := st.SaveTraceProject(traceID, sessionID, projectRecordFor(obs)); err != nil {
		return err
	}
	return st.RebuildSessionProject(sessionID)
}

// StoreResourceAccesses adapts the extracted values to the write shape without
// making the store depend on the extractor.
func StoreResourceAccesses(obs observe.TraceObservation) []store.ResourceAccess {
	extracted := resources.Extract(obs)
	accesses := make([]store.ResourceAccess, 0, len(extracted))
	for _, item := range extracted {
		accesses = append(accesses, store.ResourceAccess{
			Kind:     item.Kind,
			Value:    item.Value,
			Count:    item.Count,
			Position: item.Position,
		})
	}
	return accesses
}

func ReparseTrace(ctx context.Context, st *store.Store, registry *observe.Registry, traceID string) (observe.TraceObservation, error) {
	// Empty selects the package default (xir); callers that need the rollback
	// engine pass it explicitly through ReparseTraceWithEngine.
	return ReparseTraceWithEngine(ctx, st, registry, "", traceID)
}

// ReparseTraceWithEngine parses one cassette with the selected observation
// engine. The XIR engine returns ErrUnsupported for the exchanges it does not
// model yet (streamed responses, client entry exchanges); those fall back to
// the observe registry instead of failing the parse job.
func ReparseTraceWithEngine(ctx context.Context, st *store.Store, registry *observe.Registry, engine, traceID string) (observe.TraceObservation, error) {
	if st == nil {
		return observe.TraceObservation{}, errors.New("trace store is nil")
	}
	if registry == nil {
		registry = observe.NewDefaultRegistry()
	}
	entry, err := st.GetByID(traceID)
	if err != nil {
		return observe.TraceObservation{}, err
	}
	source, err := cassette.OpenTrace(entry.LogPath)
	if err != nil {
		return observe.TraceObservation{}, err
	}
	prelude := source.Prelude()
	if prelude == nil {
		return observe.TraceObservation{}, errors.New("cassette prelude is missing")
	}
	reqBody, err := source.ReadSection(ctx, cassette.SectionRequestBody)
	if err != nil {
		return observe.TraceObservation{}, err
	}
	resBody, err := source.ReadSection(ctx, cassette.SectionResponseBody)
	if err != nil {
		return observe.TraceObservation{}, err
	}
	parsed := prelude
	exchange := parsed.Header.Meta
	if indexed, err := st.GetTraceExchangeMetadata(entry.ID); err == nil {
		mergeExchangeMetadata(&exchange, indexed)
	}
	applyExchangeFallbacks(&exchange, entry.LogPath)
	input := observe.ParseInput{
		TraceID:          entry.ID,
		CassettePath:     entry.LogPath,
		Header:           parsed.Header,
		Events:           parsed.Events,
		RequestBody:      reqBody,
		ResponseBody:     resBody,
		IsStream:         parsed.Header.Layout.IsStream,
		ExchangeKind:     exchange.ExchangeKind,
		ExchangeRole:     exchange.ExchangeRole,
		ParentExchangeID: exchange.ParentExchangeID,
		SequenceIndex:    exchange.SequenceIndex,
		RequestAuditID:   exchange.RequestAuditID,
		ResponseID:       exchange.ResponseID,
	}
	if normalizeParserEngine(engine) == "xir" {
		obs, xirErr := xirobserve.Parse(ctx, input)
		if xirErr == nil {
			return obs, nil
		}
		if !errors.Is(xirErr, xirobserve.ErrUnsupported) {
			return obs, xirErr
		}
		// Unsupported exchange: keep the observe parser as the fallback so a
		// stream or entry exchange is still observed.
	}
	obs, err := registry.Parse(ctx, input)
	if errors.Is(err, observe.ErrNoParser) {
		// The exchange is well-formed traffic for an operation this build does not
		// parse, for example /v1/embeddings. Recording it as a failed observation
		// would fail the parse job and every later reanalysis of the trace, for a
		// payload nothing is wrong with; record it as unsupported instead.
		return observe.UnsupportedObservation(input), nil
	}
	return obs, err
}

func normalizeParserEngine(engine string) string {
	if strings.EqualFold(strings.TrimSpace(engine), "observe") {
		return "observe"
	}
	return "xir"
}

func mergeExchangeMetadata(dst *recordfile.MetaData, src recordfile.MetaData) {
	if dst.ExchangeKind == "" {
		dst.ExchangeKind = src.ExchangeKind
	}
	if dst.ExchangeRole == "" {
		dst.ExchangeRole = src.ExchangeRole
	}
	if dst.ParentExchangeID == "" {
		dst.ParentExchangeID = src.ParentExchangeID
	}
	if dst.SequenceIndex == 0 {
		dst.SequenceIndex = src.SequenceIndex
	}
	if dst.RequestAuditID == "" {
		dst.RequestAuditID = src.RequestAuditID
	}
	if dst.ResponseID == "" {
		dst.ResponseID = src.ResponseID
	}
}

func applyExchangeFallbacks(meta *recordfile.MetaData, cassettePath string) {
	if meta.ExchangeKind == "" && isEntryExchangeHint(*meta, cassettePath) {
		meta.ExchangeKind = "entry"
	}
	if meta.ExchangeKind == "" && isModelExchangeHint(*meta) {
		meta.ExchangeKind = "model"
	}
	if meta.ExchangeRole == "" {
		switch meta.ExchangeKind {
		case "entry":
			meta.ExchangeRole = "client_request"
		case "model":
			meta.ExchangeRole = "primary_model_call"
		}
	}
}

func isEntryExchangeHint(meta recordfile.MetaData, cassettePath string) bool {
	if meta.ExchangeRole == "client_request" {
		return true
	}
	lowerPath := strings.ToLower(filepath.ToSlash(cassettePath))
	if strings.Contains(lowerPath, "/entry/") || strings.Contains(lowerPath, "_entry") || strings.Contains(lowerPath, "-entry") {
		return true
	}
	return false
}

func isModelExchangeHint(meta recordfile.MetaData) bool {
	return meta.Model != "" || meta.Provider != "" || meta.SelectedUpstreamID != "" || meta.SelectedUpstreamBaseURL != ""
}
