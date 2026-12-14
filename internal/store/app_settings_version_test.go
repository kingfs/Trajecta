package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppSettingsVersion(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	// A legacy row has version 0 and no version column value; reading it must
	// succeed and upgrade the row in place.
	if _, err := st.db.ExecContext(ctx, `INSERT INTO app_settings (setting_key, value_json, version, updated_at)
		VALUES ('routing.settings', '{"responses_strategy":"native_only"}', 0, ?)`, time.Now().UTC()); err != nil {
		t.Fatalf("seed legacy setting: %v", err)
	}
	var loaded map[string]string
	found, err := st.LoadAppSettingJSON(ctx, "routing.settings", &loaded)
	if err != nil || !found {
		t.Fatalf("LoadAppSettingJSON(legacy) = %v, %v", found, err)
	}
	if loaded["responses_strategy"] != "native_only" {
		t.Fatalf("loaded = %+v", loaded)
	}
	var version int
	if err := st.db.QueryRowContext(ctx, `SELECT version FROM app_settings WHERE setting_key = 'routing.settings'`).Scan(&version); err != nil {
		t.Fatalf("read version: %v", err)
	}
	if version != 1 {
		t.Fatalf("legacy row was not upgraded, version = %d", version)
	}

	// A payload from a newer binary is rejected instead of being misread.
	if _, err := st.db.ExecContext(ctx, `INSERT INTO app_settings (setting_key, value_json, version, updated_at)
		VALUES ('tls.certificate', '{}', 99, ?)`, time.Now().UTC()); err != nil {
		t.Fatalf("seed future setting: %v", err)
	}
	var ignored map[string]any
	if _, err := st.LoadAppSettingJSON(ctx, "tls.certificate", &ignored); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("future version error = %v", err)
	}

	// Writes must go through a registered key and its validator.
	if err := st.SaveAppSettingJSON(ctx, "not.registered", map[string]string{"a": "b"}); err == nil {
		t.Fatal("unregistered key was written")
	}
	if err := st.SaveAppSettingJSON(ctx, "routing.settings", "not-an-object"); err == nil {
		t.Fatal("payload failing the registered validator was written")
	}
	if err := st.SaveAppSettingJSON(ctx, "routing.settings", map[string]string{"responses_strategy": "native_only"}); err != nil {
		t.Fatalf("SaveAppSettingJSON(registered) error = %v", err)
	}
}
