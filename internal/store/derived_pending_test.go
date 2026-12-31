package store

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func listAllPendingMarks(t *testing.T, st *Store) []derivedPendingRow {
	t.Helper()
	rows, err := st.listDerivedPending("", "", time.Time{}, false, 1000)
	if err != nil {
		t.Fatalf("listDerivedPending() error = %v", err)
	}
	return rows
}

// crashCloseStoreForTest closes the raw database handles without calling
// Store.Close, which would drain the derived-refresh marks. It simulates the
// process being killed after a business commit and before any refresh.
func crashCloseStoreForTest(t *testing.T, st *Store) {
	t.Helper()
	if st.db.readDB != nil {
		_ = st.db.readDB.Close()
	}
	if st.db.DB != nil {
		_ = st.db.DB.Close()
	}
	st.closed.Store(true)
}

// A log index write and its pending summary refresh mark commit in one
// transaction; the same is true for the project fact and its session rollup
// mark. Closing the process without flushing must not lose either mark: a fresh
// store over the same SQLite database applies them.
func TestPendingDerivedRefreshSurvivesCrashAndRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}

	base := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "crash-a.http", "session-crash", base, 200, 10, 10, true)
	writeSessionSummaryTestLog(t, st, dir, "crash-b.http", "session-crash", base.Add(time.Minute), 200, 20, 30, false)
	entry, err := st.GetByRequestID("crash-a.http")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if err := st.SaveObservationAndDerived(context.Background(), txTestObservation(entry.ID), nil, "session-crash", projectTestDeclaration("/repo/crash", "dsh_runtime_context")); err != nil {
		t.Fatalf("SaveObservationAndDerived() error = %v", err)
	}
	if marks := listAllPendingMarks(t, st); len(marks) != 2 {
		t.Fatalf("pending marks = %+v, want one session_summaries and one session_projects mark", marks)
	}
	if count := cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`); count != 0 {
		t.Fatalf("session_summaries rows before refresh = %d, want 0", count)
	}
	if count := cleanupCount(t, st, `SELECT COUNT(*) FROM session_projects`); count != 0 {
		t.Fatalf("session_projects rows before refresh = %d, want 0", count)
	}

	crashCloseStoreForTest(t, st)

	st2, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore(reopen) error = %v", err)
	}
	defer func() { _ = st2.Close() }()
	if marks := listAllPendingMarks(t, st2); len(marks) != 2 {
		t.Fatalf("pending marks after crash = %+v, want both marks to survive", marks)
	}
	if count := cleanupCount(t, st2, `SELECT COUNT(*) FROM session_summaries`); count != 0 {
		t.Fatalf("session_summaries rows after crash = %d, want 0 before refresh", count)
	}

	// The next process (its background worker on startup, or a synchronous
	// reader) finds the durable marks and rebuilds both read models.
	st2.FlushDerivedRefresh()
	if count := cleanupCount(t, st2, `SELECT COUNT(*) FROM derived_refresh_pending`); count != 0 {
		t.Fatalf("pending marks after flush = %d, want 0", count)
	}
	var (
		requests int
		tokens   int
	)
	if err := st2.db.QueryRow(`SELECT request_count, total_tokens FROM session_summaries WHERE session_id = ?`, "session-crash").Scan(&requests, &tokens); err != nil {
		t.Fatalf("query rebuilt session summary: %v", err)
	}
	if requests != 2 || tokens != 40 {
		t.Fatalf("rebuilt summary = requests:%d tokens:%d, want 2/40", requests, tokens)
	}
	rollup, ok, err := st2.GetSessionProject("session-crash")
	if err != nil || !ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v, want recovered rollup", ok, err)
	}
	if rollup.Root != "/repo/crash" || rollup.FirstTraceID != entry.ID {
		t.Fatalf("recovered project rollup = %+v, want root /repo/crash first trace %s", rollup, entry.ID)
	}
}

// The log row and its pending summary mark are one transaction: if the mark
// cannot be written, the log index row must not commit either. The same guard
// applies to a usage update, where the row already exists and the mark upsert is
// an UPDATE.
func TestLogWriteRollsBackWhenPendingMarkFails(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 30, 20, 30, 0, 0, time.UTC)
	if _, err := st.db.Exec(`CREATE TRIGGER fail_pending_insert BEFORE INSERT ON derived_refresh_pending BEGIN SELECT RAISE(ABORT, 'injected pending failure'); END`); err != nil {
		t.Fatalf("create pending insert trigger: %v", err)
	}
	if err := writePendingTestLog(t, st, dir, "pending-fail.http", "session-pending-fail", base); err == nil {
		t.Fatal("UpsertLogWithGrouping() accepted a failed pending mark write")
	}
	if count := cleanupCount(t, st, `SELECT COUNT(*) FROM logs`); count != 0 {
		t.Fatalf("logs rows after failed pending mark = %d, want 0 (rolled back)", count)
	}
	if count := st.derivedPendingCount(); count != 0 {
		t.Fatalf("pending marks after rollback = %d, want 0", count)
	}
	if _, err := st.db.Exec(`DROP TRIGGER fail_pending_insert`); err != nil {
		t.Fatalf("drop pending insert trigger: %v", err)
	}
	if err := writePendingTestLog(t, st, dir, "pending-fail.http", "session-pending-fail", base); err != nil {
		t.Fatalf("UpsertLogWithGrouping() after trigger removed error = %v", err)
	}
	entry, err := st.GetByRequestID("pending-fail.http")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if count := st.derivedPendingCount(); count != 1 {
		t.Fatalf("pending marks after successful log write = %d, want 1", count)
	}

	// A usage update writes the log change and bumps the existing mark in one
	// transaction; failing the mark update rolls the usage change back too.
	if _, err := st.db.Exec(`CREATE TRIGGER fail_pending_update BEFORE UPDATE ON derived_refresh_pending BEGIN SELECT RAISE(ABORT, 'injected pending update failure'); END`); err != nil {
		t.Fatalf("create pending update trigger: %v", err)
	}
	if err := st.UpdateLogUsage(entry.ID, recordfile.UsageInfo{TotalTokens: 42}); err == nil {
		t.Fatal("UpdateLogUsage() accepted a failed pending mark update")
	}
	var tokens int
	if err := st.db.QueryRow(`SELECT total_tokens FROM logs WHERE trace_id = ?`, entry.ID).Scan(&tokens); err != nil {
		t.Fatalf("query log tokens: %v", err)
	}
	if tokens != 10 {
		t.Fatalf("log total_tokens after failed pending update = %d, want the original 10", tokens)
	}
	marks := listAllPendingMarks(t, st)
	if len(marks) != 1 || marks[0].Revision != 1 {
		t.Fatalf("pending marks after failed update = %+v, want the original revision 1", marks)
	}
	if _, err := st.db.Exec(`DROP TRIGGER fail_pending_update`); err != nil {
		t.Fatalf("drop pending update trigger: %v", err)
	}
	if err := st.UpdateLogUsage(entry.ID, recordfile.UsageInfo{TotalTokens: 42}); err != nil {
		t.Fatalf("UpdateLogUsage() after trigger removed error = %v", err)
	}
	st.FlushDerivedRefresh()
	if err := st.db.QueryRow(`SELECT total_tokens FROM session_summaries WHERE session_id = ?`, "session-pending-fail").Scan(&tokens); err != nil {
		t.Fatalf("query rebuilt summary tokens: %v", err)
	}
	if tokens != 42 {
		t.Fatalf("rebuilt summary total_tokens = %d, want 42", tokens)
	}
}

// The observation/project transaction and its pending project mark are atomic:
// a failed mark insert rolls back the observation and project rows.
func TestObservationRollsBackWhenPendingMarkFails(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 30, 21, 0, 0, 0, time.UTC)
	if err := writePendingTestLog(t, st, dir, "obs-pending-fail.http", "session-obs-pending", base); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	st.FlushDerivedRefresh()
	entry, err := st.GetByRequestID("obs-pending-fail.http")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if _, err := st.db.Exec(`CREATE TRIGGER fail_pending_insert BEFORE INSERT ON derived_refresh_pending BEGIN SELECT RAISE(ABORT, 'injected pending failure'); END`); err != nil {
		t.Fatalf("create pending insert trigger: %v", err)
	}
	err = st.SaveObservationAndDerived(context.Background(), txTestObservation(entry.ID), nil, "session-obs-pending", projectTestDeclaration("/repo/obs-pending", "dsh_runtime_context"))
	if err == nil {
		t.Fatal("SaveObservationAndDerived() accepted a failed pending mark write")
	}
	if _, err := st.GetObservationSummary(entry.ID); err == nil {
		t.Fatal("observation survived a failed pending mark write")
	}
	if _, ok, err := st.GetTraceProject(entry.ID); err != nil || ok {
		t.Fatalf("trace project ok=%v err=%v, want none after rollback", ok, err)
	}
	if count := st.derivedPendingCount(); count != 0 {
		t.Fatalf("pending marks after observation rollback = %d, want 0", count)
	}

	if _, err := st.db.Exec(`DROP TRIGGER fail_pending_insert`); err != nil {
		t.Fatalf("drop pending insert trigger: %v", err)
	}
	if err := st.SaveObservationAndDerived(context.Background(), txTestObservation(entry.ID), nil, "session-obs-pending", projectTestDeclaration("/repo/obs-pending", "dsh_runtime_context")); err != nil {
		t.Fatalf("SaveObservationAndDerived() after trigger removed error = %v", err)
	}
	marks := listAllPendingMarks(t, st)
	if len(marks) != 1 || marks[0].Kind != derivedKindSessionProjects {
		t.Fatalf("pending marks after successful observation = %+v, want one session_projects mark", marks)
	}
	rollup, ok, err := st.GetSessionProject("session-obs-pending")
	if err != nil || !ok || rollup.Root != "/repo/obs-pending" {
		t.Fatalf("GetSessionProject() = %+v ok=%v err=%v, want /repo/obs-pending", rollup, ok, err)
	}
}

func writePendingTestLog(t *testing.T, st *Store, dir, name, sessionID string, at time.Time) error {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatalf("write cassette %s: %v", name, err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     name,
			Time:          at,
			Model:         "gpt-test",
			Provider:      "openai_compatible",
			Operation:     "responses",
			Endpoint:      "/v1/responses",
			URL:           "/v1/responses",
			Method:        http.MethodPost,
			StatusCode:    http.StatusOK,
			DurationMs:    100,
			TTFTMs:        20,
			ClientIP:      "127.0.0.1",
			ContentLength: 4,
		},
		Usage: recordfile.UsageInfo{TotalTokens: 10},
	}
	return st.UpsertLogWithGrouping(path, header, GroupingInfo{SessionID: sessionID, SessionSource: "test"})
}

// Marks are deduplicated by (kind, session), so many traces and both kinds for
// the same session collapse into one pending row each. One worker batch rebuilds
// each affected session once for summaries and once for projects, not once per
// trace.
func TestBackgroundWorkerMergesPendingMarksPerSession(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 30, 11, 0, 0, 0, time.UTC)
	type logSpec struct {
		name       string
		session    string
		tokens     int
		project    string
		recordedAt time.Time
	}
	specs := []logSpec{
		{name: "merge-a1.http", session: "session-merge-a", tokens: 10, project: "/repo/merge-a", recordedAt: base},
		{name: "merge-a2.http", session: "session-merge-a", tokens: 20, project: "/repo/merge-a", recordedAt: base.Add(time.Minute)},
		{name: "merge-a3.http", session: "session-merge-a", tokens: 30, project: "/repo/merge-a", recordedAt: base.Add(2 * time.Minute)},
		{name: "merge-a4.http", session: "session-merge-a", tokens: 40, project: "/repo/merge-a", recordedAt: base.Add(3 * time.Minute)},
		{name: "merge-b1.http", session: "session-merge-b", tokens: 50, project: "/repo/merge-b", recordedAt: base.Add(4 * time.Minute)},
		{name: "merge-b2.http", session: "session-merge-b", tokens: 60, project: "/repo/merge-b", recordedAt: base.Add(5 * time.Minute)},
	}
	for _, spec := range specs {
		writeSessionSummaryTestLog(t, st, dir, spec.name, spec.session, spec.recordedAt, 200, 10, spec.tokens, false)
		entry, err := st.GetByRequestID(spec.name)
		if err != nil {
			t.Fatalf("GetByRequestID(%s) error = %v", spec.name, err)
		}
		if err := st.SaveObservationAndDerived(context.Background(), txTestObservation(entry.ID), nil, spec.session, projectTestDeclaration(spec.project, "dsh_runtime_context")); err != nil {
			t.Fatalf("SaveObservationAndDerived(%s) error = %v", spec.name, err)
		}
	}

	// Two sessions x two kinds: the write count (six logs, six observations) must
	// not leak into the pending table.
	marks := listAllPendingMarks(t, st)
	if len(marks) != 4 {
		t.Fatalf("pending marks = %+v, want 4 (2 sessions x 2 kinds)", marks)
	}
	if count := cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`); count != 0 {
		t.Fatalf("session_summaries rows before worker = %d, want 0", count)
	}
	if count := cleanupCount(t, st, `SELECT COUNT(*) FROM session_projects`); count != 0 {
		t.Fatalf("session_projects rows before worker = %d, want 0", count)
	}

	st.shared.derivedSummaryRebuilds.Store(0)
	st.shared.derivedProjectRebuilds.Store(0)
	st.StartDerivedRefresh()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if st.derivedPendingCount() == 0 &&
			cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`) == 2 &&
			cleanupCount(t, st, `SELECT COUNT(*) FROM session_projects`) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker did not drain batch; pending=%d summaries=%d projects=%d",
				st.derivedPendingCount(),
				cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`),
				cleanupCount(t, st, `SELECT COUNT(*) FROM session_projects`))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := st.shared.derivedSummaryRebuilds.Load(); got != 2 {
		t.Fatalf("session summary rebuilds = %d, want 2 (one per session)", got)
	}
	if got := st.shared.derivedProjectRebuilds.Load(); got != 2 {
		t.Fatalf("session project rebuilds = %d, want 2 (one per session)", got)
	}
	type summaryWant struct {
		requests int
		tokens   int
	}
	for session, want := range map[string]summaryWant{
		"session-merge-a": {requests: 4, tokens: 100},
		"session-merge-b": {requests: 2, tokens: 110},
	} {
		var requests, tokens int
		if err := st.db.QueryRow(`SELECT request_count, total_tokens FROM session_summaries WHERE session_id = ?`, session).Scan(&requests, &tokens); err != nil {
			t.Fatalf("query summary %s: %v", session, err)
		}
		if requests != want.requests || tokens != want.tokens {
			t.Fatalf("summary %s = requests:%d tokens:%d, want %d/%d", session, requests, tokens, want.requests, want.tokens)
		}
	}
	for session, root := range map[string]string{
		"session-merge-a": "/repo/merge-a",
		"session-merge-b": "/repo/merge-b",
	} {
		rollup, ok, err := st.GetSessionProject(session)
		if err != nil || !ok {
			t.Fatalf("GetSessionProject(%s) ok=%v err=%v", session, ok, err)
		}
		if rollup.Root != root {
			t.Fatalf("session %s root = %q, want %q", session, rollup.Root, root)
		}
	}
}

