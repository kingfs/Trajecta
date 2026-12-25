package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func assertMonitorSuccessAudit(t *testing.T, row store.OperationAuditRecord, action, method, route, targetType, targetID, targetLabel, summaryJSON string) {
	t.Helper()
	if row.Action != action || row.Outcome != opaudit.OutcomeSuccess || row.Source != opaudit.SourceMonitor {
		t.Fatalf("%s success row action/outcome/source = %+v", action, row)
	}
	if row.HTTPMethod != method || row.RoutePattern != route {
		t.Fatalf("%s success row method/route = %s %s, want %s %s", action, row.HTTPMethod, row.RoutePattern, method, route)
	}
	if row.TargetType != targetType || row.TargetID != targetID || row.TargetLabel != targetLabel {
		t.Fatalf("%s success row target = %s/%q/%q, want %s/%q/%q", action, row.TargetType, row.TargetID, row.TargetLabel, targetType, targetID, targetLabel)
	}
	if row.ActorUsername != "admin" || row.ActorRole != auth.RoleAdmin || row.ActorUserID != 1 || row.RequestID == "" {
		t.Fatalf("%s success row actor/request = %+v", action, row)
	}
	if row.ChangeSummaryJSON != summaryJSON {
		t.Fatalf("%s success summary = %s, want %s", action, row.ChangeSummaryJSON, summaryJSON)
	}
}

func auditRowByActionOutcome(t *testing.T, st *store.Store, action, outcome string) store.OperationAuditRecord {
	t.Helper()
	for _, row := range operationAuditsByAction(t, st, action) {
		if row.Outcome == outcome {
			return row
		}
	}
	t.Fatalf("no %s row with outcome %s; rows=%s", action, outcome, dumpOperationAudits(t, st))
	return store.OperationAuditRecord{}
}

