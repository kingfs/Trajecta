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
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/opaudit"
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

func operationAuditsByAction(t *testing.T, st *store.Store, action string) []store.OperationAuditRecord {
	t.Helper()
	var out []store.OperationAuditRecord
	for _, record := range listAllOperationAudits(t, st) {
		if record.Action == action {
			out = append(out, record)
		}
	}
	return out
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
		{http.MethodPatch, "/api/settings/analysis-queue", `{"parse_max_attempts":7}`, "settings.analysis_queue.update"},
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
	if queueAudit := findOperationAudit(t, st, "settings.analysis_queue.update"); queueAudit.ChangeSummaryJSON != `{"parse_max_attempts":7}` {
		t.Fatalf("analysis queue summary = %s, want only the retained field", queueAudit.ChangeSummaryJSON)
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
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/auth/tokens", `{"name":"agent","scope":"mcp","ttl":"1h","allowed_models":["gpt-4o"],"rpm_limit":60}`))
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
	var tokenSummary map[string]any
	if err := json.Unmarshal([]byte(createAudit.ChangeSummaryJSON), &tokenSummary); err != nil {
		t.Fatalf("decode auth.token.create summary: %v", err)
	}
	if createAudit.ActorUsername != "admin" || createAudit.RoutePattern != "/api/auth/tokens" ||
		tokenSummary["name"] != "agent" || tokenSummary["scope"] != "mcp" ||
		tokenSummary["prefix"] != created.Prefix || len(created.Prefix) != 12 ||
		tokenSummary["rpm_limit"] != float64(60) {
		t.Fatalf("auth.token.create request/summary = %+v", createAudit)
	}
	if models, ok := tokenSummary["allowed_models"].([]any); !ok || len(models) != 1 || models[0] != "gpt-4o" {
		t.Fatalf("auth.token.create allowed_models = %#v, want [gpt-4o]", tokenSummary["allowed_models"])
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, created.Token) {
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
		switch record.Outcome {
		case "success":
			passwordSuccess++
			passwordAudit = record
		case "denied":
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
	rr = httptest.NewRecorder()
	adminMux.ServeHTTP(rr, authedRequest(http.MethodHead, "/api/operation-audits", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("HEAD /api/operation-audits = %d, want 200", rr.Code)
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

func TestOperationAuditRecordsProviderPresetCreateAndUpdate(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels", `{
		"name":"Preset Audit","base_url":"https://preset-audit.invalid/v1",
		"api_key":"sk-preset-SECRET-should-not-persist",
		"api_type":"chat_completions","protocol_family":"openai_compatible"
	}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("create channel = %d, body=%s", rr.Code, rr.Body.String())
	}
	var created channelItem
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created channel: %v", err)
	}
	createAudit := findOperationAudit(t, st, "channel.create")
	var createSummary map[string]any
	if err := json.Unmarshal([]byte(createAudit.ChangeSummaryJSON), &createSummary); err != nil {
		t.Fatalf("decode channel.create summary: %v", err)
	}
	if _, ok := createSummary["provider_preset"]; ok {
		t.Fatalf("channel.create summary recorded an empty provider_preset: %v", createSummary)
	}

	// A create request that explicitly names a preset must keep provider_preset
	// in the whitelisted summary (the field the follow-up review reproduced).
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels", `{
		"name":"Preset With Value","base_url":"https://preset-value.invalid/v1",
		"api_key":"sk-preset-key-12345",
		"provider_preset":"openai",
		"api_type":"chat_completions","protocol_family":"openai_compatible"
	}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("create channel with provider_preset = %d, body=%s", rr.Code, rr.Body.String())
	}
	var presetCreate store.OperationAuditRecord
	for _, row := range operationAuditsByAction(t, st, "channel.create") {
		if row.TargetLabel == "Preset With Value" {
			presetCreate = row
			break
		}
	}
	if presetCreate.ID == "" {
		t.Fatalf("channel.create row for explicit provider_preset missing; rows=%s", dumpOperationAudits(t, st))
	}
	var presetCreateSummary map[string]any
	if err := json.Unmarshal([]byte(presetCreate.ChangeSummaryJSON), &presetCreateSummary); err != nil {
		t.Fatalf("decode explicit-preset create summary: %v", err)
	}
	if presetCreateSummary["provider_preset"] != "openai" {
		t.Fatalf("channel.create explicit provider_preset summary = %s, want provider_preset openai", presetCreate.ChangeSummaryJSON)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/"+created.ID, `{"provider_preset":"openai"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("update provider_preset = %d, body=%s", rr.Code, rr.Body.String())
	}
	updates := operationAuditsByAction(t, st, "channel.update")
	if len(updates) != 1 {
		t.Fatalf("channel.update rows = %d, want 1; rows=%s", len(updates), dumpOperationAudits(t, st))
	}
	updateAudit := updates[0]
	if updateAudit.ChangeSummaryJSON != `{"provider_preset":"openai"}` {
		t.Fatalf("channel.update summary = %s, want provider_preset preserved", updateAudit.ChangeSummaryJSON)
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, "sk-preset-key-12345") || strings.Contains(raw, "sk-dbuoio") {
		t.Fatalf("provider preset audit leaked the API key: %s", raw)
	}
}

func TestOperationAuditRecordsModelAliasAndChannelResetWrites(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/model-aliases", `{"alias":"audit-fast","target_model":"one","channel_id":"primary","enabled":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("create model alias = %d, body=%s", rr.Code, rr.Body.String())
	}
	var created modelAliasItem
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created model alias: %v", err)
	}
	createAudit := findOperationAudit(t, st, "model_alias.create")
	if createAudit.TargetType != "model_alias" || createAudit.TargetID != created.ID || createAudit.TargetLabel != "audit-fast" ||
		createAudit.TargetID == "" || createAudit.RoutePattern != "/api/model-aliases" || createAudit.Outcome != "success" {
		t.Fatalf("model_alias.create = %+v", createAudit)
	}
	if createAudit.ChangeSummaryJSON != `{"alias":"audit-fast","channel_id":"primary","created":true,"enabled":true,"target_model":"one"}` {
		t.Fatalf("model_alias.create summary = %s", createAudit.ChangeSummaryJSON)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/model-aliases/"+created.ID, `{"channel_id":"primary","enabled":false}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("update model alias = %d, body=%s", rr.Code, rr.Body.String())
	}
	updateAudit := findOperationAudit(t, st, "model_alias.update")
	if updateAudit.TargetID != created.ID || updateAudit.RoutePattern != "/api/model-aliases/{alias_id}" ||
		updateAudit.ChangeSummaryJSON != `{"enabled":false}` {
		t.Fatalf("model_alias.update = %+v", updateAudit)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/model-aliases/"+created.ID, ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("delete model alias = %d, body=%s", rr.Code, rr.Body.String())
	}
	deleteAudit := findOperationAudit(t, st, "model_alias.delete")
	if deleteAudit.TargetID != created.ID || deleteAudit.RoutePattern != "/api/model-aliases/{alias_id}" ||
		deleteAudit.ChangeSummaryJSON != `{"deleted":true}` {
		t.Fatalf("model_alias.delete = %+v", deleteAudit)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/settings/channels", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("reset channel marker = %d, body=%s", rr.Code, rr.Body.String())
	}
	resetAudit := findOperationAudit(t, st, "settings.channels.reset")
	if resetAudit.TargetType != "settings" || resetAudit.TargetID != "channels" ||
		resetAudit.RoutePattern != "/api/settings/channels" || resetAudit.Outcome != "success" {
		t.Fatalf("settings.channels.reset = %+v", resetAudit)
	}
	if resetAudit.ChangeSummaryJSON != `{}` {
		t.Fatalf("settings.channels.reset summary = %s, want empty object", resetAudit.ChangeSummaryJSON)
	}
	for _, action := range []string{"model_alias.create", "model_alias.update", "model_alias.delete", "settings.channels.reset"} {
		if rows := operationAuditsByAction(t, st, action); len(rows) != 1 {
			t.Fatalf("%s rows = %d, want exactly 1 success row; rows=%s", action, len(rows), dumpOperationAudits(t, st))
		}
	}
}

