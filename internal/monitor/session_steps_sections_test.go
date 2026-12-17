package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestSessionStepsSections(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	recorded := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "steps.http")
	writeGoldenCassette(t, path, "req-steps", recorded, 200, `{"ok":true}`)
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, goldenTraceHeader("req-steps", recorded, 200, len(`{"ok":true}`)), store.GroupingInfo{
		SessionID:     "sess-steps",
		SessionSource: "header",
	})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID() error = %v", err)
	}
	// Remove the cassette: the numbers pass must not depend on it, and the
	// content pass must still answer instead of failing.
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove cassette: %v", err)
	}

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)
	type view struct {
		Window struct {
			Returned        int  `json:"returned"`
			ContentPending  int  `json:"content_pending"`
			ContentDeferred bool `json:"content_deferred"`
		} `json:"window"`
		Turns []any `json:"turns"`
	}
	check := func(t *testing.T, path string, wantDeferred bool) {
		t.Helper()
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200 (body: %s)", path, recorder.Code, recorder.Body.String())
		}
		var got view
		if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if got.Window.ContentDeferred != wantDeferred {
			t.Fatalf("GET %s content_deferred = %v, want %v (body: %s)", path, got.Window.ContentDeferred, wantDeferred, recorder.Body.String())
		}
		if wantDeferred {
			if len(got.Turns) != 0 {
				t.Fatalf("GET %s carried %d turns in numbers mode", path, len(got.Turns))
			}
			if got.Window.ContentPending != got.Window.Returned {
				t.Fatalf("GET %s content_pending = %d, want %d (every returned step deferred)", path, got.Window.ContentPending, got.Window.Returned)
			}
		}
	}

	basePaths := []string{
		"/api/sessions/sess-steps/steps",
		"/api/traces/" + traceID + "/session-steps",
	}
	for _, base := range basePaths {
		t.Run(base, func(t *testing.T) {
			check(t, base, true)
			check(t, base+"?section=numbers", true)
			check(t, base+"?section=content", false)
			// An unknown section must be rejected, not silently treated as one
			// of the two passes.
			invalid := httptest.NewRecorder()
			mux.ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, base+"?section=bogus", nil))
			if invalid.Code != http.StatusBadRequest {
				t.Fatalf("GET %s?section=bogus status = %d, want 400 (body: %s)", base, invalid.Code, invalid.Body.String())
			}
			var failure struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(invalid.Body.Bytes(), &failure); err != nil {
				t.Fatalf("decode invalid-section response: %v", err)
			}
			if !strings.Contains(failure.Error, "section") {
				t.Fatalf("invalid-section error = %q, want it to name the section parameter", failure.Error)
			}
		})
	}
}
