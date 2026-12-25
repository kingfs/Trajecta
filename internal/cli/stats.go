package cli

import (
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/appdb"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/spf13/cobra"
)

// statsBodySizesOptions holds the resolved flags of `stats body-sizes`. The
// *Set fields record whether the operator supplied the flag explicitly, which
// is what tells `--window` apart from its default when custom bounds are given.
type statsBodySizesOptions struct {
	configPath   string
	format       string
	stdout       io.Writer
	window       string
	windowSet    bool
	since        string
	sinceSet     bool
	until        string
	untilSet     bool
	exchangeKind string
	endpoint     string
	model        string
	stream       string
	column       string
	columnSet    bool
	groupBy      string
}

// statsBodySizesQuery is the validated, fully resolved request handed to the
// store: the window bounds are already computed and the list flags normalized.
type statsBodySizesQuery struct {
	window        string
	since         time.Time
	until         time.Time
	filter        store.BodySizeFilter
	exchangeKinds []string
	endpoint      string
	model         string
	stream        *bool
	columns       []store.BodySizeColumn
	columnNames   []string
	groupBy       []store.BodySizeDimension
	groupByNames  []string
	thresholds    []int64
}

// statsBodySizesFilters is the echoed filter block of the JSON result. Stream
// is null when unfiltered, so the three states stay distinguishable.
type statsBodySizesFilters struct {
	ExchangeKinds []string `json:"exchange_kinds"`
	Endpoint      string   `json:"endpoint"`
	Model         string   `json:"model"`
	Stream        *bool    `json:"stream"`
}

// statsBodySizesGroup is the per-group result. Key values are strings except
// is_stream, which the contract exposes as a JSON boolean.
type statsBodySizesGroup struct {
	Key     map[string]any              `json:"key"`
	Rows    int64                       `json:"rows"`
	Columns []store.BodySizeColumnStats `json:"columns"`
}

// statsBodySizesResult is the command's machine-readable result. Every slice is
// non-nil so an empty report encodes as [] and never as null.
type statsBodySizesResult struct {
	Window          string                `json:"window"`
	Since           string                `json:"since,omitempty"`
	Until           string                `json:"until,omitempty"`
	Filters         statsBodySizesFilters `json:"filters"`
	GroupBy         []string              `json:"group_by"`
	Columns         []string              `json:"columns"`
	ThresholdsBytes []int64               `json:"thresholds_bytes"`
	TotalRows       int64                 `json:"total_rows"`
	Groups          []statsBodySizesGroup `json:"groups"`
}

const (
	statsBodySizesDefaultWindow  = "30d"
	statsBodySizesDefaultColumns = "req_body,res_body"
	statsBodySizesUsageWindow    = "--window must be one of: today, 24h, 7d, 30d, all"
	statsBodySizesUsageColumn    = "--column must be a comma-separated list of: req_body, res_body, req_header, res_header, all"
	statsBodySizesUsageGroupBy   = "--group-by must be a comma-separated list of: exchange_kind, endpoint, model, is_stream, all"
)

func newStatsCommand(runtime *Runtime) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "stats",
		Short:         "Read-only statistics reports over indexed logs",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return RequireSubcommand(cmd)
		},
	}
	cmd.AddCommand(newStatsBodySizesCommand(runtime))
	return cmd
}

