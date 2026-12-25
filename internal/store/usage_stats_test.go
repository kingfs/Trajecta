package store

import (
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// usageTestRow is one indexed trace the usage tests seed through the normal
// log upsert path.
type usageTestRow struct {
	requestID    string
	at           time.Time
	endpoint     string
	provider     string
	model        string
	status       int
	errorText    string
	tokens       int
	ttftMs       int64
	durationMs   int64
	exchangeKind string
	// blankLabels clears endpoint/provider/model after indexing, because the
	// upsert path classifies an empty provider/endpoint from the URL.
	blankLabels bool
}

func seedUsageRows(t *testing.T, st *Store, dir string, rows []usageTestRow) {
	t.Helper()
	for index, row := range rows {
		requestID := row.requestID
		if requestID == "" {
			requestID = fmt.Sprintf("usage-seed-%d", index)
		}
		path := filepath.Join(dir, requestID+".http")
		if err := os.WriteFile(path, []byte("# usage stats fixture\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", path, err)
		}
		header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
		header.Meta.RequestID = requestID
		header.Meta.Time = row.at
		header.Meta.Model = row.model
		header.Meta.Provider = row.provider
		header.Meta.Operation = "chat_completions"
		header.Meta.Endpoint = row.endpoint
		header.Meta.URL = "http://proxy.local" + row.endpoint
		header.Meta.Method = http.MethodPost
		header.Meta.StatusCode = row.status
		header.Meta.Error = row.errorText
		header.Meta.DurationMs = row.durationMs
		header.Meta.TTFTMs = row.ttftMs
		header.Meta.ExchangeKind = row.exchangeKind
		header.Usage.TotalTokens = row.tokens
		if err := st.UpsertLogWithGrouping(path, header, GroupingInfo{}); err != nil {
			t.Fatalf("UpsertLogWithGrouping(%q) error = %v", requestID, err)
		}
		if row.blankLabels {
			if _, err := st.db.Exec(`UPDATE logs SET endpoint = '', provider = '', model = '' WHERE request_id = ?`, requestID); err != nil {
				t.Fatalf("blank labels for %q: %v", requestID, err)
			}
		}
	}
}

// seedUsageAggregationFixture returns the fixed anchor and seeds rows that
// exercise every definition at once: successes, HTTP failures, a 2xx with an
// error text, zero-token/zero-latency rows, an empty-label group, a local
// Responses child row (exchange_kind=model, excluded), a non-visible exchange
// kind, a row before the timeline grid, and a row outside the window.
func seedUsageAggregationFixture(t *testing.T, st *Store, dir string) time.Time {
	t.Helper()
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	since := anchor.Add(-24 * time.Hour)
	timeMinus := func(base time.Time, d time.Duration) time.Time { return base.Add(-d) }
	rows := []usageTestRow{
		{requestID: "chat-ok", at: timeMinus(anchor, time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 100, ttftMs: 100, durationMs: 500, exchangeKind: "entry"},
		// Same minute as chat-ok: two rows make the busiest-minute peak 2.
		{requestID: "chat-500", at: timeMinus(anchor, time.Hour).Add(30 * time.Second), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 500, errorText: "upstream", tokens: 50},
		{requestID: "chat-proxy", at: timeMinus(anchor, time.Hour).Add(2 * time.Minute), endpoint: "/v1/chat/completions", provider: "OpenAI", model: "GPT-4o", status: 200, tokens: 30, ttftMs: 300, durationMs: 900, exchangeKind: "proxy"},
		{requestID: "messages-ok", at: timeMinus(anchor, 2*time.Hour), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 200, tokens: 200, ttftMs: 200, durationMs: 1500, exchangeKind: "entry"},
		// 2xx with an error text is a failure under the Overview success rule,
		// but its tokens and positive latency samples still count.
		{requestID: "messages-2xx-error", at: timeMinus(anchor, 2*time.Hour).Add(time.Minute), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 200, errorText: "stream broke", tokens: 10, ttftMs: 50, durationMs: 300, exchangeKind: "entry"},
		{requestID: "messages-zero", at: timeMinus(anchor, 2*time.Hour).Add(2 * time.Minute), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 200, exchangeKind: "entry"},
		{requestID: "blank-labels", at: timeMinus(anchor, 10*time.Minute), status: 204, exchangeKind: "entry", blankLabels: true},
		{requestID: "responses-ok", at: timeMinus(anchor, 3*time.Hour), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 400, ttftMs: 400, durationMs: 1000, exchangeKind: "entry"},
		// Inside the window but before the 09:00 timeline grid: counted in the
		// summary and peaks, not in any returned bucket.
		{requestID: "responses-old-in-window", at: timeMinus(anchor, 5*time.Hour), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 999, ttftMs: 999, durationMs: 999, exchangeKind: "entry"},
		// Local Responses internal child row: must never be double counted.
		{requestID: "responses-model-child", at: timeMinus(anchor, 2*time.Hour), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 5000, ttftMs: 5000, durationMs: 5000, exchangeKind: "model"},
		{requestID: "other-exchange-kind", at: timeMinus(anchor, 2*time.Hour), endpoint: "/v1/ignored", provider: "openai", model: "gpt-4o", status: 200, tokens: 8000, ttftMs: 8000, durationMs: 8000, exchangeKind: "child"},
		// Outside the window: must not contribute to the summary.
		{requestID: "outside-window", at: timeMinus(since, time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 7000, ttftMs: 7000, durationMs: 7000, exchangeKind: "entry"},
	}
	seedUsageRows(t, st, dir, rows)
	return anchor
}

func usageTestOptions(dimension UsageDimension, anchor time.Time) UsageStatsOptions {
	return UsageStatsOptions{
		Dimension:   dimension,
		Since:       anchor.Add(-24 * time.Hour),
		Anchor:      anchor,
		BucketSize:  time.Hour,
		BucketCount: 4,
		Location:    time.UTC,
	}
}

func assertUsageTestNear(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("%s = %v, want %v (tolerance %v)", name, got, want, tolerance)
	}
}

func TestUsageStatsAggregatesEndpointModelAndProvider(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := seedUsageAggregationFixture(t, st, dir)

	// The fixture's window summary is shared by every dimension.
	type wantSummary struct {
		requests, success, failed int
		successRate               float64
		tokens                    int
		avgTTFT, avgDuration      int
		p95TTFT, p95Duration      int
		peakRPM, peakTPM          int
	}
	wantSummaryValues := wantSummary{
		requests: 9, success: 7, failed: 2,
		successRate: 100.0 * 7 / 9,
		tokens:      1789,
		avgTTFT:     342, avgDuration: 867,
		p95TTFT: 999, p95Duration: 1500,
		peakRPM: 2, peakTPM: 400,
	}

	cases := []struct {
		name      string
		dimension UsageDimension
		items     []UsageStatsItem
	}{
		{
			name:      "endpoint",
			dimension: UsageDimensionEndpoint,
			items: []UsageStatsItem{
				{Label: "/v1/chat/completions", RequestCount: 3, SuccessRequest: 2, FailedRequest: 1, SuccessRate: 100.0 * 2 / 3, TotalTokens: 180, AvgTTFTMs: 200, AvgDurationMs: 700, P95TTFTMs: 300, P95DurationMs: 900, RequestShare: 100.0 * 3 / 9, TokenShare: 100.0 * 180 / 1789},
				{Label: "/v1/messages", RequestCount: 3, SuccessRequest: 2, FailedRequest: 1, SuccessRate: 100.0 * 2 / 3, TotalTokens: 210, AvgTTFTMs: 125, AvgDurationMs: 900, P95TTFTMs: 200, P95DurationMs: 1500, RequestShare: 100.0 * 3 / 9, TokenShare: 100.0 * 210 / 1789},
				{Label: "/v1/responses", RequestCount: 2, SuccessRequest: 2, FailedRequest: 0, SuccessRate: 100, TotalTokens: 1399, AvgTTFTMs: 700, AvgDurationMs: 1000, P95TTFTMs: 999, P95DurationMs: 1000, RequestShare: 100.0 * 2 / 9, TokenShare: 100.0 * 1399 / 1789},
				{Label: "", RequestCount: 1, SuccessRequest: 1, FailedRequest: 0, SuccessRate: 100, TotalTokens: 0, AvgTTFTMs: 0, AvgDurationMs: 0, P95TTFTMs: 0, P95DurationMs: 0, RequestShare: 100.0 * 1 / 9, TokenShare: 0},
			},
		},
		{
			name:      "provider",
			dimension: UsageDimensionProvider,
			items: []UsageStatsItem{
				{Label: "openai", RequestCount: 4, SuccessRequest: 3, FailedRequest: 1, SuccessRate: 75, TotalTokens: 1549, AvgTTFTMs: 500, AvgDurationMs: 833, P95TTFTMs: 999, P95DurationMs: 1000, RequestShare: 100.0 * 4 / 9, TokenShare: 100.0 * 1549 / 1789},
				{Label: "anthropic", RequestCount: 3, SuccessRequest: 2, FailedRequest: 1, SuccessRate: 100.0 * 2 / 3, TotalTokens: 210, AvgTTFTMs: 125, AvgDurationMs: 900, P95TTFTMs: 200, P95DurationMs: 1500, RequestShare: 100.0 * 3 / 9, TokenShare: 100.0 * 210 / 1789},
				{Label: "", RequestCount: 1, SuccessRequest: 1, FailedRequest: 0, SuccessRate: 100, TotalTokens: 0, AvgTTFTMs: 0, AvgDurationMs: 0, P95TTFTMs: 0, P95DurationMs: 0, RequestShare: 100.0 * 1 / 9, TokenShare: 0},
				{Label: "OpenAI", RequestCount: 1, SuccessRequest: 1, FailedRequest: 0, SuccessRate: 100, TotalTokens: 30, AvgTTFTMs: 300, AvgDurationMs: 900, P95TTFTMs: 300, P95DurationMs: 900, RequestShare: 100.0 * 1 / 9, TokenShare: 100.0 * 30 / 1789},
			},
		},
		{
			name:      "model",
			dimension: UsageDimensionModel,
			items: []UsageStatsItem{
				{Label: "gpt-4o", RequestCount: 5, SuccessRequest: 4, FailedRequest: 1, SuccessRate: 80, TotalTokens: 1579, AvgTTFTMs: 450, AvgDurationMs: 850, P95TTFTMs: 999, P95DurationMs: 1000, RequestShare: 100.0 * 5 / 9, TokenShare: 100.0 * 1579 / 1789},
				{Label: "claude-3", RequestCount: 3, SuccessRequest: 2, FailedRequest: 1, SuccessRate: 100.0 * 2 / 3, TotalTokens: 210, AvgTTFTMs: 125, AvgDurationMs: 900, P95TTFTMs: 200, P95DurationMs: 1500, RequestShare: 100.0 * 3 / 9, TokenShare: 100.0 * 210 / 1789},
				{Label: "", RequestCount: 1, SuccessRequest: 1, FailedRequest: 0, SuccessRate: 100, TotalTokens: 0, AvgTTFTMs: 0, AvgDurationMs: 0, P95TTFTMs: 0, P95DurationMs: 0, RequestShare: 100.0 * 1 / 9, TokenShare: 0},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := st.UsageStats(usageTestOptions(tc.dimension, anchor))
			if err != nil {
				t.Fatalf("UsageStats(%s) error = %v", tc.dimension, err)
			}
			if got.Dimension != tc.dimension {
				t.Fatalf("dimension = %q, want %q", got.Dimension, tc.dimension)
			}
			if !got.Since.Equal(anchor.Add(-24*time.Hour)) || !got.Until.Equal(anchor) {
				t.Fatalf("bounds = [%s, %s], want [%s, %s]", got.Since, got.Until, anchor.Add(-24*time.Hour), anchor)
			}
			summary := got.Summary
			if summary.RequestCount != wantSummaryValues.requests || summary.SuccessRequest != wantSummaryValues.success || summary.FailedRequest != wantSummaryValues.failed {
				t.Fatalf("summary counts = %+v, want requests=%d success=%d failed=%d", summary, wantSummaryValues.requests, wantSummaryValues.success, wantSummaryValues.failed)
			}
			assertUsageTestNear(t, "summary.success_rate", summary.SuccessRate, wantSummaryValues.successRate, 1e-9)
			if summary.TotalTokens != wantSummaryValues.tokens {
				t.Fatalf("summary.total_tokens = %d, want %d", summary.TotalTokens, wantSummaryValues.tokens)
			}
			if summary.AvgTTFTMs != wantSummaryValues.avgTTFT || int(summary.AvgDurationMs) != wantSummaryValues.avgDuration {
				t.Fatalf("summary averages = ttft %d / duration %d, want %d / %d", summary.AvgTTFTMs, summary.AvgDurationMs, wantSummaryValues.avgTTFT, wantSummaryValues.avgDuration)
			}
			if summary.P95TTFTMs != wantSummaryValues.p95TTFT || int(summary.P95DurationMs) != wantSummaryValues.p95Duration {
				t.Fatalf("summary p95 = ttft %d / duration %d, want %d / %d", summary.P95TTFTMs, summary.P95DurationMs, wantSummaryValues.p95TTFT, wantSummaryValues.p95Duration)
			}
			if summary.PeakRPM != wantSummaryValues.peakRPM || summary.PeakTPM != wantSummaryValues.peakTPM {
				t.Fatalf("summary peak = rpm %d / tpm %d, want %d / %d", summary.PeakRPM, summary.PeakTPM, wantSummaryValues.peakRPM, wantSummaryValues.peakTPM)
			}
			// No seeded row is in the trailing 60s of real time; the average
			// rates divide by the explicit 24h window.
			if summary.CurrentRPM != 0 || summary.CurrentTPM != 0 {
				t.Fatalf("current rates = %d/%d, want 0/0", summary.CurrentRPM, summary.CurrentTPM)
			}
			if summary.RatesSampledAt.IsZero() {
				t.Fatalf("summary.rates_sampled_at is zero for a non-empty window")
			}
			assertUsageTestNear(t, "summary.avg_rpm", summary.AvgRPM, float64(wantSummaryValues.requests)/1440, 1e-9)
			assertUsageTestNear(t, "summary.avg_tpm", summary.AvgTPM, float64(wantSummaryValues.tokens)/1440, 1e-9)

			if got.Total != len(tc.items) || got.TotalPages != 1 || len(got.Items) != len(tc.items) || got.HasMore {
				t.Fatalf("pagination = total %d pages %d items %d has_more %v, want %d groups on one page", got.Total, got.TotalPages, len(got.Items), got.HasMore, len(tc.items))
			}
			for index, want := range tc.items {
				item := got.Items[index]
				if item.Label != want.Label || item.RequestCount != want.RequestCount || item.SuccessRequest != want.SuccessRequest || item.FailedRequest != want.FailedRequest || item.TotalTokens != want.TotalTokens {
					t.Fatalf("item[%d] = %+v, want %+v", index, item, want)
				}
				assertUsageTestNear(t, fmt.Sprintf("item[%d].success_rate", index), item.SuccessRate, want.SuccessRate, 1e-9)
				if item.AvgTTFTMs != want.AvgTTFTMs || item.AvgDurationMs != want.AvgDurationMs || item.P95TTFTMs != want.P95TTFTMs || item.P95DurationMs != want.P95DurationMs {
					t.Fatalf("item[%d] latencies = %+v, want %+v", index, item, want)
				}
				assertUsageTestNear(t, fmt.Sprintf("item[%d].request_share", index), item.RequestShare, want.RequestShare, 1e-9)
				assertUsageTestNear(t, fmt.Sprintf("item[%d].token_share", index), item.TokenShare, want.TokenShare, 1e-9)
			}
		})
	}

	// Timeline and hotspots use the endpoint dimension's group set.
	got, err := st.UsageStats(usageTestOptions(UsageDimensionEndpoint, anchor))
	if err != nil {
		t.Fatalf("UsageStats(endpoint) error = %v", err)
	}
	wantTimeline := []UsageStatsTimelineItem{
		{Time: time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC), RequestCount: 1, SuccessRequest: 1, FailedRequest: 0, SuccessRate: 100, TotalTokens: 400, AvgTTFTMs: 400, AvgDurationMs: 1000},
		{Time: time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC), RequestCount: 3, SuccessRequest: 2, FailedRequest: 1, SuccessRate: 100.0 * 2 / 3, TotalTokens: 210, AvgTTFTMs: 125, AvgDurationMs: 900},
		{Time: time.Date(2026, 10, 8, 11, 0, 0, 0, time.UTC), RequestCount: 3, SuccessRequest: 2, FailedRequest: 1, SuccessRate: 100.0 * 2 / 3, TotalTokens: 180, AvgTTFTMs: 200, AvgDurationMs: 700},
		{Time: time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC), RequestCount: 1, SuccessRequest: 1, FailedRequest: 0, SuccessRate: 100, TotalTokens: 0, AvgTTFTMs: 0, AvgDurationMs: 0},
	}
	if len(got.Timeline) != len(wantTimeline) {
		t.Fatalf("timeline length = %d, want %d", len(got.Timeline), len(wantTimeline))
	}
	for index, want := range wantTimeline {
		item := got.Timeline[index]
		if !item.Time.Equal(want.Time) || item.RequestCount != want.RequestCount || item.SuccessRequest != want.SuccessRequest || item.FailedRequest != want.FailedRequest || item.TotalTokens != want.TotalTokens || item.AvgTTFTMs != want.AvgTTFTMs || item.AvgDurationMs != want.AvgDurationMs {
			t.Fatalf("timeline[%d] = %+v, want %+v", index, item, want)
		}
		assertUsageTestNear(t, fmt.Sprintf("timeline[%d].success_rate", index), item.SuccessRate, want.SuccessRate, 1e-9)
	}

	assertHotspotLabels(t, "requests", got.Hotspots.Requests, []string{"/v1/chat/completions", "/v1/messages", "/v1/responses", ""}, []int64{3, 3, 2, 1})
	assertHotspotLabels(t, "tokens", got.Hotspots.Tokens, []string{"/v1/responses", "/v1/messages", "/v1/chat/completions"}, []int64{1399, 210, 180})
	assertHotspotLabels(t, "failures", got.Hotspots.Failures, []string{"/v1/chat/completions", "/v1/messages"}, []int64{1, 1})
	assertHotspotLabels(t, "latency", got.Hotspots.Latency, []string{"/v1/messages", "/v1/responses", "/v1/chat/completions"}, []int64{1500, 1000, 900})
}