func newPhase2TraceStore(t *testing.T) (*store.Store, store.LogEntry) {
	t.Helper()
	outputDir := t.TempDir()
	content := buildRecordFixtureWithStatusHeadersAndMutator(t, "/v1/responses", false, "200 OK", nil,
		`{"model":"gpt-5.1","input":"hello"}`,
		`{"id":"resp_1","object":"response","status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
		func(header *recordfile.RecordHeader) {
			header.Meta.Provider = "openai_compatible"
			header.Meta.Operation = "responses"
			header.Meta.Endpoint = "/v1/responses"
			header.Meta.Model = "gpt-5.1"
		})
	writeTraceFixture(t, outputDir, "phase2-reanalysis.http", content)
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	syncStore(t, st)
	entry, err := st.GetByRequestID("req_1")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return st, entry
}

func newPhase2BackfillStore(t *testing.T) *store.Store {
	t.Helper()
	outputDir := t.TempDir()
	content := buildRecordFixture(t, "/v1/responses", false, `{"model":"gpt-5.1","input":"hello"}`, `{"output_text":"done"}`)
	writeTraceFixture(t, outputDir, "phase2-backfill.http", content)
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	syncStore(t, st)
	// Sync queues a fresh parse job; clear it so the backfill endpoints see the
	// trace as a candidate and their queued counts are deterministic.
	if _, err := st.EntClient().ExecContext(context.Background(), `DELETE FROM parse_jobs`); err != nil {
		t.Fatalf("clear parse jobs: %v", err)
	}
	return st
}

// Secret mapping deletion and suppression create/delete audit the operated
// row/id and rule only: the real value, stand-in and operator reason never
// reach operation_audit_logs.
func TestOperationAuditRecordsSecretMappingAndSuppressionWrites(t *testing.T) {
	st, vault := newTestSecretMappingVault(t)

	body := `{"messages":[{"role":"user","content":"use ` + monitorMappingTestKey + `"}]}`
	_, events := vault.Mask([]byte(body))
	if len(events) != 1 {
		t.Fatalf("Mask() produced %d events, want 1", len(events))
	}
	fake := string(events[0].StandIn)
	reason := "audit-reason-should-not-persist"
	adminMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{
		SecretMappings:     vault,
		SecretSuppressions: vault,
	})

	// POST /api/secret-suppressions -> secret_suppression.create.
	createBody := `{"rule":"openai.project_key","real":"` + monitorMappingTestKey + `","reason":"` + reason + `"}`
	rr := httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/secret-suppressions", createBody))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/secret-suppressions = %d, body=%s", rr.Code, rr.Body.String())
	}
	var created secretSuppressionView
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created suppression: %v", err)
	}
	createdID := strconv.FormatUint(created.ID, 10)
	createRow := auditRowByActionOutcome(t, st, opaudit.ActionSecretSuppressionCreate, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, createRow, opaudit.ActionSecretSuppressionCreate, http.MethodPost,
		"/api/secret-suppressions", "secret_suppression", createdID, "openai.project_key",
		`{"created":true,"rule":"openai.project_key"}`)

	// DELETE /api/secret-mappings/1 -> secret_mapping.delete.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/secret-mappings/1", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/secret-mappings/1 = %d, body=%s", rr.Code, rr.Body.String())
	}
	mappingRow := auditRowByActionOutcome(t, st, opaudit.ActionSecretMappingDelete, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, mappingRow, opaudit.ActionSecretMappingDelete, http.MethodDelete,
		"/api/secret-mappings/{seq}", "secret_mapping", "1", "", `{"deleted":true}`)

	// DELETE /api/secret-suppressions/{id} -> secret_suppression.delete.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/secret-suppressions/"+createdID, ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE suppression = %d, body=%s", rr.Code, rr.Body.String())
	}
	deleteRow := auditRowByActionOutcome(t, st, opaudit.ActionSecretSuppressionDelete, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, deleteRow, opaudit.ActionSecretSuppressionDelete, http.MethodDelete,
		"/api/secret-suppressions/{id}", "secret_suppression", createdID, "openai.project_key", `{"deleted":true}`)

	// Missing mapping: 404 failure row keeps the normalized sequence target.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/secret-mappings/1", ""))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("second DELETE mapping = %d, want 404", rr.Code)
	}
	mappingFailure := auditRowByActionOutcome(t, st, opaudit.ActionSecretMappingDelete, opaudit.OutcomeFailure)
	if mappingFailure.ErrorCode != "not_found" || mappingFailure.TargetType != "secret_mapping" ||
		mappingFailure.TargetID != "1" || mappingFailure.ChangeSummaryJSON != `{}` ||
		mappingFailure.RoutePattern != "/api/secret-mappings/{seq}" {
		t.Fatalf("mapping delete failure row = %+v", mappingFailure)
	}

	// Invalid suppression rule: 400 failure row, body values not persisted.
	sentinelReal := "SENTINEL-REAL-VALUE-NOT-STORED"
	sentinelReason := "SENTINEL-REASON-NOT-STORED"
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/secret-suppressions",
		`{"rule":"not.a.rule","real":"`+sentinelReal+`","reason":"`+sentinelReason+`"}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid suppression = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	createFailure := auditRowByActionOutcome(t, st, opaudit.ActionSecretSuppressionCreate, opaudit.OutcomeFailure)
	if createFailure.ErrorCode != "validation_failed" || createFailure.TargetType != "secret_suppression" ||
		createFailure.ChangeSummaryJSON != `{}` || createFailure.RoutePattern != "/api/secret-suppressions" {
		t.Fatalf("suppression create failure row = %+v", createFailure)
	}

	// Missing suppression: 404 failure row.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/secret-suppressions/999", ""))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing suppression = %d, want 404", rr.Code)
	}
	suppressionDeleteFailure := auditRowByActionOutcome(t, st, opaudit.ActionSecretSuppressionDelete, opaudit.OutcomeFailure)
	if suppressionDeleteFailure.ErrorCode != "not_found" || suppressionDeleteFailure.TargetType != "secret_suppression" ||
		suppressionDeleteFailure.TargetID != "999" || suppressionDeleteFailure.ChangeSummaryJSON != `{}` {
		t.Fatalf("suppression delete failure row = %+v", suppressionDeleteFailure)
	}

	// Viewer attempt: denied row records the actor, never the submitted value.
	viewerMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()}, RouteOptions{
		SecretMappings:     vault,
		SecretSuppressions: vault,
	})
	viewerReal := "VIEWER-SENTINEL-REAL-NOT-STORED"
	viewerReason := "VIEWER-SENTINEL-REASON-NOT-STORED"
	rr = httptest.NewRecorder()
	viewerMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/secret-suppressions",
		`{"rule":"openai.project_key","real":"`+viewerReal+`","reason":"`+viewerReason+`"}`))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer POST suppression = %d, want 403", rr.Code)
	}
	viewerDenied := auditRowByActionOutcome(t, st, opaudit.ActionSecretSuppressionCreate, opaudit.OutcomeDenied)
	if viewerDenied.ErrorCode != "forbidden" || viewerDenied.ActorUsername != "viewer" ||
		viewerDenied.ActorRole != auth.RoleViewer || viewerDenied.TargetType != "secret_suppression" {
		t.Fatalf("viewer denied suppression row = %+v", viewerDenied)
	}

	raw := dumpOperationAudits(t, st)
	for _, secret := range []string{monitorMappingTestKey, fake, reason, sentinelReal, sentinelReason, viewerReal, viewerReason} {
		if secret != "" && strings.Contains(raw, secret) {
			t.Fatalf("operation audit rows leaked %q: %s", secret, raw)
		}
	}
}

