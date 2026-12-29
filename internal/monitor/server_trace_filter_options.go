// server_trace_filter_options.go serves the filter menu of the traffic pages.
//
// The options come from the same client-visible, windowed rows the trace list
// reads, so choosing any option narrows the list to rows that actually exist in
// the selected window. The handler is registered behind monitorAuthRequired
// (any signed-in role) and accepts GET only.

package monitor

import (
	"errors"
	"net/http"

	"github.com/kingfs/Trajecta/internal/app/query"
)

// traceFilterOptionsAPIHandler answers GET /api/traces/filter-options. The
// window parameter uses the traffic list vocabulary; omitted means all time
// (the same default as GET /api/traces) and is reported back as "all".
func traceFilterOptionsAPIHandler(reads *query.ListReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if reads == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		options, err := reads.TraceFilterOptions(r.Context(), r.URL.Query().Get("window"))
		if err != nil {
			if errors.Is(err, query.ErrStoreNotConfigured) {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "filter options error: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, options)
	}
}
