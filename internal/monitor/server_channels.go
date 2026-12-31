// Channel configuration and channel model endpoints: the handlers the monitor UI writes
// through, and the helpers that enrich a stored channel or model row with the analytics
// and effective-service facts the UI displays.

package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	pkgupstream "github.com/kingfs/Trajecta/pkg/upstream"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

func decodeChannelProbeRequest(w http.ResponseWriter, r *http.Request) (channelProbeRequest, error) {
	var req channelProbeRequest
	if r == nil || r.Body == nil || r.Body == http.NoBody {
		return req, nil
	}
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		return channelProbeRequest{}, err
	}
	return req, nil
}

// channelProbeTimeout bounds one channel probe request end to end. The network
// I/O happens outside the configuration transaction, so this deadline cancels
// in-flight upstream calls without holding the configuration write lock.
var channelProbeTimeout = 30 * time.Second

// channelProbePathChannelID reports whether r addresses the exact channel probe
// path (/api/channels/{id}/probe) and returns the channel id. Extra path
// segments are not the probe route: they fall through to the normal channel
// detail handler's 404 instead of running a probe write un-audited.
func channelProbePathChannelID(r *http.Request) (string, bool) {
	if r == nil || r.URL == nil {
		return "", false
	}
	if structuralNonCanonicalWritePath(r.Method, r.URL.EscapedPath(), r.URL.Path) {
		return "", false
	}
	rest := strings.TrimPrefix(pathClean(r.URL.Path), "/api/channels/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || parts[1] != "probe" {
		return "", false
	}
	return parts[0], true
}

// channelProbeAPIHandler runs a channel probe in two phases:
//
//  1. StartProbe reads the channel snapshot and performs the network probe
//     outside ConfigurationTransaction, bounded by channelProbeTimeout.
//  2. A successful result is written in one short ConfigurationTransaction that
//     also publishes the routing snapshot via ReloadWithCommit. A failed probe
//     writes only its channel status and channel_probe_runs diagnostics in a
//     separate short transaction and never writes channel_models/model_catalog.
//
// If the channel changed while the probe was in flight, PersistProbe returns
// ErrProbeSnapshotStale and the handler answers 409 without overwriting the
// newer configuration.
func channelProbeAPIHandler(st *store.Store, rtr *router.Router, channelService *channel.Service, channelID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		req, err := decodeChannelProbeRequest(w, r)
		if err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid probe payload"})
			return
		}
		svc := effectiveChannelService(st, channelService)
		detectProvider := true
		if req.DetectProvider != nil {
			detectProvider = *req.DetectProvider
		}
		ctx, cancel := context.WithTimeout(r.Context(), channelProbeTimeout)
		defer cancel()
		probe, err := svc.StartProbe(ctx, channelID, channel.ProbeOptions{EnableDiscovered: req.EnableDiscovered, DetectProvider: detectProvider})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		defer probe.Close()
		if probe.Err != nil {
			final := probe.Result
			txErr := st.ConfigurationTransaction(r.Context(), func(tx *store.Store, commit func() error) error {
				result, err := svc.WithStore(tx).PersistProbe(probe)
				if err != nil {
					return err
				}
				final = result
				return commit()
			})
			if txErr != nil {
				writeChannelProbePersistError(w, txErr, "probe diagnostics not stored: ")
				return
			}
			writeJSON(w, http.StatusBadGateway, channelProbeResponseFromResult(final))
			return
		}
		final := probe.Result
		txErr := st.ConfigurationTransaction(r.Context(), func(tx *store.Store, commit func() error) error {
			txSvc := svc.WithStore(tx)
			result, err := txSvc.PersistProbe(probe)
			if err != nil {
				return err
			}
			final = result
			if err := txSvc.MarkConfigurationInitialized(); err != nil {
				return err
			}
			opaudit.SetChangeSummary(r.Context(), map[string]any{
				"probe_status":     final.Status,
				"discovered_count": final.DiscoveredCount,
				"enabled_count":    final.EnabledCount,
			})
			if err := opaudit.RecordSuccessInTx(r.Context(), opaudit.NewRecorder(st), tx); err != nil {
				return err
			}
			return reloadRouterWithCommit(rtr, tx, txSvc, commit)
		})
		if txErr != nil {
			writeChannelProbePersistError(w, txErr, "configuration not applied: ")
			return
		}
		opaudit.MarkHandled(r.Context())
		writeJSON(w, http.StatusOK, channelProbeResponseFromResult(final))
	}
}

