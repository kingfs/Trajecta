package store

// Usage and analytics aggregation helpers.
//
// These read the indexed `logs` rows and fold them into the per-window summaries and per-bucket
// timelines the Monitor serves. They were split out of store.go, which had grown past 4.9k lines; the
// code is unchanged apart from naming the UTC boundary explicitly (see the bucket derivation below),
// because every recorded_at comparison in this file is against UTC.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

func (s *Store) boolCountCaseSQL(column string) string {
	if s != nil && s.driver == "postgres" {
		return "CASE WHEN " + column + " THEN 1 ELSE 0 END"
	}
	return "CASE WHEN " + column + " = 1 THEN 1 ELSE 0 END"
}

func (s *Store) listLogModels(since time.Time) ([]string, error) {
	where := "model <> '' AND LOWER(model) <> 'list_models'"
	args := []any{}
	if !since.IsZero() {
		where += " AND recorded_at >= ?"
		args = append(args, since.UTC().Format(timeLayout))
	}
	rows, err := s.db.Query(`SELECT DISTINCT LOWER(model) FROM logs WHERE `+where+` ORDER BY LOWER(model)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var model string
		if err := rows.Scan(&model); err != nil {
			return nil, err
		}
		if model = strings.TrimSpace(model); model != "" {
			out = append(out, model)
		}
	}
	return out, rows.Err()
}

// usageSummaryAggregateColumns is the aggregate projection behind a usage
// summary. The single-key and the grouped form below share it so that one can
// stand in for the other without drifting.
const usageSummaryAggregateColumns = `
		COUNT(*) AS request_count,
		COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 299 THEN 1 ELSE 0 END), 0) AS success_request,
		COALESCE(SUM(CASE WHEN status_code NOT BETWEEN 200 AND 299 THEN 1 ELSE 0 END), 0) AS failed_request,
		CASE WHEN COUNT(*) = 0 THEN 0 ELSE 100.0 * SUM(CASE WHEN status_code BETWEEN 200 AND 299 THEN 1 ELSE 0 END) / COUNT(*) END AS success_rate,
		COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 299 AND total_tokens = 0 AND prompt_tokens = 0 AND completion_tokens = 0 THEN 1 ELSE 0 END), 0) AS missing_usage_request,
		COALESCE(SUM(total_tokens), 0) AS total_tokens,
		COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
		COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
		COALESCE(SUM(cached_tokens), 0) AS cached_tokens,
		COALESCE(AVG(ttft_ms), 0) AS avg_ttft,
		COALESCE(AVG(duration_ms), 0) AS avg_duration_ms,
		MAX(recorded_at) AS last_seen`

// usageSummaryRecordFromAggregate finishes one aggregate row. A group the query
// did not return and a single-key query that matched nothing both stay zero.
func usageSummaryRecordFromAggregate(record UsageSummaryRecord, successRate float64, avgTTFT float64, avgDuration float64, lastSeenValue any) (UsageSummaryRecord, error) {
	record.SuccessRate = successRate
	record.AvgTTFT = int(math.Round(avgTTFT))
	record.AvgDurationMs = int64(math.Round(avgDuration))
	if lastSeen, err := timeParseNullableValue(lastSeenValue); err != nil {
		return UsageSummaryRecord{}, err
	} else if !lastSeen.IsZero() {
		record.LastSeen = lastSeen
	}
	return record, nil
}

func (s *Store) usageSummary(baseWhere string, baseArgs []any, since time.Time) (UsageSummaryRecord, error) {
	where := strings.TrimSpace(baseWhere)
	if where == "" {
		where = "1=1"
	}
	args := append([]any(nil), baseArgs...)
	if !since.IsZero() {
		where += " AND recorded_at >= ?"
		args = append(args, since.UTC().Format(timeLayout))
	}
	var (
		record        UsageSummaryRecord
		successRate   float64
		avgTTFT       float64
		avgDuration   float64
		lastSeenValue any
	)
	if err := s.db.QueryRow(`
		SELECT`+usageSummaryAggregateColumns+`
		FROM logs
		WHERE `+where, args...).Scan(
		&record.RequestCount,
		&record.SuccessRequest,
		&record.FailedRequest,
		&successRate,
		&record.MissingUsage,
		&record.TotalTokens,
		&record.PromptTokens,
		&record.CompletionTokens,
		&record.CachedTokens,
		&avgTTFT,
		&avgDuration,
		&lastSeenValue,
	); err != nil {
		return UsageSummaryRecord{}, err
	}
	record, err := usageSummaryRecordFromAggregate(record, successRate, avgTTFT, avgDuration, lastSeenValue)
	if err != nil {
		return UsageSummaryRecord{}, err
	}
	currentRPM, currentTPM, err := s.currentRatesAll(where, args)
	if err != nil {
		return UsageSummaryRecord{}, err
	}
	record.CurrentRPM = currentRPM
	record.CurrentTPM = currentTPM
	sampledAt := time.Now().UTC()
	if record.RequestCount > 0 {
		record.RatesSampledAt = sampledAt
	}
	if !since.IsZero() {
		// A finite window's average spans from the window start to the current
		// instant, the same time axis the trend grids and failure timelines
		// use. Dividing by the latest row instead made a quiet window look
		// busier than the chart next to it. An unbounded ("all") query has no
		// finite span and keeps the zero average.
		windowMinutes := rateWindowMinutes(since, sampledAt)
		record.AvgRPM, record.AvgTPM = rateAvg(record.RequestCount, record.TotalTokens, windowMinutes)
	}
	return record, nil
}

// usageSummaryGroupKeys is the closed set of columns a grouped usage summary may
// group by, and the SQL expression each one groups on. The expression is
// interpolated into the query text, so it is validated against this map instead
// of being taken from a caller.
//
// model groups on LOWER(model) because model identity is case-insensitive
// everywhere else in the index (listLogModels, modelLogChannels and routing all
// lowercase it): grouping the raw column split one model recorded under two
// spellings into two keys, and because the model catalog looks its summary up by
// the lowercased id, the mixed-case rows - including their RPM/TPM - silently
// disappeared from the model card. The map key stays the lowercase model.
var usageSummaryGroupKeys = map[string]string{
	"model":                "LOWER(model)",
	"selected_upstream_id": "selected_upstream_id",
	// Channels are the aggregation unit for channel pages. A multi-key channel
	// logs its selected key as route_target_id/selected_upstream_id, while
	// channel_id is the channel the operator configured; older rows only have
	// selected_upstream_id, so fall back to it for those.
	"channel": channelUsageKeySQL,
}

// channelUsageKeySQL resolves the channel a log row belongs to. New multi-key
// rows carry channel_id (the selected key is in route_target_id /
// selected_upstream_id); historical rows predate channel_id and stored the
// channel in selected_upstream_id.
//
// The expression is deliberately spelled exactly as the leading column of the
// tracelog_channel_usage_key_recorded_at expression index (both SQLite startup
// schema and Postgres migration) so channel-scoped reads and the grouped channel
// summary can use it. Keep the two in step.
const channelUsageKeySQL = `(COALESCE(NULLIF(channel_id, ''), selected_upstream_id))`

// channelUsageScope returns the WHERE clause and arguments for channel-scoped
// usage reads. It uses the same key expression the grouped queries use.
func channelUsageScope(channelID string) (string, []any) {
	return channelUsageKeySQL + " = ?", []any{channelID}
}

// usageSummariesByGroupKey computes the same aggregate as usageSummary for one
// equality clause on groupKey, for every group in one pass. A model group is
// keyed by its lowercase id, every other group by the raw column value. The
// model catalog and the channel list otherwise run this aggregate once per entry
// (twice per model, once per channel); a group the map does not contain is the
// zero summary a no-match single-key query returned.
func (s *Store) usageSummariesByGroupKey(groupKey string, since time.Time) (map[string]UsageSummaryRecord, error) {
	return s.usageSummariesByGroupKeyScoped(groupKey, "", nil, since)
}

// usageSummariesByGroupKeyScoped is usageSummariesByGroupKey restricted by
// baseWhere/baseArgs (for example one model) so targeted detail reads aggregate
// only the rows they report instead of every row the group column contains.
// Both the aggregate and the trailing-60s rates query use the same scope.
func (s *Store) usageSummariesByGroupKeyScoped(groupKey, baseWhere string, baseArgs []any, since time.Time) (map[string]UsageSummaryRecord, error) {
	groupExpr, ok := usageSummaryGroupKeys[groupKey]
	if !ok {
		return nil, fmt.Errorf("unsupported usage summary group key %q", groupKey)
	}
	where := strings.TrimSpace(baseWhere)
	args := append([]any(nil), baseArgs...)
	if !since.IsZero() {
		if where != "" {
			where += " AND "
		}
		where += "recorded_at >= ?"
		args = append(args, since.UTC().Format(timeLayout))
	}
	if where == "" {
		where = "1=1"
	}
	rows, err := s.db.Query(`
		SELECT `+groupExpr+`,`+usageSummaryAggregateColumns+`
		FROM logs
		WHERE `+where+`
		GROUP BY `+groupExpr+`
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	summaries := map[string]UsageSummaryRecord{}
	for rows.Next() {
		var (
			group         string
			record        UsageSummaryRecord
			successRate   float64
			avgTTFT       float64
			avgDuration   float64
			lastSeenValue any
		)
		if err := rows.Scan(
			&group,
			&record.RequestCount,
			&record.SuccessRequest,
			&record.FailedRequest,
			&successRate,
			&record.MissingUsage,
			&record.TotalTokens,
			&record.PromptTokens,
			&record.CompletionTokens,
			&record.CachedTokens,
			&avgTTFT,
			&avgDuration,
			&lastSeenValue,
		); err != nil {
			return nil, err
		}
		converted, err := usageSummaryRecordFromAggregate(record, successRate, avgTTFT, avgDuration, lastSeenValue)
		if err != nil {
			return nil, err
		}
		summaries[group] = converted
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	current, err := s.currentRatesAllByGroup(groupExpr, where, args)
	if err != nil {
		return nil, err
	}
	for group, record := range summaries {
		rates := current[group]
		record.CurrentRPM = rates.rpm
		record.CurrentTPM = rates.tpm
		record.RatesSampledAt = now
		// Same finite-window span end as the single-key form: the window start
		// to the current instant (see usageSummary).
		windowMinutes := rateWindowMinutes(since, now)
		record.AvgRPM, record.AvgTPM = rateAvg(record.RequestCount, record.TotalTokens, windowMinutes)
		summaries[group] = record
	}
	return summaries, nil
}

