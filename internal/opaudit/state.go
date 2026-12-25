package opaudit

import (
	"context"
	"sync"
)

type requestStateKey struct{}

type requestMetaKey struct{}

// WithRequestMeta attaches request metadata to ctx for entry points that do
// not run through the Monitor middleware (notably MCP). Tool handlers read it
// to stamp request_id, method, route, client ip and user agent on audit rows.
func WithRequestMeta(ctx context.Context, meta Meta) context.Context {
	return context.WithValue(ctx, requestMetaKey{}, meta)
}

// RequestMetaFromContext returns request metadata attached by an outer
// transport middleware, if any.
func RequestMetaFromContext(ctx context.Context) (Meta, bool) {
	if ctx == nil {
		return Meta{}, false
	}
	meta, ok := ctx.Value(requestMetaKey{}).(Meta)
	return meta, ok
}

// RequestState is the mutable per-request audit state shared by the Monitor
// middleware, the auth middleware, and handlers. It is created by the
// middleware before the inner mux runs and read after the response returns.
type RequestState struct {
	mu      sync.Mutex
	meta    Meta
	summary map[string]any
	handled bool
}

// WithRequestState attaches state to ctx.
func WithRequestState(ctx context.Context, state *RequestState) context.Context {
	return context.WithValue(ctx, requestStateKey{}, state)
}

// RequestStateFromContext returns the request-scoped audit state, or nil when
// the request did not go through the audit middleware.
func RequestStateFromContext(ctx context.Context) *RequestState {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(requestStateKey{}).(*RequestState)
	return state
}

// NewRequestState builds request state from the middleware's initial metadata.
func NewRequestState(meta Meta) *RequestState {
	return &RequestState{meta: meta}
}

// Meta returns a snapshot of the request metadata.
func (s *RequestState) Meta() Meta {
	if s == nil {
		return Meta{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta
}

// Snapshot returns a copy of the metadata, a copy of the change summary and
// whether an explicit audit row was already recorded for this request.
func (s *RequestState) Snapshot() (Meta, map[string]any, bool) {
	if s == nil {
		return Meta{}, nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta := s.meta
	summary := cloneSummary(s.summary)
	return meta, summary, s.handled
}

// SetActor records the authenticated principal once auth has verified the
// request. The outer middleware can then attribute 401/403 responses and
// handler-created audit rows to the right actor.
func (s *RequestState) SetActor(userID int, username, role string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.meta.ActorUserID = userID
	s.meta.ActorUsername = username
	s.meta.ActorRole = role
	s.mu.Unlock()
}

// SetActorToken records an API-token actor when the verifier exposes one. It
// keeps only the numeric id and display prefix, never a raw token or hash.
func (s *RequestState) SetActorToken(tokenID int, prefix string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.meta.ActorTokenID = tokenID
	s.meta.ActorTokenPrefix = truncateText(prefix, 32)
	s.mu.Unlock()
}

// SetTarget overrides the route-derived target for a handler that knows the
// created/updated resource id from the request body or response.
func (s *RequestState) SetTarget(targetType, targetID, targetLabel string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if targetType != "" {
		s.meta.TargetType = targetType
	}
	if targetID != "" {
		s.meta.TargetID = targetID
	}
	if targetLabel != "" {
		s.meta.TargetLabel = targetLabel
	}
	s.mu.Unlock()
}

// ClearChangeSummary drops any pending change summary from the request state.
// It is used when a transaction rolls back or rejects after a handler staged a
// success summary, so the middleware fallback failure row cannot carry
// uncommitted values.
func (s *RequestState) ClearChangeSummary() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.summary = nil
	s.mu.Unlock()
}

// ClearChangeSummary drops the pending change summary on the request state
// found in ctx, if any.
func ClearChangeSummary(ctx context.Context) {
	if state := RequestStateFromContext(ctx); state != nil {
		state.ClearChangeSummary()
	}
}

// SetChangeSummary merges safe summary fields into the request state; the
// Recorder applies the whitelist before persistence.
func (s *RequestState) SetChangeSummary(summary map[string]any) {
	if s == nil || len(summary) == 0 {
		return
	}
	s.mu.Lock()
	if s.summary == nil {
		s.summary = make(map[string]any, len(summary))
	}
	for key, value := range summary {
		s.summary[key] = value
	}
	s.mu.Unlock()
}

// MarkHandled records that an explicit audit row (success or failure) was
// written for this request, so the middleware does not add a second generic
// row.
func (s *RequestState) MarkHandled() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.handled = true
	s.mu.Unlock()
}

// SetActor updates the actor on the request state found in ctx, if any. It is
// the bridge used by monitorAuthRequired without coupling auth to opaudit.
func SetActor(ctx context.Context, userID int, username, role string) {
	if state := RequestStateFromContext(ctx); state != nil {
		state.SetActor(userID, username, role)
	}
}

// SetTarget overrides target fields on the request state found in ctx.
func SetTarget(ctx context.Context, targetType, targetID, targetLabel string) {
	if state := RequestStateFromContext(ctx); state != nil {
		state.SetTarget(targetType, targetID, targetLabel)
	}
}

// SetChangeSummary merges safe change-summary fields into the request state.
func SetChangeSummary(ctx context.Context, summary map[string]any) {
	if state := RequestStateFromContext(ctx); state != nil {
		state.SetChangeSummary(summary)
	}
}

// MarkHandled marks the request's explicit audit row as written.
func MarkHandled(ctx context.Context) {
	if state := RequestStateFromContext(ctx); state != nil {
		state.MarkHandled()
	}
}

func cloneSummary(summary map[string]any) map[string]any {
	if len(summary) == 0 {
		return nil
	}
	out := make(map[string]any, len(summary))
	for key, value := range summary {
		out[key] = value
	}
	return out
}
