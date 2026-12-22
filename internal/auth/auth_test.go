package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/ent/dao/apitoken"
	"github.com/kingfs/Trajecta/ent/dao/user"
)

type verifierFunc func(context.Context, string) (Principal, bool, error)

func (f verifierFunc) VerifyToken(ctx context.Context, token string) (Principal, bool, error) {
	return f(ctx, token)
}

func TestBearerTokenRequiresBearerScheme(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		header string
		token  string
		ok     bool
	}{
		{header: "Bearer secret", token: "secret", ok: true},
		{header: "bearer secret", token: "secret", ok: true},
		{header: "  Bearer   secret  ", token: "secret", ok: true},
		{header: "secret", ok: false},
		{header: "Bearer secret extra", ok: false},
		{header: "Bearer ", ok: false},
		{header: "", ok: false},
	} {
		token, ok := BearerToken(tc.header)
		if ok != tc.ok || token != tc.token {
			t.Fatalf("BearerToken(%q) = %q, %v; want %q, %v", tc.header, token, ok, tc.token, tc.ok)
		}
	}
}

func TestRequestAuthorizationFailsClosedWithoutVerifier(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/traces", nil)
	if _, ok := VerifyRequest(req, nil); ok {
		t.Fatal("VerifyRequest(nil) = true, want false")
	}
	if RequestAuthorized(req, nil) {
		t.Fatal("RequestAuthorized(nil) = true, want false")
	}
}

