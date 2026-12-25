package monitor

// Independent black-box acceptance test for issue #121 (data-plane API usage
// quality statistics). It seeds realistic rows through the store, calls the
// real Monitor routes through an authenticated mux, and checks every response
// against a reference aggregation built here from the fixture rows and the
// documented metric definitions instead of the production helpers.
//
// The fixture covers: client-visible rows (empty / entry / proxy exchange
// kinds), one local Responses internal exchange_kind=model child that must not
// be counted, multiple endpoints/models/providers, case variants, an
// empty-label model group, 2xx/5xx/429 responses, a 2xx response carrying
// error_text, rows with zero tokens/TTFT/duration, rows in the trailing 24h,
// 7d, 30d and all-time windows, and two rows inside the trailing 60s for the
// current rates. (The public upsert path fills a blank endpoint/provider from
// the URL, so blank raw endpoint/provider groups can only come from imported
// legacy rows; the store unit tests cover those, while this end-to-end fixture
// exercises the same blank-label path through the model dimension.)

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type acceptUsageEnvelope struct {
	Dimension   string                `json:"dimension"`
	Window      string                `json:"window"`
	Since       string                `json:"since"`
	Until       string                `json:"until"`
	RefreshedAt string                `json:"refreshed_at"`
	Filters     acceptUsageFilters    `json:"filters"`
	Summary     acceptUsageSummary    `json:"summary"`
	Items       []acceptUsageItem     `json:"items"`
	Page        int                   `json:"page"`
	PageSize    int                   `json:"page_size"`
	Total       int                   `json:"total"`
	TotalPages  int                   `json:"total_pages"`
	HasMore     bool                  `json:"has_more"`
	Timeline    []acceptUsageTimeline `json:"timeline"`
	Hotspots    acceptUsageHotspots   `json:"hotspots"`
}

type acceptUsageFilters struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Endpoint string `json:"endpoint"`
}

type acceptUsageSummary struct {
	RequestCount   int     `json:"request_count"`
	SuccessRequest int     `json:"success_request"`
	FailedRequest  int     `json:"failed_request"`
	SuccessRate    float64 `json:"success_rate"`
	TotalTokens    int     `json:"total_tokens"`
	AvgTTFTMs      int     `json:"avg_ttft_ms"`
	AvgDurationMs  int64   `json:"avg_duration_ms"`
	P95TTFTMs      int     `json:"p95_ttft_ms"`
	P95DurationMs  int64   `json:"p95_duration_ms"`
	CurrentRPM     int     `json:"current_rpm"`
	CurrentTPM     int     `json:"current_tpm"`
	AvgRPM         float64 `json:"avg_rpm"`
	AvgTPM         float64 `json:"avg_tpm"`
	PeakRPM        int     `json:"peak_rpm"`
	PeakTPM        int     `json:"peak_tpm"`
	RatesSampledAt string  `json:"rates_sampled_at"`
}

type acceptUsageItem struct {
	Label          string  `json:"label"`
	RequestCount   int     `json:"request_count"`
	SuccessRequest int     `json:"success_request"`
	FailedRequest  int     `json:"failed_request"`
	SuccessRate    float64 `json:"success_rate"`
	TotalTokens    int     `json:"total_tokens"`
	AvgTTFTMs      int     `json:"avg_ttft_ms"`
	AvgDurationMs  int64   `json:"avg_duration_ms"`
	P95TTFTMs      int     `json:"p95_ttft_ms"`
	P95DurationMs  int64   `json:"p95_duration_ms"`
	RequestShare   float64 `json:"request_share"`
	TokenShare     float64 `json:"token_share"`
}

type acceptUsageTimeline struct {
	Time           time.Time `json:"time"`
	RequestCount   int       `json:"request_count"`
	SuccessRequest int       `json:"success_request"`
	FailedRequest  int       `json:"failed_request"`
	SuccessRate    float64   `json:"success_rate"`
	TotalTokens    int       `json:"total_tokens"`
	AvgTTFTMs      int       `json:"avg_ttft_ms"`
	AvgDurationMs  int64     `json:"avg_duration_ms"`
}

type acceptUsageHotspot struct {
	Label         string `json:"label"`
	RequestCount  int    `json:"request_count"`
	TotalTokens   int    `json:"total_tokens"`
	FailedRequest int    `json:"failed_request"`
	P95DurationMs int64  `json:"p95_duration_ms"`
}

type acceptUsageHotspots struct {
	Requests []acceptUsageHotspot `json:"requests"`
	Tokens   []acceptUsageHotspot `json:"tokens"`
	Failures []acceptUsageHotspot `json:"failures"`
	Latency  []acceptUsageHotspot `json:"latency"`
}

type acceptUsageSeedRow struct {
	name         string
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
}

// acceptUsageFixture is the shared dataset. Window membership is designed to
// be far from every boundary: "today" rows are within the last 3h, "7d" adds
// rows 2 days back, "30d" adds rows 10 days back, and only "all" includes the
// 45-day-old row.
func acceptUsageFixture(base time.Time) []acceptUsageSeedRow {
	return []acceptUsageSeedRow{
		// Trailing 60s rows (current rates: 2 requests, 60 tokens) and the
		// rest of the endpoint, model and provider variety within 24h.
		{name: "cur-chat-ok", at: base, endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 40, ttftMs: 120, durationMs: 600, exchangeKind: "entry"},
		{name: "cur-chat-500", at: base.Add(-2 * time.Second), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 500, errorText: "upstream", tokens: 20, exchangeKind: "entry"},
		{name: "chat-proxy", at: base.Add(-8 * time.Minute), endpoint: "/v1/chat/completions", provider: "OpenAI", model: "GPT-4o", status: 200, tokens: 30, ttftMs: 300, durationMs: 900, exchangeKind: "proxy"},
		{name: "resp-ok", at: base.Add(-6 * time.Minute), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 400, ttftMs: 400, durationMs: 1000, exchangeKind: "entry"},
		{name: "resp-2xx-error", at: base.Add(-6 * time.Minute), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, errorText: "stream broke", tokens: 15, ttftMs: 50, durationMs: 300, exchangeKind: "entry"},
		{name: "resp-zero", at: base.Add(-5 * time.Minute), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, exchangeKind: ""},
		// Local Responses internal child: excluded from every aggregate.
		{name: "resp-internal-model", at: base.Add(-5 * time.Minute), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 5000, ttftMs: 5000, durationMs: 5000, exchangeKind: "model"},
		{name: "msg-ok", at: base.Add(-2 * time.Hour), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 200, tokens: 200, ttftMs: 200, durationMs: 1500, exchangeKind: "entry"},
		{name: "msg-429", at: base.Add(-2 * time.Hour), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 429, errorText: "rate limited", tokens: 70, exchangeKind: "entry"},
		{name: "tts-1", at: base.Add(-time.Hour), endpoint: "/v1/audio/speech", provider: "openai", model: "tts-1", status: 200, tokens: 25, ttftMs: 40, durationMs: 200, exchangeKind: "entry"},
		{name: "tts-2", at: base.Add(-time.Hour - 30*time.Second), endpoint: "/v1/audio/speech", provider: "openai", model: "tts-1", status: 200, tokens: 35, ttftMs: 60, durationMs: 400, exchangeKind: "entry"},
		// A failed endpoint with a positive duration (latency hotspot competitor).
		{name: "rerank-502", at: base.Add(-90 * time.Minute), endpoint: "/v1/rerank", provider: "cohere", model: "rerank-3", status: 502, errorText: "bad gateway", tokens: 5, durationMs: 1000, exchangeKind: "entry"},
		// Zero tokens / zero latency provider group.
		{name: "legacy-provider", at: base.Add(-2 * time.Hour), endpoint: "/v1/legacy", provider: "legacy", model: "mystery", status: 200, exchangeKind: "proxy"},
		// Empty model label (client-visible, zero TTFT, positive duration). The
		// public upsert path classifies an empty endpoint/provider from the URL,
		// so a blank raw endpoint/provider can only come from imported legacy
		// rows; the blank-label group path is exercised here through the model
		// dimension, which uses the same grouping/share/hotspot code.
		{name: "empty-model", at: base.Add(-3 * time.Hour), endpoint: "/v1/embeddings", provider: "local", model: "", status: 200, tokens: 10, durationMs: 80, exchangeKind: "proxy"},
		// 7d-only rows.
		{name: "seven-chat", at: base.Add(-2 * 24 * time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 111, ttftMs: 150, durationMs: 600, exchangeKind: "entry"},
		{name: "seven-msg-500", at: base.Add(-2 * 24 * time.Hour), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 500, errorText: "old failure", tokens: 33, exchangeKind: "entry"},
		// 30d-only rows.
		{name: "thirty-resp", at: base.Add(-10 * 24 * time.Hour), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 222, ttftMs: 250, durationMs: 700, exchangeKind: "proxy"},
		{name: "thirty-tts", at: base.Add(-10 * 24 * time.Hour), endpoint: "/v1/audio/speech", provider: "openai", model: "tts-1", status: 200, tokens: 44, ttftMs: 60, durationMs: 300, exchangeKind: "entry"},
		// all-only row.
		{name: "all-chat", at: base.Add(-45 * 24 * time.Hour), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 333, ttftMs: 350, durationMs: 800, exchangeKind: "entry"},
	}
}

func seedAcceptUsageRows(t *testing.T, st *store.Store, dir string, rows []acceptUsageSeedRow) {
	t.Helper()
	for _, row := range rows {
		path := filepath.Join(dir, row.name+".http")
		if err := os.WriteFile(path, []byte("# usage acceptance fixture\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", path, err)
		}
		header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
		header.Meta.RequestID = row.name
		header.Meta.Time = row.at
		header.Meta.Endpoint = row.endpoint
		header.Meta.Provider = row.provider
		header.Meta.Model = row.model
		header.Meta.Operation = "chat_completions"
		header.Meta.URL = "http://proxy.local" + row.endpoint
		header.Meta.Method = http.MethodPost
		header.Meta.StatusCode = row.status
		header.Meta.Error = row.errorText
		header.Meta.DurationMs = row.durationMs
		header.Meta.TTFTMs = row.ttftMs
		header.Meta.ExchangeKind = row.exchangeKind
		header.Usage.TotalTokens = row.tokens
		if err := st.UpsertLogWithGrouping(path, header, store.GroupingInfo{}); err != nil {
			t.Fatalf("UpsertLogWithGrouping(%q) error = %v", row.name, err)
		}
	}
}

func acceptUsageMux(t *testing.T, st *store.Store) (mux *http.ServeMux, viewerToken, adminToken string) {
	t.Helper()
	manager := testJWTManager(t, time.Hour)
	viewerToken = systemTestToken(t, manager, 2, "viewer", "viewer")
	adminToken = systemTestToken(t, manager, 1, "admin", "admin")
	mux = http.NewServeMux()
	registerRoutesForTest(mux, st, RouteOptions{
		MonitorAuthVerifier: manager,
		MonitorJWT:          manager,
		Location:            time.UTC,
	})
	return mux, viewerToken, adminToken
}

func acceptUsageRequest(t *testing.T, mux *http.ServeMux, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func acceptUsagePath(dim string, q url.Values) string {
	path := "/api/usage/" + dim + "s"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path
}

func acceptUsageGet(t *testing.T, mux *http.ServeMux, token, dim string, q url.Values) acceptUsageEnvelope {
	t.Helper()
	path := acceptUsagePath(dim, q)
	rr := acceptUsageRequest(t, mux, http.MethodGet, path, token)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200; body=%s", path, rr.Code, rr.Body.String())
	}
	var got acceptUsageEnvelope
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v; body=%s", path, err, rr.Body.String())
	}
	return got
}

