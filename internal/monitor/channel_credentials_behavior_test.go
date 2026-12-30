package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

func findCredentialItem(items []channelCredentialItem, id string) (channelCredentialItem, bool) {
	for _, item := range items {
		if item.ID == id {
			return item, true
		}
	}
	return channelCredentialItem{}, false
}

func channelCredentialIDsByName(t *testing.T, st *store.Store, channelID string) map[string]string {
	t.Helper()
	metas, err := st.ListChannelCredentialMetadata(channelID)
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata() error = %v", err)
	}
	out := make(map[string]string, len(metas))
	for _, meta := range metas {
		out[meta.Name] = meta.ID
	}
	return out
}

func corruptChannelCredentialKey(t *testing.T, st *store.Store, channelID, credentialID, storedHint string) {
	t.Helper()
	// A well-formed envelope naming a key this installation does not have
	// cannot be decrypted, unlike arbitrary bytes which the local plaintext
	// storage mode returns verbatim.
	ciphertext := []byte("tlsec:v2:missing-key:AAAA")
	if _, err := st.EntClient().ExecContext(context.Background(),
		`UPDATE channel_credentials SET api_key_ciphertext = ?, api_key_hint = ? WHERE channel_id = ? AND id = ?`,
		ciphertext, storedHint, channelID, credentialID); err != nil {
		t.Fatalf("corrupt channel credential key: %v", err)
	}
}

func setChannelCredentialHint(t *testing.T, st *store.Store, channelID, credentialID, hint string) {
	t.Helper()
	if _, err := st.EntClient().ExecContext(context.Background(),
		`UPDATE channel_credentials SET api_key_hint = ? WHERE channel_id = ? AND id = ?`,
		hint, channelID, credentialID); err != nil {
		t.Fatalf("set channel credential hint: %v", err)
	}
}

func setChannelCredentialPositions(t *testing.T, st *store.Store, channelID string, positions map[string]int) {
	t.Helper()
	for id, position := range positions {
		if _, err := st.EntClient().ExecContext(context.Background(),
			`UPDATE channel_credentials SET position = ? WHERE channel_id = ? AND id = ?`,
			position, channelID, id); err != nil {
			t.Fatalf("set channel credential position: %v", err)
		}
	}
}

