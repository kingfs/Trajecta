package retention

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func retentionStoreWithDB(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, dbPath
}

// execRetentionSQL runs one statement on a second SQLite connection so a test
// can inject a failure trigger without adding production hooks.
func execRetentionSQL(t *testing.T, dbPath, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(statement); err != nil {
		t.Fatalf("exec %q error = %v", statement, err)
	}
}

// A batch whose cassette cannot be removed must not have its index rows
// deleted: the path would otherwise be lost with the row and the file could
// never be selected again. Earlier batches still complete, and a rerun after
// the filesystem problem is fixed finishes the remaining batch.
func TestSweepPartialCassetteRemovalKeepsRowsAndRerunFinishes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	st := retentionTestStore(t)
	dir := t.TempDir()
	lockedDir := filepath.Join(dir, "locked")
	if err := os.MkdirAll(lockedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(locked) error = %v", err)
	}
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	firstPath := writeRetentionCassette(t, st, dir, "sweep-partial-first.http", base.Add(-48*time.Hour), "", "", "", "")
	secondPath := writeRetentionCassette(t, st, lockedDir, "sweep-partial-second.http", base.Add(-47*time.Hour), "", "", "", "")
	if err := os.Chmod(lockedDir, 0o555); err != nil {
		t.Fatalf("Chmod(locked) error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockedDir, 0o755) })
	cutoff := base.Add(-24 * time.Hour)

	report, err := Sweep(context.Background(), st, dir, Options{Cutoff: cutoff, BatchSize: 1})
	if err != nil {
		t.Fatalf("Sweep(partial) error = %v, want a partial report instead", err)
	}
	if report.Traces != 1 || report.DeletedLogs != 1 || report.DeletedCassettes != 1 || len(report.FailedRemovals) != 1 {
		t.Fatalf("partial report = %+v, want the first batch done and one failed removal", report)
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Fatalf("first cassette still exists: %v", err)
	}
	if _, err := os.Stat(secondPath); err != nil {
		t.Fatalf("failed cassette was removed anyway: %v", err)
	}
	if _, err := st.GetByRequestID("sweep-partial-first.http"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("first batch row still present: %v", err)
	}
	if _, err := st.GetByRequestID("sweep-partial-second.http"); err != nil {
		t.Fatalf("failed batch row was deleted and its cassette path lost: %v", err)
	}

	if err := os.Chmod(lockedDir, 0o755); err != nil {
		t.Fatalf("Chmod(locked restore) error = %v", err)
	}
	rerun, err := Sweep(context.Background(), st, dir, Options{Cutoff: cutoff, BatchSize: 1})
	if err != nil {
		t.Fatalf("Sweep(rerun) error = %v", err)
	}
	if rerun.Traces != 1 || rerun.DeletedLogs != 1 || rerun.DeletedCassettes != 1 || len(rerun.FailedRemovals) != 0 {
		t.Fatalf("rerun report = %+v, want the second batch finished", rerun)
	}
	if _, err := os.Stat(secondPath); !os.IsNotExist(err) {
		t.Fatalf("second cassette still exists after rerun: %v", err)
	}
	if _, err := st.GetByRequestID("sweep-partial-second.http"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second batch row still present after rerun: %v", err)
	}
}

// A run interrupted between unlinking the cassette and deleting its rows leaves
// the row in place. A rerun selects it again and treats the already-missing
// file as a no-op, finishing the cleanup.
func TestSweepFinishesAfterInterruptedFileRemoval(t *testing.T) {
	st := retentionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	path := writeRetentionCassette(t, st, dir, "sweep-interrupted.http", base.Add(-48*time.Hour), "", "", "", "")
	if err := os.Remove(path); err != nil {
		t.Fatalf("simulate interrupted removal: %v", err)
	}

	report, err := Sweep(context.Background(), st, dir, Options{Cutoff: base.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("Sweep(after interruption) error = %v", err)
	}
	if report.Traces != 1 || report.DeletedLogs != 1 || report.DeletedCassettes != 0 ||
		report.MissingCassettes != 1 || len(report.FailedRemovals) != 0 {
		t.Fatalf("report = %+v, want the interrupted row deleted with the missing file accepted", report)
	}
	if _, err := st.GetByRequestID("sweep-interrupted.http"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("interrupted row still present: %v", err)
	}
}

// A database failure after the file was unlinked leaves the row in place, so
// a rerun can finish; the file is already gone and must not block the retry.
func TestSweepDatabaseFailureAfterFileRemovalLeavesRowForRerun(t *testing.T) {
	st, dbPath := retentionStoreWithDB(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	const name = "sweep-db-failure.http"
	path := writeRetentionCassette(t, st, dir, name, base.Add(-48*time.Hour), "", "", "", "")
	execRetentionSQL(t, dbPath, `CREATE TRIGGER t2_fail_logs_delete BEFORE DELETE ON logs BEGIN SELECT RAISE(ABORT, 'injected logs delete failure'); END;`)
	cutoff := base.Add(-24 * time.Hour)

	if _, err := Sweep(context.Background(), st, dir, Options{Cutoff: cutoff}); err == nil {
		t.Fatal("Sweep() succeeded despite the injected database delete failure")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cassette was not unlinked before the failed database delete: %v", err)
	}
	if _, err := st.GetByRequestID(name); err != nil {
		t.Fatalf("database row was lost after the failed batch: %v", err)
	}

	execRetentionSQL(t, dbPath, `DROP TRIGGER t2_fail_logs_delete;`)
	rerun, err := Sweep(context.Background(), st, dir, Options{Cutoff: cutoff})
	if err != nil {
		t.Fatalf("Sweep(rerun) error = %v", err)
	}
	if rerun.Traces != 1 || rerun.DeletedLogs != 1 || rerun.DeletedCassettes != 0 ||
		rerun.MissingCassettes != 1 || len(rerun.FailedRemovals) != 0 {
		t.Fatalf("rerun report = %+v, want the failed batch finished with the missing file accepted", rerun)
	}
	if _, err := st.GetByRequestID(name); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed batch row still present after rerun: %v", err)
	}
}
