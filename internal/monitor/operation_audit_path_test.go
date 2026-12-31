package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/store"
)

// snapshotAuditPathWorld captures every management-configuration surface a
// phase-1 write point can change. Comparing an encoded-path request against
// this snapshot catches a write even if it also bypassed the audit row.
func snapshotAuditPathWorld(t *testing.T, st *store.Store, authStore *auth.Store) string {
	t.Helper()
	ctx := context.Background()
	channels, err := st.ListChannelConfigs()
	if err != nil {
		t.Fatalf("ListChannelConfigs() error = %v", err)
	}
	models, err := st.ListChannelModels("", false)
	if err != nil {
		t.Fatalf("ListChannelModels() error = %v", err)
	}
	aliases, err := st.ListModelAliases("", false)
	if err != nil {
		t.Fatalf("ListModelAliases() error = %v", err)
	}
	primaryRuns, err := st.ListChannelProbeRuns("primary", 100)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns(primary) error = %v", err)
	}
	secondaryRuns, err := st.ListChannelProbeRuns("secondary", 100)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns(secondary) error = %v", err)
	}
	channelPlugins, err := loadChannelPluginSettings(ctx, st)
	if err != nil {
		t.Fatalf("loadChannelPluginSettings() error = %v", err)
	}
	detectorConfig, err := detector.LoadConfig(ctx, st)
	if err != nil {
		t.Fatalf("detector.LoadConfig() error = %v", err)
	}
	analysisQueue := st.LoadAnalysisQueueSettings(ctx)
	routing, err := loadRoutingSettings(ctx, st)
	if err != nil {
		t.Fatalf("loadRoutingSettings() error = %v", err)
	}
	networkProxy, err := loadNetworkProxySettings(ctx, st)
	if err != nil {
		t.Fatalf("loadNetworkProxySettings() error = %v", err)
	}
	ratesAlerts, err := st.LoadRatesAlertsSettings(ctx)
	if err != nil {
		t.Fatalf("LoadRatesAlertsSettings() error = %v", err)
	}
	functionExecutors, functionExecutorsFound, err := st.LoadResponsesFunctionExecutorConfigSnapshot(ctx)
	if err != nil {
		t.Fatalf("LoadResponsesFunctionExecutorConfigSnapshot() error = %v", err)
	}
	tokens, err := authStore.ListTokens(ctx, "admin")
	if err != nil {
		t.Fatalf("ListTokens() error = %v", err)
	}
	world := map[string]any{
		"channels":               channels,
		"models":                 models,
		"aliases":                aliases,
		"primary_probe_runs":     primaryRuns,
		"secondary_probe_runs":   secondaryRuns,
		"channel_plugins":        channelPlugins,
		"detector_config":        detectorConfig,
		"analysis_queue":         analysisQueue,
		"routing":                routing,
		"network_proxy":          networkProxy,
		"rates_alerts":           ratesAlerts,
		"function_executors":     functionExecutors,
		"function_executors_set": functionExecutorsFound,
		"tokens":                 tokens,
	}
	encoded, err := json.Marshal(world)
	if err != nil {
		t.Fatalf("json.Marshal(audit path world) error = %v", err)
	}
	return string(encoded)
}

func auditRowForTarget(t *testing.T, st *store.Store, action, targetID string) store.OperationAuditRecord {
	t.Helper()
	var matches []store.OperationAuditRecord
	for _, row := range operationAuditsByAction(t, st, action) {
		if row.TargetID == targetID {
			matches = append(matches, row)
		}
	}
	if len(matches) != 1 {
		t.Fatalf("%s target %q rows = %d, want 1; rows=%s", action, targetID, len(matches), dumpOperationAudits(t, st))
	}
	return matches[0]
}

