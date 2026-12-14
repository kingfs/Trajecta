package httpmonitor

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/kingfs/Trajecta/internal/app/query"
)

// ModelListProvider is the app/query read port for GET /api/models.
type ModelListProvider interface {
	ModelList(ctx context.Context, window, q string) (query.ModelListLegacyResponse, error)
}

// NewModelListHandler serves GET /api/models; ?legacy=1 reaches the old handler.
func NewModelListHandler(provider ModelListProvider, legacy http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("legacy") == "1" && legacy != nil {
			legacy(w, r)
			return
		}
		payload, err := provider.ModelList(r.Context(), r.URL.Query().Get("window"), r.URL.Query().Get("q"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "query error: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(payload)
	})
}
