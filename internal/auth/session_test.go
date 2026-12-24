package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func newSessionTestStore(t *testing.T) (*Store, *JWTManager) {
	t.Helper()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	manager, err := NewJWTManager(JWTOptions{
		Secret: []byte("0123456789abcdef0123456789abcdef"),
		TTL:    time.Hour,
	})
	if err != nil {
		t.Fatalf("NewJWTManager() error = %v", err)
	}
	return st, manager
}

func issueSessionToken(t *testing.T, st *Store, manager *JWTManager) TokenResult {
	t.Helper()

	principal, err := st.AuthenticatePassword(context.Background(), "admin", "change-me-123")
	if err != nil {
		t.Fatalf("AuthenticatePassword() error = %v", err)
	}
	token, err := manager.IssueToken(principal)
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	return token
}

func TestSessionVerifierTracksUserState(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, manager := newSessionTestStore(t)
	verifier := NewSessionVerifier(manager, st)
	token := issueSessionToken(t, st, manager)

	principal, ok, err := verifier.VerifyToken(ctx, token.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(fresh) = ok %v err %v, want true nil", ok, err)
	}
	if principal.Role != RoleAdmin {
		t.Fatalf("role = %q, want %q", principal.Role, RoleAdmin)
	}
	if principal.SessionFingerprint != "" {
		t.Fatal("SessionFingerprint leaked out of the verifier")
	}

	// A role change applies to the live session, not at the next login.
	if err := st.SetUserRole(ctx, "admin", RoleViewer); err != nil {
		t.Fatalf("SetUserRole() error = %v", err)
	}
	principal, ok, err = verifier.VerifyToken(ctx, token.Token)
	if err != nil || !ok || principal.Role != RoleViewer {
		t.Fatalf("VerifyToken(after demotion) = %+v ok %v err %v, want viewer true nil", principal, ok, err)
	}

	// Disabling and re-enabling a user is immediate.
	if err := st.SetUserEnabled(ctx, "admin", false); err != nil {
		t.Fatalf("SetUserEnabled(false) error = %v", err)
	}
	if _, ok, _ := verifier.VerifyToken(ctx, token.Token); ok {
		t.Fatal("VerifyToken(disabled user) = true, want false")
	}
	if err := st.SetUserEnabled(ctx, "admin", true); err != nil {
		t.Fatalf("SetUserEnabled(true) error = %v", err)
	}
	if _, ok, _ := verifier.VerifyToken(ctx, token.Token); !ok {
		t.Fatal("VerifyToken(re-enabled user) = false, want true")
	}
}

func TestSessionVerifierRenewsOnlyWhileTheAccountRemainsValid(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, _ := newSessionTestStore(t)
	start := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	now := start
	manager, err := NewJWTManager(JWTOptions{
		Secret:      []byte("0123456789abcdef0123456789abcdef"),
		TTL:         time.Hour,
		MaxLifetime: 3 * time.Hour,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewJWTManager() error = %v", err)
	}
	verifier := &SessionVerifier{jwt: manager, store: st}
	principal, err := st.AuthenticatePassword(ctx, "admin", "change-me-123")
	if err != nil {
		t.Fatalf("AuthenticatePassword() error = %v", err)
	}
	issued, err := manager.IssueToken(principal)
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}

	now = start.Add(4 * time.Minute)
	_, renewed, ok, err := verifier.VerifySessionToken(ctx, issued.Token)
	if err != nil || !ok || renewed.Token != "" {
		t.Fatalf("VerifySessionToken(before interval) = renewed %q ok %v err %v, want no renewal", renewed.Token, ok, err)
	}

	now = start.Add(5 * time.Minute)
	verified, renewed, ok, err := verifier.VerifySessionToken(ctx, issued.Token)
	if err != nil || !ok || renewed.Token == "" {
		t.Fatalf("VerifySessionToken(due) = renewed %q ok %v err %v, want renewal", renewed.Token, ok, err)
	}
	if verified.SessionFingerprint != "" {
		t.Fatal("SessionFingerprint leaked with a renewed session")
	}
	if !verified.SessionStartedAt.Equal(start) || !verified.SessionExpiresAt.Equal(start.Add(3*time.Hour)) {
		t.Fatalf("renewed session timing = [%v, %v], want [%v, %v]", verified.SessionStartedAt, verified.SessionExpiresAt, start, start.Add(3*time.Hour))
	}
	if !verified.TokenExpiresAt.Equal(start.Add(65*time.Minute)) || verified.TokenExpiresAt.After(verified.SessionExpiresAt) {
		t.Fatalf("renewed token expiry = %v, want %v", verified.TokenExpiresAt, start.Add(65*time.Minute))
	}

	// A still-cryptographically-valid token cannot obtain a replacement after
	// the account is disabled. This closes the path where renewal could bypass
	// the every-request store check.
	if err := st.SetUserEnabled(ctx, "admin", false); err != nil {
		t.Fatalf("SetUserEnabled(false) error = %v", err)
	}
	now = start.Add(10 * time.Minute)
	if _, renewed, ok, err := verifier.VerifySessionToken(ctx, renewed.Token); err != nil || ok || renewed.Token != "" {
		t.Fatalf("VerifySessionToken(disabled at renewal) = renewed %q ok %v err %v, want rejected without renewal", renewed.Token, ok, err)
	}
}

