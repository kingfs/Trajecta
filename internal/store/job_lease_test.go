package store

import (
	"testing"
	"time"
)

// A parse that runs longer than the stale-job cutoff would be reclaimed and
// picked up by a second worker unless the running claim's updated_at moves.
// The heartbeat may only touch the exact claim it belongs to.
func TestHeartbeatParseJobRefreshesOnlyTheMatchingRunningClaim(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("heartbeat-running"); err != nil {
		t.Fatalf("EnqueueParseJob(running) error = %v", err)
	}
	claimed, err := st.ClaimParseJobs(1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimParseJobs() = %v, %v", claimed, err)
	}
	if err := st.EnqueueParseJob("heartbeat-queued"); err != nil {
		t.Fatalf("EnqueueParseJob(queued) error = %v", err)
	}

	// Age every row so a successful heartbeat writes a clearly later timestamp.
	past := time.Now().UTC().Add(-time.Hour)
	if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ?`, past); err != nil {
		t.Fatalf("age parse jobs: %v", err)
	}
	runningBefore := findParseJobByStatus(t, st, "running", "heartbeat-running")
	queuedBefore := findParseJobByStatus(t, st, "queued", "heartbeat-queued")

	// A stale worker's attempt count no longer owns the claim.
	if err := st.HeartbeatParseJob(runningBefore.ID, runningBefore.Attempts+1); err != nil {
		t.Fatalf("HeartbeatParseJob(wrong attempts) error = %v", err)
	}
	// A job that is not running has no claim to refresh.
	if err := st.HeartbeatParseJob(queuedBefore.ID, queuedBefore.Attempts); err != nil {
		t.Fatalf("HeartbeatParseJob(queued) error = %v", err)
	}
	runningUnchanged := findParseJobByStatus(t, st, "running", "heartbeat-running")
	queuedUnchanged := findParseJobByStatus(t, st, "queued", "heartbeat-queued")
	if !runningUnchanged.UpdatedAt.Equal(runningBefore.UpdatedAt) {
		t.Fatalf("mismatched attempts refreshed updated_at: %v -> %v", runningBefore.UpdatedAt, runningUnchanged.UpdatedAt)
	}
	if !queuedUnchanged.UpdatedAt.Equal(queuedBefore.UpdatedAt) {
		t.Fatalf("queued job refreshed updated_at: %v -> %v", queuedBefore.UpdatedAt, queuedUnchanged.UpdatedAt)
	}

	// The matching running claim is the only row the heartbeat updates.
	if err := st.HeartbeatParseJob(runningBefore.ID, runningBefore.Attempts); err != nil {
		t.Fatalf("HeartbeatParseJob() error = %v", err)
	}
	runningAfter := findParseJobByStatus(t, st, "running", "heartbeat-running")
	if !runningAfter.UpdatedAt.After(runningBefore.UpdatedAt) {
		t.Fatalf("heartbeat did not refresh updated_at: %v -> %v", runningBefore.UpdatedAt, runningAfter.UpdatedAt)
	}
	if runningAfter.Status != "running" || runningAfter.Attempts != runningBefore.Attempts {
		t.Fatalf("heartbeat changed the claim: %+v -> %+v", runningBefore, runningAfter)
	}
}

func findParseJobByStatus(t *testing.T, st *Store, status, traceID string) ParseJobRecord {
	t.Helper()
	jobs, err := st.ListParseJobs(status, 10)
	if err != nil {
		t.Fatalf("ListParseJobs(%s) error = %v", status, err)
	}
	job, ok := findParseJob(jobs, traceID)
	if !ok {
		t.Fatalf("parse job for %s not found with status %s", traceID, status)
	}
	return job
}
