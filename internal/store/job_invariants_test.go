package store

import (
	"errors"
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// TestEnqueueDoesNotDemoteRunningParseJob pins the first job-queue invariant:
// a re-enqueue (the historical sweep, a resource backfill, an import) must not
// move a row a worker is parsing back to 'queued', because that both resets
// the retry budget and announces a delivery the worker already owns.
func TestEnqueueDoesNotDemoteRunningParseJob(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	dispatcher := &recordingTaskDispatcher{}
	st.SetTaskDispatcher(dispatcher)

	if err := st.EnqueueParseJob("trace-running"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-running")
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
	if announced := len(dispatcher.parseSnapshot()); announced != 1 {
		t.Fatalf("parse dispatches after enqueue = %d, want 1", announced)
	}

	if err := st.EnqueueParseJobInLane("trace-running", ParsePriorityBackfill); err != nil {
		t.Fatalf("re-enqueue error = %v", err)
	}
	job, err := st.GetParseJobByTraceID("trace-running")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if job.Status != "running" || job.Attempts != 1 {
		t.Fatalf("job after re-enqueue = %+v, want still running with attempts 1", job)
	}
	if job.Priority != ParsePriorityFresh {
		t.Fatalf("job priority after re-enqueue = %q, want it kept in the fresh lane", job.Priority)
	}
	if !job.UpdatedAt.Equal(started.UpdatedAt) {
		t.Fatalf("running job updated_at changed on re-enqueue: %v -> %v", started.UpdatedAt, job.UpdatedAt)
	}
	if announced := len(dispatcher.parseSnapshot()); announced != 1 {
		t.Fatalf("parse dispatches after re-enqueue of a running row = %d, want 1 (no re-announcement)", announced)
	}
	if queuedCount, err := st.CountParseJobs("queued", ""); err != nil || queuedCount != 0 {
		t.Fatalf("queued jobs after re-enqueue = %d, %v; want 0", queuedCount, err)
	}

	if err := st.MarkParseJobDone(job.ID, job.Attempts); err != nil {
		t.Fatalf("MarkParseJobDone() error = %v", err)
	}
}

// TestStaleParseJobTransitionsAreIgnored pins the attempts-token invariant: a
// redelivery starts the row again with a new token, and the earlier delivery's
// completion, failure record and degraded marker must not apply to the row the
// newer delivery owns.
func TestStaleParseJobTransitionsAreIgnored(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-aba"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-aba")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	first, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("first StartParseJob() error = %v", err)
	}
	staleAttempt := first.Attempts

	// A redelivery after the first worker died starts the already-running row
	// again and advances the attempts token.
	second, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("second StartParseJob() error = %v", err)
	}
	if second.Status != "running" || second.Attempts != staleAttempt+1 {
		t.Fatalf("second start = %+v, want running with attempts %d", second, staleAttempt+1)
	}

	// The earlier worker finishes now. Neither its completion, nor its failure
	// record, nor its degraded marker may touch the row the newer delivery owns.
	if err := st.MarkParseJobDone(first.ID, staleAttempt); err != nil {
		t.Fatalf("stale MarkParseJobDone() error = %v", err)
	}
	if status, err := st.RequeueOrFailParseJob(first.ID, staleAttempt, 2, "stale failure"); err != nil || status != "stale" {
		t.Fatalf("stale RequeueOrFail = %q, %v; want stale", status, err)
	}
	if err := st.MarkParseJobDegraded(first.ID, staleAttempt, "stale degraded"); err != nil {
		t.Fatalf("stale MarkParseJobDegraded() error = %v", err)
	}
	job, err := st.GetParseJobByTraceID("trace-aba")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if job.Status != "running" || job.Attempts != second.Attempts || job.LastError != "" {
		t.Fatalf("job after stale writes = %+v, want the newer delivery intact", job)
	}

	if err := st.MarkParseJobDone(job.ID, job.Attempts); err != nil {
		t.Fatalf("current MarkParseJobDone() error = %v", err)
	}
	done, err := st.GetParseJobByTraceID("trace-aba")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if done.Status != "parsed" {
		t.Fatalf("job after current completion = %q, want parsed", done.Status)
	}
}

