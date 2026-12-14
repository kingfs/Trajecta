package query

import (
	"context"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/store"
)

// The legacy trace-list JSON, moved here so the transport layer can serve it
// without importing the Monitor's view package (Task 1.37). Field tags mirror
// internal/monitor.listResponse exactly; the diff test in
// internal/transport/httpmonitor compares the two payloads.

type TraceListLegacyResponse struct {
	Items       []TraceListLegacyItem `json:"items"`
	Stats       TraceListLegacyStats  `json:"stats"`
	Page        int                   `json:"page"`
	PageSize    int                   `json:"page_size"`
	Total       int                   `json:"total"`
	TotalPages  int                   `json:"total_pages"`
	RefreshedAt time.Time             `json:"refreshed_at"`
}

type TraceListLegacyStats struct {
	TotalRequest   int       `json:"total_request"`
	AvgTTFT        int       `json:"avg_ttft"`
	TotalTokens    int       `json:"total_tokens"`
	SuccessRequest int       `json:"success_request"`
	FailedRequest  int       `json:"failed_request"`
	SuccessRate    float64   `json:"success_rate"`
	CurrentRPM     int       `json:"current_rpm"`
	CurrentTPM     int       `json:"current_tpm"`
	AvgRPM         float64   `json:"avg_rpm"`
	AvgTPM         float64   `json:"avg_tpm"`
	RatesSampledAt time.Time `json:"rates_sampled_at,omitempty"`
}

type TraceListLegacyItem struct {
	ID                      string                   `json:"id"`
	SessionID               string                   `json:"session_id,omitempty"`
	SessionSource           string                   `json:"session_source,omitempty"`
	RecordedAt              time.Time                `json:"recorded_at"`
	Model                   string                   `json:"model"`
	Provider                string                   `json:"provider"`
	SelectedUpstream        string                   `json:"selected_upstream_id,omitempty"`
	SelectedPreset          string                   `json:"selected_upstream_provider_preset,omitempty"`
	ClientHarness           string                   `json:"client_harness,omitempty"`
	ClientHarnessName       string                   `json:"client_harness_name,omitempty"`
	ClientHarnessVersion    string                   `json:"client_harness_version,omitempty"`
	ClientHarnessKind       string                   `json:"client_harness_kind,omitempty"`
	ClientHarnessConfidence string                   `json:"client_harness_confidence,omitempty"`
	ClientHarnessTags       []string                 `json:"client_harness_tags,omitempty"`
	Operation               string                   `json:"operation"`
	Endpoint                string                   `json:"endpoint"`
	Method                  string                   `json:"method"`
	URL                     string                   `json:"url"`
	StatusCode              int                      `json:"status_code"`
	DurationMs              int64                    `json:"duration_ms"`
	TTFTMs                  int64                    `json:"ttft_ms"`
	TotalTokens             int                      `json:"total_tokens"`
	PromptTokens            int                      `json:"prompt_tokens"`
	CompletionTokens        int                      `json:"completion_tokens"`
	CachedTokens            int                      `json:"cached_tokens"`
	IsStream                bool                     `json:"is_stream"`
	Error                   string                   `json:"error,omitempty"`
	RequestAuditID          string                   `json:"request_audit_id,omitempty"`
	ResponseID              string                   `json:"response_id,omitempty"`
	ExchangeID              string                   `json:"exchange_id,omitempty"`
	ExchangeKind            string                   `json:"exchange_kind,omitempty"`
	ExchangeRole            string                   `json:"exchange_role,omitempty"`
	ParentExchangeID        string                   `json:"parent_exchange_id,omitempty"`
	SequenceIndex           int                      `json:"sequence_index,omitempty"`
	UpstreamCallCount       int                      `json:"upstream_call_count,omitempty"`
	UpstreamCalls           []TraceListLegacyItem    `json:"upstream_calls,omitempty"`
	Observation             TraceListObservationView `json:"observation"`
	RequestPreview          string                   `json:"request_preview,omitempty"`
	Audit                   *TraceListAuditView      `json:"audit,omitempty"`
}

