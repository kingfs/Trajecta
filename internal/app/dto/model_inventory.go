package dto

// ModelInventory is one page of the model catalogue the Monitor and Batch F
// consume. Channel counts come from SQL; vendor/context/output come from the
// compiled registry, so no per-model query is needed.
type ModelInventory struct {
	Items    []ModelInventoryItem `json:"items"`
	Total    int                  `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
}

type ModelInventoryItem struct {
	Model                 string   `json:"model"`
	Vendor                string   `json:"vendor,omitempty"`
	Provider              string   `json:"provider,omitempty"`
	ChannelCount          int      `json:"channel_count"`
	AvailableChannelCount int      `json:"available_channel_count"`
	ContextWindow         int      `json:"context_window,omitempty"`
	MaxOutput             int      `json:"max_output,omitempty"`
	Status                string   `json:"status"`
	Protocols             []string `json:"protocols,omitempty"`
}