func (s *Store) usageSummariesByModel(since time.Time) (map[string]UsageSummaryRecord, error) {
	return s.usageSummariesByGroupKey("model", since)
}

// usageSummariesByModelChannels computes the per-channel usage summary for one
// model in one grouped pass. The model detail page would otherwise ask for one
// summary (plus its rate query) per configured or observed channel, so the
// statement count grew with the channel count.
func (s *Store) usageSummariesByModelChannels(model string, since time.Time) (map[string]UsageSummaryRecord, error) {
	return s.usageSummariesByGroupKeyScoped("channel", "LOWER(model) = ?", []any{model}, since)
}

// usageTrendBucket accumulates one trend bucket. The request/failure/token
// fields are shared by every trend query; TTFT and duration average only over
// positive samples so an unmeasured request does not drag the average down.
type usageTrendBucket struct {
	requests      int
	failed        int
	missing       int
	tokens        int
	models        map[string]struct{}
	ttftSum       int64
	ttftCount     int
	durationSum   int64
	durationCount int
}

func newUsageTrendBucket() *usageTrendBucket {
	return &usageTrendBucket{models: map[string]struct{}{}}
}

func (b *usageTrendBucket) addRow(statusCode, totalTokens, promptTokens, completionTokens int, ttftMs, durationMs int64, model string) {
	b.requests++
	if statusCode < 200 || statusCode >= 300 {
		b.failed++
	}
	if statusCode >= 200 && statusCode < 300 && totalTokens == 0 && promptTokens == 0 && completionTokens == 0 {
		b.missing++
	}
	b.tokens += totalTokens
	if ttftMs > 0 {
		b.ttftSum += ttftMs
		b.ttftCount++
	}
	if durationMs > 0 {
		b.durationSum += durationMs
		b.durationCount++
	}
	if model = strings.TrimSpace(model); isUsageModelName(model) {
		b.models[strings.ToLower(model)] = struct{}{}
	}
}

