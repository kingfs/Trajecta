package httpmonitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/kingfs/Trajecta/internal/app/query"
)

// SessionListProvider is the read port for GET /api/sessions.
type SessionListProvider interface {
	SessionList(ctx context.Context, values url.Values, page, pageSize int) (query.SessionListLegacyResponse, error)
}

// NewSessionListHandler serves GET /api/sessions; ?legacy=1 reaches the old
// Monitor handler for one release.
func NewSessionListHandler(provider SessionListProvider, legacy http.HandlerFunc) http.Handler {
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
		payload, err := provider.SessionList(r.Context(), r.URL.Query(), page, pageSize)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "query error: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(payload)
	})
}
