package monitor

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// Independent view types so these tests catch a renamed or missing JSON field
// instead of unmarshalling into the production response structs.
type usageAPIEnvelope struct {
	Dimension   string             `json:"dimension"`
	Window      string             `json:"window"`
	Since       string             `json:"since"`
	Until       string             `json:"until"`
	RefreshedAt string             `json:"refreshed_at"`
	Filters     usageAPIFilters    `json:"filters"`
	Summary     usageAPISummary    `json:"summary"`
	Items       []usageAPIItem     `json:"items"`
	Page        int                `json:"page"`
	PageSize    int                `json:"page_size"`
	Total       int                `json:"total"`
	TotalPages  int                `json:"total_pages"`
	HasMore     bool               `json:"has_more"`
	Timeline    []usageAPITimeline `json:"timeline"`
	Hotspots    usageAPIHotspots   `json:"hotspots"`
}

type usageAPIFilters struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Endpoint string `json:"endpoint"`
}

type usageAPISummary struct {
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

type usageAPIItem struct {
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

type usageAPITimeline struct {
	Time           time.Time `json:"time"`
	RequestCount   int       `json:"request_count"`
	SuccessRequest int       `json:"success_request"`
	FailedRequest  int       `json:"failed_request"`
	SuccessRate    float64   `json:"success_rate"`
	TotalTokens    int       `json:"total_tokens"`
	AvgTTFTMs      int       `json:"avg_ttft_ms"`
	AvgDurationMs  int64     `json:"avg_duration_ms"`
}

type usageAPIHotspot struct {
	Label         string `json:"label"`
	RequestCount  int    `json:"request_count"`
	TotalTokens   int    `json:"total_tokens"`
	FailedRequest int    `json:"failed_request"`
	P95DurationMs int64  `json:"p95_duration_ms"`
}

type usageAPIHotspots struct {
	Requests []usageAPIHotspot `json:"requests"`
	Tokens   []usageAPIHotspot `json:"tokens"`
	Failures []usageAPIHotspot `json:"failures"`
	Latency  []usageAPIHotspot `json:"latency"`
}

type usageAPISeedRow struct {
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

func seedUsageAPIRows(t *testing.T, st *store.Store, dir string, rows []usageAPISeedRow) {
	t.Helper()
	for _, row := range rows {
		path := filepath.Join(dir, row.name+".http")
		if err := os.WriteFile(path, []byte("# usage api fixture\n"), 0o644); err != nil {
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

// usageAPIMainRows is the shared HTTP fixture: three endpoints, three models
// (two case variants of gpt-4o), two providers plus a case variant, one 2xx
// with an error text, one 5xx carrying tokens, and a local Responses child row
// that must not count.
func usageAPIMainRows(now time.Time) []usageAPISeedRow {
	return []usageAPISeedRow{
		{name: "main-chat-ok", at: now.Add(-10 * time.Minute), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 200, tokens: 100, ttftMs: 100, durationMs: 500, exchangeKind: "entry"},
		{name: "main-chat-500", at: now.Add(-9 * time.Minute), endpoint: "/v1/chat/completions", provider: "openai", model: "gpt-4o", status: 500, errorText: "upstream", tokens: 50, exchangeKind: "entry"},
		{name: "main-chat-proxy", at: now.Add(-8 * time.Minute), endpoint: "/v1/chat/completions", provider: "OpenAI", model: "GPT-4o", status: 200, tokens: 30, ttftMs: 300, durationMs: 900, exchangeKind: "proxy"},
		{name: "main-messages-ok", at: now.Add(-2 * time.Hour), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 200, tokens: 200, ttftMs: 200, durationMs: 1500, exchangeKind: "entry"},
		// Same minute as main-messages-ok: two requests in one minute.
		{name: "main-messages-2xx-error", at: now.Add(-2 * time.Hour), endpoint: "/v1/messages", provider: "anthropic", model: "claude-3", status: 200, errorText: "stream broke", tokens: 10, ttftMs: 50, durationMs: 300, exchangeKind: "entry"},
		{name: "main-responses-ok", at: now.Add(-3 * time.Hour), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 400, ttftMs: 400, durationMs: 1000, exchangeKind: "entry"},
		// Local Responses internal child: excluded from every aggregate.
		{name: "main-responses-model", at: now.Add(-3 * time.Hour), endpoint: "/v1/responses", provider: "openai", model: "gpt-4o", status: 200, tokens: 5000, ttftMs: 5000, durationMs: 5000, exchangeKind: "model"},
	}
}

func usageAPITestMux(t *testing.T, st *store.Store) (mux *http.ServeMux, viewerToken string) {
	t.Helper()
	manager := testJWTManager(t, time.Hour)
	viewerToken = systemTestToken(t, manager, 2, "viewer", "viewer")
	mux = http.NewServeMux()
	registerRoutesForTest(mux, st, RouteOptions{
		MonitorAuthVerifier: manager,
		MonitorJWT:          manager,
		Location:            time.UTC,
	})
	return mux, viewerToken
}

func usageAPIGet(mux *http.ServeMux, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func decodeUsageAPI(t *testing.T, rr *httptest.ResponseRecorder) usageAPIEnvelope {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("GET usage = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var payload usageAPIEnvelope
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode usage response: %v; body=%s", err, rr.Body.String())
	}
	return payload
}

func TestUsageAPIRoutesAuthMethodAndStoreErrors(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux, viewerToken := usageAPITestMux(t, st)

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
			if rr := usageAPIGet(mux, route.path, ""); rr.Code != http.StatusUnauthorized {
				t.Fatalf("GET without credentials = %d, want 401; body=%s", rr.Code, rr.Body.String())
			}
			if rr := usageAPIGet(mux, route.path, "not-a-token"); rr.Code != http.StatusUnauthorized {
				t.Fatalf("GET with a bad token = %d, want 401; body=%s", rr.Code, rr.Body.String())
			}
			// Any signed-in role may read.
			rr := usageAPIGet(mux, route.path, viewerToken)
			payload := decodeUsageAPI(t, rr)
			if payload.Dimension != route.dimension {
				t.Fatalf("dimension = %q, want %q", payload.Dimension, route.dimension)
			}
			if payload.Window != "today" {
				t.Fatalf("default window = %q, want today", payload.Window)
			}
			if payload.Items == nil {
				t.Fatalf("empty items must be [], not null: %s", rr.Body.String())
			}
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
				req := httptest.NewRequest(method, route.path, strings.NewReader(`{}`))
				req.Header.Set("Authorization", "Bearer "+viewerToken)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code != http.StatusMethodNotAllowed {
					t.Fatalf("%s %s = %d, want 405; body=%s", method, route.path, rec.Code, rec.Body.String())
				}
				var body map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode 405 body: %v", err)
				}
				if body["error"] != "method not allowed" {
					t.Fatalf("%s %s body = %s, want method not allowed", method, route.path, rec.Body.String())
				}
			}
		})
	}

	// Nil store: GET is a 500 JSON error; a wrong method is still 405 first.
	nilMux := http.NewServeMux()
	registerRoutesForTest(nilMux, nil)
	for _, route := range routes {
		rr := usageAPIGet(nilMux, route.path, "")
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("GET %s with nil store = %d, want 500; body=%s", route.path, rr.Code, rr.Body.String())
		}
		var body map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode 500 body: %v", err)
		}
		if body["error"] != "store not configured" {
			t.Fatalf("nil store body = %s, want store not configured", rr.Body.String())
		}
		post := httptest.NewRequest(http.MethodPost, route.path, strings.NewReader(`{}`))
		postRR := httptest.NewRecorder()
		nilMux.ServeHTTP(postRR, post)
		if postRR.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s with nil store = %d, want 405", route.path, postRR.Code)
		}
	}
}

