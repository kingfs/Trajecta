package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// OperationAuditRecord is one append-only management-operation evidence row.
//
// It is deliberately not an ent business entity: rows are inserted and read
// through raw SQL, never updated, and the filters are simple equality/time/
// keyset predicates shared by SQLite and Postgres. The ent schema exists so the
// table participates in schema generation and migration parity; the write and
// read contract lives here.
//
// No field may carry a password, password hash, full token, API key, credential
// or request/response body. change_summary_json is built from a whitelist by
// internal/opaudit.
type OperationAuditRecord struct {
	ID                string    `json:"id"`
	OccurredAt        time.Time `json:"occurred_at"`
	Source            string    `json:"source"`
	ActorUserID       int       `json:"actor_user_id"`
	ActorUsername     string    `json:"actor_username"`
	ActorRole         string    `json:"actor_role"`
	ActorTokenID      int       `json:"actor_token_id"`
	ActorTokenPrefix  string    `json:"actor_token_prefix"`
	Action            string    `json:"action"`
	TargetType        string    `json:"target_type"`
	TargetID          string    `json:"target_id"`
	TargetLabel       string    `json:"target_label"`
	Outcome           string    `json:"outcome"`
	ErrorCode         string    `json:"error_code"`
	HTTPMethod        string    `json:"http_method"`
	RoutePattern      string    `json:"route_pattern"`
	RequestID         string    `json:"request_id"`
	ClientIP          string    `json:"client_ip"`
	UserAgent         string    `json:"user_agent"`
	ChangeSummaryJSON string    `json:"change_summary_json"`
	CreatedAt         time.Time `json:"created_at"`
}

// OperationAuditFilter narrows the admin operation-audit list. Every field is
// optional; zero values mean "no restriction". Query searches only safe
// identifier columns, never change_summary_json or any traffic/credential data.
type OperationAuditFilter struct {
	Since      time.Time
	Until      time.Time
	Actor      string
	Action     string
	TargetType string
	TargetID   string
	Outcome    string
	Source     string
	Query      string
	Limit      int
	Cursor     OperationAuditCursor
}

// OperationAuditCursor is the keyset position of the audit list: the row's
// occurred_at plus its unique id. The list order is (occurred_at DESC, id DESC).
type OperationAuditCursor struct {
	OccurredAt time.Time
	ID         string
}

// OperationAuditPage is one keyset page of audit rows.
type OperationAuditPage struct {
	Items      []OperationAuditRecord `json:"items"`
	Total      int                    `json:"total"`
	Limit      int                    `json:"limit"`
	NextCursor string                 `json:"next_cursor,omitempty"`
	HasMore    bool                   `json:"has_more"`
}

