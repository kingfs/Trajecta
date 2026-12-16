// Model alias reads and writes, moved verbatim from store.go.

package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

type ModelAliasRecord struct {
	ID          string
	Alias       string
	TargetModel string
	ChannelID   string
	Enabled     bool
	Description string
	Source      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

var ErrModelAliasConflict = errors.New("model alias conflict")

func (s *Store) ListModelAliases(alias string, enabledOnly bool) ([]ModelAliasRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store is not initialized")
	}
	var args []any
	where := "1=1"
	if alias = strings.ToLower(strings.TrimSpace(alias)); alias != "" {
		where += " AND alias = ?"
		args = append(args, alias)
	}
	if enabledOnly {
		where += " AND enabled = ?"
		args = append(args, true)
	}
	rows, err := s.db.Query(`SELECT id, alias, target_model, channel_id, enabled, description, source, created_at, updated_at
		FROM model_aliases WHERE `+where+` ORDER BY alias, channel_id, target_model, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelAliasRecord{}
	for rows.Next() {
		record, err := scanModelAlias(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (s *Store) UpsertModelAlias(record ModelAliasRecord) (ModelAliasRecord, error) {
	if s == nil || s.db == nil {
		return ModelAliasRecord{}, errors.New("store is not initialized")
	}
	record = normalizeModelAliasRecord(record)
	if err := s.ValidateModelAlias(record); err != nil {
		return ModelAliasRecord{}, err
	}
	if record.ID == "" {
		record.ID = stableModelAliasID(record)
	}
	now := time.Now().UTC()
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	if record.UpdatedAt.IsZero() {
		record.UpdatedAt = now
	}
	if record.Source == "" {
		record.Source = "manual"
	}
	_, err := s.db.Exec(`INSERT INTO model_aliases (id, alias, target_model, channel_id, enabled, description, source, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			alias = excluded.alias,
			target_model = excluded.target_model,
			channel_id = excluded.channel_id,
			enabled = excluded.enabled,
			description = excluded.description,
			source = excluded.source,
			updated_at = excluded.updated_at`,
		record.ID,
		record.Alias,
		record.TargetModel,
		record.ChannelID,
		record.Enabled,
		record.Description,
		record.Source,
		record.CreatedAt,
		record.UpdatedAt,
	)
	if err != nil {
		return ModelAliasRecord{}, err
	}
	return s.GetModelAlias(record.ID)
}

func (s *Store) ValidateModelAlias(record ModelAliasRecord) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	record = normalizeModelAliasRecord(record)
	if record.Alias == "" {
		return errors.New("alias is required")
	}
	if record.TargetModel == "" {
		return errors.New("target model is required")
	}
	if record.Alias == record.TargetModel {
		return errors.New("model alias cannot target itself")
	}
	if record.ID == "" {
		record.ID = stableModelAliasID(record)
	}
	if err := s.ensureOneHopAlias(record); err != nil {
		return err
	}
	if record.Enabled {
		if err := s.ensureNoDuplicateActiveModelAlias(record); err != nil {
			return err
		}
	}
	return nil
}

// ensureOneHopAlias enforces the alias semantics the UI documents: an alias
// resolves exactly one hop, so neither end of the new row may already be an
// alias. A chain is rejected at write time; historical rows are left untouched
// and are not migrated or rewritten.
//
// Only enabled rows that can apply to the same channel are a chain: a disabled
// alias is not projected into routing, and two channel-scoped aliases on
// different channels never meet. The check is therefore scoped the same way as
// the routing projection, and disabling an existing legacy chain is allowed.
func (s *Store) ensureOneHopAlias(record ModelAliasRecord) error {
	if !record.Enabled {
		return nil
	}
	var existing string
	// The target must not itself be an alias: A->B->C.
	err := s.db.QueryRow(`SELECT id FROM model_aliases
		WHERE alias = ? AND id <> ? AND enabled = ?
			AND (channel_id = '' OR ? = '' OR channel_id = ?) LIMIT 1`,
		record.TargetModel, record.ID, true, record.ChannelID, record.ChannelID).Scan(&existing)
	if err == nil {
		return fmt.Errorf("model alias %q cannot target %q: the target is itself an alias (only one hop is supported)", record.Alias, record.TargetModel)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// The new alias must not already be someone's target: B is the target of A,
	// so adding B->C would create A->B->C.
	err = s.db.QueryRow(`SELECT id FROM model_aliases
		WHERE target_model = ? AND id <> ? AND enabled = ?
			AND (channel_id = '' OR ? = '' OR channel_id = ?) LIMIT 1`,
		record.Alias, record.ID, true, record.ChannelID, record.ChannelID).Scan(&existing)
	if err == nil {
		return fmt.Errorf("model alias %q is already the target of another alias; adding %q would create a chain (only one hop is supported)", record.Alias, record.TargetModel)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func (s *Store) ensureNoDuplicateActiveModelAlias(record ModelAliasRecord) error {
	var existingID string
	err := s.db.QueryRow(`SELECT id FROM model_aliases
		WHERE alias = ? AND target_model = ? AND channel_id = ? AND enabled = ? AND id <> ? LIMIT 1`, record.Alias, record.TargetModel, record.ChannelID, true, record.ID).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: active alias %q already targets %q on channel %q", ErrModelAliasConflict, record.Alias, record.TargetModel, record.ChannelID)
}

func (s *Store) GetModelAlias(id string) (ModelAliasRecord, error) {
	if s == nil || s.db == nil {
		return ModelAliasRecord{}, errors.New("store is not initialized")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ModelAliasRecord{}, errors.New("model alias id is required")
	}
	row := s.db.QueryRow(`SELECT id, alias, target_model, channel_id, enabled, description, source, created_at, updated_at
		FROM model_aliases WHERE id = ?`, id)
	return scanModelAlias(row)
}

func (s *Store) DeleteModelAlias(id string) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("model alias id is required")
	}
	result, err := s.db.Exec(`DELETE FROM model_aliases WHERE id = ?`, id)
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
	return nil
}

type modelAliasScanner interface {
	Scan(dest ...any) error
}

func scanModelAlias(scanner modelAliasScanner) (ModelAliasRecord, error) {
	var record ModelAliasRecord
	if err := scanner.Scan(
		&record.ID,
		&record.Alias,
		&record.TargetModel,
		&record.ChannelID,
		&record.Enabled,
		&record.Description,
		&record.Source,
		&record.CreatedAt,
		&record.UpdatedAt,
	); err != nil {
		return ModelAliasRecord{}, err
	}
	return record, nil
}

func normalizeModelAliasRecord(record ModelAliasRecord) ModelAliasRecord {
	record.ID = strings.TrimSpace(record.ID)
	record.Alias = strings.ToLower(strings.TrimSpace(record.Alias))
	record.TargetModel = strings.ToLower(strings.TrimSpace(record.TargetModel))
	record.ChannelID = strings.TrimSpace(record.ChannelID)
	record.Description = strings.TrimSpace(record.Description)
	record.Source = strings.TrimSpace(record.Source)
	return record
}

func stableModelAliasID(record ModelAliasRecord) string {
	key := record.Alias + "\x00" + record.ChannelID + "\x00" + record.TargetModel
	sum := sha256.Sum256([]byte(key))
	return "mal_" + hex.EncodeToString(sum[:8])
}

func boolToCapabilityInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