func TestUsageAPIContractShapeAndValues(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()
	seedUsageAPIRows(t, st, outputDir, usageAPIMainRows(now))
	mux, viewerToken := usageAPITestMux(t, st)

	rr := usageAPIGet(mux, "/api/usage/endpoints?window=24h", viewerToken)
	payload := decodeUsageAPI(t, rr)
	if payload.Dimension != "endpoint" || payload.Window != "today" {
		t.Fatalf("dimension/window = %q/%q, want endpoint/today (24h is an alias)", payload.Dimension, payload.Window)
	}
	if payload.Since == "" {
		t.Fatalf("since missing for a finite window")
	}
	if _, err := time.Parse(time.RFC3339, payload.Since); err != nil {
		t.Fatalf("since = %q is not RFC3339: %v", payload.Since, err)
	}
	for name, raw := range map[string]string{"until": payload.Until, "refreshed_at": payload.RefreshedAt} {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			t.Fatalf("%s = %q is not RFC3339: %v", name, raw, err)
		}
		if parsed.Location() != time.UTC {
			t.Fatalf("%s = %q is not UTC", name, raw)
		}
	}
	if payload.Filters != (usageAPIFilters{}) {
		t.Fatalf("filters = %+v, want all empty", payload.Filters)
	}
	if payload.Summary.RequestCount != 6 || payload.Summary.SuccessRequest != 4 || payload.Summary.FailedRequest != 2 {
		t.Fatalf("summary counts = %+v, want 6/4/2 (local model child excluded)", payload.Summary)
	}
	assertUsageNear(t, "summary.success_rate", payload.Summary.SuccessRate, 100.0*4/6, 1e-9)
	if payload.Summary.TotalTokens != 790 {
		t.Fatalf("summary.total_tokens = %d, want 790", payload.Summary.TotalTokens)
	}
	if payload.Summary.AvgTTFTMs != 210 || payload.Summary.AvgDurationMs != 840 {
		t.Fatalf("summary averages = %d/%d, want 210/840", payload.Summary.AvgTTFTMs, payload.Summary.AvgDurationMs)
	}
	if payload.Summary.P95TTFTMs != 400 || payload.Summary.P95DurationMs != 1500 {
		t.Fatalf("summary p95 = %d/%d, want 400/1500", payload.Summary.P95TTFTMs, payload.Summary.P95DurationMs)
	}
	if payload.Summary.CurrentRPM != 0 || payload.Summary.CurrentTPM != 0 {
		t.Fatalf("current rates = %d/%d, want 0/0 (rows are older than 60s)", payload.Summary.CurrentRPM, payload.Summary.CurrentTPM)
	}
	if payload.Summary.PeakRPM != 2 || payload.Summary.PeakTPM != 400 {
		t.Fatalf("peak rates = %d/%d, want 2/400", payload.Summary.PeakRPM, payload.Summary.PeakTPM)
	}
	if payload.Summary.RatesSampledAt == "" {
		t.Fatalf("rates_sampled_at missing for a non-empty window")
	}

	if payload.Page != 1 || payload.PageSize != 50 || payload.Total != 3 || payload.TotalPages != 1 || payload.HasMore {
		t.Fatalf("pagination = page:%d size:%d total:%d pages:%d has_more:%v", payload.Page, payload.PageSize, payload.Total, payload.TotalPages, payload.HasMore)
	}
	wantItems := []usageAPIItem{
		{Label: "/v1/chat/completions", RequestCount: 3, SuccessRequest: 2, FailedRequest: 1, SuccessRate: 100.0 * 2 / 3, TotalTokens: 180, AvgTTFTMs: 200, AvgDurationMs: 700, P95TTFTMs: 300, P95DurationMs: 900, RequestShare: 100.0 * 3 / 6, TokenShare: 100.0 * 180 / 790},
		{Label: "/v1/messages", RequestCount: 2, SuccessRequest: 1, FailedRequest: 1, SuccessRate: 50, TotalTokens: 210, AvgTTFTMs: 125, AvgDurationMs: 900, P95TTFTMs: 200, P95DurationMs: 1500, RequestShare: 100.0 * 2 / 6, TokenShare: 100.0 * 210 / 790},
		{Label: "/v1/responses", RequestCount: 1, SuccessRequest: 1, FailedRequest: 0, SuccessRate: 100, TotalTokens: 400, AvgTTFTMs: 400, AvgDurationMs: 1000, P95TTFTMs: 400, P95DurationMs: 1000, RequestShare: 100.0 * 1 / 6, TokenShare: 100.0 * 400 / 790},
	}
	if len(payload.Items) != len(wantItems) {
		t.Fatalf("items = %+v, want %d entries", payload.Items, len(wantItems))
	}
	for index, want := range wantItems {
		got := payload.Items[index]
		if got.Label != want.Label || got.RequestCount != want.RequestCount || got.SuccessRequest != want.SuccessRequest || got.FailedRequest != want.FailedRequest || got.TotalTokens != want.TotalTokens || got.AvgTTFTMs != want.AvgTTFTMs || got.AvgDurationMs != want.AvgDurationMs || got.P95TTFTMs != want.P95TTFTMs || got.P95DurationMs != want.P95DurationMs {
			t.Fatalf("item[%d] = %+v, want %+v", index, got, want)
		}
		assertUsageNear(t, fmt.Sprintf("item[%d].success_rate", index), got.SuccessRate, want.SuccessRate, 1e-9)
		assertUsageNear(t, fmt.Sprintf("item[%d].request_share", index), got.RequestShare, want.RequestShare, 1e-9)
		assertUsageNear(t, fmt.Sprintf("item[%d].token_share", index), got.TokenShare, want.TokenShare, 1e-9)
	}

	if len(payload.Timeline) != 24 {
		t.Fatalf("timeline length = %d, want 24 one-hour buckets", len(payload.Timeline))
	}
	var timelineRequests, timelineTokens int
	for index, bucket := range payload.Timeline {
		if bucket.FailedRequest != bucket.RequestCount-bucket.SuccessRequest {
			t.Fatalf("timeline[%d] failed %d != requests %d - success %d", index, bucket.FailedRequest, bucket.RequestCount, bucket.SuccessRequest)
		}
		if bucket.RequestCount == 0 && bucket.SuccessRate != 0 {
			t.Fatalf("timeline[%d] empty bucket has success_rate %v", index, bucket.SuccessRate)
		}
		timelineRequests += bucket.RequestCount
		timelineTokens += bucket.TotalTokens
	}
	if timelineRequests != payload.Summary.RequestCount || timelineTokens != payload.Summary.TotalTokens {
		t.Fatalf("timeline sums = %d/%d, want summary totals %d/%d", timelineRequests, timelineTokens, payload.Summary.RequestCount, payload.Summary.TotalTokens)
	}

	assertUsageHotspotOrder(t, "requests", payload.Hotspots.Requests, "request_count", []string{"/v1/chat/completions", "/v1/messages", "/v1/responses"}, []int64{3, 2, 1})
	assertUsageHotspotOrder(t, "tokens", payload.Hotspots.Tokens, "total_tokens", []string{"/v1/responses", "/v1/messages", "/v1/chat/completions"}, []int64{400, 210, 180})
	assertUsageHotspotOrder(t, "failures", payload.Hotspots.Failures, "failed_request", []string{"/v1/chat/completions", "/v1/messages"}, []int64{1, 1})
	assertUsageHotspotOrder(t, "latency", payload.Hotspots.Latency, "p95_duration_ms", []string{"/v1/messages", "/v1/responses", "/v1/chat/completions"}, []int64{1500, 1000, 900})

	// Model dimension: case variants fold to lowercase; 4 requests for gpt-4o
	// (3 chat + 1 responses) and 2 for claude-3.
	modelPayload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/models?window=24h", viewerToken))
	if modelPayload.Dimension != "model" || modelPayload.Summary.RequestCount != 6 || modelPayload.Summary.TotalTokens != 790 {
		t.Fatalf("model payload = %+v", modelPayload)
	}
	if len(modelPayload.Items) != 2 || modelPayload.Items[0].Label != "gpt-4o" || modelPayload.Items[0].RequestCount != 4 || modelPayload.Items[1].Label != "claude-3" || modelPayload.Items[1].RequestCount != 2 {
		t.Fatalf("model items = %+v, want gpt-4o(4) then claude-3(2)", modelPayload.Items)
	}

	// Provider dimension: raw provider values are case-sensitive groups.
	providerPayload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/providers?window=24h", viewerToken))
	if providerPayload.Dimension != "provider" || providerPayload.Summary.RequestCount != 6 || providerPayload.Summary.TotalTokens != 790 {
		t.Fatalf("provider payload = %+v", providerPayload)
	}
	if len(providerPayload.Items) != 3 || providerPayload.Items[0].Label != "openai" || providerPayload.Items[0].RequestCount != 3 || providerPayload.Items[1].Label != "anthropic" || providerPayload.Items[1].RequestCount != 2 || providerPayload.Items[2].Label != "OpenAI" || providerPayload.Items[2].RequestCount != 1 {
		t.Fatalf("provider items = %+v, want openai(3), anthropic(2), OpenAI(1)", providerPayload.Items)
	}
}

