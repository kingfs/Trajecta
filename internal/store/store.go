package store

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/channelconfig"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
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
	// divides the filtered totals by the span from the filter start to the
	// current instant (0 when unwindowed).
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
	// backfillMu serializes the historical sweep's cursor transitions with
	// ResetBackfillState. The planner holds it across load -> sweep -> save so an
	// explicit reset or a scope-change reset cannot land between the load and the
	// save and be overwritten by the stale cursor.
	backfillMu sync.Mutex
	syncMu     sync.Mutex
	eventMu    sync.Mutex
	eventSeq   uint64
	eventSubs  map[chan SystemEventNotification]struct{}
	changeMu   sync.Mutex
	changeSubs map[chan string]struct{}

	// taskDispatcherMu guards the optional queue dispatcher. The database is
	// still the task ledger, but a task row must also be announced to the
	// configured queue. Keeping the hook on the shared store means every view
	// (recorder finalizers, reanalysis services, the backfill planner) reaches
	// the same dispatcher without threading a queue client through each caller.
	// The dispatcher is deliberately optional: CLI commands that never start a
	// queue still write ledger rows, and the server's outbox relay publishes
	// those rows when a serve process starts.
	taskDispatcherMu sync.RWMutex
	taskDispatcher   TaskDispatcher

	// derivedMu guards the derived-refresh tuning fields below; derivedFlushMu
	// serializes drains of the durable pending table (derived_refresh_pending).
	// See derived_queue_store.go.
	derivedMu      sync.Mutex
	derivedFlushMu sync.Mutex
	// derivedAsync is set by StartDerivedRefresh and moves the pending marks off
	// the read path: while it is set a background goroutine is the only consumer,
	// and a reader answers from whatever the read model already holds instead of
	// paying for a whole-session rebuild. Until it is set - the default, and what
	// every test and CLI command keeps - a reader drains the pending table itself,
	// so a read is immediately consistent with the write that preceded it.
	derivedAsync  atomic.Bool
	derivedSignal chan struct{}
	derivedLifeMu sync.Mutex
	derivedState  int
	derivedStop   chan struct{}
	derivedDone   chan struct{}
	// derivedLimit overrides derivedQueueLimit when positive; tests use it to
	// observe the batch/backpressure bound without writing the default number of
	// recordings.
	derivedLimit int
	// derivedRetryBase overrides the initial retry delay when positive; tests use
	// it to observe retries without waiting for the production schedule.
	derivedRetryBase time.Duration
	// derivedPendingHint approximates how many pending marks were committed since
	// the last drain. It is only a backpressure hint that triggers a synchronous
	// drain at the bound; derived_refresh_pending is the source of truth.
	derivedPendingHint atomic.Int64
	// Test observability counters for whole-session rebuilds performed by a drain.
	// Production code never reads them.
	derivedSummaryRebuilds atomic.Int64
	derivedProjectRebuilds atomic.Int64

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
	// CredentialKeyCount is how many additional per-channel API keys
	// (channel_credentials.api_key_ciphertext) were re-encrypted. The primary
	// key count stays in APIKeyCount.
	CredentialKeyCount int `json:"credential_key_count"`
	HeaderCount        int `json:"header_count"`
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

type rotatedChannelCredentialSecret struct {
	channelID string
	id        string
	apiKey    []byte
}

