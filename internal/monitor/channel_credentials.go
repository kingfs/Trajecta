package monitor

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/redaction"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	pkgupstream "github.com/kingfs/Trajecta/pkg/upstream"
)

const (
	channelCredentialDuplicateKeyMessage = "api key already exists in this channel"
	channelCredentialNoFieldsMessage     = "no credential fields to update"
)

// channelCredentialItem is one API key as the Monitor renders it. The primary
// key (channel_configs.api_key_ciphertext) is synthesized as id "default" and
// always comes first; channel_credentials holds the additional keys.
type channelCredentialItem struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	APIKeyHint      string     `json:"api_key_hint"`
	Enabled         bool       `json:"enabled"`
	Position        int        `json:"position"`
	Primary         bool       `json:"primary"`
	State           string     `json:"state"`
	QuotaRestUntil  *time.Time `json:"quota_rest_until,omitempty"`
	QuotaRestReason string     `json:"quota_rest_reason,omitempty"`
}

type channelCredentialsResponse struct {
	Items []channelCredentialItem `json:"items"`
}

func populateChannelCredentials(st *store.Store, rtr *router.Router, record store.ChannelConfigRecord, item *channelItem) error {
	if st == nil || item == nil {
		return nil
	}
	items, err := channelCredentialItems(st, rtr, record)
	if err != nil {
		return err
	}
	item.Credentials = items
	return nil
}

type channelCredentialRequest struct {
	Name    *string `json:"name"`
	APIKey  *string `json:"api_key"`
	Enabled *bool   `json:"enabled"`
}

type channelCredentialOrderRequest struct {
	CredentialIDs []string `json:"credential_ids"`
}

// channelCredentialItems merges the persisted key rows with the router's live
// drain/rest state. Metadata is the source of truth for the list: rendering it
// must not depend on decrypting every key, because one legacy or imported row
// with unreadable ciphertext would otherwise fail the whole channel view.
// Decryption is attempted only to recompute hints from plaintext; when it fails
// the stored hint is sanitized and shown instead. A nil router (configuration
// write responses, CLI-less tests) still produces the configured order with the
// primary active.
func channelCredentialItems(st *store.Store, rtr *router.Router, record store.ChannelConfigRecord) ([]channelCredentialItem, error) {
	extras, err := st.ListChannelCredentialMetadata(record.ID)
	if err != nil {
		return nil, err
	}
	// Best-effort plaintext fetch for safe hints. A failure means at least one
	// row cannot be decrypted; that row falls back to its stored hint while
	// readable rows still recompute from plaintext.
	decrypted := make(map[string]string, len(extras))
	for _, extra := range extras {
		stored, decryptErr := st.GetChannelCredential(record.ID, extra.ID)
		if decryptErr == nil && len(stored.APIKeyCiphertext) > 0 {
			decrypted[extra.ID] = string(stored.APIKeyCiphertext)
		}
	}
	statuses := map[string]router.CredentialRuntimeStatus{}
	if rtr != nil {
		for _, status := range rtr.CredentialRuntimeStatuses() {
			if status.ChannelID != record.ID {
				continue
			}
			statuses[status.CredentialID] = status
		}
	}
	hasRuntime := len(statuses) > 0
	items := make([]channelCredentialItem, 0, len(extras)+1)
	items = append(items, credentialRuntimeItem(
		record,
		channelCredentialHint(string(record.APIKeyCiphertext), record.APIKeyHint),
		"", true, "default", 0, true, statuses["default"], hasRuntime,
	))
	for index, extra := range extras {
		hint := redaction.SanitizeStoredAPIKeyHint(extra.APIKeyHint)
		if plaintext, ok := decrypted[extra.ID]; ok {
			hint = secretHint(plaintext)
		}
		// The rendered position is the contiguous pool rank, not the stored
		// value: legacy rows and interrupted writes can leave gaps in position.
		items = append(items, credentialRuntimeItem(
			record, hint, extra.Name, extra.Enabled, extra.ID, index+1, false, statuses[extra.ID], hasRuntime,
		))
	}
	return items, nil
}

// channelCredentialHint picks the safest operator-facing hint: plaintext from
// a decrypted key wins whenever it is available; a record with no key material
// falls back to its stored hint, sanitized because older rows may hold a raw
// short key there.
func channelCredentialHint(secret, storedHint string) string {
	if strings.TrimSpace(secret) != "" {
		return secretHint(secret)
	}
	return redaction.SanitizeStoredAPIKeyHint(storedHint)
}