func TestOperationAuditRecordsChannelProbeAndRejectsExtraPath(t *testing.T) {
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
	}))
	defer upstreamServer.Close()

	st := channelProbeTestStore(t, upstreamServer.URL+"/v1", time.Now().UTC().Add(-time.Hour), []store.ChannelModelRecord{
		{Model: "gpt-5", Source: "manual", Enabled: true},
	})
	svc := channel.NewService(st)
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{ChannelService: svc})

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels/primary/probe", `{"detect_provider":false,"enable_discovered":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/channels/primary/probe = %d, body=%s", rr.Code, rr.Body.String())
	}
	probes := operationAuditsByAction(t, st, "channel.probe")
	if len(probes) != 1 {
		t.Fatalf("channel.probe rows = %d, want 1; rows=%s", len(probes), dumpOperationAudits(t, st))
	}
	if probes[0].Outcome != "success" || probes[0].TargetType != "channel" || probes[0].TargetID != "primary" ||
		probes[0].RoutePattern != "/api/channels/{channel_id}/probe" {
		t.Fatalf("channel.probe success = %+v", probes[0])
	}
	var probeSummary map[string]any
	if err := json.Unmarshal([]byte(probes[0].ChangeSummaryJSON), &probeSummary); err != nil {
		t.Fatalf("decode channel.probe summary: %v", err)
	}
	if probeSummary["probe_status"] != "success" {
		t.Fatalf("channel.probe summary = %v, want probe_status success", probeSummary)
	}

	// Extra path segments are not the probe route: no probe runs, no writeback
	// and no audit row.
	beforeRuns, err := st.ListChannelProbeRuns("primary", 20)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns() error = %v", err)
	}
	beforeRecord, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	beforeAudits := len(listAllOperationAudits(t, st))
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels/primary/probe/extra", `{"detect_provider":false}`))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("POST /api/channels/primary/probe/extra = %d, want 404; body=%s", rr.Code, rr.Body.String())
	}
	afterRuns, err := st.ListChannelProbeRuns("primary", 20)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns() after extra path error = %v", err)
	}
	afterRecord, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() after extra path error = %v", err)
	}
	if len(afterRuns) != len(beforeRuns) || afterRecord.LastProbeAt != beforeRecord.LastProbeAt ||
		afterRecord.LastProbeStatus != beforeRecord.LastProbeStatus {
		t.Fatalf("extra probe path wrote state: runs %d->%d, record %+v -> %+v", len(beforeRuns), len(afterRuns), beforeRecord, afterRecord)
	}
	if afterAudits := len(listAllOperationAudits(t, st)); afterAudits != beforeAudits {
		t.Fatalf("extra probe path wrote audit rows: %d -> %d; rows=%s", beforeAudits, afterAudits, dumpOperationAudits(t, st))
	}

	// A failed canonical probe records exactly one failure row.
	failingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
	}))
	defer failingServer.Close()
	failingStore := channelProbeTestStore(t, failingServer.URL+"/v1", time.Now().UTC().Add(-time.Hour), nil)
	failingMux := muxWithPrincipal(t, failingStore, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{ChannelService: channel.NewService(failingStore)})
	rr = httptest.NewRecorder()
	failingMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels/primary/probe", `{"detect_provider":false}`))
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("failed probe = %d, want 502; body=%s", rr.Code, rr.Body.String())
	}
	failedProbes := operationAuditsByAction(t, failingStore, "channel.probe")
	if len(failedProbes) != 1 || failedProbes[0].Outcome != "failure" || failedProbes[0].ErrorCode != "internal_error" {
		t.Fatalf("failed probe audit = %+v", failedProbes)
	}
}

