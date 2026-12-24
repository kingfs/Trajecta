package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestModelSquareListsEnabledModelsWithEveryChannel(t *testing.T) {
	t.Parallel()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	probeAt := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, config := range []store.ChannelConfigRecord{
		{ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1", ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true},
		{ID: "beta", Name: "Beta", BaseURL: "https://beta.invalid/v1", ProviderPreset: "openrouter", APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true, LastProbeAt: probeAt},
		{ID: "off", Name: "Off", BaseURL: "https://off.invalid/v1", ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: false},
	} {
		if _, err := st.UpsertChannelConfig(config); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", config.ID, err)
		}
	}
	for channelID, models := range map[string][]store.ChannelModelRecord{
		"alpha": {
			{Model: "gpt-4o", DisplayName: "GPT-4o Alpha", Source: "manual", Enabled: true, UpstreamModel: "gpt-4o-2024-08-06", ContextWindow: intPtr(128000), MaxOutputTokens: intPtr(16384)},
			{Model: "qwen3-32b", DisplayName: "Qwen3 32B", Source: "manual", Enabled: false},
		},
		"beta": {
			{Model: "gpt-4o", DisplayName: "GPT-4o Beta", Source: "manual", Enabled: true},
			{Model: "claude-3-5-sonnet", DisplayName: "Claude 3.5 Sonnet", Source: "manual", Enabled: true},
			// Discovered by an older sync: the latest successful sync did not
			// return it, so the proxy never routes it even though the flag is on.
			{Model: "removed-model", DisplayName: "Removed Model", Source: "discovered", Enabled: true, LastProbeAt: probeAt.Add(-time.Hour)},
		},
		"off": {
			{Model: "gpt-4o", DisplayName: "GPT-4o Off", Source: "manual", Enabled: true},
		},
	} {
		if err := st.ReplaceChannelModels(channelID, models); err != nil {
			t.Fatalf("ReplaceChannelModels(%s) error = %v", channelID, err)
		}
	}

	enabled := getModelSquare(t, st, "/api/model-square")
	if enabled.Summary.Models != 2 || enabled.Summary.Available != 2 || enabled.Summary.Matched != 2 || enabled.Summary.Channels != 2 {
		t.Fatalf("enabled square summary = %+v", enabled.Summary)
	}
	if len(enabled.Items) != 2 {
		t.Fatalf("enabled square items = %+v", enabled.Items)
	}
	byModel := map[string]modelSquareItem{}
	for _, item := range enabled.Items {
		byModel[item.Model] = item
	}
	gpt := byModel["gpt-4o"]
	if !gpt.Available || gpt.ChannelCount != 3 || gpt.AvailableChannelCount != 2 {
		t.Fatalf("gpt-4o square item = %+v", gpt)
	}
	if len(gpt.Protocols) != 1 || gpt.Protocols[0] != "chat_completions" {
		t.Fatalf("gpt-4o protocols = %v", gpt.Protocols)
	}
	if gpt.Facts == nil || gpt.Facts.Provider == "" {
		t.Fatalf("gpt-4o facts = %+v", gpt.Facts)
	}
	// The display name comes from an available channel, never from the one
	// behind a disabled channel.
	if gpt.DisplayName != "GPT-4o Alpha" && gpt.DisplayName != "GPT-4o Beta" {
		t.Fatalf("gpt-4o display name = %q", gpt.DisplayName)
	}
	if len(gpt.Channels) != 3 {
		t.Fatalf("gpt-4o channels = %+v", gpt.Channels)
	}
	// Available channels sort first so the chips lead with a callable one.
	if !gpt.Channels[0].Available || gpt.Channels[0].ChannelName == "" {
		t.Fatalf("gpt-4o first channel = %+v", gpt.Channels[0])
	}
	if gpt.Channels[0].Interfaces.ChatCompletions == false && gpt.Channels[0].Interfaces.NativeResponses == false {
		t.Fatalf("gpt-4o first channel declares no interface: %+v", gpt.Channels[0].Interfaces)
	}
	for _, channel := range gpt.Channels {
		if channel.ChannelID == "off" {
			if channel.ChannelEnabled || channel.Available {
				t.Fatalf("disabled channel reported as available: %+v", channel)
			}
		}
	}
	claude := byModel["claude-3-5-sonnet"]
	if claude.Facts == nil || claude.Facts.ID != "anthropic/claude-3.5-sonnet" {
		t.Fatalf("claude facts = %+v", claude.Facts)
	}
	if _, ok := byModel["qwen3-32b"]; ok {
		t.Fatalf("disabled model appeared in the enabled square: %+v", byModel)
	}

	all := getModelSquare(t, st, "/api/model-square?scope=all")
	if all.Summary.Models != 4 || all.Summary.Available != 2 {
		t.Fatalf("all square summary = %+v", all.Summary)
	}
	if all.Scope != "all" {
		t.Fatalf("all square scope = %q", all.Scope)
	}
	allByModel := map[string]modelSquareItem{}
	for _, item := range all.Items {
		allByModel[item.Model] = item
	}
	if item := allByModel["qwen3-32b"]; item.Available || item.AvailableChannelCount != 0 || item.ChannelCount != 1 {
		t.Fatalf("disabled model item = %+v", item)
	}
	if item, ok := allByModel["removed-model"]; !ok {
		t.Fatalf("removed model missing from scope=all: %+v", all.Items)
	} else {
		if item.Available || item.AvailableChannelCount != 0 || item.ChannelCount != 1 || len(item.Channels) != 1 {
			t.Fatalf("removed model item = %+v", item)
		}
		if item.Channels[0].Available || item.Channels[0].State != "removed" {
			t.Fatalf("removed model channel = %+v", item.Channels[0])
		}
	}

	searched := getModelSquare(t, st, "/api/model-square?q=claude")
	if len(searched.Items) != 1 || searched.Items[0].Model != "claude-3-5-sonnet" {
		t.Fatalf("search by model = %+v", searched.Items)
	}
	// Search also names channels and catalogue providers, which is how an
	// operator finds "everything on the OpenRouter channel".
	byChannel := getModelSquare(t, st, "/api/model-square?q=beta")
	for _, item := range byChannel.Items {
		if item.Model == "claude-3-5-sonnet" {
			return
		}
	}
	t.Fatalf("search by channel returned = %+v", byChannel.Items)
}

