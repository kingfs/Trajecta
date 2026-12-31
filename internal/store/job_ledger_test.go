package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
)

// recordingTaskDispatcher is a fake queue publisher. The store keeps the task
// ledger; this records what was announced and can be told to fail, which is how
// the tests prove a publish failure is best-effort and leaves the ledger row
// durable for the server's outbox relay.
type recordingTaskDispatcher struct {
	mu            sync.Mutex
	parseCalls    []ParseJobRecord
	analysisCalls []AnalysisJobRecord
	parseErr      error
	analysisErr   error
}

var _ TaskDispatcher = (*recordingTaskDispatcher)(nil)

func (d *recordingTaskDispatcher) DispatchParse(_ context.Context, job ParseJobRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.parseCalls = append(d.parseCalls, job)
	return d.parseErr
}

func (d *recordingTaskDispatcher) DispatchAnalysis(_ context.Context, job AnalysisJobRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.analysisCalls = append(d.analysisCalls, job)
	return d.analysisErr
}

func (d *recordingTaskDispatcher) parseSnapshot() []ParseJobRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]ParseJobRecord(nil), d.parseCalls...)
}

func (d *recordingTaskDispatcher) analysisSnapshot() []AnalysisJobRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]AnalysisJobRecord(nil), d.analysisCalls...)
}

func (d *recordingTaskDispatcher) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.parseCalls = nil
	d.analysisCalls = nil
}

func (d *recordingTaskDispatcher) setErrors(parseErr, analysisErr error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.parseErr = parseErr
	d.analysisErr = analysisErr
}

// TestEnqueueAnnouncesQueuedParseAndAnalysisJobs pins the outbox half of the
// queue: a queued ledger row is announced to the injected dispatcher with the
// row's returned id and lane, and a non-queued row is never announced.
func TestEnqueueAnnouncesQueuedParseAndAnalysisJobs(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	dispatcher := &recordingTaskDispatcher{}
	st.SetTaskDispatcher(dispatcher)

	if err := st.EnqueueParseJob("trace-dispatch-fresh"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	if err := st.EnqueueParseJobInLane("trace-dispatch-backfill", ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobInLane() error = %v", err)
	}
	parseCalls := dispatcher.parseSnapshot()
	if len(parseCalls) != 2 {
		t.Fatalf("parse dispatches = %d, want 2", len(parseCalls))
	}
	byTrace := make(map[string]ParseJobRecord, len(parseCalls))
	for _, job := range parseCalls {
		byTrace[job.TraceID] = job
	}
	fresh, ok := byTrace["trace-dispatch-fresh"]
	if !ok {
		t.Fatalf("parse dispatches = %+v, want trace-dispatch-fresh", parseCalls)
	}
	if fresh.ID == 0 || fresh.Status != "queued" || fresh.Priority != ParsePriorityFresh || fresh.Attempts != 0 {
		t.Fatalf("fresh parse dispatch = %+v, want queued fresh with id and zero attempts", fresh)
	}
	backfill, ok := byTrace["trace-dispatch-backfill"]
	if !ok {
		t.Fatalf("parse dispatches = %+v, want trace-dispatch-backfill", parseCalls)
	}
	if backfill.ID == 0 || backfill.Status != "queued" || backfill.Priority != ParsePriorityBackfill {
		t.Fatalf("backfill parse dispatch = %+v, want queued backfill with id", backfill)
	}

	created, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-dispatch-analysis",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	analysisCalls := dispatcher.analysisSnapshot()
	if len(analysisCalls) != 1 {
		t.Fatalf("analysis dispatches = %d, want 1", len(analysisCalls))
	}
	call := analysisCalls[0]
	if call.ID == 0 || call.ID != created.ID || call.Status != AnalysisJobStatusQueued || call.JobType != "trace_reanalyze" || call.TargetID != "trace-dispatch-analysis" {
		t.Fatalf("analysis dispatch = %+v, want the queued job %d", call, created.ID)
	}
}

// TestDispatchFailureLeavesLedgerRowsQueued pins best-effort publishing: a
// broker failure must not fail the enqueue or lose the task. The row stays
// queued and startable, so the server's relay can publish it later.
func TestDispatchFailureLeavesLedgerRowsQueued(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	brokerErr := errors.New("broker unavailable")
	dispatcher := &recordingTaskDispatcher{parseErr: brokerErr, analysisErr: brokerErr}
	st.SetTaskDispatcher(dispatcher)

	if err := st.EnqueueParseJob("trace-dispatch-failed"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v; a publish failure must not fail the ledger write", err)
	}
	job, err := st.GetParseJobByTraceID("trace-dispatch-failed")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if job.Status != "queued" || job.Attempts != 0 || job.LastError != "" {
		t.Fatalf("parse job after failed publish = %+v, want queued with zero attempts and no error", job)
	}
	if calls := dispatcher.parseSnapshot(); len(calls) != 1 {
		t.Fatalf("parse dispatches = %d, want 1 failed attempt", len(calls))
	}

	created, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-dispatch-failed",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v; a publish failure must not fail the ledger write", err)
	}
	stored, err := st.GetAnalysisJob(created.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if stored.Status != AnalysisJobStatusQueued || stored.Attempts != 0 {
		t.Fatalf("analysis job after failed publish = %+v, want queued with zero attempts", stored)
	}
	if calls := dispatcher.analysisSnapshot(); len(calls) != 1 {
		t.Fatalf("analysis dispatches = %d, want 1 failed attempt", len(calls))
	}

	// The rows are still recoverable: the broker recovers and a later enqueue
	// publishes normally, while the two abandoned rows can still be started.
	dispatcher.setErrors(nil, nil)
	if err := st.EnqueueParseJob("trace-dispatch-recovered"); err != nil {
		t.Fatalf("EnqueueParseJob(recovered) error = %v", err)
	}
	recovered, err := st.GetParseJobByTraceID("trace-dispatch-recovered")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(recovered) error = %v", err)
	}
	if recovered.Status != "queued" {
		t.Fatalf("recovered parse job = %+v, want queued", recovered)
	}
	if calls := dispatcher.parseSnapshot(); len(calls) != 2 {
		t.Fatalf("parse dispatches after recovery = %d, want 2", len(calls))
	}
	startedParse, err := st.StartParseJob(job.ID)
	if err != nil {
		t.Fatalf("StartParseJob(abandoned) error = %v", err)
	}
	if startedParse.Status != "running" || startedParse.Attempts != 1 {
		t.Fatalf("abandoned parse job after start = %+v, want running with one attempt", startedParse)
	}
	startedAnalysis, err := st.StartAnalysisJob(created.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob(abandoned) error = %v", err)
	}
	if startedAnalysis.Status != AnalysisJobStatusRunning || startedAnalysis.Attempts != 1 {
		t.Fatalf("abandoned analysis job after start = %+v, want running with one attempt", startedAnalysis)
	}
}

