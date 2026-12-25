package cli

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type statsTestRow struct {
	name         string
	recordedAt   time.Time
	exchangeKind string
	endpoint     string
	model        string
	isStream     bool
	reqHeader    int64
	reqBody      int64
	resHeader    int64
	resBody      int64
}

func writeStatsCLILog(t *testing.T, st *store.Store, dir string, row statsTestRow) {
	t.Helper()
	path := filepath.Join(dir, row.name+".http")
	if err := os.WriteFile(path, []byte("cassette:"+row.name), 0o644); err != nil {
		t.Fatalf("write cassette %s: %v", row.name, err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:    row.name,
			Time:         row.recordedAt.UTC(),
			Model:        row.model,
			Provider:     "openai_compatible",
			Endpoint:     row.endpoint,
			URL:          row.endpoint,
			Method:       http.MethodPost,
			StatusCode:   http.StatusOK,
			ExchangeKind: row.exchangeKind,
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: row.reqHeader,
			ReqBodyLen:   row.reqBody,
			ResHeaderLen: row.resHeader,
			ResBodyLen:   row.resBody,
			IsStream:     row.isStream,
		},
	}
	if err := st.UpsertLogWithGrouping(path, header, store.GroupingInfo{SessionID: "stats-" + row.name, SessionSource: "test"}); err != nil {
		t.Fatalf("upsert log %s: %v", row.name, err)
	}
}

// seedStatsBodySizeLogs builds a temporary SQLite application database with the
// given indexed rows and returns the config path the CLI should open.
func seedStatsBodySizeLogs(t *testing.T, rows []statsTestRow) string {
	t.Helper()
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	for _, row := range rows {
		writeStatsCLILog(t, st, dir, row)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	return configPath
}

func runStatsBodySizesCLI(t *testing.T, configPath string, args ...string) (int, string, string) {
	t.Helper()
	full := []string{"--config", configPath, "--format", "json", "stats", "body-sizes"}
	full = append(full, args...)
	return captureRunOutput(t, full)
}

func decodeStatsBodySizesResult(t *testing.T, stdout string) map[string]any {
	t.Helper()
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(stdout) error = %v; stdout=%s", err, stdout)
	}
	if !envelope.OK {
		t.Fatalf("stats body-sizes envelope ok=false; stdout=%s", stdout)
	}
	if envelope.Result == nil {
		t.Fatalf("stats body-sizes result is nil; stdout=%s", stdout)
	}
	return envelope.Result
}

func statsGroupsOf(t *testing.T, result map[string]any) []map[string]any {
	t.Helper()
	raw, ok := result["groups"].([]any)
	if !ok {
		t.Fatalf("groups = %#v, want JSON array", result["groups"])
	}
	groups := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		group, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("groups[%d] = %#v, want object", index, item)
		}
		groups = append(groups, group)
	}
	return groups
}

func statsGroupColumnsOf(t *testing.T, group map[string]any) []map[string]any {
	t.Helper()
	raw, ok := group["columns"].([]any)
	if !ok {
		t.Fatalf("group columns = %#v, want JSON array", group["columns"])
	}
	columns := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		column, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("columns[%d] = %#v, want object", index, item)
		}
		columns = append(columns, column)
	}
	return columns
}

func statsNumber(t *testing.T, value any, label string) int64 {
	t.Helper()
	number, ok := value.(float64)
	if !ok {
		t.Fatalf("%s = %#v (%T), want JSON number", label, value, value)
	}
	return int64(number)
}

func statsString(t *testing.T, value any, label string) string {
	t.Helper()
	text, ok := value.(string)
	if !ok {
		t.Fatalf("%s = %#v (%T), want JSON string", label, value, value)
	}
	return text
}

