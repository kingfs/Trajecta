package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/auth"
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

// TestOversizedChannelModelPatchIsRejected covers the one request reader that
// used to bypass httpx with an unbounded io.ReadAll: the per-model PATCH still
// has to reject an oversized body with 413 before touching the store.
func TestOversizedChannelModelPatchIsRejected(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	body := `{"enabled":false,"padding":"` + strings.Repeat("a", 2<<20) + `"}`
	request := httptest.NewRequest(http.MethodPatch, "/api/channels/alpha/models/gpt-4o", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", recorder.Code, recorder.Body.String())
	}
}

// TestMalformedManagementBodyIsRejected pins the other half of the decode
// contract: invalid JSON and an absent body stay a 400 with the handler's JSON
// error envelope, the same shape the old json.NewDecoder path produced.
func TestMalformedManagementBodyIsRejected(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "invalid json", body: `{"channel_id":`},
		{name: "empty body", body: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/provider-model-detect", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", recorder.Code, recorder.Body.String())
			}
			if ct := recorder.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
				t.Fatalf("Content-Type = %q, want application/json", ct)
			}
			var payload map[string]string
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || payload["error"] == "" {
				t.Fatalf("body = %s, want a JSON error envelope", recorder.Body.String())
			}
		})
	}
}

// TestOptionalBackfillBodyStaysOptional pins the endpoints whose request body
// is optional: an absent body keeps its pre-migration success response instead
// of turning into a decoder error.
func TestOptionalBackfillBodyStaysOptional(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	for _, path := range []string{"/api/projects/backfill", "/api/resources/backfill"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// Every management write endpoint that decodes a JSON body must answer 413 for
// an oversized request, not only the two endpoints that were covered before.
func TestOversizedManagementWriteBodiesAre413(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	big := strings.Repeat("a", 2<<20)
	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "channel probe", method: http.MethodPost, path: "/api/channels/alpha/probe", body: `{"enable_discovered":false,"padding":"` + big + `"}`},
		{name: "network proxy", method: http.MethodPatch, path: "/api/settings/network-proxy", body: `{"http_proxy":"` + big + `"}`},
		{name: "rates alerts", method: http.MethodPatch, path: "/api/settings/rates-alerts", body: `{"severity":"` + big + `"}`},
		{name: "batch reanalyze", method: http.MethodPost, path: "/api/analysis/batch/reanalyze", body: `{"q":"` + big + `"}`},
		{name: "resource backfill", method: http.MethodPost, path: "/api/resources/backfill", body: `{"window":"` + big + `"}`},
		{name: "function executors", method: http.MethodPost, path: "/api/responses/function-executors", body: `{"timeout":"` + big + `"}`},
		{name: "detector sandbox", method: http.MethodPost, path: "/api/detector-plugins/secretmask/test", body: `{"body":"` + big + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413 (body: %s)", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// The authenticated auth write endpoints use the same bounded decoder, so an
// oversized password or token body is 413 as well.
func TestOversizedAuthWriteBodiesAre413(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = authStore.Close() })

	big := strings.Repeat("a", 2<<20)
	cases := []struct {
		name    string
		handler http.HandlerFunc
		body    string
	}{
		{name: "password", handler: authChangePasswordAPIHandler(authStore), body: `{"current_password":"x","new_password":"` + big + `"}`},
		{name: "token", handler: authTokensAPIHandler(authStore), body: `{"name":"` + big + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/auth/"+tc.name, strings.NewReader(tc.body))
			request = request.WithContext(auth.WithPrincipal(request.Context(), auth.Principal{
				UserID:   1,
				Username: "admin",
				Role:     auth.RoleAdmin,
			}))
			recorder := httptest.NewRecorder()
			tc.handler(recorder, request)
			if recorder.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413 (body: %s)", recorder.Code, recorder.Body.String())
			}
		})
	}
}
