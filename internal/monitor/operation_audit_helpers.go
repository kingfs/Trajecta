// Safe change-summary builders for the operation-audit write points. Only
// whitelisted fields are emitted; credentials, API keys, proxy URLs and request
// bodies are represented at most by booleans.

package monitor

import (
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/store"
)

func channelCreateAuditSummary(record store.ChannelConfigRecord, models []string) map[string]any {
	summary := map[string]any{
		"name":            record.Name,
		"enabled":         record.Enabled,
		"provider_preset": record.ProviderPreset,
		"plan":            record.Plan,
		"api_type":        record.APIType,
		"model_discovery": record.ModelDiscovery,
		"created":         true,
	}
	if record.ProviderPreset != "" {
		summary["provider_preset"] = record.ProviderPreset
	}
	if len(models) > 0 {
		summary["models_added"] = models
	}
	if len(record.APIKeyCiphertext) > 0 {
		summary["credentials_updated"] = true
	}
	if record.HeadersJSON != "" && record.HeadersJSON != "{}" {
		summary["headers_updated"] = true
	}
	if record.ProxyJSON != "" && record.ProxyJSON != "{}" {
		summary["proxy_updated"] = true
	}
	return summary
}

func channelUpdateAuditSummary(before, after store.ChannelConfigRecord) map[string]any {
	summary := map[string]any{}
	if before.Name != after.Name {
		summary["name"] = after.Name
	}
	if before.Enabled != after.Enabled {
		summary["enabled"] = after.Enabled
	}
	if before.ProviderPreset != after.ProviderPreset {
		summary["provider_preset"] = after.ProviderPreset
	}
	if before.Plan != after.Plan {
		summary["plan"] = after.Plan
	}
	if before.APIType != after.APIType {
		summary["api_type"] = after.APIType
	}
	if before.ProtocolFamily != after.ProtocolFamily {
		summary["protocol_family"] = after.ProtocolFamily
	}
	if before.RoutingProfile != after.RoutingProfile {
		summary["routing_profile"] = after.RoutingProfile
	}
	if before.ModelDiscovery != after.ModelDiscovery {
		summary["model_discovery"] = after.ModelDiscovery
	}
	if before.Priority != after.Priority {
		summary["priority"] = after.Priority
	}
	if before.Weight != after.Weight {
		summary["weight"] = after.Weight
	}
	if before.CapacityHint != after.CapacityHint {
		summary["capacity_hint"] = after.CapacityHint
	}
	if before.CapabilitiesJSON != after.CapabilitiesJSON {
		summary["capabilities_updated"] = true
	}
	if before.BaseURL != after.BaseURL {
		summary["base_url_changed"] = true
	}
	if before.HeadersJSON != after.HeadersJSON {
		summary["headers_updated"] = true
	}
	if before.ProxyJSON != after.ProxyJSON {
		summary["proxy_updated"] = true
	}
	if before.APIKeyHint != after.APIKeyHint ||
		!bytesEqual(before.APIKeyCiphertext, after.APIKeyCiphertext) {
		summary["credentials_updated"] = true
	}
	return summary
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func channelModelCreateAuditSummary(record store.ChannelModelRecord) map[string]any {
	return map[string]any{
		"model":   record.Model,
		"enabled": record.Enabled,
		"created": true,
	}
}

func channelModelUpdateAuditSummary(model string, record store.ChannelModelRecord) map[string]any {
	summary := map[string]any{
		"model":   model,
		"enabled": record.Enabled,
	}
	if record.DisplayName != "" {
		summary["display_name"] = record.DisplayName
	}
	return summary
}

func modelAliasCreateAuditSummary(record store.ModelAliasRecord) map[string]any {
	return map[string]any{
		"alias":        record.Alias,
		"target_model": record.TargetModel,
		"channel_id":   record.ChannelID,
		"enabled":      record.Enabled,
		"created":      true,
	}
}

func modelAliasUpdateAuditSummary(before, after store.ModelAliasRecord) map[string]any {
	summary := map[string]any{}
	if before.Alias != after.Alias {
		summary["alias"] = after.Alias
	}
	if before.TargetModel != after.TargetModel {
		summary["target_model"] = after.TargetModel
	}
	if before.ChannelID != after.ChannelID {
		summary["channel_id"] = after.ChannelID
	}
	if before.Enabled != after.Enabled {
		summary["enabled"] = after.Enabled
	}
	return summary
}

func routingSettingsAuditSummary(before, after routingSettingsView) map[string]any {
	summary := map[string]any{}
	if before.ResponsesStrategy != after.ResponsesStrategy {
		summary["responses_strategy"] = after.ResponsesStrategy
	}
	if before.SelectionPolicy != after.SelectionPolicy {
		summary["selection_policy"] = after.SelectionPolicy
	}
	if before.PriorityMode != after.PriorityMode {
		summary["priority_mode"] = after.PriorityMode
	}
	if before.PlanEngine != after.PlanEngine {
		summary["plan_engine"] = after.PlanEngine
	}
	if before.RoutePlanLogLevel != after.RoutePlanLogLevel {
		summary["route_plan_log_level"] = after.RoutePlanLogLevel
	}
	return summary
}

func analysisQueueAuditSummary(before, after store.AnalysisQueueSettings) map[string]any {
	summary := map[string]any{}
	if before.ParseBatchSize != after.ParseBatchSize {
		summary["parse_batch_size"] = after.ParseBatchSize
	}
	if before.ParseIntervalMs != after.ParseIntervalMs {
		summary["parse_interval_ms"] = after.ParseIntervalMs
	}
	if before.ParseMaxAttempts != after.ParseMaxAttempts {
		summary["parse_max_attempts"] = after.ParseMaxAttempts
	}
	if before.BackfillEnabled != after.BackfillEnabled {
		summary["backfill_enabled"] = after.BackfillEnabled
	}
	if before.BackfillBatchSize != after.BackfillBatchSize {
		summary["backfill_batch_size"] = after.BackfillBatchSize
	}
	if before.BackfillIntervalMs != after.BackfillIntervalMs {
		summary["backfill_interval_ms"] = after.BackfillIntervalMs
	}
	if before.BackfillChunkSize != after.BackfillChunkSize {
		summary["backfill_chunk_size"] = after.BackfillChunkSize
	}
	if before.BackfillLowWatermark != after.BackfillLowWatermark {
		summary["backfill_low_watermark"] = after.BackfillLowWatermark
	}
	if before.BackfillScope != after.BackfillScope {
		summary["backfill_scope"] = after.BackfillScope
	}
	if before.AnalysisBatchSize != after.AnalysisBatchSize {
		summary["analysis_batch_size"] = after.AnalysisBatchSize
	}
	if before.AnalysisIntervalMs != after.AnalysisIntervalMs {
		summary["analysis_interval_ms"] = after.AnalysisIntervalMs
	}
	return summary
}

func ratesAlertsAuditSummary(before, after store.RatesAlertsSettings) map[string]any {
	summary := map[string]any{}
	if before.Enabled != after.Enabled {
		summary["enabled"] = after.Enabled
	}
	if before.MaxRPM != after.MaxRPM {
		summary["max_rpm"] = after.MaxRPM
	}
	if before.MaxTPM != after.MaxTPM {
		summary["max_tpm"] = after.MaxTPM
	}
	if before.Severity != after.Severity {
		summary["severity"] = after.Severity
	}
	return summary
}

func networkProxyAuditSummary(settings netproxy.Settings) map[string]any {
	normalized := settings.Normalize()
	return map[string]any{
		"enabled":          normalized.Enabled,
		"proxy_configured": normalized.HTTPProxy != "" || normalized.HTTPSProxy != "",
		"http_proxy_set":   normalized.HTTPProxy != "",
		"https_proxy_set":  normalized.HTTPSProxy != "",
		"no_proxy_set":     normalized.NoProxy != "",
	}
}
