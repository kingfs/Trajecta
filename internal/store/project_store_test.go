package store

import (
	"errors"
	"testing"
	"time"
)

type storeEntry struct {
	traceID   string
	sessionID string
}

func projectTestDeclaration(root string, source string) *ProjectRecord {
	return &ProjectRecord{Root: root, RootKey: root, Source: source}
}

// A session keeps the project it started in, remembers the latest declaration
// and counts the changes, even when the parse jobs land out of order: the order
// comes from the trace time, not from the write order.
func TestSessionProjectRollupUsesTraceOrder(t *testing.T) {
	st := configTransactionTestStore(t)
	base := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	first := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-first", sessionID: "s-rollup", recordedAt: base,
	})
	second := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-second", sessionID: "s-rollup", recordedAt: base.Add(2 * time.Hour),
	})

	// The later trace is indexed before the earlier one on purpose.
	if err := st.SaveTraceProject(second.ID, "s-rollup", projectTestDeclaration("/repo/two", "dsh_runtime_context")); err != nil {
		t.Fatalf("save second project: %v", err)
	}
	if err := st.RebuildSessionProject("s-rollup"); err != nil {
		t.Fatalf("rebuild after second: %v", err)
	}
	rollup, ok, err := st.GetSessionProject("s-rollup")
	if err != nil || !ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v", ok, err)
	}
	if rollup.Root != "/repo/two" || rollup.SwitchCount != 0 {
		t.Fatalf("after first declaration: root=%q switches=%d", rollup.Root, rollup.SwitchCount)
	}

	if err := st.SaveTraceProject(first.ID, "s-rollup", projectTestDeclaration("/repo/one", "dsh_runtime_context")); err != nil {
		t.Fatalf("save first project: %v", err)
	}
	if err := st.RebuildSessionProject("s-rollup"); err != nil {
		t.Fatalf("rebuild after first: %v", err)
	}
	rollup, ok, err = st.GetSessionProject("s-rollup")
	if err != nil || !ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v", ok, err)
	}
	if rollup.Root != "/repo/one" || rollup.RootKey != "/repo/one" || rollup.Source != "dsh_runtime_context" {
		t.Fatalf("rollup root=%q key=%q source=%q, want the earliest trace", rollup.Root, rollup.RootKey, rollup.Source)
	}
	if rollup.LatestRoot != "/repo/two" || rollup.SwitchCount != 1 {
		t.Fatalf("latest=%q switches=%d, want /repo/two and 1", rollup.LatestRoot, rollup.SwitchCount)
	}
	if rollup.FirstTraceID != first.ID {
		t.Fatalf("first trace = %q, want %q", rollup.FirstTraceID, first.ID)
	}
}

