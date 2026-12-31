// Session step window read. The step views behind the trace/session trajectory
// and statistics tabs used to load every trace row of a session and slice in
// memory. This read selects only the requested keyset window (plus the single
// predecessor the turn boundary needs) and aggregates the whole-session totals
// in SQL over the logs index.

package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// SessionStepsWindowOptions selects one keyset window of a session's
// client-visible trace rows. Before/After are the same trace-id cursors the
// monitor API exposes; Before wins over After, which wins over Focus, matching
// the in-memory selectWindow order.
type SessionStepsWindowOptions struct {
	Limit              int
	BeforeTraceID      string
	AfterTraceID       string
	FocusTraceID       string
	IncludePredecessor bool
}

// SessionStepsTotals are the whole-session aggregates the step view reports.
// They are computed by SQL over the logs index, never by loading every row into
// memory or parsing the window's cassettes.
type SessionStepsTotals struct {
	Steps     int
	Input     int
	CacheRead int
	Context   int
	Output    int
	TTFTMs    int64
	ModelMs   int64
	WallMs    int64
	// LastTraceID is the newest step in the whole session. It lets the caller's
	// throwaway cache key notice an appended trace without caching session data
	// in the database.
	LastTraceID string
}

// SessionStepsWindow is the materialized slice of a session for one step view.
type SessionStepsWindow struct {
	// Entries are the window's rows, oldest first. Observation metadata is not
	// populated: the step model parses cassettes directly from LogPath.
	Entries []LogEntry
	// Predecessor is the row immediately older than Entries[0], when it exists
	// and was requested. It is context for the first step's turn boundary, not
	// part of the returned window.
	Predecessor *LogEntry
	// Total is the whole-session step count; Start and End are the half-open
	// [Start, End) window positions in oldest-first session order.
	Total  int
	Start  int
	End    int
	Totals SessionStepsTotals
}

// sessionStepsRecordedOrderExpr is the chronological sort key for recorded_at.
// Postgres stores it as timestamptz, so the column is already an instant. SQLite
// stores the canonical timeLayout string, which trims trailing fractional zeros:
// plain text ordering puts a whole-second row after a fractional one because
// 'Z' sorts after '.'. Padding the fractional part to nine digits makes the
// string order chronological without changing the stored format.
func (s *Store) sessionStepsRecordedOrderExpr() string {
	if s.driver == "postgres" {
		return "recorded_at"
	}
	return `(CASE WHEN substr(recorded_at, 20, 1) = '.' THEN substr(recorded_at, 1, 19) || '.' || substr(substr(recorded_at, 21, length(recorded_at) - 21) || '000000000', 1, 9) ELSE substr(recorded_at, 1, 19) || '.000000000' END)`
}

// sessionStepsRecordedKey renders the keyset comparison value in the same
// fixed-width shape as sessionStepsRecordedOrderExpr.
func (s *Store) sessionStepsRecordedKey(at time.Time) string {
	if s.driver == "postgres" {
		return at.UTC().Format(timeLayout)
	}
	return at.UTC().Format("2006-01-02T15:04:05.000000000")
}

func (s *Store) sessionStepsOrder(direction string) string {
	order := s.sessionStepsRecordedOrderExpr() + " " + direction + ", trace_id " + direction
	return order
}

