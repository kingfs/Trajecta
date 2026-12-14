package observeworker

import (
	"context"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestHeartbeatDuringParse(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	jobs, err := st.ClaimParseJobs(1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ClaimParseJobs() = %v, %v", jobs, err)
	}
	claimed := jobs[0]

	previous := parseHeartbeatInterval
	parseHeartbeatInterval = 10 * time.Millisecond
	t.Cleanup(func() { parseHeartbeatInterval = previous })

	worker := New(st, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go worker.heartbeatParseJob(ctx, claimed)

	deadline := time.Now().Add(time.Second)
	for {
		running, err := st.ListParseJobs("running", 10)
		if err != nil {
			t.Fatalf("ListParseJobs() error = %v", err)
		}
		for _, job := range running {
			if job.ID == claimed.ID && job.UpdatedAt.After(claimed.UpdatedAt) {
				if err := st.ReleaseParseJob(claimed.ID, claimed.Attempts); err != nil {
					t.Fatalf("ReleaseParseJob() error = %v", err)
				}
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("heartbeat did not refresh updated_at for job %d", claimed.ID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLanesShutdown(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	worker := New(st, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		worker.Run(ctx)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
}

func TestFreshLaneNotBlockedByBackfill(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	freshID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(freshID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	for index := 0; index < 40; index++ {
		historical := writeIndexedResponseTrace(t, st, dir)
		if err := st.EnqueueParseJobInLane(historical, store.ParsePriorityBackfill); err != nil {
			t.Fatalf("EnqueueParseJobInLane() error = %v", err)
		}
	}

	worker := New(st, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go worker.Run(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for {
		summary, err := st.GetObservationSummary(freshID)
		if err == nil && summary.TraceID == freshID {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("fresh trace %s was not parsed while a backfill queue was pending", freshID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestProcessJobAtomic(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	worker := New(st, Options{})
	worker.RunOnce(context.Background())

	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("observation was not committed: %v", err)
	}
	jobs, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs() error = %v", err)
	}
	found := false
	for _, job := range jobs {
		if job.TraceID == traceID {
			found = true
		}
	}
	if !found {
		t.Fatalf("parse job for %s was not marked parsed", traceID)
	}
}
