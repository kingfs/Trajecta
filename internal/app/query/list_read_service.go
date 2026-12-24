package query

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// ErrStoreNotConfigured mirrors the Monitor's message for a list route mounted
// without a store. The transport maps it to the established 500 payload.
var ErrStoreNotConfigured = errors.New("store not configured")

// ListReadOptions wires the four list read models to one store and a display
// location provider. The provider is read per request so the transport paths
// follow the Monitor's current zone (and stay in step with the legacy handlers)
// even when routes were registered before the zone was configured. A nil
// provider or a nil result falls back to UTC like the Monitor's default.
type ListReadOptions struct {
	Store    *store.Store
	Location func() *time.Location
}

// ListReadService is the read port behind GET /api/traces, /api/sessions,
// GET /api/channels and GET /api/models. Each method performs the request
// parsing the legacy Monitor handler did and then calls the P-16a read model,
// so the transport stays a thin HTTP layer.
type ListReadService struct {
	store    *store.Store
	location func() *time.Location
}

// NewListReadService builds the list read model with the given dependencies.
func NewListReadService(opts ListReadOptions) *ListReadService {
	loc := opts.Location
	if loc == nil {
		loc = func() *time.Location { return time.UTC }
	}
	return &ListReadService{store: opts.Store, location: loc}
}

// displayLocation resolves the zone for this request and keeps a nil result on
// the same UTC default the Monitor uses.
func (s *ListReadService) displayLocation() *time.Location {
	if s == nil || s.location == nil {
		return time.UTC
	}
	if loc := s.location(); loc != nil {
		return loc
	}
	return time.UTC
}

// TraceList answers GET /api/traces. values carries the filters and the
// optional P-14 keyset cursor; page/page_size are the offset fallback.
func (s *ListReadService) TraceList(ctx context.Context, values url.Values, page, pageSize int) (TraceListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return TraceListLegacyResponse{}, ErrStoreNotConfigured
	}
	filter := ParseListFilter(values, s.displayLocation())
	return LoadTraceListLegacy(ctx, s.store, page, pageSize, filter, values.Get("cursor"))
}

// SessionList answers GET /api/sessions, including the session-only project
// facet.
func (s *ListReadService) SessionList(ctx context.Context, values url.Values, page, pageSize int) (SessionListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return SessionListLegacyResponse{}, ErrStoreNotConfigured
	}
	filter := ParseSessionListFilter(values, s.displayLocation())
	return LoadSessionListLegacy(ctx, s.store, page, pageSize, filter)
}

// ChannelList answers the GET side of /api/channels.
func (s *ListReadService) ChannelList(ctx context.Context, window string, includeUsage bool) (ChannelListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return ChannelListLegacyResponse{}, ErrStoreNotConfigured
	}
	return LoadChannelListLegacy(ctx, s.store, window, includeUsage, s.displayLocation())
}

// ModelList answers GET /api/models. window uses the Monitor vocabulary and q
// filters by model or display name.
func (s *ListReadService) ModelList(ctx context.Context, window, q string) (ModelListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return ModelListLegacyResponse{}, ErrStoreNotConfigured
	}
	return LoadModelListLegacy(ctx, s.store, window, q, s.displayLocation())
}