func TestGetParseJobByTraceIDReportsMissingRow(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if _, err := st.GetParseJobByTraceID("trace-missing"); !errors.Is(err, ErrParseJobNotFound) {
		t.Fatalf("GetParseJobByTraceID(missing) error = %v, want ErrParseJobNotFound", err)
	}
	if _, err := st.GetParseJobByTraceID("   "); !errors.Is(err, ErrParseJobNotFound) {
		t.Fatalf("GetParseJobByTraceID(blank) error = %v, want ErrParseJobNotFound", err)
	}
	if err := st.EnqueueParseJob("trace-present"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	if _, err := st.GetParseJobByTraceID("trace-other"); !errors.Is(err, ErrParseJobNotFound) {
		t.Fatalf("GetParseJobByTraceID(other) error = %v, want ErrParseJobNotFound", err)
	}
}

// TestStartParseJobAcceptsQueuedAndRedeliveredRows pins the NATS delivery
// contract: queued and running rows may both be started (a redelivery after a
// worker crash), and each start increments attempts.
func TestStartParseJobAcceptsQueuedAndRedeliveredRows(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-parse-start"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-parse-start")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if queued.Status != "queued" || queued.Attempts != 0 {
		t.Fatalf("queued job = %+v, want queued with zero attempts", queued)
	}
	first, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(first) error = %v", err)
	}
	if first.Status != "running" || first.Attempts != 1 {
		t.Fatalf("first start = %+v, want running with one attempt", first)
	}
	second, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(redelivery) error = %v", err)
	}
	if second.Status != "running" || second.Attempts != 2 {
		t.Fatalf("redelivery start = %+v, want running with two attempts", second)
	}
	if err := st.MarkParseJobDone(queued.ID, second.Attempts); err != nil {
		t.Fatalf("MarkParseJobDone() error = %v", err)
	}
	done, err := st.GetParseJobByTraceID("trace-parse-start")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(done) error = %v", err)
	}
	if done.Status != "parsed" {
		t.Fatalf("done job = %+v, want parsed", done)
	}
	if _, err := st.StartParseJob(queued.ID); !errors.Is(err, ErrParseJobNotRunnable) {
		t.Fatalf("StartParseJob(parsed) error = %v, want ErrParseJobNotRunnable", err)
	}
}