// TestOperationAuditRejectsNonCanonicalWritePaths drives every phase-1 write
// prefix with encoded slashes, encoded dot segments, trailing slashes and
// extra segments under admin, viewer and unauthenticated callers. Each attempt
// must be rejected before routing/auth with 404, change no state and write no
// audit row (so there is never a false success or misattributed denied row).
func TestOperationAuditRejectsNonCanonicalWritePaths(t *testing.T) {
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
	}))
	defer upstreamServer.Close()

	st, rtr, svc := configurationFixture(t)
	primary, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig(primary) error = %v", err)
	}
	primary.BaseURL = upstreamServer.URL + "/v1"
	primary.APIKeyCiphertext = []byte("sk-probe")
	if _, err := st.UpsertChannelConfig(primary); err != nil {
		t.Fatalf("UpsertChannelConfig(primary) error = %v", err)
	}
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "secondary", Name: "Secondary", BaseURL: upstreamServer.URL + "/v1",
		ProviderPreset: "openai", APIKeyCiphertext: []byte("sk-probe"), HeadersJSON: "{}",
		Enabled: true, ModelDiscovery: "list_models",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(secondary) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("primary", []store.ChannelModelRecord{
		{Model: "vip/deepseek-v4-pro", DisplayName: "Vip", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(primary) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("secondary", []store.ChannelModelRecord{
		{Model: "secondary-model", DisplayName: "Secondary Model", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(secondary) error = %v", err)
	}
	alias, err := st.UpsertModelAlias(store.ModelAliasRecord{
		ID: "mal-audit-path", Alias: "audit-path", TargetModel: "one", ChannelID: "primary", Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertModelAlias() error = %v", err)
	}

	authDBPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", authDBPath, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", authDBPath, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = authStore.Close() })
	if _, err := authStore.CreateUserWithRole(context.Background(), "admin", "change-me-123", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	if _, err := authStore.CreateToken(context.Background(), "admin", "target-token", auth.DefaultTokenScope, time.Hour); err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	tokens, err := authStore.ListTokens(context.Background(), "admin")
	if err != nil || len(tokens) != 1 {
		t.Fatalf("ListTokens() = %v, err=%v, want one target token", tokens, err)
	}
	tokenID := tokens[0].ID

	opts := RouteOptions{AuthStore: authStore, Router: rtr, ChannelService: svc}
	adminMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, opts)
	viewerMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()}, opts)
	unauthMux := muxWithPrincipal(t, st, rejectingTokenVerifier{}, opts)

	validChannel := `{"name":"Bypassed Channel","base_url":"https://bypass.invalid/v1","api_key":"sk-bypass-key","api_type":"chat_completions","protocol_family":"openai_compatible"}`
	validAlias := `{"alias":"bypassed-alias","target_model":"one","channel_id":"primary","enabled":true}`
	cases := []struct {
		name          string
		method        string
		path          string
		body          string
		checkPassword bool
		literalExtra  bool
	}{
		// Channel create/collection.
		{name: "channel create trailing slash", method: http.MethodPost, path: "/api/channels/", body: validChannel},
		// Channel detail update/delete.
		{name: "channel update encoded dot collapse", method: http.MethodPatch, path: "/api/channels/primary/x/%2e%2e", body: `{"name":"Bypassed"}`},
		{name: "channel update encoded slash trailing", method: http.MethodPatch, path: "/api/channels/primary%2F", body: `{"name":"Bypassed"}`},
		{name: "channel update trailing slash", method: http.MethodPatch, path: "/api/channels/primary/", body: `{"name":"Bypassed"}`},
		{name: "channel update encoded NUL", method: http.MethodPatch, path: "/api/channels/primary%00x", body: `{"name":"Bypassed"}`},
		{name: "channel update encoded DEL", method: http.MethodPatch, path: "/api/channels/primary%7Fx", body: `{"name":"Bypassed"}`},
		{name: "channel update encoded backslash", method: http.MethodPatch, path: "/api/channels/primary%5Cx", body: `{"name":"Bypassed"}`},
		{name: "channel delete encoded dot collapse", method: http.MethodDelete, path: "/api/channels/secondary/x/%2e%2e"},
		{name: "channel delete trailing slash", method: http.MethodDelete, path: "/api/channels/primary/"},
		// Channel probe.
		{name: "channel probe encoded slash upper", method: http.MethodPost, path: "/api/channels/primary%2Fprobe", body: `{"detect_provider":false}`},
		{name: "channel probe encoded slash lower", method: http.MethodPost, path: "/api/channels/primary%2fprobe", body: `{"detect_provider":false}`},
		{name: "channel probe encoded dot collapse", method: http.MethodPost, path: "/api/channels/primary/foo/%2e%2e/probe", body: `{"detect_provider":false}`},
		{name: "channel probe encoded single dot", method: http.MethodPost, path: "/api/channels/primary/%2e/probe", body: `{"detect_provider":false}`},
		{name: "channel probe trailing slash", method: http.MethodPost, path: "/api/channels/primary/probe/", body: `{"detect_provider":false}`},
		{name: "channel probe extra segment", method: http.MethodPost, path: "/api/channels/primary/probe/extra", body: `{"detect_provider":false}`, literalExtra: true},
		// Channel model create/update/delete, including the case that collapsed
		// onto the parent channel delete route.
		{name: "channel model create encoded slash", method: http.MethodPost, path: "/api/channels/primary%2Fmodels", body: `{"model":"gpt-bypass"}`},
		{name: "channel model create encoded dot collapse", method: http.MethodPost, path: "/api/channels/primary/x/%2e%2e/models", body: `{"model":"gpt-bypass"}`},
		{name: "channel model create trailing slash", method: http.MethodPost, path: "/api/channels/primary/models/", body: `{"model":"gpt-bypass"}`},
		{name: "channel model delete dot collapse primary", method: http.MethodDelete, path: "/api/channels/primary/models/%2e%2e"},
		{name: "channel model delete dot collapse secondary", method: http.MethodDelete, path: "/api/channels/secondary/models/%2e%2e"},
		{name: "channel model delete nested dot collapse", method: http.MethodDelete, path: "/api/channels/secondary/models/x/%2e%2e/%2e%2e"},
		{name: "channel model delete encoded model dot components", method: http.MethodDelete, path: "/api/channels/primary/models/vip%2F..%2F.."},
		{name: "channel model update extra dot collapse", method: http.MethodPatch, path: "/api/channels/primary/models/one/x/%2e%2e", body: `{"enabled":true}`},
		// Model alias create/update/delete.
		{name: "model alias create trailing slash", method: http.MethodPost, path: "/api/model-aliases/", body: validAlias},
		{name: "model alias update encoded collapse", method: http.MethodPatch, path: "/api/model-aliases/" + alias.ID + "/x/%2e%2e", body: `{"channel_id":"primary","enabled":false}`},
		{name: "model alias delete encoded collapse", method: http.MethodDelete, path: "/api/model-aliases/" + alias.ID + "/x/%2e%2e"},
		{name: "model alias update trailing slash", method: http.MethodPatch, path: "/api/model-aliases/" + alias.ID + "/", body: `{"channel_id":"primary","enabled":false}`},
		{name: "model alias delete encoded trailing slash", method: http.MethodDelete, path: "/api/model-aliases/" + alias.ID + "%2F"},
		{name: "model alias update encoded id slash", method: http.MethodPatch, path: "/api/model-aliases/" + alias.ID + "%2Fx", body: `{"channel_id":"primary","enabled":false}`},
		// Channel plugin toggles.
		{name: "channel plugin update encoded collapse", method: http.MethodPatch, path: "/api/plugins/deepseek/foo/%2e%2e", body: `{"enabled":true}`},
		{name: "channel plugin update trailing slash", method: http.MethodPatch, path: "/api/plugins/deepseek/", body: `{"enabled":true}`},
		// Detector plugin toggles.
		{name: "detector plugin update encoded collapse", method: http.MethodPatch, path: "/api/detector-plugins/" + detector.PluginIndicators + "/foo/%2e%2e", body: `{"enabled":true}`},
		{name: "detector plugin update trailing slash", method: http.MethodPatch, path: "/api/detector-plugins/" + detector.PluginIndicators + "/", body: `{"enabled":true}`},
		// Personal API tokens.
		{name: "token create trailing slash", method: http.MethodPost, path: "/api/auth/tokens/", body: `{"name":"bypass","scope":"mcp"}`},
		{name: "token revoke encoded collapse", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d/x/%%2e%%2e", tokenID)},
		{name: "token delete encoded collapse", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d/x/%%2e%%2e?delete=true", tokenID)},
		{name: "token revoke trailing slash", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d/", tokenID)},
		{name: "token revoke encoded trailing slash", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d%%2F", tokenID)},
		// Settings and Responses function-executors.
		{name: "routing update encoded collapse", method: http.MethodPatch, path: "/api/settings/routing/x/%2e%2e", body: `{"responses_strategy":"native_only"}`},
		{name: "routing update trailing slash", method: http.MethodPatch, path: "/api/settings/routing/", body: `{"responses_strategy":"native_only"}`},
		{name: "network proxy encoded collapse", method: http.MethodPatch, path: "/api/settings/network-proxy/x/%2e%2e", body: `{"enabled":true,"http_proxy":"http://127.0.0.1:9999"}`},
		{name: "analysis queue trailing slash", method: http.MethodPatch, path: "/api/settings/analysis-queue/", body: `{"parse_max_attempts":7}`},
		{name: "analysis queue reset trailing slash", method: http.MethodPost, path: "/api/settings/analysis-queue/reset-backfill/"},
		{name: "rates alerts trailing slash", method: http.MethodPatch, path: "/api/settings/rates-alerts/", body: `{"enabled":true,"max_rpm":10,"max_tpm":0,"severity":"warning"}`},
		{name: "channels reset trailing slash", method: http.MethodDelete, path: "/api/settings/channels/"},
		{name: "function executor apply trailing slash", method: http.MethodPost, path: "/api/responses/function-executors/", body: `{"validate_only":false,"enabled":true,"timeout":"4s"}`},
		// Own-password change.
		{name: "password reset encoded collapse", method: http.MethodPost, path: "/api/auth/password/x/%2e%2e", body: `{"current_password":"change-me-123","new_password":"hacked-password-456"}`, checkPassword: true},
		{name: "password reset trailing slash", method: http.MethodPost, path: "/api/auth/password/", body: `{"current_password":"change-me-123","new_password":"hacked-password-456"}`, checkPassword: true},
	}

	baseline := snapshotAuditPathWorld(t, st, authStore)
	if rows := listAllOperationAudits(t, st); len(rows) != 0 {
		t.Fatalf("fixture started with audit rows: %s", dumpOperationAudits(t, st))
	}
	principals := []struct {
		name   string
		mux    *http.ServeMux
		authed bool
	}{
		{name: "admin", mux: adminMux, authed: true},
		{name: "viewer", mux: viewerMux, authed: true},
		{name: "unauthenticated", mux: unauthMux},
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
				wantCode := http.StatusNotFound
				if tc.literalExtra {
					// A literal extra segment is not the write route: the admin
					// handler answers 404 and the auth gate answers viewer 403 /
					// unauthenticated 401. None of them performs a write or writes
					// an audit row.
					switch principal.name {
					case "viewer":
						wantCode = http.StatusForbidden
					case "unauthenticated":
						wantCode = http.StatusUnauthorized
					}
				}
				if rr.Code != wantCode {
					t.Fatalf("%s %s = %d, want %d; body=%s", tc.method, tc.path, rr.Code, wantCode, rr.Body.String())
				}
				if rows := listAllOperationAudits(t, st); len(rows) != 0 {
					t.Fatalf("%s %s wrote audit rows: %s", tc.method, tc.path, dumpOperationAudits(t, st))
				}
				if after := snapshotAuditPathWorld(t, st, authStore); after != baseline {
					t.Fatalf("%s %s changed management state despite rejection", tc.method, tc.path)
				}
				if tc.checkPassword {
					if err := authStore.VerifyPassword(context.Background(), "admin", "change-me-123"); err != nil {
						t.Fatalf("%s %s changed the admin password: %v", tc.method, tc.path, err)
					}
					if err := authStore.VerifyPassword(context.Background(), "admin", "hacked-password-456"); err == nil {
						t.Fatalf("%s %s installed the bypass password", tc.method, tc.path)
					}
				}
			})
		}
	}
}

// A legitimate model name containing "/" is addressed as one escaped segment
// and must keep working through the audited route.
func TestOperationAuditAllowsEncodedSlashModelName(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	if _, err := st.UpsertChannelModels("primary", []store.ChannelModelRecord{
		{Model: "vip/deepseek-v4-pro", DisplayName: "Vip", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels() error = %v", err)
	}
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/primary/models/vip%2Fdeepseek-v4-pro", `{"enabled":false}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH encoded-slash model = %d, body=%s", rr.Code, rr.Body.String())
	}
	updates := operationAuditsByAction(t, st, "channel.model.update")
	if len(updates) != 1 || updates[0].TargetType != "channel_model" || updates[0].TargetID != "primary/vip/deepseek-v4-pro" ||
		updates[0].TargetLabel != "vip/deepseek-v4-pro" || updates[0].RoutePattern != "/api/channels/{channel_id}/models/{model}" {
		t.Fatalf("channel.model.update = %+v, want one row for primary/vip/deepseek-v4-pro", updates)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/channels/primary/models/vip%2Fdeepseek-v4-pro", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE encoded-slash model = %d, body=%s", rr.Code, rr.Body.String())
	}
	deletes := operationAuditsByAction(t, st, "channel.model.delete")
	if len(deletes) != 1 || deletes[0].TargetID != "primary/vip/deepseek-v4-pro" || deletes[0].TargetLabel != "vip/deepseek-v4-pro" {
		t.Fatalf("channel.model.delete = %+v, want one row for primary/vip/deepseek-v4-pro", deletes)
	}
}

// Prefix handlers reject the same non-canonical paths when called directly,
// without relying on the middleware or recorder being installed.
func TestNonCanonicalWritePathsRejectedByPrefixHandlers(t *testing.T) {
	st, _, _ := configurationFixture(t)
	alias, err := st.UpsertModelAlias(store.ModelAliasRecord{
		ID: "mal-direct-guard", Alias: "direct-guard", TargetModel: "one", ChannelID: "primary", Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertModelAlias() error = %v", err)
	}
	authDBPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", authDBPath, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", authDBPath, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = authStore.Close() })
	if _, err := authStore.CreateUserWithRole(context.Background(), "admin", "change-me-123047", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole() error = %v", err)
	}
	if _, err := authStore.CreateToken(context.Background(), "admin", "direct-target", auth.DefaultTokenScope, time.Hour); err != nil {
		t.Fatalf("CreateToken() error = %v", err)
	}
	tokens, err := authStore.ListTokens(context.Background(), "admin")
	if err != nil || len(tokens) != 1 {
		t.Fatalf("ListTokens() = %v, err=%v", tokens, err)
	}
	tokenID := tokens[0].ID

	baseline := snapshotAuditPathWorld(t, st, authStore)
	handlers := []struct {
		name   string
		method string
		path   string
		body   string
		serve  http.HandlerFunc
	}{
		{
			name: "channel probe encoded slash", method: http.MethodPost,
			path: "/api/channels/primary%2Fprobe", body: `{"detect_provider":false}`,
			serve: channelDetailAPIHandler(st, nil, nil),
		},
		{
			name: "channel model encoded dot collapse", method: http.MethodPost,
			path: "/api/channels/primary/x/%2e%2e/models", body: `{"model":"direct-bypass"}`,
			serve: channelDetailAPIHandler(st, nil, nil),
		},
		{
			name: "model alias encoded dot collapse", method: http.MethodPatch,
			path: "/api/model-aliases/" + alias.ID + "/x/%2e%2e", body: `{"channel_id":"primary","enabled":false}`,
			serve: modelAliasDetailAPIHandler(st),
		},
		{
			name: "channel plugin encoded dot collapse", method: http.MethodPatch,
			path: "/api/plugins/deepseek/foo/%2e%2e", body: `{"enabled":true}`,
			serve: pluginDetailAPIHandler(st),
		},
		{
			name: "detector plugin encoded dot collapse", method: http.MethodPatch,
			path: "/api/detector-plugins/" + detector.PluginIndicators + "/foo/%2e%2e", body: `{"enabled":true}`,
			serve: detectorPluginDetailAPIHandler(st, nil, nil),
		},
		{
			name: "token revoke encoded dot collapse", method: http.MethodDelete,
			path:  fmt.Sprintf("/api/auth/tokens/%d/x/%%2e%%2e", tokenID),
			serve: authTokenDetailAPIHandler(authStore),
		},
	}
	for _, tc := range handlers {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			tc.serve(rr, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if rr.Code != http.StatusNotFound {
				t.Fatalf("%s %s = %d, want 404; body=%s", tc.method, tc.path, rr.Code, rr.Body.String())
			}
			if after := snapshotAuditPathWorld(t, st, authStore); after != baseline {
				t.Fatalf("%s %s changed management state through a direct handler", tc.method, tc.path)
			}
		})
	}
	if id, ok := channelProbePathChannelID(httptest.NewRequest(http.MethodPost, "/api/channels/primary%2Fprobe", nil)); ok {
		t.Fatalf("channelProbePathChannelID(encoded slash) = %q, true; want false", id)
	}
}

