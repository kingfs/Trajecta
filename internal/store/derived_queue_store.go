// Durable deferred derived-table refresh queue.
//
// session_summaries and session_projects are whole-session read models: rebuilding
// one costs at least as much as the write that changed it, and a burst of writes
// to the same session only needs one rebuild. The pending mark is therefore a row
// in derived_refresh_pending, written in the same transaction as the log index or
// the observation/project fact that dirtied the session. A crash after the
// business commit leaves the mark behind; the next background worker or
// synchronous reader finds it and rebuilds the read model.
//
// The rows are keyed by (kind, target_key) where target_key is the session id, so
// repeated writes to one session collapse into one mark (with an incremented
// revision). A batch is grouped by session before rebuilding, so one session is
// rebuilt at most once per batch even when both kinds are pending. Locks and
// serialization are process-local on purpose: single-instance is the supported
// deployment, and the row lock only orders a rebuild against a concurrent writer
// of the same session's facts (no cross-instance claim/lease).

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	derivedKindSessionSummaries = "session_summaries"
	derivedKindSessionProjects  = "session_projects"
)

// derivedQueueLimit bounds both one background batch and how many committed
// marks may accumulate before a writer drains synchronously. A batch limit keeps
// memory bounded and the staleness window short; the table itself deduplicates
// by (kind, target_key), so growth is bounded by active sessions.
const derivedQueueLimit = 256

const (
	derivedRetryBaseDelay = 250 * time.Millisecond
	derivedRetryMaxDelay  = 30 * time.Second
)

func (shared *storeShared) derivedBatchLimit() int {
	shared.derivedMu.Lock()
	defer shared.derivedMu.Unlock()
	if shared.derivedLimit > 0 {
		return shared.derivedLimit
	}
	return derivedQueueLimit
}

func (shared *storeShared) derivedRetryDelay(attempts int64) time.Duration {
	shared.derivedMu.Lock()
	base := shared.derivedRetryBase
	shared.derivedMu.Unlock()
	if base <= 0 {
		base = derivedRetryBaseDelay
	}
	if attempts < 1 {
		attempts = 1
	}
	delay := base
	for i := int64(1); i < attempts && delay < derivedRetryMaxDelay; i++ {
		delay *= 2
		if delay > derivedRetryMaxDelay {
			delay = derivedRetryMaxDelay
			break
		}
	}
	if delay > derivedRetryMaxDelay {
		delay = derivedRetryMaxDelay
	}
	return delay
}

// derivedPendingRow is one durable refresh mark.
type derivedPendingRow struct {
	Kind          string
	Key           string
	Revision      int64
	Attempts      int64
	NextAttemptAt time.Time
	LastError     string
}

// markDerivedPendingTx writes the pending marks for the given sessions inside
// the caller's transaction. A new write resets attempts/next_attempt_at, so a
// session that was backing off is retried promptly; the revision increments on
// every mark so a rebuild can tell whether a newer write arrived. The existing
// revision is table-qualified in the ON CONFLICT DO UPDATE expression because
// Postgres resolves an unqualified column against both the target and the
// excluded row and reports it as ambiguous; SQLite accepts either form.
func (s *Store) markDerivedPendingTx(tx *sql.Tx, kind string, sessionIDs []string) (int, error) {
	keys := dedupeNonEmptyStrings(sessionIDs)
	if len(keys) == 0 {
		return 0, nil
	}
	if tx == nil {
		return 0, errors.New("mark derived refresh pending: transaction is required")
	}
	now := time.Now().UTC()
	marked := 0
	for _, key := range keys {
		if _, err := s.execTx(tx, `
			INSERT INTO derived_refresh_pending (
				kind, target_key, revision, attempts, next_attempt_at, last_error, updated_at
			)
			VALUES (?, ?, 1, 0, ?, '', ?)
			ON CONFLICT (kind, target_key) DO UPDATE SET
				revision = derived_refresh_pending.revision + 1,
				attempts = 0,
				next_attempt_at = excluded.next_attempt_at,
				last_error = '',
				updated_at = excluded.updated_at
		`, kind, key, now, now); err != nil {
			return marked, err
		}
		marked++
	}
	return marked, nil
}

