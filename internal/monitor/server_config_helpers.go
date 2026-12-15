// server_config_helpers.go holds the channel, model and upstream configuration helpers and their view types.

package monitor

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	llmspecs "github.com/kingfs/go-llm-specs"
)

type healthThresholdView struct {
	TTFTDegradedRatio   float64 `json:"ttft_degraded_ratio"`
	ErrorRateDegraded   float64 `json:"error_rate_degraded"`
	TimeoutRateDegraded float64 `json:"timeout_rate_degraded"`
	ErrorRateOpen       float64 `json:"error_rate_open"`
	TimeoutRateOpen     float64 `json:"timeout_rate_open"`
	FailureThreshold    int64   `json:"failure_threshold"`
	OpenWindow          string  `json:"open_window"`
}

func (u *channelHeaderUpdate) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err == nil {
		u.Value = value
		return nil
	}
	var object struct {
		Value  string `json:"value"`
		Keep   bool   `json:"keep"`
		Delete bool   `json:"delete"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	u.Value = object.Value
	u.Keep = object.Keep
	u.Delete = object.Delete
	return nil
}

type usageSummaryView struct {
	RequestCount     int       `json:"request_count"`
	SuccessRequest   int       `json:"success_request"`
	FailedRequest    int       `json:"failed_request"`
	SuccessRate      float64   `json:"success_rate"`
	MissingUsage     int       `json:"missing_usage_request"`
	TotalTokens      int       `json:"total_tokens"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	CachedTokens     int       `json:"cached_tokens"`
	AvgTTFT          int       `json:"avg_ttft"`
	AvgDurationMs    int64     `json:"avg_duration_ms"`
	LastSeen         time.Time `json:"last_seen,omitempty"`
	CurrentRPM       int       `json:"current_rpm"`
	CurrentTPM       int       `json:"current_tpm"`
	AvgRPM           float64   `json:"avg_rpm"`
	AvgTPM           float64   `json:"avg_tpm"`
	RatesSampledAt   time.Time `json:"rates_sampled_at,omitempty"`
}

type usageTrendView struct {
	Time          time.Time `json:"time"`
	RequestCount  int       `json:"request_count"`
	FailedRequest int       `json:"failed_request"`
	MissingUsage  int       `json:"missing_usage_request"`
	TotalTokens   int       `json:"total_tokens"`
	ModelCount    int       `json:"model_count"`
	RPM           float64   `json:"rpm"`
	TPM           float64   `json:"tpm"`
}

func inputModalitiesFromCapabilities(features llmspecs.Capability) []string {
	out := make([]string, 0, 4)
	if features.Has(llmspecs.ModalityTextIn) {
		out = append(out, "text")
	}
	if features.Has(llmspecs.ModalityImageIn) {
		out = append(out, "image")
	}
	if features.Has(llmspecs.ModalityAudioIn) {
		out = append(out, "audio")
	}
	if features.Has(llmspecs.ModalityVideoIn) {
		out = append(out, "video")
	}
	if features.Has(llmspecs.ModalityFileIn) {
		out = append(out, "file")
	}
	return out
}

func outputModalitiesFromCapabilities(features llmspecs.Capability) []string {
	out := make([]string, 0, 3)
	if features.Has(llmspecs.ModalityTextOut) {
		out = append(out, "text")
	}
	if features.Has(llmspecs.ModalityImageOut) {
		out = append(out, "image")
	}
	if features.Has(llmspecs.ModalityAudioOut) {
		out = append(out, "audio")
	}
	if features.Has(llmspecs.ModalityVideoOut) {
		out = append(out, "video")
	}
	if features.Has(llmspecs.ModalityFileOut) {
		out = append(out, "file")
	}
	return out
}

func appliedProviderProbeSuggestions(items []channel.ProviderProbeApplyItem) bool {
	for _, item := range items {
		if item.Applied {
			return true
		}
	}
	return false
}

func capabilityIntPtr(value *bool) *int {
	if value == nil {
		return nil
	}
	out := 0
	if *value {
		out = 1
	}
	return &out
}

func positiveIntPtr(value *int) *int {
	if value == nil || *value <= 0 {
		return nil
	}
	return value
}

func normalizeModelList(models []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.ToLower(strings.TrimSpace(model))
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		out = append(out, model)
	}
	sort.Strings(out)
	return out
}

func normalizeModelAliasPreview(record store.ModelAliasRecord) store.ModelAliasRecord {
	record.ID = strings.TrimSpace(record.ID)
	record.Alias = strings.ToLower(strings.TrimSpace(record.Alias))
	record.TargetModel = strings.ToLower(strings.TrimSpace(record.TargetModel))
	record.ChannelID = strings.TrimSpace(record.ChannelID)
	record.Description = strings.TrimSpace(record.Description)
	record.Source = strings.TrimSpace(record.Source)
	return record
}