func TestModelDetailCarriesCatalogueFactsAndChannelNames(t *testing.T) {
	t.Parallel()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1", ProviderPreset: "openai",
		APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if err := st.ReplaceChannelModels("alpha", []store.ChannelModelRecord{
		{Model: "gpt-4o", DisplayName: "GPT-4o", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels() error = %v", err)
	}

	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "beta-off", Name: "Beta Off", BaseURL: "https://beta-off.invalid/v1", ProviderPreset: "openai",
		APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: false,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(beta-off) error = %v", err)
	}
	if err := st.ReplaceChannelModels("beta-off", []store.ChannelModelRecord{
		{Model: "gpt-4o", DisplayName: "GPT-4o", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels(beta-off) error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/models/gpt-4o", nil)
	rr := httptest.NewRecorder()
	modelDetailAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("model detail status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var detail modelDetailResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &detail); err != nil {
		t.Fatalf("json.Unmarshal(detail) error = %v", err)
	}
	if detail.Facts == nil || detail.Facts.ID != "openai/gpt-4o" || detail.Facts.Matched != true {
		t.Fatalf("detail facts = %+v", detail.Facts)
	}
	if len(detail.Channels) != 2 || detail.AvailableChannelCount != 1 {
		t.Fatalf("detail channels = %+v, available = %d", detail.Channels, detail.AvailableChannelCount)
	}
	byChannel := map[string]modelChannelItem{}
	for _, channel := range detail.Channels {
		byChannel[channel.ChannelID] = channel
	}
	alpha := byChannel["alpha"]
	if alpha.ChannelName != "Alpha" || !alpha.ChannelEnabled || !alpha.Available || alpha.State != "unverified" || !alpha.Routable {
		t.Fatalf("alpha channel = %+v", alpha)
	}
	off := byChannel["beta-off"]
	if off.ChannelName != "Beta Off" || off.ChannelEnabled || off.Available {
		t.Fatalf("disabled channel = %+v", off)
	}
}

func getModelSquare(t *testing.T, st *store.Store, target string) modelSquareResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rr := httptest.NewRecorder()
	modelSquareAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("model square %s status = %d, body=%s", target, rr.Code, rr.Body.String())
	}
	var response modelSquareResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("json.Unmarshal(%s) error = %v", target, err)
	}
	return response
}

// A model that is declared by a channel, or only present in all-time history,
// can have no rows in the selected window. Its detail is still known (200) with
// zero window usage; only a model unknown everywhere is a 404.
func TestModelDetailKnownOutsideSelectedWindow(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1", ProviderPreset: "openai",
		APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if err := st.ReplaceChannelModels("alpha", []store.ChannelModelRecord{
		{Model: "gpt-zero", DisplayName: "GPT Zero", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels() error = %v", err)
	}

	// history-only has a trace three days ago and nothing in today's window.
	historyPath := filepath.Join(dir, "history-only.http")
	if err := os.WriteFile(historyPath, []byte("test"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	historyHeader := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: "history-only", Time: time.Now().UTC().Add(-72 * time.Hour), Model: "history-only",
			URL: "/v1/responses", Method: "POST", StatusCode: 200, DurationMs: 100,
			TTFTMs: 10, SelectedUpstreamID: "alpha",
		},
		Usage: recordfile.UsageInfo{TotalTokens: 42},
	}
	if err := st.UpsertLogWithGrouping(historyPath, historyHeader, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}

	for _, tc := range []struct {
		name    string
		model   string
		wantCh  string
		wantSrc string
	}{
		{name: "history-only model", model: "history-only", wantCh: "alpha", wantSrc: "trace"},
		{name: "declared model without logs", model: "gpt-zero", wantCh: "alpha", wantSrc: "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/models/"+tc.model+"?window=today", nil)
			rr := httptest.NewRecorder()
			modelDetailAPIHandler(st).ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, body=%s", rr.Code, rr.Body.String())
			}
			var detail modelDetailResponse
			if err := json.Unmarshal(rr.Body.Bytes(), &detail); err != nil {
				t.Fatalf("json.Unmarshal() error = %v", err)
			}
			if detail.Model.Model != tc.model {
				t.Fatalf("model = %q, want %q", detail.Model.Model, tc.model)
			}
			if detail.Model.Summary.RequestCount != 0 || detail.Model.Summary.TotalTokens != 0 || detail.Model.Today.RequestCount != 0 {
				t.Fatalf("window stats = %+v / today %+v, want zero", detail.Model.Summary, detail.Model.Today)
			}
			for _, trend := range detail.Trends {
				if trend.RequestCount != 0 || trend.TotalTokens != 0 {
					t.Fatalf("trend = %+v, want zero", trend)
				}
			}
			if detail.Model.ChannelCount != 1 || len(detail.Model.Channels) != 1 || detail.Model.Channels[0] != tc.wantCh {
				t.Fatalf("model channels = %+v, want [%s]", detail.Model.Channels, tc.wantCh)
			}
			if len(detail.Channels) != 1 || detail.Channels[0].ChannelID != tc.wantCh ||
				detail.Channels[0].Source != tc.wantSrc || detail.Channels[0].Summary.RequestCount != 0 {
				t.Fatalf("detail channels = %+v, want %s source %s with zero window summary", detail.Channels, tc.wantCh, tc.wantSrc)
			}
		})
	}

	req := httptest.NewRequest(http.MethodGet, "/api/models/never-seen?window=today", nil)
	rr := httptest.NewRecorder()
	modelDetailAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("unknown model status = %d, want 404; body=%s", rr.Code, rr.Body.String())
	}
}

