package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

func TestExecutionEventsCleanupAndCheck(t *testing.T) {
	migration, err := os.ReadFile(filepath.Join("..", "..", "ent", "postgres-migrations",
		"20261213120000_execution_events_status_check.up.sql"))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	for _, status := range ExecutionEventStatuses {
		if !strings.Contains(string(migration), "'"+status+"'") {
			t.Fatalf("migration CHECK does not include %q", status)
		}
	}
	// Upgrading must not rewrite history. The constraint is NOT VALID and rows
	// before the cutoff are grandfathered, so old action/unknown statuses stay
	// exactly as they were in existing databases and old export bundles.
	if strings.Contains(string(migration), "UPDATE ") {
		t.Fatal("migration rewrites historical execution_events rows")
	}
	if !strings.Contains(string(migration), "NOT VALID") ||
		!strings.Contains(string(migration), `"occurred_at" < '2026-12-12T05:24:20Z'`) {
		t.Fatal("migration does not grandfather historical rows")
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

	// Every status the application writes today must remain insertable: the
	// constraint closes the vocabulary, it must not reject live traffic.
	cleanup := func() {
		_, _ = st.db.ExecContext(context.Background(),
			`DELETE FROM execution_events WHERE id LIKE 'exev_p19_%' OR id = 'exev_bad'`)
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, status := range ExecutionEventStatuses {
		id := "exev_p19_" + status
		if _, err := st.db.ExecContext(context.Background(),
			`INSERT INTO execution_events (id, event_type, phase, status, occurred_at) VALUES (?, 'response.request', 'request', ?, now())`,
			id, status); err != nil {
			t.Fatalf("CHECK constraint rejected live status %q: %v", status, err)
		}
	}

	// A new value outside the vocabulary must be rejected.
	if _, err := st.db.ExecContext(context.Background(),
		`INSERT INTO execution_events (id, event_type, phase, status, occurred_at) VALUES ('exev_bad', 'response.request', 'request', 'mystery', now())`); err == nil {
		t.Fatal("CHECK constraint accepted an out-of-vocabulary status")
	}

	// A historical row (for example from an old export bundle) keeps its
	// original status even when that status is not in today's vocabulary.
	if _, err := st.db.ExecContext(context.Background(),
		`INSERT INTO execution_events (id, event_type, phase, status, occurred_at) VALUES ('exev_p19_old', 'response.request', 'request', 'mystery_old', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("CHECK constraint rejected a historical status: %v", err)
	}
}
