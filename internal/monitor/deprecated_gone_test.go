package monitor

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDeprecatedRoutesGone pins the Batch K contract: a retired route answers
// 404 and still carries Deprecation/Sunset/Link so a caller can tell removal
// from a bad URL.
func TestDeprecatedRoutesGone(t *testing.T) {
	for _, tc := range []struct{ path, doc string }{
		{"/api/resources", "docs/MONITOR_GUIDE.md"},
		{"/api/xir/structure", "docs/XIR_STRUCTURE.md"},
	} {
		rec := httptest.NewRecorder()
		goneWithSunset("removed", tc.doc).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", tc.path, rec.Code)
		}
		if got := rec.Header().Get("Deprecation"); got != "true" {
			t.Fatalf("%s Deprecation = %q", tc.path, got)
		}
		if rec.Header().Get("Sunset") == "" || rec.Header().Get("Link") == "" {
			t.Fatalf("%s is missing Sunset/Link headers", tc.path)
		}
	}
}