func credentialRuntimeItem(record store.ChannelConfigRecord, hint, name string, enabled bool, id string, position int, primary bool, status router.CredentialRuntimeStatus, hasRuntime bool) channelCredentialItem {
	item := channelCredentialItem{
		ID:         id,
		Name:       name,
		APIKeyHint: hint,
		Enabled:    enabled,
		Position:   position,
		Primary:    primary,
		State:      "standby",
	}
	if !record.Enabled || (!primary && !enabled) {
		item.State = "disabled"
		return item
	}
	if hasRuntime {
		if status.RestUntil.After(time.Now()) {
			item.State = "quota_rested"
			until := status.RestUntil
			item.QuotaRestUntil = &until
			item.QuotaRestReason = status.RestReason
			return item
		}
		if status.Active {
			item.State = "active"
			return item
		}
		// Fall through for a key the router knows but did not choose: standby.
		return item
	}
	// No router snapshot (write response or tests): the primary is the first
	// key and therefore active; extras are configured and standing by.
	if primary {
		item.State = "active"
	}
	return item
}

func loadChannelCredentialBase(st *store.Store, w http.ResponseWriter, r *http.Request, channelID string) (store.ChannelConfigRecord, bool) {
	record, err := st.GetChannelConfig(channelID)
	if err != nil {
		writeChannelCredentialStoreError(w, r, err, "channel not found", "failed to load channel")
		return store.ChannelConfigRecord{}, false
	}
	return record, true
}

// writeChannelCredentialLoadError reports a read-side failure while building a
// channel's credential list. The raw store error is logged, never returned.
func writeChannelCredentialLoadError(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "load channel credentials failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load channel credentials"})
}

// writeChannelCredentialStoreError maps store errors to the credential API's
// status codes: missing rows are 404, store input validation is a safe 400,
// and everything else (SQL, encryption) is a logged 500 with a fixed message so
// internal details and key material never reach the response.
func writeChannelCredentialStoreError(w http.ResponseWriter, r *http.Request, err error, notFoundMessage, internalMessage string) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": notFoundMessage})
	case store.IsChannelCredentialValidationError(err):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		slog.ErrorContext(r.Context(), "channel credential store operation failed", "error", err, "response", internalMessage)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": internalMessage})
	}
}

// channelCredentialKeyInUse reports whether candidate already belongs to the
// channel. The primary key and every readable extra key are compared, skipping
// excludeCredentialID (the credential a PATCH is replacing). A row whose key
// cannot be decrypted is skipped: an unreadable legacy key must never block
// adding or rotating another key.
func channelCredentialKeyInUse(st *store.Store, record store.ChannelConfigRecord, candidate, excludeCredentialID string) (bool, error) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return false, nil
	}
	if strings.TrimSpace(string(record.APIKeyCiphertext)) == candidate {
		return true, nil
	}
	return channelExtraCredentialKeyInUse(st, record.ID, candidate, excludeCredentialID)
}

// channelExtraCredentialKeyInUse checks only the channel's extra credentials.
// The channel PATCH path already holds the candidate primary key, so it must
// compare that key against the extra rows without treating the primary itself
// as a collision.
func channelExtraCredentialKeyInUse(st *store.Store, channelID, candidate, excludeCredentialID string) (bool, error) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return false, nil
	}
	metas, err := st.ListChannelCredentialMetadata(channelID)
	if err != nil {
		return false, err
	}
	for _, meta := range metas {
		if meta.ID == excludeCredentialID {
			continue
		}
		extra, err := st.GetChannelCredential(channelID, meta.ID)
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(extra.APIKeyCiphertext)) == candidate {
			return true, nil
		}
	}
	return false, nil
}

