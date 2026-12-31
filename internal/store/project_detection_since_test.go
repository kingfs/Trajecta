package store

import (
	"testing"
	"time"
)

// ProjectDetectionReport filters logs.recorded_at, which SQLite stores as a
// timeLayout string. The Since bound must use the same layout or the
// lexicographic comparison returns the wrong window.
func TestProjectDetectionReportSinceMatchesStoredTimeLayout(t *testing.T) {
	st := configTransactionTestStore(t)
	base := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	older := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-since-old", sessionID: "s-since-old", recordedAt: base.Add(-time.Hour), statusCode: 200,
	})
	onBoundary := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-since-boundary", sessionID: "s-since-boundary", recordedAt: base, statusCode: 200,
	})
	newer := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID: "project-since-new", sessionID: "s-since-new", recordedAt: base.Add(time.Hour), statusCode: 200,
	})
	for _, item := range []struct {
		id   string
		root string
	}{
		{older.ID, "/repo/old"},
		{onBoundary.ID, "/repo/boundary"},
		{newer.ID, "/repo/new"},
	} {
		if err := st.SaveTraceProject(item.id, item.id, projectTestDeclaration(item.root, "dsh_runtime_context")); err != nil {
			t.Fatalf("SaveTraceProject(%s) error = %v", item.id, err)
		}
	}

	report, err := st.ProjectDetectionReport(ProjectDetectionFilter{Since: base})
	if err != nil {
		t.Fatalf("ProjectDetectionReport(Since) error = %v", err)
	}
	// The boundary is inclusive and the earlier trace is excluded.
	if report.Declared != 2 || report.Rejected != 0 {
		t.Fatalf("report = %+v, want 2 declared and 0 rejected since the boundary", report)
	}
}
