package query

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/redaction"
	"github.com/kingfs/Trajecta/internal/store"
)

func TestLoadChannelListSanitizesLegacyHintsAndRecomputesReadableKeys(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	longKey := "sk-primary-long-key"
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "long", Name: "Long", BaseURL: "https://long.example/v1", Enabled: true,
		APIKeyCiphertext: []byte(longKey), APIKeyHint: "sk-raw",
	}); err != nil {
		t.Fatalf("upsert long channel: %v", err)
	}
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "legacy", Name: "Legacy", BaseURL: "https://legacy.example/v1", Enabled: true,
		APIKeyHint: "sk-raw",
	}); err != nil {
		t.Fatalf("upsert legacy channel: %v", err)
	}

	response, err := LoadChannelListLegacy(context.Background(), st, "all", false, time.UTC)
	if err != nil {
		t.Fatalf("LoadChannelListLegacy() error = %v", err)
	}
	byID := make(map[string]ChannelListLegacyItem, len(response.Items))
	for _, item := range response.Items {
		byID[item.ID] = item
	}
	if got := byID["long"].APIKeyHint; got != redaction.APIKeyHint(longKey) {
		t.Fatalf("readable channel hint = %q, want recomputed %q", got, redaction.APIKeyHint(longKey))
	}
	if got := byID["legacy"].APIKeyHint; got != strings.Repeat("*", len("sk-raw")) {
		t.Fatalf("legacy raw hint = %q, want masked stars", got)
	}
	if strings.Contains(byID["legacy"].APIKeyHint, "sk-raw") || strings.Contains(byID["long"].APIKeyHint, "sk-raw") {
		t.Fatal("list response leaked a raw or stale stored hint")
	}
}