// LoadSessionStepsWindow returns the requested session window without reading
// the rest of the session. Its statement count is constant with respect to the
// session length: one aggregate, at most two boundary rows, at most two cursor
// statements and one window statement.
func (s *Store) LoadSessionStepsWindow(sessionID string, opts SessionStepsWindowOptions) (SessionStepsWindow, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return SessionStepsWindow{}, nil
	}
	if opts.Limit <= 0 {
		return SessionStepsWindow{}, errors.New("session steps window limit must be positive")
	}
	totals, err := s.sessionStepsTotals(sessionID)
	if err != nil {
		return SessionStepsWindow{}, err
	}
	window := SessionStepsWindow{Total: totals.Steps, Totals: totals}
	if totals.Steps == 0 {
		return window, nil
	}

	limit := opts.Limit
	beforeID := strings.TrimSpace(opts.BeforeTraceID)
	afterID := strings.TrimSpace(opts.AfterTraceID)
	focusID := strings.TrimSpace(opts.FocusTraceID)

	if beforeID != "" {
		cursor, found, err := s.sessionStepsCursor(sessionID, beforeID)
		if err != nil {
			return SessionStepsWindow{}, err
		}
		if found {
			position, err := s.sessionStepsPosition(sessionID, cursor)
			if err != nil {
				return SessionStepsWindow{}, err
			}
			stamp := s.sessionStepsRecordedKey(cursor.Header.Meta.Time)
			recorded := s.sessionStepsRecordedOrderExpr()
			rows, err := s.sessionStepsEntries(sessionID,
				"("+recorded+" < ? OR ("+recorded+" = ? AND trace_id < ?))",
				[]any{stamp, stamp, cursor.ID}, "DESC", limit+1)
			if err != nil {
				return SessionStepsWindow{}, err
			}
			// rows are newest first; the window is the last `limit` rows before
			// the cursor, and any row beyond that is the predecessor.
			n := min(limit, len(rows))
			window.Entries = reverseSessionEntries(rows[:n])
			if opts.IncludePredecessor && len(rows) > n {
				predecessor := rows[n]
				window.Predecessor = &predecessor
			}
			window.End = position
			window.Start = position - n
			return window, nil
		}
		// A cursor that is not a step of this session is ignored, matching the
		// in-memory selector: Before falls back to the default tail window.
		return s.sessionStepsTail(sessionID, window, limit, opts.IncludePredecessor)
	}

	if afterID != "" {
		cursor, found, err := s.sessionStepsCursor(sessionID, afterID)
		if err != nil {
			return SessionStepsWindow{}, err
		}
		if found {
			position, err := s.sessionStepsPosition(sessionID, cursor)
			if err != nil {
				return SessionStepsWindow{}, err
			}
			stamp := s.sessionStepsRecordedKey(cursor.Header.Meta.Time)
			recorded := s.sessionStepsRecordedOrderExpr()
			rows, err := s.sessionStepsEntries(sessionID,
				"("+recorded+" > ? OR ("+recorded+" = ? AND trace_id >= ?))",
				[]any{stamp, stamp, cursor.ID}, "ASC", limit+1)
			if err != nil {
				return SessionStepsWindow{}, err
			}
			// The first row is the cursor itself: it is the predecessor of the
			// window, and the rows after it are the window.
			if len(rows) > 0 {
				rows = rows[1:]
			}
			n := min(limit, len(rows))
			window.Entries = rows[:n]
			if opts.IncludePredecessor && n > 0 {
				predecessor := cursor
				window.Predecessor = &predecessor
			}
			window.Start = position + 1
			window.End = window.Start + n
			return window, nil
		}
		// A missing After cursor starts at the first step, matching the
		// in-memory selector (start stays 0, end clamps to the session size).
		rows, err := s.sessionStepsEntries(sessionID, "", nil, "ASC", limit)
		if err != nil {
			return SessionStepsWindow{}, err
		}
		window.Entries = rows
		window.Start = 0
		window.End = len(rows)
		return window, nil
	}

	if focusID != "" {
		cursor, found, err := s.sessionStepsCursor(sessionID, focusID)
		if err != nil {
			return SessionStepsWindow{}, err
		}
		if found {
			position, err := s.sessionStepsPosition(sessionID, cursor)
			if err != nil {
				return SessionStepsWindow{}, err
			}
			stamp := s.sessionStepsRecordedKey(cursor.Header.Meta.Time)
			recorded := s.sessionStepsRecordedOrderExpr()
			rows, err := s.sessionStepsEntries(sessionID,
				"("+recorded+" < ? OR ("+recorded+" = ? AND trace_id <= ?))",
				[]any{stamp, stamp, cursor.ID}, "DESC", limit+1)
			if err != nil {
				return SessionStepsWindow{}, err
			}
			n := min(limit, len(rows))
			window.Entries = reverseSessionEntries(rows[:n])
			if opts.IncludePredecessor && len(rows) > n {
				predecessor := rows[n]
				window.Predecessor = &predecessor
			}
			window.End = position + 1
			window.Start = window.End - n
			return window, nil
		}
		// A missing focus keeps the historical behaviour: the window ends at the
		// latest step.
		return s.sessionStepsTail(sessionID, window, limit, opts.IncludePredecessor)
	}

	return s.sessionStepsTail(sessionID, window, limit, opts.IncludePredecessor)
}

// sessionStepsTail returns the last `limit` steps of the session.
func (s *Store) sessionStepsTail(sessionID string, window SessionStepsWindow, limit int, includePredecessor bool) (SessionStepsWindow, error) {
	rows, err := s.sessionStepsEntries(sessionID, "", nil, "DESC", limit+1)
	if err != nil {
		return SessionStepsWindow{}, err
	}
	n := min(limit, len(rows))
	window.Entries = reverseSessionEntries(rows[:n])
	if includePredecessor && len(rows) > n {
		predecessor := rows[n]
		window.Predecessor = &predecessor
	}
	window.End = window.Total
	window.Start = window.Total - n
	return window, nil
}

