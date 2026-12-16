package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

// TestSchemaParity compares the live SQLite startup schema with the schema a
// Postgres deployment gets from the checked-in migrations: table names, column
// names, nullability and primary keys. Types and default expressions are
// dialect-specific and are only compared for presence, not spelling.
//
// The table-set exceptions live in postgresOnlyTables/sqliteOnlyTables with
// their reasons, so the static table-set test and this live check cannot drift
// apart. shapeSkip below records the pending shape-only exceptions.
func TestSchemaParity(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres): %v", err)
	}
	dir := t.TempDir()
	sqliteStore, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "parity.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer sqliteStore.Close()

	pg, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	defer pg.Close()

	shapeSkip := map[string]string{
		// schema_migrations is created by the migration runner, not by an
		// *.up.sql file; SQLite records its own version in app_schema_status.
		"schema_migrations": "created by the migration runner; SQLite records its version in app_schema_status",
		// Postgres keys parser_versions on a surrogate id plus a unique index
		// on (parser, version); SQLite keys it on PRIMARY KEY(parser, version).
		// Equivalent uniqueness, and the application never reads the surrogate.
		"parser_versions": "Postgres has a surrogate id plus unique (parser, version); SQLite has PRIMARY KEY(parser, version)",
	}
	skip := map[string]bool{}
	for table := range postgresOnlyTables {
		skip[table] = true
	}
	for table := range shapeSkip {
		skip[table] = true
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
	for table := range sqliteTables {
		if _, ok := postgresTables[table]; ok {
			continue
		}
		if sqliteOnlyTables[table] != "" {
			continue
		}
		drift = append(drift, "missing in postgres: table "+table)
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

func sqliteColumnShape(t *testing.T, st *Store) map[string]map[string]columnShape {
	t.Helper()
	rows, err := st.db.QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list sqlite tables: %v", err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			t.Fatalf("scan table: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		t.Fatalf("iterate sqlite tables: %v", err)
	}
	_ = rows.Close()

	tables := map[string]map[string]columnShape{}
	for _, table := range names {
		info, err := st.db.QueryContext(context.Background(), `PRAGMA table_info("`+table+`")`)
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
		if err := info.Err(); err != nil {
			_ = info.Close()
			t.Fatalf("iterate pragma %s: %v", table, err)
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
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate information_schema: %v", err)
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
