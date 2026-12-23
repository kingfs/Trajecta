package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/apitoken"
	"github.com/kingfs/Trajecta/ent/dao/user"
	"github.com/kingfs/Trajecta/internal/config"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

const (
	DefaultTokenScope = "all"
	// tokenPrefix is the visible prefix of every API token this build issues. It
	// follows the OpenAI convention so a token reads as a credential to the SDKs
	// and tools that validate on shape. Verification is by SHA-256 hash, not by
	// prefix, so tokens issued under the legacy "llmtl_" prefix keep working.
	tokenPrefix = "sk-"
)

type Store struct {
	client         *dao.Client
	db             *sql.DB
	path           string
	auditSink      auditSinkState
	lastUsedMu     sync.Mutex
	lastUsedWrites map[int]time.Time
}

const (
	lastUsedWriteInterval    = time.Minute
	maxTrackedLastUsedTokens = 4096
)

type TokenResult struct {
	Token         string
	Prefix        string
	AllowedModels []string
	RPMLimit      int
}

// TokenOptions carries the optional policy attached to a newly created token.
// Zero values keep the historical behaviour: Scope empty means ScopeAll, TTL 0
// never expires, empty AllowedModels allows every model and RPMLimit 0 is
// unlimited.
type TokenOptions struct {
	Scope         string
	TTL           time.Duration
	AllowedModels []string
	RPMLimit      int
}

type TokenRecord struct {
	ID            int
	Name          string
	Prefix        string
	Scope         string
	AllowedModels []string
	RPMLimit      int
	Enabled       bool
	CreatedAt     time.Time
	ExpiresAt     *time.Time
	LastUsedAt    *time.Time
}

// NormalizeAllowedModels trims each name, drops empty entries and removes
// case-insensitive duplicates while keeping the first spelling. An empty input
// (or one containing only blanks) returns nil, which means "every model".
func NormalizeAllowedModels(models []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		key := strings.ToLower(model)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, model)
	}
	return out
}

func OpenDatabase(driver string, dsn string, maxOpenConns int, maxIdleConns int) (*Store, error) {
	driver = normalizeDriver(driver)
	if driver != "sqlite" && driver != "postgres" {
		return nil, fmt.Errorf("auth store driver %q is not supported yet", driver)
	}
	db, path, entDialect, err := openAuthDatabase(driver, dsn)
	if err != nil {
		return nil, err
	}
	if maxOpenConns > 0 {
		db.SetMaxOpenConns(maxOpenConns)
	}
	if maxIdleConns > 0 {
		db.SetMaxIdleConns(maxIdleConns)
	}
	drv := entsql.OpenDB(entDialect, db)
	return &Store{
		client: dao.NewClient(dao.Driver(drv)),
		db:     db,
		path:   path,
	}, nil
}

func normalizeDriver(driver string) string {
	driver = strings.ToLower(strings.TrimSpace(driver))
	switch driver {
	case "":
		// See store.normalizeDatabaseDriver: an unset driver means Postgres.
		return "postgres"
	case "postgresql":
		return "postgres"
	default:
		return driver
	}
}

func openAuthDatabase(driver string, dsn string) (*sql.DB, string, string, error) {
	switch driver {
	case "sqlite":
		path := config.SQLitePathFromDSN(dsn)
		if strings.TrimSpace(path) == "" {
			return nil, "", "", errors.New("auth database path is required")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, "", "", err
		}
		db, err := sql.Open("sqlite", sqliteDSN(path))
		if err != nil {
			return nil, "", "", err
		}
		return db, path, dialect.SQLite, nil
	case "postgres":
		if strings.TrimSpace(dsn) == "" {
			return nil, "", "", errors.New("postgres auth database dsn is required")
		}
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			return nil, "", "", err
		}
		return db, dsn, dialect.Postgres, nil
	default:
		return nil, "", "", fmt.Errorf("auth store driver %q is not supported yet", driver)
	}
}

func sqliteDSN(dbPath string) string {
	dbPath = normalizeSQLiteFilePath(dbPath)
	values := url.Values{}
	for _, pragma := range []string{
		"foreign_keys(ON)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"busy_timeout(5000)",
		"wal_autocheckpoint(1000)",
	} {
		values.Add("_pragma", pragma)
	}
	u := url.URL{Scheme: "file", Path: dbPath, RawQuery: values.Encode()}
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

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.client != nil {
		_ = s.client.Close()
	}
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) Client() *dao.Client {
	if s == nil {
		return nil
	}
	return s.client
}