type ListPageResult struct {
	Items      []LogEntry
	Total      int
	Page       int
	PageSize   int
	TotalPages int
	// HasMore reports whether another page exists after this one. A full page
	// alone does not prove that: when the filtered count is an exact multiple of
	// pageSize, the last page is full and the keyset position must not be
	// offered as a next_cursor that can only lead to an empty page.
	HasMore bool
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
	// Channels filters by channel id with a case-insensitive exact match. It
	// also matches rows recorded before channel_id was indexed through the
	// legacy selected_upstream_id value or its "<channel>:" prefix. Multiple
	// values are OR-ed.
	Channels []string
	// Models filters by exact model name, case-insensitively. Multiple values
	// are OR-ed. Unlike the single Model field above, this is not a substring
	// match.
	Models []string
	// Providers filters by the protocol provider (logs.provider) with a
	// case-insensitive exact match. Multiple values are OR-ed.
	Providers []string
	// Harnesses filters by the canonical client-harness id with a
	// case-insensitive exact match. Multiple values are OR-ed.
	Harnesses []string
	// ObservationStatuses filters by parse/observation status. Multiple values
	// are OR-ed, using the same predicate each status has on the single
	// ObservationStatus field.
	ObservationStatuses []string
	MissingUsage        bool
	MinDurationMs       int64
	MaxDurationMs       int64
	MinTTFTMs           int64
	MaxTTFTMs           int64
	MinTokens           int
	MaxTokens           int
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
	// the span from the window start to the current instant in minutes (0 when
	// unwindowed).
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
	AvgTTFTMs     int
	AvgDurationMs int64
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

func newLocalSecretBox(outputDir string) (*secretBox, error) {
	if strings.TrimSpace(outputDir) == "" {
		outputDir = "."
	}
	keyPath := filepath.Join(outputDir, localSecretKeyFile)
	keyringPath := filepath.Join(outputDir, localSecretKeyringFile)
	ring, err := loadOrCreateKeyring(outputDir)
	if err != nil {
		return nil, err
	}
	return newSecretBoxFromKeyring(ring, keyPath, keyringPath)
}

func readOrCreateLocalSecretKey(keyPath string) ([]byte, error) {
	key, err := os.ReadFile(keyPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		key = make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, err
		}
		encoded := []byte(base64.RawStdEncoding.EncodeToString(key) + "\n")
		if err := os.WriteFile(keyPath, encoded, 0o600); err != nil {
			return nil, err
		}
	} else {
		decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(key)))
		if err != nil {
			return nil, fmt.Errorf("decode local secret key: %w", err)
		}
		key = decoded
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("local secret key must be 32 bytes, got %d", len(key))
	}
	return key, nil
}

func (b *secretBox) encryptSecretBytes(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, nil
	}
	if bytes.HasPrefix(plaintext, []byte(secretEnvelopePrefix)) {
		return append([]byte(nil), plaintext...), nil
	}
	if b == nil || b.aead == nil {
		return append([]byte(nil), plaintext...), nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := b.aead.Seal(nil, nonce, plaintext, nil)
	payload := append(nonce, sealed...)
	out := secretEnvelopeV2 + b.activeID + ":" + base64.RawStdEncoding.EncodeToString(payload)
	return []byte(out), nil
}

func (b *secretBox) decryptSecretBytes(value []byte) ([]byte, error) {
	if len(value) == 0 {
		return nil, nil
	}
	return b.decryptWithKeyring(value)
}

func (s *Store) SecretStorageMode() string {
	if s == nil || s.secrets == nil || s.secrets.aead == nil {
		return "plaintext-local"
	}
	return s.secrets.mode
}

func (s *Store) SecretStatus() SecretStatus {
	status := SecretStatus{
		Mode: s.SecretStorageMode(),
	}
	if s == nil || s.secrets == nil {
		status.Error = "secret box is not configured"
		return status
	}
	status.KeyPath = s.secrets.keyPath
	status.Fingerprint = s.secrets.fingerprint
	if strings.TrimSpace(status.KeyPath) == "" {
		status.Readable = s.secrets.aead != nil
		return status
	}
	key, err := readLocalSecretKey(status.KeyPath)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Exists = true
	status.Readable = true
	sum := sha256.Sum256(key)
	status.Fingerprint = hex.EncodeToString(sum[:8])
	return status
}

