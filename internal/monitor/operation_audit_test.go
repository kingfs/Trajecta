package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/store"
)

type staticPrincipalVerifier struct{ principal auth.Principal }

func (v staticPrincipalVerifier) VerifyToken(context.Context, string) (auth.Principal, bool, error) {
	return v.principal, true, nil
}

func adminTestPrincipal() auth.Principal {
	return auth.Principal{UserID: 1, Username: "admin", Role: auth.RoleAdmin, Scope: auth.ScopeAll}
}

func viewerTestPrincipal() auth.Principal {
	return auth.Principal{UserID: 2, Username: "viewer", Role: auth.RoleViewer, Scope: auth.ScopeAll}
}

func muxWithPrincipal(t *testing.T, st *store.Store, verifier auth.TokenVerifier, opts ...RouteOptions) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	var options RouteOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	options.MonitorAuthVerifier = verifier
	if options.AuthVerifier == nil {
		options.AuthVerifier = verifier
	}
	RegisterRoutes(mux, st, options)
	return mux
}

func authedRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-token")
	return req
}

func listAllOperationAudits(t *testing.T, st *store.Store) []store.OperationAuditRecord {
	t.Helper()
	page, err := st.ListOperationAudits(context.Background(), store.OperationAuditFilter{Limit: 200})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	return page.Items
}

func findOperationAudit(t *testing.T, st *store.Store, action string) store.OperationAuditRecord {
	t.Helper()
	for _, record := range listAllOperationAudits(t, st) {
		if record.Action == action {
			return record
		}
	}
	t.Fatalf("no operation audit row with action %q; rows=%s", action, dumpOperationAudits(t, st))
	return store.OperationAuditRecord{}
}

func dumpOperationAudits(t *testing.T, st *store.Store) string {
	t.Helper()
	encoded, _ := json.Marshal(listAllOperationAudits(t, st))
	return string(encoded)
}

