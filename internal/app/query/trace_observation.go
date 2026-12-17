package query

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
)

// ObservationOptions selects the per-tab observation view. The default API
// shape has both node lists; the UI asks for one half at a time.
type ObservationOptions struct {
	IncludeNodes bool
	IncludeTrees bool
	Compact      bool
}

// TraceObservation answers the protocol view of one trace.
//
// The node tree is parsed from the cassette on demand rather than read from the
// database. Storing it cost ~240 rows and ~1.4 MB per trace - 98% of the
// database's bytes - to serve this one view, and every re-analysis rewrote it.
// The cassette is already the source of truth for detail, so this reads it, which
// costs one sequential read of a file the operator is explicitly asking about.
//
// The stored summary is still used when it exists, so the view keeps reporting
// the parse that the worker recorded; a trace that was never parsed falls back to
// a live parse instead of the old "run analyze reparse first" dead end.
func (s *TraceReadService) TraceObservation(ctx context.Context, traceID string, opts ObservationOptions) (*ObservationDetailResponse, error) {
	entry, _, err := s.loadTrace(traceID)
	if err != nil {
		return nil, err
	}
	engine := "xir"
	if s.parserEngine != nil {
		if configured := strings.TrimSpace(s.parserEngine()); configured != "" {
			engine = configured
		}
	}
	observation, err := observeworker.ReparseTraceWithEngine(ctx, s.store, nil, engine, entry.ID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrObservationCassetteNotFound
		}
		return nil, err
	}

	summary := ObservationSummaryView{
		TraceID:       observation.TraceID,
		Parser:        observation.Parser,
		ParserVersion: observation.ParserVersion,
		Status:        string(observation.Status),
		Provider:      observation.Provider,
		Operation:     observation.Operation,
		Model:         observation.Model,
		Summary:       store.ObservationSummaryJSON(observation),
		Warnings:      observation.Warnings,
	}
	if stored, storedErr := s.store.GetObservationSummary(entry.ID); storedErr == nil {
		summary = observationSummaryFromStore(stored)
	}

	nodes := observe.FlattenObservationNodes(observation)
	payload := &ObservationDetailResponse{
		ID:           entry.ID,
		Summary:      summary,
		Nodes:        observationNodeViewsFromFlat(nodes),
		RequestTree:  observationNodeViewsFromTree(observation.Request.Nodes, 0),
		ResponseTree: observationNodeViewsFromTree(observation.Response.Nodes, 0),
		Usage:        ObservationUsageViewFor(observation, entry),
		Timings:      ObservationTimingsViewFor(observation, entry),
	}
	if opts.Compact {
		if opts.IncludeNodes {
			compactObservationNodeList(payload.Nodes)
		}
		if opts.IncludeTrees {
			compactObservationTreeList(payload.RequestTree)
			compactObservationTreeList(payload.ResponseTree)
		}
	}
	return payload, nil
}

// ObservationUsageViewFor prefers the parsed body's counters and falls back to
// the index row. The body is the only place cache creation and reasoning tokens
// survive, and the index row is the only place timing and usage survive when
// `trace.minimal_cassette` cleared them from the prelude.
func ObservationUsageViewFor(observation observe.TraceObservation, entry store.LogEntry) *ObservationUsageView {
	usage := observation.Usage
	reported := usage.InputTokens != 0 || usage.OutputTokens != 0 ||
		usage.CacheReadTokens != 0 || usage.CacheCreationTokens != 0 || usage.ReasoningTokens != 0
	if !reported {
		indexed := entry.Header.Usage
		if indexed.PromptTokens == 0 && indexed.CompletionTokens == 0 {
			return nil
		}
		cached := 0
		if indexed.PromptTokenDetails != nil {
			cached = indexed.PromptTokenDetails.CachedTokens
		}
		return &ObservationUsageView{
			InputTokens:     indexed.PromptTokens,
			OutputTokens:    indexed.CompletionTokens,
			TotalTokens:     indexed.TotalTokens,
			CacheReadTokens: cached,
		}
	}
	return &ObservationUsageView{
		InputTokens:         usage.InputTokens,
		OutputTokens:        usage.OutputTokens,
		TotalTokens:         usage.TotalTokens,
		ReasoningTokens:     usage.ReasoningTokens,
		CacheReadTokens:     usage.CacheReadTokens,
		CacheCreationTokens: usage.CacheCreationTokens,
	}
}

