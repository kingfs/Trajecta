// server_usage.go holds the read-only data-plane API usage statistics endpoints
// (endpoint / model / provider dimensions) and their response views.

package monitor

import (
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

type apiUsageResponse struct {
	Dimension   string                 `json:"dimension"`
	Window      string                 `json:"window"`
	Since       string                 `json:"since,omitempty"`
	Until       string                 `json:"until"`
	RefreshedAt string                 `json:"refreshed_at"`
	Filters     apiUsageFiltersView    `json:"filters"`
	Summary     apiUsageSummaryView    `json:"summary"`
	Items       []apiUsageItemView     `json:"items"`
	Page        int                    `json:"page"`
	PageSize    int                    `json:"page_size"`
	Total       int                    `json:"total"`
	TotalPages  int                    `json:"total_pages"`
	HasMore     bool                   `json:"has_more"`
	Timeline    []apiUsageTimelineView `json:"timeline"`
	Hotspots    apiUsageHotspotsView   `json:"hotspots"`
}

type apiUsageFiltersView struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Endpoint string `json:"endpoint"`
}

type apiUsageSummaryView struct {
	RequestCount   int     `json:"request_count"`
	SuccessRequest int     `json:"success_request"`
	FailedRequest  int     `json:"failed_request"`
	SuccessRate    float64 `json:"success_rate"`
	TotalTokens    int     `json:"total_tokens"`
	AvgTTFTMs      int     `json:"avg_ttft_ms"`
	AvgDurationMs  int64   `json:"avg_duration_ms"`
	P95TTFTMs      int     `json:"p95_ttft_ms"`
	P95DurationMs  int64   `json:"p95_duration_ms"`
	CurrentRPM     int     `json:"current_rpm"`
	CurrentTPM     int     `json:"current_tpm"`
	AvgRPM         float64 `json:"avg_rpm"`
	AvgTPM         float64 `json:"avg_tpm"`
	PeakRPM        int     `json:"peak_rpm"`
	PeakTPM        int     `json:"peak_tpm"`
	// RatesSampledAt is omitted when the window matched no rows, the same
	// sampling rule as the Overview summary.
	RatesSampledAt string `json:"rates_sampled_at,omitempty"`
}

type apiUsageItemView struct {
	Label          string  `json:"label"`
	RequestCount   int     `json:"request_count"`
	SuccessRequest int     `json:"success_request"`
	FailedRequest  int     `json:"failed_request"`
	SuccessRate    float64 `json:"success_rate"`
	TotalTokens    int     `json:"total_tokens"`
	AvgTTFTMs      int     `json:"avg_ttft_ms"`
	AvgDurationMs  int64   `json:"avg_duration_ms"`
	P95TTFTMs      int     `json:"p95_ttft_ms"`
	P95DurationMs  int64   `json:"p95_duration_ms"`
	RequestShare   float64 `json:"request_share"`
	TokenShare     float64 `json:"token_share"`
}

type apiUsageTimelineView struct {
	Time           time.Time `json:"time"`
	RequestCount   int       `json:"request_count"`
	SuccessRequest int       `json:"success_request"`
	FailedRequest  int       `json:"failed_request"`
	SuccessRate    float64   `json:"success_rate"`
	TotalTokens    int       `json:"total_tokens"`
	AvgTTFTMs      int       `json:"avg_ttft_ms"`
	AvgDurationMs  int64     `json:"avg_duration_ms"`
}

type apiUsageHotspotsView struct {
	Requests []apiUsageHotspotRequestView `json:"requests"`
	Tokens   []apiUsageHotspotTokenView   `json:"tokens"`
	Failures []apiUsageHotspotFailureView `json:"failures"`
	Latency  []apiUsageHotspotLatencyView `json:"latency"`
}

type apiUsageHotspotRequestView struct {
	Label        string `json:"label"`
	RequestCount int    `json:"request_count"`
}

type apiUsageHotspotTokenView struct {
	Label       string `json:"label"`
	TotalTokens int    `json:"total_tokens"`
}

type apiUsageHotspotFailureView struct {
	Label         string `json:"label"`
	FailedRequest int    `json:"failed_request"`
}

type apiUsageHotspotLatencyView struct {
	Label         string `json:"label"`
	P95DurationMs int64  `json:"p95_duration_ms"`
}

// usageAPIHandler serves one usage dimension. Non-GET methods are answered
// before the store check so a caller always sees 405 on a wrong method.
func usageAPIHandler(st *store.Store, dimension store.UsageDimension) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}

		query := r.URL.Query()
		windowLabel, since := parseAnalyticsWindow(query.Get("window"))
		bucketSize, bucketCount := analyticsBucketSpec(windowLabel)
		modelFilter := strings.TrimSpace(query.Get("model"))
		providerFilter := strings.TrimSpace(query.Get("provider"))
		endpointFilter := strings.TrimSpace(query.Get("endpoint"))
		page := parseInt(query.Get("page"), 1)
		if page < 1 {
			page = 1
		}
		// `limit` is accepted as an alias for `page_size` only when page_size
		// is absent (an empty value is treated as absent).
		pageSizeRaw := strings.TrimSpace(query.Get("page_size"))
		if pageSizeRaw == "" {
			pageSizeRaw = strings.TrimSpace(query.Get("limit"))
		}
		pageSize := parsePageSize(pageSizeRaw)

		// Rolling windows anchor the grid and the average rates at now; "all"
		// leaves the anchor to the store so it can use the latest matching
		// record (or now when the window is empty).
		anchor := time.Time{}
		if windowLabel != "all" {
			anchor = time.Now().UTC()
		}
		result, err := st.UsageStats(store.UsageStatsOptions{
			Dimension:   dimension,
			Since:       since,
			Anchor:      anchor,
			BucketSize:  bucketSize,
			BucketCount: bucketCount,
			Location:    DisplayLocation(),
			Model:       modelFilter,
			Provider:    providerFilter,
			Endpoint:    endpointFilter,
			Sort:        query.Get("sort"),
			Page:        page,
			PageSize:    pageSize,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "usage stats error: " + err.Error()})
			return
		}
		resp := apiUsageResponseFromStore(windowLabel, result, apiUsageFiltersView{
			Model:    modelFilter,
			Provider: providerFilter,
			Endpoint: endpointFilter,
		})
		resp.RefreshedAt = apiUsageTimeString(time.Now().UTC())
		writeJSON(w, http.StatusOK, resp)
	}
}