func acceptUsageGetRaw(t *testing.T, mux *http.ServeMux, token, path string) map[string]any {
	t.Helper()
	rr := acceptUsageRequest(t, mux, http.MethodGet, path, token)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200; body=%s", path, rr.Code, rr.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode %s: %v; body=%s", path, err, rr.Body.String())
	}
	return raw
}

// Reference aggregation derived from the fixture rows and the documented
// contract. It deliberately does not call store helpers.

type acceptUsageExpectedItem struct {
	Label          string
	RequestCount   int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	TotalTokens    int
	AvgTTFTMs      int
	AvgDurationMs  int64
	P95TTFTMs      int
	P95DurationMs  int64
	RequestShare   float64
	TokenShare     float64
}

type acceptUsageExpectedHotspot struct {
	Label string
	Value int64
}

type acceptUsageExpectedHotspots struct {
	Requests []acceptUsageExpectedHotspot
	Tokens   []acceptUsageExpectedHotspot
	Failures []acceptUsageExpectedHotspot
	Latency  []acceptUsageExpectedHotspot
}

type acceptUsageExpectedBucket struct {
	Time           time.Time
	RequestCount   int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	TotalTokens    int
	AvgTTFTMs      int
	AvgDurationMs  int64
}

type acceptUsageCoreSummary struct {
	RequestCount   int
	SuccessRequest int
	FailedRequest  int
	SuccessRate    float64
	TotalTokens    int
	AvgTTFTMs      int
	AvgDurationMs  int64
	P95TTFTMs      int
	P95DurationMs  int64
}

func acceptUsageEffectiveWindow(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "today", "", "24h":
		return "today"
	case "7d", "30d", "all":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "today"
	}
}

func acceptUsageWindowSpan(label string) time.Duration {
	switch label {
	case "today":
		return 24 * time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	case "30d":
		return 30 * 24 * time.Hour
	default:
		return 0
	}
}

func acceptUsageEffectiveSort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "requests", "tokens", "failures", "latency":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "requests"
	}
}

func acceptUsageEffectivePage(raw string) int {
	if raw == "" {
		return 1
	}
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func acceptUsageEffectivePageSize(q url.Values) int {
	raw := strings.TrimSpace(q.Get("page_size"))
	if raw == "" {
		raw = strings.TrimSpace(q.Get("limit"))
	}
	size := 50
	if raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			size = parsed
		}
	}
	if size < 1 {
		return 50
	}
	if size > 200 {
		return 200
	}
	return size
}

func acceptUsageEffectiveFilters(q url.Values) acceptUsageFilters {
	return acceptUsageFilters{
		Model:    strings.TrimSpace(q.Get("model")),
		Provider: strings.TrimSpace(q.Get("provider")),
		Endpoint: strings.TrimSpace(q.Get("endpoint")),
	}
}

func acceptUsageVisible(row acceptUsageSeedRow) bool {
	return row.exchangeKind == "" || row.exchangeKind == "entry" || row.exchangeKind == "proxy"
}

func acceptUsageSelectedRows(allRows []acceptUsageSeedRow, windowLabel string, base time.Time, filters acceptUsageFilters) []acceptUsageSeedRow {
	cutoff := time.Time{}
	if span := acceptUsageWindowSpan(windowLabel); span > 0 {
		cutoff = base.Add(-span)
	}
	selected := make([]acceptUsageSeedRow, 0, len(allRows))
	for _, row := range allRows {
		if !acceptUsageVisible(row) {
			continue
		}
		if !cutoff.IsZero() && row.at.Before(cutoff) {
			continue
		}
		if filters.Model != "" && !strings.Contains(strings.ToLower(row.model), strings.ToLower(filters.Model)) {
			continue
		}
		if filters.Provider != "" && !strings.EqualFold(row.provider, filters.Provider) {
			continue
		}
		if filters.Endpoint != "" && !strings.Contains(strings.ToLower(row.endpoint), strings.ToLower(filters.Endpoint)) {
			continue
		}
		selected = append(selected, row)
	}
	return selected
}

func acceptUsageGroupLabel(dim string, row acceptUsageSeedRow) string {
	switch dim {
	case "endpoint":
		return row.endpoint
	case "model":
		return strings.ToLower(row.model)
	case "provider":
		return row.provider
	default:
		panic("unexpected usage dimension " + dim)
	}
}

func acceptUsageP95(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rank := (len(sorted)*95 + 99) / 100
	if rank < 1 {
		rank = 1
	}
	return sorted[rank-1]
}

func acceptUsageRoundMean(sum int64, count int) int64 {
	if count == 0 {
		return 0
	}
	return int64(math.Round(float64(sum) / float64(count)))
}

func acceptUsageComputeCoreSummary(selected []acceptUsageSeedRow) acceptUsageCoreSummary {
	var summary acceptUsageCoreSummary
	summary.RequestCount = len(selected)
	var ttftSum, durationSum int64
	var ttftValues, durationValues []int64
	for _, row := range selected {
		summary.TotalTokens += row.tokens
		if row.status >= 200 && row.status < 300 && row.errorText == "" {
			summary.SuccessRequest++
		}
		if row.ttftMs > 0 {
			ttftSum += row.ttftMs
			ttftValues = append(ttftValues, row.ttftMs)
		}
		if row.durationMs > 0 {
			durationSum += row.durationMs
			durationValues = append(durationValues, row.durationMs)
		}
	}
	summary.FailedRequest = summary.RequestCount - summary.SuccessRequest
	if summary.RequestCount > 0 {
		summary.SuccessRate = 100.0 * float64(summary.SuccessRequest) / float64(summary.RequestCount)
	}
	if len(ttftValues) > 0 {
		summary.AvgTTFTMs = int(acceptUsageRoundMean(ttftSum, len(ttftValues)))
	}
	if len(durationValues) > 0 {
		summary.AvgDurationMs = acceptUsageRoundMean(durationSum, len(durationValues))
	}
	summary.P95TTFTMs = int(acceptUsageP95(ttftValues))
	summary.P95DurationMs = acceptUsageP95(durationValues)
	return summary
}

func acceptUsageComputeItems(selected []acceptUsageSeedRow, dim string) []acceptUsageExpectedItem {
	totalRequests := len(selected)
	totalTokens := 0
	for _, row := range selected {
		totalTokens += row.tokens
	}
	grouped := make(map[string][]acceptUsageSeedRow)
	for _, row := range selected {
		label := acceptUsageGroupLabel(dim, row)
		grouped[label] = append(grouped[label], row)
	}
	items := make([]acceptUsageExpectedItem, 0, len(grouped))
	for label, rows := range grouped {
		item := acceptUsageExpectedItem{Label: label, RequestCount: len(rows)}
		var ttftSum, durationSum int64
		var ttftValues, durationValues []int64
		for _, row := range rows {
			item.TotalTokens += row.tokens
			if row.status >= 200 && row.status < 300 && row.errorText == "" {
				item.SuccessRequest++
			}
			if row.ttftMs > 0 {
				ttftSum += row.ttftMs
				ttftValues = append(ttftValues, row.ttftMs)
			}
			if row.durationMs > 0 {
				durationSum += row.durationMs
				durationValues = append(durationValues, row.durationMs)
			}
		}
		item.FailedRequest = item.RequestCount - item.SuccessRequest
		if item.RequestCount > 0 {
			item.SuccessRate = 100.0 * float64(item.SuccessRequest) / float64(item.RequestCount)
		}
		if len(ttftValues) > 0 {
			item.AvgTTFTMs = int(acceptUsageRoundMean(ttftSum, len(ttftValues)))
		}
		if len(durationValues) > 0 {
			item.AvgDurationMs = acceptUsageRoundMean(durationSum, len(durationValues))
		}
		item.P95TTFTMs = int(acceptUsageP95(ttftValues))
		item.P95DurationMs = acceptUsageP95(durationValues)
		if totalRequests > 0 {
			item.RequestShare = 100.0 * float64(item.RequestCount) / float64(totalRequests)
		}
		if totalTokens > 0 {
			item.TokenShare = 100.0 * float64(item.TotalTokens) / float64(totalTokens)
		}
		items = append(items, item)
	}
	return items
}

