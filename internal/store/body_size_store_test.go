package store

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type bodySizeTestRow struct {
	key          string
	time         time.Time
	exchangeKind string
	endpoint     string
	model        string
	isStream     bool
	reqBody      int64
	resBody      int64
	reqHeader    int64
	resHeader    int64
}

func bodySizeBoolPtr(value bool) *bool { return &value }

func bodySizeInsertRows(t *testing.T, st *Store, dir, marker string, rows []bodySizeTestRow) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) error = %v", dir, err)
	}
	for index, row := range rows {
		key := row.key
		if key == "" {
			key = fmt.Sprintf("row%d", index)
		}
		recordPath := filepath.Join(dir, fmt.Sprintf("%s-%s-%d.http", marker, key, index))
		if err := os.WriteFile(recordPath, []byte("# body size test\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", recordPath, err)
		}
		header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
		header.Meta.RequestID = fmt.Sprintf("%s-%s-%d", marker, key, index)
		header.Meta.Time = row.time
		header.Meta.URL = "https://api.openai.com" + row.endpoint
		header.Meta.Method = http.MethodPost
		header.Meta.StatusCode = http.StatusOK
		header.Meta.Model = row.model
		header.Meta.Endpoint = row.endpoint
		header.Meta.Provider = "openai"
		header.Meta.ExchangeKind = row.exchangeKind
		header.Layout = recordfile.LayoutInfo{
			ReqHeaderLen: row.reqHeader,
			ReqBodyLen:   row.reqBody,
			ResHeaderLen: row.resHeader,
			ResBodyLen:   row.resBody,
			IsStream:     row.isStream,
		}
		if err := st.UpsertLogWithGrouping(recordPath, header, GroupingInfo{}); err != nil {
			t.Fatalf("UpsertLogWithGrouping(%s) error = %v", recordPath, err)
		}
	}
}

func bodySizeRequireInt64(t *testing.T, name string, got *int64, want int64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %d", name, want)
	}
	if *got != want {
		t.Fatalf("%s = %d, want %d", name, *got, want)
	}
}