func handleChannelCredentials(w http.ResponseWriter, r *http.Request, st *store.Store, rtr *router.Router, channelID string) {
	switch r.Method {
	case http.MethodGet:
		record, ok := loadChannelCredentialBase(st, w, r, channelID)
		if !ok {
			return
		}
		items, err := channelCredentialItems(st, rtr, record)
		if err != nil {
			writeChannelCredentialStoreError(w, r, err, "channel not found", "failed to load channel credentials")
			return
		}
		writeJSON(w, http.StatusOK, channelCredentialsResponse{Items: items})
	case http.MethodPost:
		record, ok := loadChannelCredentialBase(st, w, r, channelID)
		if !ok {
			return
		}
		var req channelCredentialRequest
		if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid credential payload"})
			return
		}
		apiKey := ""
		if req.APIKey != nil {
			apiKey = strings.TrimSpace(*req.APIKey)
		}
		if apiKey == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "api_key is required"})
			return
		}
		if err := pkgupstream.ValidatePlanCredential(record.ProviderPreset, record.Plan, apiKey); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		duplicate, err := channelCredentialKeyInUse(st, record, apiKey, "")
		if err != nil {
			writeChannelCredentialStoreError(w, r, err, "channel not found", "failed to create channel credential")
			return
		}
		if duplicate {
			writeJSON(w, http.StatusConflict, map[string]string{"error": channelCredentialDuplicateKeyMessage})
			return
		}
		name := ""
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		created, err := st.CreateChannelCredential(store.ChannelCredentialRecord{
			ChannelID:        channelID,
			Name:             name,
			APIKeyCiphertext: []byte(apiKey),
			APIKeyHint:       secretHint(apiKey),
			Enabled:          enabled,
			Position:         -1,
		})
		if err != nil {
			writeChannelCredentialStoreError(w, r, err, "channel not found", "failed to create channel credential")
			return
		}
		label := created.Name
		if label == "" {
			label = created.ID
		}
		opaudit.SetTarget(r.Context(), "channel_credential", channelID+"/"+created.ID, label)
		opaudit.SetChangeSummary(r.Context(), map[string]any{
			"credential_id":       created.ID,
			"credential_name":     created.Name,
			"enabled":             created.Enabled,
			"position":            created.Position,
			"credentials_updated": true,
		})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func handleChannelCredential(w http.ResponseWriter, r *http.Request, st *store.Store, channelID, credentialID string) {
	credentialID = strings.TrimSpace(credentialID)
	if r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "PATCH, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if credentialID == "" {
		http.NotFound(w, r)
		return
	}
	if credentialID == "default" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the primary key is edited through the channel api_key field"})
		return
	}
	record, ok := loadChannelCredentialBase(st, w, r, channelID)
	if !ok {
		return
	}
	existing, err := st.GetChannelCredentialMetadata(channelID, credentialID)
	if err != nil {
		writeChannelCredentialStoreError(w, r, err, "credential not found", "failed to load channel credential")
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var req channelCredentialRequest
		if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid credential payload"})
			return
		}
		apiKey := ""
		if req.APIKey != nil {
			apiKey = strings.TrimSpace(*req.APIKey)
		}
		replaceKey := apiKey != ""
		if req.Name == nil && req.Enabled == nil && !replaceKey {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": channelCredentialNoFieldsMessage})
			return
		}
		keyReplaced := false
		if replaceKey {
			if err := pkgupstream.ValidatePlanCredential(record.ProviderPreset, record.Plan, apiKey); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			duplicate, err := channelCredentialKeyInUse(st, record, apiKey, credentialID)
			if err != nil {
				writeChannelCredentialStoreError(w, r, err, "credential not found", "failed to update channel credential")
				return
			}
			if duplicate {
				writeJSON(w, http.StatusConflict, map[string]string{"error": channelCredentialDuplicateKeyMessage})
				return
			}
			// A readable old key tells us whether the value really changes; an
			// unreadable old row is replaced regardless, without decrypting it.
			if current, err := st.GetChannelCredential(channelID, credentialID); err == nil {
				keyReplaced = strings.TrimSpace(string(current.APIKeyCiphertext)) != apiKey
			} else {
				keyReplaced = true
			}
			if _, err := st.ReplaceChannelCredentialKey(channelID, credentialID, apiKey, secretHint(apiKey)); err != nil {
				writeChannelCredentialStoreError(w, r, err, "credential not found", "failed to update channel credential")
				return
			}
		}
		name := existing.Name
		if req.Name != nil {
			name = strings.TrimSpace(*req.Name)
		}
		enabled := existing.Enabled
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		updated, err := st.UpdateChannelCredentialProfile(channelID, credentialID, &name, &enabled, nil)
		if err != nil {
			writeChannelCredentialStoreError(w, r, err, "credential not found", "failed to update channel credential")
			return
		}
		label := updated.Name
		if label == "" {
			label = credentialID
		}
		opaudit.SetTarget(r.Context(), "channel_credential", channelID+"/"+credentialID, label)
		opaudit.SetChangeSummary(r.Context(), map[string]any{
			"credential_id":       updated.ID,
			"credential_name":     updated.Name,
			"enabled":             updated.Enabled,
			"key_replaced":        keyReplaced,
			"credentials_updated": true,
		})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case http.MethodDelete:
		if err := st.DeleteChannelCredential(channelID, credentialID); err != nil {
			writeChannelCredentialStoreError(w, r, err, "credential not found", "failed to delete channel credential")
			return
		}
		label := existing.Name
		if label == "" {
			label = credentialID
		}
		opaudit.SetTarget(r.Context(), "channel_credential", channelID+"/"+credentialID, label)
		opaudit.SetChangeSummary(r.Context(), map[string]any{
			"credential_id":       credentialID,
			"credential_name":     existing.Name,
			"deleted":             true,
			"credentials_updated": true,
		})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func handleChannelCredentialOrder(w http.ResponseWriter, r *http.Request, st *store.Store, channelID string) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", http.MethodPut)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	record, ok := loadChannelCredentialBase(st, w, r, channelID)
	if !ok {
		return
	}
	var req channelCredentialOrderRequest
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid credential order payload"})
		return
	}
	if err := st.UpdateChannelCredentialPositions(channelID, req.CredentialIDs); err != nil {
		writeChannelCredentialStoreError(w, r, err, "channel not found", "failed to reorder channel credentials")
		return
	}
	opaudit.SetTarget(r.Context(), "channel", channelID, record.Name)
	opaudit.SetChangeSummary(r.Context(), map[string]any{
		"credential_order":    req.CredentialIDs,
		"credentials_updated": true,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