func (s *Store) ExportLocalSecretKey() ([]byte, SecretStatus, error) {
	status := s.SecretStatus()
	if strings.TrimSpace(status.KeyPath) == "" {
		return nil, status, errors.New("local secret key path is not configured")
	}
	key, err := readLocalSecretKey(status.KeyPath)
	if err != nil {
		return nil, status, err
	}
	encoded := []byte(base64.RawStdEncoding.EncodeToString(key) + "\n")
	status.Exists = true
	status.Readable = true
	sum := sha256.Sum256(key)
	status.Fingerprint = hex.EncodeToString(sum[:8])
	return encoded, status, nil
}

func (s *Store) RotateLocalSecretKey() (SecretRotationResult, error) {
	if s == nil || s.secrets == nil || s.secrets.aead == nil {
		return SecretRotationResult{}, errors.New("local secret encryption is not configured")
	}
	if strings.TrimSpace(s.secrets.keyPath) == "" {
		return SecretRotationResult{}, errors.New("local secret key path is not configured")
	}
	if strings.TrimSpace(s.secrets.keyringPath) == "" || s.secrets.keyring == nil {
		return SecretRotationResult{}, errors.New("local secret keyring is not configured")
	}
	oldBox := s.secrets
	oldKey := oldBox.keys[oldBox.activeID]
	if oldKey == nil {
		return SecretRotationResult{}, errors.New("active local secret key is missing")
	}
	newKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, newKey); err != nil {
		return SecretRotationResult{}, err
	}
	newID := localKeyID(newKey)
	if newID == oldBox.activeID {
		return SecretRotationResult{}, errors.New("generated local secret key repeats the active key")
	}
	now := time.Now().UTC()
	ring := oldBox.keyring.clone()
	for i := range ring.Keys {
		if ring.Keys[i].ID == oldBox.activeID {
			ring.Keys[i].RetiredAt = now.Format(time.RFC3339)
		}
	}
	ring.Keys = append(ring.Keys, localKeyEntry{
		ID:        newID,
		Key:       base64.RawStdEncoding.EncodeToString(newKey),
		CreatedAt: now.Format(time.RFC3339),
	})
	ring.Active = newID

	// Persist the keyring before touching any ciphertext. If the process dies
	// after this point, the old key is still in the ring and every row remains
	// readable; if it dies before, nothing changed. This ordering is the whole
	// fix: the previous code overwrote the only key first.
	if err := writeKeyring(oldBox.keyringPath, ring); err != nil {
		return SecretRotationResult{}, err
	}
	newBox, err := newSecretBoxFromKeyring(ring, oldBox.keyPath, oldBox.keyringPath)
	if err != nil {
		return SecretRotationResult{}, err
	}

	rows, err := s.client.ChannelConfig.Query().
		Order(channelconfig.ByID()).
		All(context.Background())
	if err != nil {
		return SecretRotationResult{}, err
	}
	rotated := make([]rotatedChannelSecret, 0, len(rows))
	result := SecretRotationResult{
		Mode:           newBox.mode,
		KeyPath:        oldBox.keyPath,
		OldFingerprint: oldBox.fingerprint,
		NewFingerprint: newBox.fingerprint,
		ChannelCount:   len(rows),
	}
	for _, row := range rows {
		item := rotatedChannelSecret{id: row.ID}
		if row.APIKeyCiphertext != nil && len(*row.APIKeyCiphertext) > 0 {
			plaintext, err := oldBox.decryptSecretBytes(*row.APIKeyCiphertext)
			if err != nil {
				return SecretRotationResult{}, fmt.Errorf("decrypt channel %s api key: %w", row.ID, err)
			}
			encrypted, err := newBox.encryptSecretBytes(plaintext)
			if err != nil {
				return SecretRotationResult{}, fmt.Errorf("encrypt channel %s api key: %w", row.ID, err)
			}
			item.apiKey = encrypted
			item.hasAPIKey = true
			result.APIKeyCount++
		}
		headersJSON, secretKeyCount, err := reencryptHeadersJSONWithBoxes(oldBox, newBox, row.HeadersJSON)
		if err != nil {
			return SecretRotationResult{}, fmt.Errorf("reencrypt channel %s headers: %w", row.ID, err)
		}
		item.headersJSON = headersJSON
		item.secretKeyCount = secretKeyCount
		result.HeaderCount += secretKeyCount
		rotated = append(rotated, item)
	}

	credentialRows, err := s.db.Query(`SELECT channel_id, id, api_key_ciphertext FROM channel_credentials ORDER BY channel_id ASC, position ASC, id ASC`)
	if err != nil {
		return SecretRotationResult{}, err
	}
	rotatedCredentials := make([]rotatedChannelCredentialSecret, 0)
	for credentialRows.Next() {
		var (
			channelID    string
			credentialID string
			ciphertext   []byte
		)
		if err := credentialRows.Scan(&channelID, &credentialID, &ciphertext); err != nil {
			credentialRows.Close()
			return SecretRotationResult{}, err
		}
		if len(ciphertext) == 0 {
			continue
		}
		plaintext, err := oldBox.decryptSecretBytes(ciphertext)
		if err != nil {
			credentialRows.Close()
			return SecretRotationResult{}, fmt.Errorf("decrypt channel %s credential %s api key: %w", channelID, credentialID, err)
		}
		encrypted, err := newBox.encryptSecretBytes(plaintext)
		if err != nil {
			credentialRows.Close()
			return SecretRotationResult{}, fmt.Errorf("encrypt channel %s credential %s api key: %w", channelID, credentialID, err)
		}
		rotatedCredentials = append(rotatedCredentials, rotatedChannelCredentialSecret{channelID: channelID, id: credentialID, apiKey: encrypted})
		result.CredentialKeyCount++
	}
	if err := credentialRows.Err(); err != nil {
		credentialRows.Close()
		return SecretRotationResult{}, err
	}
	if err := credentialRows.Close(); err != nil {
		return SecretRotationResult{}, err
	}

	backupPath := oldBox.keyPath + ".bak." + now.Format("20060102T150405Z")
	if err := os.WriteFile(backupPath, []byte(base64.RawStdEncoding.EncodeToString(oldKey.raw)+"\n"), 0o600); err != nil {
		return SecretRotationResult{}, err
	}
	if err := writeLocalSecretKey(oldBox.keyPath, newKey); err != nil {
		return SecretRotationResult{}, err
	}
	clearedFindings, err := s.applyRotatedSecretsWithCredentials(rotated, rotatedCredentials, oldBox, newBox)
	if err != nil {
		// The keyring already carries both keys, so the old ciphertext stays
		// readable. Leave the new key active: rolling the ring back would only
		// reopen the crash window we just closed.
		return SecretRotationResult{}, err
	}
	s.secrets = newBox
	result.BackupPath = backupPath
	result.FindingHashCount = clearedFindings
	return result, nil
}

