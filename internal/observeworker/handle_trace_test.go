package observeworker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
)

// blockingParser holds one parse open so a test can observe the running ledger
// row, deliver a duplicate message, cancel the context, or settle the row out
// of band before the handler continues.
type blockingParser struct {
	inner      observe.Parser
	entered    chan struct{}
	release    chan struct{}
	releaseErr error
	once       sync.Once
}

func (p *blockingParser) Name() string    { return "blocking-test" }
func (p *blockingParser) Version() string { return "1" }
func (p *blockingParser) CanParse(observe.ParseInput) bool {
	return true
}

func (p *blockingParser) Parse(ctx context.Context, input observe.ParseInput) (observe.TraceObservation, error) {
	p.once.Do(func() { close(p.entered) })
	select {
	case <-p.release:
		if p.releaseErr != nil {
			return observe.TraceObservation{}, p.releaseErr
		}
		return p.inner.Parse(ctx, input)
	case <-ctx.Done():
		return observe.TraceObservation{}, ctx.Err()
	}
}

func newBlockingParser(releaseErr error) *blockingParser {
	return &blockingParser{
		// The blocking tests drive the internal observe fallback path, which
		// XIR hands an entry exchange to; the entry parser handles that shape.
		inner:      observe.NewEntryParser(),
		entered:    make(chan struct{}),
		release:    make(chan struct{}),
		releaseErr: releaseErr,
	}
}

func blockingParserOptions(p *blockingParser, settings *RuntimeSettings) Options {
	return Options{
		Settings: settings,
		Registry: observe.NewRegistry(p),
	}
}

func waitForParserEntry(t *testing.T, p *blockingParser) {
	t.Helper()
	select {
	case <-p.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("parser was never reached")
	}
}

// A message for a trace with no ledger row is stale (the trace was cleaned up)
// and must be acknowledged rather than redelivered forever.
func TestHandleTraceAcknowledgesUnknownTrace(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	parser := NewParser(st, Options{})
	if err := parser.HandleTrace(context.Background(), "missing-trace"); err != nil {
		t.Fatalf("HandleTrace() error = %v, want nil for an unknown trace", err)
	}
	if err := parser.HandleTrace(context.Background(), "   "); err != nil {
		t.Fatalf("HandleTrace(empty) error = %v, want nil", err)
	}
}

// A duplicate delivery for a trace that already reached a terminal state must
// be acknowledged without touching the ledger row or reparsing the cassette.
func TestHandleTraceAcknowledgesTerminalJobs(t *testing.T) {
	ctx := context.Background()

	t.Run("parsed", func(t *testing.T) {
		dir := t.TempDir()
		st, err := newTestStore(dir)
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		defer st.Close()

		traceID := writeIndexedResponseTrace(t, st, dir)
		if err := st.EnqueueParseJob(traceID); err != nil {
			t.Fatalf("EnqueueParseJob() error = %v", err)
		}
		parser := NewParser(st, Options{})
		if err := parser.HandleTrace(ctx, traceID); err != nil {
			t.Fatalf("HandleTrace() error = %v", err)
		}
		before := parseJobForTrace(t, st, traceID)
		if before.Status != "parsed" || before.Attempts != 1 {
			t.Fatalf("job after parse = %+v, want parsed on attempts=1", before)
		}
		// A redelivered message must not consume another attempt or reparse.
		if err := parser.HandleTrace(ctx, traceID); err != nil {
			t.Fatalf("HandleTrace(duplicate) error = %v", err)
		}
		after := parseJobForTrace(t, st, traceID)
		if after.Status != before.Status || after.Attempts != before.Attempts || !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Fatalf("job changed on duplicate delivery: before=%+v after=%+v", before, after)
		}
	})

	for _, terminal := range []string{"degraded", "failed"} {
		t.Run(terminal, func(t *testing.T) {
			dir := t.TempDir()
			st, err := newTestStore(dir)
			if err != nil {
				t.Fatalf("newTestStore() error = %v", err)
			}
			defer st.Close()

			traceID := writeIndexedResponseTrace(t, st, dir)
			if err := st.EnqueueParseJob(traceID); err != nil {
				t.Fatalf("EnqueueParseJob() error = %v", err)
			}
			queued, err := st.GetParseJobByTraceID(traceID)
			if err != nil {
				t.Fatalf("GetParseJobByTraceID() error = %v", err)
			}
			started, err := st.StartParseJob(queued.ID)
			if err != nil {
				t.Fatalf("StartParseJob() error = %v", err)
			}
			if terminal == "degraded" {
				if err := st.MarkParseJobDegraded(started.ID, started.Attempts, "findings failed"); err != nil {
					t.Fatalf("MarkParseJobDegraded() error = %v", err)
				}
			} else {
				if err := st.MarkParseJobFailed(started.ID, "cassette corrupt"); err != nil {
					t.Fatalf("MarkParseJobFailed() error = %v", err)
				}
			}
			before := parseJobForTrace(t, st, traceID)
			if before.Status != terminal {
				t.Fatalf("job status = %q, want %q", before.Status, terminal)
			}
			if err := NewParser(st, Options{}).HandleTrace(ctx, traceID); err != nil {
				t.Fatalf("HandleTrace() error = %v, want nil for a %s row", err, terminal)
			}
			after := parseJobForTrace(t, st, traceID)
			if after.Status != before.Status || after.Attempts != before.Attempts || !after.UpdatedAt.Equal(before.UpdatedAt) {
				t.Fatalf("job changed on duplicate delivery: before=%+v after=%+v", before, after)
			}
			if _, err := st.GetObservationSummary(traceID); err == nil {
				t.Fatalf("a %s row was re-parsed from a duplicate delivery", terminal)
			}
		})
	}
}

