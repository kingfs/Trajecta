package store

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// postgresOnlyTables is the deliberate asymmetry. Every entry carries the
// reason; a new table that appears here without one is a schema drift bug.
var postgresOnlyTables = map[string]string{
	"api_tokens":                     "auth tables are created by ent AutoMigrate in SQLite and by versioned migrations in Postgres",
	"users":                          "same as api_tokens",
	"datasets":                       "retired eval feature; Postgres history creates it and 20261231235900_drop_retired_schema drops it only when all five eval tables are empty; SQLite never created it",
	"dataset_examples":               "retired eval feature; see datasets",
	"eval_runs":                      "retired eval feature; see datasets",
	"experiment_runs":                "retired eval feature; see datasets",
	"scores":                         "retired eval feature; see datasets",
	"parser_versions":                "retired write-only metadata; Postgres history creates it and 20261231235900_drop_retired_schema drops it only when empty; SQLite no longer creates it",
	"semantic_nodes":                 "dropped by migration 20261111000000_drop_semantic_nodes; named only in migration history",
	"upstream_targets":               "retired legacy projection; Postgres history creates it and 20261231235900_drop_retired_schema drops it unconditionally; SQLite no longer creates it",
	"upstream_models":                "retired legacy projection; see upstream_targets",
	"overview_metric_buckets":        "overview metric cache exists only in Postgres migration history",
	"overview_metric_bucket_members": "overview metric cache exists only in Postgres migration history",
}

