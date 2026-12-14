// The XIR structure endpoint: the static logical shape of the Exchange IR
// (pkg/xir/schema) behind the Monitor's 质量 → XIR 结构 tab. It serves metadata
// only — no traffic, no store reads — so any signed-in role can render the
// map. The detection-plugin overlay (which nodes an enabled plugin observes)
// comes from the existing admin-only /api/detector-plugins catalog; a non-admin
// reader still gets the structure and the hook-point vocabulary.

package monitor

import (
	"net/http"

	"github.com/kingfs/Trajecta/pkg/xir/schema"
)

// xirStructureAPIHandler serves GET /api/xir/structure.
//
// The Monitor page that rendered this document was removed in favour of
// docs/XIR_STRUCTURE.md, but external scripts may still read the endpoint, so
// it keeps answering with the same JSON and advertises its retirement through
// the standard Deprecation/Sunset headers. The window follows the external
// contract rule: two releases and at least 30 days of usage counting.
func xirStructureAPIHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Sunset", "Wed, 30 Jun 2027 00:00:00 GMT")
		w.Header().Set("Link", `</docs/XIR_STRUCTURE.md>; rel="deprecation"`)
		writeJSON(w, http.StatusOK, schema.Build())
	}
}
