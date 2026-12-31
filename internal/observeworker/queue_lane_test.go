package observeworker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// The historical sweep is a continuous background planner, not a one-shot
// request: it walks backwards through recorded_at one chunk at a time and stops
// when it reaches the oldest trace. The cursor is what makes it terminate,
// because a trace that declares no working directory never gets a project row
// and would otherwise be queued on every pass. The parser is the consumer of
// whatever the planner enqueues, so the tests drive the same
// plan -> drain -> plan cycle the queue runner performs.

func settingsFor(t *testing.T, mutate func(*store.AnalysisQueueSettings)) *RuntimeSettings {
	t.Helper()
	policy := store.DefaultAnalysisQueueSettings()
	policy.BackfillBatchSize = 5
	policy.BackfillChunkSize = 1
	policy.BackfillLowWatermark = 1
	if mutate != nil {
		mutate(&policy)
	}
	return NewRuntimeSettings(policy)
}

// newBackfillRig couples the planner and the parser through one settings holder
// so tests that change parse_max_attempts or the sweep scope apply to both.
func newBackfillRig(t *testing.T, st *store.Store, mutate func(*store.AnalysisQueueSettings)) (*BackfillPlanner, *Parser) {
	t.Helper()
	settings := settingsFor(t, mutate)
	return NewBackfillPlanner(st, settings), NewParser(st, Options{Settings: settings})
}

// drainParseLane processes every ledger row currently waiting in one lane, as a
// queue consumer would deliver them. It returns the handler errors so a test can
// assert the retry semantics of a failed parse.
func drainParseLane(t *testing.T, st *store.Store, parser *Parser, lane string) []error {
	t.Helper()
	ctx := context.Background()
	var errs []error
	for _, status := range []string{"queued", "running"} {
		jobs, err := st.ListParseJobs(status, 100)
		if err != nil {
			t.Fatalf("ListParseJobs(%s) error = %v", status, err)
		}
		for _, job := range jobs {
			if store.ParseJobLane(job.Priority) != lane {
				continue
			}
			errs = append(errs, parser.HandleTrace(ctx, job.TraceID))
		}
	}
	return errs
}

// backfillPass mirrors one pass of the old combined worker: drain what the
// previous planner pass queued, then plan the next chunk.
func backfillPass(t *testing.T, st *store.Store, planner *BackfillPlanner, parser *Parser) []error {
	t.Helper()
	errs := drainParseLane(t, st, parser, store.ParsePriorityBackfill)
	planner.PlanOnce(context.Background())
	return errs
}

func allLanesPass(t *testing.T, st *store.Store, planner *BackfillPlanner, parser *Parser) []error {
	t.Helper()
	errs := drainParseLane(t, st, parser, store.ParsePriorityFresh)
	errs = append(errs, drainParseLane(t, st, parser, store.ParsePriorityBackfill)...)
	planner.PlanOnce(context.Background())
	return errs
}

// A disabled backfill gate leaves history untouched: the planner queues
// nothing, and enabling the gate resumes the walk.
func TestBackfillPlannerPausesTheBackfillLane(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	writeIndexedResponseTraceAt(t, st, dir, "paused", "req-paused", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	ctx := context.Background()

	paused := NewBackfillPlanner(st, settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.BackfillEnabled = false
	}))
	paused.PlanOnce(ctx)
	queued, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queued != 0 {
		t.Fatalf("backfill queued = %d while paused, want 0", queued)
	}

	resumed := NewBackfillPlanner(st, settingsFor(t, nil))
	resumed.PlanOnce(ctx)
	queued, err = st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queued != 1 {
		t.Fatalf("backfill queued = %d after resuming, want the chunk queued", queued)
	}
}

