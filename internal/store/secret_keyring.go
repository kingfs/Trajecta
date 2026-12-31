package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The local secret is not a single key any more. A rotation that overwrites the
// only copy before the ciphertext rows are re-encrypted can lose every secret
// when the process dies in between: the key file says "new" while the rows still
// say "old". The keyring keeps every key that may have sealed something, and
// each ciphertext names the key that produced it, so a crash at any point still
// leaves a readable installation.
//
// trace_index.secret remains the active key for compatibility with operators and
// the CLI's export/status commands; trace_index.keys.json is authoritative.
const (
	localSecretKeyringFile = "trace_index.keys.json"
	secretEnvelopeV2       = "tlsec:v2:"
	secretEnvelopePrefix   = "tlsec:"
)

type localKeyEntry struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	CreatedAt string `json:"created_at,omitempty"`
	RetiredAt string `json:"retired_at,omitempty"`
}

type localKeyring struct {
	Version int             `json:"version"`
	Active  string          `json:"active"`
	Keys    []localKeyEntry `json:"keys"`
}

type secretKey struct {
	id   string
	raw  []byte
	aead cipher.AEAD
}

func localKeyID(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:8])
}

func loadOrCreateKeyring(outputDir string) (*localKeyring, error) {
	if strings.TrimSpace(outputDir) == "" {
		outputDir = "."
	}
	keyringPath := filepath.Join(outputDir, localSecretKeyringFile)
	keyPath := filepath.Join(outputDir, localSecretKeyFile)

	ring, err := readKeyring(keyringPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if errors.Is(err, os.ErrNotExist) {
		key, keyErr := readOrCreateLocalSecretKey(keyPath)
		if keyErr != nil {
			return nil, keyErr
		}
		ring = &localKeyring{
			Version: 1,
			Active:  localKeyID(key),
			Keys: []localKeyEntry{{
				ID:        localKeyID(key),
				Key:       base64.RawStdEncoding.EncodeToString(key),
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
			}},
		}
		if err := writeKeyring(keyringPath, ring); err != nil {
			return nil, err
		}
	}
	if err := ring.validate(); err != nil {
		return nil, fmt.Errorf("local keyring %s: %w", keyringPath, err)
	}
	// Heal the compatibility key file when a crash landed between writing the
	// keyring and writing the active key, or the other way around.
	activeRaw, err := ring.activeKey()
	if err != nil {
		return nil, err
	}
	activeEncoded := base64.RawStdEncoding.EncodeToString(activeRaw)
	if encoded, readErr := os.ReadFile(keyPath); readErr != nil || !bytes.Equal(bytes.TrimSpace(encoded), []byte(activeEncoded)) {
		// An older binary only knows trace_index.secret. If its key is not in
		// the keyring yet, keep it as a retired key instead of overwriting it:
		// ciphertext that binary wrote must remain readable.
		if readErr == nil {
			if fileKey, decodeErr := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(encoded))); decodeErr == nil && len(fileKey) == 32 {
				fileID := localKeyID(fileKey)
				known := false
				for _, entry := range ring.Keys {
					if entry.ID == fileID {
						known = true
						break
					}
				}
				if !known {
					ring.Keys = append(ring.Keys, localKeyEntry{
						ID:        fileID,
						Key:       base64.RawStdEncoding.EncodeToString(fileKey),
						CreatedAt: time.Now().UTC().Format(time.RFC3339),
						RetiredAt: time.Now().UTC().Format(time.RFC3339),
					})
					if writeErr := writeKeyring(keyringPath, ring); writeErr != nil {
						return nil, writeErr
					}
				}
			}
		}
		if writeErr := writeLocalSecretKey(keyPath, activeRaw); writeErr != nil {
			return nil, writeErr
		}
	}
	return ring, nil
}

func readKeyring(path string) (*localKeyring, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ring localKeyring
	if err := json.Unmarshal(data, &ring); err != nil {
		return nil, fmt.Errorf("decode keyring: %w", err)
	}
	if err := ring.validate(); err != nil {
		return nil, err
	}
	return &ring, nil
}