func assertHotspotLabels(t *testing.T, name string, items []UsageStatsHotspotItem, wantLabels []string, wantValues []int64) {
	t.Helper()
	if len(items) != len(wantLabels) {
		t.Fatalf("%s hotspots = %+v, want %d entries", name, items, len(wantLabels))
	}
	for index := range items {
		if items[index].Label != wantLabels[index] || items[index].Value != wantValues[index] {
			t.Fatalf("%s hotspot[%d] = %+v, want label %q value %d", name, index, items[index], wantLabels[index], wantValues[index])
		}
	}
}

func TestUsageStatsClientVisibleRowFilterAndWindowState(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	seedUsageAggregationFixture(t, st, dir)
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)

	// The model child row belongs to a different endpoint; endpoint grouping
	// must not contain it at all rather than merely not counting it.
	endpointResult, err := st.UsageStats(usageTestOptions(UsageDimensionEndpoint, anchor))
	if err != nil {
		t.Fatalf("UsageStats(endpoint) error = %v", err)
	}
	for _, item := range endpointResult.Items {
		if item.Label == "/v1/ignored" {
			t.Fatalf("non-client-visible exchange kind leaked into items: %+v", item)
		}
	}

	// Every row in the window is client-visible once the local model child and
	// the unknown exchange kind are excluded; the summary counts sum exactly
	// to the endpoint groups (including the empty label).
	sumRequests, sumSuccess, sumTokens := 0, 0, 0
	for _, item := range endpointResult.Items {
		sumRequests += item.RequestCount
		sumSuccess += item.SuccessRequest
		sumTokens += item.TotalTokens
	}
	if sumRequests != endpointResult.Summary.RequestCount || sumSuccess != endpointResult.Summary.SuccessRequest || sumTokens != endpointResult.Summary.TotalTokens {
		t.Fatalf("endpoint items do not sum to summary: items=%d/%d/%d summary=%+v", sumRequests, sumSuccess, sumTokens, endpointResult.Summary)
	}
}