func bodySizeRequireRatio(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-12 {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

// TestBodySizePercentilesIncludeZeroLengthSamples pins the nearest-rank
// percentile rule (shared with overviewPercentile) on both a small sample and a
// 200-row sample, and proves a zero-length value counts as a real sample: if the
// zero row were dropped, the 200-row median would move from 99 to 100 and the
// small-sample median from 40 to 50.
func TestBodySizePercentilesIncludeZeroLengthSamples(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	rows := make([]bodySizeTestRow, 0, 210)
	for index := 0; index < 200; index++ {
		rows = append(rows, bodySizeTestRow{
			key:          "large",
			time:         base.Add(time.Duration(index) * time.Second),
			exchangeKind: "entry",
			endpoint:     "/v1/responses",
			model:        "large-model",
			reqBody:      int64(index), // 0..199, so zero is a sample
		})
	}
	smallValues := []int64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90}
	for index, value := range smallValues {
		rows = append(rows, bodySizeTestRow{
			key:          "small",
			time:         base.Add(time.Duration(200+index) * time.Second),
			exchangeKind: "entry",
			endpoint:     "/v1/responses",
			model:        "small-model",
			reqBody:      value,
		})
	}
	bodySizeInsertRows(t, st, t.TempDir(), "percentiles", rows)

	t.Run("200 rows", func(t *testing.T) {
		report, err := st.QueryBodySizeDistribution(BodySizeOptions{
			Filter:  BodySizeFilter{Model: "large-model"},
			Columns: []BodySizeColumn{BodySizeColumnReqBody},
		})
		if err != nil {
			t.Fatalf("QueryBodySizeDistribution() error = %v", err)
		}
		if report.TotalRows != 200 {
			t.Fatalf("TotalRows = %d, want 200", report.TotalRows)
		}
		if len(report.Groups) != 1 {
			t.Fatalf("len(Groups) = %d, want 1", len(report.Groups))
		}
		group := report.Groups[0]
		if len(group.Key) != 0 {
			t.Fatalf("ungrouped Key = %v, want empty", group.Key)
		}
		if group.Rows != 200 {
			t.Fatalf("group.Rows = %d, want 200", group.Rows)
		}
		if len(group.Columns) != 1 {
			t.Fatalf("len(group.Columns) = %d, want 1", len(group.Columns))
		}
		stats := group.Columns[0]
		if stats.Column != BodySizeColumnReqBody {
			t.Fatalf("stats.Column = %q, want %q", stats.Column, BodySizeColumnReqBody)
		}
		if stats.Samples != 200 {
			t.Fatalf("stats.Samples = %d, want 200", stats.Samples)
		}
		// n=200: idx = ceil(p*200)-1, so p50->99, p90->179, p95->189, p99->197,
		// p99.9->199 (n=200*0.999 is 199.8 -> ceil 200 -> index 199), max 199.
		bodySizeRequireInt64(t, "p50", stats.P50, 99)
		bodySizeRequireInt64(t, "p90", stats.P90, 179)
		bodySizeRequireInt64(t, "p95", stats.P95, 189)
		bodySizeRequireInt64(t, "p99", stats.P99, 197)
		bodySizeRequireInt64(t, "p999", stats.P999, 199)
		bodySizeRequireInt64(t, "max", stats.Max, 199)
		if len(stats.Over) != len(BodySizeThresholds()) {
			t.Fatalf("len(Over) = %d, want %d", len(stats.Over), len(BodySizeThresholds()))
		}
		for index, threshold := range BodySizeThresholds() {
			over := stats.Over[index]
			if over.ThresholdBytes != threshold {
				t.Fatalf("Over[%d].ThresholdBytes = %d, want %d", index, over.ThresholdBytes, threshold)
			}
			if over.Count != 0 {
				t.Fatalf("Over[%d].Count = %d, want 0 for sub-MiB samples", index, over.Count)
			}
			if over.Ratio != 0 {
				t.Fatalf("Over[%d].Ratio = %v, want 0", index, over.Ratio)
			}
		}
	})

	t.Run("small sample lower median", func(t *testing.T) {
		report, err := st.QueryBodySizeDistribution(BodySizeOptions{
			Filter:  BodySizeFilter{Model: "small-model"},
			Columns: []BodySizeColumn{BodySizeColumnReqBody},
		})
		if err != nil {
			t.Fatalf("QueryBodySizeDistribution() error = %v", err)
		}
		if report.TotalRows != 10 || len(report.Groups) != 1 {
			t.Fatalf("report = %+v, want one group of 10 rows", report)
		}
		stats := report.Groups[0].Columns[0]
		if stats.Samples != 10 {
			t.Fatalf("stats.Samples = %d, want 10 (zero-length sample included)", stats.Samples)
		}
		// n=10: p50 index ceil(5)-1=4 -> 40 (lower median); p90 index 8 -> 80;
		// p95/p99/p99.9 index 9 -> 90; max 90. Without the zero row p50 would be 50.
		bodySizeRequireInt64(t, "p50", stats.P50, 40)
		bodySizeRequireInt64(t, "p90", stats.P90, 80)
		bodySizeRequireInt64(t, "p95", stats.P95, 90)
		bodySizeRequireInt64(t, "p99", stats.P99, 90)
		bodySizeRequireInt64(t, "p999", stats.P999, 90)
		bodySizeRequireInt64(t, "max", stats.Max, 90)
	})
}

// TestBodySizeThresholdStrictlyGreaterBoundary pins that a body exactly at a
// threshold is accepted (not counted) and only a strictly larger body is over,
// mirroring http.MaxBytesReader's accepted-at-limit behaviour.
func TestBodySizeThresholdStrictlyGreaterBoundary(t *testing.T) {
	wantThresholds := []int64{1 << 20, 8 << 20, 16 << 20, 32 << 20, 64 << 20}
	if got := BodySizeThresholds(); !reflect.DeepEqual(got, wantThresholds) {
		t.Fatalf("BodySizeThresholds() = %v, want %v", got, wantThresholds)
	}

	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	rows := make([]bodySizeTestRow, 0, 11)
	index := 0
	for _, threshold := range wantThresholds {
		for _, length := range []int64{threshold, threshold + 1} {
			rows = append(rows, bodySizeTestRow{
				key:          fmt.Sprintf("boundary-%d", index),
				time:         base.Add(time.Duration(index) * time.Second),
				exchangeKind: "proxy",
				endpoint:     "/v1/chat/completions",
				model:        "boundary-model",
				reqBody:      length,
			})
			index++
		}
	}
	// A zero-length sample proves zeros are counted too.
	rows = append(rows, bodySizeTestRow{
		key:          "zero",
		time:         base.Add(time.Duration(index) * time.Second),
		exchangeKind: "proxy",
		endpoint:     "/v1/chat/completions",
		model:        "boundary-model",
		reqBody:      0,
	})
	bodySizeInsertRows(t, st, t.TempDir(), "boundary", rows)

	report, err := st.QueryBodySizeDistribution(BodySizeOptions{
		Columns: []BodySizeColumn{BodySizeColumnReqBody},
	})
	if err != nil {
		t.Fatalf("QueryBodySizeDistribution() error = %v", err)
	}
	if report.TotalRows != 11 || len(report.Groups) != 1 {
		t.Fatalf("TotalRows=%d len(Groups)=%d, want 11 and 1", report.TotalRows, len(report.Groups))
	}
	stats := report.Groups[0].Columns[0]
	if stats.Samples != 11 {
		t.Fatalf("Samples = %d, want 11", stats.Samples)
	}
	bodySizeRequireInt64(t, "max", stats.Max, (64<<20)+1)
	wantOver := []struct {
		count int64
		ratio float64
	}{
		{count: 9, ratio: 9.0 / 11.0}, // > 1 MiB: 1MiB+1, 8MiB, 8MiB+1, 16MiB, 16MiB+1, 32MiB, 32MiB+1, 64MiB, 64MiB+1
		{count: 7, ratio: 7.0 / 11.0}, // > 8 MiB: 8MiB+1, 16MiB, 16MiB+1, 32MiB, 32MiB+1, 64MiB, 64MiB+1
		{count: 5, ratio: 5.0 / 11.0}, // > 16 MiB
		{count: 3, ratio: 3.0 / 11.0}, // > 32 MiB
		{count: 1, ratio: 1.0 / 11.0}, // > 64 MiB: only 64MiB+1
	}
	if len(stats.Over) != len(wantOver) {
		t.Fatalf("len(Over) = %d, want %d", len(stats.Over), len(wantOver))
	}
	for i, want := range wantOver {
		over := stats.Over[i]
		if over.ThresholdBytes != wantThresholds[i] {
			t.Fatalf("Over[%d].ThresholdBytes = %d, want %d", i, over.ThresholdBytes, wantThresholds[i])
		}
		if over.Count != want.count {
			t.Fatalf("Over[%d].Count = %d, want %d (threshold %d)", i, over.Count, want.count, wantThresholds[i])
		}
		bodySizeRequireRatio(t, fmt.Sprintf("Over[%d].Ratio", i), over.Ratio, want.ratio)
	}
}

// TestBodySizeFilters pins every filter dimension. Each joined row carries a
// unique req_body_len (1000+id), so TotalRows plus Max identifies the matched
// set: an exact, non-substring match must produce the expected count and the
// highest matched id, not merely a superset.
func TestBodySizeFilters(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	rows := []bodySizeTestRow{
		{key: "r1", time: base, exchangeKind: "entry", endpoint: "/v1/responses", model: "gpt-5", isStream: false, reqBody: 1001},
		{key: "r2", time: base.Add(time.Hour), exchangeKind: "entry", endpoint: "/v1/responses", model: "gpt-5-mini", isStream: true, reqBody: 1002},
		{key: "r3", time: base.Add(2 * time.Hour), exchangeKind: "proxy", endpoint: "/v1/responses/extra", model: "GPT-5", isStream: true, reqBody: 1003},
		{key: "r4", time: base.Add(90 * time.Minute), exchangeKind: "", endpoint: "/v1/responses", model: "gpt-4", isStream: false, reqBody: 1004},
		{key: "r5", time: base.Add(3 * time.Hour), exchangeKind: "entry", endpoint: "/v1/chat/completions", model: "gpt-5", isStream: true, reqBody: 1005},
	}
	bodySizeInsertRows(t, st, t.TempDir(), "filters", rows)

	cases := []struct {
		name      string
		filter    BodySizeFilter
		wantRows  int64
		wantMaxID int64
	}{
		{name: "since is inclusive", filter: BodySizeFilter{Since: base.Add(time.Hour)}, wantRows: 4, wantMaxID: 5},
		{name: "until is inclusive", filter: BodySizeFilter{Until: base.Add(90 * time.Minute)}, wantRows: 3, wantMaxID: 4},
		{name: "since and until window", filter: BodySizeFilter{Since: base.Add(time.Hour), Until: base.Add(90 * time.Minute)}, wantRows: 2, wantMaxID: 4},
		{name: "exchange kind exact case-insensitive", filter: BodySizeFilter{ExchangeKinds: []string{"ENTRY"}}, wantRows: 3, wantMaxID: 5},
		{name: "exchange kinds union", filter: BodySizeFilter{ExchangeKinds: []string{"entry", "PROXY"}}, wantRows: 4, wantMaxID: 5},
		{name: "empty exchange kind element selects empty kind", filter: BodySizeFilter{ExchangeKinds: []string{""}}, wantRows: 1, wantMaxID: 4},
		{name: "endpoint exact case-insensitive not substring", filter: BodySizeFilter{Endpoint: "/V1/RESPONSES"}, wantRows: 3, wantMaxID: 4},
		{name: "endpoint exact chat", filter: BodySizeFilter{Endpoint: "/v1/chat/completions"}, wantRows: 1, wantMaxID: 5},
		{name: "model exact case-insensitive not substring", filter: BodySizeFilter{Model: "gpt-5"}, wantRows: 3, wantMaxID: 5},
		{name: "model exact case-insensitive other case", filter: BodySizeFilter{Model: "GPT-5-MINI"}, wantRows: 1, wantMaxID: 2},
		{name: "stream true", filter: BodySizeFilter{IsStream: bodySizeBoolPtr(true)}, wantRows: 3, wantMaxID: 5},
		{name: "stream false", filter: BodySizeFilter{IsStream: bodySizeBoolPtr(false)}, wantRows: 2, wantMaxID: 4},
		{name: "empty filters mean no filter", filter: BodySizeFilter{Endpoint: "", Model: ""}, wantRows: 5, wantMaxID: 5},
		{
			name: "filters compose with AND",
			filter: BodySizeFilter{
				ExchangeKinds: []string{"entry"},
				Model:         "gpt-5",
				IsStream:      bodySizeBoolPtr(true),
			},
			wantRows:  1,
			wantMaxID: 5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report, err := st.QueryBodySizeDistribution(BodySizeOptions{
				Filter:  tc.filter,
				Columns: []BodySizeColumn{BodySizeColumnReqBody},
			})
			if err != nil {
				t.Fatalf("QueryBodySizeDistribution() error = %v", err)
			}
			if report.TotalRows != tc.wantRows {
				t.Fatalf("TotalRows = %d, want %d", report.TotalRows, tc.wantRows)
			}
			if len(report.Groups) != 1 {
				t.Fatalf("len(Groups) = %d, want 1", len(report.Groups))
			}
			group := report.Groups[0]
			if group.Rows != tc.wantRows {
				t.Fatalf("Rows = %d, want %d", group.Rows, tc.wantRows)
			}
			stats := group.Columns[0]
			if stats.Samples != tc.wantRows {
				t.Fatalf("Samples = %d, want %d", stats.Samples, tc.wantRows)
			}
			bodySizeRequireInt64(t, "max", stats.Max, 1000+tc.wantMaxID)
		})
	}
}