// Re-parsing a trace that no longer declares anything must remove its row
// rather than leave the old project behind.
func TestSaveTraceProjectNilRemovesDeclaration(t *testing.T) {
	st := configTransactionTestStore(t)
	entry := cleanupInsertLog(t, st, cleanupLogSpec{requestID: "project-clear", sessionID: "s-clear"})
	if err := st.SaveTraceProject(entry.ID, "s-clear", projectTestDeclaration("/repo/one", "claude_env")); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := st.SaveTraceProject(entry.ID, "s-clear", nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, ok, err := st.GetTraceProject(entry.ID); err != nil || ok {
		t.Fatalf("GetTraceProject() ok=%v err=%v, want absent", ok, err)
	}
	if err := st.RebuildSessionProject("s-clear"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if _, ok, err := st.GetSessionProject("s-clear"); err != nil || ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v, want absent after the declaration was cleared", ok, err)
	}
}

// The project page aggregates sessions per root and reports how much of the
// window it could attribute instead of hiding the sessions it could not.
func TestListProjectsAggregatesAndReportsCoverage(t *testing.T) {
	st := configTransactionTestStore(t)
	base := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	sessions := []struct {
		sessionID string
		requestID string
		root      string
	}{
		{"s-alpha", "project-alpha", "/repo/shared"},
		{"s-beta", "project-beta", "/repo/shared"},
		{"s-gamma", "project-gamma", "/repo/other"},
		{"s-anon", "project-anon", ""},
	}
	for index, item := range sessions {
		entry := cleanupInsertLog(t, st, cleanupLogSpec{
			requestID:  item.requestID,
			sessionID:  item.sessionID,
			recordedAt: base.Add(time.Duration(index) * time.Minute),
			statusCode: 200,
		})
		if item.root == "" {
			continue
		}
		if err := st.SaveTraceProject(entry.ID, item.sessionID, projectTestDeclaration(item.root, "dsh_runtime_context")); err != nil {
			t.Fatalf("save project for %s: %v", item.sessionID, err)
		}
		if err := st.RebuildSessionProject(item.sessionID); err != nil {
			t.Fatalf("rebuild %s: %v", item.sessionID, err)
		}
	}
	// Deliberately no RebuildSessionSummaries: the page aggregates logs, so a
	// deployment that never backfilled the summary read model still sees it.
	page, err := st.ListProjects(ProjectFilter{})
	if err != nil {
		t.Fatalf("ListProjects(): %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("Total = %d, want 2 projects", page.Total)
	}
	if page.IdentifiedSessions != 3 || page.TotalSessions != 4 {
		t.Fatalf("coverage = %d/%d, want 3/4", page.IdentifiedSessions, page.TotalSessions)
	}
	byRoot := map[string]ProjectSummary{}
	for _, item := range page.Items {
		byRoot[item.RootKey] = item
	}
	shared := byRoot["/repo/shared"]
	if shared.SessionCount != 2 || shared.RequestCount != 2 {
		t.Fatalf("shared project = %d sessions / %d requests, want 2/2", shared.SessionCount, shared.RequestCount)
	}
	if len(shared.Sources) != 1 || shared.Sources[0] != "dsh_runtime_context" {
		t.Fatalf("shared sources = %v", shared.Sources)
	}
	if _, ok := byRoot["/repo/other"]; !ok {
		t.Fatalf("missing /repo/other in %v", byRoot)
	}
	if page.Items[0].RootKey != "/repo/shared" {
		t.Fatalf("first project = %q, want the one with more sessions", page.Items[0].RootKey)
	}
}

// The project filter has to answer the same sessions on both session read
// paths; the summary row cannot see a per-request declaration, so the predicate
// comes from session_projects in both.
func TestSessionProjectFilterAgreesAcrossReadPaths(t *testing.T) {
	st := configTransactionTestStore(t)
	base := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
	alpha := cleanupInsertLog(t, st, cleanupLogSpec{requestID: "filter-alpha", sessionID: "s-alpha", recordedAt: base, statusCode: 200})
	cleanupInsertLog(t, st, cleanupLogSpec{requestID: "filter-beta", sessionID: "s-beta", recordedAt: base.Add(time.Minute), statusCode: 200})
	if err := st.SaveTraceProject(alpha.ID, "s-alpha", projectTestDeclaration("/repo/alpha", "codex_env")); err != nil {
		t.Fatalf("save project: %v", err)
	}
	if err := st.RebuildSessionProject("s-alpha"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if err := st.RebuildSessionSummaries(); err != nil {
		t.Fatalf("rebuild summaries: %v", err)
	}

	filter := ListFilter{Project: "/repo/alpha"}
	listSessions := func(fromSummaries bool) []string {
		st.useSessionSummaryRead = fromSummaries
		defer func() { st.useSessionSummaryRead = false }()
		result, err := st.ListSessionPage(1, 50, filter)
		if err != nil {
			t.Fatalf("ListSessionPage(summaries=%v): %v", fromSummaries, err)
		}
		ids := make([]string, 0, len(result.Items))
		for _, item := range result.Items {
			ids = append(ids, item.SessionID)
		}
		return ids
	}

	for _, fromSummaries := range []bool{false, true} {
		ids := listSessions(fromSummaries)
		if len(ids) != 1 || ids[0] != "s-alpha" {
			t.Fatalf("summaries=%v: sessions = %v, want [s-alpha]", fromSummaries, ids)
		}
	}
}

// Backfill queues only traces without a project row, and never doubles a job
// that is already queued for the same trace.
func TestEnqueueProjectBackfillSkipsIndexedTraces(t *testing.T) {
	st := configTransactionTestStore(t)
	indexed := cleanupInsertLog(t, st, cleanupLogSpec{requestID: "backfill-indexed", sessionID: "s-one"})
	pending := cleanupInsertLog(t, st, cleanupLogSpec{requestID: "backfill-pending", sessionID: "s-two"})
	if err := st.SaveTraceProject(indexed.ID, "s-one", projectTestDeclaration("/repo/one", "dsh_runtime_context")); err != nil {
		t.Fatalf("save project: %v", err)
	}

	queued, err := st.EnqueueProjectBackfill(time.Time{}, 50)
	if err != nil {
		t.Fatalf("EnqueueProjectBackfill(): %v", err)
	}
	if queued != 1 {
		t.Fatalf("queued = %d, want 1", queued)
	}
	jobs, err := st.ListParseJobs("queued", 50)
	if err != nil {
		t.Fatalf("ListParseJobs(): %v", err)
	}
	if len(jobs) != 1 || jobs[0].TraceID != pending.ID {
		t.Fatalf("jobs = %+v, want only %s", jobs, pending.ID)
	}
	// A second run sees the queued job and does not add another.
	if queued, err = st.EnqueueProjectBackfill(time.Time{}, 50); err != nil || queued != 0 {
		t.Fatalf("second run queued=%d err=%v, want 0", queued, err)
	}
}

// A session is in the window when it has a request at or after the window
// start, and its counts cover the whole session - the same rule the session
// row follows, so the project row and the sessions it opens agree.
func TestListProjectsWindowCountsWholeSession(t *testing.T) {
	st := configTransactionTestStore(t)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	old := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "window-old",
		sessionID:  "s-window",
		recordedAt: now.Add(-48 * time.Hour),
		statusCode: 200,
	})
	recent := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "window-recent",
		sessionID:  "s-window",
		recordedAt: now.Add(-2 * time.Hour),
		statusCode: 200,
	})
	// Same project, but only activity outside the window: it must not appear.
	cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "window-stale",
		sessionID:  "s-stale",
		recordedAt: now.Add(-72 * time.Hour),
		statusCode: 200,
	})

	if err := st.SaveTraceProject(old.ID, "s-window", projectTestDeclaration("/repo/window", "codex_env")); err != nil {
		t.Fatalf("save project: %v", err)
	}
	if err := st.RebuildSessionProject("s-window"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	_ = recent

	page, err := st.ListProjects(ProjectFilter{Since: now.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("ListProjects(): %v", err)
	}
	if page.TotalSessions != 1 || page.IdentifiedSessions != 1 {
		t.Fatalf("coverage = %d/%d, want 1/1 (only the active session)", page.IdentifiedSessions, page.TotalSessions)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("projects = %+v", page.Items)
	}
	if got := page.Items[0].RequestCount; got != 2 {
		t.Fatalf("request_count = %d, want the whole session's 2 requests", got)
	}
}

// A trace cleanup deletes the project row with the trace and repairs the
// session rollup in the same transaction, so a deleted request cannot leave a
// stale attribution behind.
func TestRequestCleanupRemovesProjectAttribution(t *testing.T) {
	st := configTransactionTestStore(t)
	entry := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "cleanup-project",
		sessionID:  "s-cleanup",
		statusCode: 404,
	})
	if err := st.SaveTraceProject(entry.ID, "s-cleanup", projectTestDeclaration("/repo/cleanup", "claude_env")); err != nil {
		t.Fatalf("save project: %v", err)
	}
	if err := st.RebuildSessionProject("s-cleanup"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if _, ok, err := st.GetSessionProject("s-cleanup"); err != nil || !ok {
		t.Fatalf("precondition: session rollup ok=%v err=%v", ok, err)
	}

	if _, err := st.ApplyRequestCleanup(RequestCleanupFilter{StatusCodes: []int{404}}, RequestCleanupApplyOptions{}); err != nil {
		t.Fatalf("ApplyRequestCleanup(): %v", err)
	}
	if _, ok, err := st.GetTraceProject(entry.ID); err != nil || ok {
		t.Fatalf("trace project survived cleanup: ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetSessionProject("s-cleanup"); err != nil || ok {
		t.Fatalf("session rollup survived cleanup: ok=%v err=%v", ok, err)
	}
}

// A rejected declaration is stored and reported for detection health, but it
// never attributes a session: a placeholder or an unreadable block is not a
// project.
func TestRejectedProjectRecordIsReportedWithoutAttribution(t *testing.T) {
	st := configTransactionTestStore(t)
	base := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	declared := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-declared", sessionID: "s-declared", recordedAt: base, statusCode: 200,
	})
	rejected := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-rejected", sessionID: "s-rejected", recordedAt: base.Add(time.Minute), statusCode: 200,
	})
	if _, err := st.db.Exec(`UPDATE logs SET client_harness = ? WHERE trace_id = ?`, "codex-cli", rejected.ID); err != nil {
		t.Fatalf("set harness: %v", err)
	}
	if err := st.SaveTraceProject(declared.ID, "s-declared", projectTestDeclaration("/repo/declared", "dsh_runtime_context")); err != nil {
		t.Fatalf("save declared: %v", err)
	}
	if err := st.SaveTraceProject(rejected.ID, "s-rejected", &ProjectRecord{
		Rejected: true,
		Source:   "codex_env",
		Reason:   "unreadable",
		Evidence: "<environment_context> without <cwd>",
	}); err != nil {
		t.Fatalf("save rejected: %v", err)
	}
	if err := st.RebuildSessionProject("s-declared"); err != nil {
		t.Fatalf("rebuild declared: %v", err)
	}
	if err := st.RebuildSessionProject("s-rejected"); err != nil {
		t.Fatalf("rebuild rejected: %v", err)
	}

	if _, ok, err := st.GetSessionProject("s-rejected"); err != nil || ok {
		t.Fatalf("rejected session got an attribution: ok=%v err=%v", ok, err)
	}
	record, ok, err := st.GetTraceProject(rejected.ID)
	if err != nil || !ok {
		t.Fatalf("GetTraceProject() ok=%v err=%v", ok, err)
	}
	if record.Status != ProjectRejected || record.Reason != "unreadable" || record.Evidence == "" {
		t.Fatalf("record = %+v", record)
	}

	report, err := st.ProjectDetectionReport(ProjectDetectionFilter{})
	if err != nil {
		t.Fatalf("ProjectDetectionReport(): %v", err)
	}
	if report.Declared != 1 || report.Rejected != 1 {
		t.Fatalf("report = %+v, want 1 declared / 1 rejected", report)
	}
	if len(report.ByReason) != 1 || report.ByReason[0].Label != "unreadable" || report.ByReason[0].Count != 1 {
		t.Fatalf("by reason = %+v", report.ByReason)
	}
	foundHarness := false
	for _, harness := range report.ByHarness {
		if harness.Harness == "codex-cli" && harness.Rejected == 1 {
			foundHarness = true
		}
	}
	if !foundHarness {
		t.Fatalf("by harness = %+v, want codex-cli with 1 rejection", report.ByHarness)
	}
	if len(report.Recent) != 1 || report.Recent[0].TraceID != rejected.ID {
		t.Fatalf("recent = %+v", report.Recent)
	}
}

