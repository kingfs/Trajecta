// Read-side analytics over the indexed exchanges: the record types the monitor's
// analytics endpoints return, the queries that aggregate them, and the helpers those
// queries share. They are read-only and depend on nothing else in the package's write
// and migration paths, which is why they live apart from store.go.

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type UpstreamAnalyticsRecord struct {
	UpstreamID     string
	RequestCount   int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	TotalTokens    int
	AvgTTFT        int
	LastSeen       time.Time
	Models         []string
	LastModel      string
	RecentErrors   []string
	RecentFailures []UpstreamFailureRecord
	// Current* is the trailing-60s rate for this upstream.
	CurrentRPM     int
	CurrentTPM     int
	RatesSampledAt time.Time
}

type RoutingFailureAnalytics struct {
	Total    int
	Reasons  []CountItem
	Recent   []RoutingFailureRecord
	Timeline []TimeCountItem
}

type ModelCatalogAnalyticsRecord struct {
	Model               string
	DisplayName         string
	ProviderCount       int
	ChannelCount        int
	EnabledChannelCount int
	Summary             UsageSummaryRecord
	Today               UsageSummaryRecord
	Channels            []string
}

type ModelDetailAnalyticsRecord struct {
	Model    ModelCatalogAnalyticsRecord
	Trends   []UsageTrendRecord
	Channels []ChannelModelAnalyticsRecord
}

type ChannelModelAnalyticsRecord struct {
	ChannelID     string
	Model         string
	Enabled       bool
	Source        string
	UpstreamModel string
	LastProbeAt   time.Time
	Summary       UsageSummaryRecord
}