func acceptUsageSortItems(items []acceptUsageExpectedItem, sortKey string) {
	key := acceptUsageEffectiveSort(sortKey)
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		switch key {
		case "tokens":
			if left.TotalTokens != right.TotalTokens {
				return left.TotalTokens > right.TotalTokens
			}
		case "failures":
			if left.FailedRequest != right.FailedRequest {
				return left.FailedRequest > right.FailedRequest
			}
		case "latency":
			if left.P95DurationMs != right.P95DurationMs {
				return left.P95DurationMs > right.P95DurationMs
			}
			if left.AvgDurationMs != right.AvgDurationMs {
				return left.AvgDurationMs > right.AvgDurationMs
			}
		default:
			if left.RequestCount != right.RequestCount {
				return left.RequestCount > right.RequestCount
			}
		}
		return left.Label < right.Label
	})
}

func acceptUsageComputeHotspots(items []acceptUsageExpectedItem) acceptUsageExpectedHotspots {
	collect := func(metric func(acceptUsageExpectedItem) int64) []acceptUsageExpectedHotspot {
		list := make([]acceptUsageExpectedHotspot, 0, len(items))
		for _, item := range items {
			value := metric(item)
			if value <= 0 {
				continue
			}
			list = append(list, acceptUsageExpectedHotspot{Label: item.Label, Value: value})
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Value != list[j].Value {
				return list[i].Value > list[j].Value
			}
			return list[i].Label < list[j].Label
		})
		if len(list) > 5 {
			list = list[:5]
		}
		return list
	}
	return acceptUsageExpectedHotspots{
		Requests: collect(func(item acceptUsageExpectedItem) int64 { return int64(item.RequestCount) }),
		Tokens:   collect(func(item acceptUsageExpectedItem) int64 { return int64(item.TotalTokens) }),
		Failures: collect(func(item acceptUsageExpectedItem) int64 { return int64(item.FailedRequest) }),
		Latency:  collect(func(item acceptUsageExpectedItem) int64 { return item.P95DurationMs }),
	}
}

func acceptUsageTimelineGrid(windowLabel string) (time.Duration, int) {
	switch windowLabel {
	case "today":
		return time.Hour, 24
	case "7d":
		return 24 * time.Hour, 7
	case "30d":
		return 24 * time.Hour, 30
	default:
		return 24 * time.Hour, 30
	}
}

func acceptUsageComputeTimeline(selected []acceptUsageSeedRow, windowLabel string, anchor time.Time) ([]acceptUsageExpectedBucket, int, int) {
	size, count := acceptUsageTimelineGrid(windowLabel)
	start := anchor.UTC().Truncate(size).Add(-time.Duration(count-1) * size)
	type accumulator struct {
		requests      int
		success       int
		tokens        int
		ttftSum       int64
		ttftCount     int
		durationSum   int64
		durationCount int
	}
	slots := make(map[time.Time]int, count)
	buckets := make([]acceptUsageExpectedBucket, count)
	accs := make([]accumulator, count)
	for index := 0; index < count; index++ {
		slot := start.Add(time.Duration(index) * size)
		slots[slot] = index
		buckets[index] = acceptUsageExpectedBucket{Time: slot}
	}
	type minuteAccumulator struct {
		requests int
		tokens   int
	}
	minutes := make(map[time.Time]*minuteAccumulator)
	for _, row := range selected {
		slot := row.at.UTC().Truncate(size)
		index, ok := slots[slot]
		if !ok {
			continue
		}
		acc := &accs[index]
		acc.requests++
		if row.status >= 200 && row.status < 300 && row.errorText == "" {
			acc.success++
		}
		acc.tokens += row.tokens
		if row.ttftMs > 0 {
			acc.ttftSum += row.ttftMs
			acc.ttftCount++
		}
		if row.durationMs > 0 {
			acc.durationSum += row.durationMs
			acc.durationCount++
		}
		minuteSlot := row.at.UTC().Truncate(time.Minute)
		minute := minutes[minuteSlot]
		if minute == nil {
			minute = &minuteAccumulator{}
			minutes[minuteSlot] = minute
		}
		minute.requests++
		minute.tokens += row.tokens
	}
	peakRPM, peakTPM := 0, 0
	for _, minute := range minutes {
		if minute.requests > peakRPM {
			peakRPM = minute.requests
		}
		if minute.tokens > peakTPM {
			peakTPM = minute.tokens
		}
	}
	for index := range buckets {
		acc := accs[index]
		buckets[index].RequestCount = acc.requests
		buckets[index].SuccessRequest = acc.success
		buckets[index].FailedRequest = acc.requests - acc.success
		if acc.requests > 0 {
			buckets[index].SuccessRate = 100.0 * float64(acc.success) / float64(acc.requests)
		}
		buckets[index].TotalTokens = acc.tokens
		if acc.ttftCount > 0 {
			buckets[index].AvgTTFTMs = int(acceptUsageRoundMean(acc.ttftSum, acc.ttftCount))
		}
		if acc.durationCount > 0 {
			buckets[index].AvgDurationMs = acceptUsageRoundMean(acc.durationSum, acc.durationCount)
		}
	}
	return buckets, peakRPM, peakTPM
}

func acceptUsageNear(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("%s = %v, want %v (tolerance %v)", name, got, want, tolerance)
	}
}

func acceptUsageCheckItem(t *testing.T, name string, got acceptUsageItem, want acceptUsageExpectedItem) {
	t.Helper()
	if got.Label != want.Label || got.RequestCount != want.RequestCount || got.SuccessRequest != want.SuccessRequest || got.FailedRequest != want.FailedRequest || got.TotalTokens != want.TotalTokens || got.AvgTTFTMs != want.AvgTTFTMs || got.AvgDurationMs != want.AvgDurationMs || got.P95TTFTMs != want.P95TTFTMs || got.P95DurationMs != want.P95DurationMs {
		t.Fatalf("%s = %+v, want %+v", name, got, want)
	}
	acceptUsageNear(t, name+".success_rate", got.SuccessRate, want.SuccessRate, 1e-9)
	acceptUsageNear(t, name+".request_share", got.RequestShare, want.RequestShare, 1e-9)
	acceptUsageNear(t, name+".token_share", got.TokenShare, want.TokenShare, 1e-9)
}

func acceptUsageCheckHotspots(t *testing.T, name string, got []acceptUsageHotspot, want []acceptUsageExpectedHotspot, metric string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %+v, want %+v", name, got, want)
	}
	for index := range want {
		if got[index].Label != want[index].Label {
			t.Fatalf("%s[%d].label = %q, want %q", name, index, got[index].Label, want[index].Label)
		}
		var value int64
		switch metric {
		case "request_count":
			value = int64(got[index].RequestCount)
		case "total_tokens":
			value = int64(got[index].TotalTokens)
		case "failed_request":
			value = int64(got[index].FailedRequest)
		case "p95_duration_ms":
			value = got[index].P95DurationMs
		default:
			t.Fatalf("unknown hotspot metric %q", metric)
		}
		if value != want[index].Value {
			t.Fatalf("%s[%d].%s = %d, want %d", name, index, metric, value, want[index].Value)
		}
	}
}

