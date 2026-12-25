package store

// Request/response body-size distribution over the existing `logs` length
// columns.
//
// The query is read-only and never opens a cassette: req_body_len,
// res_body_len, req_header_len and res_header_len are already indexed on every
// `logs` row. Exact percentiles are folded in Go after one scan because Postgres
// has PERCENTILE_CONT but SQLite does not, and the task requires one portable
// implementation. The scan pulls one row per matching log row; the aggregation
// keeps one int64 per requested column per row (plus one group-key string per
// row), so peak memory is O(matching rows * len(Columns)) and the per-row cost
// is O(len(Columns)). Rows are grouped in Go after the scan, not by SQL GROUP BY,
// so every scanned row contributes directly to its group's values.

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BodySizeColumn selects one of the recorded exchange byte-length columns.
type BodySizeColumn string

const (
	BodySizeColumnReqBody   BodySizeColumn = "req_body"
	BodySizeColumnResBody   BodySizeColumn = "res_body"
	BodySizeColumnReqHeader BodySizeColumn = "req_header"
	BodySizeColumnResHeader BodySizeColumn = "res_header"
)

// BodySizeThresholds returns the body-size thresholds used by the distribution
// report, in ascending order. The values are intentionally not a var: callers
// receive a fresh slice and cannot mutate the shared set.
func BodySizeThresholds() []int64 {
	return []int64{1 << 20, 8 << 20, 16 << 20, 32 << 20, 64 << 20}
}

var bodySizeColumnSQL = map[BodySizeColumn]string{
	BodySizeColumnReqBody:   "req_body_len",
	BodySizeColumnResBody:   "res_body_len",
	BodySizeColumnReqHeader: "req_header_len",
	BodySizeColumnResHeader: "res_header_len",
}

// BodySizeDimension selects a grouping key for a body-size distribution query.
type BodySizeDimension string

const (
	BodySizeDimensionExchangeKind BodySizeDimension = "exchange_kind"
	BodySizeDimensionEndpoint     BodySizeDimension = "endpoint"
	BodySizeDimensionModel        BodySizeDimension = "model"
	BodySizeDimensionIsStream     BodySizeDimension = "is_stream"
)

// BodySizeFilter scopes the rows a body-size distribution query reads. Since
// and Until are inclusive bounds on recorded_at compared as instants in UTC; a
// zero time leaves that bound open. The comparison stays exact even though
// SQLite stores recorded_at as variable-width timeLayout text (a whole second
// omits the fractional part, while the same second may also hold ".5" or
// ".500000001"), where a plain lexicographic comparison misorders rows: the SQL
// range is widened and each row's recorded_at is parsed and compared in Go.
// ExchangeKinds is an exact, case-insensitive match on COALESCE(exchange_kind,
// empty string); a nil or empty slice applies no exchange-kind filter, while an
// empty string element selects rows whose kind is empty. Endpoint and Model are
// exact, case-insensitive matches on the corresponding COALESCE column with an
// empty-string fallback; an empty string applies no filter. IsStream nil applies
// no filter.
type BodySizeFilter struct {
	Since         time.Time
	Until         time.Time
	ExchangeKinds []string
	Endpoint      string
	Model         string
	IsStream      *bool
}

// BodySizeOptions selects the columns, grouping and row filter for
// QueryBodySizeDistribution.
type BodySizeOptions struct {
	Filter  BodySizeFilter
	Columns []BodySizeColumn
	GroupBy []BodySizeDimension
}

// BodySizeThresholdCount is the number and share of samples in one column
// strictly greater than ThresholdBytes. Ratio is Count/Samples in [0, 1], and 0
// when there are no samples.
type BodySizeThresholdCount struct {
	ThresholdBytes int64   `json:"threshold_bytes"`
	Count          int64   `json:"count"`
	Ratio          float64 `json:"ratio"`
}

// BodySizeColumnStats is the exact distribution of one length column within one
// group. Samples counts every matching row, including rows whose length is 0.
// The percentile pointers are nil only when Samples is 0; Max is the largest
// sample (also nil only when Samples is 0). Over always follows
// BodySizeThresholds() order.
type BodySizeColumnStats struct {
	Column  BodySizeColumn           `json:"column"`
	Samples int64                    `json:"samples"`
	P50     *int64                   `json:"p50"`
	P90     *int64                   `json:"p90"`
	P95     *int64                   `json:"p95"`
	P99     *int64                   `json:"p99"`
	P999    *int64                   `json:"p999"`
	Max     *int64                   `json:"max"`
	Over    []BodySizeThresholdCount `json:"over"`
}

