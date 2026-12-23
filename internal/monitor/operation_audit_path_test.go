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
		{name: "channel create encoded prefix", method: http.MethodPost, path: "/%61pi/channels", body: validChannel},
		{name: "channel create encoded static", method: http.MethodPost, path: "/api/%63hannels", body: validChannel},
		// Channel detail update/delete.
		{name: "channel update encoded dot collapse", method: http.MethodPatch, path: "/api/channels/primary/x/%2e%2e", body: `{"name":"Bypassed"}`},
		{name: "channel update encoded slash trailing", method: http.MethodPatch, path: "/api/channels/primary%2F", body: `{"name":"Bypassed"}`},
		{name: "channel update trailing slash", method: http.MethodPatch, path: "/api/channels/primary/", body: `{"name":"Bypassed"}`},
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
		{name: "model alias create encoded prefix", method: http.MethodPost, path: "/%61pi/model-aliases", body: validAlias},
		{name: "model alias create encoded static", method: http.MethodPost, path: "/api/model-%61liases", body: validAlias},
		{name: "model alias update encoded collapse", method: http.MethodPatch, path: "/api/model-aliases/" + alias.ID + "/x/%2e%2e", body: `{"channel_id":"primary","enabled":false}`},
		{name: "model alias delete encoded collapse", method: http.MethodDelete, path: "/api/model-aliases/" + alias.ID + "/x/%2e%2e"},
		{name: "model alias update trailing slash", method: http.MethodPatch, path: "/api/model-aliases/" + alias.ID + "/", body: `{"channel_id":"primary","enabled":false}`},
		{name: "model alias delete encoded trailing slash", method: http.MethodDelete, path: "/api/model-aliases/" + alias.ID + "%2F"},
		{name: "model alias update encoded id slash", method: http.MethodPatch, path: "/api/model-aliases/" + alias.ID + "%2Fx", body: `{"channel_id":"primary","enabled":false}`},
		// Channel plugin toggles.
		{name: "channel plugin update encoded collapse", method: http.MethodPatch, path: "/api/plugins/deepseek/foo/%2e%2e", body: `{"enabled":true}`},
		{name: "channel plugin update trailing slash", method: http.MethodPatch, path: "/api/plugins/deepseek/", body: `{"enabled":true}`},
		{name: "channel plugin update encoded id", method: http.MethodPatch, path: "/api/plugins/%64eepseek", body: `{"enabled":true}`},
		{name: "channel plugin update encoded prefix", method: http.MethodPatch, path: "/%61pi/plugins/deepseek", body: `{"enabled":true}`},
		// Detector plugin toggles.
		{name: "detector plugin update encoded collapse", method: http.MethodPatch, path: "/api/detector-plugins/" + detector.PluginIndicators + "/foo/%2e%2e", body: `{"enabled":true}`},
		{name: "detector plugin update trailing slash", method: http.MethodPatch, path: "/api/detector-plugins/" + detector.PluginIndicators + "/", body: `{"enabled":true}`},
		{name: "detector plugin update encoded prefix", method: http.MethodPatch, path: "/api/%64etector-plugins/" + detector.PluginIndicators, body: `{"enabled":true}`},
		// Personal API tokens.
		{name: "token create trailing slash", method: http.MethodPost, path: "/api/auth/tokens/", body: `{"name":"bypass","scope":"mcp"}`},
		{name: "token create encoded static", method: http.MethodPost, path: "/api/auth/t%6fokens", body: `{"name":"bypass","scope":"mcp"}`},
		{name: "token revoke encoded collapse", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d/x/%%2e%%2e", tokenID)},
		{name: "token delete encoded collapse", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d/x/%%2e%%2e?delete=true", tokenID)},
		{name: "token revoke trailing slash", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d/", tokenID)},
		{name: "token revoke encoded trailing slash", method: http.MethodDelete, path: fmt.Sprintf("/api/auth/tokens/%d%%2F", tokenID)},
		// Settings and Responses function-executors.
		{name: "routing update encoded collapse", method: http.MethodPatch, path: "/api/settings/routing/x/%2e%2e", body: `{"responses_strategy":"native_only"}`},
		{name: "routing update encoded prefix", method: http.MethodPatch, path: "/%61pi/settings/routing", body: `{"responses_strategy":"native_only"}`},
		{name: "routing update trailing slash", method: http.MethodPatch, path: "/api/settings/routing/", body: `{"responses_strategy":"native_only"}`},
		{name: "network proxy encoded collapse", method: http.MethodPatch, path: "/api/settings/network-proxy/x/%2e%2e", body: `{"enabled":true,"http_proxy":"http://127.0.0.1:9999"}`},
		{name: "analysis queue trailing slash", method: http.MethodPatch, path: "/api/settings/analysis-queue/", body: `{"parse_batch_size":7}`},
		{name: "analysis queue reset trailing slash", method: http.MethodPost, path: "/api/settings/analysis-queue/reset-backfill/"},
		{name: "rates alerts trailing slash", method: http.MethodPatch, path: "/api/settings/rates-alerts/", body: `{"enabled":true,"max_rpm":10,"max_tpm":0,"severity":"warning"}`},
		{name: "channels reset trailing slash", method: http.MethodDelete, path: "/api/settings/channels/"},
		{name: "function executor apply encoded prefix", method: http.MethodPost, path: "/%61pi/responses/function-executors", body: `{"validate_only":false,"enabled":true,"timeout":"4s"}`},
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
