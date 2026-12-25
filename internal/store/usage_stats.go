package store

// Data-plane API usage statistics (#121).
//
// Read-only aggregation over the existing `logs` index: per-dimension usage
// quality (endpoint / model / provider), a zero-filled timeline on the
// analytics bucket grid, hotspots, and summary rates/percentiles. Nothing here
// writes, caches, or depends on a new table: the rows are the same
// client-visible rows Overview and the trace list read, and the metric
// definitions follow Overview (success = 2xx AND empty error_text, tokens over
// every matching row, latency averages/percentiles over positive samples).

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// UsageDimension is the grouping dimension of the API usage statistics.
type UsageDimension string

const (
	UsageDimensionEndpoint UsageDimension = "endpoint"
	UsageDimensionModel    UsageDimension = "model"
	UsageDimensionProvider UsageDimension = "provider"
)

// usageDimensionGroupExprs maps each supported dimension to the SQL expression
// rows are grouped by. The expression is interpolated into query text, so only
// dimensions present in this map are accepted.
var usageDimensionGroupExprs = map[UsageDimension]string{
	UsageDimensionEndpoint: "endpoint",
	UsageDimensionModel:    "LOWER(model)",
	UsageDimensionProvider: "provider",
}

const (
	usageSortRequests = "requests"
	usageSortTokens   = "tokens"
	usageSortFailures = "failures"
	usageSortLatency  = "latency"

	usageHotspotLimit = 5
)

// UsageStatsOptions selects the window, filters, ordering and page of one
// usage statistics read.
type UsageStatsOptions struct {
	Dimension UsageDimension
	// Since is the inclusive lower bound of the window; zero means all time.
	Since time.Time
	// Anchor ends the timeline grid and the average-rate span when non-zero.
	// A zero Anchor keeps the API's default: now for a finite window, and the
	// latest matching record (or now when there is none) for an unbounded one.
	Anchor      time.Time
	BucketSize  time.Duration
	BucketCount int
	Location    *time.Location
	Model       string
	Provider    string
	Endpoint    string
	Sort        string
	Page        int
	PageSize    int
}

// UsageStatsSummary mirrors the Overview summary metric definitions.
type UsageStatsSummary struct {
	RequestCount   int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	TotalTokens    int
	AvgTTFTMs      int
	AvgDurationMs  int64
	P95TTFTMs      int
	P95DurationMs  int64
	CurrentRPM     int
	CurrentTPM     int
	AvgRPM         float64
	AvgTPM         float64
	PeakRPM        int
	PeakTPM        int
	RatesSampledAt time.Time
}

// UsageStatsItem is one dimension group in the window.
type UsageStatsItem struct {
	Label          string
	RequestCount   int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	TotalTokens    int
	AvgTTFTMs      int
	AvgDurationMs  int64
	P95TTFTMs      int
	P95DurationMs  int64
	RequestShare   float64
	TokenShare     float64
}

// UsageStatsTimelineItem is one zero-filled bucket of the analytics grid.
type UsageStatsTimelineItem struct {
	Time           time.Time
	RequestCount   int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	TotalTokens    int
	AvgTTFTMs      int
	AvgDurationMs  int64
}

// UsageStatsHotspotItem is one top-N leaderboard entry for a metric.
type UsageStatsHotspotItem struct {
	Label string
	Value int64
}

// UsageStatsHotspots ranks the top groups of the window by each headline
// metric. Every list is non-nil and only contains groups with a positive
// metric.
type UsageStatsHotspots struct {
	Requests []UsageStatsHotspotItem
	Tokens   []UsageStatsHotspotItem
	Failures []UsageStatsHotspotItem
	Latency  []UsageStatsHotspotItem
}

