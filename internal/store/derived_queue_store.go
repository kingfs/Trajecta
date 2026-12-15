// Deferred derived-table refresh queues, moved verbatim from store.go.

package store

import (
	"fmt"
	"os"
	"strings"
)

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