// BodySizeGroup is one grouping bucket. Key contains only the requested
// dimensions; an ungrouped report uses an empty (non-nil) map.
type BodySizeGroup struct {
	Key     map[string]string     `json:"key"`
	Rows    int64                 `json:"rows"`
	Columns []BodySizeColumnStats `json:"columns"`
}

// BodySizeReport is the complete answer for one QueryBodySizeDistribution call.
// Groups is always non-nil; an empty window returns TotalRows 0 and Groups [].
type BodySizeReport struct {
	TotalRows int64           `json:"total_rows"`
	Groups    []BodySizeGroup `json:"groups"`
}

func validateBodySizeOptions(opts BodySizeOptions) error {
	if len(opts.Columns) == 0 {
		return fmt.Errorf("body size distribution: at least one column is required")
	}
	seenColumns := make(map[BodySizeColumn]struct{}, len(opts.Columns))
	for _, column := range opts.Columns {
		if _, ok := bodySizeColumnSQL[column]; !ok {
			return fmt.Errorf("body size distribution: invalid column %q", column)
		}
		if _, duplicate := seenColumns[column]; duplicate {
			return fmt.Errorf("body size distribution: duplicate column %q", column)
		}
		seenColumns[column] = struct{}{}
	}
	seenDimensions := make(map[BodySizeDimension]struct{}, len(opts.GroupBy))
	for _, dimension := range opts.GroupBy {
		if !validBodySizeDimension(dimension) {
			return fmt.Errorf("body size distribution: invalid group-by dimension %q", dimension)
		}
		if _, duplicate := seenDimensions[dimension]; duplicate {
			return fmt.Errorf("body size distribution: duplicate group-by dimension %q", dimension)
		}
		seenDimensions[dimension] = struct{}{}
	}
	return nil
}

func validBodySizeDimension(dimension BodySizeDimension) bool {
	switch dimension {
	case BodySizeDimensionExchangeKind, BodySizeDimensionEndpoint, BodySizeDimensionModel, BodySizeDimensionIsStream:
		return true
	default:
		return false
	}
}

// bodySizeGroupExpr returns the dialect-safe SELECT expression for one grouping
// dimension. exchange_kind and endpoint keep their recorded case; model is
// folded to lower case so the grouping key is case-insensitive; is_stream is
// rendered through boolCountCaseSQL so SQLite's integer column and Postgres's
// boolean column both produce "true"/"false".
func (s *Store) bodySizeGroupExpr(dimension BodySizeDimension) string {
	switch dimension {
	case BodySizeDimensionExchangeKind:
		return "COALESCE(exchange_kind, '')"
	case BodySizeDimensionEndpoint:
		return "COALESCE(endpoint, '')"
	case BodySizeDimensionModel:
		return "LOWER(COALESCE(model, ''))"
	case BodySizeDimensionIsStream:
		return "CASE WHEN (" + s.boolCountCaseSQL("is_stream") + ") = 1 THEN 'true' ELSE 'false' END"
	default:
		return "''"
	}
}

func (s *Store) bodySizeFilterClauses(filter BodySizeFilter) ([]string, []any) {
	var (
		clauses []string
		args    []any
	)
	// SQLite stores recorded_at as variable-width text: "...T00:00:00Z" sorts
	// after "...T00:00:00.5Z" because 'Z' > '.', so an exact predicate would drop
	// valid rows in the boundary second (and an end-of-the-second bound with
	// nine fractional digits would drop the whole-second row). Widen the coarse
	// index-friendly range by two seconds on each side; the lexical inversion
	// only affects rows within one second, so no matching row is dropped.
	// QueryBodySizeDistribution then parses recorded_at and applies the exact
	// inclusive bound.
	if !filter.Since.IsZero() {
		clauses = append(clauses, "recorded_at >= ?")
		args = append(args, filter.Since.UTC().Add(-bodySizeTimeWiden).Format(timeLayout))
	}
	if !filter.Until.IsZero() {
		clauses = append(clauses, "recorded_at <= ?")
		args = append(args, filter.Until.UTC().Add(bodySizeTimeWiden).Format(timeLayout))
	}
	if len(filter.ExchangeKinds) > 0 {
		parts := make([]string, len(filter.ExchangeKinds))
		for index, kind := range filter.ExchangeKinds {
			parts[index] = "LOWER(COALESCE(exchange_kind, '')) = LOWER(?)"
			args = append(args, kind)
		}
		clauses = append(clauses, "("+strings.Join(parts, " OR ")+")")
	}
	if filter.Endpoint != "" {
		clauses = append(clauses, "LOWER(COALESCE(endpoint, '')) = LOWER(?)")
		args = append(args, filter.Endpoint)
	}
	if filter.Model != "" {
		clauses = append(clauses, "LOWER(COALESCE(model, '')) = LOWER(?)")
		args = append(args, filter.Model)
	}
	if filter.IsStream != nil {
		want := 0
		if *filter.IsStream {
			want = 1
		}
		clauses = append(clauses, s.boolCountCaseSQL("is_stream")+" = "+strconv.Itoa(want))
	}
	return clauses, args
}

