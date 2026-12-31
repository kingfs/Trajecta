package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkModelDetailAnalyticsMultiChannel measures the targeted detail read
// against a model spread over many channels and surrounded by unrelated model
// traffic. The old read ranked the whole catalogue and then issued one summary
// plus one rates query per channel.
func BenchmarkModelDetailAnalyticsMultiChannel(b *testing.B) {
	st, err := newSQLiteTestStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	const channels = 16
	const logsPerChannel = 8
	const noiseModels = 20
	const noiseLogsPerModel = 10
	dir := b.TempDir()
	now := time.Now().UTC()
	since := now.Add(-time.Hour)
	todaySince := now.Add(-30 * time.Minute)
	header := benchmarkStoreHeader()
	model := "bench-detail-model"

	write := func(name, modelName, channelID string, at time.Time) {
		path := filepath.Join(dir, name+".http")
		if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
			b.Fatal(err)
		}
		h := header
		h.Meta.RequestID = name
		h.Meta.Model = modelName
		h.Meta.Time = at
		h.Meta.SelectedUpstreamID = channelID
		h.Usage.TotalTokens = 10
		if err := st.UpsertLogWithGrouping(path, h, GroupingInfo{}); err != nil {
			b.Fatal(err)
		}
	}

	for c := 0; c < channels; c++ {
		channelID := fmt.Sprintf("bench-detail-channel-%02d", c)
		if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
			ID: channelID, Name: channelID, BaseURL: "https://" + channelID + ".invalid/v1",
			ProviderPreset: "openai", HeadersJSON: "{}", Enabled: c%2 == 0,
		}); err != nil {
			b.Fatal(err)
		}
		if err := st.ReplaceChannelModels(channelID, []ChannelModelRecord{
			{Model: model, DisplayName: "Detail", Source: "manual", Enabled: c%2 == 0},
		}); err != nil {
			b.Fatal(err)
		}
		for i := 0; i < logsPerChannel; i++ {
			write(fmt.Sprintf("detail-%02d-%02d", c, i), model, channelID, now.Add(-time.Duration(i+1)*time.Minute))
		}
	}
	for m := 0; m < noiseModels; m++ {
		modelName := fmt.Sprintf("bench-detail-noise-%02d", m)
		channelID := fmt.Sprintf("bench-detail-noise-channel-%02d", m%channels)
		for i := 0; i < noiseLogsPerModel; i++ {
			write(fmt.Sprintf("noise-%02d-%02d", m, i), modelName, channelID, now.Add(-time.Duration(i+1)*time.Minute))
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		detail, err := st.GetModelDetailAnalyticsAt(model, now, since, todaySince, 15*time.Minute, 4, nil)
		if err != nil {
			b.Fatal(err)
		}
		if len(detail.Channels) != channels {
			b.Fatalf("channels = %d, want %d", len(detail.Channels), channels)
		}
	}
}

// BenchmarkSessionStepsWindow compares reading one window of a long session
// against loading every session trace row. The windowed read keeps the
// statement count and the materialized rows constant as the session grows.
func BenchmarkSessionStepsWindow(b *testing.B) {
	st, err := newSQLiteTestStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	const totalRows = 500
	const sessionID = "bench-step-session"
	dir := b.TempDir()
	base := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	header := benchmarkStoreHeader()
	for i := 0; i < totalRows; i++ {
		path := filepath.Join(dir, fmt.Sprintf("step-%04d.http", i))
		if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
			b.Fatal(err)
		}
		h := header
		h.Meta.RequestID = fmt.Sprintf("step-%04d", i)
		h.Meta.Model = "bench-step-model"
		h.Meta.Time = base.Add(time.Duration(i) * time.Second)
		h.Meta.SelectedUpstreamID = "bench-step-channel"
		h.Meta.DurationMs = 1200
		h.Meta.TTFTMs = 120
		h.Meta.StatusCode = 200
		h.Meta.Error = ""
		h.Usage.PromptTokens = 16
		h.Usage.CompletionTokens = 8
		h.Usage.TotalTokens = 24
		if err := st.UpsertLogWithGrouping(path, h, GroupingInfo{SessionID: sessionID, SessionSource: "bench"}); err != nil {
			b.Fatal(err)
		}
	}
	all, err := st.ListTracesBySession(sessionID)
	if err != nil {
		b.Fatal(err)
	}
	if len(all) != totalRows {
		b.Fatalf("seeded %d rows, want %d", len(all), totalRows)
	}
	cursor := all[len(all)/2].ID

	b.Run("window-tail", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			window, err := st.LoadSessionStepsWindow(sessionID, SessionStepsWindowOptions{Limit: 100, IncludePredecessor: true})
			if err != nil {
				b.Fatal(err)
			}
			if window.Total != totalRows || len(window.Entries) != 100 || window.Start != totalRows-100 {
				b.Fatalf("window = total:%d entries:%d start:%d", window.Total, len(window.Entries), window.Start)
			}
		}
	})
	b.Run("window-before", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			window, err := st.LoadSessionStepsWindow(sessionID, SessionStepsWindowOptions{Limit: 100, BeforeTraceID: cursor, IncludePredecessor: true})
			if err != nil {
				b.Fatal(err)
			}
			if window.Total != totalRows || len(window.Entries) != 100 {
				b.Fatalf("window = total:%d entries:%d", window.Total, len(window.Entries))
			}
		}
	})
	b.Run("full-session", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			entries, err := st.ListTracesBySession(sessionID)
			if err != nil {
				b.Fatal(err)
			}
			if len(entries) != totalRows {
				b.Fatalf("entries = %d, want %d", len(entries), totalRows)
			}
		}
	})
}
