package store

import (
	"errors"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// TestEnqueueDoesNotDemoteRunningParseJob pins the first job-queue invariant:
// a re-enqueue (the historical sweep, a resource backfill, an import) must not
// move a row another worker is parsing back to 'queued', because that both
// resets the retry budget and makes the row claimable a second time.
func TestEnqueueDoesNotDemoteRunningParseJob(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-running"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	claimed, err := st.ClaimParseJobs(1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimParseJobs() = %d, %v; want 1", len(claimed), err)
	}
	if claimed[0].Attempts != 1 || claimed[0].Status != "running" {
		t.Fatalf("claimed = %+v, want running with one attempt", claimed[0])
	}

	if err := st.EnqueueParseJobInLane("trace-running", ParsePriorityBackfill); err != nil {
		t.Fatalf("re-enqueue error = %v", err)
	}
	job, err := st.getParseJob(claimed[0].ID)
	if err != nil {
		t.Fatalf("getParseJob() error = %v", err)
	}
	if job.Status != "running" || job.Attempts != 1 {
		t.Fatalf("job after re-enqueue = %+v, want still running with attempts 1", job)
	}
	if queued, err := st.CountParseJobs("queued", ""); err != nil || queued != 0 {
		t.Fatalf("queued jobs after re-enqueue = %d, %v; want 0", queued, err)
	}
	if extra, err := st.ClaimBackfillParseJobs(1); err != nil || len(extra) != 0 {
		t.Fatalf("second claim = %d, %v; want 0", len(extra), err)
	}

	if err := st.MarkParseJobDone(job.ID, job.Attempts); err != nil {
		t.Fatalf("MarkParseJobDone() error = %v", err)
	}
}

// TestStaleParseJobTransitionsAreIgnored pins the claim-token invariant: a
// worker that overran the stale cutoff can finish after another worker claimed
// the row, and its writes must not be applied to the new claim.
func TestStaleParseJobTransitionsAreIgnored(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-aba"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	first, err := st.ClaimParseJobs(1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim = %d, %v", len(first), err)
	}
	staleAttempt := first[0].Attempts

	if _, err := st.ReclaimStaleParseJobs(time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatalf("ReclaimStaleParseJobs() error = %v", err)
	}
	second, err := st.ClaimParseJobs(1)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claim = %d, %v", len(second), err)
	}
	if second[0].Attempts != staleAttempt+1 {
		t.Fatalf("second attempt = %d, want %d", second[0].Attempts, staleAttempt+1)
	}

	// The stale worker finishes now. Neither the completion nor the failure may
	// touch the row the new claim owns.
	if err := st.MarkParseJobDone(first[0].ID, staleAttempt); err != nil {
		t.Fatalf("stale MarkParseJobDone() error = %v", err)
	}
	if status, err := st.RequeueOrFailParseJob(first[0].ID, staleAttempt, 2, "stale failure"); err != nil || status != "stale" {
		t.Fatalf("stale RequeueOrFail = %q, %v; want stale", status, err)
	}
	job, err := st.getParseJob(first[0].ID)
	if err != nil {
		t.Fatalf("getParseJob() error = %v", err)
	}
	if job.Status != "running" || job.Attempts != second[0].Attempts {
		t.Fatalf("job after stale writes = %+v, want the second claim intact", job)
	}

	if err := st.MarkParseJobDone(job.ID, job.Attempts); err != nil {
		t.Fatalf("current MarkParseJobDone() error = %v", err)
	}
	done, err := st.getParseJob(job.ID)
	if err != nil {
		t.Fatalf("getParseJob() error = %v", err)
	}
	if done.Status != "parsed" {
		t.Fatalf("job after current completion = %q, want parsed", done.Status)
	}
}

