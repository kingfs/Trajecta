// Trace list, lookup, stats and filter queries, moved verbatim from store.go.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/predicate"
	"github.com/kingfs/Trajecta/ent/dao/tracelog"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func (s *Store) ListPage(page int, pageSize int, filter ListFilter) (ListPageResult, error) {
	return s.listPage(page, pageSize, filter, true)
}

func (s *Store) ListRoutingPage(page int, pageSize int, filter ListFilter) (ListPageResult, error) {
	return s.listPage(page, pageSize, filter, false)
}

func (s *Store) listPage(page int, pageSize int, filter ListFilter, clientVisibleOnly bool) (ListPageResult, error) {
	return s.listPageQuery(page, pageSize, filter, clientVisibleOnly, TraceCursor{})
}

func (s *Store) listPageQuery(page int, pageSize int, filter ListFilter, clientVisibleOnly bool, cursor TraceCursor) (ListPageResult, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}

	ctx := context.Background()
	predicates := buildTraceLogPredicates(filter)
	if clientVisibleOnly {
		predicates = append(predicates, clientVisibleTraceLogPredicate())
	}
	// Total describes the whole filtered set, on the cursor path as on the
	// offset path: the cursor only selects which page is returned.
	total, err := s.client.TraceLog.Query().Where(predicates...).Count(ctx)
	if err != nil {
		return ListPageResult{}, err
	}

	keyset := !cursor.RecordedAt.IsZero()
	listPredicates := predicates
	if keyset {
		listPredicates = append(append([]predicate.TraceLog{}, predicates...), traceKeysetPredicate(cursor))
	}
	listQuery := s.client.TraceLog.Query().
		Where(listPredicates...).
		Order(
			tracelog.ByRecordedAt(entsql.OrderDesc()),
			tracelog.ByTraceID(entsql.OrderDesc()),
		).
		// Read one extra row to tell a full page apart from the last full
		// page. The extra row is dropped before the response is built.
		Limit(pageSize + 1)
	if !keyset {
		listQuery = listQuery.Offset((page - 1) * pageSize)
	}
	rows, err := listQuery.All(ctx)
	if err != nil {
		return ListPageResult{}, err
	}
	hasMore := len(rows) > pageSize
	if hasMore {
		rows = rows[:pageSize]
	}

	result := ListPageResult{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		HasMore:  hasMore,
	}
	for _, row := range rows {
		result.Items = append(result.Items, logEntryFromTraceLog(row))
	}
	if err := s.populateObservationMetadata(result.Items); err != nil {
		return ListPageResult{}, err
	}
	if total == 0 {
		result.TotalPages = 0
		return result, nil
	}
	result.TotalPages = int(math.Ceil(float64(total) / float64(pageSize)))
	return result, nil
}

func (s *Store) ListTraceIDs(filter ListFilter, limit int) ([]string, error) {
	whereSQL, whereArgs := buildLogFilterClause(filter, "")
	whereSQL = andSQL(whereSQL, clientVisibleLogClause(""))
	if whereSQL == "" {
		whereSQL = "1 = 1"
	}
	query := `
		SELECT trace_id
		FROM logs
		WHERE ` + whereSQL + `
		ORDER BY recorded_at DESC, trace_id DESC
	`
	args := whereArgs
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) GetByID(traceID string) (LogEntry, error) {
	row, err := s.client.TraceLog.Query().
		Where(tracelog.TraceIDEQ(traceID)).
		Only(context.Background())
	if err != nil {
		if dao.IsNotFound(err) {
			return LogEntry{}, sql.ErrNoRows
		}
		return LogEntry{}, err
	}
	return logEntryFromTraceLog(row), nil
}

// GetByRequestIDs resolves the given request ids to their newest log row in
// chunks the database accepts, keyed by request id. A request id that no row
// carries is absent from the map. The batch form replaces one query per request
// id; the rows are ordered so the first row of a request id is its newest one,
// the same row GetByRequestID returns.
func (s *Store) GetByRequestIDs(requestIDs []string) (map[string]LogEntry, error) {
	out := make(map[string]LogEntry, len(requestIDs))
	for _, chunk := range chunkStrings(dedupeNonEmptyStrings(requestIDs), storeSQLParamChunk) {
		rows, err := s.client.TraceLog.Query().
			Where(tracelog.RequestIDIn(chunk...)).
			Order(
				tracelog.ByRequestID(),
				tracelog.ByRecordedAt(entsql.OrderDesc()),
				tracelog.ByTraceID(entsql.OrderDesc()),
			).
			All(context.Background())
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if _, ok := out[row.RequestID]; ok {
				continue
			}
			out[row.RequestID] = logEntryFromTraceLog(row)
		}
	}
	return out, nil
}

