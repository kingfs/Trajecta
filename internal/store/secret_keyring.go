package store

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kingfs/Trajecta/ent/dao/channelconfig"
	"io"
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
	return nil
}

func newLocalSecretBox(outputDir string) (*secretBox, error) {
	if strings.TrimSpace(outputDir) == "" {
		outputDir = "."
	}
	keyPath := filepath.Join(outputDir, localSecretKeyFile)
	keyringPath := filepath.Join(outputDir, localSecretKeyringFile)
	ring, err := loadOrCreateKeyring(outputDir)
	if err != nil {
		return nil, err
	}
	return newSecretBoxFromKeyring(ring, keyPath, keyringPath)
}

func readOrCreateLocalSecretKey(keyPath string) ([]byte, error) {
	key, err := os.ReadFile(keyPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		key = make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, err
		}
		encoded := []byte(base64.RawStdEncoding.EncodeToString(key) + "\n")
		if err := os.WriteFile(keyPath, encoded, 0o600); err != nil {
			return nil, err
		}
	} else {
		decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(key)))
		if err != nil {
			return nil, fmt.Errorf("decode local secret key: %w", err)
		}
		key = decoded
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("local secret key must be 32 bytes, got %d", len(key))
	}
	return key, nil
}

func (b *secretBox) encryptSecretBytes(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, nil
	}
	if bytes.HasPrefix(plaintext, []byte(secretEnvelopePrefix)) {
		return append([]byte(nil), plaintext...), nil
	}
	if b == nil || b.aead == nil {
		return append([]byte(nil), plaintext...), nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := b.aead.Seal(nil, nonce, plaintext, nil)
	payload := append(nonce, sealed...)
	out := secretEnvelopeV2 + b.activeID + ":" + base64.RawStdEncoding.EncodeToString(payload)
	return []byte(out), nil
}

func (b *secretBox) decryptSecretBytes(value []byte) ([]byte, error) {
	if len(value) == 0 {
		return nil, nil
	}
	return b.decryptWithKeyring(value)
}

func (s *Store) SecretStorageMode() string {
	if s == nil || s.secrets == nil || s.secrets.aead == nil {
		return "plaintext-local"
	}
	return s.secrets.mode
}

func (s *Store) SecretStatus() SecretStatus {
	status := SecretStatus{
		Mode: s.SecretStorageMode(),
	}
	if s == nil || s.secrets == nil {
		status.Error = "secret box is not configured"
		return status
	}
	status.KeyPath = s.secrets.keyPath
	status.Fingerprint = s.secrets.fingerprint
	if strings.TrimSpace(status.KeyPath) == "" {
		status.Readable = s.secrets.aead != nil
		return status
	}
	key, err := readLocalSecretKey(status.KeyPath)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Exists = true
	status.Readable = true
	sum := sha256.Sum256(key)
	status.Fingerprint = hex.EncodeToString(sum[:8])
	return status
}

func (s *Store) ExportLocalSecretKey() ([]byte, SecretStatus, error) {
	status := s.SecretStatus()
	if strings.TrimSpace(status.KeyPath) == "" {
		return nil, status, errors.New("local secret key path is not configured")
	}
	key, err := readLocalSecretKey(status.KeyPath)
	if err != nil {
		return nil, status, err
	}
	encoded := []byte(base64.RawStdEncoding.EncodeToString(key) + "\n")
	status.Exists = true
	status.Readable = true
	sum := sha256.Sum256(key)
	status.Fingerprint = hex.EncodeToString(sum[:8])
	return encoded, status, nil
}