func TestUsageStatsSortAndPagination(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := seedUsageAggregationFixture(t, st, dir)

	orderBySort := func(t *testing.T, sortKey string) []string {
		t.Helper()
		opts := usageTestOptions(UsageDimensionEndpoint, anchor)
		opts.Sort = sortKey
		result, err := st.UsageStats(opts)
		if err != nil {
			t.Fatalf("UsageStats(sort=%s) error = %v", sortKey, err)
		}
		labels := make([]string, 0, len(result.Items))
		for _, item := range result.Items {
			labels = append(labels, item.Label)
		}
		return labels
	}

	t.Run("requests is the default and unknown sort falls back to it", func(t *testing.T) {
		want := []string{"/v1/chat/completions", "/v1/messages", "/v1/responses", ""}
		if got := orderBySort(t, ""); !usageTestEqualStrings(got, want) {
			t.Fatalf("default sort = %v, want %v", got, want)
		}
		if got := orderBySort(t, "nonsense"); !usageTestEqualStrings(got, want) {
			t.Fatalf("unknown sort = %v, want %v", got, want)
		}
	})
	t.Run("tokens", func(t *testing.T) {
		want := []string{"/v1/responses", "/v1/messages", "/v1/chat/completions", ""}
		if got := orderBySort(t, "tokens"); !usageTestEqualStrings(got, want) {
			t.Fatalf("tokens sort = %v, want %v", got, want)
		}
	})
	t.Run("failures", func(t *testing.T) {
		// chat and messages tie on 1 failure (label ASC); the zero-failure
		// groups tie too and sort by label ASC with the empty label first.
		want := []string{"/v1/chat/completions", "/v1/messages", "", "/v1/responses"}
		if got := orderBySort(t, "failures"); !usageTestEqualStrings(got, want) {
			t.Fatalf("failures sort = %v, want %v", got, want)
		}
	})
	t.Run("latency", func(t *testing.T) {
		want := []string{"/v1/messages", "/v1/responses", "/v1/chat/completions", ""}
		if got := orderBySort(t, "latency"); !usageTestEqualStrings(got, want) {
			t.Fatalf("latency sort = %v, want %v", got, want)
		}
	})

	t.Run("pagination", func(t *testing.T) {
		opts := usageTestOptions(UsageDimensionEndpoint, anchor)
		opts.Page = 2
		opts.PageSize = 2
		result, err := st.UsageStats(opts)
		if err != nil {
			t.Fatalf("UsageStats(page=2) error = %v", err)
		}
		if result.Page != 2 || result.PageSize != 2 || result.Total != 4 || result.TotalPages != 2 || result.HasMore {
			t.Fatalf("page 2 metadata = page:%d size:%d total:%d pages:%d has_more:%v", result.Page, result.PageSize, result.Total, result.TotalPages, result.HasMore)
		}
		if len(result.Items) != 2 || result.Items[0].Label != "/v1/responses" || result.Items[1].Label != "" {
			t.Fatalf("page 2 items = %+v, want responses then the empty label", result.Items)
		}

		opts.Page = 1
		opts.PageSize = 3
		result, err = st.UsageStats(opts)
		if err != nil {
			t.Fatalf("UsageStats(page=1,size=3) error = %v", err)
		}
		if result.TotalPages != 2 || !result.HasMore || len(result.Items) != 3 {
			t.Fatalf("page 1 of 3 = pages:%d has_more:%v items:%d", result.TotalPages, result.HasMore, len(result.Items))
		}

		// A page past the last page is an empty non-nil list, and page/page_size
		// normalization follows the shared contract.
		opts.Page = 9
		opts.PageSize = 2
		result, err = st.UsageStats(opts)
		if err != nil {
			t.Fatalf("UsageStats(page=9) error = %v", err)
		}
		if result.Page != 9 || result.HasMore || result.Items == nil || len(result.Items) != 0 {
			t.Fatalf("out-of-range page = page:%d has_more:%v items:%#v", result.Page, result.HasMore, result.Items)
		}

		for _, tc := range []struct {
			page, pageSize, wantPage, wantSize int
		}{
			{page: 0, pageSize: 0, wantPage: 1, wantSize: 50},
			{page: -3, pageSize: -1, wantPage: 1, wantSize: 50},
			{page: 1, pageSize: 999, wantPage: 1, wantSize: 200},
		} {
			opts := usageTestOptions(UsageDimensionEndpoint, anchor)
			opts.Page, opts.PageSize = tc.page, tc.pageSize
			result, err := st.UsageStats(opts)
			if err != nil {
				t.Fatalf("UsageStats(page=%d,size=%d) error = %v", tc.page, tc.pageSize, err)
			}
			if result.Page != tc.wantPage || result.PageSize != tc.wantSize {
				t.Fatalf("normalized page/page_size = %d/%d, want %d/%d", result.Page, result.PageSize, tc.wantPage, tc.wantSize)
			}
		}
	})
}