// TestSaveObservationNeverStrandsAJob pins the fourth invariant: the parse job
// row only ever holds a status the state machine can act on. Observation status
// "unsupported" used to be copied into parse_jobs.status, where no delivery
// transition matched it.
func TestSaveObservationNeverStrandsAJob(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-unsupported"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-unsupported")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if _, err := st.StartParseJob(queued.ID); err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	if err := st.SaveObservation(observe.TraceObservation{
		TraceID:       "trace-unsupported",
		Provider:      "openai_compatible",
		Operation:     "chat.completions",
		Model:         "gpt-test",
		Parser:        "store-test",
		ParserVersion: "1",
		Status:        observe.ParseStatusUnsupported,
	}); err != nil {
		t.Fatalf("SaveObservation() error = %v", err)
	}
	job, err := st.GetParseJobByTraceID("trace-unsupported")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if job.Status != "parsed" {
		t.Fatalf("parse job status = %q, want parsed (a terminal, actionable vocabulary)", job.Status)
	}
}

// TestAnalysisJobCancelBeatsCompletion pins the cancellation race: a job the
// operator canceled must not be resurrected by a late completion or failure.
func TestAnalysisJobCancelBeatsCompletion(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-cancel",
		StepsJSON:  `["reparse_observation"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	running, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob() error = %v", err)
	}
	if err := st.MarkAnalysisJobCanceled(job.ID); err != nil {
		t.Fatalf("MarkAnalysisJobCanceled() error = %v", err)
	}
	if _, err := st.StartAnalysisJob(job.ID); !errors.Is(err, ErrAnalysisJobNotRunnable) {
		t.Fatalf("start after cancel = %v, want ErrAnalysisJobNotRunnable", err)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, running.Attempts, `{"ok":true}`); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("completion after cancel = %v, want ErrAnalysisJobNotRunning", err)
	}
	if err := st.MarkAnalysisJobFailed(job.ID, running.Attempts, "late failure"); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("failure after cancel = %v, want ErrAnalysisJobNotRunning", err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, running.Attempts); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("release after cancel = %v, want ErrAnalysisJobNotRunning", err)
	}
	stored, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if stored.Status != "canceled" || stored.LastError != "" || stored.Attempts != running.Attempts {
		t.Fatalf("job after late transitions = %+v, want canceled untouched", stored)
	}
}

// TestStaleAnalysisJobTransitionsAreIgnored pins the analysis attempts-token
// invariant: after a redelivery moves the token forward, the earlier delivery's
// completion, failure and release must not touch the new owner nor write a
// failure event.
func TestStaleAnalysisJobTransitionsAreIgnored(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-aba",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	first, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("first StartAnalysisJob() error = %v", err)
	}
	staleAttempt := first.Attempts

	// A redelivery after a worker crash starts the running row again and moves
	// the attempts token forward.
	second, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("second StartAnalysisJob() error = %v", err)
	}
	if second.Status != "running" || second.Attempts != staleAttempt+1 {
		t.Fatalf("second start = %+v, want running with attempts %d", second, staleAttempt+1)
	}

	// The stale delivery finishes now: every transition must report a stale
	// token and leave the row the new owner holds untouched.
	if err := st.MarkAnalysisJobCompleted(job.ID, staleAttempt, `{"stale":true}`); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("stale completion = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.MarkAnalysisJobFailed(job.ID, staleAttempt, "stale failure"); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("stale failure = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, staleAttempt); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("stale release = %v, want ErrAnalysisJobStale", err)
	}
	running, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if running.Status != "running" || running.Attempts != second.Attempts ||
		running.ResultJSON != second.ResultJSON || running.LastError != second.LastError || !running.FinishedAt.IsZero() {
		t.Fatalf("job after stale writes = %+v, want the second delivery intact", running)
	}
	events, err := st.ListSystemEvents(SystemEventFilter{Source: "analyzer", Status: "all", PageSize: 10})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	if len(events.Items) != 0 {
		t.Fatalf("stale failure wrote system events: %+v", events.Items)
	}

	if err := st.MarkAnalysisJobCompleted(job.ID, second.Attempts, `{"ok":true}`); err != nil {
		t.Fatalf("current completion = %v", err)
	}
	done, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(done) error = %v", err)
	}
	if done.Status != "completed" || done.ResultJSON != `{"ok":true}` || done.FinishedAt.IsZero() {
		t.Fatalf("job after current completion = %+v, want completed", done)
	}
}

// TestAnalysisJobReleaseKeepsTheClaimToken pins release semantics: putting a
// running job back leaves attempts at the started value, so the released token
// can never match a later delivery (no ABA) and the row is queued again ready
// for the next start.
func TestAnalysisJobReleaseKeepsTheClaimToken(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-release",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	first, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("first StartAnalysisJob() error = %v", err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, first.Attempts); err != nil {
		t.Fatalf("ReleaseAnalysisJob() error = %v", err)
	}
	queued, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(queued) error = %v", err)
	}
	if queued.Status != "queued" || queued.Attempts != first.Attempts {
		t.Fatalf("released job = %+v, want queued with attempts %d", queued, first.Attempts)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, first.Attempts, `{"late":true}`); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("completion while queued = %v, want ErrAnalysisJobNotRunning", err)
	}

	second, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("second StartAnalysisJob() error = %v", err)
	}
	if second.Attempts != first.Attempts+1 {
		t.Fatalf("second start attempts = %d, want %d", second.Attempts, first.Attempts+1)
	}
	// The released delivery's token must not match the new delivery.
	if err := st.MarkAnalysisJobCompleted(job.ID, first.Attempts, `{"late":true}`); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late completion after re-start = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.MarkAnalysisJobFailed(job.ID, first.Attempts, "late failure"); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late failure after re-start = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, first.Attempts); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late release after re-start = %v, want ErrAnalysisJobStale", err)
	}

	// The current delivery's release works and still does not rewind the token.
	if err := st.ReleaseAnalysisJob(job.ID, second.Attempts); err != nil {
		t.Fatalf("current release = %v", err)
	}
	queuedAgain, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(queued again) error = %v", err)
	}
	if queuedAgain.Status != "queued" || queuedAgain.Attempts != second.Attempts {
		t.Fatalf("job after current release = %+v, want queued with attempts %d", queuedAgain, second.Attempts)
	}
}

// TestAnalysisJobDuplicateTransitionsAreRejected pins repeat-operation
// semantics: a completed job rejects a second completion, a failure and a
// release without rewriting its result or writing another failure event.
func TestAnalysisJobDuplicateTransitionsAreRejected(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-repeat",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	started, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob() error = %v", err)
	}
	attempts := started.Attempts
	if err := st.MarkAnalysisJobCompleted(job.ID, attempts, `{"first":true}`); err != nil {
		t.Fatalf("first completion = %v", err)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, attempts, `{"second":true}`); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("duplicate completion = %v, want ErrAnalysisJobNotRunning", err)
	}
	if err := st.MarkAnalysisJobFailed(job.ID, attempts, "late failure"); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("failure after completion = %v, want ErrAnalysisJobNotRunning", err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, attempts); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("release after completion = %v, want ErrAnalysisJobNotRunning", err)
	}
	stored, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if stored.Status != "completed" || stored.ResultJSON != `{"first":true}` || stored.LastError != "" {
		t.Fatalf("job after duplicate transitions = %+v, want the first completion kept", stored)
	}
	events, err := st.ListSystemEvents(SystemEventFilter{Source: "analyzer", Status: "all", PageSize: 10})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	if len(events.Items) != 0 {
		t.Fatalf("late failure wrote system events: %+v", events.Items)
	}
}
