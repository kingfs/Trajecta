package store

import (
	"encoding/base64"
	"testing"
)

// TestInterruptedRotationKeepsOldCiphertextReadable simulates the exact crash
// window the old single-key rotation had: the new key is active on disk, the
// rows still carry the old key's envelope, and the process dies before
// re-encryption. Reopening the store must still read the channel secret because
// the keyring retains the old key.
func TestInterruptedRotationKeepsOldCiphertextReadable(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
		ID:               "openai-primary",
		Name:             "OpenAI Primary",
		BaseURL:          "https://api.openai.com/v1",
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-crash-window"),
		Enabled:          true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	ring, err := readKeyring(st.secrets.keyringPath)
	if err != nil {
		t.Fatalf("readKeyring() error = %v", err)
	}
	oldActive := ring.Active
	newKey := make([]byte, 32)
	for i := range newKey {
		newKey[i] = byte(i + 1)
	}
	newID := localKeyID(newKey)
	ring.Keys = append(ring.Keys, localKeyEntry{ID: newID, Key: base64Key(newKey)})
	ring.Active = newID
	if err := writeKeyring(st.secrets.keyringPath, ring); err != nil {
		t.Fatalf("writeKeyring() error = %v", err)
	}
	// Deliberately do not rewrite trace_index.secret and do not re-encrypt rows.
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("reopen error = %v", err)
	}
	defer reopened.Close()
	if reopened.secrets.activeID != newID {
		t.Fatalf("active key = %q, want the keyring's new key %q", reopened.secrets.activeID, newID)
	}
	record, err := reopened.GetChannelConfig("openai-primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() after interrupted rotation error = %v", err)
	}
	if string(record.APIKeyCiphertext) != "sk-crash-window" {
		t.Fatalf("api key after interrupted rotation = %q", string(record.APIKeyCiphertext))
	}
	if reopened.SecretStatus().Fingerprint != newID {
		t.Fatalf("status fingerprint = %q, want %q", reopened.SecretStatus().Fingerprint, newID)
	}
	if oldActive == newID {
		t.Fatal("test did not change the active key")
	}
}

func TestRepeatedRotationKeepsEarlierEnvelopeReadable(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
		ID:               "primary",
		Name:             "Primary",
		BaseURL:          "https://api.example.com/v1",
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-two-rotations"),
		Enabled:          true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := st.RotateLocalSecretKey(); err != nil {
			t.Fatalf("RotateLocalSecretKey() #%d error = %v", i+1, err)
		}
	}
	record, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if string(record.APIKeyCiphertext) != "sk-two-rotations" {
		t.Fatalf("api key after two rotations = %q", string(record.APIKeyCiphertext))
	}
	ring, err := readKeyring(st.secrets.keyringPath)
	if err != nil {
		t.Fatalf("readKeyring() error = %v", err)
	}
	if len(ring.Keys) != 3 {
		t.Fatalf("keyring keys = %d, want 3 (initial + two rotations)", len(ring.Keys))
	}
}

func base64Key(key []byte) string {
	return base64.RawStdEncoding.EncodeToString(key)
}
