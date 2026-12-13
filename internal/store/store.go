package store

import (
	"context"
	"crypto/cipher"
	"database/sql"
	entsql "entgo.io/ent/dialect/sql"
	"errors"
	"fmt"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type LogEntry struct {
	ID              string
	Header          recordfile.RecordHeader
	LogPath         string
	SessionID       string
	SessionSource   string
	WindowID        string
	ClientRequestID string
	Observation     ObservationMetadata
}

type Stats struct {
	TotalRequest   int
	AvgTTFT        int
	TotalTokens    int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	// Current* counts the trailing 60s over the same filtered rows; Avg*
	// divides the filtered totals by the filter window span (0 when unwindowed).
	CurrentRPM     int
	CurrentTPM     int
	AvgRPM         float64
	AvgTPM         float64
	RatesSampledAt time.Time
}

type Store struct {
	db                    *rebindingDB
	client                *dao.Client
	outputDir             string
	dbPath                string
	driver                string
	secrets               *secretBox
	useSessionSummaryRead bool
	shared                *storeShared
	// closed makes Close idempotent, so an explicit close next to a deferred one does
	// not flush or close the handle twice.
	closed atomic.Bool
}

// storeShared keeps the state that every Store view of the same database must
// share. ConfigurationTransaction builds a view whose db/client are rebound to
// one transaction; if the writer locks or the live system-event subscribers were
// copied instead of shared, such a view would silently diverge from the store it
// was derived from.
type storeShared struct {
	configMu   sync.Mutex
	upstreamMu sync.Mutex
	syncMu     sync.Mutex
	eventMu    sync.Mutex
	eventSeq   uint64
	eventSubs  map[chan SystemEventNotification]struct{}
	changeMu   sync.Mutex
	changeSubs map[chan Change]struct{}

	// claimMu serializes the SQLite task claims. Postgres takes its rows with
	// FOR UPDATE SKIP LOCKED, so two claimers cannot overlap there; SQLite has no
	// row locks, and this lock keeps two goroutines in one process from reading
	// the same queued rows before either UPDATE lands.
	claimMu sync.Mutex

	// derivedMu guards the deferred derived-table queues; derivedFlushMu
	// serializes the flushes themselves. See markSessionSummariesRefresh.
	derivedMu       sync.Mutex
	derivedFlushMu  sync.Mutex
	derivedTraces   map[string]struct{}
	derivedSessions map[string]struct{}
	// derivedAsync is set by StartDerivedRefresh and moves the queue off the read
	// path: while it is set a background goroutine is the only consumer, and a
	// reader answers from whatever the read model already holds instead of paying
	// for a whole-session rebuild. Until it is set - the default, and what every
	// test and CLI command keeps - a reader applies the queue itself, so a read is
	// immediately consistent with the write that preceded it.
	derivedAsync  atomic.Bool
	derivedSignal chan struct{}
	derivedLifeMu sync.Mutex
	derivedState  int
	derivedStop   chan struct{}
	derivedDone   chan struct{}
	// derivedLimit overrides derivedQueueLimit when positive; tests use it to
	// observe the bound without writing the default number of recordings.
	derivedLimit int

	// statsMu guards the one-entry request-statistics cache. The monitor list
	// page asks for the same aggregate on every page it renders, and a log write
	// clears the entry, so a cached value is either current or at most
	// statsCacheTTL old. See Stats.
	statsMu    sync.Mutex
	statsKey   string
	statsValue Stats
	statsAt    time.Time
}

// statsCacheTTL bounds how long Stats may serve a cached aggregate. Log writes
// clear the entry, so the bound only matters for writes the store does not see.
const statsCacheTTL = 15 * time.Second

type DatabaseOptions struct {
	AutoMigrate           bool
	UseSessionSummaryRead bool
	// ReadMaxOpenConns, ReadMaxIdleConns and ReadStatementTimeout configure a
	// second connection pool for read-only statements. Zero leaves every
	// statement on the single pool, which is what the tests and SQLite use.
	//
	// The proxy and the Monitor share one process. A cold page on the Monitor
	// can run for tens of seconds on this deployment's rotational disk (a 30-day
	// Overview measured 14 s), and with one small pool those reads hold every
	// connection the proxy needs to persist what it just recorded. Two pools
	// bound that damage to the Monitor.
	ReadMaxOpenConns     int
	ReadMaxIdleConns     int
	ReadStatementTimeout time.Duration
}

type rebindingDB struct {
	*sql.DB
	tx     *sql.Tx
	driver string
	// readDB, when non-nil, serves statements that only read. See
	// isReadOnlyStatement for exactly which ones qualify; everything else, and
	// everything inside a transaction, stays on the write pool.
	readDB *sql.DB
}

// ErrNestedTransaction reports an attempt to open a second, independent
// transaction from a store that already runs inside one. database/sql has no
// nested transactions, and the promoted *sql.DB.Begin/BeginTx would silently
// borrow a pooled connection and escape the outer transaction.
var ErrNestedTransaction = errors.New("store: nested transaction on a transaction-scoped store")

func (db *rebindingDB) Begin() (*sql.Tx, error) {
	return db.BeginTx(context.Background(), nil)
}

func (db *rebindingDB) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	if db == nil || db.DB == nil {
		return nil, errors.New("store: database is not configured")
	}
	if db.tx != nil {
		return nil, ErrNestedTransaction
	}
	return db.DB.BeginTx(ctx, opts)
}

