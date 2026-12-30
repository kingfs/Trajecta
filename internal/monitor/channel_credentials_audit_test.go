package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
)

func TestChannelCredentialOperationRoutes(t *testing.T) {
	cases := []struct {
		method, path string
		pattern      string
		action       string
		targetType   string
		targetID     string
	}{
		{http.MethodPost, "/api/channels/ch/credentials", "/api/channels/{channel_id}/credentials", "channel.credential.create", "channel", "ch"},
		{http.MethodPatch, "/api/channels/ch/credentials/extra", "/api/channels/{channel_id}/credentials/{credential_id}", "channel.credential.update", "channel_credential", "ch/extra"},
		{http.MethodDelete, "/api/channels/ch/credentials/extra", "/api/channels/{channel_id}/credentials/{credential_id}", "channel.credential.delete", "channel_credential", "ch/extra"},
		{http.MethodPut, "/api/channels/ch/credentials/order", "/api/channels/{channel_id}/credentials/order", "channel.credential.reorder", "channel", "ch"},
	}
	for _, tc := range cases {
		pattern, action, targetType, targetID, _ := monitorOperationRoute(tc.method, tc.path)
		if pattern != tc.pattern || action != tc.action || targetType != tc.targetType || targetID != tc.targetID {
			t.Errorf("%s %s = (%q, %q, %q, %q), want (%q, %q, %q, %q)",
				tc.method, tc.path, pattern, action, targetType, targetID, tc.pattern, tc.action, tc.targetType, tc.targetID)
		}
	}
	// Trailing slashes and unsupported methods must not be classified as audited
	// writes; the request path hardening rejects them before routing.
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodPost, "/api/channels/ch/credentials/"},
		{http.MethodPatch, "/api/channels/ch/credentials/"},
		{http.MethodPut, "/api/channels/ch/credentials/order/"},
		{http.MethodPatch, "/api/channels/ch/credentials/order"},
		{http.MethodDelete, "/api/channels/ch/credentials/order"},
		{http.MethodGet, "/api/channels/ch/credentials"},
	} {
		if pattern, action, _, _, _ := monitorOperationRoute(tc.method, tc.path); pattern != "" || action != "" {
			t.Errorf("%s %s unexpectedly classified as %q/%q", tc.method, tc.path, pattern, action)
		}
	}
}

func channelCredentialAuditFixture(t *testing.T) (*store.Store, http.Handler) {
	t.Helper()
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "ch",
		Name:             "Channel",
		Enabled:          true,
		BaseURL:          "https://openrouter.ai/api/v1",
		ProviderPreset:   "openrouter",
		APIType:          "chat_completions",
		APIKeyCiphertext: []byte("sk-primary"),
		APIKeyHint:       secretHint("sk-primary"),
		HeadersJSON:      "{}",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertChannelModel("ch", store.ChannelModelRecord{Model: "shared", Enabled: true, Source: "manual"}); err != nil {
		t.Fatal(err)
	}
	svc := channel.NewService(st)
	rtr, err := router.New(&config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	targets, err := svc.RuntimeTargets()
	if err != nil {
		t.Fatal(err)
	}
	if err := rtr.Reload(targets); err != nil {
		t.Fatal(err)
	}
	mux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{
		Router:         rtr,
		ChannelService: svc,
	})
	return st, mux
}

func credentialAuditRowByRequestID(t *testing.T, st *store.Store, requestID string) store.OperationAuditRecord {
	t.Helper()
	if strings.TrimSpace(requestID) == "" {
		t.Fatalf("response missing X-Request-Id; audits=%s", dumpOperationAudits(t, st))
	}
	for _, row := range listAllOperationAudits(t, st) {
		if row.RequestID == requestID {
			return row
		}
	}
	t.Fatalf("no operation audit row for request %q; rows=%s", requestID, dumpOperationAudits(t, st))
	return store.OperationAuditRecord{}
}

func decodeCredentialAuditSummary(t *testing.T, row store.OperationAuditRecord) map[string]any {
	t.Helper()
	var summary map[string]any
	if err := json.Unmarshal([]byte(row.ChangeSummaryJSON), &summary); err != nil {
		t.Fatalf("decode change summary %q: %v", row.ChangeSummaryJSON, err)
	}
	return summary
}

