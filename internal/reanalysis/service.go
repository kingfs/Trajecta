package reanalysis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/analyzer"
	"github.com/kingfs/Trajecta/internal/detector"
	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/sessionanalysis"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

const (
	JobTypeTraceReparse     = "trace_reparse"
	JobTypeTraceRescan      = "trace_rescan"
	JobTypeTraceRepair      = "trace_repair_usage"
	JobTypeTraceReanalyze   = "trace_reanalyze"
	JobTypeSessionReanalyze = "session_reanalyze"
	JobTypeBatchReanalyze   = "batch_reanalyze"

	TargetTypeTrace   = "trace"
	TargetTypeSession = "session"
	TargetTypeBatch   = "batch"

	StepReparseObservation = "reparse_observation"
	StepScanFindings       = "scan_findings"
	StepRepairUsage        = "repair_usage"
	StepSessionAnalysis    = "session_analysis"
)

type Service struct {
	store     *store.Store
	registry  *observe.Registry
	runner    *analyzer.Runner
	detectors *detector.Runtime
	now       func() time.Time
	// parserEngine is the selected observation parser; empty defaults to
	// observe.
	parserEngine string
}

type Options struct {
	Registry *observe.Registry
	Runner   *analyzer.Runner
	// ParserEngine selects the observation parser ("xir" default, "observe"
	// rollback); the XIR engine falls back to observe for unsupported
	// exchanges.
	ParserEngine string
	// DetectorRuntime, when set, supplies the observation runner from the
	// published detection-plugin snapshot, so enabling/disabling a detector
	// plugin takes effect on the next job without a restart. An explicit Runner
	// still wins for tests and callers that pin a detector set.
	DetectorRuntime *detector.Runtime
	Now             func() time.Time
}

type TraceOptions struct {
	Scan bool
}

type RepairUsageOptions struct {
	RewriteCassette bool
}

type SessionOptions struct {
	Reparse bool
	Scan    bool
}

type BatchOptions struct {
	Filter      store.ListFilter `json:"filter"`
	Limit       int              `json:"limit"`
	RepairUsage bool             `json:"repair_usage"`
	Reparse     bool             `json:"reparse"`
	Scan        bool             `json:"scan"`
}

type Result struct {
	Job              store.AnalysisJobRecord `json:"job"`
	Usage            *UsageRepairResult      `json:"usage,omitempty"`
	Observation      *ObservationResult      `json:"observation,omitempty"`
	Findings         *FindingsResult         `json:"findings,omitempty"`
	Session          *SessionResult          `json:"session,omitempty"`
	Batch            *BatchResult            `json:"batch,omitempty"`
	RequestNodes     int                     `json:"request_nodes,omitempty"`
	ResponseNodes    int                     `json:"response_nodes,omitempty"`
	StreamEvents     int                     `json:"stream_events,omitempty"`
	FindingCount     int                     `json:"finding_count,omitempty"`
	CriticalFindings int                     `json:"critical_findings,omitempty"`
	HighFindings     int                     `json:"high_findings,omitempty"`
}

type SessionResult struct {
	SessionID     string `json:"session_id"`
	TraceCount    int    `json:"trace_count"`
	AnalysisRunID int64  `json:"analysis_run_id"`
	FindingRefs   int    `json:"finding_refs"`
}

type BatchResult struct {
	TraceCount int     `json:"trace_count"`
	JobIDs     []int64 `json:"job_ids"`
}

type UsageRepairResult struct {
	TraceID         string               `json:"trace_id"`
	Before          recordfile.UsageInfo `json:"before"`
	After           recordfile.UsageInfo `json:"after"`
	Changed         bool                 `json:"changed"`
	IndexUpdated    bool                 `json:"index_updated"`
	CassetteRewrote bool                 `json:"cassette_rewrote"`
}

type ObservationResult struct {
	TraceID       string `json:"trace_id"`
	Parser        string `json:"parser"`
	ParserVersion string `json:"parser_version"`
	Status        string `json:"status"`
}