// TestNewSQLiteSchemaOmitsRetiredStructures pins the T8 contract on a new
// SQLite database: the retired projection tables, parser_versions, the eval
// tables and channel_configs.allow_unknown_models must not be created at all.
func TestNewSQLiteSchemaOmitsRetiredStructures(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	for _, table := range []string{
		"upstream_targets",
		"upstream_models",
		"parser_versions",
		"datasets",
		"dataset_examples",
		"eval_runs",
		"experiment_runs",
		"scores",
	} {
		t.Run(table, func(t *testing.T) {
			var count int
			if err := st.db.QueryRow(
				`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table,
			).Scan(&count); err != nil {
				t.Fatalf("query sqlite_master error = %v", err)
			}
			if count != 0 {
				t.Fatalf("retired table %q was created by the new SQLite schema", table)
			}
		})
	}

	hasColumn, err := st.hasColumn("channel_configs", "allow_unknown_models")
	if err != nil {
		t.Fatalf("hasColumn() error = %v", err)
	}
	if hasColumn {
		t.Fatal("new SQLite schema still creates channel_configs.allow_unknown_models")
	}
}

// TestSQLiteUpgradePrunesRetiredStructuresSafely covers an existing SQLite
// database from before the retirement. Empty retired tables are dropped,
// historical parser_versions/eval rows are never deleted, and the old
// projection tables plus the dropped column always disappear.
func TestSQLiteUpgradePrunesRetiredStructuresSafely(t *testing.T) {
	cases := []struct {
		name       string
		parserRows int
		evalRows   int
		wantParser bool
		wantEval   bool
	}{
		{name: "all empty"},
		{name: "parser history", parserRows: 1, wantParser: true},
		{name: "eval history", evalRows: 1, wantEval: true},
	}
	legacyTables := []string{
		`CREATE TABLE upstream_targets (id TEXT PRIMARY KEY, base_url TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE upstream_models (id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT, upstream_id TEXT NOT NULL, model TEXT NOT NULL, source TEXT NOT NULL DEFAULT '', seen_at datetime NOT NULL)`,
		`CREATE TABLE parser_versions (parser TEXT NOT NULL, version TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', created_at datetime NOT NULL, PRIMARY KEY (parser, version))`,
		`CREATE TABLE datasets (id TEXT PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE dataset_examples (id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT, dataset_id TEXT NOT NULL, trace_id TEXT NOT NULL)`,
		`CREATE TABLE eval_runs (id TEXT PRIMARY KEY)`,
		`CREATE TABLE experiment_runs (id TEXT PRIMARY KEY)`,
		`CREATE TABLE scores (id TEXT PRIMARY KEY)`,
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			st, err := newSQLiteTestStore(dir)
			if err != nil {
				t.Fatalf("newSQLiteTestStore() error = %v", err)
			}
			// Recreate the retired structures the way an older SQLite
			// database has them.
			if _, err := st.db.Exec(`ALTER TABLE channel_configs ADD COLUMN allow_unknown_models bool NOT NULL DEFAULT false`); err != nil {
				t.Fatalf("add legacy column: %v", err)
			}
			if _, err := st.db.Exec(`INSERT INTO channel_configs (id, name, base_url, created_at, updated_at) VALUES ('legacy-channel', 'legacy', 'https://example.com', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
				t.Fatalf("seed channel_configs: %v", err)
			}
			for _, stmt := range legacyTables {
				if _, err := st.db.Exec(stmt); err != nil {
					t.Fatalf("create legacy structure: %v", err)
				}
			}
			if _, err := st.db.Exec(`INSERT INTO upstream_targets (id) VALUES ('legacy-target')`); err != nil {
				t.Fatalf("seed upstream_targets: %v", err)
			}
			if tc.parserRows > 0 {
				if _, err := st.db.Exec(`INSERT INTO parser_versions (parser, version, created_at) VALUES ('xir', '0.1.0', CURRENT_TIMESTAMP)`); err != nil {
					t.Fatalf("seed parser_versions: %v", err)
				}
			}
			if tc.evalRows > 0 {
				if _, err := st.db.Exec(`INSERT INTO dataset_examples (dataset_id, trace_id) VALUES ('ds-1', 'trace-1')`); err != nil {
					t.Fatalf("seed dataset_examples: %v", err)
				}
			}
			if err := st.Close(); err != nil {
				t.Fatalf("Close() error = %v", err)
			}

			// Reopening applies the startup schema and its retired-schema prune.
			st, err = newSQLiteTestStore(dir)
			if err != nil {
				t.Fatalf("reopen newSQLiteTestStore() error = %v", err)
			}
			defer st.Close()

			for _, table := range []string{"upstream_targets", "upstream_models"} {
				if count := countSQLiteTables(t, st, table); count != 0 {
					t.Fatalf("upgrade left retired projection table %q", table)
				}
			}
			hasColumn, err := st.hasColumn("channel_configs", "allow_unknown_models")
			if err != nil {
				t.Fatalf("hasColumn() error = %v", err)
			}
			if hasColumn {
				t.Fatal("upgrade left retired column channel_configs.allow_unknown_models")
			}
			if rows := countSQLiteRows(t, st, "channel_configs"); rows != 1 {
				t.Fatalf("channel_configs rows after upgrade = %d, want 1", rows)
			}

			parserExists := countSQLiteTables(t, st, "parser_versions") == 1
			if parserExists != tc.wantParser {
				t.Fatalf("parser_versions exists = %v, want %v", parserExists, tc.wantParser)
			}
			if tc.wantParser {
				if rows := countSQLiteRows(t, st, "parser_versions"); rows != tc.parserRows {
					t.Fatalf("parser_versions rows = %d, want %d", rows, tc.parserRows)
				}
				// A kept historical table is no longer written.
				if err := st.SaveObservation(observe.TraceObservation{
					TraceID:       "trace-after-upgrade",
					Parser:        "xir",
					ParserVersion: "0.1.0",
					Status:        observe.ParseStatusParsed,
				}); err != nil {
					t.Fatalf("SaveObservation() error = %v", err)
				}
				if rows := countSQLiteRows(t, st, "parser_versions"); rows != tc.parserRows {
					t.Fatalf("parser_versions rows after observation save = %d, want unchanged %d", rows, tc.parserRows)
				}
			}

			evalTables := []string{"datasets", "dataset_examples", "eval_runs", "experiment_runs", "scores"}
			for _, table := range evalTables {
				exists := countSQLiteTables(t, st, table) == 1
				if exists != tc.wantEval {
					t.Fatalf("%s exists = %v, want %v", table, exists, tc.wantEval)
				}
			}
			if tc.wantEval {
				if rows := countSQLiteRows(t, st, "dataset_examples"); rows != tc.evalRows {
					t.Fatalf("dataset_examples rows = %d, want %d", rows, tc.evalRows)
				}
			}
		})
	}
}

func countSQLiteTables(t *testing.T, st *Store, table string) int {
	t.Helper()
	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
		t.Fatalf("count sqlite table %s error = %v", table, err)
	}
	return count
}

func countSQLiteRows(t *testing.T, st *Store, table string) int {
	t.Helper()
	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatalf("count rows in %s error = %v", table, err)
	}
	return count
}

// sqliteOnlyTables is the other direction.
var sqliteOnlyTables = map[string]string{
	"app_schema_status": "SQLite startup-schema marker; Postgres tracks versions in schema_migrations",
}

var createTablePattern = regexp.MustCompile(`(?i)CREATE TABLE(?: IF NOT EXISTS)?\s+"?([a-zA-Z0-9_]+)"?`)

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
