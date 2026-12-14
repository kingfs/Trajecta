package query

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/store"
	pkgupstream "github.com/kingfs/Trajecta/pkg/upstream"
)

// Legacy /api/channels list JSON (Task 1.38). Field tags mirror
// internal/monitor.channelItem; the transport diff test compares the payloads.

type ChannelListLegacyResponse struct {
	Items       []ChannelListLegacyItem `json:"items"`
	RefreshedAt time.Time               `json:"refreshed_at"`
}

type ChannelListLegacyItem struct {
	ID                string                            `json:"id"`
	Name              string                            `json:"name"`
	Description       string                            `json:"description,omitempty"`
	Source            string                            `json:"source"`
	BaseURL           string                            `json:"base_url"`
	ProviderPreset    string                            `json:"provider_preset"`
	Plan              string                            `json:"plan,omitempty"`
	APIType           string                            `json:"api_type"`
	Mode              string                            `json:"mode"`
	Capabilities      config.UpstreamCapabilitiesConfig `json:"capabilities,omitempty"`
	Endpoints         map[string]string                 `json:"endpoints,omitempty"`
	CodingPlan        bool                              `json:"coding_plan,omitempty"`
	PlanName          string                            `json:"plan_name,omitempty"`
	PlanNameZh        string                            `json:"plan_name_zh,omitempty"`
	PluginEnabled     bool                              `json:"plugin_enabled"`
	ProtocolFamily    string                            `json:"protocol_family"`
	RoutingProfile    string                            `json:"routing_profile"`
	APIVersion        string                            `json:"api_version,omitempty"`
	Deployment        string                            `json:"deployment,omitempty"`
	Project           string                            `json:"project,omitempty"`
	Location          string                            `json:"location,omitempty"`
	ModelResource     string                            `json:"model_resource,omitempty"`
	APIKeyHint        string                            `json:"api_key_hint,omitempty"`
	SecretStorageMode string                            `json:"secret_storage_mode"`
	Headers           map[string]string                 `json:"headers,omitempty"`
	Proxy             netproxy.Settings                 `json:"proxy"`
	Enabled           bool                              `json:"enabled"`
	Priority          int                               `json:"priority"`
	Weight            float64                           `json:"weight"`
	CapacityHint      float64                           `json:"capacity_hint"`
	ModelDiscovery    string                            `json:"model_discovery"`
	ModelCount        int                               `json:"model_count"`
	EnabledModelCount int                               `json:"enabled_model_count"`
	CreatedAt         time.Time                         `json:"created_at"`
	UpdatedAt         time.Time                         `json:"updated_at"`
	LastProbeAt       time.Time                         `json:"last_probe_at,omitempty"`
	LastProbeStatus   string                            `json:"last_probe_status,omitempty"`
	LastProbeError    string                            `json:"last_probe_error,omitempty"`
	Summary           ModelUsageSummaryLegacy           `json:"summary,omitempty"`
	Trends            []UsageTrendLegacy                `json:"trends,omitempty"`
}

type UsageTrendLegacy struct {
	Time          time.Time `json:"time"`
	RequestCount  int       `json:"request_count"`
	FailedRequest int       `json:"failed_request"`
	MissingUsage  int       `json:"missing_usage_request"`
	TotalTokens   int       `json:"total_tokens"`
	ModelCount    int       `json:"model_count"`
	RPM           float64   `json:"rpm"`
	TPM           float64   `json:"tpm"`
}

const (
	proxyRedactedPassword = "xxxxx"
	pluginsSettingsKey    = "plugins.channels"
)

type channelPluginSettings struct {
	Enabled []string `json:"enabled"`
}

// LoadChannelListLegacy builds the channel list. Usage/trends use the same
// grouped queries the Monitor handler used; plugin state is the cosmetic
// enablement annotation.
func LoadChannelListLegacy(ctx context.Context, st *store.Store, window string, loc *time.Location) (ChannelListLegacyResponse, error) {
	if loc == nil {
		loc = time.UTC
	}
	label, since := modelWindow(window)
	bucketSize, bucketCount := channelBucketSpec(label)
	channels, err := st.ListChannelConfigs()
	if err != nil {
		return ChannelListLegacyResponse{}, err
	}
	models, err := st.ListChannelModels("", false)
	if err != nil {
		return ChannelListLegacyResponse{}, err
	}
	counts := channelModelCounts(models)
	summaries, summariesErr := st.GetChannelUsageSummaries(since)
	trends, trendsErr := st.GetChannelUsageTrendsBatch(since, bucketSize, bucketCount, loc)
	enabled, pluginErr := enabledPluginSet(ctx, st)

	response := ChannelListLegacyResponse{RefreshedAt: time.Now().UTC()}
	for _, record := range channels {
		summary := store.UsageSummaryRecord{}
		if summariesErr == nil {
			summary = summaries[record.ID]
		}
		var series []store.UsageTrendRecord
		if trendsErr == nil {
			series = trends[record.ID]
		}
		if series == nil {
			series, _ = st.GetChannelUsageTrends(record.ID, since, bucketSize, bucketCount, loc)
		}
		item := channelListLegacyItemFromRecord(st, record, counts[record.ID], enabledChannelModelCount(record, models, record.ID))
		item.Summary = modelUsageSummary(summary)
		item.Trends = usageTrendLegacyViews(series)
		if pluginErr != nil {
			item.PluginEnabled = true
		} else {
			item.PluginEnabled = channelPluginEnabled(item.ProviderPreset, enabled)
		}
		response.Items = append(response.Items, item)
	}
	return response, nil
}