// TestBodySizeTimeBoundsAreExactAcrossMixedPrecision pins the time-filter
// correctness that plain SQLite text comparison gets wrong. logs.recorded_at
// is stored as variable-width timeLayout text (the fractional part is omitted
// at whole seconds), and '...59Z' sorts after '...59.5Z' and
// '...59.999999999Z'. A row at a whole second, fractional rows in the same
// second, and rows around the end of a day are all checked at inclusive Since
// and Until boundaries so the exact Go-side comparison (after the widened SQL
// range) is what decides membership.
func TestBodySizeTimeBoundsAreExactAcrossMixedPrecision(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 23:59:59 on 2026-12-20; the next second is the next day's midnight.
	second := time.Date(2026, 12, 20, 23, 59, 59, 0, time.UTC)
	rows := []bodySizeTestRow{
		{key: "before-whole", time: second.Add(-time.Nanosecond), exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1000},
		{key: "whole", time: second, exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1001},
		{key: "tenth", time: second.Add(100 * time.Millisecond), exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1002},
		{key: "half", time: second.Add(500 * time.Millisecond), exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1003},
		{key: "half-plus-nano", time: second.Add(500000001 * time.Nanosecond), exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1004},
		{key: "last-nano", time: second.Add(999999999 * time.Nanosecond), exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1005},
		{key: "next-whole", time: second.Add(time.Second), exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1006},
		{key: "two-seconds-later", time: second.Add(2 * time.Second), exchangeKind: "entry", endpoint: "/v1/responses", model: "time-precision", reqBody: 1007},
	}
	bodySizeInsertRows(t, st, t.TempDir(), "time-precision", rows)

	cases := []struct {
		name      string
		filter    BodySizeFilter
		wantRows  int64
		wantMaxID int64
	}{
		{
			name:      "since at whole second includes later fractional rows in the same second",
			filter:    BodySizeFilter{Since: second},
			wantRows:  7, // whole, .1, .5, .500000001, .999999999, next whole, +2s
			wantMaxID: 7,
		},
		{
			name:      "until at exact whole second includes that instant and excludes later same-second rows",
			filter:    BodySizeFilter{Until: second},
			wantRows:  2, // before-whole and whole
			wantMaxID: 1,
		},
		{
			name:      "end-of-day until with nine-digit fraction includes whole and fractional rows in that second",
			filter:    BodySizeFilter{Until: second.Add(999999999 * time.Nanosecond)},
			wantRows:  6, // before-whole, whole, .1, .5, .500000001, .999999999
			wantMaxID: 5,
		},
		{
			name:      "since at fractional boundary includes later sample with more fractional digits",
			filter:    BodySizeFilter{Since: second.Add(500 * time.Millisecond)},
			wantRows:  5, // .5, .500000001, .999999999, next whole, +2s
			wantMaxID: 7,
		},
		{
			name:      "until at fractional boundary includes whole-second row from the same second",
			filter:    BodySizeFilter{Until: second.Add(500 * time.Millisecond)},
			wantRows:  4, // before-whole, whole, .1, .5
			wantMaxID: 3,
		},
		{
			name:      "since at nine-digit fraction includes only exact and later samples",
			filter:    BodySizeFilter{Since: second.Add(999999999 * time.Nanosecond)},
			wantRows:  3, // .999999999, next whole, +2s
			wantMaxID: 7,
		},
		{
			name:      "window boundaries are inclusive at whole and fractional instants",
			filter:    BodySizeFilter{Since: second, Until: second.Add(500 * time.Millisecond)},
			wantRows:  3, // whole, .1, .5
			wantMaxID: 3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report, err := st.QueryBodySizeDistribution(BodySizeOptions{
				Filter:  tc.filter,
				Columns: []BodySizeColumn{BodySizeColumnReqBody},
			})
			if err != nil {
				t.Fatalf("QueryBodySizeDistribution() error = %v", err)
			}
			if report.TotalRows != tc.wantRows {
				t.Fatalf("TotalRows = %d, want %d", report.TotalRows, tc.wantRows)
			}
			if len(report.Groups) != 1 || report.Groups[0].Rows != tc.wantRows {
				t.Fatalf("Groups = %+v, want one group with Rows=%d", report.Groups, tc.wantRows)
			}
			bodySizeRequireInt64(t, "max", report.Groups[0].Columns[0].Max, 1000+tc.wantMaxID)
		})
	}
}

