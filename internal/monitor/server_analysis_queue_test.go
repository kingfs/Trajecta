package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/store"
)

// The queue panel is where an operator tunes the historical backfill pace and
// the parse retry bound. What it writes has to (a) validate, (b) persist for the
// next restart, (c) reach the running worker immediately, and (d) expose only
// the settings the queue actually consumes.

func analysisQueueTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestAnalysisQueueAPIReadsDefaultsAndAppliesPatch(t *testing.T) {
	st := analysisQueueTestStore(t)
	holder := observeworker.NewRuntimeSettings(store.DefaultAnalysisQueueSettings())
	handler := analysisQueueAPIHandler(st, holder)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings/analysis-queue", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var view struct {
		ParseMaxAttempts  int  `json:"parse_max_attempts"`
		BackfillEnabled   bool `json:"backfill_enabled"`
		BackfillBatchSize int  `json:"backfill_batch_size"`
		BackfillChunkSize int  `json:"backfill_chunk_size"`
		RuntimeAttached   bool `json:"runtime_attached"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.ParseMaxAttempts != 3 || view.BackfillBatchSize != 2 || view.BackfillChunkSize != 1000 || !view.BackfillEnabled || !view.RuntimeAttached {
		t.Fatalf("view = %+v, want the defaults with a worker attached", view)
	}
	var raw map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	for _, removed := range []string{"parse_batch_size", "parse_interval_ms", "analysis_batch_size", "analysis_interval_ms"} {
		if _, ok := raw[removed]; ok {
			t.Fatalf("GET payload still exposes removed field %q: %v", removed, raw)
		}
	}

	body := `{"parse_max_attempts":5,"backfill_enabled":false,"backfill_batch_size":4,"backfill_interval_ms":1500,"backfill_chunk_size":10,"backfill_scope":"all"}`
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPatch, "/api/settings/analysis-queue", strings.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	// Runtime first: a control that claims to have taken effect must already be
	// pacing the loop.
	active := holder.Get()
	if active.ParseMaxAttempts != 5 || active.BackfillEnabled || active.BackfillBatchSize != 4 ||
		active.BackfillIntervalMs != 1500 {
		t.Fatalf("runtime settings = %+v", active)
	}
	// And persisted for the next restart.
	stored := st.LoadAnalysisQueueSettings(t.Context())
	if stored.ParseMaxAttempts != 5 || stored.BackfillEnabled {
		t.Fatalf("stored settings = %+v", stored)
	}
	if stored.BackfillChunkSize != 10 {
		t.Fatalf("backfill chunk = %d, want the patched value", stored.BackfillChunkSize)
	}
	if stored.BackfillScope != store.BackfillScopeAll || stored.BackfillBatchSize != 4 || stored.BackfillIntervalMs != 1500 {
		t.Fatalf("stored = %+v, want scope and backfill pacing patched", stored)
	}
}

func TestAnalysisQueueAPIRejectsAnIntervalBelowTheFloor(t *testing.T) {
	st := analysisQueueTestStore(t)
	handler := analysisQueueAPIHandler(st, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPatch, "/api/settings/analysis-queue", strings.NewReader(`{"backfill_interval_ms":1}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "backfill_interval_ms") {
		t.Fatalf("body = %s, want the field named", recorder.Body.String())
	}
}

