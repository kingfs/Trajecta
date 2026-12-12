package store

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/kingfs/Trajecta/ent/dao/tracelog"
)

// TraceListRow is the list projection: only the columns the list renders. The
// full TraceLog row is wide; loading it for every list page was the P-03
// finding this task closes.
type TraceListRow struct {
	TraceID          string
	RecordedAt       time.Time
	Path             string
	Model            string
	Provider         string
	Endpoint         string
	StatusCode       int
	DurationMs       int64
	TTFTMs           int64
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	SessionID        string
}

// TraceListQuery is one page request. Page is kept for the transitional
// offset path; cursors arrive in Task 1.18.
type TraceListQuery struct {
	Page     int
	PageSize int
	Filter   ListFilter
}

// TraceListPage is the projection page.
type TraceListPage struct {
	Rows     []TraceListRow
	Total    int
	Page     int
	PageSize int
}

// QueryTraceListRows selects only the list columns from logs.
func (s *Store) QueryTraceListRows(ctx context.Context, query TraceListQuery) (TraceListPage, error) {
	page := query.Page
	if page < 1 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	predicates := buildTraceLogPredicates(query.Filter)
	predicates = append(predicates, clientVisibleTraceLogPredicate())

	total, err := s.client.TraceLog.Query().Where(predicates...).Count(ctx)
	if err != nil {
		return TraceListPage{}, err
	}
	rows, err := s.client.TraceLog.Query().
		Where(predicates...).
		Select(
			tracelog.FieldTraceID,
			tracelog.FieldRecordedAt,
			tracelog.FieldID,
			tracelog.FieldModel,
			tracelog.FieldProvider,
			tracelog.FieldEndpoint,
			tracelog.FieldStatusCode,
			tracelog.FieldDurationMs,
			tracelog.FieldTtftMs,
			tracelog.FieldPromptTokens,
			tracelog.FieldCompletionTokens,
			tracelog.FieldTotalTokens,
			tracelog.FieldSessionID,
		).
		Order(tracelog.ByRecordedAt(sql.OrderDesc())).
		Limit(pageSize).
		Offset((page - 1) * pageSize).
		All(ctx)
	if err != nil {
		return TraceListPage{}, err
	}
	pageRows := make([]TraceListRow, 0, len(rows))
	for _, row := range rows {
		pageRows = append(pageRows, TraceListRow{
			TraceID:          row.TraceID,
			RecordedAt:       row.RecordedAt,
			Path:             row.ID,
			Model:            row.Model,
			Provider:         row.Provider,
			Endpoint:         row.Endpoint,
			StatusCode:       row.StatusCode,
			DurationMs:       row.DurationMs,
			TTFTMs:           row.TtftMs,
			PromptTokens:     row.PromptTokens,
			CompletionTokens: row.CompletionTokens,
			TotalTokens:      row.TotalTokens,
			SessionID:        row.SessionID,
		})
	}
	return TraceListPage{Rows: pageRows, Total: total, Page: page, PageSize: pageSize}, nil
}