// Project aliases record the alias/canonical key pair on the documented target
// and summary fields; the free-form note and raw query string never appear.
func TestOperationAuditRecordsProjectAliasWrites(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	adminMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})
	note := "operator-note-should-not-persist"

	rr := httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/project-aliases",
		`{"alias_key":" /app/alias ","canonical_key":"/app/canonical","note":"`+note+`"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/project-aliases = %d, body=%s", rr.Code, rr.Body.String())
	}
	saveRow := auditRowByActionOutcome(t, st, opaudit.ActionProjectAliasSave, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, saveRow, opaudit.ActionProjectAliasSave, http.MethodPost,
		"/api/project-aliases", "project_alias", "/app/alias", "/app/canonical",
		`{"alias_key":"/app/alias","canonical_key":"/app/canonical"}`)

	// DELETE addresses the alias through the documented query parameter; the
	// decoded alias_key becomes target_id and the pattern carries no query.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/project-aliases?alias_key="+url.QueryEscape("/app/alias"), ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE /api/project-aliases = %d, body=%s", rr.Code, rr.Body.String())
	}
	deleteRow := auditRowByActionOutcome(t, st, opaudit.ActionProjectAliasDelete, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, deleteRow, opaudit.ActionProjectAliasDelete, http.MethodDelete,
		"/api/project-aliases", "project_alias", "/app/alias", "", `{"deleted":true}`)
	if strings.Contains(deleteRow.RoutePattern, "?") || strings.Contains(deleteRow.ChangeSummaryJSON, "alias_key=") {
		t.Fatalf("project alias delete row stored raw query data: %+v", deleteRow)
	}

	// Self-merge is rejected 400: failure row keeps the attempted target but no
	// misleading success summary.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/project-aliases",
		`{"alias_key":"/app/self","canonical_key":"/app/self","note":"`+note+`"}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("self project alias = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	saveFailure := auditRowByActionOutcome(t, st, opaudit.ActionProjectAliasSave, opaudit.OutcomeFailure)
	if saveFailure.ErrorCode != "validation_failed" || saveFailure.TargetType != "project_alias" ||
		saveFailure.TargetID != "/app/self" || saveFailure.TargetLabel != "/app/self" ||
		saveFailure.ChangeSummaryJSON != `{}` {
		t.Fatalf("project alias save failure row = %+v", saveFailure)
	}

	// Missing query key is rejected 400 without inventing a target id.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/project-aliases", ""))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("DELETE /api/project-aliases without alias_key = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	deleteFailure := auditRowByActionOutcome(t, st, opaudit.ActionProjectAliasDelete, opaudit.OutcomeFailure)
	if deleteFailure.ErrorCode != "validation_failed" || deleteFailure.TargetType != "project_alias" ||
		deleteFailure.TargetID != "" || deleteFailure.TargetLabel != "" || deleteFailure.ChangeSummaryJSON != `{}` {
		t.Fatalf("project alias delete failure row = %+v", deleteFailure)
	}

	if raw := dumpOperationAudits(t, st); strings.Contains(raw, note) {
		t.Fatalf("project alias audit leaked the note: %s", raw)
	}
}

