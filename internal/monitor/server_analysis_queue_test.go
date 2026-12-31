package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/queue"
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

// The queue status is what tells an operator that work has stopped moving:
// the oldest queued row's wait plus the number of parse/analysis rows that
// have stayed running beyond the stuck threshold. Both are read-only hints;
// nothing here reclaims a row.
func TestAnalysisQueueAPIShowsOldestQueuedAndStuckRunning(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if err := st.EnqueueParseJobInLane("trace-parse-queued", store.ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobInLane(queued) error = %v", err)
	}
	if err := st.EnqueueParseJobInLane("trace-parse-stuck", store.ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobInLane(stuck) error = %v", err)
	}
	stuckParse, err := st.GetParseJobByTraceID("trace-parse-stuck")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(stuck) error = %v", err)
	}
	if _, err := st.StartParseJob(stuckParse.ID); err != nil {
		t.Fatalf("StartParseJob(stuck) error = %v", err)
	}

	queuedAnalysis, err := st.CreateAnalysisJob(store.AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: "trace-analysis-queued"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(queued) error = %v", err)
	}
	stuckAnalysis, err := st.CreateAnalysisJob(store.AnalysisJobRecord{JobType: "trace_reanalyze", TargetType: "trace", TargetID: "trace-analysis-stuck"})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(stuck) error = %v", err)
	}
	if _, err := st.StartAnalysisJob(stuckAnalysis.ID); err != nil {
		t.Fatalf("StartAnalysisJob(stuck) error = %v", err)
	}

	// The clock is anchored before the rows are aged so the expected ages are
	// exact; the HTTP handler uses the real current time and is checked within
	// a small tolerance for the elapsed test time.
	now := time.Now().UTC().Truncate(time.Second)
	db, err := sql.Open("sqlite", filepath.Join(dir, "trace_index.sqlite3"))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	for _, update := range []struct {
		query string
		args  []any
	}{
		{`UPDATE parse_jobs SET updated_at = ? WHERE trace_id = ?`, []any{now.Add(-10 * time.Minute), "trace-parse-queued"}},
		{`UPDATE parse_jobs SET updated_at = ? WHERE id = ?`, []any{now.Add(-45 * time.Minute), stuckParse.ID}},
		{`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, []any{now.Add(-5 * time.Minute), queuedAnalysis.ID}},
		{`UPDATE analysis_jobs SET updated_at = ? WHERE id = ?`, []any{now.Add(-40 * time.Minute), stuckAnalysis.ID}},
	} {
		if _, err := db.Exec(update.query, update.args...); err != nil {
			t.Fatalf("age row with %q: %v", update.query, err)
		}
	}

	// Deterministic snapshot at the anchor clock.
	depth := analysisQueueDepthAt(context.Background(), st, now)
	if depth.OldestParseQueuedAgeSeconds != 600 || depth.OldestAnalysisQueuedAgeSeconds != 300 || depth.OldestQueuedAgeSeconds != 600 {
		t.Fatalf("oldest queued ages = overall %d, parse %d, analysis %d; want 600/600/300",
			depth.OldestQueuedAgeSeconds, depth.OldestParseQueuedAgeSeconds, depth.OldestAnalysisQueuedAgeSeconds)
	}
	if depth.StuckParseRunning != 1 || depth.StuckAnalysisRunning != 1 || depth.StuckRunning != 2 {
		t.Fatalf("stuck running = total %d, parse %d, analysis %d; want 2/1/1",
			depth.StuckRunning, depth.StuckParseRunning, depth.StuckAnalysisRunning)
	}
	if depth.StuckRunningThresholdSeconds != int64(store.DefaultStuckRunningThreshold/time.Second) {
		t.Fatalf("stuck threshold = %d, want %d", depth.StuckRunningThresholdSeconds, int64(store.DefaultStuckRunningThreshold/time.Second))
	}
	if depth.AnalysisQueued != 1 || depth.AnalysisRunning != 1 {
		t.Fatalf("analysis depth = queued %d running %d; want 1/1", depth.AnalysisQueued, depth.AnalysisRunning)
	}
	if depth.BackfillQueued != 1 || depth.BackfillRunning != 1 || depth.FreshQueued != 0 || depth.Running != 1 {
		t.Fatalf("parse depth = %+v, want one queued and one running backfill row", depth)
	}

	// The existing endpoint carries the same counters to the Monitor page.
	handler := analysisQueueAPIHandler(st, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings/analysis-queue", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var view struct {
		Queue analysisQueueDepth `json:"queue"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.Queue.OldestQueuedAgeSeconds < 600 {
		t.Fatalf("oldest queued age = %d, want at least 600", view.Queue.OldestQueuedAgeSeconds)
	}
	if view.Queue.OldestParseQueuedAgeSeconds < 600 || view.Queue.OldestAnalysisQueuedAgeSeconds < 300 {
		t.Fatalf("per-ledger oldest ages = parse %d analysis %d, want >= 600/300", view.Queue.OldestParseQueuedAgeSeconds, view.Queue.OldestAnalysisQueuedAgeSeconds)
	}
	if view.Queue.StuckRunning != 2 || view.Queue.StuckParseRunning != 1 || view.Queue.StuckAnalysisRunning != 1 {
		t.Fatalf("stuck running in GET = %+v, want total 2 / parse 1 / analysis 1", view.Queue)
	}
	if view.Queue.StuckRunningThresholdSeconds != int64(store.DefaultStuckRunningThreshold/time.Second) {
		t.Fatalf("stuck threshold in GET = %d", view.Queue.StuckRunningThresholdSeconds)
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

type fakeQueueStatsProvider struct {
	snapshot queue.BrokerStats
	err      error
	calls    int
}

func (f *fakeQueueStatsProvider) Stats(context.Context) (queue.BrokerStats, error) {
	f.calls++
	return f.snapshot, f.err
}

func TestAnalysisQueueAPIIncludeStatsReturnsTransportAndTopics(t *testing.T) {
	st := analysisQueueTestStore(t)
	provider := &fakeQueueStatsProvider{snapshot: queue.BrokerStats{
		Connected: true,
		Topics: []queue.TopicStats{{
			Topic:       "parse.fresh",
			Stream:      "trajecta_parse_fresh",
			Subject:     "trajecta.parse.fresh",
			Messages:    3,
			Bytes:       256,
			Consumers:   1,
			Consumer:    "trajecta_parse_fresh_parse_workers",
			Pending:     2,
			AckPending:  1,
			Redelivered: 4,
		}},
	}}
	handler := analysisQueueAPIHandler(st, nil, analysisQueueOptions{
		transport: QueueTransport{
			Mode:         "external",
			StreamPrefix: "trajecta",
			ExternalURL:  "nats://user:secret@nats.example:4222?token=topsecret",
		},
		stats: provider,
	})

	// The default read stays light: no broker call and no stats key.
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings/analysis-queue", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET without stats status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if provider.calls != 0 {
		t.Fatalf("GET without include_stats called the broker %d times, want 0", provider.calls)
	}
	if strings.Contains(recorder.Body.String(), `"stats"`) {
		t.Fatalf("GET without include_stats exposed stats: %s", recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings/analysis-queue?include_stats=1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET include_stats status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if provider.calls != 1 {
		t.Fatalf("GET include_stats called the broker %d times, want 1", provider.calls)
	}
	var view struct {
		RuntimeAttached bool                `json:"runtime_attached"`
		Stats           *analysisQueueStats `json:"stats"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.Stats == nil {
		t.Fatalf("GET include_stats omitted stats: %s", recorder.Body.String())
	}
	if view.Stats.Transport.Mode != "external" || view.Stats.Transport.StreamPrefix != "trajecta" {
		t.Fatalf("transport = %+v, want external/trajecta", view.Stats.Transport)
	}
	if view.Stats.Transport.Connected == nil || !*view.Stats.Transport.Connected {
		t.Fatalf("connected = %v, want true", view.Stats.Transport.Connected)
	}
	if view.Stats.Transport.EmbeddedStoreDir != "" {
		t.Fatalf("external transport exposed embedded store dir %q", view.Stats.Transport.EmbeddedStoreDir)
	}
	if got := view.Stats.Transport.ExternalURL; strings.Contains(got, "secret") || strings.Contains(got, "topsecret") || !strings.Contains(got, "REDACTED") {
		t.Fatalf("external URL = %q, want credentials redacted", got)
	}
	if len(view.Stats.Topics) != 1 {
		t.Fatalf("topics = %+v, want one", view.Stats.Topics)
	}
	topic := view.Stats.Topics[0]
	if topic.Topic != "parse.fresh" || topic.Stream != "trajecta_parse_fresh" || topic.Subject != "trajecta.parse.fresh" ||
		topic.Messages != 3 || topic.Bytes != 256 || topic.Consumers != 1 || topic.Pending != 2 ||
		topic.AckPending != 1 || topic.Redelivered != 4 || topic.Consumer != "trajecta_parse_fresh_parse_workers" {
		t.Fatalf("topic = %+v, want the broker snapshot carried through", topic)
	}
}

func TestAnalysisQueueAPIStatsTransportByMode(t *testing.T) {
	st := analysisQueueTestStore(t)
	handler := analysisQueueAPIHandler(st, nil, analysisQueueOptions{
		transport: QueueTransport{
			Mode:             "embedded",
			StreamPrefix:     "trajecta",
			EmbeddedStoreDir: "/app/data/traces/queue",
			ExternalURL:      "nats://should-not-leak",
		},
		stats: &fakeQueueStatsProvider{snapshot: queue.BrokerStats{Connected: true}},
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings/analysis-queue?include_stats=true", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var view struct {
		Stats *analysisQueueStats `json:"stats"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.Stats == nil {
		t.Fatal("stats missing")
	}
	if view.Stats.Transport.Mode != "embedded" || view.Stats.Transport.EmbeddedStoreDir != "/app/data/traces/queue" {
		t.Fatalf("transport = %+v, want embedded store dir", view.Stats.Transport)
	}
	if view.Stats.Transport.ExternalURL != "" {
		t.Fatalf("embedded transport exposed external URL %q", view.Stats.Transport.ExternalURL)
	}
}

func TestAnalysisQueueAPIStatsFailureDegradesWithoutFailingThePage(t *testing.T) {
	st := analysisQueueTestStore(t)
	rawURL := "nats://user:secret@nats.example:4222"
	provider := &fakeQueueStatsProvider{
		snapshot: queue.BrokerStats{
			Connected: false,
			Topics: []queue.TopicStats{{
				Topic:   "parse.fresh",
				Stream:  "trajecta_parse_fresh",
				Subject: "trajecta.parse.fresh",
				// A differently normalised URL with an '@' inside the password
				// and a query token: the full token is parsed and redacted.
				Error: "dial nats://user:p@ss@nats.example:4222/status?token=topsecret: connection refused",
			}},
		},
		err: errors.New("dial " + rawURL + ": connection refused"),
	}
	handler := analysisQueueAPIHandler(st, nil, analysisQueueOptions{
		transport: QueueTransport{
			Mode:         "external",
			StreamPrefix: "trajecta",
			ExternalURL:  rawURL,
		},
		stats: provider,
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/settings/analysis-queue?include_stats=1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if strings.Contains(body, "secret") || strings.Contains(body, "p@ss") || strings.Contains(body, "topsecret") {
		t.Fatalf("broker error leaked credentials: %s", body)
	}
	var view struct {
		Stats *analysisQueueStats `json:"stats"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.Stats == nil {
		t.Fatal("stats missing")
	}
	if view.Stats.Error == "" || !strings.Contains(view.Stats.Error, "REDACTED") {
		t.Fatalf("stats.error = %q, want a redacted broker error", view.Stats.Error)
	}
	if view.Stats.Transport.Connected == nil || *view.Stats.Transport.Connected {
		t.Fatalf("connected = %v, want false", view.Stats.Transport.Connected)
	}
	if len(view.Stats.Topics) != 1 || view.Stats.Topics[0].Error == "" ||
		!strings.Contains(view.Stats.Topics[0].Error, "REDACTED") || strings.Contains(view.Stats.Topics[0].Error, "p@ss") {
		t.Fatalf("topics = %+v, want redacted per-topic error", view.Stats.Topics)
	}
}
