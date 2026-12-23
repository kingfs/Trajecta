package auth

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
)

// AuditOutcome values mirror the operation-audit vocabulary so a failed user
// or token write is visible without storing the raw error text.
const (
	AuditOutcomeSuccess = "success"
	AuditOutcomeFailure = "failure"
)

// AuditEvent is one user/token management mutation emitted by the auth store.
//
// It carries only stable identifiers and whitelisted summaries: never the
// password, password hash, full token, or an upstream/token error body. Err is
// kept unexported from persistence and mapped to a stable error_code by the
// audit sink.
type AuditEvent struct {
	Action        string
	TargetType    string
	TargetID      string
	TargetLabel   string
	Outcome       string
	ChangeSummary map[string]any
	Err           error
}

// AuditSink receives auth-store audit events. The auth store has its own
// database connection, so an implementation writes the row outside the auth
// mutation's transaction; the non-atomic window is documented in
// docs/ARCHITECTURE.md.
type AuditSink interface {
	RecordAudit(ctx context.Context, event AuditEvent) error
}

type auditSuppressedKey struct{}

// withoutAudit suppresses the audit event for an internal credential write that
// is not a management operation (the monitor-login session token minted by
// Login).
func withoutAudit(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditSuppressedKey{}, true)
}

func auditSuppressed(ctx context.Context) bool {
	suppressed, _ := ctx.Value(auditSuppressedKey{}).(bool)
	return suppressed
}

// tokenCreateAudit owns the deferred auth.token.create audit event for one
// token-creation attempt. The constructor normalizes an empty name to the
// stored default "api-token" and captures scope; a caller fills the created
// row id/label and the safe display prefix once the insert succeeds. extra
// carries optional safe summary fields (for example the token policy fields
// added by the token-identity branch) without leaking the raw token or hash.
//
// The helper is reusable across CreateToken and any future options-based
// wrapper: construct it before the work, defer finish, and record the created
// row through setCreated before returning. emitAudit still honors withoutAudit,
// so the login session token is not reported as a management creation.
type tokenCreateAudit struct {
	event AuditEvent
}

func newTokenCreateAudit(name, scope string, extra map[string]any) *tokenCreateAudit {
	displayName := strings.TrimSpace(name)
	if displayName == "" {
		displayName = "api-token"
	}
	summary := map[string]any{
		"name":  displayName,
		"scope": NormalizeTokenScope(scope),
	}
	for key, value := range extra {
		summary[key] = value
	}
	return &tokenCreateAudit{event: AuditEvent{
		Action:        "auth.token.create",
		TargetType:    "api_token",
		TargetLabel:   displayName,
		ChangeSummary: summary,
	}}
}

func (a *tokenCreateAudit) setCreated(id int, name, prefix string) {
	if a == nil {
		return
	}
	if id > 0 {
		a.event.TargetID = strconv.Itoa(id)
	}
	if normalizedName := strings.TrimSpace(name); normalizedName != "" {
		a.event.TargetLabel = normalizedName
		a.event.ChangeSummary["name"] = normalizedName
	}
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		a.event.ChangeSummary["prefix"] = prefix
	}
}

func (a *tokenCreateAudit) finish(ctx context.Context, s *Store, err error) {
	if a == nil || s == nil {
		return
	}
	if err != nil {
		a.event.Outcome = AuditOutcomeFailure
		a.event.Err = err
	} else {
		a.event.Outcome = AuditOutcomeSuccess
	}
	s.emitAudit(ctx, a.event)
}

// auditSinkState is guarded because RegisterRoutes installs the sink at startup
// while concurrent test/CLI callers may already hold the store.
type auditSinkState struct {
	mu   sync.RWMutex
	sink AuditSink
}

func (s *Store) SetAuditSink(sink AuditSink) {
	if s == nil {
		return
	}
	s.auditSink.mu.Lock()
	s.auditSink.sink = sink
	s.auditSink.mu.Unlock()
}

// emitAudit reports one mutation to the configured sink. Audit failure never
// reverts or masks the business result: it is logged without the error text
// (which could echo a credential) and the mutation stands, as documented.
func (s *Store) emitAudit(ctx context.Context, event AuditEvent) {
	if s == nil || auditSuppressed(ctx) {
		return
	}
	s.auditSink.mu.RLock()
	sink := s.auditSink.sink
	s.auditSink.mu.RUnlock()
	if sink == nil {
		return
	}
	event.Action = strings.TrimSpace(event.Action)
	if event.Action == "" {
		return
	}
	if event.Outcome == "" {
		event.Outcome = AuditOutcomeSuccess
	}
	if err := sink.RecordAudit(ctx, event); err != nil {
		slog.Warn("record auth operation audit failed", "action", event.Action, "outcome", event.Outcome)
	}
}
