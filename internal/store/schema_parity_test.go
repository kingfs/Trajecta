package store

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// postgresOnlyTables is the deliberate asymmetry. Every entry carries the
// reason; a new table that appears here without one is a schema drift bug.
var postgresOnlyTables = map[string]string{
	"api_tokens":                     "auth tables are created by ent AutoMigrate in SQLite and by versioned migrations in Postgres",
	"users":                          "same as api_tokens",
	"datasets":                       "retired eval feature; Postgres history kept, SQLite never created it",
	"dataset_examples":               "retired eval feature",
	"eval_runs":                      "retired eval feature",
	"experiment_runs":                "retired eval feature",
	"scores":                         "retired eval feature",
	"semantic_nodes":                 "dropped by migration 20261111000000_drop_semantic_nodes; named only in migration history",
	"upstream_targets":               "retired legacy projection; Postgres history kept, SQLite no longer creates it",
	"upstream_models":                "retired legacy projection",
	"overview_metric_buckets":        "overview metric cache exists only in Postgres migration history",
	"overview_metric_bucket_members": "overview metric cache exists only in Postgres migration history",
}

// sqliteOnlyTables is the other direction.
var sqliteOnlyTables = map[string]string{
	"app_schema_status": "SQLite startup-schema marker; Postgres tracks versions in schema_migrations",
}

var createTablePattern = regexp.MustCompile(`(?i)CREATE TABLE(?: IF NOT EXISTS)?\s+"?([a-zA-Z_]+)"?`)

func TestSQLiteTableSetMatchesPostgresMigrations(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	rows, err := st.db.QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatalf("list sqlite tables: %v", err)
	}
	defer rows.Close()
	sqliteTables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		sqliteTables[name] = true
	}

	files, err := filepath.Glob(filepath.Join("..", "..", "ent", "postgres-migrations", "*.up.sql"))
	if err != nil {
		t.Fatalf("glob migrations: %v", err)
	}
	postgresTables := map[string]bool{}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		for _, match := range createTablePattern.FindAllStringSubmatch(string(content), -1) {
			postgresTables[strings.ToLower(match[1])] = true
		}
	}
	if len(postgresTables) == 0 {
		t.Fatal("no CREATE TABLE found in the Postgres migrations")
	}

	var drift []string
	for name := range postgresTables {
		if sqliteTables[name] || postgresOnlyTables[name] != "" {
			continue
		}
		drift = append(drift, "postgres-only:"+name)
	}
	for name := range sqliteTables {
		if postgresTables[name] || sqliteOnlyTables[name] != "" {
			continue
		}
		drift = append(drift, "sqlite-only:"+name)
	}
	sort.Strings(drift)
	if len(drift) > 0 {
		t.Fatalf("schema drift (add the table to both schemas or whitelist it with a reason): %v", drift)
	}
}

// TestNewDatabaseHasNoRetiredProjectionTables pins Task 1.31: a fresh SQLite
// database no longer creates the retired upstream projections. Old databases
// keep the tables (nothing drops them); the Postgres migration history still
// names them, which is why they are whitelisted in the parity test above.
func TestNewDatabaseHasNoRetiredProjectionTables(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	for _, table := range []string{"upstream_targets", "upstream_models"} {
		var name string
		err := st.db.QueryRowContext(context.Background(),
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
		if err == nil {
			t.Fatalf("new database still creates %s", table)
		}
	}
}
