package monitor

import (
	"errors"
	"io/fs"
	"net/http"
	"os"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
)

// TraceDetailLegacy adapts the pre-transport detail handler for the
// `?legacy=1` fallback (Task 1.15). It calls the same loadTrace/handleTraceDetail
// pair the prefix dispatcher uses, so behaviour is identical by construction.
// Remove it one release after the v2 transport is the default.
func TraceDetailLegacy(st *store.Store, rtr *router.Router) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		entry, absPath, err := loadTrace(st, id)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "trace not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		handleTraceDetail(w, r, st, absPath, entry, rtr)
	}
}

// RequireMonitorAuth exposes the session/token guard so cmd/server can wrap a
// route it registers outside RegisterRoutes.
func RequireMonitorAuth(handler http.HandlerFunc, verifier auth.TokenVerifier) http.HandlerFunc {
	return monitorAuthRequired(handler, verifier)
}