// Both backfill endpoints queue parse work and audit only the result counts and
// normalized window.
func TestOperationAuditRecordsBackfillWrites(t *testing.T) {
	t.Run("resources", func(t *testing.T) {
		st := newPhase2BackfillStore(t)
		mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/resources/backfill", `{"window":"all"}`))
		if rr.Code != http.StatusOK {
			t.Fatalf("POST /api/resources/backfill = %d, body=%s", rr.Code, rr.Body.String())
		}
		var resp resourceBackfillResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode resource backfill: %v", err)
		}
		if resp.Window != "all" || resp.Queued == 0 {
			t.Fatalf("resource backfill response = %+v, want queued traces", resp)
		}
		row := auditRowByActionOutcome(t, st, opaudit.ActionResourcesBackfill, opaudit.OutcomeSuccess)
		assertMonitorSuccessAudit(t, row, opaudit.ActionResourcesBackfill, http.MethodPost,
			"/api/resources/backfill", "backfill", "resources", "",
			fmt.Sprintf(`{"queued":%d,"window":"all"}`, resp.Queued))
	})

	t.Run("projects", func(t *testing.T) {
		st := newPhase2BackfillStore(t)
		mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/projects/backfill", `{"window":"all"}`))
		if rr.Code != http.StatusOK {
			t.Fatalf("POST /api/projects/backfill = %d, body=%s", rr.Code, rr.Body.String())
		}
		var resp projectBackfillResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode project backfill: %v", err)
		}
		if resp.Window != "all" || resp.Queued == 0 {
			t.Fatalf("project backfill response = %+v, want queued traces", resp)
		}
		row := auditRowByActionOutcome(t, st, opaudit.ActionProjectsBackfill, opaudit.OutcomeSuccess)
		assertMonitorSuccessAudit(t, row, opaudit.ActionProjectsBackfill, http.MethodPost,
			"/api/projects/backfill", "backfill", "projects", "",
			fmt.Sprintf(`{"queued":%d,"window":"all"}`, resp.Queued))
	})
}