func (s *Store) applyRotatedSecretsWithCredentials(items []rotatedChannelSecret, credentials []rotatedChannelCredentialSecret, previous, next *secretBox) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, item := range items {
		if item.hasAPIKey {
			if _, err := s.execTx(tx, `UPDATE channel_configs SET api_key_ciphertext = ?, headers_json = ?, updated_at = ? WHERE id = ?`, item.apiKey, item.headersJSON, time.Now().UTC().Format(timeLayout), item.id); err != nil {
				return 0, err
			}
			continue
		}
		if _, err := s.execTx(tx, `UPDATE channel_configs SET headers_json = ?, updated_at = ? WHERE id = ?`, item.headersJSON, time.Now().UTC().Format(timeLayout), item.id); err != nil {
			return 0, err
		}
	}
	for _, credential := range credentials {
		if _, err := s.execTx(tx, `UPDATE channel_credentials SET api_key_ciphertext = ?, updated_at = ? WHERE channel_id = ? AND id = ?`, credential.apiKey, time.Now().UTC().Format(timeLayout), credential.channelID, credential.id); err != nil {
			return 0, err
		}
	}
	// Credential-mask audit rows hold the real and stand-in values sealed with
	// the same local key. Re-seal them in this transaction: the reader keeps its
	// metadata-only fallback, but a rotation should not deliberately leave the
	// audit table unreadable.
	if err := s.reencryptMaskAuditsTx(tx, previous, next); err != nil {
		return 0, fmt.Errorf("reseal credential mask audits: %w", err)
	}
	// The finding fingerprint is HMAC-keyed by the key being replaced, so every
	// stored value stops matching the one a fresh audit read computes. Blank the
	// stale ones in the same transaction: the read degrades to per-place
	// grouping instead of showing one issue as two cards until a reanalysis.
	var cleared int64
	if res, err := s.execTx(tx, `UPDATE trace_findings SET match_hash = '' WHERE match_hash <> ''`); err != nil {
		return 0, err
	} else if res != nil {
		if n, err := res.RowsAffected(); err == nil {
			cleared = n
		}
	}
	return cleared, tx.Commit()
}

