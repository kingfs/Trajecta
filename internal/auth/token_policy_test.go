package auth

import (
	"context"
	"path/filepath"
	"reflect"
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