func TestChannelCredentialAPIHintsUseSafePolicyAndMetadataFallback(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)
	primaryHint := secretHint("sk-primary")
	if primaryHint != strings.Repeat("*", len("sk-primary")) {
		t.Fatalf("secretHint(short primary) = %q, want full masking", primaryHint)
	}

	// The primary key is decrypted for the channel view, so its hint is
	// recomputed from plaintext and the seeded old hint does not win.
	response := configurationRequest(handler, http.MethodGet, "/api/channels/ch", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET channel status = %d body=%s", response.Code, response.Body)
	}
	var channelPayload struct {
		APIKeyHint  string                  `json:"api_key_hint"`
		Credentials []channelCredentialItem `json:"credentials"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &channelPayload); err != nil {
		t.Fatalf("decode channel detail: %v", err)
	}
	if channelPayload.APIKeyHint != primaryHint || len(channelPayload.Credentials) != 1 ||
		channelPayload.Credentials[0].APIKeyHint != primaryHint {
		t.Fatalf("channel detail hints = %+v, want primary %q", channelPayload, primaryHint)
	}

	shortKey := "sk-short"
	longKey := "sk-extra-one-long-key"
	for _, tc := range []struct{ name, key string }{{"short", shortKey}, {"long", longKey}} {
		response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
			`{"name":"`+tc.name+`","api_key":"`+tc.key+`"}`)
		if response.Code != http.StatusOK {
			t.Fatalf("POST credential %s status = %d body=%s", tc.name, response.Code, response.Body)
		}
	}
	ids := channelCredentialIDsByName(t, st, "ch")
	shortID, longID := ids["short"], ids["long"]
	if shortID == "" || longID == "" {
		t.Fatalf("credential ids by name = %v, want short and long", ids)
	}

	// A stored legacy raw hint is replaced by the hint recomputed from the
	// readable key.
	setChannelCredentialHint(t, st, "ch", longID, "sk-legacy")
	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET credentials status = %d body=%s", response.Code, response.Body)
	}
	items := decodeCredentials(t, response.Body.Bytes())
	shortItem, _ := findCredentialItem(items, shortID)
	longItem, _ := findCredentialItem(items, longID)
	if shortItem.APIKeyHint != secretHint(shortKey) {
		t.Fatalf("short hint = %q, want %q", shortItem.APIKeyHint, secretHint(shortKey))
	}
	if longItem.APIKeyHint != secretHint(longKey) || longItem.APIKeyHint == strings.Repeat("*", len("sk-legacy")) {
		t.Fatalf("long hint = %q, want recomputed %q rather than stored legacy hint", longItem.APIKeyHint, secretHint(longKey))
	}

	// One unreadable row must not fail the list or the channel detail. Every
	// unreadable row falls back to its sanitized stored hint, while a readable
	// row still recomputes from plaintext even if its stored hint is stale.
	corruptChannelCredentialKey(t, st, "ch", shortID, "sk-raw1")
	setChannelCredentialHint(t, st, "ch", longID, "sk-stale-hint")
	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET credentials with bad key status = %d body=%s", response.Code, response.Body)
	}
	items = decodeCredentials(t, response.Body.Bytes())
	shortItem, _ = findCredentialItem(items, shortID)
	longItem, _ = findCredentialItem(items, longID)
	if shortItem.APIKeyHint != strings.Repeat("*", len("sk-raw1")) {
		t.Fatalf("unreadable credential hint = %q, want %q", shortItem.APIKeyHint, strings.Repeat("*", len("sk-raw1")))
	}
	if longItem.APIKeyHint != secretHint(longKey) {
		t.Fatalf("readable hint beside an unreadable row = %q, want recomputed %q", longItem.APIKeyHint, secretHint(longKey))
	}
	for _, secret := range []string{"sk-raw1", shortKey, longKey} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("GET credentials leaked %q: %s", secret, response.Body)
		}
	}
	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET channel detail with bad key status = %d body=%s", response.Code, response.Body)
	}
	if !strings.Contains(response.Body.String(), shortID) || !strings.Contains(response.Body.String(), longID) {
		t.Fatalf("channel detail omitted credentials: %s", response.Body)
	}
	for _, secret := range []string{"sk-raw1", shortKey, longKey} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("GET channel detail leaked %q: %s", secret, response.Body)
		}
	}

	// Display positions are contiguous even when stored positions have gaps.
	setChannelCredentialPositions(t, st, "ch", map[string]int{shortID: 5, longID: 2})
	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET credentials after position gap status = %d body=%s", response.Code, response.Body)
	}
	items = decodeCredentials(t, response.Body.Bytes())
	if len(items) != 3 || items[0].ID != "default" || items[0].Position != 0 {
		t.Fatalf("credentials = %+v, want primary at position 0", items)
	}
	if items[1].ID != longID || items[1].Position != 1 || items[2].ID != shortID || items[2].Position != 2 {
		t.Fatalf("ordered credentials = %+v, want %s at display position 1 and %s at 2", items, longID, shortID)
	}
}

func TestChannelCredentialHintFallbacks(t *testing.T) {
	cases := []struct {
		name, secret, stored, want string
	}{
		{name: "short plaintext fully masked", secret: "123456789012", stored: "sk-...xxxx", want: "************"},
		{name: "long plaintext keeps shape", secret: "sk-1234567890", stored: "raw", want: "sk-...7890"},
		{name: "empty secret sanitizes legacy hint", secret: "", stored: "sk-raw", want: "******"},
		{name: "whitespace secret sanitizes legacy hint", secret: "   ", stored: "sk-raw", want: "******"},
		{name: "empty secret keeps shaped hint", secret: "", stored: "sk-...wxyz", want: "sk-...wxyz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := channelCredentialHint(tc.secret, tc.stored); got != tc.want {
				t.Fatalf("channelCredentialHint(%q, %q) = %q, want %q", tc.secret, tc.stored, got, tc.want)
			}
		})
	}

	st, _, _ := credentialAPIHandlerFixture(t)
	if got := channelItemFromRecord(st, store.ChannelConfigRecord{
		ID: "ch", APIKeyCiphertext: []byte("sk-primary"), APIKeyHint: "sk-...mary",
	}, 0, 0).APIKeyHint; got != strings.Repeat("*", len("sk-primary")) {
		t.Fatalf("channelItemFromRecord decrypted hint = %q, want full mask", got)
	}
	if got := channelItemFromRecord(st, store.ChannelConfigRecord{
		ID: "ch", APIKeyHint: "sk-legacy",
	}, 0, 0).APIKeyHint; got != strings.Repeat("*", len("sk-legacy")) {
		t.Fatalf("channelItemFromRecord stored hint fallback = %q, want stars", got)
	}
}

func TestChannelCredentialAPIBadKeyStillAllowsProfileUpdateReorderDeleteAndKeyReplace(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)
	for _, extra := range []struct{ name, key string }{
		{"one", "sk-extra-one-long-key"},
		{"two", "sk-extra-two-long-key"},
	} {
		response := configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
			`{"name":"`+extra.name+`","api_key":"`+extra.key+`"}`)
		if response.Code != http.StatusOK {
			t.Fatalf("POST credential %s status = %d body=%s", extra.name, response.Code, response.Body)
		}
	}
	ids := channelCredentialIDsByName(t, st, "ch")
	oneID, twoID := ids["one"], ids["two"]
	if oneID == "" || twoID == "" {
		t.Fatalf("credential ids by name = %v, want one and two", ids)
	}

	// The unreadable row is skipped during duplicate comparison, while readable
	// rows still count and a genuinely new key is accepted.
	corruptChannelCredentialKey(t, st, "ch", oneID, "sk-raw-legacy")
	response := configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"dup","api_key":"sk-extra-two-long-key"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("POST duplicate of readable key status = %d body=%s, want 409", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"three","api_key":"sk-extra-three-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST new key beside unreadable row status = %d body=%s, want 200", response.Code, response.Body)
	}
	ids = channelCredentialIDsByName(t, st, "ch")
	threeID := ids["three"]
	if threeID == "" {
		t.Fatalf("credential ids by name = %v, want three", ids)
	}

	// Profile change needs no decryption of any existing key.
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+twoID,
		`{"name":"two-renamed","enabled":false}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH profile status = %d body=%s", response.Code, response.Body)
	}
	twoMeta, err := st.GetChannelCredentialMetadata("ch", twoID)
	if err != nil || twoMeta.Name != "two-renamed" || twoMeta.Enabled {
		t.Fatalf("updated profile = %+v err=%v", twoMeta, err)
	}
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+twoID,
		`{"api_key":"sk-extra-three-long-key"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("PATCH duplicate readable key status = %d body=%s, want 409", response.Code, response.Body)
	}

	// Replacing the unreadable row's key must succeed without decrypting it.
	replacement := "sk-extra-one-replaced-long-key"
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID,
		`{"api_key":"`+replacement+`"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH replace unreadable key status = %d body=%s", response.Code, response.Body)
	}
	replaced, err := st.GetChannelCredential("ch", oneID)
	if err != nil || string(replaced.APIKeyCiphertext) != replacement || replaced.APIKeyHint != secretHint(replacement) {
		t.Fatalf("replaced credential = %+v err=%v", replaced, err)
	}

	// Reorder and delete validate/use metadata only, even with a broken key.
	corruptChannelCredentialKey(t, st, "ch", twoID, "sk-raw-legacy")
	order := []string{threeID, oneID, twoID}
	orderBody, _ := json.Marshal(map[string]any{"credential_ids": order})
	response = configurationRequest(handler, http.MethodPut, "/api/channels/ch/credentials/order", string(orderBody))
	if response.Code != http.StatusOK {
		t.Fatalf("PUT order with bad key status = %d body=%s", response.Code, response.Body)
	}
	metas, err := st.ListChannelCredentialMetadata("ch")
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata() error = %v", err)
	}
	if len(metas) != 3 || metas[0].ID != threeID || metas[1].ID != oneID || metas[2].ID != twoID {
		t.Fatalf("reordered metadata = %+v, want %v", metas, order)
	}
	response = configurationRequest(handler, http.MethodDelete, "/api/channels/ch/credentials/"+twoID, "")
	if response.Code != http.StatusOK {
		t.Fatalf("DELETE credential with bad key status = %d body=%s", response.Code, response.Body)
	}
	metas, err = st.ListChannelCredentialMetadata("ch")
	if err != nil || len(metas) != 2 {
		t.Fatalf("metadata after delete = %+v err=%v, want 2 rows", metas, err)
	}
}

