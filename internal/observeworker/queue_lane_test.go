package observeworker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// The historical lane is a continuous background sweep, not a one-shot request:
// it walks backwards through recorded_at one chunk at a time and stops when it
// reaches the oldest trace. The cursor is what makes it terminate, because a
// trace that declares no working directory never gets a project row and would
// otherwise be queued on every pass.

func settingsFor(t *testing.T, mutate func(*store.AnalysisQueueSettings)) *RuntimeSettings {
	t.Helper()
	policy := store.DefaultAnalysisQueueSettings()
	policy.ParseBatchSize = 5
	policy.BackfillBatchSize = 5
	policy.BackfillChunkSize = 1
	policy.BackfillLowWatermark = 1
	if mutate != nil {
		mutate(&policy)
	}
	return NewRuntimeSettings(policy)
}

func TestWorkerPausesTheBackfillLane(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJobInLane(traceID, store.ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	worker := New(st, Options{Settings: settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.BackfillEnabled = false
	})})
	worker.RunOnce(context.Background())

	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("the trace was parsed while the historical lane was paused")
	}
	queued, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queued != 1 {
		t.Fatalf("backfill queued = %d, want the job left in place", queued)
	}
}

func TestWorkerBackfillSweepWalksBackwardsAndCompletes(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	older := writeIndexedResponseTraceAt(t, st, dir, "older", "req-older", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "deepseek-harness")
	newer := writeIndexedResponseTraceAt(t, st, dir, "newer", "req-newer", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")

	worker := New(st, Options{Settings: settingsFor(t, nil)})
	ctx := context.Background()

	// Pass 1 queues the newest un-attributed trace. The cursor is a terminal
	// watermark, so it does not move until that trace has actually been parsed.
	worker.RunOnce(ctx)
	state := st.LoadBackfillState(ctx)
	if !state.CompletedAt.IsZero() {
		t.Fatalf("state = %+v, want the sweep unfinished after one chunk", state)
	}
	if !state.ProjectThrough.IsZero() {
		t.Fatalf("cursor = %s, want no watermark before the queued trace settled", state.ProjectThrough)
	}

	// Pass 2 parses the queued trace, moves the watermark over it, and queues
	// the older one.
	worker.RunOnce(ctx)
	state = st.LoadBackfillState(ctx)
	if !state.CompletedAt.IsZero() {
		t.Fatalf("state = %+v, want the sweep unfinished while the older trace is queued", state)
	}
	if !state.ProjectThrough.Equal(time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("cursor = %s, want the newest settled trace's time", state.ProjectThrough)
	}

	// Pass 3 parses the older trace, settles it, and finishes the sweep.
	worker.RunOnce(ctx)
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
	worker.RunOnce(ctx)
	queuedAfter, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queuedAfter != queuedBefore {
		t.Fatalf("backfill queued %d -> %d after completion, want no new work", queuedBefore, queuedAfter)
	}
}

func TestWorkerProcessesFreshAndBackfillInOnePass(t *testing.T) {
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
	worker := New(st, Options{Settings: settingsFor(t, nil)})
	worker.RunOnce(context.Background())

	for _, traceID := range []string{fresh, historical} {
		if _, err := st.GetObservationSummary(traceID); err != nil {
			t.Fatalf("trace %s was not parsed: %v", traceID, err)
		}
	}
}

// A burst can record several requests in the same microsecond. A timestamp-only
// cursor would jump past the ones that did not fit in a chunk, and they would
// never be swept.
func TestWorkerBackfillSweepKeepsTracesThatShareATimestamp(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	same := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
	first := writeIndexedResponseTraceAt(t, st, dir, "burst-a", "req-burst-a", same, "deepseek-harness")
	second := writeIndexedResponseTraceAt(t, st, dir, "burst-b", "req-burst-b", same, "deepseek-harness")

	worker := New(st, Options{Settings: settingsFor(t, nil)})
	ctx := context.Background()
	for pass := 0; pass < 4; pass++ {
		worker.RunOnce(ctx)
	}
	state := st.LoadBackfillState(ctx)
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
func TestWorkerBackfillWatermarkZeroWaitsForAnEmptyLane(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	writeIndexedResponseTraceAt(t, st, dir, "a", "req-a", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "deepseek-harness")
	writeIndexedResponseTraceAt(t, st, dir, "b", "req-b", time.Date(2026, 5, 13, 9, 30, 0, 0, time.UTC), "deepseek-harness")
	worker := New(st, Options{Settings: settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.BackfillLowWatermark = 1
	})})
	ctx := context.Background()

	worker.planBackfill(ctx, worker.Settings().Get())
	first, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	worker.planBackfill(ctx, worker.Settings().Get())
	second, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if first != 1 || second != 1 {
		t.Fatalf("queued %d then %d, want the planner to wait while the lane is not empty", first, second)
	}
}

