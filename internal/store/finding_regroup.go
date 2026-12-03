// Maintenance reads behind `trajecta analyze regroup-findings`.
//
// The audit read groups one value found in several places into one card, keyed
// by trace_findings.match_hash. Rows written before that column existed (or
// rows whose fingerprint a local-key rotation blanked) have no key, so the read
// falls back to per-place grouping: the parent/child duplicate is still folded,
// but the same value in two different messages stays two cards. This file finds
// exactly those traces so the CLI can re-derive their findings once.

package store

// FindingTraceCount is one trace and how many of its stored findings still need
// the value fingerprint.
type FindingTraceCount struct {
	TraceID  string
	Findings int
}

// findingsNeedingRegroupWhere selects only the categories whose detector always
// carries a matched span. A tool error or a provider safety block has no single
// span by construction, so its empty fingerprint is correct and must not keep
// the trace in the work set - otherwise a second run would never terminate.
const findingsNeedingRegroupWhere = `match_hash = '' AND category IN ('credential_leak', 'pii_leak')`

// CountFindingsNeedingRegroup counts the stored findings that still need a
// fingerprint.
func (s *Store) CountFindingsNeedingRegroup() (int64, error) {
	var total int64
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM trace_findings WHERE ` + findingsNeedingRegroupWhere,
	).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// ListTracesNeedingRegroup returns the traces that still have findings without a
// fingerprint, newest first. A limit of 0 means every candidate; each processed
// trace leaves the set, so repeated runs make progress without a cursor.
func (s *Store) ListTracesNeedingRegroup(limit int) ([]FindingTraceCount, error) {
	query := `SELECT trace_id, COUNT(*) FROM trace_findings WHERE ` + findingsNeedingRegroupWhere +
		` GROUP BY trace_id ORDER BY MIN(id) DESC`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FindingTraceCount, 0, 16)
	for rows.Next() {
		var item FindingTraceCount
		if err := rows.Scan(&item.TraceID, &item.Findings); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListTracesWithFindings returns every trace that has stored findings, newest
// first. It backs the command's --all escape hatch: a rebuild for rows that
// already carry a fingerprint but were produced by an older detector pass.
func (s *Store) ListTracesWithFindings(limit int) ([]FindingTraceCount, error) {
	query := `SELECT trace_id, COUNT(*) FROM trace_findings GROUP BY trace_id ORDER BY MIN(id) DESC`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FindingTraceCount, 0, 16)
	for rows.Next() {
		var item FindingTraceCount
		if err := rows.Scan(&item.TraceID, &item.Findings); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
