package query

import (
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// ModelUsageSummaryLegacy mirrors internal/monitor.usageSummaryView and is
// shared by the model list and channel list read models.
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

// UsageTrendLegacy mirrors internal/monitor.usageTrendView.
type UsageTrendLegacy struct {
	Time          time.Time `json:"time"`
	RequestCount  int       `json:"request_count"`
	FailedRequest int       `json:"failed_request"`
	MissingUsage  int       `json:"missing_usage_request"`
	TotalTokens   int       `json:"total_tokens"`
	ModelCount    int       `json:"model_count"`
	AvgTTFTMs     int       `json:"avg_ttft_ms"`
	AvgDurationMs int64     `json:"avg_duration_ms"`
	RPM           float64   `json:"rpm"`
	TPM           float64   `json:"tpm"`
}

func modelUsageSummaryLegacy(record store.UsageSummaryRecord) ModelUsageSummaryLegacy {
	return ModelUsageSummaryLegacy{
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

func usageTrendLegacyViews(records []store.UsageTrendRecord) []UsageTrendLegacy {
	out := make([]UsageTrendLegacy, 0, len(records))
	for _, record := range records {
		out = append(out, UsageTrendLegacy{
			Time:          record.Time,
			RequestCount:  record.RequestCount,
			FailedRequest: record.FailedRequest,
			MissingUsage:  record.MissingUsage,
			TotalTokens:   record.TotalTokens,
			ModelCount:    record.ModelCount,
			AvgTTFTMs:     record.AvgTTFTMs,
			AvgDurationMs: record.AvgDurationMs,
			RPM:           record.RPM,
			TPM:           record.TPM,
		})
	}
	return out
}