func TestMiddlewareFailsClosedWithoutVerifier(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	Middleware(next, "test", nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if called {
		t.Fatal("next handler was called without a verifier")
	}
}

func TestAllowAnonymousForTestAuthenticates(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	principal, ok := VerifyRequest(req, AllowAnonymousForTest())
	if !ok {
		t.Fatal("VerifyRequest(AllowAnonymousForTest()) = false, want true")
	}
	if principal.Username != "anonymous-test" {
		t.Fatalf("username = %q, want anonymous-test", principal.Username)
	}
}

func TestJWTManagerIssuesAndConstrainsMonitorTokens(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	manager, err := NewJWTManager(JWTOptions{
		Secret: []byte("0123456789abcdef0123456789abcdef"),
		TTL:    time.Hour,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewJWTManager() error = %v", err)
	}
	token, err := manager.IssueToken(Principal{UserID: 7, Username: "admin", Role: "admin", Scope: DefaultTokenScope})
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	if strings.Count(token.Token, ".") != 2 {
		t.Fatalf("jwt token shape = %q", token.Token)
	}
	principal, ok, err := manager.VerifyToken(context.Background(), token.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(valid) ok=%v err=%v", ok, err)
	}
	if principal.UserID != 7 || principal.Username != "admin" || principal.Role != "admin" || principal.Scope != DefaultTokenScope {
		t.Fatalf("principal = %+v", principal)
	}

	// Flip the first signature character. Appending a fixed "x" to the token left
	// it unchanged whenever the signature already ended in x, and the final base64
	// character only carries four significant bits, so the tamper has to land on a
	// character whose bits all count.
	parts := strings.Split(token.Token, ".")
	signature := []byte(parts[2])
	if signature[0] == 'A' {
		signature[0] = 'B'
	} else {
		signature[0] = 'A'
	}
	tampered := parts[0] + "." + parts[1] + "." + string(signature)
	if _, ok, err := manager.VerifyToken(context.Background(), tampered); err != nil || ok {
		t.Fatalf("VerifyToken(tampered) ok=%v err=%v, want false nil", ok, err)
	}

	wrongAudience, err := NewJWTManager(JWTOptions{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Audience: "other-ui",
		TTL:      time.Hour,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewJWTManager(wrongAudience) error = %v", err)
	}
	if _, ok, err := wrongAudience.VerifyToken(context.Background(), token.Token); err != nil || ok {
		t.Fatalf("VerifyToken(wrong audience) ok=%v err=%v, want false nil", ok, err)
	}

	expired, err := NewJWTManager(JWTOptions{
		Secret: []byte("0123456789abcdef0123456789abcdef"),
		TTL:    time.Hour,
		Now:    func() time.Time { return now.Add(2 * time.Hour) },
	})
	if err != nil {
		t.Fatalf("NewJWTManager(expired) error = %v", err)
	}
	if _, ok, err := expired.VerifyToken(context.Background(), token.Token); err != nil || ok {
		t.Fatalf("VerifyToken(expired) ok=%v err=%v, want false nil", ok, err)
	}

	if _, err := NewJWTManager(JWTOptions{Secret: []byte("too-short")}); !errors.Is(err, ErrJWTSecretTooShort) {
		t.Fatalf("NewJWTManager(short secret) err=%v, want ErrJWTSecretTooShort", err)
	}
}

func TestStoreRejectsExpiredTokensAndDisabledUsers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	if _, err := st.CreateToken(ctx, "admin", "invalid-negative", DefaultTokenScope, -time.Second); err == nil {
		t.Fatalf("CreateToken(negative ttl) error = nil, want error")
	}
	expired, err := st.CreateToken(ctx, "admin", "expired", DefaultTokenScope, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(expired) error = %v", err)
	}
	past := time.Now().UTC().Add(-time.Hour)
	if _, err := st.client.APIToken.Update().
		Where(apitoken.TokenHashEQ(hashToken(expired.Token))).
		SetExpiresAt(past).
		Save(ctx); err != nil {
		t.Fatalf("expire token error = %v", err)
	}
	if _, ok, err := st.VerifyToken(ctx, expired.Token); err != nil || ok {
		t.Fatalf("VerifyToken(expired) = ok %v err %v, want ok false err nil", ok, err)
	}

	active, err := st.CreateToken(ctx, "admin", "active", DefaultTokenScope, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(active) error = %v", err)
	}
	if _, ok, err := st.VerifyToken(ctx, active.Token); err != nil || !ok {
		t.Fatalf("VerifyToken(active) = ok %v err %v, want ok true err nil", ok, err)
	}
	if _, err := st.client.User.Update().Where(user.UsernameEQ("admin")).SetEnabled(false).Save(ctx); err != nil {
		t.Fatalf("disable user error = %v", err)
	}
	if _, ok, err := st.VerifyToken(ctx, active.Token); err != nil || ok {
		t.Fatalf("VerifyToken(disabled user) = ok %v err %v, want ok false err nil", ok, err)
	}
}

func TestStoreThrottlesLastUsedAtWrites(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", path, 0); err != nil {
		t.Fatal(err)
	}
	st, err := OpenDatabase("sqlite", path, 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	token, err := st.CreateToken(ctx, "admin", "active", DefaultTokenScope, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`CREATE TABLE token_usage_writes (token_id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`CREATE TRIGGER count_token_usage_writes AFTER UPDATE OF last_used_at ON api_tokens
		BEGIN INSERT INTO token_usage_writes (token_id) VALUES (NEW.id); END`); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, ok, err := st.VerifyToken(ctx, token.Token); err != nil || !ok {
			t.Fatalf("VerifyToken() = %v, %v", ok, err)
		}
	}
	var writes int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM token_usage_writes`).Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if writes != 1 {
		t.Fatalf("last_used_at updated %d times for three consecutive requests, want 1", writes)
	}
	other, err := st.CreateToken(ctx, "admin", "other", DefaultTokenScope, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.VerifyToken(ctx, other.Token); err != nil || !ok {
		t.Fatalf("VerifyToken(other) = %v, %v", ok, err)
	}
	st.lastUsedMu.Lock()
	for tokenID := range st.lastUsedWrites {
		st.lastUsedWrites[tokenID] = time.Now().Add(-lastUsedWriteInterval)
	}
	st.lastUsedMu.Unlock()
	if _, err := st.db.Exec(`CREATE TRIGGER reject_token_usage_write BEFORE UPDATE OF last_used_at ON api_tokens
		BEGIN SELECT RAISE(FAIL, 'usage write unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.VerifyToken(ctx, token.Token); err != nil || !ok {
		t.Fatalf("usage write failure changed authentication: %v, %v", ok, err)
	}
	if _, err := st.db.Exec(`DROP TRIGGER reject_token_usage_write`); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.VerifyToken(ctx, token.Token); err != nil || !ok {
		t.Fatalf("VerifyToken(retry) = %v, %v", ok, err)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM token_usage_writes`).Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if writes != 3 {
		t.Fatalf("usage updates = %d, want initial, other-token and retry writes", writes)
	}
	if _, err := st.client.APIToken.Delete().Where(apitoken.TokenHashEQ(hashToken(token.Token))).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.VerifyToken(ctx, token.Token); err != nil || ok {
		t.Fatalf("VerifyToken(revoked) = %v, %v", ok, err)
	}
}

func TestLastUsedWriteIntervalAndBound(t *testing.T) {
	st := &Store{}
	now := time.Now()
	if !st.shouldWriteLastUsed(1, now) || st.shouldWriteLastUsed(1, now.Add(time.Second)) {
		t.Fatal("first write or throttle decision is wrong")
	}
	if !st.shouldWriteLastUsed(1, now.Add(lastUsedWriteInterval)) {
		t.Fatal("timestamp was not refreshed after the interval")
	}
	for tokenID := 2; tokenID <= maxTrackedLastUsedTokens+2; tokenID++ {
		if !st.shouldWriteLastUsed(tokenID, now) {
			t.Fatal("a new token was throttled")
		}
	}
	if len(st.lastUsedWrites) > maxTrackedLastUsedTokens {
		t.Fatalf("tracking map exceeded its bound: %d", len(st.lastUsedWrites))
	}
}

func TestLastUsedWritesAreThrottledConcurrently(t *testing.T) {
	st := &Store{}
	now := time.Now()
	var writes atomic.Int32
	var workers sync.WaitGroup
	for range 32 {
		workers.Go(func() {
			if st.shouldWriteLastUsed(1, now) {
				writes.Add(1)
			}
		})
	}
	workers.Wait()
	if writes.Load() != 1 {
		t.Fatalf("concurrent requests scheduled %d writes, want 1", writes.Load())
	}
}

func TestFailedLastUsedWriteDoesNotReleaseNewerReservation(t *testing.T) {
	st := &Store{}
	now := time.Now()
	if !st.shouldWriteLastUsed(1, now) || !st.shouldWriteLastUsed(1, now.Add(lastUsedWriteInterval)) {
		t.Fatal("could not reserve writes")
	}
	st.releaseLastUsedWrite(1, now)
	if st.shouldWriteLastUsed(1, now.Add(lastUsedWriteInterval+time.Second)) {
		t.Fatal("late failure released a newer reservation")
	}
}

func TestMiddlewareStoresVerifiedPrincipal(t *testing.T) {
	t.Parallel()

	verifier := verifierFunc(func(_ context.Context, token string) (Principal, bool, error) {
		return Principal{Username: "admin"}, token == "valid", nil
	})
	var got Principal
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = PrincipalFromContext(r.Context())
	})
	handler := Middleware(next, "test", verifier)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer valid")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if got.Username != "admin" {
		t.Fatalf("principal = %+v, want username admin", got)
	}
}