// sessionStepsTotals aggregates the whole session in SQL. The usage
// normalization mirrors usageFromHeader: cached tokens are clamped, the prompt
// counter is inclusive of the cache read, and only measured stream TTFT samples
// contribute to TTFTMs. WallMs is the span from the first request to the last
// response.
func (s *Store) sessionStepsTotals(sessionID string) (SessionStepsTotals, error) {
	var totals SessionStepsTotals
	if err := s.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN step_prompt - step_read > 0 THEN step_prompt - step_read ELSE 0 END), 0),
			COALESCE(SUM(step_read), 0),
			COALESCE(SUM(CASE WHEN step_prompt > step_read THEN step_prompt ELSE step_read END), 0),
			COALESCE(SUM(step_output), 0),
			COALESCE(SUM(step_ttft), 0),
			COALESCE(SUM(duration_ms), 0)
		FROM (
			SELECT
				CASE WHEN prompt_tokens > 0 THEN prompt_tokens ELSE 0 END AS step_prompt,
				CASE WHEN cached_tokens > 0 THEN cached_tokens ELSE 0 END AS step_read,
				CASE WHEN completion_tokens > 0 THEN completion_tokens ELSE 0 END AS step_output,
				CASE WHEN is_stream AND ttft_ms > 0 AND ttft_ms <= duration_ms THEN ttft_ms ELSE 0 END AS step_ttft,
				duration_ms
			FROM logs
			WHERE session_id = ? AND `+clientVisibleLogClause("")+` AND trace_id <> ''
		) AS steps
	`, sessionID).Scan(
		&totals.Steps,
		&totals.Input,
		&totals.CacheRead,
		&totals.Context,
		&totals.Output,
		&totals.TTFTMs,
		&totals.ModelMs,
	); err != nil {
		return SessionStepsTotals{}, err
	}
	if totals.Steps == 0 {
		return totals, nil
	}

	var firstRaw any
	if err := s.db.QueryRow(`
		SELECT recorded_at
		FROM logs
		WHERE session_id = ? AND `+clientVisibleLogClause("")+` AND trace_id <> ''
		ORDER BY `+s.sessionStepsOrder("ASC")+`
		LIMIT 1
	`, sessionID).Scan(&firstRaw); err != nil {
		return SessionStepsTotals{}, err
	}
	var (
		lastRaw      any
		lastDuration int64
		lastTraceID  string
	)
	if err := s.db.QueryRow(`
		SELECT recorded_at, duration_ms, trace_id
		FROM logs
		WHERE session_id = ? AND `+clientVisibleLogClause("")+` AND trace_id <> ''
		ORDER BY `+s.sessionStepsOrder("DESC")+`
		LIMIT 1
	`, sessionID).Scan(&lastRaw, &lastDuration, &lastTraceID); err != nil {
		return SessionStepsTotals{}, err
	}
	firstTime, err := timeParseValue(firstRaw)
	if err != nil {
		return SessionStepsTotals{}, err
	}
	lastTime, err := timeParseValue(lastRaw)
	if err != nil {
		return SessionStepsTotals{}, err
	}
	totals.LastTraceID = lastTraceID
	end := lastTime.Add(time.Duration(lastDuration) * time.Millisecond)
	totals.WallMs = end.Sub(firstTime).Milliseconds()
	if totals.WallMs < 0 {
		totals.WallMs = 0
	}
	return totals, nil
}

// sessionStepsCursor resolves one cursor trace inside the session. A cursor
// from another session is treated as missing, not as a position in this one.
func (s *Store) sessionStepsCursor(sessionID, traceID string) (LogEntry, bool, error) {
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return LogEntry{}, false, nil
	}
	row := s.db.QueryRow(`
		SELECT`+traceEntrySelectColumns+`
		FROM logs
		WHERE session_id = ? AND trace_id = ? AND `+clientVisibleLogClause("")+`
	`, sessionID, traceID)
	entry, err := scanEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return LogEntry{}, false, nil
	}
	if err != nil {
		return LogEntry{}, false, err
	}
	return entry, true, nil
}

// sessionStepsPosition returns how many client-visible steps in the session
// sort strictly before entry in oldest-first order.
func (s *Store) sessionStepsPosition(sessionID string, entry LogEntry) (int, error) {
	stamp := s.sessionStepsRecordedKey(entry.Header.Meta.Time)
	recorded := s.sessionStepsRecordedOrderExpr()
	var position int
	err := s.db.QueryRow(`
		SELECT COUNT(*)
		FROM logs
		WHERE session_id = ? AND `+clientVisibleLogClause("")+` AND trace_id <> ''
			AND (`+recorded+` < ? OR (`+recorded+` = ? AND trace_id < ?))
	`, sessionID, stamp, stamp, entry.ID).Scan(&position)
	return position, err
}

// sessionStepsEntries runs one bounded window query in the requested direction.
func (s *Store) sessionStepsEntries(sessionID, extraWhere string, extraArgs []any, direction string, limit int) ([]LogEntry, error) {
	query := `
		SELECT` + traceEntrySelectColumns + `
		FROM logs
		WHERE session_id = ? AND ` + clientVisibleLogClause("") + ` AND trace_id <> ''`
	args := []any{sessionID}
	if extraWhere != "" {
		query += " AND " + extraWhere
		args = append(args, extraArgs...)
	}
	query += " ORDER BY " + s.sessionStepsOrder(direction) + " LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]LogEntry, 0, limit)
	for rows.Next() {
		entry, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func reverseSessionEntries(entries []LogEntry) []LogEntry {
	out := make([]LogEntry, len(entries))
	for index := range entries {
		out[len(entries)-1-index] = entries[index]
	}
	return out
}