// beginWriteTx returns the transaction the write must join. A transaction-scoped
// view already owns one; a normal store gets a fresh transaction that the caller
// commits. The boolean reports whether this call owns the transaction.
func (s *Store) beginWriteTx() (*sql.Tx, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, errors.New("store is not open")
	}
	if s.db.tx != nil {
		return s.db.tx, false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, err
	}
	return tx, true, nil
}

// afterDerivedPendingCommitted wakes the background worker and provides the
// backpressure bound: once enough marks have been committed since the last
// drain, the writer drains them synchronously instead of letting the table grow
// unbounded. It must only be called after the transaction committed.
func (s *Store) afterDerivedPendingCommitted(marked int) {
	if marked <= 0 || s == nil || s.shared == nil {
		return
	}
	shared := s.shared
	hint := shared.derivedPendingHint.Add(int64(marked))
	s.signalDerivedRefresh()
	if hint >= int64(shared.derivedBatchLimit()) {
		s.flushDerivedRefresh()
	}
}

// FlushDerivedRefresh applies every pending derived-table refresh now. Every
// reader of the derived tables already drains the pending table before it answers
// when no background worker owns the queue; the entry point exists for callers
// that want the write side settled without reading, such as a shutdown path or a
// tool that reports on the derived tables.
func (s *Store) FlushDerivedRefresh() {
	s.flushDerivedRefresh()
}

// flushDerivedRefresh attempts every pending mark, ignoring retry backoff:
// callers that explicitly flush or read synchronously should see the newest
// state. A failure keeps the mark in the table (with attempts/backoff recorded)
// so a later worker tick or read retries it.
func (s *Store) flushDerivedRefresh() {
	s.drainDerivedPending(false)
}

// flushDueDerivedPending is the background worker's pass: it only takes marks
// whose next_attempt_at has arrived, so a failed rebuild backs off instead of
// spinning.
func (s *Store) flushDueDerivedPending() {
	s.drainDerivedPending(true)
}

// drainDerivedPending processes pending marks in keyset-paginated batches. Both
// kinds for one session are grouped and rebuilt in one transaction, at most one
// summary rebuild and one project rebuild per session per batch.
func (s *Store) drainDerivedPending(onlyDue bool) {
	if s == nil || s.shared == nil || s.db == nil || s.TransactionScoped() {
		// A transaction-scoped view shares the queue but not the transaction:
		// applying the work here would join somebody else's transaction.
		return
	}
	shared := s.shared
	// One drain at a time, and the lock is taken before the table is read: a
	// reader that arrives while a drain is running waits for it and then finds the
	// marks gone, so the barrier really is complete. It also keeps two rebuilds of
	// the same session from committing out of order.
	shared.derivedFlushMu.Lock()
	defer shared.derivedFlushMu.Unlock()
	shared.derivedPendingHint.Store(0)

	cursorKey, cursorKind := "", ""
	for {
		batch := shared.derivedBatchLimit()
		rows, err := s.listDerivedPending(cursorKey, cursorKind, time.Now().UTC(), onlyDue, batch)
		if err != nil {
			slog.Warn("Derived refresh pending scan failed", "error", err)
			return
		}
		if len(rows) == 0 {
			return
		}
		// Rows are unique by (kind, target_key) and ordered by (session, kind), so
		// all marks of one session are adjacent here; each pending kind is rebuilt
		// at most once for that session in this batch.
		for _, row := range rows {
			s.refreshDerivedPendingMark(row)
		}
		last := rows[len(rows)-1]
		cursorKey, cursorKind = last.Key, last.Kind
	}
}

