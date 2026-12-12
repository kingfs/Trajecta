package store

import (
	"context"
	"github.com/kingfs/Trajecta/internal/appdbmigrate"
	"os"
	"strings"
	"testing"
	"time"
)

// TestExplainBaseline runs the three read paths' EXPLAIN on a Postgres test
// database. Without TRAJECTA_TEST_POSTGRES_DSN the plans come from the SQL file
// in scripts/postgres/explain-baseline.sql; the test then skips rather than
// pretending the plans were measured.
func TestExplainBaseline(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres): %v", err)
	}
	st, err := NewWithDatabaseOptions(t.TempDir(), "postgres", dsn, 2, 2, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("open postgres store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	queries := []string{
		`SELECT count(*) FROM logs WHERE recorded_at >= now() - interval '30 days' AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy')`,
		`SELECT trace_id FROM logs WHERE recorded_at >= now() - interval '7 days' ORDER BY recorded_at DESC, trace_id DESC LIMIT 50`,
		`SELECT trace_id FROM logs WHERE session_id <> '' ORDER BY recorded_at ASC, trace_id ASC LIMIT 100`,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for index, query := range queries {
		rows, err := st.db.QueryContext(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+query)
		if err != nil {
			t.Fatalf("query %d: EXPLAIN: %v", index, err)
		}
		lines := 0
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				_ = rows.Close()
				t.Fatalf("query %d: scan: %v", index, err)
			}
			lines++
		}
		_ = rows.Close()
		if lines == 0 {
			t.Fatalf("query %d: empty plan", index)
		}
	}
}