func TestStartParseJobRejectsTerminalRows(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	finish := []struct {
		name       string
		traceID    string
		wantStatus string
		apply      func(ParseJobRecord) error
	}{
		{
			name:       "parsed",
			traceID:    "trace-terminal-parsed",
			wantStatus: "parsed",
			apply:      func(job ParseJobRecord) error { return st.MarkParseJobDone(job.ID, job.Attempts) },
		},
		{
			name:       "failed-marker",
			traceID:    "trace-terminal-failed",
			wantStatus: "failed",
			apply:      func(job ParseJobRecord) error { return st.MarkParseJobFailed(job.ID, "terminal parse failure") },
		},
		{
			name:       "degraded",
			traceID:    "trace-terminal-degraded",
			wantStatus: "degraded",
			apply: func(job ParseJobRecord) error {
				return st.MarkParseJobDegraded(job.ID, job.Attempts, "terminal findings failure")
			},
		},
		{
			name:       "failed-at-retry-cap",
			traceID:    "trace-terminal-cap",
			wantStatus: "failed",
			apply: func(job ParseJobRecord) error {
				status, err := st.RequeueOrFailParseJob(job.ID, job.Attempts, 1, "retry cap failure")
				if err != nil {
					return err
				}
				if status != "failed" {
					return fmt.Errorf("RequeueOrFailParseJob() = %q, want failed", status)
				}
				return nil
			},
		},
	}
	for _, tc := range finish {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.EnqueueParseJob(tc.traceID); err != nil {
				t.Fatalf("EnqueueParseJob() error = %v", err)
			}
			queued, err := st.GetParseJobByTraceID(tc.traceID)
			if err != nil {
				t.Fatalf("GetParseJobByTraceID() error = %v", err)
			}
			started, err := st.StartParseJob(queued.ID)
			if err != nil {
				t.Fatalf("StartParseJob() error = %v", err)
			}
			if started.Status != "running" || started.Attempts != 1 {
				t.Fatalf("started job = %+v, want running with one attempt", started)
			}
			if err := tc.apply(started); err != nil {
				t.Fatalf("finish job: %v", err)
			}
			final, err := st.GetParseJobByTraceID(tc.traceID)
			if err != nil {
				t.Fatalf("GetParseJobByTraceID(final) error = %v", err)
			}
			if final.Status != tc.wantStatus {
				t.Fatalf("final job = %+v, want status %q", final, tc.wantStatus)
			}
			if _, err := st.StartParseJob(final.ID); !errors.Is(err, ErrParseJobNotRunnable) {
				t.Fatalf("StartParseJob(%s) error = %v, want ErrParseJobNotRunnable", tc.wantStatus, err)
			}
		})
	}
}