func newStatsBodySizesCommand(runtime *Runtime) *cobra.Command {
	opts := statsBodySizesOptions{}
	cmd := &cobra.Command{
		Use:   "body-sizes",
		Short: "Report request/response body and header size distributions from indexed logs",
		Long: `Report the distribution of recorded request/response body lengths (and, when
selected, header lengths) from the indexed logs table.

This is a read-only, data-plane report: it reads the lengths the recorder wrote
for proxied traffic only. Management-plane traffic (the Monitor API and MCP) is
not part of the logs index and is not included. The command adds no table,
column or migration and changes no limit, recorded cassette or derived row.

By default the report covers the trailing 30 days and the request and response
body sizes. --window today and --window 24h both mean the trailing 24 hours
(matching the Monitor's rolling analytics windows, not local midnight); 7d and
30d are trailing 7/30 days; all has no lower bound. --since and --until replace
the window with explicit inclusive bounds. A date-only boundary is interpreted
in UTC: --since at 00:00:00Z and --until at 23:59:59.999999999Z.

Threshold counts are strict at 1, 8, 16, 32 and 64 MiB: a length counts toward a
threshold only when it is greater than that threshold (for example, exactly
1048576 bytes is not over 1 MiB). Groups are ordered by row count (descending)
and then by key. Percentiles are nearest-rank values over the matching rows;
zero-length samples are included.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.configPath = runtime.ConfigPath()
			opts.format = runtime.OutputFormat()
			opts.stdout = cmd.OutOrStdout()
			opts.windowSet = cmd.Flags().Changed("window")
			opts.sinceSet = cmd.Flags().Changed("since")
			opts.untilSet = cmd.Flags().Changed("until")
			opts.columnSet = cmd.Flags().Changed("column")
			query, err := resolveStatsBodySizes(opts, time.Now().UTC())
			if err != nil {
				return err
			}
			return RunCode(func() int {
				return runStatsBodySizes(opts, query)
			})
		},
	}
	cmd.Flags().StringVar(&opts.window, "window", statsBodySizesDefaultWindow, "Rolling window: today or 24h (trailing 24 hours), 7d, 30d, or all (no lower bound)")
	cmd.Flags().StringVar(&opts.since, "since", "", "Custom inclusive lower bound (RFC3339 or YYYY-MM-DD in UTC); selects the custom window")
	cmd.Flags().StringVar(&opts.until, "until", "", "Custom inclusive upper bound (RFC3339 or YYYY-MM-DD in UTC); selects the custom window")
	cmd.Flags().StringVar(&opts.exchangeKind, "exchange-kind", "", "Comma-separated exact exchange kinds (case-insensitive); use none to select the empty kind; an unset flag means all")
	cmd.Flags().StringVar(&opts.endpoint, "endpoint", "", "Exact endpoint filter (case-insensitive); empty means all")
	cmd.Flags().StringVar(&opts.model, "model", "", "Exact model filter (case-insensitive); empty means all")
	cmd.Flags().StringVar(&opts.stream, "stream", "", "Streaming filter: true or false; empty means all")
	cmd.Flags().StringVar(&opts.column, "column", statsBodySizesDefaultColumns, "Comma-separated size columns: req_body, res_body, req_header, res_header, all")
	cmd.Flags().StringVar(&opts.groupBy, "group-by", "", "Comma-separated grouping dimensions: exchange_kind, endpoint, model, is_stream, all")
	return cmd
}

// resolveStatsBodySizes validates every flag and turns it into the store query.
// A malformed invocation is an exit-3 usage error naming the offending flag.
func resolveStatsBodySizes(opts statsBodySizesOptions, now time.Time) (statsBodySizesQuery, error) {
	query := statsBodySizesQuery{}
	now = now.UTC()

	custom := opts.sinceSet || opts.untilSet
	if opts.windowSet && custom {
		return query, UsageError("--window cannot be combined with --since or --until", "window")
	}

	window := strings.ToLower(strings.TrimSpace(opts.window))
	if window == "" && opts.windowSet {
		return query, UsageError(statsBodySizesUsageWindow, "window")
	}
	if window == "" {
		window = statsBodySizesDefaultWindow
	}
	switch window {
	case "today", "24h", "7d", "30d", "all":
	default:
		return query, UsageError(statsBodySizesUsageWindow, "window")
	}

	if custom {
		query.window = "custom"
		if opts.sinceSet {
			since, err := parseStatsBodySizesTime(opts.since, "since", false)
			if err != nil {
				return query, err
			}
			query.since = since
		}
		if opts.untilSet {
			until, err := parseStatsBodySizesTime(opts.until, "until", true)
			if err != nil {
				return query, err
			}
			query.until = until
		}
		if !query.since.IsZero() && !query.until.IsZero() && query.since.After(query.until) {
			return query, UsageError("--since must not be after --until", "since")
		}
	} else {
		query.window = window
		switch window {
		case "all":
			// Both bounds stay zero: no lower and no upper bound.
		case "today", "24h":
			query.until = now
			query.since = now.Add(-24 * time.Hour)
		case "7d":
			query.until = now
			query.since = now.Add(-7 * 24 * time.Hour)
		case "30d":
			query.until = now
			query.since = now.Add(-30 * 24 * time.Hour)
		}
	}

	exchangeKinds := parseStatsBodySizesExchangeKinds(opts.exchangeKind)
	query.exchangeKinds = exchangeKinds
	query.endpoint = strings.TrimSpace(opts.endpoint)
	query.model = strings.TrimSpace(opts.model)

	stream, err := parseStatsBodySizesStream(opts.stream)
	if err != nil {
		return query, err
	}
	query.stream = stream

	if opts.columnSet && strings.TrimSpace(opts.column) == "" {
		return query, UsageError(statsBodySizesUsageColumn, "column")
	}
	columns, columnNames, err := parseStatsBodySizesColumns(opts.column)
	if err != nil {
		return query, err
	}
	query.columns = columns
	query.columnNames = columnNames

	groupBy, groupByNames, err := parseStatsBodySizesGroupBy(opts.groupBy)
	if err != nil {
		return query, err
	}
	query.groupBy = groupBy
	query.groupByNames = groupByNames

	query.thresholds = store.BodySizeThresholds()
	query.filter = store.BodySizeFilter{
		Since:         query.since,
		Until:         query.until,
		ExchangeKinds: exchangeKinds,
		Endpoint:      query.endpoint,
		Model:         query.model,
		IsStream:      query.stream,
	}
	return query, nil
}

// parseStatsBodySizesTime accepts a full RFC3339 timestamp or a date-only
// YYYY-MM-DD value interpreted in UTC. A date-only --until becomes the last
// nanosecond of that day so the bound stays inclusive.
func parseStatsBodySizesTime(raw string, field string, endOfDay bool) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, UsageError("--"+field+" must not be empty", field)
	}
	var parsed time.Time
	if dateOnly, err := time.Parse("2006-01-02", value); err == nil {
		if endOfDay {
			parsed = time.Date(dateOnly.Year(), dateOnly.Month(), dateOnly.Day(), 23, 59, 59, 999999999, time.UTC)
		} else {
			parsed = dateOnly.UTC()
		}
	} else {
		parsedTime, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}, UsageError("--"+field+" must be an RFC3339 timestamp or YYYY-MM-DD date, for example 2026-11-01T08:00:00Z", field)
		}
		parsed = parsedTime.UTC()
	}
	// BodySizeFilter uses the zero time to mean "no bound", and the Postgres
	// coarse range below widens by two seconds; year 1 would either collapse to
	// that sentinel or widen into year 0, which Postgres rejects.
	if parsed.Year() < 2 {
		return time.Time{}, UsageError("--"+field+" must be in year 2 or later", field)
	}
	return parsed, nil
}

// parseStatsBodySizesExchangeKinds normalizes the comma-separated exact kinds.
// The special spellings none and empty select the empty exchange kind; an empty
// flag returns an empty non-nil slice meaning all kinds.
func parseStatsBodySizesExchangeKinds(raw string) []string {
	out := make([]string, 0)
	seen := map[string]struct{}{}
	for _, token := range strings.Split(raw, ",") {
		value := strings.ToLower(strings.TrimSpace(token))
		if value == "" {
			continue
		}
		if value == "none" || value == "empty" {
			value = ""
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func parseStatsBodySizesStream(raw string) (*bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return nil, nil
	case "true":
		value := true
		return &value, nil
	case "false":
		value := false
		return &value, nil
	default:
		return nil, UsageError("--stream must be true or false", "stream")
	}
}

// parseStatsBodySizesColumns expands and dedupes the selected size columns,
// preserving the order the operator asked for. All expands to the four columns.
func parseStatsBodySizesColumns(raw string) ([]store.BodySizeColumn, []string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		value = statsBodySizesDefaultColumns
	}
	columns := make([]store.BodySizeColumn, 0, 4)
	names := make([]string, 0, 4)
	seen := map[store.BodySizeColumn]struct{}{}
	add := func(column store.BodySizeColumn) {
		if _, ok := seen[column]; ok {
			return
		}
		seen[column] = struct{}{}
		columns = append(columns, column)
		names = append(names, string(column))
	}
	for _, token := range strings.Split(value, ",") {
		switch strings.ToLower(strings.TrimSpace(token)) {
		case "":
			continue
		case "all":
			add(store.BodySizeColumnReqBody)
			add(store.BodySizeColumnResBody)
			add(store.BodySizeColumnReqHeader)
			add(store.BodySizeColumnResHeader)
		case string(store.BodySizeColumnReqBody):
			add(store.BodySizeColumnReqBody)
		case string(store.BodySizeColumnResBody):
			add(store.BodySizeColumnResBody)
		case string(store.BodySizeColumnReqHeader):
			add(store.BodySizeColumnReqHeader)
		case string(store.BodySizeColumnResHeader):
			add(store.BodySizeColumnResHeader)
		default:
			return nil, nil, UsageError(statsBodySizesUsageColumn, "column")
		}
	}
	if len(columns) == 0 {
		return nil, nil, UsageError(statsBodySizesUsageColumn, "column")
	}
	return columns, names, nil
}

// parseStatsBodySizesGroupBy expands and dedupes the grouping dimensions,
// preserving the order the operator asked for. An empty flag means one
// aggregate group.
func parseStatsBodySizesGroupBy(raw string) ([]store.BodySizeDimension, []string, error) {
	groupBy := make([]store.BodySizeDimension, 0, 4)
	names := make([]string, 0, 4)
	seen := map[store.BodySizeDimension]struct{}{}
	add := func(dimension store.BodySizeDimension) {
		if _, ok := seen[dimension]; ok {
			return
		}
		seen[dimension] = struct{}{}
		groupBy = append(groupBy, dimension)
		names = append(names, string(dimension))
	}
	for _, token := range strings.Split(raw, ",") {
		switch strings.ToLower(strings.TrimSpace(token)) {
		case "":
			continue
		case "all":
			add(store.BodySizeDimensionExchangeKind)
			add(store.BodySizeDimensionEndpoint)
			add(store.BodySizeDimensionModel)
			add(store.BodySizeDimensionIsStream)
		case string(store.BodySizeDimensionExchangeKind):
			add(store.BodySizeDimensionExchangeKind)
		case string(store.BodySizeDimensionEndpoint):
			add(store.BodySizeDimensionEndpoint)
		case string(store.BodySizeDimensionModel):
			add(store.BodySizeDimensionModel)
		case string(store.BodySizeDimensionIsStream):
			add(store.BodySizeDimensionIsStream)
		default:
			return nil, nil, UsageError(statsBodySizesUsageGroupBy, "group-by")
		}
	}
	return groupBy, names, nil
}

func runStatsBodySizes(opts statsBodySizesOptions, query statsBodySizesQuery) int {
	cfg, err := config.Load(opts.configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", opts.configPath, "error", err)
		return 1
	}
	traceStore, err := appdb.Open(cfg)
	if err != nil {
		slog.Error("Failed to initialize trace store", "error", err)
		return 1
	}
	defer traceStore.Close()

	report, err := traceStore.QueryBodySizeDistribution(store.BodySizeOptions{
		Filter:  query.filter,
		Columns: query.columns,
		GroupBy: query.groupBy,
	})
	if err != nil {
		slog.Error("Failed to query body size distribution", "error", err)
		return 1
	}

	result := buildStatsBodySizesResult(query, report)
	if err := WriteResult(stdoutOrDefault(opts.stdout), opts.format, "stats.body-sizes", result, func(w io.Writer) error {
		return writeStatsBodySizesText(w, result)
	}); err != nil {
		slog.Error("Write command result failed", "error", err)
		return 1
	}
	return 0
}

// buildStatsBodySizesResult merges the resolved request metadata with the store
// report and converts the string-encoded is_stream group key back to a boolean.
func buildStatsBodySizesResult(query statsBodySizesQuery, report store.BodySizeReport) statsBodySizesResult {
	result := statsBodySizesResult{
		Window: query.window,
		Filters: statsBodySizesFilters{
			ExchangeKinds: append([]string{}, query.exchangeKinds...),
			Endpoint:      query.endpoint,
			Model:         query.model,
			Stream:        query.stream,
		},
		GroupBy:         append([]string{}, query.groupByNames...),
		Columns:         append([]string{}, query.columnNames...),
		ThresholdsBytes: append([]int64{}, query.thresholds...),
		TotalRows:       report.TotalRows,
		Groups:          make([]statsBodySizesGroup, 0, len(report.Groups)),
	}
	if !query.since.IsZero() {
		result.Since = query.since.UTC().Format(time.RFC3339Nano)
	}
	if !query.until.IsZero() {
		result.Until = query.until.UTC().Format(time.RFC3339Nano)
	}
	for _, group := range report.Groups {
		key := make(map[string]any, len(group.Key))
		for dimension, value := range group.Key {
			if dimension == string(store.BodySizeDimensionIsStream) {
				key[dimension] = value == "true"
				continue
			}
			key[dimension] = value
		}
		columns := group.Columns
		if columns == nil {
			columns = []store.BodySizeColumnStats{}
		}
		result.Groups = append(result.Groups, statsBodySizesGroup{
			Key:     key,
			Rows:    group.Rows,
			Columns: columns,
		})
	}
	return result
}

// writeStatsBodySizesText renders the deterministic human-readable report. It
// reads only the computed bounds stored on the result, never the clock, so two
// renderings of the same result are byte-identical.
func writeStatsBodySizesText(w io.Writer, result statsBodySizesResult) error {
	fmt.Fprintln(w, "stats body-sizes")
	fmt.Fprintf(w, "window: %s\n", result.Window)
	if result.Since != "" {
		fmt.Fprintf(w, "since: %s\n", result.Since)
	}
	if result.Until != "" {
		fmt.Fprintf(w, "until: %s\n", result.Until)
	}
	fmt.Fprintf(w, "filters.exchange_kinds: %s\n", statsFormatExchangeKinds(result.Filters.ExchangeKinds))
	fmt.Fprintf(w, "filters.endpoint: %s\n", statsFormatOptionalString(result.Filters.Endpoint))
	fmt.Fprintf(w, "filters.model: %s\n", statsFormatOptionalString(result.Filters.Model))
	if result.Filters.Stream == nil {
		fmt.Fprintln(w, "filters.stream: (all)")
	} else {
		fmt.Fprintf(w, "filters.stream: %t\n", *result.Filters.Stream)
	}
	fmt.Fprintf(w, "group_by: %s\n", statsFormatList(result.GroupBy, "(none)"))
	fmt.Fprintf(w, "columns: %s\n", statsFormatList(result.Columns, "(none)"))
	fmt.Fprintf(w, "thresholds_bytes: %s\n", statsFormatInt64List(result.ThresholdsBytes))
	fmt.Fprintf(w, "total_rows: %d\n", result.TotalRows)
	if len(result.Groups) == 0 {
		fmt.Fprintln(w, "no rows matched the requested window and filters")
		return nil
	}
	for index, group := range result.Groups {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "group %d: %s\n", index+1, statsFormatGroupKey(group.Key, result.GroupBy))
		fmt.Fprintf(w, "  rows: %d\n", group.Rows)
		for _, column := range group.Columns {
			fmt.Fprintf(w, "  column %s: samples=%d\n", column.Column, column.Samples)
			fmt.Fprintf(w, "    p50: %s\n", statsFormatPercentile(column.P50))
			fmt.Fprintf(w, "    p90: %s\n", statsFormatPercentile(column.P90))
			fmt.Fprintf(w, "    p95: %s\n", statsFormatPercentile(column.P95))
			fmt.Fprintf(w, "    p99: %s\n", statsFormatPercentile(column.P99))
			fmt.Fprintf(w, "    p99.9: %s\n", statsFormatPercentile(column.P999))
			fmt.Fprintf(w, "    max: %s\n", statsFormatPercentile(column.Max))
			for _, over := range column.Over {
				fmt.Fprintf(w, "    >%s: %d (%.2f%%)\n", statsHumanBytes(over.ThresholdBytes), over.Count, over.Ratio*100)
			}
		}
	}
	return nil
}

func statsFormatPercentile(value *int64) string {
	if value == nil {
		return "n/a"
	}
	return fmt.Sprintf("%d bytes (%s)", *value, statsHumanBytes(*value))
}

// statsHumanBytes renders a byte count with binary units for readability while
// the caller still prints the exact byte value alongside it.
func statsHumanBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.2f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.2f MiB", float64(n)/(1<<20))
	}
}

func statsFormatOptionalString(value string) string {
	if value == "" {
		return "(all)"
	}
	return value
}

func statsFormatExchangeKinds(kinds []string) string {
	if len(kinds) == 0 {
		return "(all)"
	}
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		if kind == "" {
			parts = append(parts, `""`)
			continue
		}
		parts = append(parts, kind)
	}
	return strings.Join(parts, ", ")
}

func statsFormatList(values []string, empty string) string {
	if len(values) == 0 {
		return empty
	}
	return strings.Join(values, ", ")
}

func statsFormatInt64List(values []int64) string {
	if len(values) == 0 {
		return "(none)"
	}
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, strconv.FormatInt(value, 10))
	}
	return strings.Join(parts, ", ")
}

// statsFormatGroupKey prints only the grouped dimensions in the requested order;
// an un-grouped report renders as (all). The is_stream boolean prints as true or
// false.
func statsFormatGroupKey(key map[string]any, groupBy []string) string {
	if len(groupBy) == 0 {
		return "(all)"
	}
	parts := make([]string, 0, len(groupBy))
	for _, dimension := range groupBy {
		value := key[dimension]
		switch typed := value.(type) {
		case bool:
			parts = append(parts, fmt.Sprintf("%s=%t", dimension, typed))
		case string:
			if typed == "" {
				parts = append(parts, fmt.Sprintf("%s=\"\"", dimension))
				continue
			}
			parts = append(parts, fmt.Sprintf("%s=%s", dimension, typed))
		default:
			parts = append(parts, fmt.Sprintf("%s=%v", dimension, typed))
		}
	}
	return strings.Join(parts, ", ")
}
