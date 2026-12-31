package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
)

func findModelCatalogItem(t *testing.T, items []ModelCatalogAnalyticsRecord, model string) ModelCatalogAnalyticsRecord {
	t.Helper()
	for _, item := range items {
		if item.Model == model {
			return item
		}
	}
	t.Fatalf("model %q missing from catalogue %+v", model, items)
	return ModelCatalogAnalyticsRecord{}
}

// compareUsageSummaries compares two summaries while allowing the two queries'
// sampling instants to fall a few milliseconds apart. Every deterministic field
// still has to match exactly; only the wall-clock-derived average rates get a
// small tolerance.
func compareUsageSummaries(t *testing.T, label string, got, want UsageSummaryRecord) {
	t.Helper()
	if got.RatesSampledAt.IsZero() != want.RatesSampledAt.IsZero() {
		t.Fatalf("%s RatesSampledAt zero mismatch: got=%v want=%v", label, got.RatesSampledAt, want.RatesSampledAt)
	}
	g, w := got, want
	g.RatesSampledAt, w.RatesSampledAt = time.Time{}, time.Time{}
	if math.Abs(g.AvgRPM-w.AvgRPM) > 1e-3 || math.Abs(g.AvgTPM-w.AvgTPM) > 1e-3 {
		t.Fatalf("%s average rates = %v/%v, want %v/%v", label, g.AvgRPM, g.AvgTPM, w.AvgRPM, w.AvgTPM)
	}
	g.AvgRPM, g.AvgTPM, w.AvgRPM, w.AvgTPM = 0, 0, 0, 0
	if g != w {
		t.Fatalf("%s = %+v, want %+v", label, g, w)
	}
}