func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

func (s *Store) EnsureSchema(ctx context.Context) error {
	if s == nil || s.client == nil {
		return errors.New("auth store not configured")
	}
	return s.client.Schema.Create(ctx)
}

const (
	// RoleAdmin may change configuration, read credential material and use the
	// admin-only diagnostics. RoleViewer may sign in and read the traffic
	// surfaces but is rejected by monitorAdminRequired.
	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

func normalizeRole(role string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "", RoleAdmin:
		return RoleAdmin, nil
	case RoleViewer:
		return RoleViewer, nil
	default:
		return "", fmt.Errorf("unsupported role %q; use admin or viewer", role)
	}
}

// CreateUserWithRole is CreateUser with an explicit role. The role is validated
// here rather than in the CLI so every caller (including tests and future
// management code) gets the same set.
func (s *Store) CreateUserWithRole(ctx context.Context, username string, password string, role string) (row *dao.User, err error) {
	username = normalizeUsername(username)
	event := AuditEvent{Action: "auth.user.create", TargetType: "user", TargetID: username, TargetLabel: username}
	defer func() {
		if err != nil {
			event.Outcome = AuditOutcomeFailure
			event.Err = err
		} else if row != nil {
			event.TargetID = strconv.Itoa(row.ID)
			event.TargetLabel = row.Username
			event.ChangeSummary = map[string]any{"role": row.Role, "enabled": row.Enabled}
		}
		s.emitAudit(ctx, event)
	}()
	if username == "" {
		return nil, errors.New("username is required")
	}
	role, err = normalizeRole(role)
	if err != nil {
		return nil, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	row, err = s.client.User.Create().
		SetUsername(username).
		SetPasswordHash(hash).
		SetRole(role).
		Save(ctx)
	if dao.IsConstraintError(err) {
		return nil, fmt.Errorf("user %q already exists", username)
	}
	return row, err
}

// SetUserRole changes an existing user's role. monitorAdminRequired reads the
// role from the auth store on every request (via SessionVerifier), so the change
// applies to live sessions immediately.
func (s *Store) SetUserRole(ctx context.Context, username string, role string) (err error) {
	username = normalizeUsername(username)
	event := AuditEvent{Action: "auth.user.role.update", TargetType: "user", TargetID: username, TargetLabel: username}
	defer func() {
		if err != nil {
			event.Outcome = AuditOutcomeFailure
			event.Err = err
			s.emitAudit(ctx, event)
			return
		}
		normalized, normalizeErr := normalizeRole(role)
		if normalizeErr != nil {
			normalized = role
		}
		event.ChangeSummary = map[string]any{"role": normalized}
		s.emitAudit(ctx, event)
	}()
	if username == "" {
		return errors.New("username is required")
	}
	role, err = normalizeRole(role)
	if err != nil {
		return err
	}
	n, err := s.client.User.Update().Where(user.UsernameEQ(username)).SetRole(role).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("user %q not found", username)
	}
	return nil
}

// SetUserEnabled disables or re-enables an existing user. A disabled user's
// personal tokens already fail VerifyToken; SessionVerifier makes their monitor
// JWT fail on the next request too.
func (s *Store) SetUserEnabled(ctx context.Context, username string, enabled bool) (err error) {
	username = normalizeUsername(username)
	action := "auth.user.disable"
	if enabled {
		action = "auth.user.enable"
	}
	event := AuditEvent{Action: action, TargetType: "user", TargetID: username, TargetLabel: username}
	defer func() {
		if err != nil {
			event.Outcome = AuditOutcomeFailure
			event.Err = err
		} else {
			event.ChangeSummary = map[string]any{"enabled": enabled}
		}
		s.emitAudit(ctx, event)
	}()
	if username == "" {
		return errors.New("username is required")
	}
	n, err := s.client.User.Update().Where(user.UsernameEQ(username)).SetEnabled(enabled).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("user %q not found", username)
	}
	return nil
}

