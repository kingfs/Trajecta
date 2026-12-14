package store

import "context"

// ModelInventoryRow is one model aggregated over the channels that declare it.
type ModelInventoryRow struct {
	Model          string
	ChannelCount   int
	AvailableCount int
	Total          int
}

// modelInventorySQL is one aggregate over the channel configuration. The
// window count returns the total in the same statement, so a page costs one
// query instead of a count plus a page (the P-03 N+1 shape).
const modelInventorySQL = `
SELECT model, channel_count, available_count, COUNT(*) OVER() AS total FROM (
	SELECT cm.model AS model,
	       COUNT(DISTINCT cm.channel_id) AS channel_count,
	       SUM(CASE WHEN cm.enabled AND cc.enabled THEN 1 ELSE 0 END) AS available_count
	FROM channel_models cm
	JOIN channel_configs cc ON cc.id = cm.channel_id
	WHERE cm.model <> ''
	GROUP BY cm.model
) aggregated
ORDER BY model
LIMIT ? OFFSET ?`

// QueryModelInventory returns one page of the model inventory. No full table is
// loaded into memory: the grouping and the total happen in SQL.
func (s *Store) QueryModelInventory(ctx context.Context, page int, pageSize int) ([]ModelInventoryRow, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	rows, err := s.db.QueryContext(ctx, modelInventorySQL, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ModelInventoryRow, 0, pageSize)
	for rows.Next() {
		var row ModelInventoryRow
		if err := rows.Scan(&row.Model, &row.ChannelCount, &row.AvailableCount, &row.Total); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
