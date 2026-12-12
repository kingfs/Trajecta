// Package httpmonitor is the thin HTTP layer over internal/app/query. It owns
// routing, authentication hand-off and JSON serialization; it must not import
// database/sql, the store, or the file system.
package httpmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/kingfs/Trajecta/internal/app/dto"
)

// TraceDetailProvider is the narrow port the transport needs. cmd/server wires
// the app/query implementation; tests use a fake.
type TraceDetailProvider interface {
	TraceDetail(ctx context.Context, id string) (dto.TraceDetail, error)
}

// NewTraceDetailHandler serves GET /api/traces/{id}. legacy, when non-nil,
// handles ?legacy=1 so the previous implementation stays reachable for one
// release.
func NewTraceDetailHandler(provider TraceDetailProvider, legacy http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("legacy") == "1" && legacy != nil {
			legacy(w, r)
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))
		if id == "" {
			writeError(w, http.StatusNotFound, "trace not found")
			return
		}
		detail, err := provider.TraceDetail(r.Context(), id)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				writeError(w, http.StatusNotFound, "trace not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to load trace")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(detail)
	})
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
