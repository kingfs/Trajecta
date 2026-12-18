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

// ListReadOptions wires the four list read models to one store and display
// location. The location anchors the day-based windows and calendar buckets;
// a nil location falls back to UTC like the Monitor's default.
type ListReadOptions struct {
	Store    *store.Store
	Location *time.Location
}

// ListReadService is the read port behind GET /api/traces, /api/sessions,
// GET /api/channels and GET /api/models. Each method performs the request
// parsing the legacy Monitor handler did and then calls the P-16a read model,
// so the transport stays a thin HTTP layer.
type ListReadService struct {
	store    *store.Store
	location *time.Location
}

// NewListReadService builds the list read model with the given dependencies.
func NewListReadService(opts ListReadOptions) *ListReadService {
	loc := opts.Location
	if loc == nil {
		loc = time.UTC
	}
	return &ListReadService{store: opts.Store, location: loc}
}

// TraceList answers GET /api/traces. values carries the filters and the
// optional P-14 keyset cursor; page/page_size are the offset fallback.
func (s *ListReadService) TraceList(ctx context.Context, values url.Values, page, pageSize int) (TraceListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return TraceListLegacyResponse{}, ErrStoreNotConfigured
	}
	filter := ParseListFilter(values, s.location)
	return LoadTraceListLegacy(ctx, s.store, page, pageSize, filter, values.Get("cursor"))
}

// SessionList answers GET /api/sessions, including the session-only project
// facet.
func (s *ListReadService) SessionList(ctx context.Context, values url.Values, page, pageSize int) (SessionListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return SessionListLegacyResponse{}, ErrStoreNotConfigured
	}
	filter := ParseSessionListFilter(values, s.location)
	return LoadSessionListLegacy(ctx, s.store, page, pageSize, filter)
}

// ChannelList answers the GET side of /api/channels.
func (s *ListReadService) ChannelList(ctx context.Context, window string) (ChannelListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return ChannelListLegacyResponse{}, ErrStoreNotConfigured
	}
	return LoadChannelListLegacy(ctx, s.store, window, s.location)
}

// ModelList answers GET /api/models. window uses the Monitor vocabulary and q
// filters by model or display name.
func (s *ListReadService) ModelList(ctx context.Context, window, q string) (ModelListLegacyResponse, error) {
	if s == nil || s.store == nil {
		return ModelListLegacyResponse{}, ErrStoreNotConfigured
	}
	return LoadModelListLegacy(ctx, s.store, window, q, s.location)
}