// acceptUsageVerify checks a full /api/usage response against the reference
// aggregation for the requested dimension, window, filters, sort and page.
func acceptUsageVerify(t *testing.T, got acceptUsageEnvelope, allRows []acceptUsageSeedRow, base time.Time, dim string, query url.Values) {
	t.Helper()
	prefix := fmt.Sprintf("usage(%s?%s)", dim, query.Encode())
	windowLabel := acceptUsageEffectiveWindow(query.Get("window"))
	filters := acceptUsageEffectiveFilters(query)
	sortKey := acceptUsageEffectiveSort(query.Get("sort"))
	page := acceptUsageEffectivePage(query.Get("page"))
	pageSize := acceptUsageEffectivePageSize(query)

	selected := acceptUsageSelectedRows(allRows, windowLabel, base, filters)
	core := acceptUsageComputeCoreSummary(selected)
	expectedItems := acceptUsageComputeItems(selected, dim)
	expectedHotspots := acceptUsageComputeHotspots(expectedItems)
	acceptUsageSortItems(expectedItems, sortKey)

	total := len(expectedItems)
	totalPages := 0
	if total > 0 {
		totalPages = (total + pageSize - 1) / pageSize
	}
	hasMore := page*pageSize < total
	wantItems := make([]acceptUsageExpectedItem, 0)
	if page <= totalPages {
		start := (page - 1) * pageSize
		end := start + pageSize
		if end > total {
			end = total
		}
		wantItems = expectedItems[start:end]
	}

	if got.Dimension != dim {
		t.Fatalf("%s dimension = %q, want %q", prefix, got.Dimension, dim)
	}
	if got.Window != windowLabel {
		t.Fatalf("%s window = %q, want %q", prefix, got.Window, windowLabel)
	}
	if got.Filters != filters {
		t.Fatalf("%s filters = %+v, want %+v", prefix, got.Filters, filters)
	}
	if got.Page != page || got.PageSize != pageSize || got.Total != total || got.TotalPages != totalPages || got.HasMore != hasMore {
		t.Fatalf("%s pagination = page:%d size:%d total:%d pages:%d has_more:%v, want page:%d size:%d total:%d pages:%d has_more:%v", prefix, got.Page, got.PageSize, got.Total, got.TotalPages, got.HasMore, page, pageSize, total, totalPages, hasMore)
	}
	if got.Items == nil {
		t.Fatalf("%s items is null, want []", prefix)
	}
	if got.Timeline == nil {
		t.Fatalf("%s timeline is null, want a zero-filled array", prefix)
	}
	if got.Hotspots.Requests == nil || got.Hotspots.Tokens == nil || got.Hotspots.Failures == nil || got.Hotspots.Latency == nil {
		t.Fatalf("%s hotspots contain a null array: %+v", prefix, got.Hotspots)
	}

	// Time anchors. Finite windows end at now; "all" ends at the latest
	// matching record (or now when the window is empty), and omits since.
	until, err := time.Parse(time.RFC3339, got.Until)
	if err != nil {
		t.Fatalf("%s until = %q is not RFC3339: %v", prefix, got.Until, err)
	}
	refreshedAt, err := time.Parse(time.RFC3339, got.RefreshedAt)
	if err != nil {
		t.Fatalf("%s refreshed_at = %q is not RFC3339: %v", prefix, got.RefreshedAt, err)
	}
	if delta := refreshedAt.Sub(base); delta < -2*time.Second || delta > 30*time.Second {
		t.Fatalf("%s refreshed_at = %s, want about %s", prefix, refreshedAt, base)
	}
	if windowLabel == "all" {
		if got.Since != "" {
			t.Fatalf("%s window=all since = %q, want omitted/empty", prefix, got.Since)
		}
		if len(selected) > 0 {
			latest := selected[0].at
			for _, row := range selected[1:] {
				if row.at.After(latest) {
					latest = row.at
				}
			}
			if delta := until.Sub(latest); delta < -2*time.Second || delta > 2*time.Second {
				t.Fatalf("%s window=all until = %s, want latest matching row %s", prefix, until, latest)
			}
		} else if delta := until.Sub(base); delta < -2*time.Second || delta > 30*time.Second {
			t.Fatalf("%s empty window=all until = %s, want about now (%s)", prefix, until, base)
		}
	} else {
		if got.Since == "" {
			t.Fatalf("%s finite window omits since", prefix)
		}
		since, err := time.Parse(time.RFC3339, got.Since)
		if err != nil {
			t.Fatalf("%s since = %q is not RFC3339: %v", prefix, got.Since, err)
		}
		wantSince := base.Add(-acceptUsageWindowSpan(windowLabel))
		if delta := since.Sub(wantSince); delta < -30*time.Second || delta > 30*time.Second {
			t.Fatalf("%s since = %s, want about %s", prefix, since, wantSince)
		}
		if until.Before(since) {
			t.Fatalf("%s until %s is before since %s", prefix, until, since)
		}
		if delta := until.Sub(base); delta < -2*time.Second || delta > 30*time.Second {
			t.Fatalf("%s until = %s, want about now (%s)", prefix, until, base)
		}
	}

	// Current rates are the trailing 60s rows relative to the call (≈ base),
	// inside the same window/filter. They are wall-clock anchored even when the
	// timeline is anchored at a latest matching record (window=all with a filter
	// whose latest row is hours old).
	currentCutoff := base.Add(-time.Minute)
	currentRPM, currentTPM := 0, 0
	for _, row := range selected {
		if !row.at.Before(currentCutoff) {
			currentRPM++
			currentTPM += row.tokens
		}
	}
	var wantAvgRPM, wantAvgTPM float64
	if windowLabel != "all" {
		since, _ := time.Parse(time.RFC3339, got.Since)
		if minutes := until.Sub(since).Minutes(); minutes > 0 {
			wantAvgRPM = float64(core.RequestCount) / minutes
			wantAvgTPM = float64(core.TotalTokens) / minutes
		}
	}
	wantTimeline, wantPeakRPM, wantPeakTPM := acceptUsageComputeTimeline(selected, windowLabel, until)

	summary := got.Summary
	if summary.RequestCount != core.RequestCount || summary.SuccessRequest != core.SuccessRequest || summary.FailedRequest != core.FailedRequest || summary.TotalTokens != core.TotalTokens || summary.AvgTTFTMs != core.AvgTTFTMs || summary.AvgDurationMs != core.AvgDurationMs || summary.P95TTFTMs != core.P95TTFTMs || summary.P95DurationMs != core.P95DurationMs {
		t.Fatalf("%s summary = %+v, want %+v", prefix, summary, core)
	}
	acceptUsageNear(t, prefix+".summary.success_rate", summary.SuccessRate, core.SuccessRate, 1e-9)
	if summary.CurrentRPM != currentRPM || summary.CurrentTPM != currentTPM {
		t.Fatalf("%s current rates = %d/%d, want %d/%d", prefix, summary.CurrentRPM, summary.CurrentTPM, currentRPM, currentTPM)
	}
	acceptUsageNear(t, prefix+".summary.avg_rpm", summary.AvgRPM, wantAvgRPM, 1e-5)
	acceptUsageNear(t, prefix+".summary.avg_tpm", summary.AvgTPM, wantAvgTPM, 1e-5)
	if summary.PeakRPM != wantPeakRPM || summary.PeakTPM != wantPeakTPM {
		t.Fatalf("%s peak rates = %d/%d, want %d/%d", prefix, summary.PeakRPM, summary.PeakTPM, wantPeakRPM, wantPeakTPM)
	}
	if core.RequestCount == 0 {
		if summary.RatesSampledAt != "" {
			t.Fatalf("%s empty window rates_sampled_at = %q, want omitted", prefix, summary.RatesSampledAt)
		}
	} else {
		sampledAt, err := time.Parse(time.RFC3339, summary.RatesSampledAt)
		if err != nil {
			t.Fatalf("%s rates_sampled_at = %q is not RFC3339: %v", prefix, summary.RatesSampledAt, err)
		}
		if delta := sampledAt.Sub(base); delta < -2*time.Second || delta > 30*time.Second {
			t.Fatalf("%s rates_sampled_at = %s, want about now (%s)", prefix, sampledAt, base)
		}
	}

	// Items, pagination and ordering.
	if len(got.Items) != len(wantItems) {
		t.Fatalf("%s items = %+v, want %+v", prefix, got.Items, wantItems)
	}
	for index, want := range wantItems {
		acceptUsageCheckItem(t, fmt.Sprintf("%s.items[%d]", prefix, index), got.Items[index], want)
	}

	// Timeline grid, buckets, averages and peak scan.
	if len(got.Timeline) != len(wantTimeline) {
		t.Fatalf("%s timeline length = %d, want %d", prefix, len(got.Timeline), len(wantTimeline))
	}
	for index, want := range wantTimeline {
		gotBucket := got.Timeline[index]
		if !gotBucket.Time.Equal(want.Time) {
			t.Fatalf("%s timeline[%d].time = %s, want %s", prefix, index, gotBucket.Time, want.Time)
		}
		if gotBucket.RequestCount != want.RequestCount || gotBucket.SuccessRequest != want.SuccessRequest || gotBucket.FailedRequest != want.FailedRequest || gotBucket.TotalTokens != want.TotalTokens || gotBucket.AvgTTFTMs != want.AvgTTFTMs || gotBucket.AvgDurationMs != want.AvgDurationMs {
			t.Fatalf("%s timeline[%d] = %+v, want %+v", prefix, index, gotBucket, want)
		}
		acceptUsageNear(t, fmt.Sprintf("%s.timeline[%d].success_rate", prefix, index), gotBucket.SuccessRate, want.SuccessRate, 1e-9)
	}

	// Hotspots cover every matching group, not only the current page.
	acceptUsageCheckHotspots(t, prefix+".hotspots.requests", got.Hotspots.Requests, expectedHotspots.Requests, "request_count")
	acceptUsageCheckHotspots(t, prefix+".hotspots.tokens", got.Hotspots.Tokens, expectedHotspots.Tokens, "total_tokens")
	acceptUsageCheckHotspots(t, prefix+".hotspots.failures", got.Hotspots.Failures, expectedHotspots.Failures, "failed_request")
	acceptUsageCheckHotspots(t, prefix+".hotspots.latency", got.Hotspots.Latency, expectedHotspots.Latency, "p95_duration_ms")
}

func acceptUsageOverviewGet(t *testing.T, mux *http.ServeMux, token, window string) acceptUsageOverview {
	t.Helper()
	q := url.Values{"window": {window}, "sections": {"traffic"}}
	path := "/api/overview?" + q.Encode()
	rr := acceptUsageRequest(t, mux, http.MethodGet, path, token)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200; body=%s", path, rr.Code, rr.Body.String())
	}
	var got acceptUsageOverview
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v; body=%s", path, err, rr.Body.String())
	}
	return got
}

