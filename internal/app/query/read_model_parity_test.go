package query_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TestListReadModelsMatchMonitorHandlers is the parity gate for P-16a: every
// list read model is compared structurally against the live Monitor handler's
// JSON for the same store and request. Only wall-clock timestamps the handlers
// stamp on every response are normalized.
func TestListReadModelsMatchMonitorHandlers(t *testing.T) {
	st := seedListParityStore(t)
	loc := time.UTC
	mux := newParityMonitorMux(t, st, loc)
	ctx := context.Background()

	t.Run("sessions", func(t *testing.T) {
		const rawQuery = "window=all&page=1&page_size=10"
		handlerBody := parityGet(t, mux, "/api/sessions?"+rawQuery)
		values, _ := url.ParseQuery(rawQuery)
		filter := query.ParseSessionListFilter(values, loc)
		model, err := query.LoadSessionListLegacy(ctx, st, 1, 10, filter)
		if err != nil {
			t.Fatalf("LoadSessionListLegacy() error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)

		var payload struct {
			Items []struct {
				Project *struct {
					Root string `json:"root"`
				} `json:"project"`
			} `json:"items"`
		}
		if err := json.Unmarshal(handlerBody, &payload); err != nil {
			t.Fatalf("decode session list: %v", err)
		}
		sawProject := false
		for _, item := range payload.Items {
			if item.Project != nil && item.Project.Root == "/repo/alpha" {
				sawProject = true
			}
		}
		if !sawProject {
			t.Fatalf("session parity fixture did not exercise the project facet: %s", handlerBody)
		}
	})

	t.Run("sessions project filter", func(t *testing.T) {
		const rawQuery = "window=all&page=1&page_size=10&project=%2Frepo%2Falpha"
		handlerBody := parityGet(t, mux, "/api/sessions?"+rawQuery)
		values, _ := url.ParseQuery(rawQuery)
		filter := query.ParseSessionListFilter(values, loc)
		model, err := query.LoadSessionListLegacy(ctx, st, 1, 10, filter)
		if err != nil {
			t.Fatalf("LoadSessionListLegacy(project) error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)
	})

	t.Run("sessions multi-value filter", func(t *testing.T) {
		const rawQuery = "window=all&page=1&page_size=10&model=gpt-4o,claude-3-5-sonnet&channel=alpha,beta&provider=openai,anthropic"
		handlerBody := parityGet(t, mux, "/api/sessions?"+rawQuery)
		values, _ := url.ParseQuery(rawQuery)
		filter := query.ParseSessionListFilter(values, loc)
		model, err := query.LoadSessionListLegacy(ctx, st, 1, 10, filter)
		if err != nil {
			t.Fatalf("LoadSessionListLegacy(multi) error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)
	})

	t.Run("traces", func(t *testing.T) {
		const rawQuery = "window=all&page_size=10"
		handlerBody := parityGet(t, mux, "/api/traces?"+rawQuery)
		values, _ := url.ParseQuery(rawQuery)
		filter := query.ParseListFilter(values, loc)
		model, err := query.LoadTraceListLegacy(ctx, st, 1, 10, filter, "")
		if err != nil {
			t.Fatalf("LoadTraceListLegacy() error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)

		var payload struct {
			Items []struct {
				UpstreamCallCount int    `json:"upstream_call_count"`
				RequestPreview    string `json:"request_preview"`
				Audit             *struct {
					PII int `json:"pii"`
				} `json:"audit"`
			} `json:"items"`
		}
		if err := json.Unmarshal(handlerBody, &payload); err != nil {
			t.Fatalf("decode trace list: %v", err)
		}
		var sawChildCount, sawPreview, sawAudit bool
		for _, item := range payload.Items {
			if item.UpstreamCallCount == 1 {
				sawChildCount = true
			}
			if item.RequestPreview == "Hello parity world" {
				sawPreview = true
			}
			if item.Audit != nil && item.Audit.PII == 1 {
				sawAudit = true
			}
		}
		if !sawChildCount || !sawPreview || !sawAudit {
			t.Fatalf("trace parity fixture coverage missing (child=%v preview=%v audit=%v): %s", sawChildCount, sawPreview, sawAudit, handlerBody)
		}
	})

	t.Run("traces multi-value filter", func(t *testing.T) {
		const rawQuery = "window=all&page_size=10&model=gpt-4o,claude-3-5-sonnet&channel=alpha,beta&provider=openai,anthropic"
		handlerBody := parityGet(t, mux, "/api/traces?"+rawQuery)
		values, _ := url.ParseQuery(rawQuery)
		filter := query.ParseListFilter(values, loc)
		model, err := query.LoadTraceListLegacy(ctx, st, 1, 10, filter, "")
		if err != nil {
			t.Fatalf("LoadTraceListLegacy(multi) error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)
	})

	t.Run("traces keyset pages", func(t *testing.T) {
		filter := query.ParseListFilter(nil, loc)
		filter.Since = time.Time{}
		cursor := ""
		seen := 0
		for page := 0; page < 5; page++ {
			path := "/api/traces?window=all&page_size=1"
			if cursor != "" {
				path += "&cursor=" + url.QueryEscape(cursor)
			}
			handlerBody := parityGet(t, mux, path)
			var payload struct {
				NextCursor string `json:"next_cursor"`
			}
			if err := json.Unmarshal(handlerBody, &payload); err != nil {
				t.Fatalf("decode handler next_cursor: %v", err)
			}
			if page == 0 && payload.NextCursor == "" {
				t.Fatalf("keyset parity fixture did not produce a next_cursor: %s", handlerBody)
			}
			model, err := query.LoadTraceListLegacy(ctx, st, 1, 1, filter, cursor)
			if err != nil {
				t.Fatalf("LoadTraceListLegacy(cursor=%q) error = %v", cursor, err)
			}
			assertParityJSON(t, handlerBody, model)
			seen++
			if payload.NextCursor == "" {
				return
			}
			cursor = payload.NextCursor
		}
		t.Fatalf("keyset pagination did not terminate after %d pages", seen)
	})

	t.Run("channels", func(t *testing.T) {
		handlerBody := parityGet(t, mux, "/api/channels?window=all")
		model, err := query.LoadChannelListLegacy(ctx, st, "all", true, loc)
		if err != nil {
			t.Fatalf("LoadChannelListLegacy() error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)
	})

	t.Run("channels without usage", func(t *testing.T) {
		handlerBody := parityGet(t, mux, "/api/channels?window=all&include_usage=0")
		model, err := query.LoadChannelListLegacy(ctx, st, "all", false, loc)
		if err != nil {
			t.Fatalf("LoadChannelListLegacy(no usage) error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)

		var payload struct {
			Items []struct {
				Summary struct {
					RequestCount int `json:"request_count"`
					TotalTokens  int `json:"total_tokens"`
				} `json:"summary"`
				Trends     []any `json:"trends"`
				ModelCount int   `json:"model_count"`
			} `json:"items"`
		}
		if err := json.Unmarshal(handlerBody, &payload); err != nil {
			t.Fatalf("decode channel list without usage: %v", err)
		}
		if len(payload.Items) == 0 {
			t.Fatal("channel list without usage returned no items")
		}
		for _, item := range payload.Items {
			if item.Summary.RequestCount != 0 || item.Summary.TotalTokens != 0 || len(item.Trends) != 0 {
				t.Fatalf("channel without usage carried usage aggregates: %+v", item)
			}
			if item.ModelCount == 0 {
				t.Fatalf("channel without usage dropped config counts: %+v", item)
			}
		}
	})

	t.Run("models", func(t *testing.T) {
		handlerBody := parityGet(t, mux, "/api/models?window=all")
		model, err := query.LoadModelListLegacy(ctx, st, "all", "", loc)
		if err != nil {
			t.Fatalf("LoadModelListLegacy() error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)
	})

	t.Run("models query filter", func(t *testing.T) {
		handlerBody := parityGet(t, mux, "/api/models?window=all&q=gpt")
		model, err := query.LoadModelListLegacy(ctx, st, "all", "gpt", loc)
		if err != nil {
			t.Fatalf("LoadModelListLegacy() error = %v", err)
		}
		assertParityJSON(t, handlerBody, model)
	})
}

func TestEmptyListReadModelsMatchMonitorHandlers(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	loc := time.UTC
	mux := newParityMonitorMux(t, st, loc)
	ctx := context.Background()
	filter := query.ParseListFilter(nil, loc)

	sessionHandler := parityGet(t, mux, "/api/sessions?window=all")
	sessionModel, err := query.LoadSessionListLegacy(ctx, st, 1, 50, filter)
	if err != nil {
		t.Fatalf("LoadSessionListLegacy(empty) error = %v", err)
	}
	assertParityJSON(t, sessionHandler, sessionModel)

	traceHandler := parityGet(t, mux, "/api/traces?window=all")
	traceModel, err := query.LoadTraceListLegacy(ctx, st, 1, 50, filter, "")
	if err != nil {
		t.Fatalf("LoadTraceListLegacy(empty) error = %v", err)
	}
	assertParityJSON(t, traceHandler, traceModel)

	channelHandler := parityGet(t, mux, "/api/channels?window=all")
	channelModel, err := query.LoadChannelListLegacy(ctx, st, "all", true, loc)
	if err != nil {
		t.Fatalf("LoadChannelListLegacy(empty) error = %v", err)
	}
	assertParityJSON(t, channelHandler, channelModel)

	modelHandler := parityGet(t, mux, "/api/models?window=all")
	modelList, err := query.LoadModelListLegacy(ctx, st, "all", "", loc)
	if err != nil {
		t.Fatalf("LoadModelListLegacy(empty) error = %v", err)
	}
	assertParityJSON(t, modelHandler, modelList)
}

// TestTransportListRoutesMatchLegacyFallback is the P-16b gate: the mounted
// transport route (the default) and the ?legacy=1 fallback must answer the
// same JSON for every list, filter, keyset page and paging error.
func TestTransportListRoutesMatchLegacyFallback(t *testing.T) {
	st := seedListParityStore(t)
	mux := newParityMonitorMux(t, st, time.UTC)

	cases := []struct{ name, path string }{
		{"sessions", "/api/sessions?window=all&page=1&page_size=10"},
		{"sessions project filter", "/api/sessions?window=all&page=1&page_size=10&project=%2Frepo%2Falpha"},
		{"traces", "/api/traces?window=all&page_size=10"},
		{"traces filter", "/api/traces?window=all&page_size=10&model=gpt-4o&status=200"},
		{"traces multi filter", "/api/traces?window=all&page_size=10&model=gpt-4o,claude-3-5-sonnet&channel=alpha,beta&provider=openai,anthropic"},
		{"sessions multi filter", "/api/sessions?window=all&page=1&page_size=10&model=gpt-4o,claude-3-5-sonnet&channel=alpha,beta&provider=openai,anthropic"},
		{"channels", "/api/channels?window=all"},
		{"channels without usage", "/api/channels?window=all&include_usage=0"},
		{"models", "/api/models?window=all"},
		{"models query filter", "/api/models?window=all&q=gpt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			transportStatus, transportBody := parityRequest(t, mux, http.MethodGet, tc.path)
			legacyStatus, legacyBody := parityRequest(t, mux, http.MethodGet, legacyListPath(t, tc.path))
			if transportStatus != http.StatusOK || legacyStatus != http.StatusOK {
				t.Fatalf("statuses = transport %d, legacy %d, want 200/200\nlegacy: %s", transportStatus, legacyStatus, legacyBody)
			}
			assertJSONBodiesEquivalent(t, transportBody, legacyBody)
		})
	}

	t.Run("traces keyset pages", func(t *testing.T) {
		cursor := ""
		seen := 0
		for page := 0; page < 5; page++ {
			path := "/api/traces?window=all&page_size=1"
			if cursor != "" {
				path += "&cursor=" + url.QueryEscape(cursor)
			}
			transportStatus, transportBody := parityRequest(t, mux, http.MethodGet, path)
			legacyStatus, legacyBody := parityRequest(t, mux, http.MethodGet, legacyListPath(t, path))
			if transportStatus != http.StatusOK || legacyStatus != http.StatusOK {
				t.Fatalf("page %d statuses = transport %d, legacy %d, want 200/200", page, transportStatus, legacyStatus)
			}
			assertJSONBodiesEquivalent(t, transportBody, legacyBody)
			if page == 0 && parseNextCursor(t, transportBody) == "" {
				t.Fatalf("keyset fixture did not produce a next_cursor: %s", transportBody)
			}
			seen++
			cursor = parseNextCursor(t, transportBody)
			if cursor == "" {
				return
			}
		}
		t.Fatalf("keyset pagination did not terminate after %d pages", seen)
	})

	t.Run("traces invalid cursor", func(t *testing.T) {
		path := "/api/traces?window=all&page_size=10&cursor=" + url.QueryEscape("not-a-cursor")
		transportStatus, transportBody := parityRequest(t, mux, http.MethodGet, path)
		legacyStatus, legacyBody := parityRequest(t, mux, http.MethodGet, legacyListPath(t, path))
		if transportStatus != http.StatusBadRequest || legacyStatus != http.StatusBadRequest {
			t.Fatalf("invalid cursor statuses = transport %d, legacy %d, want 400/400", transportStatus, legacyStatus)
		}
		assertJSONBodiesEquivalent(t, transportBody, legacyBody)
	})

	t.Run("traces cursor and page conflict", func(t *testing.T) {
		_, firstBody := parityRequest(t, mux, http.MethodGet, "/api/traces?window=all&page_size=1")
		cursor := parseNextCursor(t, firstBody)
		if cursor == "" {
			t.Fatalf("keyset fixture did not produce a cursor: %s", firstBody)
		}
		path := "/api/traces?window=all&page=2&page_size=1&cursor=" + url.QueryEscape(cursor)
		transportStatus, transportBody := parityRequest(t, mux, http.MethodGet, path)
		legacyStatus, legacyBody := parityRequest(t, mux, http.MethodGet, legacyListPath(t, path))
		if transportStatus != http.StatusBadRequest || legacyStatus != http.StatusBadRequest {
			t.Fatalf("cursor+page statuses = transport %d, legacy %d, want 400/400", transportStatus, legacyStatus)
		}
		assertJSONBodiesEquivalent(t, transportBody, legacyBody)
	})
}

// TestTransportListRoutesMatchLegacyOnEmptyStore covers the four lists with no
// rows so the empty-items encoding cannot drift between the two paths.
func TestTransportListRoutesMatchLegacyOnEmptyStore(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mux := newParityMonitorMux(t, st, time.UTC)

	for _, path := range []string{
		"/api/sessions?window=all",
		"/api/traces?window=all",
		"/api/channels?window=all",
		"/api/models?window=all",
	} {
		transportStatus, transportBody := parityRequest(t, mux, http.MethodGet, path)
		legacyStatus, legacyBody := parityRequest(t, mux, http.MethodGet, legacyListPath(t, path))
		if transportStatus != http.StatusOK || legacyStatus != http.StatusOK {
			t.Fatalf("GET %s statuses = transport %d, legacy %d, want 200/200", path, transportStatus, legacyStatus)
		}
		assertJSONBodiesEquivalent(t, transportBody, legacyBody)
	}
}

// TestTransportListRoutesMatchLegacyOnDatabaseError pins the 500 body for a
// failing store: the transport must keep the Monitor's stage prefixes
// ("query error: ...", "stats error: ...", ...) instead of adding or dropping
// one of its own.
func TestTransportListRoutesMatchLegacyOnDatabaseError(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	mux := newParityMonitorMux(t, st, time.UTC)

	for _, path := range []string{
		"/api/sessions?window=all",
		"/api/traces?window=all",
		"/api/channels?window=all",
		"/api/models?window=all",
	} {
		transportStatus, transportBody := parityRequest(t, mux, http.MethodGet, path)
		legacyStatus, legacyBody := parityRequest(t, mux, http.MethodGet, legacyListPath(t, path))
		if transportStatus != http.StatusInternalServerError || legacyStatus != http.StatusInternalServerError {
			t.Fatalf("GET %s statuses = transport %d, legacy %d, want 500/500", path, transportStatus, legacyStatus)
		}
		assertJSONBodiesEquivalent(t, transportBody, legacyBody)
	}
}

func parityRequest(t *testing.T, mux *http.ServeMux, method, path string) (int, []byte) {
	t.Helper()
	request := httptest.NewRequest(method, path, nil)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.Bytes()
}

func legacyListPath(t *testing.T, path string) string {
	t.Helper()
	parsed, err := url.Parse(path)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	values := parsed.Query()
	values.Set("legacy", "1")
	parsed.RawQuery = values.Encode()
	return parsed.String()
}

func parseNextCursor(t *testing.T, body []byte) string {
	t.Helper()
	var payload struct {
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode next_cursor: %v (body: %s)", err, body)
	}
	return payload.NextCursor
}

func assertJSONBodiesEquivalent(t *testing.T, left, right []byte) {
	t.Helper()
	var leftValue, rightValue any
	if err := json.Unmarshal(left, &leftValue); err != nil {
		t.Fatalf("decode left JSON: %v (body: %s)", err, left)
	}
	if err := json.Unmarshal(right, &rightValue); err != nil {
		t.Fatalf("decode right JSON: %v (body: %s)", err, right)
	}
	normalizeVolatileListTimes(leftValue)
	normalizeVolatileListTimes(rightValue)
	if !reflect.DeepEqual(leftValue, rightValue) {
		t.Fatalf("JSON differs\nleft:  %s\nright: %s", left, right)
	}
}

func TestLoadTraceListLegacyPagingErrors(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	filter := query.ParseListFilter(nil, time.UTC)

	cursor := store.EncodeCursor(store.TraceCursor{
		RecordedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		TraceID:    "trace-parity-1",
	})
	if _, err := query.LoadTraceListLegacy(context.Background(), st, 2, 10, filter, cursor); !errors.Is(err, query.ErrCursorOffsetConflict) {
		t.Fatalf("cursor + page>1 error = %v, want ErrCursorOffsetConflict", err)
	}
	if _, err := query.LoadTraceListLegacy(context.Background(), st, 1, 10, filter, "not-a-cursor"); err == nil {
		t.Fatal("invalid cursor was accepted")
	}
}

func newParityMonitorMux(t *testing.T, st *store.Store, loc *time.Location) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	monitor.RegisterRoutes(mux, st, monitor.RouteOptions{
		MonitorAuthVerifier: auth.AllowAnonymousForTest(),
		Location:            loc,
	})
	return mux
}

func parityGet(t *testing.T, mux *http.ServeMux, path string) []byte {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200 (body: %s)", path, recorder.Code, recorder.Body.String())
	}
	return recorder.Body.Bytes()
}

func assertParityJSON(t *testing.T, handlerBody []byte, modelResponse any) {
	t.Helper()
	var handlerValue any
	if err := json.Unmarshal(handlerBody, &handlerValue); err != nil {
		t.Fatalf("decode handler JSON: %v (body: %s)", err, handlerBody)
	}
	modelBody, err := json.Marshal(modelResponse)
	if err != nil {
		t.Fatalf("marshal read model: %v", err)
	}
	var modelValue any
	if err := json.Unmarshal(modelBody, &modelValue); err != nil {
		t.Fatalf("decode read model JSON: %v", err)
	}
	normalizeVolatileListTimes(handlerValue)
	normalizeVolatileListTimes(modelValue)
	if !reflect.DeepEqual(handlerValue, modelValue) {
		t.Fatalf("read model JSON differs from handler JSON\nhandler: %s\nmodel:   %s", handlerBody, modelBody)
	}
}

func normalizeVolatileListTimes(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if key == "refreshed_at" || key == "rates_sampled_at" {
				typed[key] = "<volatile>"
				continue
			}
			normalizeVolatileListTimes(child)
		}
	case []any:
		for _, child := range typed {
			normalizeVolatileListTimes(child)
		}
	}
}

func seedListParityStore(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	anchor := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	channels := []store.ChannelConfigRecord{
		{
			ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1",
			ProviderPreset: "openai", APIType: "chat_completions",
			ProtocolFamily:   "openai_compatible",
			CapabilitiesJSON: `{"chat_completions":true,"endpoints":{"chat_completions":"https://alpha.invalid/chat"}}`,
			HeadersJSON:      `{"Authorization":"Bearer secret","X-Test":"ok"}`,
			ProxyJSON:        `{"enabled":true,"http_proxy":"http://user:pass@proxy.invalid:8080"}`,
			Enabled:          true, Priority: 10, Weight: 1.5, CapacityHint: 2,
			ModelDiscovery: "manual", CreatedAt: anchor, UpdatedAt: anchor,
			LastProbeAt: anchor.Add(time.Minute), LastProbeStatus: "success",
		},
		{
			ID: "beta", Name: "Beta", BaseURL: "https://beta.invalid/v1",
			ProviderPreset: "openrouter", APIType: "chat_completions",
			ProtocolFamily: "openai_compatible", HeadersJSON: "{}",
			Enabled: false, CreatedAt: anchor, UpdatedAt: anchor,
		},
	}
	for _, channel := range channels {
		if _, err := st.UpsertChannelConfig(channel); err != nil {
			t.Fatalf("UpsertChannelConfig(%s): %v", channel.ID, err)
		}
	}
	if _, err := st.UpsertChannelModels("alpha", []store.ChannelModelRecord{
		{Model: "gpt-4o", DisplayName: "GPT-4o", Source: "manual", Enabled: true},
		{Model: "gpt-4o-mini", DisplayName: "GPT-4o mini", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(alpha): %v", err)
	}
	if _, err := st.UpsertChannelModels("beta", []store.ChannelModelRecord{
		{Model: "claude-3-5-sonnet", DisplayName: "Claude 3.5 Sonnet", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(beta): %v", err)
	}
	if err := st.SaveAppSettingJSON(context.Background(), "plugins.channels", map[string]any{"enabled": []string{"openai"}}); err != nil {
		t.Fatalf("SaveAppSettingJSON(plugins.channels): %v", err)
	}

	requestBody := `{"model":"gpt-4o","messages":[{"role":"system","content":"sys"},{"role":"user","content":"Hello   parity\nworld"}]}`
	responseBody := `{"id":"chatcmpl-parity","choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

	parentID := writeListParityTrace(t, st, dir, "req-parity-parent", "session-parity-1", anchor, requestBody, responseBody, func(header *recordfile.RecordHeader) {
		header.Meta.SelectedUpstreamID = "alpha"
		header.Meta.SelectedUpstreamProviderPreset = "openai"
		header.Meta.ExchangeID = "exchange-parity-parent"
	})
	writeListParityTrace(t, st, dir, "req-parity-child", "session-parity-1", anchor.Add(time.Second), requestBody, responseBody, func(header *recordfile.RecordHeader) {
		header.Meta.SelectedUpstreamID = "alpha"
		header.Meta.SelectedUpstreamProviderPreset = "openai"
		header.Meta.ExchangeID = "exchange-parity-child"
		header.Meta.ParentExchangeID = "exchange-parity-parent"
		header.Meta.ExchangeKind = "model"
		header.Meta.ExchangeRole = "model"
		header.Meta.SequenceIndex = 1
	})
	writeListParityTrace(t, st, dir, "req-parity-claude", "session-parity-2", anchor.Add(2*time.Second), requestBody, responseBody, func(header *recordfile.RecordHeader) {
		header.Meta.Model = "claude-3-5-sonnet"
		header.Meta.SelectedUpstreamID = "beta"
		header.Meta.SelectedUpstreamProviderPreset = "openrouter"
		header.Meta.Provider = "anthropic"
	})

	if err := st.SaveFindings(parentID, []observe.Finding{{
		ID:          "finding-parity-1",
		TraceID:     parentID,
		Category:    "pii_leak",
		Severity:    observe.SeverityHigh,
		Confidence:  0.9,
		Title:       "Personal data",
		Description: "A PII-shaped value was found.",
	}}); err != nil {
		t.Fatalf("SaveFindings: %v", err)
	}
	if err := st.SaveTraceProject(parentID, "session-parity-1", &store.ProjectRecord{
		Root:    "/repo/alpha",
		RootKey: "/repo/alpha",
		Source:  "deepseek_harness",
	}); err != nil {
		t.Fatalf("SaveTraceProject: %v", err)
	}
	if err := st.RebuildSessionProject("session-parity-1"); err != nil {
		t.Fatalf("RebuildSessionProject: %v", err)
	}
	if err := st.RebuildSessionSummaries(); err != nil {
		t.Fatalf("RebuildSessionSummaries: %v", err)
	}
	return st
}

func writeListParityTrace(t *testing.T, st *store.Store, dir, requestID, sessionID string, recorded time.Time, requestBody, responseBody string, modify func(*recordfile.RecordHeader)) string {
	t.Helper()
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: alpha.invalid\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(responseBody))
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     requestID,
			Time:          recorded,
			Model:         "gpt-4o",
			Provider:      "openai",
			Operation:     "chat_completions",
			Endpoint:      "/v1/chat/completions",
			URL:           "http://proxy.local/v1/chat/completions",
			Method:        http.MethodPost,
			StatusCode:    http.StatusOK,
			DurationMs:    120,
			TTFTMs:        40,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(responseBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHeader)),
			ReqBodyLen:   int64(len(requestBody)),
			ResHeaderLen: int64(len(responseHeader)),
			ResBodyLen:   int64(len(responseBody)),
		},
		Usage: recordfile.UsageInfo{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5},
	}
	if modify != nil {
		modify(&header)
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude(%s): %v", requestID, err)
	}
	var payload bytes.Buffer
	payload.WriteString(requestHeader)
	payload.WriteString(requestBody)
	payload.WriteString("\n")
	payload.WriteString(responseHeader)
	payload.WriteString(responseBody)
	path := filepath.Join(dir, requestID+".http")
	if err := os.WriteFile(path, append(prelude, payload.Bytes()...), 0o600); err != nil {
		t.Fatalf("write cassette %s: %v", path, err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{
		SessionID:     sessionID,
		SessionSource: "header",
	})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(%s): %v", requestID, err)
	}
	return traceID
}