func (s *Store) RotateLocalSecretKey() (SecretRotationResult, error) {
	if s == nil || s.secrets == nil || s.secrets.aead == nil {
		return SecretRotationResult{}, errors.New("local secret encryption is not configured")
	}
	if strings.TrimSpace(s.secrets.keyPath) == "" {
		return SecretRotationResult{}, errors.New("local secret key path is not configured")
	}
	if strings.TrimSpace(s.secrets.keyringPath) == "" || s.secrets.keyring == nil {
		return SecretRotationResult{}, errors.New("local secret keyring is not configured")
	}
	oldBox := s.secrets
	oldKey := oldBox.keys[oldBox.activeID]
	if oldKey == nil {
		return SecretRotationResult{}, errors.New("active local secret key is missing")
	}
	newKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, newKey); err != nil {
		return SecretRotationResult{}, err
	}
	newID := localKeyID(newKey)
	if newID == oldBox.activeID {
		return SecretRotationResult{}, errors.New("generated local secret key repeats the active key")
	}
	now := time.Now().UTC()
	ring := oldBox.keyring.clone()
	for i := range ring.Keys {
		if ring.Keys[i].ID == oldBox.activeID {
			ring.Keys[i].RetiredAt = now.Format(time.RFC3339)
		}
	}
	ring.Keys = append(ring.Keys, localKeyEntry{
		ID:        newID,
		Key:       base64.RawStdEncoding.EncodeToString(newKey),
		CreatedAt: now.Format(time.RFC3339),
	})
	ring.Active = newID

	// Persist the keyring before touching any ciphertext. If the process dies
	// after this point, the old key is still in the ring and every row remains
	// readable; if it dies before, nothing changed. This ordering is the whole
	// fix: the previous code overwrote the only key first.
	if err := writeKeyring(oldBox.keyringPath, ring); err != nil {
		return SecretRotationResult{}, err
	}
	newBox, err := newSecretBoxFromKeyring(ring, oldBox.keyPath, oldBox.keyringPath)
	if err != nil {
		return SecretRotationResult{}, err
	}

	rows, err := s.client.ChannelConfig.Query().
		Order(channelconfig.ByID()).
		All(context.Background())
	if err != nil {
		return SecretRotationResult{}, err
	}
	rotated := make([]rotatedChannelSecret, 0, len(rows))
	result := SecretRotationResult{
		Mode:           newBox.mode,
		KeyPath:        oldBox.keyPath,
		OldFingerprint: oldBox.fingerprint,
		NewFingerprint: newBox.fingerprint,
		ChannelCount:   len(rows),
	}
	for _, row := range rows {
		item := rotatedChannelSecret{id: row.ID}
		if row.APIKeyCiphertext != nil && len(*row.APIKeyCiphertext) > 0 {
			plaintext, err := oldBox.decryptSecretBytes(*row.APIKeyCiphertext)
			if err != nil {
				return SecretRotationResult{}, fmt.Errorf("decrypt channel %s api key: %w", row.ID, err)
			}
			encrypted, err := newBox.encryptSecretBytes(plaintext)
			if err != nil {
				return SecretRotationResult{}, fmt.Errorf("encrypt channel %s api key: %w", row.ID, err)
			}
			item.apiKey = encrypted
			item.hasAPIKey = true
			result.APIKeyCount++
		}
		headersJSON, secretKeyCount, err := reencryptHeadersJSONWithBoxes(oldBox, newBox, row.HeadersJSON)
		if err != nil {
			return SecretRotationResult{}, fmt.Errorf("reencrypt channel %s headers: %w", row.ID, err)
		}
		item.headersJSON = headersJSON
		item.secretKeyCount = secretKeyCount
		result.HeaderCount += secretKeyCount
		rotated = append(rotated, item)
	}

	backupPath := oldBox.keyPath + ".bak." + now.Format("20060102T150405Z")
	if err := os.WriteFile(backupPath, []byte(base64.RawStdEncoding.EncodeToString(oldKey.raw)+"\n"), 0o600); err != nil {
		return SecretRotationResult{}, err
	}
	if err := writeLocalSecretKey(oldBox.keyPath, newKey); err != nil {
		return SecretRotationResult{}, err
	}
	clearedFindings, err := s.applyRotatedSecrets(rotated, oldBox, newBox)
	if err != nil {
		// The keyring already carries both keys, so the old ciphertext stays
		// readable. Leave the new key active: rolling the ring back would only
		// reopen the crash window we just closed.
		return SecretRotationResult{}, err
	}
	s.secrets = newBox
	result.BackupPath = backupPath
	result.FindingHashCount = clearedFindings
	return result, nil
}

