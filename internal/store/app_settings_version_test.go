package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
	"github.com/kingfs/Trajecta/internal/config"
)

func TestAppSettingsVersion(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 2, 2)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	assertAppSettingsVersion(t, st)
}

func TestAppSettingsVersionPostgres(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}
	st, err := NewWithDatabaseOptions(t.TempDir(), "postgres", dsn, 2, 2, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("NewWithDatabaseOptions(postgres) error = %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.db.ExecContext(context.Background(),
			`DELETE FROM app_settings WHERE setting_key IN ('routing.settings', 'rates.alerts')`)
		_ = st.Close()
	})
	assertAppSettingsVersion(t, st)
}

func assertAppSettingsVersion(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()
	// The Postgres integration test shares one database across runs; remove the
	// two fixed keys this test owns before seeding its legacy and future rows.
	if _, err := st.db.ExecContext(ctx,
		`DELETE FROM app_settings WHERE setting_key IN ('routing.settings', 'rates.alerts')`); err != nil {
		t.Fatalf("clear app settings: %v", err)
	}

	// A legacy row has version 0; reading it must succeed and upgrade the row
	// in place.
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
		VALUES ('rates.alerts', '{}', 99, ?)`, time.Now().UTC()); err != nil {
		t.Fatalf("seed future setting: %v", err)
	}
	var ignored map[string]any
	if _, err := st.LoadAppSettingJSON(ctx, "rates.alerts", &ignored); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("future version error = %v", err)
	}
	// A write must not downgrade a row written by a newer binary either.
	if err := st.SaveAppSettingJSON(ctx, "rates.alerts", map[string]string{"enabled": "true"}); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("future version write error = %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT version FROM app_settings WHERE setting_key = 'rates.alerts'`).Scan(&version); err != nil {
		t.Fatalf("read future version: %v", err)
	}
	if version != 99 {
		t.Fatalf("future row was overwritten, version = %d", version)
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
	if err := st.db.QueryRowContext(ctx, `SELECT version FROM app_settings WHERE setting_key = 'routing.settings'`).Scan(&version); err != nil {
		t.Fatalf("read saved version: %v", err)
	}
	if version != 1 {
		t.Fatalf("saved version = %d, want 1", version)
	}
}

func TestResponsesFunctionExecutorSnapshotUsesAppSettingVersion(t *testing.T) {
	st := configTransactionTestStore(t)
	ctx := context.Background()

	if err := st.SaveResponsesFunctionExecutorConfigSnapshot(ctx, config.ResponsesFunctionExecutorConfig{
		Enabled: true,
		Timeout: 7 * time.Second,
	}); err != nil {
		t.Fatalf("SaveResponsesFunctionExecutorConfigSnapshot() error = %v", err)
	}

	var version int
	if err := st.db.QueryRowContext(ctx,
		`SELECT version FROM app_settings WHERE setting_key = ?`,
		responsesFunctionExecutorConfigSnapshotKey).Scan(&version); err != nil {
		t.Fatalf("read snapshot version: %v", err)
	}
	if version != 1 {
		t.Fatalf("snapshot version = %d, want 1", version)
	}

	got, ok, err := st.LoadResponsesFunctionExecutorConfigSnapshot(ctx)
	if err != nil || !ok {
		t.Fatalf("LoadResponsesFunctionExecutorConfigSnapshot() = %v, %v", ok, err)
	}
	if !got.Enabled || got.Timeout != 7*time.Second {
		t.Fatalf("loaded snapshot = %+v", got)
	}
}
