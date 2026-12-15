package appdbmigrate

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

// TestSchemaParity compares the SQLite startup schema with the Postgres
// migration schema: table names, column names, nullability and primary keys.
// Types and default expressions are dialect-specific and are only compared for
// presence, not spelling.
//
// Known asymmetries (retired eval tables, Postgres-only history, SQLite's
// schema marker) are listed with their reason in the store-side test and are
// skipped here by the same names.
func TestSchemaParity(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("skipped: set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres): %v", err)
	}
	sqliteStore, err := store.NewWithDatabase(t.TempDir(), "sqlite", filepath.Join(t.TempDir(), "parity.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer sqliteStore.Close()

	pg, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	defer pg.Close()

	skip := map[string]bool{
		"app_schema_status": true,
		// schema_migrations is created by the migration runner, not by an
		// *.up.sql file; SQLite records its own version in app_schema_status.
		"schema_migrations": true,
		"api_tokens":        true, "users": true,
		"datasets": true, "dataset_examples": true, "eval_runs": true,
		"experiment_runs": true, "scores": true, "semantic_nodes": true,
		"upstream_targets": true, "upstream_models": true,
		"overview_metric_buckets": true, "overview_metric_bucket_members": true,
		// Postgres keys parser_versions on a surrogate id plus a unique index
		// on (parser, version); SQLite keys it on PRIMARY KEY(parser, version).
		// Equivalent uniqueness, and the application never reads the surrogate.
		"parser_versions": true,
	}

	sqliteTables := sqliteColumnShape(t, sqliteStore)
	postgresTables := postgresColumnShape(t, pg)
	var drift []string
	for table, pgColumns := range postgresTables {
		if skip[table] {
			continue
		}
		sqliteColumns, ok := sqliteTables[table]
		if !ok {
			drift = append(drift, "missing in sqlite: table "+table)
			continue
		}
		drift = append(drift, compareColumnMaps(table, pgColumns, sqliteColumns)...)
	}
	sort.Strings(drift)
	if len(drift) > 0 {
		t.Fatalf("schema parity drift:\n%s", strings.Join(drift, "\n"))
	}
}

type columnShape struct {
	Nullable bool
	Primary  bool
}

func sqliteColumnShape(t *testing.T, st *store.Store) map[string]map[string]columnShape {
	t.Helper()
	tables := map[string]map[string]columnShape{}
	rows, err := st.DB().QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list sqlite tables: %v", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		names = append(names, name)
	}
	for _, table := range names {
		info, err := st.DB().QueryContext(context.Background(), `PRAGMA table_info("`+table+`")`)
		if err != nil {
			t.Fatalf("pragma %s: %v", table, err)
		}
		columns := map[string]columnShape{}
		for info.Next() {
			var cid, notNull, pk int
			var name, columnType string
			var defaultValue any
			if err := info.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
				_ = info.Close()
				t.Fatalf("scan pragma %s: %v", table, err)
			}
			// SQLite accepts NULL in a non-INTEGER PRIMARY KEY unless NOT NULL
			// is declared, while the Postgres schema makes every primary key
			// NOT NULL. Treat a primary-key column as non-nullable so the
			// comparison reflects the logical contract, not PRAGMA's quirk.
			columns[name] = columnShape{Nullable: notNull == 0 && pk == 0, Primary: pk > 0}
		}
		_ = info.Close()
		tables[table] = columns
	}
	return tables
}

func postgresColumnShape(t *testing.T, db *sql.DB) map[string]map[string]columnShape {
	t.Helper()
	rows, err := db.Query(`
		SELECT c.table_name, c.column_name,
		       c.is_nullable = 'YES' AS nullable,
		       EXISTS (
		         SELECT 1 FROM information_schema.table_constraints tc
		         JOIN information_schema.key_column_usage kcu
		           ON tc.constraint_name = kcu.constraint_name
		          AND tc.table_schema = kcu.table_schema
		         WHERE tc.constraint_type = 'PRIMARY KEY'
		           AND tc.table_schema = c.table_schema
		           AND tc.table_name = c.table_name
		           AND kcu.column_name = c.column_name
		       ) AS primary_key
		FROM information_schema.columns c
		WHERE c.table_schema = 'public'
		ORDER BY c.table_name, c.column_name`)
	if err != nil {
		t.Fatalf("query information_schema: %v", err)
	}
	defer rows.Close()
	tables := map[string]map[string]columnShape{}
	for rows.Next() {
		var table, column string
		var nullable, primary bool
		if err := rows.Scan(&table, &column, &nullable, &primary); err != nil {
			t.Fatalf("scan information_schema: %v", err)
		}
		if tables[table] == nil {
			tables[table] = map[string]columnShape{}
		}
		tables[table][column] = columnShape{Nullable: nullable, Primary: primary}
	}
	return tables
}

func compareColumnMaps(table string, want, got map[string]columnShape) []string {
	var drift []string
	for name, wantShape := range want {
		gotShape, ok := got[name]
		if !ok {
			drift = append(drift, "missing column: "+table+"."+name)
			continue
		}
		if wantShape.Nullable != gotShape.Nullable {
			drift = append(drift, "nullability differs: "+table+"."+name)
		}
		if wantShape.Primary != gotShape.Primary {
			drift = append(drift, "primary key differs: "+table+"."+name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			drift = append(drift, "extra column in sqlite: "+table+"."+name)
		}
	}
	return drift
}
