package monitor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/secretmask"
)

type phase2AuditPathFixture struct {
	st        *store.Store
	vault     *secretmask.Vault
	entry     store.LogEntry
	baseline  string
	adminMux  *http.ServeMux
	viewerMux *http.ServeMux
	unauthMux *http.ServeMux
}

func newPhase2AuditPathFixture(t *testing.T) *phase2AuditPathFixture {
	t.Helper()
	st, entry := newPhase2TraceStore(t)
	mappingStore, err := st.OpenSecretMappingStore(filepath.Join(t.TempDir(), "phase2_secret_mask_mappings.db"))
	if err != nil {
		t.Fatalf("OpenSecretMappingStore() error = %v", err)
	}
	vault, err := secretmask.NewVaultWithStore(nil, mappingStore, 0)
	if err != nil {
		t.Fatalf("NewVaultWithStore() error = %v", err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	body := `{"messages":[{"role":"user","content":"use ` + monitorMappingTestKey + `"}]}`
	if _, events := vault.Mask([]byte(body)); len(events) != 1 {
		t.Fatalf("Mask() produced %d events, want 1", len(events))
	}
	// Mapping appends are buffered; flush before taking the baseline snapshot.
	if err := vault.FlushMappings(); err != nil {
		t.Fatalf("FlushMappings() error = %v", err)
	}
	if _, err := vault.AddSuppression("openai.project_key", monitorMappingTestKey, "seed-reason"); err != nil {
		t.Fatalf("AddSuppression() error = %v", err)
	}
	if err := st.SaveProjectAlias(store.ProjectAlias{
		AliasKey: "/app/alias", CanonicalKey: "/app/canonical", CanonicalRoot: "/app/canonical",
	}); err != nil {
		t.Fatalf("SaveProjectAlias() error = %v", err)
	}
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "primary", Name: "Primary", BaseURL: "http://127.0.0.1:1/v1",
		HeadersJSON: "{}", Enabled: true, ModelDiscovery: "list_models",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(primary) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("primary", []store.ChannelModelRecord{
		{Model: "m1", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels() error = %v", err)
	}

	f := &phase2AuditPathFixture{st: st, vault: vault, entry: entry}
	opts := RouteOptions{
		SecretMappings:     vault,
		SecretSuppressions: vault,
		ChannelService:     channel.NewService(st),
	}
	f.adminMux = muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, opts)
	f.viewerMux = muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()}, opts)
	f.unauthMux = muxWithPrincipal(t, st, rejectingTokenVerifier{}, opts)
	f.baseline = f.snapshot(t)
	return f
}

func (f *phase2AuditPathFixture) snapshot(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	channels, err := f.st.ListChannelConfigs()
	if err != nil {
		t.Fatalf("ListChannelConfigs() error = %v", err)
	}
	models, err := f.st.ListChannelModels("", false)
	if err != nil {
		t.Fatalf("ListChannelModels() error = %v", err)
	}
	aliases, err := f.st.ListProjectAliases()
	if err != nil {
		t.Fatalf("ListProjectAliases() error = %v", err)
	}
	mappings := make([]secretmask.MappingRow, 0, 4)
	if err := f.vault.ListMappings(true, func(row secretmask.MappingRow) error {
		mappings = append(mappings, row)
		return nil
	}); err != nil {
		t.Fatalf("ListMappings() error = %v", err)
	}
	suppressions := make([]secretmask.Suppression, 0, 4)
	if err := f.vault.ListSuppressions(true, func(row secretmask.Suppression) error {
		suppressions = append(suppressions, row)
		return nil
	}); err != nil {
		t.Fatalf("ListSuppressions() error = %v", err)
	}
	jobs, err := f.st.ListAnalysisJobs("", "", "", 100)
	if err != nil {
		t.Fatalf("ListAnalysisJobs() error = %v", err)
	}
	runs, err := f.st.ListAnalysisRuns("", "", "", 100)
	if err != nil {
		t.Fatalf("ListAnalysisRuns() error = %v", err)
	}
	findings, err := f.st.ListFindings(f.entry.ID, store.FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	queuedParse, err := f.st.CountParseJobs("queued", "")
	if err != nil {
		t.Fatalf("CountParseJobs(queued) error = %v", err)
	}
	runningParse, err := f.st.CountParseJobs("running", "")
	if err != nil {
		t.Fatalf("CountParseJobs(running) error = %v", err)
	}
	audits, err := f.st.ListOperationAudits(ctx, store.OperationAuditFilter{Limit: 200})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	entry, err := f.st.GetByRequestID("req_1")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	cassette, err := os.ReadFile(entry.LogPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", entry.LogPath, err)
	}
	info, err := os.Stat(entry.LogPath)
	if err != nil {
		t.Fatalf("Stat(%q) error = %v", entry.LogPath, err)
	}
	sum := sha256.Sum256(cassette)
	world := map[string]any{
		"channels":       channels,
		"models":         models,
		"aliases":        aliases,
		"mappings":       mappings,
		"suppressions":   suppressions,
		"analysis_jobs":  jobs,
		"analysis_runs":  runs,
		"findings":       findings,
		"queued_parse":   queuedParse,
		"running_parse":  runningParse,
		"audits":         audits,
		"entry":          entry,
		"cassette_hash":  hex.EncodeToString(sum[:]),
		"cassette_size":  len(cassette),
		"cassette_mtime": info.ModTime().UTC().Format(time.RFC3339Nano),
	}
	encoded, err := json.Marshal(world)
	if err != nil {
		t.Fatalf("json.Marshal(audit path world) error = %v", err)
	}
	return string(encoded)
}

func (f *phase2AuditPathFixture) assertUnchanged(t *testing.T, label string) {
	t.Helper()
	if after := f.snapshot(t); after != f.baseline {
		t.Fatalf("%s changed management state despite structural rejection", label)
	}
	if rows := listAllOperationAudits(t, f.st); len(rows) != 0 {
		t.Fatalf("%s wrote audit rows: %s", label, dumpOperationAudits(t, f.st))
	}
}

// Every #120b audited write prefix rejects structural path encoding (encoded
// slash, dot-segment collapse, empty segment, trailing slash, control/backslash)
// with 404 before routing/auth, writes no audit row and changes no state for
// admin, viewer and unauthenticated callers.
func TestOperationAuditRejectsNonCanonicalPhase2WritePaths(t *testing.T) {
	f := newPhase2AuditPathFixture(t)
	aliasQuery := url.QueryEscape("/app/alias")

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "secret mapping delete encoded dot collapse", method: http.MethodDelete, path: "/api/secret-mappings/1/x/%2e%2e"},
		{name: "secret mapping delete trailing slash", method: http.MethodDelete, path: "/api/secret-mappings/1/"},
		{name: "secret mapping delete encoded slash", method: http.MethodDelete, path: "/api/secret-mappings/1%2F2"},
		{name: "secret mapping delete control char", method: http.MethodDelete, path: "/api/secret-mappings/1%00x"},
		{name: "secret suppression create trailing slash", method: http.MethodPost, path: "/api/secret-suppressions/", body: `{"rule":"openai.project_key","real":"x"}`},
		{name: "secret suppression delete encoded dot collapse", method: http.MethodDelete, path: "/api/secret-suppressions/1/x/%2e%2e"},
		{name: "secret suppression delete backslash", method: http.MethodDelete, path: "/api/secret-suppressions/1%5Cx"},
		{name: "project alias save trailing slash", method: http.MethodPost, path: "/api/project-aliases/", body: `{"alias_key":"/app/a","canonical_key":"/app/b"}`},
		{name: "project alias save encoded dot collapse", method: http.MethodPost, path: "/api/project-aliases/x/%2e%2e", body: `{"alias_key":"/app/a","canonical_key":"/app/b"}`},
		{name: "project alias delete trailing slash", method: http.MethodDelete, path: "/api/project-aliases/?alias_key=" + aliasQuery},
		{name: "project alias delete encoded dot collapse", method: http.MethodDelete, path: "/api/project-aliases/x/%2e%2e?alias_key=" + aliasQuery},
		{name: "resource backfill trailing slash", method: http.MethodPost, path: "/api/resources/backfill/", body: `{}`},
		{name: "resource backfill encoded dot collapse", method: http.MethodPost, path: "/api/resources/backfill/x/%2e%2e", body: `{"window":"all"}`},
		{name: "project backfill trailing slash", method: http.MethodPost, path: "/api/projects/backfill/", body: `{}`},
		{name: "project backfill encoded dot collapse", method: http.MethodPost, path: "/api/projects/backfill/x/%2e%2e", body: `{"window":"all"}`},
		{name: "batch reanalyze trailing slash", method: http.MethodPost, path: "/api/analysis/batch/reanalyze/", body: `{"mode":"sync","reparse":true}`},
		{name: "batch reanalyze encoded dot collapse", method: http.MethodPost, path: "/api/analysis/batch/reanalyze/x/%2e%2e", body: `{"mode":"sync","reparse":true}`},
		{name: "trace reparse trailing slash", method: http.MethodPost, path: "/api/traces/" + f.entry.ID + "/reparse/", body: `{"mode":"sync"}`},
		{name: "trace reparse encoded dot collapse", method: http.MethodPost, path: "/api/traces/" + f.entry.ID + "/reparse/x/%2e%2e", body: `{"mode":"sync"}`},
		{name: "trace reparse encoded slash", method: http.MethodPost, path: "/api/traces/" + f.entry.ID + "%2Freparse", body: `{"mode":"sync"}`},
		{name: "trace reparse backslash id", method: http.MethodPost, path: "/api/traces/a%5Cb/reparse", body: `{"mode":"sync"}`},
		{name: "trace repair-usage trailing slash", method: http.MethodPost, path: "/api/traces/" + f.entry.ID + "/repair-usage/", body: `{"mode":"sync"}`},
		{name: "trace reanalyze trailing slash", method: http.MethodPost, path: "/api/traces/" + f.entry.ID + "/reanalyze/", body: `{}`},
		{name: "trace reanalyze encoded dot collapse", method: http.MethodPost, path: "/api/traces/" + f.entry.ID + "/reanalyze/x/%2e%2e", body: `{}`},
		{name: "session reanalyze trailing slash", method: http.MethodPost, path: "/api/sessions/sess-audit/reanalyze/", body: `{}`},
		{name: "session reanalyze encoded slash", method: http.MethodPost, path: "/api/sessions/sess-audit%2Freanalyze", body: `{}`},
		{name: "provider probe apply trailing slash", method: http.MethodPost, path: "/api/provider-probe/report/apply/", body: `{}`},
		{name: "provider probe apply encoded dot collapse", method: http.MethodPost, path: "/api/provider-probe/report/apply/x/%2e%2e", body: `{}`},
		{name: "provider model detect trailing slash", method: http.MethodPost, path: "/api/provider-model-detect/", body: `{}`},
		{name: "provider model detect encoded dot collapse", method: http.MethodPost, path: "/api/provider-model-detect/x/%2e%2e", body: `{}`},
	}

	principals := []struct {
		name   string
		mux    *http.ServeMux
		authed bool
	}{
		{name: "admin", mux: f.adminMux, authed: true},
		{name: "viewer", mux: f.viewerMux, authed: true},
		{name: "unauthenticated", mux: f.unauthMux},
	}
	for _, tc := range cases {
		tc := tc
		for _, principal := range principals {
			principal := principal
			t.Run(tc.name+"/"+principal.name, func(t *testing.T) {
				var req *http.Request
				if principal.authed {
					req = authedRequest(tc.method, tc.path, tc.body)
				} else {
					req = httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				}
				rr := httptest.NewRecorder()
				principal.mux.ServeHTTP(rr, req)
				if rr.Code != http.StatusNotFound {
					t.Fatalf("%s %s = %d, want 404; body=%s", tc.method, tc.path, rr.Code, rr.Body.String())
				}
				f.assertUnchanged(t, tc.method+" "+tc.path)
			})
		}
	}
}