func (s *Store) ListModelCatalogAnalytics(since time.Time, todaySince time.Time) ([]ModelCatalogAnalyticsRecord, error) {
	modelSet := map[string]*ModelCatalogAnalyticsRecord{}
	channelModels, err := s.ListChannelModels("", false)
	if err != nil {
		return nil, err
	}
	providersByModel := map[string]map[string]struct{}{}
	channelsByModel := map[string]map[string]struct{}{}
	enabledChannelsByModel := map[string]map[string]struct{}{}
	for _, channelModel := range channelModels {
		model := strings.ToLower(strings.TrimSpace(channelModel.Model))
		if !isUsageModelName(model) {
			continue
		}
		record := modelSet[model]
		if record == nil {
			record = &ModelCatalogAnalyticsRecord{Model: model, DisplayName: channelModel.DisplayName}
			modelSet[model] = record
		}
		if providersByModel[model] == nil {
			providersByModel[model] = map[string]struct{}{}
			channelsByModel[model] = map[string]struct{}{}
			enabledChannelsByModel[model] = map[string]struct{}{}
		}
		channelsByModel[model][channelModel.ChannelID] = struct{}{}
		if channelModel.Enabled {
			enabledChannelsByModel[model][channelModel.ChannelID] = struct{}{}
		}
	}

	channels, err := s.ListChannelConfigs()
	if err != nil {
		return nil, err
	}
	providerByChannel := map[string]string{}
	for _, channel := range channels {
		providerByChannel[channel.ID] = channel.ProviderPreset
	}
	for model, channelIDs := range channelsByModel {
		for channelID := range channelIDs {
			if provider := providerByChannel[channelID]; provider != "" {
				providersByModel[model][provider] = struct{}{}
			}
		}
	}

	logModels, err := s.listLogModels(since)
	if err != nil {
		return nil, err
	}
	logModelChannels, err := s.logModelChannels(since)
	if err != nil {
		return nil, err
	}
	for _, model := range logModels {
		if !isUsageModelName(model) {
			continue
		}
		if modelSet[model] == nil {
			modelSet[model] = &ModelCatalogAnalyticsRecord{Model: model}
		}
		if providersByModel[model] == nil {
			providersByModel[model] = map[string]struct{}{}
			channelsByModel[model] = map[string]struct{}{}
			enabledChannelsByModel[model] = map[string]struct{}{}
		}
		for channelID := range logModelChannels[model] {
			channelsByModel[model][channelID] = struct{}{}
			if provider := providerByChannel[channelID]; provider != "" {
				providersByModel[model][provider] = struct{}{}
			}
		}
	}
	summariesByModel, err := s.usageSummariesByModel(since)
	if err != nil {
		return nil, err
	}
	todayByModel, err := s.usageSummariesByModel(todaySince)
	if err != nil {
		return nil, err
	}
	for _, record := range modelSet {
		record.Summary = summariesByModel[record.Model]
		record.Today = todayByModel[record.Model]
		record.ProviderCount = len(providersByModel[record.Model])
		record.ChannelCount = len(channelsByModel[record.Model])
		record.EnabledChannelCount = len(enabledChannelsByModel[record.Model])
		record.Channels = sortedKeys(channelsByModel[record.Model])
	}

	out := make([]ModelCatalogAnalyticsRecord, 0, len(modelSet))
	for _, record := range modelSet {
		out = append(out, *record)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Summary.RequestCount != out[j].Summary.RequestCount {
			return out[i].Summary.RequestCount > out[j].Summary.RequestCount
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}

func (s *Store) GetModelDetailAnalytics(model string, since time.Time, todaySince time.Time, bucketSize time.Duration, bucketCount int, loc *time.Location) (ModelDetailAnalyticsRecord, error) {
	return s.GetModelDetailAnalyticsAt(model, time.Time{}, since, todaySince, bucketSize, bucketCount, loc)
}

// GetModelDetailAnalyticsAt is GetModelDetailAnalytics with an explicit chart
// anchor. A non-zero anchor ends the trend grid at the anchor's bucket; zero
// keeps the historical latest-record anchoring.
func (s *Store) GetModelDetailAnalyticsAt(model string, anchor, since time.Time, todaySince time.Time, bucketSize time.Duration, bucketCount int, loc *time.Location) (ModelDetailAnalyticsRecord, error) {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return ModelDetailAnalyticsRecord{}, errors.New("model is required")
	}
	inputs, err := s.modelDetailInputsFor(model, since, todaySince)
	if err != nil {
		return ModelDetailAnalyticsRecord{}, err
	}
	if inputs.record.Model == "" {
		return ModelDetailAnalyticsRecord{}, sql.ErrNoRows
	}
	detail := ModelDetailAnalyticsRecord{Model: inputs.record}
	trends, err := s.usageTrendsAt(anchor, "LOWER(model) = ?", []any{model}, since, bucketSize, bucketCount, loc)
	if err != nil {
		return ModelDetailAnalyticsRecord{}, err
	}
	detail.Trends = trends

	// One grouped aggregate (plus its grouped rates query) covers every channel,
	// instead of one aggregate and one rates query per channel. A group the map
	// does not contain is the zero summary a no-match per-channel query returned.
	channelSummaries := map[string]UsageSummaryRecord{}
	if inputs.inWindow {
		channelSummaries, err = s.usageSummariesByModelChannels(model, since)
		if err != nil {
			return ModelDetailAnalyticsRecord{}, err
		}
	}
	seenChannels := map[string]struct{}{}
	for _, channelModel := range inputs.channelModels {
		seenChannels[channelModel.ChannelID] = struct{}{}
		detail.Channels = append(detail.Channels, ChannelModelAnalyticsRecord{
			ChannelID: channelModel.ChannelID,
			Model:     model,
			Enabled:   channelModel.Enabled,
			Source:    channelModel.Source,
			Summary:   channelSummaries[channelModel.ChannelID],
		})
	}
	for _, channelID := range inputs.logChannels {
		if _, ok := seenChannels[channelID]; ok {
			continue
		}
		detail.Channels = append(detail.Channels, ChannelModelAnalyticsRecord{
			ChannelID: channelID,
			Model:     model,
			Source:    "trace",
			Summary:   channelSummaries[channelID],
		})
	}
	sort.Slice(detail.Channels, func(i, j int) bool {
		if detail.Channels[i].Summary.RequestCount != detail.Channels[j].Summary.RequestCount {
			return detail.Channels[i].Summary.RequestCount > detail.Channels[j].Summary.RequestCount
		}
		return detail.Channels[i].ChannelID < detail.Channels[j].ChannelID
	})
	return detail, nil
}

// modelDetailInputs is the catalogue metadata a model detail read needs before
// it asks for trends and per-channel summaries.
type modelDetailInputs struct {
	record        ModelCatalogAnalyticsRecord
	inWindow      bool
	channelModels []ChannelModelRecord
	// logChannels are the channels observed in the selected window, or all-time
	// channels for a model that is known only outside the window.
	logChannels []string
}

// modelDetailInputsFor gathers the catalogue facts for one model without
// ranking every model. It reads only the model's own channel-model rows, its
// own log channels and two targeted summaries; the old detail read ran the
// whole model catalogue first (catalogue-wide scans and group-by aggregates).
func (s *Store) modelDetailInputsFor(model string, since, todaySince time.Time) (modelDetailInputs, error) {
	if !isUsageModelName(model) {
		return modelDetailInputs{}, nil
	}
	channelModels, err := s.ListChannelModelsByModel(model)
	if err != nil {
		return modelDetailInputs{}, err
	}
	windowLogChannels, presentInWindow, err := s.modelLogChannelsPresent(model, since)
	if err != nil {
		return modelDetailInputs{}, err
	}
	if len(channelModels) == 0 && !presentInWindow {
		// The model is unknown in this window. Mirror the catalogue's
		// out-of-window fallback: a model declared by configuration or recorded
		// in all-time history still answers with zero window usage; only a name
		// unknown to both sources stays unresolved.
		historyChannels, presentAllTime, err := s.modelLogChannelsPresent(model, time.Time{})
		if err != nil {
			return modelDetailInputs{}, err
		}
		if !presentAllTime {
			return modelDetailInputs{}, nil
		}
		providers, err := s.channelProviderPresets()
		if err != nil {
			return modelDetailInputs{}, err
		}
		return modelDetailInputs{
			record:      modelCatalogRecordFromParts(model, nil, historyChannels, providers),
			logChannels: historyChannels,
		}, nil
	}
	providers, err := s.channelProviderPresets()
	if err != nil {
		return modelDetailInputs{}, err
	}
	record := modelCatalogRecordFromParts(model, channelModels, windowLogChannels, providers)
	summary, err := s.usageSummary("LOWER(model) = ?", []any{model}, since)
	if err != nil {
		return modelDetailInputs{}, err
	}
	today, err := s.usageSummary("LOWER(model) = ?", []any{model}, todaySince)
	if err != nil {
		return modelDetailInputs{}, err
	}
	record.Summary = summary
	record.Today = today
	return modelDetailInputs{
		record:        record,
		inWindow:      true,
		channelModels: channelModels,
		logChannels:   windowLogChannels,
	}, nil
}

// modelCatalogRecordFromParts assembles one model's catalogue metadata from its
// channel-model rows, the channels observed in logs, and the channel-id to
// provider-preset map used for the distinct provider count.
func modelCatalogRecordFromParts(model string, channelModels []ChannelModelRecord, logChannels []string, providerPresets map[string]string) ModelCatalogAnalyticsRecord {
	record := ModelCatalogAnalyticsRecord{Model: model}
	channelSet := map[string]struct{}{}
	enabledSet := map[string]struct{}{}
	for _, channelModel := range channelModels {
		if record.DisplayName == "" {
			record.DisplayName = channelModel.DisplayName
		}
		channelSet[channelModel.ChannelID] = struct{}{}
		if channelModel.Enabled {
			enabledSet[channelModel.ChannelID] = struct{}{}
		}
	}
	for _, channelID := range logChannels {
		channelSet[channelID] = struct{}{}
	}
	providerSet := map[string]struct{}{}
	for channelID := range channelSet {
		if provider := providerPresets[channelID]; provider != "" {
			providerSet[provider] = struct{}{}
		}
	}
	record.ProviderCount = len(providerSet)
	record.ChannelCount = len(channelSet)
	record.EnabledChannelCount = len(enabledSet)
	record.Channels = sortedKeys(channelSet)
	return record
}

// GetModelUsageTrendsBatchAt returns one trend series per model present in
// history, all on the same grid. A non-zero anchor ends the grid at the anchor's
// bucket; zero anchors every model at the latest record across models (the
// "all" list view's common grid). Models with no rows in the selected window
// still receive a zero-filled series here; the list handler only attaches them
// to the models it actually returns.
func (s *Store) GetModelUsageTrendsBatchAt(anchor time.Time, since time.Time, bucketSize time.Duration, bucketCount int, loc *time.Location) (map[string][]UsageTrendRecord, error) {
	if bucketSize <= 0 {
		bucketSize = 24 * time.Hour
	}
	if bucketCount <= 0 {
		bucketCount = 7
	}
	referenceRows, err := s.db.Query(`
		SELECT LOWER(model) AS model_key, MAX(recorded_at)
		FROM logs
		WHERE model <> '' AND LOWER(model) <> 'list_models'
		GROUP BY LOWER(model)
	`)
	if err != nil {
		return nil, err
	}
	latestByModel := map[string]time.Time{}
	for referenceRows.Next() {
		var (
			model        string
			latestRecord any
		)
		if err := referenceRows.Scan(&model, &latestRecord); err != nil {
			referenceRows.Close()
			return nil, err
		}
		latestTime, err := timeParseNullableValue(latestRecord)
		if err != nil {
			referenceRows.Close()
			return nil, err
		}
		if !latestTime.IsZero() {
			latestByModel[model] = latestTime.UTC()
		}
	}
	err = referenceRows.Err()
	referenceRows.Close()
	if err != nil {
		return nil, err
	}
	if len(latestByModel) == 0 {
		return map[string][]UsageTrendRecord{}, nil
	}
	referenceTime := anchor.UTC()
	if anchor.IsZero() {
		for _, latest := range latestByModel {
			if latest.After(referenceTime) {
				referenceTime = latest
			}
		}
		if referenceTime.IsZero() {
			referenceTime = time.Now().UTC()
		}
	}
	bucketStart := bucketSlot(referenceTime, bucketSize, loc).Add(-time.Duration(bucketCount-1) * bucketSize)
	slots := make([]time.Time, 0, bucketCount)
	for index := 0; index < bucketCount; index++ {
		slots = append(slots, bucketStart.Add(time.Duration(index)*bucketSize))
	}
	modelIDs := sortedKeys(latestByModel)
	bucketsByModel := make(map[string]map[time.Time]*usageTrendBucket, len(modelIDs))
	for _, model := range modelIDs {
		buckets := make(map[time.Time]*usageTrendBucket, bucketCount)
		for _, slot := range slots {
			buckets[slot] = newUsageTrendBucket()
		}
		bucketsByModel[model] = buckets
	}

	where := "model <> '' AND LOWER(model) <> 'list_models'"
	var args []any
	if !since.IsZero() {
		where += " AND recorded_at >= ?"
		args = append(args, since.UTC().Format(timeLayout))
	}
	queryArgs := append(append([]any(nil), args...), bucketStart.Format(timeLayout))
	rows, err := s.db.Query(`
		SELECT LOWER(model), recorded_at, status_code, total_tokens, prompt_tokens, completion_tokens, ttft_ms, duration_ms
		FROM logs
		WHERE `+where+` AND recorded_at >= ?
		ORDER BY LOWER(model), recorded_at ASC
	`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			model       string
			recordedAt  string
			statusCode  int
			totalTokens int
			prompt      int
			completion  int
			ttftMs      int64
			durationMs  int64
		)
		if err := rows.Scan(&model, &recordedAt, &statusCode, &totalTokens, &prompt, &completion, &ttftMs, &durationMs); err != nil {
			return nil, err
		}
		buckets := bucketsByModel[model]
		if buckets == nil {
			continue
		}
		recordedTime, err := timeParse(recordedAt)
		if err != nil {
			return nil, err
		}
		item := buckets[bucketSlot(recordedTime, bucketSize, loc)]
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
	out := make(map[string][]UsageTrendRecord, len(modelIDs))
	for _, model := range modelIDs {
		buckets := bucketsByModel[model]
		series := make([]UsageTrendRecord, 0, len(slots))
		for _, slot := range slots {
			series = append(series, buckets[slot].record(slot, bucketMinutes))
		}
		out[model] = series
	}
	return out, nil
}

func (s *Store) ListUpstreamAnalytics(limitModels int, limitErrors int, since time.Time, modelFilter string) ([]UpstreamAnalyticsRecord, error) {
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	rows, err := s.db.Query(upstreamAnalyticsSelectSQL(`selected_upstream_id <> ''`+whereSQL), whereArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.collectUpstreamAnalytics(rows, `selected_upstream_id <> ''`, nil, limitModels, limitErrors, since, modelFilter)
}

// upstreamAnalyticsForID returns the one record ListUpstreamAnalytics would
// produce for upstreamID, with the aggregate and every supporting batch query
// restricted to that id instead of ranking every upstream's rows. It is the
// detail page's read path; the batched list itself stays for the Overview and
// list pages. An upstream with no rows in the window yields sql.ErrNoRows,
// matching the linear scan's miss over the full list.
func (s *Store) upstreamAnalyticsForID(upstreamID string, limitModels int, limitErrors int, since time.Time, modelFilter string) (UpstreamAnalyticsRecord, error) {
	if upstreamID == "" {
		return UpstreamAnalyticsRecord{}, sql.ErrNoRows
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	scopeArgs := []any{upstreamID}
	args := append(append([]any(nil), scopeArgs...), whereArgs...)
	rows, err := s.db.Query(upstreamAnalyticsSelectSQL(`selected_upstream_id = ?`+whereSQL), args...)
	if err != nil {
		return UpstreamAnalyticsRecord{}, err
	}
	defer rows.Close()
	records, err := s.collectUpstreamAnalytics(rows, `selected_upstream_id = ?`, scopeArgs, limitModels, limitErrors, since, modelFilter)
	if err != nil {
		return UpstreamAnalyticsRecord{}, err
	}
	if len(records) == 0 {
		return UpstreamAnalyticsRecord{}, sql.ErrNoRows
	}
	return records[0], nil
}

// upstreamAnalyticsSelectSQL is the grouped aggregate shared by the page-wide
// list and the single-upstream detail read; scopeSQL is the upstream-id
// predicate, whose args the caller passes separately.
func upstreamAnalyticsSelectSQL(scopeSQL string) string {
	return `
		SELECT
			selected_upstream_id,
			COUNT(*) AS request_count,
			COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 299 THEN 1 ELSE 0 END), 0) AS success_request,
			COALESCE(SUM(CASE WHEN status_code NOT BETWEEN 200 AND 299 THEN 1 ELSE 0 END), 0) AS failed_request,
			CASE WHEN COUNT(*) = 0 THEN 0 ELSE
				100.0 * SUM(CASE WHEN status_code BETWEEN 200 AND 299 THEN 1 ELSE 0 END) / COUNT(*)
			END AS success_rate,
			COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 299 THEN total_tokens ELSE 0 END), 0) AS total_tokens,
			COALESCE(AVG(CASE WHEN status_code BETWEEN 200 AND 299 THEN ttft_ms END), 0) AS avg_ttft,
			MAX(recorded_at) AS last_seen
		FROM logs
		WHERE ` + scopeSQL + `
		GROUP BY selected_upstream_id
		ORDER BY request_count DESC, selected_upstream_id ASC
	`
}

// collectUpstreamAnalytics runs the supporting batch queries under the same
// upstream-id scope as the aggregate rows and assembles one record per row.
func (s *Store) collectUpstreamAnalytics(rows *sql.Rows, scopeSQL string, scopeArgs []any, limitModels int, limitErrors int, since time.Time, modelFilter string) ([]UpstreamAnalyticsRecord, error) {
	// The per-upstream lists come from three grouped queries for the whole
	// scope instead of four per upstream, which is what the loop below used to
	// run.
	coverages, err := s.upstreamModelCoverageScoped(scopeSQL, scopeArgs, limitModels, since, modelFilter)
	if err != nil {
		return nil, err
	}
	errorsByUpstream, err := s.upstreamRecentErrorsScoped(scopeSQL, scopeArgs, limitErrors, since, modelFilter)
	if err != nil {
		return nil, err
	}
	failuresByUpstream, err := s.upstreamRecentFailuresScoped(scopeSQL, scopeArgs, limitErrors, since, modelFilter)
	if err != nil {
		return nil, err
	}
	// Trailing-60s rates per upstream, fetched once for the whole scope.
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	rateArgs := append(append([]any(nil), scopeArgs...), whereArgs...)
	currentRates, err := s.currentRatesSuccessTokensByGroup("selected_upstream_id", scopeSQL+whereSQL, rateArgs)
	if err != nil {
		return nil, err
	}
	ratesSampledAt := time.Now().UTC()

	var out []UpstreamAnalyticsRecord
	for rows.Next() {
		var (
			record   UpstreamAnalyticsRecord
			lastSeen string
			avgTTFT  float64
		)
		if err := rows.Scan(
			&record.UpstreamID,
			&record.RequestCount,
			&record.SuccessRequest,
			&record.FailedRequest,
			&record.SuccessRate,
			&record.TotalTokens,
			&avgTTFT,
			&lastSeen,
		); err != nil {
			return nil, err
		}
		record.AvgTTFT = int(math.Round(avgTTFT))
		record.LastSeen, err = timeParse(lastSeen)
		if err != nil {
			return nil, err
		}
		coverage := coverages[record.UpstreamID]
		record.Models = coverage.Models
		record.LastModel = coverage.LastModel
		record.RecentErrors = errorsByUpstream[record.UpstreamID]
		record.RecentFailures = failuresByUpstream[record.UpstreamID]
		if rates := currentRates[record.UpstreamID]; rates.rpm > 0 || rates.tpm > 0 {
			record.CurrentRPM = rates.rpm
			record.CurrentTPM = rates.tpm
			record.RatesSampledAt = ratesSampledAt
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (s *Store) GetRoutingFailureAnalytics(since time.Time, modelFilter string, limitReasons int, limitRecent int, bucketSize time.Duration, bucketCount int, loc *time.Location) (RoutingFailureAnalytics, error) {
	if limitReasons <= 0 {
		limitReasons = 5
	}
	if limitRecent <= 0 {
		limitRecent = 5
	}
	if bucketSize <= 0 {
		bucketSize = time.Hour
	}
	if bucketCount <= 0 {
		bucketCount = 12
	}

	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	baseWhere := `routing_failure_reason <> ''`
	if strings.TrimSpace(whereSQL) != "" {
		baseWhere += whereSQL
	}

	var analytics RoutingFailureAnalytics
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE `+baseWhere, whereArgs...).Scan(&analytics.Total); err != nil {
		return RoutingFailureAnalytics{}, err
	}

	reasonArgs := append([]any{}, whereArgs...)
	reasonArgs = append(reasonArgs, limitReasons)
	reasonRows, err := s.db.Query(`
		SELECT routing_failure_reason, COUNT(*) AS count
		FROM logs
		WHERE `+baseWhere+`
		GROUP BY routing_failure_reason
		ORDER BY count DESC, routing_failure_reason ASC
		LIMIT ?
	`, reasonArgs...)
	if err != nil {
		return RoutingFailureAnalytics{}, err
	}
	defer reasonRows.Close()
	for reasonRows.Next() {
		var item CountItem
		if err := reasonRows.Scan(&item.Label, &item.Count); err != nil {
			return RoutingFailureAnalytics{}, err
		}
		analytics.Reasons = append(analytics.Reasons, item)
	}
	if err := reasonRows.Err(); err != nil {
		return RoutingFailureAnalytics{}, err
	}

	recentArgs := append([]any{}, whereArgs...)
	recentArgs = append(recentArgs, limitRecent)
	recentRows, err := s.db.Query(`
		SELECT trace_id, model, endpoint, recorded_at, routing_failure_reason, error_text, status_code
		FROM logs
		WHERE `+baseWhere+`
		ORDER BY recorded_at DESC, trace_id DESC
		LIMIT ?
	`, recentArgs...)
	if err != nil {
		return RoutingFailureAnalytics{}, err
	}
	defer recentRows.Close()
	for recentRows.Next() {
		var (
			item       RoutingFailureRecord
			recordedAt string
		)
		if err := recentRows.Scan(&item.TraceID, &item.Model, &item.Endpoint, &recordedAt, &item.Reason, &item.ErrorText, &item.StatusCode); err != nil {
			return RoutingFailureAnalytics{}, err
		}
		item.RecordedAt, err = timeParse(recordedAt)
		if err != nil {
			return RoutingFailureAnalytics{}, err
		}
		analytics.Recent = append(analytics.Recent, item)
	}
	if err := recentRows.Err(); err != nil {
		return RoutingFailureAnalytics{}, err
	}

	// A finite window anchors the failure timeline at the current instant, so
	// its last bucket is the current bucket (empty when there is no recent
	// failure) and the grid shares the rolling charts' time axis. The unbounded
	// ("all") read keeps anchoring at the latest matching failure, or now when
	// there has never been one.
	referenceTime := time.Now().UTC()
	if since.IsZero() {
		var latestRecordedAt any
		if err := s.db.QueryRow(`SELECT MAX(recorded_at) FROM logs WHERE `+baseWhere, whereArgs...).Scan(&latestRecordedAt); err != nil {
			return RoutingFailureAnalytics{}, err
		}
		if latestTime, err := timeParseNullableValue(latestRecordedAt); err != nil {
			return RoutingFailureAnalytics{}, err
		} else if !latestTime.IsZero() {
			referenceTime = latestTime.UTC()
		}
	}
	bucketStart := bucketSlot(referenceTime, bucketSize, loc).Add(-time.Duration(bucketCount-1) * bucketSize)
	timelineArgs := append([]any{bucketStart.Format(timeLayout)}, whereArgs...)
	timelineRows, err := s.db.Query(`
		SELECT recorded_at
		FROM logs
		WHERE recorded_at >= ? AND `+baseWhere+`
		ORDER BY recorded_at ASC
	`, timelineArgs...)
	if err != nil {
		return RoutingFailureAnalytics{}, err
	}
	defer timelineRows.Close()

	buckets := make(map[time.Time]int, bucketCount)
	for index := 0; index < bucketCount; index++ {
		slot := bucketStart.Add(time.Duration(index) * bucketSize)
		buckets[slot] = 0
	}
	for timelineRows.Next() {
		var recordedAt string
		if err := timelineRows.Scan(&recordedAt); err != nil {
			return RoutingFailureAnalytics{}, err
		}
		recordedTime, err := timeParse(recordedAt)
		if err != nil {
			return RoutingFailureAnalytics{}, err
		}
		slot := bucketSlot(recordedTime, bucketSize, loc)
		if slot.Before(bucketStart) {
			continue
		}
		if _, ok := buckets[slot]; ok {
			buckets[slot]++
		}
	}
	if err := timelineRows.Err(); err != nil {
		return RoutingFailureAnalytics{}, err
	}
	for index := 0; index < bucketCount; index++ {
		slot := bucketStart.Add(time.Duration(index) * bucketSize)
		analytics.Timeline = append(analytics.Timeline, TimeCountItem{
			Time:  slot,
			Count: buckets[slot],
		})
	}

	return analytics, nil
}

func (s *Store) upstreamRecentFailures(upstreamID string, limit int, since time.Time, modelFilter string) ([]UpstreamFailureRecord, error) {
	return s.upstreamRecentFailuresScope("selected_upstream_id = ?", []any{upstreamID}, limit, since, modelFilter)
}

func (s *Store) upstreamRecentFailuresScope(scopeSQL string, scopeArgs []any, limit int, since time.Time, modelFilter string) ([]UpstreamFailureRecord, error) {
	if limit <= 0 {
		limit = 3
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	args := append(append([]any(nil), scopeArgs...), whereArgs...)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT trace_id, model, endpoint, status_code, recorded_at, error_text
		FROM logs
		WHERE `+scopeSQL+`
		  `+whereSQL+`
		  AND (status_code NOT BETWEEN 200 AND 299 OR error_text <> '')
		ORDER BY recorded_at DESC, trace_id DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []UpstreamFailureRecord
	for rows.Next() {
		var (
			record     UpstreamFailureRecord
			recordedAt string
		)
		if err := rows.Scan(&record.TraceID, &record.Model, &record.Endpoint, &record.StatusCode, &recordedAt, &record.ErrorText); err != nil {
			return nil, err
		}
		record.RecordedAt, err = timeParse(recordedAt)
		if err != nil {
			return nil, err
		}
		record.Reason = classifyUpstreamFailure(record.StatusCode, record.ErrorText)
		out = append(out, record)
	}
	return out, rows.Err()
}

// upstreamModelCoverageRecord is the per-upstream result of the batched model
// coverage query.
type upstreamModelCoverageRecord struct {
	Models    []string
	LastModel string
}

// upstreamModelCoverageScoped ranks model coverage for the upstream-id predicate.
// The detail read passes `selected_upstream_id = ?` so both ranking queries
// touch only the target upstream's rows.
func (s *Store) upstreamModelCoverageScoped(scopeSQL string, scopeArgs []any, limit int, since time.Time, modelFilter string) (map[string]upstreamModelCoverageRecord, error) {
	if limit <= 0 {
		limit = 5
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	out := map[string]upstreamModelCoverageRecord{}

	rankedArgs := append(append([]any(nil), scopeArgs...), whereArgs...)
	rankedArgs = append(rankedArgs, limit)
	rows, err := s.db.Query(`
		SELECT selected_upstream_id, model
		FROM (
			SELECT
				selected_upstream_id,
				LOWER(model) AS model,
				ROW_NUMBER() OVER (
					PARTITION BY selected_upstream_id
					ORDER BY COUNT(*) DESC, LOWER(model) ASC
				) AS model_rank
			FROM logs
			WHERE `+scopeSQL+` AND model <> ''`+whereSQL+`
			GROUP BY selected_upstream_id, LOWER(model)
		) ranked
		WHERE model_rank <= ?
		ORDER BY selected_upstream_id, model_rank
	`, rankedArgs...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			upstreamID string
			model      string
		)
		if err := rows.Scan(&upstreamID, &model); err != nil {
			rows.Close()
			return nil, err
		}
		record := out[upstreamID]
		record.Models = append(record.Models, model)
		out[upstreamID] = record
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}

	lastArgs := append(append([]any(nil), scopeArgs...), whereArgs...)
	lastRows, err := s.db.Query(`
		SELECT selected_upstream_id, model
		FROM (
			SELECT
				selected_upstream_id,
				LOWER(model) AS model,
				ROW_NUMBER() OVER (
					PARTITION BY selected_upstream_id
					ORDER BY recorded_at DESC, trace_id DESC
				) AS row_number
			FROM logs
			WHERE `+scopeSQL+` AND model <> ''`+whereSQL+`
		) ranked
		WHERE row_number = 1
	`, lastArgs...)
	if err != nil {
		return nil, err
	}
	defer lastRows.Close()
	for lastRows.Next() {
		var (
			upstreamID string
			model      string
		)
		if err := lastRows.Scan(&upstreamID, &model); err != nil {
			return nil, err
		}
		record := out[upstreamID]
		record.LastModel = model
		out[upstreamID] = record
	}
	return out, lastRows.Err()
}

// upstreamRecentErrorsScoped ranks recent errors for the upstream-id predicate.
func (s *Store) upstreamRecentErrorsScoped(scopeSQL string, scopeArgs []any, limit int, since time.Time, modelFilter string) (map[string][]string, error) {
	if limit <= 0 {
		limit = 3
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	args := append(append([]any(nil), scopeArgs...), whereArgs...)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT selected_upstream_id, error_text, status_code, endpoint
		FROM (
			SELECT
				selected_upstream_id,
				error_text,
				status_code,
				endpoint,
				ROW_NUMBER() OVER (
					PARTITION BY selected_upstream_id
					ORDER BY recorded_at DESC, trace_id DESC
				) AS row_number
			FROM logs
			WHERE `+scopeSQL+whereSQL+`
			  AND (status_code NOT BETWEEN 200 AND 299 OR error_text <> '')
		) ranked
		WHERE row_number <= ?
		ORDER BY selected_upstream_id, row_number
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string][]string{}
	for rows.Next() {
		var (
			upstreamID string
			errorText  string
			statusCode int
			endpoint   string
		)
		if err := rows.Scan(&upstreamID, &errorText, &statusCode, &endpoint); err != nil {
			return nil, err
		}
		switch {
		case strings.TrimSpace(errorText) != "":
			out[upstreamID] = append(out[upstreamID], errorText)
		case strings.TrimSpace(endpoint) != "":
			out[upstreamID] = append(out[upstreamID], fmt.Sprintf("%s HTTP %d", endpoint, statusCode))
		default:
			out[upstreamID] = append(out[upstreamID], fmt.Sprintf("HTTP %d", statusCode))
		}
	}
	return out, rows.Err()
}

// upstreamRecentFailuresScoped ranks recent failures for the upstream-id predicate.
func (s *Store) upstreamRecentFailuresScoped(scopeSQL string, scopeArgs []any, limit int, since time.Time, modelFilter string) (map[string][]UpstreamFailureRecord, error) {
	if limit <= 0 {
		limit = 3
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	args := append(append([]any(nil), scopeArgs...), whereArgs...)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT selected_upstream_id, trace_id, model, endpoint, status_code, recorded_at, error_text
		FROM (
			SELECT
				selected_upstream_id,
				trace_id,
				model,
				endpoint,
				status_code,
				recorded_at,
				error_text,
				ROW_NUMBER() OVER (
					PARTITION BY selected_upstream_id
					ORDER BY recorded_at DESC, trace_id DESC
				) AS row_number
			FROM logs
			WHERE `+scopeSQL+whereSQL+`
			  AND (status_code NOT BETWEEN 200 AND 299 OR error_text <> '')
		) ranked
		WHERE row_number <= ?
		ORDER BY selected_upstream_id, row_number
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string][]UpstreamFailureRecord{}
	for rows.Next() {
		var (
			upstreamID string
			record     UpstreamFailureRecord
			recordedAt string
		)
		if err := rows.Scan(&upstreamID, &record.TraceID, &record.Model, &record.Endpoint, &record.StatusCode, &recordedAt, &record.ErrorText); err != nil {
			return nil, err
		}
		parsed, err := timeParse(recordedAt)
		if err != nil {
			return nil, err
		}
		record.RecordedAt = parsed
		record.Reason = classifyUpstreamFailure(record.StatusCode, record.ErrorText)
		out[upstreamID] = append(out[upstreamID], record)
	}
	return out, rows.Err()
}

func buildUpstreamAnalyticsWhere(since time.Time, modelFilter string) (string, []any) {
	var (
		clauses []string
		args    []any
	)
	if !since.IsZero() {
		clauses = append(clauses, `recorded_at >= ?`)
		args = append(args, since.UTC().Format(timeLayout))
	}
	if model := strings.TrimSpace(modelFilter); model != "" {
		clauses = append(clauses, `LOWER(model) LIKE LOWER(?) ESCAPE '\'`)
		args = append(args, "%"+escapeLike(model)+"%")
	}
	if len(clauses) == 0 {
		return "", nil
	}
	return " AND " + strings.Join(clauses, " AND "), args
}

// bucketSlot aligns an instant to a bucket boundary in loc.
//
// The Monitor's charts are drawn in the operator's timezone, so a 24-hour bucket
// has to open at local midnight rather than at 08:00 local, which is what a UTC
// grid produces for UTC+08:00. Passing a nil loc keeps the previous UTC grid.
//
// The local case counts forward from the instant's own local midnight instead of
// calling time.Truncate. Truncate measures from the zero Time in year 1, and the
// span to the present overflows the nanosecond Duration it computes, so
// `t.Truncate(24 * time.Hour)` does not land on a day boundary at all - it landed
// 16 hours and a few microseconds away when this was written. Counting from
// midnight stays inside a day's worth of nanoseconds and is exact.
//
// Both the grid slots and the per-row lookups must go through this function: a
// time.Time map key carries its location as well as its instant, so aligning one
// side and not the other makes every lookup miss and the chart come back empty.
// The returned value is always in UTC, so the two sides agree.
func bucketSlot(t time.Time, size time.Duration, loc *time.Location) time.Time {
	if size <= 0 {
		return t.UTC()
	}
	if loc == nil || loc == time.UTC {
		return t.UTC().Truncate(size)
	}
	local := t.In(loc)
	year, month, day := local.Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, loc)
	// Local midnight is itself a boundary, so the grid is midnight + j*size for
	// every integer j, and the boundary at or before t is the largest of those
	// that is not after t. sinceMidnight is under 24h, so this arithmetic cannot
	// overflow. Truncating the division is flooring here because it is not
	// negative.
	sinceMidnight := local.Sub(midnight)
	if sinceMidnight < 0 {
		sinceMidnight = 0
	}
	return midnight.Add((sinceMidnight / size) * size).UTC()
}