func TestAnalysisQueueAPIReportsAndResetsTheBackfillCursor(t *testing.T) {
	st := analysisQueueTestStore(t)
	handler := analysisQueueAPIHandler(st, nil)
	through := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	if err := st.SaveBackfillState(t.Context(), store.BackfillCursor{ProjectThrough: through}); err != nil {
		t.Fatalf("SaveBackfillState() error = %v", err)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings/analysis-queue", nil))
	var view struct {
		Backfill struct {
			ProjectThrough time.Time `json:"project_through"`
		} `json:"backfill"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !view.Backfill.ProjectThrough.Equal(through) {
		t.Fatalf("backfill = %+v, want the stored cursor", view.Backfill)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/settings/analysis-queue/reset-backfill", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("reset status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if state := st.LoadBackfillState(t.Context()); !state.ProjectThrough.IsZero() {
		t.Fatalf("state after reset = %+v", state)
	}
}

// Two concurrent PATCHes must not overwrite one another with a stale snapshot:
// the read-merge-write runs in the configuration transaction (and publication
// is ordered with it), so both changes survive.
func TestAnalysisQueueAPIConcurrentPatchesBothSurvive(t *testing.T) {
	st := analysisQueueTestStore(t)
	holder := observeworker.NewRuntimeSettings(store.DefaultAnalysisQueueSettings())
	handler := analysisQueueAPIHandler(st, holder)

	const rounds = 8
	for round := 0; round < rounds; round++ {
		if err := st.SaveAnalysisQueueSettings(t.Context(), store.DefaultAnalysisQueueSettings()); err != nil {
			t.Fatalf("round %d: reset settings: %v", round, err)
		}
		holder.Set(store.DefaultAnalysisQueueSettings())
		bodies := []string{
			`{"parse_max_attempts":5}`,
			`{"backfill_batch_size":4}`,
		}
		recorders := make([]*httptest.ResponseRecorder, len(bodies))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, body := range bodies {
			wg.Add(1)
			go func(index int, payload string) {
				defer wg.Done()
				<-start
				recorders[index] = httptest.NewRecorder()
				handler.ServeHTTP(recorders[index], httptest.NewRequest(http.MethodPatch, "/api/settings/analysis-queue", strings.NewReader(payload)))
			}(i, body)
		}
		close(start)
		wg.Wait()
		for i, recorder := range recorders {
			if recorder.Code != http.StatusOK {
				t.Fatalf("round %d: PATCH %d status = %d, body = %s", round, i, recorder.Code, recorder.Body.String())
			}
		}
		stored := st.LoadAnalysisQueueSettings(t.Context())
		if stored.ParseMaxAttempts != 5 || stored.BackfillBatchSize != 4 {
			t.Fatalf("round %d: stored = %+v, want both concurrent changes", round, stored)
		}
		active := holder.Get()
		if active.ParseMaxAttempts != 5 || active.BackfillBatchSize != 4 {
			t.Fatalf("round %d: runtime = %+v, want both concurrent changes published", round, active)
		}
	}
}

// A scope change invalidates the sweep's completion marker AND its cursor:
// keeping the old watermark would make the next planner pass finish immediately
// without scanning the traces the new scope includes. PATCHes that do not touch
// the scope keep the cursor intact, and switching back resets it again.
func TestAnalysisQueueAPIScopeChangeResetsBackfillCursorAndCompletion(t *testing.T) {
	st := analysisQueueTestStore(t)
	holder := observeworker.NewRuntimeSettings(store.DefaultAnalysisQueueSettings())
	handler := analysisQueueAPIHandler(st, holder)
	ctx := t.Context()
	through := time.Date(2026, 5, 13, 9, 0, 0, 0, time.UTC)
	completed := time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)
	finishedState := func(scope string) store.BackfillCursor {
		return store.BackfillCursor{
			ProjectThrough:      through,
			ProjectThroughTrace: "trace-oldest",
			GenerationStartedAt: time.Date(2026, 5, 13, 8, 0, 0, 0, time.UTC),
			Scope:               scope,
			CompletedAt:         completed,
		}
	}
	patch := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPatch, "/api/settings/analysis-queue", strings.NewReader(body)))
		return recorder
	}

	if err := st.SaveBackfillState(ctx, finishedState(store.BackfillScopeDeclarers)); err != nil {
		t.Fatalf("SaveBackfillState() error = %v", err)
	}
	// Unrelated policy change: the completed sweep stays completed.
	if recorder := patch(`{"parse_max_attempts":5}`); recorder.Code != http.StatusOK {
		t.Fatalf("policy PATCH status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if state := st.LoadBackfillState(ctx); state.CompletedAt.IsZero() || !state.ProjectThrough.Equal(through) {
		t.Fatalf("state after pacing PATCH = %+v, want the completed cursor preserved", state)
	}

	// declarers -> all resets both the cursor and the completion marker.
	if recorder := patch(`{"backfill_scope":"all"}`); recorder.Code != http.StatusOK {
		t.Fatalf("scope PATCH status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if state := st.LoadBackfillState(ctx); !state.CompletedAt.IsZero() || !state.ProjectThrough.IsZero() || state.ProjectThroughTrace != "" {
		t.Fatalf("state after scope change = %+v, want both cursor and completion cleared", state)
	}
	if stored := st.LoadAnalysisQueueSettings(ctx); stored.BackfillScope != store.BackfillScopeAll {
		t.Fatalf("stored scope = %q, want all", stored.BackfillScope)
	}
	if active := holder.Get(); active.BackfillScope != store.BackfillScopeAll {
		t.Fatalf("runtime scope = %q, want all", active.BackfillScope)
	}

	// Setting the same scope again is not a scope change.
	if err := st.SaveBackfillState(ctx, finishedState(store.BackfillScopeAll)); err != nil {
		t.Fatalf("SaveBackfillState() error = %v", err)
	}
	if recorder := patch(`{"backfill_scope":"all"}`); recorder.Code != http.StatusOK {
		t.Fatalf("same-scope PATCH status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if state := st.LoadBackfillState(ctx); state.CompletedAt.IsZero() {
		t.Fatalf("state after same-scope PATCH = %+v, want the completed cursor preserved", state)
	}

	// all -> declarers is a scope change too and resets again.
	if recorder := patch(`{"backfill_scope":"declarers"}`); recorder.Code != http.StatusOK {
		t.Fatalf("switch-back PATCH status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if state := st.LoadBackfillState(ctx); !state.CompletedAt.IsZero() || !state.ProjectThrough.IsZero() {
		t.Fatalf("state after switching back = %+v, want the cursor reset again", state)
	}
}