type bodySizeWantGroup struct {
	key  map[string]string
	rows int64
}

// TestBodySizeGrouping pins the grouping keys for every dimension and for
// combinations, the Rows-descending / canonical-key-ascending group order, and
// that Columns stays in the requested order with per-group stats.
func TestBodySizeGrouping(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	rows := []bodySizeTestRow{
		{key: "g1", time: base, exchangeKind: "Entry", endpoint: "/v1/responses", model: "GPT-5", isStream: true, reqBody: 100, resBody: 2001, reqHeader: 1001, resHeader: 0},
		{key: "g2", time: base.Add(time.Minute), exchangeKind: "Entry", endpoint: "/v1/responses", model: "gpt-5", isStream: true, reqBody: 200, resBody: 2002, reqHeader: 1002, resHeader: 50},
		{key: "g3", time: base.Add(2 * time.Minute), exchangeKind: "Entry", endpoint: "/v1/responses", model: "gpt-5", isStream: true, reqBody: 300, resBody: 2003, reqHeader: 1003, resHeader: 100},
		{key: "g4", time: base.Add(3 * time.Minute), exchangeKind: "proxy", endpoint: "/v1/responses", model: "gpt-5-mini", isStream: false, reqBody: 400, resBody: 2004, reqHeader: 1004, resHeader: 150},
		{key: "g5", time: base.Add(4 * time.Minute), exchangeKind: "proxy", endpoint: "/v1/chat/completions", model: "gpt-5-mini", isStream: false, reqBody: 500, resBody: 2005, reqHeader: 1005, resHeader: 200},
		{key: "g6", time: base.Add(5 * time.Minute), exchangeKind: "proxy", endpoint: "/v1/chat/completions", model: "gpt-4o", isStream: true, reqBody: 600, resBody: 2006, reqHeader: 1006, resHeader: 250},
	}
	bodySizeInsertRows(t, st, t.TempDir(), "grouping", rows)

	cases := []struct {
		name    string
		groupBy []BodySizeDimension
		want    []bodySizeWantGroup
	}{
		{
			name:    "exchange_kind keeps recorded case and breaks ties canonically",
			groupBy: []BodySizeDimension{BodySizeDimensionExchangeKind},
			want: []bodySizeWantGroup{
				{key: map[string]string{"exchange_kind": "Entry"}, rows: 3},
				{key: map[string]string{"exchange_kind": "proxy"}, rows: 3},
			},
		},
		{
			name:    "endpoint exact values sorted by rows",
			groupBy: []BodySizeDimension{BodySizeDimensionEndpoint},
			want: []bodySizeWantGroup{
				{key: map[string]string{"endpoint": "/v1/responses"}, rows: 4},
				{key: map[string]string{"endpoint": "/v1/chat/completions"}, rows: 2},
			},
		},
		{
			name:    "model key is lowercased",
			groupBy: []BodySizeDimension{BodySizeDimensionModel},
			want: []bodySizeWantGroup{
				{key: map[string]string{"model": "gpt-5"}, rows: 3},
				{key: map[string]string{"model": "gpt-5-mini"}, rows: 2},
				{key: map[string]string{"model": "gpt-4o"}, rows: 1},
			},
		},
		{
			name:    "is_stream key is true or false",
			groupBy: []BodySizeDimension{BodySizeDimensionIsStream},
			want: []bodySizeWantGroup{
				{key: map[string]string{"is_stream": "true"}, rows: 4},
				{key: map[string]string{"is_stream": "false"}, rows: 2},
			},
		},
		{
			name:    "exchange_kind and is_stream combination",
			groupBy: []BodySizeDimension{BodySizeDimensionExchangeKind, BodySizeDimensionIsStream},
			want: []bodySizeWantGroup{
				{key: map[string]string{"exchange_kind": "Entry", "is_stream": "true"}, rows: 3},
				{key: map[string]string{"exchange_kind": "proxy", "is_stream": "false"}, rows: 2},
				{key: map[string]string{"exchange_kind": "proxy", "is_stream": "true"}, rows: 1},
			},
		},
		{
			name:    "endpoint and model combination preserves requested key order",
			groupBy: []BodySizeDimension{BodySizeDimensionEndpoint, BodySizeDimensionModel},
			want: []bodySizeWantGroup{
				{key: map[string]string{"endpoint": "/v1/responses", "model": "gpt-5"}, rows: 3},
				{key: map[string]string{"endpoint": "/v1/chat/completions", "model": "gpt-4o"}, rows: 1},
				{key: map[string]string{"endpoint": "/v1/chat/completions", "model": "gpt-5-mini"}, rows: 1},
				{key: map[string]string{"endpoint": "/v1/responses", "model": "gpt-5-mini"}, rows: 1},
			},
		},
		{
			name:    "no group by yields one empty-key group",
			groupBy: nil,
			want: []bodySizeWantGroup{
				{key: map[string]string{}, rows: 6},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report, err := st.QueryBodySizeDistribution(BodySizeOptions{
				Columns: []BodySizeColumn{BodySizeColumnReqBody},
				GroupBy: tc.groupBy,
			})
			if err != nil {
				t.Fatalf("QueryBodySizeDistribution() error = %v", err)
			}
			if report.TotalRows != 6 {
				t.Fatalf("TotalRows = %d, want 6", report.TotalRows)
			}
			if len(report.Groups) != len(tc.want) {
				t.Fatalf("len(Groups) = %d, want %d: %+v", len(report.Groups), len(tc.want), report.Groups)
			}
			for i, want := range tc.want {
				got := report.Groups[i]
				if !reflect.DeepEqual(got.Key, want.key) {
					t.Fatalf("Groups[%d].Key = %v, want %v", i, got.Key, want.key)
				}
				if got.Rows != want.rows {
					t.Fatalf("Groups[%d].Rows = %d, want %d", i, got.Rows, want.rows)
				}
				if len(got.Columns) != 1 || got.Columns[0].Samples != want.rows {
					t.Fatalf("Groups[%d].Columns = %+v, want one column with Samples=%d", i, got.Columns, want.rows)
				}
			}
		})
	}

	t.Run("columns follow requested order with per-group stats", func(t *testing.T) {
		report, err := st.QueryBodySizeDistribution(BodySizeOptions{
			Columns: []BodySizeColumn{BodySizeColumnResHeader, BodySizeColumnReqBody},
			GroupBy: []BodySizeDimension{BodySizeDimensionExchangeKind},
		})
		if err != nil {
			t.Fatalf("QueryBodySizeDistribution() error = %v", err)
		}
		if len(report.Groups) != 2 {
			t.Fatalf("len(Groups) = %d, want 2", len(report.Groups))
		}
		entry := report.Groups[0]
		if entry.Key["exchange_kind"] != "Entry" {
			t.Fatalf("Groups[0].Key = %v, want exchange_kind=Entry", entry.Key)
		}
		if len(entry.Columns) != 2 {
			t.Fatalf("len(Columns) = %d, want 2", len(entry.Columns))
		}
		resHeader, reqBody := entry.Columns[0], entry.Columns[1]
		if resHeader.Column != BodySizeColumnResHeader || reqBody.Column != BodySizeColumnReqBody {
			t.Fatalf("Columns = [%q, %q], want [%q, %q]", resHeader.Column, reqBody.Column, BodySizeColumnResHeader, BodySizeColumnReqBody)
		}
		// Entry rows: res_header = [0, 50, 100], req_body = [100, 200, 300].
		// n=3 -> index ceil(p*3)-1: p50 index 1, p90/p95/p99/p99.9 index 2.
		if resHeader.Samples != 3 || reqBody.Samples != 3 {
			t.Fatalf("Samples = [%d, %d], want [3, 3]", resHeader.Samples, reqBody.Samples)
		}
		bodySizeRequireInt64(t, "entry res_header p50", resHeader.P50, 50)
		bodySizeRequireInt64(t, "entry res_header p90", resHeader.P90, 100)
		bodySizeRequireInt64(t, "entry res_header p999", resHeader.P999, 100)
		bodySizeRequireInt64(t, "entry res_header max", resHeader.Max, 100)
		bodySizeRequireInt64(t, "entry req_body p50", reqBody.P50, 200)
		bodySizeRequireInt64(t, "entry req_body p90", reqBody.P90, 300)
		bodySizeRequireInt64(t, "entry req_body max", reqBody.Max, 300)

		proxy := report.Groups[1]
		if proxy.Key["exchange_kind"] != "proxy" {
			t.Fatalf("Groups[1].Key = %v, want exchange_kind=proxy", proxy.Key)
		}
		// Proxy rows: req_body = [400, 500, 600].
		bodySizeRequireInt64(t, "proxy req_body p50", proxy.Columns[1].P50, 500)
		bodySizeRequireInt64(t, "proxy req_body max", proxy.Columns[1].Max, 600)
	})

	t.Run("all four columns map to their length fields", func(t *testing.T) {
		report, err := st.QueryBodySizeDistribution(BodySizeOptions{
			Columns: []BodySizeColumn{
				BodySizeColumnReqBody,
				BodySizeColumnResBody,
				BodySizeColumnReqHeader,
				BodySizeColumnResHeader,
			},
			GroupBy: []BodySizeDimension{BodySizeDimensionExchangeKind},
		})
		if err != nil {
			t.Fatalf("QueryBodySizeDistribution() error = %v", err)
		}
		if len(report.Groups) != 2 {
			t.Fatalf("len(Groups) = %d, want 2", len(report.Groups))
		}
		entry := report.Groups[0]
		if entry.Key["exchange_kind"] != "Entry" {
			t.Fatalf("Groups[0].Key = %v, want exchange_kind=Entry", entry.Key)
		}
		if len(entry.Columns) != 4 {
			t.Fatalf("len(Columns) = %d, want 4", len(entry.Columns))
		}
		// Entry rows: req_body 100..300, res_body 2001..2003, req_header
		// 1001..1003, res_header 0..100.
		bodySizeRequireInt64(t, "entry req_body max", entry.Columns[0].Max, 300)
		bodySizeRequireInt64(t, "entry res_body max", entry.Columns[1].Max, 2003)
		bodySizeRequireInt64(t, "entry req_header max", entry.Columns[2].Max, 1003)
		bodySizeRequireInt64(t, "entry res_header max", entry.Columns[3].Max, 100)
	})
}

