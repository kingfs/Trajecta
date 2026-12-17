package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestHandleTraceXIRReturnsAuditProjection(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "unittest", "testdata", "non-stream.http"))
	if err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	writeTraceFixture(t, outputDir, "trace.http", raw)
	syncStore(t, st)
	page, err := st.ListRoutingPage(1, 10, store.ListFilter{})
	if err != nil {
		t.Fatalf("ListRoutingPage() error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("indexed traces = %d, want 1", len(page.Items))
	}
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/traces/"+page.Items[0].ID+"/xir", nil)
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	var payload struct {
		Protocol    string `json:"protocol"`
		Streaming   bool   `json:"streaming"`
		Observation struct {
			Model string `json:"model"`
		} `json:"observation"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Protocol != "chat_completions" || payload.Streaming {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.Observation.Model != "qwen3-max" {
		t.Fatalf("model = %q", payload.Observation.Model)
	}
}