func TestOperationAuditRecordsFunctionExecutorWrites(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})

	// validate_only is the default dry-run path: no persistence and no row.
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/responses/function-executors", `{"enabled":true,"timeout":"2s"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("validate-only function executors = %d, body=%s", rr.Code, rr.Body.String())
	}
	if rows := listAllOperationAudits(t, st); len(rows) != 0 {
		t.Fatalf("validate-only function executors wrote audit rows: %s", dumpOperationAudits(t, st))
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/responses/function-executors", `{
		"validate_only":false,"enabled":true,"timeout":"4s","max_result_bytes":512,
		"redaction":{"arguments":true,"output":false}
	}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("apply function executors = %d, body=%s", rr.Code, rr.Body.String())
	}
	success := operationAuditsByAction(t, st, "settings.function_executors.update")
	if len(success) != 1 || success[0].Outcome != "success" || success[0].TargetType != "settings" ||
		success[0].TargetID != "function_executors" || success[0].RoutePattern != "/api/responses/function-executors" {
		t.Fatalf("settings.function_executors.update success = %+v", success)
	}
	if success[0].ChangeSummaryJSON != `{"enabled":true,"executor_count":0,"max_result_bytes":512,"redaction_arguments":true,"redaction_output":false,"timeout":"4s"}` {
		t.Fatalf("settings.function_executors.update summary = %s", success[0].ChangeSummaryJSON)
	}
	persisted, ok, err := st.LoadResponsesFunctionExecutorConfigSnapshot(context.Background())
	if err != nil || !ok || !persisted.Enabled || persisted.Timeout != 4*time.Second || persisted.MaxResultBytes != 512 {
		t.Fatalf("persisted function executor config = %+v ok=%v err=%v", persisted, ok, err)
	}

	// An applying request rejected during validation is a failure row, and the
	// earlier success row is not repeated.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/responses/function-executors", `{"validate_only":false,"timeout":"not-a-duration"}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid function executors apply = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	rows := operationAuditsByAction(t, st, "settings.function_executors.update")
	if len(rows) != 2 {
		t.Fatalf("settings.function_executors.update rows = %d, want success+failure; rows=%s", len(rows), dumpOperationAudits(t, st))
	}
	var failures int
	for _, row := range rows {
		if row.Outcome == "failure" {
			failures++
			if row.ErrorCode != "validation_failed" {
				t.Fatalf("failed function executor audit error_code = %q, want validation_failed", row.ErrorCode)
			}
		}
	}
	if failures != 1 {
		t.Fatalf("settings.function_executors.update failures = %d, want 1; rows=%s", failures, dumpOperationAudits(t, st))
	}
}