// A shutdown during a parse must not consume the trace's retry budget: three
// redeploys would otherwise bury a healthy trace as failed.
func TestWorkerReleasesInterruptedJobsOnShutdown(t *testing.T) {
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
	// Claim the job out of band so the worker sees a running job whose context is
	// already cancelled - the same shape as a shutdown landing mid-batch.
	jobs, err := st.ClaimParseJobs(1)
	if err != nil {
		t.Fatalf("ClaimParseJobs() error = %v", err)
	}
	worker := New(st, Options{Settings: settingsFor(t, nil)})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	worker.runLane(ctx, 1, func(int) ([]store.ParseJobRecord, error) { return jobs, nil }, worker.Settings().Get())

	queued, err := st.ListParseJobs("queued", 10)
	if err != nil {
		t.Fatalf("ListParseJobs() error = %v", err)
	}
	if len(queued) != 1 {
		t.Fatalf("queued = %+v, want the interrupted claim released", queued)
	}
	if queued[0].Attempts != 0 {
		t.Fatalf("attempts = %d, want the interrupted attempt un-counted", queued[0].Attempts)
	}
}

// The sweep defaults to the harnesses that can declare a working directory:
// re-parsing every plain SDK call to discover it declares nothing was 90% of the
// IO on the reference deployment.
func TestWorkerSweepScopeFiltersToDeclaringHarnesses(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	declarer := writeIndexedResponseTraceAt(t, st, dir, "dsh", "req-dsh", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	sdk := writeIndexedResponseTraceAt(t, st, dir, "sdk", "req-sdk", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "")

	worker := New(st, Options{Settings: settingsFor(t, nil)})
	// Pass one plans the chunk, pass two drains it; the planner runs after the
	// claim, so a queued chunk is always processed on the following pass.
	worker.RunOnce(context.Background())
	queued, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queued != 1 {
		t.Fatalf("backfill queued = %d, want only the declaring harness", queued)
	}
	worker.RunOnce(context.Background())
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
	allWorker := New(st, Options{Settings: settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.BackfillScope = store.BackfillScopeAll
	})})
	for pass := 0; pass < 3; pass++ {
		allWorker.RunOnce(context.Background())
	}
	if _, err := st.GetObservationSummary(sdk); err != nil {
		t.Fatalf("the SDK trace was not swept under the all scope: %v", err)
	}
}

