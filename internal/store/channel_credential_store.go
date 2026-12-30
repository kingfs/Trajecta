package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ChannelCredentialRecord is one additional API key of a channel. The primary
// key remains in channel_configs.api_key_ciphertext for backward compatibility;
// this table holds the extra keys that turn a single-key channel into a key
// pool. APIKeyCiphertext is plaintext at the store boundary, exactly like
// ChannelConfigRecord.APIKeyCiphertext.
type ChannelCredentialRecord struct {
	ID               string
	ChannelID        string
	Name             string
	APIKeyCiphertext []byte
	APIKeyHint       string
	Enabled          bool
	Position         int
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ChannelCredentialMetadata is the non-secret description of one extra key.
// Read paths that only render configuration use it so a row whose key cannot
// be decrypted does not make the channel or credential list fail.
type ChannelCredentialMetadata struct {
	ID         string
	ChannelID  string
	Name       string
	APIKeyHint string
	Enabled    bool
	Position   int
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

const (
	channelCredentialColumns         = `id, channel_id, name, api_key_ciphertext, api_key_hint, enabled, position, created_at, updated_at`
	channelCredentialMetadataColumns = `id, channel_id, name, api_key_hint, enabled, position, created_at, updated_at`
	// channelCredentialOrderBy is the pool order shared by the decrypted and
	// metadata reads: position, then creation time, then id as the tie-breaker.
	channelCredentialOrderBy = ` ORDER BY channel_id ASC, position ASC, created_at ASC, id ASC`
)

func validateChannelCredentialPosition(position int) error {
	if position < -1 {
		return newChannelCredentialValidationError("position",
			fmt.Sprintf("channel credential position %d is invalid: use -1 to append or a non-negative position", position))
	}
	return nil
}

// ListChannelCredentials returns a channel's extra API keys in pool order,
// decrypting each key for runtime use. Callers that only render configuration
// must use ListChannelCredentialMetadata instead.
func (s *Store) ListChannelCredentials(channelID string) ([]ChannelCredentialRecord, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil, newChannelCredentialValidationError("channel_id", "channel id is required")
	}
	records, err := s.listChannelCredentialsWhere("WHERE channel_id = ?", []any{channelID})
	if err != nil {
		return nil, err
	}
	return records, nil
}

// ListAllChannelCredentials returns every channel's extra API keys, ordered by
// channel and pool position. It is the single reload query used by
// channel.Service.RuntimeTargets.
func (s *Store) ListAllChannelCredentials() ([]ChannelCredentialRecord, error) {
	return s.listChannelCredentialsWhere("", nil)
}

// ListChannelCredentialMetadata returns a channel's extra keys in pool order
// without decrypting any key. A row whose ciphertext cannot be decrypted is
// still listed with its metadata.
func (s *Store) ListChannelCredentialMetadata(channelID string) ([]ChannelCredentialMetadata, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil, newChannelCredentialValidationError("channel_id", "channel id is required")
	}
	return s.listChannelCredentialMetadataWhere("WHERE channel_id = ?", []any{channelID})
}

// GetChannelCredentialMetadata returns one extra key's metadata without
// decrypting its key. A missing row (or an empty channel/credential id) returns
// sql.ErrNoRows.
func (s *Store) GetChannelCredentialMetadata(channelID, credentialID string) (ChannelCredentialMetadata, error) {
	channelID = strings.TrimSpace(channelID)
	credentialID = strings.TrimSpace(credentialID)
	if channelID == "" || credentialID == "" {
		return ChannelCredentialMetadata{}, sql.ErrNoRows
	}
	records, err := s.listChannelCredentialMetadataWhere("WHERE channel_id = ? AND id = ?", []any{channelID, credentialID})
	if err != nil {
		return ChannelCredentialMetadata{}, err
	}
	if len(records) == 0 {
		return ChannelCredentialMetadata{}, sql.ErrNoRows
	}
	return records[0], nil
}