// UsageStatsResult is one complete read: resolved window bounds, summary,
// current page, timeline and hotspots.
type UsageStatsResult struct {
	Dimension  UsageDimension
	Since      time.Time
	Until      time.Time
	Summary    UsageStatsSummary
	Items      []UsageStatsItem
	Page       int
	PageSize   int
	Total      int
	TotalPages int
	HasMore    bool
	Timeline   []UsageStatsTimelineItem
	Hotspots   UsageStatsHotspots
}

// usageGroupAggregate is the per-group SQL aggregate. The sums and sample
// counts are kept raw so the window summary can be summed from the groups
// without a second pass over the same rows.
type usageGroupAggregate struct {
	label           string
	requestCount    int
	successRequest  int
	totalTokens     int
	ttftSum         int64
	ttftSamples     int
	durationSum     int64
	durationSamples int
}

type usageTimelineBucket struct {
	requests      int
	success       int
	totalTokens   int
	ttftSum       int64
	ttftCount     int
	durationSum   int64
	durationCount int
}

type usageMinuteBucket struct {
	requests int
	tokens   int
}

// UsageStats aggregates the filtered, client-visible log rows for one
// dimension.
func (s *Store) UsageStats(opts UsageStatsOptions) (UsageStatsResult, error) {
	groupExpr, ok := usageDimensionGroupExprs[opts.Dimension]
	if !ok {
		return UsageStatsResult{}, fmt.Errorf("unsupported usage dimension %q", opts.Dimension)
	}
	if opts.BucketSize <= 0 {
		opts.BucketSize = time.Hour
	}
	if opts.BucketCount <= 0 {
		opts.BucketCount = 24
	}
	page, pageSize := normalizePage(opts.Page, opts.PageSize)
	since := opts.Since.UTC()
	if opts.Since.IsZero() {
		since = time.Time{}
	}
	whereSQL, whereArgs := usageStatsLogWhere(opts)

	groups, latest, err := s.usageGroupAggregates(whereSQL, whereArgs, groupExpr)
	if err != nil {
		return UsageStatsResult{}, err
	}

	now := time.Now().UTC()
	anchor := opts.Anchor.UTC()
	if opts.Anchor.IsZero() {
		switch {
		case !since.IsZero():
			anchor = now
		case !latest.IsZero():
			anchor = latest
		default:
			anchor = now
		}
	}

	result := UsageStatsResult{
		Dimension: opts.Dimension,
		Since:     since,
		Until:     anchor,
		Items:     make([]UsageStatsItem, 0),
		Page:      page,
		PageSize:  pageSize,
		Hotspots: UsageStatsHotspots{
			Requests: make([]UsageStatsHotspotItem, 0),
			Tokens:   make([]UsageStatsHotspotItem, 0),
			Failures: make([]UsageStatsHotspotItem, 0),
			Latency:  make([]UsageStatsHotspotItem, 0),
		},
	}
	if len(groups) == 0 {
		result.Timeline = emptyUsageTimeline(anchor, opts)
		return result, nil
	}

	var (
		totalRequests   int
		totalSuccess    int
		totalTokens     int
		ttftSum         int64
		ttftSamples     int
		durationSum     int64
		durationSamples int
	)
	for _, group := range groups {
		totalRequests += group.requestCount
		totalSuccess += group.successRequest
		totalTokens += group.totalTokens
		ttftSum += group.ttftSum
		ttftSamples += group.ttftSamples
		durationSum += group.durationSum
		durationSamples += group.durationSamples
	}
	result.Summary.RequestCount = totalRequests
	result.Summary.SuccessRequest = totalSuccess
	result.Summary.FailedRequest = totalRequests - totalSuccess
	result.Summary.TotalTokens = totalTokens
	if totalRequests > 0 {
		result.Summary.SuccessRate = 100.0 * float64(totalSuccess) / float64(totalRequests)
	}
	if ttftSamples > 0 {
		result.Summary.AvgTTFTMs = int(math.Round(float64(ttftSum) / float64(ttftSamples)))
	}
	if durationSamples > 0 {
		result.Summary.AvgDurationMs = int64(math.Round(float64(durationSum) / float64(durationSamples)))
	}
	if totalRequests > 0 {
		p95TTFT, err := s.overviewPercentile("ttft_ms", whereSQL, whereArgs, 0.95, ttftSamples)
		if err != nil {
			return UsageStatsResult{}, err
		}
		p95Duration, err := s.overviewPercentile("duration_ms", whereSQL, whereArgs, 0.95, durationSamples)
		if err != nil {
			return UsageStatsResult{}, err
		}
		result.Summary.P95TTFTMs = int(p95TTFT)
		result.Summary.P95DurationMs = p95Duration
		currentRPM, currentTPM, err := s.currentRatesAll(whereSQL, whereArgs)
		if err != nil {
			return UsageStatsResult{}, err
		}
		result.Summary.CurrentRPM = currentRPM
		result.Summary.CurrentTPM = currentTPM
		// Same sampling rule as Overview: an empty window keeps the zero
		// instant so the response omits rates_sampled_at.
		result.Summary.RatesSampledAt = now
	}
	if !since.IsZero() {
		// Average rates divide the window totals by the elapsed span from the
		// window start to the anchor; an unbounded window has no finite span.
		windowMinutes := rateWindowMinutes(since, anchor)
		result.Summary.AvgRPM, result.Summary.AvgTPM = rateAvg(totalRequests, totalTokens, windowMinutes)
	}

	p95TTFTByLabel := map[string]int64{}
	if ttftSamples > 0 {
		p95TTFTByLabel, err = s.usageGroupPercentile(whereSQL, whereArgs, groupExpr, "ttft_ms")
		if err != nil {
			return UsageStatsResult{}, err
		}
	}
	p95DurationByLabel := map[string]int64{}
	if durationSamples > 0 {
		p95DurationByLabel, err = s.usageGroupPercentile(whereSQL, whereArgs, groupExpr, "duration_ms")
		if err != nil {
			return UsageStatsResult{}, err
		}
	}

	items := make([]UsageStatsItem, 0, len(groups))
	for _, group := range groups {
		item := UsageStatsItem{
			Label:          group.label,
			RequestCount:   group.requestCount,
			SuccessRequest: group.successRequest,
			FailedRequest:  group.requestCount - group.successRequest,
			TotalTokens:    group.totalTokens,
			P95TTFTMs:      int(p95TTFTByLabel[group.label]),
			P95DurationMs:  p95DurationByLabel[group.label],
		}
		if group.requestCount > 0 {
			item.SuccessRate = 100.0 * float64(group.successRequest) / float64(group.requestCount)
		}
		if group.ttftSamples > 0 {
			item.AvgTTFTMs = int(math.Round(float64(group.ttftSum) / float64(group.ttftSamples)))
		}
		if group.durationSamples > 0 {
			item.AvgDurationMs = int64(math.Round(float64(group.durationSum) / float64(group.durationSamples)))
		}
		if totalRequests > 0 {
			item.RequestShare = 100.0 * float64(item.RequestCount) / float64(totalRequests)
		}
		if totalTokens > 0 {
			item.TokenShare = 100.0 * float64(item.TotalTokens) / float64(totalTokens)
		}
		items = append(items, item)
	}

	// Hotspots rank every matching group, not only the returned page.
	result.Hotspots.Requests = usageHotspots(items, func(item UsageStatsItem) int64 { return int64(item.RequestCount) })
	result.Hotspots.Tokens = usageHotspots(items, func(item UsageStatsItem) int64 { return int64(item.TotalTokens) })
	result.Hotspots.Failures = usageHotspots(items, func(item UsageStatsItem) int64 { return int64(item.FailedRequest) })
	result.Hotspots.Latency = usageHotspots(items, func(item UsageStatsItem) int64 { return item.P95DurationMs })

	sortUsageItems(items, opts.Sort)
	result.Total = len(items)
	result.TotalPages = totalPages(result.Total, pageSize)
	result.HasMore = page < result.TotalPages
	if page <= result.TotalPages {
		start := (page - 1) * pageSize
		end := start + pageSize
		if end > len(items) {
			end = len(items)
		}
		result.Items = append(result.Items, items[start:end]...)
	}

	timeline, peakRPM, peakTPM, err := s.usageTimeline(whereSQL, whereArgs, anchor, opts)
	if err != nil {
		return UsageStatsResult{}, err
	}
	result.Timeline = timeline
	result.Summary.PeakRPM = peakRPM
	result.Summary.PeakTPM = peakTPM
	return result, nil
}