// statsMainRows is the shared five-row fixture. req_body covers a zero-length
// sample, the exact 1 MiB boundary, 1 MiB+1, 8 MiB+1 and the exact 16 MiB
// boundary; res_body includes a zero-length sample and a small spread.
func statsMainRows() ([]statsTestRow, time.Time) {
	base := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	return []statsTestRow{
		{name: "r1", recordedAt: base, exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", isStream: false, reqHeader: 200, reqBody: 0, resHeader: 300, resBody: 100},
		{name: "r2", recordedAt: base.Add(time.Minute), exchangeKind: "model", endpoint: "/v1/chat/completions", model: "GPT-5", isStream: true, reqHeader: 100, reqBody: 1 << 20, resHeader: 400, resBody: 2048},
		{name: "r3", recordedAt: base.Add(2 * time.Minute), exchangeKind: "model", endpoint: "/v1/messages", model: "claude-sonnet", isStream: false, reqHeader: 150, reqBody: (1 << 20) + 1, resHeader: 0, resBody: 0},
		{name: "r4", recordedAt: base.Add(3 * time.Minute), exchangeKind: "client", endpoint: "/v1/responses", model: "gpt-5-mini", isStream: true, reqHeader: 50, reqBody: (8 << 20) + 1, resHeader: 100, resBody: 500},
		{name: "r5", recordedAt: base.Add(4 * time.Minute), exchangeKind: "", endpoint: "/v1/messages", model: "claude-sonnet", isStream: true, reqHeader: 50, reqBody: 16 << 20, resHeader: 50, resBody: 1024},
	}, base
}

func TestStatsBodySizesResolveWindows(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 123456789, time.UTC)
	day := 24 * time.Hour

	t.Run("rolling windows", func(t *testing.T) {
		cases := []struct {
			window    string
			wantSince time.Time
			wantUntil time.Time
		}{
			{"30d", now.Add(-30 * day), now},
			{"7d", now.Add(-7 * day), now},
			{"24h", now.Add(-day), now},
			{"today", now.Add(-day), now},
			{"all", time.Time{}, time.Time{}},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.window, func(t *testing.T) {
				query, err := resolveStatsBodySizes(statsBodySizesOptions{window: tc.window, windowSet: true}, now)
				if err != nil {
					t.Fatalf("resolveStatsBodySizes() error = %v", err)
				}
				if query.window != tc.window {
					t.Fatalf("window = %q, want %q", query.window, tc.window)
				}
				if !query.since.Equal(tc.wantSince) || !query.until.Equal(tc.wantUntil) {
					t.Fatalf("bounds = [%v, %v], want [%v, %v]", query.since, query.until, tc.wantSince, tc.wantUntil)
				}
				if !query.filter.Since.Equal(tc.wantSince) || !query.filter.Until.Equal(tc.wantUntil) {
					t.Fatalf("filter bounds = [%v, %v], want [%v, %v]", query.filter.Since, query.filter.Until, tc.wantSince, tc.wantUntil)
				}
			})
		}
	})

	t.Run("defaults and case-insensitive window", func(t *testing.T) {
		query, err := resolveStatsBodySizes(statsBodySizesOptions{}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes() error = %v", err)
		}
		if query.window != "30d" || !query.since.Equal(now.Add(-30*day)) || !query.until.Equal(now) {
			t.Fatalf("default query = %+v", query)
		}
		query, err = resolveStatsBodySizes(statsBodySizesOptions{window: "7D", windowSet: true}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes(7D) error = %v", err)
		}
		if query.window != "7d" {
			t.Fatalf("window = %q, want normalized 7d", query.window)
		}
	})

	t.Run("custom bounds", func(t *testing.T) {
		query, err := resolveStatsBodySizes(statsBodySizesOptions{
			window:    "30d",
			windowSet: false,
			since:     "2026-06-15",
			sinceSet:  true,
			until:     "2026-06-16",
			untilSet:  true,
		}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes() error = %v", err)
		}
		if query.window != "custom" {
			t.Fatalf("window = %q, want custom", query.window)
		}
		wantSince := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
		wantUntil := time.Date(2026, 6, 16, 23, 59, 59, 999999999, time.UTC)
		if !query.since.Equal(wantSince) || !query.until.Equal(wantUntil) {
			t.Fatalf("bounds = [%v, %v], want [%v, %v]", query.since, query.until, wantSince, wantUntil)
		}

		query, err = resolveStatsBodySizes(statsBodySizesOptions{
			since:    "2026-06-15T08:00:00+08:00",
			sinceSet: true,
			until:    "2026-06-16T12:00:00.5Z",
			untilSet: true,
		}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes(RFC3339) error = %v", err)
		}
		if !query.since.Equal(time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("since = %v, want offset converted to UTC", query.since)
		}
		if !query.until.Equal(time.Date(2026, 6, 16, 12, 0, 0, 500000000, time.UTC)) {
			t.Fatalf("until = %v, want 12:00:00.5Z", query.until)
		}
	})

	t.Run("open custom sides", func(t *testing.T) {
		query, err := resolveStatsBodySizes(statsBodySizesOptions{since: "2026-06-15", sinceSet: true}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes(since only) error = %v", err)
		}
		if query.window != "custom" || !query.until.IsZero() || !query.filter.Until.IsZero() {
			t.Fatalf("since-only custom query = %+v", query)
		}
		query, err = resolveStatsBodySizes(statsBodySizesOptions{until: "2026-06-16", untilSet: true}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes(until only) error = %v", err)
		}
		if query.window != "custom" || !query.since.IsZero() || !query.filter.Since.IsZero() {
			t.Fatalf("until-only custom query = %+v", query)
		}
	})

	t.Run("normalized list flags", func(t *testing.T) {
		query, err := resolveStatsBodySizes(statsBodySizesOptions{
			window:       "all",
			windowSet:    true,
			exchangeKind: "client,NONE,Empty,CLIENT,model",
			endpoint:     " /v1/chat/completions ",
			model:        " GPT-5 ",
			stream:       "TRUE",
			column:       "res_body,res_body,all",
			groupBy:      "endpoint,model,ENDPOINT,all",
		}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes() error = %v", err)
		}
		wantKinds := []string{"client", "", "model"}
		if len(query.exchangeKinds) != len(wantKinds) {
			t.Fatalf("exchangeKinds = %#v, want %#v", query.exchangeKinds, wantKinds)
		}
		for index := range wantKinds {
			if query.exchangeKinds[index] != wantKinds[index] {
				t.Fatalf("exchangeKinds = %#v, want %#v", query.exchangeKinds, wantKinds)
			}
		}
		if query.endpoint != "/v1/chat/completions" || query.model != "GPT-5" {
			t.Fatalf("endpoint/model = %q/%q, want trimmed values", query.endpoint, query.model)
		}
		if query.stream == nil || !*query.stream {
			t.Fatalf("stream = %v, want true", query.stream)
		}
		wantColumns := []string{"res_body", "req_body", "req_header", "res_header"}
		if strings.Join(query.columnNames, ",") != strings.Join(wantColumns, ",") {
			t.Fatalf("columnNames = %#v, want %#v", query.columnNames, wantColumns)
		}
		wantGroupBy := []string{"endpoint", "model", "exchange_kind", "is_stream"}
		if strings.Join(query.groupByNames, ",") != strings.Join(wantGroupBy, ",") {
			t.Fatalf("groupByNames = %#v, want %#v", query.groupByNames, wantGroupBy)
		}
		if got := store.BodySizeThresholds(); len(query.thresholds) != len(got) {
			t.Fatalf("thresholds = %v, want %v", query.thresholds, got)
		}
	})

	t.Run("defaults for column, group-by and exchange kinds", func(t *testing.T) {
		query, err := resolveStatsBodySizes(statsBodySizesOptions{}, now)
		if err != nil {
			t.Fatalf("resolveStatsBodySizes() error = %v", err)
		}
		if strings.Join(query.columnNames, ",") != "req_body,res_body" {
			t.Fatalf("default columns = %#v", query.columnNames)
		}
		if query.groupByNames == nil || len(query.groupByNames) != 0 {
			t.Fatalf("default group_by = %#v, want non-nil empty", query.groupByNames)
		}
		if query.exchangeKinds == nil || len(query.exchangeKinds) != 0 {
			t.Fatalf("default exchange kinds = %#v, want non-nil empty", query.exchangeKinds)
		}
		if query.stream != nil {
			t.Fatalf("default stream = %v, want nil", query.stream)
		}
	})
}

func TestStatsBodySizesResolveErrors(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		opts  statsBodySizesOptions
		field string
	}{
		{"invalid window", statsBodySizesOptions{window: "1y", windowSet: true}, "window"},
		{"empty window", statsBodySizesOptions{window: "", windowSet: true}, "window"},
		{"window with since", statsBodySizesOptions{window: "7d", windowSet: true, since: "2026-06-15", sinceSet: true}, "window"},
		{"window with until", statsBodySizesOptions{window: "all", windowSet: true, until: "2026-06-15", untilSet: true}, "window"},
		{"since after until", statsBodySizesOptions{since: "2026-06-16", sinceSet: true, until: "2026-06-15", untilSet: true}, "since"},
		{"same instant is allowed", statsBodySizesOptions{}, ""},
		{"invalid since", statsBodySizesOptions{since: "yesterday", sinceSet: true}, "since"},
		{"invalid until", statsBodySizesOptions{until: "2026-13-01", untilSet: true}, "until"},
		{"empty since", statsBodySizesOptions{since: "", sinceSet: true}, "since"},
		{"empty until", statsBodySizesOptions{until: "   ", untilSet: true}, "until"},
		{"invalid stream", statsBodySizesOptions{stream: "maybe"}, "stream"},
		{"invalid column", statsBodySizesOptions{column: "req_body,nope"}, "column"},
		{"empty explicit column", statsBodySizesOptions{column: "  ", columnSet: true}, "column"},
		{"invalid group-by", statsBodySizesOptions{groupBy: "endpoint,nope"}, "group-by"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if tc.field == "" {
				// Equal since/until is a valid inclusive point window.
				opts := tc.opts
				opts.since, opts.sinceSet = "2026-06-15", true
				opts.until, opts.untilSet = "2026-06-15", true
				if _, err := resolveStatsBodySizes(opts, now); err != nil {
					t.Fatalf("resolveStatsBodySizes() error = %v, want nil", err)
				}
				return
			}
			_, err := resolveStatsBodySizes(tc.opts, now)
			if err == nil {
				t.Fatal("resolveStatsBodySizes() error = nil, want usage error")
			}
			var exit ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("error = %v (%T), want ExitError", err, err)
			}
			if exit.code != ExitCodeUsage || exit.category != ErrorCategoryUsage {
				t.Fatalf("exit = %+v, want usage exit 3", exit)
			}
			if exit.field != tc.field {
				t.Fatalf("field = %q, want %q (error=%v)", exit.field, tc.field, err)
			}
		})
	}
}

