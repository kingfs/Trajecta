// Admin-only read endpoint for the operation audit log (#120 phase 1). It is a
// plain filter + keyset list over safe columns; there is no update or delete
// route here, and query parameters are never stored in a row or echoed back.

package monitor

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
)

type operationAuditItem struct {
	ID               string         `json:"id"`
	OccurredAt       time.Time      `json:"occurred_at"`
	Source           string         `json:"source"`
	ActorUserID      int            `json:"actor_user_id"`
	ActorUsername    string         `json:"actor_username"`
	ActorRole        string         `json:"actor_role"`
	ActorTokenID     int            `json:"actor_token_id"`
	ActorTokenPrefix string         `json:"actor_token_prefix"`
	Action           string         `json:"action"`
	TargetType       string         `json:"target_type"`
	TargetID         string         `json:"target_id"`
	TargetLabel      string         `json:"target_label"`
	Outcome          string         `json:"outcome"`
	ErrorCode        string         `json:"error_code"`
	HTTPMethod       string         `json:"http_method"`
	RoutePattern     string         `json:"route_pattern"`
	RequestID        string         `json:"request_id"`
	ClientIP         string         `json:"client_ip"`
	UserAgent        string         `json:"user_agent"`
	ChangeSummary    map[string]any `json:"change_summary"`
	CreatedAt        time.Time      `json:"created_at"`
}

type operationAuditListResponse struct {
	Items       []operationAuditItem `json:"items"`
	Total       int                  `json:"total"`
	Limit       int                  `json:"limit"`
	NextCursor  string               `json:"next_cursor,omitempty"`
	HasMore     bool                 `json:"has_more"`
	RefreshedAt time.Time            `json:"refreshed_at"`
}

// operationAuditsAPIHandler serves GET /api/operation-audits. It is gated by
// monitorAdminRequired at registration. The endpoint is read-only and reports
// only the safe columns stored by the audit write layer; it never returns the
// raw request path, query string or any request/response body.
func operationAuditsAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		filter, err := parseOperationAuditFilter(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		page, err := st.ListOperationAudits(r.Context(), filter)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query operation audits failed"})
			return
		}
		items := make([]operationAuditItem, 0, len(page.Items))
		for _, record := range page.Items {
			items = append(items, operationAuditItemFromRecord(record))
		}
		writeJSON(w, http.StatusOK, operationAuditListResponse{
			Items:       items,
			Total:       page.Total,
			Limit:       page.Limit,
			NextCursor:  page.NextCursor,
			HasMore:     page.HasMore,
			RefreshedAt: time.Now().UTC(),
		})
	}
}

func parseOperationAuditFilter(r *http.Request) (store.OperationAuditFilter, error) {
	query := r.URL.Query()
	filter := store.OperationAuditFilter{
		Actor:      strings.TrimSpace(query.Get("actor")),
		Action:     strings.TrimSpace(query.Get("action")),
		TargetType: strings.TrimSpace(query.Get("target_type")),
		TargetID:   strings.TrimSpace(query.Get("target_id")),
		Outcome:    strings.ToLower(strings.TrimSpace(query.Get("outcome"))),
		Source:     strings.ToLower(strings.TrimSpace(query.Get("source"))),
		Query:      strings.TrimSpace(query.Get("q")),
		Limit:      50,
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return store.OperationAuditFilter{}, errInvalidOperationAuditParameter("limit")
		}
		if limit > 200 {
			limit = 200
		}
		filter.Limit = limit
	}
	switch filter.Outcome {
	case "", opaudit.OutcomeSuccess, opaudit.OutcomeFailure, opaudit.OutcomeDenied:
	default:
		return store.OperationAuditFilter{}, errInvalidOperationAuditParameter("outcome")
	}
	switch filter.Source {
	case "", opaudit.SourceMonitor, opaudit.SourceCLI, opaudit.SourceMCP, opaudit.SourceSystem:
	default:
		return store.OperationAuditFilter{}, errInvalidOperationAuditParameter("source")
	}
	if raw := strings.TrimSpace(query.Get("since")); raw != "" {
		parsed, err := parseOperationAuditTime(raw, false)
		if err != nil {
			return store.OperationAuditFilter{}, errInvalidOperationAuditParameter("since")
		}
		filter.Since = parsed
	}
	if raw := strings.TrimSpace(query.Get("until")); raw != "" {
		parsed, err := parseOperationAuditTime(raw, true)
		if err != nil {
			return store.OperationAuditFilter{}, errInvalidOperationAuditParameter("until")
		}
		filter.Until = parsed
	}
	if !filter.Since.IsZero() && !filter.Until.IsZero() && filter.Since.After(filter.Until) {
		return store.OperationAuditFilter{}, errInvalidOperationAuditParameter("since>until")
	}
	cursor, err := store.DecodeOperationAuditCursor(query.Get("cursor"))
	if err != nil {
		return store.OperationAuditFilter{}, errInvalidOperationAuditParameter("cursor")
	}
	filter.Cursor = cursor
	return filter, nil
}

type invalidOperationAuditParameter string

func (e invalidOperationAuditParameter) Error() string {
	return "invalid " + string(e) + " parameter"
}

func errInvalidOperationAuditParameter(name string) error {
	return invalidOperationAuditParameter(name)
}

// parseOperationAuditTime accepts RFC3339 timestamps or a bare UTC calendar
// date. "until" given as a date is inclusive through the end of that UTC day.
func parseOperationAuditTime(value string, endOfDay bool) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, err
	}
	if endOfDay {
		return parsed.UTC().Add(24*time.Hour - time.Nanosecond), nil
	}
	return parsed.UTC(), nil
}

func operationAuditItemFromRecord(record store.OperationAuditRecord) operationAuditItem {
	summary := map[string]any{}
	if strings.TrimSpace(record.ChangeSummaryJSON) != "" {
		if err := json.Unmarshal([]byte(record.ChangeSummaryJSON), &summary); err != nil || summary == nil {
			summary = map[string]any{}
		}
	}
	return operationAuditItem{
		ID:               record.ID,
		OccurredAt:       record.OccurredAt.UTC(),
		Source:           record.Source,
		ActorUserID:      record.ActorUserID,
		ActorUsername:    record.ActorUsername,
		ActorRole:        record.ActorRole,
		ActorTokenID:     record.ActorTokenID,
		ActorTokenPrefix: record.ActorTokenPrefix,
		Action:           record.Action,
		TargetType:       record.TargetType,
		TargetID:         record.TargetID,
		TargetLabel:      record.TargetLabel,
		Outcome:          record.Outcome,
		ErrorCode:        record.ErrorCode,
		HTTPMethod:       record.HTTPMethod,
		RoutePattern:     record.RoutePattern,
		RequestID:        record.RequestID,
		ClientIP:         record.ClientIP,
		UserAgent:        record.UserAgent,
		ChangeSummary:    summary,
		CreatedAt:        record.CreatedAt.UTC(),
	}
}
