package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestIndexCountBaseline pins the indexes on `logs` in the SQLite schema that a
// fresh startup actually creates. It reads the live catalogue rather than a
// source file: indexes are also created by the startup upgrade helpers, not
// only by the DDL list in sqlite_schema.go. The Postgres baseline in
// docs/POSTGRES_OPERATIONS.md must be kept in sync when the default schema
// changes.
func TestIndexCountBaseline(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer st.Close()

	rows, err := st.db.QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'logs' AND sql IS NOT NULL ORDER BY name`)
	if err != nil {
		t.Fatalf("list logs indexes: %v", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan logs index: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate logs indexes: %v", err)
	}

	want := []string{
		"idx_logs_trace_id_hotpath",
		"logs_trace_id_key",
		"tracelog_channel_usage_key_recorded_at",
		"tracelog_model_recorded_at",
		"tracelog_parent_exchange_id",
		"tracelog_recent_client_visible",
		"tracelog_recorded_at",
		"tracelog_request_id",
		"tracelog_selected_upstream_id_recorded_at",
		"tracelog_session_id_recorded_at",
		"tracelog_session_recorded_trace",
	}
	if strings.Join(names, "\n") != strings.Join(want, "\n") {
		t.Fatalf("logs indexes = %v, want %v; update docs/POSTGRES_OPERATIONS.md and this test together", names, want)
	}
}