func TestStatsBodySizesDefaultReportJSONShape(t *testing.T) {
	rows, _ := statsMainRows()
	configPath := seedStatsBodySizeLogs(t, rows)

	code, stdout, stderr := runStatsBodySizesCLI(t, configPath, "--since", "2026-06-15", "--until", "2026-06-15")
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr=%s stdout=%s", code, stderr, stdout)
	}
	result := decodeStatsBodySizesResult(t, stdout)

	if got := statsString(t, result["window"], "window"); got != "custom" {
		t.Fatalf("window = %q, want custom", got)
	}
	if got := statsString(t, result["since"], "since"); got != "2026-06-15T00:00:00Z" {
		t.Fatalf("since = %q", got)
	}
	if got := statsString(t, result["until"], "until"); got != "2026-06-15T23:59:59.999999999Z" {
		t.Fatalf("until = %q", got)
	}

	filters, ok := result["filters"].(map[string]any)
	if !ok {
		t.Fatalf("filters = %#v, want object", result["filters"])
	}
	kinds, ok := filters["exchange_kinds"].([]any)
	if !ok || kinds == nil || len(kinds) != 0 {
		t.Fatalf("filters.exchange_kinds = %#v, want non-nil empty array", filters["exchange_kinds"])
	}
	if got := statsString(t, filters["endpoint"], "filters.endpoint"); got != "" {
		t.Fatalf("filters.endpoint = %q, want empty", got)
	}
	if got := statsString(t, filters["model"], "filters.model"); got != "" {
		t.Fatalf("filters.model = %q, want empty", got)
	}
	if stream, present := filters["stream"]; !present || stream != nil {
		t.Fatalf("filters.stream = %#v, want present null", filters["stream"])
	}

	groupBy, ok := result["group_by"].([]any)
	if !ok || groupBy == nil || len(groupBy) != 0 {
		t.Fatalf("group_by = %#v, want non-nil empty array", result["group_by"])
	}
	columns := statsStringList(t, result["columns"], "columns")
	if strings.Join(columns, ",") != "req_body,res_body" {
		t.Fatalf("columns = %#v", columns)
	}
	thresholds := statsIntList(t, result["thresholds_bytes"], "thresholds_bytes")
	wantThresholds := []int64{1 << 20, 8 << 20, 16 << 20, 32 << 20, 64 << 20}
	if len(thresholds) != len(wantThresholds) {
		t.Fatalf("thresholds_bytes = %v, want %v", thresholds, wantThresholds)
	}
	for index := range wantThresholds {
		if thresholds[index] != wantThresholds[index] {
			t.Fatalf("thresholds_bytes = %v, want %v", thresholds, wantThresholds)
		}
	}
	if got := statsNumber(t, result["total_rows"], "total_rows"); got != 5 {
		t.Fatalf("total_rows = %d, want 5", got)
	}

	groups := statsGroupsOf(t, result)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	group := groups[0]
	key, ok := group["key"].(map[string]any)
	if !ok || key == nil || len(key) != 0 {
		t.Fatalf("group key = %#v, want empty object", group["key"])
	}
	if got := statsNumber(t, group["rows"], "group rows"); got != 5 {
		t.Fatalf("group rows = %d, want 5", got)
	}
	groupColumns := statsGroupColumnsOf(t, group)
	if len(groupColumns) != 2 {
		t.Fatalf("group columns = %d, want 2", len(groupColumns))
	}

	reqBody := groupColumns[0]
	if got := statsString(t, reqBody["column"], "column"); got != "req_body" {
		t.Fatalf("column = %q, want req_body", got)
	}
	if got := statsNumber(t, reqBody["samples"], "req_body samples"); got != 5 {
		t.Fatalf("req_body samples = %d, want 5", got)
	}
	wantReqPercentiles := map[string]int64{
		"p50":  1048577,
		"p90":  16777216,
		"p95":  16777216,
		"p99":  16777216,
		"p999": 16777216,
		"max":  16777216,
	}
	for field, want := range wantReqPercentiles {
		if got := statsNumber(t, reqBody[field], "req_body."+field); got != want {
			t.Fatalf("req_body.%s = %d, want %d", field, got, want)
		}
	}
	over := statsOverOf(t, reqBody)
	if len(over) != len(wantThresholds) {
		t.Fatalf("req_body.over length = %d, want %d", len(over), len(wantThresholds))
	}
	wantOver := []struct {
		threshold int64
		count     int64
		ratio     float64
	}{
		{1 << 20, 3, 0.6},
		{8 << 20, 2, 0.4},
		{16 << 20, 0, 0},
		{32 << 20, 0, 0},
		{64 << 20, 0, 0},
	}
	for index, want := range wantOver {
		if got := statsNumber(t, over[index]["threshold_bytes"], "over.threshold_bytes"); got != want.threshold {
			t.Fatalf("over[%d].threshold_bytes = %d, want %d", index, got, want.threshold)
		}
		if got := statsNumber(t, over[index]["count"], "over.count"); got != want.count {
			t.Fatalf("over[%d].count = %d, want %d", index, got, want.count)
		}
		if got, ok := over[index]["ratio"].(float64); !ok || math.Abs(got-want.ratio) > 1e-9 {
			t.Fatalf("over[%d].ratio = %#v, want %v", index, over[index]["ratio"], want.ratio)
		}
	}

	resBody := groupColumns[1]
	if got := statsString(t, resBody["column"], "column"); got != "res_body" {
		t.Fatalf("column = %q, want res_body", got)
	}
	if got := statsNumber(t, resBody["samples"], "res_body samples"); got != 5 {
		t.Fatalf("res_body samples = %d, want 5", got)
	}
	wantResPercentiles := map[string]int64{
		"p50": 500, "p90": 2048, "p95": 2048, "p99": 2048, "p999": 2048, "max": 2048,
	}
	for field, want := range wantResPercentiles {
		if got := statsNumber(t, resBody[field], "res_body."+field); got != want {
			t.Fatalf("res_body.%s = %d, want %d", field, got, want)
		}
	}
	for index, item := range statsOverOf(t, resBody) {
		if got := statsNumber(t, item["count"], "res_body.over.count"); got != 0 {
			t.Fatalf("res_body over[%d].count = %d, want 0", index, got)
		}
	}
}

func statsStringList(t *testing.T, value any, label string) []string {
	t.Helper()
	raw, ok := value.([]any)
	if !ok || raw == nil {
		t.Fatalf("%s = %#v, want non-nil JSON array", label, value)
	}
	out := make([]string, 0, len(raw))
	for index, item := range raw {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("%s[%d] = %#v, want string", label, index, item)
		}
		out = append(out, text)
	}
	return out
}

func statsIntList(t *testing.T, value any, label string) []int64 {
	t.Helper()
	raw, ok := value.([]any)
	if !ok || raw == nil {
		t.Fatalf("%s = %#v, want non-nil JSON array", label, value)
	}
	out := make([]int64, 0, len(raw))
	for index, item := range raw {
		number, ok := item.(float64)
		if !ok {
			t.Fatalf("%s[%d] = %#v, want number", label, index, item)
		}
		out = append(out, int64(number))
	}
	return out
}

func statsOverOf(t *testing.T, column map[string]any) []map[string]any {
	t.Helper()
	raw, ok := column["over"].([]any)
	if !ok || raw == nil {
		t.Fatalf("column.over = %#v, want non-nil JSON array", column["over"])
	}
	out := make([]map[string]any, 0, len(raw))
	for index, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("column.over[%d] = %#v, want object", index, item)
		}
		out = append(out, entry)
	}
	return out
}