// Fresh and backfill messages for the same trace can be delivered at the same
// time. The in-process per-trace lock must let exactly one run; the duplicate is
// acknowledged while the first delivery still owns the row.
func TestHandleTraceDropsConcurrentDuplicateDelivery(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedEntryTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	blocking := newBlockingParser(nil)
	parser := NewParser(st, blockingParserOptions(blocking, nil))

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- parser.HandleTrace(context.Background(), traceID)
	}()
	waitForParserEntry(t, blocking)

	dupDone := make(chan error, 1)
	go func() {
		dupDone <- parser.HandleTrace(context.Background(), traceID)
	}()
	select {
	case err := <-dupDone:
		if err != nil {
			t.Fatalf("duplicate HandleTrace() error = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("duplicate delivery blocked instead of being acknowledged")
	}
	running := findParseJobForTrace(t, st, "running", traceID)
	if running.Attempts != 1 {
		t.Fatalf("running attempts = %d, want 1 while only the first delivery owns the row", running.Attempts)
	}

	close(blocking.release)
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("first HandleTrace() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first delivery did not finish after release")
	}
	parsed := parseJobForTrace(t, st, traceID)
	if parsed.Status != "parsed" || parsed.Attempts != 1 {
		t.Fatalf("job after both deliveries = %+v, want parsed on attempts=1", parsed)
	}
}

// A row left in running with its attempt budget already spent (the process died
// after StartParseJob) must be failed on the next delivery instead of being
// parsed again.
func TestHandleTraceFailsJobWhoseAttemptsAreAlreadyExhausted(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	settings := settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.ParseMaxAttempts = 2
	})
	queued, err := st.GetParseJobByTraceID(traceID)
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	// Simulate two deliveries that started and crashed before settling.
	if _, err := st.StartParseJob(queued.ID); err != nil {
		t.Fatalf("StartParseJob(1) error = %v", err)
	}
	if _, err := st.StartParseJob(queued.ID); err != nil {
		t.Fatalf("StartParseJob(2) error = %v", err)
	}

	parser := NewParser(st, Options{Settings: settings})
	if err := parser.HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v, want nil", err)
	}
	job := parseJobForTrace(t, st, traceID)
	if job.Status != "failed" || job.Attempts != 2 || job.LastError == "" {
		t.Fatalf("job = %+v, want failed at attempts=2 with an error", job)
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("an exhausted job was parsed instead of failed")
	}
	if events := systemEventsForTrace(t, st, traceID); len(events) == 0 {
		t.Fatal("no system event recorded for the exhausted job")
	}
}