func TestOperationAuditRecordsChannelAndModelWrites(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	mux := muxWithPrincipal(t, st, auth.AllowAnonymousForTest(), RouteOptions{Router: rtr, ChannelService: svc})

	// Create a channel with an API key and a declared model; the key must never
	// reach the audit row or its change summary.
	req := httptest.NewRequest(http.MethodPost, "/api/channels", strings.NewReader(`{
		"name":"Audit Custom","base_url":"https://audit.invalid/v1","api_key":"sk-audit-SECRET-should-not-persist",
		"api_type":"chat_completions","protocol_family":"openai_compatible","models":["audit-model"]
	}`))
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/channels = %d, body=%s", rr.Code, rr.Body.String())
	}
	requestID := rr.Header().Get("X-Request-Id")
	if requestID == "" {
		t.Fatal("response missing X-Request-Id header")
	}
	var created channelItem
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created channel: %v", err)
	}
	createAudit := findOperationAudit(t, st, "channel.create")
	if createAudit.TargetType != "channel" || createAudit.TargetID != created.ID || createAudit.TargetLabel != "Audit Custom" {
		t.Fatalf("channel.create target = %+v", createAudit)
	}
	if createAudit.Source != "monitor" || createAudit.Outcome != "success" || createAudit.ActorUsername != "anonymous-test" ||
		createAudit.ActorRole != "admin" || createAudit.ActorUserID != 1 {
		t.Fatalf("channel.create actor/source/outcome = %+v", createAudit)
	}
	if createAudit.HTTPMethod != "POST" || createAudit.RoutePattern != "/api/channels" || createAudit.RequestID != requestID {
		t.Fatalf("channel.create request facts = %+v (header request id %q)", createAudit, requestID)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(createAudit.ChangeSummaryJSON), &summary); err != nil {
		t.Fatalf("decode change summary: %v", err)
	}
	if summary["name"] != "Audit Custom" || summary["enabled"] != true {
		t.Fatalf("channel.create summary = %v", summary)
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, "sk-audit-SECRET-should-not-persist") || strings.Contains(raw, "api_key") {
		t.Fatalf("audit rows leaked the channel API key: %s", raw)
	}

	// Update: only safe changed fields are recorded.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPatch, "/api/channels/primary", strings.NewReader(`{"name":"Primary Renamed","enabled":false}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH /api/channels/primary = %d, body=%s", rr.Code, rr.Body.String())
	}
	updateAudit := findOperationAudit(t, st, "channel.update")
	if updateAudit.TargetID != "primary" || updateAudit.TargetLabel != "Primary Renamed" ||
		updateAudit.RoutePattern != "/api/channels/{channel_id}" {
		t.Fatalf("channel.update target/route = %+v", updateAudit)
	}
	if updateAudit.ChangeSummaryJSON != `{"enabled":false,"name":"Primary Renamed"}` {
		t.Fatalf("channel.update summary = %s", updateAudit.ChangeSummaryJSON)
	}

	// Model create/update/batch/delete are channel.model.* actions with the
	// channel_model target identity.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/channels/primary/models", strings.NewReader(`{"model":"three"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("create model = %d, body=%s", rr.Code, rr.Body.String())
	}
	modelCreate := findOperationAudit(t, st, "channel.model.create")
	if modelCreate.TargetType != "channel_model" || modelCreate.TargetID != "primary/three" || modelCreate.TargetLabel != "three" {
		t.Fatalf("channel.model.create = %+v", modelCreate)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPatch, "/api/channels/primary/models/one", strings.NewReader(`{"enabled":false}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("update model = %d, body=%s", rr.Code, rr.Body.String())
	}
	modelUpdate := findOperationAudit(t, st, "channel.model.update")
	if modelUpdate.TargetID != "primary/one" || modelUpdate.TargetLabel != "one" {
		t.Fatalf("channel.model.update = %+v", modelUpdate)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPatch, "/api/channels/primary/models/batch", strings.NewReader(`{"models":["one","two"],"enabled":true}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("batch models = %d, body=%s", rr.Code, rr.Body.String())
	}
	batchAudit := findOperationAudit(t, st, "channel.model.batch_update")
	if batchAudit.TargetType != "channel" || batchAudit.TargetID != "primary" ||
		!strings.Contains(batchAudit.ChangeSummaryJSON, `"models_enabled":["one","two"]`) {
		t.Fatalf("channel.model.batch_update = %+v", batchAudit)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, "/api/channels/primary/models/three", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("delete model = %d, body=%s", rr.Code, rr.Body.String())
	}
	modelDelete := findOperationAudit(t, st, "channel.model.delete")
	if modelDelete.TargetType != "channel_model" || modelDelete.TargetID != "primary/three" {
		t.Fatalf("channel.model.delete = %+v", modelDelete)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, "/api/channels/primary", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("delete channel = %d, body=%s", rr.Code, rr.Body.String())
	}
	channelDelete := findOperationAudit(t, st, "channel.delete")
	if channelDelete.TargetType != "channel" || channelDelete.TargetID != "primary" {
		t.Fatalf("channel.delete = %+v", channelDelete)
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, "sk-audit-SECRET-should-not-persist") {
		t.Fatalf("audit rows leaked the API key: %s", raw)
	}
}

func TestOperationAuditRecordsSettingsPluginsAndDetectors(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	t.Cleanup(func() { _ = netproxy.Configure(netproxy.DefaultSettings()) })
	mux := muxWithPrincipal(t, st, auth.AllowAnonymousForTest())

	cases := []struct {
		method string
		path   string
		body   string
		action string
	}{
		{http.MethodPatch, "/api/settings/routing", `{"responses_strategy":"native_only"}`, "settings.routing.update"},
		{http.MethodPatch, "/api/settings/network-proxy", `{"enabled":true,"http_proxy":"http://proxy-user:supersecret@127.0.0.1:8080","no_proxy":"localhost"}`, "settings.network_proxy.update"},
		{http.MethodPatch, "/api/settings/analysis-queue", `{"parse_batch_size":7}`, "settings.analysis_queue.update"},
		{http.MethodPost, "/api/settings/analysis-queue/reset-backfill", "", "settings.analysis_queue.reset_backfill"},
		{http.MethodPatch, "/api/settings/rates-alerts", `{"enabled":true,"max_rpm":10,"max_tpm":0,"severity":"warning"}`, "settings.rates_alerts.update"},
		{http.MethodPatch, "/api/plugins/alibaba", `{"enabled":true}`, "plugin.channel.toggle"},
		{http.MethodPatch, "/api/detector-plugins/" + detector.PluginIndicators, `{"enabled":true}`, "plugin.detector.update"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.action, func(t *testing.T) {
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if rr.Code != http.StatusOK {
				t.Fatalf("%s %s = %d, body=%s", tc.method, tc.path, rr.Code, rr.Body.String())
			}
			record := findOperationAudit(t, st, tc.action)
			if record.Outcome != "success" || record.Source != "monitor" || record.TargetType == "" {
				t.Fatalf("%s record = %+v", tc.action, record)
			}
		})
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, "supersecret") || strings.Contains(raw, "proxy-user") || strings.Contains(raw, "127.0.0.1:8080") {
		t.Fatalf("audit rows leaked the proxy URL or credentials: %s", raw)
	}
	networkAudit := findOperationAudit(t, st, "settings.network_proxy.update")
	if networkAudit.ChangeSummaryJSON != `{"enabled":true,"http_proxy_set":true,"https_proxy_set":false,"no_proxy_set":true,"proxy_configured":true}` {
		t.Fatalf("network proxy summary = %s", networkAudit.ChangeSummaryJSON)
	}
	pluginAudit := findOperationAudit(t, st, "plugin.channel.toggle")
	if pluginAudit.TargetType != "plugin" || pluginAudit.TargetID != "alibaba" || pluginAudit.TargetLabel == "" {
		t.Fatalf("plugin audit = %+v", pluginAudit)
	}
	detectorAudit := findOperationAudit(t, st, "plugin.detector.update")
	if detectorAudit.TargetType != "plugin" || detectorAudit.TargetID != detector.PluginIndicators {
		t.Fatalf("detector plugin audit = %+v", detectorAudit)
	}
}