func TestStoreUserLoginAndTokenVerification(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	if _, err := st.CreateUserWithRole(ctx, "Admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	loginToken, err := st.Login(ctx, "admin", "change-me-123", time.Hour)
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if loginToken.Token == "" || loginToken.Prefix == "" {
		t.Fatalf("login token missing: %+v", loginToken)
	}
	principal, ok, err := st.VerifyToken(ctx, loginToken.Token)
	if err != nil {
		t.Fatalf("VerifyToken() error = %v", err)
	}
	if !ok {
		t.Fatalf("VerifyToken() ok = false, want true")
	}
	if principal.Username != "admin" || principal.Role != "admin" {
		t.Fatalf("principal = %+v", principal)
	}
}

func TestStoreIssuesOpenAIStyleTokenAndVerifiesLegacyPrefix(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	issued, err := st.CreateToken(ctx, "admin", "local-dev", "api", 0)
	if err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	if !strings.HasPrefix(issued.Token, "sk-") {
		t.Fatalf("issued token = %q, want an sk- prefix", issued.Token)
	}
	if !strings.HasPrefix(issued.Prefix, "sk-") {
		t.Fatalf("issued display prefix = %q, want an sk- prefix", issued.Prefix)
	}

	// A token issued before the rename keeps working. Verification looks the
	// SHA-256 hash up, so the prefix the token was minted with is irrelevant.
	legacy := "llmtl_" + strings.Repeat("A", 43)
	userRow, err := st.client.User.Query().Where(user.UsernameEQ("admin")).Only(ctx)
	if err != nil {
		t.Fatalf("query admin error = %v", err)
	}
	if _, err := st.client.APIToken.Create().
		SetName("legacy").
		SetTokenHash(hashToken(legacy)).
		SetPrefix(tokenDisplayPrefix(legacy)).
		SetScope(DefaultTokenScope).
		SetUser(userRow).
		Save(ctx); err != nil {
		t.Fatalf("insert legacy token error = %v", err)
	}
	if _, ok, err := st.VerifyToken(ctx, legacy); err != nil || !ok {
		t.Fatalf("VerifyToken(legacy) = ok %v err %v, want ok true err nil", ok, err)
	}
}

func TestStoreLoginReplacesPreviousMonitorLoginToken(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	if _, err := st.CreateToken(ctx, "admin", "manual", "api", time.Hour); err != nil {
		t.Fatalf("CreateToken(manual) error = %v", err)
	}
	first, err := st.Login(ctx, "admin", "change-me-123", time.Hour)
	if err != nil {
		t.Fatalf("first Login() error = %v", err)
	}
	second, err := st.Login(ctx, "admin", "change-me-123", time.Hour)
	if err != nil {
		t.Fatalf("second Login() error = %v", err)
	}

	if _, ok, err := st.VerifyToken(ctx, first.Token); err != nil || ok {
		t.Fatalf("VerifyToken(first login) = ok %v err %v, want old login token removed", ok, err)
	}
	if _, ok, err := st.VerifyToken(ctx, second.Token); err != nil || !ok {
		t.Fatalf("VerifyToken(second login) = ok %v err %v, want active token", ok, err)
	}
	tokens, err := st.ListTokens(ctx, "admin")
	if err != nil {
		t.Fatalf("ListTokens() error = %v", err)
	}
	var monitorLoginCount int
	var manualCount int
	for _, token := range tokens {
		switch token.Name {
		case "monitor-login":
			monitorLoginCount++
		case "manual":
			manualCount++
		}
	}
	if monitorLoginCount != 1 || manualCount != 1 {
		t.Fatalf("token counts monitor-login=%d manual=%d tokens=%+v, want 1/1", monitorLoginCount, manualCount, tokens)
	}
}

func TestStoreListsAndRevokesUserTokens(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUser(admin) error = %v", err)
	}
	if _, err := st.CreateUserWithRole(ctx, "other", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUser(other) error = %v", err)
	}
	adminToken, err := st.CreateToken(ctx, "admin", "local-dev", "api", time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(admin) error = %v", err)
	}
	if _, err := st.CreateToken(ctx, "other", "other-dev", "api", time.Hour); err != nil {
		t.Fatalf("CreateToken(other) error = %v", err)
	}

	tokens, err := st.ListTokens(ctx, "admin")
	if err != nil {
		t.Fatalf("ListTokens() error = %v", err)
	}
	if len(tokens) != 1 {
		t.Fatalf("len(tokens) = %d, want 1", len(tokens))
	}
	if tokens[0].Name != "local-dev" || tokens[0].Prefix == "" || tokens[0].Scope != "api" || !tokens[0].Enabled {
		t.Fatalf("token record = %+v", tokens[0])
	}

	if err := st.RevokeToken(ctx, "other", tokens[0].ID); err == nil {
		t.Fatalf("RevokeToken(other owned token) error = nil, want error")
	}
	if err := st.RevokeToken(ctx, "admin", tokens[0].ID); err != nil {
		t.Fatalf("RevokeToken(admin) error = %v", err)
	}
	if _, ok, err := st.VerifyToken(ctx, adminToken.Token); err != nil || ok {
		t.Fatalf("VerifyToken(revoked) = ok %v err %v, want ok false err nil", ok, err)
	}
	tokens, err = st.ListTokens(ctx, "admin")
	if err != nil {
		t.Fatalf("ListTokens(after revoke) error = %v", err)
	}
	if len(tokens) != 1 || tokens[0].Enabled {
		t.Fatalf("tokens after revoke = %+v, want disabled token", tokens)
	}
	if err := st.DeleteToken(ctx, "other", tokens[0].ID); err == nil {
		t.Fatalf("DeleteToken(other owned token) error = nil, want error")
	}
	if err := st.DeleteToken(ctx, "admin", tokens[0].ID); err != nil {
		t.Fatalf("DeleteToken(admin) error = %v", err)
	}
	tokens, err = st.ListTokens(ctx, "admin")
	if err != nil {
		t.Fatalf("ListTokens(after delete) error = %v", err)
	}
	if len(tokens) != 0 {
		t.Fatalf("tokens after delete = %+v, want empty", tokens)
	}
}

