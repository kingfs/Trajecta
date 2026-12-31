package store

import (
	"errors"
	"testing"
	"time"
)

// The relay scans queued rows with a (updated_at, id) keyset. These tests pin
// the ordering, tie-break and cursor semantics so a backlog cannot hide rows
// behind a limit-sized window.
func TestListQueuedJobsAfterWalksEveryRowInOrder(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if _, err := st.EnqueueParseJobsInLane([]string{"p1", "p2", "p3", "p4", "p5"}, ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobsInLane() error = %v", err)
	}
	base := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	// Deliberately make timestamp order differ from id order, and tie two rows
	// so the id tie-break is exercised.
	for trace, at := range map[string]time.Time{
		"p1": base.Add(40 * time.Minute),
		"p2": base.Add(10 * time.Minute),
		"p3": base.Add(10 * time.Minute),
		"p4": base.Add(30 * time.Minute),
		"p5": base.Add(20 * time.Minute),
	} {
		job, err := st.GetParseJobByTraceID(trace)
		if err != nil {
			t.Fatalf("GetParseJobByTraceID(%s) error = %v", trace, err)
		}
		if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, at, job.ID); err != nil {
			t.Fatalf("update p %s: %v", trace, err)
		}
	}

	var cursorAt time.Time
	var cursorID int64
	var got []string
	for pages := 0; pages < 10; pages++ {
		jobs, err := st.ListQueuedParseJobsAfter(cursorAt, cursorID, 2)
		if err != nil {
			t.Fatalf("ListQueuedParseJobsAfter() error = %v", err)
		}
		for _, job := range jobs {
			got = append(got, job.TraceID)
			cursorAt, cursorID = job.UpdatedAt, job.ID
		}
		if len(jobs) < 2 {
			break
		}
	}
	want := []string{"p2", "p3", "p5", "p4", "p1"}
	if len(got) != len(want) {
		t.Fatalf("keyset scan returned %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keyset scan returned %v, want %v", got, want)
		}
	}

	// The analysis ledger uses the same order even though its read-only list is
	// newest-first.
	created := make([]AnalysisJobRecord, 0, 4)
	for _, target := range []string{"a1", "a2", "a3", "a4"} {
		job, err := st.CreateAnalysisJob(AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: target})
		if err != nil {
			t.Fatalf("CreateAnalysisJob(%s) error = %v", target, err)
		}
		created = append(created, job)
	}
	for i, job := range created {
		at := base.Add(time.Duration(4-i) * time.Minute)
		if i == 1 || i == 2 {
			at = base.Add(20 * time.Minute)
		}
		if _, err := st.db.Exec(`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, at, job.ID); err != nil {
			t.Fatalf("update analysis %s: %v", job.TargetID, err)
		}
	}
	cursorAt, cursorID = time.Time{}, 0
	var analysisOrder []string
	for pages := 0; pages < 10; pages++ {
		jobs, err := st.ListQueuedAnalysisJobsAfter(cursorAt, cursorID, 2)
		if err != nil {
			t.Fatalf("ListQueuedAnalysisJobsAfter() error = %v", err)
		}
		for _, job := range jobs {
			analysisOrder = append(analysisOrder, job.TargetID)
			cursorAt, cursorID = job.UpdatedAt, job.ID
		}
		if len(jobs) < 2 {
			break
		}
	}
	// a4 has the earliest timestamp, then a1, then a2 and a3 share a timestamp
	// with a2 inserted first.
	wantAnalysis := []string{"a4", "a1", "a2", "a3"}
	if len(analysisOrder) != len(wantAnalysis) {
		t.Fatalf("analysis keyset scan returned %v, want %v", analysisOrder, wantAnalysis)
	}
	for i := range wantAnalysis {
		if analysisOrder[i] != wantAnalysis[i] {
			t.Fatalf("analysis keyset scan returned %v, want %v", analysisOrder, wantAnalysis)
		}
	}
}

func TestOldestQueuedAndStuckRunningCounts(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if _, ok, err := st.OldestQueuedParseJob(); err != nil || ok {
		t.Fatalf("empty OldestQueuedParseJob() = ok %v, err %v; want false, nil", ok, err)
	}
	if _, ok, err := st.OldestQueuedAnalysisJob(); err != nil || ok {
		t.Fatalf("empty OldestQueuedAnalysisJob() = ok %v, err %v; want false, nil", ok, err)
	}

	now := time.Now().UTC()
	if _, err := st.EnqueueParseJobsInLane([]string{"queued-oldest", "queued-newer", "stuck-parse", "fresh-running"}, ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobsInLane() error = %v", err)
	}
	setParseUpdatedAt := func(traceID string, at time.Time) {
		t.Helper()
		job, err := st.GetParseJobByTraceID(traceID)
		if err != nil {
			t.Fatalf("GetParseJobByTraceID(%s) error = %v", traceID, err)
		}
		if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, at, job.ID); err != nil {
			t.Fatalf("set parse updated_at %s: %v", traceID, err)
		}
	}
	setParseUpdatedAt("queued-oldest", now.Add(-2*time.Hour))
	setParseUpdatedAt("queued-newer", now.Add(-1*time.Hour))
	setParseUpdatedAt("stuck-parse", now.Add(-45*time.Minute))
	setParseUpdatedAt("fresh-running", now.Add(-2*time.Minute))
	for _, traceID := range []string{"stuck-parse", "fresh-running"} {
		job, err := st.GetParseJobByTraceID(traceID)
		if err != nil {
			t.Fatalf("GetParseJobByTraceID(%s) error = %v", traceID, err)
		}
		if _, err := st.StartParseJob(job.ID); err != nil {
			t.Fatalf("StartParseJob(%s) error = %v", traceID, err)
		}
		// StartParseJob sets updated_at to now; put the controlled time back.
		at := now.Add(-45 * time.Minute)
		if traceID == "fresh-running" {
			at = now.Add(-2 * time.Minute)
		}
		if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, at, job.ID); err != nil {
			t.Fatalf("set running updated_at %s: %v", traceID, err)
		}
	}
	oldest, ok, err := st.OldestQueuedParseJob()
	if err != nil || !ok || oldest.TraceID != "queued-oldest" {
		t.Fatalf("OldestQueuedParseJob() = %+v, ok %v, err %v; want queued-oldest", oldest, ok, err)
	}

	analysisOld, err := st.CreateAnalysisJob(AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: "analysis-oldest"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(old) error = %v", err)
	}
	if _, err := st.db.Exec(`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, now.Add(-3*time.Hour), analysisOld.ID); err != nil {
		t.Fatalf("set old analysis updated_at: %v", err)
	}
	analysisStuck, err := st.CreateAnalysisJob(AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: "analysis-stuck"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(stuck) error = %v", err)
	}
	if _, err := st.StartAnalysisJob(analysisStuck.ID); err != nil {
		t.Fatalf("StartAnalysisJob() error = %v", err)
	}
	if _, err := st.db.Exec(`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, now.Add(-50*time.Minute), analysisStuck.ID); err != nil {
		t.Fatalf("set stuck analysis updated_at: %v", err)
	}
	analysisFresh, err := st.CreateAnalysisJob(AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: "analysis-fresh"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(fresh) error = %v", err)
	}
	if _, err := st.StartAnalysisJob(analysisFresh.ID); err != nil {
		t.Fatalf("StartAnalysisJob(fresh) error = %v", err)
	}
	if _, err := st.db.Exec(`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, now.Add(-1*time.Minute), analysisFresh.ID); err != nil {
		t.Fatalf("set fresh analysis updated_at: %v", err)
	}

	oldestAnalysis, ok, err := st.OldestQueuedAnalysisJob()
	if err != nil || !ok || oldestAnalysis.TargetID != "analysis-oldest" {
		t.Fatalf("OldestQueuedAnalysisJob() = %+v, ok %v, err %v; want analysis-oldest", oldestAnalysis, ok, err)
	}
	if count, err := st.CountAnalysisJobs(AnalysisJobStatusQueued); err != nil || count != 1 {
		t.Fatalf("queued analysis count = %d, %v; want 1", count, err)
	}
	if count, err := st.CountAnalysisJobs(AnalysisJobStatusRunning); err != nil || count != 2 {
		t.Fatalf("running analysis count = %d, %v; want 2", count, err)
	}

	cutoff := now.Add(-DefaultStuckRunningThreshold)
	stuckParse, err := st.CountStuckRunningParseJobs(cutoff)
	if err != nil || stuckParse != 1 {
		t.Fatalf("stuck parse count = %d, %v; want 1", stuckParse, err)
	}
	stuckAnalysis, err := st.CountStuckRunningAnalysisJobs(cutoff)
	if err != nil || stuckAnalysis != 1 {
		t.Fatalf("stuck analysis count = %d, %v; want 1", stuckAnalysis, err)
	}
	parseList, err := st.ListStuckRunningParseJobs(cutoff, 10)
	if err != nil || len(parseList) != 1 || parseList[0].TraceID != "stuck-parse" {
		t.Fatalf("ListStuckRunningParseJobs() = %+v, %v; want stuck-parse only", parseList, err)
	}
	analysisList, err := st.ListStuckRunningAnalysisJobs(cutoff, 10)
	if err != nil || len(analysisList) != 1 || analysisList[0].ID != analysisStuck.ID {
		t.Fatalf("ListStuckRunningAnalysisJobs() = %+v, %v; want stuck analysis only", analysisList, err)
	}
	// limit caps the candidate list, while limit 0 returns all matches.
	if limited, err := st.ListStuckRunningAnalysisJobs(time.Now().UTC().Add(time.Hour), 1); err != nil || len(limited) != 1 {
		t.Fatalf("limited stuck analysis = %+v, %v; want one", limited, err)
	}
	if all, err := st.ListStuckRunningAnalysisJobs(time.Now().UTC().Add(time.Hour), 0); err != nil || len(all) != 2 {
		t.Fatalf("all stuck analysis = %d, %v; want 2", len(all), err)
	}
}