// usageStatsLogWhere builds the shared row predicate: client-visible rows
// only, then the same model/provider/endpoint/since filter semantics the trace
// list parses.
func usageStatsLogWhere(opts UsageStatsOptions) (string, []any) {
	filter := ListFilter{
		Since:    opts.Since,
		Model:    opts.Model,
		Provider: opts.Provider,
		Endpoint: opts.Endpoint,
	}
	filterSQL, filterArgs := buildLogFilterClause(filter, "")
	where := clientVisibleLogClause("")
	if strings.TrimSpace(filterSQL) != "" {
		where = andSQL(where, filterSQL)
	}
	return where, filterArgs
}

func (s *Store) usageGroupAggregates(whereSQL string, whereArgs []any, groupExpr string) ([]usageGroupAggregate, time.Time, error) {
	rows, err := s.db.Query(`
		SELECT
			`+groupExpr+` AS label,
			COUNT(*) AS request_count,
			COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 299 AND error_text = '' THEN 1 ELSE 0 END), 0) AS success_request,
			COALESCE(SUM(total_tokens), 0) AS total_tokens,
			COALESCE(SUM(CASE WHEN ttft_ms > 0 THEN ttft_ms ELSE 0 END), 0) AS ttft_sum,
			COALESCE(SUM(CASE WHEN ttft_ms > 0 THEN 1 ELSE 0 END), 0) AS ttft_samples,
			COALESCE(SUM(CASE WHEN duration_ms > 0 THEN duration_ms ELSE 0 END), 0) AS duration_sum,
			COALESCE(SUM(CASE WHEN duration_ms > 0 THEN 1 ELSE 0 END), 0) AS duration_samples,
			MAX(recorded_at) AS latest_recorded_at
		FROM logs
		WHERE `+whereSQL+`
		GROUP BY `+groupExpr, whereArgs...)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rows.Close()

	groups := make([]usageGroupAggregate, 0)
	var latest time.Time
	for rows.Next() {
		var (
			group     usageGroupAggregate
			latestRaw any
		)
		if err := rows.Scan(
			&group.label,
			&group.requestCount,
			&group.successRequest,
			&group.totalTokens,
			&group.ttftSum,
			&group.ttftSamples,
			&group.durationSum,
			&group.durationSamples,
			&latestRaw,
		); err != nil {
			return nil, time.Time{}, err
		}
		parsed, err := timeParseNullableValue(latestRaw)
		if err != nil {
			return nil, time.Time{}, err
		}
		if parsed.After(latest) {
			latest = parsed.UTC()
		}
		groups = append(groups, group)
	}
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, err
	}
	return groups, latest, nil
}

