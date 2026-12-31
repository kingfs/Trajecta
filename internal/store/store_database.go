// Database opening support: driver normalization, DSN/SQLite helpers and schema-readiness checks, moved verbatim from store.go.

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"entgo.io/ent/dialect"
	"github.com/kingfs/Trajecta/internal/config"
)

func (s *Store) requirePostgresApplicationMigrations() error {
	if s.driver != "postgres" {
		return nil
	}
	var migrationTableExists bool
	if err := s.db.QueryRow(`SELECT EXISTS (
		SELECT 1
		FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = 'schema_migrations'
	)`).Scan(&migrationTableExists); err != nil {
		return fmt.Errorf("check postgres application migrations: %w", err)
	}
	if !migrationTableExists {
		return errors.New("postgres application schema is not initialized: schema_migrations table is missing; run `server db migrate up` with the same config before starting with database.auto_migrate=false")
	}
	// The tables a served process needs beyond what ent's own schema creates.
	// `overview_metric_buckets` and `overview_metric_bucket_members` used to be
	// checked here; they are no longer written or read, so a database that still
	// has them, and one that never did, both serve.
	for _, table := range []string{"session_summaries", "channel_credentials", "derived_refresh_pending", "credential_mask_audit_pending"} {
		var exists bool
		if err := s.db.QueryRow(`SELECT EXISTS (
			SELECT 1
			FROM information_schema.tables
			WHERE table_schema = current_schema() AND table_name = ?
		)`, table).Scan(&exists); err != nil {
			return fmt.Errorf("check postgres %s migration: %w", table, err)
		}
		if !exists {
			return fmt.Errorf("postgres application schema is missing %s; run `server db migrate up` to apply ent/postgres-migrations before enabling service traffic", table)
		}
	}
	// `loadObservationMetadata` reads one parse job per trace id without a
	// newest-row subquery, which is only correct while trace_id is unique. Refuse
	// to serve rather than quietly return a job chosen by row order.
	for _, index := range []string{"parsejob_trace_id_unique"} {
		var exists bool
		if err := s.db.QueryRow(`SELECT EXISTS (
			SELECT 1
			FROM pg_indexes
			WHERE schemaname = current_schema() AND indexname = ?
		)`, index).Scan(&exists); err != nil {
			return fmt.Errorf("check postgres %s migration: %w", index, err)
		}
		if !exists {
			return fmt.Errorf("postgres application schema is missing the index %s; run `server db migrate up` to apply ent/postgres-migrations before enabling service traffic", index)
		}
	}
	return nil
}

// openReadPool opens the second, read-only pool when the caller asked for a
// different size or a statement timeout. It returns nil to mean "use the write
// pool", which keeps SQLite and every test on the single-pool behaviour.
//
// The pool is only useful on Postgres: SQLite serialises writers at the file
// level, so a second pool there would add contention rather than remove it.
func openReadPool(driver string, dsn string, dbPath string, outputDir string, opts DatabaseOptions) (*sql.DB, error) {
	if driver != "postgres" {
		return nil, nil
	}
	if opts.ReadMaxOpenConns <= 0 && opts.ReadStatementTimeout <= 0 {
		return nil, nil
	}
	readDSN := dsn
	if opts.ReadStatementTimeout > 0 {
		// lib/pq takes statement_timeout as a connection option, which the server
		// applies to every statement on the connection. `options` is the
		// server-side form and does not depend on pq parsing the value.
		var err error
		readDSN, err = dsnWithConnectionOption(dsn, "statement_timeout", strconv.FormatInt(opts.ReadStatementTimeout.Milliseconds(), 10))
		if err != nil {
			return nil, err
		}
	}
	readDB, err := openObservedDatabase("postgres", readDSN)
	if err != nil {
		return nil, fmt.Errorf("open postgres read pool: %w", err)
	}
	if opts.ReadMaxOpenConns > 0 {
		readDB.SetMaxOpenConns(opts.ReadMaxOpenConns)
	}
	if opts.ReadMaxIdleConns > 0 {
		readDB.SetMaxIdleConns(opts.ReadMaxIdleConns)
	} else if opts.ReadMaxOpenConns > 0 {
		readDB.SetMaxIdleConns(opts.ReadMaxOpenConns)
	}
	// Fail at startup rather than on the first Monitor request. The database is
	// already required to be reachable for the write pool.
	if err := readDB.Ping(); err != nil {
		_ = readDB.Close()
		return nil, fmt.Errorf("connect postgres read pool: %w", err)
	}
	return readDB, nil
}

// dsnWithConnectionOption adds or replaces one libpq connection option. It keeps
// the rest of the DSN byte for byte so a URL that only differs by one option
// still points at the same server, and it leaves a DSN without an option it
// cannot parse untouched rather than guessing.
func dsnWithConnectionOption(dsn string, key string, value string) (string, error) {
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Scheme == "" {
		return "", fmt.Errorf("postgres read pool needs a URL DSN to apply %s; got %q", key, config.RedactDSN(dsn))
	}
	query := parsed.Query()
	query.Set(key, value)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func (s *Store) ping() error {
	if s.db == nil {
		return nil
	}
	return s.db.Ping()
}

func normalizeDatabaseDriver(driver string) string {
	driver = strings.ToLower(strings.TrimSpace(driver))
	switch driver {
	case "":
		// The driver is never chosen implicitly as SQLite: an unset driver means
		// Postgres, and a missing DSN then fails loudly instead of creating a
		// local database file.
		return "postgres"
	case "postgresql":
		return "postgres"
	default:
		return driver
	}
}

func openStoreDatabase(outputDir string, driver string, dsn string) (*sql.DB, string, string, error) {
	switch driver {
	case "sqlite":
		dbPath := config.SQLitePathFromDSN(dsn)
		if strings.TrimSpace(dbPath) == "" {
			dbPath = config.ResolveDefaultSQLitePath(outputDir)
		}
		if dbPath != ":memory:" {
			if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
				return nil, "", "", err
			}
		}
		db, err := openObservedDatabase("sqlite", sqliteDSN(dbPath))
		if err != nil {
			return nil, "", "", err
		}
		return db, dbPath, dialect.SQLite, nil
	case "postgres":
		if strings.TrimSpace(dsn) == "" {
			return nil, "", "", errors.New("postgres store dsn is required")
		}
		db, err := openObservedDatabase("postgres", dsn)
		if err != nil {
			return nil, "", "", err
		}
		return db, dsn, dialect.Postgres, nil
	default:
		return nil, "", "", fmt.Errorf("store driver %q is not supported yet", driver)
	}
}

func sqliteDSN(dbPath string) string {
	dbPath = normalizeSQLiteFilePath(dbPath)
	values := url.Values{}
	for _, pragma := range []string{
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"busy_timeout(5000)",
		"wal_autocheckpoint(1000)",
	} {
		values.Add("_pragma", pragma)
	}
	u := url.URL{
		Scheme:   "file",
		Path:     dbPath,
		RawQuery: values.Encode(),
	}
	return u.String()
}

func normalizeSQLiteFilePath(dbPath string) string {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" || dbPath == ":memory:" || filepath.IsAbs(dbPath) {
		return dbPath
	}
	if abs, err := filepath.Abs(dbPath); err == nil {
		return abs
	}
	return dbPath
}
