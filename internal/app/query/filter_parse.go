package query

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// ParseListFilter turns the trace-list query string into a store filter. It is
// the same mapping the Monitor has always used (Task 1.37), moved here so the
// transport can parse without importing the Monitor or the store.
func ParseListFilter(values url.Values) store.ListFilter {
	if values == nil {
		return store.ListFilter{}
	}
	var since time.Time
	if raw := strings.TrimSpace(values.Get("window")); raw != "" {
		since = analyticsWindowSince(raw)
	}
	return store.ListFilter{
		Since:             since,
		Query:             strings.TrimSpace(values.Get("q")),
		Provider:          strings.TrimSpace(values.Get("provider")),
		Model:             strings.TrimSpace(values.Get("model")),
		Endpoint:          strings.TrimSpace(values.Get("endpoint")),
		SelectedUpstream:  strings.TrimSpace(values.Get("upstream")),
		Harness:           strings.TrimSpace(values.Get("harness")),
		Status:            strings.TrimSpace(values.Get("status")),
		ObservationStatus: strings.TrimSpace(firstNonEmptyValue(values.Get("observation"), values.Get("observation_status"))),
		MissingUsage:      parseBoolValue(values.Get("missing_usage")),
		MinDurationMs:     int64(parseIntValue(values.Get("min_duration_ms"))),
		MaxDurationMs:     int64(parseIntValue(values.Get("max_duration_ms"))),
		MinTTFTMs:         int64(parseIntValue(values.Get("min_ttft_ms"))),
		MaxTTFTMs:         int64(parseIntValue(values.Get("max_ttft_ms"))),
		MinTokens:         parseIntValue(values.Get("min_tokens")),
		MaxTokens:         parseIntValue(values.Get("max_tokens")),
	}
}

func analyticsWindowSince(raw string) time.Time {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "today":
		return now.Truncate(24 * time.Hour)
	case "7d":
		return now.AddDate(0, 0, -7)
	case "30d":
		return now.AddDate(0, 0, -30)
	case "all", "":
		return time.Time{}
	default:
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			return parsed.UTC()
		}
		return time.Time{}
	}
}

func parseBoolValue(raw string) bool {
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	return err == nil && value
}

func parseIntValue(raw string) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	return value
}

func firstNonEmptyValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
