package channel

import (
	"context"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestRuntimeTargetsTolerantSkipsOnlyUnreadableExtraCredential(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "pool",
		Name:             "Pool",
		Enabled:          true,
		BaseURL:          "https://example.invalid/v1",
		ProviderPreset:   "openrouter",
		APIType:          "chat_completions",
		APIKeyCiphertext: []byte("sk-primary"),
		HeadersJSON:      "{}",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	for _, credential := range []store.ChannelCredentialRecord{
		{ChannelID: "pool", ID: "good", Name: "Good", APIKeyCiphertext: []byte("sk-good-extra"), APIKeyHint: "sk-...good", Enabled: true, Position: 0},
		{ChannelID: "pool", ID: "bad", Name: "Bad", APIKeyCiphertext: []byte("sk-bad-extra"), APIKeyHint: "sk-...bad", Enabled: true, Position: 1},
	} {
		if _, err := st.CreateChannelCredential(credential); err != nil {
			t.Fatalf("CreateChannelCredential(%q) error = %v", credential.ID, err)
		}
	}
	// Simulate one unreadable row without changing the healthy rows.
	if _, err := st.EntClient().ExecContext(context.Background(),
		`UPDATE channel_credentials SET api_key_ciphertext = ? WHERE channel_id = ? AND id = ?`,
		[]byte("tlsec:v2:missing-key:AAAA"), "pool", "bad"); err != nil {
		t.Fatalf("corrupt credential key: %v", err)
	}
	if _, err := NewService(st).RuntimeTargets(); err == nil {
		t.Fatal("RuntimeTargets() succeeded with an unreadable extra credential, want the normal path to fail")
	}
	targets, err := NewService(st).RuntimeTargetsTolerant()
	if err != nil {
		t.Fatalf("RuntimeTargetsTolerant() error = %v", err)
	}
	if len(targets) != 1 || targets[0].ID != "pool" {
		t.Fatalf("targets = %+v, want one pool channel", targets)
	}
	credentials := targets[0].Credentials
	if len(credentials) != 2 {
		t.Fatalf("credentials = %+v, want primary and the one readable extra", credentials)
	}
	if credentials[0].ID != "default" || credentials[0].ApiKey != "sk-primary" ||
		credentials[1].ID != "good" || credentials[1].ApiKey != "sk-good-extra" {
		t.Fatalf("credentials = %+v, want default plus good", credentials)
	}
}