func TestOperationAuditRecordsDeniedAndFailedAttempts(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Unauthenticated attempt: 401, actor unknown, outcome denied.
	unauthMux := muxWithPrincipal(t, st, rejectingTokenVerifier{})
	req := httptest.NewRequest(http.MethodPatch, "/api/settings/routing", strings.NewReader(`{"responses_strategy":"native_only"}`))
	rr := httptest.NewRecorder()
	unauthMux.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PATCH = %d, want 401", rr.Code)
	}
	unauthAudit := findOperationAudit(t, st, "settings.routing.update")
	if unauthAudit.Outcome != "denied" || unauthAudit.ErrorCode != "unauthorized" || unauthAudit.ActorUsername != "" {
		t.Fatalf("unauthenticated audit = %+v", unauthAudit)
	}

	// Authenticated non-admin attempt: 403, actor recorded, outcome denied.
	viewerMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()})
	rr = httptest.NewRecorder()
	viewerMux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/settings/routing", `{"responses_strategy":"native_only"}`))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer PATCH = %d, want 403; body=%s", rr.Code, rr.Body.String())
	}
	var denied store.OperationAuditRecord
	for _, record := range listAllOperationAudits(t, st) {
		if record.Outcome == "denied" && record.ActorUsername == "viewer" {
			denied = record
			break
		}
	}
	if denied.ID == "" || denied.ErrorCode != "forbidden" || denied.Action != "settings.routing.update" ||
		denied.TargetType != "settings" || denied.TargetID != "routing" || denied.ActorRole != "viewer" {
		t.Fatalf("viewer denied audit = %+v", denied)
	}

	// Validation failure: 400 from a config transaction, outcome failure.
	adminMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/settings/routing", `{"responses_strategy":"bogus"}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid routing PATCH = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	var validation store.OperationAuditRecord
	for _, record := range listAllOperationAudits(t, st) {
		if record.Outcome == "failure" && record.ActorUsername == "admin" {
			validation = record
			break
		}
	}
	if validation.ID == "" || validation.ErrorCode != "validation_failed" || validation.Action != "settings.routing.update" {
		t.Fatalf("validation failure audit = %+v (all=%s)", validation, dumpOperationAudits(t, st))
	}

	// Missing channel: 404 failure, target carried from the normalized path.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/channels/missing-channel", ""))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing channel = %d, want 404; body=%s", rr.Code, rr.Body.String())
	}
	var notFound store.OperationAuditRecord
	for _, record := range listAllOperationAudits(t, st) {
		if record.Action == "channel.delete" && record.Outcome == "failure" {
			notFound = record
			break
		}
	}
	if notFound.ID == "" || notFound.ErrorCode != "not_found" || notFound.TargetID != "missing-channel" ||
		notFound.RoutePattern != "/api/channels/{channel_id}" {
		t.Fatalf("not-found audit = %+v", notFound)
	}
}