func TestOpenDatabaseAcceptsSQLiteFileDSN(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	dsn := "file:" + dbPath + "?mode=rwc"
	if err := MigrateDatabaseUp("sqlite", dsn, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dsn, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()
	if st.Path() != dbPath {
		t.Fatalf("store path = %q, want %q", st.Path(), dbPath)
	}
	if _, err := st.CreateUserWithRole(context.Background(), "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
}

func TestNormalizeDriver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		driver string
		want   string
	}{
		{name: "empty defaults postgres", driver: "", want: "postgres"},
		{name: "trims lowercases", driver: " SQLite ", want: "sqlite"},
		{name: "postgres", driver: "postgres", want: "postgres"},
		{name: "postgresql alias", driver: " PostgreSQL ", want: "postgres"},
		{name: "unsupported preserved", driver: "mysql", want: "mysql"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeDriver(tt.driver); got != tt.want {
				t.Fatalf("normalizeDriver(%q) = %q, want %q", tt.driver, got, tt.want)
			}
		})
	}
}

func TestOpenDatabaseRejectsPostgresWithoutDSN(t *testing.T) {
	t.Parallel()

	_, err := OpenDatabase("postgresql", "", 4, 4)
	if err == nil || !strings.Contains(err.Error(), "postgres auth database dsn is required") {
		t.Fatalf("OpenDatabase(postgresql empty dsn) error = %v, want required dsn", err)
	}
}