// TestBodySizeEmptyWindow pins that an empty result keeps a non-nil Groups
// slice and creates no empty-key group.
func TestBodySizeEmptyWindow(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	t.Run("empty database", func(t *testing.T) {
		report, err := st.QueryBodySizeDistribution(BodySizeOptions{
			Columns: []BodySizeColumn{BodySizeColumnReqBody},
		})
		if err != nil {
			t.Fatalf("QueryBodySizeDistribution() error = %v", err)
		}
		if report.TotalRows != 0 {
			t.Fatalf("TotalRows = %d, want 0", report.TotalRows)
		}
		if report.Groups == nil {
			t.Fatal("Groups = nil, want non-nil empty slice")
		}
		if len(report.Groups) != 0 {
			t.Fatalf("len(Groups) = %d, want 0", len(report.Groups))
		}
	})

	base := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	bodySizeInsertRows(t, st, t.TempDir(), "empty-window", []bodySizeTestRow{
		{key: "w1", time: base, exchangeKind: "entry", endpoint: "/v1/responses", model: "window-model", reqBody: 1234},
	})

	t.Run("future window", func(t *testing.T) {
		report, err := st.QueryBodySizeDistribution(BodySizeOptions{
			Filter:  BodySizeFilter{Since: base.Add(24 * time.Hour)},
			Columns: []BodySizeColumn{BodySizeColumnReqBody},
			GroupBy: []BodySizeDimension{BodySizeDimensionModel},
		})
		if err != nil {
			t.Fatalf("QueryBodySizeDistribution() error = %v", err)
		}
		if report.TotalRows != 0 || len(report.Groups) != 0 {
			t.Fatalf("report = %+v, want empty report", report)
		}
		if report.Groups == nil {
			t.Fatal("Groups = nil, want non-nil empty slice")
		}
	})
}