func TestRequeueStuckParseJobIsAFreshGenerationAndGuardsState(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	dispatcher := &recordingTaskDispatcher{}
	st.SetTaskDispatcher(dispatcher)

	if err := st.EnqueueParseJobInLane("trace-requeue", ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobInLane() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-requeue")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	started, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	old := time.Now().UTC().Add(-2 * time.Hour)
	if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ?, last_error = 'old error' WHERE id = ?`, old, started.ID); err != nil {
		t.Fatalf("age parse job: %v", err)
	}
	dispatcher.reset()

	cutoff := time.Now().UTC().Add(-DefaultStuckRunningThreshold)
	ok, err := st.RequeueStuckParseJob(started.ID, cutoff)
	if err != nil || !ok {
		t.Fatalf("RequeueStuckParseJob() = %v, %v; want true, nil", ok, err)
	}
	requeued, err := st.GetParseJobByTraceID("trace-requeue")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(after) error = %v", err)
	}
	if requeued.Status != "queued" || requeued.Attempts != 0 || requeued.LastError != "" {
		t.Fatalf("requeued job = %+v, want queued with attempts reset and cleared last_error", requeued)
	}
	if requeued.Priority != ParsePriorityBackfill {
		t.Fatalf("requeued priority = %q, want backfill lane preserved", requeued.Priority)
	}
	if !requeued.UpdatedAt.After(old) {
		t.Fatalf("requeued updated_at = %v, want newer than %v", requeued.UpdatedAt, old)
	}
	// The store remembers the queued generation for the relay/worker; an
	// attached dispatcher sees the fresh generation too.
	dispatches := dispatcher.parseSnapshot()
	if len(dispatches) != 1 || dispatches[0].TraceID != "trace-requeue" || dispatches[0].Status != "queued" {
		t.Fatalf("parse dispatches after requeue = %+v, want one queued trace-requeue", dispatches)
	}
	// Repeating the recovery is idempotent: the row is no longer running.
	if ok, err := st.RequeueStuckParseJob(started.ID, cutoff); err != nil || ok {
		t.Fatalf("second RequeueStuckParseJob() = %v, %v; want false, nil", ok, err)
	}

	// A late write from the old delivery must not overwrite the queued row.
	if err := st.MarkParseJobDone(started.ID, started.Attempts); err != nil {
		t.Fatalf("stale MarkParseJobDone() error = %v", err)
	}
	afterStale, err := st.GetParseJobByTraceID("trace-requeue")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(after stale) error = %v", err)
	}
	if afterStale.Status != "queued" || afterStale.Attempts != 0 {
		t.Fatalf("job after stale write = %+v, want queued untouched", afterStale)
	}

	// A new delivery can start and finish the fresh generation.
	restarted, err := st.StartParseJob(started.ID)
	if err != nil {
		t.Fatalf("StartParseJob(after requeue) error = %v", err)
	}
	if restarted.Status != "running" || restarted.Attempts != 1 {
		t.Fatalf("restarted job = %+v, want running attempts 1", restarted)
	}
	if err := st.MarkParseJobDone(restarted.ID, restarted.Attempts); err != nil {
		t.Fatalf("MarkParseJobDone(restarted) error = %v", err)
	}
	done, err := st.GetParseJobByTraceID("trace-requeue")
	if err != nil || done.Status != "parsed" {
		t.Fatalf("finished job = %+v, %v; want parsed", done, err)
	}

	// A running row younger than the recovery cutoff is never selected.
	if err := st.EnqueueParseJob("trace-running-fresh"); err != nil {
		t.Fatalf("EnqueueParseJob(fresh) error = %v", err)
	}
	fresh, err := st.GetParseJobByTraceID("trace-running-fresh")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(fresh) error = %v", err)
	}
	if _, err := st.StartParseJob(fresh.ID); err != nil {
		t.Fatalf("StartParseJob(fresh) error = %v", err)
	}
	if ok, err := st.RequeueStuckParseJob(fresh.ID, time.Now().UTC().Add(-DefaultStuckRunningThreshold)); err != nil || ok {
		t.Fatalf("RequeueStuckParseJob(young row) = %v, %v; want false, nil", ok, err)
	}
	stillRunning, err := st.GetParseJobByTraceID("trace-running-fresh")
	if err != nil || stillRunning.Status != "running" {
		t.Fatalf("young row after rejected requeue = %+v, %v; want still running", stillRunning, err)
	}
}

func TestFailStuckParseJobMarksFailedAndRecordsEvent(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJobInLane("trace-fail", ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobInLane() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID("trace-fail")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	started, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	old := time.Now().UTC().Add(-2 * time.Hour)
	if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, old, started.ID); err != nil {
		t.Fatalf("age parse job: %v", err)
	}
	cutoff := time.Now().UTC().Add(-DefaultStuckRunningThreshold)
	ok, err := st.FailStuckParseJob(started.ID, cutoff, "")
	if err != nil || !ok {
		t.Fatalf("FailStuckParseJob() = %v, %v; want true, nil", ok, err)
	}
	failed, err := st.GetParseJobByTraceID("trace-fail")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if failed.Status != "failed" || failed.LastError == "" || !failed.UpdatedAt.After(old) {
		t.Fatalf("failed job = %+v, want failed with reason and advanced updated_at", failed)
	}
	var events int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM system_events WHERE trace_id = ? AND category = 'parse_failure'`, "trace-fail").Scan(&events); err != nil {
		t.Fatalf("count system_events: %v", err)
	}
	if events != 1 {
		t.Fatalf("parse failure system_events = %d, want 1", events)
	}
	// A late completion cannot resurrect the failed row.
	if err := st.MarkParseJobDone(started.ID, started.Attempts); err != nil {
		t.Fatalf("stale MarkParseJobDone() error = %v", err)
	}
	afterStale, err := st.GetParseJobByTraceID("trace-fail")
	if err != nil || afterStale.Status != "failed" {
		t.Fatalf("job after stale completion = %+v, %v; want failed", afterStale, err)
	}
	// Guard: a fresh running row or an already terminal row is not touched.
	if ok, err := st.FailStuckParseJob(started.ID, cutoff, ""); err != nil || ok {
		t.Fatalf("second FailStuckParseJob() = %v, %v; want false, nil", ok, err)
	}
}

