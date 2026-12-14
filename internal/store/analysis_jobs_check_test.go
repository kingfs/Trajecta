package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

func TestAnalysisJobsStatusCheck(t *testing.T) {
	statuses := []string{
		AnalysisJobStatusQueued, AnalysisJobStatusRunning, AnalysisJobStatusCompleted,
		AnalysisJobStatusFailed, AnalysisJobStatusCanceled,
	}
	migration, err := os.ReadFile(filepath.Join("..", "..", "ent", "postgres-migrations",
		"20261213121000_analysis_jobs_status_check.up.sql"))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	for _, status := range statuses {
		if !strings.Contains(string(migration), "'"+status+"'") {
			t.Fatalf("migration CHECK does not include %q", status)
		}
	}

	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("skipped: set TRAJECTA_TEST_POSTGRES_DSN to verify the CHECK constraint")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres): %v", err)
	}
	st, err := NewWithDatabaseOptions(t.TempDir(), "postgres", dsn, 2, 2, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("open postgres store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.db.ExecContext(context.Background(),
		`INSERT INTO analysis_jobs (job_type, target_type, target_id, status, created_at, updated_at)
		 VALUES ('reanalysis', 'trace', 't1', 'mystery', now(), now())`); err == nil {
		t.Fatal("CHECK constraint accepted an out-of-vocabulary status")
	}
}
