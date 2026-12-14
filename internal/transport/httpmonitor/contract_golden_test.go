package httpmonitor_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/transport/httpmonitor"
)

// TestContractGolden pins the transport surface to the same contract as the
// legacy handler: the v2 response must contain every legacy field (extra keys
// allowed), and ?legacy=1 must still answer the legacy payload.
func TestContractGolden(t *testing.T) {
	st, dir := openDiffStore(t)
	traceID := addTrace(t, st, dir, 0)

	legacyRaw, err := monitor.TraceDetailJSON(st, nil, traceID)
	if err != nil {
		t.Fatalf("legacy detail: %v", err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(legacyRaw, &legacy); err != nil {
		t.Fatalf("decode legacy: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /api/traces/{id}", httpmonitor.NewTraceDetailHandler(
		testProvider{st: st}, monitor.TraceDetailLegacy(st, nil),
	))
	request := func(query string) map[string]any {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/"+traceID+query, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", query, recorder.Code, recorder.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s decode: %v", query, err)
		}
		return body
	}

	v2 := request("")
	if result := compareJSON(t, legacy, v2); len(result.Missing) > 0 || len(result.TypeChanged) > 0 {
		t.Fatalf("v2 lost fields: missing=%v type_changed=%v", result.Missing, result.TypeChanged)
	}

	fallback := request("?legacy=1")
	if result := compareJSON(t, legacy, fallback); len(result.Missing) > 0 || len(result.TypeChanged) > 0 {
		t.Fatalf("legacy fallback lost fields: missing=%v type_changed=%v", result.Missing, result.TypeChanged)
	}
}
