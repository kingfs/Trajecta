package monitor

import (
	"bytes"
	"errors"
	"fmt"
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

// TraceDetailJSON renders the legacy detail payload for the transitional v2
// transport. It exists only while the new DTO has not reached field parity
// (Task 1.16); remove it with TraceDetailLegacy.
func TraceDetailJSON(st *store.Store, rtr *router.Router, id string) ([]byte, error) {
	request, err := http.NewRequest(http.MethodGet, "/api/traces/"+id, nil)
	if err != nil {
		return nil, err
	}
	request.SetPathValue("id", id)
	writer := &captureResponseWriter{header: http.Header{}}
	TraceDetailLegacy(st, rtr)(writer, request)
	if writer.status != http.StatusOK {
		return nil, fmt.Errorf("legacy trace detail answered %d", writer.status)
	}
	return writer.body.Bytes(), nil
}

type captureResponseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *captureResponseWriter) Header() http.Header { return w.header }

func (w *captureResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(data)
}

func (w *captureResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

// TraceListLegacy exposes the pre-transport list handler for the transport's
// ?legacy=1 branch (Task 1.37). It reads the same store, so the two
// implementations cannot drift.
func TraceListLegacy(st *store.Store) http.HandlerFunc {
	return listAPIHandler(st)
}

// SessionListLegacy exposes the pre-transport session list for ?legacy=1.
func SessionListLegacy(st *store.Store) http.HandlerFunc {
	return sessionListAPIHandler(st)
}

// ModelListLegacy exposes the pre-transport model list for ?legacy=1.
func ModelListLegacy(st *store.Store) http.HandlerFunc {
	return modelListAPIHandler(st)
}

// ChannelListLegacy exposes the pre-transport channel list for ?legacy=1.
func ChannelListLegacy(st *store.Store) http.HandlerFunc {
	return channelListCreateAPIHandlerUncommitted(st, nil, nil)
}