// TestBodySizeValidationErrors pins the input validation contract: at least one
// valid column, no duplicate columns, and valid, non-duplicate group-by
// dimensions.
func TestBodySizeValidationErrors(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cases := []struct {
		name string
		opts BodySizeOptions
	}{
		{name: "no columns", opts: BodySizeOptions{}},
		{name: "nil columns with group by", opts: BodySizeOptions{GroupBy: []BodySizeDimension{BodySizeDimensionModel}}},
		{name: "invalid column", opts: BodySizeOptions{Columns: []BodySizeColumn{"bogus"}}},
		{name: "zero-value column", opts: BodySizeOptions{Columns: []BodySizeColumn{""}}},
		{name: "duplicate column", opts: BodySizeOptions{Columns: []BodySizeColumn{BodySizeColumnReqBody, BodySizeColumnReqBody}}},
		{name: "invalid group by", opts: BodySizeOptions{Columns: []BodySizeColumn{BodySizeColumnReqBody}, GroupBy: []BodySizeDimension{"bogus"}}},
		{name: "duplicate group by", opts: BodySizeOptions{Columns: []BodySizeColumn{BodySizeColumnReqBody}, GroupBy: []BodySizeDimension{BodySizeDimensionModel, BodySizeDimensionModel}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := st.QueryBodySizeDistribution(tc.opts); err == nil {
				t.Fatalf("QueryBodySizeDistribution(%+v) error = nil, want validation error", tc.opts)
			}
		})
	}

	t.Run("valid options", func(t *testing.T) {
		_, err := st.QueryBodySizeDistribution(BodySizeOptions{
			Columns: []BodySizeColumn{BodySizeColumnReqBody, BodySizeColumnResBody, BodySizeColumnReqHeader, BodySizeColumnResHeader},
			GroupBy: []BodySizeDimension{BodySizeDimensionExchangeKind, BodySizeDimensionEndpoint, BodySizeDimensionModel, BodySizeDimensionIsStream},
		})
		if err != nil {
			t.Fatalf("QueryBodySizeDistribution(valid) error = %v", err)
		}
	})
}

