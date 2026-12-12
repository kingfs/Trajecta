package query

import (
	"context"
	"errors"
	"strings"

	"github.com/kingfs/Trajecta/internal/app/dto"
	"github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// previewBudget bounds the per-item cassette read that produces a list preview.
// The list is a first screen; a large cassette must not delay it.
const previewBudget int64 = 64 << 10

// ErrCursorOffsetConflict is returned when a caller asks for both a keyset
// cursor and a deep offset page; the two paging models cannot be mixed.
var ErrCursorOffsetConflict = errors.New("cursor and page>1 are mutually exclusive")

// TraceListQuery is the app-level list request. Cursor is the opaque
// next_cursor from the previous page; Page is the transitional offset path.
type TraceListQuery struct {
	Page     int
	PageSize int
	Filter   store.ListFilter
	Cursor   string
}

// LoadTraceList builds one page of the traffic list. The columns come from the
// store projection (never `SELECT *`); previews are read only for the rows on
// this page and degrade to empty when the cassette is missing or over budget.
func LoadTraceList(ctx context.Context, st *store.Store, reader *cassette.Reader, query TraceListQuery) (dto.TraceList, error) {
	if reader == nil {
		reader = cassette.Shared()
	}
	cursor, err := store.DecodeCursor(query.Cursor)
	if err != nil {
		return dto.TraceList{}, err
	}
	if !cursor.RecordedAt.IsZero() && query.Page > 1 {
		return dto.TraceList{}, ErrCursorOffsetConflict
	}
	page, err := st.QueryTraceListRows(ctx, store.TraceListQuery{
		Page:     query.Page,
		PageSize: query.PageSize,
		Filter:   query.Filter,
		Cursor:   cursor,
	})
	if err != nil {
		return dto.TraceList{}, err
	}
	result := dto.TraceList{
		Items:    make([]dto.TraceListItem, 0, len(page.Rows)),
		Page:     page.Page,
		PageSize: page.PageSize,
		Total:    page.Total,
	}
	for _, row := range page.Rows {
		result.Items = append(result.Items, dto.TraceListItem{
			TraceID:          row.TraceID,
			RecordedAt:       row.RecordedAt,
			Model:            row.Model,
			Provider:         row.Provider,
			Endpoint:         row.Endpoint,
			StatusCode:       row.StatusCode,
			DurationMs:       row.DurationMs,
			TTFTMs:           row.TTFTMs,
			PromptTokens:     row.PromptTokens,
			CompletionTokens: row.CompletionTokens,
			TotalTokens:      row.TotalTokens,
			SessionID:        row.SessionID,
			Preview:          previewFor(ctx, reader, row.Path),
		})
	}
	if len(result.Items) > 0 && len(result.Items) == page.PageSize {
		last := result.Items[len(result.Items)-1]
		result.NextCursor = store.EncodeCursor(store.TraceCursor{RecordedAt: last.RecordedAt, TraceID: last.TraceID})
	}
	return result, nil
}

// previewFor returns the first user message, trimmed to one line. Any failure
// is an empty preview: the list must not fail because one cassette is gone.
func previewFor(ctx context.Context, reader *cassette.Reader, path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	data, err := reader.ReadBoundedLimit(ctx, path, previewBudget)
	if err != nil {
		return ""
	}
	prelude, err := recordfile.ParsePrelude(data)
	if err != nil || prelude.PayloadOffset <= 0 {
		return ""
	}
	payload := data[prelude.PayloadOffset:]
	bodyEnd := int(prelude.Header.Layout.ReqHeaderLen + prelude.Header.Layout.ReqBodyLen)
	if bodyEnd > len(payload) {
		return ""
	}
	body := payload[prelude.Header.Layout.ReqHeaderLen:bodyEnd]
	parsed, err := llm.ParseRequestForPath("/v1/chat/completions", "", body)
	if err != nil {
		return ""
	}
	for _, message := range parsed.Messages {
		if message.Role != "user" {
			continue
		}
		for _, block := range message.Content {
			if text := strings.TrimSpace(block.Text); text != "" {
				return truncatePreview(text)
			}
		}
	}
	return ""
}

func truncatePreview(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 120 {
		return text[:120] + "…"
	}
	return text
}