// TestReleaseParseJobReturnsInFlightRowWithoutCountingAttempt pins shutdown
// release: a stale delivery cannot release a newer one, and the owner's release
// queues the row and refunds the attempt so a redeploy does not exhaust the
// retry budget.
func TestReleaseParseJobReturnsInFlightRowWithoutCountingAttempt(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-parse-release"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-parse-release")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	first, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(first) error = %v", err)
	}
	second, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(redelivery) error = %v", err)
	}
	if second.Attempts != first.Attempts+1 {
		t.Fatalf("redelivery attempts = %d, want %d", second.Attempts, first.Attempts+1)
	}

	// The earlier delivery cannot release the row the newer one owns.
	if err := st.ReleaseParseJob(queued.ID, first.Attempts); err != nil {
		t.Fatalf("stale ReleaseParseJob() error = %v", err)
	}
	running, err := st.GetParseJobByTraceID("trace-parse-release")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(running) error = %v", err)
	}
	if running.Status != "running" || running.Attempts != second.Attempts {
		t.Fatalf("job after stale release = %+v, want running with attempts %d", running, second.Attempts)
	}

	// The current delivery releases the row: queued again, one attempt refunded.
	if err := st.ReleaseParseJob(queued.ID, second.Attempts); err != nil {
		t.Fatalf("ReleaseParseJob() error = %v", err)
	}
	released, err := st.GetParseJobByTraceID("trace-parse-release")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(released) error = %v", err)
	}
	if released.Status != "queued" || released.Attempts != second.Attempts-1 {
		t.Fatalf("released job = %+v, want queued with attempts %d", released, second.Attempts-1)
	}

	// Releasing an already-queued row does not decrement further.
	if err := st.ReleaseParseJob(queued.ID, second.Attempts); err != nil {
		t.Fatalf("ReleaseParseJob(queued) error = %v", err)
	}
	stillQueued, err := st.GetParseJobByTraceID("trace-parse-release")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(still queued) error = %v", err)
	}
	if stillQueued.Status != "queued" || stillQueued.Attempts != released.Attempts {
		t.Fatalf("job after releasing a queued row = %+v, want %+v unchanged", stillQueued, released)
	}

	// The next delivery starts from the refunded attempt count.
	again, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(again) error = %v", err)
	}
	if again.Status != "running" || again.Attempts != released.Attempts+1 {
		t.Fatalf("next start = %+v, want running with attempts %d", again, released.Attempts+1)
	}
}

// TestRequeueOrFailParseJobAtCapWritesFailureEvent pins the retry cap: a stale
// token is ignored, reaching maxAttempts writes a failed row plus the parser
// failure event, and the terminal row is no longer startable.
func TestRequeueOrFailParseJobAtCapWritesFailureEvent(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-retry-cap"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-retry-cap")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	started, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	if started.Attempts != 1 {
		t.Fatalf("started attempts = %d, want 1", started.Attempts)
	}

	// A stale attempts token neither rewrites the row nor emits an event.
	if status, err := st.RequeueOrFailParseJob(started.ID, started.Attempts-1, 1, "stale parse failure"); err != nil || status != "stale" {
		t.Fatalf("stale RequeueOrFailParseJob = %q, %v; want stale", status, err)
	}
	running, err := st.GetParseJobByTraceID("trace-retry-cap")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(running) error = %v", err)
	}
	if running.Status != "running" || running.Attempts != started.Attempts || running.LastError != "" {
		t.Fatalf("job after stale failure = %+v, want the running row untouched", running)
	}

	const parseError = "permanent parse failure"
	status, err := st.RequeueOrFailParseJob(started.ID, started.Attempts, 1, parseError)
	if err != nil || status != "failed" {
		t.Fatalf("RequeueOrFailParseJob(cap) = %q, %v; want failed", status, err)
	}
	failed, err := st.GetParseJobByTraceID("trace-retry-cap")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(failed) error = %v", err)
	}
	if failed.Status != "failed" || failed.LastError != parseError || failed.Attempts != 1 {
		t.Fatalf("failed job = %+v, want failed with persisted error and attempts 1", failed)
	}

	events, err := st.ListSystemEvents(SystemEventFilter{
		Source:   "parser",
		Category: "parse_failure",
		Page:     1,
		PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	if events.Total != 1 || len(events.Items) != 1 {
		t.Fatalf("parser failure events = %+v, want exactly one", events)
	}
	event := events.Items[0]
	if event.TraceID != "trace-retry-cap" || event.JobID != strconv.FormatInt(started.ID, 10) || event.Message != parseError {
		t.Fatalf("parser failure event = %+v", event)
	}
	if _, err := st.StartParseJob(started.ID); !errors.Is(err, ErrParseJobNotRunnable) {
		t.Fatalf("StartParseJob(capped) error = %v, want ErrParseJobNotRunnable", err)
	}
}

// TestStartAnalysisJobAcceptsQueuedAndRedeliveredRows pins analysis delivery
// semantics: queued and running rows may start (redelivery after a crash), each
// start advances the attempts token, and the earlier token becomes stale.
func TestStartAnalysisJobAcceptsQueuedAndRedeliveredRows(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-start",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	first, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob(first) error = %v", err)
	}
	if first.Status != AnalysisJobStatusRunning || first.Attempts != 1 || first.StartedAt.IsZero() {
		t.Fatalf("first start = %+v, want running with one attempt and started_at", first)
	}
	second, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob(redelivery) error = %v", err)
	}
	if second.Status != AnalysisJobStatusRunning || second.Attempts != 2 {
		t.Fatalf("redelivery start = %+v, want running with two attempts", second)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, first.Attempts, `{"stale":true}`); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("stale completion = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, second.Attempts, `{"findings":2}`); err != nil {
		t.Fatalf("current completion = %v", err)
	}
	completed, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(completed) error = %v", err)
	}
	if completed.Status != AnalysisJobStatusCompleted || completed.ResultJSON != `{"findings":2}` || completed.FinishedAt.IsZero() {
		t.Fatalf("completed job = %+v, want completed with result and finished_at", completed)
	}
	if _, err := st.StartAnalysisJob(job.ID); !errors.Is(err, ErrAnalysisJobNotRunnable) {
		t.Fatalf("StartAnalysisJob(completed) error = %v, want ErrAnalysisJobNotRunnable", err)
	}
}