// Model list items carry the shared-grid trend series with bucket average
// latency, the `today` sub-summary is the rolling 24 hours, and channel/model
// "all" lists share one grid across entities.
func TestModelListTrendsAndRollingToday(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	for _, channel := range []store.ChannelConfigRecord{
		{ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1", ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true},
		{ID: "beta", Name: "Beta", BaseURL: "https://beta.invalid/v1", ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true},
	} {
		if _, err := st.UpsertChannelConfig(channel); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", channel.ID, err)
		}
	}
	if err := st.ReplaceChannelModels("alpha", []store.ChannelModelRecord{
		{Model: "gpt-5", DisplayName: "GPT-5", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels() error = %v", err)
	}

	now := time.Now().UTC()
	hourStart := now.Truncate(time.Hour)
	writeLog := func(name, model, upstream string, status, tokens int, ttft, duration int64, at time.Time) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", name, err)
		}
		header := recordfile.RecordHeader{
			Version: "LLM_PROXY_V3",
			Meta: recordfile.MetaData{
				RequestID: name, Time: at, Model: model, URL: "/v1/responses", Method: "POST",
				StatusCode: status, DurationMs: duration, TTFTMs: ttft, SelectedUpstreamID: upstream,
			},
			Usage: recordfile.UsageInfo{TotalTokens: tokens},
		}
		if err := st.UpsertLogWithGrouping(path, header, store.GroupingInfo{}); err != nil {
			t.Fatalf("UpsertLogWithGrouping(%s) error = %v", name, err)
		}
	}
	writeLog("gpt5-a.http", "gpt-5", "alpha", 200, 10, 100, 500, hourStart.Add(time.Second))
	writeLog("gpt5-b.http", "gpt-5", "alpha", 500, 0, 0, 0, hourStart.Add(2*time.Second))
	writeLog("gpt5-old.http", "gpt-5", "alpha", 200, 999, 999, 999, now.Add(-30*time.Hour))
	writeLog("gpt4o.http", "gpt-4o", "beta", 200, 7, 50, 300, hourStart.Add(3*time.Second))

	req := httptest.NewRequest(http.MethodGet, "/api/models?window=today", nil)
	rr := httptest.NewRecorder()
	modelListAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("model list status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var list modelListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil {
		t.Fatalf("json.Unmarshal(list) error = %v", err)
	}
	byModel := map[string]modelItem{}
	for _, item := range list.Items {
		byModel[item.Model] = item
	}
	gpt5, ok := byModel["gpt-5"]
	if !ok {
		t.Fatalf("model list missing gpt-5: %+v", list.Items)
	}
	if gpt5.Summary.RequestCount != 2 || gpt5.Summary.TotalTokens != 10 ||
		gpt5.Today.RequestCount != 2 || gpt5.Today.TotalTokens != 10 {
		t.Fatalf("gpt-5 summaries = %+v / today %+v, want rolling 24h totals 2/10", gpt5.Summary, gpt5.Today)
	}
	if len(gpt5.Trends) != 24 {
		t.Fatalf("gpt-5 trends = %d buckets, want 24", len(gpt5.Trends))
	}
	var trendRequests int
	for _, trend := range gpt5.Trends {
		trendRequests += trend.RequestCount
		if trend.RequestCount == 2 {
			if trend.FailedRequest != 1 || trend.AvgTTFTMs != 100 || trend.AvgDurationMs != 500 {
				t.Fatalf("gpt-5 bucket = %+v, want failed 1 / avg ttft 100 / avg duration 500", trend)
			}
		}
	}
	if trendRequests != 2 {
		t.Fatalf("gpt-5 trend requests = %d, want 2 (older record outside today)", trendRequests)
	}
	if item, ok := byModel["gpt-4o"]; !ok || len(item.Trends) != 24 || len(item.Trends) != len(gpt5.Trends) {
		t.Fatalf("gpt-4o = %+v, want 24-bucket trend series", item)
	} else {
		for index := range gpt5.Trends {
			if !item.Trends[index].Time.Equal(gpt5.Trends[index].Time) {
				t.Fatalf("model list grids differ at %d: gpt-4o %s / gpt-5 %s", index, item.Trends[index].Time, gpt5.Trends[index].Time)
			}
		}
	}

	// window=all shares one grid across models and, separately, across
	// configured channels (including a channel with no rows).
	req = httptest.NewRequest(http.MethodGet, "/api/models?window=all", nil)
	rr = httptest.NewRecorder()
	modelListAPIHandler(st).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("model list(all) status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var allList modelListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &allList); err != nil {
		t.Fatalf("json.Unmarshal(all list) error = %v", err)
	}
	var modelGrid []time.Time
	for _, item := range allList.Items {
		starts := make([]time.Time, 0, len(item.Trends))
		for _, trend := range item.Trends {
			starts = append(starts, trend.Time)
		}
		if modelGrid == nil {
			modelGrid = starts
			continue
		}
		if !reflect.DeepEqual(starts, modelGrid) {
			t.Fatalf("model all grids differ: %v vs %v", starts, modelGrid)
		}
	}
	if len(modelGrid) != 30 {
		t.Fatalf("model all grid = %d buckets, want 30", len(modelGrid))
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels?window=all", nil)
	rr = httptest.NewRecorder()
	channelListCreateAPIHandler(st, nil, nil).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("channel list(all) status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var channelList channelListResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &channelList); err != nil {
		t.Fatalf("json.Unmarshal(channel list) error = %v", err)
	}
	if len(channelList.Items) != 2 {
		t.Fatalf("channel list items = %d, want 2", len(channelList.Items))
	}
	var channelGrid []time.Time
	for _, item := range channelList.Items {
		starts := make([]time.Time, 0, len(item.Trends))
		for _, trend := range item.Trends {
			starts = append(starts, trend.Time)
		}
		if len(starts) != 30 {
			t.Fatalf("channel %s trends = %d buckets, want 30", item.ID, len(starts))
		}
		if channelGrid == nil {
			channelGrid = starts
			continue
		}
		if !reflect.DeepEqual(starts, channelGrid) {
			t.Fatalf("channel all grids differ: %v vs %v", starts, channelGrid)
		}
	}
}
