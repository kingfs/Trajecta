package observeworker

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
)

// heartbeatBlockingParser holds a parse open so the worker's heartbeat has time
// to refresh the running claim before the job finishes.
type heartbeatBlockingParser struct {
	inner   observe.Parser
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *heartbeatBlockingParser) Name() string    { return "heartbeat-test" }
func (p *heartbeatBlockingParser) Version() string { return "1" }
func (p *heartbeatBlockingParser) CanParse(observe.ParseInput) bool {
	return true
}

func (p *heartbeatBlockingParser) Parse(ctx context.Context, input observe.ParseInput) (observe.TraceObservation, error) {
	p.once.Do(func() { close(p.entered) })
	select {
	case <-p.release:
		return p.inner.Parse(ctx, input)
	case <-ctx.Done():
		return observe.TraceObservation{}, ctx.Err()
	}
}

// TestHeartbeatDuringParse drives a real worker through a long parse and checks
// that the running claim's updated_at advances while the parser is blocked, so
// the stale-job reclaimer cannot run the same trace twice.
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

	parser := &heartbeatBlockingParser{
		inner:   observe.NewOpenAIParser(),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	worker := New(st, Options{
		ParserEngine: "observe",
		Registry:     observe.NewRegistry(parser),
	})

	previous := parseHeartbeatInterval
	parseHeartbeatInterval = 10 * time.Millisecond
	t.Cleanup(func() { parseHeartbeatInterval = previous })

	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.RunOnce(context.Background())
	}()

	select {
	case <-parser.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker never reached the parser")
	}

	baseline := findParseJobForTrace(t, st, "running", traceID).UpdatedAt
	deadline := time.Now().Add(2 * time.Second)
	for {
		job := findParseJobForTrace(t, st, "running", traceID)
		if job.UpdatedAt.After(baseline) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("heartbeat did not refresh updated_at for job %d", job.ID)
		}
		time.Sleep(5 * time.Millisecond)
	}

	close(parser.release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not finish the parse")
	}

	parsed := findParseJobForTrace(t, st, "parsed", traceID)
	if parsed.ID == 0 {
		t.Fatalf("parse job for %s was not marked parsed", traceID)
	}
}

// The heartbeat must fire well inside the stale cutoff. Raising the interval
// past staleJobAfter would silently bring back duplicate parses of live jobs.
func TestParseHeartbeatIntervalStaysInsideStaleCutoff(t *testing.T) {
	if parseHeartbeatInterval <= 0 || parseHeartbeatInterval >= staleJobAfter {
		t.Fatalf("parseHeartbeatInterval = %v, want a positive interval below staleJobAfter (%v)", parseHeartbeatInterval, staleJobAfter)
	}
}

func findParseJobForTrace(t *testing.T, st *store.Store, status, traceID string) store.ParseJobRecord {
	t.Helper()
	jobs, err := st.ListParseJobs(status, 10)
	if err != nil {
		t.Fatalf("ListParseJobs(%s) error = %v", status, err)
	}
	for _, job := range jobs {
		if job.TraceID == traceID {
			return job
		}
	}
	t.Fatalf("parse job for %s not found with status %s", traceID, status)
	return store.ParseJobRecord{}
}