func TestSessionVerifierRejectsAfterPasswordReset(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, manager := newSessionTestStore(t)
	verifier := NewSessionVerifier(manager, st)
	oldToken := issueSessionToken(t, st, manager)

	if _, ok, _ := verifier.VerifyToken(ctx, oldToken.Token); !ok {
		t.Fatal("VerifyToken(before reset) = false, want true")
	}
	if err := st.ResetPassword(ctx, "admin", "changed-password-123"); err != nil {
		t.Fatalf("ResetPassword() error = %v", err)
	}
	if _, ok, _ := verifier.VerifyToken(ctx, oldToken.Token); ok {
		t.Fatal("VerifyToken(after reset) = true, want false")
	}

	principal, err := st.AuthenticatePassword(ctx, "admin", "changed-password-123")
	if err != nil {
		t.Fatalf("AuthenticatePassword(new) error = %v", err)
	}
	fresh, err := manager.IssueToken(principal)
	if err != nil {
		t.Fatalf("IssueToken(new) error = %v", err)
	}
	if _, ok, _ := verifier.VerifyToken(ctx, fresh.Token); !ok {
		t.Fatal("VerifyToken(fresh after reset) = false, want true")
	}
}

func TestSessionVerifierDisabledUserStaysDisabledAfterPasswordReset(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, manager := newSessionTestStore(t)
	verifier := NewSessionVerifier(manager, st)
	principal, err := st.AuthenticatePassword(ctx, "admin", "change-me-123")
	if err != nil {
		t.Fatalf("AuthenticatePassword() error = %v", err)
	}
	oldToken, err := manager.IssueToken(principal)
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	if _, ok, _ := verifier.VerifyToken(ctx, oldToken.Token); !ok {
		t.Fatal("VerifyToken(before disable) = false, want true")
	}

	if err := st.SetUserEnabled(ctx, "admin", false); err != nil {
		t.Fatalf("SetUserEnabled(false) error = %v", err)
	}
	if err := st.ResetPassword(ctx, "admin", "changed-password-123"); err != nil {
		t.Fatalf("ResetPassword() error = %v", err)
	}
	state, found, err := st.SessionState(ctx, principal.UserID)
	if err != nil || !found {
		t.Fatalf("SessionState() = found %v err %v, want true nil", found, err)
	}
	if state.Enabled {
		t.Fatal("ResetPassword() re-enabled a disabled user")
	}
	if _, ok, _ := verifier.VerifyToken(ctx, oldToken.Token); ok {
		t.Fatal("VerifyToken(disabled user after reset) = true, want false")
	}
	if _, err := st.Login(ctx, "admin", "changed-password-123", time.Hour); err == nil {
		t.Fatal("Login() with new password succeeded while user is disabled, want failure")
	}

	if err := st.SetUserEnabled(ctx, "admin", true); err != nil {
		t.Fatalf("SetUserEnabled(true) error = %v", err)
	}
	// The old session stays invalid because the password fingerprint changed,
	// not merely because the account was disabled.
	if _, ok, _ := verifier.VerifyToken(ctx, oldToken.Token); ok {
		t.Fatal("VerifyToken(old session after reset and re-enable) = true, want false")
	}
	if _, err := st.Login(ctx, "admin", "changed-password-123", time.Hour); err != nil {
		t.Fatalf("Login() with new password after explicit enable error = %v", err)
	}
	if _, err := st.Login(ctx, "admin", "change-me-123", time.Hour); err == nil {
		t.Fatal("Login() with old password succeeded after reset, want failure")
	}
}

func TestSessionVerifierRejectsLegacyAndDeletedSessions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, manager := newSessionTestStore(t)
	verifier := NewSessionVerifier(manager, st)

	// A token issued before the fingerprint claim existed has no binding and
	// must be rejected rather than trusted for its remaining TTL.
	legacy, err := manager.IssueToken(Principal{UserID: 1, Username: "admin", Role: RoleAdmin, Scope: ScopeAll})
	if err != nil {
		t.Fatalf("IssueToken(legacy) error = %v", err)
	}
	if _, ok, _ := verifier.VerifyToken(ctx, legacy.Token); ok {
		t.Fatal("VerifyToken(legacy token) = true, want false")
	}

	token := issueSessionToken(t, st, manager)
	if err := st.DeleteUser(ctx, "admin"); err != nil {
		t.Fatalf("DeleteUser() error = %v", err)
	}
	if _, ok, _ := verifier.VerifyToken(ctx, token.Token); ok {
		t.Fatal("VerifyToken(deleted user) = true, want false")
	}
}

func TestNormalizeRole(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{in: "", want: RoleAdmin, ok: true},
		{in: "Admin", want: RoleAdmin, ok: true},
		{in: "viewer", want: RoleViewer, ok: true},
		{in: "root", ok: false},
	} {
		got, err := normalizeRole(tc.in)
		if (err == nil) != tc.ok {
			t.Fatalf("normalizeRole(%q) err = %v, want ok %v", tc.in, err, tc.ok)
		}
		if tc.ok && got != tc.want {
			t.Fatalf("normalizeRole(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