func TestStatsBodySizesWindowFiltering(t *testing.T) {
	now := time.Now().UTC()
	rows := []statsTestRow{
		{name: "recent", recordedAt: now.Add(-1 * time.Hour), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 100},
		{name: "day-old", recordedAt: now.Add(-25 * time.Hour), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 200},
		{name: "week-old", recordedAt: now.Add(-8 * 24 * time.Hour), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 300},
		{name: "old", recordedAt: now.Add(-40 * 24 * time.Hour), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 400},
	}
	configPath := seedStatsBodySizeLogs(t, rows)

	cases := []struct {
		name      string
		args      []string
		wantRows  int64
		wantLabel string
	}{
		{"default 30d", nil, 3, "30d"},
		{"explicit 30d", []string{"--window", "30d"}, 3, "30d"},
		{"7d", []string{"--window", "7d"}, 2, "7d"},
		{"case-insensitive 7D", []string{"--window", "7D"}, 2, "7d"},
		{"24h", []string{"--window", "24h"}, 1, "24h"},
		{"today is trailing 24h", []string{"--window", "today"}, 1, "today"},
		{"all", []string{"--window", "all"}, 4, "all"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runStatsBodySizesCLI(t, configPath, tc.args...)
			if code != 0 {
				t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
			}
			result := decodeStatsBodySizesResult(t, stdout)
			if got := statsString(t, result["window"], "window"); got != tc.wantLabel {
				t.Fatalf("window = %q, want %q", got, tc.wantLabel)
			}
			if got := statsNumber(t, result["total_rows"], "total_rows"); got != tc.wantRows {
				t.Fatalf("total_rows = %d, want %d", got, tc.wantRows)
			}
			if tc.wantLabel == "all" {
				if _, present := result["since"]; present {
					t.Fatalf("window all reported since = %#v, want omitted", result["since"])
				}
				if _, present := result["until"]; present {
					t.Fatalf("window all reported until = %#v, want omitted", result["until"])
				}
				return
			}
			since, err := time.Parse(time.RFC3339Nano, statsString(t, result["since"], "since"))
			if err != nil {
				t.Fatalf("parse since: %v", err)
			}
			until, err := time.Parse(time.RFC3339Nano, statsString(t, result["until"], "until"))
			if err != nil {
				t.Fatalf("parse until: %v", err)
			}
			var wantSpan time.Duration
			switch tc.wantLabel {
			case "30d":
				wantSpan = 30 * 24 * time.Hour
			case "7d":
				wantSpan = 7 * 24 * time.Hour
			case "24h", "today":
				wantSpan = 24 * time.Hour
			}
			if got := until.Sub(since); got != wantSpan {
				t.Fatalf("until-since = %v, want %v", got, wantSpan)
			}
			if now.Sub(until) > time.Minute || until.Sub(now) > time.Minute {
				t.Fatalf("until = %v, want close to now %v", until, now)
			}
		})
	}
}

func TestStatsBodySizesCustomBoundsFiltering(t *testing.T) {
	base := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	rows := []statsTestRow{
		{name: "before", recordedAt: time.Date(2026, 6, 14, 23, 59, 59, 0, time.UTC), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 1},
		{name: "at-since", recordedAt: time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 2},
		{name: "inside", recordedAt: time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 3},
		{name: "at-until-whole", recordedAt: time.Date(2026, 6, 16, 23, 59, 59, 0, time.UTC), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 4},
		{name: "at-until", recordedAt: time.Date(2026, 6, 16, 23, 59, 59, 500000000, time.UTC), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 4},
		{name: "after", recordedAt: time.Date(2026, 6, 17, 0, 0, 0, 0, time.UTC), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 5},
	}
	configPath := seedStatsBodySizeLogs(t, rows)

	cases := []struct {
		name      string
		args      []string
		wantRows  int64
		wantSince string
		wantUntil string
	}{
		{"date-only both inclusive", []string{"--since", "2026-06-15", "--until", "2026-06-16"}, 4, "2026-06-15T00:00:00Z", "2026-06-16T23:59:59.999999999Z"},
		{"since only unbounded above", []string{"--since", "2026-06-15"}, 5, "2026-06-15T00:00:00Z", ""},
		{"until only unbounded below", []string{"--until", "2026-06-16"}, 5, "", "2026-06-16T23:59:59.999999999Z"},
		{"same RFC3339 instant is inclusive", []string{"--since", "2026-06-15T12:00:00Z", "--until", "2026-06-15T12:00:00Z"}, 1, "2026-06-15T12:00:00Z", "2026-06-15T12:00:00Z"},
	}
	_ = base
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runStatsBodySizesCLI(t, configPath, tc.args...)
			if code != 0 {
				t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
			}
			result := decodeStatsBodySizesResult(t, stdout)
			if got := statsString(t, result["window"], "window"); got != "custom" {
				t.Fatalf("window = %q, want custom", got)
			}
			if got := statsNumber(t, result["total_rows"], "total_rows"); got != tc.wantRows {
				t.Fatalf("total_rows = %d, want %d", got, tc.wantRows)
			}
			if tc.wantSince == "" {
				if _, present := result["since"]; present {
					t.Fatalf("since = %#v, want omitted", result["since"])
				}
			} else if got := statsString(t, result["since"], "since"); got != tc.wantSince {
				t.Fatalf("since = %q, want %q", got, tc.wantSince)
			}
			if tc.wantUntil == "" {
				if _, present := result["until"]; present {
					t.Fatalf("until = %#v, want omitted", result["until"])
				}
			} else if got := statsString(t, result["until"], "until"); got != tc.wantUntil {
				t.Fatalf("until = %q, want %q", got, tc.wantUntil)
			}
		})
	}
}

func TestStatsBodySizesExactFilters(t *testing.T) {
	rows, _ := statsMainRows()
	configPath := seedStatsBodySizeLogs(t, rows)

	cases := []struct {
		name         string
		args         []string
		wantRows     int64
		wantEndpoint string
		wantModel    string
	}{
		{"model exact case-insensitive", []string{"--model", "GPT-5"}, 2, "", "GPT-5"},
		{"model not substring", []string{"--model", "gpt"}, 0, "", "gpt"},
		{"model with whitespace trimmed", []string{"--model", "  gpt-5  "}, 2, "", "gpt-5"},
		{"endpoint exact", []string{"--endpoint", "/v1/chat/completions"}, 2, "/v1/chat/completions", ""},
		{"endpoint not substring", []string{"--endpoint", "/v1/chat"}, 0, "/v1/chat", ""},
		{"combined exact", []string{"--endpoint", "/v1/responses", "--model", "gpt-5-mini"}, 1, "/v1/responses", "gpt-5-mini"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--since", "2026-06-15", "--until", "2026-06-15"}, tc.args...)
			code, stdout, stderr := runStatsBodySizesCLI(t, configPath, args...)
			if code != 0 {
				t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
			}
			result := decodeStatsBodySizesResult(t, stdout)
			if got := statsNumber(t, result["total_rows"], "total_rows"); got != tc.wantRows {
				t.Fatalf("total_rows = %d, want %d", got, tc.wantRows)
			}
			filters, ok := result["filters"].(map[string]any)
			if !ok {
				t.Fatalf("filters = %#v, want object", result["filters"])
			}
			if got := statsString(t, filters["endpoint"], "filters.endpoint"); got != tc.wantEndpoint {
				t.Fatalf("filters.endpoint = %q, want %q", got, tc.wantEndpoint)
			}
			if got := statsString(t, filters["model"], "filters.model"); got != tc.wantModel {
				t.Fatalf("filters.model = %q, want %q", got, tc.wantModel)
			}
		})
	}
}

