package config

import "testing"

func TestAppSettingsRegistry(t *testing.T) {
	if got := len(AppSettingKeys()); got != 13 {
		t.Fatalf("registered settings = %d, want 13", got)
	}
	for _, key := range AppSettingKeys() {
		spec, ok := AppSettingSpecFor(key)
		if !ok || spec.Version < 1 || spec.Validate == nil {
			t.Fatalf("setting %q is not fully registered: %+v", key, spec)
		}
	}
	if _, ok := AppSettingSpecFor("not.registered"); ok {
		t.Fatal("unknown key resolved to a spec")
	}
}