func (r *localKeyring) validate() error {
	if r == nil {
		return errors.New("keyring is nil")
	}
	if r.Version != 1 {
		return fmt.Errorf("unsupported keyring version %d", r.Version)
	}
	if len(r.Keys) == 0 {
		return errors.New("keyring has no keys")
	}
	seen := map[string]bool{}
	for _, entry := range r.Keys {
		if entry.ID == "" || seen[entry.ID] {
			return errors.New("keyring has an empty or duplicate key id")
		}
		seen[entry.ID] = true
		key, err := base64.RawStdEncoding.DecodeString(entry.Key)
		if err != nil || len(key) != 32 {
			return fmt.Errorf("keyring key %s is not a 32-byte base64 key", entry.ID)
		}
		if localKeyID(key) != entry.ID {
			return fmt.Errorf("keyring key %s does not match its id", entry.ID)
		}
	}
	if !seen[r.Active] {
		return fmt.Errorf("active key %s is missing", r.Active)
	}
	return nil
}

func (r *localKeyring) activeKey() ([]byte, error) {
	if r == nil {
		return nil, errors.New("keyring is nil")
	}
	for _, entry := range r.Keys {
		if entry.ID != r.Active {
			continue
		}
		key, err := base64.RawStdEncoding.DecodeString(entry.Key)
		if err != nil {
			return nil, err
		}
		if len(key) != 32 {
			return nil, errors.New("active key must be 32 bytes")
		}
		return key, nil
	}
	return nil, fmt.Errorf("active key %s is missing", r.Active)
}

func (r *localKeyring) clone() *localKeyring {
	if r == nil {
		return nil
	}
	out := &localKeyring{Version: r.Version, Active: r.Active}
	out.Keys = append([]localKeyEntry(nil), r.Keys...)
	return out
}

func writeKeyring(path string, ring *localKeyring) error {
	if err := ring.validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ring, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic0600(path, data)
}

func writeLocalSecretKey(path string, key []byte) error {
	return writeFileAtomic0600(path, []byte(base64.RawStdEncoding.EncodeToString(key)+"\n"))
}

// writeFileAtomic0600 writes a new file next to path and renames it into place.
// The rename is atomic, so a reader never sees a half-written keyring.
func writeFileAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, path); err != nil {
		return err
	}
	// The rename itself must survive a power loss, not only the file contents.
	if dirHandle, err := os.Open(dir); err == nil {
		_ = dirHandle.Sync()
		_ = dirHandle.Close()
	}
	return nil
}

