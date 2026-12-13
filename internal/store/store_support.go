// Store connection support: DSN normalization, SQLite helpers, rebinding-aware
// exec/query helpers, column probes and the startup backfills. Kept out of
// store.go so that file stays the constructor + migration entry point
// (Task 1.36; D85).

package store

import (
	"database/sql"
	"entgo.io/ent/dialect"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/pkg/llm"
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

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

// Close settles the derived read models and then closes the database handle.
//
// The deferred derived queues are process-local: once the handle is gone, whatever is still
// queued can only come back by rebuilding the derived tables from the index, and nothing
// calls that rebuild in normal operation. `serve` flushes explicitly on its shutdown path,
// but every other caller of this store (the analyze and db commands) only closes it, and a
// command that repaired usage or re-indexed a trace would otherwise commit the index row and
// leave the overview buckets and session summaries showing the old numbers forever. Flushing
// here covers all of them and is a no-op when the queue is empty.
//
// Close is idempotent: the second call does nothing, so a defer next to an explicit close
// does not flush a closed handle.
// DB exposes the store's rebinding database for schema checks and migrations.
// Application code must keep using the typed store methods.
func (s *Store) DB() *rebindingDB { return s.db }

func (s *Store) Close() error {
	if s == nil || !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	// Stop the background flusher first, then drain: a flush racing the close
	// would otherwise fail against a closed pool and requeue work nobody consumes.
	s.StopDerivedRefresh()
	s.flushDerivedRefresh()
	if s.db != nil && s.db.readDB != nil {
		// The read pool has no ent client of its own, so it is only closed here.
		defer func() { _ = s.db.readDB.Close() }()
	}
	if s.client != nil {
		return s.client.Close()
	}
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// EntClient returns the generated ent client backing this store.
func (s *Store) EntClient() *dao.Client {
	return s.client
}

func (s *Store) execTx(tx *sql.Tx, query string, args ...any) (sql.Result, error) {
	if s == nil || s.db == nil {
		return tx.Exec(query, args...)
	}
	return tx.Exec(s.db.rebind(query), args...)
}

// queryRowTx is execTx's read counterpart: a *sql.Tx from Begin does not carry
// the "?" to "$n" rebinding, so a statement with placeholders run directly on
// the transaction fails to parse on Postgres.
func (s *Store) queryRowTx(tx *sql.Tx, query string, args ...any) *sql.Row {
	if s == nil || s.db == nil {
		return tx.QueryRow(query, args...)
	}
	return tx.QueryRow(s.db.rebind(query), args...)
}

// queryTx is queryRowTx's multi-row counterpart.
func (s *Store) queryTx(tx *sql.Tx, query string, args ...any) (*sql.Rows, error) {
	if s == nil || s.db == nil {
		return tx.Query(query, args...)
	}
	return tx.Query(s.db.rebind(query), args...)
}

func (s *Store) hasColumn(table string, column string) (bool, error) {
	typ, err := s.columnType(table, column)
	if err != nil {
		return false, err
	}
	return typ != "", nil
}

func (s *Store) columnType(table string, column string) (string, error) {
	if s != nil && s.driver == "postgres" {
		var typ string
		err := s.db.QueryRow(`
			SELECT data_type
			FROM information_schema.columns
			WHERE table_schema = current_schema()
				AND table_name = ?
				AND column_name = ?
		`, table, column).Scan(&typ)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return typ, nil
	}

	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var (
		cid        int
		name       string
		typ        string
		notNull    int
		defaultVal sql.NullString
		pk         int
	)
	for rows.Next() {
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultVal, &pk); err != nil {
			return "", err
		}
		if name == column {
			return typ, rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return "", nil
}

func (s *Store) backfillTraceIDs() error {
	rows, err := s.db.Query(`SELECT path FROM logs WHERE trace_id = '' OR trace_id IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return err
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, path := range paths {
		if _, err := s.db.Exec(`UPDATE logs SET trace_id = ? WHERE path = ?`, uuid.NewString(), path); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) backfillSemantics() error {
	rows, err := s.db.Query(`SELECT path, url, provider, operation, endpoint FROM logs`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type rowData struct {
		path      string
		url       string
		provider  string
		operation string
		endpoint  string
	}
	var updates []rowData
	for rows.Next() {
		var row rowData
		if err := rows.Scan(&row.path, &row.url, &row.provider, &row.operation, &row.endpoint); err != nil {
			return err
		}
		if row.provider != "" && row.operation != "" && row.endpoint != "" {
			continue
		}
		semantics := llm.ClassifyPath(row.url, "")
		row.provider = semantics.Provider
		row.operation = semantics.Operation
		row.endpoint = semantics.Endpoint
		updates = append(updates, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, update := range updates {
		if _, err := s.db.Exec(
			`UPDATE logs SET provider = ?, operation = ?, endpoint = ? WHERE path = ?`,
			update.provider,
			update.operation,
			update.endpoint,
			update.path,
		); err != nil {
			return err
		}
	}
	return nil
}