func (s *Store) applyRotatedSecrets(items []rotatedChannelSecret, previous, next *secretBox) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, item := range items {
		if item.hasAPIKey {
			if _, err := s.execTx(tx, `UPDATE channel_configs SET api_key_ciphertext = ?, headers_json = ?, updated_at = ? WHERE id = ?`, item.apiKey, item.headersJSON, time.Now().UTC().Format(timeLayout), item.id); err != nil {
				return 0, err
			}
			continue
		}
		if _, err := s.execTx(tx, `UPDATE channel_configs SET headers_json = ?, updated_at = ? WHERE id = ?`, item.headersJSON, time.Now().UTC().Format(timeLayout), item.id); err != nil {
			return 0, err
		}
	}
	// Credential-mask audit rows hold the real and stand-in values sealed with
	// the same local key. Re-seal them in this transaction: the reader keeps its
	// metadata-only fallback, but a rotation should not deliberately leave the
	// audit table unreadable.
	if err := s.reencryptMaskAuditsTx(tx, previous, next); err != nil {
		return 0, fmt.Errorf("reseal credential mask audits: %w", err)
	}
	// The finding fingerprint is HMAC-keyed by the key being replaced, so every
	// stored value stops matching the one a fresh audit read computes. Blank the
	// stale ones in the same transaction: the read degrades to per-place
	// grouping instead of showing one issue as two cards until a reanalysis.
	var cleared int64
	if res, err := s.execTx(tx, `UPDATE trace_findings SET match_hash = '' WHERE match_hash <> ''`); err != nil {
		return 0, err
	} else if res != nil {
		if n, err := res.RowsAffected(); err == nil {
			cleared = n
		}
	}
	// The imported Monitor certificate's private key is sealed with the same
	// local secret. Re-seal it here or the next rotation leaves a row that no
	// reader can decrypt, and the Monitor silently falls back to the default.
	certificate, err := s.resealedTLSCertificate(context.Background(), tx, previous, next)
	if err != nil {
		return 0, fmt.Errorf("reseal monitor certificate: %w", err)
	}
	if certificate != nil {
		payload, err := json.Marshal(certificate)
		if err != nil {
			return 0, err
		}
		if _, err := s.execTx(tx, `UPDATE app_settings SET value_json = ?, updated_at = ? WHERE setting_key = ?`,
			string(payload), time.Now().UTC().Format(timeLayout), tlsCertificateSettingKey); err != nil {
			return 0, err
		}
	}
	return cleared, tx.Commit()
}

func readLocalSecretKey(keyPath string) ([]byte, error) {
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	key, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(keyData)))
	if err != nil {
		return nil, fmt.Errorf("decode local secret key: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("local secret key must be 32 bytes, got %d", len(key))
	}
	return key, nil
}

func (s *Store) encryptSecretBytes(plaintext []byte) ([]byte, error) {
	if s == nil {
		return append([]byte(nil), plaintext...), nil
	}
	return s.secrets.encryptSecretBytes(plaintext)
}

func (s *Store) decryptSecretBytes(value []byte) ([]byte, error) {
	if s == nil {
		return append([]byte(nil), value...), nil
	}
	return s.secrets.decryptSecretBytes(value)
}

func (s *Store) encryptHeadersJSON(headersJSON string) (string, error) {
	headersJSON = strings.TrimSpace(headersJSON)
	if headersJSON == "" {
		return "{}", nil
	}
	headers := map[string]string{}
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		return "", err
	}
	for key, value := range headers {
		if !isSecretChannelHeader(key) || strings.TrimSpace(value) == "" {
			continue
		}
		encrypted, err := s.encryptSecretBytes([]byte(value))
		if err != nil {
			return "", err
		}
		headers[key] = string(encrypted)
	}
	data, err := json.Marshal(headers)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *Store) decryptHeadersJSON(headersJSON string) (string, error) {
	headersJSON = strings.TrimSpace(headersJSON)
	if headersJSON == "" {
		return "{}", nil
	}
	headers := map[string]string{}
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		return "", err
	}
	for key, value := range headers {
		if !isSecretChannelHeader(key) || !strings.HasPrefix(value, secretEnvelopePrefix) {
			continue
		}
		plaintext, err := s.decryptSecretBytes([]byte(value))
		if err != nil {
			return "", err
		}
		headers[key] = string(plaintext)
	}
	data, err := json.Marshal(headers)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func reencryptHeadersJSONWithBoxes(oldBox *secretBox, newBox *secretBox, headersJSON string) (string, int, error) {
	headersJSON = strings.TrimSpace(headersJSON)
	if headersJSON == "" {
		return "{}", 0, nil
	}
	headers := map[string]string{}
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		return "", 0, err
	}
	count := 0
	for key, value := range headers {
		if !isSecretChannelHeader(key) || strings.TrimSpace(value) == "" {
			continue
		}
		plaintext, err := oldBox.decryptSecretBytes([]byte(value))
		if err != nil {
			return "", 0, err
		}
		encrypted, err := newBox.encryptSecretBytes(plaintext)
		if err != nil {
			return "", 0, err
		}
		headers[key] = string(encrypted)
		count++
	}
	data, err := json.Marshal(headers)
	if err != nil {
		return "", 0, err
	}
	return string(data), count, nil
}

func isSecretChannelHeader(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key == "authorization" || strings.Contains(key, "api-key") || strings.Contains(key, "apikey") || strings.Contains(key, "token")
}