type acceptUsageOverview struct {
	Window  string `json:"window"`
	Summary struct {
		RequestCount   int       `json:"request_count"`
		SuccessRequest int       `json:"success_request"`
		FailedRequest  int       `json:"failed_request"`
		SuccessRate    float64   `json:"success_rate"`
		TotalTokens    int       `json:"total_tokens"`
		AvgTTFTMs      int       `json:"avg_ttft_ms"`
		AvgDurationMs  int64     `json:"avg_duration_ms"`
		P95TTFTMs      int       `json:"p95_ttft_ms"`
		P95DurationMs  int64     `json:"p95_duration_ms"`
		CurrentRPM     int       `json:"current_rpm"`
		CurrentTPM     int       `json:"current_tpm"`
		AvgRPM         float64   `json:"avg_rpm"`
		AvgTPM         float64   `json:"avg_tpm"`
		PeakRPM        int       `json:"peak_rpm"`
		PeakTPM        int       `json:"peak_tpm"`
		RatesSampledAt time.Time `json:"rates_sampled_at"`
	} `json:"summary"`
}

type acceptUsageTraces struct {
	Total int `json:"total"`
	Stats struct {
		TotalRequest   int     `json:"total_request"`
		SuccessRequest int     `json:"success_request"`
		FailedRequest  int     `json:"failed_request"`
		SuccessRate    float64 `json:"success_rate"`
		TotalTokens    int     `json:"total_tokens"`
		AvgTTFT        int     `json:"avg_ttft"`
	} `json:"stats"`
}

func acceptUsageTracesGet(t *testing.T, mux *http.ServeMux, token, endpoint, window string) acceptUsageTraces {
	t.Helper()
	q := url.Values{"window": {window}, "endpoint": {endpoint}, "page_size": {"50"}}
	path := "/api/traces?" + q.Encode()
	rr := acceptUsageRequest(t, mux, http.MethodGet, path, token)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200; body=%s", path, rr.Code, rr.Body.String())
	}
	var got acceptUsageTraces
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v; body=%s", path, err, rr.Body.String())
	}
	return got
}

func acceptUsageAssertKeys(t *testing.T, label string, obj map[string]any, want ...string) {
	t.Helper()
	gotKeys := make([]string, 0, len(obj))
	for key := range obj {
		gotKeys = append(gotKeys, key)
	}
	sort.Strings(gotKeys)
	wantKeys := append([]string(nil), want...)
	sort.Strings(wantKeys)
	if strings.Join(gotKeys, ",") != strings.Join(wantKeys, ",") {
		t.Fatalf("%s keys = %v, want %v", label, gotKeys, wantKeys)
	}
}

