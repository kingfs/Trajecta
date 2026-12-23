package store

import (
	"database/sql"
	"errors"
)

// FirstClientVisibleTraceID returns the id of the earliest client-visible log
// row and whether one exists.
//
// "Client-visible" is the same predicate the trace list and the count paths
// use (clientVisibleLogClause): a local Responses runtime internal model call
// (exchange_kind = "model") is not a client-visible trace. Ordering by
// recorded_at then trace_id walks the client-visible partial index in reverse
// (tracelog_recent_client_visible in SQLite, tracelog_recent_client_visible_idx
// in Postgres) and LIMIT 1 stops on the first matching row, so the read never
// scans the table or opens a cassette.
func (s *Store) FirstClientVisibleTraceID() (string, bool, error) {
	if s == nil || s.db == nil {
		return "", false, errors.New("store is not open")
	}
	var traceID string
	err := s.db.QueryRow(`
		SELECT trace_id
		FROM logs
		WHERE ` + clientVisibleLogClause("") + `
		ORDER BY recorded_at ASC, trace_id ASC
		LIMIT 1
	`).Scan(&traceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return traceID, true, nil
}
