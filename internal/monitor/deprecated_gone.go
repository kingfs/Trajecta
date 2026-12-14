package monitor

import (
	"net/http"
	"time"
)

// sunsetDate is the documented end of the two-release deprecation window for
// the endpoints retired in Batch K (tasks 3.47–3.49). After it the route answers
// 404 while still carrying the Sunset/Deprecation headers, so a script that
// calls it can tell "removed" from "typo".
var sunsetDate = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

// goneWithSunset answers 404 with the deprecation contract headers.
func goneWithSunset(message, doc string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Sunset", sunsetDate.Format(http.TimeFormat))
		if doc != "" {
			w.Header().Set("Link", "<"+doc+`>; rel="deprecation"; type="text/html"`)
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": message})
	}
}