func writeAliasError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "model alias not found"})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func writeAliasValidationError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrModelAliasConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

func parseBoolQuery(value string, fallback bool) bool {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func capabilityBool(value *int) *bool {
	if value == nil {
		return nil
	}
	out := *value != 0
	return &out
}

func decodeStringList(raw string) []string {
	var out []string
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "[]"
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func probeRunMeta(raw string) (string, string) {
	var meta struct {
		FailureReason string `json:"failure_reason"`
		RetryHint     string `json:"retry_hint"`
	}
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return "", ""
	}
	return meta.FailureReason, meta.RetryHint
}

func usageSummaryViewFromRecord(record store.UsageSummaryRecord) usageSummaryView {
	return usageSummaryView{
		RequestCount:     record.RequestCount,
		SuccessRequest:   record.SuccessRequest,
		FailedRequest:    record.FailedRequest,
		SuccessRate:      record.SuccessRate,
		MissingUsage:     record.MissingUsage,
		TotalTokens:      record.TotalTokens,
		PromptTokens:     record.PromptTokens,
		CompletionTokens: record.CompletionTokens,
		CachedTokens:     record.CachedTokens,
		AvgTTFT:          record.AvgTTFT,
		AvgDurationMs:    record.AvgDurationMs,
		LastSeen:         record.LastSeen,
		CurrentRPM:       record.CurrentRPM,
		CurrentTPM:       record.CurrentTPM,
		AvgRPM:           record.AvgRPM,
		AvgTPM:           record.AvgTPM,
		RatesSampledAt:   record.RatesSampledAt,
	}
}

func usageTrendViews(records []store.UsageTrendRecord) []usageTrendView {
	out := make([]usageTrendView, 0, len(records))
	for _, record := range records {
		out = append(out, usageTrendView{
			Time:          record.Time,
			RequestCount:  record.RequestCount,
			FailedRequest: record.FailedRequest,
			MissingUsage:  record.MissingUsage,
			TotalTokens:   record.TotalTokens,
			ModelCount:    record.ModelCount,
			RPM:           record.RPM,
			TPM:           record.TPM,
		})
	}
	return out
}

func redactHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		if isSecretHeader(key) && strings.TrimSpace(value) != "" {
			out[key] = "***"
			continue
		}
		out[key] = value
	}
	return out
}

func applyHeaderUpdates(existingJSON string, updates map[string]channelHeaderUpdate) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(existingJSON) != "" {
		_ = json.Unmarshal([]byte(existingJSON), &out)
	}
	next := map[string]string{}
	for key, update := range updates {
		name := strings.TrimSpace(key)
		if name == "" || update.Delete {
			continue
		}
		if update.Keep {
			if value, ok := out[name]; ok {
				next[name] = value
			}
			continue
		}
		next[name] = update.Value
	}
	return next
}

func isSecretHeader(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key == "authorization" || strings.Contains(key, "api-key") || strings.Contains(key, "apikey") || strings.Contains(key, "token")
}

func valueOrExisting(value string, existing string) string {
	if strings.TrimSpace(value) == "" {
		return existing
	}
	return strings.TrimSpace(value)
}

func secretHint(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if len(secret) <= 8 {
		return secret
	}
	return secret[:3] + "..." + secret[len(secret)-4:]
}

func buildUpstreamItems(st *store.Store, rtr *router.Router, since time.Time, modelFilter string) ([]upstreamItem, error) {
	// Always a non-nil slice so the API answers [] rather than null when no
	// router is configured.
	items := make([]upstreamItem, 0)
	analyticsByID := map[string]store.UpstreamAnalyticsRecord{}
	if st != nil {
		analytics, err := st.ListUpstreamAnalytics(5, 3, since, modelFilter)
		if err != nil {
			return nil, fmt.Errorf("query upstream analytics: %w", err)
		}
		for _, item := range analytics {
			analyticsByID[item.UpstreamID] = item
		}
	}

	// Routing state lives in the router's published snapshots only. The
	// upstream_targets/upstream_models projection fallback was retired with the
	// projection writes: without a router there are no upstreams to list, and
	// legacy rows in those tables are never served.
	if rtr != nil {
		for _, snapshot := range rtr.Snapshots() {
			items = append(items, newUpstreamItemFromSnapshot(snapshot, analyticsByID[snapshot.ID]))
		}
	}
	return items, nil
}

