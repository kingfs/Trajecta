package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/store"
)

func TestOnboardingRequiresAuthentication(t *testing.T) {
	t.Parallel()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st, RouteOptions{
		AuthVerifier:        rejectingTokenVerifier{},
		MonitorAuthVerifier: rejectingTokenVerifier{},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/onboarding", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/onboarding without credentials = %d, want 401; body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "steps") {
		t.Fatalf("unauthenticated response leaked onboarding payload: %s", rr.Body.String())
	}
}

func TestOnboardingTracksExistingFactsWithoutWritingState(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	authDBPath := filepath.Join(t.TempDir(), "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", authDBPath, 0); err != nil {
		t.Fatalf("auth.MigrateDatabaseUp() error = %v", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", authDBPath, 4, 4)
	if err != nil {
		t.Fatalf("auth.OpenDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = authStore.Close() })
	if _, err := authStore.CreateUserWithRole(ctx, "admin", "change-me-123", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole(admin) error = %v", err)
	}
	if _, err := authStore.CreateUserWithRole(ctx, "other", "change-me-123", auth.RoleAdmin); err != nil {
		t.Fatalf("CreateUserWithRole(other) error = %v", err)
	}
	jwtManager := testJWTManager(t, time.Hour)
	loginToken, err := jwtManager.IssueToken(auth.Principal{
		UserID:   1,
		Username: "admin",
		Role:     auth.RoleAdmin,
		Scope:    auth.DefaultTokenScope,
	})
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st, RouteOptions{
		AuthStore:           authStore,
		AuthVerifier:        authStore,
		MonitorAuthVerifier: jwtManager,
		MonitorJWT:          jwtManager,
	})

	storeDBPath := filepath.Join(outputDir, "trace_index.sqlite3")
	beforeStore := sqliteStateSnapshot(t, storeDBPath)
	beforeAuth := sqliteStateSnapshot(t, authDBPath)

	fetch := func() onboardingResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/onboarding", nil)
		req.Header.Set("Authorization", "Bearer "+loginToken.Token)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /api/onboarding = %d, want 200; body=%s", rr.Code, rr.Body.String())
		}
		var resp onboardingResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("json.Unmarshal(onboarding) error = %v; body=%s", err, rr.Body.String())
		}
		assertOnboardingShape(t, resp)
		return resp
	}
	assertDone := func(resp onboardingResponse, channelDone, tokenDone, traceDone bool) {
		t.Helper()
		channel := onboardingStepByKey(t, resp, "channel")
		token := onboardingStepByKey(t, resp, "token")
		trace := onboardingStepByKey(t, resp, "trace")
		if channel.Done != channelDone || token.Done != tokenDone || trace.Done != traceDone {
			t.Fatalf("steps done = channel:%v token:%v trace:%v, want channel:%v token:%v trace:%v; resp=%+v",
				channel.Done, token.Done, trace.Done, channelDone, tokenDone, traceDone, resp)
		}
		wantCount := 0
		for _, done := range []bool{channelDone, tokenDone, traceDone} {
			if done {
				wantCount++
			}
		}
		if resp.CompletedCount != wantCount || resp.Total != 3 || resp.Completed != (wantCount == 3) {
			t.Fatalf("progress = completed:%v count:%d total:%d, want count:%d; resp=%+v",
				resp.Completed, resp.CompletedCount, resp.Total, wantCount, resp)
		}
	}

	// A fresh database with a signed-in user has none of the three steps yet.
	resp := fetch()
	assertDone(resp, false, false, false)
	if trace := onboardingStepByKey(t, resp, "trace"); trace.FirstTraceID != "" {
		t.Fatalf("trace step first_trace_id = %q before any trace, want empty", trace.FirstTraceID)
	}

	// A disabled channel with an enabled model does not count.
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:             "disabled-channel",
		Name:           "Disabled channel",
		BaseURL:        "https://disabled.invalid/v1",
		ProviderPreset: "openai",
		APIType:        "chat_completions",
		ProtocolFamily: "openai_compatible",
		Enabled:        false,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(disabled) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("disabled-channel", []store.ChannelModelRecord{
		{Model: "gpt-disabled", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(disabled) error = %v", err)
	}
	assertDone(fetch(), false, false, false)

	// An enabled channel whose only model the latest successful sync removed is
	// still not a routable channel.
	probedAt := time.Now().UTC().Add(-time.Minute)
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:              "stale-channel",
		Name:            "Stale channel",
		BaseURL:         "https://stale.invalid/v1",
		ProviderPreset:  "openai",
		APIType:         "chat_completions",
		ProtocolFamily:  "openai_compatible",
		Enabled:         true,
		LastProbeAt:     probedAt,
		LastProbeStatus: "success",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(stale) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("stale-channel", []store.ChannelModelRecord{
		{Model: "gpt-removed", Source: "discovered", Enabled: true, LastProbeAt: probedAt.Add(-time.Hour)},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(stale) error = %v", err)
	}
	assertDone(fetch(), false, false, false)

	// An enabled channel with an operator-declared enabled model is routable
	// even though its last probe failed and no model probe ever succeeded.
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:              "ready-channel",
		Name:            "Ready channel",
		BaseURL:         "https://ready.invalid/v1",
		ProviderPreset:  "openai",
		APIType:         "chat_completions",
		ProtocolFamily:  "openai_compatible",
		Enabled:         true,
		LastProbeStatus: "error",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(ready) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("ready-channel", []store.ChannelModelRecord{
		{Model: "gpt-ready", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(ready) error = %v", err)
	}
	assertDone(fetch(), true, false, false)

	// Only the signed-in user's tokens count: another user's active token is
	// not the admin's token step.
	if _, err := authStore.CreateToken(ctx, "other", "other-active", auth.DefaultTokenScope, time.Hour); err != nil {
		t.Fatalf("CreateToken(other) error = %v", err)
	}
	assertDone(fetch(), true, false, false)

	// A revoked token and an already-expired token do not count either.
	if _, err := authStore.CreateToken(ctx, "admin", "revoked", auth.DefaultTokenScope, time.Hour); err != nil {
		t.Fatalf("CreateToken(revoked) error = %v", err)
	}
	adminTokens, err := authStore.ListTokens(ctx, "admin")
	if err != nil {
		t.Fatalf("ListTokens(admin) error = %v", err)
	}
	for _, token := range adminTokens {
		if token.Name == "revoked" {
			if err := authStore.RevokeToken(ctx, "admin", token.ID); err != nil {
				t.Fatalf("RevokeToken(admin) error = %v", err)
			}
		}
	}
	if _, err := authStore.CreateToken(ctx, "admin", "expired", auth.DefaultTokenScope, time.Nanosecond); err != nil {
		t.Fatalf("CreateToken(expired) error = %v", err)
	}
	assertDone(fetch(), true, false, false)

	// An enabled, unexpired token completes the token step.
	if _, err := authStore.CreateToken(ctx, "admin", "active", auth.DefaultTokenScope, time.Hour); err != nil {
		t.Fatalf("CreateToken(active) error = %v", err)
	}
	assertDone(fetch(), true, true, false)

	// An internal model exchange is not a client-visible trace.
	anchor := time.Now().UTC().Add(-time.Hour)
	modelPath := filepath.Join(outputDir, "onboarding-model.http")
	writeGoldenCassette(t, modelPath, "req-onboarding-model", anchor, 200, `{"ok":true}`)
	modelHeader := goldenTraceHeader("req-onboarding-model", anchor, 200, len(`{"ok":true}`))
	modelHeader.Meta.ExchangeKind = "model"
	if _, err := st.UpsertLogWithGroupingAndTraceID(modelPath, modelHeader, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(model) error = %v", err)
	}
	resp = fetch()
	assertDone(resp, true, true, false)

	// The oldest client-visible trace wins, regardless of a newer one or an
	// earlier non-visible model exchange.
	firstVisibleAt := anchor.Add(time.Minute)
	secondVisibleAt := anchor.Add(2 * time.Minute)
	firstPath := filepath.Join(outputDir, "onboarding-first.http")
	writeGoldenCassette(t, firstPath, "req-onboarding-first", firstVisibleAt, 200, `{"ok":true}`)
	firstTraceID, err := st.UpsertLogWithGroupingAndTraceID(firstPath, goldenTraceHeader("req-onboarding-first", firstVisibleAt, 200, len(`{"ok":true}`)), store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(first) error = %v", err)
	}
	secondPath := filepath.Join(outputDir, "onboarding-second.http")
	writeGoldenCassette(t, secondPath, "req-onboarding-second", secondVisibleAt, 200, `{"ok":true}`)
	secondHeader := goldenTraceHeader("req-onboarding-second", secondVisibleAt, 200, len(`{"ok":true}`))
	secondHeader.Meta.ExchangeKind = "proxy"
	if _, err := st.UpsertLogWithGroupingAndTraceID(secondPath, secondHeader, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(second) error = %v", err)
	}

	resp = fetch()
	assertDone(resp, true, true, true)
	trace := onboardingStepByKey(t, resp, "trace")
	if trace.FirstTraceID != firstTraceID {
		t.Fatalf("trace step first_trace_id = %q, want earliest client-visible trace %q", trace.FirstTraceID, firstTraceID)
	}

	// Reading the checklist must not add tables or write any app_settings row.
	if afterStore := sqliteStateSnapshot(t, storeDBPath); !reflect.DeepEqual(afterStore, beforeStore) {
		t.Fatalf("onboarding changed the application database schema/settings:\nbefore=%v\nafter=%v", beforeStore, afterStore)
	}
	if afterAuth := sqliteStateSnapshot(t, authDBPath); !reflect.DeepEqual(afterAuth, beforeAuth) {
		t.Fatalf("onboarding changed the auth database schema/settings:\nbefore=%v\nafter=%v", beforeAuth, afterAuth)
	}

	// Only GET is served.
	postReq := httptest.NewRequest(http.MethodPost, "/api/onboarding", nil)
	postReq.Header.Set("Authorization", "Bearer "+loginToken.Token)
	postRR := httptest.NewRecorder()
	mux.ServeHTTP(postRR, postReq)
	if postRR.Code != http.StatusNotFound {
		t.Fatalf("POST /api/onboarding = %d, want 404", postRR.Code)
	}
}

func assertOnboardingShape(t *testing.T, resp onboardingResponse) {
	t.Helper()
	if len(resp.Steps) != 3 {
		t.Fatalf("onboarding steps = %d, want 3; resp=%+v", len(resp.Steps), resp)
	}
	want := []string{"channel", "token", "trace"}
	for i, key := range want {
		if resp.Steps[i].Key != key {
			t.Fatalf("onboarding step[%d] key = %q, want %q", i, resp.Steps[i].Key, key)
		}
	}
}

func onboardingStepByKey(t *testing.T, resp onboardingResponse, key string) onboardingStep {
	t.Helper()
	for _, step := range resp.Steps {
		if step.Key == key {
			return step
		}
	}
	t.Fatalf("onboarding step %q missing from %+v", key, resp)
	return onboardingStep{}
}

// sqliteStateSnapshot captures every table name and every app_settings row of
// a SQLite file, so a test can prove a read endpoint neither created a table
// nor persisted a setting.
func sqliteStateSnapshot(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open(%s) error = %v", path, err)
	}
	defer db.Close()

	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatalf("query sqlite_master(%s) error = %v", path, err)
	}
	var out []string
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name error = %v", err)
		}
		tables[name] = true
		out = append(out, "table:"+name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate sqlite_master(%s) error = %v", path, err)
	}
	_ = rows.Close()

	if tables["app_settings"] {
		settingRows, err := db.Query(`SELECT setting_key, value_json FROM app_settings ORDER BY setting_key`)
		if err != nil {
			t.Fatalf("query app_settings(%s) error = %v", path, err)
		}
		for settingRows.Next() {
			var key, value string
			if err := settingRows.Scan(&key, &value); err != nil {
				t.Fatalf("scan app_settings error = %v", err)
			}
			out = append(out, "setting:"+key+"="+value)
		}
		if err := settingRows.Err(); err != nil {
			t.Fatalf("iterate app_settings(%s) error = %v", path, err)
		}
		_ = settingRows.Close()
	}
	return out
}
