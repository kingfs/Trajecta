package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func retentionStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func tracePath(t *testing.T, st *Store, traceID string) string {
	t.Helper()
	var path string
	if err := st.db.QueryRow(`SELECT path FROM logs WHERE trace_id = ?`, traceID).Scan(&path); err != nil {
		t.Fatalf("read path for %s: %v", traceID, err)
	}
	return path
}

func TestRetentionCascade(t *testing.T) {
	st := retentionStore(t)
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	oldID := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "retention-old",
		statusCode: 200,
		model:      "gpt-4o",
		recordedAt: base.Add(-48 * time.Hour),
	}).ID
	newID := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "retention-new",
		statusCode: 200,
		model:      "gpt-4o",
		recordedAt: base.Add(-time.Hour),
	}).ID
	oldPath := tracePath(t, st, oldID)
	newPath := tracePath(t, st, newID)

	if _, err := st.db.Exec(`INSERT INTO parse_jobs (trace_id, status, attempts, created_at, updated_at) VALUES (?, 'queued', 0, ?, ?)`,
		oldID, time.Now().UTC(), time.Now().UTC()); err != nil {
		t.Fatalf("seed parse job: %v", err)
	}

	report, err := st.ApplyRetention(context.Background(), RetentionOptions{Cutoff: base.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("ApplyRetention() error = %v", err)
	}
	if report.Traces != 1 || report.Cassettes != 1 || report.Bytes <= 0 || report.DeletedLogs != 1 {
		t.Fatalf("report = %+v", report)
	}
	if !slices.Contains(report.CassettePaths, oldPath) {
		t.Fatalf("report.CassettePaths = %v, want the old cassette", report.CassettePaths)
	}
	if slices.Contains(report.CassettePaths, newPath) {
		t.Fatalf("report.CassettePaths = %v, must not include the new cassette", report.CassettePaths)
	}
	// The store reports the delete set and never unlinks cassettes itself.
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("store removed the cassette: %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("new cassette was removed: %v", err)
	}
	var logs int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE trace_id = ?`, oldID).Scan(&logs); err != nil || logs != 0 {
		t.Fatalf("old logs = %d, err = %v", logs, err)
	}
	var jobs int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM parse_jobs WHERE trace_id = ?`, oldID).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("old parse_jobs = %d, err = %v", jobs, err)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE trace_id = ?`, newID).Scan(&logs); err != nil || logs != 1 {
		t.Fatalf("new logs = %d, err = %v", logs, err)
	}
}

func TestRetentionIncludesChildExchangesAndCassettes(t *testing.T) {
	st := retentionStore(t)
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	parent := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:      "retention-parent",
		sessionID:      "s-retention",
		statusCode:     200,
		model:          "gpt-4o",
		requestAuditID: "audit-retention",
		responseID:     "resp-retention",
		recordedAt:     base.Add(-48 * time.Hour),
	})
	child := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:        "retention-child",
		sessionID:        "s-retention",
		statusCode:       200,
		model:            "gpt-4o",
		exchangeKind:     "model",
		requestAuditID:   "audit-retention",
		responseID:       "resp-retention",
		parentExchangeID: "entry:resp-retention",
		recordedAt:       base.Add(-time.Hour),
	})
	parentPath := tracePath(t, st, parent.ID)
	childPath := tracePath(t, st, child.ID)

	report, err := st.ApplyRetention(context.Background(), RetentionOptions{Cutoff: base.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("ApplyRetention() error = %v", err)
	}
	if report.Traces != 2 || report.DeletedLogs != 2 {
		t.Fatalf("report = %+v, want the expired parent and its child", report)
	}
	if !slices.Contains(report.CassettePaths, parentPath) || !slices.Contains(report.CassettePaths, childPath) {
		t.Fatalf("report.CassettePaths = %v, want both cassettes", report.CassettePaths)
	}
	var remaining int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE trace_id IN (?, ?)`, parent.ID, child.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("remaining logs = %d, err = %v", remaining, err)
	}
}

func TestRetentionCutoffComparesStoredTimeLayout(t *testing.T) {
	st := retentionStore(t)
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	oldID := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "retention-same-day-old",
		statusCode: 200,
		model:      "gpt-4o",
		recordedAt: base.Add(-2 * time.Hour),
	}).ID
	newID := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "retention-same-day-new",
		statusCode: 200,
		model:      "gpt-4o",
		recordedAt: base.Add(time.Hour),
	}).ID

	report, err := st.ApplyRetention(context.Background(), RetentionOptions{Cutoff: base})
	if err != nil {
		t.Fatalf("ApplyRetention() error = %v", err)
	}
	if report.Traces != 1 || report.DeletedLogs != 1 {
		t.Fatalf("report = %+v, want only the recording before the same-day cutoff", report)
	}
	var oldLogs, newLogs int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE trace_id = ?`, oldID).Scan(&oldLogs); err != nil || oldLogs != 0 {
		t.Fatalf("old logs = %d, err = %v", oldLogs, err)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE trace_id = ?`, newID).Scan(&newLogs); err != nil || newLogs != 1 {
		t.Fatalf("new logs = %d, err = %v", newLogs, err)
	}
}

func TestRetentionDryRun(t *testing.T) {
	st := retentionStore(t)
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	oldID := cleanupInsertLog(t, st, cleanupLogSpec{
		requestID:  "retention-dry-old",
		statusCode: 200,
		model:      "gpt-4o",
		recordedAt: base.Add(-48 * time.Hour),
	}).ID
	oldPath := tracePath(t, st, oldID)

	report, err := st.ApplyRetention(context.Background(), RetentionOptions{Cutoff: base.Add(-24 * time.Hour), DryRun: true})
	if err != nil {
		t.Fatalf("ApplyRetention(dry) error = %v", err)
	}
	if report.Traces != 1 || report.Cassettes != 1 || report.Bytes <= 0 {
		t.Fatalf("dry report = %+v", report)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("dry run removed the cassette: %v", err)
	}
	var logs int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE trace_id = ?`, oldID).Scan(&logs); err != nil || logs != 1 {
		t.Fatalf("dry run removed rows: %d, %v", logs, err)
	}
}
