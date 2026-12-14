package monitor

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestOversizedManagementBodyIsRejected pins X-02 on a representative write
// endpoint: an authenticated client cannot make the process read an unbounded
// body before authentication or the size check.
func TestOversizedManagementBodyIsRejected(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	body := `{"channel_id":"alpha","model":"gpt-4o","padding":"` + strings.Repeat("a", 2<<20) + `"}`
	request := httptest.NewRequest(http.MethodPost, "/api/provider-model-detect", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", recorder.Code, recorder.Body.String())
	}
}