func TestOpenDatabaseAcceptsPostgresDSNWithoutConnecting(t *testing.T) {
	t.Parallel()

	st, err := OpenDatabase("postgres", "postgres://user:pass@example.invalid/traces?sslmode=disable", 7, 3)
	if err != nil {
		t.Fatalf("OpenDatabase(postgres) error = %v", err)
	}
	defer st.Close()
	if st.Path() != "postgres://user:pass@example.invalid/traces?sslmode=disable" {
		t.Fatalf("store path = %q, want dsn", st.Path())
	}
	if stats := st.db.Stats(); stats.MaxOpenConnections != 7 {
		t.Fatalf("MaxOpenConnections = %d, want 7", stats.MaxOpenConnections)
	}
}

func TestMigrateDatabaseUpPostgresRequiresDSN(t *testing.T) {
	t.Parallel()

	err := MigrateDatabaseUp("postgresql", "", 0)
	if err == nil || !strings.Contains(err.Error(), "postgres application database dsn is required") {
		t.Fatalf("MigrateDatabaseUp(postgresql empty dsn) error = %v, want required dsn", err)
	}
}

func TestMigrateDatabaseDownPostgresRollbackUnsupported(t *testing.T) {
	t.Parallel()

	err := MigrateDatabaseDown("postgresql", "", 1, false)
	if !errors.Is(err, ErrPostgresAuthRollbackUnsupported) {
		t.Fatalf("MigrateDatabaseDown(postgresql) error = %v, want ErrPostgresAuthRollbackUnsupported", err)
	}
}

func TestMigrateDatabaseUpPostgresIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Postgres integration test in short mode")
	}
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := MigrateDatabaseUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp(postgres) error = %v", err)
	}
	if err := MigrateDatabaseUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp(postgres idempotent) error = %v", err)
	}

	st, err := OpenDatabase("postgres", dsn, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase(postgres) error = %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	// The DSN may point at a long-lived database, so the fixture must be unique
	// per run and cleaned up afterwards; a fixed name collides on the second
	// execution because users.username is UNIQUE.
	username := fmt.Sprintf("admin_%s_%d", strings.ReplaceAll(t.Name(), "/", "_"), time.Now().UnixNano())
	normalizedUsername := normalizeUsername(username)
	if _, err := st.CreateUserWithRole(ctx, username, "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole(postgres) error = %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := st.DeleteUser(cleanupCtx, username); err != nil {
			t.Logf("cleanup: DeleteUser(%q) error = %v", username, err)
		}
	})
	if err := st.VerifyPassword(ctx, username, "change-me-123"); err != nil {
		t.Fatalf("VerifyPassword(postgres) error = %v", err)
	}
	token, err := st.CreateToken(ctx, username, "postgres-integration", DefaultTokenScope, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(postgres) error = %v", err)
	}
	if token.Token == "" || token.Prefix == "" {
		t.Fatalf("CreateToken(postgres) returned empty token: %+v", token)
	}
	principal, ok, err := st.VerifyToken(ctx, token.Token)
	if err != nil {
		t.Fatalf("VerifyToken(postgres) error = %v", err)
	}
	if !ok || principal.Username != normalizedUsername {
		t.Fatalf("VerifyToken(postgres) principal=%+v ok=%v, want username %q", principal, ok, normalizedUsername)
	}
}

func TestMigrateDatabaseUpCreatesMissingSQLiteParentDir(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "nested", "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("database file stat error = %v", err)
	}
}

