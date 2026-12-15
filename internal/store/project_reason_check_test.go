package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

func TestProjectReasonCheck(t *testing.T) {
	migration, err := os.ReadFile(filepath.Join("..", "..", "ent", "postgres-migrations",
		"20261213122000_trace_projects_reason_check.up.sql"))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	for _, reason := range ProjectRejectionReasons {
		if !strings.Contains(string(migration), "'"+reason+"'") {
			t.Fatalf("migration CHECK does not include %q", reason)
		}
	}
	if strings.Contains(string(migration), "UPDATE ") {
		t.Fatal("migration rewrites historical trace_projects rows")
	}
	if !strings.Contains(string(migration), "NOT VALID") {
		t.Fatal("migration validates historical trace_projects rows")
	}
	// A declared row has the default empty reason; the CHECK must only
	// constrain rejected rows, or upgrading any database with projects fails.
	if !strings.Contains(string(migration), `"status" = 'declared' OR "reason" IN`) {
		t.Fatal("migration CHECK is not conditional on status = 'declared'")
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

	// Declared rows keep the column default '' as their reason.
	if _, err := st.db.ExecContext(context.Background(),
		`INSERT INTO trace_projects (trace_id, session_id, status, root, root_key, source, reason, evidence, multiple_roots, created_at)
		 VALUES ('p19_declared_empty_reason', 's1', 'declared', '/work', '/work', 'harness', '', '', false, now())`); err != nil {
		t.Fatalf("conditional CHECK rejected a declared row with empty reason: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.db.ExecContext(context.Background(),
			`DELETE FROM trace_projects WHERE trace_id = 'p19_declared_empty_reason'`)
	})
	cleanupReasons := func() {
		_, _ = st.db.ExecContext(context.Background(),
			`DELETE FROM trace_projects WHERE trace_id LIKE 'p19_reason_%'`)
	}
	cleanupReasons()
	t.Cleanup(cleanupReasons)
	for _, reason := range ProjectRejectionReasons {
		if _, err := st.db.ExecContext(context.Background(),
			`INSERT INTO trace_projects (trace_id, session_id, status, root, root_key, source, reason, evidence, multiple_roots, created_at)
			 VALUES (?, 's1', 'rejected', '', '', 'harness', ?, '', false, now())`,
			"p19_reason_"+reason, reason); err != nil {
			t.Fatalf("CHECK constraint rejected reason %q: %v", reason, err)
		}
	}

	// Rejected rows still have to use the closed vocabulary.
	if _, err := st.db.ExecContext(context.Background(),
		`INSERT INTO trace_projects (trace_id, session_id, status, root, root_key, source, reason, evidence, multiple_roots, created_at)
		 VALUES ('t1', 's1', 'rejected', '', '', 'harness', 'mystery', '', false, now())`); err == nil {
		t.Fatal("CHECK constraint accepted an out-of-vocabulary reason")
	}
}
