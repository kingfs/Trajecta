package transfer

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestImportChannelModelSupportsImage(t *testing.T) {
	source := newFixture(t)
	if _, err := source.store.TransferExec(context.Background(),
		`UPDATE channel_models SET supports_image = 1 WHERE channel_id = ? AND model = ?`,
		source.channelID, "gpt-office"); err != nil {
		t.Fatalf("set source supports_image: %v", err)
	}

	bundle := filepath.Join(t.TempDir(), "supports-image.tar")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: bundle, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	t.Run("fresh target keeps the value", func(t *testing.T) {
		target := newTargetStore(t)
		importOnce(t, target, bundle)

		var got any
		if err := target.TransferQueryRow(context.Background(),
			`SELECT supports_image FROM channel_models WHERE model = ?`, "gpt-office").
			Scan(&got); err != nil {
			t.Fatalf("read imported supports_image: %v", err)
		}
		if value := ptrInt64(got); value == nil || *value != 1 {
			t.Fatalf("imported supports_image = %v, want 1", value)
		}
	})

	t.Run("existing NULL is filled", func(t *testing.T) {
		target := newTargetStore(t)
		createTargetChannelAndModel(t, target, nil)
		importOnce(t, target, bundle)

		var got any
		if err := target.TransferQueryRow(context.Background(),
			`SELECT supports_image FROM channel_models WHERE channel_id = ? AND model = ?`,
			"home-channel", "gpt-office").Scan(&got); err != nil {
			t.Fatalf("read merged supports_image: %v", err)
		}
		if value := ptrInt64(got); value == nil || *value != 1 {
			t.Fatalf("merged supports_image = %v, want 1", value)
		}
	})

	t.Run("existing explicit value is preserved", func(t *testing.T) {
		target := newTargetStore(t)
		disabled := 0
		createTargetChannelAndModel(t, target, &disabled)
		importOnce(t, target, bundle)

		var got any
		if err := target.TransferQueryRow(context.Background(),
			`SELECT supports_image FROM channel_models WHERE channel_id = ? AND model = ?`,
			"home-channel", "gpt-office").Scan(&got); err != nil {
			t.Fatalf("read merged supports_image: %v", err)
		}
		if value := ptrInt64(got); value == nil || *value != 0 {
			t.Fatalf("merged supports_image = %v, want 0", value)
		}
	})
}

func createTargetChannelAndModel(t *testing.T, target *store.Store, supportsImage *int) {
	t.Helper()
	if _, err := target.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "home-channel",
		Name:             "Home",
		BaseURL:          "https://api.example.com/v1",
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-office-secret"),
		Enabled:          true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if _, err := target.UpsertChannelModel("home-channel", store.ChannelModelRecord{
		Model:         "gpt-office",
		DisplayName:   "GPT Office",
		Source:        "manual",
		Enabled:       true,
		SupportsImage: supportsImage,
	}); err != nil {
		t.Fatalf("UpsertChannelModel() error = %v", err)
	}
}