func TestStatsBodySizesExchangeKindFilter(t *testing.T) {
	base := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	rows := []statsTestRow{
		{name: "ek-client", recordedAt: base, exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 1},
		{name: "ek-upper", recordedAt: base.Add(time.Minute), exchangeKind: "MODEL", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 2},
		{name: "ek-empty", recordedAt: base.Add(2 * time.Minute), exchangeKind: "", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 3},
		{name: "ek-model", recordedAt: base.Add(3 * time.Minute), exchangeKind: "model", endpoint: "/v1/chat/completions", model: "gpt-5", reqBody: 4},
	}
	configPath := seedStatsBodySizeLogs(t, rows)

	cases := []struct {
		name      string
		arg       string
		wantRows  int64
		wantKinds []string
	}{
		{"single exact kind", "client", 1, []string{"client"}},
		{"case-insensitive kind filter", "Model", 2, []string{"model"}},
		{"none selects empty kind", "none", 1, []string{""}},
		{"empty selects empty kind", "EMPTY", 1, []string{""}},
		{"mixed with empty deduped", "model,none,Client,model", 4, []string{"model", "", "client"}},
		{"empty flag means all", "", 4, []string{}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--since", "2026-06-15", "--until", "2026-06-15", "--exchange-kind", tc.arg}
			code, stdout, stderr := runStatsBodySizesCLI(t, configPath, args...)
			if code != 0 {
				t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
			}
			result := decodeStatsBodySizesResult(t, stdout)
			if got := statsNumber(t, result["total_rows"], "total_rows"); got != tc.wantRows {
				t.Fatalf("total_rows = %d, want %d", got, tc.wantRows)
			}
			filters, ok := result["filters"].(map[string]any)
			if !ok {
				t.Fatalf("filters = %#v, want object", result["filters"])
			}
			gotKinds := statsStringList(t, filters["exchange_kinds"], "filters.exchange_kinds")
			if len(gotKinds) != len(tc.wantKinds) {
				t.Fatalf("filters.exchange_kinds = %#v, want %#v", gotKinds, tc.wantKinds)
			}
			for index := range tc.wantKinds {
				if gotKinds[index] != tc.wantKinds[index] {
					t.Fatalf("filters.exchange_kinds = %#v, want %#v", gotKinds, tc.wantKinds)
				}
			}
		})
	}
}