func seedDetailStore(t *testing.T, st *Store, dir string) (now time.Time, since, todaySince time.Time, model string) {
	t.Helper()
	now = time.Now().UTC()
	since = now.Add(-24 * time.Hour)
	todaySince = now.Add(-6 * time.Hour)
	model = "gpt-multi"
	providers := []string{"openai", "openrouter", "anthropic"}
	for index := 0; index < 12; index++ {
		channelID := fmt.Sprintf("chan-%02d", index)
		if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
			ID: channelID, Name: "Channel " + channelID, BaseURL: "https://" + channelID + ".invalid/v1",
			ProviderPreset: providers[index%len(providers)], HeadersJSON: "{}", Enabled: index%2 == 0,
		}); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", channelID, err)
		}
	}
	// Channels 00..07 and 09 declare the model (09 has no traffic in the
	// window); channel 08 is trace-only; channel 10 has only out-of-window
	// traffic; channel 11 carries only another model.
	for index := 0; index < 8; index++ {
		channelID := fmt.Sprintf("chan-%02d", index)
		records := []ChannelModelRecord{
			{Model: model, DisplayName: fmt.Sprintf("Multi %02d", index), Source: "manual", Enabled: index%2 == 0},
		}
		if index == 0 {
			records = append(records, ChannelModelRecord{Model: "other-model", DisplayName: "Other", Source: "manual", Enabled: true})
		}
		if err := st.ReplaceChannelModels(channelID, records); err != nil {
			t.Fatalf("ReplaceChannelModels(%s) error = %v", channelID, err)
		}
	}
	if err := st.ReplaceChannelModels("chan-09", []ChannelModelRecord{
		{Model: model, DisplayName: "Multi 09", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels(chan-09) error = %v", err)
	}
	if err := st.ReplaceChannelModels("chan-11", []ChannelModelRecord{
		{Model: "other-model", DisplayName: "Other", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels(chan-11) error = %v", err)
	}

	// Declared channels 00..07: one row in today's window each, with mixed
	// statuses/tokens, plus a since-only row for 00 and trailing-minute rows
	// for 00 and 01 so both finite-window average rates and current rates are
	// exercised.
	for index := 0; index < 8; index++ {
		channelID := fmt.Sprintf("chan-%02d", index)
		status := 200
		if index%3 == 0 {
			status = 500
		}
		writeModelLog(t, st, dir, fmt.Sprintf("detail-%02d-window.http", index), model, "/v1/responses", "POST", channelID, status, 10*(index+1), now.Add(-time.Duration(20+index)*time.Minute))
	}
	writeModelLog(t, st, dir, "detail-00-since-only.http", model, "/v1/responses", "POST", "chan-00", 200, 5, now.Add(-8*time.Hour))
	writeModelLog(t, st, dir, "detail-00-current.http", model, "/v1/responses", "POST", "chan-00", 200, 7, now.Add(-10*time.Second))
	writeModelLog(t, st, dir, "detail-01-current.http", model, "/v1/responses", "POST", "chan-01", 200, 9, now.Add(-15*time.Second))
	// Trace-only channel in the window.
	writeModelLog(t, st, dir, "detail-08-trace.http", model, "/v1/responses", "POST", "chan-08", 404, 0, now.Add(-25*time.Minute))
	// Out-of-window trace for a configured channel that never declares the model.
	writeModelLog(t, st, dir, "detail-10-old.http", model, "/v1/responses", "POST", "chan-10", 200, 77, now.Add(-48*time.Hour))
	// Another model's traffic must not leak into this model's detail.
	writeModelLog(t, st, dir, "detail-11-other.http", "other-model", "/v1/responses", "POST", "chan-11", 200, 55, now.Add(-15*time.Minute))
	// A trace-only channel with no channel config and a mixed-case model
	// spelling: model identity is case-insensitive for the summary, channels
	// and trends alike.
	writeModelLog(t, st, dir, "detail-12-upper.http", "GPT-MULTI", "/v1/responses", "POST", "chan-unconfigured", 200, 30, now.Add(-5*time.Minute))
	// A row with no channel key still counts toward the model summary and makes
	// the model known, but does not invent a channel row.
	writeModelLog(t, st, dir, "detail-nochannel.http", model, "/v1/responses", "POST", "", 200, 3, now.Add(-12*time.Minute))

	// Declared-but-cold and all-time-history-only models for the out-of-window
	// checks.
	if err := st.ReplaceChannelModels("chan-01", []ChannelModelRecord{
		{Model: model, DisplayName: "Multi 01", Source: "manual", Enabled: false},
		{Model: "declared-cold", DisplayName: "Cold", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels(chan-01 declared-cold) error = %v", err)
	}
	writeModelLog(t, st, dir, "detail-history-only.http", "history-only", "/v1/responses", "POST", "chan-00", 200, 42, now.Add(-48*time.Hour))
	writeModelLog(t, st, dir, "detail-history-nochannel.http", "history-nochannel", "/v1/responses", "POST", "", 200, 11, now.Add(-48*time.Hour))
	return now, since, todaySince, model
}

func TestGetModelDetailAnalyticsMatchesCatalogueForManyChannels(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	now, since, todaySince, model := seedDetailStore(t, st, dir)

	items, err := st.ListModelCatalogAnalytics(since, todaySince)
	if err != nil {
		t.Fatalf("ListModelCatalogAnalytics() error = %v", err)
	}
	catalogItem := findModelCatalogItem(t, items, model)

	// Caller casing is normalized to the catalogue id, and a non-zero anchor
	// keeps the finite-window trend grid ending at the anchor bucket.
	detail, err := st.GetModelDetailAnalyticsAt("GPT-MULTI", now, since, todaySince, time.Hour, 6, nil)
	if err != nil {
		t.Fatalf("GetModelDetailAnalyticsAt() error = %v", err)
	}
	if detail.Model.Model != model {
		t.Fatalf("detail model = %q, want %q", detail.Model.Model, model)
	}
	if detail.Model.DisplayName != catalogItem.DisplayName ||
		detail.Model.ProviderCount != catalogItem.ProviderCount ||
		detail.Model.ChannelCount != catalogItem.ChannelCount ||
		detail.Model.EnabledChannelCount != catalogItem.EnabledChannelCount ||
		!reflect.DeepEqual(detail.Model.Channels, catalogItem.Channels) {
		t.Fatalf("detail model metadata = %+v, want catalogue item %+v", detail.Model, catalogItem)
	}
	compareUsageSummaries(t, "model summary", detail.Model.Summary, catalogItem.Summary)
	compareUsageSummaries(t, "model today", detail.Model.Today, catalogItem.Today)

	// Expected channels come from the catalogue's own channel list (declared
	// channels plus channels seen in window logs), and each channel summary is
	// the single-channel aggregate of the same model scope.
	declared := map[string]ChannelModelRecord{}
	declaredRecords, err := st.ListChannelModels("", false)
	if err != nil {
		t.Fatalf("ListChannelModels() error = %v", err)
	}
	for _, record := range declaredRecords {
		if record.Model == model {
			declared[record.ChannelID] = record
		}
	}
	type expectedChannel struct {
		channelID string
		enabled   bool
		source    string
		summary   UsageSummaryRecord
	}
	expected := make([]expectedChannel, 0, len(catalogItem.Channels))
	for _, channelID := range catalogItem.Channels {
		where, args := channelUsageScope(channelID)
		summary, err := st.usageSummary("LOWER(model) = ? AND "+where, append([]any{model}, args...), since)
		if err != nil {
			t.Fatalf("usageSummary(%s) error = %v", channelID, err)
		}
		entry := expectedChannel{channelID: channelID, source: "trace", summary: summary}
		if record, ok := declared[channelID]; ok {
			entry.enabled = record.Enabled
			entry.source = record.Source
		}
		expected = append(expected, entry)
	}
	// The detail sorts channels by request_count desc, then channel id.
	for i := 0; i < len(expected); i++ {
		for j := i + 1; j < len(expected); j++ {
			if expected[j].summary.RequestCount > expected[i].summary.RequestCount ||
				(expected[j].summary.RequestCount == expected[i].summary.RequestCount && expected[j].channelID < expected[i].channelID) {
				expected[i], expected[j] = expected[j], expected[i]
			}
		}
	}
	if len(detail.Channels) != len(expected) {
		t.Fatalf("detail channels = %d (%+v), want %d", len(detail.Channels), detail.Channels, len(expected))
	}
	if len(detail.Channels) != 11 {
		t.Fatalf("detail channels = %d, want the 10 declared/trace channels plus the mixed-case trace channel", len(detail.Channels))
	}
	for index, want := range expected {
		got := detail.Channels[index]
		if got.ChannelID != want.channelID || got.Model != model || got.Enabled != want.enabled || got.Source != want.source {
			t.Fatalf("detail channel[%d] = %+v, want id=%s enabled=%v source=%s", index, got, want.channelID, want.enabled, want.source)
		}
		compareUsageSummaries(t, "channel "+want.channelID, got.Summary, want.summary)
	}
	// The mixed-case trace channel must be present with its traffic counted.
	foundUpper := false
	for _, channel := range detail.Channels {
		if channel.ChannelID == "chan-unconfigured" {
			foundUpper = true
			if channel.Summary.RequestCount != 1 || channel.Summary.TotalTokens != 30 || channel.Source != "trace" {
				t.Fatalf("mixed-case trace channel = %+v, want one 30-token trace", channel)
			}
		}
	}
	if !foundUpper {
		t.Fatalf("mixed-case trace channel missing from %+v", detail.Channels)
	}

	// Trends are the same targeted grid as the single-model query.
	wantTrends, err := st.usageTrendsAt(now, "LOWER(model) = ?", []any{model}, since, time.Hour, 6, nil)
	if err != nil {
		t.Fatalf("usageTrendsAt() error = %v", err)
	}
	if !reflect.DeepEqual(detail.Trends, wantTrends) {
		t.Fatalf("detail trends = %+v, want %+v", detail.Trends, wantTrends)
	}
	// Zero anchor must keep the historical latest-record anchoring.
	historical, err := st.GetModelDetailAnalyticsAt(model, time.Time{}, since, todaySince, time.Hour, 6, nil)
	if err != nil {
		t.Fatalf("GetModelDetailAnalyticsAt(zero anchor) error = %v", err)
	}
	wantHistorical, err := st.usageTrendsAt(time.Time{}, "LOWER(model) = ?", []any{model}, since, time.Hour, 6, nil)
	if err != nil {
		t.Fatalf("usageTrendsAt(zero anchor) error = %v", err)
	}
	if !reflect.DeepEqual(historical.Trends, wantHistorical) {
		t.Fatalf("historical trends = %+v, want %+v", historical.Trends, wantHistorical)
	}
}

func TestGetModelDetailAnalyticsOutOfWindowAndUnknownModels(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	now, since, todaySince, model := seedDetailStore(t, st, dir)

	// A declared model with no traffic in the window is still in the catalogue:
	// its window summary is zero but its configuration channels remain visible.
	cold, err := st.GetModelDetailAnalyticsAt("declared-cold", now, since, todaySince, time.Hour, 4, nil)
	if err != nil {
		t.Fatalf("declared-cold detail error = %v", err)
	}
	if cold.Model.ChannelCount != 1 || len(cold.Channels) != 1 || cold.Channels[0].ChannelID != "chan-01" || !cold.Channels[0].Enabled || cold.Channels[0].Source != "manual" {
		t.Fatalf("declared-cold channels = %+v (model %+v)", cold.Channels, cold.Model)
	}
	if cold.Model.Summary.RequestCount != 0 || cold.Model.Today.RequestCount != 0 || cold.Channels[0].Summary.RequestCount != 0 {
		t.Fatalf("declared-cold window usage = %+v / %+v", cold.Model.Summary, cold.Channels[0].Summary)
	}

	// A model only present in all-time history answers with zero window usage
	// and its historical channel, matching the catalogue's outside-window path.
	history, err := st.GetModelDetailAnalyticsAt("history-only", now, since, todaySince, time.Hour, 4, nil)
	if err != nil {
		t.Fatalf("history-only detail error = %v", err)
	}
	if history.Model.ChannelCount != 1 || len(history.Channels) != 1 || history.Channels[0].ChannelID != "chan-00" || history.Channels[0].Source != "trace" {
		t.Fatalf("history-only channels = %+v (model %+v)", history.Channels, history.Model)
	}
	if history.Model.Summary.RequestCount != 0 || history.Model.Today.RequestCount != 0 || history.Channels[0].Summary.RequestCount != 0 {
		t.Fatalf("history-only window usage = %+v / %+v", history.Model.Summary, history.Channels[0].Summary)
	}

	// An all-time row with no channel key still makes the model known, without
	// inventing a channel.
	noChannel, err := st.GetModelDetailAnalyticsAt("history-nochannel", now, since, todaySince, time.Hour, 4, nil)
	if err != nil {
		t.Fatalf("history-nochannel detail error = %v", err)
	}
	if noChannel.Model.ChannelCount != 0 || len(noChannel.Channels) != 0 || noChannel.Model.Summary.RequestCount != 0 {
		t.Fatalf("history-nochannel = model %+v channels %+v", noChannel.Model, noChannel.Channels)
	}

	// The window in which the model does have traffic reports that traffic.
	if _, err := st.GetModelDetailAnalyticsAt(model, now, since, todaySince, time.Hour, 4, nil); err != nil {
		t.Fatalf("in-window detail error = %v", err)
	}

	if _, err := st.GetModelDetailAnalyticsAt("never-seen", now, since, todaySince, time.Hour, 4, nil); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown model error = %v, want sql.ErrNoRows", err)
	}
	for _, invalid := range []string{"list_models", "   "} {
		if _, err := st.GetModelDetailAnalyticsAt(invalid, now, since, todaySince, time.Hour, 4, nil); err == nil {
			t.Fatalf("invalid model %q returned no error", invalid)
		}
	}
}

func TestGetModelDetailAnalyticsQueryCountIndependentOfChannelCount(t *testing.T) {
	dir := t.TempDir()
	rec := &detailQueryRecorder{}
	st := openCountingTestStore(t, dir, rec)
	now := time.Now().UTC()
	since := now.Add(-time.Hour)
	todaySince := now.Add(-30 * time.Minute)

	setupModel := func(model string, channels int) {
		t.Helper()
		for index := 0; index < channels; index++ {
			channelID := fmt.Sprintf("%s-chan-%02d", model, index)
			if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
				ID: channelID, Name: channelID, BaseURL: "https://" + channelID + ".invalid/v1",
				ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true,
			}); err != nil {
				t.Fatalf("UpsertChannelConfig(%s) error = %v", channelID, err)
			}
			if err := st.ReplaceChannelModels(channelID, []ChannelModelRecord{
				{Model: model, DisplayName: "Display " + model, Source: "manual", Enabled: true},
			}); err != nil {
				t.Fatalf("ReplaceChannelModels(%s) error = %v", channelID, err)
			}
			writeModelLog(t, st, dir, fmt.Sprintf("%s-%02d.http", model, index), model, "/v1/responses", "POST", channelID, 200, 10, now.Add(-20*time.Minute))
		}
	}
	setupModel("model-one", 1)
	setupModel("model-many", 12)

	rec.reset()
	single, err := st.GetModelDetailAnalyticsAt("model-one", now, since, todaySince, 15*time.Minute, 4, nil)
	if err != nil {
		t.Fatalf("GetModelDetailAnalyticsAt(model-one) error = %v", err)
	}
	singleStatements := rec.snapshot()

	rec.reset()
	many, err := st.GetModelDetailAnalyticsAt("model-many", now, since, todaySince, 15*time.Minute, 4, nil)
	if err != nil {
		t.Fatalf("GetModelDetailAnalyticsAt(model-many) error = %v", err)
	}
	manyStatements := rec.snapshot()

	if len(single.Channels) != 1 || len(many.Channels) != 12 {
		t.Fatalf("channel counts = %d/%d, want 1/12", len(single.Channels), len(many.Channels))
	}
	if len(manyStatements) != len(singleStatements) {
		t.Fatalf("statement count grew with channel count: 1 channel = %d, 12 channels = %d\nsingle:\n%v\nmany:\n%v",
			len(singleStatements), len(manyStatements), singleStatements, manyStatements)
	}
	// The model metadata (channel_models), two window summaries with their
	// rates queries, the trend query, and the one grouped channel aggregate
	// with its grouped rates query: a fixed number of statements no matter how
	// many channels the model uses.
	if len(manyStatements) > 12 {
		t.Fatalf("detail issued %d statements, want at most 12:\n%v", len(manyStatements), manyStatements)
	}
	for _, statement := range manyStatements {
		if statement == "" {
			t.Fatal("recorded an empty statement")
		}
	}
}
