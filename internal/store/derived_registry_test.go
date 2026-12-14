package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDerivedRegistryCoversAll(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	registered := map[string]bool{}
	for _, table := range DerivedTables() {
		registered[table.Table] = true
	}
	rows, err := st.db.QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND (name LIKE 'trace\_%' ESCAPE '\' OR name LIKE 'session\_%' ESCAPE '\')`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if strings.HasPrefix(name, "trace_") || strings.HasPrefix(name, "session_") {
			if !registered[name] {
				t.Fatalf("derived table %q is not registered in derivedTables", name)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate: %v", err)
	}
}

func TestCleanupZeroesDerivedTables(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	traceID := writeListTrace(t, dir, st, 0, "gpt-4o")
	if _, err := st.db.ExecContext(context.Background(),
		`INSERT INTO parse_jobs (trace_id, status, attempts, created_at, updated_at) VALUES (?, 'queued', 0, ?, ?)`,
		traceID, time.Now().UTC(), time.Now().UTC()); err != nil {
		t.Fatalf("seed parse job: %v", err)
	}
	if _, err := st.ApplyRequestCleanup(RequestCleanupFilter{TraceIDs: []string{traceID}}, RequestCleanupApplyOptions{}); err != nil {
		t.Fatalf("ApplyRequestCleanup() error = %v", err)
	}
	remaining := 0
	if err := st.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM parse_jobs WHERE trace_id = ?`, traceID).Scan(&remaining); err != nil {
		t.Fatalf("count parse jobs: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("parse_jobs still has %d rows for the cleaned trace", remaining)
	}
}
