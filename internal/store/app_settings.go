package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kingfs/Trajecta/internal/config"
)

func (s *Store) SaveAppSettingJSON(ctx context.Context, key string, value any) error {
	if s == nil || s.db == nil {
		return errorsNewStoreClosed()
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("setting key is required")
	}
	spec, ok := config.AppSettingSpecFor(key)
	if !ok {
		return fmt.Errorf("setting %q is not registered; add it to app_settings_versions.go", key)
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal app setting %q: %w", key, err)
	}
	if spec.Validate != nil {
		if err := spec.Validate(payload); err != nil {
			return fmt.Errorf("validate app setting %q: %w", key, err)
		}
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO app_settings (setting_key, value_json, version, updated_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(setting_key) DO UPDATE SET
			value_json = excluded.value_json,
			version = excluded.version,
			updated_at = excluded.updated_at
		WHERE app_settings.version <= excluded.version`, key, string(payload), spec.Version)
	if err != nil {
		return fmt.Errorf("save app setting %q: %w", key, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("save app setting %q: %w", key, err)
	}
	if affected == 0 {
		// The row exists at a version this binary does not understand. Never
		// overwrite it with an older payload shape.
		return fmt.Errorf("setting %q has a newer version than the supported version %d", key, spec.Version)
	}
	return nil
}

func (s *Store) LoadAppSettingJSON(ctx context.Context, key string, out any) (bool, error) {
	if s == nil || s.db == nil {
		return false, errorsNewStoreClosed()
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return false, errors.New("setting key is required")
	}
	if out == nil {
		return false, errors.New("setting output is required")
	}
	var raw string
	var version int
	if err := s.db.QueryRowContext(ctx, `SELECT value_json, version FROM app_settings WHERE setting_key = ?`, key).Scan(&raw, &version); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("load app setting %q: %w", key, err)
	}
	migrated, currentVersion, err := config.MigrateAppSettingPayload(key, version, []byte(raw))
	if err != nil {
		return false, err
	}
	if currentVersion != version {
		// Legacy row (version 0): persist the upgraded payload so the next read
		// takes the fast path. Guard on the version and payload we actually
		// read: another writer may have upgraded or replaced the row in the
		// meantime, and a read must never clobber that write.
		if _, err := s.db.ExecContext(ctx, `UPDATE app_settings SET value_json = ?, version = ? WHERE setting_key = ? AND version = ? AND value_json = ?`,
			string(migrated), currentVersion, key, version, raw); err != nil {
			return false, fmt.Errorf("upgrade app setting %q: %w", key, err)
		}
	}
	raw = string(migrated)
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		return false, fmt.Errorf("decode app setting %q: %w", key, err)
	}
	return true, nil
}

// DeleteAppSetting removes one app setting and reports whether a row existed.
func (s *Store) DeleteAppSetting(ctx context.Context, key string) (bool, error) {
	if s == nil || s.db == nil {
		return false, errorsNewStoreClosed()
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return false, errors.New("setting key is required")
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE setting_key = ?`, key)
	if err != nil {
		return false, fmt.Errorf("delete app setting %q: %w", key, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete app setting %q: %w", key, err)
	}
	return affected > 0, nil
}

// InstallIDKey names the app_settings row that holds this deployment's
// anonymous install id.
const InstallIDKey = "telemetry.install_id"

// LoadOrCreateInstallID returns a stable, random identifier for this
// deployment, creating one the first time it is asked for.
//
// It exists because the thing worth counting is an installation, not a browser:
// one Monitor is routinely opened by several people, and a per-browser id would
// report five installs for one deployment. The id is generated here rather than
// in the page so that every browser behind this database reports the same one,
// which lets a collector count distinct ids.
//
// It is not a secret and it identifies nobody: it is sixteen random bytes, it is
// never derived from the machine, the database or the operator, and deleting the
// row simply makes the next call generate a new one.
func (s *Store) LoadOrCreateInstallID(ctx context.Context) (string, error) {
	var existing string
	found, err := s.LoadAppSettingJSON(ctx, InstallIDKey, &existing)
	if err != nil {
		return "", err
	}
	if found {
		if trimmed := strings.TrimSpace(existing); trimmed != "" {
			return trimmed, nil
		}
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate install id: %w", err)
	}
	created := hex.EncodeToString(buf)
	if err := s.SaveAppSettingJSON(ctx, InstallIDKey, created); err != nil {
		return "", err
	}
	return created, nil
}
