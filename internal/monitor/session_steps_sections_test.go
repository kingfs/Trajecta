package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestStepsSections(t *testing.T) {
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
	_ = traceID
	// Remove the cassette: the content pass must degrade to numbers, not 500.
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove cassette: %v", err)
	}

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	numbers := httptest.NewRecorder()
	mux.ServeHTTP(numbers, httptest.NewRequest(http.MethodGet, "/api/sessions/sess-steps/steps", nil))
	if numbers.Code != http.StatusOK {
		t.Fatalf("numbers status = %d, want 200 (body: %s)", numbers.Code, numbers.Body.String())
	}
	var numbersView struct {
		Window struct {
			ContentPending  int  `json:"content_pending"`
			ContentDeferred bool `json:"content_deferred"`
		} `json:"window"`
		Turns []any `json:"turns"`
	}
	if err := json.Unmarshal(numbers.Body.Bytes(), &numbersView); err != nil {
		t.Fatalf("decode numbers: %v", err)
	}
	if !numbersView.Window.ContentDeferred {
		t.Fatalf("default response is not numbers-only: %s", numbers.Body.String())
	}
	if len(numbersView.Turns) != 0 {
		t.Fatalf("numbers response carried %d turns", len(numbersView.Turns))
	}

	content := httptest.NewRecorder()
	mux.ServeHTTP(content, httptest.NewRequest(http.MethodGet, "/api/sessions/sess-steps/steps?section=content", nil))
	if content.Code != http.StatusOK {
		t.Fatalf("content status = %d, want 200 (body: %s)", content.Code, content.Body.String())
	}
	var contentView struct {
		Window struct {
			ContentDeferred bool `json:"content_deferred"`
		} `json:"window"`
	}
	if err := json.Unmarshal(content.Body.Bytes(), &contentView); err != nil {
		t.Fatalf("decode content: %v", err)
	}
	if contentView.Window.ContentDeferred {
		t.Fatalf("section=content response still deferred: %s", content.Body.String())
	}
}
