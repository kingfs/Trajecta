package httpmonitor

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/kingfs/Trajecta/internal/app/query"
)

// ChannelListProvider is the app/query read port for GET /api/channels. Writes
// (POST/PATCH/DELETE) stay on the Monitor handler (Task 1.38).
type ChannelListProvider interface {
	ChannelList(ctx context.Context, window string) (query.ChannelListLegacyResponse, error)
}

// NewChannelListHandler serves GET /api/channels; ?legacy=1 reaches the old
// Monitor handler for one release.
func NewChannelListHandler(provider ChannelListProvider, legacy http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("legacy") == "1" && legacy != nil {
			legacy(w, r)
			return
		}
		payload, err := provider.ChannelList(r.Context(), r.URL.Query().Get("window"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "query error: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(payload)
	})
}
