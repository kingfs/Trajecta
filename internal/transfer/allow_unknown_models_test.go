package transfer

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAllowUnknownModelsNotTransported(t *testing.T) {
	// A new bundle must not carry the retired column.
	encoded, err := json.Marshal(channelConfigRow{ID: "ch-1", Name: "alpha"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "allow_unknown_models") {
		t.Fatalf("new bundle still carries allow_unknown_models: %s", encoded)
	}

	// An older bundle that carries it must still decode; the importer ignores
	// the value and records a warning.
	var legacy channelConfigRow
	if err := json.Unmarshal([]byte(`{"id":"ch-1","name":"alpha","allow_unknown_models":true}`), &legacy); err != nil {
		t.Fatalf("legacy bundle decode: %v", err)
	}
	if !legacy.AllowUnknownModels {
		t.Fatal("legacy allow_unknown_models was not decoded")
	}
}