func channelListLegacyItemFromRecord(st *store.Store, record store.ChannelConfigRecord, modelCount, enabledModelCount int) ChannelListLegacyItem {
	headers := map[string]string{}
	if strings.TrimSpace(record.HeadersJSON) != "" {
		_ = json.Unmarshal([]byte(record.HeadersJSON), &headers)
	}
	capabilities := config.UpstreamCapabilitiesConfig{}
	if strings.TrimSpace(record.CapabilitiesJSON) != "" {
		_ = json.Unmarshal([]byte(record.CapabilitiesJSON), &capabilities)
	}
	proxySettings := netproxy.DefaultSettings()
	if strings.TrimSpace(record.ProxyJSON) != "" {
		_ = json.Unmarshal([]byte(record.ProxyJSON), &proxySettings)
	}
	proxySettings = redactedProxySettings(proxySettings)
	return ChannelListLegacyItem{
		ID: record.ID, Name: record.Name, Description: record.Description, Source: record.Source,
		BaseURL: record.BaseURL, ProviderPreset: record.ProviderPreset, Plan: record.Plan,
		APIType: record.APIType, Mode: record.Mode, Capabilities: capabilities, Endpoints: capabilities.Endpoints,
		CodingPlan:     pkgupstream.IsCodingPlan(record.ProviderPreset, record.Plan),
		PlanName:       pkgupstream.PlanNameFor(record.ProviderPreset, record.Plan),
		PlanNameZh:     pkgupstream.PlanNameZhFor(record.ProviderPreset, record.Plan),
		ProtocolFamily: record.ProtocolFamily, RoutingProfile: record.RoutingProfile,
		APIVersion: record.APIVersion, Deployment: record.Deployment, Project: record.Project,
		Location: record.Location, ModelResource: record.ModelResource, APIKeyHint: record.APIKeyHint,
		SecretStorageMode: st.SecretStorageMode(), Headers: redactHeaders(headers), Proxy: proxySettings,
		Enabled: record.Enabled, Priority: record.Priority, Weight: record.Weight,
		CapacityHint: record.CapacityHint, ModelDiscovery: record.ModelDiscovery,
		ModelCount: modelCount, EnabledModelCount: enabledModelCount,
		CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt,
		LastProbeAt: record.LastProbeAt, LastProbeStatus: record.LastProbeStatus, LastProbeError: record.LastProbeError,
	}
}

func channelBucketSpec(window string) (time.Duration, int) {
	switch window {
	case "30d", "all":
		return 24 * time.Hour, 30
	case "7d":
		return 24 * time.Hour, 7
	default:
		return time.Hour, 24
	}
}

func channelModelCounts(models []store.ChannelModelRecord) map[string]int {
	counts := map[string]int{}
	for _, model := range models {
		counts[model.ChannelID]++
	}
	return counts
}

func enabledChannelModelCount(channelRecord store.ChannelConfigRecord, models []store.ChannelModelRecord, channelID string) int {
	count := 0
	for _, model := range models {
		if model.ChannelID == channelID && model.Enabled {
			count++
		}
	}
	return count
}

func usageTrendLegacyViews(records []store.UsageTrendRecord) []UsageTrendLegacy {
	out := make([]UsageTrendLegacy, 0, len(records))
	for _, record := range records {
		out = append(out, UsageTrendLegacy{
			Time: record.Time, RequestCount: record.RequestCount, FailedRequest: record.FailedRequest,
			MissingUsage: record.MissingUsage, TotalTokens: record.TotalTokens,
			ModelCount: record.ModelCount, RPM: record.RPM, TPM: record.TPM,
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

func isSecretHeader(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key == "authorization" || strings.Contains(key, "api-key") || strings.Contains(key, "apikey") || strings.Contains(key, "token")
}

func redactedProxySettings(settings netproxy.Settings) netproxy.Settings {
	settings.HTTPProxy = redactProxyPassword(settings.HTTPProxy)
	settings.HTTPSProxy = redactProxyPassword(settings.HTTPSProxy)
	return settings
}

func redactProxyPassword(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, ok := parseProxyForRedaction(raw)
	if !ok || parsed.User == nil {
		return raw
	}
	username := parsed.User.Username()
	if _, hasPassword := parsed.User.Password(); !hasPassword {
		return raw
	}
	parsed.User = url.UserPassword(username, proxyRedactedPassword)
	return parsed.String()
}

func parseProxyForRedaction(raw string) (*url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return nil, false
	}
	return parsed, true
}

func enabledPluginSet(ctx context.Context, st *store.Store) (map[string]bool, error) {
	settings := channelPluginSettings{}
	if _, err := st.LoadAppSettingJSON(ctx, pluginsSettingsKey, &settings); err != nil {
		return nil, err
	}
	enabled := make(map[string]bool, len(settings.Enabled))
	for _, id := range settings.Enabled {
		enabled[id] = true
	}
	return enabled, nil
}

func channelPluginEnabled(presetID string, enabled map[string]bool) bool {
	if strings.TrimSpace(presetID) == "" {
		return true
	}
	plugin, ok := pkgupstream.PluginForPreset(presetID)
	if !ok {
		return true
	}
	return enabled[plugin.ID]
}
