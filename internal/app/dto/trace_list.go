package dto

import "time"

// TraceList is one page of the traffic list. Preview is derived (cassette
// first-user message) and may be empty when the cassette is unreadable; the
// list still renders from the indexed columns.
type TraceList struct {
	Items      []TraceListItem `json:"items"`
	Page       int             `json:"page"`
	PageSize   int             `json:"page_size"`
	Total      int             `json:"total"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

type TraceListItem struct {
	TraceID          string    `json:"trace_id"`
	RecordedAt       time.Time `json:"recorded_at"`
	Model            string    `json:"model,omitempty"`
	Provider         string    `json:"provider,omitempty"`
	Endpoint         string    `json:"endpoint,omitempty"`
	StatusCode       int       `json:"status_code"`
	DurationMs       int64     `json:"duration_ms"`
	TTFTMs           int64     `json:"ttft_ms"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	SessionID        string    `json:"session_id,omitempty"`
	Preview          string    `json:"preview,omitempty"`
}