type TraceListObservationView struct {
	Status        string    `json:"status"`
	Parser        string    `json:"parser,omitempty"`
	ParserVersion string    `json:"parser_version,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
}

type TraceListAuditView struct {
	Total      int `json:"total"`
	Sensitive  int `json:"sensitive"`
	PII        int `json:"pii"`
	Credential int `json:"credential"`
	Other      int `json:"other"`
	Masked     int `json:"masked"`
	Findings   int `json:"findings"`
}

// LoadTraceListLegacy builds one page of the pre-transport JSON. It is the
// transitional bridge for /api/traces (default and ?legacy=1); the additive
// app/query DTO remains LoadTraceList.
func LoadTraceListLegacy(ctx context.Context, st *store.Store, reader *cassette.Reader, page, pageSize int, filter store.ListFilter) (TraceListLegacyResponse, error) {
	if reader == nil {
		reader = cassette.Shared()
	}
	result, err := st.ListPage(page, pageSize, filter)
	if err != nil {
		return TraceListLegacyResponse{}, err
	}
	stats, err := st.Stats(filter)
	if err != nil {
		return TraceListLegacyResponse{}, err
	}
	items := make([]TraceListLegacyItem, 0, len(result.Items))
	for _, entry := range result.Items {
		items = append(items, traceListLegacyItemFromEntry(entry))
	}
	if err := attachTraceListAudit(st, items); err != nil {
		return TraceListLegacyResponse{}, err
	}
	for index := range items {
		if path := strings.TrimSpace(result.Items[index].LogPath); path != "" {
			items[index].RequestPreview = previewFor(ctx, reader, path)
		}
	}
	return TraceListLegacyResponse{
		Items:       items,
		Stats:       legacyStats(stats),
		Page:        result.Page,
		PageSize:    result.PageSize,
		Total:       result.Total,
		TotalPages:  result.TotalPages,
		RefreshedAt: time.Now().UTC(),
	}, nil
}

func traceListLegacyItemFromEntry(entry store.LogEntry) TraceListLegacyItem {
	meta := entry.Header.Meta
	usage := entry.Header.Usage
	cached := 0
	if usage.PromptTokenDetails != nil {
		cached = usage.PromptTokenDetails.CachedTokens
	}
	observation := TraceListObservationView{
		Status:        strings.TrimSpace(entry.Observation.Status),
		Parser:        entry.Observation.Parser,
		ParserVersion: entry.Observation.ParserVersion,
		UpdatedAt:     entry.Observation.UpdatedAt,
	}
	if observation.Status == "" {
		observation.Status = "unparsed"
	}
	return TraceListLegacyItem{
		ID: entry.ID, SessionID: entry.SessionID, SessionSource: entry.SessionSource,
		RecordedAt: meta.Time, Model: meta.Model, Provider: meta.Provider,
		SelectedUpstream: meta.SelectedUpstreamID, SelectedPreset: meta.SelectedUpstreamProviderPreset,
		ClientHarness: meta.ClientHarness, ClientHarnessName: meta.ClientHarnessName,
		ClientHarnessVersion: meta.ClientHarnessVersion, ClientHarnessKind: meta.ClientHarnessKind,
		ClientHarnessConfidence: meta.ClientHarnessConfidence, ClientHarnessTags: meta.ClientHarnessTags,
		Operation: meta.Operation, Endpoint: meta.Endpoint, Method: meta.Method, URL: meta.URL,
		StatusCode: meta.StatusCode, DurationMs: meta.DurationMs, TTFTMs: meta.TTFTMs,
		TotalTokens: usage.TotalTokens, PromptTokens: usage.PromptTokens, CompletionTokens: usage.CompletionTokens,
		CachedTokens: cached, IsStream: entry.Header.Layout.IsStream, Error: meta.Error,
		RequestAuditID: meta.RequestAuditID, ResponseID: meta.ResponseID,
		ExchangeID: meta.ExchangeID, ExchangeKind: meta.ExchangeKind, ExchangeRole: meta.ExchangeRole,
		ParentExchangeID: meta.ParentExchangeID, SequenceIndex: meta.SequenceIndex,
		Observation: observation,
	}
}

func legacyStats(stats store.Stats) TraceListLegacyStats {
	return TraceListLegacyStats{
		TotalRequest: stats.TotalRequest, AvgTTFT: stats.AvgTTFT, TotalTokens: stats.TotalTokens,
		SuccessRequest: stats.SuccessRequest, FailedRequest: stats.FailedRequest, SuccessRate: stats.SuccessRate,
		CurrentRPM: stats.CurrentRPM, CurrentTPM: stats.CurrentTPM, AvgRPM: stats.AvgRPM, AvgTPM: stats.AvgTPM,
		RatesSampledAt: stats.RatesSampledAt,
	}
}

func attachTraceListAudit(st *store.Store, items []TraceListLegacyItem) error {
	ids := make([]string, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		if item.ID != "" {
			if _, ok := seen[item.ID]; !ok {
				seen[item.ID] = struct{}{}
				ids = append(ids, item.ID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	findings, err := st.CountFindingsByTraceIDs(ids)
	if err != nil {
		return err
	}
	masks, err := st.CountCredentialMaskAuditsByTraceIDs(ids)
	if err != nil {
		return err
	}
	views := map[string]*TraceListAuditView{}
	for traceID, counts := range findings {
		view := ensureLegacyAudit(views, traceID)
		for _, count := range counts {
			view.Findings += count.Count
			switch {
			case strings.EqualFold(count.Category, "pii_leak"):
				view.PII += count.Count
			case strings.EqualFold(count.Category, "credential_leak"):
				view.Credential += count.Count
			}
		}
	}
	for traceID, counts := range masks {
		view := ensureLegacyAudit(views, traceID)
		for _, count := range counts {
			view.Masked += count.Count
			kind := strings.ToLower(strings.TrimSpace(count.Kind))
			if kind == "national_id" || kind == "mobile" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(count.Rule)), "pii.") {
				view.PII += count.Count
			} else {
				view.Credential += count.Count
			}
		}
	}
	for index := range items {
		view := views[items[index].ID]
		if view == nil || view.Masked+view.Findings == 0 {
			continue
		}
		view.Total = view.Masked + view.Findings
		view.Sensitive = view.PII + view.Credential
		view.Other = view.Total - view.Sensitive
		if view.Other < 0 {
			view.Other = 0
		}
		items[index].Audit = view
	}
	return nil
}

func ensureLegacyAudit(views map[string]*TraceListAuditView, traceID string) *TraceListAuditView {
	if view, ok := views[traceID]; ok {
		return view
	}
	view := &TraceListAuditView{}
	views[traceID] = view
	return view
}