// EncodeOperationAuditCursor serialises the keyset position.
func EncodeOperationAuditCursor(cursor OperationAuditCursor) string {
	if cursor.OccurredAt.IsZero() || strings.TrimSpace(cursor.ID) == "" {
		return ""
	}
	raw := strconv.FormatInt(cursor.OccurredAt.UTC().UnixNano(), 10) + ":" + cursor.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeOperationAuditCursor parses a next_cursor value. Empty means first page.
func DecodeOperationAuditCursor(value string) (OperationAuditCursor, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return OperationAuditCursor{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return OperationAuditCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	parts := strings.SplitN(string(raw), ":", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" {
		return OperationAuditCursor{}, errors.New("invalid cursor payload")
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return OperationAuditCursor{}, fmt.Errorf("invalid cursor timestamp: %w", err)
	}
	return OperationAuditCursor{OccurredAt: time.Unix(0, nanos).UTC(), ID: parts[1]}, nil
}

const operationAuditInsertSQL = `INSERT INTO operation_audit_logs (
	id, occurred_at, source, actor_user_id, actor_username, actor_role,
	actor_token_id, actor_token_prefix, action, target_type, target_id,
	target_label, outcome, error_code, http_method, route_pattern, request_id,
	client_ip, user_agent, change_summary_json, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

// InsertOperationAudit appends one audit row. There is intentionally no
// update/delete counterpart; the table is append-only from the normal
// management surface. Callers may pass a transaction-scoped Store view so the
// row commits atomically with a configuration change.
func (s *Store) InsertOperationAudit(ctx context.Context, record OperationAuditRecord) error {
	if s == nil || s.db == nil {
		return errorsNewStoreClosed()
	}
	record.ID = strings.TrimSpace(record.ID)
	record.Action = strings.TrimSpace(record.Action)
	record.Outcome = strings.ToLower(strings.TrimSpace(record.Outcome))
	if record.ID == "" {
		return errors.New("operation audit: id is required")
	}
	if record.Action == "" {
		return errors.New("operation audit: action is required")
	}
	if record.Outcome == "" {
		return errors.New("operation audit: outcome is required")
	}
	now := time.Now().UTC()
	if record.OccurredAt.IsZero() {
		record.OccurredAt = now
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	summary := strings.TrimSpace(record.ChangeSummaryJSON)
	if summary == "" {
		summary = "{}"
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(summary), &decoded); err != nil || decoded == nil {
		return errors.New("operation audit: change_summary_json must be a JSON object")
	}
	args := []any{
		textPreview(record.ID, 128),
		record.OccurredAt.UTC(),
		textPreview(record.Source, 32),
		record.ActorUserID,
		textPreview(record.ActorUsername, 128),
		textPreview(record.ActorRole, 32),
		record.ActorTokenID,
		textPreview(record.ActorTokenPrefix, 32),
		textPreview(record.Action, 128),
		textPreview(record.TargetType, 64),
		textPreview(record.TargetID, 256),
		textPreview(record.TargetLabel, 256),
		textPreview(record.Outcome, 16),
		textPreview(record.ErrorCode, 64),
		textPreview(record.HTTPMethod, 16),
		textPreview(record.RoutePattern, 256),
		textPreview(record.RequestID, 128),
		textPreview(record.ClientIP, 64),
		textPreview(record.UserAgent, 512),
		// opaudit already bounds every whitelisted key/value; truncating the
		// serialized object here could turn it into invalid JSON.
		summary,
		record.CreatedAt.UTC(),
	}
	if _, err := s.db.ExecContext(ctx, operationAuditInsertSQL, args...); err != nil {
		return fmt.Errorf("insert operation audit: %w", err)
	}
	return nil
}

// ListOperationAudits returns a newest-first keyset page of audit rows. It is
// read-only; no write path updates or deletes rows in this table.
func (s *Store) ListOperationAudits(ctx context.Context, filter OperationAuditFilter) (OperationAuditPage, error) {
	if s == nil || s.db == nil {
		return OperationAuditPage{}, errorsNewStoreClosed()
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	whereClauses, args := buildOperationAuditFilterClause(filter)
	baseWhere := "1 = 1"
	if len(whereClauses) > 0 {
		baseWhere = strings.Join(whereClauses, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM operation_audit_logs WHERE `+baseWhere, args...).Scan(&total); err != nil {
		return OperationAuditPage{}, fmt.Errorf("count operation audits: %w", err)
	}
	pageWhere := baseWhere
	pageArgs := append([]any{}, args...)
	if !filter.Cursor.OccurredAt.IsZero() && strings.TrimSpace(filter.Cursor.ID) != "" {
		pageWhere += ` AND (occurred_at < ? OR (occurred_at = ? AND id < ?))`
		cursorTime := filter.Cursor.OccurredAt.UTC()
		pageArgs = append(pageArgs, cursorTime, cursorTime, filter.Cursor.ID)
	}
	pageArgs = append(pageArgs, limit+1)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, occurred_at, source, actor_user_id, actor_username, actor_role,
			actor_token_id, actor_token_prefix, action, target_type, target_id,
			target_label, outcome, error_code, http_method, route_pattern, request_id,
			client_ip, user_agent, change_summary_json, created_at
		FROM operation_audit_logs
		WHERE `+pageWhere+`
		ORDER BY occurred_at DESC, id DESC
		LIMIT ?`, pageArgs...)
	if err != nil {
		return OperationAuditPage{}, fmt.Errorf("list operation audits: %w", err)
	}
	defer rows.Close()
	items := make([]OperationAuditRecord, 0, limit+1)
	for rows.Next() {
		record, err := scanOperationAudit(rows)
		if err != nil {
			return OperationAuditPage{}, err
		}
		items = append(items, record)
	}
	if err := rows.Err(); err != nil {
		return OperationAuditPage{}, err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	nextCursor := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = EncodeOperationAuditCursor(OperationAuditCursor{OccurredAt: last.OccurredAt, ID: last.ID})
	}
	return OperationAuditPage{
		Items:      items,
		Total:      total,
		Limit:      limit,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// CountOperationAuditsBefore reports how many audit rows an explicit cleanup
// would delete. It exists so the cleanup command can dry-run without deleting.
func (s *Store) CountOperationAuditsBefore(ctx context.Context, cutoff time.Time) (int, error) {
	if s == nil || s.db == nil {
		return 0, errorsNewStoreClosed()
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM operation_audit_logs WHERE occurred_at < ?`, cutoff.UTC()).Scan(&count); err != nil {
		return 0, fmt.Errorf("count operation audits: %w", err)
	}
	return count, nil
}