func newSecretBoxFromKeyring(ring *localKeyring, keyPath, keyringPath string) (*secretBox, error) {
	if err := ring.validate(); err != nil {
		return nil, err
	}
	box := &secretBox{
		mode:        "encrypted-local",
		keyPath:     keyPath,
		keyringPath: keyringPath,
		keyring:     ring.clone(),
		keys:        make(map[string]*secretKey, len(ring.Keys)),
		activeID:    ring.Active,
	}
	for _, entry := range ring.Keys {
		raw, err := base64.RawStdEncoding.DecodeString(entry.Key)
		if err != nil {
			return nil, err
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		box.keys[entry.ID] = &secretKey{id: entry.ID, raw: raw, aead: aead}
	}
	active := box.keys[ring.Active]
	if active == nil {
		return nil, fmt.Errorf("active key %s is missing", ring.Active)
	}
	box.aead = active.aead
	box.indexKey = append([]byte(nil), active.raw...)
	box.fingerprint = active.id
	return box, nil
}

func (b *secretBox) keyIDs() []string {
	ids := make([]string, 0, len(b.keys))
	for id := range b.keys {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (b *secretBox) openWith(aead cipher.AEAD, payload []byte) ([]byte, error) {
	if aead == nil {
		return nil, errors.New("local key is not available")
	}
	nonceSize := aead.NonceSize()
	if len(payload) < nonceSize {
		return nil, errors.New("encrypted local secret payload is too short")
	}
	nonce, ciphertext := payload[:nonceSize], payload[nonceSize:]
	return aead.Open(nil, nonce, ciphertext, nil)
}

// decryptWithKeyring handles both envelope generations:
//   - v2 names the key id, so rotation is O(1) and audit-friendly;
//   - v1 predates the keyring, so every retained key is tried in turn. AES-GCM
//     authenticates, so a wrong key fails cleanly rather than returning garbage.
func (b *secretBox) decryptWithKeyring(value []byte) ([]byte, error) {
	if b == nil {
		return nil, errors.New("encrypted local secret cannot be decrypted without a local key")
	}
	text := string(value)
	if !strings.HasPrefix(text, secretEnvelopePrefix) {
		return append([]byte(nil), value...), nil
	}
	switch {
	case strings.HasPrefix(text, secretEnvelopeV2):
		rest := strings.TrimPrefix(text, secretEnvelopeV2)
		separator := strings.IndexByte(rest, ':')
		if separator <= 0 {
			return nil, errors.New("encrypted local secret is missing its key id")
		}
		id := rest[:separator]
		payload, err := base64.RawStdEncoding.DecodeString(rest[separator+1:])
		if err != nil {
			return nil, err
		}
		key := b.keys[id]
		if key == nil {
			return nil, fmt.Errorf("encrypted local secret names key %s, which this installation does not have", id)
		}
		return b.openWith(key.aead, payload)
	case strings.HasPrefix(text, secretEnvelopeV1):
		payload, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(text, secretEnvelopeV1))
		if err != nil {
			return nil, err
		}
		if plain, err := b.openWith(b.aead, payload); err == nil {
			return plain, nil
		}
		for _, id := range b.keyIDs() {
			if id == b.activeID {
				continue
			}
			if plain, err := b.openWith(b.keys[id].aead, payload); err == nil {
				return plain, nil
			}
		}
		return nil, errors.New("encrypted local secret cannot be opened by any retained key")
	default:
		return nil, fmt.Errorf("unsupported local secret envelope %q", text[:min(len(text), len(secretEnvelopePrefix)+4)])
	}
}

// reencryptMaskAuditsTx rewrites every encrypted audit value with the new
// active key. The rows are selected and updated in the rotation transaction, so
// a failure leaves the old ciphertext in place; the old key stays in the
// keyring either way.
func (s *Store) reencryptMaskAuditsTx(tx *sql.Tx, previous, next *secretBox) error {
	rows, err := tx.Query(`SELECT id, original_value, stand_in_value FROM credential_mask_audits WHERE storage_mode = 'encrypted-local'`)
	if err != nil {
		return err
	}
	type auditRow struct {
		id       string
		original string
		standIn  string
	}
	var pending []auditRow
	for rows.Next() {
		var row auditRow
		if err := rows.Scan(&row.id, &row.original, &row.standIn); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, row := range pending {
		original, err := previous.decryptSecretBytes([]byte(row.original))
		if err != nil {
			return fmt.Errorf("decrypt audit %s original: %w", row.id, err)
		}
		standIn, err := previous.decryptSecretBytes([]byte(row.standIn))
		if err != nil {
			return fmt.Errorf("decrypt audit %s stand-in: %w", row.id, err)
		}
		sealedOriginal, err := next.encryptSecretBytes(original)
		if err != nil {
			return err
		}
		sealedStandIn, err := next.encryptSecretBytes(standIn)
		if err != nil {
			return err
		}
		if _, err := s.execTx(tx, `UPDATE credential_mask_audits SET original_value = ?, stand_in_value = ? WHERE id = ?`,
			string(sealedOriginal), string(sealedStandIn), row.id); err != nil {
			return err
		}
	}
	return s.reencryptMaskAuditPendingTx(tx, previous, next)
}

// reencryptMaskAuditPendingTx opens and re-seals the pending rows of the
// credential mask audit ledger in the same rotation transaction. A pending row
// that survived a crash before rotation must stay readable once the worker (or
// the event consumer) finally writes the final row.
func (s *Store) reencryptMaskAuditPendingTx(tx *sql.Tx, previous, next *secretBox) error {
	rows, err := tx.Query(`SELECT trace_id, event_index, original_value, stand_in_value FROM credential_mask_audit_pending WHERE storage_mode = 'encrypted-local'`)
	if err != nil {
		return err
	}
	type pendingRow struct {
		traceID    string
		eventIndex int
		original   string
		standIn    string
	}
	var pending []pendingRow
	for rows.Next() {
		var row pendingRow
		if err := rows.Scan(&row.traceID, &row.eventIndex, &row.original, &row.standIn); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, row := range pending {
		original, err := previous.decryptSecretBytes([]byte(row.original))
		if err != nil {
			return fmt.Errorf("decrypt pending mask audit %s/%d original: %w", row.traceID, row.eventIndex, err)
		}
		standIn, err := previous.decryptSecretBytes([]byte(row.standIn))
		if err != nil {
			return fmt.Errorf("decrypt pending mask audit %s/%d stand-in: %w", row.traceID, row.eventIndex, err)
		}
		sealedOriginal, err := next.encryptSecretBytes(original)
		if err != nil {
			return err
		}
		sealedStandIn, err := next.encryptSecretBytes(standIn)
		if err != nil {
			return err
		}
		if _, err := s.execTx(tx, `UPDATE credential_mask_audit_pending SET original_value = ?, stand_in_value = ? WHERE trace_id = ? AND event_index = ?`,
			string(sealedOriginal), string(sealedStandIn), row.traceID, row.eventIndex); err != nil {
			return err
		}
	}
	return nil
}