func TestUsageStatsLatencySortTieBreaksByAverageDuration(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	// Both endpoints have the same p95 duration (500) but different averages:
	// fast has [100, 500] avg 300; slow has [500, 500] avg 500. The latency sort
	// breaks the p95 tie by avg_duration_ms DESC.
	seedUsageRows(t, st, dir, []usageTestRow{
		{requestID: "fast-1", at: anchor.Add(-time.Hour), endpoint: "/v1/fast", provider: "p", model: "m", status: 200, durationMs: 100, exchangeKind: "entry"},
		{requestID: "fast-2", at: anchor.Add(-time.Hour).Add(time.Second), endpoint: "/v1/fast", provider: "p", model: "m", status: 200, durationMs: 500, exchangeKind: "entry"},
		{requestID: "slow-1", at: anchor.Add(-2 * time.Hour), endpoint: "/v1/slow", provider: "p", model: "m", status: 200, durationMs: 500, exchangeKind: "entry"},
		{requestID: "slow-2", at: anchor.Add(-2 * time.Hour).Add(time.Second), endpoint: "/v1/slow", provider: "p", model: "m", status: 200, durationMs: 500, exchangeKind: "entry"},
	})

	opts := usageTestOptions(UsageDimensionEndpoint, anchor)
	opts.Sort = "latency"
	result, err := st.UsageStats(opts)
	if err != nil {
		t.Fatalf("UsageStats(latency) error = %v", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %+v, want 2", result.Items)
	}
	if result.Items[0].Label != "/v1/slow" || result.Items[0].P95DurationMs != 500 || result.Items[0].AvgDurationMs != 500 {
		t.Fatalf("first latency item = %+v, want slow with p95 500 and avg 500", result.Items[0])
	}
	if result.Items[1].Label != "/v1/fast" || result.Items[1].P95DurationMs != 500 || result.Items[1].AvgDurationMs != 300 {
		t.Fatalf("second latency item = %+v, want fast with p95 500 and avg 300", result.Items[1])
	}
}

func TestUsageStatsHotspotsTopFiveAndZeroExclusion(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)

	var rows []usageTestRow
	for index := 6; index >= 1; index-- {
		endpoint := fmt.Sprintf("/v1/ep%d", index)
		for request := 0; request < index; request++ {
			tokens := 10
			if index == 6 {
				tokens = 0
			}
			rows = append(rows, usageTestRow{
				requestID:    fmt.Sprintf("ep%d-req%d", index, request),
				at:           anchor.Add(-time.Duration(index) * time.Hour).Add(time.Duration(request) * time.Second),
				endpoint:     endpoint,
				provider:     "p",
				model:        "m",
				status:       200,
				tokens:       tokens,
				durationMs:   int64(index * 100),
				exchangeKind: "entry",
			})
		}
	}
	rows = append(rows, usageTestRow{
		requestID: "ep7-failure", at: anchor.Add(-7 * time.Hour), endpoint: "/v1/ep7", provider: "p", model: "m", status: 500, errorText: "boom", exchangeKind: "entry",
	})
	seedUsageRows(t, st, dir, rows)

	opts := usageTestOptions(UsageDimensionEndpoint, anchor)
	result, err := st.UsageStats(opts)
	if err != nil {
		t.Fatalf("UsageStats() error = %v", err)
	}
	if result.Total != 7 {
		t.Fatalf("total groups = %d, want 7", result.Total)
	}
	assertHotspotLabels(t, "requests", result.Hotspots.Requests,
		[]string{"/v1/ep6", "/v1/ep5", "/v1/ep4", "/v1/ep3", "/v1/ep2"},
		[]int64{6, 5, 4, 3, 2})
	assertHotspotLabels(t, "tokens", result.Hotspots.Tokens,
		[]string{"/v1/ep5", "/v1/ep4", "/v1/ep3", "/v1/ep2", "/v1/ep1"},
		[]int64{50, 40, 30, 20, 10})
	assertHotspotLabels(t, "failures", result.Hotspots.Failures,
		[]string{"/v1/ep7"}, []int64{1})
	assertHotspotLabels(t, "latency", result.Hotspots.Latency,
		[]string{"/v1/ep6", "/v1/ep5", "/v1/ep4", "/v1/ep3", "/v1/ep2"},
		[]int64{600, 500, 400, 300, 200})

	// The default page still carries every group even though hotspots are top 5.
	if len(result.Items) != 7 {
		t.Fatalf("page items = %d, want all 7 groups", len(result.Items))
	}
}