// Harmless percent-encoding (colon/space/non-ASCII in identifiers or static
// route words) does not change segment structure: middleware and handler decode
// it the same way, so the write proceeds and the audit row carries the decoded
// target id/action. Custom channel/alias ids remain addressable.
func TestOperationAuditAllowsHarmlessEncodedWrites(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	// Channel custom ID round-trip: create -> PATCH %3A -> DELETE %3A.
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels", `{
		"id":"team:prod","name":"Team Prod","base_url":"https://team-prod.invalid/v1",
		"api_key":"sk-team-prod-key","api_type":"chat_completions","protocol_family":"openai_compatible"
	}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("create custom channel id = %d, body=%s", rr.Code, rr.Body.String())
	}
	var created channelItem
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode custom channel: %v", err)
	}
	if created.ID != "team:prod" {
		t.Fatalf("created channel id = %q, want team:prod", created.ID)
	}
	createAudit := auditRowForTarget(t, st, "channel.create", "team:prod")
	if createAudit.TargetLabel != "Team Prod" || createAudit.RoutePattern != "/api/channels" {
		t.Fatalf("channel.create custom-id row = %+v", createAudit)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/team%3Aprod", `{"name":"Team Prod Updated"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH encoded custom channel id = %d, body=%s", rr.Code, rr.Body.String())
	}
	updateAudit := auditRowForTarget(t, st, "channel.update", "team:prod")
	if updateAudit.TargetLabel != "Team Prod Updated" || updateAudit.RoutePattern != "/api/channels/{channel_id}" ||
		updateAudit.ChangeSummaryJSON != `{"name":"Team Prod Updated"}` {
		t.Fatalf("channel.update custom-id row = %+v", updateAudit)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/channels/team%3Aprod", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE encoded custom channel id = %d, body=%s", rr.Code, rr.Body.String())
	}
	deleteAudit := auditRowForTarget(t, st, "channel.delete", "team:prod")
	if deleteAudit.RoutePattern != "/api/channels/{channel_id}" || deleteAudit.ChangeSummaryJSON != `{"deleted":true}` {
		t.Fatalf("channel.delete custom-id row = %+v", deleteAudit)
	}
	if _, err := st.GetChannelConfig("team:prod"); err == nil {
		t.Fatal("custom channel team:prod still exists after encoded-id DELETE")
	}

	// Model alias custom ID round-trip.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/model-aliases", `{"id":"mal:1","alias":"encoded-alias","target_model":"one","channel_id":"primary","enabled":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("create custom alias id = %d, body=%s", rr.Code, rr.Body.String())
	}
	var aliasItem modelAliasItem
	if err := json.Unmarshal(rr.Body.Bytes(), &aliasItem); err != nil {
		t.Fatalf("decode custom alias: %v", err)
	}
	if aliasItem.ID != "mal:1" {
		t.Fatalf("created alias id = %q, want mal:1", aliasItem.ID)
	}
	aliasCreate := auditRowForTarget(t, st, "model_alias.create", "mal:1")
	if aliasCreate.TargetLabel != "encoded-alias" || aliasCreate.RoutePattern != "/api/model-aliases" {
		t.Fatalf("model_alias.create custom-id row = %+v", aliasCreate)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/model-aliases/mal%3A1", `{"channel_id":"primary","enabled":false}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH encoded custom alias id = %d, body=%s", rr.Code, rr.Body.String())
	}
	aliasUpdate := auditRowForTarget(t, st, "model_alias.update", "mal:1")
	if aliasUpdate.ChangeSummaryJSON != `{"enabled":false}` || aliasUpdate.RoutePattern != "/api/model-aliases/{alias_id}" {
		t.Fatalf("model_alias.update custom-id row = %+v", aliasUpdate)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/model-aliases/mal%3A1", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE encoded custom alias id = %d, body=%s", rr.Code, rr.Body.String())
	}
	aliasDelete := auditRowForTarget(t, st, "model_alias.delete", "mal:1")
	if aliasDelete.ChangeSummaryJSON != `{"deleted":true}` || aliasDelete.RoutePattern != "/api/model-aliases/{alias_id}" {
		t.Fatalf("model_alias.delete custom-id row = %+v", aliasDelete)
	}

	// Harmless encoded static/identifier segments on other audited write points
	// decode identically in the classifier and handler and still leave one row.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/%61pi/settings/routing", `{"responses_strategy":"native_only"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH encoded static routing path = %d, body=%s", rr.Code, rr.Body.String())
	}
	if rows := operationAuditsByAction(t, st, "settings.routing.update"); len(rows) != 1 || rows[0].TargetID != "routing" ||
		rows[0].ChangeSummaryJSON != `{"responses_strategy":"native_only"}` {
		t.Fatalf("settings.routing.update encoded-path rows = %+v", rows)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/plugins/%64eepseek", `{"enabled":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH encoded plugin id = %d, body=%s", rr.Code, rr.Body.String())
	}
	pluginAudit := auditRowForTarget(t, st, "plugin.channel.toggle", "deepseek")
	if pluginAudit.RoutePattern != "/api/plugins/{plugin_id}" {
		t.Fatalf("plugin.channel.toggle encoded-id row = %+v", pluginAudit)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/%64etector-plugins/"+detector.PluginIndicators, `{"enabled":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH encoded detector plugin prefix = %d, body=%s", rr.Code, rr.Body.String())
	}
	detectorAudit := auditRowForTarget(t, st, "plugin.detector.update", detector.PluginIndicators)
	if detectorAudit.RoutePattern != "/api/detector-plugins/{plugin_id}" {
		t.Fatalf("plugin.detector.update encoded-prefix row = %+v", detectorAudit)
	}
}