func newUpstreamItemFromSnapshot(snapshot router.Snapshot, analytics store.UpstreamAnalyticsRecord) upstreamItem {
	return upstreamItem{
		ID:                snapshot.ID,
		Name:              snapshot.Name,
		Enabled:           snapshot.Enabled,
		Priority:          snapshot.Priority,
		Weight:            snapshot.Weight,
		CapacityHint:      snapshot.CapacityHint,
		ModelDiscovery:    snapshot.ModelDiscovery,
		BaseURL:           snapshot.BaseURL,
		ProviderPreset:    snapshot.ProviderPreset,
		APIType:           snapshot.APIType,
		Mode:              snapshot.Mode,
		ProtocolFamily:    snapshot.ProtocolFamily,
		RoutingProfile:    snapshot.RoutingProfile,
		HealthState:       snapshot.HealthState,
		Inflight:          snapshot.Inflight,
		TTFTFastMs:        snapshot.TTFTFastMs,
		TTFTSlowMs:        snapshot.TTFTSlowMs,
		LatencyFastMs:     snapshot.LatencyFastMs,
		ErrorRate:         snapshot.ErrorRate,
		TimeoutRate:       snapshot.TimeoutRate,
		LastRefreshAt:     snapshot.LastRefreshAt,
		LastRefreshStatus: snapshot.LastRefreshStatus,
		LastRefreshError:  snapshot.LastRefreshError,
		OpenUntil:         snapshot.OpenUntil,
		Models:            snapshot.Models,
		RequestCount:      analytics.RequestCount,
		SuccessRequest:    analytics.SuccessRequest,
		FailedRequest:     analytics.FailedRequest,
		SuccessRate:       analytics.SuccessRate,
		TotalTokens:       analytics.TotalTokens,
		AvgTTFT:           analytics.AvgTTFT,
		LastSeen:          analytics.LastSeen,
		CurrentRPM:        analytics.CurrentRPM,
		CurrentTPM:        analytics.CurrentTPM,
		RatesSampledAt:    analytics.RatesSampledAt,
		RecentModels:      analytics.Models,
		LastModel:         analytics.LastModel,
		RecentErrors:      analytics.RecentErrors,
		RecentFailures:    toUpstreamFailureItems(analytics.RecentFailures),
	}
}

func toHealthThresholdView(thresholds router.HealthThresholds) healthThresholdView {
	return healthThresholdView{
		TTFTDegradedRatio:   thresholds.TTFTDegradedRatio,
		ErrorRateDegraded:   thresholds.ErrorRateDegraded,
		TimeoutRateDegraded: thresholds.TimeoutRateDegraded,
		ErrorRateOpen:       thresholds.ErrorRateOpen,
		TimeoutRateOpen:     thresholds.TimeoutRateOpen,
		FailureThreshold:    thresholds.FailureThreshold,
		OpenWindow:          thresholds.OpenWindow.String(),
	}
}

func selectedUpstreamHealthView(rtr *router.Router, upstreamID string) *traceUpstreamHealthView {
	if rtr == nil || strings.TrimSpace(upstreamID) == "" {
		return nil
	}
	thresholds := toHealthThresholdView(rtr.HealthThresholds())
	for _, snapshot := range rtr.Snapshots() {
		if snapshot.ID != upstreamID {
			continue
		}
		return &traceUpstreamHealthView{
			ID:                snapshot.ID,
			HealthState:       snapshot.HealthState,
			TTFTFastMs:        snapshot.TTFTFastMs,
			TTFTSlowMs:        snapshot.TTFTSlowMs,
			LatencyFastMs:     snapshot.LatencyFastMs,
			ErrorRate:         snapshot.ErrorRate,
			TimeoutRate:       snapshot.TimeoutRate,
			Inflight:          snapshot.Inflight,
			LastRefreshAt:     snapshot.LastRefreshAt,
			LastRefreshStatus: snapshot.LastRefreshStatus,
			HealthThresholds:  thresholds,
		}
	}
	return nil
}

func toUpstreamFailureItems(records []store.UpstreamFailureRecord) []upstreamFailureItem {
	out := make([]upstreamFailureItem, 0, len(records))
	for _, record := range records {
		out = append(out, upstreamFailureItem{
			TraceID:    record.TraceID,
			Model:      record.Model,
			Endpoint:   record.Endpoint,
			Reason:     record.Reason,
			StatusCode: record.StatusCode,
			RecordedAt: record.RecordedAt,
			ErrorText:  record.ErrorText,
		})
	}
	return out
}

func analyticsBucketSpec(window string) (time.Duration, int) {
	switch window {
	case "today":
		return time.Hour, 24
	case "30d":
		return 24 * time.Hour, 30
	case "7d":
		return 24 * time.Hour, 7
	case "all":
		return 24 * time.Hour, 30
	default:
		return time.Hour, 24
	}
}

func parseUpstreamWindow(value string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", startOfDisplayDay(now)
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	case "all":
		return "all", time.Time{}
	default:
		return "today", startOfDisplayDay(now)
	}
}