func assertUsageNear(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("%s = %v, want %v (tolerance %v)", name, got, want, tolerance)
	}
}

func assertUsageHotspotOrder(t *testing.T, name string, items []usageAPIHotspot, metric string, wantLabels []string, wantValues []int64) {
	t.Helper()
	if len(items) != len(wantLabels) {
		t.Fatalf("%s hotspots = %+v, want %d entries", name, items, len(wantLabels))
	}
	for index, item := range items {
		if item.Label != wantLabels[index] {
			t.Fatalf("%s hotspot[%d] label = %q, want %q", name, index, item.Label, wantLabels[index])
		}
		var value int64
		switch metric {
		case "request_count":
			value = int64(item.RequestCount)
		case "total_tokens":
			value = int64(item.TotalTokens)
		case "failed_request":
			value = int64(item.FailedRequest)
		case "p95_duration_ms":
			value = item.P95DurationMs
		default:
			t.Fatalf("unknown hotspot metric %q", metric)
		}
		if value != wantValues[index] {
			t.Fatalf("%s hotspot[%d] %s = %d, want %d", name, index, metric, value, wantValues[index])
		}
	}
}

func TestUsageAPIEmptyWindowShapeAndOmittedFields(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux, viewerToken := usageAPITestMux(t, st)

	rr := usageAPIGet(mux, "/api/usage/endpoints?window=all", viewerToken)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET usage (all, empty) = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), `"items":null`) || strings.Contains(rr.Body.String(), `"timeline":null`) || strings.Contains(rr.Body.String(), `"requests":null`) {
		t.Fatalf("empty arrays must be [], not null: %s", rr.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	for _, key := range []string{"dimension", "window", "until", "refreshed_at", "filters", "summary", "items", "page", "page_size", "total", "total_pages", "has_more", "timeline", "hotspots"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("response is missing key %q: %s", key, rr.Body.String())
		}
	}
	if _, ok := raw["since"]; ok {
		t.Fatalf("window=all must omit since (empty/absent), got %v", raw["since"])
	}
	if raw["window"] != "all" {
		t.Fatalf("window = %v, want all", raw["window"])
	}
	summary, ok := raw["summary"].(map[string]any)
	if !ok {
		t.Fatalf("summary is not an object: %T", raw["summary"])
	}
	for _, key := range []string{"request_count", "success_request", "failed_request", "success_rate", "total_tokens", "avg_ttft_ms", "avg_duration_ms", "p95_ttft_ms", "p95_duration_ms", "current_rpm", "current_tpm", "avg_rpm", "avg_tpm", "peak_rpm", "peak_tpm"} {
		if _, ok := summary[key]; !ok {
			t.Fatalf("summary is missing key %q: %v", key, summary)
		}
	}
	if _, ok := summary["rates_sampled_at"]; ok {
		t.Fatalf("empty window must omit rates_sampled_at, got %v", summary["rates_sampled_at"])
	}
	items, ok := raw["items"].([]any)
	if !ok || items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want []", raw["items"])
	}
	timeline, ok := raw["timeline"].([]any)
	if !ok || len(timeline) != 30 {
		t.Fatalf("empty all-time timeline = %#v, want 30 zero buckets", raw["timeline"])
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
	until, err := time.Parse(time.RFC3339, raw["until"].(string))
	if err != nil {
		t.Fatalf("until = %v is not RFC3339: %v", raw["until"], err)
	}
	if delta := time.Since(until); delta < -5*time.Second || delta > time.Minute {
		t.Fatalf("empty all-time until = %s, want about now", until)
	}

	// Finite windows include since and a window-appropriate bucket count/shape.
	for _, tc := range []struct {
		window     string
		wantWindow string
		wantSpan   time.Duration
		wantBucket int
	}{
		{window: "", wantWindow: "today", wantSpan: 24 * time.Hour, wantBucket: 24},
		{window: "today", wantWindow: "today", wantSpan: 24 * time.Hour, wantBucket: 24},
		{window: "24h", wantWindow: "today", wantSpan: 24 * time.Hour, wantBucket: 24},
		{window: "nonsense", wantWindow: "today", wantSpan: 24 * time.Hour, wantBucket: 24},
		{window: "7d", wantWindow: "7d", wantSpan: 7 * 24 * time.Hour, wantBucket: 7},
		{window: "30d", wantWindow: "30d", wantSpan: 30 * 24 * time.Hour, wantBucket: 30},
		{window: "all", wantWindow: "all", wantBucket: 30},
	} {
		t.Run("window="+tc.window, func(t *testing.T) {
			path := "/api/usage/endpoints"
			if tc.window != "" {
				path += "?window=" + url.QueryEscape(tc.window)
			}
			payload := decodeUsageAPI(t, usageAPIGet(mux, path, viewerToken))
			if payload.Window != tc.wantWindow {
				t.Fatalf("window = %q, want %q", payload.Window, tc.wantWindow)
			}
			if len(payload.Timeline) != tc.wantBucket {
				t.Fatalf("timeline length = %d, want %d", len(payload.Timeline), tc.wantBucket)
			}
			if tc.window == "all" {
				if payload.Since != "" {
					t.Fatalf("all-time since = %q, want omitted", payload.Since)
				}
				return
			}
			since, err := time.Parse(time.RFC3339, payload.Since)
			if err != nil {
				t.Fatalf("since = %q is not RFC3339: %v", payload.Since, err)
			}
			until, err := time.Parse(time.RFC3339, payload.Until)
			if err != nil {
				t.Fatalf("until = %q is not RFC3339: %v", payload.Until, err)
			}
			if gotSpan := until.Sub(since); gotSpan < tc.wantSpan-10*time.Second || gotSpan > tc.wantSpan+10*time.Second {
				t.Fatalf("until - since = %s, want about %s", gotSpan, tc.wantSpan)
			}
		})
	}
}