func assertCredentialAuditSuccess(t *testing.T, row store.OperationAuditRecord, method, route, action, targetType, targetID, targetLabel string) {
	t.Helper()
	if row.Action != action || row.Outcome != "success" || row.Source != "monitor" {
		t.Fatalf("%s audit action/outcome/source = %+v", action, row)
	}
	if row.HTTPMethod != method || row.RoutePattern != route {
		t.Fatalf("%s audit method/route = %s %s, want %s %s", action, row.HTTPMethod, row.RoutePattern, method, route)
	}
	if row.TargetType != targetType || row.TargetID != targetID || row.TargetLabel != targetLabel {
		t.Fatalf("%s audit target = %s/%q/%q, want %s/%q/%q", action, row.TargetType, row.TargetID, row.TargetLabel, targetType, targetID, targetLabel)
	}
}

// TestChannelCredentialOperationAuditPersistsCredentialTargetsAndSummary reads
// the persisted operation_audit_logs rows produced through the real Monitor
// middleware, not only the route classifier.
func TestChannelCredentialOperationAuditPersistsCredentialTargetsAndSummary(t *testing.T) {
	st, mux := channelCredentialAuditFixture(t)

	// Create the first extra key.
	firstKey := "sk-audit-extra-one-SECRET"
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"backup","api_key":"`+firstKey+`"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST credential = %d body=%s", rr.Code, rr.Body)
	}
	created := credentialAuditRowByRequestID(t, st, rr.Header().Get("X-Request-Id"))
	createdSummary := decodeCredentialAuditSummary(t, created)
	firstID, _ := createdSummary["credential_id"].(string)
	if firstID == "" {
		t.Fatalf("create summary missing credential_id: %s", created.ChangeSummaryJSON)
	}
	assertCredentialAuditSuccess(t, created, http.MethodPost, "/api/channels/{channel_id}/credentials",
		"channel.credential.create", "channel_credential", "ch/"+firstID, "backup")
	if created.ActorUsername != "admin" || created.ActorRole != "admin" || created.ActorUserID != 1 {
		t.Fatalf("create audit actor = %+v", created)
	}
	if len(createdSummary) != 5 || createdSummary["credential_name"] != "backup" ||
		createdSummary["enabled"] != true || createdSummary["position"] != float64(0) ||
		createdSummary["credentials_updated"] != true {
		t.Fatalf("create audit summary = %v", createdSummary)
	}
	metas, err := st.ListChannelCredentialMetadata("ch")
	if err != nil || len(metas) != 1 || metas[0].ID != firstID {
		t.Fatalf("stored credential metadata after create = %+v err=%v, want id %q", metas, err, firstID)
	}

	// Rename only: key_replaced is false and the target is the credential.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/ch/credentials/"+firstID, `{"name":"renamed"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH rename = %d body=%s", rr.Code, rr.Body)
	}
	renamed := credentialAuditRowByRequestID(t, st, rr.Header().Get("X-Request-Id"))
	assertCredentialAuditSuccess(t, renamed, http.MethodPatch, "/api/channels/{channel_id}/credentials/{credential_id}",
		"channel.credential.update", "channel_credential", "ch/"+firstID, "renamed")
	renamedSummary := decodeCredentialAuditSummary(t, renamed)
	if len(renamedSummary) != 5 || renamedSummary["credential_id"] != firstID ||
		renamedSummary["credential_name"] != "renamed" || renamedSummary["enabled"] != true ||
		renamedSummary["key_replaced"] != false || renamedSummary["credentials_updated"] != true {
		t.Fatalf("rename audit summary = %v", renamedSummary)
	}

	// Replace the key: key_replaced is true and the name is retained.
	replacement := "sk-audit-extra-replaced-SECRET"
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/ch/credentials/"+firstID,
		`{"api_key":"`+replacement+`"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH replace key = %d body=%s", rr.Code, rr.Body)
	}
	replaced := credentialAuditRowByRequestID(t, st, rr.Header().Get("X-Request-Id"))
	assertCredentialAuditSuccess(t, replaced, http.MethodPatch, "/api/channels/{channel_id}/credentials/{credential_id}",
		"channel.credential.update", "channel_credential", "ch/"+firstID, "renamed")
	replacedSummary := decodeCredentialAuditSummary(t, replaced)
	if len(replacedSummary) != 5 || replacedSummary["credential_id"] != firstID ||
		replacedSummary["credential_name"] != "renamed" || replacedSummary["enabled"] != true ||
		replacedSummary["key_replaced"] != true || replacedSummary["credentials_updated"] != true {
		t.Fatalf("replace-key audit summary = %v", replacedSummary)
	}

	// Add a second extra key for the reorder.
	secondKey := "sk-audit-extra-two-SECRET"
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"third","api_key":"`+secondKey+`"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST second credential = %d body=%s", rr.Code, rr.Body)
	}
	metas, err = st.ListChannelCredentialMetadata("ch")
	if err != nil || len(metas) != 2 {
		t.Fatalf("stored credential metadata after second create = %+v err=%v", metas, err)
	}
	var secondID string
	for _, meta := range metas {
		if meta.ID != firstID {
			secondID = meta.ID
		}
	}
	if secondID == "" {
		t.Fatalf("second credential id not found in %+v", metas)
	}

	// Reorder with descending ids so the request order differs from sorted
	// order; the audit summary must preserve the request order.
	order := []string{firstID, secondID}
	if firstID < secondID {
		order = []string{secondID, firstID}
	}
	orderBody, _ := json.Marshal(map[string]any{"credential_ids": order})
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPut, "/api/channels/ch/credentials/order", string(orderBody)))
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT order = %d body=%s", rr.Code, rr.Body)
	}
	reordered := credentialAuditRowByRequestID(t, st, rr.Header().Get("X-Request-Id"))
	assertCredentialAuditSuccess(t, reordered, http.MethodPut, "/api/channels/{channel_id}/credentials/order",
		"channel.credential.reorder", "channel", "ch", "Channel")
	reorderSummary := decodeCredentialAuditSummary(t, reordered)
	orderValue, ok := reorderSummary["credential_order"].([]any)
	if len(reorderSummary) != 2 || !ok || len(orderValue) != 2 ||
		orderValue[0] != order[0] || orderValue[1] != order[1] ||
		reorderSummary["credentials_updated"] != true {
		t.Fatalf("reorder audit summary = %v, want request order %v", reorderSummary, order)
	}

	// Delete the first extra key.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodDelete, "/api/channels/ch/credentials/"+firstID, ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE credential = %d body=%s", rr.Code, rr.Body)
	}
	deleted := credentialAuditRowByRequestID(t, st, rr.Header().Get("X-Request-Id"))
	assertCredentialAuditSuccess(t, deleted, http.MethodDelete, "/api/channels/{channel_id}/credentials/{credential_id}",
		"channel.credential.delete", "channel_credential", "ch/"+firstID, "renamed")
	deleteSummary := decodeCredentialAuditSummary(t, deleted)
	if len(deleteSummary) != 4 || deleteSummary["credential_id"] != firstID ||
		deleteSummary["credential_name"] != "renamed" || deleteSummary["deleted"] != true ||
		deleteSummary["credentials_updated"] != true {
		t.Fatalf("delete audit summary = %v", deleteSummary)
	}

	// A failed PATCH on the deleted id is classified with the same
	// channel_credential target type and channel/id identity as the success rows.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPatch, "/api/channels/ch/credentials/"+firstID, `{"name":"x"}`))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("PATCH deleted credential = %d body=%s, want 404", rr.Code, rr.Body)
	}
	failed := credentialAuditRowByRequestID(t, st, rr.Header().Get("X-Request-Id"))
	if failed.Action != "channel.credential.update" || failed.Outcome != "failure" ||
		failed.TargetType != "channel_credential" || failed.TargetID != "ch/"+firstID ||
		failed.TargetLabel != firstID || failed.ChangeSummaryJSON != "{}" {
		t.Fatalf("failed update audit row = %+v", failed)
	}

	raw := dumpOperationAudits(t, st)
	for _, secret := range []string{firstKey, secondKey, replacement, "sk-primary"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("operation audit rows leaked key %q: %s", secret, raw)
		}
	}
	if strings.Contains(raw, "api_key") {
		t.Fatalf("operation audit rows contain an api_key field: %s", raw)
	}
}
