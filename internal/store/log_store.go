// Cassette indexing, trace id resolution, sync/rebuild and grouping backfill, moved verbatim from store.go.

package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/tracelog"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func (s *Store) backfillTraceIDs() error {
	rows, err := s.db.Query(`SELECT path FROM logs WHERE trace_id = '' OR trace_id IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return err
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, path := range paths {
		if _, err := s.db.Exec(`UPDATE logs SET trace_id = ? WHERE path = ?`, uuid.NewString(), path); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) backfillSemantics() error {
	rows, err := s.db.Query(`SELECT path, url, provider, operation, endpoint FROM logs`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type rowData struct {
		path      string
		url       string
		provider  string
		operation string
		endpoint  string
	}
	var updates []rowData
	for rows.Next() {
		var row rowData
		if err := rows.Scan(&row.path, &row.url, &row.provider, &row.operation, &row.endpoint); err != nil {
			return err
		}
		if row.provider != "" && row.operation != "" && row.endpoint != "" {
			continue
		}
		semantics := llm.ClassifyPath(row.url, "")
		row.provider = semantics.Provider
		row.operation = semantics.Operation
		row.endpoint = semantics.Endpoint
		updates = append(updates, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, update := range updates {
		if _, err := s.db.Exec(
			`UPDATE logs SET provider = ?, operation = ?, endpoint = ? WHERE path = ?`,
			update.provider,
			update.operation,
			update.endpoint,
			update.path,
		); err != nil {
			return err
		}
	}
	return nil
}

// UpsertLogWithGrouping indexes one cassette. The affected sessions' summary
// refresh mark is written in the same transaction (see derived_queue_store.go);
// the actual whole-session rebuild is batched off the write path.
func (s *Store) UpsertLogWithGrouping(path string, header recordfile.RecordHeader, grouping GroupingInfo) error {
	return s.upsertLogWithGrouping(path, header, grouping)
}

// UpsertLogWithGroupingAndTraceID indexes one cassette and returns the trace id
// it belongs to. The recorder uses the returned id to attach the credential audit
// and the parse job without a second lookup by request id: the index write just
// resolved or created exactly this id, and a lookup can come back empty (or
// stale) in the window between the two statements.
func (s *Store) UpsertLogWithGroupingAndTraceID(path string, header recordfile.RecordHeader, grouping GroupingInfo) (string, error) {
	return s.upsertLogWithGroupingTraceID(path, header, grouping)
}

// upsertLogWithGroupingTraceID indexes one cassette and returns the trace id it
// belongs to, so a caller that discovers a cassette the write path never saw can
// enqueue the parse job that the write path would have enqueued.
func (s *Store) upsertLogWithGroupingTraceID(path string, header recordfile.RecordHeader, grouping GroupingInfo) (string, error) {
	return s.upsertLogFromFile(path, path, header, grouping, nil)
}

// UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits indexes one cassette and
// records its credential-mask audit pending rows in the same database
// transaction. The recorder uses it so "the trace exists" and "this trace has
// mask audit rows to write" become visible together: a process that dies before
// the audit worker finishes leaves the pending rows behind for the next start.
func (s *Store) UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits(path string, header recordfile.RecordHeader, grouping GroupingInfo, records []CredentialMaskAuditRecord) (string, error) {
	return s.upsertLogFromFile(path, path, header, grouping, records)
}

// upsertLogFromFile indexes the cassette at filePath under indexPath. They
// differ only for a legacy or imported row that stored a path relative to the
// output directory: the walk finds the file by its absolute path, but updating
// the existing row must keep its original key instead of inserting a second
// row for the same cassette.
func (s *Store) upsertLogFromFile(filePath, indexPath string, header recordfile.RecordHeader, grouping GroupingInfo, pendingMaskAudits []CredentialMaskAuditRecord) (string, error) {
	s.notifyChange(ChangeTraffic)
	info, err := os.Stat(filePath)
	if err != nil {
		return "", err
	}

	traceID, err := s.lookupOrCreateTraceID(indexPath)
	if err != nil {
		return "", err
	}

	cachedTokens := 0
	if header.Usage.PromptTokenDetails != nil {
		cachedTokens = header.Usage.PromptTokenDetails.CachedTokens
	}
	if header.Meta.Provider == "" || header.Meta.Operation == "" || header.Meta.Endpoint == "" {
		semantics := llm.ClassifyPath(header.Meta.URL, "")
		if header.Meta.Provider == "" {
			header.Meta.Provider = semantics.Provider
		}
		if header.Meta.Operation == "" {
			header.Meta.Operation = semantics.Operation
		}
		if header.Meta.Endpoint == "" {
			header.Meta.Endpoint = semantics.Endpoint
		}
	}

	tx, owned, err := s.beginWriteTx()
	if err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if owned && !committed {
			_ = tx.Rollback()
		}
	}()
	var previousSessionID string
	if err := s.queryRowTx(tx, `SELECT session_id FROM logs WHERE path = ?`, indexPath).Scan(&previousSessionID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}

	_, err = s.execTx(tx, `
		INSERT INTO logs (
			path, trace_id, mod_time_ns, file_size, version, request_id, recorded_at, model, provider, operation, endpoint, url, method,
			status_code, duration_ms, ttft_ms, client_ip, content_length, error_text,
			prompt_tokens, completion_tokens, total_tokens, cached_tokens,
			req_header_len, req_body_len, res_header_len, res_body_len, is_stream,
			session_id, session_source, window_id, client_request_id,
			request_audit_id, response_id,
			exchange_id, exchange_kind, exchange_role, parent_exchange_id, sequence_index,
			selected_upstream_id, selected_upstream_base_url, selected_upstream_provider_preset,
			routing_policy, routing_score, routing_candidate_count, routing_failure_reason,
			route_target_id, channel_id, credential_id, sticky_status, sticky_previous_upstream_id,
			client_harness, client_harness_name, client_harness_version, client_harness_kind,
			client_harness_confidence, client_harness_tags_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			trace_id=CASE WHEN logs.trace_id = '' THEN excluded.trace_id ELSE logs.trace_id END,
			mod_time_ns=excluded.mod_time_ns,
			file_size=excluded.file_size,
			version=excluded.version,
			request_id=excluded.request_id,
			recorded_at=excluded.recorded_at,
			model=excluded.model,
			provider=excluded.provider,
			operation=excluded.operation,
			endpoint=excluded.endpoint,
			url=excluded.url,
			method=excluded.method,
			status_code=excluded.status_code,
			duration_ms=excluded.duration_ms,
			ttft_ms=excluded.ttft_ms,
			client_ip=excluded.client_ip,
			content_length=excluded.content_length,
			error_text=excluded.error_text,
			prompt_tokens=excluded.prompt_tokens,
			completion_tokens=excluded.completion_tokens,
			total_tokens=excluded.total_tokens,
			cached_tokens=excluded.cached_tokens,
			req_header_len=excluded.req_header_len,
			req_body_len=excluded.req_body_len,
			res_header_len=excluded.res_header_len,
			res_body_len=excluded.res_body_len,
			is_stream=excluded.is_stream,
			session_id=excluded.session_id,
			session_source=excluded.session_source,
			window_id=excluded.window_id,
			client_request_id=excluded.client_request_id,
			request_audit_id=excluded.request_audit_id,
			response_id=excluded.response_id,
			exchange_id=excluded.exchange_id,
			exchange_kind=excluded.exchange_kind,
			exchange_role=excluded.exchange_role,
			parent_exchange_id=excluded.parent_exchange_id,
			sequence_index=excluded.sequence_index,
			selected_upstream_id=excluded.selected_upstream_id,
			selected_upstream_base_url=excluded.selected_upstream_base_url,
			selected_upstream_provider_preset=excluded.selected_upstream_provider_preset,
			routing_policy=excluded.routing_policy,
			routing_score=excluded.routing_score,
			routing_candidate_count=excluded.routing_candidate_count,
			routing_failure_reason=excluded.routing_failure_reason,
			route_target_id=excluded.route_target_id,
			channel_id=excluded.channel_id,
			credential_id=excluded.credential_id,
			sticky_status=excluded.sticky_status,
			sticky_previous_upstream_id=excluded.sticky_previous_upstream_id,
			client_harness=excluded.client_harness,
			client_harness_name=excluded.client_harness_name,
			client_harness_version=excluded.client_harness_version,
			client_harness_kind=excluded.client_harness_kind,
			client_harness_confidence=excluded.client_harness_confidence,
			client_harness_tags_json=excluded.client_harness_tags_json
	`,
		sanitizeDBText(indexPath),
		sanitizeDBText(traceID),
		info.ModTime().UnixNano(),
		info.Size(),
		sanitizeDBText(header.Version),
		sanitizeDBText(header.Meta.RequestID),
		header.Meta.Time.UTC().Format(timeLayout),
		sanitizeDBText(header.Meta.Model),
		sanitizeDBText(header.Meta.Provider),
		sanitizeDBText(header.Meta.Operation),
		sanitizeDBText(header.Meta.Endpoint),
		sanitizeDBText(header.Meta.URL),
		sanitizeDBText(header.Meta.Method),
		header.Meta.StatusCode,
		header.Meta.DurationMs,
		header.Meta.TTFTMs,
		sanitizeDBText(header.Meta.ClientIP),
		header.Meta.ContentLength,
		sanitizeDBText(header.Meta.Error),
		header.Usage.PromptTokens,
		header.Usage.CompletionTokens,
		header.Usage.TotalTokens,
		cachedTokens,
		header.Layout.ReqHeaderLen,
		header.Layout.ReqBodyLen,
		header.Layout.ResHeaderLen,
		header.Layout.ResBodyLen,
		header.Layout.IsStream,
		sanitizeDBText(grouping.SessionID),
		sanitizeDBText(grouping.SessionSource),
		sanitizeDBText(grouping.WindowID),
		sanitizeDBText(grouping.ClientRequestID),
		sanitizeDBText(header.Meta.RequestAuditID),
		sanitizeDBText(header.Meta.ResponseID),
		sanitizeDBText(header.Meta.ExchangeID),
		sanitizeDBText(header.Meta.ExchangeKind),
		sanitizeDBText(header.Meta.ExchangeRole),
		sanitizeDBText(header.Meta.ParentExchangeID),
		header.Meta.SequenceIndex,
		sanitizeDBText(header.Meta.SelectedUpstreamID),
		sanitizeDBText(header.Meta.SelectedUpstreamBaseURL),
		sanitizeDBText(header.Meta.SelectedUpstreamProviderPreset),
		sanitizeDBText(header.Meta.RoutingPolicy),
		header.Meta.RoutingScore,
		header.Meta.RoutingCandidateCount,
		sanitizeDBText(header.Meta.RoutingFailureReason),
		sanitizeDBText(header.Meta.RouteTargetID),
		sanitizeDBText(header.Meta.ChannelID),
		sanitizeDBText(header.Meta.CredentialID),
		sanitizeDBText(header.Meta.StickyStatus),
		sanitizeDBText(header.Meta.StickyPreviousUpstreamID),
		sanitizeDBText(header.Meta.ClientHarness),
		sanitizeDBText(header.Meta.ClientHarnessName),
		sanitizeDBText(header.Meta.ClientHarnessVersion),
		sanitizeDBText(header.Meta.ClientHarnessKind),
		sanitizeDBText(header.Meta.ClientHarnessConfidence),
		harnessTagsJSON(header.Meta.ClientHarnessTags),
	)

	if err != nil {
		return "", err
	}
	// The pending refresh mark is part of the same transaction as the log row:
	// a crash after this commit still has the dirty session on disk.
	marked, err := s.markDerivedPendingTx(tx, derivedKindSessionSummaries, []string{previousSessionID, grouping.SessionID})
	if err != nil {
		return "", err
	}
	savedEvents, err := s.upsertSystemEventsForLogTx(tx, traceID, header, grouping)
	if err != nil {
		return "", err
	}
	if err := s.insertMaskAuditPendingTx(tx, traceID, header.Meta.Time, pendingMaskAudits); err != nil {
		return "", err
	}
	if owned {
		if err := tx.Commit(); err != nil {
			return "", err
		}
		committed = true
	}
	s.invalidateStatsCache()
	if owned {
		s.afterDerivedPendingCommitted(marked)
	}
	for _, event := range savedEvents {
		s.notifySystemEventChanged(event)
	}
	return traceID, nil
}

// upsertLogWithGrouping indexes one cassette and discards the trace id.
func (s *Store) upsertLogWithGrouping(path string, header recordfile.RecordHeader, grouping GroupingInfo) error {
	_, err := s.upsertLogWithGroupingTraceID(path, header, grouping)
	return err
}

func (s *Store) UpdateLogUsage(traceID string, usage recordfile.UsageInfo) error {
	s.notifyChange(ChangeTraffic)
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return errors.New("update log usage: trace id is required")
	}
	cachedTokens := 0
	if usage.PromptTokenDetails != nil {
		cachedTokens = usage.PromptTokenDetails.CachedTokens
	}
	tx, owned, err := s.beginWriteTx()
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if owned && !committed {
			_ = tx.Rollback()
		}
	}()
	if _, err := s.execTx(tx, `
		UPDATE logs
		SET prompt_tokens = ?, completion_tokens = ?, total_tokens = ?, cached_tokens = ?
		WHERE trace_id = ?
	`, usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, cachedTokens, traceID); err != nil {
		return err
	}
	var sessionID string
	if err := s.queryRowTx(tx, `SELECT session_id FROM logs WHERE trace_id = ? LIMIT 1`, traceID).Scan(&sessionID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	marked, err := s.markDerivedPendingTx(tx, derivedKindSessionSummaries, []string{sessionID})
	if err != nil {
		return err
	}
	if owned {
		if err := tx.Commit(); err != nil {
			return err
		}
		committed = true
	}
	if owned {
		s.afterDerivedPendingCommitted(marked)
	}
	return nil
}

func (s *Store) Sync() error {
	return s.syncVault(syncVaultFilter{})
}

// syncVaultFilter narrows one recovery walk. The zero value keeps the full
// walk serve relies on; the manual reconcile uses it so an applied pass and
// its report cover the same cassettes.
type syncVaultFilter struct {
	skipDir         func(path string, info os.FileInfo) bool
	includeCassette func(path string, info os.FileInfo) bool
}

func (s *Store) syncVault(filter syncVaultFilter) error {
	s.shared.syncMu.Lock()
	defer s.shared.syncMu.Unlock()

	freshness, err := s.loadFreshness()
	if err != nil {
		return err
	}

	// Sync is the recovery path: it is the only thing that indexes a cassette the
	// write path did not finish, whether because the process was down when the
	// file appeared or because the store was unavailable when the proxy tried to
	// record it. It is therefore also the only place that can notice a trace that
	// is indexed but was never queued for parsing, which is what leaves a trace
	// showing as "unparsed" forever in the Monitor.
	//
	// Both counters are reported rather than acted on beyond that: a fragment
	// cannot be repaired (see cassetteIsFragment) and deleting it would destroy
	// the only copy of the exchange, so it is the operator's call.
	var enqueued int
	var fragments []string

	walkErr := filepath.Walk(s.outputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if filter.skipDir != nil && filter.skipDir(path, info) {
				return filepath.SkipDir
			}
			return nil
		}
		if path == s.dbPath || strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			return nil
		}
		if !strings.HasSuffix(info.Name(), ".http") {
			return nil
		}
		if filter.includeCassette != nil && !filter.includeCassette(path, info) {
			return nil
		}

		indexPath := path
		if record, ok := freshness[path]; ok {
			indexPath = record.indexPath
			if record.modTimeNs == info.ModTime().UnixNano() && record.fileSize == info.Size() {
				return nil
			}
		}

		inputs, err := readCassetteIndexInputs(path)
		if err != nil {
			if cassetteIsFragment(path, err) {
				fragments = append(fragments, path)
				return nil
			}
			return fmt.Errorf("index %s: %w", path, err)
		}

		traceID, err := s.upsertLogFromFile(path, indexPath, inputs.Parsed.Header, inputs.Grouping, nil)
		if err != nil {
			return err
		}
		// Best effort: a parse job that cannot be queued must not stop the walk,
		// because the index row is the part every list and filter depends on. The
		// next pass retries, since a failed enqueue leaves the file no fresher.
		if err := s.EnqueueParseJob(traceID); err != nil {
			slog.Warn("Trace parse job enqueue failed during sync", "path", path, "trace_id", traceID, "error", err)
		} else {
			enqueued++
		}
		return nil
	})
	// The index rows written before a walk failure are already committed, so the
	// deferred derived refreshes run either way; a derived-table failure is
	// reported and never masks the walk error.
	s.flushDerivedRefresh()
	if enqueued > 0 {
		slog.Info("Trace index sync queued parse jobs for newly indexed cassettes", "count", enqueued)
	}
	if len(fragments) > 0 {
		sample := fragments
		if len(sample) > 5 {
			sample = sample[:5]
		}
		slog.Warn("Cassette files are incomplete and were skipped",
			"count", len(fragments),
			"sample", sample,
			"reason", "a recording is written record-first and only becomes readable once its prelude is prepended; a file that still starts with the HTTP request line lost its metadata when the process was killed mid-recording")
	}
	return walkErr
}

type freshnessRecord struct {
	modTimeNs int64
	fileSize  int64
	indexPath string
}

func (s *Store) loadFreshness() (map[string]freshnessRecord, error) {
	rows, err := s.db.Query(`SELECT path, mod_time_ns, file_size FROM logs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	freshness := map[string]freshnessRecord{}
	for rows.Next() {
		var (
			path      string
			modTimeNs int64
			fileSize  int64
		)
		if err := rows.Scan(&path, &modTimeNs, &fileSize); err != nil {
			return nil, err
		}
		freshness[path] = freshnessRecord{modTimeNs: modTimeNs, fileSize: fileSize, indexPath: path}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A legacy or imported row may store its path relative to the output
	// directory. The walk sees the absolute path, so alias the row there too;
	// otherwise an applied reconcile (and the regular Sync) would insert a
	// second row for the same cassette. Exact paths win over aliases.
	aliases := map[string]freshnessRecord{}
	for path, record := range freshness {
		resolved := s.resolveCassettePath(path)
		if resolved == path {
			continue
		}
		if _, exists := freshness[resolved]; exists {
			continue
		}
		if _, exists := aliases[resolved]; !exists {
			aliases[resolved] = record
		}
	}
	for path, record := range aliases {
		freshness[path] = record
	}
	return freshness, nil
}

// httpRequestMethodPrefixes are the request lines a cassette that was written before
// its prelude can start with. Such a file is an in-progress recording, not a corrupt
// one, so indexers skip it instead of failing the walk.
var httpRequestMethodPrefixes = [][]byte{
	[]byte("GET "),
	[]byte("POST "),
	[]byte("PUT "),
	[]byte("PATCH "),
	[]byte("DELETE "),
	[]byte("HEAD "),
	[]byte("OPTIONS "),
}

// maxRequestHeaderBlock bounds the request header block a reader will allocate from
// the file's own metadata. A real header block is a few hundred bytes; the bound stops
// a corrupt ReqHeaderLen claiming an arbitrary size.
const maxRequestHeaderBlock = 1 << 20

// cassetteIndexInputs is what indexing one cassette needs from it: the prelude and the
// grouping identifiers derived from the request header block.
type cassetteIndexInputs struct {
	Parsed   *recordfile.ParsedPrelude
	Grouping GroupingInfo
}

// readCassetteIndexInputs reads the prelude of the cassette at path and the request
// header block the grouping identifiers come from, without reading the record.
//
// Both index entry points used to read the whole file for this. A cassette is as large
// as the response body it holds, so on a corpus of recordings that made indexing cost
// grow with the bytes stored rather than with the number of traces.
//
// Grouping deliberately comes from the request header block alone, which is what the
// recorder uses when it indexes a recording as it finalises it. Deriving it from the
// whole request instead made the result depend on which path indexed the row, because
// the header parser keeps scanning past the blank line and will read a body line as a
// header if it looks like one.
func readCassetteIndexInputs(path string) (cassetteIndexInputs, error) {
	parsed, err := recordfile.ReadPreludeFile(path)
	if err != nil {
		return cassetteIndexInputs{}, err
	}

	headerLen := parsed.Header.Layout.ReqHeaderLen
	if headerLen <= 0 {
		return cassetteIndexInputs{Parsed: parsed}, nil
	}
	if headerLen > maxRequestHeaderBlock {
		headerLen = maxRequestHeaderBlock
	}

	f, err := os.Open(path)
	if err != nil {
		return cassetteIndexInputs{}, err
	}
	defer f.Close()
	if _, err := f.Seek(parsed.PayloadOffset, io.SeekStart); err != nil {
		return cassetteIndexInputs{}, err
	}

	// A record that is cut short is indexed from the bytes that are there, which is
	// what extracting a section and clamping it to the file length used to do.
	header := make([]byte, headerLen)
	n, readErr := io.ReadFull(f, header)
	if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
		return cassetteIndexInputs{}, readErr
	}

	grouping, err := ExtractGroupingInfoFromRequestHeaders(header[:n])
	if err != nil {
		return cassetteIndexInputs{}, err
	}
	return cassetteIndexInputs{Parsed: parsed, Grouping: grouping}, nil
}

// cassetteIsFragment reports whether a cassette that failed to parse is a fragment an
// indexer skips rather than an error: a blank file, a bare HTTP record whose prelude has
// not been written yet, or a prelude recordfile has already classified as unusable. It
// reads a bounded prefix for that decision rather than the whole file.
func cassetteIsFragment(path string, cause error) bool {
	if cause == nil {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	head := make([]byte, 1024)
	n, _ := f.Read(head)
	if n <= 0 {
		return true
	}
	trimmed := bytes.TrimSpace(head[:n])
	if len(trimmed) == 0 {
		return true
	}

	if errors.Is(cause, recordfile.ErrUnusablePrelude) {
		return true
	}

	for _, method := range httpRequestMethodPrefixes {
		if bytes.HasPrefix(trimmed, method) {
			return true
		}
	}
	return false
}

func (s *Store) Reset() error {
	_, err := s.client.TraceLog.Delete().Exec(context.Background())
	return err
}

func (s *Store) Rebuild() (int, error) {
	if err := s.Reset(); err != nil {
		return 0, err
	}
	if err := s.Sync(); err != nil {
		return 0, err
	}

	count, err := s.client.TraceLog.Query().Count(context.Background())
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (s *Store) lookupOrCreateTraceID(path string) (string, error) {
	traceID, err := s.client.TraceLog.Query().
		Where(tracelog.IDEQ(path)).
		Select(tracelog.FieldTraceID).
		String(context.Background())
	switch {
	case err == nil && traceID != "":
		return traceID, nil
	case err == nil:
		return uuid.NewString(), nil
	case dao.IsNotFound(err):
		return uuid.NewString(), nil
	default:
		return "", err
	}
}

// harnessTagsJSON renders the detected client-harness tags for storage. A trace
// with no classification stores "[]" rather than an empty string, so the column
// is always decodable as a JSON list and a nil and an empty list are one fact.
// json.Marshal cannot fail for a []string; the fallback keeps the write path
// total rather than losing the whole trace over a metadata detail.
func harnessTagsJSON(tags []string) string {
	if len(tags) == 0 {
		return "[]"
	}
	data, err := json.Marshal(tags)
	if err != nil {
		return "[]"
	}
	return sanitizeDBText(string(data))
}

func (s *Store) backfillGrouping() error {
	rows, err := s.db.Query(`SELECT path FROM logs WHERE session_source = '' OR session_source = 'none'`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return err
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, path := range paths {
		inputs, err := readCassetteIndexInputs(path)
		if err != nil {
			if os.IsNotExist(err) || cassetteIsFragment(path, err) {
				continue
			}
			return err
		}
		grouping := inputs.Grouping
		if _, err := s.db.Exec(
			`UPDATE logs SET session_id = ?, session_source = ?, window_id = ?, client_request_id = ? WHERE path = ?`,
			grouping.SessionID,
			grouping.SessionSource,
			grouping.WindowID,
			grouping.ClientRequestID,
			path,
		); err != nil {
			return err
		}
	}
	return nil
}
