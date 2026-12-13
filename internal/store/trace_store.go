// Trace and log aggregates live here: indexing one cassette, the trace list and
// stats reads, request-id lookups and child exchanges. Moved verbatim from
// store.go (Task 1.35); SQL and signatures are unchanged.

package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	entsql "entgo.io/ent/dialect/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/predicate"
	"github.com/kingfs/Trajecta/ent/dao/tracelog"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"io"
	"log/slog"
	"math"
	"net/textproto"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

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
	s.notifyChange(ChangeTraffic)
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}

	traceID, err := s.lookupOrCreateTraceID(path)
	if err != nil {
		return "", err
	}
	previousSessionID := s.sessionIDForPath(path)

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

	_, err = s.db.Exec(`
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
		sanitizeDBText(path),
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
	s.invalidateStatsCache()
	s.markSessionSummariesRefresh(previousSessionID, grouping.SessionID)
	if err := s.upsertSystemEventsForLog(traceID, header, grouping); err != nil {
		return "", err
	}
	s.notifyChangeResource(ChangeTraffic, "trace", traceID)
	return traceID, nil
}

// upsertLogWithGrouping indexes one cassette and discards the trace id.
func (s *Store) upsertLogWithGrouping(path string, header recordfile.RecordHeader, grouping GroupingInfo) error {
	_, err := s.upsertLogWithGroupingTraceID(path, header, grouping)
	return err
}

func (s *Store) UpdateLogUsage(traceID string, usage recordfile.UsageInfo) error {
	s.notifyChangeResource(ChangeTraffic, "trace", traceID)
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return errors.New("update log usage: trace id is required")
	}
	cachedTokens := 0
	if usage.PromptTokenDetails != nil {
		cachedTokens = usage.PromptTokenDetails.CachedTokens
	}
	_, err := s.db.Exec(`
		UPDATE logs
		SET prompt_tokens = ?, completion_tokens = ?, total_tokens = ?, cached_tokens = ?
		WHERE trace_id = ?
	`, usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, cachedTokens, traceID)
	if err != nil {
		return err
	}
	s.markDerivedRefreshForTrace(traceID)
	return nil
}

// derivedQueueLimit bounds how many paths, traces and sessions one process
// keeps deferred before it applies them. A long-running writer must not grow the
// queue without bound, and a smaller bound also keeps the staleness window short.
const derivedQueueLimit = 256

func (shared *storeShared) derivedQueueLimitLocked() int {
	if shared.derivedLimit > 0 {
		return shared.derivedLimit
	}
	return derivedQueueLimit
}

// markSessionSummariesRefresh defers the derived-table work for one indexed
// recording. The session summary is rebuilt from a whole session and is a read
// model: doing that work inside the recording path cost about as much as the rest
// of the write (measured on the SQLite harness) and it repeated the whole-session
// aggregate once per request of that session. The work is applied by
// flushDerivedRefresh, which every reader calls first.
//
// The recording's path used to be queued here too, for the Overview's hourly
// bucket aggregate. The Overview reads the log rows directly instead, so the
// aggregate is gone and only the session remains.
func (s *Store) markSessionSummariesRefresh(sessionIDs ...string) {
	if s == nil || s.shared == nil {
		return
	}
	shared := s.shared
	shared.derivedMu.Lock()
	ensureDerivedQueuesLocked(shared)
	for _, sessionID := range sessionIDs {
		if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
			shared.derivedSessions[sessionID] = struct{}{}
		}
	}
	over := shared.derivedQueueSizeLocked() >= shared.derivedQueueLimitLocked()
	shared.derivedMu.Unlock()
	s.signalDerivedRefresh()
	if over {
		s.flushDerivedRefresh()
	}
}

// markDerivedRefreshForTrace defers the derived-table work for a trace whose
// metric columns changed. Resolving the trace to its session is part of the
// flush, so an update does not pay an extra point query per call.
func (s *Store) markDerivedRefreshForTrace(traceID string) {
	if s == nil || s.shared == nil {
		return
	}
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return
	}
	shared := s.shared
	shared.derivedMu.Lock()
	ensureDerivedQueuesLocked(shared)
	shared.derivedTraces[traceID] = struct{}{}
	over := shared.derivedQueueSizeLocked() >= shared.derivedQueueLimitLocked()
	shared.derivedMu.Unlock()
	s.signalDerivedRefresh()
	if over {
		s.flushDerivedRefresh()
	}
}

func ensureDerivedQueuesLocked(shared *storeShared) {
	if shared.derivedTraces == nil {
		shared.derivedTraces = map[string]struct{}{}
	}
	if shared.derivedSessions == nil {
		shared.derivedSessions = map[string]struct{}{}
	}
}

func (shared *storeShared) derivedQueueSizeLocked() int {
	return len(shared.derivedTraces) + len(shared.derivedSessions)
}

// FlushDerivedRefresh applies every deferred derived-table refresh now. Every
// reader of the derived tables already does this before it answers; the entry
// point exists for callers that want the write side settled without reading, such
// as a shutdown path or a tool that reports on the derived tables.
func (s *Store) FlushDerivedRefresh() {
	s.flushDerivedRefresh()
}

// flushDerivedRefresh applies every deferred derived-table refresh, best-effort:
// the index rows are already committed, so a failure is reported and never
// returned, exactly like the per-file refresh it replaces. A failed refresh is
// requeued, and whoever flushes next applies it; with the background flusher
// running (see StartDerivedRefresh) that is the next tick, which is why the
// retry no longer depends on a read arriving.
func (s *Store) flushDerivedRefresh() {
	if s == nil || s.shared == nil || s.db == nil {
		return
	}
	if s.TransactionScoped() {
		// A transaction-scoped view shares the queue but not the transaction:
		// applying the work here would join somebody else's transaction.
		return
	}
	shared := s.shared
	// One flush at a time, and the lock is taken before the queue is read: a
	// reader that arrives while a flush is running waits for it and then finds an
	// empty queue, so the barrier really is complete. It also keeps two rebuilds
	// of the same session from committing out of order.
	shared.derivedFlushMu.Lock()
	defer shared.derivedFlushMu.Unlock()

	shared.derivedMu.Lock()
	traces := sortedKeys(shared.derivedTraces)
	sessions := sortedKeys(shared.derivedSessions)
	shared.derivedTraces = map[string]struct{}{}
	shared.derivedSessions = map[string]struct{}{}
	shared.derivedMu.Unlock()
	if len(traces) == 0 && len(sessions) == 0 {
		return
	}

	if len(traces) > 0 {
		resolvedSessions, err := s.resolveDeferredTraceRefs(traces)
		if err != nil {
			// The traces could not be resolved to sessions, so their refresh is still
			// owed: put them back rather than dropping them.
			fmt.Fprintf(os.Stderr, "trajecta: resolve deferred derived refresh failed: %v\n", err)
			s.requeueDerivedTraces(traces)
		} else {
			sessions = dedupeNonEmptyStrings(append(sessions, resolvedSessions...))
		}
	}
	if failed := s.refreshSessionSummariesBestEffort(sessions...); len(failed) > 0 {
		s.requeueDerivedSessions(failed)
	}
}

// requeueDerived* put work back on the deferred queue after a failed refresh. The work is
// keyed by path/session in a set, so a concurrent writer that already re-queued the same
// entry costs nothing, and the next flush (a reader, or a write that crosses the queue limit)
// retries it. Losing the entry instead would leave the derived table permanently wrong,
// because the queue is the only record that the aggregate is owed an update.
func (s *Store) requeueDerivedTraces(traceIDs []string) {
	s.requeueDerived(func(shared *storeShared) {
		ensureDerivedQueuesLocked(shared)
		for _, traceID := range traceIDs {
			if traceID = strings.TrimSpace(traceID); traceID != "" {
				shared.derivedTraces[traceID] = struct{}{}
			}
		}
	})
}

func (s *Store) requeueDerivedSessions(sessionIDs []string) {
	s.requeueDerived(func(shared *storeShared) {
		ensureDerivedQueuesLocked(shared)
		for _, sessionID := range sessionIDs {
			if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
				shared.derivedSessions[sessionID] = struct{}{}
			}
		}
	})
}

func (s *Store) requeueDerived(apply func(shared *storeShared)) {
	if s == nil || s.shared == nil {
		return
	}
	// A transaction-scoped view shares the queue, and the queue is process state rather than
	// transaction state, so requeueing through such a view is safe.
	shared := s.shared
	shared.derivedMu.Lock()
	apply(shared)
	shared.derivedMu.Unlock()
}

func (s *Store) resolveDeferredTraceRefs(traceIDs []string) ([]string, error) {
	sessions := make([]string, 0, len(traceIDs))
	for _, chunk := range chunkStrings(traceIDs, storeSQLParamChunk) {
		rows, err := s.db.Query(`
			SELECT path, session_id
			FROM logs
			WHERE trace_id IN (`+placeholders(len(chunk))+`)
		`, stringArgs(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var path, sessionID string
			if err := rows.Scan(&path, &sessionID); err != nil {
				rows.Close()
				return nil, err
			}
			_ = path
			sessions = append(sessions, sessionID)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return sessions, nil
}

func dedupeNonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func chunkStrings(values []string, size int) [][]string {
	if size <= 0 || len(values) == 0 {
		return nil
	}
	out := make([][]string, 0, (len(values)+size-1)/size)
	for start := 0; start < len(values); start += size {
		end := start + size
		if end > len(values) {
			end = len(values)
		}
		out = append(out, values[start:end])
	}
	return out
}

func stringArgs(values []string) []any {
	args := make([]any, 0, len(values))
	for _, value := range values {
		args = append(args, value)
	}
	return args
}

const timeLayout = "2006-01-02T15:04:05.999999999Z07:00"

func (s *Store) Sync() error {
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
			return nil
		}
		if path == s.dbPath || strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			return nil
		}
		if !strings.HasSuffix(info.Name(), ".http") {
			return nil
		}

		if record, ok := freshness[path]; ok && record.modTimeNs == info.ModTime().UnixNano() && record.fileSize == info.Size() {
			return nil
		}

		inputs, err := readCassetteIndexInputs(path)
		if err != nil {
			if cassetteIsFragment(path, err) {
				fragments = append(fragments, path)
				return nil
			}
			return fmt.Errorf("index %s: %w", path, err)
		}

		traceID, err := s.upsertLogWithGroupingTraceID(path, inputs.Parsed.Header, inputs.Grouping)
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
		freshness[path] = freshnessRecord{modTimeNs: modTimeNs, fileSize: fileSize}
	}
	return freshness, rows.Err()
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

func (s *Store) ListPage(page int, pageSize int, filter ListFilter) (ListPageResult, error) {
	return s.listPage(page, pageSize, filter, true)
}

func (s *Store) ListRoutingPage(page int, pageSize int, filter ListFilter) (ListPageResult, error) {
	return s.listPage(page, pageSize, filter, false)
}

func (s *Store) listPage(page int, pageSize int, filter ListFilter, clientVisibleOnly bool) (ListPageResult, error) {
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
	total, err := s.client.TraceLog.Query().Where(predicates...).Count(ctx)
	if err != nil {
		return ListPageResult{}, err
	}

	offset := (page - 1) * pageSize
	rows, err := s.client.TraceLog.Query().
		Where(predicates...).
		Order(tracelog.ByRecordedAt(entsql.OrderDesc())).
		Limit(pageSize).
		Offset(offset).
		All(ctx)
	if err != nil {
		return ListPageResult{}, err
	}

	result := ListPageResult{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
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

func modelCatalogRecordFromEnt(row *dao.ModelCatalog) ModelCatalogRecord {
	record := ModelCatalogRecord{
		Model:       row.ID,
		DisplayName: row.DisplayName,
		Family:      row.Family,
		Vendor:      row.Vendor,
		Description: row.Description,
		TagsJSON:    row.TagsJSON,
		FirstSeenAt: row.FirstSeenAt,
		LastSeenAt:  row.LastSeenAt,
	}
	if row.LastUsedAt != nil {
		record.LastUsedAt = *row.LastUsedAt
	}
	return record
}

func defaultJSON(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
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

func timeParse(v string) (time.Time, error) {
	for _, layout := range []string{
		timeLayout,
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05 -0700 MST",
	} {
		if parsed, err := time.Parse(layout, v); err == nil {
			return parsed, nil
		}
	}
	return time.Parse(timeLayout, v)
}

func timeParseValue(v any) (time.Time, error) {
	switch value := v.(type) {
	case time.Time:
		return value, nil
	case sql.NullTime:
		if !value.Valid {
			return time.Time{}, nil
		}
		return value.Time, nil
	case sql.NullString:
		if !value.Valid || strings.TrimSpace(value.String) == "" {
			return time.Time{}, nil
		}
		return timeParse(value.String)
	case string:
		return timeParse(value)
	case []byte:
		return timeParse(string(value))
	case nil:
		return time.Time{}, nil
	default:
		return timeParse(fmt.Sprint(value))
	}
}

func timeParseNullableValue(v any) (time.Time, error) {
	switch value := v.(type) {
	case nil:
		return time.Time{}, nil
	case sql.NullTime:
		if !value.Valid {
			return time.Time{}, nil
		}
		return value.Time, nil
	case sql.NullString:
		if !value.Valid || strings.TrimSpace(value.String) == "" {
			return time.Time{}, nil
		}
		return timeParse(value.String)
	case string:
		if strings.TrimSpace(value) == "" {
			return time.Time{}, nil
		}
		return timeParse(value)
	case []byte:
		if strings.TrimSpace(string(value)) == "" {
			return time.Time{}, nil
		}
		return timeParse(string(value))
	default:
		return timeParseValue(v)
	}
}

func nullableTime(v time.Time) any {
	if v.IsZero() {
		return nil
	}
	return v
}

func boolValue(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case int:
		return value != 0
	case int64:
		return value != 0
	case int32:
		return value != 0
	case []byte:
		return boolValue(string(value))
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "t", "true", "yes":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// ExtractGroupingInfoFromRequestHeaders derives the grouping identifiers from the
// raw request header block alone - the bytes the request line and headers occupy,
// ending at the blank line before the body. The recorder uses it while finalising a
// cassette so it never has to hold a whole recording in memory to compute them.

func ExtractGroupingInfoFromRequestHeaders(headers []byte) (GroupingInfo, error) {
	if len(headers) == 0 {
		return GroupingInfo{}, nil
	}
	return extractGroupingInfoFromRequest(headers)
}

// sanitizeDBText drops bytes that Postgres rejects in a text column. A cassette
// is a byte-for-byte copy of what the upstream and the client exchanged, so a
// recorded header value can contain a NUL byte (0x00) or invalid UTF-8; storing
// it verbatim fails the whole statement, and one such recording must not abort
// the entire index sync. NUL has no valid use in text, and invalid sequences
// carry no information that survives the database, so both are removed.
func sanitizeDBText(value string) string {
	if utf8.ValidString(value) && !strings.ContainsRune(value, 0) {
		return value
	}
	return strings.ToValidUTF8(strings.ReplaceAll(value, "\x00", ""), "")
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

// extractGroupingInfoFromRequest sanitizes the grouping identifiers it derives
// from request headers: they are stored as text and are used as grouping keys.
func extractGroupingInfoFromRequest(reqFull []byte) (GroupingInfo, error) {
	info, err := extractGroupingInfoFromRequestRaw(reqFull)
	if err != nil {
		return info, err
	}
	info.SessionID = sanitizeDBText(info.SessionID)
	info.SessionSource = sanitizeDBText(info.SessionSource)
	info.WindowID = sanitizeDBText(info.WindowID)
	info.ClientRequestID = sanitizeDBText(info.ClientRequestID)
	return info, nil
}

func extractGroupingInfoFromRequestRaw(reqFull []byte) (GroupingInfo, error) {
	headers := parseRawRequestHeaders(reqFull)
	info := GroupingInfo{
		WindowID:        strings.TrimSpace(headers.Get("X-Codex-Window-Id")),
		ClientRequestID: strings.TrimSpace(headers.Get("X-Client-Request-Id")),
	}
	if sessionID := firstHeaderValue(headers, "Session-Id", "Session_id"); sessionID != "" {
		info.SessionID = sessionID
		info.SessionSource = "header.session_id"
		return info, nil
	}

	if sessionID := strings.TrimSpace(headers.Get("X-Claude-Code-Session-Id")); sessionID != "" {
		info.SessionID = sessionID
		info.SessionSource = "header.x_claude_code_session_id"
		return info, nil
	}

	if rawMetadata := strings.TrimSpace(headers.Get("X-Codex-Turn-Metadata")); rawMetadata != "" {
		var metadata struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal([]byte(rawMetadata), &metadata); err == nil && strings.TrimSpace(metadata.SessionID) != "" {
			info.SessionID = strings.TrimSpace(metadata.SessionID)
			info.SessionSource = "header.x_codex_turn_metadata.session_id"
			return info, nil
		}
	}

	if info.WindowID != "" {
		info.SessionID = normalizeWindowSessionID(info.WindowID)
		if info.SessionID != "" {
			info.SessionSource = "header.x_codex_window_id"
			return info, nil
		}
	}

	info.SessionSource = "none"
	return info, nil
}

func parseRawRequestHeaders(reqFull []byte) textproto.MIMEHeader {
	headers := make(textproto.MIMEHeader)
	lines := strings.Split(string(reqFull), "\r\n")
	for idx, line := range lines {
		if idx == 0 || line == "" {
			continue
		}
		name, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		headers.Add(textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(name)), strings.TrimSpace(value))
	}
	return headers
}

func firstHeaderValue(headers textproto.MIMEHeader, names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(headers.Get(name)); value != "" {
			return value
		}
	}
	return ""
}

func splitProviders(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	seen := map[string]struct{}{}
	var providers []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, ok := seen[part]; ok {
			continue
		}
		seen[part] = struct{}{}
		providers = append(providers, part)
	}
	sort.Strings(providers)
	return providers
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

func andSQL(left string, right string) string {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	switch {
	case left == "":
		return right
	case right == "":
		return left
	default:
		return "(" + left + ") AND (" + right + ")"
	}
}

func placeholders(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimRight(strings.Repeat("?,", count), ",")
}

// claimRowLockSQL is the locking clause of a task claim's row-selecting subquery.
// Postgres takes the selected rows with FOR UPDATE SKIP LOCKED, which is what
// makes two claimers pick disjoint jobs; SQLite has no row locks, so its claim
// relies on the database write lock and the status predicate in the outer UPDATE.
func (s *Store) claimRowLockSQL() string {
	if s != nil && s.driver == "postgres" {
		return "\n\t\t\tFOR UPDATE SKIP LOCKED"
	}
	return ""
}

func scanCountItems(rows *sql.Rows) ([]CountItem, error) {
	var out []CountItem
	for rows.Next() {
		var item CountItem
		if err := rows.Scan(&item.Label, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func textPreview(text string, limit int) string {
	text = sqlSafeText(text)
	if limit <= 0 || len(text) <= limit {
		return text
	}
	cut := 0
	for idx := range text {
		if idx > limit {
			break
		}
		cut = idx
	}
	if cut == 0 {
		return ""
	}
	return text[:cut]
}

// sqlSafeText makes a value storable in a Postgres text column.
//
// Invalid UTF-8 is replaced with U+FFFD, and so is a NUL byte, because Postgres
// refuses to store one at all: `INSERT ... VALUES (E'a\000b')` fails with
// `invalid byte sequence for encoding "UTF8": 0x00`. A request body or an
// upstream error body can carry a NUL, and the values derived from them - the
// model, the error text, a semantic node's text - then failed the insert that
// records the trace, so the trace was lost rather than stored with one odd
// character.
func sqlSafeText(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	if strings.IndexByte(text, 0) < 0 {
		return text
	}
	return strings.ReplaceAll(text, "\x00", "\uFFFD")
}

// sqlSafeBytes makes a JSON document storable in a Postgres jsonb column.
//
// A raw NUL is replaced first, then the JSON escape json.Marshal emits for one:
// Postgres rejects that too (`unsupported Unicode escape sequence: \u0000 cannot
// be converted to text`), and replacing only the raw byte missed every NUL that
// reached a jsonb column, because encoding a Go string turns it into `\u0000`
// before the store ever sees the bytes. A literal backslash is escaped as `\\`,
// so a `u0000` is a NUL escape only when the run of backslashes before it is
// odd; an even run means the text after it is literal.
func sqlSafeBytes(data []byte) []byte {
	if len(data) == 0 {
		return data
	}
	data = []byte(sqlSafeText(string(data)))
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		if data[i] != '\\' {
			out = append(out, data[i])
			i++
			continue
		}
		run := 0
		for i+run < len(data) && data[i+run] == '\\' {
			run++
		}
		if run%2 == 1 && i+run+5 <= len(data) && string(data[i+run:i+run+5]) == "u0000" {
			out = append(out, data[i:i+run]...)
			out = append(out, "uFFFD"...)
			i += run + 5
			continue
		}
		out = append(out, data[i:i+run]...)
		i += run
	}
	return out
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

func isAnalysisRunFailure(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "completed", "success":
		return false
	default:
		return true
	}
}

func classifySystemTransportError(errorText string, statusCode int) string {
	text := strings.ToLower(strings.TrimSpace(errorText))
	switch {
	case strings.Contains(text, "broken pipe") || strings.Contains(text, "client disconnected") || strings.Contains(text, "connection reset by peer"):
		return "client_disconnect"
	case strings.Contains(text, "timeout") || strings.Contains(text, "timed out") || strings.Contains(text, "deadline exceeded"):
		return "timeout"
	case strings.Contains(text, "goaway"):
		return "http2_goaway"
	case statusCode >= 500:
		return "upstream_5xx"
	default:
		return "transport_error"
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	value = strings.ReplaceAll(value, `_`, `\_`)
	return value
}

func normalizePage(page int, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	return page, pageSize
}

func totalPages(total int, pageSize int) int {
	if total <= 0 || pageSize <= 0 {
		return 0
	}
	return int(math.Ceil(float64(total) / float64(pageSize)))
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
