package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/observe"
)

func openTxTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func txTestObservation(traceID string) observe.TraceObservation {
	return observe.TraceObservation{
		TraceID:       traceID,
		Parser:        "observe",
		ParserVersion: "1",
		Status:        "ok",
		Provider:      "openai",
		Operation:     "chat_completions",
		Model:         "gpt-4o",
	}
}

func TestSaveObservationAndDerivedCommitsTogether(t *testing.T) {
	st := openTxTestStore(t)
	traceID := "trace-atomic-1"
	project := &ProjectRecord{Root: "/work/app", RootKey: "/work/app", Source: "harness"}
	err := st.SaveObservationAndDerived(context.Background(), txTestObservation(traceID),
		[]ResourceAccess{{Kind: "path", Value: "/work/app/main.go"}},
		"session-1", project)
	if err != nil {
		t.Fatalf("SaveObservationAndDerived() error = %v", err)
	}

	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("observation was not written: %v", err)
	}
	resources, err := st.ListTraceResources(traceID)
	if err != nil {
		t.Fatalf("ListTraceResources() error = %v", err)
	}
	if len(resources) != 1 || resources[0].Value != "/work/app/main.go" {
		t.Fatalf("resources = %+v, want the one derived path", resources)
	}
	item, ok, err := st.GetTraceProject(traceID)
	if err != nil || !ok {
		t.Fatalf("GetTraceProject() = %+v, %v, %v", item, ok, err)
	}
	if item.Root != "/work/app" {
		t.Fatalf("project root = %q", item.Root)
	}
}

func TestSaveObservationAndDerivedRollsBackOnDerivedFailure(t *testing.T) {
	st := openTxTestStore(t)
	traceID := "trace-atomic-2"
	// A declared project with an empty root fails validation inside the same
	// transaction, so the observation and resources must roll back with it.
	err := st.SaveObservationAndDerived(context.Background(), txTestObservation(traceID),
		[]ResourceAccess{{Kind: "path", Value: "/work/app/main.go"}},
		"session-1", &ProjectRecord{Source: "harness"})
	if err == nil {
		t.Fatal("SaveObservationAndDerived() accepted an invalid project")
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("observation survived a failed transaction")
	}
	resources, err := st.ListTraceResources(traceID)
	if err != nil {
		t.Fatalf("ListTraceResources() error = %v", err)
	}
	if len(resources) != 0 {
		t.Fatalf("resources = %+v, want none after rollback", resources)
	}
}

func TestSaveObservationAndDerivedHonoursCancelledContext(t *testing.T) {
	st := openTxTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := st.SaveObservationAndDerived(ctx, txTestObservation("trace-atomic-3"), nil, "", nil)
	if err == nil {
		t.Fatal("SaveObservationAndDerived() ignored a cancelled context")
	}
}

// A single-connection pool is a supported SQLite configuration. Inside the
// transaction the helper must only use the transaction's connection: reading
// the trace timestamp through s.db would wait forever for the connection the
// transaction is already holding.
func TestSaveObservationAndDerivedSingleConnectionPool(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 1, 1)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	done := make(chan error, 1)
	go func() {
		done <- st.SaveObservationAndDerived(context.Background(), txTestObservation("trace-atomic-single"),
			[]ResourceAccess{{Kind: "path", Value: "/work/app/main.go"}}, "session-1", nil)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SaveObservationAndDerived() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SaveObservationAndDerived() blocked with a single-connection pool: it must not borrow a second connection inside its transaction")
	}
	if _, err := st.GetObservationSummary("trace-atomic-single"); err != nil {
		t.Fatalf("observation was not written: %v", err)
	}
}

func TestSaveFindingsRepairsOnlyDegradedJob(t *testing.T) {
	st := openTxTestStore(t)
	if err := st.EnqueueParseJob("trace-repair"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	repairQueued, err := st.GetParseJobByTraceID("trace-repair")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(repair) error = %v", err)
	}
	degraded, err := st.StartParseJob(repairQueued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(repair) error = %v", err)
	}
	if err := st.MarkParseJobDegraded(degraded.ID, degraded.Attempts, "detector failed"); err != nil {
		t.Fatalf("MarkParseJobDegraded() error = %v", err)
	}

	if err := st.EnqueueParseJob("trace-running"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	runningQueued, err := st.GetParseJobByTraceID("trace-running")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(running) error = %v", err)
	}
	running, err := st.StartParseJob(runningQueued.ID)
	if err != nil {
		t.Fatalf("StartParseJob(running) error = %v", err)
	}

	if err := st.SaveFindings("trace-repair", nil); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}

	parsed, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(parsed) error = %v", err)
	}
	var repaired *ParseJobRecord
	for i := range parsed {
		if parsed[i].ID == degraded.ID {
			repaired = &parsed[i]
		}
	}
	if repaired == nil {
		t.Fatalf("degraded job %d was not repaired to parsed", degraded.ID)
	}
	if repaired.LastError != "" {
		t.Fatalf("last_error = %q after repair, want empty", repaired.LastError)
	}

	stillRunning, err := st.ListParseJobs("running", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(running) error = %v", err)
	}
	if len(stillRunning) != 1 || stillRunning[0].ID != running.ID {
		t.Fatalf("running jobs = %+v, want only job %d", stillRunning, running.ID)
	}
}