func TestRequeueAndFailStuckAnalysisJobsKeepOwnershipToken(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	dispatcher := &recordingTaskDispatcher{}
	st.SetTaskDispatcher(dispatcher)

	job, err := st.CreateAnalysisJob(AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: "trace-analysis"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	started, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob() error = %v", err)
	}
	old := time.Now().UTC().Add(-2 * time.Hour)
	if _, err := st.db.Exec(`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, old, started.ID); err != nil {
		t.Fatalf("age analysis job: %v", err)
	}
	dispatcher.reset()

	cutoff := time.Now().UTC().Add(-DefaultStuckRunningThreshold)
	ok, err := st.RequeueStuckAnalysisJob(started.ID, cutoff)
	if err != nil || !ok {
		t.Fatalf("RequeueStuckAnalysisJob() = %v, %v; want true, nil", ok, err)
	}
	requeued, err := st.GetAnalysisJob(started.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if requeued.Status != AnalysisJobStatusQueued {
		t.Fatalf("requeued status = %q, want queued", requeued.Status)
	}
	if requeued.Attempts != started.Attempts {
		t.Fatalf("requeued attempts = %d, want %d preserved as the ownership token", requeued.Attempts, started.Attempts)
	}
	if !requeued.FinishedAt.IsZero() {
		t.Fatalf("requeued finished_at = %v, want zero for a queued row", requeued.FinishedAt)
	}
	if !requeued.UpdatedAt.After(old) {
		t.Fatalf("requeued updated_at = %v, want newer than %v", requeued.UpdatedAt, old)
	}
	if dispatches := dispatcher.analysisSnapshot(); len(dispatches) != 1 || dispatches[0].ID != job.ID || dispatches[0].Status != AnalysisJobStatusQueued {
		t.Fatalf("analysis dispatches after requeue = %+v, want one queued job %d", dispatches, job.ID)
	}
	if ok, err := st.RequeueStuckAnalysisJob(started.ID, cutoff); err != nil || ok {
		t.Fatalf("second RequeueStuckAnalysisJob() = %v, %v; want false, nil", ok, err)
	}
	// The old delivery's completion is stale once a new delivery starts.
	if err := st.MarkAnalysisJobCompleted(started.ID, started.Attempts, `{"ok":true}`); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("stale MarkAnalysisJobCompleted() error = %v, want ErrAnalysisJobNotRunning", err)
	}
	restarted, err := st.StartAnalysisJob(started.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob(after requeue) error = %v", err)
	}
	if restarted.Attempts != started.Attempts+1 {
		t.Fatalf("restarted attempts = %d, want %d", restarted.Attempts, started.Attempts+1)
	}
	if err := st.MarkAnalysisJobCompleted(started.ID, started.Attempts, `{"ok":true}`); !errors.Is(err, ErrAnalysisJobStale) {
		t.Fatalf("old token completion after restart error = %v, want ErrAnalysisJobStale", err)
	}
	if err := st.MarkAnalysisJobCompleted(started.ID, restarted.Attempts, `{"ok":true}`); err != nil {
		t.Fatalf("MarkAnalysisJobCompleted(restarted) error = %v", err)
	}

	// A running analysis job younger than the cutoff is not touched.
	fresh, err := st.CreateAnalysisJob(AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: "trace-fresh"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(fresh) error = %v", err)
	}
	if _, err := st.StartAnalysisJob(fresh.ID); err != nil {
		t.Fatalf("StartAnalysisJob(fresh) error = %v", err)
	}
	if ok, err := st.RequeueStuckAnalysisJob(fresh.ID, cutoff); err != nil || ok {
		t.Fatalf("RequeueStuckAnalysisJob(young) = %v, %v; want false, nil", ok, err)
	}

	// Marking a stuck analysis job failed also keeps the filter guard and
	// records the operator-visible failure.
	stuck, err := st.CreateAnalysisJob(AnalysisJobRecord{JobType: "session_reanalyze", TargetType: "session", TargetID: "session-stuck"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(stuck) error = %v", err)
	}
	stuckStarted, err := st.StartAnalysisJob(stuck.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob(stuck) error = %v", err)
	}
	if _, err := st.db.Exec(`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, old, stuck.ID); err != nil {
		t.Fatalf("age stuck analysis: %v", err)
	}
	ok, err = st.FailStuckAnalysisJob(stuck.ID, cutoff, "")
	if err != nil || !ok {
		t.Fatalf("FailStuckAnalysisJob() = %v, %v; want true, nil", ok, err)
	}
	failed, err := st.GetAnalysisJob(stuck.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(failed) error = %v", err)
	}
	if failed.Status != AnalysisJobStatusFailed || failed.LastError == "" || failed.FinishedAt.IsZero() {
		t.Fatalf("failed analysis job = %+v, want failed with reason and finished_at", failed)
	}
	if err := st.MarkAnalysisJobCompleted(stuck.ID, stuckStarted.Attempts, `{"ok":true}`); !errors.Is(err, ErrAnalysisJobNotRunning) {
		t.Fatalf("stale completion of failed job error = %v, want ErrAnalysisJobNotRunning", err)
	}
	var events int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM system_events WHERE session_id = ? AND category = 'analysis_job_failure'`, "session-stuck").Scan(&events); err != nil {
		t.Fatalf("count analysis failure events: %v", err)
	}
	if events != 1 {
		t.Fatalf("analysis failure system_events = %d, want 1", events)
	}
	if ok, err := st.FailStuckAnalysisJob(stuck.ID, cutoff, ""); err != nil || ok {
		t.Fatalf("second FailStuckAnalysisJob() = %v, %v; want false, nil", ok, err)
	}
}
