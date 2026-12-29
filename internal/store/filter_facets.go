// Trace filter facet counts for GET /api/traces/filter-options.
//
// A facet option is counted over the same rows the traffic list reads: the
// client-visible logs rows (exchange_kind empty/entry/proxy) inside the requested
// recorded_at window. The observation facet follows the list's observation
// predicate exactly: named statuses come from the union of trace_observations
// and parse_jobs deduplicated by (trace id, status), while unparsed counts logs
// rows with no trace_observations row.

package store

import (
	"sort"
	"strings"
	"time"
)

// TraceFilterFacetValue is one option of a trace list filter facet.
type TraceFilterFacetValue struct {
	// Value is the filter value the list endpoints accept.
	Value string
	// Label is a display candidate resolved from the data when one exists;
	// callers fall back to Value when it is empty.
	Label string
	// Count is the number of client-visible rows in the window for this value.
	Count int
}

// TraceFilterFacetCounts carries the raw facet counts for one traffic window.
type TraceFilterFacetCounts struct {
	Channels     []TraceFilterFacetValue
	Models       []TraceFilterFacetValue
	Providers    []TraceFilterFacetValue
	Harnesses    []TraceFilterFacetValue
	Observations []TraceFilterFacetValue
}

// traceFilterObservationOrder is the closed observation facet vocabulary and
// the order the endpoint presents it in.
var traceFilterObservationOrder = []string{
	"unparsed",
	"parsed",
	"failed",
	"queued",
	"running",
	"unsupported",
}

// traceFilterObservationCountedStatuses are the statuses answered by the union
// of trace_observations and parse_jobs. "unparsed" is deliberately not here: the
// list defines it as a trace without a trace_observations row, not as a stored
// status value.
var traceFilterObservationCountedStatuses = []string{
	"parsed",
	"failed",
	"queued",
	"running",
	"unsupported",
}

// TraceFilterFacetCounts returns the distinct channel, model, provider, harness
// and observation values of the client-visible traffic recorded at or after
// since (zero means unbounded). Options are sorted by count descending then
// value ascending; observations keep the fixed vocabulary order and omit zero
// counts.
func (s *Store) TraceFilterFacetCounts(since time.Time) (TraceFilterFacetCounts, error) {
	whereSQL, whereArgs := traceFacetLogWhere(since)
	counts := TraceFilterFacetCounts{
		Channels:     []TraceFilterFacetValue{},
		Models:       []TraceFilterFacetValue{},
		Providers:    []TraceFilterFacetValue{},
		Harnesses:    []TraceFilterFacetValue{},
		Observations: []TraceFilterFacetValue{},
	}

	channels, err := s.queryTraceFacetCounts(`
		SELECT l.channel_id, COUNT(*) AS facet_count
		FROM logs l
		WHERE `+whereSQL+` AND l.channel_id <> ''
		GROUP BY l.channel_id
		ORDER BY facet_count DESC, l.channel_id ASC
	`, whereArgs...)
	if err != nil {
		return TraceFilterFacetCounts{}, err
	}
	sortTraceFilterFacetValues(channels)
	counts.Channels = channels

	models, err := s.traceFacetModelCounts(whereSQL, whereArgs)
	if err != nil {
		return TraceFilterFacetCounts{}, err
	}
	sortTraceFilterFacetValues(models)
	counts.Models = models

	providers, err := s.queryTraceFacetCounts(`
		SELECT l.provider, COUNT(*) AS facet_count
		FROM logs l
		WHERE `+whereSQL+` AND l.provider <> ''
		GROUP BY l.provider
		ORDER BY facet_count DESC, l.provider ASC
	`, whereArgs...)
	if err != nil {
		return TraceFilterFacetCounts{}, err
	}
	for index := range providers {
		providers[index].Label = providers[index].Value
	}
	sortTraceFilterFacetValues(providers)
	counts.Providers = providers

	harnesses, err := s.traceFacetHarnessCounts(whereSQL, whereArgs)
	if err != nil {
		return TraceFilterFacetCounts{}, err
	}
	if err := s.attachTraceFacetHarnessLabels(harnesses, whereSQL, whereArgs); err != nil {
		return TraceFilterFacetCounts{}, err
	}
	sortTraceFilterFacetValues(harnesses)
	counts.Harnesses = harnesses

	observations, err := s.traceFacetObservationCounts(since, whereSQL, whereArgs)
	if err != nil {
		return TraceFilterFacetCounts{}, err
	}
	counts.Observations = observations
	return counts, nil
}

// traceFacetLogWhere builds the shared client-visible window predicate over logs
// aliased as l.
func traceFacetLogWhere(since time.Time) (string, []any) {
	clauses := []string{clientVisibleLogClause("l")}
	args := []any{}
	if !since.IsZero() {
		clauses = append(clauses, "l.recorded_at >= ?")
		args = append(args, since.UTC().Format(timeLayout))
	}
	return strings.Join(clauses, " AND "), args
}

