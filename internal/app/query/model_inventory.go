package query

import (
	"context"

	"github.com/kingfs/Trajecta/internal/app/dto"
	"github.com/kingfs/Trajecta/internal/modelinfo"
	"github.com/kingfs/Trajecta/internal/store"
)

// LoadModelInventory builds one page of the model inventory. Channel counts are
// one SQL aggregate; the registry facts are in-memory lookups for the rows on
// this page only.
func LoadModelInventory(ctx context.Context, st *store.Store, page int, pageSize int) (dto.ModelInventory, error) {
	rows, err := st.QueryModelInventory(ctx, page, pageSize)
	if err != nil {
		return dto.ModelInventory{}, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	result := dto.ModelInventory{Page: page, PageSize: pageSize, Items: make([]dto.ModelInventoryItem, 0, len(rows))}
	for _, row := range rows {
		item := dto.ModelInventoryItem{
			Model:                 row.Model,
			ChannelCount:          row.ChannelCount,
			AvailableChannelCount: row.AvailableCount,
			Status:                "available",
		}
		if row.AvailableCount == 0 {
			item.Status = "disabled"
		}
		if facts, ok := modelinfo.Lookup(row.Model); ok {
			item.Vendor = facts.Developer
			item.Provider = facts.Provider
			item.ContextWindow = facts.ContextLength
			item.MaxOutput = facts.MaxOutput
		}
		result.Items = append(result.Items, item)
		result.Total = row.Total
	}
	return result, nil
}