func TestMigrateDatabaseUpAcceptsRelativeSQLitePath(t *testing.T) {
	t.Chdir(t.TempDir())

	dbPath := filepath.Join("docker-data", "database.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp(relative) error = %v", err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("database file stat error = %v", err)
	}
}

func TestCheckStatusSQLiteReportsAuthTablesPresent(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}

	status, err := CheckStatus("sqlite", dbPath)
	if err != nil {
		t.Fatalf("CheckStatus() error = %v", err)
	}
	if !status.Available || !status.Versioned || status.Version == 0 || status.Dirty {
		t.Fatalf("migration status = %+v", status)
	}
	if !status.RequiredTablesPresent || len(status.MissingTables) != 0 {
		t.Fatalf("auth table status = present %v missing %v", status.RequiredTablesPresent, status.MissingTables)
	}
	if strings.Join(status.RequiredTables, ",") != "users,api_tokens" || strings.Join(status.TablesChecked, ",") != "users,api_tokens" {
		t.Fatalf("auth tables checked = required %v checked %v", status.RequiredTables, status.TablesChecked)
	}
}

func TestCheckStatusSQLiteReportsMissingAuthTables(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	db, err := sql.Open("sqlite", sqliteDSN(dbPath))
	if err != nil {
		t.Fatalf("sql.OpenDatabase() error = %v", err)
	}
	if _, err := db.Exec(`DROP TABLE api_tokens`); err != nil {
		_ = db.Close()
		t.Fatalf("DROP TABLE api_tokens error = %v", err)
	}
	_ = db.Close()

	status, err := CheckStatus("sqlite", dbPath)
	if err != nil {
		t.Fatalf("CheckStatus() error = %v", err)
	}
	if !status.Available || status.Version == 0 {
		t.Fatalf("migration status = %+v", status)
	}
	if status.RequiredTablesPresent || strings.Join(status.MissingTables, ",") != "api_tokens" {
		t.Fatalf("missing auth tables = present %v missing %v", status.RequiredTablesPresent, status.MissingTables)
	}
	if strings.Join(status.TablesChecked, ",") != "users,api_tokens" {
		t.Fatalf("auth tables checked = %v", status.TablesChecked)
	}
}

func TestStoreResetPassword(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	if err := st.ResetPassword(ctx, "admin", "changed-again-123"); err != nil {
		t.Fatalf("ResetPassword() error = %v", err)
	}
	row, err := st.client.User.Query().Where(user.UsernameEQ("admin")).Only(ctx)
	if err != nil {
		t.Fatalf("query admin error = %v", err)
	}
	if !row.Enabled {
		t.Fatal("ResetPassword() disabled an enabled user")
	}
	if _, err := st.Login(ctx, "admin", "change-me-123", time.Hour); err == nil {
		t.Fatalf("Login() with old password succeeded, want failure")
	}
	if _, err := st.Login(ctx, "admin", "changed-again-123", time.Hour); err != nil {
		t.Fatalf("Login() with new password error = %v", err)
	}
}

func TestStoreResetPasswordKeepsDisabledUserDisabled(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	if err := st.SetUserEnabled(ctx, "admin", false); err != nil {
		t.Fatalf("SetUserEnabled(false) error = %v", err)
	}
	if err := st.ResetPassword(ctx, "admin", "changed-again-123"); err != nil {
		t.Fatalf("ResetPassword() error = %v", err)
	}

	row, err := st.client.User.Query().Where(user.UsernameEQ("admin")).Only(ctx)
	if err != nil {
		t.Fatalf("query admin error = %v", err)
	}
	if row.Enabled {
		t.Fatal("ResetPassword() re-enabled a disabled user")
	}
	if _, err := st.Login(ctx, "admin", "changed-again-123", time.Hour); err == nil {
		t.Fatal("Login() with new password succeeded while user is disabled, want failure")
	}
	if _, err := st.Login(ctx, "admin", "change-me-123", time.Hour); err == nil {
		t.Fatal("Login() with old password succeeded while user is disabled, want failure")
	}

	// Re-enabling must be explicit; only then does the new password work, and
	// the old password still does not.
	if err := st.SetUserEnabled(ctx, "admin", true); err != nil {
		t.Fatalf("SetUserEnabled(true) error = %v", err)
	}
	if _, err := st.Login(ctx, "admin", "change-me-123", time.Hour); err == nil {
		t.Fatal("Login() with old password succeeded after reset, want failure")
	}
	if _, err := st.Login(ctx, "admin", "changed-again-123", time.Hour); err != nil {
		t.Fatalf("Login() with new password after explicit enable error = %v", err)
	}
}
