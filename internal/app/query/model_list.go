package query

import (
	"context"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// ModelListLegacyResponse is the JSON of GET /api/models, mirroring
// internal/monitor.modelListResponse.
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
	Trends              []UsageTrendLegacy      `json:"trends,omitempty"`
}

// LoadModelListLegacy builds the usage-facing model list. window uses the
// Monitor vocabulary (today/7d/30d/all); q filters by model or display name.
func LoadModelListLegacy(ctx context.Context, st *store.Store, window, q string, loc *time.Location) (ModelListLegacyResponse, error) {
	if loc == nil {
		loc = time.UTC
	}
	label, since := analyticsWindowFor(window)
	now := time.Now().UTC()
	items, err := st.ListModelCatalogAnalytics(since, now.Add(-24*time.Hour))
	if err != nil {
		return ModelListLegacyResponse{}, err
	}
	bucketSize, bucketCount := analyticsBucketSpecFor(label)
	trends, trendsErr := st.GetModelUsageTrendsBatchAt(analyticsTrendAnchorFor(label), since, bucketSize, bucketCount, loc)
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
			Model:               item.Model,
			DisplayName:         item.DisplayName,
			ProviderCount:       item.ProviderCount,
			ChannelCount:        item.ChannelCount,
			EnabledChannelCount: item.EnabledChannelCount,
			Channels:            item.Channels,
			Summary:             modelUsageSummaryLegacy(item.Summary),
			Today:               modelUsageSummaryLegacy(item.Today),
		})
		if trendsErr == nil {
			if series, ok := trends[item.Model]; ok {
				response.Items[len(response.Items)-1].Trends = usageTrendLegacyViews(series)
			}
		}
	}
	return response, nil
}