func TestUsageAcceptanceAggregationAndCrossChecks(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	base := time.Now().UTC()
	rows := acceptUsageFixture(base)
	if len(rows) != 19 {
		t.Fatalf("fixture rows = %d, want 19", len(rows))
	}
	seedAcceptUsageRows(t, st, outputDir, rows)
	mux, viewerToken, _ := acceptUsageMux(t, st)

	t.Run("endpoint aggregation and group sums", func(t *testing.T) {
		q := url.Values{"window": {"24h"}}
		got := acceptUsageGet(t, mux, viewerToken, "endpoint", q)
		acceptUsageVerify(t, got, rows, base, "endpoint", q)

		// 13 client-visible rows; the exchange_kind=model child (5000 tokens,
		// 5000ms TTFT/duration) must be excluded.
		if got.Summary.RequestCount != 13 || got.Summary.TotalTokens != 850 {
			t.Fatalf("summary = %+v, want 13 requests / 850 tokens (internal model child excluded)", got.Summary)
		}
		if got.Total != 7 {
			t.Fatalf("total endpoint groups = %d, want 7", got.Total)
		}
		var sumRequests, sumSuccess, sumFailed, sumTokens int
		embeddingsFound := false
		for index := range got.Items {
			item := got.Items[index]
			sumRequests += item.RequestCount
			sumSuccess += item.SuccessRequest
			sumFailed += item.FailedRequest
			sumTokens += item.TotalTokens
			if item.Label == "/v1/embeddings" {
				embeddingsFound = true
				if item.RequestCount != 1 || item.SuccessRequest != 1 || item.TotalTokens != 10 || item.AvgTTFTMs != 0 || item.AvgDurationMs != 80 {
					t.Fatalf("/v1/embeddings group = %+v, want 1 req / 1 success / 10 tokens / 0ms TTFT / 80ms duration", item)
				}
			}
		}
		if sumRequests != got.Summary.RequestCount || sumSuccess != got.Summary.SuccessRequest || sumFailed != got.Summary.FailedRequest || sumTokens != got.Summary.TotalTokens {
			t.Fatalf("item sums = %d/%d/%d/%d, summary = %d/%d/%d/%d", sumRequests, sumSuccess, sumFailed, sumTokens, got.Summary.RequestCount, got.Summary.SuccessRequest, got.Summary.FailedRequest, got.Summary.TotalTokens)
		}
		if !embeddingsFound {
			t.Fatalf("/v1/embeddings endpoint group missing from %+v", got.Items)
		}
	})

	t.Run("model and provider dimensions", func(t *testing.T) {
		for _, dim := range []string{"model", "provider"} {
			q := url.Values{"window": {"24h"}, "sort": {"requests"}}
			got := acceptUsageGet(t, mux, viewerToken, dim, q)
			acceptUsageVerify(t, got, rows, base, dim, q)
		}

		// Model groups fold case (gpt-4o / GPT-4o are one label).
		modelGot := acceptUsageGet(t, mux, viewerToken, "model", url.Values{"window": {"24h"}})
		if modelGot.Total != 6 {
			t.Fatalf("model groups = %d, want 6", modelGot.Total)
		}
		modelCounts := map[string]int{}
		for _, item := range modelGot.Items {
			modelCounts[item.Label] = item.RequestCount
			if item.Label == "GPT-4o" {
				t.Fatalf("model dimension leaked a case-variant group: %+v", modelGot.Items)
			}
		}
		wantModelCounts := map[string]int{"gpt-4o": 6, "claude-3": 2, "tts-1": 2, "rerank-3": 1, "mystery": 1, "": 1}
		for label, count := range wantModelCounts {
			if modelCounts[label] != count {
				t.Fatalf("model %q count = %d, want %d (all: %+v)", label, modelCounts[label], count, modelGot.Items)
			}
		}
		var blankModel *acceptUsageItem
		for index := range modelGot.Items {
			if modelGot.Items[index].Label == "" {
				blankModel = &modelGot.Items[index]
			}
		}
		if blankModel == nil || blankModel.RequestCount != 1 || blankModel.SuccessRequest != 1 || blankModel.TotalTokens != 10 || blankModel.AvgTTFTMs != 0 || blankModel.AvgDurationMs != 80 {
			t.Fatalf("empty-label model group = %+v, want 1 req / 1 success / 10 tokens / 0ms TTFT / 80ms duration", blankModel)
		}

		// Provider groups keep raw spelling; the filter is case-insensitive exact.
		providerGot := acceptUsageGet(t, mux, viewerToken, "provider", url.Values{"window": {"24h"}})
		if providerGot.Total != 6 {
			t.Fatalf("provider groups = %d, want 6", providerGot.Total)
		}
		providerCounts := map[string]int{}
		for _, item := range providerGot.Items {
			providerCounts[item.Label] = item.RequestCount
		}
		wantProviderCounts := map[string]int{"openai": 7, "OpenAI": 1, "anthropic": 2, "cohere": 1, "legacy": 1, "local": 1}
		for label, count := range wantProviderCounts {
			if providerCounts[label] != count {
				t.Fatalf("provider %q count = %d, want %d (all: %+v)", label, providerCounts[label], count, providerGot.Items)
			}
		}
	})

	t.Run("filters", func(t *testing.T) {
		cases := []struct {
			name            string
			dim             string
			query           url.Values
			wantRequests    int
			wantTokens      int
			wantFilters     acceptUsageFilters
			wantEmptyResult bool
		}{
			{
				name:         "model substring is case-insensitive",
				dim:          "endpoint",
				query:        url.Values{"window": {"24h"}, "model": {"GPT"}},
				wantRequests: 6,
				wantTokens:   505,
				wantFilters:  acceptUsageFilters{Model: "GPT"},
			},
			{
				name:         "provider is case-insensitive exact",
				dim:          "provider",
				query:        url.Values{"window": {"24h"}, "provider": {"OPENAI"}},
				wantRequests: 8,
				wantTokens:   565,
				wantFilters:  acceptUsageFilters{Provider: "OPENAI"},
			},
			{
				name:         "endpoint substring",
				dim:          "endpoint",
				query:        url.Values{"window": {"24h"}, "endpoint": {"messages"}},
				wantRequests: 2,
				wantTokens:   270,
				wantFilters:  acceptUsageFilters{Endpoint: "messages"},
			},
			{
				name:         "trimmed filters are echoed and applied",
				dim:          "endpoint",
				query:        url.Values{"window": {"24h"}, "model": {"  GPT  "}, "provider": {"  openai  "}, "endpoint": {"  chat  "}},
				wantRequests: 3,
				wantTokens:   90,
				wantFilters:  acceptUsageFilters{Model: "GPT", Provider: "openai", Endpoint: "chat"},
			},
			{
				name:            "empty filtered result keeps the shape",
				dim:             "endpoint",
				query:           url.Values{"window": {"24h"}, "model": {"no-such-model"}},
				wantFilters:     acceptUsageFilters{Model: "no-such-model"},
				wantEmptyResult: true,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := acceptUsageGet(t, mux, viewerToken, tc.dim, tc.query)
				acceptUsageVerify(t, got, rows, base, tc.dim, tc.query)
				if got.Summary.RequestCount != tc.wantRequests || got.Summary.TotalTokens != tc.wantTokens {
					t.Fatalf("summary = %+v, want %d requests / %d tokens", got.Summary, tc.wantRequests, tc.wantTokens)
				}
				if got.Filters != tc.wantFilters {
					t.Fatalf("filters = %+v, want %+v", got.Filters, tc.wantFilters)
				}
				if tc.wantEmptyResult {
					if got.Total != 0 || got.TotalPages != 0 || got.HasMore || len(got.Items) != 0 || len(got.Hotspots.Requests) != 0 || len(got.Timeline) != 24 {
						t.Fatalf("empty filtered result = %+v", got)
					}
				}
			})
		}
	})

	t.Run("windows and anchors", func(t *testing.T) {
		cases := []struct {
			name         string
			query        url.Values
			wantLabel    string
			wantRequests int
			wantBuckets  int
		}{
			{name: "default is trailing 24h", query: nil, wantLabel: "today", wantRequests: 13, wantBuckets: 24},
			{name: "today", query: url.Values{"window": {"today"}}, wantLabel: "today", wantRequests: 13, wantBuckets: 24},
			{name: "24h alias", query: url.Values{"window": {"24h"}}, wantLabel: "today", wantRequests: 13, wantBuckets: 24},
			{name: "7d", query: url.Values{"window": {"7d"}}, wantLabel: "7d", wantRequests: 15, wantBuckets: 7},
			{name: "30d", query: url.Values{"window": {"30d"}}, wantLabel: "30d", wantRequests: 17, wantBuckets: 30},
			{name: "all", query: url.Values{"window": {"all"}}, wantLabel: "all", wantRequests: 18, wantBuckets: 30},
			{name: "unknown falls back to today", query: url.Values{"window": {"nonsense"}}, wantLabel: "today", wantRequests: 13, wantBuckets: 24},
			{name: "all filtered anchor follows matching rows", query: url.Values{"window": {"all"}, "endpoint": {"messages"}}, wantLabel: "all", wantRequests: 3, wantBuckets: 30},
			{name: "all filtered empty anchor is now", query: url.Values{"window": {"all"}, "endpoint": {"does-not-exist"}}, wantLabel: "all", wantRequests: 0, wantBuckets: 30},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := acceptUsageGet(t, mux, viewerToken, "endpoint", tc.query)
				acceptUsageVerify(t, got, rows, base, "endpoint", tc.query)
				if got.Window != tc.wantLabel {
					t.Fatalf("window = %q, want %q", got.Window, tc.wantLabel)
				}
				if got.Summary.RequestCount != tc.wantRequests {
					t.Fatalf("requests = %d, want %d (summary=%+v)", got.Summary.RequestCount, tc.wantRequests, got.Summary)
				}
				if len(got.Timeline) != tc.wantBuckets {
					t.Fatalf("timeline lengths = %d, want %d", len(got.Timeline), tc.wantBuckets)
				}
				if tc.wantLabel == "all" {
					if got.Since != "" {
						t.Fatalf("window=all since = %q, want empty", got.Since)
					}
				} else if got.Since == "" {
					t.Fatalf("finite window %q omitted since", tc.wantLabel)
				}
			})
		}
	})

	t.Run("sorts, pagination and hotspots", func(t *testing.T) {
		for _, sortKey := range []string{"", "requests", "tokens", "failures", "latency", "bogus"} {
			q := url.Values{"window": {"24h"}}
			if sortKey != "" {
				q.Set("sort", sortKey)
			}
			got := acceptUsageGet(t, mux, viewerToken, "endpoint", q)
			acceptUsageVerify(t, got, rows, base, "endpoint", q)
		}

		// Pagination metadata across pages, including an out-of-range page.
		for _, page := range []int{1, 2, 3, 4} {
			q := url.Values{"window": {"24h"}, "page": {strconv.Itoa(page)}, "page_size": {"2"}}
			got := acceptUsageGet(t, mux, viewerToken, "endpoint", q)
			acceptUsageVerify(t, got, rows, base, "endpoint", q)
			if got.Total != 7 || got.TotalPages != 4 {
				t.Fatalf("page %d metadata = total %d / pages %d, want 7/4", page, got.Total, got.TotalPages)
			}
			wantLen := 2
			if page == 4 {
				wantLen = 1
			}
			if len(got.Items) != wantLen || got.HasMore != (page < 4) {
				t.Fatalf("page %d = %d items has_more:%v, want %d items has_more:%v", page, len(got.Items), got.HasMore, wantLen, page < 4)
			}
		}
		outOfRange := url.Values{"window": {"24h"}, "page": {"99"}, "page_size": {"2"}}
		gotOut := acceptUsageGet(t, mux, viewerToken, "endpoint", outOfRange)
		acceptUsageVerify(t, gotOut, rows, base, "endpoint", outOfRange)
		if gotOut.Items == nil || len(gotOut.Items) != 0 || gotOut.HasMore {
			t.Fatalf("out-of-range page = %+v, want empty non-nil items and has_more=false", gotOut)
		}

		// Pagination parsing and clamps.
		paginationCases := []struct {
			name     string
			query    url.Values
			wantPage int
			wantSize int
		}{
			{name: "defaults", query: url.Values{"window": {"24h"}}, wantPage: 1, wantSize: 50},
			{name: "page below one", query: url.Values{"window": {"24h"}, "page": {"0"}}, wantPage: 1, wantSize: 50},
			{name: "non-numeric page", query: url.Values{"window": {"24h"}, "page": {"abc"}}, wantPage: 1, wantSize: 50},
			{name: "zero page size defaults to 50", query: url.Values{"window": {"24h"}, "page_size": {"0"}}, wantPage: 1, wantSize: 50},
			{name: "large page size clamps to 200", query: url.Values{"window": {"24h"}, "page_size": {"9999"}}, wantPage: 1, wantSize: 200},
			{name: "limit alias", query: url.Values{"window": {"24h"}, "limit": {"2"}}, wantPage: 1, wantSize: 2},
			{name: "page_size wins over limit", query: url.Values{"window": {"24h"}, "page_size": {"2"}, "limit": {"3"}}, wantPage: 1, wantSize: 2},
			{name: "empty page_size falls back to limit", query: url.Values{"window": {"24h"}, "page_size": {""}, "limit": {"2"}}, wantPage: 1, wantSize: 2},
		}
		for _, tc := range paginationCases {
			t.Run(tc.name, func(t *testing.T) {
				got := acceptUsageGet(t, mux, viewerToken, "endpoint", tc.query)
				acceptUsageVerify(t, got, rows, base, "endpoint", tc.query)
				if got.Page != tc.wantPage || got.PageSize != tc.wantSize {
					t.Fatalf("page/page_size = %d/%d, want %d/%d", got.Page, got.PageSize, tc.wantPage, tc.wantSize)
				}
			})
		}

		// Hotspots are top-5 across every matching group, not just the current
		// page, sorted by metric desc then label asc with zero values excluded.
		hotspotQuery := url.Values{"window": {"24h"}, "page": {"1"}, "page_size": {"2"}}
		hotspotGot := acceptUsageGet(t, mux, viewerToken, "endpoint", hotspotQuery)
		acceptUsageVerify(t, hotspotGot, rows, base, "endpoint", hotspotQuery)
		acceptUsageCheckHotspots(t, "hardcoded requests hotspots", hotspotGot.Hotspots.Requests,
			[]acceptUsageExpectedHotspot{{"/v1/chat/completions", 3}, {"/v1/responses", 3}, {"/v1/audio/speech", 2}, {"/v1/messages", 2}, {"/v1/embeddings", 1}}, "request_count")
		acceptUsageCheckHotspots(t, "hardcoded tokens hotspots", hotspotGot.Hotspots.Tokens,
			[]acceptUsageExpectedHotspot{{"/v1/responses", 415}, {"/v1/messages", 270}, {"/v1/chat/completions", 90}, {"/v1/audio/speech", 60}, {"/v1/embeddings", 10}}, "total_tokens")
		acceptUsageCheckHotspots(t, "hardcoded failures hotspots", hotspotGot.Hotspots.Failures,
			[]acceptUsageExpectedHotspot{{"/v1/chat/completions", 1}, {"/v1/messages", 1}, {"/v1/rerank", 1}, {"/v1/responses", 1}}, "failed_request")
		acceptUsageCheckHotspots(t, "hardcoded latency hotspots", hotspotGot.Hotspots.Latency,
			[]acceptUsageExpectedHotspot{{"/v1/messages", 1500}, {"/v1/rerank", 1000}, {"/v1/responses", 1000}, {"/v1/chat/completions", 900}, {"/v1/audio/speech", 400}}, "p95_duration_ms")
		if len(hotspotGot.Items) != 2 {
			t.Fatalf("hotspot query returned %d items, want 2 (hotspots must still cover all 7 groups)", len(hotspotGot.Items))
		}
	})

	t.Run("summary matches /api/overview for every window", func(t *testing.T) {
		for _, window := range []string{"today", "7d", "30d", "all"} {
			t.Run(window, func(t *testing.T) {
				usageQuery := url.Values{"window": {window}}
				usage := acceptUsageGet(t, mux, viewerToken, "endpoint", usageQuery)
				acceptUsageVerify(t, usage, rows, base, "endpoint", usageQuery)
				overview := acceptUsageOverviewGet(t, mux, viewerToken, window)
				if overview.Window != usage.Window {
					t.Fatalf("overview window = %q, usage window = %q", overview.Window, usage.Window)
				}
				us, os := usage.Summary, overview.Summary
				if us.RequestCount != os.RequestCount || us.SuccessRequest != os.SuccessRequest || us.FailedRequest != os.FailedRequest || us.TotalTokens != os.TotalTokens || us.AvgTTFTMs != os.AvgTTFTMs || us.AvgDurationMs != os.AvgDurationMs || us.P95TTFTMs != os.P95TTFTMs || us.P95DurationMs != os.P95DurationMs {
					t.Fatalf("usage summary = %+v, overview summary = %+v", us, os)
				}
				acceptUsageNear(t, "usage/overview success_rate", us.SuccessRate, os.SuccessRate, 1e-9)
				if us.CurrentRPM != os.CurrentRPM || us.CurrentTPM != os.CurrentTPM {
					t.Fatalf("usage current rates = %d/%d, overview = %d/%d", us.CurrentRPM, us.CurrentTPM, os.CurrentRPM, os.CurrentTPM)
				}
				acceptUsageNear(t, "usage/overview avg_rpm", us.AvgRPM, os.AvgRPM, 1e-5)
				acceptUsageNear(t, "usage/overview avg_tpm", us.AvgTPM, os.AvgTPM, 1e-5)
				if (us.RatesSampledAt == "") != os.RatesSampledAt.IsZero() {
					t.Fatalf("rates_sampled_at presence differs: usage=%q overview=%v", us.RatesSampledAt, os.RatesSampledAt)
				}
				// Usage's grid is the analytics grid: today 24x1h, 7d 7x24h,
				// 30d 30x24h, all 30x24h. Overview's grid differs for 7d
				// (14x12h) and all (14x24h), so peak can only be compared where
				// both grids cover the same rows over the same span.
				if window == "today" || window == "30d" {
					if us.PeakRPM != os.PeakRPM || us.PeakTPM != os.PeakTPM {
						t.Fatalf("usage peak = %d/%d, overview = %d/%d", us.PeakRPM, us.PeakTPM, os.PeakRPM, os.PeakTPM)
					}
				}
			})
		}
	})

	t.Run("cross-check against /api/traces stats", func(t *testing.T) {
		// Normal subset: all rows are 2xx with empty error_text, positive TTFT
		// and positive tokens, so the legacy Stats query and the usage
		// definitions agree on every shared field.
		t.Run("normal subset", func(t *testing.T) {
			usageQuery := url.Values{"window": {"24h"}, "endpoint": {"/v1/audio/speech"}}
			usage := acceptUsageGet(t, mux, viewerToken, "endpoint", usageQuery)
			acceptUsageVerify(t, usage, rows, base, "endpoint", usageQuery)
			traces := acceptUsageTracesGet(t, mux, viewerToken, "/v1/audio/speech", "24h")
			if usage.Summary.RequestCount != 2 || traces.Total != 2 || traces.Stats.TotalRequest != 2 {
				t.Fatalf("requests usage summary=%d traces total=%d stats=%d, want 2/2/2", usage.Summary.RequestCount, traces.Total, traces.Stats.TotalRequest)
			}
			if usage.Summary.SuccessRequest != traces.Stats.SuccessRequest || usage.Summary.FailedRequest != traces.Stats.FailedRequest || usage.Summary.TotalTokens != traces.Stats.TotalTokens || usage.Summary.AvgTTFTMs != traces.Stats.AvgTTFT {
				t.Fatalf("usage summary = %+v, traces stats = %+v", usage.Summary, traces.Stats)
			}
			acceptUsageNear(t, "usage/traces success_rate", usage.Summary.SuccessRate, traces.Stats.SuccessRate, 1e-9)
		})

		// Known legacy differences (documented in docs/MONITOR_GUIDE.md):
		//   - /api/traces stats counts any 2xx as success and ignores error_text;
		//     usage quality requires 2xx AND error_text = ''.
		//   - Stats sums total_tokens only over 2xx rows; usage quality sums
		//     every matching row (failed requests can still consume tokens).
		//   - Stats averages ttft_ms over 2xx rows including zero values;
		//     usage quality averages only positive samples.
		t.Run("legacy token difference", func(t *testing.T) {
			usageQuery := url.Values{"window": {"24h"}, "endpoint": {"/v1/messages"}}
			usage := acceptUsageGet(t, mux, viewerToken, "endpoint", usageQuery)
			acceptUsageVerify(t, usage, rows, base, "endpoint", usageQuery)
			traces := acceptUsageTracesGet(t, mux, viewerToken, "/v1/messages", "24h")
			if usage.Summary.RequestCount != 2 || traces.Stats.TotalRequest != 2 || usage.Summary.SuccessRequest != 1 || traces.Stats.SuccessRequest != 1 || usage.Summary.FailedRequest != 1 || traces.Stats.FailedRequest != 1 {
				t.Fatalf("shared counts differ: usage=%+v traces=%+v", usage.Summary, traces.Stats)
			}
			if usage.Summary.AvgTTFTMs != traces.Stats.AvgTTFT || usage.Summary.AvgTTFTMs != 200 {
				t.Fatalf("avg_ttft usage=%d traces=%d, want 200", usage.Summary.AvgTTFTMs, traces.Stats.AvgTTFT)
			}
			// Intentional legacy difference: the 429 row carries 70 tokens.
			if usage.Summary.TotalTokens != 270 || traces.Stats.TotalTokens != 200 {
				t.Fatalf("tokens usage=%d traces=%d, want 270/200 (usage sums all rows; stats sums 2xx only)", usage.Summary.TotalTokens, traces.Stats.TotalTokens)
			}
		})

		t.Run("legacy error_text and zero-sample differences", func(t *testing.T) {
			usageQuery := url.Values{"window": {"24h"}, "endpoint": {"/v1/responses"}}
			usage := acceptUsageGet(t, mux, viewerToken, "endpoint", usageQuery)
			acceptUsageVerify(t, usage, rows, base, "endpoint", usageQuery)
			traces := acceptUsageTracesGet(t, mux, viewerToken, "/v1/responses", "24h")
			if usage.Summary.RequestCount != 3 || traces.Stats.TotalRequest != 3 || usage.Summary.TotalTokens != 415 || traces.Stats.TotalTokens != 415 {
				t.Fatalf("shared totals differ: usage=%+v traces=%+v", usage.Summary, traces.Stats)
			}
			// Intentional legacy differences: the 2xx row with error_text is a
			// failure for usage quality, and the zero-TTFT row is excluded from
			// the positive-sample average.
			if usage.Summary.SuccessRequest != 2 || traces.Stats.SuccessRequest != 3 || usage.Summary.FailedRequest != 1 || traces.Stats.FailedRequest != 0 {
				t.Fatalf("success differs: usage=%d/%d traces=%d/%d, want 2/1 vs 3/0", usage.Summary.SuccessRequest, usage.Summary.FailedRequest, traces.Stats.SuccessRequest, traces.Stats.FailedRequest)
			}
			if usage.Summary.AvgTTFTMs != 225 || traces.Stats.AvgTTFT != 150 {
				t.Fatalf("avg_ttft usage=%d traces=%d, want 225/150", usage.Summary.AvgTTFTMs, traces.Stats.AvgTTFT)
			}
			acceptUsageNear(t, "usage success rate", usage.Summary.SuccessRate, 200.0/3.0, 1e-9)
			acceptUsageNear(t, "traces success rate", traces.Stats.SuccessRate, 100.0, 1e-9)
		})
	})

	t.Run("reads are observation-only", func(t *testing.T) {
		before, err := st.ListPage(1, 200, store.ListFilter{})
		if err != nil {
			t.Fatalf("ListPage before reads: %v", err)
		}
		// ListPage counts client-visible rows: 18 of the 19 seeded rows (the
		// exchange_kind=model child is deliberately outside that list).
		if before.Total != 18 {
			t.Fatalf("stored client-visible rows before reads = %d, want 18", before.Total)
		}
		for _, dim := range []string{"endpoint", "model", "provider"} {
			for _, window := range []string{"today", "7d", "30d", "all"} {
				q := url.Values{"window": {window}}
				_ = acceptUsageGet(t, mux, viewerToken, dim, q)
			}
		}
		_ = acceptUsageGet(t, mux, viewerToken, "endpoint", url.Values{"window": {"all"}, "sort": {"latency"}, "page": {"1"}, "page_size": {"2"}})
		after, err := st.ListPage(1, 200, store.ListFilter{})
		if err != nil {
			t.Fatalf("ListPage after reads: %v", err)
		}
		if after.Total != before.Total {
			t.Fatalf("stored rows after usage reads = %d, want %d (reads must not write or delete)", after.Total, before.Total)
		}
	})

	t.Run("JSON shape", func(t *testing.T) {
		raw := acceptUsageGetRaw(t, mux, viewerToken, "/api/usage/endpoints?window=24h")
		acceptUsageAssertKeys(t, "top-level", raw,
			"dimension", "window", "since", "until", "refreshed_at", "filters", "summary", "items", "page", "page_size", "total", "total_pages", "has_more", "timeline", "hotspots")
		filtersMap, ok := raw["filters"].(map[string]any)
		if !ok {
			t.Fatalf("filters is not an object: %T", raw["filters"])
		}
		acceptUsageAssertKeys(t, "filters", filtersMap, "model", "provider", "endpoint")
		summaryMap, ok := raw["summary"].(map[string]any)
		if !ok {
			t.Fatalf("summary is not an object: %T", raw["summary"])
		}
		acceptUsageAssertKeys(t, "summary", summaryMap,
			"request_count", "success_request", "failed_request", "success_rate", "total_tokens", "avg_ttft_ms", "avg_duration_ms", "p95_ttft_ms", "p95_duration_ms", "current_rpm", "current_tpm", "avg_rpm", "avg_tpm", "peak_rpm", "peak_tpm", "rates_sampled_at")
		items, ok := raw["items"].([]any)
		if !ok || len(items) == 0 {
			t.Fatalf("items = %#v, want a non-empty array", raw["items"])
		}
		firstItem, ok := items[0].(map[string]any)
		if !ok {
			t.Fatalf("items[0] is not an object: %T", items[0])
		}
		acceptUsageAssertKeys(t, "item", firstItem,
			"label", "request_count", "success_request", "failed_request", "success_rate", "total_tokens", "avg_ttft_ms", "avg_duration_ms", "p95_ttft_ms", "p95_duration_ms", "request_share", "token_share")
		timeline, ok := raw["timeline"].([]any)
		if !ok || len(timeline) == 0 {
			t.Fatalf("timeline = %#v, want a non-empty array", raw["timeline"])
		}
		firstBucket, ok := timeline[0].(map[string]any)
		if !ok {
			t.Fatalf("timeline[0] is not an object: %T", timeline[0])
		}
		acceptUsageAssertKeys(t, "timeline bucket", firstBucket,
			"time", "request_count", "success_request", "failed_request", "success_rate", "total_tokens", "avg_ttft_ms", "avg_duration_ms")
		hotspots, ok := raw["hotspots"].(map[string]any)
		if !ok {
			t.Fatalf("hotspots is not an object: %T", raw["hotspots"])
		}
		acceptUsageAssertKeys(t, "hotspots", hotspots, "requests", "tokens", "failures", "latency")
		hotspotKeys := map[string][]string{
			"requests": {"label", "request_count"},
			"tokens":   {"label", "total_tokens"},
			"failures": {"label", "failed_request"},
			"latency":  {"label", "p95_duration_ms"},
		}
		for name, wantKeys := range hotspotKeys {
			entries, ok := hotspots[name].([]any)
			if !ok || len(entries) == 0 {
				t.Fatalf("hotspots.%s = %#v, want a non-empty array", name, hotspots[name])
			}
			first, ok := entries[0].(map[string]any)
			if !ok {
				t.Fatalf("hotspots.%s[0] is not an object: %T", name, entries[0])
			}
			acceptUsageAssertKeys(t, "hotspot "+name, first, wantKeys...)
		}

		// window=all omits since entirely (omitempty), and the window label is echoed.
		rawAll := acceptUsageGetRaw(t, mux, viewerToken, "/api/usage/endpoints?window=all")
		if _, ok := rawAll["since"]; ok {
			t.Fatalf("window=all must omit since, got %v", rawAll["since"])
		}
		if rawAll["window"] != "all" {
			t.Fatalf("window = %v, want all", rawAll["window"])
		}
	})
}