func (s *Store) GetByRequestID(requestID string) (LogEntry, error) {
	row, err := s.client.TraceLog.Query().
		Where(tracelog.RequestIDEQ(requestID)).
		Order(tracelog.ByRecordedAt(entsql.OrderDesc()), tracelog.ByTraceID(entsql.OrderDesc())).
		First(context.Background())
	if err != nil {
		if dao.IsNotFound(err) {
			return LogEntry{}, sql.ErrNoRows
		}
		return LogEntry{}, err
	}
	return logEntryFromTraceLog(row), nil
}

func (s *Store) GetTraceExchangeMetadata(traceID string) (recordfile.MetaData, error) {
	var meta recordfile.MetaData
	var logKind, logRole, logParent string
	var logSeq int
	err := s.db.QueryRow(`
		SELECT exchange_kind, exchange_role, parent_exchange_id, sequence_index
		FROM logs
		WHERE trace_id = ?
	`, traceID).Scan(&logKind, &logRole, &logParent, &logSeq)
	if err != nil && err != sql.ErrNoRows {
		return recordfile.MetaData{}, err
	}
	meta.ExchangeKind = logKind
	meta.ExchangeRole = logRole
	meta.ParentExchangeID = logParent
	meta.SequenceIndex = logSeq

	var requestAuditID, responseID, upstreamKind, upstreamRole, upstreamParent sql.NullString
	var upstreamSeq sql.NullInt64
	err = s.db.QueryRow(`
		SELECT request_audit_id, response_id, exchange_kind, exchange_role, parent_exchange_id, sequence_index
		FROM upstream_exchanges
		WHERE trace_id = ?
		ORDER BY started_at DESC, id DESC
		LIMIT 1
	`, traceID).Scan(&requestAuditID, &responseID, &upstreamKind, &upstreamRole, &upstreamParent, &upstreamSeq)
	if err != nil && err != sql.ErrNoRows {
		return recordfile.MetaData{}, err
	}
	if meta.ExchangeKind == "" {
		meta.ExchangeKind = upstreamKind.String
	}
	if meta.ExchangeRole == "" {
		meta.ExchangeRole = upstreamRole.String
	}
	if meta.ParentExchangeID == "" {
		meta.ParentExchangeID = upstreamParent.String
	}
	if meta.SequenceIndex == 0 && upstreamSeq.Valid {
		meta.SequenceIndex = int(upstreamSeq.Int64)
	}
	if requestAuditID.Valid {
		meta.RequestAuditID = requestAuditID.String
	}
	if responseID.Valid {
		meta.ResponseID = responseID.String
	}
	return meta, nil
}