// DeleteOperationAuditsBefore deletes audit rows older than cutoff. It is the
// single explicit retention path for the append-only table: ordinary
// management writes only insert rows, and the CLI `db cleanup
// operation-audits --apply` command is the only production caller. The guard
// test in operation_audit_append_only_test.go pins both facts.
func (s *Store) DeleteOperationAuditsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errorsNewStoreClosed()
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM operation_audit_logs WHERE occurred_at < ?`, cutoff.UTC())
	if err != nil {
		return 0, fmt.Errorf("delete operation audits: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete operation audits: %w", err)
	}
	return affected, nil
}

func buildOperationAuditFilterClause(filter OperationAuditFilter) ([]string, []any) {
	var clauses []string
	var args []any
	if !filter.Since.IsZero() {
		clauses = append(clauses, `occurred_at >= ?`)
		args = append(args, filter.Since.UTC())
	}
	if !filter.Until.IsZero() {
		clauses = append(clauses, `occurred_at <= ?`)
		args = append(args, filter.Until.UTC())
	}
	if actor := strings.TrimSpace(filter.Actor); actor != "" {
		if id, err := strconv.Atoi(actor); err == nil && id > 0 {
			clauses = append(clauses, `(actor_user_id = ? OR LOWER(actor_username) = LOWER(?))`)
			args = append(args, id, actor)
		} else {
			clauses = append(clauses, `LOWER(actor_username) = LOWER(?)`)
			args = append(args, actor)
		}
	}
	if action := strings.TrimSpace(filter.Action); action != "" {
		clauses = append(clauses, `LOWER(action) = LOWER(?)`)
		args = append(args, action)
	}
	if targetType := strings.TrimSpace(filter.TargetType); targetType != "" {
		clauses = append(clauses, `LOWER(target_type) = LOWER(?)`)
		args = append(args, targetType)
	}
	if targetID := strings.TrimSpace(filter.TargetID); targetID != "" {
		clauses = append(clauses, `target_id = ?`)
		args = append(args, targetID)
	}
	if outcome := strings.TrimSpace(filter.Outcome); outcome != "" {
		clauses = append(clauses, `LOWER(outcome) = LOWER(?)`)
		args = append(args, outcome)
	}
	if source := strings.TrimSpace(filter.Source); source != "" {
		clauses = append(clauses, `LOWER(source) = LOWER(?)`)
		args = append(args, source)
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		pattern := "%" + strings.ToLower(escapeLike(query)) + "%"
		searchColumns := []string{
			"action", "actor_username", "target_type", "target_id",
			"target_label", "route_pattern", "error_code", "request_id", "client_ip",
		}
		parts := make([]string, 0, len(searchColumns))
		for _, column := range searchColumns {
			parts = append(parts, `LOWER(`+column+`) LIKE LOWER(?) ESCAPE '\'`)
			args = append(args, pattern)
		}
		clauses = append(clauses, "("+strings.Join(parts, " OR ")+")")
	}
	return clauses, args
}

type operationAuditScanner interface {
	Scan(dest ...any) error
}

func scanOperationAudit(row operationAuditScanner) (OperationAuditRecord, error) {
	var record OperationAuditRecord
	var occurredAt, createdAt any
	if err := row.Scan(
		&record.ID,
		&occurredAt,
		&record.Source,
		&record.ActorUserID,
		&record.ActorUsername,
		&record.ActorRole,
		&record.ActorTokenID,
		&record.ActorTokenPrefix,
		&record.Action,
		&record.TargetType,
		&record.TargetID,
		&record.TargetLabel,
		&record.Outcome,
		&record.ErrorCode,
		&record.HTTPMethod,
		&record.RoutePattern,
		&record.RequestID,
		&record.ClientIP,
		&record.UserAgent,
		&record.ChangeSummaryJSON,
		&createdAt,
	); err != nil {
		return OperationAuditRecord{}, err
	}
	var err error
	if record.OccurredAt, err = timeParseValue(occurredAt); err != nil {
		return OperationAuditRecord{}, fmt.Errorf("parse operation audit occurred_at: %w", err)
	}
	if record.CreatedAt, err = timeParseValue(createdAt); err != nil {
		return OperationAuditRecord{}, fmt.Errorf("parse operation audit created_at: %w", err)
	}
	if strings.TrimSpace(record.ChangeSummaryJSON) == "" {
		record.ChangeSummaryJSON = "{}"
	}
	return record, nil
}
