// Model alias, catalog and upstream-detail reads, moved verbatim from store.go
// (Task 1.36).

package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/modelcatalog"
	"strings"
	"time"
)

func (s *Store) ListModelAliases(alias string, enabledOnly bool) ([]ModelAliasRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store is not initialized")
	}
	var args []any
	where := "1=1"
	if alias = strings.ToLower(strings.TrimSpace(alias)); alias != "" {
		where += " AND alias = ?"
		args = append(args, alias)
	}
	if enabledOnly {
		where += " AND enabled = ?"
		args = append(args, true)
	}
	rows, err := s.db.Query(`SELECT id, alias, target_model, channel_id, enabled, description, source, created_at, updated_at
		FROM model_aliases WHERE `+where+` ORDER BY alias, channel_id, target_model, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelAliasRecord{}
	for rows.Next() {
		record, err := scanModelAlias(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (s *Store) UpsertModelAlias(record ModelAliasRecord) (ModelAliasRecord, error) {
	if s == nil || s.db == nil {
		return ModelAliasRecord{}, errors.New("store is not initialized")
	}
	record = normalizeModelAliasRecord(record)
	if err := s.ValidateModelAlias(record); err != nil {
		return ModelAliasRecord{}, err
	}
	if record.ID == "" {
		record.ID = stableModelAliasID(record)
	}
	now := time.Now().UTC()
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	if record.UpdatedAt.IsZero() {
		record.UpdatedAt = now
	}
	if record.Source == "" {
		record.Source = "manual"
	}
	_, err := s.db.Exec(`INSERT INTO model_aliases (id, alias, target_model, channel_id, enabled, description, source, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			alias = excluded.alias,
			target_model = excluded.target_model,
			channel_id = excluded.channel_id,
			enabled = excluded.enabled,
			description = excluded.description,
			source = excluded.source,
			updated_at = excluded.updated_at`,
		record.ID,
		record.Alias,
		record.TargetModel,
		record.ChannelID,
		record.Enabled,
		record.Description,
		record.Source,
		record.CreatedAt,
		record.UpdatedAt,
	)
	if err != nil {
		return ModelAliasRecord{}, err
	}
	return s.GetModelAlias(record.ID)
}

func (s *Store) ValidateModelAlias(record ModelAliasRecord) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	record = normalizeModelAliasRecord(record)
	if record.Alias == "" {
		return errors.New("alias is required")
	}
	if record.TargetModel == "" {
		return errors.New("target model is required")
	}
	if record.Alias == record.TargetModel {
		return errors.New("model alias cannot target itself")
	}
	if record.ID == "" {
		record.ID = stableModelAliasID(record)
	}
	if err := s.ensureOneHopAlias(record); err != nil {
		return err
	}
	if record.Enabled {
		if err := s.ensureNoDuplicateActiveModelAlias(record); err != nil {
			return err
		}
	}
	return nil
}

// ensureOneHopAlias enforces the alias semantics the UI documents: an alias
// resolves exactly one hop, so neither end of the new row may already be an
// alias. A chain is rejected at write time instead of being silently truncated
// at request time.
func (s *Store) ensureOneHopAlias(record ModelAliasRecord) error {
	var existing string
	// The target must not itself be an alias: A->B->C.
	err := s.db.QueryRow(`SELECT id FROM model_aliases
		WHERE alias = ? AND id <> ? LIMIT 1`, record.TargetModel, record.ID).Scan(&existing)
	if err == nil {
		return fmt.Errorf("model alias %q cannot target %q: the target is itself an alias (only one hop is supported)", record.Alias, record.TargetModel)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// The new alias must not already be someone's target: B is the target of A,
	// so adding B->C would create A->B->C.
	err = s.db.QueryRow(`SELECT id FROM model_aliases
		WHERE target_model = ? AND id <> ? LIMIT 1`, record.Alias, record.ID).Scan(&existing)
	if err == nil {
		return fmt.Errorf("model alias %q is already the target of another alias; adding %q would create a chain (only one hop is supported)", record.Alias, record.TargetModel)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func (s *Store) ensureNoDuplicateActiveModelAlias(record ModelAliasRecord) error {
	var existingID string
	err := s.db.QueryRow(`SELECT id FROM model_aliases
		WHERE alias = ? AND target_model = ? AND channel_id = ? AND enabled = ? AND id <> ? LIMIT 1`, record.Alias, record.TargetModel, record.ChannelID, true, record.ID).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: active alias %q already targets %q on channel %q", ErrModelAliasConflict, record.Alias, record.TargetModel, record.ChannelID)
}

func (s *Store) GetModelAlias(id string) (ModelAliasRecord, error) {
	if s == nil || s.db == nil {
		return ModelAliasRecord{}, errors.New("store is not initialized")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ModelAliasRecord{}, errors.New("model alias id is required")
	}
	row := s.db.QueryRow(`SELECT id, alias, target_model, channel_id, enabled, description, source, created_at, updated_at
		FROM model_aliases WHERE id = ?`, id)
	return scanModelAlias(row)
}

func (s *Store) DeleteModelAlias(id string) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("model alias id is required")
	}
	result, err := s.db.Exec(`DELETE FROM model_aliases WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type modelAliasScanner interface {
	Scan(dest ...any) error
}

func scanModelAlias(scanner modelAliasScanner) (ModelAliasRecord, error) {
	var record ModelAliasRecord
	if err := scanner.Scan(
		&record.ID,
		&record.Alias,
		&record.TargetModel,
		&record.ChannelID,
		&record.Enabled,
		&record.Description,
		&record.Source,
		&record.CreatedAt,
		&record.UpdatedAt,
	); err != nil {
		return ModelAliasRecord{}, err
	}
	return record, nil
}

func normalizeModelAliasRecord(record ModelAliasRecord) ModelAliasRecord {
	record.ID = strings.TrimSpace(record.ID)
	record.Alias = strings.ToLower(strings.TrimSpace(record.Alias))
	record.TargetModel = strings.ToLower(strings.TrimSpace(record.TargetModel))
	record.ChannelID = strings.TrimSpace(record.ChannelID)
	record.Description = strings.TrimSpace(record.Description)
	record.Source = strings.TrimSpace(record.Source)
	return record
}

func stableModelAliasID(record ModelAliasRecord) string {
	key := record.Alias + "\x00" + record.ChannelID + "\x00" + record.TargetModel
	sum := sha256.Sum256([]byte(key))
	return "mal_" + hex.EncodeToString(sum[:8])
}

func boolToCapabilityInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (s *Store) UpsertModelCatalog(record ModelCatalogRecord) error {
	model := strings.ToLower(strings.TrimSpace(record.Model))
	if model == "" {
		return errors.New("model is required")
	}
	now := time.Now().UTC()
	if record.FirstSeenAt.IsZero() {
		record.FirstSeenAt = now
	}
	if record.LastSeenAt.IsZero() {
		record.LastSeenAt = now
	}
	create := s.client.ModelCatalog.Create().
		SetID(model).
		SetDisplayName(strings.TrimSpace(record.DisplayName)).
		SetFamily(strings.TrimSpace(record.Family)).
		SetVendor(strings.TrimSpace(record.Vendor)).
		SetDescription(strings.TrimSpace(record.Description)).
		SetTagsJSON(defaultJSON(record.TagsJSON, "[]")).
		SetFirstSeenAt(record.FirstSeenAt.UTC()).
		SetLastSeenAt(record.LastSeenAt.UTC())
	if !record.LastUsedAt.IsZero() {
		create.SetLastUsedAt(record.LastUsedAt.UTC())
	}
	return create.
		OnConflictColumns(modelcatalog.FieldID).
		UpdateNewValues().
		Exec(context.Background())
}

func (s *Store) GetModelCatalog(model string) (ModelCatalogRecord, error) {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return ModelCatalogRecord{}, errors.New("model is required")
	}
	row, err := s.client.ModelCatalog.Get(context.Background(), model)
	if err != nil {
		if dao.IsNotFound(err) {
			return ModelCatalogRecord{}, sql.ErrNoRows
		}
		return ModelCatalogRecord{}, err
	}
	return modelCatalogRecordFromEnt(row), nil
}

func (s *Store) GetUpstreamDetail(upstreamID string, since time.Time, modelFilter string, traceLimit int, bucketSize time.Duration, bucketCount int, loc *time.Location) (UpstreamDetail, error) {
	if traceLimit <= 0 {
		traceLimit = 50
	}
	if bucketSize <= 0 {
		bucketSize = 2 * time.Hour
	}
	if bucketCount <= 0 {
		bucketCount = 12
	}
	// The detail read asks for one upstream, so every aggregate and supporting
	// query is restricted to that id instead of ranking every upstream's rows
	// and linearly picking the target out of the full list.
	analytics, err := s.upstreamAnalyticsForID(upstreamID, 8, 5, since, modelFilter)
	if err != nil {
		return UpstreamDetail{}, err
	}
	detail := UpstreamDetail{Analytics: analytics}

	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	queryArgs := append([]any{upstreamID}, whereArgs...)
	queryArgs = append(queryArgs, traceLimit)
	rows, err := s.db.Query(`
		SELECT
			trace_id, path, version, request_id, recorded_at, model, provider, operation, endpoint, url, method, status_code,
			duration_ms, ttft_ms, client_ip, content_length, error_text,
			prompt_tokens, completion_tokens, total_tokens, cached_tokens,
			req_header_len, req_body_len, res_header_len, res_body_len, is_stream,
			session_id, session_source, window_id, client_request_id,
			request_audit_id, response_id,
			exchange_id, exchange_kind, exchange_role, parent_exchange_id, sequence_index,
			selected_upstream_id, selected_upstream_base_url, selected_upstream_provider_preset,
			routing_policy, routing_score, routing_candidate_count, routing_failure_reason
		FROM logs
		WHERE selected_upstream_id = ?`+whereSQL+`
		ORDER BY recorded_at DESC, trace_id DESC
		LIMIT ?
	`, queryArgs...)
	if err != nil {
		return UpstreamDetail{}, err
	}
	defer rows.Close()

	modelCounts := map[string]int{}
	endpointCounts := map[string]int{}
	for rows.Next() {
		entry, err := scanEntry(rows)
		if err != nil {
			return UpstreamDetail{}, err
		}
		detail.Traces = append(detail.Traces, entry)
		if entry.Header.Meta.Model != "" {
			modelCounts[entry.Header.Meta.Model]++
		}
		if entry.Header.Meta.Endpoint != "" {
			endpointCounts[entry.Header.Meta.Endpoint]++
		}
	}
	if err := rows.Err(); err != nil {
		return UpstreamDetail{}, err
	}
	detail.Models = sortedCountItems(modelCounts)
	detail.Endpoints = sortedCountItems(endpointCounts)
	detail.FailureReasons, err = s.upstreamFailureReasons(upstreamID, 5, since, modelFilter)
	if err != nil {
		return UpstreamDetail{}, err
	}

	timelineArgs := append([]any{upstreamID}, whereArgs...)
	var latestRecordedAt any
	err = s.db.QueryRow(`
			SELECT MAX(recorded_at)
			FROM logs
			WHERE selected_upstream_id = ? AND status_code >= 400`+whereSQL,
		timelineArgs...,
	).Scan(&latestRecordedAt)
	if err != nil {
		return UpstreamDetail{}, err
	}
	referenceTime := time.Now().UTC()
	if latestTime, err := timeParseNullableValue(latestRecordedAt); err != nil {
		return UpstreamDetail{}, err
	} else if !latestTime.IsZero() {
		referenceTime = latestTime.UTC()
	}
	// The grid and the per-row lookups both go through bucketSlot: a time.Time map
	// key carries its location, so aligning only one side would never match.
	bucketStart := bucketSlot(referenceTime, bucketSize, loc).Add(-time.Duration(bucketCount-1) * bucketSize)
	buckets := make(map[time.Time]int, bucketCount)
	failureTimelineArgs := append([]any{upstreamID}, whereArgs...)
	timelineRows, err := s.db.Query(`
		SELECT recorded_at
		FROM logs
		WHERE selected_upstream_id = ? AND status_code >= 400`+whereSQL+`
		ORDER BY recorded_at ASC
	`, failureTimelineArgs...)
	if err != nil {
		return UpstreamDetail{}, err
	}
	defer timelineRows.Close()
	for timelineRows.Next() {
		var recordedAt string
		if err := timelineRows.Scan(&recordedAt); err != nil {
			return UpstreamDetail{}, err
		}
		recordedTime, err := timeParse(recordedAt)
		if err != nil {
			return UpstreamDetail{}, err
		}
		slot := bucketSlot(recordedTime, bucketSize, loc)
		if slot.Before(bucketStart) {
			continue
		}
		if slot.After(referenceTime.Truncate(bucketSize)) {
			continue
		}
		if _, ok := buckets[slot]; ok {
			buckets[slot]++
			continue
		}
		buckets[slot] = 1
	}
	if err := timelineRows.Err(); err != nil {
		return UpstreamDetail{}, err
	}
	for index := 0; index < bucketCount; index++ {
		slot := bucketStart.Add(time.Duration(index) * bucketSize)
		detail.Timeline = append(detail.Timeline, TimeCountItem{
			Time:  slot,
			Count: buckets[slot],
		})
	}
	return detail, nil
}

func (s *Store) upstreamFailureReasons(upstreamID string, limit int, since time.Time, modelFilter string) ([]CountItem, error) {
	if limit <= 0 {
		limit = 5
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	args := append([]any{upstreamID}, whereArgs...)
	rows, err := s.db.Query(`
		SELECT status_code, error_text
		FROM logs
		WHERE selected_upstream_id = ?
		  `+whereSQL+`
		  AND (status_code NOT BETWEEN 200 AND 299 OR error_text <> '')
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := map[string]int{}
	for rows.Next() {
		var (
			statusCode int
			errorText  string
		)
		if err := rows.Scan(&statusCode, &errorText); err != nil {
			return nil, err
		}
		counts[classifyUpstreamFailure(statusCode, errorText)]++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	items := sortedCountItems(counts)
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func classifyUpstreamFailure(statusCode int, errorText string) string {
	text := strings.ToLower(strings.TrimSpace(errorText))
	switch {
	case strings.Contains(text, "retry wait queue saturated") || strings.Contains(text, "retry_queue_saturated"):
		return "retry_queue_saturated"
	case statusCode == 408 || statusCode == 504 || strings.Contains(text, "timeout") || strings.Contains(text, "timed out") || strings.Contains(text, "deadline exceeded") || strings.Contains(text, "context deadline exceeded"):
		return "timeout"
	case statusCode == 429 || strings.Contains(text, "rate limit") || strings.Contains(text, "too many requests"):
		return "rate_limited"
	case statusCode == 401 || statusCode == 403 || strings.Contains(text, "unauthorized") || strings.Contains(text, "forbidden") || strings.Contains(text, "invalid api key") || strings.Contains(text, "authentication"):
		return "auth_denied"
	case statusCode == 503 || strings.Contains(text, "overloaded") || strings.Contains(text, "overload") || strings.Contains(text, "capacity") || strings.Contains(text, "unavailable"):
		return "upstream_overloaded"
	case statusCode >= 500:
		return "upstream_error"
	case statusCode >= 400:
		return "request_rejected"
	case text != "":
		return "transport_error"
	default:
		return "unknown_failure"
	}
}
