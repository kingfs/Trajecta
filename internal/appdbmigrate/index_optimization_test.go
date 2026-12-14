package appdbmigrate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoConcurrentlyInVersionedMigrations pins that CONCURRENTLY only runs from
// the explicit optimization entry: a versioned migration runs inside a
// transaction, where PostgreSQL rejects CONCURRENTLY and marks the migration
// dirty.
func TestNoConcurrentlyInVersionedMigrations(t *testing.T) {
	dir := filepath.Join("..", "..", "ent", "postgres-migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		if strings.Contains(strings.ToUpper(string(content)), "CONCURRENTLY") {
			t.Fatalf("%s uses CONCURRENTLY inside a versioned migration", entry.Name())
		}
	}
}

func TestKeysetIndexInOptimizationList(t *testing.T) {
	found := false
	for _, statement := range PostgresIndexOptimizationStatements() {
		upper := strings.ToUpper(statement.SQL)
		if !strings.Contains(upper, "RECORDED_AT") || !strings.Contains(upper, "TRACE_ID") {
			continue
		}
		if !strings.Contains(upper, "CONCURRENTLY") || !strings.Contains(upper, "IF NOT EXISTS") {
			t.Fatalf("keyset index is not concurrent/idempotent: %s", statement.SQL)
		}
		found = true
	}
	if !found {
		t.Fatal("no keyset index (recorded_at, trace_id) in the optimization list")
	}
}

func TestOptimizeIndexesIdempotent(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		result, err := OptimizeIndexes(context.Background(), "postgres", dsn)
		if err != nil {
			t.Fatalf("OptimizeIndexes() attempt %d error = %v", attempt+1, err)
		}
		if !result.Applied || len(result.Statements) == 0 {
			t.Fatalf("attempt %d: result = %+v", attempt+1, result)
		}
	}
}