// TestSaveObservationNeverStrandsAJob pins the fourth invariant: the parse job
// row only ever holds a status the state machine can act on. Observation status
// "unsupported" used to be copied into parse_jobs.status, where no claim or
// reclaim transition matched it.
func TestSaveObservationNeverStrandsAJob(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("trace-unsupported"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	if _, err := st.ClaimParseJobs(1); err != nil {
		t.Fatalf("ClaimParseJobs() error = %v", err)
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
	job, err := findParsedParseJob(st, "trace-unsupported")
	if err != nil {
		t.Fatalf("getParseJobByTraceID() error = %v", err)
	}
	if job.Status != "parsed" {
		t.Fatalf("parse job status = %q, want parsed (a terminal, claimable vocabulary)", job.Status)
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
	if err := st.MarkAnalysisJobRunning(job.ID); err != nil {
		t.Fatalf("MarkAnalysisJobRunning() error = %v", err)
	}
	running, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(running) error = %v", err)
	}
	if err := st.MarkAnalysisJobCanceled(job.ID); err != nil {
		t.Fatalf("MarkAnalysisJobCanceled() error = %v", err)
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

// TestStaleAnalysisJobTransitionsAreIgnored pins the analysis claim-token
// invariant: once a stale running job is reclaimed and claimed again, the old
// worker's completion, failure and release must not touch the new claim nor
// write a failure event.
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
	first, err := st.ClaimAnalysisJobsForWorker(1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim = %d, %v", len(first), err)
	}
	staleAttempt := first[0].Attempts

	if _, err := st.ReclaimStaleAnalysisJobs(time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatalf("ReclaimStaleAnalysisJobs() error = %v", err)
	}
	second, err := st.ClaimAnalysisJobsForWorker(1)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claim = %d, %v", len(second), err)
	}
	if second[0].Attempts != staleAttempt+1 {
		t.Fatalf("second attempt = %d, want %d", second[0].Attempts, staleAttempt+1)
	}

	// The stale worker finishes now: every transition must report a stale claim
	// and leave the row the new owner holds untouched.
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
	if running.Status != "running" || running.Attempts != second[0].Attempts ||
		running.ResultJSON != second[0].ResultJSON || running.LastError != second[0].LastError || !running.FinishedAt.IsZero() {
		t.Fatalf("job after stale writes = %+v, want the second claim intact", running)
	}
	events, err := st.ListSystemEvents(SystemEventFilter{Source: "analyzer", Status: "all", PageSize: 10})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	if len(events.Items) != 0 {
		t.Fatalf("stale failure wrote system events: %+v", events.Items)
	}

	if err := st.MarkAnalysisJobCompleted(job.ID, second[0].Attempts, `{"ok":true}`); err != nil {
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
// claim back leaves attempts at the claimed value, so the released token can
// never match a later claim (no ABA) and the current owner can release again.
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
	first, err := st.ClaimAnalysisJobsForWorker(1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim = %d, %v", len(first), err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, first[0].Attempts); err != nil {
		t.Fatalf("ReleaseAnalysisJob() error = %v", err)
	}
	queued, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(queued) error = %v", err)
	}
	if queued.Status != "queued" || queued.Attempts != first[0].Attempts {
		t.Fatalf("released job = %+v, want queued with attempts %d", queued, first[0].Attempts)
	}
	if err := st.MarkAnalysisJobCompleted(job.ID, first[0].Attempts, `{"late":true}`); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("completion while queued = %v, want ErrAnalysisJobNotRunning", err)
	}

	second, err := st.ClaimAnalysisJobsForWorker(1)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claim = %d, %v", len(second), err)
	}
	if second[0].Attempts != first[0].Attempts+1 {
		t.Fatalf("re-claim attempts = %d, want %d", second[0].Attempts, first[0].Attempts+1)
	}
	// The released worker's token must not match the new claim.
	if err := st.MarkAnalysisJobCompleted(job.ID, first[0].Attempts, `{"late":true}`); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late completion after re-claim = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.MarkAnalysisJobFailed(job.ID, first[0].Attempts, "late failure"); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late failure after re-claim = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.ReleaseAnalysisJob(job.ID, first[0].Attempts); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("late release after re-claim = %v, want ErrAnalysisJobStale", err)
	}

	// The current owner's release works and still does not rewind the token.
	if err := st.ReleaseAnalysisJob(job.ID, second[0].Attempts); err != nil {
		t.Fatalf("current release = %v", err)
	}
	queuedAgain, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(queued again) error = %v", err)
	}
	if queuedAgain.Status != "queued" || queuedAgain.Attempts != second[0].Attempts {
		t.Fatalf("job after current release = %+v, want queued with attempts %d", queuedAgain, second[0].Attempts)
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
	claimed, err := st.ClaimAnalysisJobsForWorker(1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim = %d, %v", len(claimed), err)
	}
	attempts := claimed[0].Attempts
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

// TestAnalysisJobHasOneOwner pins the inline-vs-worker claim: whichever takes
// the queued row first, the other must observe a conflict instead of executing
// the same job.
func TestAnalysisJobHasOneOwner(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-owner",
		StepsJSON:  `["scan_findings"]`,
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	claimed, err := st.ClaimAnalysisJobsForWorker(1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimAnalysisJobsForWorker() = %d, %v", len(claimed), err)
	}
	if err := st.MarkAnalysisJobRunning(job.ID); !errors.Is(err, ErrAnalysisJobNotQueued) {
		t.Fatalf("inline mark after worker claim = %v, want ErrAnalysisJobNotQueued", err)
	}
}

func findParsedParseJob(s *Store, traceID string) (ParseJobRecord, error) {
	rows, err := s.ListParseJobs("parsed", 50)
	if err != nil {
		return ParseJobRecord{}, err
	}
	for _, job := range rows {
		if job.TraceID == traceID {
			return job, nil
		}
	}
	return ParseJobRecord{}, errors.New("parse job not found")
}