func TestStatsBodySizesStreamFilter(t *testing.T) {
	base := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	rows := []statsTestRow{
		{name: "s1", recordedAt: base, exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", isStream: false, reqBody: 1},
		{name: "s2", recordedAt: base.Add(time.Minute), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", isStream: false, reqBody: 2},
		{name: "s3", recordedAt: base.Add(2 * time.Minute), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", isStream: true, reqBody: 3},
		{name: "s4", recordedAt: base.Add(3 * time.Minute), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", isStream: true, reqBody: 4},
	}
	configPath := seedStatsBodySizeLogs(t, rows)

	cases := []struct {
		name       string
		arg        string
		whetherSet bool
		wantRows   int64
		wantStream any
	}{
		{"true", "TRUE", true, 2, true},
		{"false", "false", true, 2, false},
		{"empty means all", "", true, 4, nil},
		{"omitted means all", "", false, 4, nil},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--since", "2026-06-15", "--until", "2026-06-15"}
			if tc.whetherSet {
				args = append(args, "--stream", tc.arg)
			}
			code, stdout, stderr := runStatsBodySizesCLI(t, configPath, args...)
			if code != 0 {
				t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
			}
			result := decodeStatsBodySizesResult(t, stdout)
			if got := statsNumber(t, result["total_rows"], "total_rows"); got != tc.wantRows {
				t.Fatalf("total_rows = %d, want %d", got, tc.wantRows)
			}
			filters, ok := result["filters"].(map[string]any)
			if !ok {
				t.Fatalf("filters = %#v, want object", result["filters"])
			}
			got := filters["stream"]
			switch want := tc.wantStream.(type) {
			case bool:
				flag, ok := got.(bool)
				if !ok || flag != want {
					t.Fatalf("filters.stream = %#v, want %v", got, want)
				}
			default:
				if got != nil {
					t.Fatalf("filters.stream = %#v, want null", got)
				}
			}
		})
	}
}

func TestStatsBodySizesColumnSelectionAndZeroLength(t *testing.T) {
	base := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	rows := []statsTestRow{
		{name: "col", recordedAt: base, exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", reqHeader: 11, reqBody: 22, resHeader: 33, resBody: 44},
	}
	configPath := seedStatsBodySizeLogs(t, rows)

	cases := []struct {
		name        string
		columnArg   string
		whetherSet  bool
		wantColumns []string
		wantMax     []int64
	}{
		{"default", "", false, []string{"req_body", "res_body"}, []int64{22, 44}},
		{"explicit subset preserving order", "req_header,req_body", true, []string{"req_header", "req_body"}, []int64{11, 22}},
		{"all expands in fixed order", "all", true, []string{"req_body", "res_body", "req_header", "res_header"}, []int64{22, 44, 11, 33}},
		{"dedupe preserves first position", "res_body,res_body,all", true, []string{"res_body", "req_body", "req_header", "res_header"}, []int64{44, 22, 11, 33}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--since", "2026-06-15", "--until", "2026-06-15"}
			if tc.whetherSet {
				args = append(args, "--column", tc.columnArg)
			}
			code, stdout, stderr := runStatsBodySizesCLI(t, configPath, args...)
			if code != 0 {
				t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
			}
			result := decodeStatsBodySizesResult(t, stdout)
			gotColumns := statsStringList(t, result["columns"], "columns")
			if strings.Join(gotColumns, ",") != strings.Join(tc.wantColumns, ",") {
				t.Fatalf("columns = %#v, want %#v", gotColumns, tc.wantColumns)
			}
			groups := statsGroupsOf(t, result)
			if len(groups) != 1 {
				t.Fatalf("groups = %d, want 1", len(groups))
			}
			groupColumns := statsGroupColumnsOf(t, groups[0])
			if len(groupColumns) != len(tc.wantColumns) {
				t.Fatalf("group columns = %d, want %d", len(groupColumns), len(tc.wantColumns))
			}
			for index, wantMax := range tc.wantMax {
				if got := statsString(t, groupColumns[index]["column"], "column"); got != tc.wantColumns[index] {
					t.Fatalf("columns[%d] = %q, want %q", index, got, tc.wantColumns[index])
				}
				if got := statsNumber(t, groupColumns[index]["max"], "max"); got != wantMax {
					t.Fatalf("%s max = %d, want %d", tc.wantColumns[index], got, wantMax)
				}
			}
		})
	}

	t.Run("zero-length samples", func(t *testing.T) {
		zeroRows := []statsTestRow{
			{name: "zero", recordedAt: base, exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5"},
		}
		zeroConfig := seedStatsBodySizeLogs(t, zeroRows)
		code, stdout, stderr := runStatsBodySizesCLI(t, zeroConfig, "--since", "2026-06-15", "--until", "2026-06-15")
		if code != 0 {
			t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
		}
		result := decodeStatsBodySizesResult(t, stdout)
		groups := statsGroupsOf(t, result)
		if len(groups) != 1 {
			t.Fatalf("groups = %d, want 1", len(groups))
		}
		groupColumns := statsGroupColumnsOf(t, groups[0])
		for _, column := range groupColumns {
			name := statsString(t, column["column"], "column")
			if got := statsNumber(t, column["samples"], name+".samples"); got != 1 {
				t.Fatalf("%s.samples = %d, want 1", name, got)
			}
			for _, field := range []string{"p50", "p90", "p95", "p99", "p999", "max"} {
				if got := statsNumber(t, column[field], name+"."+field); got != 0 {
					t.Fatalf("%s.%s = %d, want 0 (a zero-length row is a sample)", name, field, got)
				}
			}
			for index, item := range statsOverOf(t, column) {
				if got := statsNumber(t, item["count"], name+".over.count"); got != 0 {
					t.Fatalf("%s over[%d].count = %d, want 0", name, index, got)
				}
				if got, ok := item["ratio"].(float64); !ok || got != 0 {
					t.Fatalf("%s over[%d].ratio = %#v, want 0", name, index, item["ratio"])
				}
			}
		}
	})
}

func TestStatsBodySizesGroupBy(t *testing.T) {
	base := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	rows := []statsTestRow{
		{name: "a1", recordedAt: base, exchangeKind: "client", endpoint: "/v1/chat/completions", model: "GPT-5", isStream: false, reqBody: 10},
		{name: "a2", recordedAt: base.Add(time.Minute), exchangeKind: "client", endpoint: "/v1/chat/completions", model: "gpt-5", isStream: false, reqBody: 20},
		{name: "b1", recordedAt: base.Add(2 * time.Minute), exchangeKind: "model", endpoint: "/v1/chat/completions", model: "Gpt-5", isStream: true, reqBody: 30},
		{name: "c1", recordedAt: base.Add(3 * time.Minute), exchangeKind: "client", endpoint: "/v1/messages", model: "Claude-Sonnet", isStream: false, reqBody: 40},
		{name: "d1", recordedAt: base.Add(4 * time.Minute), exchangeKind: "", endpoint: "/v1/responses", model: "gpt-5-mini", isStream: true, reqBody: 50},
	}
	configPath := seedStatsBodySizeLogs(t, rows)

	baseArgs := []string{"--since", "2026-06-15", "--until", "2026-06-15"}
	run := func(t *testing.T, groupBy string) map[string]any {
		t.Helper()
		code, stdout, stderr := runStatsBodySizesCLI(t, configPath, append(append([]string{}, baseArgs...), "--group-by", groupBy)...)
		if code != 0 {
			t.Fatalf("group-by %q code = %d, want 0; stderr=%s", groupBy, code, stderr)
		}
		return decodeStatsBodySizesResult(t, stdout)
	}

	t.Run("single dimension endpoint sorted rows desc then key", func(t *testing.T) {
		result := run(t, "endpoint")
		if got := strings.Join(statsStringList(t, result["group_by"], "group_by"), ","); got != "endpoint" {
			t.Fatalf("group_by = %q", got)
		}
		groups := statsGroupsOf(t, result)
		if len(groups) != 3 {
			t.Fatalf("groups = %d, want 3", len(groups))
		}
		wantOrder := []struct {
			endpoint string
			rows     int64
		}{
			{"/v1/chat/completions", 3},
			{"/v1/messages", 1},
			{"/v1/responses", 1},
		}
		for index, want := range wantOrder {
			key := groups[index]["key"].(map[string]any)
			if len(key) != 1 {
				t.Fatalf("groups[%d].key = %#v, want only endpoint", index, key)
			}
			if got := statsString(t, key["endpoint"], "key.endpoint"); got != want.endpoint {
				t.Fatalf("groups[%d].endpoint = %q, want %q", index, got, want.endpoint)
			}
			if got := statsNumber(t, groups[index]["rows"], "rows"); got != want.rows {
				t.Fatalf("groups[%d].rows = %d, want %d", index, got, want.rows)
			}
		}
	})

	t.Run("model groups lowercased", func(t *testing.T) {
		result := run(t, "model")
		groups := statsGroupsOf(t, result)
		if len(groups) != 3 {
			t.Fatalf("groups = %d, want 3", len(groups))
		}
		want := []struct {
			model string
			rows  int64
		}{
			{"gpt-5", 3},
			{"claude-sonnet", 1},
			{"gpt-5-mini", 1},
		}
		for index, item := range want {
			key := groups[index]["key"].(map[string]any)
			if got := statsString(t, key["model"], "key.model"); got != item.model {
				t.Fatalf("groups[%d].model = %q, want %q", index, got, item.model)
			}
			if got := statsNumber(t, groups[index]["rows"], "rows"); got != item.rows {
				t.Fatalf("groups[%d].rows = %d, want %d", index, got, item.rows)
			}
		}
	})

	t.Run("is_stream key is a JSON boolean", func(t *testing.T) {
		result := run(t, "is_stream")
		groups := statsGroupsOf(t, result)
		if len(groups) != 2 {
			t.Fatalf("groups = %d, want 2", len(groups))
		}
		// The raw JSON must carry an unquoted boolean, not the string "false".
		code, stdout, stderr := runStatsBodySizesCLI(t, configPath, append(append([]string{}, baseArgs...), "--group-by", "is_stream")...)
		if code != 0 {
			t.Fatalf("code = %d, stderr=%s", code, stderr)
		}
		if strings.Contains(stdout, `"is_stream": "true"`) || strings.Contains(stdout, `"is_stream": "false"`) {
			t.Fatalf("is_stream encoded as a string: %s", stdout)
		}
		firstKey := groups[0]["key"].(map[string]any)
		firstStream, ok := firstKey["is_stream"].(bool)
		if !ok {
			t.Fatalf("groups[0].key.is_stream = %#v (%T), want bool", firstKey["is_stream"], firstKey["is_stream"])
		}
		if firstStream != false {
			t.Fatalf("groups[0].is_stream = %v, want false (3 rows)", firstStream)
		}
		if got := statsNumber(t, groups[0]["rows"], "rows"); got != 3 {
			t.Fatalf("groups[0].rows = %d, want 3", got)
		}
		secondKey := groups[1]["key"].(map[string]any)
		secondStream, ok := secondKey["is_stream"].(bool)
		if !ok || !secondStream {
			t.Fatalf("groups[1].key.is_stream = %#v, want true", secondKey["is_stream"])
		}
		if got := statsNumber(t, groups[1]["rows"], "rows"); got != 2 {
			t.Fatalf("groups[1].rows = %d, want 2", got)
		}
	})

	t.Run("exchange_kind preserves empty kind in key", func(t *testing.T) {
		result := run(t, "exchange_kind")
		groups := statsGroupsOf(t, result)
		if len(groups) != 3 {
			t.Fatalf("groups = %d, want 3", len(groups))
		}
		firstKey := groups[0]["key"].(map[string]any)
		if got := statsString(t, firstKey["exchange_kind"], "key.exchange_kind"); got != "client" {
			t.Fatalf("groups[0].exchange_kind = %q, want client", got)
		}
		secondKey := groups[1]["key"].(map[string]any)
		value, present := secondKey["exchange_kind"]
		if !present {
			t.Fatalf("groups[1].key = %#v, want an explicit empty exchange_kind", secondKey)
		}
		if got := statsString(t, value, "key.exchange_kind"); got != "" {
			t.Fatalf("groups[1].exchange_kind = %q, want empty string", got)
		}
		thirdKey := groups[2]["key"].(map[string]any)
		if got := statsString(t, thirdKey["exchange_kind"], "key.exchange_kind"); got != "model" {
			t.Fatalf("groups[2].exchange_kind = %q, want model", got)
		}
	})

	t.Run("multiple dimensions and dedupe", func(t *testing.T) {
		result := run(t, "endpoint,model,endpoint")
		if got := strings.Join(statsStringList(t, result["group_by"], "group_by"), ","); got != "endpoint,model" {
			t.Fatalf("group_by = %q, want endpoint,model", got)
		}
		groups := statsGroupsOf(t, result)
		if len(groups) != 3 {
			t.Fatalf("groups = %d, want 3", len(groups))
		}
		first := groups[0]
		key := first["key"].(map[string]any)
		if len(key) != 2 {
			t.Fatalf("group key = %#v, want only endpoint and model", key)
		}
		if got := statsNumber(t, first["rows"], "rows"); got != 3 {
			t.Fatalf("groups[0].rows = %d, want 3 (a1, a2 and b1: model fold)", got)
		}
		if got := statsString(t, key["endpoint"], "key.endpoint"); got != "/v1/chat/completions" {
			t.Fatalf("groups[0].endpoint = %q", got)
		}
		if got := statsString(t, key["model"], "key.model"); got != "gpt-5" {
			t.Fatalf("groups[0].model = %q", got)
		}
	})

	t.Run("all expands to four dimensions", func(t *testing.T) {
		result := run(t, "all")
		wantGroupBy := "exchange_kind,endpoint,model,is_stream"
		if got := strings.Join(statsStringList(t, result["group_by"], "group_by"), ","); got != wantGroupBy {
			t.Fatalf("group_by = %q, want %q", got, wantGroupBy)
		}
		groups := statsGroupsOf(t, result)
		if len(groups) != 4 {
			t.Fatalf("groups = %d, want 4", len(groups))
		}
		// Row-count order first: the two identical client/chat/gpt-5/false rows
		// form the first group. The remaining three are ordered by canonical key:
		// empty exchange_kind, then client, then model.
		if got := statsNumber(t, groups[0]["rows"], "rows"); got != 2 {
			t.Fatalf("groups[0].rows = %d, want 2", got)
		}
		for index, group := range groups {
			key := group["key"].(map[string]any)
			if len(key) != 4 {
				t.Fatalf("groups[%d].key = %#v, want 4 dimensions", index, key)
			}
			if _, ok := key["is_stream"].(bool); !ok {
				t.Fatalf("groups[%d].key.is_stream = %#v, want bool", index, key["is_stream"])
			}
		}
		wantKinds := []string{"client", "", "client", "model"}
		for index, want := range wantKinds {
			key := groups[index]["key"].(map[string]any)
			if got := statsString(t, key["exchange_kind"], "key.exchange_kind"); got != want {
				t.Fatalf("groups[%d].exchange_kind = %q, want %q", index, got, want)
			}
		}
		secondKey := groups[1]["key"].(map[string]any)
		if got := statsString(t, secondKey["endpoint"], "key.endpoint"); got != "/v1/responses" {
			t.Fatalf("groups[1].endpoint = %q, want /v1/responses", got)
		}
		thirdKey := groups[2]["key"].(map[string]any)
		if got := statsString(t, thirdKey["endpoint"], "key.endpoint"); got != "/v1/messages" {
			t.Fatalf("groups[2].endpoint = %q, want /v1/messages", got)
		}
		if got := statsString(t, thirdKey["model"], "key.model"); got != "claude-sonnet" {
			t.Fatalf("groups[2].model = %q, want lowercase claude-sonnet", got)
		}
	})

	t.Run("endpoint,all expands remaining dimensions", func(t *testing.T) {
		result := run(t, "endpoint,all")
		wantGroupBy := "endpoint,exchange_kind,model,is_stream"
		if got := strings.Join(statsStringList(t, result["group_by"], "group_by"), ","); got != wantGroupBy {
			t.Fatalf("group_by = %q, want %q", got, wantGroupBy)
		}
	})
}

func TestStatsBodySizesEmptyWindow(t *testing.T) {
	rows, _ := statsMainRows()
	configPath := seedStatsBodySizeLogs(t, rows)

	t.Run("JSON", func(t *testing.T) {
		code, stdout, stderr := runStatsBodySizesCLI(t, configPath, "--since", "2030-01-01", "--until", "2030-01-02")
		if code != 0 {
			t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
		}
		result := decodeStatsBodySizesResult(t, stdout)
		if got := statsNumber(t, result["total_rows"], "total_rows"); got != 0 {
			t.Fatalf("total_rows = %d, want 0", got)
		}
		groups := statsGroupsOf(t, result)
		if groups == nil || len(groups) != 0 {
			t.Fatalf("groups = %#v, want non-nil empty array", result["groups"])
		}
	})

	t.Run("text", func(t *testing.T) {
		code, stdout, stderr := captureRunOutput(t, []string{
			"--config", configPath, "--format", "text", "stats", "body-sizes",
			"--since", "2030-01-01", "--until", "2030-01-02",
		})
		if code != 0 {
			t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
		}
		if !strings.Contains(stdout, "total_rows: 0") {
			t.Fatalf("text output missing total_rows: 0:\n%s", stdout)
		}
		if !strings.Contains(stdout, "no rows matched") {
			t.Fatalf("text output missing the no-rows line:\n%s", stdout)
		}
	})
}

func TestStatsBodySizesTextOutput(t *testing.T) {
	rows, _ := statsMainRows()
	configPath := seedStatsBodySizeLogs(t, rows)

	code, stdout, stderr := captureRunOutput(t, []string{
		"--config", configPath, "--format", "text", "stats", "body-sizes",
		"--since", "2026-06-15", "--until", "2026-06-15",
	})
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
	}
	wantLines := []string{
		"stats body-sizes",
		"window: custom",
		"since: 2026-06-15T00:00:00Z",
		"until: 2026-06-15T23:59:59.999999999Z",
		"filters.exchange_kinds: (all)",
		"filters.endpoint: (all)",
		"filters.model: (all)",
		"filters.stream: (all)",
		"group_by: (none)",
		"columns: req_body, res_body",
		"thresholds_bytes: 1048576, 8388608, 16777216, 33554432, 67108864",
		"total_rows: 5",
		"group 1: (all)",
		"  rows: 5",
		"  column req_body: samples=5",
		"    p50: 1048577 bytes (1.00 MiB)",
		"    p90: 16777216 bytes (16.00 MiB)",
		"    p95: 16777216 bytes (16.00 MiB)",
		"    p99: 16777216 bytes (16.00 MiB)",
		"    p99.9: 16777216 bytes (16.00 MiB)",
		"    max: 16777216 bytes (16.00 MiB)",
		"    >1.00 MiB: 3 (60.00%)",
		"    >8.00 MiB: 2 (40.00%)",
		"    >16.00 MiB: 0 (0.00%)",
		"  column res_body: samples=5",
		"    p50: 500 bytes (500 B)",
		"    max: 2048 bytes (2.00 KiB)",
		"    >1.00 MiB: 0 (0.00%)",
	}
	for _, want := range wantLines {
		if !strings.Contains(stdout, want+"\n") {
			t.Fatalf("text output missing line %q:\n%s", want, stdout)
		}
	}

	// Re-running with fixed bounds must be byte-identical: the text uses the
	// computed bounds, never the current clock.
	codeAgain, stdoutAgain, stderrAgain := captureRunOutput(t, []string{
		"--config", configPath, "--format", "text", "stats", "body-sizes",
		"--since", "2026-06-15", "--until", "2026-06-15",
	})
	if codeAgain != 0 {
		t.Fatalf("second run code = %d, want 0; stderr=%s", codeAgain, stderrAgain)
	}
	if stdoutAgain != stdout {
		t.Fatalf("text output is not deterministic:\nfirst:\n%s\nsecond:\n%s", stdout, stdoutAgain)
	}

	t.Run("filters and grouped labels", func(t *testing.T) {
		code, groupedText, stderr := captureRunOutput(t, []string{
			"--config", configPath, "--format", "text", "stats", "body-sizes",
			"--since", "2026-06-15", "--until", "2026-06-15",
			"--exchange-kind", "none,client", "--endpoint", "/v1/chat/completions",
			"--model", "gpt-5", "--stream", "false", "--group-by", "endpoint",
		})
		if code != 0 {
			t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
		}
		// The exact filter combination matches r1 only.
		wantGrouped := []string{
			`filters.exchange_kinds: "", client`,
			"filters.endpoint: /v1/chat/completions",
			"filters.model: gpt-5",
			"filters.stream: false",
			"group_by: endpoint",
			"total_rows: 1",
			"group 1: endpoint=/v1/chat/completions",
			"  rows: 1",
		}
		for _, want := range wantGrouped {
			if !strings.Contains(groupedText, want+"\n") {
				t.Fatalf("grouped text output missing line %q:\n%s", want, groupedText)
			}
		}
	})

	t.Run("empty exchange kind renders clearly", func(t *testing.T) {
		code, kindText, stderr := captureRunOutput(t, []string{
			"--config", configPath, "--format", "text", "stats", "body-sizes",
			"--since", "2026-06-15", "--until", "2026-06-15", "--group-by", "exchange_kind",
		})
		if code != 0 {
			t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
		}
		for _, want := range []string{
			"group_by: exchange_kind",
			"group 1: exchange_kind=client",
			"group 2: exchange_kind=model",
			`group 3: exchange_kind=""`,
		} {
			if !strings.Contains(kindText, want+"\n") {
				t.Fatalf("exchange-kind text output missing line %q:\n%s", want, kindText)
			}
		}
	})
}

func TestStatsBodySizesInvalidFlagsExitUsage(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	cases := []struct {
		name      string
		args      []string
		wantField string
	}{
		{"invalid window", []string{"--window", "1y"}, "window"},
		{"empty window", []string{"--window", ""}, "window"},
		{"window with since", []string{"--window", "7d", "--since", "2026-06-15"}, "window"},
		{"window with until", []string{"--until", "2026-06-15", "--window", "all"}, "window"},
		{"since after until", []string{"--since", "2026-06-16", "--until", "2026-06-15"}, "since"},
		{"invalid since", []string{"--since", "2026-06-15T99:00:00Z"}, "since"},
		{"invalid until", []string{"--until", "2026-13-01"}, "until"},
		{"year 1 since", []string{"--since", "0001-01-01T00:00:00Z"}, "since"},
		{"year 1 until", []string{"--until", "0001-12-31"}, "until"},
		{"empty since", []string{"--since", ""}, "since"},
		{"empty until", []string{"--until", ""}, "until"},
		{"invalid stream", []string{"--stream", "yes"}, "stream"},
		{"invalid column", []string{"--column", "req_body,bogus"}, "column"},
		{"empty column", []string{"--column", ""}, "column"},
		{"invalid group-by", []string{"--group-by", "endpoint,bogus"}, "group-by"},
		{"unexpected argument", []string{"extra"}, ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runStatsBodySizesCLI(t, configPath, tc.args...)
			if code != ExitCodeUsage {
				t.Fatalf("code = %d, want %d; stdout=%s stderr=%s", code, ExitCodeUsage, stdout, stderr)
			}
			if strings.TrimSpace(stdout) != "" {
				t.Fatalf("stdout = %q, want empty on usage error", stdout)
			}
			var envelope struct {
				OK    bool `json:"ok"`
				Error struct {
					Code     string `json:"code"`
					Category string `json:"category"`
					Message  string `json:"message"`
					Field    string `json:"field"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(stderrFromLastJSON(t, stderr)), &envelope); err != nil {
				t.Fatalf("json.Unmarshal(stderr) error = %v; stderr=%s", err, stderr)
			}
			if envelope.OK {
				t.Fatalf("envelope ok = true, want false; stderr=%s", stderr)
			}
			if envelope.Error.Code != "USAGE_ERROR" || envelope.Error.Category != ErrorCategoryUsage {
				t.Fatalf("error = %+v, want USAGE_ERROR/usage", envelope.Error)
			}
			if envelope.Error.Message == "" {
				t.Fatalf("error message is empty; stderr=%s", stderr)
			}
			if tc.wantField != "" && envelope.Error.Field != tc.wantField {
				t.Fatalf("error.field = %q, want %q; stderr=%s", envelope.Error.Field, tc.wantField, stderr)
			}
		})
	}
}

// stderrFromLastJSON returns the last JSON object printed to stderr, skipping
// any log lines that precede it.
func stderrFromLastJSON(t *testing.T, stderr string) string {
	t.Helper()
	trimmed := strings.TrimSpace(stderr)
	if strings.HasPrefix(trimmed, "{") {
		return trimmed
	}
	index := strings.LastIndex(stderr, "\n{")
	if index < 0 {
		t.Fatalf("stderr = %q, want a JSON envelope", stderr)
	}
	return strings.TrimSpace(stderr[index+1:])
}

func TestStatsGroupRequiresSubcommand(t *testing.T) {
	t.Run("json format", func(t *testing.T) {
		code, stdout, stderr := captureRunOutput(t, []string{"--format", "json", "stats"})
		if code != ExitCodeUsage {
			t.Fatalf("code = %d, want %d; stdout=%s stderr=%s", code, ExitCodeUsage, stdout, stderr)
		}
		var envelope struct {
			OK    bool `json:"ok"`
			Error struct {
				Code     string `json:"code"`
				Category string `json:"category"`
				Field    string `json:"field"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(stderrFromLastJSON(t, stderr)), &envelope); err != nil {
			t.Fatalf("json.Unmarshal(stderr) error = %v; stderr=%s", err, stderr)
		}
		if envelope.OK || envelope.Error.Code != "USAGE_ERROR" || envelope.Error.Category != ErrorCategoryUsage {
			t.Fatalf("envelope = %+v, want USAGE_ERROR", envelope)
		}
		if envelope.Error.Field != "command" {
			t.Fatalf("error.field = %q, want command", envelope.Error.Field)
		}
	})

	t.Run("text format prints help", func(t *testing.T) {
		code, stdout, _ := captureRunOutput(t, []string{"stats"})
		if code != ExitCodeUsage {
			t.Fatalf("code = %d, want %d", code, ExitCodeUsage)
		}
		if !strings.Contains(stdout, "body-sizes") {
			t.Fatalf("stats help does not mention body-sizes:\n%s", stdout)
		}
	})
}

func TestStatsBodySizesHelpMentionsFlagsAndScope(t *testing.T) {
	code, stdout, stderr := captureRunOutput(t, []string{"stats", "body-sizes", "--help"})
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr=%s", code, stderr)
	}
	for _, want := range []string{
		"--window",
		"--since",
		"--until",
		"--exchange-kind",
		"--endpoint",
		"--model",
		"--stream",
		"--column",
		"--group-by",
		"trailing 24 hours",
		"data-plane",
		"Management-plane",
		"not included",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stats body-sizes --help missing %q:\n%s", want, stdout)
		}
	}
}