// DeleteUser removes a user and its tokens.
//
// Test seam: no production code path deletes users (the CLI and Monitor only
// create, disable and re-role them). It stays because tests genuinely need a
// deletion - the session verifier must reject a deleted user's JWT, and the
// Postgres integration fixture must clean up its unique username - and there is
// no production API to migrate those assertions to.
func (s *Store) DeleteUser(ctx context.Context, username string) (err error) {
	username = normalizeUsername(username)
	deleted := false
	event := AuditEvent{Action: "auth.user.delete", TargetType: "user", TargetID: username, TargetLabel: username}
	defer func() {
		if err != nil {
			event.Outcome = AuditOutcomeFailure
			event.Err = err
		} else {
			event.ChangeSummary = map[string]any{"deleted": deleted}
		}
		s.emitAudit(ctx, event)
	}()
	if username == "" {
		return errors.New("username is required")
	}
	userRow, err := s.client.User.Query().Where(user.UsernameEQ(username)).Only(ctx)
	if err != nil {
		if dao.IsNotFound(err) {
			return nil
		}
		return err
	}
	if _, err := s.client.APIToken.Delete().Where(apitoken.HasUserWith(user.IDEQ(userRow.ID))).Exec(ctx); err != nil {
		return err
	}
	if err := s.client.User.DeleteOneID(userRow.ID).Exec(ctx); err != nil {
		return err
	}
	deleted = true
	return nil
}

func (s *Store) ResetPassword(ctx context.Context, username string, password string) (err error) {
	username = normalizeUsername(username)
	event := AuditEvent{Action: "auth.user.password.reset", TargetType: "user", TargetID: username, TargetLabel: username}
	defer func() {
		if err != nil {
			event.Outcome = AuditOutcomeFailure
			event.Err = err
		} else {
			event.ChangeSummary = map[string]any{"password_reset": true}
		}
		s.emitAudit(ctx, event)
	}()
	if username == "" {
		return errors.New("username is required")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	// Resetting a credential is not the same operation as re-enabling an
	// account: an operator resetting the password of a disabled user (for
	// example, one disabled after a suspected compromise) must not silently
	// restore access. Enabling is explicit through SetUserEnabled.
	n, err := s.client.User.Update().
		Where(user.UsernameEQ(username)).
		SetPasswordHash(hash).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("user %q not found", username)
	}
	return nil
}

func (s *Store) Login(ctx context.Context, username string, password string, ttl time.Duration) (TokenResult, error) {
	if _, err := s.AuthenticatePassword(ctx, username, password); err != nil {
		return TokenResult{}, err
	}
	if err := s.deleteTokensByName(ctx, username, "monitor-login"); err != nil {
		return TokenResult{}, err
	}
	// The session token minted by login is not a management token creation and
	// must not show up as auth.token.create in the operation audit.
	return s.CreateToken(withoutAudit(ctx), username, "monitor-login", DefaultTokenScope, ttl)
}

func (s *Store) VerifyPassword(ctx context.Context, username string, password string) error {
	_, err := s.AuthenticatePassword(ctx, username, password)
	return err
}

func (s *Store) AuthenticatePassword(ctx context.Context, username string, password string) (Principal, error) {
	username = normalizeUsername(username)
	row, err := s.client.User.Query().Where(user.UsernameEQ(username), user.EnabledEQ(true)).Only(ctx)
	if err != nil {
		return Principal{}, errors.New("invalid username or password")
	}
	if bcrypt.CompareHashAndPassword([]byte(row.PasswordHash), []byte(password)) != nil {
		return Principal{}, errors.New("invalid username or password")
	}
	if _, err := row.Update().SetLastLoginAt(time.Now().UTC()).Save(ctx); err != nil {
		return Principal{}, err
	}
	return Principal{
		UserID:             row.ID,
		Username:           row.Username,
		Role:               row.Role,
		Scope:              DefaultTokenScope,
		SessionFingerprint: passwordFingerprint(row.PasswordHash),
	}, nil
}

func (s *Store) CreateToken(ctx context.Context, username string, name string, scope string, ttl time.Duration) (TokenResult, error) {
	return s.CreateTokenWithOptions(ctx, username, name, TokenOptions{Scope: scope, TTL: ttl})
}