type FindingsResult struct {
	TraceID  string         `json:"trace_id"`
	Count    int            `json:"count"`
	Severity map[string]int `json:"severity"`
}

func New(st *store.Store, opts Options) *Service {
	registry := opts.Registry
	if registry == nil {
		registry = observe.NewDefaultRegistry()
	}
	runner := opts.Runner
	if runner == nil && opts.DetectorRuntime == nil {
		runner = analyzer.NewRunner()
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	parserEngine := "xir"
	if strings.EqualFold(strings.TrimSpace(opts.ParserEngine), "observe") {
		parserEngine = "observe"
	}
	return &Service{store: st, registry: registry, runner: runner, detectors: opts.DetectorRuntime, now: now, parserEngine: parserEngine}
}

// currentRunner resolves the observation runner for one job. An explicit Runner
// pins the set; otherwise the detection-plugin snapshot supplies it, falling back
// to the builtin default when no runtime is wired.
func (s *Service) currentRunner() *analyzer.Runner {
	if s.runner != nil {
		return s.runner
	}
	if s.detectors != nil {
		return s.detectors.Snapshot().Runner()
	}
	return analyzer.NewRunner()
}

func (s *Service) ReparseTrace(ctx context.Context, traceID string, opts TraceOptions) (Result, error) {
	steps := []string{StepReparseObservation}
	if opts.Scan {
		steps = append(steps, StepScanFindings)
	}
	job, err := s.createTraceJobRunning(JobTypeTraceReparse, traceID, steps)
	if err != nil {
		return Result{}, err
	}
	// This call runs the job inline instead of handing it to a background
	// delivery, which would have started it; mark it here so attempts and
	// started_at are recorded exactly once.
	result, err := s.runTraceJob(ctx, job, opts)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

// RegroupFindings re-derives one trace's stored findings and nothing else.
//
// It parses the cassette, runs the detector snapshot, and replaces the findings
// rows; it deliberately does not write the observation back, refresh the derived
// indexes, or record an analysis job. That is the one-off backfill behind
// `trajecta analyze regroup-findings`: historical rows get their value
// fingerprint and a container/child duplicate folds into the precise node, while
// the command stays cheap enough to run next to a live server.
func (s *Service) RegroupFindings(ctx context.Context, traceID string) (FindingsResult, error) {
	obs, err := observeworker.ReparseTraceWithEngine(ctx, s.store, s.registry, s.parserEngine, traceID)
	if err != nil {
		return FindingsResult{}, err
	}
	findings, err := s.currentRunner().Analyze(ctx, obs)
	if err != nil {
		return FindingsResult{}, err
	}
	if err := s.store.SaveFindings(traceID, findings); err != nil {
		return FindingsResult{}, err
	}
	return findingsResult(traceID, findings), nil
}

func (s *Service) RescanTrace(ctx context.Context, traceID string) (Result, error) {
	job, err := s.createTraceJobRunning(JobTypeTraceRescan, traceID, []string{StepScanFindings})
	if err != nil {
		return Result{}, err
	}
	result, err := s.runTraceJob(ctx, job, TraceOptions{Scan: true})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func (s *Service) RepairTraceUsage(ctx context.Context, traceID string, opts RepairUsageOptions) (Result, error) {
	job, err := s.createTraceJobRunning(JobTypeTraceRepair, traceID, []string{StepRepairUsage})
	if err != nil {
		return Result{}, err
	}
	result, err := s.runRepairUsageJob(ctx, job, opts)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func (s *Service) ReanalyzeTrace(ctx context.Context, traceID string) (Result, error) {
	job, err := s.createTraceJobRunning(JobTypeTraceReanalyze, traceID, []string{StepReparseObservation, StepScanFindings})
	if err != nil {
		return Result{}, err
	}
	result, err := s.runTraceJob(ctx, job, TraceOptions{Scan: true})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func (s *Service) EnqueueTraceReparse(traceID string, opts TraceOptions) (store.AnalysisJobRecord, error) {
	steps := []string{StepReparseObservation}
	if opts.Scan {
		steps = append(steps, StepScanFindings)
	}
	return s.createTraceJob(JobTypeTraceReparse, traceID, steps)
}

func (s *Service) EnqueueTraceRescan(traceID string) (store.AnalysisJobRecord, error) {
	return s.createTraceJob(JobTypeTraceRescan, traceID, []string{StepScanFindings})
}

func (s *Service) EnqueueTraceRepairUsage(traceID string) (store.AnalysisJobRecord, error) {
	return s.createTraceJob(JobTypeTraceRepair, traceID, []string{StepRepairUsage})
}

func (s *Service) EnqueueTraceReanalyze(traceID string) (store.AnalysisJobRecord, error) {
	return s.createTraceJob(JobTypeTraceReanalyze, traceID, []string{StepReparseObservation, StepScanFindings})
}

func (s *Service) ReanalyzeSession(ctx context.Context, sessionID string, opts SessionOptions) (Result, error) {
	job, err := s.createSessionJobRunning(sessionID, opts)
	if err != nil {
		return Result{}, err
	}
	return s.runSessionJob(ctx, job, opts)
}

func (s *Service) EnqueueSessionReanalyze(sessionID string, opts SessionOptions) (store.AnalysisJobRecord, error) {
	return s.createSessionJob(sessionID, opts)
}

func (s *Service) ReanalyzeBatch(ctx context.Context, opts BatchOptions) (Result, error) {
	job, err := s.createBatchJobRunning(opts)
	if err != nil {
		return Result{}, err
	}
	return s.runBatchJob(ctx, job, opts)
}

func (s *Service) EnqueueBatchReanalyze(opts BatchOptions) (store.AnalysisJobRecord, error) {
	return s.createBatchJob(opts)
}

func (s *Service) ExecuteJob(ctx context.Context, job store.AnalysisJobRecord) (Result, error) {
	switch job.JobType {
	case JobTypeTraceReparse:
		return s.runTraceJob(ctx, job, TraceOptions{Scan: stepsContain(job.StepsJSON, StepScanFindings)})
	case JobTypeTraceRescan:
		return s.runTraceJob(ctx, job, TraceOptions{Scan: true})
	case JobTypeTraceRepair:
		return s.runRepairUsageJob(ctx, job, RepairUsageOptions{})
	case JobTypeTraceReanalyze:
		return s.runTraceJob(ctx, job, TraceOptions{Scan: true})
	case JobTypeSessionReanalyze:
		return s.runSessionJob(ctx, job, SessionOptions{
			Reparse: stepsContain(job.StepsJSON, StepReparseObservation),
			Scan:    stepsContain(job.StepsJSON, StepScanFindings),
		})
	case JobTypeBatchReanalyze:
		opts, err := batchOptionsFromJob(job)
		if err != nil {
			return Result{}, err
		}
		return s.runBatchJob(ctx, job, opts)
	default:
		return Result{}, fmt.Errorf("unsupported analysis job type %q", job.JobType)
	}
}

func (s *Service) runRepairUsageJob(ctx context.Context, job store.AnalysisJobRecord, opts RepairUsageOptions) (Result, error) {
	// The caller already owns the job: a delivery started it, or an inline
	// wrapper created it in the running state.
	var err error
	defer func() {
		if err != nil {
			if ctx.Err() != nil {
				// Interrupted, not failed: return the row to queued without
				// touching the attempts token, and never mark a canceled job
				// failed. The delivery stays unacknowledged for redelivery.
				_ = s.store.ReleaseAnalysisJob(job.ID, job.Attempts)
				return
			}
			_ = s.store.MarkAnalysisJobFailed(job.ID, job.Attempts, err.Error())
		}
	}()

	select {
	case <-ctx.Done():
		err = ctx.Err()
		return Result{}, err
	default:
	}

	repair, err := s.repairUsage(job.TargetID, opts)
	if err != nil {
		return Result{}, err
	}
	result := Result{Job: job, Usage: &repair}
	resultJSON, marshalErr := json.Marshal(resultSummary(result))
	if marshalErr != nil {
		err = marshalErr
		return Result{}, err
	}
	if err = s.store.MarkAnalysisJobCompleted(job.ID, job.Attempts, string(resultJSON)); err != nil {
		return Result{}, err
	}
	result.Job, err = s.store.GetAnalysisJob(job.ID)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func (s *Service) repairUsage(traceID string, opts RepairUsageOptions) (UsageRepairResult, error) {
	entry, err := s.store.GetByID(traceID)
	if err != nil {
		return UsageRepairResult{}, err
	}
	source, err := cassette.OpenTrace(entry.LogPath)
	if err != nil {
		return UsageRepairResult{}, err
	}
	parsed := source.Prelude()
	if parsed == nil {
		return UsageRepairResult{}, errors.New("cassette prelude is missing")
	}
	// Validate the rewrite format before reading the response body or writing
	// anything: a legacy V2 cassette cannot carry a rewritten prelude, and must
	// fail without touching the logs index.
	if opts.RewriteCassette && parsed.Header.Version != "LLM_PROXY_V3" {
		return UsageRepairResult{}, fmt.Errorf("cassette usage rewrite requires LLM_PROXY_V3, got %q", parsed.Header.Version)
	}
	resBody, err := source.ReadSection(context.Background(), cassette.SectionResponseBody)
	if err != nil {
		return UsageRepairResult{}, err
	}
	pipeline := llm.NewResponsePipeline(parsed.Header.Meta.Provider, parsed.Header.Meta.Endpoint, parsed.Header.Layout.IsStream)
	pipeline.Feed(resBody)
	pipeline.Finalize()
	usage, ok := pipeline.Usage()
	if !ok {
		return UsageRepairResult{}, errors.New("usage not found in recorded response")
	}
	after := recordfile.UsageInfo(usage)
	before := parsed.Header.Usage
	changed := !usageEqual(before, after)
	repair := UsageRepairResult{
		TraceID:         traceID,
		Before:          before,
		After:           after,
		Changed:         changed,
		IndexUpdated:    false,
		CassetteRewrote: false,
	}
	var rewrite *cassetteUsageRewrite
	if opts.RewriteCassette {
		rewrite, err = prepareCassetteUsageRewrite(entry.LogPath, parsed, after)
		if err != nil {
			return UsageRepairResult{}, err
		}
		// Write the complete new cassette atomically before touching the index.
		// A write error leaves both the old cassette and the old logs row.
		if err := rewrite.apply(); err != nil {
			return UsageRepairResult{}, err
		}
		repair.CassetteRewrote = true
		if !bytes.Equal(rewrite.original, rewrite.updated) {
			repair.Changed = true
		}
	}
	if err := s.store.UpdateLogUsage(traceID, after); err != nil {
		if rewrite != nil {
			// The file already holds the new usage; put the complete original
			// back so a reported failure leaves the index and the cassette in
			// their old consistent state. If the process dies between the two
			// steps, a rerun recomputes the same usage and updates the index.
			if restoreErr := rewrite.restore(); restoreErr != nil {
				return UsageRepairResult{}, fmt.Errorf("update log usage: %w; restore cassette: %v", err, restoreErr)
			}
		}
		return UsageRepairResult{}, err
	}
	repair.IndexUpdated = true
	return repair, nil
}

func (s *Service) createTraceJob(jobType string, traceID string, steps []string) (store.AnalysisJobRecord, error) {
	return s.createTraceJobWithStatus(jobType, traceID, steps, store.AnalysisJobStatusQueued)
}

// createTraceJobRunning creates a job that this call executes inline. Creating
// it already running keeps a delivery from starting the same row between the
// insert and the inline run: only queued rows are announced to the queue, so a
// running inline row has no message to race with.
func (s *Service) createTraceJobRunning(jobType string, traceID string, steps []string) (store.AnalysisJobRecord, error) {
	return s.createTraceJobWithStatus(jobType, traceID, steps, store.AnalysisJobStatusRunning)
}

func (s *Service) createTraceJobWithStatus(jobType string, traceID string, steps []string, status string) (store.AnalysisJobRecord, error) {
	if s == nil || s.store == nil {
		return store.AnalysisJobRecord{}, errors.New("reanalysis store is nil")
	}
	if traceID == "" {
		return store.AnalysisJobRecord{}, errors.New("trace id is required")
	}
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return store.AnalysisJobRecord{}, err
	}
	now := s.now()
	job := store.AnalysisJobRecord{
		JobType:    jobType,
		TargetType: TargetTypeTrace,
		TargetID:   traceID,
		Status:     status,
		StepsJSON:  string(stepsJSON),
		ResultJSON: "{}",
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	markInlineJobRunning(&job, status, now)
	return s.store.CreateAnalysisJob(job)
}

func (s *Service) createSessionJob(sessionID string, opts SessionOptions) (store.AnalysisJobRecord, error) {
	return s.createSessionJobWithStatus(sessionID, opts, store.AnalysisJobStatusQueued)
}

func (s *Service) createSessionJobRunning(sessionID string, opts SessionOptions) (store.AnalysisJobRecord, error) {
	return s.createSessionJobWithStatus(sessionID, opts, store.AnalysisJobStatusRunning)
}

func (s *Service) createSessionJobWithStatus(sessionID string, opts SessionOptions, status string) (store.AnalysisJobRecord, error) {
	if s == nil || s.store == nil {
		return store.AnalysisJobRecord{}, errors.New("reanalysis store is nil")
	}
	if sessionID == "" {
		return store.AnalysisJobRecord{}, errors.New("session id is required")
	}
	steps := []string{}
	if opts.Reparse {
		steps = append(steps, StepReparseObservation)
	}
	if opts.Scan {
		steps = append(steps, StepScanFindings)
	}
	steps = append(steps, StepSessionAnalysis)
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return store.AnalysisJobRecord{}, err
	}
	now := s.now()
	job := store.AnalysisJobRecord{
		JobType:    JobTypeSessionReanalyze,
		TargetType: TargetTypeSession,
		TargetID:   sessionID,
		Status:     status,
		StepsJSON:  string(stepsJSON),
		ResultJSON: "{}",
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	markInlineJobRunning(&job, status, now)
	return s.store.CreateAnalysisJob(job)
}

func (s *Service) createBatchJob(opts BatchOptions) (store.AnalysisJobRecord, error) {
	return s.createBatchJobWithStatus(opts, store.AnalysisJobStatusQueued)
}

func (s *Service) createBatchJobRunning(opts BatchOptions) (store.AnalysisJobRecord, error) {
	return s.createBatchJobWithStatus(opts, store.AnalysisJobStatusRunning)
}

func (s *Service) createBatchJobWithStatus(opts BatchOptions, status string) (store.AnalysisJobRecord, error) {
	if s == nil || s.store == nil {
		return store.AnalysisJobRecord{}, errors.New("reanalysis store is nil")
	}
	if !opts.RepairUsage && !opts.Reparse && !opts.Scan {
		return store.AnalysisJobRecord{}, errors.New("batch reanalysis requires at least one step")
	}
	if opts.Limit <= 0 {
		opts.Limit = 1000
	}
	steps := []string{}
	if opts.RepairUsage {
		steps = append(steps, StepRepairUsage)
	}
	if opts.Reparse {
		steps = append(steps, StepReparseObservation)
	}
	if opts.Scan {
		steps = append(steps, StepScanFindings)
	}
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return store.AnalysisJobRecord{}, err
	}
	requestJSON, err := json.Marshal(opts)
	if err != nil {
		return store.AnalysisJobRecord{}, err
	}
	now := s.now()
	job := store.AnalysisJobRecord{
		JobType:     JobTypeBatchReanalyze,
		TargetType:  TargetTypeBatch,
		TargetID:    "trace_filter",
		Status:      status,
		StepsJSON:   string(stepsJSON),
		RequestJSON: string(requestJSON),
		ResultJSON:  "{}",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	markInlineJobRunning(&job, status, now)
	return s.store.CreateAnalysisJob(job)
}

// markInlineJobRunning stamps the fields a delivery start would have set, so
// attempts and started_at are recorded exactly once for an inline execution.
func markInlineJobRunning(job *store.AnalysisJobRecord, status string, now time.Time) {
	if job == nil || status != store.AnalysisJobStatusRunning {
		return
	}
	job.Attempts = 1
	job.StartedAt = now
}

func (s *Service) runTraceJob(ctx context.Context, job store.AnalysisJobRecord, opts TraceOptions) (Result, error) {
	// The caller already owns the job: a delivery started it, or an inline
	// wrapper created it in the running state.
	result := Result{Job: job}
	var err error
	defer func() {
		if err != nil {
			if ctx.Err() != nil {
				// Interrupted, not failed: return the row to queued without
				// touching the attempts token, and never mark a canceled job
				// failed. The delivery stays unacknowledged for redelivery.
				_ = s.store.ReleaseAnalysisJob(job.ID, job.Attempts)
				return
			}
			_ = s.store.MarkAnalysisJobFailed(job.ID, job.Attempts, err.Error())
		}
	}()

	var obs observe.TraceObservation
	// Both job types parse the cassette. A rescan only differs in that it does not
	// write the observation back, so it is the same read either way; the semantic
	// nodes are no longer stored, which is why reading them back is not an option.
	obs, err = observeworker.ReparseTraceWithEngine(ctx, s.store, s.registry, s.parserEngine, job.TargetID)
	if err != nil {
		return Result{}, err
	}
	if job.JobType == JobTypeTraceRescan {
		// A rescan leaves the stored observation and its parse job alone and
		// updates only the derived indexes: it answers "what did this trace
		// touch" and "which project was it working in" without changing the
		// terminal parse state.
		if err = observeworker.PersistTraceDerivations(s.store, job.TargetID, obs); err != nil {
			return Result{}, err
		}
	} else {
		// Observation, resources, project attribution and the terminal
		// parse_jobs row commit in one transaction. Writing the observation
		// first let a crash or a failed derivation leave a parsed job with no
		// project row, which the backfill terminal watermark would then skip.
		if err = observeworker.PersistObservationAndDerived(ctx, s.store, job.TargetID, obs); err != nil {
			return Result{}, err
		}
	}

	if job.JobType != JobTypeTraceRescan {
		result.Observation = &ObservationResult{
			TraceID:       obs.TraceID,
			Parser:        obs.Parser,
			ParserVersion: obs.ParserVersion,
			Status:        string(obs.Status),
		}
		result.RequestNodes = len(obs.Request.Nodes)
		result.ResponseNodes = len(obs.Response.Nodes)
		result.StreamEvents = len(obs.Stream.Events)
	}

	if opts.Scan {
		findings, scanErr := s.currentRunner().Analyze(ctx, obs)
		if scanErr != nil {
			err = scanErr
			return Result{}, err
		}
		if saveErr := s.store.SaveFindings(job.TargetID, findings); saveErr != nil {
			err = saveErr
			return Result{}, err
		}
		findingsResult := findingsResult(job.TargetID, findings)
		result.Findings = &findingsResult
		result.FindingCount = findingsResult.Count
		result.CriticalFindings = findingsResult.Severity[string(observe.SeverityCritical)]
		result.HighFindings = findingsResult.Severity[string(observe.SeverityHigh)]
	}

	resultJSON, marshalErr := json.Marshal(resultSummary(result))
	if marshalErr != nil {
		err = marshalErr
		return Result{}, err
	}
	if err = s.store.MarkAnalysisJobCompleted(job.ID, job.Attempts, string(resultJSON)); err != nil {
		return Result{}, err
	}
	result.Job, err = s.store.GetAnalysisJob(job.ID)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func (s *Service) runSessionJob(ctx context.Context, job store.AnalysisJobRecord, opts SessionOptions) (Result, error) {
	// The caller already owns the job: a delivery started it, or an inline
	// wrapper created it in the running state.
	result := Result{Job: job}
	var err error
	defer func() {
		if err != nil {
			if ctx.Err() != nil {
				// Interrupted, not failed: return the row to queued without
				// touching the attempts token, and never mark a canceled job
				// failed. The delivery stays unacknowledged for redelivery.
				_ = s.store.ReleaseAnalysisJob(job.ID, job.Attempts)
				return
			}
			_ = s.store.MarkAnalysisJobFailed(job.ID, job.Attempts, err.Error())
		}
	}()

	summary, err := s.store.GetSession(job.TargetID)
	if err != nil {
		return Result{}, err
	}
	traces, err := s.store.ListTracesBySession(job.TargetID)
	if err != nil {
		return Result{}, err
	}
	if opts.Reparse || opts.Scan {
		for _, trace := range traces {
			select {
			case <-ctx.Done():
				err = ctx.Err()
				return Result{}, err
			default:
			}
			if opts.Reparse && opts.Scan {
				if _, err = s.ReanalyzeTrace(ctx, trace.ID); err != nil {
					return Result{}, err
				}
				continue
			}
			if opts.Reparse {
				if _, err = s.ReparseTrace(ctx, trace.ID, TraceOptions{}); err != nil {
					return Result{}, err
				}
				continue
			}
			if opts.Scan {
				if _, err = s.RescanTrace(ctx, trace.ID); err != nil {
					return Result{}, err
				}
			}
		}
		traces, err = s.store.ListTracesBySession(job.TargetID)
		if err != nil {
			return Result{}, err
		}
	}
	// One grouped read for the whole session replaces the per-trace findings
	// query this loop used to run.
	traceIDs := make([]string, 0, len(traces))
	for _, trace := range traces {
		traceIDs = append(traceIDs, trace.ID)
	}
	findingsByTrace, err := s.store.ListFindingsByTraceIDs(traceIDs)
	if err != nil {
		return Result{}, err
	}
	for _, trace := range traces {
		if _, ok := findingsByTrace[trace.ID]; !ok {
			// Keep every trace of the session in the map, the way the per-trace
			// read did for a trace without findings.
			findingsByTrace[trace.ID] = nil
		}
	}
	output := sessionanalysis.Build(summary, traces, findingsByTrace)
	outputJSON, err := sessionanalysis.Marshal(output)
	if err != nil {
		return Result{}, err
	}
	runID, err := s.store.SaveAnalysisRun(store.AnalysisRunRecord{
		SessionID:       job.TargetID,
		Kind:            sessionanalysis.Kind,
		Analyzer:        sessionanalysis.AnalyzerName,
		AnalyzerVersion: sessionanalysis.AnalyzerVersion,
		InputRef:        "session:" + job.TargetID,
		OutputJSON:      outputJSON,
		Status:          "completed",
	})
	if err != nil {
		return Result{}, err
	}
	result.Session = &SessionResult{
		SessionID:     job.TargetID,
		TraceCount:    len(output.TraceRefs),
		AnalysisRunID: runID,
		FindingRefs:   len(output.FindingRefs),
	}
	resultJSON, marshalErr := json.Marshal(resultSummary(result))
	if marshalErr != nil {
		err = marshalErr
		return Result{}, err
	}
	if err = s.store.MarkAnalysisJobCompleted(job.ID, job.Attempts, string(resultJSON)); err != nil {
		return Result{}, err
	}
	result.Job, err = s.store.GetAnalysisJob(job.ID)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func (s *Service) runBatchJob(ctx context.Context, job store.AnalysisJobRecord, opts BatchOptions) (Result, error) {
	// The caller already owns the job: a delivery started it, or an inline
	// wrapper created it in the running state.
	result := Result{Job: job}
	var err error
	defer func() {
		if err != nil {
			if ctx.Err() != nil {
				// Interrupted, not failed: return the row to queued without
				// touching the attempts token, and never mark a canceled job
				// failed. The delivery stays unacknowledged for redelivery.
				_ = s.store.ReleaseAnalysisJob(job.ID, job.Attempts)
				return
			}
			_ = s.store.MarkAnalysisJobFailed(job.ID, job.Attempts, err.Error())
		}
	}()
	if opts.Limit <= 0 {
		opts.Limit = 1000
	}
	traceIDs, err := s.store.ListTraceIDs(opts.Filter, opts.Limit)
	if err != nil {
		return Result{}, err
	}
	batch := BatchResult{TraceCount: len(traceIDs)}
	for _, traceID := range traceIDs {
		select {
		case <-ctx.Done():
			err = ctx.Err()
			return Result{}, err
		default:
		}
		if opts.RepairUsage {
			child, childErr := s.EnqueueTraceRepairUsage(traceID)
			if childErr != nil {
				err = childErr
				return Result{}, err
			}
			batch.JobIDs = append(batch.JobIDs, child.ID)
		}
		if opts.Reparse && opts.Scan {
			child, childErr := s.EnqueueTraceReanalyze(traceID)
			if childErr != nil {
				err = childErr
				return Result{}, err
			}
			batch.JobIDs = append(batch.JobIDs, child.ID)
			continue
		}
		if opts.Reparse {
			child, childErr := s.EnqueueTraceReparse(traceID, TraceOptions{})
			if childErr != nil {
				err = childErr
				return Result{}, err
			}
			batch.JobIDs = append(batch.JobIDs, child.ID)
			continue
		}
		if opts.Scan {
			child, childErr := s.EnqueueTraceRescan(traceID)
			if childErr != nil {
				err = childErr
				return Result{}, err
			}
			batch.JobIDs = append(batch.JobIDs, child.ID)
		}
	}
	result.Batch = &batch
	resultJSON, marshalErr := json.Marshal(resultSummary(result))
	if marshalErr != nil {
		err = marshalErr
		return Result{}, err
	}
	if err = s.store.MarkAnalysisJobCompleted(job.ID, job.Attempts, string(resultJSON)); err != nil {
		return Result{}, err
	}
	result.Job, err = s.store.GetAnalysisJob(job.ID)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func findingsResult(traceID string, findings []observe.Finding) FindingsResult {
	out := FindingsResult{
		TraceID:  traceID,
		Count:    len(findings),
		Severity: map[string]int{},
	}
	for _, finding := range findings {
		out.Severity[string(finding.Severity)]++
	}
	return out
}

func resultSummary(result Result) map[string]any {
	out := map[string]any{}
	if result.Observation != nil {
		out["observation"] = result.Observation
		out["request_nodes"] = result.RequestNodes
		out["response_nodes"] = result.ResponseNodes
		out["stream_events"] = result.StreamEvents
	}
	if result.Findings != nil {
		out["findings"] = result.Findings
	}
	if result.Usage != nil {
		out["usage"] = result.Usage
	}
	if result.Session != nil {
		out["session"] = result.Session
	}
	if result.Batch != nil {
		out["batch"] = result.Batch
	}
	return out
}

func batchOptionsFromJob(job store.AnalysisJobRecord) (BatchOptions, error) {
	var opts BatchOptions
	if strings.TrimSpace(job.RequestJSON) == "" {
		return opts, errors.New("batch job request is empty")
	}
	if err := json.Unmarshal([]byte(job.RequestJSON), &opts); err != nil {
		return opts, err
	}
	return opts, nil
}

func stepsContain(stepsJSON string, step string) bool {
	var steps []string
	if err := json.Unmarshal([]byte(stepsJSON), &steps); err != nil {
		return false
	}
	for _, current := range steps {
		if current == step {
			return true
		}
	}
	return false
}

func usageEqual(a recordfile.UsageInfo, b recordfile.UsageInfo) bool {
	aCached := 0
	if a.PromptTokenDetails != nil {
		aCached = a.PromptTokenDetails.CachedTokens
	}
	bCached := 0
	if b.PromptTokenDetails != nil {
		bCached = b.PromptTokenDetails.CachedTokens
	}
	return a.PromptTokens == b.PromptTokens &&
		a.CompletionTokens == b.CompletionTokens &&
		a.TotalTokens == b.TotalTokens &&
		aCached == bCached
}