func TestUsageAcceptanceEmptyStore(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	base := time.Now().UTC()
	mux, viewerToken, _ := acceptUsageMux(t, st)

	for _, window := range []string{"", "today", "24h", "7d", "30d", "all", "nonsense"} {
		label := window
		if label == "" {
			label = "(default)"
		}
		t.Run(label, func(t *testing.T) {
			q := url.Values{}
			if window != "" {
				q.Set("window", window)
			}
			for _, dim := range []string{"endpoint", "model", "provider"} {
				got := acceptUsageGet(t, mux, viewerToken, dim, q)
				acceptUsageVerify(t, got, nil, base, dim, q)
				if got.Total != 0 || got.TotalPages != 0 || got.HasMore || got.Summary.RequestCount != 0 || got.Summary.SuccessRate != 0 || got.Summary.TotalTokens != 0 || got.Summary.AvgTTFTMs != 0 || got.Summary.P95TTFTMs != 0 || got.Summary.CurrentRPM != 0 || got.Summary.PeakRPM != 0 || got.Summary.AvgRPM != 0 {
					t.Fatalf("empty store response = %+v", got)
				}
			}
		})
	}

	// window=all on a store with no rows: since and rates_sampled_at are
	// omitted, and every list/timeline/hotspot array is JSON [] (never null).
	raw := acceptUsageGetRaw(t, mux, viewerToken, "/api/usage/endpoints?window=all")
	acceptUsageAssertKeys(t, "empty all top-level", raw,
		"dimension", "window", "until", "refreshed_at", "filters", "summary", "items", "page", "page_size", "total", "total_pages", "has_more", "timeline", "hotspots")
	summary, ok := raw["summary"].(map[string]any)
	if !ok {
		t.Fatalf("summary is not an object: %T", raw["summary"])
	}
	if _, ok := summary["rates_sampled_at"]; ok {
		t.Fatalf("empty window must omit rates_sampled_at, got %v", summary["rates_sampled_at"])
	}
	items, ok := raw["items"].([]any)
	if !ok || items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want []", raw["items"])
	}
	timeline, ok := raw["timeline"].([]any)
	if !ok || timeline == nil || len(timeline) != 30 {
		t.Fatalf("timeline = %#v, want 30 zero buckets", raw["timeline"])
	}
	hotspots, ok := raw["hotspots"].(map[string]any)
	if !ok {
		t.Fatalf("hotspots is not an object: %T", raw["hotspots"])
	}
	for _, key := range []string{"requests", "tokens", "failures", "latency"} {
		list, ok := hotspots[key].([]any)
		if !ok || list == nil || len(list) != 0 {
			t.Fatalf("hotspots.%s = %#v, want []", key, hotspots[key])
		}
	}
}