// bodySizeTimeWiden is the safety margin on the coarse SQL recorded_at range.
// The lexical inversion between whole-second and fractional-second timeLayout
// strings can only affect rows within the same second, so two seconds on each
// side guarantees the Go-side exact filter sees every row that could match.
const bodySizeTimeWiden = 2 * time.Second

// bodySizeCanonicalKey renders the grouping values of one row as an
// unambiguous, deterministic string. It is used both as the in-memory map key
// and as the tie-breaker between groups with the same row count.
func bodySizeCanonicalKey(dimensions []BodySizeDimension, values []string) string {
	if len(dimensions) == 0 {
		return ""
	}
	var builder strings.Builder
	for index, dimension := range dimensions {
		if index > 0 {
			builder.WriteByte(';')
		}
		builder.WriteString(string(dimension))
		builder.WriteByte('=')
		builder.WriteString(strconv.Quote(values[index]))
	}
	return builder.String()
}

type bodySizeAggregate struct {
	keyMap       map[string]string
	canonicalKey string
	rows         int64
	values       [][]int64
}

// QueryBodySizeDistribution computes exact per-column body/header-size
// distributions from the indexed `logs` rows. It performs no writes and never
// reads a cassette.
//
// When a time bound is set, recorded_at is selected and the exact inclusive
// comparison is applied in Go after parsing it, because SQLite's variable-width
// timeLayout text does not order correctly lexicographically.
//
// Grouping values are the SQL expressions selected for the requested dimensions
// (see bodySizeGroupExpr): exchange_kind and endpoint keep their recorded case,
// model is lower-cased, and is_stream is "true"/"false". Rows are grouped in Go
// after one scan; Memory is one int64 per requested column per matching row plus
// one group-key string per row. Columns are returned in the requested order, and
// groups are ordered by Rows descending, then by canonical key ascending so ties
// are deterministic. When no rows match, TotalRows is 0 and Groups is a non-nil
// empty slice.
func (s *Store) QueryBodySizeDistribution(opts BodySizeOptions) (BodySizeReport, error) {
	if err := validateBodySizeOptions(opts); err != nil {
		return BodySizeReport{}, err
	}

	hasTimeBounds := !opts.Filter.Since.IsZero() || !opts.Filter.Until.IsZero()
	selectParts := make([]string, 0, len(opts.GroupBy)+len(opts.Columns)+1)
	for _, dimension := range opts.GroupBy {
		selectParts = append(selectParts, s.bodySizeGroupExpr(dimension))
	}
	for _, column := range opts.Columns {
		selectParts = append(selectParts, bodySizeColumnSQL[column])
	}
	if hasTimeBounds {
		selectParts = append(selectParts, "recorded_at")
	}

	clauses, args := s.bodySizeFilterClauses(opts.Filter)
	where := "1=1"
	if len(clauses) > 0 {
		where = strings.Join(clauses, " AND ")
	}

	rows, err := s.db.Query(
		`SELECT `+strings.Join(selectParts, ", ")+` FROM logs WHERE `+where,
		args...,
	)
	if err != nil {
		return BodySizeReport{}, fmt.Errorf("body size distribution: query: %w", err)
	}
	defer rows.Close()

	// Scan destinations are reused across rows; every value is copied into the
	// owning group's slice before the next rows.Scan overwrites them.
	scanDest := make([]any, len(opts.GroupBy)+len(opts.Columns))
	rowGroups := make([]string, len(opts.GroupBy))
	rowLengths := make([]int64, len(opts.Columns))
	for index := range opts.GroupBy {
		scanDest[index] = &rowGroups[index]
	}
	for index := range opts.Columns {
		scanDest[len(opts.GroupBy)+index] = &rowLengths[index]
	}
	var rowRecordedAt any
	if hasTimeBounds {
		scanDest = append(scanDest, &rowRecordedAt)
	}
	since := opts.Filter.Since.UTC()
	until := opts.Filter.Until.UTC()

	aggregates := make(map[string]*bodySizeAggregate)
	for rows.Next() {
		if err := rows.Scan(scanDest...); err != nil {
			return BodySizeReport{}, fmt.Errorf("body size distribution: scan: %w", err)
		}
		if hasTimeBounds {
			recordedAt, err := timeParseValue(rowRecordedAt)
			if err != nil {
				return BodySizeReport{}, fmt.Errorf("body size distribution: parse recorded_at: %w", err)
			}
			if !since.IsZero() && recordedAt.Before(since) {
				continue
			}
			if !until.IsZero() && recordedAt.After(until) {
				continue
			}
		}
		canonicalKey := bodySizeCanonicalKey(opts.GroupBy, rowGroups)
		aggregate, ok := aggregates[canonicalKey]
		if !ok {
			keyMap := make(map[string]string, len(opts.GroupBy))
			for index, dimension := range opts.GroupBy {
				keyMap[string(dimension)] = rowGroups[index]
			}
			aggregate = &bodySizeAggregate{
				keyMap:       keyMap,
				canonicalKey: canonicalKey,
				values:       make([][]int64, len(opts.Columns)),
			}
			aggregates[canonicalKey] = aggregate
		}
		aggregate.rows++
		for index, length := range rowLengths {
			aggregate.values[index] = append(aggregate.values[index], length)
		}
	}
	if err := rows.Err(); err != nil {
		return BodySizeReport{}, fmt.Errorf("body size distribution: rows: %w", err)
	}

	ordered := make([]*bodySizeAggregate, 0, len(aggregates))
	for _, aggregate := range aggregates {
		ordered = append(ordered, aggregate)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].rows != ordered[j].rows {
			return ordered[i].rows > ordered[j].rows
		}
		return ordered[i].canonicalKey < ordered[j].canonicalKey
	})

	report := BodySizeReport{
		TotalRows: 0,
		Groups:    make([]BodySizeGroup, 0, len(ordered)),
	}
	for _, aggregate := range ordered {
		report.TotalRows += aggregate.rows
		group := BodySizeGroup{
			Key:     aggregate.keyMap,
			Rows:    aggregate.rows,
			Columns: make([]BodySizeColumnStats, len(opts.Columns)),
		}
		for index, column := range opts.Columns {
			group.Columns[index] = bodySizeColumnStats(column, aggregate.values[index])
		}
		report.Groups = append(report.Groups, group)
	}
	return report, nil
}