// listDerivedPending returns one keyset page ordered by (session, kind). The
// row-value comparison works on both SQLite and Postgres.
func (s *Store) listDerivedPending(afterKey, afterKind string, now time.Time, onlyDue bool, limit int) ([]derivedPendingRow, error) {
	if limit <= 0 {
		limit = derivedQueueLimit
	}
	query := `
		SELECT kind, target_key, revision, attempts, next_attempt_at, last_error
		FROM derived_refresh_pending
		WHERE (target_key, kind) > (?, ?)`
	args := []any{afterKey, afterKind}
	if onlyDue {
		query += ` AND next_attempt_at <= ?`
		args = append(args, now)
	}
	query += ` ORDER BY target_key ASC, kind ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	return scanDerivedPendingRows(rows)
}

func scanDerivedPendingRows(rows *sql.Rows) ([]derivedPendingRow, error) {
	defer rows.Close()
	var out []derivedPendingRow
	for rows.Next() {
		var (
			row  derivedPendingRow
			next any
		)
		if err := rows.Scan(&row.Kind, &row.Key, &row.Revision, &row.Attempts, &next, &row.LastError); err != nil {
			return nil, err
		}
		at, err := timeParseValue(next)
		if err != nil {
			return nil, err
		}
		row.NextAttemptAt = at
		out = append(out, row)
	}
	return out, rows.Err()
}

// refreshDerivedPendingMark rebuilds one kind for one session in its own
// transaction and clears that mark only after the rebuild commits. Summaries and
// projects are independent read models, so one kind succeeding while the other
// fails clears only the successful mark and leaves the failed one to retry. The
// row lock is taken before the facts are read:
//
//   - a writer that already committed is seen: our no-op UPDATE waits for its
//     lock and the reads below include its committed log/project rows, so the
//     rebuild cannot install an older snapshot over it;
//   - a writer that arrives after our lock blocks on its pending upsert until we
//     commit; our delete then removes only the revision we rebuilt, and its
//     upsert inserts a fresh mark that the next drain rebuilds.
//
// Deleting by the observed revision is also the guard for any unexpected
// concurrent deletion: a mark at a newer revision is never dropped.
func (s *Store) refreshDerivedPendingMark(fetched derivedPendingRow) {
	key := fetched.Key
	failureRow := fetched
	tx, err := s.db.Begin()
	if err != nil {
		s.recordDerivedPendingFailure([]derivedPendingRow{failureRow}, fmt.Errorf("begin derived refresh for %q: %w", key, err))
		return
	}
	settled := false
	defer func() {
		if !settled {
			_ = tx.Rollback()
		}
	}()
	fail := func(cause error) {
		// Release the transaction (and its row locks) before recording the
		// backoff: the failure update needs its own connection/transaction, and
		// on Postgres an UPDATE against rows locked by this transaction would
		// otherwise wait on itself.
		_ = tx.Rollback()
		settled = true
		s.recordDerivedPendingFailure([]derivedPendingRow{failureRow}, cause)
	}

	// Take the write lock on this pending row before reading the facts.
	if _, err := s.execTx(tx, `
		UPDATE derived_refresh_pending SET revision = revision
		WHERE kind = ? AND target_key = ?
	`, fetched.Kind, key); err != nil {
		fail(fmt.Errorf("lock derived refresh mark %s/%q: %w", fetched.Kind, key, err))
		return
	}
	current, ok, err := s.pendingRowForKindTx(tx, fetched.Kind, key)
	if err != nil {
		fail(fmt.Errorf("read derived refresh mark %s/%q: %w", fetched.Kind, key, err))
		return
	}
	if !ok {
		// The mark disappeared before we could lock it; nothing is owed here.
		return
	}
	failureRow = current
	switch fetched.Kind {
	case derivedKindSessionSummaries:
		if err := s.rebuildSessionSummaryTx(tx, key); err != nil {
			fail(fmt.Errorf("rebuild session summary %q: %w", key, err))
			return
		}
	case derivedKindSessionProjects:
		if err := s.rebuildSessionProjectTx(tx, key); err != nil {
			fail(fmt.Errorf("rebuild session project %q: %w", key, err))
			return
		}
	default:
		slog.Warn("Ignoring unknown derived refresh kind", "kind", fetched.Kind, "session_id", key)
		return
	}
	if _, err := s.execTx(tx, `
		DELETE FROM derived_refresh_pending
		WHERE kind = ? AND target_key = ? AND revision = ?
	`, current.Kind, key, current.Revision); err != nil {
		fail(fmt.Errorf("clear derived refresh mark %s/%q: %w", current.Kind, key, err))
		return
	}
	if err := tx.Commit(); err != nil {
		fail(fmt.Errorf("commit derived refresh %s/%q: %w", current.Kind, key, err))
		return
	}
	settled = true
	switch current.Kind {
	case derivedKindSessionSummaries:
		s.shared.derivedSummaryRebuilds.Add(1)
	case derivedKindSessionProjects:
		s.shared.derivedProjectRebuilds.Add(1)
	}
}

func (s *Store) pendingRowForKindTx(tx *sql.Tx, kind, key string) (derivedPendingRow, bool, error) {
	rows, err := s.queryTx(tx, `
		SELECT kind, target_key, revision, attempts, next_attempt_at, last_error
		FROM derived_refresh_pending
		WHERE kind = ? AND target_key = ?
	`, kind, key)
	if err != nil {
		return derivedPendingRow{}, false, err
	}
	items, err := scanDerivedPendingRows(rows)
	if err != nil {
		return derivedPendingRow{}, false, err
	}
	if len(items) == 0 {
		return derivedPendingRow{}, false, nil
	}
	return items[0], true, nil
}

// recordDerivedPendingFailure keeps the mark and records a bounded retry
// schedule. Updates are conditional on the revision that failed, so a newer
// write that arrived meanwhile keeps its own attempts=0/next_attempt_at=now and
// is retried promptly instead of inheriting the old failure's backoff.
func (s *Store) recordDerivedPendingFailure(rows []derivedPendingRow, cause error) {
	if len(rows) == 0 || s == nil || s.db == nil || s.shared == nil {
		return
	}
	now := time.Now().UTC()
	message := textPreview(cause.Error(), 1000)
	for _, row := range rows {
		next := now.Add(s.shared.derivedRetryDelay(row.Attempts + 1))
		if _, err := s.db.Exec(`
			UPDATE derived_refresh_pending
			SET attempts = attempts + 1, next_attempt_at = ?, last_error = ?, updated_at = ?
			WHERE kind = ? AND target_key = ? AND revision = ?
		`, next, message, now, row.Kind, row.Key, row.Revision); err != nil {
			slog.Warn("Record derived refresh failure failed", "kind", row.Kind, "session_id", row.Key, "error", err)
		}
	}
	slog.Warn("Derived refresh failed; will retry",
		"kind", rows[0].Kind,
		"session_id", rows[0].Key,
		"attempts", rows[0].Attempts+1,
		"error", cause)
}

// derivedPendingWakeDelay is how long the background worker may sleep before it
// must look at the pending table again: the earliest retry deadline, bounded by
// DerivedRefreshInterval. With no pending rows the ticker interval is the
// fallback, matching the previous wake-up bound.
func (s *Store) derivedPendingWakeDelay() time.Duration {
	if s == nil || s.db == nil {
		return DerivedRefreshInterval
	}
	var next any
	if err := s.db.QueryRow(`SELECT MIN(next_attempt_at) FROM derived_refresh_pending`).Scan(&next); err != nil {
		return DerivedRefreshInterval
	}
	if next == nil {
		return DerivedRefreshInterval
	}
	at, err := timeParseValue(next)
	if err != nil || at.IsZero() {
		return DerivedRefreshInterval
	}
	delay := time.Until(at)
	if delay < 10*time.Millisecond {
		delay = 10 * time.Millisecond
	}
	if delay > DerivedRefreshInterval {
		delay = DerivedRefreshInterval
	}
	return delay
}

// ensureDerivedRefreshSchema creates the pending table on Postgres. SQLite gets
// the same shape from sqliteSchemaStatements; the two are kept in step by
// TestSQLiteAndPostgresSchemasAgree and TestSchemaParity.
func (s *Store) ensureDerivedRefreshSchema() error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS "derived_refresh_pending" (
			"kind" character varying NOT NULL,
			"target_key" character varying NOT NULL,
			"revision" bigint NOT NULL DEFAULT 1,
			"attempts" bigint NOT NULL DEFAULT 0,
			"next_attempt_at" timestamptz NOT NULL,
			"last_error" text NOT NULL DEFAULT '',
			"updated_at" timestamptz NOT NULL,
			PRIMARY KEY ("kind", "target_key")
		);`,
		`CREATE INDEX IF NOT EXISTS derivedrefreshpending_due ON derived_refresh_pending(next_attempt_at, target_key)`,
	} {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("ensure derived refresh schema: %w", err)
		}
	}
	return nil
}

// derivedPendingCount is used by tests and diagnostics; the source of truth is
// always the table.
func (s *Store) derivedPendingCount() int {
	if s == nil || s.db == nil {
		return 0
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM derived_refresh_pending`).Scan(&count); err != nil {
		return 0
	}
	return count
}