func (b *usageTrendBucket) record(slot time.Time, bucketMinutes float64) UsageTrendRecord {
	rpm, tpm := rateAvg(b.requests, b.tokens, bucketMinutes)
	record := UsageTrendRecord{
		Time:          slot,
		RequestCount:  b.requests,
		FailedRequest: b.failed,
		MissingUsage:  b.missing,
		TotalTokens:   b.tokens,
		ModelCount:    len(b.models),
		RPM:           rpm,
		TPM:           tpm,
	}
	if b.ttftCount > 0 {
		record.AvgTTFTMs = int(math.Round(float64(b.ttftSum) / float64(b.ttftCount)))
	}
	if b.durationCount > 0 {
		record.AvgDurationMs = int64(math.Round(float64(b.durationSum) / float64(b.durationCount)))
	}
	return record
}

func (s *Store) usageTrends(baseWhere string, baseArgs []any, since time.Time, bucketSize time.Duration, bucketCount int, loc *time.Location) ([]UsageTrendRecord, error) {
	return s.usageTrendsAt(time.Time{}, baseWhere, baseArgs, since, bucketSize, bucketCount, loc)
}

// usageTrendsAt builds one grid for the filtered rows. A non-zero anchor ends
// the grid at the anchor's bucket; a zero anchor keeps the historical behaviour
// of anchoring at the latest matching record (or now when there is none).
func (s *Store) usageTrendsAt(anchor time.Time, baseWhere string, baseArgs []any, since time.Time, bucketSize time.Duration, bucketCount int, loc *time.Location) ([]UsageTrendRecord, error) {
	if bucketSize <= 0 {
		bucketSize = 24 * time.Hour
	}
	if bucketCount <= 0 {
		bucketCount = 7
	}
	where := strings.TrimSpace(baseWhere)
	if where == "" {
		where = "1=1"
	}
	args := append([]any(nil), baseArgs...)
	referenceTime := anchor.UTC()
	if anchor.IsZero() {
		referenceTime = time.Now().UTC()
		var latestRecordedAt any
		if err := s.db.QueryRow(`SELECT MAX(recorded_at) FROM logs WHERE `+where, args...).Scan(&latestRecordedAt); err != nil {
			return nil, err
		}
		if latestTime, err := timeParseNullableValue(latestRecordedAt); err != nil {
			return nil, err
		} else if !latestTime.IsZero() {
			referenceTime = latestTime.UTC()
		}
	}
	if !since.IsZero() {
		where += " AND recorded_at >= ?"
		args = append(args, since.UTC().Format(timeLayout))
	}
	// The grid and the per-row lookups both go through bucketSlot, which returns UTC
	// instants: a time.Time map key carries its location, so aligning only one side
	// would leave every lookup missing and return an all-zero timeline.
	bucketStart := bucketSlot(referenceTime, bucketSize, loc).Add(-time.Duration(bucketCount-1) * bucketSize)
	queryArgs := append([]any(nil), args...)
	queryArgs = append(queryArgs, bucketStart.Format(timeLayout))
	rows, err := s.db.Query(`
		SELECT recorded_at, status_code, total_tokens, prompt_tokens, completion_tokens, model, ttft_ms, duration_ms
		FROM logs
		WHERE `+where+` AND recorded_at >= ?
		ORDER BY recorded_at ASC
	`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	buckets := make(map[time.Time]*usageTrendBucket, bucketCount)
	for index := 0; index < bucketCount; index++ {
		slot := bucketStart.Add(time.Duration(index) * bucketSize)
		buckets[slot] = newUsageTrendBucket()
	}
	for rows.Next() {
		var (
			recordedAt  string
			statusCode  int
			totalTokens int
			prompt      int
			completion  int
			model       string
			ttftMs      int64
			durationMs  int64
		)
		if err := rows.Scan(&recordedAt, &statusCode, &totalTokens, &prompt, &completion, &model, &ttftMs, &durationMs); err != nil {
			return nil, err
		}
		recordedTime, err := timeParse(recordedAt)
		if err != nil {
			return nil, err
		}
		slot := bucketSlot(recordedTime, bucketSize, loc)
		item := buckets[slot]
		if item == nil {
			continue
		}
		item.addRow(statusCode, totalTokens, prompt, completion, ttftMs, durationMs, model)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	bucketMinutes := 0.0
	if bucketSize > 0 {
		bucketMinutes = bucketSize.Minutes()
	}
	out := make([]UsageTrendRecord, 0, bucketCount)
	for index := 0; index < bucketCount; index++ {
		slot := bucketStart.Add(time.Duration(index) * bucketSize)
		item := buckets[slot]
		out = append(out, item.record(slot, bucketMinutes))
	}
	return out, nil
}

func sortedKeys[V any](values map[string]V) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func isUsageModelName(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	return model != "" && model != "list_models"
}

func sortedCountItems(counts map[string]int) []CountItem {
	items := make([]CountItem, 0, len(counts))
	for label, count := range counts {
		items = append(items, CountItem{Label: label, Count: count})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Count != items[j].Count {
			return items[i].Count > items[j].Count
		}
		return items[i].Label < items[j].Label
	})
	return items
}
