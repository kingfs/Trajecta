// Trace filter facet counts for GET /api/traces/filter-options.
//
// A facet option is counted over the same rows the traffic list reads: the
// client-visible logs rows (exchange_kind empty/entry/proxy) inside the requested
// recorded_at window. The observation facet follows the list's observation
// predicate exactly: named statuses union trace_observations and parse_jobs and
// count each trace id once, while unparsed counts logs rows with no
// trace_observations row.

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

	observations, err := s.traceFacetObservationCounts(whereSQL, whereArgs)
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

// traceFacetObservationCounts counts the observation statuses of the same
// visible window rows the observation list filter matches. Named statuses come
// from the union of trace_observations and parse_jobs deduplicated by
// (trace_id, status); unparsed counts logs rows without a trace_observations
// row.
func (s *Store) traceFacetObservationCounts(whereSQL string, whereArgs []any) ([]TraceFilterFacetValue, error) {
	statusPlaceholders := placeholders(len(traceFilterObservationCountedStatuses))
	statusArgs := stringArgs(traceFilterObservationCountedStatuses)
	statusQueryArgs := make([]any, 0, 2*(len(whereArgs)+len(statusArgs)))
	statusQueryArgs = append(statusQueryArgs, whereArgs...)
	statusQueryArgs = append(statusQueryArgs, statusArgs...)
	statusQueryArgs = append(statusQueryArgs, whereArgs...)
	statusQueryArgs = append(statusQueryArgs, statusArgs...)

	rows, err := s.db.Query(`
		SELECT facet.status, COUNT(*) AS facet_count
		FROM (
			SELECT o.trace_id AS trace_id, o.status AS status
			FROM trace_observations o
			JOIN logs l ON l.trace_id = o.trace_id
			WHERE `+whereSQL+` AND o.status IN (`+statusPlaceholders+`)
			UNION
			SELECT p.trace_id AS trace_id, p.status AS status
			FROM parse_jobs p
			JOIN logs l ON l.trace_id = p.trace_id
			WHERE `+whereSQL+` AND p.status IN (`+statusPlaceholders+`)
		) facet
		GROUP BY facet.status
	`, statusQueryArgs...)
	if err != nil {
		return nil, err
	}
	statusCounts := map[string]int{}
	for rows.Next() {
		var (
			status string
			count  int
		)
		if err := rows.Scan(&status, &count); err != nil {
			rows.Close()
			return nil, err
		}
		statusCounts[status] = count
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	var unparsedCount int
	if err := s.db.QueryRow(`
		SELECT COUNT(*)
		FROM logs l
		WHERE `+whereSQL+` AND NOT EXISTS (
			SELECT 1 FROM trace_observations o WHERE o.trace_id = l.trace_id
		)
	`, whereArgs...).Scan(&unparsedCount); err != nil {
		return nil, err
	}

	values := make([]TraceFilterFacetValue, 0, len(traceFilterObservationOrder))
	for _, status := range traceFilterObservationOrder {
		count := statusCounts[status]
		if status == "unparsed" {
			count = unparsedCount
		}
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
