package httpmonitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kingfs/Trajecta/internal/app/query"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// TraceListProvider is the read port for GET /api/traces. The app/query
// implementation returns the legacy JSON shape during the transition (Task
// 1.37); tests use a fake.
type TraceListProvider interface {
	TraceList(ctx context.Context, values url.Values, page, pageSize int) (query.TraceListLegacyResponse, error)
}

// NewTraceListHandler serves GET /api/traces. legacy, when non-nil, handles
// ?legacy=1 so the pre-transport implementation stays reachable for one release.
func NewTraceListHandler(provider TraceListProvider, legacy http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("legacy") == "1" && legacy != nil {
			legacy(w, r)
			return
		}
		page := parseIntQuery(r.URL.Query().Get("page"), 1)
		if page < 1 {
			page = 1
		}
		pageSize := parseIntQuery(r.URL.Query().Get("page_size"), defaultPageSize)
		if pageSize < 1 {
			pageSize = defaultPageSize
		}
		if pageSize > maxPageSize {
			pageSize = maxPageSize
		}
		payload, err := provider.TraceList(r.Context(), r.URL.Query(), page, pageSize)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "query error: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(payload)
	})
}

func parseIntQuery(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}