func readLocalSecretKey(keyPath string) ([]byte, error) {
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	key, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(keyData)))
	if err != nil {
		return nil, fmt.Errorf("decode local secret key: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("local secret key must be 32 bytes, got %d", len(key))
	}
	return key, nil
}

func (s *Store) encryptSecretBytes(plaintext []byte) ([]byte, error) {
	if s == nil {
		return append([]byte(nil), plaintext...), nil
	}
	return s.secrets.encryptSecretBytes(plaintext)
}

func (s *Store) decryptSecretBytes(value []byte) ([]byte, error) {
	if s == nil {
		return append([]byte(nil), value...), nil
	}
	return s.secrets.decryptSecretBytes(value)
}

func (s *Store) encryptHeadersJSON(headersJSON string) (string, error) {
	headersJSON = strings.TrimSpace(headersJSON)
	if headersJSON == "" {
		return "{}", nil
	}
	headers := map[string]string{}
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		return "", err
	}
	for key, value := range headers {
		if !isSecretChannelHeader(key) || strings.TrimSpace(value) == "" {
			continue
		}
		encrypted, err := s.encryptSecretBytes([]byte(value))
		if err != nil {
			return "", err
		}
		headers[key] = string(encrypted)
	}
	data, err := json.Marshal(headers)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *Store) decryptHeadersJSON(headersJSON string) (string, error) {
	headersJSON = strings.TrimSpace(headersJSON)
	if headersJSON == "" {
		return "{}", nil
	}
	headers := map[string]string{}
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		return "", err
	}
	for key, value := range headers {
		if !isSecretChannelHeader(key) || !strings.HasPrefix(value, secretEnvelopePrefix) {
			continue
		}
		plaintext, err := s.decryptSecretBytes([]byte(value))
		if err != nil {
			return "", err
		}
		headers[key] = string(plaintext)
	}
	data, err := json.Marshal(headers)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func reencryptHeadersJSONWithBoxes(oldBox *secretBox, newBox *secretBox, headersJSON string) (string, int, error) {
	headersJSON = strings.TrimSpace(headersJSON)
	if headersJSON == "" {
		return "{}", 0, nil
	}
	headers := map[string]string{}
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		return "", 0, err
	}
	count := 0
	for key, value := range headers {
		if !isSecretChannelHeader(key) || strings.TrimSpace(value) == "" {
			continue
		}
		plaintext, err := oldBox.decryptSecretBytes([]byte(value))
		if err != nil {
			return "", 0, err
		}
		encrypted, err := newBox.encryptSecretBytes(plaintext)
		if err != nil {
			return "", 0, err
		}
		headers[key] = string(encrypted)
		count++
	}
	data, err := json.Marshal(headers)
	if err != nil {
		return "", 0, err
	}
	return string(data), count, nil
}

func isSecretChannelHeader(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key == "authorization" || strings.Contains(key, "api-key") || strings.Contains(key, "apikey") || strings.Contains(key, "token")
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

const timeLayout = "2006-01-02T15:04:05.999999999Z07:00"