func TestStartAnalysisJobRejectsTerminalRows(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	finish := []struct {
		name       string
		targetID   string
		wantStatus string
		apply      func(AnalysisJobRecord) error
	}{
		{
			name:       "completed",
			targetID:   "trace-analysis-terminal-completed",
			wantStatus: AnalysisJobStatusCompleted,
			apply: func(job AnalysisJobRecord) error {
				return st.MarkAnalysisJobCompleted(job.ID, job.Attempts, `{"ok":true}`)
			},
		},
		{
			name:       "failed",
			targetID:   "trace-analysis-terminal-failed",
			wantStatus: AnalysisJobStatusFailed,
			apply: func(job AnalysisJobRecord) error {
				return st.MarkAnalysisJobFailed(job.ID, job.Attempts, "terminal analysis failure")
			},
		},
		{
			name:       "canceled",
			targetID:   "trace-analysis-terminal-canceled",
			wantStatus: AnalysisJobStatusCanceled,
			apply:      func(job AnalysisJobRecord) error { return st.MarkAnalysisJobCanceled(job.ID) },
		},
	}
	for _, tc := range finish {
		t.Run(tc.name, func(t *testing.T) {
			job, err := st.CreateAnalysisJob(AnalysisJobRecord{
				JobType:    "trace_reanalyze",
				TargetType: "trace",
				TargetID:   tc.targetID,
				StepsJSON:  `["scan_findings"]`,
			})
			if err != nil {
				t.Fatalf("CreateAnalysisJob() error = %v", err)
			}
			started, err := st.StartAnalysisJob(job.ID)
			if err != nil {
				t.Fatalf("StartAnalysisJob() error = %v", err)
			}
			if err := tc.apply(started); err != nil {
				t.Fatalf("finish job: %v", err)
			}
			final, err := st.GetAnalysisJob(job.ID)
			if err != nil {
				t.Fatalf("GetAnalysisJob(final) error = %v", err)
			}
			if final.Status != tc.wantStatus {
				t.Fatalf("final job = %+v, want status %q", final, tc.wantStatus)
			}
			if _, err := st.StartAnalysisJob(job.ID); !errors.Is(err, ErrAnalysisJobNotRunnable) {
				t.Fatalf("StartAnalysisJob(%s) error = %v, want ErrAnalysisJobNotRunnable", tc.wantStatus, err)
			}
		})
	}
}

// TestMarkAnalysisJobRunningOnlyStartsQueuedJobs pins the retained compatibility
// transition: the explicit inline start takes a queued row once and conflicts on
// any row that is already running or terminal.
func TestMarkAnalysisJobRunningOnlyStartsQueuedJobs(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-inline",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	if err := st.MarkAnalysisJobRunning(job.ID); err != nil {
		t.Fatalf("MarkAnalysisJobRunning() error = %v", err)
	}
	running, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(running) error = %v", err)
	}
	if running.Status != AnalysisJobStatusRunning || running.Attempts != 1 || running.StartedAt.IsZero() {
		t.Fatalf("running job = %+v, want running with one attempt and started_at", running)
	}
	if err := st.MarkAnalysisJobRunning(job.ID); !errors.Is(err, ErrAnalysisJobNotQueued) {
		t.Fatalf("MarkAnalysisJobRunning(running) error = %v, want ErrAnalysisJobNotQueued", err)
	}
	if err := st.MarkAnalysisJobCanceled(job.ID); err != nil {
		t.Fatalf("MarkAnalysisJobCanceled() error = %v", err)
	}
	if err := st.MarkAnalysisJobRunning(job.ID); !errors.Is(err, ErrAnalysisJobNotQueued) {
		t.Fatalf("MarkAnalysisJobRunning(canceled) error = %v, want ErrAnalysisJobNotQueued", err)
	}
}

