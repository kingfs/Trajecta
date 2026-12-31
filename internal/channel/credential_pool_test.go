package channel

import (
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestRuntimeTargetsProjectsPrimaryAndExtraCredentials(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "pool-channel",
		Name:             "Pool",
		Enabled:          true,
		BaseURL:          "https://openrouter.ai/api/v1",
		ProviderPreset:   "openrouter",
		Plan:             "",
		APIType:          "chat_completions",
		APIKeyCiphertext: []byte("sk-primary"),
		HeadersJSON:      "{}",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	// No extras yet: the channel keeps the historical single target shape.
	targets, err := NewService(st).RuntimeTargets()
	if err != nil {
		t.Fatalf("RuntimeTargets() error = %v", err)
	}
	if len(targets) != 1 || targets[0].ID != "pool-channel" || len(targets[0].Credentials) != 0 {
		t.Fatalf("single-key targets = %+v, want legacy single target", targets)
	}

	enabled := true
	for _, record := range []store.ChannelCredentialRecord{
		{ChannelID: "pool-channel", ID: "second", Name: "Second", APIKeyCiphertext: []byte("sk-second"), APIKeyHint: "sk-...cond", Enabled: true, Position: 0},
		{ChannelID: "pool-channel", ID: "third", Name: "Third", APIKeyCiphertext: []byte("sk-third"), APIKeyHint: "sk-...hird", Enabled: enabled, Position: 1},
	} {
		if _, err := st.CreateChannelCredential(record); err != nil {
			t.Fatalf("CreateChannelCredential(%q) error = %v", record.ID, err)
		}
	}
	targets, err = NewService(st).RuntimeTargets()
	if err != nil {
		t.Fatalf("RuntimeTargets() with extras error = %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %d, want one channel target carrying credentials", len(targets))
	}
	credentials := targets[0].Credentials
	if len(credentials) != 3 {
		t.Fatalf("credentials = %+v, want primary + two extras", credentials)
	}
	if credentials[0].ID != "default" || credentials[0].ApiKey != "sk-primary" {
		t.Fatalf("primary credential = %+v, want default sk-primary", credentials[0])
	}
	if credentials[1].ID != "second" || credentials[1].Name != "Second" || credentials[1].ApiKey != "sk-second" ||
		credentials[2].ID != "third" || credentials[2].ApiKey != "sk-third" {
		t.Fatalf("extra credentials = %+v, want ordered second, third", credentials[1:])
	}
	if credentials[1].Enabled == nil || !*credentials[1].Enabled || credentials[2].Enabled == nil || !*credentials[2].Enabled {
		t.Fatalf("credential enabled flags = %+v, want enabled", credentials)
	}
	if targets[0].Upstream.Plan != "" || targets[0].Upstream.ProviderPreset != "openrouter" {
		t.Fatalf("upstream plan/preset = %q/%q", targets[0].Upstream.Plan, targets[0].Upstream.ProviderPreset)
	}
}