func TestOperationAuditDoesNotRecordDryRunOrMisleadingRoutes(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	requests := []struct {
		name       string
		method     string
		path       string
		body       string
		expectCode int
	}{
		{name: "alias validate patch", method: http.MethodPatch, path: "/api/model-aliases/validate", body: `{}`},
		{name: "alias validate post", method: http.MethodPost, path: "/api/model-aliases/validate", body: `{"alias":"x","target_model":"one"}`, expectCode: http.StatusOK},
		{name: "channel collection trailing slash", method: http.MethodPost, path: "/api/channels/", body: `{}`},
		{name: "model alias collection trailing slash", method: http.MethodPost, path: "/api/model-aliases/", body: `{}`},
		{name: "settings trailing slash", method: http.MethodPatch, path: "/api/settings/routing/", body: `{"responses_strategy":"native_only"}`},
		{name: "channel reset trailing slash", method: http.MethodDelete, path: "/api/settings/channels/"},
		{name: "channel model extra segment", method: http.MethodPatch, path: "/api/channels/primary/models/one/extra", body: `{"enabled":false}`},
		{name: "channel probe extra segment", method: http.MethodPost, path: "/api/channels/primary/probe/extra", body: `{}`},
		{name: "unknown route", method: http.MethodPatch, path: "/api/no-such-route", body: `{}`},
	}
	for _, tc := range requests {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, authedRequest(tc.method, tc.path, tc.body))
			if tc.expectCode != 0 {
				if rr.Code != tc.expectCode {
					t.Fatalf("%s %s = %d, want %d; body=%s", tc.method, tc.path, rr.Code, tc.expectCode, rr.Body.String())
				}
			} else if rr.Code == http.StatusOK {
				t.Fatalf("%s %s unexpectedly succeeded (200)", tc.method, tc.path)
			}
			if rows := listAllOperationAudits(t, st); len(rows) != 0 {
				t.Fatalf("%s %s wrote a misleading or residual audit row: %s", tc.method, tc.path, dumpOperationAudits(t, st))
			}
		})
	}
}

func TestOperationAuditFallbackTreatsOnly2xxAsSuccess(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	recorder := opaudit.NewRecorder(st)
	handler := operationAuditMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusFound)
	}), recorder)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodPatch, "/api/settings/routing", strings.NewReader(`{}`)))
	if rr.Code != http.StatusFound {
		t.Fatalf("redirect handler status = %d, want 302", rr.Code)
	}
	rows := operationAuditsByAction(t, st, "settings.routing.update")
	if len(rows) != 1 || rows[0].Outcome != "failure" || rows[0].ErrorCode != "http_302" {
		t.Fatalf("3xx fallback audit = %+v, want one failure row with http_302", rows)
	}
}

func TestOperationAuditMiddlewareRecordsPanicAsFailure(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	recorder := opaudit.NewRecorder(st)
	handler := operationAuditMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom-secret-should-not-be-stored")
	}), recorder)
	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("panic was not re-raised")
			}
		}()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPatch, "/api/settings/routing", strings.NewReader(`{}`)))
	}()
	rows := operationAuditsByAction(t, st, "settings.routing.update")
	if len(rows) != 1 || rows[0].Outcome != "failure" || rows[0].ErrorCode != "internal_error" {
		t.Fatalf("panic fallback audit = %+v, want one failure row with internal_error", rows)
	}
	if raw := dumpOperationAudits(t, st); strings.Contains(raw, "boom-secret") {
		t.Fatalf("panic audit stored the panic value: %s", raw)
	}
}

func TestOperationAuditWriteFailureRollsBackConfigurationChange(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "primary", Name: "Primary", Enabled: true, BaseURL: "https://example.invalid/v1",
		ProviderPreset: "openai", HeadersJSON: "{}",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if _, err := st.EntClient().ExecContext(context.Background(), `CREATE TRIGGER fail_operation_audit_insert BEFORE INSERT ON operation_audit_logs BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{ChannelService: channel.NewService(st)})
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/primary", `{"name":"Should Roll Back"}`))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("PATCH channel with failing audit insert = %d, want 500; body=%s", rr.Code, rr.Body.String())
	}
	saved, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if saved.Name != "Primary" {
		t.Fatalf("business change committed despite audit failure: name=%q", saved.Name)
	}
	if rows := listAllOperationAudits(t, st); len(rows) != 0 {
		t.Fatalf("audit rows written despite failing trigger: %s", dumpOperationAudits(t, st))
	}
}