// Trace reparse/repair-usage/reanalyze and session reanalyze audit the trace or
// session target with the resolved mode and the flags the endpoints accept.
func TestOperationAuditRecordsTraceAndSessionReanalysisWrites(t *testing.T) {
	st, entry := newPhase2TraceStore(t)
	adminMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})

	rr := httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/traces/"+entry.ID+"/reparse", `{"mode":"sync","scan":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST reparse = %d, body=%s", rr.Code, rr.Body.String())
	}
	reparseRow := auditRowByActionOutcome(t, st, opaudit.ActionTraceReparse, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, reparseRow, opaudit.ActionTraceReparse, http.MethodPost,
		"/api/traces/{trace_id}/reparse", "trace", entry.ID, "", `{"mode":"sync","scan":true}`)

	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/traces/"+entry.ID+"/repair-usage", `{"mode":"sync","rewrite_cassette":false}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST repair-usage = %d, body=%s", rr.Code, rr.Body.String())
	}
	repairRow := auditRowByActionOutcome(t, st, opaudit.ActionTraceRepairUsage, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, repairRow, opaudit.ActionTraceRepairUsage, http.MethodPost,
		"/api/traces/{trace_id}/repair-usage", "trace", entry.ID, "", `{"mode":"sync","rewrite_cassette":false}`)

	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/traces/"+entry.ID+"/reanalyze", `{"mode":"sync"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST trace reanalyze = %d, body=%s", rr.Code, rr.Body.String())
	}
	reanalyzeRow := auditRowByActionOutcome(t, st, opaudit.ActionTraceReanalyze, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, reanalyzeRow, opaudit.ActionTraceReanalyze, http.MethodPost,
		"/api/traces/{trace_id}/reanalyze", "trace", entry.ID, "",
		`{"mode":"sync","reparse":true,"scan":true}`)

	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/sessions/sess-audit/reanalyze",
		`{"mode":"async","reparse":true,"scan":false}`))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("POST session reanalyze = %d, body=%s", rr.Code, rr.Body.String())
	}
	sessionRow := auditRowByActionOutcome(t, st, opaudit.ActionSessionReanalyze, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, sessionRow, opaudit.ActionSessionReanalyze, http.MethodPost,
		"/api/sessions/{session_id}/reanalyze", "session", "sess-audit", "",
		`{"mode":"async","reparse":true,"scan":false}`)

	// rewrite_cassette in async mode is rejected before reanalysis: failure row
	// keeps the trace target and carries no success summary.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/traces/"+entry.ID+"/repair-usage",
		`{"mode":"async","rewrite_cassette":true}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("async rewrite-cassette repair = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	repairFailure := auditRowByActionOutcome(t, st, opaudit.ActionTraceRepairUsage, opaudit.OutcomeFailure)
	if repairFailure.ErrorCode != "validation_failed" || repairFailure.TargetType != "trace" ||
		repairFailure.TargetID != entry.ID || repairFailure.ChangeSummaryJSON != `{}` ||
		repairFailure.RoutePattern != "/api/traces/{trace_id}/repair-usage" {
		t.Fatalf("repair-usage failure row = %+v", repairFailure)
	}

	// Unauthenticated reparse is denied before the handler: one denied row.
	unauthMux := muxWithPrincipal(t, st, rejectingTokenVerifier{})
	rr = httptest.NewRecorder()
	unauthMux.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/traces/"+entry.ID+"/reparse", strings.NewReader(`{}`)))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated reparse = %d, want 401", rr.Code)
	}
	deniedRow := auditRowByActionOutcome(t, st, opaudit.ActionTraceReparse, opaudit.OutcomeDenied)
	if deniedRow.ErrorCode != "unauthorized" || deniedRow.ActorUsername != "" ||
		deniedRow.TargetType != "trace" || deniedRow.TargetID != entry.ID ||
		deniedRow.RoutePattern != "/api/traces/{trace_id}/reparse" {
		t.Fatalf("denied reparse row = %+v", deniedRow)
	}
}

// Batch reanalysis records the resolved mode and all accepted step flags, and a
// validation failure or viewer attempt is recorded without a success summary.
func TestOperationAuditRecordsBatchReanalyzeWrites(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	adminMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})

	rr := httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/analysis/batch/reanalyze",
		`{"mode":"sync","reparse":true,"scan":true,"repair_usage":false}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST batch sync = %d, body=%s", rr.Code, rr.Body.String())
	}
	syncRows := operationAuditsByAction(t, st, opaudit.ActionAnalysisBatchReanalyze)
	if len(syncRows) != 1 {
		t.Fatalf("sync batch rows = %d, want 1; rows=%s", len(syncRows), dumpOperationAudits(t, st))
	}
	assertMonitorSuccessAudit(t, syncRows[0], opaudit.ActionAnalysisBatchReanalyze, http.MethodPost,
		"/api/analysis/batch/reanalyze", "analysis", "batch", "",
		`{"mode":"sync","repair_usage":false,"reparse":true,"scan":true}`)

	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/analysis/batch/reanalyze",
		`{"mode":"async","repair_usage":true}`))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("POST batch async = %d, body=%s", rr.Code, rr.Body.String())
	}
	rows := operationAuditsByAction(t, st, opaudit.ActionAnalysisBatchReanalyze)
	if len(rows) != 2 {
		t.Fatalf("batch rows = %d, want 2; rows=%s", len(rows), dumpOperationAudits(t, st))
	}
	assertMonitorSuccessAudit(t, rows[0], opaudit.ActionAnalysisBatchReanalyze, http.MethodPost,
		"/api/analysis/batch/reanalyze", "analysis", "batch", "",
		`{"mode":"async","repair_usage":true,"reparse":false,"scan":false}`)

	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/analysis/batch/reanalyze",
		`{"mode":"bogus","reparse":true}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("POST batch invalid mode = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	failure := auditRowByActionOutcome(t, st, opaudit.ActionAnalysisBatchReanalyze, opaudit.OutcomeFailure)
	if failure.ErrorCode != "validation_failed" || failure.TargetType != "analysis" ||
		failure.TargetID != "batch" || failure.ChangeSummaryJSON != `{}` {
		t.Fatalf("batch failure row = %+v", failure)
	}

	viewerMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()})
	rr = httptest.NewRecorder()
	viewerMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/analysis/batch/reanalyze",
		`{"mode":"sync","reparse":true}`))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer batch reanalyze = %d, want 403", rr.Code)
	}
	denied := auditRowByActionOutcome(t, st, opaudit.ActionAnalysisBatchReanalyze, opaudit.OutcomeDenied)
	if denied.ErrorCode != "forbidden" || denied.ActorUsername != "viewer" ||
		denied.TargetType != "analysis" || denied.TargetID != "batch" {
		t.Fatalf("batch denied row = %+v", denied)
	}
}

// Routes intentionally outside the audit scope never produce rows, including
// read-only probes, the secret-mask test sandbox, background event/job
// maintenance, and literal extra path segments that are not a registered write
// route (no false success or failure row).
func TestOperationAuditDoesNotAuditExcludedAndUnknownPhase2Routes(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "analysis job cancel", method: http.MethodPost, path: "/api/analysis/jobs/1/cancel"},
		{name: "events read-all", method: http.MethodPost, path: "/api/events/read-all"},
		{name: "event read", method: http.MethodPost, path: "/api/events/1/read"},
		{name: "event resolve", method: http.MethodPost, path: "/api/events/1/resolve"},
		{name: "event ignore", method: http.MethodPost, path: "/api/events/1/ignore"},
		{name: "provider model test", method: http.MethodPost, path: "/api/provider-model-test", body: `{`},
		{name: "provider probe", method: http.MethodPost, path: "/api/provider-probe", body: `{`},
		{name: "provider probe report", method: http.MethodPost, path: "/api/provider-probe/report", body: `{`},
		{name: "detector secretmask sandbox", method: http.MethodPost, path: "/api/detector-plugins/secretmask/test", body: `{"body":"hello"}`},
		{name: "secret mapping extra segment", method: http.MethodPost, path: "/api/secret-mappings/1/extra"},
		{name: "secret mapping unsupported patch", method: http.MethodPatch, path: "/api/secret-mappings/1", body: `{}`},
		{name: "secret suppression unsupported put", method: http.MethodPut, path: "/api/secret-suppressions/1", body: `{}`},
		{name: "trace reparse extra segment", method: http.MethodPost, path: "/api/traces/missing-trace/reparse/extra", body: `{}`},
		{name: "trace retired scan", method: http.MethodPost, path: "/api/traces/missing-trace/scan", body: `{}`},
		{name: "session reanalyze extra segment", method: http.MethodPost, path: "/api/sessions/sess-extra/reanalyze/extra", body: `{}`},
		{name: "project alias extra segment", method: http.MethodPost, path: "/api/project-aliases/extra", body: `{}`},
		{name: "resource backfill extra segment", method: http.MethodPost, path: "/api/resources/backfill/extra", body: `{}`},
		{name: "project backfill extra segment", method: http.MethodPost, path: "/api/projects/backfill/extra", body: `{}`},
		{name: "batch reanalyze extra segment", method: http.MethodPost, path: "/api/analysis/batch/reanalyze/extra", body: `{}`},
		{name: "provider probe apply extra segment", method: http.MethodPost, path: "/api/provider-probe/report/apply/extra", body: `{}`},
		{name: "provider model detect extra segment", method: http.MethodPost, path: "/api/provider-model-detect/extra", body: `{}`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, authedRequest(tc.method, tc.path, tc.body))
			if rows := listAllOperationAudits(t, st); len(rows) != 0 {
				t.Fatalf("%s %s (%d) wrote excluded/unknown audit rows: %s", tc.method, tc.path, rr.Code, dumpOperationAudits(t, st))
			}
		})
	}
	if rows := listAllOperationAudits(t, st); len(rows) != 0 {
		t.Fatalf("excluded/unknown routes wrote audit rows: %s", dumpOperationAudits(t, st))
	}
}