// CreateTokenWithOptions creates an API token with its optional model
// allow-list and requests-per-minute limit. Existing callers that only need the
// historical fields keep using CreateToken.
//
// The auth.token.create audit event is emitted from this path so every
// management caller (Monitor, CLI) is covered. Login mints its session token
// with withoutAudit so it is not reported as a management creation.
func (s *Store) CreateTokenWithOptions(ctx context.Context, username string, name string, opts TokenOptions) (result TokenResult, err error) {
	username = normalizeUsername(username)
	allowedModels := NormalizeAllowedModels(opts.AllowedModels)
	auditExtra := map[string]any{"rpm_limit": opts.RPMLimit}
	if len(allowedModels) > 0 {
		auditExtra["allowed_models"] = allowedModels
	}
	audit := newTokenCreateAudit(name, opts.Scope, auditExtra)
	defer func() { audit.finish(ctx, s, err) }()
	ttl := opts.TTL
	if ttl < 0 {
		return TokenResult{}, errors.New("token ttl must be non-negative")
	}
	if opts.RPMLimit < 0 {
		return TokenResult{}, errors.New("token rpm limit must be non-negative")
	}
	row, err := s.client.User.Query().Where(user.UsernameEQ(username), user.EnabledEQ(true)).Only(ctx)
	if err != nil {
		if dao.IsNotFound(err) {
			return TokenResult{}, fmt.Errorf("enabled user %q not found", username)
		}
		return TokenResult{}, err
	}
	raw, err := generateToken()
	if err != nil {
		return TokenResult{}, err
	}
	scope := NormalizeTokenScope(opts.Scope)
	name = strings.TrimSpace(name)
	if name == "" {
		name = "api-token"
	}
	create := s.client.APIToken.Create().
		SetName(name).
		SetTokenHash(hashToken(raw)).
		SetPrefix(tokenDisplayPrefix(raw)).
		SetScope(scope).
		SetRpmLimit(opts.RPMLimit).
		SetUser(row)
	if len(allowedModels) > 0 {
		create.SetAllowedModels(allowedModels)
	}
	if ttl > 0 {
		create.SetExpiresAt(time.Now().UTC().Add(ttl))
	}
	tokenRow, err := create.Save(ctx)
	if err != nil {
		return TokenResult{}, err
	}
	prefix := tokenDisplayPrefix(raw)
	audit.setCreated(tokenRow.ID, tokenRow.Name, prefix)
	return TokenResult{
		Token:         raw,
		Prefix:        prefix,
		AllowedModels: allowedModels,
		RPMLimit:      opts.RPMLimit,
	}, nil
}

func (s *Store) ListTokens(ctx context.Context, username string) ([]TokenRecord, error) {
	username = normalizeUsername(username)
	if username == "" {
		return nil, errors.New("username is required")
	}
	rows, err := s.client.APIToken.Query().
		Where(apitoken.HasUserWith(user.UsernameEQ(username))).
		Order(apitoken.ByCreatedAt(entsql.OrderDesc()), apitoken.ByID(entsql.OrderDesc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TokenRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, tokenRecordFromEnt(row))
	}
	return out, nil
}

