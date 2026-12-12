// Package query assembles the read models the HTTP transport serves. It may
// depend on the store and on pkg/*, never on a transport package: the direction
// is transport -> app -> domain/infra.
package query

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TraceDetail is the seven-block detail read model. The first screen renders
// Header, Summary and Conversation; Usage, Tools, Resources and Audit may be
// filled later without changing the shape.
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

// LoadTraceDetail reads one trace. entry is the indexed row (the transport
// already has it); reader supplies the cassette bytes with caching. st may be
// nil in a unit test: the index-derived summary is then empty but the cassette
// half still renders.
func LoadTraceDetail(ctx context.Context, st *store.Store, reader *cassette.Reader, entry store.LogEntry) (TraceDetail, error) {
	if reader == nil {
		reader = cassette.Shared()
	}
	detail := TraceDetail{
		Header: TraceHeader{
			ID:         entry.ID,
			RecordedAt: entry.Header.Meta.Time,
			Method:     entry.Header.Meta.Method,
			URL:        entry.Header.Meta.URL,
			Provider:   entry.Header.Meta.Provider,
			Model:      entry.Header.Meta.Model,
			StatusCode: entry.Header.Meta.StatusCode,
			Stream:     entry.Header.Layout.IsStream,
			SessionID:  entry.SessionID,
		},
		Usage: TraceUsage{
			Prompt:     entry.Header.Usage.PromptTokens,
			Completion: entry.Header.Usage.CompletionTokens,
			Total:      entry.Header.Usage.TotalTokens,
			DurationMS: entry.Header.Meta.DurationMs,
			TTFTMS:     entry.Header.Meta.TTFTMs,
		},
	}
	data, err := reader.ReadBounded(ctx, entry.LogPath)
	if err != nil {
		return detail, fmt.Errorf("read cassette: %w", err)
	}
	parsed, err := recordfile.ParsePrelude(data)
	if err != nil {
		return detail, fmt.Errorf("parse prelude: %w", err)
	}
	if parsed.PayloadOffset <= 0 || int(parsed.PayloadOffset) > len(data) {
		return detail, errors.New("cassette has no exchange payload")
	}
	payload := data[parsed.PayloadOffset:]
	layout := parsed.Header.Layout
	requestBody, responseBody, splitErr := splitExchange(payload, layout)
	if splitErr != nil {
		return detail, splitErr
	}
	detail.Conversation = conversationFrom(parsed.Header.Meta.URL, requestBody)
	detail.Tools = toolsFrom(parsed.Header.Meta.URL, requestBody)
	if parsed.Header.Meta.Provider != "" {
		detail.Header.Provider = parsed.Header.Meta.Provider
	}

	if st != nil {
		if summary, err := st.GetObservationSummary(entry.ID); err == nil {
			detail.Summary.Parser = summary.Parser
			detail.Summary.Operation = summary.Operation
			detail.Summary.Status = summary.Status
			detail.Summary.ExchangeKind = summary.ExchangeKind
			detail.Summary.UpdatedAt = summary.UpdatedAt
		}
		if project, ok, err := st.GetTraceProject(entry.ID); err == nil && ok {
			detail.Summary.ProjectRoot = project.Root
		}
		if resources, err := st.ListTraceResources(entry.ID); err == nil {
			for _, item := range resources {
				detail.Resources = append(detail.Resources, TraceResource{Kind: item.Kind, Value: item.Value, Count: item.AccessCount})
			}
		}
	}
	_ = responseBody
	return detail, nil
}

// splitExchange slices the V3 payload: request head+body, one separator byte,
// then response head+body. The layout lengths are authoritative.
func splitExchange(payload []byte, layout recordfile.LayoutInfo) ([]byte, []byte, error) {
	requestEnd := int(layout.ReqHeaderLen + layout.ReqBodyLen)
	if requestEnd > len(payload) {
		return nil, nil, errors.New("cassette request is shorter than its layout")
	}
	requestBody := payload[layout.ReqHeaderLen:requestEnd]
	rest := payload[requestEnd:]
	if len(rest) > 0 {
		rest = rest[1:] // separator newline
	}
	responseEnd := int(layout.ResHeaderLen + layout.ResBodyLen)
	if responseEnd > len(rest) {
		return nil, nil, errors.New("cassette response is shorter than its layout")
	}
	responseBody := rest[layout.ResHeaderLen:responseEnd]
	return requestBody, responseBody, nil
}

func conversationFrom(url string, requestBody []byte) []TraceMessage {
	parsed, err := llm.ParseRequestForPath(url, "", requestBody)
	if err != nil {
		return nil
	}
	messages := make([]TraceMessage, 0, len(parsed.System)+len(parsed.Messages))
	for _, content := range parsed.System {
		messages = append(messages, TraceMessage{Role: "system", Content: content.Text})
	}
	for _, message := range parsed.Messages {
		parts := make([]string, 0, len(message.Content))
		for _, block := range message.Content {
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		}
		messages = append(messages, TraceMessage{Role: message.Role, Content: strings.Join(parts, "\n")})
	}
	return messages
}

func toolsFrom(url string, requestBody []byte) []TraceTool {
	parsed, err := llm.ParseRequestForPath(url, "", requestBody)
	if err != nil {
		return nil
	}
	tools := make([]TraceTool, 0, len(parsed.Tools))
	for _, tool := range parsed.Tools {
		if tool.Name != "" {
			tools = append(tools, TraceTool{Name: tool.Name})
		}
	}
	return tools
}