// usageGroupPercentile returns the nearest-rank 95th percentile of column for
// every group with at least one positive sample. The rank arithmetic is
// integer-only so it behaves identically on SQLite and Postgres:
// ceil(count * 0.95) == (count*95 + 99) / 100.
func (s *Store) usageGroupPercentile(whereSQL string, whereArgs []any, groupExpr string, column string) (map[string]int64, error) {
	rows, err := s.db.Query(`
		SELECT label, value FROM (
			SELECT
				`+groupExpr+` AS label,
				`+column+` AS value,
				ROW_NUMBER() OVER (PARTITION BY `+groupExpr+` ORDER BY `+column+` ASC) AS sample_rank,
				(COUNT(*) OVER (PARTITION BY `+groupExpr+`) * 95 + 99) / 100 AS target_rank
			FROM logs
			WHERE `+whereSQL+` AND `+column+` > 0
		) ranked
		WHERE sample_rank = target_rank
	`, whereArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var (
			label string
			value int64
		)
		if err := rows.Scan(&label, &value); err != nil {
			return nil, err
		}
		out[label] = value
	}
	return out, rows.Err()
}

// emptyUsageTimeline builds the zero-filled grid without touching the rows.
func emptyUsageTimeline(anchor time.Time, opts UsageStatsOptions) []UsageStatsTimelineItem {
	bucketStart := bucketSlot(anchor, opts.BucketSize, opts.Location).Add(-time.Duration(opts.BucketCount-1) * opts.BucketSize)
	out := make([]UsageStatsTimelineItem, 0, opts.BucketCount)
	for index := 0; index < opts.BucketCount; index++ {
		out = append(out, UsageStatsTimelineItem{
			Time: bucketStart.Add(time.Duration(index) * opts.BucketSize),
		})
	}
	return out
}