// Harmless percent-encoding decodes to the same segment structure for the
// classifier and the handler: new audited writes proceed and record the decoded
// target, including an encoded sequence or static route word.
func TestOperationAuditAllowsHarmlessEncodedPhase2Writes(t *testing.T) {
	f := newPhase2AuditPathFixture(t)

	// Encoded sequence "1": DELETE /api/secret-mappings/%31 removes seq 1.
	rr := httptest.NewRecorder()
	f.adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/secret-mappings/%31", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE encoded secret mapping seq = %d, body=%s", rr.Code, rr.Body.String())
	}
	mappingRow := auditRowByActionOutcome(t, f.st, opaudit.ActionSecretMappingDelete, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, mappingRow, opaudit.ActionSecretMappingDelete, http.MethodDelete,
		"/api/secret-mappings/{seq}", "secret_mapping", "1", "", `{"deleted":true}`)

	// Encoded static route segment: POST /api/%70roject-aliases.
	rr = httptest.NewRecorder()
	f.adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/%70roject-aliases",
		`{"alias_key":"/app/encoded","canonical_key":"/app/canonical"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST encoded project alias path = %d, body=%s", rr.Code, rr.Body.String())
	}
	saveRow := auditRowByActionOutcome(t, f.st, opaudit.ActionProjectAliasSave, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, saveRow, opaudit.ActionProjectAliasSave, http.MethodPost,
		"/api/project-aliases", "project_alias", "/app/encoded", "/app/canonical",
		`{"alias_key":"/app/encoded","canonical_key":"/app/canonical"}`)

	// Encoded static action word: POST /api/traces/{id}/%72eparse.
	rr = httptest.NewRecorder()
	f.adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/traces/"+f.entry.ID+"/%72eparse", `{"mode":"sync"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST encoded trace reparse path = %d, body=%s", rr.Code, rr.Body.String())
	}
	reparseRow := auditRowByActionOutcome(t, f.st, opaudit.ActionTraceReparse, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, reparseRow, opaudit.ActionTraceReparse, http.MethodPost,
		"/api/traces/{trace_id}/reparse", "trace", f.entry.ID, "", `{"mode":"sync","scan":false}`)

	// Encoded static action word on session reanalyze: POST /api/sessions/sess-audit/%72eanalyze.
	rr = httptest.NewRecorder()
	f.adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/sessions/sess-audit/%72eanalyze", `{"mode":"async"}`))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("POST encoded session reanalyze path = %d, body=%s", rr.Code, rr.Body.String())
	}
	sessionRow := auditRowByActionOutcome(t, f.st, opaudit.ActionSessionReanalyze, opaudit.OutcomeSuccess)
	assertMonitorSuccessAudit(t, sessionRow, opaudit.ActionSessionReanalyze, http.MethodPost,
		"/api/sessions/{session_id}/reanalyze", "session", "sess-audit", "",
		`{"mode":"async","reparse":false,"scan":false}`)
}
