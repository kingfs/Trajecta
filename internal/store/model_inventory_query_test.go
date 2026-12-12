package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelInventory(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	for _, channel := range []struct {
		id      string
		enabled bool
	}{
		{id: "alpha", enabled: true},
		{id: "beta", enabled: false},
	} {
		if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
			ID: channel.id, Name: channel.id, BaseURL: "https://" + channel.id + ".invalid/v1",
			ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible",
			APIKeyCiphertext: []byte("sk-test"), HeadersJSON: `{"Authorization":"Bearer test"}`, Enabled: channel.enabled,
		}); err != nil {
			t.Fatalf("UpsertChannelConfig(%s): %v", channel.id, err)
		}
	}
	for _, model := range []struct {
		channel string
		name    string
		enabled bool
	}{
		{channel: "alpha", name: "gpt-5", enabled: true},
		{channel: "beta", name: "gpt-5", enabled: true},
		{channel: "alpha", name: "gpt-4o", enabled: true},
	} {
		if _, err := st.UpsertChannelModel(model.channel, ChannelModelRecord{Model: model.name, Enabled: model.enabled}); err != nil {
			t.Fatalf("UpsertChannelModel(%s/%s): %v", model.channel, model.name, err)
		}
	}

	rows, err := st.QueryModelInventory(context.Background(), 1, 10)
	if err != nil {
		t.Fatalf("QueryModelInventory() error = %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want two models", rows)
	}
	byModel := map[string]ModelInventoryRow{}
	for _, row := range rows {
		byModel[row.Model] = row
	}
	gpt5 := byModel["gpt-5"]
	if gpt5.ChannelCount != 2 || gpt5.AvailableCount != 1 || gpt5.Total != 2 {
		t.Fatalf("gpt-5 = %+v, want 2 channels, 1 available, total 2", gpt5)
	}
	if gpt4o := byModel["gpt-4o"]; gpt4o.ChannelCount != 1 || gpt4o.AvailableCount != 1 {
		t.Fatalf("gpt-4o = %+v", gpt4o)
	}
}

func TestModelInventoryExplain(t *testing.T) {
	upper := strings.ToUpper(modelInventorySQL)
	if !strings.Contains(upper, "GROUP BY") {
		t.Fatalf("aggregate SQL has no GROUP BY:\n%s", modelInventorySQL)
	}
	if !strings.Contains(upper, "COUNT(*) OVER()") {
		t.Fatalf("aggregate SQL does not return the total in the same statement:\n%s", modelInventorySQL)
	}
	if strings.Contains(upper, "SELECT *") {
		t.Fatalf("aggregate SQL selects every column:\n%s", modelInventorySQL)
	}
}
