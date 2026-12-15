package store

import (
	"context"
	"sort"
	"strings"

	"github.com/kingfs/Trajecta/ent/dao/channelconfig"
	"github.com/kingfs/Trajecta/ent/dao/channelmodel"
)

// ModelInventoryRow is one model aggregated over the channels that declare it.
// Availability and protocols are deliberately not aggregated here: deciding
// them needs the same routing and interface rules the proxy and the Monitor
// use, so the query layer resolves them from the page's channel rows.
type ModelInventoryRow struct {
	Model        string
	ChannelCount int
}

// ModelInventoryChannelRow is one channel-model pair for a model on the current
// page. The channel record is metadata-only; credentials and headers are never
// loaded into the read model.
type ModelInventoryChannelRow struct {
	Channel ChannelConfigRecord
	Model   ChannelModelRecord
}

// The inventory groups by the normalized model name and leaves the blank rows
// and the list_models pseudo-model the rest of the codebase ignores out of the
// catalogue.
const modelInventoryFilter = `TRIM(cm.model) <> '' AND LOWER(TRIM(cm.model)) <> 'list_models'`

// modelInventorySQL groups the channel configuration and returns the total in
// the same statement, so a non-empty page costs one aggregate query instead of
// a count plus a page. The total is only carried by the selected rows, so an
// out-of-range page falls back to the count statement below.
const modelInventorySQL = `
SELECT model, channel_count, total FROM (
	SELECT LOWER(TRIM(cm.model)) AS model,
	       COUNT(DISTINCT cm.channel_id) AS channel_count,
	       COUNT(*) OVER() AS total
	FROM channel_models cm
	JOIN channel_configs cc ON cc.id = cm.channel_id
	WHERE ` + modelInventoryFilter + `
	GROUP BY LOWER(TRIM(cm.model))
) aggregated
ORDER BY model
LIMIT ? OFFSET ?`

const modelInventoryTotalSQL = `
SELECT COUNT(DISTINCT LOWER(TRIM(cm.model)))
FROM channel_models cm
JOIN channel_configs cc ON cc.id = cm.channel_id
WHERE ` + modelInventoryFilter

// QueryModelInventory returns one page of the model inventory and its total
// model count. The grouping and paging happen in SQL; no full table is loaded
// into memory.
func (s *Store) QueryModelInventory(ctx context.Context, page int, pageSize int) ([]ModelInventoryRow, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	rows, err := s.db.QueryContext(ctx, modelInventorySQL, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]ModelInventoryRow, 0, pageSize)
	total := 0
	for rows.Next() {
		var row ModelInventoryRow
		if err := rows.Scan(&row.Model, &row.ChannelCount, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) > 0 {
		return out, total, nil
	}
	// A window count is attached to selected rows, so an empty page (no models
	// yet, or a page past the end) has nowhere to carry the total.
	if err := s.db.QueryRowContext(ctx, modelInventoryTotalSQL).Scan(&total); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// ListModelInventoryChannels returns the channel-model rows for the models on
// one inventory page. It is bounded by the page, unlike loading every model's
// channels, and the channel record is the metadata-only shape the Monitor uses
// for interface resolution.
func (s *Store) ListModelInventoryChannels(ctx context.Context, models []string) ([]ModelInventoryChannelRow, error) {
	names := make([]string, 0, len(models))
	seen := make(map[string]struct{}, len(models))
	for _, model := range models {
		model = strings.ToLower(strings.TrimSpace(model))
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		names = append(names, model)
	}
	if len(names) == 0 {
		return nil, nil
	}

	channelIDs := make(map[string]struct{})
	modelsByChannel := make(map[string][]ChannelModelRecord)
	for start := 0; start < len(names); start += storeSQLParamChunk {
		end := start + storeSQLParamChunk
		if end > len(names) {
			end = len(names)
		}
		rows, err := s.client.ChannelModel.Query().
			Where(channelmodel.ModelIn(names[start:end]...)).
			Order(channelmodel.ByChannelID(), channelmodel.ByModel()).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			record := channelModelRecordFromEnt(row)
			channelIDs[row.ChannelID] = struct{}{}
			modelsByChannel[row.ChannelID] = append(modelsByChannel[row.ChannelID], record)
		}
	}

	ids := make([]string, 0, len(channelIDs))
	for id := range channelIDs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	configs := make(map[string]ChannelConfigRecord, len(ids))
	for start := 0; start < len(ids); start += storeSQLParamChunk {
		end := start + storeSQLParamChunk
		if end > len(ids) {
			end = len(ids)
		}
		rows, err := s.client.ChannelConfig.Query().
			Where(channelconfig.IDIn(ids[start:end]...)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			record := channelConfigRecordFromEnt(row)
			// Interface resolution needs declarations, not credentials.
			record.APIKeyCiphertext = nil
			record.HeadersJSON = "{}"
			configs[row.ID] = record
		}
	}

	out := make([]ModelInventoryChannelRow, 0)
	for _, channelID := range ids {
		config, ok := configs[channelID]
		if !ok {
			continue
		}
		for _, record := range modelsByChannel[channelID] {
			out = append(out, ModelInventoryChannelRow{Channel: config, Model: record})
		}
	}
	return out, nil
}