// bodySizeColumnStats finishes one column's sample slice. It counts samples
// strictly greater than each threshold (a body exactly at the limit is accepted;
// only over-limit bodies are rejected, matching MaxBytesReader), sorts the slice
// ascending in place, and applies the same nearest-rank percentile rule as
// overviewPercentile: idx = ceil(p*n)-1, clamped to [0, n-1].
func bodySizeColumnStats(column BodySizeColumn, lengths []int64) BodySizeColumnStats {
	thresholds := BodySizeThresholds()
	stats := BodySizeColumnStats{
		Column:  column,
		Samples: int64(len(lengths)),
		Over:    make([]BodySizeThresholdCount, len(thresholds)),
	}
	for index, threshold := range thresholds {
		var count int64
		for _, length := range lengths {
			if length > threshold {
				count++
			}
		}
		ratio := 0.0
		if stats.Samples > 0 {
			ratio = float64(count) / float64(stats.Samples)
		}
		stats.Over[index] = BodySizeThresholdCount{
			ThresholdBytes: threshold,
			Count:          count,
			Ratio:          ratio,
		}
	}
	if len(lengths) == 0 {
		return stats
	}
	sort.Slice(lengths, func(i, j int) bool { return lengths[i] < lengths[j] })
	stats.P50 = bodySizeNearestRank(lengths, 0.50)
	stats.P90 = bodySizeNearestRank(lengths, 0.90)
	stats.P95 = bodySizeNearestRank(lengths, 0.95)
	stats.P99 = bodySizeNearestRank(lengths, 0.99)
	stats.P999 = bodySizeNearestRank(lengths, 0.999)
	maximum := lengths[len(lengths)-1]
	stats.Max = &maximum
	return stats
}

func bodySizeNearestRank(sorted []int64, percentile float64) *int64 {
	if len(sorted) == 0 {
		return nil
	}
	index := int(math.Ceil(float64(len(sorted))*percentile)) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	value := sorted[index]
	return &value
}