// writeChannelProbePersistError maps the persistence/fence errors of a probe
// write-back. A channel edited or deleted while the probe ran is a conflict or
// a missing channel, never a 500 leaking SQL error text.
func writeChannelProbePersistError(w http.ResponseWriter, err error, internalPrefix string) {
	switch {
	case errors.Is(err, channel.ErrProbeSnapshotStale):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "channel changed while the probe was running; retry the probe"})
	case errors.Is(err, sql.ErrNoRows):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": internalPrefix + err.Error()})
	}
}

func handleChannelConfig(w http.ResponseWriter, r *http.Request, st *store.Store, rtr *router.Router, channelService *channel.Service, channelID string) {
	switch r.Method {
	case http.MethodGet:
		record, err := st.GetChannelConfig(channelID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		models, err := st.ListChannelModels(channelID, false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		item := channelItemFromRecord(st, record, len(models), enabledChannelModelCount(record, models, channelID))
		item.Interfaces = channelInterfaceNames(record, models)
		if err := populateChannelCredentials(st, rtr, record, &item); err != nil {
			writeChannelCredentialLoadError(w, r, err)
			return
		}
		windowLabel, since := parseAnalyticsWindow(r.URL.Query().Get("window"))
		bucketSize, bucketCount := analyticsBucketSpec(windowLabel)
		enrichChannelItemAnalytics(st, &item, record, analyticsTrendAnchor(windowLabel), since, bucketSize, bucketCount, true)
		annotateChannelItemPluginState(r.Context(), st, &item)
		writeJSON(w, http.StatusOK, item)
	case http.MethodPatch:
		existing, err := st.GetChannelConfig(channelID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		var req channelUpsertRequest
		if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid channel payload"})
			return
		}
		existingProxy, _ := channel.ChannelProxySettings(existing)
		if err := normalizeChannelProxySettings(&req, existingProxy); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		req.ID = channelID
		record := channelRecordFromRequest(req, existing)
		key := req.APIKey
		if strings.TrimSpace(key) == "" {
			key = string(record.APIKeyCiphertext)
		}
		if err := pkgupstream.ValidatePlanCredential(record.ProviderPreset, record.Plan, key); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		// The extra-key API already rejects a key already present in the channel;
		// enforce the same invariant in the other direction when the channel's
		// primary key is edited.
		if strings.TrimSpace(req.APIKey) != "" {
			duplicate, err := channelExtraCredentialKeyInUse(st, channelID, strings.TrimSpace(req.APIKey), "")
			if err != nil {
				writeChannelCredentialStoreError(w, r, err, "channel not found", "failed to update channel")
				return
			}
			if duplicate {
				writeJSON(w, http.StatusConflict, map[string]string{"error": channelCredentialDuplicateKeyMessage})
				return
			}
		}
		// Extra keys inherit the channel's preset and plan. Only changing either
		// can invalidate their documented key prefix, so revalidate the pool
		// when the plan changes; an unrelated edit (name, headers, base URL) must
		// not fail because of a pre-existing legacy or imported mismatch.
		if record.ProviderPreset != existing.ProviderPreset || record.Plan != existing.Plan {
			if extras, err := st.ListChannelCredentials(channelID); err == nil {
				for _, extra := range extras {
					if err := pkgupstream.ValidatePlanCredential(record.ProviderPreset, record.Plan, string(extra.APIKeyCiphertext)); err != nil {
						writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
						return
					}
				}
			} else {
				slog.ErrorContext(r.Context(), "load channel credentials for plan validation failed", "error", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load channel credentials"})
				return
			}
		}
		record, err = st.UpsertChannelConfig(record)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		opaudit.SetTarget(r.Context(), "channel", channelID, record.Name)
		opaudit.SetChangeSummary(r.Context(), channelUpdateAuditSummary(existing, record))
		if err := reloadRouterFromChannels(rtr, st, effectiveChannelService(st, channelService)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reload router: " + err.Error()})
			return
		}
		models, _ := st.ListChannelModels(channelID, false)
		item := channelItemFromRecord(st, record, len(models), enabledChannelModelCount(record, models, channelID))
		if err := populateChannelCredentials(st, rtr, record, &item); err != nil {
			writeChannelCredentialLoadError(w, r, err)
			return
		}
		annotateChannelItemPluginState(r.Context(), st, &item)
		writeJSON(w, http.StatusOK, item)
	case http.MethodDelete:
		if err := st.DeleteChannelConfig(channelID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		opaudit.SetTarget(r.Context(), "channel", channelID, "")
		opaudit.SetChangeSummary(r.Context(), map[string]any{"deleted": true})
		if err := reloadRouterFromChannels(rtr, st, effectiveChannelService(st, channelService)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reload router: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		http.NotFound(w, r)
	}
}

func handleChannelModels(w http.ResponseWriter, r *http.Request, st *store.Store, rtr *router.Router, channelService *channel.Service, channelID string) {
	switch r.Method {
	case http.MethodGet:
		channelRecord, err := st.GetChannelConfig(channelID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		models, err := st.ListChannelModels(channelID, false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		items := make([]channelModelItem, 0, len(models))
		for _, model := range models {
			items = append(items, channelModelItemFromRecord(channelRecord, model))
		}
		writeJSON(w, http.StatusOK, channelModelsResponse{Items: items, RefreshedAt: time.Now().UTC()})
	case http.MethodPost:
		var req channelModelCreateRequest
		if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid model payload"})
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		record, err := st.UpsertChannelModel(channelID, store.ChannelModelRecord{
			Model:       req.Model,
			DisplayName: req.DisplayName,
			Source:      "manual",
			Enabled:     enabled,
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		opaudit.SetTarget(r.Context(), "channel_model", channelID+"/"+record.Model, record.Model)
		opaudit.SetChangeSummary(r.Context(), channelModelCreateAuditSummary(record))
		if err := reloadRouterFromChannels(rtr, st, effectiveChannelService(st, channelService)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reload router: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, channelModelItemFor(st, channelID, record))
	default:
		http.NotFound(w, r)
	}
}

func handleChannelModelsBatch(w http.ResponseWriter, r *http.Request, st *store.Store, rtr *router.Router, channelService *channel.Service, channelID string) {
	if r.Method != http.MethodPatch {
		http.NotFound(w, r)
		return
	}
	var req channelModelBatchPatchRequest
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid model payload"})
		return
	}
	models := normalizeModelList(req.Models)
	if len(models) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "models are required"})
		return
	}
	for _, model := range models {
		if err := st.SetChannelModelEnabled(channelID, model, req.Enabled); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	batchSummary := map[string]any{"enabled": req.Enabled}
	if req.Enabled {
		batchSummary["models_enabled"] = models
	} else {
		batchSummary["models_disabled"] = models
	}
	opaudit.SetChangeSummary(r.Context(), batchSummary)
	if err := reloadRouterFromChannels(rtr, st, effectiveChannelService(st, channelService)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reload router: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, channelModelBatchPatchResponse{Updated: len(models), Models: models, Enabled: req.Enabled})
}

func handleChannelModel(w http.ResponseWriter, r *http.Request, st *store.Store, rtr *router.Router, channelService *channel.Service, channelID string, model string) {
	if r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodDelete {
		if err := st.DeleteChannelModel(channelID, model); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "model not found"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		opaudit.SetTarget(r.Context(), "channel_model", channelID+"/"+model, model)
		opaudit.SetChangeSummary(r.Context(), map[string]any{"deleted": true})
		if err := reloadRouterFromChannels(rtr, st, effectiveChannelService(st, channelService)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reload router: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	// Decode through the bounded helper first. json.RawMessage keeps the
	// original bytes (at most DefaultMaxBodyBytes) so the capability null
	// detection below can still see explicit nulls.
	var bodyBytes json.RawMessage
	if err := httpx.DecodeJSON(w, r, &bodyBytes, httpx.DefaultMaxBodyBytes); err != nil {
		writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid model payload"})
		return
	}
	var req channelModelPatchRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid model payload"})
		return
	}
	// The capability columns are tri-state (unset = inherit). An explicit JSON
	// null means "clear back to inherit", which a *bool alone cannot express,
	// so presence of the key is checked separately.
	var rawFields map[string]json.RawMessage
	_ = json.Unmarshal(bodyBytes, &rawFields)
	explicitNull := func(key string) bool {
		value, ok := rawFields[key]
		return ok && strings.TrimSpace(string(value)) == "null"
	}
	if req.Protocols != nil && len(*req.Protocols) > 0 {
		merged := mergeChannelModelProtocols(st, channelID, model, *req.Protocols)
		req.Protocols = &merged
	}
	record, err := st.UpdateChannelModelProfile(channelID, model, store.ChannelModelProfilePatch{
		DisplayName:                  req.DisplayName,
		Enabled:                      req.Enabled,
		SupportsResponses:            req.SupportsResponses,
		ClearSupportsResponses:       explicitNull("supports_responses"),
		SupportsChatCompletions:      req.SupportsChatCompletions,
		ClearSupportsChatCompletions: explicitNull("supports_chat_completions"),
		SupportsEmbeddings:           req.SupportsEmbeddings,
		ClearSupportsEmbeddings:      explicitNull("supports_embeddings"),
		SupportsImage:                req.SupportsImage,
		ClearSupportsImage:           explicitNull("supports_image"),
		ContextWindow:                req.ContextWindow,
		MaxOutputTokens:              req.MaxOutputTokens,
		CompactHistoryItemThreshold:  req.CompactHistoryItemThreshold,
		UpstreamModel:                req.UpstreamModel,
		ProfileSource:                req.ProfileSource,
		ProfileAdoptionStatus:        req.ProfileAdoptionStatus,
		ProtocolsJSON:                protocolsJSONPatch(req.Protocols),
	})
	if errors.Is(err, sql.ErrNoRows) {
		record, err = st.UpsertChannelModel(channelID, channelModelRecordFromPatch(model, req))
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	opaudit.SetTarget(r.Context(), "channel_model", channelID+"/"+model, model)
	opaudit.SetChangeSummary(r.Context(), channelModelUpdateAuditSummary(model, record))
	if err := reloadRouterFromChannels(rtr, st, effectiveChannelService(st, channelService)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reload router: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, channelModelItemFor(st, channelID, record))
}

// mergeChannelModelProtocols applies a PATCH's protocol entries on top of the
// stored map instead of replacing it. The UI always sends every row it shows,
// but an API caller that patches one protocol must not silently drop the
// others; removing a protocol is expressed by enabled=false, not by omission.
func mergeChannelModelProtocols(st *store.Store, channelID, model string, patch map[string]channelModelProtocol) map[string]channelModelProtocol {
	merged := make(map[string]channelModelProtocol, len(patch))
	if st != nil {
		if models, err := st.ListChannelModels(channelID, false); err == nil {
			for _, record := range models {
				if !strings.EqualFold(strings.TrimSpace(record.Model), strings.TrimSpace(model)) {
					continue
				}
				for protocol, entry := range decodeChannelModelProtocols(record.ProtocolsJSON) {
					merged[protocol] = entry
				}
				break
			}
		}
	}
	for protocol, entry := range patch {
		merged[strings.ToLower(strings.TrimSpace(protocol))] = entry
	}
	return merged
}

// channelModelItemFor answers with the state of one model after a write, so the
// UI never has to guess whether the switch just took effect.
func protocolsJSONPatch(protocols *map[string]channelModelProtocol) *string {
	if protocols == nil {
		return nil
	}
	data, err := json.Marshal(*protocols)
	if err != nil {
		return nil
	}
	value := string(data)
	return &value
}

func channelModelItemFor(st *store.Store, channelID string, record store.ChannelModelRecord) channelModelItem {
	channelRecord, err := st.GetChannelConfig(channelID)
	if err != nil {
		channelRecord = store.ChannelConfigRecord{ID: channelID}
	}
	return channelModelItemFromRecord(channelRecord, record)
}

func reloadRouterFromChannels(rtr *router.Router, st *store.Store, channelService *channel.Service) error {
	if rtr == nil {
		return nil
	}
	if channelService == nil {
		return errors.New("channel service not configured")
	}
	targets, err := runtimeTargetsTolerant(channelService, st)
	if err != nil {
		return err
	}
	return rtr.Reload(targets)
}

func effectiveChannelService(st *store.Store, channelService *channel.Service) *channel.Service {
	if channelService != nil {
		return channelService
	}
	if st == nil {
		return nil
	}
	return channel.NewService(st)
}

func enrichModelChannelItemFromRecord(item *modelChannelItem, channelRecord store.ChannelConfigRecord, record store.ChannelModelRecord) {
	if item == nil {
		return
	}
	item.ChannelName = strings.TrimSpace(channelRecord.Name)
	item.DisplayName = record.DisplayName
	item.Enabled = record.Enabled
	item.ChannelEnabled = channelRecord.Enabled
	item.State = string(channel.ModelAvailability(channelRecord, record))
	item.Routable = channel.ModelRoutable(channelRecord, record)
	// Available is what the detail page renders: the channel must be enabled
	// and the channel-model pair must be routable. Model-level Enabled alone
	// would show a green tag for a model behind a disabled channel.
	item.Available = channelRecord.Enabled && item.Routable
	item.Source = record.Source
	item.SupportsResponses = capabilityBool(record.SupportsResponses)
	item.SupportsChatCompletions = capabilityBool(record.SupportsChatCompletions)
	item.SupportsEmbeddings = capabilityBool(record.SupportsEmbeddings)
	item.SupportsImage = capabilityBool(record.SupportsImage)
	item.Interfaces = channel.EffectiveModelInterfaces(channelRecord, record)
	item.ContextWindow = record.ContextWindow
	item.MaxOutputTokens = record.MaxOutputTokens
	item.CompactHistoryItemThreshold = record.CompactHistoryItemThreshold
	item.UpstreamModel = record.UpstreamModel
	item.Protocols = decodeChannelModelProtocols(record.ProtocolsJSON)
	item.ProfileSource = record.ProfileSource
	item.ProfileAdoptionStatus = record.ProfileAdoptionStatus
	item.InputModalities = decodeStringList(record.InputModalitiesJSON)
	item.OutputModalities = decodeStringList(record.OutputModalitiesJSON)
}

func enrichChannelItemAnalytics(st *store.Store, item *channelItem, channelRecord store.ChannelConfigRecord, anchor, since time.Time, bucketSize time.Duration, bucketCount int, includeDetail bool) {
	if st == nil || item == nil {
		return
	}
	channelID := channelRecord.ID
	if summary, err := st.GetChannelUsageSummary(channelID, since); err == nil {
		item.Summary = usageSummaryViewFromRecord(summary)
	}
	if trends, err := st.GetChannelUsageTrendsAt(channelID, anchor, since, bucketSize, bucketCount, DisplayLocation()); err == nil {
		item.Trends = usageTrendViews(trends)
	}
	if !includeDetail {
		return
	}
	if models, err := st.GetChannelModelUsage(channelID, since); err == nil {
		byModel := map[string]store.ChannelModelRecord{}
		if channelModels, err := st.ListChannelModels(channelID, false); err == nil {
			for _, record := range channelModels {
				byModel[record.Model] = record
			}
		}
		item.ModelsUsage = make([]modelChannelItem, 0, len(models))
		for _, model := range models {
			row := modelChannelItem{
				ChannelID:     model.ChannelID,
				Model:         model.Model,
				Enabled:       model.Enabled,
				Source:        model.Source,
				UpstreamModel: model.UpstreamModel,
				Summary:       usageSummaryViewFromRecord(model.Summary),
			}
			if record, ok := byModel[model.Model]; ok {
				row.Interfaces = channel.EffectiveModelInterfaces(channelRecord, record)
				row.Protocols = decodeChannelModelProtocols(record.ProtocolsJSON)
				state := channel.ModelAvailability(channelRecord, record)
				row.State = string(state)
				row.Routable = channel.ModelRoutable(channelRecord, record)
				row.SupportsImage = capabilityBool(record.SupportsImage)
			} else {
				// A model that only appears in traffic has no channel row yet;
				// enabling it creates a manual row, which is unverified.
				row.State = string(channel.ModelStateUnverified)
				row.Routable = false
			}
			item.ModelsUsage = append(item.ModelsUsage, row)
		}
	}
	if failures, err := st.GetChannelRecentFailures(channelID, since, 10); err == nil {
		item.RecentFailures = toUpstreamFailureItems(failures)
	}
	if probeRuns, err := st.ListChannelProbeRuns(channelID, 8); err == nil {
		item.RecentProbeRuns = channelProbeRunItems(probeRuns)
	}
}

// channelInterfaceNames is the union of the effective interfaces of the enabled
// models on a channel, in a stable order the UI can render as badges.
func channelInterfaceNames(channelRecord store.ChannelConfigRecord, models []store.ChannelModelRecord) []string {
	order := []string{"chat_completions", "native_responses", "responses_via_chat", "messages", "generate_content"}
	present := map[string]bool{}
	for _, model := range models {
		if !model.Enabled {
			continue
		}
		interfaces := channel.EffectiveModelInterfaces(channelRecord, model)
		values := map[string]bool{
			"chat_completions":   interfaces.ChatCompletions,
			"native_responses":   interfaces.NativeResponses,
			"responses_via_chat": interfaces.ResponsesViaChat,
			"messages":           interfaces.Messages,
			"generate_content":   interfaces.GenerateContent,
		}
		for _, name := range order {
			if values[name] {
				present[name] = true
			}
		}
	}
	var out []string
	for _, name := range order {
		if present[name] {
			out = append(out, name)
		}
	}
	return out
}

// enabledChannelModelCount is the number of models that actually route: enabled
// and not removed from the provider's latest sync. Counting the raw switch made a
// provider card say "3 / 4 enabled" while one of the three was not routable.
func enabledChannelModelCount(channelRecord store.ChannelConfigRecord, models []store.ChannelModelRecord, channelID string) int {
	count := 0
	for _, model := range models {
		if model.ChannelID == channelID && channel.ModelRoutable(channelRecord, model) {
			count++
		}
	}
	return count
}
