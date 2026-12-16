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

// A live parse must not be reclaimed just because it has been running longer
// than the stale cutoff: the heartbeat keeps its lease fresh. Once the
// heartbeat stops (the worker died), the same row still becomes reclaimable.
func TestJobLeaseHeartbeatPreventsReclaimUntilItStops(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("lease-live"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	claimed, err := st.ClaimParseJobs(1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimParseJobs() = %v, %v", claimed, err)
	}
	job := claimed[0]

	// Age the claim so that only the heartbeat can keep it out of reclaim.
	past := time.Now().UTC().Add(-time.Hour)
	if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, past, job.ID); err != nil {
		t.Fatalf("age parse job: %v", err)
	}
	if err := st.HeartbeatParseJob(job.ID, job.Attempts); err != nil {
		t.Fatalf("HeartbeatParseJob() error = %v", err)
	}
	reclaimed, err := st.ReclaimStaleParseJobs(time.Now().UTC().Add(-5 * time.Minute))
	if err != nil {
		t.Fatalf("ReclaimStaleParseJobs(live) error = %v", err)
	}
	if reclaimed != 0 {
		t.Fatalf("reclaimed = %d, want 0 while the heartbeat is live", reclaimed)
	}
	if running := findParseJobByStatus(t, st, "running", "lease-live"); running.ID != job.ID {
		t.Fatalf("live claim = %+v, want job %d still running", running, job.ID)
	}

	// Stop heartbeating: the lease expires and the row is reclaimed.
	if _, err := st.db.Exec(`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, past, job.ID); err != nil {
		t.Fatalf("age parse job after heartbeat stopped: %v", err)
	}
	reclaimed, err = st.ReclaimStaleParseJobs(time.Now().UTC().Add(-5 * time.Minute))
	if err != nil {
		t.Fatalf("ReclaimStaleParseJobs(stopped) error = %v", err)
	}
	if reclaimed != 1 {
		t.Fatalf("reclaimed = %d, want 1 after the heartbeat stopped", reclaimed)
	}
	if queued := findParseJobByStatus(t, st, "queued", "lease-live"); queued.Attempts != job.Attempts {
		t.Fatalf("reclaimed claim attempts = %d, want %d", queued.Attempts, job.Attempts)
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
