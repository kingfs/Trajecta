package auth

import (
	"context"
	"testing"
	"time"
)

func TestJWTManagerRenewsRollingSessionWithinAbsoluteDeadline(t *testing.T) {
	t.Parallel()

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
	original, err := manager.IssueToken(Principal{UserID: 7, Username: "admin", Role: RoleAdmin, Scope: ScopeAll})
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}

	// A fresh token is not re-signed before its five-minute renewal interval.
	current := original
	now = start.Add(4 * time.Minute)
	principal, ok, err := manager.VerifyToken(context.Background(), current.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(before renewal) ok=%v err=%v", ok, err)
	}
	if renewed, due, err := manager.RenewToken(&principal); err != nil || due || renewed.Token != "" {
		t.Fatalf("RenewToken(too early) = token %q due %v err %v, want no renewal", renewed.Token, due, err)
	}

	now = start.Add(5 * time.Minute)
	principal, ok, err = manager.VerifyToken(context.Background(), current.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(before first renewal) ok=%v err=%v", ok, err)
	}
	if !principal.SessionStartedAt.Equal(start) || !principal.SessionExpiresAt.Equal(start.Add(3*time.Hour)) {
		t.Fatalf("session timing = [%v, %v], want [%v, %v]", principal.SessionStartedAt, principal.SessionExpiresAt, start, start.Add(3*time.Hour))
	}
	firstRenewal, due, err := manager.RenewToken(&principal)
	if err != nil || !due || firstRenewal.Token == "" || firstRenewal.Token == original.Token {
		t.Fatalf("RenewToken(due) = token %q due %v err %v, want a distinct token", firstRenewal.Token, due, err)
	}
	if !principal.TokenExpiresAt.Equal(start.Add(65 * time.Minute)) {
		t.Fatalf("renewed TokenExpiresAt = %v, want %v", principal.TokenExpiresAt, start.Add(65*time.Minute))
	}
	current = firstRenewal

	// Keep an active session rolling until the absolute cap stops extending its
	// expiry. A renewed token keeps the original authentication time and deadline.
	stoppedAtCap := false
	for elapsed := 10 * time.Minute; elapsed <= 170*time.Minute; elapsed += 5 * time.Minute {
		now = start.Add(elapsed)
		principal, ok, err = manager.VerifyToken(context.Background(), current.Token)
		if err != nil || !ok {
			t.Fatalf("VerifyToken(active at +%v) ok=%v err=%v", elapsed, ok, err)
		}
		next, due, err := manager.RenewToken(&principal)
		if err != nil {
			t.Fatalf("RenewToken(active at +%v) error = %v", elapsed, err)
		}
		if !due {
			if next.Token != "" || principal.TokenExpiresAt.After(principal.SessionExpiresAt) {
				t.Fatalf("RenewToken(active at +%v) refused with token %q and expiry %v", elapsed, next.Token, principal.TokenExpiresAt)
			}
			stoppedAtCap = true
			break
		}
		if next.Token == "" {
			t.Fatalf("RenewToken(active at +%v) reported due with an empty token", elapsed)
		}
		if !principal.SessionStartedAt.Equal(start) || !principal.SessionExpiresAt.Equal(start.Add(3*time.Hour)) {
			t.Fatalf("session timing after renewal at +%v drifted: [%v, %v]", elapsed, principal.SessionStartedAt, principal.SessionExpiresAt)
		}
		if principal.TokenExpiresAt.After(principal.SessionExpiresAt) {
			t.Fatalf("token expiry %v exceeds absolute deadline %v", principal.TokenExpiresAt, principal.SessionExpiresAt)
		}
		current = next
	}
	if !stoppedAtCap {
		t.Fatal("rolling renewal never reached the absolute cap")
	}

	now = start.Add(175 * time.Minute)
	principal, ok, err = manager.VerifyToken(context.Background(), current.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(before cap) ok=%v err=%v", ok, err)
	}
	if next, due, err := manager.RenewToken(&principal); err != nil || due || next.Token != "" {
		t.Fatalf("RenewToken(at cap) = token %q due %v err %v, want no extension", next.Token, due, err)
	}

	now = start.Add(3 * time.Hour)
	if _, ok, err := manager.VerifyToken(context.Background(), current.Token); err != nil || ok {
		t.Fatalf("VerifyToken(at absolute deadline) ok=%v err=%v, want rejected", ok, err)
	}
}

func TestJWTManagerAbsoluteLifetimeCapsTheFirstToken(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	now := start
	manager, err := NewJWTManager(JWTOptions{
		Secret:      []byte("0123456789abcdef0123456789abcdef"),
		TTL:         time.Hour,
		MaxLifetime: 30 * time.Minute,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewJWTManager() error = %v", err)
	}
	issued, err := manager.IssueToken(Principal{UserID: 7, Username: "admin", Role: RoleAdmin, Scope: ScopeAll})
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	principal, ok, err := manager.VerifyToken(context.Background(), issued.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken() ok=%v err=%v", ok, err)
	}
	if !principal.TokenExpiresAt.Equal(start.Add(30*time.Minute)) || !principal.SessionExpiresAt.Equal(start.Add(30*time.Minute)) {
		t.Fatalf("initial token expiry/session expiry = %v/%v, want both %v", principal.TokenExpiresAt, principal.SessionExpiresAt, start.Add(30*time.Minute))
	}

	now = start.Add(5 * time.Minute)
	principal, ok, err = manager.VerifyToken(context.Background(), issued.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(before cap) ok=%v err=%v", ok, err)
	}
	if renewed, due, err := manager.RenewToken(&principal); err != nil || due || renewed.Token != "" {
		t.Fatalf("RenewToken(capped) = token %q due %v err %v, want no extension", renewed.Token, due, err)
	}
	now = start.Add(30 * time.Minute)
	if _, ok, err := manager.VerifyToken(context.Background(), issued.Token); err != nil || ok {
		t.Fatalf("VerifyToken(at cap) ok=%v err=%v, want rejected", ok, err)
	}
}
