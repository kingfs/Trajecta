package store

import (
	"reflect"
	"testing"
	"time"
)

// TestUsageTrendAnchorAveragesAndSharedGrids pins the chart-grid contract:
// explicit anchors end every series at the anchor's bucket, zero anchors for
// list reads share one grid across entities, and bucket averages only include
// positive TTFT/duration samples.
func TestUsageTrendAnchorAveragesAndSharedGrids(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	for _, channel := range []ChannelConfigRecord{
		{ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1", ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true},
		{ID: "beta", Name: "Beta", BaseURL: "https://beta.invalid/v1", ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true},
		{ID: "silent", Name: "Silent", BaseURL: "https://silent.invalid/v1", ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true},
	} {
		if _, err := st.UpsertChannelConfig(channel); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", channel.ID, err)
		}
	}

	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	wantLast := anchor.Truncate(time.Hour)
	writeTimedLog := func(name string, model, upstream string, status, tokens int, ttft, duration int64, at time.Time) {
		t.Helper()
		writeModelLog(t, st, dir, name, model, "/v1/responses", "POST", upstream, status, tokens, at)
		// writeModelLog sets no latency fields; patch them via a direct update
		// on the just-inserted row so the trend averages have real samples.
		if _, err := st.db.Exec(`UPDATE logs SET ttft_ms = ?, duration_ms = ? WHERE request_id = ?`, ttft, duration, name); err != nil {
			t.Fatalf("update latencies(%s) error = %v", name, err)
		}
	}

	writeTimedLog("alpha-1.http", "gpt-5", "alpha", 200, 10, 100, 500, anchor.Add(-10*time.Minute))
	writeTimedLog("alpha-2.http", "gpt-5", "alpha", 500, 0, 0, 0, anchor.Add(-5*time.Minute))
	writeTimedLog("alpha-old.http", "gpt-5", "alpha", 200, 25, 200, 1000, anchor.Add(-70*time.Minute))
	writeTimedLog("beta-1.http", "gpt-4o", "beta", 200, 7, 0, 0, anchor.Add(-20*time.Minute))

	since := anchor.Add(-24 * time.Hour)
	single, err := st.GetChannelUsageTrendsAt("alpha", anchor, since, time.Hour, 3, time.UTC)
	if err != nil {
		t.Fatalf("GetChannelUsageTrendsAt() error = %v", err)
	}
	if len(single) != 3 || !single[2].Time.Equal(wantLast) {
		t.Fatalf("anchored channel series = %+v, want 3 buckets ending at %s", single, wantLast)
	}
	if got := single[2]; got.RequestCount != 2 || got.FailedRequest != 1 || got.TotalTokens != 10 || got.AvgTTFTMs != 100 || got.AvgDurationMs != 500 {
		t.Fatalf("anchor bucket = %+v, want requests 2/failed 1/tokens 10/avg ttft 100/avg duration 500", got)
	}
	if got := single[1]; got.RequestCount != 1 || got.AvgTTFTMs != 200 || got.AvgDurationMs != 1000 {
		t.Fatalf("previous bucket = %+v, want avg ttft 200/avg duration 1000", got)
	}

	batched, err := st.GetChannelUsageTrendsBatchAt(anchor, since, time.Hour, 3, time.UTC)
	if err != nil {
		t.Fatalf("GetChannelUsageTrendsBatchAt() error = %v", err)
	}
	if !reflect.DeepEqual(batched["alpha"], single) {
		t.Fatalf("batched alpha series = %+v, want %+v", batched["alpha"], single)
	}
	for _, channelID := range []string{"beta", "silent"} {
		series, ok := batched[channelID]
		if !ok || len(series) != 3 {
			t.Fatalf("anchored batch channel %s = %+v, want a 3-bucket series", channelID, series)
		}
		for index, record := range series {
			if !record.Time.Equal(single[index].Time) {
				t.Fatalf("channel %s bucket %d time = %s, want shared %s", channelID, index, record.Time, single[index].Time)
			}
		}
	}
	if got := batched["silent"][2]; got.RequestCount != 0 || got.AvgTTFTMs != 0 || got.AvgDurationMs != 0 {
		t.Fatalf("silent channel bucket = %+v, want zeroes", got)
	}

	modelBatches, err := st.GetModelUsageTrendsBatchAt(anchor, since, time.Hour, 3, time.UTC)
	if err != nil {
		t.Fatalf("GetModelUsageTrendsBatchAt() error = %v", err)
	}
	if !reflect.DeepEqual(modelBatches["gpt-5"], single) {
		t.Fatalf("model batch gpt-5 = %+v, want %+v", modelBatches["gpt-5"], single)
	}
	betaModel, ok := modelBatches["gpt-4o"]
	if !ok || len(betaModel) != 3 || !betaModel[2].Time.Equal(wantLast) || betaModel[2].RequestCount != 1 || betaModel[2].AvgTTFTMs != 0 {
		t.Fatalf("model batch gpt-4o = %+v, want shared anchored grid with one zero-ttft sample", betaModel)
	}

	// window=all: every channel and model shares the grid ending at the common
	// latest record (alpha at anchor-5m; gpt-5 at the same latest time).
	allChannels, err := st.GetChannelUsageTrendsBatchAt(time.Time{}, time.Time{}, time.Hour, 3, time.UTC)
	if err != nil {
		t.Fatalf("GetChannelUsageTrendsBatchAt(all) error = %v", err)
	}
	for _, channelID := range []string{"alpha", "beta", "silent"} {
		series := allChannels[channelID]
		if len(series) != 3 || !series[2].Time.Equal(wantLast) {
			t.Fatalf("all channel %s series = %+v, want shared grid ending %s", channelID, series, wantLast)
		}
	}
	allModels, err := st.GetModelUsageTrendsBatchAt(time.Time{}, time.Time{}, time.Hour, 3, time.UTC)
	if err != nil {
		t.Fatalf("GetModelUsageTrendsBatchAt(all) error = %v", err)
	}
	for _, model := range []string{"gpt-5", "gpt-4o"} {
		series := allModels[model]
		if len(series) != 3 || !series[2].Time.Equal(wantLast) {
			t.Fatalf("all model %s series = %+v, want shared grid ending %s", model, series, wantLast)
		}
	}
}