func (db *rebindingDB) Exec(query string, args ...any) (sql.Result, error) {
	return db.ExecContext(context.Background(), query, args...)
}

func (db *rebindingDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if db.tx != nil {
		return db.tx.ExecContext(ctx, db.rebind(query), args...)
	}
	return db.DB.ExecContext(ctx, db.rebind(query), args...)
}

func (db *rebindingDB) Query(query string, args ...any) (*sql.Rows, error) {
	return db.QueryContext(context.Background(), query, args...)
}

func (db *rebindingDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if db.tx != nil {
		return db.tx.QueryContext(ctx, db.rebind(query), args...)
	}
	return db.queryPool(query).QueryContext(ctx, db.rebind(query), args...)
}

func (db *rebindingDB) QueryRow(query string, args ...any) *sql.Row {
	return db.QueryRowContext(context.Background(), query, args...)
}

func (db *rebindingDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if db.tx != nil {
		return db.tx.QueryRowContext(ctx, db.rebind(query), args...)
	}
	return db.queryPool(query).QueryRowContext(ctx, db.rebind(query), args...)
}

// queryPool picks the connection pool for a statement issued outside a
// transaction. Only statements that cannot write go to the read pool.
func (db *rebindingDB) queryPool(query string) *sql.DB {
	if db.readDB != nil && isReadOnlyStatement(query) {
		return db.readDB
	}
	return db.DB
}

// isReadOnlyStatement reports whether a statement is unambiguously a read.
//
// The rule is deliberately narrow: only a statement whose first keyword is
// SELECT or VALUES is a read. Everything else - INSERT, UPDATE, DELETE, WITH,
// DDL, PRAGMA, and anything this function does not recognise - goes to the write
// pool, because sending a write to the read pool would be a silent behaviour
// change and sending a read to the write pool only costs it the read timeout.
//
// Two shapes make the narrow rule necessary rather than merely cautious:
//
//   - The job claims are `UPDATE ... RETURNING` executed through Query: their
//     first keyword is UPDATE. Their row lock is a `SELECT ... FOR UPDATE SKIP
//     LOCKED` subquery inside that UPDATE, so no bare locking SELECT exists to
//     misroute - but if one is ever added, it must be routed by hand.
//   - A data-modifying CTE starts with WITH, so WITH is never treated as a read.
func isReadOnlyStatement(query string) bool {
	rest := strings.TrimLeft(query, " \t\r\n")
	for {
		switch {
		case strings.HasPrefix(rest, "--"):
			end := strings.IndexByte(rest, '\n')
			if end < 0 {
				return false
			}
			rest = strings.TrimLeft(rest[end+1:], " \t\r\n")
			continue
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest[2:], "*/")
			if end < 0 {
				return false
			}
			rest = strings.TrimLeft(rest[2+end+2:], " \t\r\n")
			continue
		}
		break
	}
	keyword := rest
	if idx := strings.IndexAny(keyword, " \t\r\n(;"); idx >= 0 {
		keyword = keyword[:idx]
	}
	switch strings.ToUpper(keyword) {
	case "SELECT", "VALUES":
		return true
	default:
		return false
	}
}

func (db *rebindingDB) rebind(query string) string {
	if db == nil || db.driver != "postgres" {
		return query
	}
	return rebindPostgresPlaceholders(query)
}