// A failed rebuild leaves the mark in place with attempts/backoff recorded, and
// the worker retries automatically once the failure clears.
func TestDerivedRefreshFailureBacksOffAndRetries(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()
	st.shared.derivedMu.Lock()
	st.shared.derivedRetryBase = 15 * time.Millisecond
	st.shared.derivedMu.Unlock()

	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "retry-a.http", "session-retry", base, 200, 10, 10, false)
	if _, err := st.db.Exec(`CREATE TRIGGER fail_summary_insert BEFORE INSERT ON session_summaries BEGIN SELECT RAISE(ABORT, 'injected summary failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}

	st.StartDerivedRefresh()
	deadline := time.Now().Add(5 * time.Second)
	var failed derivedPendingRow
	for {
		marks := listAllPendingMarks(t, st)
		if len(marks) == 1 && marks[0].Attempts >= 2 {
			failed = marks[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker did not retry the failed mark; marks = %+v", marks)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if failed.Kind != derivedKindSessionSummaries || failed.Key != "session-retry" {
		t.Fatalf("failed mark = %+v, want session_summaries/session-retry", failed)
	}
	if !strings.Contains(failed.LastError, "injected summary failure") {
		t.Fatalf("last_error = %q, want the injected failure", failed.LastError)
	}
	if count := cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`); count != 0 {
		t.Fatalf("session_summaries rows during failure = %d, want 0", count)
	}

	if _, err := st.db.Exec(`DROP TRIGGER fail_summary_insert`); err != nil {
		t.Fatalf("drop failure trigger: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		if st.derivedPendingCount() == 0 && cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker did not recover after the failure cleared; marks = %+v", listAllPendingMarks(t, st))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The same guarantee for session_projects, and a synchronous read retries a mark
// that is currently in retry backoff because the read path must be consistent.
func TestSessionProjectFailureKeepsMarkAndRetries(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "project-fail.http", "session-project-fail", base, 200, 10, 10, false)
	entry, err := st.GetByRequestID("project-fail.http")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if err := st.SaveObservationAndDerived(context.Background(), txTestObservation(entry.ID), nil, "session-project-fail", projectTestDeclaration("/repo/project-fail", "dsh_runtime_context")); err != nil {
		t.Fatalf("SaveObservationAndDerived() error = %v", err)
	}
	if _, err := st.db.Exec(`CREATE TRIGGER fail_project_insert BEFORE INSERT ON session_projects BEGIN SELECT RAISE(ABORT, 'injected project failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}

	// The summary rebuild succeeds; the project rebuild fails and keeps only its
	// own mark with retry state.
	st.FlushDerivedRefresh()
	marks := listAllPendingMarks(t, st)
	if len(marks) != 1 || marks[0].Kind != derivedKindSessionProjects || marks[0].Attempts != 1 {
		t.Fatalf("pending marks after partial failure = %+v, want one session_projects mark at attempt 1", marks)
	}
	if !strings.Contains(marks[0].LastError, "injected project failure") {
		t.Fatalf("last_error = %q, want the injected project failure", marks[0].LastError)
	}
	if count := cleanupCount(t, st, `SELECT COUNT(*) FROM session_projects`); count != 0 {
		t.Fatalf("session_projects rows after failed rebuild = %d, want 0", count)
	}

	// A synchronous read ignores the retry backoff and retries immediately.
	if _, err := st.db.Exec(`DROP TRIGGER fail_project_insert`); err != nil {
		t.Fatalf("drop failure trigger: %v", err)
	}
	rollup, ok, err := st.GetSessionProject("session-project-fail")
	if err != nil || !ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v, want a retried rollup", ok, err)
	}
	if rollup.Root != "/repo/project-fail" {
		t.Fatalf("rollup root = %q, want /repo/project-fail", rollup.Root)
	}
	if count := st.derivedPendingCount(); count != 0 {
		t.Fatalf("pending marks after synchronous read retry = %d, want 0", count)
	}
}

// Without a background worker, project reads are still consistent with
// preceding writes: both the single-session getter and the list path drain the
// durable marks before answering.
func TestDerivedProjectReadsFlushWhenNoWorker(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "read-a.http", "session-read-a", base, 200, 10, 10, false)
	entryA, err := st.GetByRequestID("read-a.http")
	if err != nil {
		t.Fatalf("GetByRequestID(read-a) error = %v", err)
	}
	if err := st.SaveTraceProject(entryA.ID, "session-read-a", projectTestDeclaration("/repo/read-a", "dsh_runtime_context")); err != nil {
		t.Fatalf("SaveTraceProject(read-a) error = %v", err)
	}
	rollup, ok, err := st.GetSessionProject("session-read-a")
	if err != nil || !ok || rollup.Root != "/repo/read-a" {
		t.Fatalf("GetSessionProject() = %+v ok=%v err=%v, want /repo/read-a", rollup, ok, err)
	}
	if count := st.derivedPendingCount(); count != 0 {
		t.Fatalf("pending marks after GetSessionProject = %d, want 0", count)
	}

	writeSessionSummaryTestLog(t, st, dir, "read-b.http", "session-read-b", base.Add(time.Minute), 200, 10, 10, false)
	entryB, err := st.GetByRequestID("read-b.http")
	if err != nil {
		t.Fatalf("GetByRequestID(read-b) error = %v", err)
	}
	if err := st.SaveTraceProject(entryB.ID, "session-read-b", projectTestDeclaration("/repo/read-b", "dsh_runtime_context")); err != nil {
		t.Fatalf("SaveTraceProject(read-b) error = %v", err)
	}
	if count := st.derivedPendingCount(); count == 0 {
		t.Fatal("project write did not leave a pending mark before the list read")
	}
	page, err := st.ListProjects(ProjectFilter{})
	if err != nil {
		t.Fatalf("ListProjects() error = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("ListProjects() total = %d, want 2", page.Total)
	}
	if count := st.derivedPendingCount(); count != 0 {
		t.Fatalf("pending marks after ListProjects = %d, want 0", count)
	}
}

// Once the background worker owns the marks, reads must not drain them: the
// page answers from what is already built, and the worker catches up.
func TestAsyncDerivedReadsDoNotFlushPendingMarks(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()
	st.StartDerivedRefresh()
	st.StopDerivedRefresh() // async stays latched, no worker is running

	base := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "async-read.http", "session-async-read", base, 200, 10, 10, false)
	entry, err := st.GetByRequestID("async-read.http")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if err := st.SaveTraceProject(entry.ID, "session-async-read", projectTestDeclaration("/repo/async-read", "dsh_runtime_context")); err != nil {
		t.Fatalf("SaveTraceProject() error = %v", err)
	}
	if _, ok, err := st.GetSessionProject("session-async-read"); err != nil || ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v, want no rollup before the worker runs", ok, err)
	}
	if _, err := st.ListProjects(ProjectFilter{}); err != nil {
		t.Fatalf("ListProjects() error = %v", err)
	}
	if _, err := st.GetSession("session-async-read"); err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	if count := st.derivedPendingCount(); count == 0 {
		t.Fatal("a read drained the pending marks while the background worker owned them")
	}

	st.StartDerivedRefresh()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if st.derivedPendingCount() == 0 &&
			cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`) == 1 &&
			cleanupCount(t, st, `SELECT COUNT(*) FROM session_projects`) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("restarted worker did not drain marks; pending=%d", st.derivedPendingCount())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Close stops the worker and drains pending marks even when async mode is
// latched, so a clean shutdown does not leave fresh work for the next start.
func TestCloseDrainsPendingDerivedRefresh(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	st.StartDerivedRefresh()
	st.StopDerivedRefresh()

	base := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "close-drain.http", "session-close-drain", base, 200, 10, 10, false)
	entry, err := st.GetByRequestID("close-drain.http")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if err := st.SaveTraceProject(entry.ID, "session-close-drain", projectTestDeclaration("/repo/close-drain", "dsh_runtime_context")); err != nil {
		t.Fatalf("SaveTraceProject() error = %v", err)
	}
	if st.derivedPendingCount() == 0 {
		t.Fatal("no pending marks to drain on Close")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	st2, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore(reopen) error = %v", err)
	}
	defer func() { _ = st2.Close() }()
	if count := cleanupCount(t, st2, `SELECT COUNT(*) FROM derived_refresh_pending`); count != 0 {
		t.Fatalf("pending marks after Close = %d, want 0", count)
	}
	if count := cleanupCount(t, st2, `SELECT COUNT(*) FROM session_summaries`); count != 1 {
		t.Fatalf("session_summaries rows after Close = %d, want 1", count)
	}
	if count := cleanupCount(t, st2, `SELECT COUNT(*) FROM session_projects`); count != 1 {
		t.Fatalf("session_projects rows after Close = %d, want 1", count)
	}
}

