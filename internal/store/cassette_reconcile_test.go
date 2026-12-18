package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeReconcileCassette(t *testing.T, path string, requestID string, mtime time.Time) {
	t.Helper()
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) error = %v", dir, err)
		}
	}
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = requestID
	header.Meta.Time = mtime.UTC()
	writeBackfillCassetteForTest(t, path, header)
	if !mtime.IsZero() {
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatalf("Chtimes(%q) error = %v", path, err)
		}
	}
}

func countLogs(t *testing.T, st *Store) int {
	t.Helper()
	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs`).Scan(&count); err != nil {
		t.Fatalf("count logs: %v", err)
	}
	return count
}

func TestReconcileCassettesDryRunThenApply(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	writeReconcileCassette(t, filepath.Join(dir, "new.http"), "reconcile-new", time.Now().UTC())

	report, err := st.ReconcileCassettes(time.Time{}, true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(dry) error = %v", err)
	}
	if report.Scanned != 1 || report.Added != 1 || report.Missing != 0 || report.Orphan != 0 || !report.DryRun {
		t.Fatalf("dry report = %+v, want scanned=1 added=1 missing=0 orphan=0 dry_run=true", report)
	}
	if got := countLogs(t, st); got != 0 {
		t.Fatalf("logs after dry run = %d, want 0; a dry run must not index anything", got)
	}

	report, err = st.ReconcileCassettes(time.Time{}, false)
	if err != nil {
		t.Fatalf("ReconcileCassettes(apply) error = %v", err)
	}
	if report.Scanned != 1 || report.Added != 1 || report.DryRun {
		t.Fatalf("apply report = %+v, want scanned=1 added=1 dry_run=false", report)
	}
	if got := countLogs(t, st); got != 1 {
		t.Fatalf("logs after apply = %d, want 1", got)
	}

	report, err = st.ReconcileCassettes(time.Time{}, true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(second dry) error = %v", err)
	}
	if report.Added != 0 {
		t.Fatalf("added after apply = %d, want 0", report.Added)
	}
}

func TestReconcileCassettesSinceFiltersByMtime(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Now().Truncate(time.Second)
	oldPath := filepath.Join(dir, "old.http")
	midPath := filepath.Join(dir, "mid.http")
	newPath := filepath.Join(dir, "new.http")
	writeReconcileCassette(t, oldPath, "reconcile-old", now.Add(-2*time.Hour))
	writeReconcileCassette(t, midPath, "reconcile-mid", now.Add(-time.Hour))
	writeReconcileCassette(t, newPath, "reconcile-new", now)

	since := now.Add(-30 * time.Minute)
	report, err := st.ReconcileCassettes(since, true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(since) error = %v", err)
	}
	if report.Scanned != 1 || report.Added != 1 {
		t.Fatalf("since report = %+v, want scanned=1 added=1 (only the cassette at or after the cutoff)", report)
	}

	// The cutoff is inclusive: a file whose mtime equals --since is considered.
	report, err = st.ReconcileCassettes(newPathMtime(t, newPath), true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(inclusive since) error = %v", err)
	}
	if report.Scanned != 1 {
		t.Fatalf("inclusive since scanned = %d, want 1", report.Scanned)
	}

	report, err = st.ReconcileCassettes(time.Time{}, true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(no since) error = %v", err)
	}
	if report.Scanned != 3 || report.Added != 3 {
		t.Fatalf("unfiltered report = %+v, want scanned=3 added=3", report)
	}
}

func newPathMtime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%q) error = %v", path, err)
	}
	return info.ModTime()
}

func TestReconcileCassettesReportsOrphansWithoutDeletingRows(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	orphanPath := filepath.Join(dir, "orphan.http")
	keptPath := filepath.Join(dir, "kept.http")
	writeReconcileCassette(t, orphanPath, "reconcile-orphan", time.Now().UTC())
	writeReconcileCassette(t, keptPath, "reconcile-kept", time.Now().UTC())
	if err := st.Sync(); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if err := os.Remove(orphanPath); err != nil {
		t.Fatalf("Remove(%q) error = %v", orphanPath, err)
	}

	report, err := st.ReconcileCassettes(time.Time{}, true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(dry) error = %v", err)
	}
	if report.Scanned != 1 || report.Added != 0 || report.Missing != 0 || report.Orphan != 1 {
		t.Fatalf("dry report = %+v, want scanned=1 added=0 missing=0 orphan=1", report)
	}
	if got := countLogs(t, st); got != 2 {
		t.Fatalf("logs after dry run = %d, want 2; orphan rows must stay", got)
	}

	report, err = st.ReconcileCassettes(time.Time{}, false)
	if err != nil {
		t.Fatalf("ReconcileCassettes(apply) error = %v", err)
	}
	if report.Orphan != 1 {
		t.Fatalf("orphan after apply = %d, want 1", report.Orphan)
	}
	if got := countLogs(t, st); got != 2 {
		t.Fatalf("logs after apply = %d, want 2; apply must not delete orphan rows", got)
	}
	var orphanRows int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE path = ?`, orphanPath).Scan(&orphanRows); err != nil {
		t.Fatalf("count orphan rows: %v", err)
	}
	if orphanRows != 1 {
		t.Fatalf("orphan row kept = %d, want 1", orphanRows)
	}
}

func TestReconcileCassettesCountsIndexRowsOutsideVaultAsMissing(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	vaultPath := filepath.Join(dir, "vault.http")
	outsidePath := filepath.Join(t.TempDir(), "outside.http")
	writeReconcileCassette(t, vaultPath, "reconcile-vault", time.Now().UTC())
	if err := st.Sync(); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	writeReconcileCassette(t, outsidePath, "reconcile-outside", time.Now().UTC())
	// Point the indexed row at the existing cassette outside the vault.
	if _, err := st.db.Exec(`UPDATE logs SET path = ? WHERE path = ?`, outsidePath, vaultPath); err != nil {
		t.Fatalf("UPDATE logs error = %v", err)
	}
	report, err := st.ReconcileCassettes(time.Time{}, true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(dry) error = %v", err)
	}
	if report.Scanned != 1 || report.Added != 1 || report.Missing != 1 || report.Orphan != 0 {
		t.Fatalf("report = %+v, want scanned=1 added=1 missing=1 orphan=0", report)
	}
}
