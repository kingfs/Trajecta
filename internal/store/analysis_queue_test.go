package store

import (
	"encoding/json"
	"testing"
	"time"
)

// The queue has two lanes so a historical sweep of a hundred thousand traces
// cannot delay the trace the proxy recorded a second ago. These tests pin the
// isolation and the retry policy, which are the two properties the queue relies
// on.

func TestParseJobLanesAreRecordedSeparately(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJobInLane("backfill-1", ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	if err := st.EnqueueParseJobInLane("backfill-2", ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	if err := st.EnqueueParseJob("fresh-1"); err != nil {
		t.Fatalf("enqueue fresh: %v", err)
	}

	fresh, err := st.CountParseJobs("queued", ParsePriorityFresh)
	if err != nil {
		t.Fatalf("CountParseJobs(fresh) error = %v", err)
	}
	if fresh != 1 {
		t.Fatalf("fresh queued = %d, want only the fresh trace", fresh)
	}
	backfill, err := st.CountParseJobs("queued", ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs(backfill) error = %v", err)
	}
	if backfill != 2 {
		t.Fatalf("backfill queued = %d, want both historical traces", backfill)
	}
	for _, traceID := range []string{"backfill-1", "backfill-2", "fresh-1"} {
		job, err := st.GetParseJobByTraceID(traceID)
		if err != nil {
			t.Fatalf("GetParseJobByTraceID(%q) error = %v", traceID, err)
		}
		want := ParsePriorityBackfill
		if traceID == "fresh-1" {
			want = ParsePriorityFresh
		}
		if job.Priority != want {
			t.Fatalf("job %s priority = %q, want %q", traceID, job.Priority, want)
		}
	}
}

func TestEnqueuePromotesABackfillTraceToFresh(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJobInLane("t1", ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	// The proxy recorded the same trace again: it must not wait behind the sweep.
	if err := st.EnqueueParseJob("t1"); err != nil {
		t.Fatalf("enqueue fresh: %v", err)
	}
	promoted, err := st.GetParseJobByTraceID("t1")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if promoted.Priority != ParsePriorityFresh {
		t.Fatalf("promoted priority = %q, want fresh", promoted.Priority)
	}
	// The reverse must not happen: a historical sweep that sees a queued fresh
	// trace leaves it in the fresh lane.
	if err := st.EnqueueParseJob("t2"); err != nil {
		t.Fatalf("enqueue fresh: %v", err)
	}
	if err := st.EnqueueParseJobInLane("t2", ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	kept, err := st.GetParseJobByTraceID("t2")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	if kept.Priority != ParsePriorityFresh {
		t.Fatalf("fresh trace priority = %q, want it kept in its lane", kept.Priority)
	}
}

func TestSweepMovesAFinishedFreshJobToTheBackfillLane(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	// A trace parsed before project attribution existed: its job is fresh and
	// done. The sweep has to be able to re-queue it, otherwise history would only
	// ever be walked once, in the parse lane.
	if err := st.EnqueueParseJob("t1"); err != nil {
		t.Fatalf("enqueue fresh: %v", err)
	}
	job, err := st.GetParseJobByTraceID("t1")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	started, err := st.StartParseJob(job.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	if err := st.MarkParseJobDone(started.ID, started.Attempts); err != nil {
		t.Fatalf("MarkParseJobDone() error = %v", err)
	}
	if err := st.EnqueueParseJobInLane("t1", ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	queuedBackfill, err := st.CountParseJobs("queued", ParsePriorityBackfill)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queuedBackfill != 1 {
		t.Fatalf("backfill queued = %d, want the finished fresh job moved to the sweep", queuedBackfill)
	}
	if moved, err := st.GetParseJobByTraceID("t1"); err != nil || moved.Priority != ParsePriorityBackfill {
		t.Fatalf("re-laned job = %+v, %v; want priority backfill", moved, err)
	}
	// A trace still waiting in the fresh lane must stay there.
	if err := st.EnqueueParseJob("t2"); err != nil {
		t.Fatalf("enqueue fresh: %v", err)
	}
	if err := st.EnqueueParseJobInLane("t2", ParsePriorityBackfill); err != nil {
		t.Fatalf("enqueue backfill: %v", err)
	}
	queuedFresh, err := st.CountParseJobs("queued", ParsePriorityFresh)
	if err != nil {
		t.Fatalf("CountParseJobs() error = %v", err)
	}
	if queuedFresh != 1 {
		t.Fatalf("fresh queued = %d, want the waiting trace kept in its lane", queuedFresh)
	}
	if kept, err := st.GetParseJobByTraceID("t2"); err != nil || kept.Priority != ParsePriorityFresh {
		t.Fatalf("waiting fresh job = %+v, %v; want priority fresh", kept, err)
	}
}

func TestRequeueOrFailParseJobRespectsAttempts(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("t1"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	claimed := func() ParseJobRecord {
		t.Helper()
		job, err := st.GetParseJobByTraceID("t1")
		if err != nil {
			t.Fatalf("GetParseJobByTraceID() error = %v", err)
		}
		started, err := st.StartParseJob(job.ID)
		if err != nil {
			t.Fatalf("StartParseJob() error = %v", err)
		}
		return started
	}

	job := claimed()
	if status, err := st.RequeueOrFailParseJob(job.ID, job.Attempts, 2, "transient"); err != nil || status != "queued" {
		t.Fatalf("first failure = %q, %v; want requeued", status, err)
	}
	job = claimed()
	if job.Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", job.Attempts)
	}
	if status, err := st.RequeueOrFailParseJob(job.ID, job.Attempts, 2, "permanent"); err != nil || status != "failed" {
		t.Fatalf("second failure = %q, %v; want failed at the cap", status, err)
	}
	failed, err := st.ListParseJobs("failed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs() error = %v", err)
	}
	if len(failed) != 1 || failed[0].LastError != "permanent" {
		t.Fatalf("failed = %+v", failed)
	}
}

func TestAnalysisQueueSettingsDefaultsAndBounds(t *testing.T) {
	defaults := DefaultAnalysisQueueSettings()
	if defaults.ParseMaxAttempts != 3 {
		t.Fatalf("default max attempts = %d, want the pre-existing 3", defaults.ParseMaxAttempts)
	}
	if !defaults.BackfillEnabled || defaults.BackfillBatchSize != 2 || defaults.BackfillIntervalMs != 5000 {
		t.Fatalf("defaults = %+v, want a slow historical lane that is on", defaults)
	}
	if defaults.BackfillChunkSize != 1000 || defaults.BackfillLowWatermark != 200 {
		t.Fatalf("defaults = %+v, want the pre-existing backfill planning thresholds", defaults)
	}
	if defaults.BackfillScope != BackfillScopeDeclarers {
		t.Fatalf("default scope = %q, want declarers", defaults.BackfillScope)
	}
	if message := ValidateAnalysisQueueSettings(defaults); message != "" {
		t.Fatalf("defaults rejected: %s", message)
	}

	// A stored row written by an older build (zero fields) must normalize back to
	// a usable policy rather than spinning the backfill consumer.
	normalized := NormalizeAnalysisQueueSettings(AnalysisQueueSettings{})
	if normalized.ParseMaxAttempts != defaults.ParseMaxAttempts || normalized.BackfillIntervalMs != defaults.BackfillIntervalMs {
		t.Fatalf("normalized = %+v", normalized)
	}
	if normalized.BackfillIntervalMs < 200 {
		t.Fatalf("backfill interval = %d, want a floor", normalized.BackfillIntervalMs)
	}
	if normalized.BackfillScope != BackfillScopeDeclarers {
		t.Fatalf("normalized = %+v, want scope filled", normalized)
	}
	if got := NormalizeAnalysisQueueSettings(AnalysisQueueSettings{BackfillScope: "bogus"}); got.BackfillScope != BackfillScopeDeclarers {
		t.Fatalf("scope = %q, want an unknown scope normalized to declarers", got.BackfillScope)
	}
	invalidScope := defaults
	invalidScope.BackfillScope = "bogus"
	if message := ValidateAnalysisQueueSettings(invalidScope); message == "" {
		t.Fatal("an unknown backfill scope was accepted")
	}
	invalidInterval := defaults
	invalidInterval.BackfillIntervalMs = 1
	if message := ValidateAnalysisQueueSettings(invalidInterval); message == "" {
		t.Fatal("a backfill interval below the floor was accepted")
	}
	if message := ValidateAnalysisQueueSettings(AnalysisQueueSettings{ParseMaxAttempts: 3, BackfillBatchSize: 2, BackfillIntervalMs: 1, BackfillChunkSize: 1000, BackfillLowWatermark: 200}); message == "" {
		t.Fatal("an interval below the floor was accepted")
	}
}

func TestAnalysisQueueSettingsRoundTrip(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := t.Context()

	if got := st.LoadAnalysisQueueSettings(ctx); got.ParseMaxAttempts != DefaultAnalysisQueueSettings().ParseMaxAttempts {
		t.Fatalf("unset settings = %+v, want the defaults", got)
	}
	settings := DefaultAnalysisQueueSettings()
	settings.ParseMaxAttempts = 7
	settings.BackfillEnabled = false
	settings.BackfillChunkSize = 25
	if err := st.SaveAnalysisQueueSettings(ctx, settings); err != nil {
		t.Fatalf("SaveAnalysisQueueSettings() error = %v", err)
	}
	loaded := st.LoadAnalysisQueueSettings(ctx)
	if loaded.ParseMaxAttempts != 7 || loaded.BackfillEnabled || loaded.BackfillChunkSize != 25 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if loaded.UpdatedAt.IsZero() {
		t.Fatal("UpdatedAt is zero, want the save time")
	}
}

// Rows written before the fresh/analysis polling fields were removed must keep
// working: JSON decoding ignores the obsolete keys, the retained fields still
// load, and the next save writes only the retained shape.
func TestAnalysisQueueSettingsIgnoresRemovedLegacyFields(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := t.Context()

	legacy := map[string]any{
		"parse_batch_size":       40,
		"parse_interval_ms":      1000,
		"parse_max_attempts":     6,
		"backfill_enabled":       true,
		"backfill_batch_size":    4,
		"backfill_interval_ms":   2500,
		"backfill_chunk_size":    500,
		"backfill_low_watermark": 50,
		"backfill_scope":         BackfillScopeAll,
		"analysis_batch_size":    9,
		"analysis_interval_ms":   2000,
	}
	if err := st.SaveAppSettingJSON(ctx, AnalysisQueueSettingsKey, legacy); err != nil {
		t.Fatalf("SaveAppSettingJSON(legacy) error = %v", err)
	}

	loaded := st.LoadAnalysisQueueSettings(ctx)
	if loaded.ParseMaxAttempts != 6 || !loaded.BackfillEnabled || loaded.BackfillBatchSize != 4 ||
		loaded.BackfillIntervalMs != 2500 || loaded.BackfillChunkSize != 500 ||
		loaded.BackfillLowWatermark != 50 || loaded.BackfillScope != BackfillScopeAll {
		t.Fatalf("loaded = %+v, want the retained legacy fields preserved", loaded)
	}

	if err := st.SaveAnalysisQueueSettings(ctx, loaded); err != nil {
		t.Fatalf("SaveAnalysisQueueSettings() error = %v", err)
	}
	var raw map[string]any
	if found, err := st.LoadAppSettingJSON(ctx, AnalysisQueueSettingsKey, &raw); err != nil || !found {
		t.Fatalf("LoadAppSettingJSON() = found %v, err %v", found, err)
	}
	for _, removed := range []string{"parse_batch_size", "parse_interval_ms", "analysis_batch_size", "analysis_interval_ms"} {
		if _, ok := raw[removed]; ok {
			t.Fatalf("saved row still carries removed field %q: %v", removed, raw)
		}
	}
	if raw["parse_max_attempts"] != float64(6) || raw["backfill_scope"] != BackfillScopeAll {
		t.Fatalf("saved row = %v, want the retained fields", raw)
	}
}

func TestBackfillStateResetsToEmpty(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := t.Context()

	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	if err := st.SaveBackfillState(ctx, BackfillCursor{ProjectThrough: at}); err != nil {
		t.Fatalf("SaveBackfillState() error = %v", err)
	}
	state := st.LoadBackfillState(ctx)
	if !state.ProjectThrough.Equal(at) {
		t.Fatalf("state = %+v", state)
	}
	if err := st.ResetBackfillState(ctx); err != nil {
		t.Fatalf("ResetBackfillState() error = %v", err)
	}
	if got := st.LoadBackfillState(ctx); !got.ProjectThrough.IsZero() || !got.CompletedAt.IsZero() {
		t.Fatalf("state after reset = %+v, want the zero value", got)
	}
}

func TestBackfillCursorWireFormOmitsUnsetTimestamps(t *testing.T) {
	empty, err := json.Marshal(BackfillCursor{})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if string(empty) != "{}" {
		t.Fatalf("zero cursor = %s, want {} (a zero time must not read as a real one)", empty)
	}
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	set, err := json.Marshal(BackfillCursor{ProjectThrough: at})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(set, &decoded); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if _, ok := decoded["project_through"]; !ok {
		t.Fatalf("payload = %s, want project_through", set)
	}
	if _, ok := decoded["completed_at"]; ok {
		t.Fatalf("payload = %s, want completed_at omitted", set)
	}
}

func TestBackfillCursorPersistsGenerationAndScope(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := t.Context()

	generation := time.Date(2026, 5, 13, 8, 0, 0, 0, time.UTC)
	through := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
	completed := time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)
	want := BackfillCursor{
		ProjectThrough:      through,
		ProjectThroughTrace: "trace-oldest",
		GenerationStartedAt: generation,
		Scope:               BackfillScopeAll,
		CompletedAt:         completed,
	}
	if err := st.SaveBackfillState(ctx, want); err != nil {
		t.Fatalf("SaveBackfillState() error = %v", err)
	}
	got := st.LoadBackfillState(ctx)
	if !got.ProjectThrough.Equal(through) || got.ProjectThroughTrace != "trace-oldest" ||
		!got.GenerationStartedAt.Equal(generation) || got.Scope != BackfillScopeAll ||
		!got.CompletedAt.Equal(completed) {
		t.Fatalf("state = %+v, want %+v", got, want)
	}
	if err := st.ResetBackfillState(ctx); err != nil {
		t.Fatalf("ResetBackfillState() error = %v", err)
	}
	if got := st.LoadBackfillState(ctx); !got.ProjectThrough.IsZero() || got.Scope != "" || !got.GenerationStartedAt.IsZero() || !got.CompletedAt.IsZero() {
		t.Fatalf("state after reset = %+v, want the zero value", got)
	}
}

// A cursor written before the generation/scope markers existed must be
// recognizable as legacy, including when it is decoded from the old JSON shape.
func TestLegacyBackfillCursorIsDetected(t *testing.T) {
	at := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
	completed := time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		state BackfillCursor
		want  bool
	}{
		{name: "zero", state: BackfillCursor{}, want: false},
		{name: "new format", state: BackfillCursor{ProjectThrough: at, GenerationStartedAt: at, Scope: BackfillScopeAll}, want: false},
		{name: "legacy completed", state: BackfillCursor{ProjectThrough: at, CompletedAt: completed}, want: true},
		{name: "legacy in progress", state: BackfillCursor{ProjectThrough: at, ProjectThroughTrace: "trace-old"}, want: true},
		{name: "legacy updated only", state: BackfillCursor{UpdatedAt: completed}, want: true},
	}
	for _, tc := range cases {
		if got := tc.state.IsLegacy(); got != tc.want {
			t.Fatalf("%s: IsLegacy() = %v, want %v", tc.name, got, tc.want)
		}
	}

	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := t.Context()
	// The exact pre-generation JSON shape: only the original four fields.
	legacy := map[string]any{
		"project_through":       at.Format(time.RFC3339Nano),
		"project_through_trace": "trace-legacy",
		"completed_at":          completed.Format(time.RFC3339Nano),
		"updated_at":            completed.Format(time.RFC3339Nano),
	}
	if err := st.SaveAppSettingJSON(ctx, AnalysisBackfillStateKey, legacy); err != nil {
		t.Fatalf("SaveAppSettingJSON(legacy) error = %v", err)
	}
	loaded := st.LoadBackfillState(ctx)
	if !loaded.IsLegacy() {
		t.Fatalf("legacy JSON decoded as state %+v, want IsLegacy()", loaded)
	}
	if !loaded.ProjectThrough.Equal(at) || loaded.ProjectThroughTrace != "trace-legacy" || !loaded.CompletedAt.Equal(completed) {
		t.Fatalf("legacy JSON decoded as %+v, want the old fields preserved", loaded)
	}
}

// ResetBackfillState takes the same lock the planner holds across its
// load -> sweep -> save transition, so an explicit reset cannot land in the
// middle and be overwritten by the planner writing its stale cursor back.
func TestResetBackfillStateSerializesWithPlannerLock(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := t.Context()
	at := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
	if err := st.SaveBackfillState(ctx, BackfillCursor{
		ProjectThrough:      at,
		ProjectThroughTrace: "trace-old",
		GenerationStartedAt: at,
		Scope:               BackfillScopeDeclarers,
	}); err != nil {
		t.Fatalf("SaveBackfillState() error = %v", err)
	}

	unlock := st.LockBackfillState()
	done := make(chan error, 1)
	go func() { done <- st.ResetBackfillState(ctx) }()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("ResetBackfillState() returned while the planner lock was held: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	// The planner was mid-transition and writes its cursor while reset waits.
	if err := st.SaveBackfillState(ctx, BackfillCursor{
		ProjectThrough:      at.Add(-time.Hour),
		ProjectThroughTrace: "trace-planner-write",
		GenerationStartedAt: at,
		Scope:               BackfillScopeDeclarers,
	}); err != nil {
		unlock()
		t.Fatalf("planner state save while reset waits: %v", err)
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ResetBackfillState() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ResetBackfillState() did not finish after the planner lock was released")
	}
	if state := st.LoadBackfillState(ctx); !state.ProjectThrough.IsZero() || state.Scope != "" || !state.GenerationStartedAt.IsZero() {
		t.Fatalf("state after reset = %+v, want the zero value", state)
	}
}

// The scope-change PATCH transaction must acquire the planner lock BEFORE its
// first read. If it reads first and only then waits for the planner, SQLite
// keeps a stale snapshot and the later reset/save fails with a busy-snapshot
// error. Hold the lock, let the transaction block on it, commit a planner
// cursor write, then release: the transaction must read the fresh state and
// succeed.
func TestConfigurationTransactionResetBackfillWaitsForPlannerWrite(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := t.Context()
	at := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
	if err := st.SaveBackfillState(ctx, BackfillCursor{
		ProjectThrough:      at,
		ProjectThroughTrace: "trace-plan",
		GenerationStartedAt: at,
		Scope:               BackfillScopeDeclarers,
	}); err != nil {
		t.Fatalf("SaveBackfillState() error = %v", err)
	}

	unlock := st.LockBackfillState()
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		var backfillUnlock func()
		defer func() {
			if backfillUnlock != nil {
				backfillUnlock()
			}
		}()
		close(started)
		err := st.ConfigurationTransaction(ctx, func(tx *Store, commit func() error) error {
			// This is the ordering the scope-change handler uses: lock first,
			// then read/merge/reset/save inside the same transaction.
			backfillUnlock = tx.LockBackfillState()
			current := tx.LoadAnalysisQueueSettings(ctx)
			if err := tx.ResetBackfillStateLocked(ctx); err != nil {
				return err
			}
			current.ParseMaxAttempts = 5
			if err := tx.SaveAnalysisQueueSettings(ctx, current); err != nil {
				return err
			}
			return commit()
		})
		if backfillUnlock != nil {
			backfillUnlock()
			backfillUnlock = nil
		}
		result <- err
	}()
	<-started
	// Give the transaction goroutine time to enter ConfigurationTransaction and
	// block on the held backfill lock before the planner commits its write.
	time.Sleep(100 * time.Millisecond)
	if err := st.SaveBackfillState(ctx, BackfillCursor{
		ProjectThrough:      at.Add(-time.Hour),
		ProjectThroughTrace: "trace-planner",
		GenerationStartedAt: at,
		Scope:               BackfillScopeDeclarers,
	}); err != nil {
		unlock()
		t.Fatalf("planner state save: %v", err)
	}
	unlock()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("scope-change transaction failed after a concurrent planner write: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scope-change transaction did not finish")
	}
	if state := st.LoadBackfillState(ctx); !state.ProjectThrough.IsZero() || state.Scope != "" || !state.GenerationStartedAt.IsZero() {
		t.Fatalf("state after scope reset = %+v, want the planner's cursor cleared", state)
	}
	if settings := st.LoadAnalysisQueueSettings(ctx); settings.ParseMaxAttempts != 5 {
		t.Fatalf("settings after scope change = %+v, want policy saved with the reset", settings)
	}
}

func TestReleaseParseJobReturnsTheClaimWithoutCountingAnAttempt(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	if err := st.EnqueueParseJob("t1"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	job, err := st.GetParseJobByTraceID("t1")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	started, err := st.StartParseJob(job.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	if started.Attempts != 1 {
		t.Fatalf("attempts after start = %d, want 1", started.Attempts)
	}
	if err := st.ReleaseParseJob(started.ID, started.Attempts); err != nil {
		t.Fatalf("ReleaseParseJob() error = %v", err)
	}
	queued, err := st.ListParseJobs("queued", 10)
	if err != nil {
		t.Fatalf("ListParseJobs() error = %v", err)
	}
	if len(queued) != 1 || queued[0].Attempts != 0 {
		t.Fatalf("released job = %+v, want queued with the attempt un-counted", queued)
	}
}