// usageTimeline scans the rows inside the grid range once, filling the display
// buckets and accumulating per-minute peaks from the same pass.
func (s *Store) usageTimeline(whereSQL string, whereArgs []any, anchor time.Time, opts UsageStatsOptions) ([]UsageStatsTimelineItem, int, int, error) {
	bucketStart := bucketSlot(anchor, opts.BucketSize, opts.Location).Add(-time.Duration(opts.BucketCount-1) * opts.BucketSize)
	queryArgs := make([]any, 0, len(whereArgs)+1)
	// Scan from one second before the first boundary: SQLite stores recorded_at
	// as RFC3339 text (with fractional seconds only when non-zero), so a row in
	// the first second of a bucket (for example `...T09:00:00.5Z`) sorts before
	// the boundary string `...T09:00:00Z` under text comparison and would be
	// dropped by `recorded_at >= bucketStart`. The extra second only maps rows
	// outside the grid, which the bucket lookup below skips anyway.
	queryArgs = append(queryArgs, bucketStart.Add(-time.Second).Format(timeLayout))
	queryArgs = append(queryArgs, whereArgs...)
	rows, err := s.db.Query(`
		SELECT recorded_at, status_code, error_text, total_tokens, ttft_ms, duration_ms
		FROM logs
		WHERE recorded_at >= ? AND `+whereSQL+`
		ORDER BY recorded_at ASC
	`, queryArgs...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()

	buckets := make(map[time.Time]*usageTimelineBucket, opts.BucketCount)
	for index := 0; index < opts.BucketCount; index++ {
		slot := bucketStart.Add(time.Duration(index) * opts.BucketSize)
		buckets[slot] = &usageTimelineBucket{}
	}
	minutes := map[time.Time]*usageMinuteBucket{}
	for rows.Next() {
		var (
			recordedRaw any
			statusCode  int
			errorText   string
			totalTokens int
			ttftMs      int64
			durationMs  int64
		)
		if err := rows.Scan(&recordedRaw, &statusCode, &errorText, &totalTokens, &ttftMs, &durationMs); err != nil {
			return nil, 0, 0, err
		}
		recorded, err := timeParseValue(recordedRaw)
		if err != nil {
			return nil, 0, 0, err
		}
		if recorded.IsZero() {
			return nil, 0, 0, fmt.Errorf("usage timeline: log row has an empty recorded_at")
		}
		slot := bucketSlot(recorded, opts.BucketSize, opts.Location)
		bucket, ok := buckets[slot]
		if !ok {
			continue
		}
		bucket.requests++
		if statusCode >= 200 && statusCode < 300 && errorText == "" {
			bucket.success++
		}
		bucket.totalTokens += totalTokens
		if ttftMs > 0 {
			bucket.ttftSum += ttftMs
			bucket.ttftCount++
		}
		if durationMs > 0 {
			bucket.durationSum += durationMs
			bucket.durationCount++
		}
		minuteSlot := recorded.UTC().Truncate(time.Minute)
		minute := minutes[minuteSlot]
		if minute == nil {
			minute = &usageMinuteBucket{}
			minutes[minuteSlot] = minute
		}
		minute.requests++
		minute.tokens += totalTokens
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}

	peakRPM, peakTPM := 0, 0
	for _, minute := range minutes {
		if minute.requests > peakRPM {
			peakRPM = minute.requests
		}
		if minute.tokens > peakTPM {
			peakTPM = minute.tokens
		}
	}

	out := make([]UsageStatsTimelineItem, 0, opts.BucketCount)
	for index := 0; index < opts.BucketCount; index++ {
		slot := bucketStart.Add(time.Duration(index) * opts.BucketSize)
		bucket := buckets[slot]
		item := UsageStatsTimelineItem{
			Time:           slot,
			RequestCount:   bucket.requests,
			SuccessRequest: bucket.success,
			FailedRequest:  bucket.requests - bucket.success,
			TotalTokens:    bucket.totalTokens,
		}
		if bucket.requests > 0 {
			item.SuccessRate = 100.0 * float64(bucket.success) / float64(bucket.requests)
		}
		if bucket.ttftCount > 0 {
			item.AvgTTFTMs = int(math.Round(float64(bucket.ttftSum) / float64(bucket.ttftCount)))
		}
		if bucket.durationCount > 0 {
			item.AvgDurationMs = int64(math.Round(float64(bucket.durationSum) / float64(bucket.durationCount)))
		}
		out = append(out, item)
	}
	return out, peakRPM, peakTPM, nil
}

func usageHotspots(items []UsageStatsItem, metric func(UsageStatsItem) int64) []UsageStatsHotspotItem {
	type rankedItem struct {
		label string
		value int64
	}
	ranked := make([]rankedItem, 0, len(items))
	for _, item := range items {
		value := metric(item)
		if value > 0 {
			ranked = append(ranked, rankedItem{label: item.Label, value: value})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].value != ranked[j].value {
			return ranked[i].value > ranked[j].value
		}
		return ranked[i].label < ranked[j].label
	})
	if len(ranked) > usageHotspotLimit {
		ranked = ranked[:usageHotspotLimit]
	}
	out := make([]UsageStatsHotspotItem, 0, len(ranked))
	for _, item := range ranked {
		out = append(out, UsageStatsHotspotItem{Label: item.label, Value: item.value})
	}
	return out
}

func sortUsageItems(items []UsageStatsItem, sortKey string) {
	key := strings.ToLower(strings.TrimSpace(sortKey))
	switch key {
	case usageSortRequests, usageSortTokens, usageSortFailures, usageSortLatency:
	default:
		key = usageSortRequests
	}
	sort.Slice(items, func(i, j int) bool {
		left, right := items[i], items[j]
		switch key {
		case usageSortTokens:
			if left.TotalTokens != right.TotalTokens {
				return left.TotalTokens > right.TotalTokens
			}
		case usageSortFailures:
			if left.FailedRequest != right.FailedRequest {
				return left.FailedRequest > right.FailedRequest
			}
		case usageSortLatency:
			if left.P95DurationMs != right.P95DurationMs {
				return left.P95DurationMs > right.P95DurationMs
			}
			if left.AvgDurationMs != right.AvgDurationMs {
				return left.AvgDurationMs > right.AvgDurationMs
			}
		default:
			if left.RequestCount != right.RequestCount {
				return left.RequestCount > right.RequestCount
			}
		}
		return left.Label < right.Label
	})
}