// A parse failure with attempts left requeues the ledger row and asks the queue
// for a delayed redelivery; reaching the cap records a failed terminal row and
// acknowledges the message.
func TestHandleTraceRetriesThenFailsAtAttemptsCap(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTraceAt(t, st, dir, "retry-trace", "req-retry", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	cassettePath := filepath.Join(dir, "retry-trace.http")
	if err := os.WriteFile(cassettePath, []byte("corrupt cassette"), 0o644); err != nil {
		t.Fatalf("corrupt cassette: %v", err)
	}
	if err := st.EnqueueParseJobInLane(traceID, store.ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobInLane() error = %v", err)
	}
	settings := settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.ParseMaxAttempts = 3
	})
	parser := NewParser(st, Options{Settings: settings})
	ctx := context.Background()

	for attempt := 1; attempt <= 3; attempt++ {
		handleErr := parser.HandleTrace(ctx, traceID)
		job := parseJobForTrace(t, st, traceID)
		if attempt < 3 {
			requireRetryAfter(t, handleErr, parseRetryDelay)
			if job.Status != "queued" || job.Attempts != attempt || job.LastError == "" {
				t.Fatalf("job after attempt %d = %+v, want queued on attempts=%d with an error", attempt, job, attempt)
			}
			continue
		}
		if handleErr != nil {
			t.Fatalf("HandleTrace() error = %v, want nil once the cap is reached", handleErr)
		}
		if job.Status != "failed" || job.Attempts != 3 || job.LastError == "" {
			t.Fatalf("job after final attempt = %+v, want failed on attempts=3", job)
		}
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("a trace that never parsed reported an observation")
	}
	if events := systemEventsForTrace(t, st, traceID); len(events) == 0 {
		t.Fatal("no system event recorded for the exhausted job")
	}

	// Once failed the row is terminal: a redelivered message is acknowledged and
	// does not consume another attempt.
	if err := parser.HandleTrace(ctx, traceID); err != nil {
		t.Fatalf("HandleTrace() on a failed row error = %v, want nil", err)
	}
	if after := parseJobForTrace(t, st, traceID); after.Status != "failed" || after.Attempts != 3 {
		t.Fatalf("job after terminal redelivery = %+v, want failed on attempts=3", after)
	}
}

// A shutdown mid-parse must release the running row without counting the
// attempt and return the context error so the queue leaves the message
// unacknowledged for redelivery.
func TestHandleTraceReleasesInterruptedAttemptOnCancellation(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedEntryTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	blocking := newBlockingParser(nil)
	parser := NewParser(st, blockingParserOptions(blocking, nil))
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- parser.HandleTrace(ctx, traceID)
	}()
	waitForParserEntry(t, blocking)
	cancel()

	select {
	case handleErr := <-done:
		if !errors.Is(handleErr, context.Canceled) {
			t.Fatalf("HandleTrace() error = %v, want context.Canceled", handleErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("HandleTrace() did not return after cancellation")
	}
	job := parseJobForTrace(t, st, traceID)
	if job.Status != "queued" || job.Attempts != 0 {
		t.Fatalf("job after interruption = %+v, want queued with the attempt un-counted", job)
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("an interrupted parse committed an observation")
	}
}

// A delivery that arrives after shutdown has already begun must not touch the
// ledger row and must return the context error so the broker keeps it.
func TestHandleTraceLeavesRowUntouchedWhenAlreadyCancelled(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := NewParser(st, Options{}).HandleTrace(ctx, traceID); !errors.Is(err, context.Canceled) {
		t.Fatalf("HandleTrace() error = %v, want context.Canceled", err)
	}
	job := parseJobForTrace(t, st, traceID)
	if job.Status != "queued" || job.Attempts != 0 {
		t.Fatalf("job after cancelled delivery = %+v, want queued with no attempt", job)
	}
}

// A failure that reaches a row someone else already settled (a re-enqueue or a
// newer delivery owns it) is stale: the handler acknowledges it instead of
// overwriting the newer state or asking for a redelivery.
func TestHandleTraceAcknowledgesStaleFailure(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedEntryTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	blocking := newBlockingParser(errors.New("parse boom"))
	parser := NewParser(st, blockingParserOptions(blocking, nil))

	done := make(chan error, 1)
	go func() {
		done <- parser.HandleTrace(context.Background(), traceID)
	}()
	waitForParserEntry(t, blocking)
	running := findParseJobForTrace(t, st, "running", traceID)
	// Another actor settles the row while this delivery is still parsing.
	if err := st.MarkParseJobDone(running.ID, running.Attempts); err != nil {
		t.Fatalf("MarkParseJobDone() error = %v", err)
	}
	close(blocking.release)

	select {
	case handleErr := <-done:
		if handleErr != nil {
			t.Fatalf("HandleTrace() error = %v, want nil for a stale failure", handleErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("HandleTrace() did not finish")
	}
	job := parseJobForTrace(t, st, traceID)
	if job.Status != "parsed" || job.Attempts != 1 || job.LastError != "" {
		t.Fatalf("job after stale failure = %+v, want the settled parsed row untouched", job)
	}
}

func requireRetryAfter(t *testing.T, err error, want time.Duration) {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want a retryable queue failure")
	}
	delay, ok := queue.RetryDelay(err)
	if !ok {
		t.Fatalf("error %v is not a queue retry", err)
	}
	if delay != want {
		t.Fatalf("retry delay = %v, want %v", delay, want)
	}
}

func systemEventsForTrace(t *testing.T, st *store.Store, traceID string) []store.SystemEvent {
	t.Helper()
	page, err := st.ListSystemEvents(store.SystemEventFilter{Page: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	var out []store.SystemEvent
	for _, event := range page.Items {
		if event.TraceID == traceID {
			out = append(out, event)
		}
	}
	return out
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