// Model spec lookup stays non-audited and keeps its encoded-path contract: POST
// with an escaped model name containing "/" or ":" works and writes no audit
// row. Session reanalyze is audited from #120b: a harmless encoded session id
// still works and records the decoded target id, while a trailing slash is a
// structural anomaly rejected 404 before routing/auth with no job and no row.
func TestNonAuditedEncodedWriteRoutesKeepWorking(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/sessions/sess%3A1/reanalyze", `{}`))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("POST encoded session reanalyze = %d, want 202; body=%s", rr.Code, rr.Body.String())
	}
	sessionRows := operationAuditsByAction(t, st, "session.reanalyze")
	if len(sessionRows) != 1 || sessionRows[0].Outcome != "success" ||
		sessionRows[0].TargetType != "session" || sessionRows[0].TargetID != "sess:1" ||
		sessionRows[0].RoutePattern != "/api/sessions/{session_id}/reanalyze" ||
		sessionRows[0].ChangeSummaryJSON != `{"mode":"async","reparse":false,"scan":false}` {
		t.Fatalf("encoded session reanalyze audit = %+v", sessionRows)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/sessions/sess%3A1/reanalyze/", `{}`))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("POST trailing-slash session reanalyze = %d, want 404; body=%s", rr.Code, rr.Body.String())
	}
	jobs, err := st.ListAnalysisJobs("", "", "", 20)
	if err != nil {
		t.Fatalf("ListAnalysisJobs() error = %v", err)
	}
	var sessionJobs int
	for _, job := range jobs {
		if job.JobType == "session_reanalyze" && job.TargetID == "sess:1" {
			sessionJobs++
		}
	}
	if sessionJobs != 1 {
		t.Fatalf("session_reanalyze jobs for sess:1 = %d, want 1; jobs=%+v", sessionJobs, jobs)
	}

	for _, tc := range []struct {
		path      string
		wantQuery string
	}{
		{path: "/api/models/dev%2Fgpt-5.5/spec-lookup", wantQuery: "dev/gpt-5.5"},
		{path: "/api/models/dev%2Fgpt-5.5/spec-lookup/", wantQuery: "dev/gpt-5.5"},
		{path: "/api/models/llama3%3A8b/spec-lookup", wantQuery: "llama3:8b"},
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authedRequest(http.MethodPost, tc.path, ""))
		if rr.Code != http.StatusOK {
			t.Fatalf("POST %s = %d, want 200; body=%s", tc.path, rr.Code, rr.Body.String())
		}
		var resp modelSpecLookupResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode spec lookup response for %s: %v", tc.path, err)
		}
		if resp.Query != tc.wantQuery {
			t.Fatalf("POST %s query = %q, want %q", tc.path, resp.Query, tc.wantQuery)
		}
	}
	if rows := operationAuditsByAction(t, st, "session.reanalyze"); len(rows) != 1 {
		t.Fatalf("session.reanalyze rows = %d, want 1; rows=%s", len(rows), dumpOperationAudits(t, st))
	}
	if rows := listAllOperationAudits(t, st); len(rows) != 1 {
		t.Fatalf("unexpected operation audit rows: %s", dumpOperationAudits(t, st))
	}
}

