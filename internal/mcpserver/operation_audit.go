// MCP operation-audit surface (#120 phase 2): the admin-only query tool and
// the audit rows recorded by the two MCP write tools.
//
// The query tool goes through the Monitor's existing /api/operation-audits
// handler on the internal mux, so the admin gate and filter validation are the
// same code the Monitor uses. The write tools call the reanalysis service
// directly, so they record exactly one row themselves instead of relying on an
// HTTP audit middleware (which they bypass).

package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// queryOperationAuditsInput mirrors the GET /api/operation-audits query
// parameters. Every field is optional; an invalid value is rejected by the
// admin API with a 400-equivalent tool error and is never persisted.
type queryOperationAuditsInput struct {
	Since      string `json:"since,omitempty" jsonschema:"optional lower bound: RFC3339 timestamp or YYYY-MM-DD UTC date; only rows at or after it"`
	Until      string `json:"until,omitempty" jsonschema:"optional upper bound: RFC3339 timestamp or YYYY-MM-DD UTC date; a date is inclusive through the end of that UTC day"`
	Actor      string `json:"actor,omitempty" jsonschema:"optional actor filter: username or numeric user id"`
	Action     string `json:"action,omitempty" jsonschema:"optional exact action filter, for example trace.reanalyze or channel.update"`
	TargetType string `json:"target_type,omitempty" jsonschema:"optional target type filter, for example trace, session, channel, or settings"`
	TargetID   string `json:"target_id,omitempty" jsonschema:"optional exact target identifier filter"`
	Outcome    string `json:"outcome,omitempty" jsonschema:"optional outcome filter: success, failure, or denied"`
	Source     string `json:"source,omitempty" jsonschema:"optional source filter: monitor, cli, mcp, or system"`
	Query      string `json:"q,omitempty" jsonschema:"optional free-text query over safe audit identifier fields"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum items per page, default 50, max 200"`
	Cursor     string `json:"cursor,omitempty" jsonschema:"opaque pagination cursor from a previous response's next_cursor"`
}

type operationAuditItemOutput struct {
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

type operationAuditListOutput struct {
	Items       []operationAuditItemOutput `json:"items"`
	Total       int                        `json:"total"`
	Limit       int                        `json:"limit"`
	NextCursor  string                     `json:"next_cursor"`
	HasMore     bool                       `json:"has_more"`
	RefreshedAt time.Time                  `json:"refreshed_at"`
}

// queryOperationAudits lists the append-only management operation audit log.
// It is admin-only: the Monitor's admin gate rejects a non-admin principal (and
// an unauthenticated caller) before the store is read.
func (a *serverAPI) queryOperationAudits(ctx context.Context, req *mcp.CallToolRequest, in *queryOperationAuditsInput) (*mcp.CallToolResult, *operationAuditListOutput, error) {
	if in == nil {
		in = &queryOperationAuditsInput{}
	}
	values := url.Values{}
	setIfNotEmpty(values, "since", in.Since)
	setIfNotEmpty(values, "until", in.Until)
	setIfNotEmpty(values, "actor", in.Actor)
	setIfNotEmpty(values, "action", in.Action)
	setIfNotEmpty(values, "target_type", in.TargetType)
	setIfNotEmpty(values, "target_id", in.TargetID)
	setIfNotEmpty(values, "outcome", in.Outcome)
	setIfNotEmpty(values, "source", in.Source)
	setIfNotEmpty(values, "q", in.Query)
	if in.Limit != 0 {
		// A non-positive limit is passed through so the admin API rejects it
		// instead of silently substituting the default; an omitted limit (0)
		// keeps the API default of 50.
		values.Set("limit", strconv.Itoa(in.Limit))
	}
	setIfNotEmpty(values, "cursor", in.Cursor)

	var out operationAuditListOutput
	if err := a.getJSON(ctx, "/api/operation-audits", values, &out); err != nil {
		return nil, nil, err
	}
	if out.Items == nil {
		out.Items = []operationAuditItemOutput{}
	}
	return nil, &out, nil
}

// RequestMetaMiddleware attaches operation-audit request metadata to the request
// context before the MCP streamable handler creates a session, so MCP write
// tools can stamp the request id, HTTP method, normalized route pattern, client
// IP and user agent on the rows they record. Like the Monitor middleware it
// stores only the normalized route pattern, never the raw path or query string,
// and it returns the generated request id in X-Request-Id.
func RequestMetaMiddleware(next http.Handler, routePattern string) http.Handler {
	if next == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	routePattern = strings.TrimSpace(routePattern)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := opaudit.NewRequestID()
		w.Header().Set("X-Request-Id", requestID)
		meta := opaudit.Meta{
			Source:       opaudit.SourceMCP,
			RequestID:    requestID,
			HTTPMethod:   strings.ToUpper(strings.TrimSpace(r.Method)),
			RoutePattern: routePattern,
			ClientIP:     mcpRequestClientIP(r),
			UserAgent:    r.UserAgent(),
		}
		next.ServeHTTP(w, r.WithContext(opaudit.WithRequestMeta(r.Context(), meta)))
	})
}

func mcpRequestClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

// recordMCPAudit appends one source=mcp operation-audit row. It takes the actor
// from the authenticated principal and the request metadata from the middleware
// above; when either is absent the corresponding fields stay blank. A failed
// audit write is logged as a warning and never masks a completed operation.
func (a *serverAPI) recordMCPAudit(ctx context.Context, action, targetType, targetID, targetLabel, outcome, errorCode string, summary map[string]any) {
	if a == nil || a.store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	meta := opaudit.Meta{Source: opaudit.SourceMCP}
	if requestMeta, ok := opaudit.RequestMetaFromContext(ctx); ok {
		meta.RequestID = requestMeta.RequestID
		meta.HTTPMethod = requestMeta.HTTPMethod
		meta.RoutePattern = requestMeta.RoutePattern
		meta.ClientIP = requestMeta.ClientIP
		meta.UserAgent = requestMeta.UserAgent
	}
	if principal, ok := auth.PrincipalFromContext(ctx); ok {
		meta.ActorUserID = principal.UserID
		meta.ActorUsername = principal.Username
		meta.ActorRole = principal.Role
		meta.ActorTokenID = principal.TokenID
		if a.tokenPrefix != nil && principal.TokenID > 0 {
			meta.ActorTokenPrefix = a.tokenPrefix(ctx, principal.Username, principal.TokenID)
		}
	}
	entry := opaudit.EntryFromMeta(meta, summary)
	entry.Action = action
	entry.TargetType = targetType
	entry.TargetID = targetID
	entry.TargetLabel = targetLabel
	entry.Outcome = outcome
	entry.ErrorCode = errorCode

	recorder := a.auditRecorder
	if recorder == nil {
		recorder = opaudit.NewRecorder(a.store)
	}
	if err := recorder.Record(ctx, entry); err != nil {
		slog.Warn("record mcp operation audit failed", "action", action, "outcome", outcome)
	}
}

func reanalysisMode(async bool) string {
	if async {
		return "async"
	}
	return "sync"
}

// reanalysisFailureCode maps a reanalysis error to a closed, safe audit code.
// The raw error text is returned to the caller unchanged but is never persisted:
// it can contain trace/session ids, paths or parser output.
func reanalysisFailureCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "reanalyze_failed"
	}
}