func TestUsageAcceptanceAuthMethodAndErrors(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux, viewerToken, adminToken := acceptUsageMux(t, st)

	routes := []struct {
		path      string
		dimension string
	}{
		{path: "/api/usage/endpoints", dimension: "endpoint"},
		{path: "/api/usage/models", dimension: "model"},
		{path: "/api/usage/providers", dimension: "provider"},
	}
	for _, route := range routes {
		t.Run(route.dimension, func(t *testing.T) {
			// Unauthenticated and bad-token reads are rejected.
			if rr := acceptUsageRequest(t, mux, http.MethodGet, route.path, ""); rr.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated GET %s = %d, want 401; body=%s", route.path, rr.Code, rr.Body.String())
			}
			if rr := acceptUsageRequest(t, mux, http.MethodGet, route.path, "not-a-valid-token"); rr.Code != http.StatusUnauthorized {
				t.Fatalf("bad-token GET %s = %d, want 401; body=%s", route.path, rr.Code, rr.Body.String())
			}
			// Any signed-in role may read: both viewer and admin.
			for _, tc := range []struct {
				name  string
				token string
			}{{name: "viewer", token: viewerToken}, {name: "admin", token: adminToken}} {
				rr := acceptUsageRequest(t, mux, http.MethodGet, route.path, tc.token)
				if rr.Code != http.StatusOK {
					t.Fatalf("%s GET %s = %d, want 200; body=%s", tc.name, route.path, rr.Code, rr.Body.String())
				}
				var got acceptUsageEnvelope
				if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
					t.Fatalf("decode %s GET %s: %v", tc.name, route.path, err)
				}
				if got.Dimension != route.dimension || got.Window != "today" {
					t.Fatalf("%s GET %s dimension/window = %q/%q, want %q/today", tc.name, route.path, got.Dimension, got.Window, route.dimension)
				}
			}
			// Non-GET methods are rejected with 405 and a JSON error body.
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
				rr := acceptUsageRequest(t, mux, method, route.path, viewerToken)
				if rr.Code != http.StatusMethodNotAllowed {
					t.Fatalf("%s %s = %d, want 405; body=%s", method, route.path, rr.Code, rr.Body.String())
				}
				var body map[string]string
				if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode %s %s 405 body: %v", method, route.path, err)
				}
				if body["error"] != "method not allowed" {
					t.Fatalf("%s %s 405 body = %v, want method not allowed", method, route.path, body)
				}
			}
		})
	}

	// Nil store: GET is a 500 JSON error (auth still runs first); a wrong
	// method is answered 405 before the store check.
	nilMux := http.NewServeMux()
	manager := testJWTManager(t, time.Hour)
	nilViewer := systemTestToken(t, manager, 2, "viewer", "viewer")
	registerRoutesForTest(nilMux, nil, RouteOptions{MonitorAuthVerifier: manager, MonitorJWT: manager, Location: time.UTC})
	for _, route := range routes {
		if rr := acceptUsageRequest(t, nilMux, http.MethodGet, route.path, ""); rr.Code != http.StatusUnauthorized {
			t.Fatalf("nil-store unauthenticated GET %s = %d, want 401", route.path, rr.Code)
		}
		rr := acceptUsageRequest(t, nilMux, http.MethodGet, route.path, nilViewer)
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("nil-store GET %s = %d, want 500; body=%s", route.path, rr.Code, rr.Body.String())
		}
		var body map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode nil-store GET %s: %v", route.path, err)
		}
		if body["error"] != "store not configured" {
			t.Fatalf("nil-store GET %s body = %v, want store not configured", route.path, body)
		}
		if rr := acceptUsageRequest(t, nilMux, http.MethodPost, route.path, nilViewer); rr.Code != http.StatusMethodNotAllowed {
			t.Fatalf("nil-store POST %s = %d, want 405", route.path, rr.Code)
		}
	}

	// Denied and rejected reads must not write to the store.
	page, err := st.ListPage(1, 200, store.ListFilter{})
	if err != nil {
		t.Fatalf("ListPage after auth reads: %v", err)
	}
	if page.Total != 0 {
		t.Fatalf("stored rows after rejected reads = %d, want 0", page.Total)
	}
}