func apiUsageResponseFromStore(windowLabel string, result store.UsageStatsResult, filters apiUsageFiltersView) apiUsageResponse {
	resp := apiUsageResponse{
		Dimension: string(result.Dimension),
		Window:    windowLabel,
		Since:     apiUsageTimeString(result.Since),
		Until:     apiUsageTimeString(result.Until),
		Filters:   filters,
		Summary: apiUsageSummaryView{
			RequestCount:   result.Summary.RequestCount,
			SuccessRequest: result.Summary.SuccessRequest,
			FailedRequest:  result.Summary.FailedRequest,
			SuccessRate:    result.Summary.SuccessRate,
			TotalTokens:    result.Summary.TotalTokens,
			AvgTTFTMs:      result.Summary.AvgTTFTMs,
			AvgDurationMs:  result.Summary.AvgDurationMs,
			P95TTFTMs:      result.Summary.P95TTFTMs,
			P95DurationMs:  result.Summary.P95DurationMs,
			CurrentRPM:     result.Summary.CurrentRPM,
			CurrentTPM:     result.Summary.CurrentTPM,
			AvgRPM:         result.Summary.AvgRPM,
			AvgTPM:         result.Summary.AvgTPM,
			PeakRPM:        result.Summary.PeakRPM,
			PeakTPM:        result.Summary.PeakTPM,
			RatesSampledAt: apiUsageTimeString(result.Summary.RatesSampledAt),
		},
		Items:      make([]apiUsageItemView, 0, len(result.Items)),
		Page:       result.Page,
		PageSize:   result.PageSize,
		Total:      result.Total,
		TotalPages: result.TotalPages,
		HasMore:    result.HasMore,
		Timeline:   make([]apiUsageTimelineView, 0, len(result.Timeline)),
		Hotspots: apiUsageHotspotsView{
			Requests: make([]apiUsageHotspotRequestView, 0, len(result.Hotspots.Requests)),
			Tokens:   make([]apiUsageHotspotTokenView, 0, len(result.Hotspots.Tokens)),
			Failures: make([]apiUsageHotspotFailureView, 0, len(result.Hotspots.Failures)),
			Latency:  make([]apiUsageHotspotLatencyView, 0, len(result.Hotspots.Latency)),
		},
	}
	for _, item := range result.Items {
		resp.Items = append(resp.Items, apiUsageItemView{
			Label:          item.Label,
			RequestCount:   item.RequestCount,
			SuccessRequest: item.SuccessRequest,
			FailedRequest:  item.FailedRequest,
			SuccessRate:    item.SuccessRate,
			TotalTokens:    item.TotalTokens,
			AvgTTFTMs:      item.AvgTTFTMs,
			AvgDurationMs:  item.AvgDurationMs,
			P95TTFTMs:      item.P95TTFTMs,
			P95DurationMs:  item.P95DurationMs,
			RequestShare:   item.RequestShare,
			TokenShare:     item.TokenShare,
		})
	}
	for _, item := range result.Timeline {
		resp.Timeline = append(resp.Timeline, apiUsageTimelineView{
			Time:           item.Time,
			RequestCount:   item.RequestCount,
			SuccessRequest: item.SuccessRequest,
			FailedRequest:  item.FailedRequest,
			SuccessRate:    item.SuccessRate,
			TotalTokens:    item.TotalTokens,
			AvgTTFTMs:      item.AvgTTFTMs,
			AvgDurationMs:  item.AvgDurationMs,
		})
	}
	for _, item := range result.Hotspots.Requests {
		resp.Hotspots.Requests = append(resp.Hotspots.Requests, apiUsageHotspotRequestView{
			Label:        item.Label,
			RequestCount: int(item.Value),
		})
	}
	for _, item := range result.Hotspots.Tokens {
		resp.Hotspots.Tokens = append(resp.Hotspots.Tokens, apiUsageHotspotTokenView{
			Label:       item.Label,
			TotalTokens: int(item.Value),
		})
	}
	for _, item := range result.Hotspots.Failures {
		resp.Hotspots.Failures = append(resp.Hotspots.Failures, apiUsageHotspotFailureView{
			Label:         item.Label,
			FailedRequest: int(item.Value),
		})
	}
	for _, item := range result.Hotspots.Latency {
		resp.Hotspots.Latency = append(resp.Hotspots.Latency, apiUsageHotspotLatencyView{
			Label:         item.Label,
			P95DurationMs: item.Value,
		})
	}
	return resp
}

// apiUsageTimeString renders an optional UTC instant as RFC3339; the zero value
// becomes the empty string so omitempty drops the field.
func apiUsageTimeString(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