func TestUsageStatsNearestRankP95(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)

	// endpoint A: 20 positive samples 1..20 plus one zero sample. count=20 =>
	// nearest rank ceil(20*0.95)=19 => the 19th sorted value is 19.
	// endpoint B: 21 positive samples 1..21. count=21 => ceil(21*0.95)=20
	// => the 20th sorted value is 20 (not the maximum 21).
	var rows []usageTestRow
	for value := 1; value <= 20; value++ {
		rows = append(rows, usageTestRow{
			requestID:    fmt.Sprintf("p95-a-%02d", value),
			at:           anchor.Add(-time.Duration(value) * time.Minute),
			endpoint:     "/v1/a",
			provider:     "p",
			model:        "m",
			status:       200,
			ttftMs:       int64(value),
			durationMs:   int64(value * 10),
			exchangeKind: "entry",
		})
	}
	rows = append(rows, usageTestRow{
		requestID: "p95-a-zero", at: anchor.Add(-21 * time.Minute), endpoint: "/v1/a", provider: "p", model: "m", status: 200, exchangeKind: "entry",
	})
	for value := 1; value <= 21; value++ {
		rows = append(rows, usageTestRow{
			requestID:    fmt.Sprintf("p95-b-%02d", value),
			at:           anchor.Add(-time.Duration(value) * time.Minute),
			endpoint:     "/v1/b",
			provider:     "p",
			model:        "m",
			status:       200,
			ttftMs:       int64(value),
			durationMs:   int64(value * 10),
			exchangeKind: "entry",
		})
	}
	seedUsageRows(t, st, dir, rows)

	result, err := st.UsageStats(usageTestOptions(UsageDimensionEndpoint, anchor))
	if err != nil {
		t.Fatalf("UsageStats() error = %v", err)
	}
	byLabel := map[string]UsageStatsItem{}
	for _, item := range result.Items {
		byLabel[item.Label] = item
	}
	a := byLabel["/v1/a"]
	if a.RequestCount != 21 || a.P95TTFTMs != 19 || a.P95DurationMs != 190 {
		t.Fatalf("endpoint A = %+v, want 21 requests (20 positive samples) p95 ttft 19 / duration 190", a)
	}
	b := byLabel["/v1/b"]
	if b.RequestCount != 21 || b.P95TTFTMs != 20 || b.P95DurationMs != 200 {
		t.Fatalf("endpoint B = %+v, want 21 requests p95 ttft 20 / duration 200", b)
	}
	// Summary has 41 positive samples: two copies of 1..20 and one 21.
	// ceil(41*0.95)=39 => the 39th sorted value (1,1,2,2,...,20,20,21) is 20.
	if result.Summary.P95TTFTMs != 20 || result.Summary.P95DurationMs != 200 {
		t.Fatalf("summary p95 = %d/%d, want 20/200", result.Summary.P95TTFTMs, result.Summary.P95DurationMs)
	}
	if result.Summary.AvgTTFTMs != 11 || result.Summary.AvgDurationMs != 108 {
		// positive sum = 2*(1+..+20)+21 = 441; 441/41 = 10.756 -> 11.
		// duration sum = 10*441 = 4410; 4410/41 = 107.56 -> 108.
		t.Fatalf("summary averages = %d/%d, want 11/108", result.Summary.AvgTTFTMs, result.Summary.AvgDurationMs)
	}
}