func TestChannelCredentialAPIDuplicateKeysReturn409(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)

	response := configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"dup-primary","api_key":"sk-primary"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), channelCredentialDuplicateKeyMessage) {
		t.Fatalf("POST duplicate primary = %d body=%s, want 409", response.Code, response.Body)
	}
	if extras, err := st.ListChannelCredentials("ch"); err != nil || len(extras) != 0 {
		t.Fatalf("extras after rejected duplicate = %+v err=%v, want none", extras, err)
	}

	for _, extra := range []struct{ name, key string }{
		{"one", "sk-extra-one-long-key"},
		{"two", "sk-extra-two-long-key"},
	} {
		response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
			`{"name":"`+extra.name+`","api_key":"`+extra.key+`"}`)
		if response.Code != http.StatusOK {
			t.Fatalf("POST credential %s status = %d body=%s", extra.name, response.Code, response.Body)
		}
	}
	ids := channelCredentialIDsByName(t, st, "ch")
	oneID, twoID := ids["one"], ids["two"]
	if oneID == "" || twoID == "" {
		t.Fatalf("credential ids by name = %v, want one and two", ids)
	}

	response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"dup-extra","api_key":"sk-extra-two-long-key"}`)
	if response.Code != http.StatusConflict || strings.Contains(response.Body.String(), "sk-extra-two-long-key") {
		t.Fatalf("POST duplicate extra = %d body=%s, want non-leaking 409", response.Code, response.Body)
	}
	if extras, err := st.ListChannelCredentials("ch"); err != nil || len(extras) != 2 {
		t.Fatalf("extras after rejected extra duplicate = %d err=%v, want 2", len(extras), err)
	}

	// PATCH rejects both the primary key and another extra's key before changing
	// anything, including the profile fields in the same request.
	for _, tc := range []struct{ name, body string }{
		{"primary", `{"name":"should-not-stick","api_key":"sk-primary"}`},
		{"other extra", `{"name":"should-not-stick","api_key":"sk-extra-two-long-key"}`},
	} {
		response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID, tc.body)
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), channelCredentialDuplicateKeyMessage) {
			t.Fatalf("PATCH duplicate %s = %d body=%s, want 409", tc.name, response.Code, response.Body)
		}
		for _, secret := range []string{"sk-primary", "sk-extra-two-long-key"} {
			if strings.Contains(response.Body.String(), secret) {
				t.Fatalf("PATCH duplicate %s leaked %q: %s", tc.name, secret, response.Body)
			}
		}
	}
	oneMeta, err := st.GetChannelCredentialMetadata("ch", oneID)
	if err != nil || oneMeta.Name != "one" {
		t.Fatalf("profile after rejected duplicate PATCH = %+v err=%v", oneMeta, err)
	}

	// Replacing with its own current key is not a duplicate and reports no key
	// change; a genuinely new key becomes visible to later duplicate checks.
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID,
		`{"api_key":"sk-extra-one-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH own key status = %d body=%s", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID,
		`{"api_key":"sk-extra-one-replaced-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH new key status = %d body=%s", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+twoID,
		`{"api_key":"sk-extra-one-replaced-long-key"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("PATCH replaced key duplicate status = %d body=%s, want 409", response.Code, response.Body)
	}
}

