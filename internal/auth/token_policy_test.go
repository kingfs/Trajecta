package auth

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func openPolicyTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", path, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", path, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	return st, ctx
}

func TestVerifyTokenPopulatesTokenIDAndPolicy(t *testing.T) {
	t.Parallel()

	st, ctx := openPolicyTestStore(t)
	created, err := st.CreateTokenWithOptions(ctx, "admin", "policy", TokenOptions{
		Scope:         ScopeProxy,
		TTL:           time.Hour,
		AllowedModels: []string{" gpt-4o-mini ", "GPT-4O-MINI", "", "claude-3-7-sonnet"},
		RPMLimit:      30,
	})
	if err != nil {
		t.Fatalf("CreateTokenWithOptions() error = %v", err)
	}
	if want := []string{"gpt-4o-mini", "claude-3-7-sonnet"}; !reflect.DeepEqual(created.AllowedModels, want) {
		t.Fatalf("created AllowedModels = %v, want %v", created.AllowedModels, want)
	}
	if created.RPMLimit != 30 {
		t.Fatalf("created RPMLimit = %d, want 30", created.RPMLimit)
	}

	records, err := st.ListTokens(ctx, "admin")
	if err != nil {
		t.Fatalf("ListTokens() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("ListTokens() = %+v, want one token", records)
	}
	if records[0].RPMLimit != 30 || !reflect.DeepEqual(records[0].AllowedModels, created.AllowedModels) {
		t.Fatalf("ListTokens() record = %+v, want policy fields", records[0])
	}

	principal, ok, err := st.VerifyToken(ctx, created.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken() ok=%v err=%v, want ok", ok, err)
	}
	if principal.TokenID != records[0].ID || principal.TokenID <= 0 {
		t.Fatalf("principal.TokenID = %d, want token id %d", principal.TokenID, records[0].ID)
	}
	if principal.RPMLimit != 30 || !reflect.DeepEqual(principal.AllowedModels, created.AllowedModels) {
		t.Fatalf("principal policy = %+v, want AllowedModels=%v RPMLimit=30", principal, created.AllowedModels)
	}
	if principal.Scope != ScopeProxy {
		t.Fatalf("principal.Scope = %q, want %q", principal.Scope, ScopeProxy)
	}

	// Revocation still takes effect immediately for a policy-bearing token.
	if err := st.RevokeToken(ctx, "admin", records[0].ID); err != nil {
		t.Fatalf("RevokeToken() error = %v", err)
	}
	if _, ok, err := st.VerifyToken(ctx, created.Token); err != nil || ok {
		t.Fatalf("VerifyToken(revoked) ok=%v err=%v, want false nil", ok, err)
	}
}

// An existing SQLite auth database upgraded by the policy migration keeps its
// token rows, now with NULL allowed_models and rpm_limit 0. The generated DAO
// scan must read that row as an unrestricted token instead of failing.
func TestSQLiteLegacyTokenRowSurvivesPolicyMigration(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.sqlite3")
	// The policy migration is the latest embedded one; 10 steps build the auth
	// schema as it existed before it.
	if err := MigrateDatabaseUp("sqlite", path, 10); err != nil {
		t.Fatalf("MigrateDatabaseUp(steps=10) error = %v", err)
	}
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO users (id, username, password_hash, role, enabled, created_at, updated_at) VALUES (1, 'admin', 'hash', 'admin', 1, ?, ?)`, now, now); err != nil {
		t.Fatalf("insert legacy user: %v", err)
	}
	legacyToken := "sk-legacy-policy-token"
	if _, err := db.Exec(`INSERT INTO api_tokens (name, token_hash, prefix, scope, enabled, created_at, user_tokens) VALUES ('legacy', ?, 'sk-legacy', 'all', 1, ?, 1)`, hashToken(legacyToken), now); err != nil {
		t.Fatalf("insert legacy token: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	if err := MigrateDatabaseUp("sqlite", path, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp(upgrade) error = %v", err)
	}
	st, err := OpenDatabase("sqlite", path, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	defer st.Close()

	principal, ok, err := st.VerifyToken(ctx, legacyToken)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(legacy) ok=%v err=%v, want ok", ok, err)
	}
	if principal.TokenID <= 0 {
		t.Fatalf("legacy principal TokenID = %d, want positive", principal.TokenID)
	}
	if len(principal.AllowedModels) != 0 || principal.RPMLimit != 0 {
		t.Fatalf("legacy policy = %+v, want empty AllowedModels and RPMLimit 0", principal)
	}
}

// The Postgres schema stores allowed_models as nullable jsonb. An old row
// upgraded in place has SQL NULL there; scanning it must yield an unrestricted
// token rather than a json/scan error.
func TestPostgresLegacyTokenRowScansNullPolicy(t *testing.T) {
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
	st, err := OpenDatabase("postgres", dsn, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase(postgres) error = %v", err)
	}
	ctx := context.Background()
	username := fmt.Sprintf("policy_legacy_%d", time.Now().UnixNano())
	normalizedUsername := normalizeUsername(username)
	if _, err := st.CreateUserWithRole(ctx, username, "change-me-123", RoleAdmin); err != nil {
		_ = st.Close()
		t.Fatalf("CreateUserWithRole(postgres) error = %v", err)
	}
	legacyToken := fmt.Sprintf("sk-legacy-policy-%d", time.Now().UnixNano())
	var userID int
	if err := st.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = $1`, normalizedUsername).Scan(&userID); err != nil {
		_ = st.Close()
		t.Fatalf("select user id: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO api_tokens (name, token_hash, prefix, scope, enabled, created_at, user_tokens, allowed_models, rpm_limit) VALUES ($1, $2, $3, 'all', true, NOW(), $4, NULL, 0)`, "legacy-null", hashToken(legacyToken), "sk-legacy", userID); err != nil {
		_ = st.Close()
		t.Fatalf("insert legacy Postgres token: %v", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = st.db.ExecContext(cleanupCtx, `DELETE FROM api_tokens WHERE token_hash = $1`, hashToken(legacyToken))
		_ = st.DeleteUser(cleanupCtx, username)
		_ = st.Close()
	}()

	principal, ok, err := st.VerifyToken(ctx, legacyToken)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(postgres legacy) ok=%v err=%v, want ok", ok, err)
	}
	if principal.TokenID <= 0 {
		t.Fatalf("Postgres legacy principal TokenID = %d, want positive", principal.TokenID)
	}
	if len(principal.AllowedModels) != 0 || principal.RPMLimit != 0 {
		t.Fatalf("Postgres legacy policy = %+v, want empty AllowedModels and RPMLimit 0", principal)
	}
}

func TestCreateTokenWithOptionsValidatesAndKeepsLegacyDefaults(t *testing.T) {
	t.Parallel()

	st, ctx := openPolicyTestStore(t)
	if _, err := st.CreateTokenWithOptions(ctx, "admin", "negative", TokenOptions{RPMLimit: -1}); err == nil {
		t.Fatal("CreateTokenWithOptions(negative rpm) error = nil, want error")
	}
	if _, err := st.CreateTokenWithOptions(ctx, "admin", "negative-ttl", TokenOptions{TTL: -time.Second}); err == nil {
		t.Fatal("CreateTokenWithOptions(negative ttl) error = nil, want error")
	}

	legacy, err := st.CreateToken(ctx, "admin", "legacy", DefaultTokenScope, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	principal, ok, err := st.VerifyToken(ctx, legacy.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(legacy) ok=%v err=%v, want true nil", ok, err)
	}
	if principal.TokenID <= 0 {
		t.Fatalf("legacy principal.TokenID = %d, want the row id", principal.TokenID)
	}
	if len(principal.AllowedModels) != 0 || principal.RPMLimit != 0 {
		t.Fatalf("legacy principal policy = %+v, want unlimited", principal)
	}
}

func TestJWTPrincipalLeavesTokenIdentityAndPolicyEmpty(t *testing.T) {
	t.Parallel()

	manager, err := NewEphemeralJWTManager(time.Hour)
	if err != nil {
		t.Fatalf("NewEphemeralJWTManager() error = %v", err)
	}
	issued, err := manager.IssueToken(Principal{
		UserID:        7,
		Username:      "admin",
		Role:          RoleAdmin,
		Scope:         ScopeAll,
		AllowedModels: []string{"must-not-leak"},
		RPMLimit:      99,
	})
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	principal, ok, err := manager.VerifyToken(context.Background(), issued.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken() ok=%v err=%v, want ok", ok, err)
	}
	if principal.TokenID != 0 || len(principal.AllowedModels) != 0 || principal.RPMLimit != 0 {
		t.Fatalf("JWT principal = %+v, want no token identity or policy", principal)
	}
}
