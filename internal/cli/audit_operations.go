package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/appdb"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/spf13/cobra"
)

// auditOperationAuditsOptions holds the resolved flags of
// `trajecta audit operation-audits`, the offline counterpart of
// GET /api/operation-audits.
type auditOperationAuditsOptions struct {
	configPath string
	format     string
	stdout     io.Writer
	since      string
	until      string
	actor      string
	action     string
	targetType string
	targetID   string
	outcome    string
	source     string
	query      string
	limit      int
	cursor     string
}

// operationAuditItem mirrors the safe row the admin API returns. ChangeSummary
// is the decoded whitelisted JSON object, never raw request/response data.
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

// operationAuditListResult mirrors the page fields of GET /api/operation-audits.
type operationAuditListResult struct {
	Items       []operationAuditItem `json:"items"`
	Total       int                  `json:"total"`
	Limit       int                  `json:"limit"`
	NextCursor  string               `json:"next_cursor,omitempty"`
	HasMore     bool                 `json:"has_more"`
	RefreshedAt time.Time            `json:"refreshed_at"`
}

func newAuditOperationAuditsCommand(runtime *Runtime) *cobra.Command {
	opts := auditOperationAuditsOptions{}
	cmd := &cobra.Command{
		Use:     "operation-audits",
		Aliases: []string{"operations", "op-audits"},
		Short:   "Query stored management operation audit rows",
		Long: `Query the append-only management operation audit log read-only.

This is the offline CLI counterpart of GET /api/operation-audits. Filters are
combined with AND semantics. --since and --until accept RFC3339 timestamps or a
bare YYYY-MM-DD UTC date; a date-form --until includes the whole UTC day.
--q searches only safe identifier columns (action, actor username, target,
route pattern, error code, request id and client ip), never change summaries or
traffic/credential data.

JSON output returns the same page shape as the admin API: items, total, limit,
next_cursor, has_more and refreshed_at, with change_summary as an object. Pass
the previous page's next_cursor to --cursor to continue.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.configPath = runtime.ConfigPath()
			opts.format = runtime.OutputFormat()
			opts.stdout = cmd.OutOrStdout()
			return runAuditOperationAuditsWithOptions(opts)
		},
	}
	cmd.Flags().StringVar(&opts.since, "since", "", "Only rows occurred at or after this time (RFC3339 or YYYY-MM-DD, UTC)")
	cmd.Flags().StringVar(&opts.until, "until", "", "Only rows occurred at or before this time (RFC3339 or YYYY-MM-DD; a date includes the whole UTC day)")
	cmd.Flags().StringVar(&opts.actor, "actor", "", "Only rows for this actor username or numeric user id")
	cmd.Flags().StringVar(&opts.action, "action", "", "Only rows with this action, for example bundle.export")
	cmd.Flags().StringVar(&opts.targetType, "target-type", "", "Only rows for this target type")
	cmd.Flags().StringVar(&opts.targetID, "target-id", "", "Only rows for this target id")
	cmd.Flags().StringVar(&opts.outcome, "outcome", "", "Only rows with this outcome: success, failure or denied")
	cmd.Flags().StringVar(&opts.source, "source", "", "Only rows from this source: monitor, cli, mcp or system")
	cmd.Flags().StringVar(&opts.query, "q", "", "Case-insensitive substring search over safe identifier columns")
	cmd.Flags().IntVar(&opts.limit, "limit", 50, "Maximum rows to return (1-200; values above 200 are capped at 200)")
	cmd.Flags().StringVar(&opts.cursor, "cursor", "", "Keyset cursor from a previous page's next_cursor")
	return cmd
}

func runAuditOperationAuditsWithOptions(opts auditOperationAuditsOptions) error {
	filter, err := buildAuditOperationAuditsFilter(opts)
	if err != nil {
		return err
	}
	cfg, err := config.Load(opts.configPath)
	if err != nil {
		return ExitError{
			code:     ExitCodeAPI,
			category: ErrorCategoryAPI,
			errCode:  "CONFIG_LOAD_FAILED",
			message:  err.Error(),
		}
	}
	st, err := appdb.Open(cfg)
	if err != nil {
		return ExitError{
			code:     ExitCodeAPI,
			category: ErrorCategoryAPI,
			errCode:  "STORE_OPEN_FAILED",
			message:  err.Error(),
		}
	}
	defer func() {
		if err := st.Close(); err != nil {
			slog.Error("Close application store failed", "error", err)
		}
	}()

	page, err := st.ListOperationAudits(context.Background(), filter)
	if err != nil {
		return ExitError{
			code:     ExitCodeAPI,
			category: ErrorCategoryAPI,
			errCode:  "OPERATION_AUDITS_QUERY_FAILED",
			message:  err.Error(),
		}
	}
	result := operationAuditListResult{
		Items:       make([]operationAuditItem, 0, len(page.Items)),
		Total:       page.Total,
		Limit:       page.Limit,
		NextCursor:  page.NextCursor,
		HasMore:     page.HasMore,
		RefreshedAt: time.Now().UTC(),
	}
	for _, record := range page.Items {
		result.Items = append(result.Items, operationAuditItemFromRecord(record))
	}
	if err := WriteResult(stdoutOrDefault(opts.stdout), opts.format, "audit.operation_audits", result, func(w io.Writer) error {
		writeAuditOperationAuditsText(w, result)
		return nil
	}); err != nil {
		return ExitError{
			code:     ExitCodeInternal,
			category: ErrorCategoryInternal,
			errCode:  "OUTPUT_WRITE_FAILED",
			message:  err.Error(),
		}
	}
	return nil
}

func buildAuditOperationAuditsFilter(opts auditOperationAuditsOptions) (store.OperationAuditFilter, error) {
	filter := store.OperationAuditFilter{
		Actor:      strings.TrimSpace(opts.actor),
		Action:     strings.TrimSpace(opts.action),
		TargetType: strings.TrimSpace(opts.targetType),
		TargetID:   strings.TrimSpace(opts.targetID),
		Outcome:    strings.ToLower(strings.TrimSpace(opts.outcome)),
		Source:     strings.ToLower(strings.TrimSpace(opts.source)),
		Query:      strings.TrimSpace(opts.query),
		Limit:      opts.limit,
	}
	if filter.Limit <= 0 {
		return store.OperationAuditFilter{}, UsageError("--limit must be between 1 and 200", "limit")
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	switch filter.Outcome {
	case "", opaudit.OutcomeSuccess, opaudit.OutcomeFailure, opaudit.OutcomeDenied:
	default:
		return store.OperationAuditFilter{}, UsageError("--outcome must be one of: success, failure, denied", "outcome")
	}
	switch filter.Source {
	case "", opaudit.SourceMonitor, opaudit.SourceCLI, opaudit.SourceMCP, opaudit.SourceSystem:
	default:
		return store.OperationAuditFilter{}, UsageError("--source must be one of: monitor, cli, mcp, system", "source")
	}
	var err error
	if filter.Since, err = parseOperationAuditCLITime(opts.since, false, "since"); err != nil {
		return store.OperationAuditFilter{}, err
	}
	if filter.Until, err = parseOperationAuditCLITime(opts.until, true, "until"); err != nil {
		return store.OperationAuditFilter{}, err
	}
	if !filter.Since.IsZero() && !filter.Until.IsZero() && filter.Since.After(filter.Until) {
		return store.OperationAuditFilter{}, UsageError("--since must not be later than --until", "since")
	}
	cursor, err := store.DecodeOperationAuditCursor(opts.cursor)
	if err != nil {
		return store.OperationAuditFilter{}, UsageError("--cursor is not a valid operation-audit cursor", "cursor")
	}
	filter.Cursor = cursor
	return filter, nil
}

// parseOperationAuditCLITime mirrors the admin endpoint parser: RFC3339
// timestamps or a bare UTC calendar date, with date-form --until inclusive
// through the end of that UTC day.
func parseOperationAuditCLITime(value string, endOfDay bool, field string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	parsed, err := time.ParseInLocation("2006-01-02", value, time.UTC)
	if err != nil {
		return time.Time{}, UsageError(fmt.Sprintf("--%s %q is not an RFC3339 timestamp or YYYY-MM-DD date", field, value), field)
	}
	if endOfDay {
		return parsed.UTC().Add(24*time.Hour - time.Nanosecond), nil
	}
	return parsed.UTC(), nil
}

func operationAuditItemFromRecord(record store.OperationAuditRecord) operationAuditItem {
	summary := map[string]any{}
	if raw := strings.TrimSpace(record.ChangeSummaryJSON); raw != "" {
		if err := json.Unmarshal([]byte(raw), &summary); err != nil || summary == nil {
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

func writeAuditOperationAuditsText(w io.Writer, result operationAuditListResult) {
	fmt.Fprintf(w, "operation_audits: %d (total=%d limit=%d has_more=%t)\n", len(result.Items), result.Total, result.Limit, result.HasMore)
	if len(result.Items) == 0 {
		fmt.Fprintln(w, "no matching operation audit rows")
		return
	}
	for _, item := range result.Items {
		fmt.Fprintf(w, "- %s outcome=%s source=%s action=%s", item.OccurredAt.UTC().Format(time.RFC3339), item.Outcome, item.Source, item.Action)
		if actor := operationAuditActorText(item); actor != "" {
			fmt.Fprintf(w, " actor=%s", actor)
		}
		if target := operationAuditTargetText(item); target != "" {
			fmt.Fprintf(w, " target=%s", target)
		}
		if item.ErrorCode != "" {
			fmt.Fprintf(w, " error_code=%s", item.ErrorCode)
		}
		if item.HTTPMethod != "" || item.RoutePattern != "" {
			fmt.Fprintf(w, " route=%s %s", item.HTTPMethod, item.RoutePattern)
		}
		if item.RequestID != "" {
			fmt.Fprintf(w, " request_id=%s", item.RequestID)
		}
		if item.ClientIP != "" {
			fmt.Fprintf(w, " client_ip=%s", item.ClientIP)
		}
		fmt.Fprintln(w)
		if len(item.ChangeSummary) > 0 {
			if encoded, err := json.Marshal(item.ChangeSummary); err == nil {
				fmt.Fprintf(w, "  change_summary: %s\n", encoded)
			}
		}
	}
	if result.NextCursor != "" {
		fmt.Fprintf(w, "next_cursor: %s\n", result.NextCursor)
	}
}

func operationAuditActorText(item operationAuditItem) string {
	actor := item.ActorUsername
	if item.ActorUserID != 0 {
		if actor != "" {
			actor = fmt.Sprintf("%s(#%d)", actor, item.ActorUserID)
		} else {
			actor = fmt.Sprintf("#%d", item.ActorUserID)
		}
	}
	if item.ActorRole != "" {
		actor += "(" + item.ActorRole + ")"
	}
	if item.ActorTokenID != 0 {
		actor += fmt.Sprintf(" token#%d", item.ActorTokenID)
	}
	return actor
}

func operationAuditTargetText(item operationAuditItem) string {
	target := item.TargetType
	if item.TargetID != "" {
		if target != "" {
			target += ":" + item.TargetID
		} else {
			target = item.TargetID
		}
	}
	if target == "" {
		target = item.TargetLabel
	}
	if target != "" && item.TargetLabel != "" && item.TargetLabel != item.TargetID {
		target += "(" + item.TargetLabel + ")"
	}
	return target
}