// A failed drain during Close must keep the mark so the next process retries
// instead of leaving the read model permanently stale.
func TestCloseKeepsPendingMarkWhenRefreshFails(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	base := time.Date(2026, 12, 30, 17, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "close-fail.http", "session-close-fail", base, 200, 10, 10, false)
	if _, err := st.db.Exec(`CREATE TRIGGER fail_summary_insert BEFORE INSERT ON session_summaries BEGIN SELECT RAISE(ABORT, 'injected close failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	st2, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore(reopen) error = %v", err)
	}
	defer func() { _ = st2.Close() }()
	marks := listAllPendingMarks(t, st2)
	if len(marks) != 1 || marks[0].Kind != derivedKindSessionSummaries || marks[0].Attempts == 0 {
		t.Fatalf("pending marks after failed Close = %+v, want one failed session_summaries mark", marks)
	}
	if !strings.Contains(marks[0].LastError, "injected close failure") {
		t.Fatalf("last_error = %q, want the injected failure", marks[0].LastError)
	}
	if count := cleanupCount(t, st2, `SELECT COUNT(*) FROM session_summaries`); count != 0 {
		t.Fatalf("session_summaries rows after failed Close = %d, want 0", count)
	}

	// The next process can repair the failure and apply the durable mark.
	if _, err := st2.db.Exec(`DROP TRIGGER fail_summary_insert`); err != nil {
		t.Fatalf("drop failure trigger: %v", err)
	}
	st2.FlushDerivedRefresh()
	if count := st2.derivedPendingCount(); count != 0 {
		t.Fatalf("pending marks after recovery = %d, want 0", count)
	}
	if count := cleanupCount(t, st2, `SELECT COUNT(*) FROM session_summaries`); count != 1 {
		t.Fatalf("session_summaries rows after recovery = %d, want 1", count)
	}
}

// A writer that commits a newer change while a rebuild is starting must not be
// overwritten by the older snapshot, and its mark must not be dropped. The
// rebuild waits for the pending-row lock, reads the committed facts, and the
// final read model includes the newer write.
func TestDerivedRefreshDoesNotOverwriteAConcurrentWrite(t *testing.T) {
	dir := t.TempDir()
	st1, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st1.Close() }()
	base := time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st1, dir, "race.http", "session-race", base, 200, 10, 10, false)
	entry, err := st1.GetByRequestID("race.http")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}

	// A second handle on the same database stands in for a concurrent writer.
	st2, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore(writer) error = %v", err)
	}
	defer func() { _ = st2.Close() }()
	tx, err := st2.db.Begin()
	if err != nil {
		t.Fatalf("begin writer tx: %v", err)
	}
	if _, err := st2.execTx(tx, `UPDATE logs SET total_tokens = 99 WHERE trace_id = ?`, entry.ID); err != nil {
		_ = tx.Rollback()
		t.Fatalf("update log token usage: %v", err)
	}
	if _, err := st2.execTx(tx, `
		UPDATE derived_refresh_pending
		SET revision = revision + 1, next_attempt_at = ?
		WHERE kind = ? AND target_key = ?
	`, time.Now().UTC(), derivedKindSessionSummaries, "session-race"); err != nil {
		_ = tx.Rollback()
		t.Fatalf("bump pending revision: %v", err)
	}

	done := make(chan struct{})
	go func() {
		st1.flushDerivedRefresh()
		close(done)
	}()
	select {
	case <-done:
		_ = tx.Rollback()
		t.Fatal("rebuild completed while the newer write transaction was still open")
	case <-time.After(100 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit writer tx: %v", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("rebuild did not finish after the newer write committed")
	}

	if count := st1.derivedPendingCount(); count != 0 {
		t.Fatalf("pending marks after concurrent rebuild = %d, want 0", count)
	}
	var tokens int
	if err := st1.db.QueryRow(`SELECT total_tokens FROM session_summaries WHERE session_id = ?`, "session-race").Scan(&tokens); err != nil {
		t.Fatalf("query rebuilt summary: %v", err)
	}
	if tokens != 99 {
		t.Fatalf("session summary total_tokens = %d, want the concurrent write's 99", tokens)
	}
}

// A read must not write when it is already inside a caller's transaction; the
// drain is skipped for transaction-scoped views and the outer transaction owns
// the pending marks it writes.
func TestTransactionScopedStoreDoesNotDrainDerivedRefresh(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()
	base := time.Date(2026, 12, 30, 19, 0, 0, 0, time.UTC)
	writeSessionSummaryTestLog(t, st, dir, "tx-scoped.http", "session-tx-scoped", base, 200, 10, 10, false)

	err = st.ConfigurationTransaction(context.Background(), func(tx *Store, commit func() error) error {
		if !tx.TransactionScoped() {
			t.Fatal("callback store is not transaction-scoped")
		}
		tx.flushDerivedRefresh()
		if count := cleanupCount(t, st, `SELECT COUNT(*) FROM session_summaries`); count != 0 {
			t.Fatalf("transaction-scoped flush wrote session_summaries: %d rows", count)
		}
		return commit()
	})
	if err != nil {
		t.Fatalf("ConfigurationTransaction() error = %v", err)
	}
	if count := st.derivedPendingCount(); count != 1 {
		t.Fatalf("pending marks after scoped no-op = %d, want 1", count)
	}
}