// Harmless encodings in a custom channel id or in static route words must
// reach the same model sub-route as their literal spelling, and a successful
// model write must produce exactly one success row with the decoded target and
// no failure row.
func TestOperationAuditAllowsEncodedChannelIDOnModelSubroutes(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "team:prod", Name: "Team Prod", BaseURL: "https://team-prod-models.invalid/v1",
		ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true, ModelDiscovery: "list_models",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(team:prod) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("team:prod", []store.ChannelModelRecord{
		{Model: "m1", DisplayName: "M1", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(team:prod) error = %v", err)
	}
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	// Model detail has no GET handler on literal or encoded paths; neither must
	// produce an audit row, and the encoded form must not be turned into one.
	for _, path := range []string{
		"/api/channels/team:prod/models/m1",
		"/api/channels/team%3Aprod/models/m1",
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authedRequest(http.MethodGet, path, ""))
		if rr.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404; body=%s", path, rr.Code, rr.Body.String())
		}
	}

	patchCases := []struct {
		name        string
		path        string
		body        string
		wantTarget  string
		wantLabel   string
		wantSummary string
	}{
		{
			name: "encoded custom channel id", path: "/api/channels/team%3Aprod/models/m1",
			body: `{"enabled":false}`, wantTarget: "team:prod/m1", wantLabel: "m1",
			wantSummary: `{"display_name":"M1","enabled":false,"model":"m1"}`,
		},
		{
			name: "encoded custom channel id with encoded static words", path: "/api/channels/team%3Aprod/%6dodels/%6d1",
			body: `{"enabled":true}`, wantTarget: "team:prod/m1", wantLabel: "m1",
			wantSummary: `{"display_name":"M1","enabled":true,"model":"m1"}`,
		},
		{
			name: "encoded channel id segment", path: "/api/channels/%70rimary/models/one",
			body: `{"enabled":false}`, wantTarget: "primary/one", wantLabel: "one",
			wantSummary: `{"enabled":false,"model":"one"}`,
		},
		{
			name: "encoded channels static segment", path: "/api/%63hannels/primary/models/two",
			body: `{"enabled":false}`, wantTarget: "primary/two", wantLabel: "two",
			wantSummary: `{"enabled":false,"model":"two"}`,
		},
	}
	for _, tc := range patchCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, authedRequest(http.MethodPatch, tc.path, tc.body))
			if rr.Code != http.StatusOK {
				t.Fatalf("PATCH %s = %d, want 200; body=%s", tc.path, rr.Code, rr.Body.String())
			}
			var rows []store.OperationAuditRecord
			for _, row := range operationAuditsByAction(t, st, "channel.model.update") {
				if row.TargetID == tc.wantTarget {
					rows = append(rows, row)
				}
			}
			if len(rows) == 0 {
				t.Fatalf("no channel.model.update row for target %q; rows=%s", tc.wantTarget, dumpOperationAudits(t, st))
			}
			// operationAuditsByAction preserves newest-first list order.
			last := rows[0]
			if last.Outcome != "success" || last.TargetLabel != tc.wantLabel ||
				last.RoutePattern != "/api/channels/{channel_id}/models/{model}" ||
				last.ChangeSummaryJSON != tc.wantSummary {
				t.Fatalf("encoded model update audit = %+v, want success target=%s label=%s summary=%s",
					last, tc.wantTarget, tc.wantLabel, tc.wantSummary)
			}
		})
	}

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/channels/team%3Aprod/%6dodels/%6d1", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE encoded model subroute = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	deleteAudit := auditRowForTarget(t, st, "channel.model.delete", "team:prod/m1")
	if deleteAudit.Outcome != "success" || deleteAudit.TargetLabel != "m1" ||
		deleteAudit.RoutePattern != "/api/channels/{channel_id}/models/{model}" ||
		deleteAudit.ChangeSummaryJSON != `{"deleted":true}` {
		t.Fatalf("encoded model delete audit = %+v", deleteAudit)
	}

	// Four successful updates plus one delete, no failure rows at all.
	var updates, deletes, failures int
	for _, row := range listAllOperationAudits(t, st) {
		if row.Outcome != "success" {
			failures++
		}
		switch row.Action {
		case "channel.model.update":
			updates++
		case "channel.model.delete":
			deletes++
		}
	}
	if updates != 4 || deletes != 1 || failures != 0 {
		t.Fatalf("model subroute audit counts updates=%d deletes=%d failures=%d, want 4/1/0; rows=%s",
			updates, deletes, failures, dumpOperationAudits(t, st))
	}
	models, err := st.ListChannelModels("team:prod", false)
	if err != nil {
		t.Fatalf("ListChannelModels(team:prod) error = %v", err)
	}
	if len(models) != 0 {
		t.Fatalf("encoded DELETE left models: %+v", models)
	}
}

