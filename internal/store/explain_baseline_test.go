package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

// TestExplainBaseline runs the statements in scripts/postgres/explain-baseline.sql
// on a Postgres test database, so the checked-in baseline script cannot drift
// into SQL the current schema no longer accepts. Without
// TRAJECTA_TEST_POSTGRES_DSN the test skips rather than pretending plans were
// measured.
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

	scriptPath := filepath.Join("..", "..", "scripts", "postgres", "explain-baseline.sql")
	script, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	statements := psqlScriptStatements(string(script))
	if len(statements) != 3 {
		t.Fatalf("explain-baseline.sql has %d statements, want 3", len(statements))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for index, statement := range statements {
		rows, err := st.db.QueryContext(ctx, statement)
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
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatalf("query %d: iterate plan: %v", index, err)
		}
		_ = rows.Close()
		if lines == 0 {
			t.Fatalf("query %d: empty plan", index)
		}
	}
}

// TestIndexAuditScript executes the statements in scripts/postgres/index-audit.sql
// on a migrated Postgres database, so a broken audit query is caught before an
// operator runs it.
func TestIndexAuditScript(t *testing.T) {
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

	scriptPath := filepath.Join("..", "..", "scripts", "postgres", "index-audit.sql")
	script, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	statements := psqlScriptStatements(string(script))
	if len(statements) == 0 {
		t.Fatal("index-audit.sql has no SQL statements")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for index, statement := range statements {
		rows, err := st.db.QueryContext(ctx, statement)
		if err != nil {
			t.Fatalf("query %d: %v", index, err)
		}
		for rows.Next() {
			// The result columns differ per query; drain the rows so the
			// statement runs to completion and any scan error surfaces.
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatalf("query %d: iterate rows: %v", index, err)
		}
		_ = rows.Close()
	}
}

// psqlScriptStatements pulls the SQL statements out of the psql scripts,
// ignoring psql meta-commands and comments. The scripts are intentionally
// simple: each statement ends with a semicolon at the end of its last line.
func psqlScriptStatements(script string) []string {
	var (
		statements []string
		current    strings.Builder
	)
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") || strings.HasPrefix(trimmed, `\`) {
			continue
		}
		current.WriteString(line)
		current.WriteString("\n")
		if !strings.HasSuffix(trimmed, ";") {
			continue
		}
		statement := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(current.String()), ";"))
		if statement != "" {
			statements = append(statements, statement)
		}
		current.Reset()
	}
	if rest := strings.TrimSpace(current.String()); rest != "" {
		statements = append(statements, strings.TrimSuffix(rest, ";"))
	}
	return statements
}