// A parse that fails after the trace was queued must not let the terminal
// watermark pass it: the trace stays in front of the cursor, the next backfill
// pass retries it under parse_max_attempts, and only a settled job (parsed, or
// failed at the cap) lets the sweep move on.
func TestWorkerBackfillRetriesAFailedTraceBeforeAdvancingTheCursor(t *testing.T) {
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

	worker := New(st, Options{Settings: settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.ParseMaxAttempts = 3
		// Keep the planner running while one job is still in flight so the test
		// covers the "queued trace blocks the watermark" path.
		policy.BackfillLowWatermark = 2
	})})
	ctx := context.Background()

	// Pass 1 queues the trace; the cursor must not move before it is settled.
	worker.RunOnce(ctx)
	state := st.LoadBackfillState(ctx)
	if !state.CompletedAt.IsZero() || !state.ProjectThrough.IsZero() {
		t.Fatalf("state after enqueue = %+v, want an unadvanced watermark", state)
	}
	job := parseJobForTrace(t, st, traceID)
	if job.Status != "queued" || job.Attempts != 0 {
		t.Fatalf("job after enqueue = %+v, want queued with no attempt yet", job)
	}

	// Pass 2 claims the job; the parse fails and the worker requeues it. The
	// planner sees a queued (in-flight) trace and must leave the watermark in
	// front of it and not declare the sweep complete.
	worker.RunOnce(ctx)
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

	// Repair the cassette: the next backfill pass retries the same trace, parses
	// it, and only then settles the watermark.
	if err := os.WriteFile(cassettePath, original, 0o644); err != nil {
		t.Fatalf("restore cassette: %v", err)
	}
	worker.RunOnce(ctx)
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
func TestWorkerBackfillExhaustsAttemptsAndRecordsFailedTerminal(t *testing.T) {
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

	worker := New(st, Options{Settings: settingsFor(t, func(policy *store.AnalysisQueueSettings) {
		policy.ParseMaxAttempts = 2
		policy.BackfillLowWatermark = 2
	})})
	ctx := context.Background()

	worker.RunOnce(ctx) // enqueue
	worker.RunOnce(ctx) // attempt 1 fails -> requeued
	worker.RunOnce(ctx) // attempt 2 fails -> failed at the cap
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
	worker.RunOnce(ctx)
	worker.RunOnce(ctx)
	after := parseJobForTrace(t, st, traceID)
	if after.Status != "failed" || after.Attempts != 2 {
		t.Fatalf("job after completion = %+v, want the failed terminal state unchanged", after)
	}
}

// The sweep cursor belongs to one scope. Switching from declarers to all
// restarts the generation and covers traces the old scope excluded; switching
// back to declarers restarts again under the narrower scope without touching
// the SDK trace.
func TestWorkerScopeSwitchRestartsTheSweep(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	declarer := writeIndexedResponseTraceAt(t, st, dir, "scope-dsh", "req-scope-dsh", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	sdk := writeIndexedResponseTraceAt(t, st, dir, "scope-sdk", "req-scope-sdk", time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC), "")

	worker := New(st, Options{Settings: settingsFor(t, nil)})
	ctx := context.Background()
	runUntilComplete := func(label string) store.BackfillCursor {
		t.Helper()
		for pass := 0; pass < 10; pass++ {
			worker.RunOnce(ctx)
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
	all := worker.Settings().Get()
	all.BackfillScope = store.BackfillScopeAll
	worker.Settings().Set(all)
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
	declarers := worker.Settings().Get()
	declarers.BackfillScope = store.BackfillScopeDeclarers
	worker.Settings().Set(declarers)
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
func TestWorkerInvalidatesLegacyBackfillStateOnUpgrade(t *testing.T) {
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

		worker := New(st, Options{Settings: settingsFor(t, nil)})
		worker.RunOnce(ctx)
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
			worker.RunOnce(ctx)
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

		worker := New(st, Options{Settings: settingsFor(t, nil)})
		worker.RunOnce(ctx)
		state := st.LoadBackfillState(ctx)
		if state.ProjectThrough.Equal(cursorAt) || state.ProjectThrough.After(cursorAt) {
			t.Fatalf("state after upgrade pass = %+v, want the legacy watermark discarded", state)
		}
		if job := parseJobForTrace(t, st, traceID); job.Status != "queued" {
			t.Fatalf("job after upgrade pass = %+v, want the trace newer than the old cursor queued", job)
		}
		for pass := 0; pass < 6; pass++ {
			worker.RunOnce(ctx)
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
func TestWorkerBackfillPlannerWaitsForBackfillStateLock(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTraceAt(t, st, dir, "locked-planner", "req-locked-planner", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "deepseek-harness")
	worker := New(st, Options{Settings: settingsFor(t, nil)})
	ctx := context.Background()

	unlock := st.LockBackfillState()
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.RunOnce(ctx)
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