func TestOperationAuditRecordsAuthTokenAndPasswordWrites(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	dbPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", dbPath, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = authStore.Close() })
	if _, err := authStore.CreateUserWithRole(context.Background(), "admin", "change-me-123", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{AuthStore: authStore})

	// Successful token creation: the audit row carries id/name/scope, never the token.
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/auth/tokens", `{"name":"agent","scope":"mcp","ttl":"1h"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/tokens = %d, body=%s", rr.Code, rr.Body.String())
	}
	var created createTokenResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create token response: %v", err)
	}
	if !strings.HasPrefix(created.Token, "sk-") {
		t.Fatalf("created token = %q, want sk- prefix", created.Token)
	}
	tokens, err := authStore.ListTokens(context.Background(), "admin")
	if err != nil || len(tokens) != 1 {
		t.Fatalf("ListTokens() = %v, err=%v", tokens, err)
	}
	createAudit := findOperationAudit(t, st, "auth.token.create")
	if createAudit.TargetType != "api_token" || createAudit.TargetID == "" || createAudit.TargetLabel != "agent" {
		t.Fatalf("auth.token.create = %+v", createAudit)
	}
	if createAudit.ActorUsername != "admin" || createAudit.RoutePattern != "/api/auth/tokens" ||
		createAudit.ChangeSummaryJSON != `{"name":"agent","scope":"mcp"}` {
		t.Fatalf("auth.token.create request/summary = %+v", createAudit)
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, created.Token) || strings.Contains(raw, "sk-") {
		t.Fatalf("auth audit leaked the token: %s", raw)
	}

	// Revoke and delete use distinct actions and token ids.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/auth/tokens/"+strconv.Itoa(tokens[0].ID), ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("revoke token = %d, body=%s", rr.Code, rr.Body.String())
	}
	revokeAudit := findOperationAudit(t, st, "auth.token.revoke")
	if revokeAudit.TargetID != strconv.Itoa(tokens[0].ID) || revokeAudit.Outcome != "success" {
		t.Fatalf("auth.token.revoke = %+v", revokeAudit)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/auth/tokens/"+strconv.Itoa(tokens[0].ID)+"?delete=true", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("delete token = %d, body=%s", rr.Code, rr.Body.String())
	}
	deleteAudit := findOperationAudit(t, st, "auth.token.delete")
	if deleteAudit.TargetID != strconv.Itoa(tokens[0].ID) || deleteAudit.Outcome != "success" {
		t.Fatalf("auth.token.delete = %+v", deleteAudit)
	}

	// Wrong current password is rejected before ResetPassword: middleware records
	// the denied attempt. The correct reset is audited by the auth sink.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/auth/password", `{"current_password":"wrong-password","new_password":"new-password-456"}`))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d, want 401; body=%s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/auth/password", `{"current_password":"change-me-123","new_password":"new-password-456"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("password reset = %d, body=%s", rr.Code, rr.Body.String())
	}
	var passwordSuccess, passwordDenied int
	var passwordAudit store.OperationAuditRecord
	for _, record := range listAllOperationAudits(t, st) {
		if record.Action != "auth.user.password.reset" {
			continue
		}
		if record.Outcome == "success" {
			passwordSuccess++
			passwordAudit = record
		} else if record.Outcome == "denied" {
			passwordDenied++
		}
	}
	if passwordSuccess != 1 || passwordDenied != 1 {
		t.Fatalf("password audit success=%d denied=%d, want 1/1; rows=%s", passwordSuccess, passwordDenied, dumpOperationAudits(t, st))
	}
	if passwordAudit.TargetType != "user" || passwordAudit.TargetID != "admin" ||
		passwordAudit.ChangeSummaryJSON != `{"password_reset":true}` {
		t.Fatalf("password success audit = %+v", passwordAudit)
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, "change-me-123") || strings.Contains(raw, "new-password-456") || strings.Contains(raw, "wrong-password") {
		t.Fatalf("audit rows leaked password material: %s", raw)
	}
}