func TestUsageAPIFiltersSortAndPagination(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	seedUsageAPIRows(t, st, outputDir, usageAPIMainRows(time.Now().UTC()))
	mux, viewerToken := usageAPITestMux(t, st)

	t.Run("filters echo trimmed values and filter rows", func(t *testing.T) {
		query := url.Values{}
		query.Set("window", "24h")
		query.Set("model", "  GPT  ")
		query.Set("provider", "  openai  ")
		query.Set("endpoint", "  chat  ")
		payload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?"+query.Encode(), viewerToken))
		wantFilters := usageAPIFilters{Model: "GPT", Provider: "openai", Endpoint: "chat"}
		if payload.Filters != wantFilters {
			t.Fatalf("filters = %+v, want trimmed %+v", payload.Filters, wantFilters)
		}
		// chat rows: openai/gpt-4o, openai/gpt-4o (500), OpenAI/GPT-4o.
		if payload.Summary.RequestCount != 3 || payload.Summary.SuccessRequest != 2 || payload.Summary.TotalTokens != 180 {
			t.Fatalf("filtered summary = %+v, want 3 requests / 2 success / 180 tokens", payload.Summary)
		}
		if payload.Total != 1 || len(payload.Items) != 1 || payload.Items[0].Label != "/v1/chat/completions" {
			t.Fatalf("filtered items = %+v", payload.Items)
		}
	})

	t.Run("model filter is case-insensitive substring", func(t *testing.T) {
		payload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/models?window=24h&model=claude", viewerToken))
		if payload.Summary.RequestCount != 2 || len(payload.Items) != 1 || payload.Items[0].Label != "claude-3" {
			t.Fatalf("model-filtered payload = %+v", payload)
		}
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/models?window=24h&model=GPT", viewerToken))
		if payload.Summary.RequestCount != 4 || len(payload.Items) != 1 || payload.Items[0].Label != "gpt-4o" {
			t.Fatalf("model-filtered payload = %+v", payload)
		}
	})

	t.Run("provider filter is case-insensitive exact", func(t *testing.T) {
		payload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/providers?window=24h&provider=OPENAI", viewerToken))
		// Both raw "openai" and "OpenAI" rows match.
		if payload.Summary.RequestCount != 4 {
			t.Fatalf("provider=OPENAI requests = %d, want 4", payload.Summary.RequestCount)
		}
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/providers?window=24h&provider=open", viewerToken))
		if payload.Summary.RequestCount != 0 || len(payload.Items) != 0 {
			t.Fatalf("provider=open must not substring-match: %+v", payload.Summary)
		}
	})

	t.Run("sorts and unknown fallback", func(t *testing.T) {
		cases := []struct {
			sort string
			want []string
		}{
			{sort: "", want: []string{"/v1/chat/completions", "/v1/messages", "/v1/responses"}},
			{sort: "requests", want: []string{"/v1/chat/completions", "/v1/messages", "/v1/responses"}},
			{sort: "tokens", want: []string{"/v1/responses", "/v1/messages", "/v1/chat/completions"}},
			{sort: "failures", want: []string{"/v1/chat/completions", "/v1/messages", "/v1/responses"}},
			{sort: "latency", want: []string{"/v1/messages", "/v1/responses", "/v1/chat/completions"}},
			{sort: "what", want: []string{"/v1/chat/completions", "/v1/messages", "/v1/responses"}},
		}
		for _, tc := range cases {
			path := "/api/usage/endpoints?window=24h"
			if tc.sort != "" {
				path += "&sort=" + url.QueryEscape(tc.sort)
			}
			payload := decodeUsageAPI(t, usageAPIGet(mux, path, viewerToken))
			got := make([]string, 0, len(payload.Items))
			for _, item := range payload.Items {
				got = append(got, item.Label)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("sort=%q order = %v, want %v", tc.sort, got, tc.want)
			}
		}
	})

	t.Run("pagination aliases and clamps", func(t *testing.T) {
		payload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&page=1&page_size=2", viewerToken))
		if payload.Page != 1 || payload.PageSize != 2 || payload.Total != 3 || payload.TotalPages != 2 || !payload.HasMore {
			t.Fatalf("page 1/size 2 metadata = %+v", payload)
		}
		if len(payload.Items) != 2 || payload.Items[0].Label != "/v1/chat/completions" || payload.Items[1].Label != "/v1/messages" {
			t.Fatalf("page 1 items = %+v", payload.Items)
		}
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&page=2&page_size=2", viewerToken))
		if payload.Page != 2 || payload.HasMore || len(payload.Items) != 1 || payload.Items[0].Label != "/v1/responses" {
			t.Fatalf("page 2 = %+v", payload)
		}
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&page=0&page_size=2", viewerToken))
		if payload.Page != 1 {
			t.Fatalf("page=0 normalized to %d, want 1", payload.Page)
		}
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&page=abc&page_size=0", viewerToken))
		if payload.Page != 1 || payload.PageSize != 50 {
			t.Fatalf("bad pagination = page %d size %d, want 1/50", payload.Page, payload.PageSize)
		}
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&page_size=9999", viewerToken))
		if payload.PageSize != 200 {
			t.Fatalf("page_size=9999 -> %d, want 200", payload.PageSize)
		}
		// limit is an alias only when page_size is absent.
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&limit=2", viewerToken))
		if payload.PageSize != 2 || len(payload.Items) != 2 {
			t.Fatalf("limit alias = size %d items %d, want 2/2", payload.PageSize, len(payload.Items))
		}
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&page_size=2&limit=1", viewerToken))
		if payload.PageSize != 2 {
			t.Fatalf("page_size must win over limit: got %d, want 2", payload.PageSize)
		}
		// A page past the last page is an empty non-nil list.
		payload = decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&page=4&page_size=1", viewerToken))
		if payload.Page != 4 || payload.TotalPages != 3 || payload.HasMore || payload.Items == nil || len(payload.Items) != 0 {
			t.Fatalf("out-of-range page = %+v", payload)
		}
	})
}