func (s *Store) ListChildExchangesForEntries(parents []LogEntry) (map[string][]LogEntry, error) {
	out := make(map[string][]LogEntry, len(parents))
	if len(parents) == 0 {
		return out, nil
	}

	// The three id lists below are OR'ed together over the same parent, so the
	// unit that can be split is the parent set, not the individual lists: cutting
	// the lists separately would build a chunk that ORs a request_audit_id from one
	// group with a response_id from another and match unrelated rows.
	//
	// Each parent contributes at most one id per list, so a chunk of
	// storeSQLParamChunk/3 parents cannot exceed the bind-parameter budget. Before
	// this, a session with enough traces - the largest here has 10,107 - built a
	// single statement with three times that many parameters and the driver
	// rejected it outright.
	const perParentParams = 3
	chunkSize := storeSQLParamChunk / perParentParams
	if chunkSize < 1 {
		chunkSize = 1
	}
	for start := 0; start < len(parents); start += chunkSize {
		end := start + chunkSize
		if end > len(parents) {
			end = len(parents)
		}
		if err := s.listChildExchangesChunk(out, parents[start:end]); err != nil {
			return nil, err
		}
	}
	for _, children := range out {
		if err := s.populateObservationMetadata(children); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// listChildExchangesChunk loads the model-kind exchanges one chunk of parents
// owns and appends them to out, keyed by the parent they belong to.
func (s *Store) listChildExchangesChunk(out map[string][]LogEntry, parents []LogEntry) error {
	parentByAudit := make(map[string]string, len(parents))
	parentByExchange := make(map[string]string, len(parents))
	parentByResponse := make(map[string]string, len(parents))
	var auditArgs []any
	var exchangeArgs []any
	var responseArgs []any
	for _, parent := range parents {
		if auditID := strings.TrimSpace(parent.Header.Meta.RequestAuditID); auditID != "" {
			parentByAudit[auditID] = parent.ID
			auditArgs = append(auditArgs, auditID)
		}
		if responseID := strings.TrimSpace(parent.Header.Meta.ResponseID); responseID != "" {
			parentByResponse[responseID] = parent.ID
			responseArgs = append(responseArgs, responseID)
		}
		if exchangeID := strings.TrimSpace(parent.Header.Meta.ExchangeID); exchangeID != "" {
			parentByExchange[exchangeID] = parent.ID
			exchangeArgs = append(exchangeArgs, exchangeID)
		}
	}
	if len(auditArgs) == 0 && len(exchangeArgs) == 0 && len(responseArgs) == 0 {
		return nil
	}

	var clauses []string
	var args []any
	if len(auditArgs) > 0 {
		clauses = append(clauses, `request_audit_id IN (`+placeholders(len(auditArgs))+`)`)
		args = append(args, auditArgs...)
	}
	if len(exchangeArgs) > 0 {
		clauses = append(clauses, `parent_exchange_id IN (`+placeholders(len(exchangeArgs))+`)`)
		args = append(args, exchangeArgs...)
	}
	if len(responseArgs) > 0 {
		clauses = append(clauses, `response_id IN (`+placeholders(len(responseArgs))+`)`)
		args = append(args, responseArgs...)
	}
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
		WHERE exchange_kind = 'model' AND (`+strings.Join(clauses, " OR ")+`)
		ORDER BY sequence_index ASC, recorded_at ASC, trace_id ASC
	`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		entry, err := scanEntry(rows)
		if err != nil {
			return err
		}
		parentID := parentByAudit[strings.TrimSpace(entry.Header.Meta.RequestAuditID)]
		if parentID == "" {
			parentID = parentByResponse[strings.TrimSpace(entry.Header.Meta.ResponseID)]
		}
		if parentID == "" {
			parentID = parentByExchange[strings.TrimSpace(entry.Header.Meta.ParentExchangeID)]
		}
		if parentID == "" || parentID == entry.ID {
			continue
		}
		out[parentID] = append(out[parentID], entry)
	}
	return rows.Err()
}

func (s *Store) cachedStats(key string) (Stats, bool) {
	if s == nil || s.shared == nil {
		return Stats{}, false
	}
	shared := s.shared
	shared.statsMu.Lock()
	defer shared.statsMu.Unlock()
	if shared.statsKey != key || time.Since(shared.statsAt) >= statsCacheTTL {
		return Stats{}, false
	}
	return shared.statsValue, true
}

func (s *Store) storeCachedStats(key string, stats Stats) {
	if s == nil || s.shared == nil {
		return
	}
	shared := s.shared
	shared.statsMu.Lock()
	shared.statsKey = key
	shared.statsValue = stats
	shared.statsAt = time.Now()
	shared.statsMu.Unlock()
}

// invalidateStatsCache drops the cached aggregate after a log write, so the
// monitor never shows numbers from before the write.
func (s *Store) invalidateStatsCache() {
	if s == nil || s.shared == nil {
		return
	}
	shared := s.shared
	shared.statsMu.Lock()
	shared.statsKey = ""
	shared.statsValue = Stats{}
	shared.statsAt = time.Time{}
	shared.statsMu.Unlock()
}

func (s *Store) overviewPercentile(column string, whereSQL string, whereArgs []any, percentile float64, count int) (int64, error) {
	if count == 0 {
		return 0, nil
	}
	offset := int(math.Ceil(float64(count)*percentile)) - 1
	if offset < 0 {
		offset = 0
	}
	queryArgs := append([]any{}, whereArgs...)
	queryArgs = append(queryArgs, offset)
	var value int64
	if err := s.db.QueryRow(`
		SELECT `+column+`
		FROM logs
		WHERE `+whereSQL+` AND `+column+` > 0
		ORDER BY `+column+` ASC
		LIMIT 1 OFFSET ?
	`, queryArgs...).Scan(&value); err != nil {
		return 0, err
	}
	return value, nil
}

func logEntryFromTraceLog(row *dao.TraceLog) LogEntry {
	entry := LogEntry{
		ID:              row.TraceID,
		LogPath:         row.ID,
		SessionID:       row.SessionID,
		SessionSource:   row.SessionSource,
		WindowID:        row.WindowID,
		ClientRequestID: row.ClientRequestID,
	}
	entry.Header.Version = row.Version
	entry.Header.Meta.RequestID = row.RequestID
	entry.Header.Meta.Time = row.RecordedAt
	entry.Header.Meta.Model = row.Model
	entry.Header.Meta.Provider = row.Provider
	entry.Header.Meta.Operation = row.Operation
	entry.Header.Meta.Endpoint = row.Endpoint
	entry.Header.Meta.URL = row.URL
	entry.Header.Meta.Method = row.Method
	entry.Header.Meta.StatusCode = row.StatusCode
	entry.Header.Meta.DurationMs = row.DurationMs
	entry.Header.Meta.TTFTMs = row.TtftMs
	entry.Header.Meta.ClientIP = row.ClientIP
	entry.Header.Meta.ContentLength = row.ContentLength
	entry.Header.Meta.Error = row.ErrorText
	entry.Header.Meta.RequestAuditID = row.RequestAuditID
	entry.Header.Meta.ResponseID = row.ResponseID
	entry.Header.Meta.ExchangeID = row.ExchangeID
	entry.Header.Meta.ExchangeKind = row.ExchangeKind
	entry.Header.Meta.ExchangeRole = row.ExchangeRole
	entry.Header.Meta.ParentExchangeID = row.ParentExchangeID
	entry.Header.Meta.SequenceIndex = row.SequenceIndex
	entry.Header.Meta.SelectedUpstreamID = row.SelectedUpstreamID
	entry.Header.Meta.SelectedUpstreamBaseURL = row.SelectedUpstreamBaseURL
	entry.Header.Meta.SelectedUpstreamProviderPreset = row.SelectedUpstreamProviderPreset
	entry.Header.Meta.RoutingPolicy = row.RoutingPolicy
	entry.Header.Meta.RoutingScore = row.RoutingScore
	entry.Header.Meta.RoutingCandidateCount = row.RoutingCandidateCount
	entry.Header.Meta.RoutingFailureReason = row.RoutingFailureReason
	entry.Header.Meta.ClientHarness = row.ClientHarness
	entry.Header.Meta.ClientHarnessName = row.ClientHarnessName
	entry.Header.Meta.ClientHarnessVersion = row.ClientHarnessVersion
	entry.Header.Meta.ClientHarnessKind = row.ClientHarnessKind
	entry.Header.Meta.ClientHarnessConfidence = row.ClientHarnessConfidence
	// Invalid JSON is left as "no tags" rather than failing the read: the column
	// is a derived mirror, and a list view must not go down because one row's
	// derived value cannot be decoded.
	var harnessTags []string
	if err := json.Unmarshal([]byte(row.ClientHarnessTagsJSON), &harnessTags); err == nil && len(harnessTags) > 0 {
		entry.Header.Meta.ClientHarnessTags = harnessTags
	}
	entry.Header.Usage.PromptTokens = row.PromptTokens
	entry.Header.Usage.CompletionTokens = row.CompletionTokens
	entry.Header.Usage.TotalTokens = row.TotalTokens
	if row.CachedTokens > 0 {
		entry.Header.Usage.PromptTokenDetails = &recordfile.PromptTokenDetails{CachedTokens: row.CachedTokens}
	}
	entry.Header.Layout.ReqHeaderLen = row.ReqHeaderLen
	entry.Header.Layout.ReqBodyLen = row.ReqBodyLen
	entry.Header.Layout.ResHeaderLen = row.ResHeaderLen
	entry.Header.Layout.ResBodyLen = row.ResBodyLen
	entry.Header.Layout.IsStream = row.IsStream
	return entry
}

func scanEntry(scanner interface {
	Scan(dest ...any) error
}) (LogEntry, error) {
	var (
		entry        LogEntry
		recordedAt   any
		errorText    string
		cached       int
		isStream     any
		routingScore float64
	)

	err := scanner.Scan(
		&entry.ID,
		&entry.LogPath,
		&entry.Header.Version,
		&entry.Header.Meta.RequestID,
		&recordedAt,
		&entry.Header.Meta.Model,
		&entry.Header.Meta.Provider,
		&entry.Header.Meta.Operation,
		&entry.Header.Meta.Endpoint,
		&entry.Header.Meta.URL,
		&entry.Header.Meta.Method,
		&entry.Header.Meta.StatusCode,
		&entry.Header.Meta.DurationMs,
		&entry.Header.Meta.TTFTMs,
		&entry.Header.Meta.ClientIP,
		&entry.Header.Meta.ContentLength,
		&errorText,
		&entry.Header.Usage.PromptTokens,
		&entry.Header.Usage.CompletionTokens,
		&entry.Header.Usage.TotalTokens,
		&cached,
		&entry.Header.Layout.ReqHeaderLen,
		&entry.Header.Layout.ReqBodyLen,
		&entry.Header.Layout.ResHeaderLen,
		&entry.Header.Layout.ResBodyLen,
		&isStream,
		&entry.SessionID,
		&entry.SessionSource,
		&entry.WindowID,
		&entry.ClientRequestID,
		&entry.Header.Meta.RequestAuditID,
		&entry.Header.Meta.ResponseID,
		&entry.Header.Meta.ExchangeID,
		&entry.Header.Meta.ExchangeKind,
		&entry.Header.Meta.ExchangeRole,
		&entry.Header.Meta.ParentExchangeID,
		&entry.Header.Meta.SequenceIndex,
		&entry.Header.Meta.SelectedUpstreamID,
		&entry.Header.Meta.SelectedUpstreamBaseURL,
		&entry.Header.Meta.SelectedUpstreamProviderPreset,
		&entry.Header.Meta.RoutingPolicy,
		&routingScore,
		&entry.Header.Meta.RoutingCandidateCount,
		&entry.Header.Meta.RoutingFailureReason,
	)
	if err != nil {
		return LogEntry{}, err
	}

	entry.Header.Meta.Time, err = timeParseValue(recordedAt)
	if err != nil {
		return LogEntry{}, err
	}
	entry.Header.Meta.Error = errorText
	entry.Header.Meta.RoutingScore = routingScore
	entry.Header.Layout.IsStream = boolValue(isStream)
	if cached > 0 {
		entry.Header.Usage.PromptTokenDetails = &recordfile.PromptTokenDetails{CachedTokens: cached}
	}

	return entry, nil
}

func buildTraceLogPredicates(filter ListFilter) []predicate.TraceLog {
	var predicates []predicate.TraceLog
	if !filter.Since.IsZero() {
		predicates = append(predicates, tracelog.RecordedAtGTE(filter.Since))
	}
	if provider := strings.TrimSpace(filter.Provider); provider != "" {
		predicates = append(predicates, tracelog.ProviderEqualFold(provider))
	}
	if model := strings.TrimSpace(filter.Model); model != "" {
		predicates = append(predicates, tracelog.ModelContainsFold(model))
	}
	if endpoint := strings.TrimSpace(filter.Endpoint); endpoint != "" {
		predicates = append(predicates, tracelog.EndpointContainsFold(endpoint))
	}
	if upstream := strings.TrimSpace(filter.SelectedUpstream); upstream != "" {
		predicates = append(predicates, tracelog.SelectedUpstreamIDContainsFold(upstream))
	}
	// The canonical harness id is a controlled vocabulary, so this is an exact
	// match rather than a substring search; EqualFold lower-cases the argument
	// and compares both sides case-insensitively, which matches the raw SQL path
	// below so the list and its counters select the same rows.
	if harness := strings.TrimSpace(filter.Harness); harness != "" {
		predicates = append(predicates, tracelog.ClientHarnessEqualFold(harness))
	}
	switch strings.ToLower(strings.TrimSpace(filter.ObservationStatus)) {
	case "parsed", "failed", "queued", "running", "unsupported":
		status := strings.ToLower(strings.TrimSpace(filter.ObservationStatus))
		predicates = append(predicates, predicate.TraceLog(func(s *entsql.Selector) {
			obs := entsql.Table("trace_observations")
			job := entsql.Table("parse_jobs")
			obsStatus := entsql.Select(obs.C("trace_id")).
				From(obs).
				Where(entsql.And(
					entsql.ColumnsEQ(obs.C("trace_id"), s.C(tracelog.FieldTraceID)),
					entsql.EQ(obs.C("status"), status),
				))
			jobStatus := entsql.Select(job.C("trace_id")).
				From(job).
				Where(entsql.And(
					entsql.ColumnsEQ(job.C("trace_id"), s.C(tracelog.FieldTraceID)),
					entsql.EQ(job.C("status"), status),
				))
			s.Where(entsql.Or(entsql.Exists(obsStatus), entsql.Exists(jobStatus)))
		}))
	case "unparsed":
		predicates = append(predicates, predicate.TraceLog(func(s *entsql.Selector) {
			obs := entsql.Table("trace_observations")
			sub := entsql.Select(obs.C("trace_id")).
				From(obs).
				Where(entsql.ColumnsEQ(obs.C("trace_id"), s.C(tracelog.FieldTraceID)))
			s.Where(entsql.NotExists(sub))
		}))
	}
	if filter.MissingUsage {
		predicates = append(predicates, tracelog.TotalTokensEQ(0), tracelog.StatusCodeGTE(200), tracelog.StatusCodeLT(300))
	}
	switch strings.ToLower(strings.TrimSpace(filter.Status)) {
	case "success":
		predicates = append(predicates, tracelog.StatusCodeGTE(200), tracelog.StatusCodeLT(300), tracelog.ErrorTextEQ(""))
	case "error", "failed":
		// "failed" is the same alias the session read path accepts, so a client that learned it from
		// /api/sessions gets the same filtering here instead of the unfiltered list. The "error"
		// definition also covers a trace that reported 2xx and then recorded an error text (a stream
		// that broke mid-way), which the session-level rule - derived from the status counters the
		// session list shows - intentionally does not.
		predicates = append(predicates, tracelog.Or(tracelog.StatusCodeLT(200), tracelog.StatusCodeGTE(300), tracelog.ErrorTextNEQ("")))
	}
	if filter.MinDurationMs > 0 {
		predicates = append(predicates, tracelog.DurationMsGTE(filter.MinDurationMs))
	}
	if filter.MaxDurationMs > 0 {
		predicates = append(predicates, tracelog.DurationMsLTE(filter.MaxDurationMs))
	}
	if filter.MinTTFTMs > 0 {
		predicates = append(predicates, tracelog.TtftMsGTE(filter.MinTTFTMs))
	}
	if filter.MaxTTFTMs > 0 {
		predicates = append(predicates, tracelog.TtftMsLTE(filter.MaxTTFTMs))
	}
	if filter.MinTokens > 0 {
		predicates = append(predicates, tracelog.TotalTokensGTE(filter.MinTokens))
	}
	if filter.MaxTokens > 0 {
		predicates = append(predicates, tracelog.TotalTokensLTE(filter.MaxTokens))
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		predicates = append(predicates, tracelog.Or(
			tracelog.SessionIDContainsFold(query),
			tracelog.TraceIDContainsFold(query),
			tracelog.ModelContainsFold(query),
			tracelog.ProviderContainsFold(query),
			tracelog.SelectedUpstreamIDContainsFold(query),
			tracelog.EndpointContainsFold(query),
			tracelog.URLContainsFold(query),
		))
	}
	return predicates
}

func clientVisibleTraceLogPredicate() predicate.TraceLog {
	return predicate.TraceLog(func(s *entsql.Selector) {
		s.Where(entsql.ExprP(`COALESCE(` + s.C(tracelog.FieldExchangeKind) + `, '') IN ('', 'entry', 'proxy')`))
	})
}

func clientVisibleLogClause(alias string) string {
	column := "exchange_kind"
	if alias != "" {
		column = alias + "." + column
	}
	return `COALESCE(` + column + `, '') IN ('', 'entry', 'proxy')`
}

func buildLogFilterClause(filter ListFilter, alias string) (string, []any) {
	column := func(name string) string {
		if alias == "" {
			return name
		}
		return alias + "." + name
	}
	outerTraceColumn := column("trace_id")
	if alias == "" {
		outerTraceColumn = "logs.trace_id"
	}

	var (
		clauses []string
		args    []any
	)

	// The raw path is what Stats and the session log path use, and the ent path
	// above is what the list uses; both have to answer the same window or the
	// count above a list would disagree with the list.
	if !filter.Since.IsZero() {
		clauses = append(clauses, column("recorded_at")+` >= ?`)
		args = append(args, filter.Since.UTC().Format(timeLayout))
	}
	if provider := strings.TrimSpace(filter.Provider); provider != "" {
		clauses = append(clauses, `LOWER(`+column("provider")+`) = LOWER(?)`)
		args = append(args, provider)
	}
	if model := strings.TrimSpace(filter.Model); model != "" {
		clauses = append(clauses, `LOWER(`+column("model")+`) LIKE LOWER(?) ESCAPE '\'`)
		args = append(args, "%"+escapeLike(model)+"%")
	}
	if endpoint := strings.TrimSpace(filter.Endpoint); endpoint != "" {
		clauses = append(clauses, `LOWER(`+column("endpoint")+`) LIKE LOWER(?) ESCAPE '\'`)
		args = append(args, "%"+escapeLike(endpoint)+"%")
	}
	if upstream := strings.TrimSpace(filter.SelectedUpstream); upstream != "" {
		clauses = append(clauses, `LOWER(`+column("selected_upstream_id")+`) LIKE LOWER(?) ESCAPE '\'`)
		args = append(args, "%"+escapeLike(upstream)+"%")
	}
	// Exact, case-insensitive match, mirroring the ent predicate above: this raw
	// path feeds the counters above the list and the session fallback, which must
	// select the same rows the ent-backed page does.
	if harness := strings.TrimSpace(filter.Harness); harness != "" {
		clauses = append(clauses, `LOWER(`+column("client_harness")+`) = LOWER(?)`)
		args = append(args, harness)
	}
	switch strings.ToLower(strings.TrimSpace(filter.ObservationStatus)) {
	case "parsed", "failed", "queued", "running", "unsupported":
		clauses = append(clauses, `(
			EXISTS (SELECT 1 FROM trace_observations o WHERE o.trace_id = `+outerTraceColumn+` AND o.status = ?) OR
			EXISTS (SELECT 1 FROM parse_jobs p WHERE p.trace_id = `+outerTraceColumn+` AND p.status = ?)
		)`)
		status := strings.ToLower(strings.TrimSpace(filter.ObservationStatus))
		args = append(args, status, status)
	case "unparsed":
		clauses = append(clauses, `NOT EXISTS (SELECT 1 FROM trace_observations o WHERE o.trace_id = `+outerTraceColumn+`)`)
	}
	if filter.MissingUsage {
		clauses = append(clauses, `(`+column("total_tokens")+` = 0 AND `+column("status_code")+` >= 200 AND `+column("status_code")+` < 300)`)
	}
	switch strings.ToLower(strings.TrimSpace(filter.Status)) {
	case "success":
		clauses = append(clauses, `(`+column("status_code")+` >= 200 AND `+column("status_code")+` < 300 AND `+column("error_text")+` = '')`)
	case "error", "failed":
		// Same vocabulary as the ent predicates above and as the session read path: "failed" aliases
		// "error" instead of being silently ignored, which used to return the unfiltered list.
		clauses = append(clauses, `(`+column("status_code")+` < 200 OR `+column("status_code")+` >= 300 OR `+column("error_text")+` != '')`)
	}
	if filter.MinDurationMs > 0 {
		clauses = append(clauses, column("duration_ms")+` >= ?`)
		args = append(args, filter.MinDurationMs)
	}
	if filter.MaxDurationMs > 0 {
		clauses = append(clauses, column("duration_ms")+` <= ?`)
		args = append(args, filter.MaxDurationMs)
	}
	if filter.MinTTFTMs > 0 {
		clauses = append(clauses, column("ttft_ms")+` >= ?`)
		args = append(args, filter.MinTTFTMs)
	}
	if filter.MaxTTFTMs > 0 {
		clauses = append(clauses, column("ttft_ms")+` <= ?`)
		args = append(args, filter.MaxTTFTMs)
	}
	if filter.MinTokens > 0 {
		clauses = append(clauses, column("total_tokens")+` >= ?`)
		args = append(args, filter.MinTokens)
	}
	if filter.MaxTokens > 0 {
		clauses = append(clauses, column("total_tokens")+` <= ?`)
		args = append(args, filter.MaxTokens)
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		pattern := "%" + escapeLike(query) + "%"
		clauses = append(clauses, `(
			LOWER(`+column("session_id")+`) LIKE LOWER(?) ESCAPE '\' OR
			LOWER(`+column("trace_id")+`) LIKE LOWER(?) ESCAPE '\' OR
			LOWER(`+column("model")+`) LIKE LOWER(?) ESCAPE '\' OR
			LOWER(`+column("provider")+`) LIKE LOWER(?) ESCAPE '\' OR
			LOWER(`+column("selected_upstream_id")+`) LIKE LOWER(?) ESCAPE '\' OR
			LOWER(`+column("endpoint")+`) LIKE LOWER(?) ESCAPE '\' OR
			LOWER(`+column("url")+`) LIKE LOWER(?) ESCAPE '\'
		)`)
		for range 7 {
			args = append(args, pattern)
		}
	}

	return strings.Join(clauses, " AND "), args
}

// Stats summarizes the traces the filter selects, the same rows ListPage and
// ListTraceIDs return for that filter, so the monitor can show one set of
// numbers next to its list.
//
// The window is one aggregate pass (total, success, mean TTFT, token sum and
// MAX(recorded_at) together). The monitor list page asks for it on every render,
// so the previous four separate aggregates over the same rows were four times
// the scan cost, and the result is cached per filter for statsCacheTTL. Only the
// trailing-60s rates are a second statement, and that one reads the recorded_at
// index range rather than the window.
func (s *Store) Stats(filter ListFilter) (Stats, error) {
	whereSQL, whereArgs := buildLogFilterClause(filter, "")
	whereSQL = andSQL(whereSQL, clientVisibleLogClause(""))
	if whereSQL == "" {
		whereSQL = "1 = 1"
	}
	cacheKey := fmt.Sprintf("%+v", filter)
	if cached, ok := s.cachedStats(cacheKey); ok {
		return cached, nil
	}
	var (
		total         int
		successCount  int
		avgTTFT       float64
		totalTokens   int
		lastSeenValue any
	)
	// MAX(recorded_at) rides in the same pass: the average-rate span end is the
	// latest row, and reading it separately re-scanned the whole window.
	if err := s.db.QueryRow(`
		SELECT
			COUNT(*) AS total_request,
			COALESCE(SUM(CASE WHEN status_code >= 200 AND status_code < 300 THEN 1 ELSE 0 END), 0) AS success_request,
			COALESCE(AVG(CASE WHEN status_code >= 200 AND status_code < 300 THEN ttft_ms END), 0) AS avg_ttft,
			COALESCE(SUM(CASE WHEN status_code >= 200 AND status_code < 300 THEN total_tokens ELSE 0 END), 0) AS total_tokens,
			MAX(recorded_at) AS last_seen
		FROM logs
		WHERE `+whereSQL, whereArgs...).Scan(&total, &successCount, &avgTTFT, &totalTokens, &lastSeenValue); err != nil {
		return Stats{}, err
	}

	stats := Stats{
		TotalRequest:   total,
		SuccessRequest: successCount,
		FailedRequest:  total - successCount,
	}
	if total > 0 {
		stats.SuccessRate = 100.0 * float64(successCount) / float64(total)
	}
	if successCount > 0 {
		stats.AvgTTFT = int(math.Round(avgTTFT))
		stats.TotalTokens = totalTokens
	}
	currentRPM, currentTPM, err := s.currentRatesSuccessTokens(whereSQL, whereArgs)
	if err != nil {
		return Stats{}, err
	}
	stats.CurrentRPM = currentRPM
	stats.CurrentTPM = currentTPM
	sampledAt := time.Now().UTC()
	// No rows is the zero summary: keep RatesSampledAt at the zero value so
	// an empty store still compares equal to (Stats{}).
	if total > 0 {
		stats.RatesSampledAt = sampledAt
	}
	if !filter.Since.IsZero() {
		// Same data-derived span end as Overview/Usage (latest row, not
		// wall-clock): a window whose traffic ended hours ago still reports
		// the rate the traffic actually sustained.
		referenceTime := sampledAt
		if latestTime, err := timeParseNullableValue(lastSeenValue); err != nil {
			return Stats{}, err
		} else if !latestTime.IsZero() {
			referenceTime = latestTime
		}
		windowMinutes := rateWindowMinutes(filter.Since, referenceTime)
		stats.AvgRPM, stats.AvgTPM = rateAvg(total, totalTokens, windowMinutes)
	}
	s.storeCachedStats(cacheKey, stats)
	return stats, nil
}