// ObservationTimingsViewFor fills the same gaps for the timing half.
func ObservationTimingsViewFor(observation observe.TraceObservation, entry store.LogEntry) *ObservationTimingsView {
	meta := entry.Header.Meta
	started := observation.Timings.StartedAt
	if started.IsZero() {
		started = meta.Time
	}
	duration := observation.Timings.DurationMs
	if duration == 0 {
		duration = meta.DurationMs
	}
	ttft := observation.Timings.TTFTMs
	if ttft == 0 {
		ttft = meta.TTFTMs
	}
	if duration == 0 && ttft == 0 && started.IsZero() {
		return nil
	}
	return &ObservationTimingsView{StartedAt: started, DurationMs: duration, TTFTMs: ttft}
}

func observationSummaryFromStore(summary store.ObservationSummary) ObservationSummaryView {
	var summaryPayload any = map[string]any{}
	if strings.TrimSpace(summary.SummaryJSON) != "" {
		_ = json.Unmarshal([]byte(summary.SummaryJSON), &summaryPayload)
	}
	var warningsPayload any = []any{}
	if strings.TrimSpace(summary.WarningsJSON) != "" {
		_ = json.Unmarshal([]byte(summary.WarningsJSON), &warningsPayload)
	}
	return ObservationSummaryView{
		TraceID:       summary.TraceID,
		Parser:        summary.Parser,
		ParserVersion: summary.ParserVersion,
		Status:        summary.Status,
		Provider:      summary.Provider,
		Operation:     summary.Operation,
		Model:         summary.Model,
		Summary:       summaryPayload,
		Warnings:      warningsPayload,
		CreatedAt:     summary.CreatedAt,
		UpdatedAt:     summary.UpdatedAt,
	}
}

func observationNodeViewsFromFlat(nodes []observe.FlatSemanticNode) []ObservationNodeView {
	out := make([]ObservationNodeView, 0, len(nodes))
	for _, row := range nodes {
		out = append(out, observationNodeViewFromNode(row.Node, row.ParentID, row.Depth))
	}
	return out
}

func observationNodeViewsFromTree(nodes []observe.SemanticNode, depth int) []ObservationNodeView {
	out := make([]ObservationNodeView, 0, len(nodes))
	for _, node := range nodes {
		view := observationNodeViewFromNode(node, node.ParentID, depth)
		view.Children = observationNodeViewsFromTree(node.Children, depth+1)
		out = append(out, view)
	}
	return out
}

func observationNodeViewFromNode(node observe.SemanticNode, parentID string, depth int) ObservationNodeView {
	return ObservationNodeView{
		ID:             node.ID,
		ParentID:       parentID,
		ProviderType:   node.ProviderType,
		NormalizedType: string(node.NormalizedType),
		Role:           node.Role,
		Path:           node.Path,
		Index:          node.Index,
		Depth:          depth,
		TextPreview:    node.Text,
		Raw:            node.Raw,
	}
}

// compactObservationNodeList is the conversation/audit view's deduplication
// pass. The parser repeats a message's text on both the message node and its
// text child, and repeats the child's JSON in its raw field. A conversation
// only needs the text once and only needs raw for tool calls/results, so this
// pass drops the duplicate text on the parent and the redundant raw on the
// large text carriers. It never truncates a value: the full text remains on
// the child node and the full raw remains on the request/response tree view.
func compactObservationNodeList(nodes []ObservationNodeView) {
	if len(nodes) == 0 {
		return
	}
	hasChildren := make(map[string]bool, len(nodes))
	childTexts := make(map[string]map[string]struct{}, len(nodes))
	for i := range nodes {
		node := &nodes[i]
		if node.ParentID == "" {
			continue
		}
		hasChildren[node.ParentID] = true
		if node.TextPreview == "" {
			continue
		}
		if childTexts[node.ParentID] == nil {
			childTexts[node.ParentID] = make(map[string]struct{})
		}
		childTexts[node.ParentID][node.TextPreview] = struct{}{}
	}
	for i := range nodes {
		node := &nodes[i]
		if node.TextPreview != "" && childTexts[node.ID] != nil {
			if _, duplicate := childTexts[node.ID][node.TextPreview]; duplicate {
				node.TextPreview = ""
			}
		}
		switch node.NormalizedType {
		case "message":
			if hasChildren[node.ID] || node.TextPreview != "" {
				node.Raw = nil
			}
		case "text", "reasoning":
			if node.TextPreview != "" {
				node.Raw = nil
			}
		}
	}
}

// compactObservationTreeList trims only the row preview of a tree node. The
// protocol tree's dialog reads raw, which is left untouched; the preview has
// always been a one-line row hint and 4 KiB is far beyond what a row can show.
func compactObservationTreeList(nodes []ObservationNodeView) {
	for i := range nodes {
		if len(nodes[i].TextPreview) > 4096 {
			nodes[i].TextPreview = truncateUTF8Bytes(nodes[i].TextPreview, 4096)
		}
		compactObservationTreeList(nodes[i].Children)
	}
}

func truncateUTF8Bytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}
