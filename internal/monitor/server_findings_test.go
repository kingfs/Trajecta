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
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// postFindingTriageForTest drives the write endpoint with an optional bearer
// token, so one test can cover the unauthenticated, non-admin and admin paths.
func postFindingTriageForTest(mux *http.ServeMux, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/findings/triage", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func decodeFindingTriageError(t *testing.T, rr *httptest.ResponseRecorder) findingTriageError {
	t.Helper()
	var payload findingTriageError
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode triage error: %v; body=%s", err, rr.Body.String())
	}
	return payload
}

// findingTriageFixture stores one trace with two findings that share their
// matched value, which is what the read groups into one fingerprint.
func findingTriageFixture(t *testing.T) (*store.Store, store.LogEntry, []observe.Finding) {
	t.Helper()
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logPath := filepath.Join(outputDir, "finding-triage.http")
	if err := os.WriteFile(logPath, []byte("payload"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = "req-finding-triage"
	header.Meta.Time = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	header.Meta.Model = "gpt-5.1"
	header.Meta.Provider = "openai_compatible"
	header.Meta.Operation = "responses"
	header.Meta.Endpoint = "/v1/responses"
	header.Meta.URL = "/v1/responses"
	header.Meta.Method = http.MethodPost
	header.Meta.StatusCode = http.StatusOK
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID("req-finding-triage")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	findings := []observe.Finding{
		{
			ID:              "finding-a",
			TraceID:         entry.ID,
			Category:        "credential_leak",
			Severity:        observe.SeverityHigh,
			Confidence:      0.9,
			Title:           "Credential: openai_api_key",
			EvidencePath:    "trace#" + entry.ID + "#node#node-a#path#$.input[1]",
			NodeID:          "node-a",
			Matched:         []byte("sk-live-0123456789abcdef"),
			Detector:        "credential",
			DetectorVersion: "0.2.0",
		},
		{
			ID:              "finding-b",
			TraceID:         entry.ID,
			Category:        "credential_leak",
			Severity:        observe.SeverityHigh,
			Confidence:      0.9,
			Title:           "Credential: openai_api_key",
			EvidencePath:    "trace#" + entry.ID + "#node#node-b#path#$.input[2]",
			NodeID:          "node-b",
			Matched:         []byte("sk-live-0123456789abcdef"),
			Detector:        "credential",
			DetectorVersion: "0.2.0",
		},
	}
	if err := st.SaveFindings(entry.ID, findings); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	return st, entry, findings
}

func listFindingsForTest(t *testing.T, mux *http.ServeMux, token string) findingListResponse {
	t.Helper()
	rr := systemTestRequest(mux, "/api/findings", token)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/findings = %d; body=%s", rr.Code, rr.Body.String())
	}
	var payload findingListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode findings: %v", err)
	}
	return payload
}

