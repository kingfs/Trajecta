package query

import (
	"context"
	"strings"

	"github.com/kingfs/Trajecta/internal/app/dto"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/modelinfo"
	"github.com/kingfs/Trajecta/internal/store"
)

// LoadModelInventory builds one page of the model inventory. Channel counts and
// paging come from one SQL aggregate; availability and protocols are resolved
// for this page's channel rows with the same rules the proxy and the Monitor
// use, so the inventory cannot disagree with routing.
func LoadModelInventory(ctx context.Context, st *store.Store, page int, pageSize int) (dto.ModelInventory, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	rows, total, err := st.QueryModelInventory(ctx, page, pageSize)
	if err != nil {
		return dto.ModelInventory{}, err
	}
	result := dto.ModelInventory{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		Items:    make([]dto.ModelInventoryItem, 0, len(rows)),
	}
	if len(rows) == 0 {
		return result, nil
	}

	models := make([]string, 0, len(rows))
	for _, row := range rows {
		models = append(models, row.Model)
	}
	channelRows, err := st.ListModelInventoryChannels(ctx, models)
	if err != nil {
		return dto.ModelInventory{}, err
	}
	byModel := make(map[string]*inventoryModelAccumulator, len(rows))
	for _, channelRow := range channelRows {
		model := strings.ToLower(strings.TrimSpace(channelRow.Model.Model))
		accumulator := byModel[model]
		if accumulator == nil {
			accumulator = &inventoryModelAccumulator{
				availableProtocols: make(map[string]bool),
				allProtocols:       make(map[string]bool),
			}
			byModel[model] = accumulator
		}
		interfaces := channel.EffectiveModelInterfaces(channelRow.Channel, channelRow.Model)
		addInventoryProtocols(accumulator.allProtocols, interfaces)
		if channelRow.Channel.Enabled && channel.ModelRoutable(channelRow.Channel, channelRow.Model) {
			accumulator.availableChannels++
			addInventoryProtocols(accumulator.availableProtocols, interfaces)
		}
	}

	for _, row := range rows {
		item := dto.ModelInventoryItem{
			Model:        row.Model,
			ChannelCount: row.ChannelCount,
			Status:       "disabled",
		}
		if accumulator := byModel[row.Model]; accumulator != nil {
			item.AvailableChannelCount = accumulator.availableChannels
			if accumulator.availableChannels > 0 {
				item.Status = "available"
				item.Protocols = inventoryProtocols(accumulator.availableProtocols)
			} else {
				// Like the model square, an unavailable model still shows what
				// its configured channels declare so scope=all remains useful.
				item.Protocols = inventoryProtocols(accumulator.allProtocols)
			}
		}
		if facts, ok := modelinfo.Lookup(row.Model); ok {
			item.Vendor = facts.Developer
			item.Provider = facts.Provider
			item.ContextWindow = facts.ContextLength
			item.MaxOutput = facts.MaxOutput
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

type inventoryModelAccumulator struct {
	availableChannels  int
	availableProtocols map[string]bool
	allProtocols       map[string]bool
}

func addInventoryProtocols(set map[string]bool, interfaces channel.ModelInterfaces) {
	if interfaces.ChatCompletions || interfaces.ResponsesViaChat {
		set["chat_completions"] = true
	}
	if interfaces.NativeResponses {
		set["responses"] = true
	}
	if interfaces.Messages {
		set["messages"] = true
	}
	if interfaces.GenerateContent {
		set["gemini"] = true
	}
}

func inventoryProtocols(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for _, protocol := range []string{"chat_completions", "responses", "messages", "gemini"} {
		if set[protocol] {
			out = append(out, protocol)
		}
	}
	return out
}
