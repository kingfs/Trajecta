package opaudit

import (
	"context"
	"errors"
	"strings"

	"github.com/kingfs/Trajecta/internal/auth"
)

// AuthSink adapts the auth store's audit hook to the operation-audit recorder.
//
// The auth store writes through its own database connection, so this adapter
// records the row after the auth write returns (success or failure). It cannot
// share a transaction with the auth mutation; the resulting non-atomic window
// is documented in docs/ARCHITECTURE.md. A request that carries Monitor
// middleware state contributes its request id, route pattern, client address
// and actor; a CLI invocation supplies the default CLI metadata instead.
type AuthSink struct {
	recorder    *Recorder
	defaultMeta Meta
	markHandled bool
}

// NewAuthSink builds the auth-store audit adapter. defaultMeta is used when the
// context carries no Monitor request state (the CLI path); monitoring requests
// override source/actor/request fields from their state. markHandled lets the
// Monitor middleware skip its generic duplicate row for the same request.
func NewAuthSink(recorder *Recorder, defaultMeta Meta) *AuthSink {
	return &AuthSink{recorder: recorder, defaultMeta: defaultMeta, markHandled: true}
}

// RecordAudit implements auth.AuditSink.
func (s *AuthSink) RecordAudit(ctx context.Context, event auth.AuditEvent) error {
	if s == nil || s.recorder == nil {
		return errors.New("operation audit: auth sink is not configured")
	}
	effective := s.defaultMeta
	state := RequestStateFromContext(ctx)
	if state != nil {
		if meta := state.Meta(); meta.Source != "" || meta.RequestID != "" || meta.HTTPMethod != "" || meta.RoutePattern != "" {
			effective = mergeMeta(meta, s.defaultMeta)
		}
	}
	outcome := event.Outcome
	if outcome == "" {
		if event.Err != nil {
			outcome = OutcomeFailure
		} else {
			outcome = OutcomeSuccess
		}
	}
	errorCode := ErrorCodeForAuthError(event.Err)
	entry := Entry{
		Source:           effective.Source,
		ActorUserID:      effective.ActorUserID,
		ActorUsername:    effective.ActorUsername,
		ActorRole:        effective.ActorRole,
		ActorTokenID:     effective.ActorTokenID,
		ActorTokenPrefix: effective.ActorTokenPrefix,
		Action:           event.Action,
		TargetType:       event.TargetType,
		TargetID:         event.TargetID,
		TargetLabel:      event.TargetLabel,
		Outcome:          outcome,
		ErrorCode:        errorCode,
		HTTPMethod:       effective.HTTPMethod,
		RoutePattern:     effective.RoutePattern,
		RequestID:        effective.RequestID,
		ClientIP:         effective.ClientIP,
		UserAgent:        effective.UserAgent,
		ChangeSummary:    event.ChangeSummary,
	}
	err := s.recorder.Record(ctx, entry)
	if state != nil && s.markHandled {
		// Mark handled even when the write failed: the handler already produced
		// its response, and a second generic row would not be better evidence
		// than the specific one that was attempted.
		state.MarkHandled()
	}
	return err
}

// mergeMeta overlays non-empty values from primary on top of fallback.
func mergeMeta(primary Meta, fallback Meta) Meta {
	out := fallback
	if strings.TrimSpace(primary.Source) != "" {
		out.Source = primary.Source
	}
	if strings.TrimSpace(primary.RequestID) != "" {
		out.RequestID = primary.RequestID
	}
	if strings.TrimSpace(primary.HTTPMethod) != "" {
		out.HTTPMethod = primary.HTTPMethod
	}
	if strings.TrimSpace(primary.RoutePattern) != "" {
		out.RoutePattern = primary.RoutePattern
	}
	if strings.TrimSpace(primary.ClientIP) != "" {
		out.ClientIP = primary.ClientIP
	}
	if strings.TrimSpace(primary.UserAgent) != "" {
		out.UserAgent = primary.UserAgent
	}
	if primary.ActorUserID != 0 {
		out.ActorUserID = primary.ActorUserID
	}
	if strings.TrimSpace(primary.ActorUsername) != "" {
		out.ActorUsername = primary.ActorUsername
	}
	if strings.TrimSpace(primary.ActorRole) != "" {
		out.ActorRole = primary.ActorRole
	}
	if primary.ActorTokenID != 0 {
		out.ActorTokenID = primary.ActorTokenID
	}
	if strings.TrimSpace(primary.ActorTokenPrefix) != "" {
		out.ActorTokenPrefix = primary.ActorTokenPrefix
	}
	return out
}