// TestPostgresBodySizeQueryMatchesSQLite runs the same fixture through SQLite
// and Postgres and asserts identical grouped reports (including a threshold
// bucket), so the dialect-safe expressions and portable boolean handling are
// exercised on both drivers. Skipped unless TRAJECTA_TEST_POSTGRES_DSN is set.
func TestPostgresBodySizeQueryMatchesSQLite(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}

	pg, err := NewWithDatabaseOptions(t.TempDir(), "postgres", dsn, 4, 4, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("NewWithDatabaseOptions(postgres) error = %v", err)
	}
	t.Cleanup(func() {
		if err := pg.Close(); err != nil {
			t.Logf("Close(postgres store) error = %v", err)
		}
	})
	if pg.driver != "postgres" {
		t.Fatalf("driver = %q, want postgres", pg.driver)
	}

	sq, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = sq.Close() })

	// Unique marker values keep this test's fixture isolated from rows other
	// tests left in the shared database: the endpoint filter and model names
	// contain the marker, and the time window is anchored to this run's base.
	marker := fmt.Sprintf("bsize%d", time.Now().UTC().UnixNano())
	base := time.Now().UTC().Truncate(time.Second)
	rows, opts := bodySizeParityFixture(marker, base)

	bodySizeInsertRows(t, pg, t.TempDir(), "pg-"+marker, rows)
	bodySizeInsertRows(t, sq, t.TempDir(), "sqlite-"+marker, rows)

	sqliteReport, err := sq.QueryBodySizeDistribution(opts)
	if err != nil {
		t.Fatalf("sqlite QueryBodySizeDistribution() error = %v", err)
	}
	pgReport, err := pg.QueryBodySizeDistribution(opts)
	if err != nil {
		t.Fatalf("postgres QueryBodySizeDistribution() error = %v", err)
	}

	// The fixture includes two rows outside the time window, one outside the
	// endpoint and one outside the exchange-kind filter, leaving 7 rows.
	if sqliteReport.TotalRows != 7 {
		t.Fatalf("sqlite TotalRows = %d, want 7", sqliteReport.TotalRows)
	}
	if len(sqliteReport.Groups) != 4 {
		t.Fatalf("sqlite len(Groups) = %d, want 4: %+v", len(sqliteReport.Groups), sqliteReport.Groups)
	}
	entryTrue := sqliteReport.Groups[0]
	if !reflect.DeepEqual(entryTrue.Key, map[string]string{"exchange_kind": "entry", "is_stream": "true"}) {
		t.Fatalf("Groups[0].Key = %v, want entry/true", entryTrue.Key)
	}
	if entryTrue.Rows != 2 {
		t.Fatalf("Groups[0].Rows = %d, want 2", entryTrue.Rows)
	}
	reqStats := entryTrue.Columns[0]
	if reqStats.Column != BodySizeColumnReqBody || len(reqStats.Over) != len(BodySizeThresholds()) {
		t.Fatalf("Groups[0].Columns[0] = %+v, want req_body with %d threshold buckets", reqStats, len(BodySizeThresholds()))
	}
	// Entry/true req_body samples are 1 MiB (exactly at the first threshold)
	// and 1 MiB + 1 (strictly over), so the first bucket has one of two samples.
	bodySizeRequireInt64(t, "entry/true p50", reqStats.P50, 1<<20)
	bodySizeRequireInt64(t, "entry/true p999", reqStats.P999, (1<<20)+1)
	bodySizeRequireInt64(t, "entry/true max", reqStats.Max, (1<<20)+1)
	if reqStats.Over[0].ThresholdBytes != 1<<20 || reqStats.Over[0].Count != 1 {
		t.Fatalf("entry/true Over[0] = %+v, want threshold=1MiB count=1", reqStats.Over[0])
	}
	bodySizeRequireRatio(t, "entry/true Over[0].Ratio", reqStats.Over[0].Ratio, 0.5)
	if reqStats.Over[1].Count != 0 {
		t.Fatalf("entry/true Over[1].Count = %d, want 0", reqStats.Over[1].Count)
	}

	if !reflect.DeepEqual(sqliteReport, pgReport) {
		sqliteJSON, _ := json.MarshalIndent(sqliteReport, "", "  ")
		pgJSON, _ := json.MarshalIndent(pgReport, "", "  ")
		t.Fatalf("Postgres and SQLite body-size reports differ\nSQLite:\n%s\nPostgres:\n%s", sqliteJSON, pgJSON)
	}
}

