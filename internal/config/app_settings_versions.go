package config

import (
	"encoding/json"
	"fmt"
)

// AppSettingSpec registers one application-database setting: its current
// payload version and the validator a write must pass. A key that is not
// registered cannot be written, so a new setting cannot ship without a shape
// check and a version story.
type AppSettingSpec struct {
	Version int
	// Validate checks the payload of the current version when it is written and
	// every migrated payload before it is decoded.
	Validate func(payload []byte) error
	// Migrate upgrades an older payload to Version. Nil means the payload shape
	// did not change between 0 and 1.
	Migrate func(payload []byte) ([]byte, error)
}

func appSettingJSONObject(payload []byte) error {
	var value map[string]any
	if err := json.Unmarshal(payload, &value); err != nil {
		return fmt.Errorf("payload must be a JSON object: %w", err)
	}
	if value == nil {
		return fmt.Errorf("payload must be a JSON object")
	}
	return nil
}

func appSettingAnyJSON(payload []byte) error {
	if !json.Valid(payload) {
		return fmt.Errorf("payload must be valid JSON")
	}
	return nil
}

// appSettingSpecs registers every setting the application writes. The count is
// asserted by TestAppSettingsRegistry, so adding a key without a spec fails.
var appSettingSpecs = map[string]AppSettingSpec{
	"analysis.queue":       {Version: 1, Validate: appSettingJSONObject},
	"analysis.backfill":    {Version: 1, Validate: appSettingJSONObject},
	"telemetry.install_id": {Version: 1, Validate: appSettingAnyJSON},
	"rates.alerts":         {Version: 1, Validate: appSettingJSONObject},
	"channels.initialized": {Version: 1, Validate: appSettingAnyJSON},
	"routing.settings":     {Version: 1, Validate: appSettingJSONObject},
	"plugins.channels":     {Version: 1, Validate: appSettingJSONObject},
	"plugins.detectors":    {Version: 1, Validate: appSettingJSONObject},
	"network.proxy":        {Version: 1, Validate: appSettingJSONObject},
	"responses.function_executors.config_snapshot":                  {Version: 1, Validate: appSettingJSONObject},
	"system_events.credential_mask_visibility_repaired_v1":          {Version: 1, Validate: appSettingAnyJSON},
	"system_events.credential_mask_occurrence_states_backfilled_v1": {Version: 1, Validate: appSettingAnyJSON},
}

// AppSettingSpecFor returns the registration for a key.
func AppSettingSpecFor(key string) (AppSettingSpec, bool) {
	spec, ok := appSettingSpecs[key]
	return spec, ok
}

// AppSettingKeys returns the registered keys in map iteration order; callers
// that display them sort.
func AppSettingKeys() []string {
	keys := make([]string, 0, len(appSettingSpecs))
	for key := range appSettingSpecs {
		keys = append(keys, key)
	}
	return keys
}

// MigrateAppSettingPayload upgrades a payload written at an older version. A
// version newer than this binary is rejected instead of being misread.
func MigrateAppSettingPayload(key string, version int, payload []byte) ([]byte, int, error) {
	spec, ok := appSettingSpecs[key]
	if !ok {
		return nil, 0, fmt.Errorf("setting %q is not registered; add it to app_settings_versions.go", key)
	}
	if version > spec.Version {
		return nil, 0, fmt.Errorf("setting %q has version %d, newer than the supported version %d", key, version, spec.Version)
	}
	if version == spec.Version {
		return payload, spec.Version, nil
	}
	if spec.Migrate != nil {
		migrated, err := spec.Migrate(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("migrate setting %q from version %d: %w", key, version, err)
		}
		payload = migrated
	}
	if spec.Validate != nil {
		if err := spec.Validate(payload); err != nil {
			return nil, 0, fmt.Errorf("setting %q after migration: %w", key, err)
		}
	}
	return payload, spec.Version, nil
}