func (s *Store) listChannelCredentialsWhere(where string, args []any) ([]ChannelCredentialRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store is not initialized")
	}
	query := `SELECT ` + channelCredentialColumns + ` FROM channel_credentials ` + where + channelCredentialOrderBy
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]ChannelCredentialRecord, 0)
	for rows.Next() {
		var (
			record           ChannelCredentialRecord
			ciphertext       []byte
			enabled          any
			position         any
			createdAt, updAt any
		)
		if err := rows.Scan(&record.ID, &record.ChannelID, &record.Name, &ciphertext, &record.APIKeyHint, &enabled, &position, &createdAt, &updAt); err != nil {
			return nil, err
		}
		record.Enabled = anyBool(enabled)
		record.Position = int(anyInt64(position))
		if record.CreatedAt, err = timeParseValue(createdAt); err != nil {
			return nil, fmt.Errorf("parse channel credential %s created_at: %w", record.ID, err)
		}
		if record.UpdatedAt, err = timeParseValue(updAt); err != nil {
			return nil, fmt.Errorf("parse channel credential %s updated_at: %w", record.ID, err)
		}
		if len(ciphertext) > 0 {
			plaintext, err := s.decryptSecretBytes(ciphertext)
			if err != nil {
				return nil, fmt.Errorf("decrypt channel %s credential %s api key: %w", record.ChannelID, record.ID, err)
			}
			record.APIKeyCiphertext = plaintext
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

func (s *Store) listChannelCredentialMetadataWhere(where string, args []any) ([]ChannelCredentialMetadata, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store is not initialized")
	}
	query := `SELECT ` + channelCredentialMetadataColumns + ` FROM channel_credentials ` + where + channelCredentialOrderBy
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]ChannelCredentialMetadata, 0)
	for rows.Next() {
		var (
			record           ChannelCredentialMetadata
			enabled          any
			position         any
			createdAt, updAt any
		)
		if err := rows.Scan(&record.ID, &record.ChannelID, &record.Name, &record.APIKeyHint, &enabled, &position, &createdAt, &updAt); err != nil {
			return nil, err
		}
		record.Enabled = anyBool(enabled)
		record.Position = int(anyInt64(position))
		if record.CreatedAt, err = timeParseValue(createdAt); err != nil {
			return nil, fmt.Errorf("parse channel credential %s created_at: %w", record.ID, err)
		}
		if record.UpdatedAt, err = timeParseValue(updAt); err != nil {
			return nil, fmt.Errorf("parse channel credential %s updated_at: %w", record.ID, err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

// GetChannelCredential returns one extra key decrypted.
func (s *Store) GetChannelCredential(channelID, credentialID string) (ChannelCredentialRecord, error) {
	channelID = strings.TrimSpace(channelID)
	credentialID = strings.TrimSpace(credentialID)
	if channelID == "" || credentialID == "" {
		return ChannelCredentialRecord{}, sql.ErrNoRows
	}
	records, err := s.listChannelCredentialsWhere("WHERE channel_id = ? AND id = ?", []any{channelID, credentialID})
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	if len(records) == 0 {
		return ChannelCredentialRecord{}, sql.ErrNoRows
	}
	return records[0], nil
}

// CreateChannelCredential inserts one additional key. A caller that appends
// should pass the next position (or -1 to append after the current maximum);
// import may pass the source position explicitly.
func (s *Store) CreateChannelCredential(record ChannelCredentialRecord) (ChannelCredentialRecord, error) {
	if s == nil || s.db == nil {
		return ChannelCredentialRecord{}, errors.New("store is not initialized")
	}
	record.ChannelID = strings.TrimSpace(record.ChannelID)
	record.Name = strings.TrimSpace(record.Name)
	if record.ChannelID == "" {
		return ChannelCredentialRecord{}, newChannelCredentialValidationError("channel_id", "channel id is required")
	}
	if strings.TrimSpace(record.ID) == "" {
		record.ID = uuid.NewString()
	}
	if err := ValidateChannelCredentialID(record.ID); err != nil {
		return ChannelCredentialRecord{}, err
	}
	if err := validateChannelCredentialPosition(record.Position); err != nil {
		return ChannelCredentialRecord{}, err
	}
	if len(record.APIKeyCiphertext) == 0 {
		return ChannelCredentialRecord{}, newChannelCredentialValidationError("api_key", "api key is required")
	}
	now := time.Now().UTC()
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	record.UpdatedAt = now
	if record.Position == -1 {
		var maxPosition sql.NullInt64
		if err := s.db.QueryRow(`SELECT MAX(position) FROM channel_credentials WHERE channel_id = ?`, record.ChannelID).Scan(&maxPosition); err != nil {
			return ChannelCredentialRecord{}, err
		}
		record.Position = 0
		if maxPosition.Valid {
			record.Position = int(maxPosition.Int64) + 1
		}
	}
	storedKey, err := s.encryptSecretBytes(record.APIKeyCiphertext)
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	_, err = s.db.Exec(`INSERT INTO channel_credentials (`+channelCredentialColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.ChannelID, record.Name, storedKey, strings.TrimSpace(record.APIKeyHint),
		record.Enabled, record.Position, record.CreatedAt.UTC().Format(timeLayout), record.UpdatedAt.UTC().Format(timeLayout))
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	return record, nil
}

// UpdateChannelCredentialProfile updates the display name, enabled flag and
// position of an extra key. Nil fields are left untouched. The returned record
// carries the updated metadata and no decrypted old key: only a caller that
// renders the key needs its plaintext, and the old ciphertext is deliberately
// never decrypted for a profile update.
func (s *Store) UpdateChannelCredentialProfile(channelID, credentialID string, name *string, enabled *bool, position *int) (ChannelCredentialRecord, error) {
	channelID = strings.TrimSpace(channelID)
	credentialID = strings.TrimSpace(credentialID)
	if position != nil {
		if err := validateChannelCredentialPosition(*position); err != nil {
			return ChannelCredentialRecord{}, err
		}
	}
	existing, err := s.GetChannelCredentialMetadata(channelID, credentialID)
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	if name != nil {
		existing.Name = strings.TrimSpace(*name)
	}
	if enabled != nil {
		existing.Enabled = *enabled
	}
	if position != nil {
		existing.Position = *position
	}
	existing.UpdatedAt = time.Now().UTC()
	_, err = s.db.Exec(`UPDATE channel_credentials SET name = ?, enabled = ?, position = ?, updated_at = ? WHERE channel_id = ? AND id = ?`,
		existing.Name, existing.Enabled, existing.Position, existing.UpdatedAt.UTC().Format(timeLayout), channelID, credentialID)
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	return ChannelCredentialRecord{
		ID:               existing.ID,
		ChannelID:        existing.ChannelID,
		Name:             existing.Name,
		APIKeyHint:       existing.APIKeyHint,
		Enabled:          existing.Enabled,
		Position:         existing.Position,
		CreatedAt:        existing.CreatedAt,
		UpdatedAt:        existing.UpdatedAt,
		APIKeyCiphertext: nil,
	}, nil
}

// ReplaceChannelCredentialKey rotates the key material of an extra credential.
// The old key is never decrypted: the row's metadata is looked up directly and
// the returned record carries the newly stored plaintext key and hint.
func (s *Store) ReplaceChannelCredentialKey(channelID, credentialID, apiKey, hint string) (ChannelCredentialRecord, error) {
	channelID = strings.TrimSpace(channelID)
	credentialID = strings.TrimSpace(credentialID)
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return ChannelCredentialRecord{}, newChannelCredentialValidationError("api_key", "api key is required")
	}
	existing, err := s.GetChannelCredentialMetadata(channelID, credentialID)
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	storedKey, err := s.encryptSecretBytes([]byte(apiKey))
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	existing.APIKeyHint = strings.TrimSpace(hint)
	existing.UpdatedAt = time.Now().UTC()
	_, err = s.db.Exec(`UPDATE channel_credentials SET api_key_ciphertext = ?, api_key_hint = ?, updated_at = ? WHERE channel_id = ? AND id = ?`,
		storedKey, existing.APIKeyHint, existing.UpdatedAt.UTC().Format(timeLayout), channelID, credentialID)
	if err != nil {
		return ChannelCredentialRecord{}, err
	}
	return ChannelCredentialRecord{
		ID:               existing.ID,
		ChannelID:        existing.ChannelID,
		Name:             existing.Name,
		APIKeyCiphertext: []byte(apiKey),
		APIKeyHint:       existing.APIKeyHint,
		Enabled:          existing.Enabled,
		Position:         existing.Position,
		CreatedAt:        existing.CreatedAt,
		UpdatedAt:        existing.UpdatedAt,
	}, nil
}

// UpdateChannelCredentialPositions rewrites the order of a channel's extra
// keys. orderedIDs must name every extra key exactly once. Validation reads
// metadata only, so one unreadable key does not block a reorder.
func (s *Store) UpdateChannelCredentialPositions(channelID string, orderedIDs []string) error {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return newChannelCredentialValidationError("channel_id", "channel id is required")
	}
	return s.withChannelCredentialWriteTx(func(tx *Store) error {
		existing, err := tx.ListChannelCredentialMetadata(channelID)
		if err != nil {
			return err
		}
		if len(orderedIDs) != len(existing) {
			return newChannelCredentialValidationError("credentials",
				fmt.Sprintf("credential order must name all %d extra keys", len(existing)))
		}
		known := make(map[string]struct{}, len(existing))
		for _, record := range existing {
			known[record.ID] = struct{}{}
		}
		seen := make(map[string]struct{}, len(orderedIDs))
		trimmed := make([]string, len(orderedIDs))
		for i, id := range orderedIDs {
			id = strings.TrimSpace(id)
			trimmed[i] = id
			if _, ok := known[id]; !ok {
				return newChannelCredentialValidationError("credentials",
					fmt.Sprintf("credential %q does not belong to channel", id))
			}
			if _, dup := seen[id]; dup {
				return newChannelCredentialValidationError("credentials",
					fmt.Sprintf("credential %q appears more than once", id))
			}
			seen[id] = struct{}{}
		}
		now := time.Now().UTC()
		for position, id := range trimmed {
			if _, err := tx.db.Exec(`UPDATE channel_credentials SET position = ?, updated_at = ? WHERE channel_id = ? AND id = ?`,
				position, now.Format(timeLayout), channelID, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteChannelCredential removes one extra key and compacts the remaining
// keys of that channel to contiguous positions 0..N-1 in (position, created_at,
// id) order. The primary key is never in this table and cannot be removed here.
// The delete and the compaction run in one transaction; a second delete of the
// same id returns sql.ErrNoRows.
func (s *Store) DeleteChannelCredential(channelID, credentialID string) error {
	channelID = strings.TrimSpace(channelID)
	credentialID = strings.TrimSpace(credentialID)
	if channelID == "" || credentialID == "" {
		return sql.ErrNoRows
	}
	return s.withChannelCredentialWriteTx(func(tx *Store) error {
		result, err := tx.db.Exec(`DELETE FROM channel_credentials WHERE channel_id = ? AND id = ?`, channelID, credentialID)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return sql.ErrNoRows
		}
		remaining, err := tx.ListChannelCredentialMetadata(channelID)
		if err != nil {
			return err
		}
		now := time.Now().UTC().Format(timeLayout)
		for position, record := range remaining {
			if record.Position == position {
				continue
			}
			if _, err := tx.db.Exec(`UPDATE channel_credentials SET position = ?, updated_at = ? WHERE channel_id = ? AND id = ?`,
				position, now, channelID, record.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// withChannelCredentialWriteTx runs a multi-statement channel-credential write
// on the current configuration transaction when the Store is already
// transaction-scoped, and opens one otherwise so the statements stay atomic.
func (s *Store) withChannelCredentialWriteTx(apply func(*Store) error) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	if s.TransactionScoped() {
		return apply(s)
	}
	return s.ConfigurationTransaction(context.Background(), func(tx *Store, commit func() error) error {
		if err := apply(tx); err != nil {
			return err
		}
		return commit()
	})
}

// DeleteChannelCredentials removes every extra key of a channel. Channel
// deletion calls it so a deleted channel leaves no credential rows behind.
func (s *Store) DeleteChannelCredentials(channelID string) error {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return newChannelCredentialValidationError("channel_id", "channel id is required")
	}
	_, err := s.db.Exec(`DELETE FROM channel_credentials WHERE channel_id = ?`, channelID)
	return err
}

// deleteChannelCredentialsTx is the channel-delete helper. When this Store is
// transaction-scoped, s.db writes through the outer configuration transaction;
// otherwise the delete is its own statement.
func (s *Store) deleteChannelCredentialsTx(channelID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM channel_credentials WHERE channel_id = ?`, strings.TrimSpace(channelID))
	return err
}

// UpsertImportedChannelCredential writes a credential from an export bundle
// with its source id and timestamps, re-encrypting the plaintext key. It is
// used by internal/transfer only.
func (s *Store) UpsertImportedChannelCredential(record ChannelCredentialRecord) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	record.ChannelID = strings.TrimSpace(record.ChannelID)
	record.Name = strings.TrimSpace(record.Name)
	if record.ChannelID == "" {
		return newChannelCredentialValidationError("channel_id", "channel id is required")
	}
	if err := ValidateChannelCredentialID(record.ID); err != nil {
		return err
	}
	if err := validateChannelCredentialPosition(record.Position); err != nil {
		return err
	}
	if len(record.APIKeyCiphertext) == 0 {
		return newChannelCredentialValidationError("api_key", "api key is required")
	}
	now := time.Now().UTC()
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	if record.UpdatedAt.IsZero() {
		record.UpdatedAt = now
	}
	storedKey, err := s.encryptSecretBytes(record.APIKeyCiphertext)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO channel_credentials (`+channelCredentialColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(channel_id, id) DO UPDATE SET
			name = excluded.name,
			api_key_ciphertext = excluded.api_key_ciphertext,
			api_key_hint = excluded.api_key_hint,
			enabled = excluded.enabled,
			position = excluded.position,
			updated_at = excluded.updated_at`,
		record.ID, record.ChannelID, record.Name, storedKey, strings.TrimSpace(record.APIKeyHint),
		record.Enabled, record.Position, record.CreatedAt.UTC().Format(timeLayout), record.UpdatedAt.UTC().Format(timeLayout))
	return err
}

// DeleteImportedChannelCredential removes a credential by channel and id during
// an import merge; missing rows are not an error.
func (s *Store) DeleteImportedChannelCredential(channelID, credentialID string) error {
	_, err := s.db.Exec(`DELETE FROM channel_credentials WHERE channel_id = ? AND id = ?`, strings.TrimSpace(channelID), strings.TrimSpace(credentialID))
	return err
}

func anyBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case int64:
		return t != 0
	case int:
		return t != 0
	case string:
		return t == "true" || t == "1" || t == "t"
	case []byte:
		s := string(t)
		return s == "true" || s == "1" || s == "t"
	default:
		return false
	}
}

func anyInt64(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case string:
		var out int64
		_, _ = fmt.Sscan(t, &out)
		return out
	case []byte:
		var out int64
		_, _ = fmt.Sscan(string(t), &out)
		return out
	default:
		return 0
	}
}
