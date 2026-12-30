package query

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/redaction"
	"github.com/kingfs/Trajecta/internal/store"
	pkgupstream "github.com/kingfs/Trajecta/pkg/upstream"
)

// ChannelListLegacyResponse is the JSON of GET /api/channels, mirroring
// internal/monitor.channelListResponse.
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

const (
	proxyRedactedPasswordLegacy = "xxxxx"
	channelPluginsSettingsKey   = "plugins.channels"
)

type channelPluginSettingsLegacy struct {
	Enabled   []string  `json:"enabled"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// LoadChannelListLegacy builds the channel list, including the windowed usage
// summary/trends when includeUsage is set and the cosmetic plugin-enabled
// annotation. With includeUsage false it only reads channel configuration,
// model counts and plugin state, so the configuration page never pays for the
// usage aggregation passes.
func LoadChannelListLegacy(ctx context.Context, st *store.Store, window string, includeUsage bool, loc *time.Location) (ChannelListLegacyResponse, error) {
	if loc == nil {
		loc = time.UTC
	}
	channels, err := st.ListChannelConfigs()
	if err != nil {
		return ChannelListLegacyResponse{}, err
	}
	models, err := st.ListChannelModels("", false)
	if err != nil {
		return ChannelListLegacyResponse{}, err
	}
	counts := channelModelCountsLegacy(models)
	items := make([]ChannelListLegacyItem, 0, len(channels))
	if includeUsage {
		windowLabel, since := analyticsWindowFor(window)
		bucketSize, bucketCount := analyticsBucketSpecFor(windowLabel)
		anchor := analyticsTrendAnchorFor(windowLabel)
		summaries, summariesErr := st.GetChannelUsageSummaries(since)
		trends, trendsErr := st.GetChannelUsageTrendsBatchAt(anchor, since, bucketSize, bucketCount, loc)
		channelSummary := func(channelID string) store.UsageSummaryRecord {
			if summariesErr == nil {
				return summaries[channelID]
			}
			summary, err := st.GetChannelUsageSummary(channelID, since)
			if err != nil {
				return store.UsageSummaryRecord{}
			}
			return summary
		}
		channelTrends := func(channelID string) []store.UsageTrendRecord {
			if trendsErr == nil {
				if series, ok := trends[channelID]; ok {
					return series
				}
			}
			series, err := st.GetChannelUsageTrendsAt(channelID, anchor, since, bucketSize, bucketCount, loc)
			if err != nil {
				return nil
			}
			return series
		}
		for _, record := range channels {
			item := channelListLegacyItemFromRecord(st, record, counts[record.ID], enabledChannelModelCountLegacy(record, models, record.ID))
			item.Summary = modelUsageSummaryLegacy(channelSummary(record.ID))
			item.Trends = usageTrendLegacyViews(channelTrends(record.ID))
			items = append(items, item)
		}
	} else {
		for _, record := range channels {
			item := channelListLegacyItemFromRecord(st, record, counts[record.ID], enabledChannelModelCountLegacy(record, models, record.ID))
			items = append(items, item)
		}
	}
	annotateChannelListItemsPluginState(ctx, st, items)
	return ChannelListLegacyResponse{Items: items, RefreshedAt: time.Now().UTC()}, nil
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
	proxySettings = redactedProxySettingsLegacy(proxySettings)
	// The list endpoint is a primary read path too: apply the same safe hint
	// policy as channel detail/credentials. Recompute from a readable key so a
	// stale stored hint cannot leak it, and sanitize legacy raw short hints when
	// no plaintext is available.
	hint := redaction.SanitizeStoredAPIKeyHint(record.APIKeyHint)
	if key := strings.TrimSpace(string(record.APIKeyCiphertext)); key != "" {
		hint = redaction.APIKeyHint(key)
	}
	return ChannelListLegacyItem{
		ID:                record.ID,
		Name:              record.Name,
		Description:       record.Description,
		Source:            record.Source,
		BaseURL:           record.BaseURL,
		ProviderPreset:    record.ProviderPreset,
		Plan:              record.Plan,
		APIType:           record.APIType,
		Mode:              record.Mode,
		Capabilities:      capabilities,
		Endpoints:         capabilities.Endpoints,
		CodingPlan:        pkgupstream.IsCodingPlan(record.ProviderPreset, record.Plan),
		PlanName:          pkgupstream.PlanNameFor(record.ProviderPreset, record.Plan),
		PlanNameZh:        pkgupstream.PlanNameZhFor(record.ProviderPreset, record.Plan),
		ProtocolFamily:    record.ProtocolFamily,
		RoutingProfile:    record.RoutingProfile,
		APIVersion:        record.APIVersion,
		Deployment:        record.Deployment,
		Project:           record.Project,
		Location:          record.Location,
		ModelResource:     record.ModelResource,
		APIKeyHint:        hint,
		SecretStorageMode: st.SecretStorageMode(),
		Headers:           redactListHeaders(headers),
		Proxy:             proxySettings,
		Enabled:           record.Enabled,
		Priority:          record.Priority,
		Weight:            record.Weight,
		CapacityHint:      record.CapacityHint,
		ModelDiscovery:    record.ModelDiscovery,
		ModelCount:        modelCount,
		EnabledModelCount: enabledModelCount,
		CreatedAt:         record.CreatedAt,
		UpdatedAt:         record.UpdatedAt,
		LastProbeAt:       record.LastProbeAt,
		LastProbeStatus:   record.LastProbeStatus,
		LastProbeError:    record.LastProbeError,
	}
}

func channelModelCountsLegacy(models []store.ChannelModelRecord) map[string]int {
	counts := map[string]int{}
	for _, model := range models {
		counts[model.ChannelID]++
	}
	return counts
}

func enabledChannelModelCountLegacy(channelRecord store.ChannelConfigRecord, models []store.ChannelModelRecord, channelID string) int {
	count := 0
	for _, model := range models {
		if model.ChannelID == channelID && channel.ModelRoutable(channelRecord, model) {
			count++
		}
	}
	return count
}

func redactListHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		if isSecretListHeader(key) && strings.TrimSpace(value) != "" {
			out[key] = "***"
			continue
		}
		out[key] = value
	}
	return out
}

func isSecretListHeader(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key == "authorization" || strings.Contains(key, "api-key") || strings.Contains(key, "apikey") || strings.Contains(key, "token")
}

func redactedProxySettingsLegacy(settings netproxy.Settings) netproxy.Settings {
	settings.HTTPProxy = redactListProxyPassword(settings.HTTPProxy)
	settings.HTTPSProxy = redactListProxyPassword(settings.HTTPSProxy)
	return settings
}

func redactListProxyPassword(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, ok := parseListProxyForRedaction(raw)
	if !ok || parsed.User == nil {
		return raw
	}
	username := parsed.User.Username()
	if _, hasPassword := parsed.User.Password(); !hasPassword {
		return raw
	}
	parsed.User = url.UserPassword(username, proxyRedactedPasswordLegacy)
	return parsed.String()
}

func parseListProxyForRedaction(raw string) (*url.URL, bool) {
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

func annotateChannelListItemsPluginState(ctx context.Context, st *store.Store, items []ChannelListLegacyItem) {
	if st == nil || len(items) == 0 {
		return
	}
	enabled, err := enabledListPluginSet(ctx, st)
	if err != nil {
		for i := range items {
			items[i].PluginEnabled = true
		}
		return
	}
	for i := range items {
		items[i].PluginEnabled = channelListPluginEnabled(items[i].ProviderPreset, enabled)
	}
}

func enabledListPluginSet(ctx context.Context, st *store.Store) (map[string]bool, error) {
	if st == nil {
		return map[string]bool{}, nil
	}
	var stored channelPluginSettingsLegacy
	found, err := st.LoadAppSettingJSON(ctx, channelPluginsSettingsKey, &stored)
	if err != nil {
		return nil, err
	}
	enabled := make(map[string]bool, len(stored.Enabled))
	if !found {
		return enabled, nil
	}
	for _, id := range stored.Enabled {
		plugin, ok := pkgupstream.LookupPlugin(id)
		if !ok || enabled[plugin.ID] {
			continue
		}
		enabled[plugin.ID] = true
	}
	return enabled, nil
}

func channelListPluginEnabled(presetID string, enabled map[string]bool) bool {
	if strings.TrimSpace(presetID) == "" {
		return true
	}
	plugin, ok := pkgupstream.PluginForPreset(presetID)
	if !ok {
		return true
	}
	return enabled[plugin.ID]
}