func TestChannelCredentialAPIFieldAndMethodValidation(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)

	// Nothing is the primary key's 400 when the method itself is unsupported.
	response := configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials/default", "")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "PATCH, DELETE" {
		t.Fatalf("GET default = %d allow=%q body=%s, want 405 Allow PATCH, DELETE", response.Code, response.Header().Get("Allow"), response.Body)
	}
	if strings.Contains(response.Body.String(), "primary key") {
		t.Fatalf("GET default returned the primary-key error: %s", response.Body)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut} {
		response = configurationRequest(handler, method, "/api/channels/ch/credentials/extra", "")
		if response.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s credential = %d body=%s, want 405", method, response.Code, response.Body)
		}
	}
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		response = configurationRequest(handler, method, "/api/channels/ch/credentials/default", "")
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s default = %d body=%s, want 400", method, response.Code, response.Body)
		}
	}

	response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"one","api_key":"sk-extra-one-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST credential status = %d body=%s", response.Code, response.Body)
	}
	oneID := channelCredentialIDsByName(t, st, "ch")["one"]
	if oneID == "" {
		t.Fatal("created credential id not found")
	}

	for _, body := range []string{`{}`, `{"api_key":""}`, `{"api_key":"   "}`, `{"unknown":true}`} {
		response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID, body)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), channelCredentialNoFieldsMessage) {
			t.Fatalf("PATCH %s = %d body=%s, want 400 %q", body, response.Code, response.Body, channelCredentialNoFieldsMessage)
		}
	}
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID,
		`{"name":"renamed","unknown":true}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH name with unknown sibling status = %d body=%s", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID,
		`{"api_key":"","enabled":false}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH empty api_key with enabled status = %d body=%s", response.Code, response.Body)
	}
	oneMeta, err := st.GetChannelCredentialMetadata("ch", oneID)
	if err != nil || oneMeta.Name != "renamed" || oneMeta.Enabled {
		t.Fatalf("updated metadata = %+v err=%v", oneMeta, err)
	}

	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/missing", `{"name":"x"}`)
	if response.Code != http.StatusNotFound {
		t.Fatalf("PATCH missing credential = %d body=%s, want 404", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodDelete, "/api/channels/ch/credentials/missing", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing credential = %d body=%s, want 404", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodGet, "/api/channels/missing/credentials", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("GET missing channel credentials = %d body=%s, want 404", response.Code, response.Body)
	}

	for _, tc := range []struct {
		name, body, want string
	}{
		{"missing key", `{}`, "api_key is required"},
		{"name only", `{"name":"no-key"}`, "api_key is required"},
		{"malformed", `{`, "invalid credential payload"},
	} {
		response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials", tc.body)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), tc.want) {
			t.Fatalf("POST %s = %d body=%s, want 400 %q", tc.name, response.Code, response.Body, tc.want)
		}
	}
	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch/credentials/"+oneID, `{`)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid credential payload") {
		t.Fatalf("PATCH malformed = %d body=%s, want 400", response.Code, response.Body)
	}

	response = configurationRequest(handler, http.MethodGet, "/api/channels/ch/credentials/order", "")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodPut {
		t.Fatalf("GET order = %d allow=%q body=%s, want 405 Allow PUT", response.Code, response.Header().Get("Allow"), response.Body)
	}
	response = configurationRequest(handler, http.MethodPut, "/api/channels/ch/credentials/order", `{`)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid credential order payload") {
		t.Fatalf("PUT malformed order = %d body=%s, want 400", response.Code, response.Body)
	}
	response = configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"two","api_key":"sk-extra-two-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST second credential status = %d body=%s", response.Code, response.Body)
	}
	twoID := channelCredentialIDsByName(t, st, "ch")["two"]
	if twoID == "" {
		t.Fatal("second credential id not found")
	}
	for _, tc := range []struct{ name, body, want string }{
		{"wrong count", `{"credential_ids":[]}`, "must name all 2 extra keys"},
		{"unknown id", `{"credential_ids":["missing-id","` + oneID + `"]}`, `credential "missing-id" does not belong to channel`},
		{"duplicate id", `{"credential_ids":["` + oneID + `","` + oneID + `"]}`, "appears more than once"},
	} {
		response = configurationRequest(handler, http.MethodPut, "/api/channels/ch/credentials/order", tc.body)
		var envelope struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("PUT order %s decode error envelope: %v (body=%s)", tc.name, err, response.Body)
		}
		if response.Code != http.StatusBadRequest || !strings.Contains(envelope.Error, tc.want) {
			t.Fatalf("PUT order %s = %d error=%q, want 400 containing %q", tc.name, response.Code, envelope.Error, tc.want)
		}
		if strings.Contains(response.Body.String(), "sk-extra-one-long-key") {
			t.Fatalf("PUT order %s leaked key material: %s", tc.name, response.Body)
		}
	}
	response = configurationRequest(handler, http.MethodPut, "/api/channels/ch/credentials/order",
		`{"credential_ids":["`+twoID+`","`+oneID+`"]}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PUT valid order status = %d body=%s", response.Code, response.Body)
	}
}

func TestChannelCredentialAPIRejectsOversizedBodies(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)
	response := configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"one","api_key":"sk-extra-one-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST credential status = %d body=%s", response.Code, response.Body)
	}
	oneID := channelCredentialIDsByName(t, st, "ch")["one"]
	if oneID == "" {
		t.Fatal("created credential id not found")
	}
	big := strings.Repeat("a", 2<<20)
	cases := []struct {
		name, method, path, body string
	}{
		{"create", http.MethodPost, "/api/channels/ch/credentials", `{"api_key":"` + big + `"}`},
		{"update", http.MethodPatch, "/api/channels/ch/credentials/" + oneID, `{"api_key":"` + big + `"}`},
		{"order", http.MethodPut, "/api/channels/ch/credentials/order", `{"credential_ids":["` + big + `"]}`},
	}
	for _, tc := range cases {
		response = configurationRequest(handler, tc.method, tc.path, tc.body)
		if response.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s oversized body = %d, want 413", tc.name, response.Code)
		}
	}
}

func TestChannelCredentialStoreErrorMapping(t *testing.T) {
	validationErr := &store.ChannelCredentialValidationError{Field: "api_key", Message: "api key is required"}
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{name: "missing row", err: sql.ErrNoRows, wantStatus: http.StatusNotFound, wantBody: "credential not found"},
		{name: "validation", err: validationErr, wantStatus: http.StatusBadRequest, wantBody: "api key is required"},
		{name: "internal", err: errors.New("sql: decrypt channel sk-secret failed"), wantStatus: http.StatusInternalServerError, wantBody: "failed to create channel credential"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/channels/ch/credentials", nil)
			writeChannelCredentialStoreError(recorder, request, tc.err, "credential not found", "failed to create channel credential")
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
			if !strings.Contains(recorder.Body.String(), tc.wantBody) {
				t.Fatalf("body = %s, want %q", recorder.Body.String(), tc.wantBody)
			}
			for _, leak := range []string{"sql:", "sk-secret", "decrypt"} {
				if strings.Contains(recorder.Body.String(), leak) {
					t.Fatalf("error response leaked %q: %s", leak, recorder.Body.String())
				}
			}
		})
	}
}

func TestChannelCredentialMetadataReadErrorsAreLogged500(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)
	if _, err := st.EntClient().ExecContext(context.Background(), `DROP TABLE channel_credentials`); err != nil {
		t.Fatalf("drop channel_credentials table: %v", err)
	}
	cases := []struct {
		name, method, path, body, wantBody string
	}{
		{"list", http.MethodGet, "/api/channels/ch/credentials", "", "failed to load channel credentials"},
		{"channel detail", http.MethodGet, "/api/channels/ch", "", "failed to load channel credentials"},
		{"create", http.MethodPost, "/api/channels/ch/credentials", `{"name":"x","api_key":"sk-new-key-long"}`, "failed to create channel credential"},
		{"update metadata", http.MethodPatch, "/api/channels/ch/credentials/missing-id", `{"name":"x"}`, "failed to load channel credential"},
		{"delete metadata", http.MethodDelete, "/api/channels/ch/credentials/missing-id", "", "failed to load channel credential"},
		{"order", http.MethodPut, "/api/channels/ch/credentials/order", `{"credential_ids":[]}`, "failed to reorder channel credentials"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := configurationRequest(handler, tc.method, tc.path, tc.body)
			if response.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d body=%s, want 500", response.Code, response.Body)
			}
			if !strings.Contains(response.Body.String(), tc.wantBody) {
				t.Fatalf("body = %s, want %q", response.Body.String(), tc.wantBody)
			}
			for _, leak := range []string{"no such table", "channel_credentials", "sql"} {
				if strings.Contains(response.Body.String(), leak) {
					t.Fatalf("error response leaked %q: %s", leak, response.Body.String())
				}
			}
		})
	}
}

func TestChannelPatchPrimaryKeyRejectsExistingExtraKey(t *testing.T) {
	st, _, handler := credentialAPIHandlerFixture(t)
	response := configurationRequest(handler, http.MethodPost, "/api/channels/ch/credentials",
		`{"name":"backup","api_key":"sk-extra-one-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("POST extra key status = %d body=%s", response.Code, response.Body)
	}
	before, err := st.GetChannelConfig("ch")
	if err != nil {
		t.Fatal(err)
	}

	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch",
		`{"api_key":"sk-extra-one-long-key"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), channelCredentialDuplicateKeyMessage) {
		t.Fatalf("PATCH primary to existing extra key = %d body=%s, want 409", response.Code, response.Body)
	}
	after, err := st.GetChannelConfig("ch")
	if err != nil {
		t.Fatal(err)
	}
	if string(after.APIKeyCiphertext) != string(before.APIKeyCiphertext) {
		t.Fatalf("primary key changed on rejected PATCH: got %q", string(after.APIKeyCiphertext))
	}

	response = configurationRequest(handler, http.MethodPatch, "/api/channels/ch",
		`{"api_key":"sk-new-primary-long-key"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH primary to a fresh key = %d body=%s, want 200", response.Code, response.Body)
	}
	after, err = st.GetChannelConfig("ch")
	if err != nil {
		t.Fatal(err)
	}
	if string(after.APIKeyCiphertext) != "sk-new-primary-long-key" {
		t.Fatalf("primary key after PATCH = %q", string(after.APIKeyCiphertext))
	}
}
