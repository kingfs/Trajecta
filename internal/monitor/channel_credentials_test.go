package monitor

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
)

func credentialAPIHandlerFixture(t *testing.T) (*store.Store, *router.Router, http.Handler) {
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
		APIKeyHint:       "sk-...mary",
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
	return st, rtr, channelDetailAPIHandler(st, rtr, svc)
}

func decodeCredentials(t *testing.T, body []byte) []channelCredentialItem {
	t.Helper()
	var response struct {
		Credentials []channelCredentialItem `json:"credentials"`
		Items       []channelCredentialItem `json:"items"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode credentials response: %v (body=%s)", err, body)
	}
	if len(response.Credentials) > 0 {
		return response.Credentials
	}
	return response.Items
}

func TestChannelCredentialAPIAddsReordersDeletesExtraKeys(t *testing.T) {
	st, rtr, handler := credentialAPIHandlerFixture(t)

	// The primary key is synthesized as "default" even before extras exist.
	response := configurationRequest(handler, http.MethodGet, "/api/channels/ch", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET channel status = %d body=%s", response.Code, response.Body)
	}
	var channelPayload struct {
		Credentials []channelCredentialItem `json:"credentials"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &channelPayload); err != nil {
		t.Fatalf("decode channel: %v", err)
	}
	if len(channelPayload.Credentials) != 1 || channelPayload.Credentials[0].ID != "default" ||
		!channelPayload.Credentials[0].Primary || channelPayload.Credentials[0].State != "active" {
		t.Fatalf("initial credentials = %+v, want one active primary", channelPayload.Credentials)
	}

	response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"backup","api_key":"sk-extra-one"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST credential status = %d body=%s", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"third","api_key":"sk-extra-two"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST second credential status = %d body=%s", response.Code, response.Body)
	}
	extras, err := st.ListChannelCredentials("ch")
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	if len(extras) != 2 {
		t.Fatalf("stored extras = %d, want 2", len(extras))
	}
	if len(rtr.Targets()) != 3 {
		t.Fatalf("router targets = %d, want 3 (primary + two extras)", len(rtr.Targets()))
	}

	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET credentials status = %d body=%s", response.Code, response.Body)
	}
	items := decodeCredentials(t, response.Body.Bytes())
	if len(items) != 3 || !items[0].Primary || items[0].State != "active" {
		t.Fatalf("credentials = %+v, want active primary plus two extras", items)
	}
	if items[1].ID != extras[0].ID || items[1].State != "standby" || items[1].Name != "backup" {
		t.Fatalf("first extra = %+v, want standby backup", items[1])
	}

	// A provider-classified quota failure on the primary key must surface as a
	// quota_rested row with its cooldown end, and the first extra becomes the
	// active key.
	var primaryTarget string
	for _, target := range rtr.Targets() {
		if target.CredentialID == "default" {
			primaryTarget = target.ID
		}
	}
	if primaryTarget == "" {
		t.Fatal("router has no primary credential target")
	}
	until := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	if !rtr.MarkCredentialQuotaExhausted(primaryTarget, until, "quota", "provider quota spent") {
		t.Fatal("MarkCredentialQuotaExhausted() returned false")
	}
	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials", "")
	items = decodeCredentials(t, response.Body.Bytes())
	if items[0].State != "quota_rested" || items[0].QuotaRestUntil == nil || items[0].QuotaRestReason != "provider quota spent" {
		t.Fatalf("rested primary = %+v, want quota_rested with end and reason", items[0])
	}
	if items[1].State != "active" {
		t.Fatalf("backup state after primary rest = %q, want active", items[1].State)
	}

	// Reorder the two extras; the primary stays first.
	reordered := []string{extras[1].ID, extras[0].ID}
	orderBody, _ := json.Marshal(map[string]any{"credential_ids": reordered})
	response = configurationRequest(handler, http.MethodPut, "/api/channels/ch/credentials/order", string(orderBody))
	if response.Code != http.StatusOK {
		t.Fatalf("PUT order status = %d body=%s", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials", "")
	items = decodeCredentials(t, response.Body.Bytes())
	if items[1].ID != reordered[0] || items[2].ID != reordered[1] {
		t.Fatalf("reordered credentials = %+v, want extras %v", items, reordered)
	}

	// Disable one extra and replace the other's key; no plaintext is returned.
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+reordered[0],
		`{"enabled":false,"name":"paused"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH disable status = %d body=%s", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials", "")
	items = decodeCredentials(t, response.Body.Bytes())
	if items[1].State != "disabled" || items[1].Name != "paused" {
		t.Fatalf("disabled extra = %+v, want disabled paused", items[1])
	}
	if updated, err := st.GetChannelCredential("ch", reordered[0]); err != nil || updated.Enabled {
		t.Fatalf("stored disabled credential = %+v, err=%v", updated, err)
	}

	// Deleting the primary is rejected; deleting extras is allowed and the
	// channel falls back to a single-target shape when no extras remain.
	response = configurationRequest(handler, http.MethodDelete, "/api/channels/ch/credentials/default", "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("DELETE primary status = %d body=%s, want 400", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodDelete, "/api/channels/ch/credentials/"+reordered[0], "")
	if response.Code != http.StatusOK {
		t.Fatalf("DELETE extra status = %d body=%s", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodDelete, "/api/channels/ch/credentials/"+reordered[1], "")
	if response.Code != http.StatusOK {
		t.Fatalf("DELETE last extra status = %d body=%s", response.Code, response.Body)
	}
	if len(rtr.Targets()) != 1 || rtr.Targets()[0].ID != "ch" {
		t.Fatalf("router targets after removing extras = %+v, want legacy single target", rtr.Targets())
	}
}

func TestChannelCredentialAPIPlanChangeRejectsIncompatibleExtras(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)
	// Add an extra under the pay-as-you-go OpenRouter key; changing the channel
	// to a plan with a key prefix that this extra violates must be rejected.
	response := configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"extra","api_key":"sk-extra"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST credential status = %d body=%s", response.Code, response.Body)
	}
	// OpenRouter has no prefix plans, so use a fixture channel with a plan
	// that enforces one to exercise the all-keys validation path.
	record, err := st.GetChannelConfig("ch")
	if err != nil {
		t.Fatal(err)
	}
	record.ProviderPreset = "alibaba"
	record.Plan = ""
	record.APIKeyCiphertext = []byte("sk-sp-main")
	if _, err := st.UpsertChannelConfig(record); err != nil {
		t.Fatal(err)
	}
	// An edit that does not change the plan must not revalidate existing extra
	// keys (an imported legacy extra may not match the current plan prefix).
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch", `{"name":"Renamed"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("rename with existing extra key status = %d body=%s, want 200", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch",
		`{"provider_preset":"alibaba","api_key":"sk-sp-main","plan":"coding"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("plan change with incompatible extra key status = %d body=%s, want 400", response.Code, response.Body)
	}
	saved, err := st.GetChannelConfig("ch")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Plan != "" {
		t.Fatalf("failed plan change persisted plan=%q", saved.Plan)
	}
}