func TestUsageAPICrossChecksOverviewAndTraces(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()
	rows := usageAPIMainRows(now)
	// The cross-check subset for /api/traces: all 2xx rows carry a positive
	// TTFT and zero or positive tokens, and the 500 row carries no tokens/ttft,
	// so the shared counters and average TTFT are equal on this normal subset.
	rows = append(rows,
		usageAPISeedRow{name: "xcheck-1", at: now.Add(-12 * time.Minute), endpoint: "/v1/xcheck", provider: "openai", model: "gpt-4o", status: 200, tokens: 40, ttftMs: 100, durationMs: 500, exchangeKind: "entry"},
		usageAPISeedRow{name: "xcheck-2", at: now.Add(-11 * time.Minute), endpoint: "/v1/xcheck", provider: "openai", model: "gpt-4o", status: 200, tokens: 60, ttftMs: 200, durationMs: 800, exchangeKind: "entry"},
		usageAPISeedRow{name: "xcheck-3", at: now.Add(-10 * time.Minute), endpoint: "/v1/xcheck", provider: "openai", model: "gpt-4o", status: 500, errorText: "upstream", exchangeKind: "entry"},
		// Known legacy difference: /api/traces Stats counts 2xx regardless of
		// error_text and sums tokens over 2xx only; endpoint usage follows the
		// Overview definitions (2xx AND empty error_text; tokens over all rows).
		usageAPISeedRow{name: "legacy-1", at: now.Add(-10 * time.Minute), endpoint: "/v1/legacy-diff", provider: "openai", model: "gpt-4o", status: 200, errorText: "late error", tokens: 40, ttftMs: 100, durationMs: 500, exchangeKind: "entry"},
		usageAPISeedRow{name: "legacy-2", at: now.Add(-9 * time.Minute), endpoint: "/v1/legacy-diff", provider: "openai", model: "gpt-4o", status: 500, tokens: 60, ttftMs: 100, durationMs: 500, exchangeKind: "entry"},
	)
	seedUsageAPIRows(t, st, outputDir, rows)
	mux, viewerToken := usageAPITestMux(t, st)

	t.Run("summary matches overview for the same window", func(t *testing.T) {
		usagePayload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=30d", viewerToken))
		var overviewPayload overviewResponse
		rr := usageAPIGet(mux, "/api/overview?window=30d&sections=traffic", viewerToken)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET overview = %d; body=%s", rr.Code, rr.Body.String())
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &overviewPayload); err != nil {
			t.Fatalf("decode overview: %v", err)
		}
		u, o := usagePayload.Summary, overviewPayload.Summary
		if u.RequestCount != o.RequestCount || u.SuccessRequest != o.SuccessRequest || u.FailedRequest != o.FailedRequest || u.TotalTokens != o.TotalTokens {
			t.Fatalf("usage counts = %d/%d/%d/%d, overview = %d/%d/%d/%d", u.RequestCount, u.SuccessRequest, u.FailedRequest, u.TotalTokens, o.RequestCount, o.SuccessRequest, o.FailedRequest, o.TotalTokens)
		}
		assertUsageNear(t, "usage/overview success_rate", u.SuccessRate, o.SuccessRate, 1e-9)
		if u.AvgTTFTMs != o.AvgTTFTMs || u.AvgDurationMs != o.AvgDurationMs || u.P95TTFTMs != o.P95TTFTMs || u.P95DurationMs != o.P95DurationMs {
			t.Fatalf("usage latency = %+v, overview = %+v", u, o)
		}
		if u.CurrentRPM != o.CurrentRPM || u.CurrentTPM != o.CurrentTPM || u.PeakRPM != o.PeakRPM || u.PeakTPM != o.PeakTPM {
			t.Fatalf("usage rates = %d/%d peak %d/%d, overview = %d/%d peak %d/%d", u.CurrentRPM, u.CurrentTPM, u.PeakRPM, u.PeakTPM, o.CurrentRPM, o.CurrentTPM, o.PeakRPM, o.PeakTPM)
		}
		// Average rates divide by the same 30d span, sampled at slightly
		// different instants; compare with a tolerance.
		assertUsageNear(t, "usage/overview avg_rpm", u.AvgRPM, o.AvgRPM, 1e-6)
		assertUsageNear(t, "usage/overview avg_tpm", u.AvgTPM, o.AvgTPM, 1e-6)
		if (u.RatesSampledAt == "") != (o.RatesSampledAt.IsZero()) {
			t.Fatalf("rates_sampled_at presence differs: usage=%q overview=%v", u.RatesSampledAt, o.RatesSampledAt)
		}
		// Both timelines use the same 30x24h grid anchored at now; their
		// totals agree with the shared summary.
		if len(usagePayload.Timeline) != 30 || len(overviewPayload.Timeline) != 30 {
			t.Fatalf("timeline lengths = usage %d / overview %d, want 30/30", len(usagePayload.Timeline), len(overviewPayload.Timeline))
		}
		usageTimelineRequests, usageTimelineTokens := 0, 0
		for _, bucket := range usagePayload.Timeline {
			usageTimelineRequests += bucket.RequestCount
			usageTimelineTokens += bucket.TotalTokens
		}
		overviewTimelineRequests, overviewTimelineTokens := 0, 0
		for _, bucket := range overviewPayload.Timeline {
			overviewTimelineRequests += bucket.RequestCount
			overviewTimelineTokens += bucket.TotalTokens
		}
		if usageTimelineRequests != u.RequestCount || overviewTimelineRequests != o.RequestCount || usageTimelineTokens != u.TotalTokens || overviewTimelineTokens != o.TotalTokens {
			t.Fatalf("timeline totals disagree: usage %d/%d overview %d/%d summary %d/%d", usageTimelineRequests, usageTimelineTokens, overviewTimelineRequests, overviewTimelineTokens, u.RequestCount, u.TotalTokens)
		}
	})

	t.Run("normal subset matches /api/traces stats", func(t *testing.T) {
		usagePayload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&endpoint=/v1/xcheck", viewerToken))
		var listPayload listResponse
		rr := usageAPIGet(mux, "/api/traces?window=24h&endpoint=/v1/xcheck&limit=10", viewerToken)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET traces = %d; body=%s", rr.Code, rr.Body.String())
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &listPayload); err != nil {
			t.Fatalf("decode traces: %v", err)
		}
		u, s := usagePayload.Summary, listPayload.Stats
		if u.RequestCount != s.TotalRequest || u.SuccessRequest != s.SuccessRequest || u.FailedRequest != s.FailedRequest || u.TotalTokens != s.TotalTokens {
			t.Fatalf("usage = %d/%d/%d/%d tokens, traces stats = %d/%d/%d/%d", u.RequestCount, u.SuccessRequest, u.FailedRequest, u.TotalTokens, s.TotalRequest, s.SuccessRequest, s.FailedRequest, s.TotalTokens)
		}
		assertUsageNear(t, "usage/traces success_rate", u.SuccessRate, s.SuccessRate, 1e-9)
		if u.AvgTTFTMs != s.AvgTTFT {
			t.Fatalf("usage avg ttft = %d, traces stats avg ttft = %d", u.AvgTTFTMs, s.AvgTTFT)
		}
	})

	t.Run("legacy /api/traces stats differences stay confined to that endpoint", func(t *testing.T) {
		usagePayload := decodeUsageAPI(t, usageAPIGet(mux, "/api/usage/endpoints?window=24h&endpoint=/v1/legacy-diff", viewerToken))
		var listPayload listResponse
		rr := usageAPIGet(mux, "/api/traces?window=24h&endpoint=/v1/legacy-diff&limit=10", viewerToken)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET traces = %d; body=%s", rr.Code, rr.Body.String())
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &listPayload); err != nil {
			t.Fatalf("decode traces: %v", err)
		}
		u, s := usagePayload.Summary, listPayload.Stats
		// Shared: total requests and the positive-sample average TTFT.
		if u.RequestCount != s.TotalRequest || u.RequestCount != 2 {
			t.Fatalf("total requests usage/traces = %d/%d, want 2/2", u.RequestCount, s.TotalRequest)
		}
		if u.AvgTTFTMs != s.AvgTTFT {
			t.Fatalf("avg ttft usage/traces = %d/%d, want equal on positive samples", u.AvgTTFTMs, s.AvgTTFT)
		}
		// Intentionally different definitions:
		if u.SuccessRequest != 0 || s.SuccessRequest != 1 {
			t.Fatalf("success usage/traces = %d/%d, want 0/1 (usage requires empty error_text; Stats counts 2xx)", u.SuccessRequest, s.SuccessRequest)
		}
		if u.FailedRequest != 2 || s.FailedRequest != 1 {
			t.Fatalf("failed usage/traces = %d/%d, want 2/1", u.FailedRequest, s.FailedRequest)
		}
		if u.TotalTokens != 100 || s.TotalTokens != 40 {
			t.Fatalf("tokens usage/traces = %d/%d, want 100/40 (usage sums all rows; Stats sums 2xx only)", u.TotalTokens, s.TotalTokens)
		}
		if s.SuccessRate != 50 {
			t.Fatalf("traces success_rate = %v, want 50 (1 of 2 rows is 2xx)", s.SuccessRate)
		}
	})
}
