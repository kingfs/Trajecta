// Model catalog reads and writes, moved verbatim from store.go.

package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/modelcatalog"
)

type ModelCatalogRecord struct {
	Model       string
	DisplayName string
	Family      string
	Vendor      string
	Description string
	TagsJSON    string
	FirstSeenAt time.Time
	LastSeenAt  time.Time
	LastUsedAt  time.Time
}

func (s *Store) UpsertModelCatalog(record ModelCatalogRecord) error {
	model := strings.ToLower(strings.TrimSpace(record.Model))
	if model == "" {
		return errors.New("model is required")
	}
	now := time.Now().UTC()
	if record.FirstSeenAt.IsZero() {
		record.FirstSeenAt = now
	}
	if record.LastSeenAt.IsZero() {
		record.LastSeenAt = now
	}
	create := s.client.ModelCatalog.Create().
		SetID(model).
		SetDisplayName(strings.TrimSpace(record.DisplayName)).
		SetFamily(strings.TrimSpace(record.Family)).
		SetVendor(strings.TrimSpace(record.Vendor)).
		SetDescription(strings.TrimSpace(record.Description)).
		SetTagsJSON(defaultJSON(record.TagsJSON, "[]")).
		SetFirstSeenAt(record.FirstSeenAt.UTC()).
		SetLastSeenAt(record.LastSeenAt.UTC())
	if !record.LastUsedAt.IsZero() {
		create.SetLastUsedAt(record.LastUsedAt.UTC())
	}
	return create.
		OnConflictColumns(modelcatalog.FieldID).
		UpdateNewValues().
		Exec(context.Background())
}

func (s *Store) GetModelCatalog(model string) (ModelCatalogRecord, error) {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return ModelCatalogRecord{}, errors.New("model is required")
	}
	row, err := s.client.ModelCatalog.Get(context.Background(), model)
	if err != nil {
		if dao.IsNotFound(err) {
			return ModelCatalogRecord{}, sql.ErrNoRows
		}
		return ModelCatalogRecord{}, err
	}
	return modelCatalogRecordFromEnt(row), nil
}

func modelCatalogRecordFromEnt(row *dao.ModelCatalog) ModelCatalogRecord {
	record := ModelCatalogRecord{
		Model:       row.ID,
		DisplayName: row.DisplayName,
		Family:      row.Family,
		Vendor:      row.Vendor,
		Description: row.Description,
		TagsJSON:    row.TagsJSON,
		FirstSeenAt: row.FirstSeenAt,
		LastSeenAt:  row.LastSeenAt,
	}
	if row.LastUsedAt != nil {
		record.LastUsedAt = *row.LastUsedAt
	}
	return record
}