// The inbox write is admin-only while the read stays available to every
// signed-in role, and the read must carry an opaque fingerprint plus the stored
// decision.
func TestFindingTriageAPIAuthAndOverlay(t *testing.T) {
	st, entry, findings := findingTriageFixture(t)
	manager := testJWTManager(t, time.Hour)
	adminToken := systemTestToken(t, manager, 1, "admin", "admin")
	viewerToken := systemTestToken(t, manager, 2, "viewer", "viewer")
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st, RouteOptions{MonitorAuthVerifier: manager, MonitorJWT: manager})

	// The read is a normal findings list: two rows, one group fingerprint.
	before := listFindingsForTest(t, mux, viewerToken)
	if before.Total != 2 || len(before.Items) != 2 {
		t.Fatalf("before triage = %+v, want two findings", before)
	}
	fingerprint := before.Items[0].Fingerprint
	if fingerprint == "" {
		t.Fatal("GET /api/findings item has no fingerprint")
	}
	if before.Items[0].Fingerprint != before.Items[1].Fingerprint {
		t.Fatalf("fingerprints = %q and %q, want one group fingerprint for the same matched value",
			before.Items[0].Fingerprint, before.Items[1].Fingerprint)
	}
	if strings.Contains(fingerprint, "sk-live-0123456789abcdef") {
		t.Fatalf("fingerprint %q leaks the matched value", fingerprint)
	}
	if before.Items[0].Triage != nil {
		t.Fatalf("untouched finding carries triage %+v", before.Items[0].Triage)
	}

	if rr := postFindingTriageForTest(mux, "", `{"fingerprints":["`+fingerprint+`"],"status":"read"}`); rr.Code != http.StatusUnauthorized {
		t.Fatalf("POST without credentials = %d, want 401; body=%s", rr.Code, rr.Body.String())
	}
	if rr := postFindingTriageForTest(mux, viewerToken, `{"fingerprints":["`+fingerprint+`"],"status":"read"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("POST as viewer = %d, want 403; body=%s", rr.Code, rr.Body.String())
	}

	rr := postFindingTriageForTest(mux, adminToken, `{"fingerprints":["`+fingerprint+`"],"status":"read","note":"checked with the client"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST as admin = %d; body=%s", rr.Code, rr.Body.String())
	}
	var written findingTriageResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &written); err != nil {
		t.Fatalf("decode triage response: %v", err)
	}
	if written.Updated != 1 {
		t.Fatalf("updated = %d, want 1", written.Updated)
	}

	after := listFindingsForTest(t, mux, adminToken)
	for _, item := range after.Items {
		if item.Fingerprint != fingerprint {
			t.Fatalf("fingerprint changed after the write: %q, want %q", item.Fingerprint, fingerprint)
		}
		if item.Triage == nil || item.Triage.Status != "read" || item.Triage.Note != "checked with the client" {
			t.Fatalf("item %q triage = %+v", item.ID, item.Triage)
		}
		if item.Triage.UpdatedAt.IsZero() {
			t.Fatalf("item %q triage has no updated_at", item.ID)
		}
	}

	// The trace-scoped read groups the same way and must produce the same
	// fingerprint, so a decision made in the inbox is visible on the trace page.
	rr = systemTestRequest(mux, "/api/traces/"+entry.ID+"/findings", adminToken)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET trace findings = %d; body=%s", rr.Code, rr.Body.String())
	}
	var tracePayload findingListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &tracePayload); err != nil {
		t.Fatalf("decode trace findings: %v", err)
	}
	if len(tracePayload.Items) != 1 {
		t.Fatalf("trace findings = %d groups, want the same value folded into one", len(tracePayload.Items))
	}
	if got := tracePayload.Items[0]; got.Fingerprint != fingerprint || got.Triage == nil || got.Triage.Status != "read" {
		t.Fatalf("trace finding = fingerprint %q triage %+v, want %q and the inbox decision", got.Fingerprint, got.Triage, fingerprint)
	}

	// A reparse rewrites trace_findings from the cassette. The decision is keyed
	// by the fingerprint, not by those rows, so it must still be attached.
	if err := st.SaveFindings(entry.ID, findings); err != nil {
		t.Fatalf("SaveFindings(reparse) error = %v", err)
	}
	reparsed := listFindingsForTest(t, mux, adminToken)
	if len(reparsed.Items) != 2 {
		t.Fatalf("after reparse = %d findings, want 2", len(reparsed.Items))
	}
	for _, item := range reparsed.Items {
		if item.Fingerprint != fingerprint {
			t.Fatalf("fingerprint after reparse = %q, want %q", item.Fingerprint, fingerprint)
		}
		if item.Triage == nil || item.Triage.Status != "read" {
			t.Fatalf("triage lost across a reparse: %+v", item.Triage)
		}
	}

	// `open` clears the decision, which is what puts the group back in the
	// untriaged inbox; clearing twice is not an error.
	rr = postFindingTriageForTest(mux, adminToken, `{"fingerprints":["`+fingerprint+`"],"status":"open"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST open = %d; body=%s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &written); err != nil {
		t.Fatalf("decode open response: %v", err)
	}
	if written.Updated != 1 {
		t.Fatalf("open updated = %d, want 1", written.Updated)
	}
	for _, item := range listFindingsForTest(t, mux, adminToken).Items {
		if item.Triage != nil {
			t.Fatalf("triage still attached after open: %+v", item.Triage)
		}
	}
	rr = postFindingTriageForTest(mux, adminToken, `{"fingerprints":["`+fingerprint+`"],"status":"open"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("second POST open = %d; body=%s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &written); err != nil {
		t.Fatalf("decode second open response: %v", err)
	}
	if written.Updated != 0 {
		t.Fatalf("second open updated = %d, want 0", written.Updated)
	}
}

// A status-only write keeps the stored note; every rejected shape answers a
// machine code instead of a prose error.
func TestFindingTriageAPIValidation(t *testing.T) {
	st, _, _ := findingTriageFixture(t)
	manager := testJWTManager(t, time.Hour)
	adminToken := systemTestToken(t, manager, 1, "admin", "admin")
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st, RouteOptions{MonitorAuthVerifier: manager, MonitorJWT: manager})

	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"bad status", `{"fingerprints":["fp"],"status":"done"}`, http.StatusBadRequest, "invalid_status"},
		{"missing status", `{"fingerprints":["fp"]}`, http.StatusBadRequest, "invalid_status"},
		{"empty batch", `{"fingerprints":[],"status":"read"}`, http.StatusBadRequest, "empty_batch"},
		{"blank fingerprint", `{"fingerprints":["  "],"status":"read"}`, http.StatusBadRequest, "invalid_fingerprint"},
		{"long fingerprint", `{"fingerprints":["` + strings.Repeat("a", 129) + `"],"status":"read"}`, http.StatusBadRequest, "invalid_fingerprint"},
		{"malformed body", `{"fingerprints":`, http.StatusBadRequest, "invalid_body"},
		{"too many fingerprints", `{"fingerprints":[` + strings.TrimSuffix(strings.Repeat("\"fp\",", findingTriageBatchLimit+1), ",") + `],"status":"read"}`, http.StatusBadRequest, "batch_too_large"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := postFindingTriageForTest(mux, adminToken, tc.body)
			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d; body=%s", rr.Code, tc.status, rr.Body.String())
			}
			if got := decodeFindingTriageError(t, rr); got.Code != tc.code {
				t.Fatalf("code = %q, want %q (error %q)", got.Code, tc.code, got.Error)
			}
		})
	}

	// The note is kept by a status-only write and can be cleared explicitly.
	const fingerprint = "fp-note"
	if rr := postFindingTriageForTest(mux, adminToken, `{"fingerprints":["`+fingerprint+`"],"status":"read","note":"why"}`); rr.Code != http.StatusOK {
		t.Fatalf("write note = %d; body=%s", rr.Code, rr.Body.String())
	}
	if rr := postFindingTriageForTest(mux, adminToken, `{"fingerprints":["`+fingerprint+`"],"status":"ignored"}`); rr.Code != http.StatusOK {
		t.Fatalf("status-only write = %d; body=%s", rr.Code, rr.Body.String())
	}
	states, err := st.ListFindingTriage([]string{fingerprint})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if got := states[fingerprint]; got.Status != store.FindingTriageIgnored || got.Note != "why" {
		t.Fatalf("state = %+v, want the note kept", got)
	}
	if rr := postFindingTriageForTest(mux, adminToken, `{"fingerprints":["`+fingerprint+`"],"status":"read","note":""}`); rr.Code != http.StatusOK {
		t.Fatalf("clear note = %d; body=%s", rr.Code, rr.Body.String())
	}
	states, err = st.ListFindingTriage([]string{fingerprint})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if got := states[fingerprint]; got.Note != "" {
		t.Fatalf("note = %q after an explicit empty note, want it cleared", got.Note)
	}

	// GET is not a supported method on the write route.
	req := httptest.NewRequest(http.MethodGet, "/api/findings/triage", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/findings/triage = %d, want 405; body=%s", rr.Code, rr.Body.String())
	}
}
