// Package dto holds the transport-facing read models. It depends on the
// standard library only, so a transport package can import it without pulling
// in the store (and database/sql) by accident.
package dto

import "time"

type TraceDetail struct {
	Header       TraceHeader     `json:"header"`
	Summary      TraceSummary    `json:"summary"`
	Conversation []TraceMessage  `json:"conversation"`
	Usage        TraceUsage      `json:"usage"`
	Tools        []TraceTool     `json:"tools"`
	Resources    []TraceResource `json:"resources"`
	Audit        TraceAudit      `json:"audit"`
}

type TraceHeader struct {
	ID         string    `json:"id"`
	RecordedAt time.Time `json:"recorded_at"`
	Method     string    `json:"method"`
	URL        string    `json:"url"`
	Provider   string    `json:"provider,omitempty"`
	Model      string    `json:"model,omitempty"`
	StatusCode int       `json:"status_code"`
	Stream     bool      `json:"stream"`
	SessionID  string    `json:"session_id,omitempty"`
}

type TraceSummary struct {
	Parser       string    `json:"parser,omitempty"`
	Operation    string    `json:"operation,omitempty"`
	Status       string    `json:"status,omitempty"`
	ProjectRoot  string    `json:"project_root,omitempty"`
	ExchangeKind string    `json:"exchange_kind,omitempty"`
	Warnings     []string  `json:"warnings,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

type TraceMessage struct {
	Role    string `json:"role"`
	Content string `json:"content,omitempty"`
	Name    string `json:"name,omitempty"`
}

type TraceUsage struct {
	Prompt     int   `json:"prompt_tokens"`
	Completion int   `json:"completion_tokens"`
	Total      int   `json:"total_tokens"`
	DurationMS int64 `json:"duration_ms"`
	TTFTMS     int64 `json:"ttft_ms"`
}

type TraceTool struct {
	Name string `json:"name"`
}

type TraceResource struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
	Count int    `json:"count"`
}

type TraceAudit struct {
	// Available reports whether the on-demand XIR projection can be built; the
	// transport fills the projection itself (it is not part of the first
	// screen). FindingsCount comes from the persisted scan.
	Available     bool `json:"available"`
	FindingsCount int  `json:"findings_count"`
}