func sortTraceFilterFacetValues(values []TraceFilterFacetValue) {
	sort.Slice(values, func(i, j int) bool {
		if values[i].Count != values[j].Count {
			return values[i].Count > values[j].Count
		}
		return values[i].Value < values[j].Value
	})
}

// queryTraceFacetCounts runs a two-column (value, count) facet query.
func (s *Store) queryTraceFacetCounts(query string, args ...any) ([]TraceFilterFacetValue, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]TraceFilterFacetValue, 0)
	for rows.Next() {
		var item TraceFilterFacetValue
		if err := rows.Scan(&item.Value, &item.Count); err != nil {
			return nil, err
		}
		values = append(values, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

// traceFacetModelCounts groups by lower-cased model id and keeps the original
// spelling as a display candidate. Empty models and the list-models sentinel
// are not real traffic models.
func (s *Store) traceFacetModelCounts(whereSQL string, whereArgs []any) ([]TraceFilterFacetValue, error) {
	rows, err := s.db.Query(`
		SELECT LOWER(l.model) AS facet_value, COUNT(*) AS facet_count, MAX(l.model) AS facet_label
		FROM logs l
		WHERE `+whereSQL+` AND l.model <> '' AND LOWER(l.model) <> 'list_models'
		GROUP BY LOWER(l.model)
		ORDER BY facet_count DESC, facet_value ASC
	`, whereArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]TraceFilterFacetValue, 0)
	for rows.Next() {
		var item TraceFilterFacetValue
		if err := rows.Scan(&item.Value, &item.Count, &item.Label); err != nil {
			return nil, err
		}
		values = append(values, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Store) traceFacetHarnessCounts(whereSQL string, whereArgs []any) ([]TraceFilterFacetValue, error) {
	return s.queryTraceFacetCounts(`
		SELECT l.client_harness, COUNT(*) AS facet_count
		FROM logs l
		WHERE `+whereSQL+` AND l.client_harness <> ''
		GROUP BY l.client_harness
		ORDER BY facet_count DESC, l.client_harness ASC
	`, whereArgs...)
}

// attachTraceFacetHarnessLabels resolves each canonical harness id to the most
// recent non-empty client_harness_name inside the same window. A row without a
// name leaves the label empty so the caller can fall back to the id.
func (s *Store) attachTraceFacetHarnessLabels(values []TraceFilterFacetValue, whereSQL string, whereArgs []any) error {
	if len(values) == 0 {
		return nil
	}
	rows, err := s.db.Query(`
		SELECT ranked.client_harness, ranked.client_harness_name
		FROM (
			SELECT
				l.client_harness,
				l.client_harness_name,
				ROW_NUMBER() OVER (
					PARTITION BY l.client_harness
					ORDER BY l.recorded_at DESC, l.trace_id DESC
				) AS row_number
			FROM logs l
			WHERE `+whereSQL+` AND l.client_harness <> '' AND l.client_harness_name <> ''
		) ranked
		WHERE ranked.row_number = 1
	`, whereArgs...)
	if err != nil {
		return err
	}
	defer rows.Close()
	labels := map[string]string{}
	for rows.Next() {
		var (
			harness string
			name    string
		)
		if err := rows.Scan(&harness, &name); err != nil {
			return err
		}
		if name = strings.TrimSpace(name); name != "" {
			labels[harness] = name
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for index := range values {
		if label := labels[values[index].Value]; label != "" {
			values[index].Label = label
		}
	}
	return nil
}

// traceFacetMaterializedCTE returns the CTE modifier for the active driver.
// Postgres gets an explicit MATERIALIZED so each filtered set is computed once
// and reused by every join; SQLite keeps the plain AS form, which stays valid
// on SQLite builds that predate the MATERIALIZED hint.
func (s *Store) traceFacetMaterializedCTE() string {
	if s != nil && s.driver == "postgres" {
		return "AS MATERIALIZED"
	}
	return "AS"
}

// traceFacetObservationCounts counts the observation statuses of the same
// visible window rows the observation list filter matches, plus unparsed, in a
// single query. Named statuses are the union of trace_observations and
// parse_jobs deduplicated by (trace_id, status); unparsed counts window logs
// rows without a trace_observations row.
//
// The query relies on two invariants:
//   - both tables have a (status, updated_at) index, and every observation and
//     parse job is written or updated at or after the request it describes
//     (updated_at >= recorded_at). For a finite window, a trace recorded in the
//     window therefore has updated_at >= since, so filtering each table by
//     `status IN (counted) AND updated_at >= since` before joining to the
//     window set uses the index and cannot miss a window row.
//   - real statuses are confined to traceFilterObservationCountedStatuses, and
//     trace_id is unique in logs, trace_observations and parse_jobs. Hence
//     "no trace_observations row" is exactly count(win) - count(obs_win).
//
// The unbounded window has no timestamp bound to trim the tables, so both are
// joined to the window set and a parse_jobs row whose (trace_id, status) pair
// already exists in trace_observations is removed with a hash anti-join. That
// avoids the large UNION distinct sort, while keeping exact union semantics:
// the same pair in both tables counts once and differing statuses both count.
func (s *Store) traceFacetObservationCounts(since time.Time, whereSQL string, whereArgs []any) ([]TraceFilterFacetValue, error) {
	statusPlaceholders := placeholders(len(traceFilterObservationCountedStatuses))
	statusArgs := stringArgs(traceFilterObservationCountedStatuses)
	cte := s.traceFacetMaterializedCTE()

	var (
		query string
		args  []any
	)
	if since.IsZero() {
		query = `
			WITH
			win ` + cte + ` (
				SELECT l.trace_id
				FROM logs l
				WHERE ` + whereSQL + `
			),
			obs_win ` + cte + ` (
				SELECT o.trace_id, o.status
				FROM trace_observations o
				JOIN win w ON w.trace_id = o.trace_id
				WHERE o.status IN (` + statusPlaceholders + `)
			),
			parse_extra AS (
				SELECT p.trace_id, p.status
				FROM parse_jobs p
				JOIN win w ON w.trace_id = p.trace_id
				LEFT JOIN obs_win o ON o.trace_id = p.trace_id AND o.status = p.status
				WHERE p.status IN (` + statusPlaceholders + `) AND o.trace_id IS NULL
			),
			named AS (
				SELECT status, COUNT(*) AS facet_count
				FROM obs_win
				GROUP BY status
				UNION ALL
				SELECT status, COUNT(*) AS facet_count
				FROM parse_extra
				GROUP BY status
			),
			totals AS (
				SELECT
					(SELECT COUNT(*) FROM win) AS win_count,
					(SELECT COUNT(*) FROM obs_win) AS obs_win_count
			)
			SELECT named.status, SUM(named.facet_count) AS facet_count
			FROM named
			GROUP BY named.status
			UNION ALL
			SELECT 'unparsed', win_count - obs_win_count
			FROM totals
		`
		args = make([]any, 0, len(whereArgs)+2*len(statusArgs))
		args = append(args, whereArgs...)
		args = append(args, statusArgs...)
		args = append(args, statusArgs...)
	} else {
		sinceArg := since.UTC().Format(timeLayout)
		query = `
			WITH
			win ` + cte + ` (
				SELECT l.trace_id
				FROM logs l
				WHERE ` + whereSQL + `
			),
			recent_obs ` + cte + ` (
				SELECT o.trace_id, o.status
				FROM trace_observations o
				WHERE o.status IN (` + statusPlaceholders + `) AND o.updated_at >= ?
			),
			recent_parse ` + cte + ` (
				SELECT p.trace_id, p.status
				FROM parse_jobs p
				WHERE p.status IN (` + statusPlaceholders + `) AND p.updated_at >= ?
			),
			obs_win ` + cte + ` (
				SELECT o.trace_id, o.status
				FROM recent_obs o
				JOIN win w ON w.trace_id = o.trace_id
			),
			parse_win ` + cte + ` (
				SELECT p.trace_id, p.status
				FROM recent_parse p
				JOIN win w ON w.trace_id = p.trace_id
			),
			totals AS (
				SELECT
					(SELECT COUNT(*) FROM win) AS win_count,
					(SELECT COUNT(*) FROM obs_win) AS obs_win_count
			)
			SELECT pairs.status, COUNT(*) AS facet_count
			FROM (
				SELECT trace_id, status FROM obs_win
				UNION
				SELECT trace_id, status FROM parse_win
			) pairs
			GROUP BY pairs.status
			UNION ALL
			SELECT 'unparsed', win_count - obs_win_count
			FROM totals
		`
		args = make([]any, 0, len(whereArgs)+2*len(statusArgs)+2)
		args = append(args, whereArgs...)
		args = append(args, statusArgs...)
		args = append(args, sinceArg)
		args = append(args, statusArgs...)
		args = append(args, sinceArg)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	statusCounts := map[string]int{}
	for rows.Next() {
		var (
			status string
			count  int
		)
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		statusCounts[status] = count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	values := make([]TraceFilterFacetValue, 0, len(traceFilterObservationOrder))
	for _, status := range traceFilterObservationOrder {
		count := statusCounts[status]
		if count <= 0 {
			continue
		}
		values = append(values, TraceFilterFacetValue{
			Value: status,
			Label: status,
			Count: count,
		})
	}
	return values, nil
}