// bodySizeParityFixture returns the shared SQLite/Postgres fixture and the
// grouped, filtered query both stores answer. Rows 1..7 are in scope:
//
//	1 entry stream    1 MiB exact (accepted, not over)
//	2 entry stream    1 MiB + 1
//	3 entry non-stream 8 MiB exact
//	4 proxy stream    8 MiB + 1
//	5 proxy non-stream 16 MiB exact
//	6 proxy non-stream 16 MiB + 1
//	7 proxy stream    32 MiB + 1
//
// Row 0 is before Since, row 8 is after Until, row 9 is a different endpoint,
// and row 10 is a different exchange kind.
func bodySizeParityFixture(marker string, base time.Time) ([]bodySizeTestRow, BodySizeOptions) {
	endpoint := "/v1/bsize-" + marker
	otherEndpoint := endpoint + "-other"
	modelA := "BSize-" + marker + "-A"
	modelB := "bSize-" + marker + "-B"

	rows := []bodySizeTestRow{
		{key: "before-since", time: base, exchangeKind: "entry", endpoint: endpoint, model: modelA, isStream: true, reqBody: 1, resBody: 1},
		{key: "exact-1mib", time: base.Add(time.Second), exchangeKind: "entry", endpoint: endpoint, model: modelA, isStream: true, reqBody: 1 << 20, resBody: 0},
		{key: "over-1mib", time: base.Add(2*time.Second + 250*time.Millisecond), exchangeKind: "entry", endpoint: endpoint, model: modelB, isStream: true, reqBody: (1 << 20) + 1, resBody: 1 << 20},
		{key: "exact-8mib", time: base.Add(3 * time.Second), exchangeKind: "entry", endpoint: endpoint, model: modelA, isStream: false, reqBody: 8 << 20, resBody: (1 << 20) + 1},
		{key: "over-8mib", time: base.Add(4*time.Second + 750*time.Millisecond), exchangeKind: "proxy", endpoint: endpoint, model: modelB, isStream: true, reqBody: (8 << 20) + 1, resBody: 8 << 20},
		{key: "exact-16mib", time: base.Add(5 * time.Second), exchangeKind: "proxy", endpoint: endpoint, model: modelA, isStream: false, reqBody: 16 << 20, resBody: (8 << 20) + 1},
		{key: "over-16mib", time: base.Add(6*time.Second + 500*time.Millisecond), exchangeKind: "proxy", endpoint: endpoint, model: modelB, isStream: false, reqBody: (16 << 20) + 1, resBody: 16 << 20},
		{key: "over-32mib", time: base.Add(7 * time.Second), exchangeKind: "proxy", endpoint: endpoint, model: modelA, isStream: true, reqBody: (32 << 20) + 1, resBody: (16 << 20) + 1},
		{key: "after-until", time: base.Add(8 * time.Second), exchangeKind: "entry", endpoint: endpoint, model: modelB, isStream: true, reqBody: 64 << 20, resBody: 64 << 20},
		{key: "other-endpoint", time: base.Add(2 * time.Second), exchangeKind: "entry", endpoint: otherEndpoint, model: modelA, isStream: true, reqBody: 64 << 20, resBody: 64 << 20},
		{key: "other-kind", time: base.Add(2 * time.Second), exchangeKind: "client", endpoint: endpoint, model: modelA, isStream: true, reqBody: 64 << 20, resBody: 64 << 20},
	}
	opts := BodySizeOptions{
		Filter: BodySizeFilter{
			Since:         base.Add(time.Second),
			Until:         base.Add(7 * time.Second),
			ExchangeKinds: []string{"entry", "proxy"},
			Endpoint:      endpoint,
		},
		Columns: []BodySizeColumn{BodySizeColumnReqBody, BodySizeColumnResBody},
		GroupBy: []BodySizeDimension{BodySizeDimensionExchangeKind, BodySizeDimensionIsStream},
	}
	return rows, opts
}