// A failed derived-index write must roll the observation and its terminal
// parse_jobs row back together. Otherwise a trace could be marked parsed in the
// current sweep generation without the project row that makes that safe.
func TestSaveObservationAndDerivedRollbackLeavesParseJobUntouched(t *testing.T) {
	st := openTxTestStore(t)
	traceID := "trace-atomic-rollback-job"
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	beforeJobs, err := st.ListParseJobs("queued", 10)
	if err != nil || len(beforeJobs) != 1 {
		t.Fatalf("ListParseJobs(queued) = %+v, %v", beforeJobs, err)
	}
	before := beforeJobs[0]

	// Fail specifically the project-row insert after the observation and
	// resources have already been written inside the transaction.
	if _, err := st.db.Exec(`CREATE TRIGGER fail_trace_project BEFORE INSERT ON trace_projects BEGIN SELECT RAISE(ABORT, 'injected project failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	err = st.SaveObservationAndDerived(context.Background(), txTestObservation(traceID),
		[]ResourceAccess{{Kind: "path", Value: "/work/app/main.go"}},
		"session-1", &ProjectRecord{Root: "/work/app", RootKey: "/work/app", Source: "harness"})
	if err == nil {
		t.Fatal("SaveObservationAndDerived() accepted an injected project failure")
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("observation survived the failed derived write")
	}
	if resources, err := st.ListTraceResources(traceID); err != nil || len(resources) != 0 {
		t.Fatalf("resources = %+v, %v, want none after rollback", resources, err)
	}
	if _, ok, err := st.GetTraceProject(traceID); err != nil || ok {
		t.Fatalf("trace project ok=%v err=%v, want none after rollback", ok, err)
	}

	after, err := st.getParseJob(before.ID)
	if err != nil {
		t.Fatalf("getParseJob() error = %v", err)
	}
	if after.Status != "queued" || after.Attempts != before.Attempts || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("parse job after rollback = %+v, want the untouched queued row %+v", after, before)
	}
	parsed, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(parsed) error = %v", err)
	}
	for _, job := range parsed {
		if job.TraceID == traceID {
			t.Fatalf("parse job %+v was committed as parsed despite the failed derived write", job)
		}
	}
}

// Repairing a degraded job from findings alone must not advance its terminal
// timestamp: the historical sweep would otherwise treat an old degraded trace
// as parsed in the current generation even though this path writes no project
// attribution.
func TestSaveFindingsDegradedRepairKeepsTerminalTimestampForSweep(t *testing.T) {
	st := openTxTestStore(t)
	entry := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "findings-repair-legacy",
		sessionID:  "s-findings-repair",
		recordedAt: time.Now().UTC().Add(-2 * time.Hour),
	})
	if err := st.EnqueueParseJob(entry.ID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queuedJob, err := st.GetParseJobByTraceID(entry.ID)
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	job, err := st.StartParseJob(queuedJob.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	if err := st.MarkParseJobDegraded(job.ID, job.Attempts, "detector failed"); err != nil {
		t.Fatalf("MarkParseJobDegraded() error = %v", err)
	}
	past := time.Now().UTC().Add(-time.Hour)
	if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, past, job.ID); err != nil {
		t.Fatalf("age parse job: %v", err)
	}
	generationStart := time.Now().UTC().Add(-30 * time.Minute)

	if err := st.SaveFindings(entry.ID, nil); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	repaired, err := st.getParseJob(job.ID)
	if err != nil {
		t.Fatalf("getParseJob() error = %v", err)
	}
	if repaired.Status != "parsed" || repaired.LastError != "" {
		t.Fatalf("repaired job = %+v, want parsed with an empty last_error", repaired)
	}
	if repaired.UpdatedAt.After(generationStart) {
		t.Fatalf("repaired job updated_at = %s, want the old degraded timestamp (before %s)", repaired.UpdatedAt, generationStart)
	}

	plan, err := st.SweepProjectBackfill(time.Time{}, "", nil, generationStart, 10)
	if err != nil {
		t.Fatalf("SweepProjectBackfill() error = %v", err)
	}
	if plan.Exhausted || plan.Queued != 1 {
		t.Fatalf("sweep = %+v, want the old degraded trace requeued instead of treated as settled", plan)
	}
	queued, err := st.ListParseJobs("queued", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(queued) error = %v", err)
	}
	if len(queued) != 1 || queued[0].TraceID != entry.ID {
		t.Fatalf("queued = %+v, want trace %s requeued", queued, entry.ID)
	}
}