// The detection report's Since filter must compare against the timestamp
// format the log index actually stores. SQLite keeps recorded_at as the
// canonical timeLayout string, so binding a time.Time directly compared
// unrelated string shapes and could drop or keep the wrong rows; the bound
// value has to be formatted the same way the write path formats it.
func TestProjectDetectionReportSinceComparesStoredTimestampFormat(t *testing.T) {
	st := configTransactionTestStore(t)
	base := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	old := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-since-old", sessionID: "s-since-old", recordedAt: base, statusCode: 200,
	})
	boundary := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-since-boundary", sessionID: "s-since-boundary", recordedAt: base.Add(time.Hour), statusCode: 200,
	})
	recent := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-since-recent", sessionID: "s-since-recent", recordedAt: base.Add(2 * time.Hour), statusCode: 200,
	})
	if err := st.SaveTraceProject(old.ID, "s-since-old", &ProjectRecord{
		Rejected: true, Source: "codex_env", Reason: "outside_window", Evidence: "old",
	}); err != nil {
		t.Fatalf("save old rejected: %v", err)
	}
	if err := st.SaveTraceProject(boundary.ID, "s-since-boundary", projectTestDeclaration("/repo/boundary", "dsh_runtime_context")); err != nil {
		t.Fatalf("save boundary declared: %v", err)
	}
	if err := st.SaveTraceProject(recent.ID, "s-since-recent", &ProjectRecord{
		Rejected: true, Source: "codex_env", Reason: "unreadable", Evidence: "recent",
	}); err != nil {
		t.Fatalf("save recent rejected: %v", err)
	}

	// A non-UTC Since must match the UTC instant stored by the write path.
	report, err := st.ProjectDetectionReport(ProjectDetectionFilter{Since: base.Add(time.Hour).In(time.FixedZone("UTC+8", 8*60*60))})
	if err != nil {
		t.Fatalf("ProjectDetectionReport(): %v", err)
	}
	if report.Declared != 1 || report.Rejected != 1 {
		t.Fatalf("report = %+v, want the boundary declared row and the recent rejected row only", report)
	}
	if len(report.ByReason) != 1 || report.ByReason[0].Label != "unreadable" || report.ByReason[0].Count != 1 {
		t.Fatalf("by reason = %+v, want unreadable=1 (outside_window was before Since)", report.ByReason)
	}
	if len(report.Recent) != 1 || report.Recent[0].TraceID != recent.ID {
		t.Fatalf("recent = %+v, want only %q", report.Recent, recent.ID)
	}
	if len(report.ByHarness) != 1 || report.ByHarness[0].Declared != 1 || report.ByHarness[0].Rejected != 1 {
		t.Fatalf("by harness = %+v, want one harness with 1 declared / 1 rejected", report.ByHarness)
	}

	// Rows strictly before Since are excluded in every branch of the report.
	empty, err := st.ProjectDetectionReport(ProjectDetectionFilter{Since: base.Add(3 * time.Hour)})
	if err != nil {
		t.Fatalf("ProjectDetectionReport(empty): %v", err)
	}
	if empty.Declared != 0 || empty.Rejected != 0 || len(empty.ByReason) != 0 || len(empty.ByHarness) != 0 || len(empty.Recent) != 0 {
		t.Fatalf("empty report = %+v, want all zero", empty)
	}
}

