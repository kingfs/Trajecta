package query

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// ParseListFilter turns a trace/session list query string into a store filter.
// The Monitor's legacy parseListFilter delegates here so the read model and the
// handler answer the same request with the same rows. Each facet accepts both
// repeated parameters and comma-separated values, combined with OR.
func ParseListFilter(values url.Values, loc *time.Location) store.ListFilter {
	if values == nil {
		return store.ListFilter{}
	}
	var since time.Time
	if raw := strings.TrimSpace(values.Get("window")); raw != "" {
		_, since = trafficListWindowFor(raw, loc)
	}
	return store.ListFilter{
		Since:               since,
		Query:               strings.TrimSpace(values.Get("q")),
		Endpoint:            strings.TrimSpace(values.Get("endpoint")),
		SelectedUpstream:    strings.TrimSpace(values.Get("upstream")),
		Status:              strings.TrimSpace(values.Get("status")),
		Channels:            parseListMultiValues(values, "channel", "channels"),
		Models:              parseListMultiValues(values, "model", "models"),
		Providers:           parseListMultiValues(values, "provider", "providers"),
		Harnesses:           parseListMultiValues(values, "harness", "harnesses"),
		ObservationStatuses: parseListObservationStatuses(values),
		MissingUsage:        parseListBool(values.Get("missing_usage")),
		MinDurationMs:       int64(parseListInt(values.Get("min_duration_ms"))),
		MaxDurationMs:       int64(parseListInt(values.Get("max_duration_ms"))),
		MinTTFTMs:           int64(parseListInt(values.Get("min_ttft_ms"))),
		MaxTTFTMs:           int64(parseListInt(values.Get("max_ttft_ms"))),
		MinTokens:           parseListInt(values.Get("min_tokens")),
		MaxTokens:           parseListInt(values.Get("max_tokens")),
	}
}

// parseListMultiValues reads one filter facet from its query aliases. Every
// alias supports both repeated query parameters and comma-separated values;
// entries are trimmed, emptied values are dropped and duplicates are removed
// case-insensitively. The first spelling is preserved.
func parseListMultiValues(values url.Values, keys ...string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, key := range keys {
		for _, raw := range values[key] {
			for _, part := range strings.Split(raw, ",") {
				value := strings.TrimSpace(part)
				if value == "" {
					continue
				}
				dedupeKey := strings.ToLower(value)
				if _, ok := seen[dedupeKey]; ok {
					continue
				}
				seen[dedupeKey] = struct{}{}
				out = append(out, value)
			}
		}
	}
	return out
}

// parseListObservationStatuses narrows observation values to the closed
// vocabulary the store understands, normalizing them to lower case.
func parseListObservationStatuses(values url.Values) []string {
	var out []string
	for _, value := range parseListMultiValues(values, "observation", "observations", "observation_status") {
		status := strings.ToLower(value)
		switch status {
		case "unparsed", "parsed", "failed", "queued", "running", "unsupported":
			out = append(out, status)
		}
	}
	return out
}

// ParseSessionListFilter extends ParseListFilter with the session-only
// `project` facet. The trace list has no project facet, so the parameter is
// parsed only for sessions; a parameter the trace list silently ignored would
// read as a filter that did not work.
func ParseSessionListFilter(values url.Values, loc *time.Location) store.ListFilter {
	filter := ParseListFilter(values, loc)
	if values != nil {
		filter.Project = strings.TrimSpace(values.Get("project"))
	}
	return filter
}

// ParseIncludeUsage reports whether a list read should compute its windowed
// usage aggregates. Missing or unrecognised values keep the historical
// include-usage behaviour; only an explicit false-ish value disables it. The
// Monitor uses this for the channel configuration list, which needs no usage
// summaries or trends.
func ParseIncludeUsage(values url.Values) bool {
	if values == nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(values.Get("include_usage"))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

// analyticsWindowFor is the Monitor's parseAnalyticsWindow without the global
// display-location read. Rolling windows are anchored to UTC now; the location
// only enters when the caller buckets the returned span.
func analyticsWindowFor(value string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", now.Add(-24 * time.Hour)
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	case "all":
		return "all", time.Time{}
	default:
		return "today", now.Add(-24 * time.Hour)
	}
}

// trafficListWindowFor mirrors the Monitor's parseListWindow: the traffic
// list endpoints start 今天 at local midnight in the supplied display
// timezone, while 24h is the trailing 24 hours and the other windows stay
// rolling. Other analytics reads keep analyticsWindowFor's rolling "today".
func trafficListWindowFor(value string, loc *time.Location) (string, time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "":
		return "today", startOfListDisplayDay(now, loc)
	case "24h":
		return "today", now.Add(-24 * time.Hour)
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	case "all":
		return "all", time.Time{}
	default:
		return "today", startOfListDisplayDay(now, loc)
	}
}

func startOfListDisplayDay(now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	year, month, day := now.In(loc).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, loc)
}

// analyticsBucketSpecFor mirrors the Monitor's analyticsBucketSpec.
func analyticsBucketSpecFor(window string) (time.Duration, int) {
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

// analyticsTrendAnchorFor mirrors the Monitor's chart anchor rule: rolling
// windows end at now, and "all" leaves the anchor zero for a shared grid.
func analyticsTrendAnchorFor(windowLabel string) time.Time {
	if windowLabel == "all" {
		return time.Time{}
	}
	return time.Now().UTC()
}

func parseListBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseListInt(raw string) int {
	if raw == "" {
		return 0
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return value
}
