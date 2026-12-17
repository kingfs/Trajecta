package store

import (
	"database/sql"
	"testing"
)

func TestChannelModelSupportsImageTriState(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	yes := 1
	created, err := st.UpsertChannelModel("openai-primary", ChannelModelRecord{
		Model:         "gpt-5",
		Enabled:       true,
		SupportsImage: &yes,
	})
	if err != nil {
		t.Fatalf("UpsertChannelModel() error = %v", err)
	}
	if created.SupportsImage == nil || *created.SupportsImage != 1 {
		t.Fatalf("created supports_image = %v, want 1", created.SupportsImage)
	}

	cleared, err := st.UpdateChannelModelProfile("openai-primary", "gpt-5", ChannelModelProfilePatch{ClearSupportsImage: true})
	if err != nil {
		t.Fatalf("UpdateChannelModelProfile(clear) error = %v", err)
	}
	if cleared.SupportsImage != nil {
		t.Fatalf("cleared supports_image = %v, want nil (inherit)", *cleared.SupportsImage)
	}

	disabledValue := false
	disabled, err := st.UpdateChannelModelProfile("openai-primary", "gpt-5", ChannelModelProfilePatch{SupportsImage: &disabledValue})
	if err != nil {
		t.Fatalf("UpdateChannelModelProfile(disable) error = %v", err)
	}
	if disabled.SupportsImage == nil || *disabled.SupportsImage != 0 {
		t.Fatalf("disabled supports_image = %v, want 0", disabled.SupportsImage)
	}
}

func TestChannelModelSupportsImageSQLiteUpgrade(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	if _, err := st.db.Exec(`ALTER TABLE channel_models DROP COLUMN supports_image`); err != nil {
		t.Fatalf("ALTER TABLE DROP COLUMN supports_image error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	upgraded, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore(upgrade) error = %v", err)
	}
	defer upgraded.Close()

	rows, err := upgraded.db.Query(`PRAGMA table_info(channel_models)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(channel_models) error = %v", err)
	}
	defer rows.Close()

	found := false
	for rows.Next() {
		var (
			cid        int
			name       string
			typ        string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultVal, &pk); err != nil {
			t.Fatalf("rows.Scan() error = %v", err)
		}
		if name == "supports_image" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows.Err() error = %v", err)
	}
	if !found {
		t.Fatal("supports_image missing after SQLite schema upgrade")
	}
}