func TestOperationAuditCommitsSuccessWithTransactionAndRecordsRollbackFailure(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	// Make the stored channel un-routable so the handler writes its buffered
	// response but router preparation fails before commit: the audit row inserted
	// inside the transaction must roll back with the business change.
	broken, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatal(err)
	}
	broken.BaseURL = "://invalid"
	if _, err := st.UpsertChannelConfig(broken); err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/primary", `{"name":"Should Roll Back"}`))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("invalid-router PATCH = %d, want 500; body=%s", rr.Code, rr.Body.String())
	}
	var successRows, failureRows int
	for _, record := range listAllOperationAudits(t, st) {
		if record.Action != "channel.update" {
			continue
		}
		switch record.Outcome {
		case "success":
			successRows++
		case "failure":
			failureRows++
			if record.ErrorCode != "internal_error" {
				t.Fatalf("rollback failure error_code = %q, want internal_error", record.ErrorCode)
			}
		}
	}
	if successRows != 0 || failureRows != 1 {
		t.Fatalf("channel.update audit success=%d failure=%d, want 0/1; rows=%s", successRows, failureRows, dumpOperationAudits(t, st))
	}
	saved, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name == "Should Roll Back" {
		t.Fatal("business change committed despite failed router preparation")
	}
}

func TestOperationAuditsAPIAdminOnlyFiltersAndKeyset(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	base := time.Date(2026, 12, 23, 11, 0, 0, 0, time.UTC)
	for i, record := range []store.OperationAuditRecord{
		{ID: "row-1", OccurredAt: base, Source: "cli", ActorUsername: "alice", Action: "auth.user.create", TargetType: "user", TargetID: "bob", Outcome: "success", ChangeSummaryJSON: `{"role":"viewer"}`},
		{ID: "row-2", OccurredAt: base.Add(time.Minute), Source: "monitor", ActorUserID: 7, ActorUsername: "carol", ActorRole: "admin", Action: "channel.update", TargetType: "channel", TargetID: "alpha", Outcome: "success", ErrorCode: "", ChangeSummaryJSON: `{"enabled":false}`},
		{ID: "row-3", OccurredAt: base.Add(2 * time.Minute), Source: "monitor", ActorUserID: 7, ActorUsername: "carol", ActorRole: "admin", Action: "channel.delete", TargetType: "channel", TargetID: "beta", Outcome: "denied", ErrorCode: "forbidden", ChangeSummaryJSON: `{}`},
	} {
		record := record
		if err := st.InsertOperationAudit(context.Background(), record); err != nil {
			t.Fatalf("insert row %d: %v", i, err)
		}
	}

	adminMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})
	rr := httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodGet, "/api/operation-audits?actor=carol&outcome=success&limit=1", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/operation-audits = %d, body=%s", rr.Code, rr.Body.String())
	}
	var page operationAuditListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode operation audits: %v", err)
	}
	if page.Total != 1 || page.Limit != 1 || len(page.Items) != 1 || page.HasMore {
		t.Fatalf("filtered page = %+v", page)
	}
	if page.Items[0].ID != "row-2" || page.Items[0].Action != "channel.update" || page.Items[0].ChangeSummary["enabled"] != false {
		t.Fatalf("filtered item = %+v", page.Items[0])
	}

	// Keyset paging across all rows: 2 then 1.
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodGet, "/api/operation-audits?limit=2", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("page 1 = %d, body=%s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || !page.HasMore || page.NextCursor == "" || page.Total != 3 {
		t.Fatalf("page 1 = %+v", page)
	}
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodGet, "/api/operation-audits?limit=2&cursor="+page.NextCursor, ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("page 2 = %d, body=%s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.HasMore || page.Items[0].ID != "row-1" {
		t.Fatalf("page 2 = %+v", page)
	}

	// Validation failures for closed vocab/args return 400.
	for _, query := range []string{"outcome=nope", "source=nope", "since=not-a-time", "cursor=not-base64", "limit=0", "since=2026-12-24T00:00:00Z&until=2026-12-23T00:00:00Z"} {
		rr = httptest.NewRecorder()
		adminMux.ServeHTTP(rr, authedRequest(http.MethodGet, "/api/operation-audits?"+query, ""))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("GET ?%s = %d, want 400; body=%s", query, rr.Code, rr.Body.String())
		}
	}
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/operation-audits", ""))
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/operation-audits = %d, want 405", rr.Code)
	}

	// Non-admin and unauthenticated callers cannot read evidence.
	viewerMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()})
	rr = httptest.NewRecorder()
	viewerMux.ServeHTTP(rr, authedRequest(http.MethodGet, "/api/operation-audits", ""))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer GET = %d, want 403", rr.Code)
	}
	unauthMux := muxWithPrincipal(t, st, rejectingTokenVerifier{})
	rr = httptest.NewRecorder()
	unauthMux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/operation-audits", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d, want 401", rr.Code)
	}
}