// A merge is a read-time view: the alias folds the two paths into one project
// row and one session set, and deleting it restores both.
func TestProjectAliasesMergeReads(t *testing.T) {
	st := configTransactionTestStore(t)
	base := time.Date(2026, 11, 23, 16, 0, 0, 0, time.UTC)
	container := cleanupInsertLog(t, st, cleanupLogSpec{requestID: "alias-container", sessionID: "s-container", recordedAt: base, statusCode: 200})
	host := cleanupInsertLog(t, st, cleanupLogSpec{requestID: "alias-host", sessionID: "s-host", recordedAt: base.Add(time.Minute), statusCode: 200})
	other := cleanupInsertLog(t, st, cleanupLogSpec{requestID: "alias-other", sessionID: "s-other", recordedAt: base.Add(2 * time.Minute), statusCode: 200})
	for _, item := range []struct {
		entry storeEntry
		root  string
	}{
		{storeEntry{container.ID, "s-container"}, "/app"},
		{storeEntry{host.ID, "s-host"}, "/data/src/app"},
		{storeEntry{other.ID, "s-other"}, "/repo/other"},
	} {
		if err := st.SaveTraceProject(item.entry.traceID, item.entry.sessionID, projectTestDeclaration(item.root, "dsh_runtime_context")); err != nil {
			t.Fatalf("save project %s: %v", item.root, err)
		}
		if err := st.RebuildSessionProject(item.entry.sessionID); err != nil {
			t.Fatalf("rebuild %s: %v", item.entry.sessionID, err)
		}
	}

	before, err := st.ListProjects(ProjectFilter{})
	if err != nil {
		t.Fatalf("ListProjects() before merge: %v", err)
	}
	if before.Total != 3 {
		t.Fatalf("before merge total = %d, want 3", before.Total)
	}

	if err := st.SaveProjectAlias(ProjectAlias{
		AliasKey: "/app", CanonicalKey: "/data/src/app", CanonicalRoot: "/data/src/app",
	}); err != nil {
		t.Fatalf("SaveProjectAlias(): %v", err)
	}
	after, err := st.ListProjects(ProjectFilter{})
	if err != nil {
		t.Fatalf("ListProjects() after merge: %v", err)
	}
	if after.Total != 2 {
		t.Fatalf("after merge total = %d, want 2", after.Total)
	}
	var merged ProjectSummary
	for _, item := range after.Items {
		if item.RootKey == "/data/src/app" {
			merged = item
		}
	}
	if merged.SessionCount != 2 || merged.RequestCount != 2 || merged.PathCount != 2 {
		t.Fatalf("merged = %+v, want 2 sessions / 2 requests / 2 paths", merged)
	}

	// Filtering by the canonical key or by a merged path lists both sessions.
	for _, key := range []string{"/data/src/app", "/app"} {
		page, err := st.ListSessionPage(1, 50, ListFilter{Project: key})
		if err != nil {
			t.Fatalf("ListSessionPage(%q): %v", key, err)
		}
		if page.Total != 2 {
			t.Fatalf("filter %q total = %d, want the merged 2", key, page.Total)
		}
	}

	// The session view reports the canonical project.
	rollup, ok, err := st.GetSessionProject("s-container")
	if err != nil || !ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v", ok, err)
	}
	if rollup.CanonicalRoot != "/data/src/app" || rollup.CanonicalKey != "/data/src/app" {
		t.Fatalf("canonical = %q/%q", rollup.CanonicalRoot, rollup.CanonicalKey)
	}

	// Deleting the alias restores the separate projects.
	if err := st.DeleteProjectAlias("/app"); err != nil {
		t.Fatalf("DeleteProjectAlias(): %v", err)
	}
	restored, err := st.ListProjects(ProjectFilter{})
	if err != nil {
		t.Fatalf("ListProjects() after delete: %v", err)
	}
	if restored.Total != 3 {
		t.Fatalf("after delete total = %d, want 3", restored.Total)
	}
}

