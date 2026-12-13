package monitor

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTraceTrajectoryGoesAway(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	content := buildRecordFixture(t, "/v1/responses", false, `{"model":"gpt-5.1","input":"hello"}`, `{"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	writeTraceFixture(t, outputDir, "trace-trajectory.http", content)
	syncStore(t, st)
	entry, err := st.GetByRequestID("req_1")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/trajectory", nil)
	rr := httptest.NewRecorder()
	traceAPIHandlerWithSuppression(st, nil, nil).ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want tombstone 404; body=%s", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("Sunset") == "" || rr.Header().Get("Deprecation") != "true" {
		t.Fatalf("headers = %v, want Sunset + Deprecation", rr.Header())
	}
}