func TestUsageStatsWindowsFiltersAndAllAnchor(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	seedUsageRows(t, st, dir, []usageTestRow{
		{requestID: "w-1h", at: anchor.Add(-time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 10, exchangeKind: "entry"},
		{requestID: "w-3d", at: anchor.Add(-3 * 24 * time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 10, exchangeKind: "entry"},
		{requestID: "w-20d", at: anchor.Add(-20 * 24 * time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 10, exchangeKind: "entry"},
		{requestID: "w-40d", at: anchor.Add(-40 * 24 * time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 10, exchangeKind: "entry"},
	})

	for _, tc := range []struct {
		name     string
		since    time.Time
		wantRows int
	}{
		{name: "today/24h", since: anchor.Add(-24 * time.Hour), wantRows: 1},
		{name: "7d", since: anchor.Add(-7 * 24 * time.Hour), wantRows: 2},
		{name: "30d", since: anchor.Add(-30 * 24 * time.Hour), wantRows: 3},
		{name: "all", since: time.Time{}, wantRows: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := usageTestOptions(UsageDimensionEndpoint, anchor)
			opts.Since = tc.since
			result, err := st.UsageStats(opts)
			if err != nil {
				t.Fatalf("UsageStats() error = %v", err)
			}
			if result.Summary.RequestCount != tc.wantRows || result.Summary.TotalTokens != tc.wantRows*10 {
				t.Fatalf("summary = %+v, want %d rows / %d tokens", result.Summary, tc.wantRows, tc.wantRows*10)
			}
			if !result.Until.Equal(anchor) {
				t.Fatalf("until = %s, want explicit anchor %s", result.Until, anchor)
			}
			if tc.since.IsZero() {
				if result.Summary.AvgRPM != 0 || result.Summary.AvgTPM != 0 {
					t.Fatalf("all-time average rates = %v/%v, want 0/0", result.Summary.AvgRPM, result.Summary.AvgTPM)
				}
				if !result.Since.IsZero() {
					t.Fatalf("all-time since = %s, want zero", result.Since)
				}
			} else if !result.Since.Equal(tc.since) {
				t.Fatalf("since = %s, want %s", result.Since, tc.since)
			}
		})
	}

	t.Run("all without explicit anchor uses latest matching record", func(t *testing.T) {
		opts := usageTestOptions(UsageDimensionEndpoint, time.Time{})
		opts.Since = time.Time{}
		opts.Anchor = time.Time{}
		opts.BucketSize = 24 * time.Hour
		opts.BucketCount = 3
		result, err := st.UsageStats(opts)
		if err != nil {
			t.Fatalf("UsageStats(all) error = %v", err)
		}
		wantLatest := anchor.Add(-time.Hour)
		if !result.Until.Equal(wantLatest) {
			t.Fatalf("all-time until = %s, want latest record %s", result.Until, wantLatest)
		}
		if len(result.Timeline) != 3 {
			t.Fatalf("all-time timeline length = %d, want 3", len(result.Timeline))
		}
		// The latest record is on 2026-10-08, so the last 24h bucket opens on
		// 2026-10-08 and holds it; the earlier rows fall outside the 3-day grid.
		last := result.Timeline[2]
		if !last.Time.Equal(time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)) || last.RequestCount != 1 || last.TotalTokens != 10 {
			t.Fatalf("last all-time bucket = %+v, want 2026-10-08 with one request", last)
		}
	})
}

func TestUsageStatsFiltersMatchTraceListSemantics(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	seedUsageRows(t, st, dir, []usageTestRow{
		{requestID: "f1", at: anchor.Add(-time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 10, exchangeKind: "entry"},
		{requestID: "f2", at: anchor.Add(-time.Hour).Add(time.Second), endpoint: "/v1/chat/completions", provider: "OpenAI", model: "GPT-4o", status: 200, tokens: 10, exchangeKind: "entry"},
		{requestID: "f3", at: anchor.Add(-2 * time.Hour), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3-5-sonnet", status: 200, tokens: 10, exchangeKind: "entry"},
		{requestID: "f4", at: anchor.Add(-3 * time.Hour), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o-mini", status: 200, tokens: 10, exchangeKind: "entry"},
		{requestID: "f5", at: anchor.Add(-4 * time.Hour), endpoint: "/v1/random", provider: "openai", model: "gpt-4o", status: 200, tokens: 10, exchangeKind: "entry"},
	})

	cases := []struct {
		name     string
		model    string
		provider string
		endpoint string
		want     int
	}{
		{name: "model is case-insensitive substring", model: "GPT-4o", want: 4},
		{name: "model matches a different family", model: "claude", want: 1},
		{name: "provider is case-insensitive exact", provider: "openai", want: 4},
		{name: "provider is not a substring match", provider: "open", want: 0},
		{name: "endpoint is case-insensitive substring", endpoint: "MESSAGES", want: 1},
		{name: "endpoint substring narrows to chat routes", endpoint: "chat", want: 2},
		{name: "filters combine with AND", model: "gpt", provider: "openai", endpoint: "responses", want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := usageTestOptions(UsageDimensionEndpoint, anchor)
			opts.Model = tc.model
			opts.Provider = tc.provider
			opts.Endpoint = tc.endpoint
			result, err := st.UsageStats(opts)
			if err != nil {
				t.Fatalf("UsageStats() error = %v", err)
			}
			if result.Summary.RequestCount != tc.want {
				t.Fatalf("requests = %d, want %d (summary=%+v)", result.Summary.RequestCount, tc.want, result.Summary)
			}
		})
	}
}

func TestUsageStatsEmptyStoreAndEmptyFilteredWindow(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	// Empty store, finite window with an explicit anchor.
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	result, err := st.UsageStats(usageTestOptions(UsageDimensionEndpoint, anchor))
	if err != nil {
		t.Fatalf("UsageStats(empty) error = %v", err)
	}
	if result.Summary != (UsageStatsSummary{}) {
		t.Fatalf("empty summary = %+v, want zero", result.Summary)
	}
	if result.Items == nil || len(result.Items) != 0 || result.Total != 0 || result.TotalPages != 0 || result.HasMore {
		t.Fatalf("empty page = items:%#v total:%d pages:%d has_more:%v", result.Items, result.Total, result.TotalPages, result.HasMore)
	}
	if result.Hotspots.Requests == nil || result.Hotspots.Tokens == nil || result.Hotspots.Failures == nil || result.Hotspots.Latency == nil {
		t.Fatalf("empty hotspots must be non-nil arrays: %+v", result.Hotspots)
	}
	if len(result.Timeline) != 4 {
		t.Fatalf("empty timeline length = %d, want the zero-filled 4 buckets", len(result.Timeline))
	}
	for index, bucket := range result.Timeline {
		if bucket.RequestCount != 0 || bucket.SuccessRequest != 0 || bucket.FailedRequest != 0 || bucket.SuccessRate != 0 || bucket.TotalTokens != 0 || bucket.AvgTTFTMs != 0 || bucket.AvgDurationMs != 0 {
			t.Fatalf("empty timeline[%d] = %+v, want zero", index, bucket)
		}
	}
	if !result.Until.Equal(anchor) {
		t.Fatalf("empty finite until = %s, want anchor %s", result.Until, anchor)
	}

	// Empty store, all-time: the grid is anchored at now.
	before := time.Now().UTC()
	all, err := st.UsageStats(UsageStatsOptions{Dimension: UsageDimensionModel, BucketSize: time.Hour, BucketCount: 3, Location: time.UTC})
	if err != nil {
		t.Fatalf("UsageStats(empty all) error = %v", err)
	}
	after := time.Now().UTC()
	if all.Until.Before(before.Add(-time.Second)) || all.Until.After(after.Add(time.Second)) {
		t.Fatalf("empty all-time until = %s, want about now (%s..%s)", all.Until, before, after)
	}
	if len(all.Timeline) != 3 {
		t.Fatalf("empty all-time timeline length = %d, want 3", len(all.Timeline))
	}

	// Rows exist, but none match the filter: empty result on a finite window.
	seedUsageRows(t, st, dir, []usageTestRow{
		{requestID: "only-row", at: anchor.Add(-time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 10, exchangeKind: "entry"},
	})
	opts := usageTestOptions(UsageDimensionEndpoint, anchor)
	opts.Provider = "missing"
	filtered, err := st.UsageStats(opts)
	if err != nil {
		t.Fatalf("UsageStats(empty filtered) error = %v", err)
	}
	if filtered.Summary.RequestCount != 0 || filtered.Total != 0 || len(filtered.Items) != 0 || len(filtered.Timeline) != 4 {
		t.Fatalf("empty filtered result = %+v", filtered)
	}
}

func TestUsageStatsTimelineAlignsToDisplayTimezone(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("Asia/Shanghai is unavailable: %v", err)
	}
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	// 09:00 local on 8 Oct: the local day bucket opens at 00:00 +08 (16:00Z the
	// previous day), while a UTC grid opens at 00:00Z.
	anchor := time.Date(2026, 10, 8, 9, 0, 0, 0, shanghai)
	seedUsageRows(t, st, dir, []usageTestRow{
		{requestID: "tz-6th", at: time.Date(2026, 10, 6, 1, 0, 0, 0, shanghai), endpoint: "/v1/a", provider: "p", model: "m", status: 200, tokens: 1, exchangeKind: "entry"},
		{requestID: "tz-7th", at: time.Date(2026, 10, 7, 23, 0, 0, 0, shanghai), endpoint: "/v1/a", provider: "p", model: "m", status: 200, tokens: 1, exchangeKind: "entry"},
		{requestID: "tz-8th", at: time.Date(2026, 10, 8, 8, 0, 0, 0, shanghai), endpoint: "/v1/a", provider: "p", model: "m", status: 200, tokens: 1, exchangeKind: "entry"},
	})

	opts := UsageStatsOptions{
		Dimension:   UsageDimensionEndpoint,
		Since:       anchor.Add(-72 * time.Hour),
		Anchor:      anchor,
		BucketSize:  24 * time.Hour,
		BucketCount: 3,
		Location:    shanghai,
	}
	local, err := st.UsageStats(opts)
	if err != nil {
		t.Fatalf("UsageStats(local) error = %v", err)
	}
	wantTimes := []time.Time{
		time.Date(2026, 10, 6, 0, 0, 0, 0, shanghai).UTC(),
		time.Date(2026, 10, 7, 0, 0, 0, 0, shanghai).UTC(),
		time.Date(2026, 10, 8, 0, 0, 0, 0, shanghai).UTC(),
	}
	for index, want := range wantTimes {
		if !local.Timeline[index].Time.Equal(want) {
			t.Fatalf("local bucket[%d] time = %s, want %s", index, local.Timeline[index].Time, want)
		}
		if local.Timeline[index].RequestCount != 1 {
			t.Fatalf("local bucket[%d] requests = %d, want 1", index, local.Timeline[index].RequestCount)
		}
	}

	opts.Location = time.UTC
	utc, err := st.UsageStats(opts)
	if err != nil {
		t.Fatalf("UsageStats(utc) error = %v", err)
	}
	// UTC grid slots open at 00:00Z on 6/7/8 Oct. The 6 Oct local row is at
	// 17:00Z on 5 Oct, before the grid start, so it is not in the UTC timeline.
	// The 7 Oct local row is 15:00Z on 7 Oct, and the 8 Oct local row is
	// 00:00Z on 8 Oct (the exact last bucket boundary).
	wantUTCTimes := []time.Time{
		time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC),
	}
	for index, want := range wantUTCTimes {
		if !utc.Timeline[index].Time.Equal(want) {
			t.Fatalf("UTC bucket[%d] time = %s, want %s", index, utc.Timeline[index].Time, want)
		}
	}
	if utc.Timeline[0].RequestCount != 0 || utc.Timeline[1].RequestCount != 1 || utc.Timeline[2].RequestCount != 1 {
		t.Fatalf("UTC timeline counts = [%d, %d, %d], want [0, 1, 1]", utc.Timeline[0].RequestCount, utc.Timeline[1].RequestCount, utc.Timeline[2].RequestCount)
	}
}

// TestUsageStatsTimelineIncludesFirstSecondOfBucket guards the SQLite text
// comparison of recorded_at: a row with a fractional time in the first second
// of a bucket must still land in that bucket, while a row in the prior second
// stays out of the grid (it still counts in the window summary).
func TestUsageStatsTimelineIncludesFirstSecondOfBucket(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	seedUsageRows(t, st, dir, []usageTestRow{
		{requestID: "first-second", at: time.Date(2026, 10, 8, 9, 0, 0, 500*int(time.Millisecond), time.UTC), endpoint: "/v1/a", provider: "p", model: "m", status: 200, tokens: 5, ttftMs: 10, durationMs: 20, exchangeKind: "entry"},
		{requestID: "prior-second", at: time.Date(2026, 10, 8, 8, 59, 59, 900*int(time.Millisecond), time.UTC), endpoint: "/v1/a", provider: "p", model: "m", status: 200, tokens: 7, exchangeKind: "entry"},
	})

	result, err := st.UsageStats(usageTestOptions(UsageDimensionEndpoint, anchor))
	if err != nil {
		t.Fatalf("UsageStats() error = %v", err)
	}
	if result.Summary.RequestCount != 2 || result.Summary.TotalTokens != 12 {
		t.Fatalf("summary = %+v, want 2 requests / 12 tokens", result.Summary)
	}
	if len(result.Timeline) != 4 {
		t.Fatalf("timeline length = %d, want 4", len(result.Timeline))
	}
	if got := result.Timeline[0]; got.RequestCount != 1 || got.TotalTokens != 5 || got.AvgTTFTMs != 10 || got.AvgDurationMs != 20 {
		t.Fatalf("09:00 bucket = %+v, want the first-second row (1 request / 5 tokens)", got)
	}
	for index := 1; index < len(result.Timeline); index++ {
		if result.Timeline[index].RequestCount != 0 {
			t.Fatalf("timeline[%d] = %+v, want empty (the 08:59:59.9 row is before the grid)", index, result.Timeline[index])
		}
	}
}

func usageTestEqualStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