// Run plans immediately and then stops promptly when the context is cancelled.
func TestBackfillPlannerRunPlansImmediatelyAndStopsOnCancel(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	writeIndexedResponseTraceAt(t, st, dir, "run-immediate", "req-run-immediate", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	planner := NewBackfillPlanner(st, settingsFor(t, nil))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		planner.Run(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		queued, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
		if err != nil {
			cancel()
			t.Fatalf("CountParseJobs() error = %v", err)
		}
		if queued == 1 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("Run did not plan a chunk immediately")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
}

func TestBackfillSweepWalksBackwardsAndCompletes(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	older := writeIndexedResponseTraceAt(t, st, dir, "older", "req-older", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "deepseek-harness")
	newer := writeIndexedResponseTraceAt(t, st, dir, "newer", "req-newer", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")

	planner, parser := newBackfillRig(t, st, nil)
	ctx := context.Background()

	// Pass 1 queues the newest un-attributed trace. The cursor is a terminal
	// watermark, so it does not move until that trace has actually been parsed.
	backfillPass(t, st, planner, parser)
	state := st.LoadBackfillState(ctx)
	if !state.CompletedAt.IsZero() {
		t.Fatalf("state = %+v, want the sweep unfinished after one chunk", state)
	}
	if !state.ProjectThrough.IsZero() {
		t.Fatalf("cursor = %s, want no watermark before the queued trace settled", state.ProjectThrough)
	}

	// Pass 2 parses the queued trace, moves the watermark over it, and queues
	// the older one.
	backfillPass(t, st, planner, parser)
	state = st.LoadBackfillState(ctx)
	if !state.CompletedAt.IsZero() {
		t.Fatalf("state = %+v, want the sweep unfinished while the older trace is queued", state)
	}
	if !state.ProjectThrough.Equal(time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("cursor = %s, want the newest settled trace's time", state.ProjectThrough)
	}

	// Pass 3 parses the older trace, settles it, and finishes the sweep.
	backfillPass(t, st, planner, parser)
	state = st.LoadBackfillState(ctx)
	if !state.ProjectThrough.Equal(time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("cursor = %s, want the older settled trace's time", state.ProjectThrough)
	}
	if state.CompletedAt.IsZero() {
		t.Fatalf("state = %+v, want the sweep complete", state)
	}
	for _, traceID := range []string{older, newer} {
		if _, err := st.GetObservationSummary(traceID); err != nil {
			t.Fatalf("trace %s was never parsed: %v", traceID, err)
		}
	}

	// A completed sweep stays quiet: the same traces declare nothing, so a
	// selector without the cursor would queue them again forever.
	queuedBefore, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	backfillPass(t, st, planner, parser)
	queuedAfter, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queuedAfter != queuedBefore {
		t.Fatalf("backfill queued %d -> %d after completion, want no new work", queuedBefore, queuedAfter)
	}
}

// The parser handles both lanes through the same ledger row; a fresh delivery
// and a historical re-delivery both settle their own row.
func TestParserProcessesFreshAndBackfillJobs(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	fresh := writeIndexedResponseTraceAt(t, st, dir, "fresh", "req-fresh", time.Date(2026, 5, 13, 11, 0, 0, 0, time.UTC), "")
	historical := writeIndexedResponseTraceAt(t, st, dir, "historical", "req-historical", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "")
	if err := st.EnqueueParseJob(fresh); err != nil {
		t.Fatalf("enqueue fresh: %v", err)
	}
	if err := st.EnqueueParseJobInLane(historical, store.ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	parser := NewParser(st, Options{})
	ctx := context.Background()
	for _, traceID := range []string{fresh, historical} {
		if err := parser.HandleTrace(ctx, traceID); err != nil {
			t.Fatalf("HandleTrace(%s) error = %v", traceID, err)
		}
	}

	for _, traceID := range []string{fresh, historical} {
		if _, err := st.GetObservationSummary(traceID); err != nil {
			t.Fatalf("trace %s was not parsed: %v", traceID, err)
		}
	}
}

// A burst can record several requests in the same microsecond. A timestamp-only
// cursor would jump past the ones that did not fit in a chunk, and they would
// never be swept.
func TestBackfillSweepKeepsTracesThatShareATimestamp(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	same := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
	first := writeIndexedResponseTraceAt(t, st, dir, "burst-a", "req-burst-a", same, "deepseek-harness")
	second := writeIndexedResponseTraceAt(t, st, dir, "burst-b", "req-burst-b", same, "deepseek-harness")

	planner, parser := newBackfillRig(t, st, nil)
	for pass := 0; pass < 4; pass++ {
		backfillPass(t, st, planner, parser)
	}
	state := st.LoadBackfillState(context.Background())
	if state.CompletedAt.IsZero() {
		t.Fatalf("state = %+v, want the sweep to finish", state)
	}
	for _, traceID := range []string{first, second} {
		if _, err := st.GetObservationSummary(traceID); err != nil {
			t.Fatalf("trace %s was skipped by the sweep: %v", traceID, err)
		}
	}
}

// watermark=1 means "only top the lane up when it is empty". A disabled gate
// would queue another chunk on every planner pass.
func TestBackfillWatermarkOneWaitsForAnEmptyLane(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	writeIndexedResponseTraceAt(t, st, dir, "a", "req-a", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "deepseek-harness")
	writeIndexedResponseTraceAt(t, st, dir, "b", "req-b", time.Date(2026, 5, 13, 9, 30, 0, 0, time.UTC), "deepseek-harness")
	planner := NewBackfillPlanner(st, settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.BackfillLowWatermark = 1
	}))
	ctx := context.Background()

	planner.PlanOnce(ctx)
	first, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	planner.PlanOnce(ctx)
	second, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if first != 1 || second != 1 {
		t.Fatalf("queued %d then %d, want the planner to wait while the lane is not empty", first, second)
	}
}

// The sweep defaults to the harnesses that can declare a working directory:
// re-parsing every plain SDK call to discover it declares nothing was 90% of the
// IO on the reference deployment.
func TestBackfillSweepScopeFiltersToDeclaringHarnesses(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	declarer := writeIndexedResponseTraceAt(t, st, dir, "dsh", "req-dsh", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	sdk := writeIndexedResponseTraceAt(t, st, dir, "sdk", "req-sdk", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "")

	planner, parser := newBackfillRig(t, st, nil)
	// Pass one plans the chunk, pass two drains it; the planner runs after the
	// consumer, so a queued chunk is always processed on the following pass.
	backfillPass(t, st, planner, parser)
	queued, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queued != 1 {
		t.Fatalf("backfill queued = %d, want only the declaring harness", queued)
	}
	backfillPass(t, st, planner, parser)
	// The SDK trace must not be swept in declarers scope, but the schema still
	// parses it on the fresh lane when it is recorded.
	if _, err := st.GetObservationSummary(sdk); err == nil {
		t.Fatal("the SDK trace was swept under the declarers scope")
	}
	if _, err := st.GetObservationSummary(declarer); err != nil {
		t.Fatalf("the declaring trace was not swept: %v", err)
	}

	// `all` is the escape hatch for a client the classifier does not know yet.
	if err := st.ResetBackfillState(context.Background()); err != nil {
		t.Fatalf("ResetBackfillState() error = %v", err)
	}
	if err := st.EnqueueParseJobInLane(declarer, store.ParsePriorityFresh); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	allPlanner, allParser := newBackfillRig(t, st, func(policy *store.AnalysisQueueSettings) {
		policy.BackfillScope = store.BackfillScopeAll
	})
	for pass := 0; pass < 3; pass++ {
		allLanesPass(t, st, allPlanner, allParser)
	}
	if _, err := st.GetObservationSummary(sdk); err != nil {
		t.Fatalf("the SDK trace was not swept under the all scope: %v", err)
	}
}

// A parse that fails after the trace was queued must not let the terminal
// watermark pass it: the trace stays in front of the cursor, the next delivery
// retries it under parse_max_attempts, and only a settled job (parsed, or failed
// at the cap) lets the sweep move on.
func TestBackfillRetriesAFailedTraceBeforeAdvancingTheCursor(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	recordedAt := time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)
	traceID := writeIndexedResponseTraceAt(t, st, dir, "retry-trace", "req-retry", recordedAt, "deepseek-harness")
	cassettePath := filepath.Join(dir, "retry-trace.http")
	original, err := os.ReadFile(cassettePath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if err := os.WriteFile(cassettePath, []byte("corrupt cassette"), 0o644); err != nil {
		t.Fatalf("corrupt cassette: %v", err)
	}

	planner, parser := newBackfillRig(t, st, func(policy *store.AnalysisQueueSettings) {
		policy.ParseMaxAttempts = 3
		// Keep the planner running while one job is still in flight so the test
		// covers the "queued trace blocks the watermark" path.
		policy.BackfillLowWatermark = 2
	})
	ctx := context.Background()

	// Pass 1 queues the trace; the cursor must not move before it is settled.
	backfillPass(t, st, planner, parser)
	state := st.LoadBackfillState(ctx)
	if !state.CompletedAt.IsZero() || !state.ProjectThrough.IsZero() {
		t.Fatalf("state after enqueue = %+v, want an unadvanced watermark", state)
	}
	job := parseJobForTrace(t, st, traceID)
	if job.Status != "queued" || job.Attempts != 0 {
		t.Fatalf("job after enqueue = %+v, want queued with no attempt yet", job)
	}

	// Pass 2 starts the job; the parse fails and the handler requeues it. The
	// planner sees a queued (in-flight) trace and must leave the watermark in
	// front of it and not declare the sweep complete.
	errs := backfillPass(t, st, planner, parser)
	if len(errs) != 1 {
		t.Fatalf("pass 2 handler calls = %d, want 1", len(errs))
	}
	requireRetryAfter(t, errs[0], parseRetryDelay)
	state = st.LoadBackfillState(ctx)
	if !state.CompletedAt.IsZero() || !state.ProjectThrough.IsZero() {
		t.Fatalf("state after a failed attempt = %+v, want the watermark held before the in-flight trace", state)
	}
	job = parseJobForTrace(t, st, traceID)
	if job.Status != "queued" || job.Attempts != 1 {
		t.Fatalf("job after failed attempt = %+v, want queued for retry with attempts=1", job)
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("the failed trace was reported as parsed")
	}

	// Repair the cassette: the next delivery retries the same trace, parses it,
	// and only then settles the watermark.
	if err := os.WriteFile(cassettePath, original, 0o644); err != nil {
		t.Fatalf("restore cassette: %v", err)
	}
	errs = backfillPass(t, st, planner, parser)
	if len(errs) != 1 || errs[0] != nil {
		t.Fatalf("pass 3 handler errors = %v, want one successful parse", errs)
	}
	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("the retry did not parse the trace: %v", err)
	}
	job = parseJobForTrace(t, st, traceID)
	if job.Status != "parsed" || job.Attempts != 2 {
		t.Fatalf("job after retry = %+v, want parsed on attempts=2", job)
	}
	state = st.LoadBackfillState(ctx)
	if state.CompletedAt.IsZero() {
		t.Fatalf("state after retry = %+v, want the sweep complete", state)
	}
	if !state.ProjectThrough.Equal(recordedAt) {
		t.Fatalf("cursor = %s, want %s after the trace settled", state.ProjectThrough, recordedAt)
	}
}

// When every attempt fails, the trace becomes explicitly failed (with its last
// error) and the watermark may pass it. After that the sweep terminates and
// does not re-enqueue the trace forever.
func TestBackfillExhaustsAttemptsAndRecordsFailedTerminal(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	recordedAt := time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)
	traceID := writeIndexedResponseTraceAt(t, st, dir, "failed-trace", "req-failed", recordedAt, "deepseek-harness")
	cassettePath := filepath.Join(dir, "failed-trace.http")
	if err := os.WriteFile(cassettePath, []byte("corrupt cassette"), 0o644); err != nil {
		t.Fatalf("corrupt cassette: %v", err)
	}

	planner, parser := newBackfillRig(t, st, func(policy *store.AnalysisQueueSettings) {
		policy.ParseMaxAttempts = 2
		policy.BackfillLowWatermark = 2
	})
	ctx := context.Background()

	backfillPass(t, st, planner, parser) // pass 1: enqueue
	// pass 2: attempt 1 fails -> requeued
	if errs := backfillPass(t, st, planner, parser); len(errs) != 1 || errs[0] == nil {
		t.Fatalf("pass 2 handler errors = %v, want one retryable failure", errs)
	}
	// pass 3: attempt 2 fails -> failed at the cap
	if errs := backfillPass(t, st, planner, parser); len(errs) != 1 || errs[0] != nil {
		t.Fatalf("pass 3 handler errors = %v, want the terminal failure acknowledged", errs)
	}
	job := parseJobForTrace(t, st, traceID)
	if job.Status != "failed" || job.Attempts != 2 || job.LastError == "" {
		t.Fatalf("job after exhausting attempts = %+v, want failed with attempts=2 and an error", job)
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("the exhausted trace was reported as parsed")
	}
	state := st.LoadBackfillState(ctx)
	if state.CompletedAt.IsZero() {
		t.Fatalf("state = %+v, want the sweep to move past the explicitly failed trace", state)
	}
	if !state.ProjectThrough.Equal(recordedAt) {
		t.Fatalf("cursor = %s, want %s", state.ProjectThrough, recordedAt)
	}

	// A settled failed trace is not retried in a loop.
	backfillPass(t, st, planner, parser)
	backfillPass(t, st, planner, parser)
	after := parseJobForTrace(t, st, traceID)
	if after.Status != "failed" || after.Attempts != 2 {
		t.Fatalf("job after completion = %+v, want the failed terminal state unchanged", after)
	}
}

// The sweep cursor belongs to one scope. Switching from declarers to all
// restarts the generation and covers traces the old scope excluded; switching
// back to declarers restarts again under the narrower scope without touching
// the SDK trace.
func TestBackfillScopeSwitchRestartsTheSweep(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	declarer := writeIndexedResponseTraceAt(t, st, dir, "scope-dsh", "req-scope-dsh", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	sdk := writeIndexedResponseTraceAt(t, st, dir, "scope-sdk", "req-scope-sdk", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "")
	settings := settingsFor(t, nil)
	planner := NewBackfillPlanner(st, settings)
	parser := NewParser(st, Options{Settings: settings})
	ctx := context.Background()
	runUntilComplete := func(label string) store.BackfillCursor {
		t.Helper()
		for pass := 0; pass < 10; pass++ {
			backfillPass(t, st, planner, parser)
			state := st.LoadBackfillState(ctx)
			if !state.CompletedAt.IsZero() {
				return state
			}
		}
		t.Fatalf("%s sweep did not complete; last state = %+v", label, st.LoadBackfillState(ctx))
		return store.BackfillCursor{}
	}

	state := runUntilComplete("declarers")
	if state.Scope != store.BackfillScopeDeclarers {
		t.Fatalf("scope = %q, want declarers", state.Scope)
	}
	if _, err := st.GetObservationSummary(declarer); err != nil {
		t.Fatalf("the declarer trace was not swept under declarers: %v", err)
	}
	if _, err := st.GetObservationSummary(sdk); err == nil {
		t.Fatal("the SDK trace was swept while the scope was declarers")
	}

	// A scope change through the settings holder (the PATCH publishes the same
	// value) must invalidate the completed cursor instead of resuming it.
	all := settings.Get()
	all.BackfillScope = store.BackfillScopeAll
	settings.Set(all)
	state = runUntilComplete("all")
	if state.Scope != store.BackfillScopeAll {
		t.Fatalf("scope = %q, want all", state.Scope)
	}
	if _, err := st.GetObservationSummary(sdk); err != nil {
		t.Fatalf("the all-scope sweep did not cover the SDK trace: %v", err)
	}

	// Switching back to declarers resets the sweep again. The SDK trace is now
	// out of scope, so its parse job must stay untouched while the declarer is
	// walked under the narrower scope.
	sdkBefore := parseJobForTrace(t, st, sdk)
	declarers := settings.Get()
	declarers.BackfillScope = store.BackfillScopeDeclarers
	settings.Set(declarers)
	state = runUntilComplete("declarers again")
	if state.Scope != store.BackfillScopeDeclarers {
		t.Fatalf("scope = %q, want declarers after switching back", state.Scope)
	}
	sdkAfter := parseJobForTrace(t, st, sdk)
	if !sdkAfter.UpdatedAt.Equal(sdkBefore.UpdatedAt) || sdkAfter.Attempts != sdkBefore.Attempts {
		t.Fatalf("SDK parse job changed under the declarers scope: before=%+v after=%+v", sdkBefore, sdkAfter)
	}
}

func parseJobForTrace(t *testing.T, st *store.Store, traceID string) store.ParseJobRecord {
	t.Helper()
	for _, status := range []string{"queued", "running", "parsed", "degraded", "failed"} {
		jobs, err := st.ListParseJobs(status, 50)
		if err != nil {
			t.Fatalf("ListParseJobs(%s) error = %v", status, err)
		}
		for _, job := range jobs {
			if job.TraceID == traceID {
				return job
			}
		}
	}
	t.Fatalf("no parse job found for trace %s", traceID)
	return store.ParseJobRecord{}
}

// A cursor written by the old "advance on enqueue" sweep has no generation or
// scope markers and cannot prove it did not skip failed/in-flight traces. On
// upgrade the planner invalidates it once and re-sweeps history instead of
// trusting either a completed marker or an old watermark.
func TestBackfillInvalidatesLegacyBackfillStateOnUpgrade(t *testing.T) {
	ctx := context.Background()

	t.Run("completed legacy cursor is cleared and history is swept again", func(t *testing.T) {
		dir := t.TempDir()
		st, err := newTestStore(dir)
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		defer st.Close()

		recordedAt := time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)
		traceID := writeIndexedResponseTraceAt(t, st, dir, "legacy-completed", "req-legacy-completed", recordedAt, "deepseek-harness")
		legacy := store.BackfillCursor{
			ProjectThrough:      recordedAt,
			ProjectThroughTrace: traceID,
			CompletedAt:         time.Date(2026, 5, 13, 11, 0, 0, 0, time.UTC),
		}
		if err := st.SaveBackfillState(ctx, legacy); err != nil {
			t.Fatalf("SaveBackfillState() error = %v", err)
		}
		if !st.LoadBackfillState(ctx).IsLegacy() {
			t.Fatal("saved old-shape cursor is not detected as legacy")
		}

		planner, parser := newBackfillRig(t, st, nil)
		backfillPass(t, st, planner, parser)
		state := st.LoadBackfillState(ctx)
		if !state.CompletedAt.IsZero() {
			t.Fatalf("state after upgrade pass = %+v, want the legacy CompletedAt cleared", state)
		}
		if state.Scope != store.BackfillScopeDeclarers || state.GenerationStartedAt.IsZero() {
			t.Fatalf("state after upgrade pass = %+v, want a new generation with scope", state)
		}
		if job := parseJobForTrace(t, st, traceID); job.Status != "queued" {
			t.Fatalf("job after upgrade pass = %+v, want the previously skipped trace queued", job)
		}

		for pass := 0; pass < 6; pass++ {
			backfillPass(t, st, planner, parser)
			if !st.LoadBackfillState(ctx).CompletedAt.IsZero() {
				break
			}
		}
		if _, err := st.GetObservationSummary(traceID); err != nil {
			t.Fatalf("the trace was not re-swept after the legacy cursor was invalidated: %v", err)
		}
		if state := st.LoadBackfillState(ctx); state.CompletedAt.IsZero() {
			t.Fatalf("state = %+v, want the upgraded sweep complete", state)
		}
	})

	t.Run("in-progress legacy cursor no longer hides traces newer than it", func(t *testing.T) {
		dir := t.TempDir()
		st, err := newTestStore(dir)
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		defer st.Close()

		// The old cursor sits at 09:00; this trace is newer than that cursor and
		// would have been skipped forever by the old sweep.
		cursorAt := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
		recordedAt := time.Date(2026, 5, 13, 9, 30, 0, 0, time.UTC)
		traceID := writeIndexedResponseTraceAt(t, st, dir, "legacy-in-progress", "req-legacy-in-progress", recordedAt, "deepseek-harness")
		if err := st.SaveBackfillState(ctx, store.BackfillCursor{
			ProjectThrough:      cursorAt,
			ProjectThroughTrace: "older-trace",
		}); err != nil {
			t.Fatalf("SaveBackfillState() error = %v", err)
		}
		if !st.LoadBackfillState(ctx).IsLegacy() {
			t.Fatal("saved old-shape cursor is not detected as legacy")
		}

		planner, parser := newBackfillRig(t, st, nil)
		backfillPass(t, st, planner, parser)
		state := st.LoadBackfillState(ctx)
		if state.ProjectThrough.Equal(cursorAt) || state.ProjectThrough.After(cursorAt) {
			t.Fatalf("state after upgrade pass = %+v, want the legacy watermark discarded", state)
		}
		if job := parseJobForTrace(t, st, traceID); job.Status != "queued" {
			t.Fatalf("job after upgrade pass = %+v, want the trace newer than the old cursor queued", job)
		}
		for pass := 0; pass < 6; pass++ {
			backfillPass(t, st, planner, parser)
			if !st.LoadBackfillState(ctx).CompletedAt.IsZero() {
				break
			}
		}
		if _, err := st.GetObservationSummary(traceID); err != nil {
			t.Fatalf("the trace newer than the legacy cursor was not swept: %v", err)
		}
	})
}

// The planner holds LockBackfillState across its load -> sweep -> save cycle, so
// a reset cannot interleave and be overwritten by a pass that loaded the old
// cursor.
func TestBackfillPlannerWaitsForBackfillStateLock(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTraceAt(t, st, dir, "locked-planner", "req-locked-planner", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	planner := NewBackfillPlanner(st, settingsFor(t, nil))
	ctx := context.Background()

	unlock := st.LockBackfillState()
	done := make(chan struct{})
	go func() {
		defer close(done)
		planner.PlanOnce(ctx)
	}()
	select {
	case <-done:
		unlock()
		t.Fatal("planner completed its pass while the backfill state lock was held")
	case <-time.After(100 * time.Millisecond):
	}
	if state := st.LoadBackfillState(ctx); !state.ProjectThrough.IsZero() || state.Scope != "" || !state.GenerationStartedAt.IsZero() {
		unlock()
		t.Fatalf("state changed while the planner should be waiting on the lock: %+v", state)
	}
	if queued, err := st.CountParseJobs("queued", store.ParsePriorityBackfill); err != nil || queued != 0 {
		unlock()
		t.Fatalf("backfill queued = %d, %v while locked, want 0", queued, err)
	}
	unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("planner did not finish after the backfill state lock was released")
	}
	if job := parseJobForTrace(t, st, traceID); job.Status != "queued" {
		t.Fatalf("job after planner ran = %+v, want the trace queued", job)
	}
}