func TestProjectAliasValidation(t *testing.T) {
	st := configTransactionTestStore(t)
	if err := st.SaveProjectAlias(ProjectAlias{AliasKey: "/a", CanonicalKey: "/a"}); !errors.Is(err, ErrProjectAliasSelf) {
		t.Fatalf("self alias error = %v, want ErrProjectAliasSelf", err)
	}
	if err := st.SaveProjectAlias(ProjectAlias{AliasKey: "", CanonicalKey: "/a"}); !errors.Is(err, ErrProjectAliasRequired) {
		t.Fatalf("missing key error = %v", err)
	}
	if err := st.SaveProjectAlias(ProjectAlias{AliasKey: "/a", CanonicalKey: "/b"}); err != nil {
		t.Fatalf("first alias: %v", err)
	}
	// /b is now a merge target, so making it an alias would chain.
	if err := st.SaveProjectAlias(ProjectAlias{AliasKey: "/b", CanonicalKey: "/c"}); !errors.Is(err, ErrProjectAliasChain) {
		t.Fatalf("chain error = %v, want ErrProjectAliasChain", err)
	}
	// /c -> /a would chain too (/c -> /a -> /b).
	if err := st.SaveProjectAlias(ProjectAlias{AliasKey: "/c", CanonicalKey: "/a"}); !errors.Is(err, ErrProjectAliasChain) {
		t.Fatalf("reverse chain error = %v, want ErrProjectAliasChain", err)
	}
}

