package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func int64Ptr(v int64) *int64 { return &v }

// TestTracePayloadsExposePhaseTimingsAndTransform pins the Monitor half of the
// evidence contract: the two additive prelude objects are surfaced through the
// existing detail and raw payloads, with the field names the frontend consumes.
func TestTracePayloadsExposePhaseTimingsAndTransform(t *testing.T) {
	t.Parallel()

	outputDir := t.TempDir()
	content := buildRecordFixtureWithStatusHeadersAndMutator(t, "/v1/chat/completions", false, "200 OK", nil,
		`{"model":"gpt-5-2026-01-01","messages":[{"role":"user","content":"hi"}]}`,
		`{"choices":[{"message":{"content":"done"}}]}`,
		func(header *recordfile.RecordHeader) {
			header.Meta.PhaseTimings = &recordfile.PhaseTimings{
				QueueMs:     int64Ptr(3),
				RouteMs:     int64Ptr(1),
				UpstreamMs:  int64Ptr(208),
				FirstByteMs: int64Ptr(212),
				StreamMs:    int64Ptr(0),
			}
			header.Meta.Transform = &recordfile.TransformLedger{
				Alias:                 &recordfile.TransformAlias{From: "gpt-5", To: "gpt-5-2026-01-01"},
				Protocol:              &recordfile.TransformProtocol{From: "/v1/messages", To: "chat_completions"},
				Mask:                  &recordfile.TransformMask{Count: 2, Rules: []string{"openai.project_key", "dsn.password"}},
				StreamOptionsInjected: true,
				ClientBytes:           1024,
				WireBytes:             1089,
				WireSHA256:            "deadbeef",
			}
		})
	writeTraceFixture(t, outputDir, "trace.http", content)

	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	if err := st.Sync(); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	itemsPage, err := st.ListRoutingPage(1, 10, store.ListFilter{})
	if err != nil {
		t.Fatalf("ListRoutingPage() error = %v", err)
	}
	if len(itemsPage.Items) == 0 {
		t.Fatal("no indexed trace")
	}
	traceID := itemsPage.Items[0].ID

	handler := traceAPIHandlerWithSuppression(st, nil, nil)
	for _, suffix := range []string{"", "/raw"} {
		req := httptest.NewRequest(http.MethodGet, "/api/traces/"+traceID+suffix, nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", suffix, rr.Code)
		}

		var payload struct {
			Header recordHeaderView `json:"header"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s json.Unmarshal() error = %v", suffix, err)
		}
		meta, ok := payload.Header.Meta.(map[string]interface{})
		if !ok {
			t.Fatalf("%s meta = %T, want a JSON object", suffix, payload.Header.Meta)
		}

		phase, ok := meta["phase_timings"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s phase_timings = %#v", suffix, meta["phase_timings"])
		}
		if phase["queue_ms"] != float64(3) || phase["route_ms"] != float64(1) ||
			phase["upstream_ms"] != float64(208) || phase["first_byte_ms"] != float64(212) ||
			phase["stream_ms"] != float64(0) {
			t.Fatalf("%s phase_timings = %#v", suffix, phase)
		}

		transform, ok := meta["transform"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s transform = %#v", suffix, meta["transform"])
		}
		alias, ok := transform["alias"].(map[string]interface{})
		if !ok || alias["from"] != "gpt-5" || alias["to"] != "gpt-5-2026-01-01" {
			t.Fatalf("%s transform.alias = %#v", suffix, transform["alias"])
		}
		protocol, ok := transform["protocol"].(map[string]interface{})
		if !ok || protocol["from"] != "/v1/messages" || protocol["to"] != "chat_completions" {
			t.Fatalf("%s transform.protocol = %#v", suffix, transform["protocol"])
		}
		mask, ok := transform["mask"].(map[string]interface{})
		if !ok || mask["count"] != float64(2) {
			t.Fatalf("%s transform.mask = %#v", suffix, transform["mask"])
		}
		rules, ok := mask["rules"].([]interface{})
		if !ok || len(rules) != 2 || rules[0] != "openai.project_key" || rules[1] != "dsn.password" {
			t.Fatalf("%s transform.mask.rules = %#v", suffix, mask["rules"])
		}
		if transform["stream_options_injected"] != true {
			t.Fatalf("%s stream_options_injected = %#v", suffix, transform["stream_options_injected"])
		}
		if transform["client_bytes"] != float64(1024) || transform["wire_bytes"] != float64(1089) {
			t.Fatalf("%s byte counts = %#v", suffix, transform)
		}
		if transform["wire_sha256"] != "deadbeef" {
			t.Fatalf("%s wire_sha256 = %#v", suffix, transform["wire_sha256"])
		}
	}
}

// TestTracePayloadsOmitUnmeasuredEvidence pins the degradation rule: a cassette
// recorded before the evidence objects existed surfaces neither key, rather than
// zero-filled objects.
func TestTracePayloadsOmitUnmeasuredEvidence(t *testing.T) {
	t.Parallel()

	outputDir := t.TempDir()
	content := buildRecordFixture(t, "/v1/chat/completions", false,
		`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`,
		`{"choices":[{"message":{"content":"done"}}]}`)
	writeTraceFixture(t, outputDir, "trace.http", content)

	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	if err := st.Sync(); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	itemsPage, err := st.ListRoutingPage(1, 10, store.ListFilter{})
	if err != nil {
		t.Fatalf("ListRoutingPage() error = %v", err)
	}
	if len(itemsPage.Items) == 0 {
		t.Fatal("no indexed trace")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/traces/"+itemsPage.Items[0].ID, nil)
	rr := httptest.NewRecorder()
	traceAPIHandlerWithSuppression(st, nil, nil).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}

	var payload struct {
		Header recordHeaderView `json:"header"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	meta, ok := payload.Header.Meta.(map[string]interface{})
	if !ok {
		t.Fatalf("meta = %T, want a JSON object", payload.Header.Meta)
	}
	if _, ok := meta["phase_timings"]; ok {
		t.Fatalf("phase_timings = %#v, want the key omitted", meta["phase_timings"])
	}
	if _, ok := meta["transform"]; ok {
		t.Fatalf("transform = %#v, want the key omitted", meta["transform"])
	}
}
