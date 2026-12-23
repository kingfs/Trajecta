package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingAuditSink struct {
	mu     sync.Mutex
	events []AuditEvent
	err    error
}

func (s *recordingAuditSink) RecordAudit(_ context.Context, event AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
	return s.err
}

func (s *recordingAuditSink) snapshot() []AuditEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AuditEvent, len(s.events))
	copy(out, s.events)
	return out
}

func (s *recordingAuditSink) last() AuditEvent {
	events := s.snapshot()
	if len(events) == 0 {
		return AuditEvent{}
	}
	return events[len(events)-1]
}

func newAuditTestStore(t *testing.T) (*Store, *recordingAuditSink) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("MigrateDatabaseUp() error = %v", err)
	}
	st, err := OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sink := &recordingAuditSink{}
	st.SetAuditSink(sink)
	return st, sink
}

func TestAuthStoreAuditsUserAndTokenWrites(t *testing.T) {
	st, sink := newAuditTestStore(t)
	ctx := context.Background()

	row, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	event := sink.last()
	if event.Action != "auth.user.create" || event.Outcome != AuditOutcomeSuccess ||
		event.TargetType != "user" || event.TargetLabel != "admin" || event.Err != nil {
		t.Fatalf("create user audit = %+v", event)
	}
	if event.ChangeSummary["role"] != RoleAdmin || event.ChangeSummary["enabled"] != true {
		t.Fatalf("create user summary = %v", event.ChangeSummary)
	}
	assertNoSecretInAudit(t, event, "change-me-123")

	// Duplicate user: failure is audited with the stable error carried for the
	// sink to map, never with the password.
	if _, err := st.CreateUserWithRole(ctx, "admin", "other-secret-123", RoleAdmin); err == nil {
		t.Fatal("duplicate create succeeded")
	}
	event = sink.last()
	if event.Action != "auth.user.create" || event.Outcome != AuditOutcomeFailure || event.Err == nil {
		t.Fatalf("duplicate user audit = %+v", event)
	}
	assertNoSecretInAudit(t, event, "other-secret-123")

	if err := st.SetUserRole(ctx, "admin", RoleViewer); err != nil {
		t.Fatalf("SetUserRole() error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.user.role.update" || event.Outcome != AuditOutcomeSuccess || event.ChangeSummary["role"] != RoleViewer {
		t.Fatalf("role audit = %+v", event)
	}
	if err := st.SetUserRole(ctx, "admin", "superuser"); err == nil {
		t.Fatal("invalid role succeeded")
	}
	event = sink.last()
	if event.Action != "auth.user.role.update" || event.Outcome != AuditOutcomeFailure || event.Err == nil {
		t.Fatalf("invalid role audit = %+v", event)
	}

	if err := st.SetUserEnabled(ctx, "admin", false); err != nil {
		t.Fatalf("SetUserEnabled(false) error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.user.disable" || event.Outcome != AuditOutcomeSuccess || event.ChangeSummary["enabled"] != false {
		t.Fatalf("disable audit = %+v", event)
	}
	if err := st.SetUserEnabled(ctx, "admin", true); err != nil {
		t.Fatalf("SetUserEnabled(true) error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.user.enable" || event.ChangeSummary["enabled"] != true {
		t.Fatalf("enable audit = %+v", event)
	}

	if err := st.ResetPassword(ctx, "admin", "new-password-456"); err != nil {
		t.Fatalf("ResetPassword() error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.user.password.reset" || event.Outcome != AuditOutcomeSuccess ||
		event.ChangeSummary["password_reset"] != true {
		t.Fatalf("reset password audit = %+v", event)
	}
	assertNoSecretInAudit(t, event, "new-password-456")

	// Token create/revoke/delete: target is the token id and name/prefix, never
	// the raw token or its hash.
	token, err := st.CreateToken(ctx, "admin", "agent", ScopeMCP, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.token.create" || event.Outcome != AuditOutcomeSuccess ||
		event.TargetType != "api_token" || event.TargetID == "" || event.TargetLabel != "agent" {
		t.Fatalf("create token audit = %+v", event)
	}
	if event.ChangeSummary["name"] != "agent" || event.ChangeSummary["scope"] != ScopeMCP ||
		event.ChangeSummary["prefix"] != token.Prefix {
		t.Fatalf("create token summary = %v", event.ChangeSummary)
	}
	if len(token.Prefix) != 12 || !strings.HasPrefix(token.Token, token.Prefix) {
		t.Fatalf("create token prefix = %q, want the 12-character display prefix of the token", token.Prefix)
	}
	assertNoSecretInAudit(t, event, token.Token)
	assertNoSecretInAudit(t, event, hashToken(token.Token))

	tokens, err := st.ListTokens(ctx, "admin")
	if err != nil || len(tokens) != 1 {
		t.Fatalf("ListTokens() = %v, err = %v", tokens, err)
	}
	tokenID := tokens[0].ID
	if event.TargetID != strconv.Itoa(tokenID) {
		t.Fatalf("create token target id = %q, want %d", event.TargetID, tokenID)
	}

	if err := st.RevokeToken(ctx, "admin", tokenID); err != nil {
		t.Fatalf("RevokeToken() error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.token.revoke" || event.Outcome != AuditOutcomeSuccess ||
		event.TargetType != "api_token" || event.TargetID != strconv.Itoa(tokenID) || event.ChangeSummary["enabled"] != false {
		t.Fatalf("revoke token audit = %+v", event)
	}
	if err := st.RevokeToken(ctx, "admin", tokenID+999); err == nil {
		t.Fatal("revoking a missing token succeeded")
	}
	event = sink.last()
	if event.Action != "auth.token.revoke" || event.Outcome != AuditOutcomeFailure || event.Err == nil {
		t.Fatalf("failed revoke audit = %+v", event)
	}

	if err := st.DeleteToken(ctx, "admin", tokenID); err != nil {
		t.Fatalf("DeleteToken() error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.token.delete" || event.Outcome != AuditOutcomeSuccess || event.ChangeSummary["deleted"] != true {
		t.Fatalf("delete token audit = %+v", event)
	}

	if err := st.DeleteUser(ctx, "admin"); err != nil {
		t.Fatalf("DeleteUser() error = %v", err)
	}
	event = sink.last()
	if event.Action != "auth.user.delete" || event.Outcome != AuditOutcomeSuccess || event.ChangeSummary["deleted"] != true {
		t.Fatalf("delete user audit = %+v", event)
	}
	if row.ID == 0 {
		t.Fatal("created user row has no id")
	}
}

func TestAuthStoreLoginTokenIsNotAuditedAsManagementCreate(t *testing.T) {
	st, sink := newAuditTestStore(t)
	ctx := context.Background()
	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	before := len(sink.snapshot())
	if _, err := st.Login(ctx, "admin", "change-me-123", time.Hour); err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if after := len(sink.snapshot()); after != before {
		t.Fatalf("Login emitted %d audit events, want 0 (login session token is not management)", after-before)
	}
	// A real CreateToken still emits.
	if _, err := st.CreateToken(ctx, "admin", "agent", ScopeAll, 0); err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	if after := len(sink.snapshot()); after != before+1 {
		t.Fatalf("CreateToken emitted %d events, want 1", after-before)
	}
}

func TestAuthStoreTokenCreateAuditNormalizesEmptyNameAndRecordsPrefix(t *testing.T) {
	st, sink := newAuditTestStore(t)
	ctx := context.Background()
	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}

	token, err := st.CreateToken(ctx, "admin", "   ", ScopeMCP, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(empty name) error = %v", err)
	}
	event := sink.last()
	if event.Action != "auth.token.create" || event.Outcome != AuditOutcomeSuccess ||
		event.TargetLabel != "api-token" || event.TargetID == "" {
		t.Fatalf("empty-name token audit = %+v", event)
	}
	if event.ChangeSummary["name"] != "api-token" || event.ChangeSummary["scope"] != ScopeMCP ||
		event.ChangeSummary["prefix"] != token.Prefix {
		t.Fatalf("empty-name token summary = %v", event.ChangeSummary)
	}
	assertNoSecretInAudit(t, event, token.Token)

	// A rejected create is still recorded with the normalized name and no prefix.
	if _, err := st.CreateToken(ctx, "admin", "", ScopeAll, -time.Second); err == nil {
		t.Fatal("CreateToken(negative ttl) succeeded, want error")
	}
	event = sink.last()
	if event.Action != "auth.token.create" || event.Outcome != AuditOutcomeFailure || event.Err == nil {
		t.Fatalf("failed token create audit = %+v", event)
	}
	if event.TargetLabel != "api-token" || event.ChangeSummary["name"] != "api-token" || event.ChangeSummary["scope"] != ScopeAll {
		t.Fatalf("failed token create target/summary = %+v / %v", event, event.ChangeSummary)
	}
	if _, ok := event.ChangeSummary["prefix"]; ok {
		t.Fatalf("failed token create recorded a prefix: %v", event.ChangeSummary)
	}

	// The helper accepts optional safe policy fields for an options-based token
	// creation path (allowed models / RPM limit) while retaining the same
	// normalized display name and prefix handling.
	audit := newTokenCreateAudit("", ScopeAll, map[string]any{
		"allowed_models": []string{"gpt-4o"},
		"rpm_limit":      5,
	})
	if audit.event.ChangeSummary["name"] != "api-token" || audit.event.ChangeSummary["scope"] != ScopeAll ||
		audit.event.ChangeSummary["rpm_limit"] != 5 {
		t.Fatalf("helper summary = %v", audit.event.ChangeSummary)
	}
	models, ok := audit.event.ChangeSummary["allowed_models"].([]string)
	if !ok || len(models) != 1 || models[0] != "gpt-4o" {
		t.Fatalf("helper allowed_models = %#v", audit.event.ChangeSummary["allowed_models"])
	}
	audit.setCreated(0, "", "sk-1234567890")
	if audit.event.TargetLabel != "api-token" || audit.event.ChangeSummary["prefix"] != "sk-1234567890" {
		t.Fatalf("helper after setCreated = %+v", audit.event)
	}
}

func TestAuthStoreCreateTokenWithOptionsAuditsPolicyAndHonorsWithoutAudit(t *testing.T) {
	st, sink := newAuditTestStore(t)
	ctx := context.Background()
	if _, err := st.CreateUserWithRole(ctx, "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}

	// The options-based creation path used by the Monitor and CLI carries the
	// safe policy summary (allowed_models / rpm_limit) alongside id/name/prefix.
	token, err := st.CreateTokenWithOptions(ctx, "admin", "policy-agent", TokenOptions{
		Scope:         ScopeProxy,
		TTL:           time.Hour,
		AllowedModels: []string{" gpt-4o ", "GPT-4O", "", "claude-3-7-sonnet"},
		RPMLimit:      17,
	})
	if err != nil {
		t.Fatalf("CreateTokenWithOptions() error = %v", err)
	}
	event := sink.last()
	if event.Action != "auth.token.create" || event.Outcome != AuditOutcomeSuccess ||
		event.TargetType != "api_token" || event.TargetID == "" || event.TargetLabel != "policy-agent" {
		t.Fatalf("policy token audit = %+v", event)
	}
	if event.ChangeSummary["name"] != "policy-agent" || event.ChangeSummary["scope"] != ScopeProxy ||
		event.ChangeSummary["prefix"] != token.Prefix || event.ChangeSummary["rpm_limit"] != 17 {
		t.Fatalf("policy token summary = %v", event.ChangeSummary)
	}
	models, ok := event.ChangeSummary["allowed_models"].([]string)
	if !ok || len(models) != 2 || models[0] != "gpt-4o" || models[1] != "claude-3-7-sonnet" {
		t.Fatalf("policy token allowed_models = %#v", event.ChangeSummary["allowed_models"])
	}
	assertNoSecretInAudit(t, event, token.Token)
	assertNoSecretInAudit(t, event, hashToken(token.Token))

	// The same helper must remain silent for an internal write that passes
	// withoutAudit (the login session token path).
	before := len(sink.snapshot())
	if _, err := st.CreateTokenWithOptions(withoutAudit(ctx), "admin", "session", TokenOptions{Scope: ScopeAll}); err != nil {
		t.Fatalf("CreateTokenWithOptions(withoutAudit) error = %v", err)
	}
	if after := len(sink.snapshot()); after != before {
		t.Fatalf("withoutAudit CreateTokenWithOptions emitted %d audit events, want 0", after-before)
	}

	// A rejected options-based create is still audited as a failure without the
	// prefix or policy leak.
	if _, err := st.CreateTokenWithOptions(ctx, "admin", "bad-policy", TokenOptions{RPMLimit: -1}); err == nil {
		t.Fatal("CreateTokenWithOptions(negative rpm) succeeded, want error")
	}
	event = sink.last()
	if event.Action != "auth.token.create" || event.Outcome != AuditOutcomeFailure || event.Err == nil {
		t.Fatalf("failed policy token audit = %+v", event)
	}
	if _, ok := event.ChangeSummary["prefix"]; ok {
		t.Fatalf("failed policy token recorded a prefix: %v", event.ChangeSummary)
	}
}

func TestAuthStoreAuditSinkFailureDoesNotFailMutation(t *testing.T) {
	st, sink := newAuditTestStore(t)
	sink.err = errors.New("audit store unavailable")
	if _, err := st.CreateUserWithRole(context.Background(), "admin", "change-me-123", RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() with failing audit sink = %v, want success", err)
	}
	if len(sink.snapshot()) != 1 {
		t.Fatalf("sink saw %d events, want 1 attempted event", len(sink.snapshot()))
	}
}

func assertNoSecretInAudit(t *testing.T, event AuditEvent, secret string) {
	t.Helper()
	if secret == "" {
		return
	}
	values := []string{event.Action, event.TargetType, event.TargetID, event.TargetLabel}
	for key, value := range event.ChangeSummary {
		values = append(values, key)
		if text, ok := value.(string); ok {
			values = append(values, text)
		}
	}
	joined := strings.Join(values, "|")
	if strings.Contains(joined, secret) {
		t.Fatalf("audit event leaked secret material: %+v", event)
	}
}