func (s *Store) RevokeToken(ctx context.Context, username string, tokenID int) (err error) {
	username = normalizeUsername(username)
	event := AuditEvent{Action: "auth.token.revoke", TargetType: "api_token", TargetID: strconv.Itoa(tokenID)}
	defer func() {
		if err != nil {
			event.Outcome = AuditOutcomeFailure
			event.Err = err
		} else {
			event.ChangeSummary = map[string]any{"enabled": false}
		}
		s.emitAudit(ctx, event)
	}()
	if username == "" {
		return errors.New("username is required")
	}
	if tokenID <= 0 {
		return errors.New("token id is required")
	}
	n, err := s.client.APIToken.Update().
		Where(apitoken.IDEQ(tokenID), apitoken.HasUserWith(user.UsernameEQ(username))).
		SetEnabled(false).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteToken(ctx context.Context, username string, tokenID int) (err error) {
	username = normalizeUsername(username)
	event := AuditEvent{Action: "auth.token.delete", TargetType: "api_token", TargetID: strconv.Itoa(tokenID)}
	defer func() {
		if err != nil {
			event.Outcome = AuditOutcomeFailure
			event.Err = err
		} else {
			event.ChangeSummary = map[string]any{"deleted": true}
		}
		s.emitAudit(ctx, event)
	}()
	if username == "" {
		return errors.New("username is required")
	}
	if tokenID <= 0 {
		return errors.New("token id is required")
	}
	n, err := s.client.APIToken.Delete().
		Where(apitoken.IDEQ(tokenID), apitoken.HasUserWith(user.UsernameEQ(username))).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) deleteTokensByName(ctx context.Context, username string, name string) error {
	username = normalizeUsername(username)
	name = strings.TrimSpace(name)
	if username == "" || name == "" {
		return nil
	}
	_, err := s.client.APIToken.Delete().
		Where(apitoken.NameEQ(name), apitoken.HasUserWith(user.UsernameEQ(username))).
		Exec(ctx)
	return err
}

func (s *Store) shouldWriteLastUsed(tokenID int, now time.Time) bool {
	s.lastUsedMu.Lock()
	defer s.lastUsedMu.Unlock()
	if s.lastUsedWrites == nil {
		s.lastUsedWrites = make(map[int]time.Time)
	}
	if previous, ok := s.lastUsedWrites[tokenID]; ok && now.Sub(previous) < lastUsedWriteInterval {
		return false
	}
	if _, tracked := s.lastUsedWrites[tokenID]; !tracked && len(s.lastUsedWrites) >= maxTrackedLastUsedTokens {
		for trackedID := range s.lastUsedWrites {
			delete(s.lastUsedWrites, trackedID)
			break
		}
	}
	s.lastUsedWrites[tokenID] = now
	return true
}

func (s *Store) releaseLastUsedWrite(tokenID int, scheduled time.Time) {
	s.lastUsedMu.Lock()
	defer s.lastUsedMu.Unlock()
	if previous, ok := s.lastUsedWrites[tokenID]; ok && previous.Equal(scheduled) {
		delete(s.lastUsedWrites, tokenID)
	}
}

func (s *Store) VerifyToken(ctx context.Context, token string) (Principal, bool, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Principal{}, false, nil
	}
	row, err := s.client.APIToken.Query().
		Where(apitoken.TokenHashEQ(hashToken(token)), apitoken.EnabledEQ(true)).
		WithUser().
		Only(ctx)
	if dao.IsNotFound(err) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, err
	}
	if row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt) {
		return Principal{}, false, nil
	}
	u := row.Edges.User
	if u == nil || !u.Enabled {
		return Principal{}, false, nil
	}
	now := time.Now()
	if s.shouldWriteLastUsed(row.ID, now) {
		if _, err := row.Update().SetLastUsedAt(now.UTC()).Save(ctx); err != nil {
			s.releaseLastUsedWrite(row.ID, now)
		}
	}
	return Principal{
		UserID:        u.ID,
		TokenID:       row.ID,
		Username:      u.Username,
		Role:          u.Role,
		Scope:         row.Scope,
		AllowedModels: append([]string(nil), row.AllowedModels...),
		RPMLimit:      row.RpmLimit,
	}, true, nil
}

// SessionState reads the three facts SessionVerifier needs. The boolean reports
// whether the row exists, which lets the verifier reject a deleted user without
// treating that as an internal error.
func (s *Store) SessionState(ctx context.Context, userID int) (SessionState, bool, error) {
	if s == nil || s.client == nil {
		return SessionState{}, false, errors.New("auth store not configured")
	}
	row, err := s.client.User.Get(ctx, userID)
	if dao.IsNotFound(err) {
		return SessionState{}, false, nil
	}
	if err != nil {
		return SessionState{}, false, err
	}
	return SessionState{
		Enabled:             row.Enabled,
		Role:                row.Role,
		PasswordFingerprint: passwordFingerprint(row.PasswordHash),
	}, true, nil
}

func tokenRecordFromEnt(row *dao.APIToken) TokenRecord {
	return TokenRecord{
		ID:            row.ID,
		Name:          row.Name,
		Prefix:        row.Prefix,
		Scope:         row.Scope,
		AllowedModels: append([]string(nil), row.AllowedModels...),
		RPMLimit:      row.RpmLimit,
		Enabled:       row.Enabled,
		CreatedAt:     row.CreatedAt,
		ExpiresAt:     row.ExpiresAt,
		LastUsedAt:    row.LastUsedAt,
	}
}

func hashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

func generateToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func tokenDisplayPrefix(token string) string {
	token = strings.TrimSpace(token)
	if len(token) <= 12 {
		return token
	}
	return token[:12]
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}
