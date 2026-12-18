package query

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// ErrCursorOffsetConflict is returned when a caller asks for both a keyset
// cursor and a page greater than one; the two paging models cannot be mixed.
var ErrCursorOffsetConflict = errors.New("cursor and page>1 are mutually exclusive")

// ErrInvalidCursor marks a malformed keyset cursor. Its Error string stays the
// store's wording because the Monitor returns that exact text as the 400
// message.
var ErrInvalidCursor = errors.New("invalid cursor")

// invalidCursorError preserves store.DecodeCursor's message while letting the
// transport classify the failure as the legacy 400 rather than a 500.
type invalidCursorError struct{ err error }

func (e invalidCursorError) Error() string        { return e.err.Error() }
func (e invalidCursorError) Unwrap() error        { return e.err }
func (e invalidCursorError) Is(target error) bool { return target == ErrInvalidCursor }

// The trace-list row, audit and observation shapes are the canonical query
// types defined in trace_types.go and trace_list.go. These aliases keep the
// Legacy entry point's names while ensuring the list loader and the Monitor
// handlers share one definition and cannot drift.
type (
	TraceListLegacyItem      = TraceListItem
	TraceListLegacyAuditView = TraceAuditView
	TraceListObservationView = ObservationListView
)

// TraceListLegacyResponse is the JSON of GET /api/traces, mirroring
// internal/monitor.listResponse (including the P-14 keyset next_cursor).
type TraceListLegacyResponse struct {
	Items       []TraceListLegacyItem `json:"items"`
	Stats       TraceListLegacyStats  `json:"stats"`
	Page        int                   `json:"page"`
	PageSize    int                   `json:"page_size"`
	Total       int                   `json:"total"`
	TotalPages  int                   `json:"total_pages"`
	NextCursor  string                `json:"next_cursor,omitempty"`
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

// LoadTraceListLegacy builds one page of the trace list. A non-empty cursor
// selects the P-14 keyset path; an empty cursor keeps the page/page_size offset
// path. It mirrors the Monitor's list handler: stats, child-exchange counts,
// audit tallies and request previews are attached exactly where the handler
// attaches them.
func LoadTraceListLegacy(ctx context.Context, st *store.Store, page, pageSize int, filter store.ListFilter, cursorRaw string) (TraceListLegacyResponse, error) {
	cursor, err := store.DecodeCursor(cursorRaw)
	if err != nil {
		return TraceListLegacyResponse{}, invalidCursorError{err}
	}
	if !cursor.RecordedAt.IsZero() && page > 1 {
		return TraceListLegacyResponse{}, ErrCursorOffsetConflict
	}
	var result store.ListPageResult
	if !cursor.RecordedAt.IsZero() {
		result, err = st.ListPageAfter(pageSize, filter, cursor)
	} else {
		result, err = st.ListPage(page, pageSize, filter)
	}
	if err != nil {
		return TraceListLegacyResponse{}, fmt.Errorf("query error: %w", err)
	}
	stats, err := st.Stats(filter)
	if err != nil {
		return TraceListLegacyResponse{}, fmt.Errorf("stats error: %w", err)
	}
	response := TraceListLegacyResponse{
		Page:        result.Page,
		PageSize:    result.PageSize,
		Total:       result.Total,
		TotalPages:  result.TotalPages,
		Stats:       traceListLegacyStats(stats),
		RefreshedAt: time.Now().UTC(),
	}
	childrenByTrace, err := st.ListChildExchangesForEntries(result.Items)
	if err != nil {
		return TraceListLegacyResponse{}, fmt.Errorf("query child exchanges: %w", err)
	}
	for _, entry := range result.Items {
		item := TraceListItemFromEntry(entry)
		item.UpstreamCallCount = len(childrenByTrace[entry.ID])
		response.Items = append(response.Items, item)
	}
	if err := AttachTraceAudit(st, response.Items); err != nil {
		return TraceListLegacyResponse{}, fmt.Errorf("query trace audit: %w", err)
	}
	AttachTracePreviews(response.Items)
	if result.HasMore && len(result.Items) > 0 {
		last := result.Items[len(result.Items)-1]
		response.NextCursor = store.EncodeCursor(store.TraceCursor{
			RecordedAt: last.Header.Meta.Time,
			TraceID:    last.ID,
		})
	}
	return response, nil
}

func traceListLegacyStats(stats store.Stats) TraceListLegacyStats {
	return TraceListLegacyStats{
		TotalRequest:   stats.TotalRequest,
		AvgTTFT:        stats.AvgTTFT,
		TotalTokens:    stats.TotalTokens,
		SuccessRequest: stats.SuccessRequest,
		FailedRequest:  stats.FailedRequest,
		SuccessRate:    stats.SuccessRate,
		CurrentRPM:     stats.CurrentRPM,
		CurrentTPM:     stats.CurrentTPM,
		AvgRPM:         stats.AvgRPM,
		AvgTPM:         stats.AvgTPM,
		RatesSampledAt: stats.RatesSampledAt,
	}
}
