package query

import (
	"context"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// Legacy /api/models JSON, mirroring internal/monitor.modelListResponse
// (Task 1.38).

type ModelListLegacyResponse struct {
	Items       []ModelListLegacyItem `json:"items"`
	RefreshedAt time.Time             `json:"refreshed_at"`
	Window      string                `json:"window"`
}

type ModelListLegacyItem struct {
	Model               string                  `json:"model"`
	DisplayName         string                  `json:"display_name,omitempty"`
	ProviderCount       int                     `json:"provider_count"`
	ChannelCount        int                     `json:"channel_count"`
	EnabledChannelCount int                     `json:"enabled_channel_count"`
	Channels            []string                `json:"channels"`
	Summary             ModelUsageSummaryLegacy `json:"summary"`
	Today               ModelUsageSummaryLegacy `json:"today"`
}

type ModelUsageSummaryLegacy struct {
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

// LoadModelListLegacy builds the usage-facing model list. window uses the same
// vocabulary as the Monitor (today/7d/30d/all); q filters by model or display
// name.
func LoadModelListLegacy(ctx context.Context, st *store.Store, window, q string) (ModelListLegacyResponse, error) {
	label, since := modelWindow(window)
	items, err := st.ListModelCatalogAnalytics(since, modelTodaySince())
	if err != nil {
		return ModelListLegacyResponse{}, err
	}
	needle := strings.ToLower(strings.TrimSpace(q))
	response := ModelListLegacyResponse{RefreshedAt: time.Now().UTC(), Window: label}
	for _, item := range items {
		if item.Summary.RequestCount == 0 {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(item.Model), needle) && !strings.Contains(strings.ToLower(item.DisplayName), needle) {
			continue
		}
		response.Items = append(response.Items, ModelListLegacyItem{
			Model: item.Model, DisplayName: item.DisplayName,
			ProviderCount: item.ProviderCount, ChannelCount: item.ChannelCount,
			EnabledChannelCount: item.EnabledChannelCount, Channels: item.Channels,
			Summary: modelUsageSummary(item.Summary), Today: modelUsageSummary(item.Today),
		})
	}
	return response, nil
}

func modelUsageSummary(record store.UsageSummaryRecord) ModelUsageSummaryLegacy {
	return ModelUsageSummaryLegacy{
		RequestCount: record.RequestCount, SuccessRequest: record.SuccessRequest,
		FailedRequest: record.FailedRequest, SuccessRate: record.SuccessRate,
		MissingUsage: record.MissingUsage, TotalTokens: record.TotalTokens,
		PromptTokens: record.PromptTokens, CompletionTokens: record.CompletionTokens,
		CachedTokens: record.CachedTokens, AvgTTFT: record.AvgTTFT,
		AvgDurationMs: record.AvgDurationMs, LastSeen: record.LastSeen,
		CurrentRPM: record.CurrentRPM, CurrentTPM: record.CurrentTPM,
		AvgRPM: record.AvgRPM, AvgTPM: record.AvgTPM, RatesSampledAt: record.RatesSampledAt,
	}
}

func modelWindow(raw string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "7d":
		return "7d", now.AddDate(0, 0, -7)
	case "30d":
		return "30d", now.AddDate(0, 0, -30)
	case "all":
		return "all", time.Time{}
	case "today":
		return "today", modelTodaySince()
	default:
		return "today", modelTodaySince()
	}
}

func modelTodaySince() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}
