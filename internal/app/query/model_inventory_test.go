package query

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/app/dto"
	"github.com/kingfs/Trajecta/internal/store"
)

func TestModelInventoryDTO(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "alpha", Name: "alpha", BaseURL: "https://alpha.invalid/v1",
		ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible",
		APIKeyCiphertext: []byte("sk-test"), HeadersJSON: `{"Authorization":"Bearer test"}`, Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig: %v", err)
	}
	if _, err := st.UpsertChannelModel("alpha", store.ChannelModelRecord{Model: "gpt-5", Enabled: false}); err != nil {
		t.Fatalf("UpsertChannelModel: %v", err)
	}

	inventory, err := LoadModelInventory(context.Background(), st, 1, 10)
	if err != nil {
		t.Fatalf("LoadModelInventory() error = %v", err)
	}
	if inventory.Total != 1 || len(inventory.Items) != 1 {
		t.Fatalf("inventory = %+v, want one model", inventory)
	}
	item := inventory.Items[0]
	if item.Model != "gpt-5" || item.ChannelCount != 1 || item.AvailableChannelCount != 0 || item.Status != "disabled" {
		t.Fatalf("item = %+v", item)
	}
	if !reflect.DeepEqual(item.Protocols, []string{"chat_completions"}) {
		t.Fatalf("protocols = %v, want the configured channel surface even while unavailable", item.Protocols)
	}
}

func TestModelInventoryUsesRoutingAvailabilityAndProtocolUnion(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	probeAt := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "live", Name: "live", BaseURL: "https://live.invalid/v1",
		ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible",
		APIKeyCiphertext: []byte("sk-test"), HeadersJSON: `{"Authorization":"Bearer test"}`,
		Enabled: true, LastProbeAt: probeAt, LastProbeStatus: "success",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(live): %v", err)
	}
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "off", Name: "off", BaseURL: "https://off.invalid/v1",
		ProviderPreset: "anthropic", APIType: "messages", ProtocolFamily: "anthropic_messages",
		APIKeyCiphertext: []byte("sk-test"), HeadersJSON: `{"x-api-key":"test"}`,
		Enabled: false,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(off): %v", err)
	}
	if err := st.ReplaceChannelModels("live", []store.ChannelModelRecord{
		{Model: "shared", Source: "manual", Enabled: true},
		// The latest successful sync did not return this discovered model. It
		// stays in the catalogue but the proxy will not route it.
		{Model: "removed", Source: "discovered", Enabled: true, LastProbeAt: probeAt.Add(-time.Hour)},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels(live): %v", err)
	}
	if err := st.ReplaceChannelModels("off", []store.ChannelModelRecord{
		{Model: "shared", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels(off): %v", err)
	}

	inventory, err := LoadModelInventory(context.Background(), st, 1, 10)
	if err != nil {
		t.Fatalf("LoadModelInventory() error = %v", err)
	}
	if inventory.Total != 2 || len(inventory.Items) != 2 {
		t.Fatalf("inventory = %+v, want two models", inventory)
	}
	byModel := map[string]dto.ModelInventoryItem{}
	for _, item := range inventory.Items {
		byModel[item.Model] = item
	}
	shared := byModel["shared"]
	if shared.ChannelCount != 2 || shared.AvailableChannelCount != 1 || shared.Status != "available" {
		t.Fatalf("shared = %+v, want 1 of 2 available", shared)
	}
	// The available channel is OpenAI-compatible; the disabled Anthropic
	// channel's Messages surface must not leak into the badge while it cannot
	// serve the model.
	if !reflect.DeepEqual(shared.Protocols, []string{"chat_completions"}) {
		t.Fatalf("shared protocols = %v", shared.Protocols)
	}
	removed := byModel["removed"]
	if removed.AvailableChannelCount != 0 || removed.Status != "disabled" {
		t.Fatalf("removed = %+v, want the removed discovered model unavailable", removed)
	}
	if !reflect.DeepEqual(removed.Protocols, []string{"chat_completions"}) {
		t.Fatalf("removed protocols = %v", removed.Protocols)
	}
}