// Double-encoded alias ids decode exactly once: mal%253A1 addresses the literal
// id mal%3A1, never mal:1. Success rows, delete rows and 404 failure rows must
// all carry the same single-decoded target id/label identity.
func TestOperationAuditSingleDecodesDoubleEncodedModelAlias(t *testing.T) {
	st, rtr, svc := configurationFixture(t)
	if _, err := st.UpsertModelAlias(store.ModelAliasRecord{
		ID: "mal:1", Alias: "alias-colon", TargetModel: "one", ChannelID: "primary", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertModelAlias(mal:1) error = %v", err)
	}
	if _, err := st.UpsertModelAlias(store.ModelAliasRecord{
		ID: "mal%3A1", Alias: "alias-percent", TargetModel: "two", ChannelID: "primary", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertModelAlias(mal%%3A1) error = %v", err)
	}
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{Router: rtr, ChannelService: svc})

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/model-aliases/mal%253A1", `{"channel_id":"primary","enabled":false}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH double-encoded literal alias = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	updateAudit := auditRowForTarget(t, st, "model_alias.update", "mal%3A1")
	if updateAudit.Outcome != "success" || updateAudit.TargetLabel != "alias-percent" ||
		updateAudit.RoutePattern != "/api/model-aliases/{alias_id}" ||
		updateAudit.ChangeSummaryJSON != `{"enabled":false}` {
		t.Fatalf("double-encoded alias update audit = %+v", updateAudit)
	}
	colonAlias, err := st.GetModelAlias("mal:1")
	if err != nil {
		t.Fatalf("GetModelAlias(mal:1) after double-encoded PATCH error = %v", err)
	}
	if !colonAlias.Enabled {
		t.Fatal("double-encoded PATCH mal%253A1 unexpectedly changed alias mal:1 (double decode)")
	}
	percentAlias, err := st.GetModelAlias("mal%3A1")
	if err != nil {
		t.Fatalf("GetModelAlias(mal%%3A1) error = %v", err)
	}
	if percentAlias.Enabled {
		t.Fatal("double-encoded PATCH mal%253A1 did not disable literal alias mal%3A1")
	}

	// A missing double-encoded target must produce a failure row whose target
	// identity is the single-decoded literal id, matching what the handler
	// looked up.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/model-aliases/mal%253A999", `{"channel_id":"primary","enabled":false}`))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("PATCH missing double-encoded alias = %d, want 404; body=%s", rr.Code, rr.Body.String())
	}
	var failure store.OperationAuditRecord
	for _, row := range operationAuditsByAction(t, st, "model_alias.update") {
		if row.Outcome == "failure" {
			failure = row
			break
		}
	}
	if failure.ID == "" || failure.TargetID != "mal%3A999" || failure.TargetLabel != "mal%3A999" ||
		failure.ErrorCode != "not_found" || failure.RoutePattern != "/api/model-aliases/{alias_id}" {
		t.Fatalf("double-encoded missing alias failure row = %+v, want target mal%%3A999", failure)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/model-aliases/mal%253A1", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE double-encoded literal alias = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	deleteAudit := auditRowForTarget(t, st, "model_alias.delete", "mal%3A1")
	if deleteAudit.Outcome != "success" || deleteAudit.TargetLabel != "mal%3A1" ||
		deleteAudit.ChangeSummaryJSON != `{"deleted":true}` {
		t.Fatalf("double-encoded alias delete audit = %+v", deleteAudit)
	}
	if _, err := st.GetModelAlias("mal%3A1"); err == nil {
		t.Fatal("literal alias mal%3A1 still exists after double-encoded DELETE")
	}
	if _, err := st.GetModelAlias("mal:1"); err != nil {
		t.Fatalf("double-encoded DELETE removed alias mal:1: %v", err)
	}
}

// Literal empty/dot segments are normalized by the outer http.ServeMux before
// the audit middleware runs: the un-followed request is a redirect with no
// state change and no audit row, while following it reaches the canonical path
// (which is audited normally by the other tests here).
func TestLiteralDotAndEmptySegmentsRedirectBeforeAudit(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "primary", Name: "Primary", BaseURL: "https://primary.invalid/v1",
		ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true, ModelDiscovery: "list_models",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(primary) error = %v", err)
	}
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()})

	paths := []string{
		"/api/channels//primary",
		"/api/channels/./primary",
		"/api/channels/primary/../primary",
	}
	for _, path := range paths {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authedRequest(http.MethodPatch, path, `{"name":"Redirected"}`))
		if rr.Code != http.StatusTemporaryRedirect {
			t.Fatalf("PATCH %s = %d, want 307 redirect from outer ServeMux; body=%s", path, rr.Code, rr.Body.String())
		}
		if rows := listAllOperationAudits(t, st); len(rows) != 0 {
			t.Fatalf("PATCH %s wrote audit rows before redirect: %s", path, dumpOperationAudits(t, st))
		}
	}
	if _, err := st.GetChannelConfig("primary"); err != nil {
		t.Fatalf("GetChannelConfig(primary) after redirects error = %v", err)
	}
	saved, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name != "Primary" {
		t.Fatalf("literal dot/empty redirect write changed channel name to %q", saved.Name)
	}
	channels, err := st.ListChannelConfigs()
	if err != nil {
		t.Fatalf("ListChannelConfigs() error = %v", err)
	}
	if len(channels) != 1 || channels[0].ID != "primary" || channels[0].Name != "Primary" {
		t.Fatalf("literal dot/empty redirect changed channels: %+v", channels)
	}
}