func rebindPostgresPlaceholders(query string) string {
	var b strings.Builder
	b.Grow(len(query) + 8)
	arg := 1
	inSingleQuote := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' {
			b.WriteByte(ch)
			if inSingleQuote && i+1 < len(query) && query[i+1] == '\'' {
				i++
				b.WriteByte(query[i])
				continue
			}
			inSingleQuote = !inSingleQuote
			continue
		}
		if ch == '?' && !inSingleQuote {
			b.WriteByte('$')
			fmt.Fprint(&b, arg)
			arg++
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

const (
	localSecretKeyFile = "trace_index.secret"
	secretEnvelopeV1   = "tlsec:v1:"
)

type secretBox struct {
	aead        cipher.AEAD
	mode        string
	keyPath     string
	fingerprint string
	// indexKey is the raw active key, kept so the secret-mapping store can key
	// its dedupe index with HMAC rather than an unkeyed hash. An unkeyed hash of
	// a mobile number is brute-forceable in seconds, and the index key is part of
	// the on-disk file.
	indexKey []byte
	// keys retains every key that may still have sealed a row. A rotation keeps
	// the previous keys here so a crash between writing the new active key and
	// re-encrypting the rows cannot make the installation unreadable.
	keys        map[string]*secretKey
	activeID    string
	keyring     *localKeyring
	keyringPath string
}

type SecretStatus struct {
	Mode        string `json:"mode"`
	KeyPath     string `json:"key_path"`
	Exists      bool   `json:"exists"`
	Readable    bool   `json:"readable"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Error       string `json:"error,omitempty"`
}

type SecretRotationResult struct {
	Mode           string `json:"mode"`
	KeyPath        string `json:"key_path"`
	BackupPath     string `json:"backup_path,omitempty"`
	OldFingerprint string `json:"old_fingerprint"`
	NewFingerprint string `json:"new_fingerprint"`
	ChannelCount   int    `json:"channel_count"`
	APIKeyCount    int    `json:"api_key_count"`
	HeaderCount    int    `json:"header_count"`
	// FindingHashCount is how many stored finding fingerprints the new key
	// invalidated. They are blanked rather than left stale: a fingerprint is
	// keyed by the local secret, so an old one no longer matches the value
	// recomputed on the next audit read and would split one issue into two
	// cards. The read falls back to per-place grouping until a reanalysis writes
	// new ones.
	FindingHashCount int64 `json:"finding_hash_count"`
}

type rotatedChannelSecret struct {
	id             string
	apiKey         []byte
	hasAPIKey      bool
	headersJSON    string
	secretKeyCount int
}

type ListPageResult struct {
	Items      []LogEntry
	Total      int
	Page       int
	PageSize   int
	TotalPages int
}

type ListFilter struct {
	Query            string
	Provider         string
	Model            string
	Endpoint         string
	SelectedUpstream string
	// Harness is the canonical client-harness id (for example `claude-code`)
	// recorded by pkg/harness. The filter is an exact, case-insensitive
	// match because the id is a controlled vocabulary, not free text: the UI
	// sends one value from its harness facet.
	Harness           string
	Status            string
	ObservationStatus string
	MissingUsage      bool
	MinDurationMs     int64
	MaxDurationMs     int64
	MinTTFTMs         int64
	MaxTTFTMs         int64
	MinTokens         int
	MaxTokens         int
	// Since bounds the list to records written at or after it, which is what the
	// Monitor's 今天/近 7 天/近 30 天 control sends. The zero value means "no
	// bound", so a caller that sends no window - including every existing API
	// caller - keeps the list it had.
	Since time.Time
	// Project filters sessions by the project root key they were attributed to
	// (the value `projectid` produced and session_projects stores). It is a
	// session-level filter: a session belongs to the project it started in, so
	// both session read paths answer it from session_projects rather than from
	// a per-request declaration.
	Project string
	// ProjectKeys is Project expanded to every raw root key that resolves to
	// it, including operator aliases. The store fills it in before querying;
	// callers set Project only.
	ProjectKeys []string
}

type GroupingInfo struct {
	SessionID       string
	SessionSource   string
	WindowID        string
	ClientRequestID string
}

type ModelAliasRecord struct {
	ID          string
	Alias       string
	TargetModel string
	ChannelID   string
	Enabled     bool
	Description string
	Source      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

var ErrModelAliasConflict = errors.New("model alias conflict")

type ModelCatalogRecord struct {
	Model       string
	DisplayName string
	Family      string
	Vendor      string
	Description string
	TagsJSON    string
	FirstSeenAt time.Time
	LastSeenAt  time.Time
	LastUsedAt  time.Time
}

type UpstreamFailureRecord struct {
	TraceID    string
	Model      string
	Endpoint   string
	StatusCode int
	RecordedAt time.Time
	Reason     string
	ErrorText  string
}

type UpstreamDetail struct {
	Analytics      UpstreamAnalyticsRecord
	Traces         []LogEntry
	Models         []CountItem
	Endpoints      []CountItem
	FailureReasons []CountItem
	Timeline       []TimeCountItem
}

type CountItem struct {
	Label string
	Count int
}

type RoutingFailureRecord struct {
	TraceID    string
	Model      string
	Endpoint   string
	RecordedAt time.Time
	Reason     string
	ErrorText  string
	StatusCode int
}

type AnalysisRunRecord struct {
	ID              int64
	TraceID         string
	SessionID       string
	Kind            string
	Analyzer        string
	AnalyzerVersion string
	Model           string
	InputRef        string
	OutputJSON      string
	Status          string
	CreatedAt       time.Time
}

type TimeCountItem struct {
	Time  time.Time
	Count int
}

type UsageSummaryRecord struct {
	RequestCount     int
	SuccessRequest   int
	FailedRequest    int
	SuccessRate      float64
	MissingUsage     int
	TotalTokens      int
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
	AvgTTFT          int
	AvgDurationMs    int64
	LastSeen         time.Time
	// Current* is the trailing-60s rate; Avg* is the window totals divided by
	// the window span in minutes (0 when unwindowed).
	CurrentRPM     int
	CurrentTPM     int
	AvgRPM         float64
	AvgTPM         float64
	RatesSampledAt time.Time
}

type UsageTrendRecord struct {
	Time          time.Time
	RequestCount  int
	FailedRequest int
	MissingUsage  int
	TotalTokens   int
	ModelCount    int
	// RPM/TPM are the bucket totals normalized by the bucket span in minutes.
	RPM float64
	TPM float64
}

func NewWithDatabase(outputDir string, driver string, dsn string, maxOpenConns int, maxIdleConns int) (*Store, error) {
	return NewWithDatabaseOptions(outputDir, driver, dsn, maxOpenConns, maxIdleConns, DatabaseOptions{AutoMigrate: true})
}

func NewWithDatabaseOptions(outputDir string, driver string, dsn string, maxOpenConns int, maxIdleConns int, opts DatabaseOptions) (*Store, error) {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, err
	}
	secrets, err := newLocalSecretBox(outputDir)
	if err != nil {
		return nil, err
	}
	driver = normalizeDatabaseDriver(driver)
	if driver != "sqlite" && driver != "postgres" {
		return nil, fmt.Errorf("store driver %q is not supported yet", driver)
	}

	db, dbPath, entDialect, err := openStoreDatabase(outputDir, driver, dsn)
	if err != nil {
		return nil, err
	}
	if maxOpenConns > 0 {
		db.SetMaxOpenConns(maxOpenConns)
	}
	if maxIdleConns > 0 {
		db.SetMaxIdleConns(maxIdleConns)
	}
	readDB, err := openReadPool(driver, dsn, dbPath, outputDir, opts)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	st := &Store{
		db:                    &rebindingDB{DB: db, driver: driver, readDB: readDB},
		client:                dao.NewClient(dao.Driver(entsql.OpenDB(entDialect, db))),
		outputDir:             outputDir,
		dbPath:                dbPath,
		driver:                driver,
		shared:                &storeShared{derivedSignal: make(chan struct{}, 1)},
		secrets:               secrets,
		useSessionSummaryRead: opts.UseSessionSummaryRead,
	}
	if opts.AutoMigrate {
		if err := st.initSchema(); err != nil {
			_ = st.Close()
			return nil, err
		}
	}

	if !opts.AutoMigrate {
		if err := st.ping(); err != nil {
			_ = st.Close()
			return nil, err
		}
		if driver == "postgres" {
			if err := st.requirePostgresApplicationMigrations(); err != nil {
				_ = st.Close()
				return nil, err
			}
		}
	}

	return st, nil
}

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
	for _, table := range []string{"session_summaries"} {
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
