package query

import (
	"context"
	"path/filepath"
	"testing"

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
}
