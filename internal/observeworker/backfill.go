package observeworker

import (
	"context"
	"log/slog"
	"time"

	"github.com/kingfs/Trajecta/internal/projectid"
	"github.com/kingfs/Trajecta/internal/store"
)

// plannerInterval is how often the historical sweep is topped up. The sweep is
// a background chore, not a per-message action: the queue consumer drains what
// the planner publishes.
const plannerInterval = 30 * time.Second

// BackfillPlanner keeps the historical backfill queue fed. It never claims or
// processes a parse job itself: it only plans the next chunk of unattributed
// history, writes the ledger rows in the backfill lane, and advances the
// terminal watermark. The queue dispatcher publishes the rows the planner
// enqueues.
type BackfillPlanner struct {
	store    *store.Store
	settings *RuntimeSettings
}

// NewBackfillPlanner builds the historical sweep planner. A nil settings holder
// selects the builtin defaults.
func NewBackfillPlanner(st *store.Store, settings *RuntimeSettings) *BackfillPlanner {
	if settings == nil {
		settings = NewRuntimeSettings(store.DefaultAnalysisQueueSettings())
	}
	return &BackfillPlanner{store: st, settings: settings}
}

// Run plans immediately, then every plannerInterval until ctx is cancelled.
func (p *BackfillPlanner) Run(ctx context.Context) {
	if p == nil || p.store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	p.PlanOnce(ctx)
	ticker := time.NewTicker(plannerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			p.PlanOnce(ctx)
		}
	}
}

// PlanOnce runs one planner pass with the current settings.
func (p *BackfillPlanner) PlanOnce(ctx context.Context) {
	if p == nil || p.store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	planBackfill(ctx, p.store, p.settings.Get())
}

// planBackfill keeps the historical lane fed.
//
// A one-shot backfill has to be re-requested for every chunk and dies with the
// request that started it. This planner tops the lane up whenever it drops below
// the watermark and walks backwards through recorded_at, so historical
// attribution is a continuous background job that stops when it reaches the
// oldest trace.
//
// The cursor is a terminal watermark, not a "scanned through" pointer: it only
// moves over in-scope traces whose parse job reached a terminal state in this
// generation (parsed, degraded, or failed at the attempts cap), and it waits on
// any queued, running or not-yet-settled trace. A failed trace is therefore
// retried by the parse handler's attempt budget until it parses or is recorded
// as failed, and only then does the watermark pass it - it is never skipped
// silently. A trace that declares nothing still becomes `parsed`, so the sweep
// terminates without needing a project row.
//
// A cursor belongs to one BackfillScope. A scope change resets the stored state
// (the PATCH handler does it in its transaction, and the check below also
// catches a direct settings write), restarting the generation from the newest
// trace and clearing the completion marker so the newly included traces are
// actually swept. `backfill_enabled=false` pauses the sweep without touching
// fresh traffic, and the panel's reset clears the cursor to walk history again.
func planBackfill(ctx context.Context, st *store.Store, settings store.AnalysisQueueSettings) {
	if st == nil {
		return
	}
	if !settings.BackfillEnabled || settings.BackfillChunkSize <= 0 {
		return
	}
	// Hold the cursor lock across load -> sweep -> save so an explicit reset or
	// a scope-change reset cannot land between the load and the save and be
	// overwritten by this pass writing the old state back.
	unlock := st.LockBackfillState()
	defer unlock()
	state := st.LoadBackfillState(ctx)
	if state.IsLegacy() {
		// A cursor written before generation/scope markers existed cannot prove
		// that its watermark did not skip failed or in-flight traces, nor that a
		// completed sweep belongs to the current scope. Invalidate it once and
		// start a fresh generation over history so the upgrade self-heals: this
		// re-parses unattributed history once (attributed traces are skipped).
		slog.Info("Invalidating legacy project backfill cursor for upgrade", "through", state.ProjectThrough, "completed", !state.CompletedAt.IsZero())
		state = store.BackfillCursor{}
	}
	if state.Scope != "" && state.Scope != settings.BackfillScope {
		// A cursor from another scope says nothing about this one: restart from
		// the newest trace instead of resuming a watermark built for old rules.
		state = store.BackfillCursor{}
	}
	if !state.CompletedAt.IsZero() {
		return
	}
	dirty := false
	if state.Scope != settings.BackfillScope {
		state.Scope = settings.BackfillScope
		dirty = true
	}
	if state.GenerationStartedAt.IsZero() {
		state.GenerationStartedAt = time.Now().UTC()
		dirty = true
	}
	if dirty {
		// Persist the generation boundary before queueing anything: jobs queued
		// by this pass must be at or after it, or the next pass would treat them
		// as old terminal work and re-run them forever.
		if err := st.SaveBackfillState(ctx, state); err != nil {
			slog.Warn("Save backfill state failed", "error", err)
			return
		}
	}
	// Queued and running both count as "already in the lane". Counting only the
	// queued ones would let the planner stack another chunk on top of a batch the
	// consumer is still draining.
	queuedCount, err := st.CountParseJobs("queued", store.ParsePriorityBackfill)
	if err != nil {
		slog.Warn("Count backfill queue failed", "error", err)
		return
	}
	runningCount, err := st.CountParseJobs("running", store.ParsePriorityBackfill)
	if err != nil {
		slog.Warn("Count backfill queue failed", "error", err)
		return
	}
	pending := queuedCount + runningCount
	// The watermark is "top the lane up below this depth". One means "only when
	// the lane is empty"; there is no zero, because a disabled gate would queue a
	// whole chunk on every planner pass.
	if pending >= settings.BackfillLowWatermark {
		return
	}
	harnesses := projectid.DeclaringHarnesses
	if settings.BackfillScope == store.BackfillScopeAll {
		harnesses = nil
	}
	plan, err := st.SweepProjectBackfill(state.ProjectThrough, state.ProjectThroughTrace, harnesses, state.GenerationStartedAt, settings.BackfillChunkSize)
	if err != nil {
		slog.Warn("Plan project backfill failed", "error", err)
		return
	}
	state.ProjectThrough = plan.Through
	state.ProjectThroughTrace = plan.ThroughTrace
	if plan.Exhausted {
		// No candidate older than the watermark: the sweep is complete until a
		// reset or a scope change starts a new generation.
		state.CompletedAt = time.Now().UTC()
		if err := st.SaveBackfillState(ctx, state); err != nil {
			slog.Warn("Save backfill state failed", "error", err)
			return
		}
		slog.Info("Project backfill complete", "through", state.ProjectThrough)
		return
	}
	if plan.Queued == 0 && plan.Settled == 0 {
		// Nothing changed: the watermark is blocked on an in-flight trace (or
		// this pass reached its scan budget). The next pass retries the window.
		return
	}
	if err := st.SaveBackfillState(ctx, state); err != nil {
		slog.Warn("Save backfill state failed", "error", err)
		return
	}
	slog.Info("Swept project backfill", "candidates", plan.Candidates, "settled", plan.Settled, "queued", plan.Queued, "pending", pending, "through", state.ProjectThrough)
}