// TestListProjectsReadPathsAgree is the differential gate for the
// database.use_session_summary_read canary read switch on the project page. The
// summary path must answer every window, query, alias merge and page exactly as
// the logs path does - including coverage and a finite window over a session
// whose older history predates the window - so turning the switch on never
// changes what operators see.
func TestListProjectsReadPathsAgree(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	since := base.Add(5 * time.Hour)

	insertLog := func(name string, sessionID string, at time.Time, statusCode int, totalTokens int) LogEntry {
		t.Helper()
		writeSessionSummaryTestLog(t, st, dir, name, sessionID, at, statusCode, 10, totalTokens, false)
		entry, err := st.GetByRequestID(name)
		if err != nil {
			t.Fatalf("GetByRequestID(%q) error = %v", name, err)
		}
		return entry
	}
	declare := func(entry LogEntry, sessionID string, root string, source string) {
		t.Helper()
		if err := st.SaveTraceProject(entry.ID, sessionID, projectTestDeclaration(root, source)); err != nil {
			t.Fatalf("SaveTraceProject(%s) error = %v", root, err)
		}
		if err := st.RebuildSessionProject(sessionID); err != nil {
			t.Fatalf("RebuildSessionProject(%s) error = %v", sessionID, err)
		}
	}

	// The window opens at base+5h. s-alpha and s-beta each have a request before
	// the window and one inside it, so their counts must cover the whole session
	// while their membership comes from the newer request. s-stale and
	// s-container have only older activity and must not appear in a windowed
	// page. s-gamma's last request is a 500: its request count includes it but
	// its token total only counts the 2xx request.
	alphaOld := insertLog("parity-alpha-old", "s-alpha", base, 200, 100)
	insertLog("parity-alpha-new", "s-alpha", base.Add(6*time.Hour), 200, 200)
	betaOld := insertLog("parity-beta-old", "s-beta", base.Add(3*time.Hour), 200, 50)
	insertLog("parity-beta-new", "s-beta", base.Add(7*time.Hour), 200, 150)
	gammaOld := insertLog("parity-gamma-old", "s-gamma", base.Add(2*time.Hour), 200, 10)
	insertLog("parity-gamma-new", "s-gamma", base.Add(8*time.Hour), 500, 77)
	stale := insertLog("parity-stale", "s-stale", base.Add(1*time.Hour), 200, 5)
	container := insertLog("parity-container", "s-container", base.Add(30*time.Minute), 200, 7)
	hostOne := insertLog("parity-host-one", "s-host", base.Add(9*time.Hour), 200, 11)
	insertLog("parity-host-two", "s-host", base.Add(9*time.Hour+10*time.Minute), 200, 13)
	insertLog("parity-anon-old", "s-anon", base.Add(4*time.Hour), 200, 3)
	insertLog("parity-anon-new", "s-anon", base.Add(10*time.Hour), 200, 4)
	insertLog("parity-sessionless", "", base.Add(11*time.Hour), 200, 9)

	declare(alphaOld, "s-alpha", "/repo/shared", "dsh_runtime_context")
	declare(betaOld, "s-beta", "/repo/shared", "claude_env")
	declare(gammaOld, "s-gamma", "/repo/other", "codex_env")
	declare(stale, "s-stale", "/repo/other", "dsh_runtime_context")
	declare(container, "s-container", "/app", "dsh_runtime_context")
	declare(hostOne, "s-host", "/data/src/app", "codex_env")

	// Build the summary read model the way production does (deferred writes
	// flushed), not through a hand-written fixture.
	st.FlushDerivedRefresh()
	var summaryRows int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM session_summaries`).Scan(&summaryRows); err != nil {
		t.Fatalf("count session_summaries error = %v", err)
	}
	if summaryRows != 7 {
		t.Fatalf("session_summaries rows = %d, want 7 (sessionless log excluded)", summaryRows)
	}

	type projectCase struct {
		name              string
		filter            ProjectFilter
		wantRoots         []string
		wantTotal         int
		wantTotalPages    int
		wantIdentified    int
		wantTotalSessions int
		wantPathCounts    map[string]int
	}
	runCases := func(t *testing.T, cases []projectCase) {
		t.Helper()
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fromLogs := listProjectsWithReadPath(t, st, false, tc.filter)
				fromSummaries := listProjectsWithReadPath(t, st, true, tc.filter)
				assertProjectPagesAgree(t, tc.name, fromLogs, fromSummaries)

				// Prove the summary read path itself answered for this filter: a
				// query error would make ListProjects fall back silently to logs and
				// the parity comparison above would pass without exercising it.
				page, pageSize := normalizePage(tc.filter.Page, tc.filter.PageSize)
				direct, ok, err := st.listProjectsFromSummaries(page, pageSize, tc.filter)
				if err != nil {
					t.Fatalf("summary read path error = %v", err)
				}
				if !ok {
					t.Fatalf("summary read path reported no summaries while session_summaries holds %d rows", summaryRows)
				}
				assertProjectPagesAgree(t, tc.name+" (direct summary path)", fromLogs, direct)

				if fromLogs.Total != tc.wantTotal {
					t.Fatalf("Total = %d, want %d", fromLogs.Total, tc.wantTotal)
				}
				if fromLogs.TotalPages != tc.wantTotalPages {
					t.Fatalf("TotalPages = %d, want %d", fromLogs.TotalPages, tc.wantTotalPages)
				}
				if fromLogs.IdentifiedSessions != tc.wantIdentified || fromLogs.TotalSessions != tc.wantTotalSessions {
					t.Fatalf("coverage = %d/%d, want %d/%d",
						fromLogs.IdentifiedSessions, fromLogs.TotalSessions, tc.wantIdentified, tc.wantTotalSessions)
				}
				if roots := projectSummaryRoots(fromLogs.Items); !equalProjectStrings(roots, tc.wantRoots) {
					t.Fatalf("project order = %v, want %v", roots, tc.wantRoots)
				}
				for root, want := range tc.wantPathCounts {
					found := false
					for _, item := range fromLogs.Items {
						if item.RootKey == root {
							found = true
							if item.PathCount != want {
								t.Fatalf("PathCount(%q) = %d, want %d", root, item.PathCount, want)
							}
						}
					}
					if !found {
						t.Fatalf("project %q missing from page %+v", root, fromLogs.Items)
					}
				}
			})
		}
	}

	runCases(t, []projectCase{
		{
			name: "all", filter: ProjectFilter{},
			wantRoots: []string{"/repo/other", "/repo/shared", "/data/src/app", "/app"},
			wantTotal: 4, wantTotalPages: 1, wantIdentified: 6, wantTotalSessions: 7,
		},
		{
			name: "all page 1", filter: ProjectFilter{Page: 1, PageSize: 2},
			wantRoots: []string{"/repo/other", "/repo/shared"},
			wantTotal: 4, wantTotalPages: 2, wantIdentified: 6, wantTotalSessions: 7,
		},
		{
			name: "all page 2", filter: ProjectFilter{Page: 2, PageSize: 2},
			wantRoots: []string{"/data/src/app", "/app"},
			wantTotal: 4, wantTotalPages: 2, wantIdentified: 6, wantTotalSessions: 7,
		},
		{
			name: "all page beyond", filter: ProjectFilter{Page: 5, PageSize: 2},
			wantRoots: nil,
			wantTotal: 4, wantTotalPages: 2, wantIdentified: 6, wantTotalSessions: 7,
		},
		{
			// A session's counts cover its whole history while membership comes
			// from the window: s-alpha's base request is still counted, s-stale
			// and s-container drop out entirely.
			name: "window", filter: ProjectFilter{Since: since},
			wantRoots: []string{"/repo/shared", "/data/src/app", "/repo/other"},
			wantTotal: 3, wantTotalPages: 1, wantIdentified: 4, wantTotalSessions: 5,
		},
		{
			name: "window page 1 size 1", filter: ProjectFilter{Since: since, Page: 1, PageSize: 1},
			wantRoots: []string{"/repo/shared"},
			wantTotal: 3, wantTotalPages: 3, wantIdentified: 4, wantTotalSessions: 5,
		},
		{
			name: "window page 2 size 1", filter: ProjectFilter{Since: since, Page: 2, PageSize: 1},
			wantRoots: []string{"/data/src/app"},
			wantTotal: 3, wantTotalPages: 3, wantIdentified: 4, wantTotalSessions: 5,
		},
		{
			name: "query matches shared", filter: ProjectFilter{Query: "shared"},
			wantRoots: []string{"/repo/shared"},
			wantTotal: 1, wantTotalPages: 1, wantIdentified: 6, wantTotalSessions: 7,
		},
		{
			name: "query is case-insensitive in window", filter: ProjectFilter{Since: since, Query: "APP"},
			wantRoots: []string{"/data/src/app"},
			wantTotal: 1, wantTotalPages: 1, wantIdentified: 4, wantTotalSessions: 5,
		},
		{
			name: "query matches multiple projects", filter: ProjectFilter{Query: "/REPO/"},
			wantRoots: []string{"/repo/other", "/repo/shared"},
			wantTotal: 2, wantTotalPages: 1, wantIdentified: 6, wantTotalSessions: 7,
		},
		{
			name: "query with no match", filter: ProjectFilter{Query: "no-such-project"},
			wantRoots: nil,
			wantTotal: 0, wantTotalPages: 0, wantIdentified: 6, wantTotalSessions: 7,
		},
	})

	if err := st.SaveProjectAlias(ProjectAlias{
		AliasKey: "/app", CanonicalKey: "/data/src/app", CanonicalRoot: "/data/src/app",
	}); err != nil {
		t.Fatalf("SaveProjectAlias() error = %v", err)
	}

	runCases(t, []projectCase{
		{
			name: "alias all", filter: ProjectFilter{},
			wantRoots: []string{"/data/src/app", "/repo/other", "/repo/shared"},
			wantTotal: 3, wantTotalPages: 1, wantIdentified: 6, wantTotalSessions: 7,
			wantPathCounts: map[string]int{"/data/src/app": 2},
		},
		{
			name: "alias all page 1", filter: ProjectFilter{Page: 1, PageSize: 2},
			wantRoots: []string{"/data/src/app", "/repo/other"},
			wantTotal: 3, wantTotalPages: 2, wantIdentified: 6, wantTotalSessions: 7,
			wantPathCounts: map[string]int{"/data/src/app": 2},
		},
		{
			name: "alias all page 2", filter: ProjectFilter{Page: 2, PageSize: 2},
			wantRoots: []string{"/repo/shared"},
			wantTotal: 3, wantTotalPages: 2, wantIdentified: 6, wantTotalSessions: 7,
		},
		{
			// In the window only /data/src/app's session is active, so the merged
			// project keeps one path even though /app is still an alias.
			name: "alias window", filter: ProjectFilter{Since: since},
			wantRoots: []string{"/repo/shared", "/data/src/app", "/repo/other"},
			wantTotal: 3, wantTotalPages: 1, wantIdentified: 4, wantTotalSessions: 5,
			wantPathCounts: map[string]int{"/data/src/app": 1},
		},
		{
			name: "alias window page 2 size 2", filter: ProjectFilter{Since: since, Page: 2, PageSize: 2},
			wantRoots: []string{"/repo/other"},
			wantTotal: 3, wantTotalPages: 2, wantIdentified: 4, wantTotalSessions: 5,
		},
		{
			name: "alias query app all", filter: ProjectFilter{Query: "app"},
			wantRoots: []string{"/data/src/app"},
			wantTotal: 1, wantTotalPages: 1, wantIdentified: 6, wantTotalSessions: 7,
			wantPathCounts: map[string]int{"/data/src/app": 2},
		},
		{
			name: "alias query app window", filter: ProjectFilter{Since: since, Query: "app"},
			wantRoots: []string{"/data/src/app"},
			wantTotal: 1, wantTotalPages: 1, wantIdentified: 4, wantTotalSessions: 5,
			wantPathCounts: map[string]int{"/data/src/app": 1},
		},
	})

	// The summary table is a derived read model: when it has never been
	// backfilled, turning the switch on must still show traffic by falling back
	// to logs instead of reporting an empty page.
	t.Run("empty summary table falls back to logs", func(t *testing.T) {
		if _, err := st.db.Exec(`DELETE FROM session_summaries`); err != nil {
			t.Fatalf("delete session_summaries error = %v", err)
		}
		for _, tc := range []projectCase{
			{name: "all", filter: ProjectFilter{}, wantRoots: []string{"/data/src/app", "/repo/other", "/repo/shared"},
				wantTotal: 3, wantTotalPages: 1, wantIdentified: 6, wantTotalSessions: 7},
			{name: "window", filter: ProjectFilter{Since: since}, wantRoots: []string{"/repo/shared", "/data/src/app", "/repo/other"},
				wantTotal: 3, wantTotalPages: 1, wantIdentified: 4, wantTotalSessions: 5},
			{name: "query", filter: ProjectFilter{Query: "app"}, wantRoots: []string{"/data/src/app"},
				wantTotal: 1, wantTotalPages: 1, wantIdentified: 6, wantTotalSessions: 7},
		} {
			fromLogs := listProjectsWithReadPath(t, st, false, tc.filter)
			fallback := listProjectsWithReadPath(t, st, true, tc.filter)
			assertProjectPagesAgree(t, "fallback "+tc.name, fromLogs, fallback)
			if fallback.Total != tc.wantTotal || !equalProjectStrings(projectSummaryRoots(fallback.Items), tc.wantRoots) {
				t.Fatalf("fallback %s = %+v, want total %d roots %v", tc.name, fallback, tc.wantTotal, tc.wantRoots)
			}
			page, pageSize := normalizePage(tc.filter.Page, tc.filter.PageSize)
			if _, ok, err := st.listProjectsFromSummaries(page, pageSize, tc.filter); err != nil || ok {
				t.Fatalf("empty summary table: summary path ok=%v err=%v, want ok=false", ok, err)
			}
		}
	})
}

func listProjectsWithReadPath(t *testing.T, st *Store, fromSummaries bool, filter ProjectFilter) ProjectPage {
	t.Helper()
	previous := st.useSessionSummaryRead
	st.useSessionSummaryRead = fromSummaries
	defer func() { st.useSessionSummaryRead = previous }()
	page, err := st.ListProjects(filter)
	if err != nil {
		t.Fatalf("ListProjects(%+v, summaries=%v) error = %v", filter, fromSummaries, err)
	}
	return page
}

func assertProjectPagesAgree(t *testing.T, label string, want ProjectPage, got ProjectPage) {
	t.Helper()
	if want.Total != got.Total || want.Page != got.Page || want.PageSize != got.PageSize ||
		want.TotalPages != got.TotalPages || want.IdentifiedSessions != got.IdentifiedSessions ||
		want.TotalSessions != got.TotalSessions || len(want.Items) != len(got.Items) {
		t.Fatalf("%s: pages differ: logs=%+v summaries=%+v", label, want, got)
	}
	for index := range want.Items {
		a, b := want.Items[index], got.Items[index]
		if a.Root != b.Root || a.RootKey != b.RootKey || a.SessionCount != b.SessionCount ||
			a.RequestCount != b.RequestCount || a.TotalTokens != b.TotalTokens ||
			a.PathCount != b.PathCount || !a.FirstSeen.Equal(b.FirstSeen) ||
			!a.LastSeen.Equal(b.LastSeen) || !equalProjectStrings(a.Sources, b.Sources) {
			t.Fatalf("%s: item %d differs: logs=%+v summaries=%+v", label, index, a, b)
		}
	}
}

func projectSummaryRoots(items []ProjectSummary) []string {
	roots := make([]string, 0, len(items))
	for _, item := range items {
		roots = append(roots, item.RootKey)
	}
	return roots
}

func equalProjectStrings(a []string, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}