// TestReleaseAnalysisJobKeepsAttemptsAndRedispatches pins shutdown release for
// analysis jobs: the attempts token is kept (no ABA), the released row is
// announced to the dispatcher again, and stale tokens from the released
// delivery are rejected by the next one.
func TestReleaseAnalysisJobKeepsAttemptsAndRedispatches(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	dispatcher := &recordingTaskDispatcher{}
	st.SetTaskDispatcher(dispatcher)

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-redispatch",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	announced := dispatcher.analysisSnapshot()
	if len(announced) != 1 || announced[0].ID != job.ID || announced[0].Status != AnalysisJobStatusQueued {
		t.Fatalf("analysis dispatches after create = %+v, want the queued job %d", announced, job.ID)
	}
	first, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob() error = %v", err)
	}
	if first.Attempts != 1 {
		t.Fatalf("first attempts = %d, want 1", first.Attempts)
	}

	// A wrong attempts token cannot release the row.
	if err := st.ReleaseAnalysisJob(job.ID, first.Attempts+1); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("ReleaseAnalysisJob(wrong attempts) error = %v, want ErrAnalysisJobStale", err)
	}
	running, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(running) error = %v", err)
	}
	if running.Status != AnalysisJobStatusRunning || running.Attempts != first.Attempts {
		t.Fatalf("job after wrong-token release = %+v, want running with attempts %d", running, first.Attempts)
	}

	// The owner's release queues the row, keeps the token, and announces it
	// again so an inline job that never reached the broker is still processed.
	if err := st.ReleaseAnalysisJob(job.ID, first.Attempts); err != nil {
		t.Fatalf("ReleaseAnalysisJob() error = %v", err)
	}
	queued, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(queued) error = %v", err)
	}
	if queued.Status != AnalysisJobStatusQueued || queued.Attempts != first.Attempts {
		t.Fatalf("released job = %+v, want queued with attempts kept at %d", queued, first.Attempts)
	}
	announced = dispatcher.analysisSnapshot()
	if len(announced) != 2 || announced[1].ID != job.ID || announced[1].Status != AnalysisJobStatusQueued {
		t.Fatalf("analysis dispatches after release = %+v, want the released job re-announced", announced)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, first.Attempts, `{"late":true}`); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("completion while queued = %v, want ErrAnalysisJobNotRunning", err)
	}

	// The next delivery advances the token; the released delivery is now stale.
	second, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob(second) error = %v", err)
	}
	if second.Attempts != first.Attempts+1 {
		t.Fatalf("second attempts = %d, want %d", second.Attempts, first.Attempts+1)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, first.Attempts, `{"late":true}`); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late completion = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.MarkAnalysisJobFailed(job.ID, first.Attempts, "late failure"); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late failure = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, first.Attempts); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late release = %v, want ErrAnalysisJobStale", err)
	}

	// The current owner can release again and the token still does not rewind.
	if err := st.ReleaseAnalysisJob(job.ID, second.Attempts); err != nil {
		t.Fatalf("current release = %v", err)
	}
	queuedAgain, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(queued again) error = %v", err)
	}
	if queuedAgain.Status != AnalysisJobStatusQueued || queuedAgain.Attempts != second.Attempts {
		t.Fatalf("job after current release = %+v, want queued with attempts %d", queuedAgain, second.Attempts)
	}
	announced = dispatcher.analysisSnapshot()
	if len(announced) != 3 || announced[2].ID != job.ID || announced[2].Status != AnalysisJobStatusQueued {
		t.Fatalf("analysis dispatches after second release = %+v, want a third announcement", announced)
	}
	// A queued row has nothing to release.
	if err := st.ReleaseAnalysisJob(job.ID, second.Attempts); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("ReleaseAnalysisJob(queued) error = %v, want ErrAnalysisJobNotRunning", err)
	}
}

// TestEnqueueParseJobsInLaneBatchesAndResetsNonRunningRows exercises the
// INSERT ... ON CONFLICT ... RETURNING upsert across more than one batch: new
// rows are inserted and dispatched, a running row is left untouched, and a
// finished row is requeued with reset attempts/error and moved to the new lane.
func TestEnqueueParseJobsInLaneBatchesAndResetsNonRunningRows(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	dispatcher := &recordingTaskDispatcher{}
	st.SetTaskDispatcher(dispatcher)

	total := enqueueParseJobBatchSize + 1
	traceIDs := make([]string, 0, total)
	for i := 0; i < total; i++ {
		traceIDs = append(traceIDs, fmt.Sprintf("trace-batch-%03d", i))
	}
	queued, err := st.EnqueueParseJobsInLane(traceIDs, ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("EnqueueParseJobsInLane() error = %v", err)
	}
	if queued != total {
		t.Fatalf("EnqueueParseJobsInLane() = %d, want %d across two batches", queued, total)
	}
	if count, err := st.CountParseJobs("queued", ParsePriorityBackfill); err != nil || count != total {
		t.Fatalf("queued backfill jobs = %d, %v; want %d", count, err, total)
	}
	batchDispatches := dispatcher.parseSnapshot()
	if len(batchDispatches) != total {
		t.Fatalf("parse dispatches after batch enqueue = %d, want %d", len(batchDispatches), total)
	}
	for _, call := range batchDispatches {
		if call.ID == 0 || call.Status != "queued" || call.Priority != ParsePriorityBackfill || call.Attempts != 0 {
			t.Fatalf("dispatched batch job = %+v, want queued backfill with id and zero attempts", call)
		}
	}

	// Put the first three rows in the states a re-enqueue can meet: running,
	// parsed and failed.
	runningQueued, err := st.GetParseJobByTraceID(traceIDs[0])
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(running) error = %v", err)
	}
	running, err := st.StartParseJob(runningQueued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(running) error = %v", err)
	}
	parsedQueued, err := st.GetParseJobByTraceID(traceIDs[1])
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(parsed) error = %v", err)
	}
	parsedStart, err := st.StartParseJob(parsedQueued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(parsed) error = %v", err)
	}
	if err := st.MarkParseJobDone(parsedStart.ID, parsedStart.Attempts); err != nil {
		t.Fatalf("MarkParseJobDone() error = %v", err)
	}
	failedQueued, err := st.GetParseJobByTraceID(traceIDs[2])
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(failed) error = %v", err)
	}
	failedStart, err := st.StartParseJob(failedQueued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(failed) error = %v", err)
	}
	if status, err := st.RequeueOrFailParseJob(failedStart.ID, failedStart.Attempts, 1, "batch failure"); err != nil || status != "failed" {
		t.Fatalf("RequeueOrFailParseJob() = %q, %v; want failed", status, err)
	}

	dispatcher.reset()
	if _, err := st.EnqueueParseJobsInLane([]string{traceIDs[0], traceIDs[1], traceIDs[2], "  "}, ParsePriorityFresh); err != nil {
		t.Fatalf("re-enqueue batch error = %v", err)
	}

	keptRunning, err := st.GetParseJobByTraceID(traceIDs[0])
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(kept running) error = %v", err)
	}
	if keptRunning.Status != "running" || keptRunning.Attempts != running.Attempts ||
		keptRunning.Priority != ParsePriorityBackfill || !keptRunning.UpdatedAt.Equal(running.UpdatedAt) {
		t.Fatalf("re-enqueued running job = %+v, want %+v unchanged", keptRunning, running)
	}
	for _, traceID := range []string{traceIDs[1], traceIDs[2]} {
		requeued, err := st.GetParseJobByTraceID(traceID)
		if err != nil {
			t.Fatalf("GetParseJobByTraceID(%s) error = %v", traceID, err)
		}
		if requeued.Status != "queued" || requeued.Attempts != 0 ||
			requeued.Priority != ParsePriorityFresh || requeued.LastError != "" {
			t.Fatalf("re-enqueued job %s = %+v, want queued fresh with reset attempts and error", traceID, requeued)
		}
	}
	reannounced := dispatcher.parseSnapshot()
	if len(reannounced) != 2 {
		t.Fatalf("parse dispatches after mixed re-enqueue = %d, want only the two queued rows", len(reannounced))
	}
	for _, call := range reannounced {
		if call.TraceID == traceIDs[0] {
			t.Fatalf("re-enqueued running row %s was announced again", call.TraceID)
		}
		if call.Status != "queued" || call.Priority != ParsePriorityFresh || call.Attempts != 0 {
			t.Fatalf("re-announced job = %+v, want queued fresh with zero attempts", call)
		}
	}
}
