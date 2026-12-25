package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func mcpViewerContext() context.Context {
	return auth.WithPrincipal(context.Background(), auth.Principal{
		UserID:   2,
		Username: "viewer-test",
		Role:     auth.RoleViewer,
		Scope:    auth.ScopeAll,
	})
}

// seedOperationAuditRows writes four rows through the production Recorder so
// the query test sees the same shape real write points persist.
func seedOperationAuditRows(t *testing.T, st *store.Store) {
	t.Helper()
	recorder := opaudit.NewRecorder(st)
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	entries := []opaudit.Entry{{
		ID:            "audit-qa-1",
		OccurredAt:    base,
		CreatedAt:     base,
		Source:        opaudit.SourceMonitor,
		ActorUserID:   1,
		ActorUsername: "alice",
		ActorRole:     auth.RoleAdmin,
		Action:        "channel.update",
		TargetType:    "channel",
		TargetID:      "c1",
		TargetLabel:   "channel-one",
		Outcome:       opaudit.OutcomeSuccess,
		HTTPMethod:    "PATCH",
		RoutePattern:  "/api/channels/{channel_id}",
		RequestID:     "req-qa-1",
		ClientIP:      "127.0.0.1",
		UserAgent:     "audit-test-agent",
		ChangeSummary: map[string]any{"name": "channel-one"},
	}, {
		ID:            "audit-qa-2",
		OccurredAt:    base.Add(time.Hour),
		CreatedAt:     base.Add(time.Hour),
		Source:        opaudit.SourceMonitor,
		ActorUserID:   3,
		ActorUsername: "bob",
		ActorRole:     auth.RoleViewer,
		Action:        "channel.delete",
		TargetType:    "channel",
		TargetID:      "c2",
		Outcome:       opaudit.OutcomeFailure,
		ErrorCode:     "not_found",
		HTTPMethod:    "DELETE",
		RoutePattern:  "/api/channels/{channel_id}",
		RequestID:     "req-qa-2",
		ChangeSummary: map[string]any{"deleted": true},
		ClientIP:      "127.0.0.2",
	}, {
		ID:               "audit-qa-3",
		OccurredAt:       base.Add(26 * time.Hour),
		CreatedAt:        base.Add(26 * time.Hour),
		Source:           opaudit.SourceMCP,
		ActorUserID:      5,
		ActorUsername:    "carol",
		ActorRole:        auth.RoleAdmin,
		ActorTokenID:     7,
		ActorTokenPrefix: "sk-mcp-prefix",
		Action:           "trace.reanalyze",
		TargetType:       "trace",
		TargetID:         "t1",
		Outcome:          opaudit.OutcomeSuccess,
		HTTPMethod:       "POST",
		RoutePattern:     "/mcp",
		RequestID:        "req-qa-3",
		ChangeSummary:    map[string]any{"mode": "sync", "reparse": true, "scan": true},
	}, {
		ID:            "audit-qa-4",
		OccurredAt:    base.Add(27 * time.Hour),
		CreatedAt:     base.Add(27 * time.Hour),
		Source:        opaudit.SourceCLI,
		ActorUserID:   0,
		ActorUsername: "alice",
		Action:        "session.reanalyze",
		TargetType:    "session",
		TargetID:      "s1",
		TargetLabel:   "sess-one",
		Outcome:       opaudit.OutcomeDenied,
		ErrorCode:     "forbidden",
		ChangeSummary: map[string]any{"mode": "async", "reparse": true, "scan": true},
	}}
	for _, entry := range entries {
		if err := recorder.Record(context.Background(), entry); err != nil {
			t.Fatalf("record audit fixture %q error = %v", entry.ID, err)
		}
	}
}

func callMCPTool(t *testing.T, session *mcp.ClientSession, ctx context.Context, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	var params *mcp.CallToolParams
	if args == nil {
		params = &mcp.CallToolParams{Name: name}
	} else {
		params = &mcp.CallToolParams{Name: name, Arguments: args}
	}
	result, err := session.CallTool(ctx, params)
	if err != nil {
		t.Fatalf("CallTool(%s) error = %v", name, err)
	}
	if result.IsError {
		return nil, mcpResultText(result)
	}
	payload, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("CallTool(%s) structured content = %T, want map", name, result.StructuredContent)
	}
	return payload, ""
}

func mcpResultText(result *mcp.CallToolResult) string {
	if result == nil {
		return ""
	}
	parts := make([]string, 0, len(result.Content))
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%+v", result.Content)
	}
	return strings.Join(parts, "\n")
}

func TestQueryOperationAuditsToolAdminFiltersAndPagination(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	seedOperationAuditRows(t, st)

	server := New(st, Options{})
	session, err := connectClient(mcpTestAdminContext(), server)
	if err != nil {
		t.Fatalf("connectClient() error = %v", err)
	}
	defer session.Close()

	page1, errText := callMCPTool(t, session, mcpTestAdminContext(), "query_operation_audits", map[string]any{"limit": 2})
	if errText != "" {
		t.Fatalf("query_operation_audits(limit=2) error = %q", errText)
	}
	if got := int(page1["total"].(float64)); got != 4 {
		t.Fatalf("page1.total = %d, want 4", got)
	}
	if got := int(page1["limit"].(float64)); got != 2 {
		t.Fatalf("page1.limit = %d, want 2", got)
	}
	if got := page1["has_more"].(bool); !got {
		t.Fatalf("page1.has_more = false, want true")
	}
	nextCursor, _ := page1["next_cursor"].(string)
	if nextCursor == "" {
		t.Fatalf("page1.next_cursor is empty; want keyset cursor")
	}
	if _, ok := page1["refreshed_at"].(string); !ok {
		t.Fatalf("page1.refreshed_at = %v, want timestamp", page1["refreshed_at"])
	}
	page1Items := page1["items"].([]any)
	if len(page1Items) != 2 {
		t.Fatalf("len(page1.items) = %d, want 2", len(page1Items))
	}
	first := page1Items[0].(map[string]any)
	if first["id"] != "audit-qa-4" {
		t.Fatalf("page1.items[0].id = %v, want audit-qa-4 (newest first)", first["id"])
	}
	second := page1Items[1].(map[string]any)
	if second["id"] != "audit-qa-3" {
		t.Fatalf("page1.items[1].id = %v, want audit-qa-3", second["id"])
	}
	for _, key := range []string{
		"id", "occurred_at", "source", "actor_user_id", "actor_username", "actor_role",
		"actor_token_id", "actor_token_prefix", "action", "target_type", "target_id",
		"target_label", "outcome", "error_code", "http_method", "route_pattern",
		"request_id", "client_ip", "user_agent", "change_summary", "created_at",
	} {
		if _, ok := second[key]; !ok {
			t.Fatalf("item missing field %q: %+v", key, second)
		}
	}
	if second["source"] != opaudit.SourceMCP || second["action"] != "trace.reanalyze" {
		t.Fatalf("item source/action = %v/%v, want mcp/trace.reanalyze", second["source"], second["action"])
	}
	if second["actor_username"] != "carol" || second["actor_role"] != auth.RoleAdmin {
		t.Fatalf("item actor = %v/%v, want carol/admin", second["actor_username"], second["actor_role"])
	}
	if got := int(second["actor_token_id"].(float64)); got != 7 {
		t.Fatalf("item actor_token_id = %d, want 7", got)
	}
	if second["actor_token_prefix"] != "sk-mcp-prefix" {
		t.Fatalf("item actor_token_prefix = %v, want sk-mcp-prefix", second["actor_token_prefix"])
	}
	if second["route_pattern"] != "/mcp" || second["http_method"] != "POST" {
		t.Fatalf("item route/method = %v/%v, want /mcp/POST", second["route_pattern"], second["http_method"])
	}
	summary, ok := second["change_summary"].(map[string]any)
	if !ok {
		t.Fatalf("item change_summary = %T, want JSON object", second["change_summary"])
	}
	if summary["mode"] != "sync" || summary["reparse"] != true || summary["scan"] != true {
		t.Fatalf("item change_summary = %+v, want mode=sync reparse=true scan=true", summary)
	}

	page2, errText := callMCPTool(t, session, mcpTestAdminContext(), "query_operation_audits", map[string]any{"limit": 2, "cursor": nextCursor})
	if errText != "" {
		t.Fatalf("query_operation_audits(cursor) error = %q", errText)
	}
	page2Items := page2["items"].([]any)
	if len(page2Items) != 2 {
		t.Fatalf("len(page2.items) = %d, want 2", len(page2Items))
	}
	if page2Items[0].(map[string]any)["id"] != "audit-qa-2" || page2Items[1].(map[string]any)["id"] != "audit-qa-1" {
		t.Fatalf("page2 ids = %v/%v, want audit-qa-2/audit-qa-1", page2Items[0].(map[string]any)["id"], page2Items[1].(map[string]any)["id"])
	}
	if got := page2["has_more"].(bool); got {
		t.Fatalf("page2.has_more = true, want false")
	}
	if got, _ := page2["next_cursor"].(string); got != "" {
		t.Fatalf("page2.next_cursor = %q, want empty", got)
	}
	if got := int(page2["total"].(float64)); got != 4 {
		t.Fatalf("page2.total = %d, want 4 (total ignores cursor)", got)
	}

	filters := []struct {
		name string
		args map[string]any
		want []string
	}{
		{name: "actor", args: map[string]any{"actor": "carol"}, want: []string{"audit-qa-3"}},
		{name: "action", args: map[string]any{"action": "channel.update"}, want: []string{"audit-qa-1"}},
		{name: "outcome", args: map[string]any{"outcome": "success"}, want: []string{"audit-qa-3", "audit-qa-1"}},
		{name: "source", args: map[string]any{"source": "cli"}, want: []string{"audit-qa-4"}},
		{name: "target_type", args: map[string]any{"target_type": "session"}, want: []string{"audit-qa-4"}},
		{name: "target_id", args: map[string]any{"target_id": "c2"}, want: []string{"audit-qa-2"}},
		{name: "q", args: map[string]any{"q": "carol"}, want: []string{"audit-qa-3"}},
		{name: "since_date", args: map[string]any{"since": "2026-01-02"}, want: []string{"audit-qa-4", "audit-qa-3"}},
		{name: "until_date", args: map[string]any{"until": "2026-01-01"}, want: []string{"audit-qa-2", "audit-qa-1"}},
		{name: "since_and_until", args: map[string]any{"since": "2026-01-01T10:30:00Z", "until": "2026-01-02T12:30:00Z"}, want: []string{"audit-qa-3", "audit-qa-2"}},
	}
	for _, tc := range filters {
		t.Run(tc.name, func(t *testing.T) {
			payload, errText := callMCPTool(t, session, mcpTestAdminContext(), "query_operation_audits", tc.args)
			if errText != "" {
				t.Fatalf("query_operation_audits(%v) error = %q", tc.args, errText)
			}
			items := payload["items"].([]any)
			got := make([]string, 0, len(items))
			for _, item := range items {
				got = append(got, item.(map[string]any)["id"].(string))
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("query_operation_audits(%v) ids = %v, want %v", tc.args, got, tc.want)
			}
			if len(got) != int(payload["total"].(float64)) {
				t.Fatalf("total = %v, want %d", payload["total"], len(got))
			}
		})
	}

	invalid := []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{name: "outcome", args: map[string]any{"outcome": "SECRET_INVALID_OUTCOME"}, wantErr: "invalid outcome parameter"},
		{name: "source", args: map[string]any{"source": "SECRET_INVALID_SOURCE"}, wantErr: "invalid source parameter"},
		{name: "since", args: map[string]any{"since": "SECRET_INVALID_SINCE"}, wantErr: "invalid since parameter"},
		{name: "until", args: map[string]any{"until": "2026-13-99"}, wantErr: "invalid until parameter"},
		{name: "limit", args: map[string]any{"limit": -1}, wantErr: "invalid limit parameter"},
		{name: "cursor", args: map[string]any{"cursor": "SECRET_INVALID_CURSOR"}, wantErr: "invalid cursor parameter"},
		{name: "since_after_until", args: map[string]any{"since": "2026-01-03", "until": "2026-01-01"}, wantErr: "invalid since>until parameter"},
	}
	for _, tc := range invalid {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			payload, errText := callMCPTool(t, session, mcpTestAdminContext(), "query_operation_audits", tc.args)
			if payload != nil {
				t.Fatalf("query_operation_audits(%v) returned payload %+v, want tool error", tc.args, payload)
			}
			if !strings.Contains(errText, tc.wantErr) {
				t.Fatalf("query_operation_audits(%v) error = %q, want %q", tc.args, errText, tc.wantErr)
			}
			if strings.Contains(errText, "SECRET_INVALID") {
				t.Fatalf("invalid filter error echoed the raw value: %q", errText)
			}
		})
	}
}

func TestQueryOperationAuditsToolAdminOnly(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	seedOperationAuditRows(t, st)

	server := New(st, Options{})

	viewer, err := connectClient(mcpViewerContext(), server)
	if err != nil {
		t.Fatalf("connectClient(viewer) error = %v", err)
	}
	defer viewer.Close()
	payload, errText := callMCPTool(t, viewer, mcpViewerContext(), "query_operation_audits", nil)
	if payload != nil {
		t.Fatalf("viewer query returned payload %+v, want denial", payload)
	}
	if !strings.Contains(errText, "admin role required") {
		t.Fatalf("viewer query error = %q, want admin role required", errText)
	}
	if strings.Contains(errText, "alice") || strings.Contains(errText, "audit-qa-1") {
		t.Fatalf("viewer denial leaked audit data: %q", errText)
	}

	unauthenticated, err := connectClient(context.Background(), server)
	if err != nil {
		t.Fatalf("connectClient(unauthenticated) error = %v", err)
	}
	defer unauthenticated.Close()
	payload, errText = callMCPTool(t, unauthenticated, context.Background(), "query_operation_audits", nil)
	if payload != nil {
		t.Fatalf("unauthenticated query returned payload %+v, want denial", payload)
	}
	if !strings.Contains(errText, "authentication is not configured") {
		t.Fatalf("unauthenticated query error = %q, want authentication failure", errText)
	}
}

// TestMCPWriteToolsRecordOperationAudits drives the two MCP write tools through
// the real in-memory MCP session and reads the rows back from the store.
func TestMCPWriteToolsRecordOperationAudits(t *testing.T) {
	outputDir := t.TempDir()
	tracePath := filepath.Join(outputDir, "audit-trace.http")
	if err := os.WriteFile(tracePath, buildRecordFixture(t, fixtureSpec{
		URL:                "/v1/chat/completions",
		Status:             "200 OK",
		SessionID:          "sess-audit-1",
		RequestID:          "req-audit-trace",
		RequestBody:        `{"messages":[{"role":"user","content":"SECRET_TRACE_BODY_MARKER"}]}`,
		ResponseBody:       `{"choices":[{"message":{"content":"SECRET_RESPONSE_BODY_MARKER"}}]}`,
		SelectedUpstreamID: "openai-primary",
	}), 0o644); err != nil {
		t.Fatalf("WriteFile(audit trace) error = %v", err)
	}

	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	if err := st.Sync(); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	entry, err := st.GetByRequestID("req-audit-trace")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}

	operator := auth.WithPrincipal(context.Background(), auth.Principal{
		UserID:   7,
		TokenID:  42,
		Username: "mcp-operator",
		Role:     auth.RoleAdmin,
		Scope:    auth.ScopeMCP,
	})
	server := New(st, Options{
		TokenPrefix: func(_ context.Context, username string, tokenID int) string {
			if username == "mcp-operator" && tokenID == 42 {
				return "sk-mcp-display"
			}
			return ""
		},
	})
	session, err := connectClient(operator, server)
	if err != nil {
		t.Fatalf("connectClient() error = %v", err)
	}
	defer session.Close()

	// 1. Sync trace reanalysis (defaults: reparse+scan, repair_usage=false).
	payload, errText := callMCPTool(t, session, operator, "reanalyze_trace", map[string]any{"trace_id": entry.ID})
	if errText != "" {
		t.Fatalf("reanalyze_trace sync error = %q", errText)
	}
	if payload["job"] == nil {
		t.Fatalf("reanalyze_trace sync payload = %+v, want job", payload)
	}

	// 2. Async trace reanalysis with repair_usage.
	if _, errText = callMCPTool(t, session, operator, "reanalyze_trace", map[string]any{
		"trace_id":     entry.ID,
		"async":        true,
		"repair_usage": true,
	}); errText != "" {
		t.Fatalf("reanalyze_trace async error = %q", errText)
	}

	// 3. Reparse-only trace reanalysis (scan explicitly off is impossible with
	// the bool input, so the pair documents the default-true semantics).
	if _, errText = callMCPTool(t, session, operator, "reanalyze_trace", map[string]any{
		"trace_id": entry.ID,
		"reparse":  true,
		"scan":     false,
	}); errText != "" {
		t.Fatalf("reanalyze_trace reparse-only error = %q", errText)
	}

	// 4. Sync session reanalysis.
	if _, errText = callMCPTool(t, session, operator, "reanalyze_session", map[string]any{"session_id": "sess-audit-1"}); errText != "" {
		t.Fatalf("reanalyze_session sync error = %q", errText)
	}

	// 5. Async session reanalysis enqueue.
	if _, errText = callMCPTool(t, session, operator, "reanalyze_session", map[string]any{
		"session_id": "sess-audit-1",
		"async":      true,
	}); errText != "" {
		t.Fatalf("reanalyze_session async error = %q", errText)
	}

	// 6-9. Failure rows: validation and not-found stay closed and safe.
	validationPayload, validationErr := callMCPTool(t, session, operator, "reanalyze_trace", map[string]any{"trace_id": "   "})
	if validationPayload != nil || !strings.Contains(validationErr, "trace_id is required") {
		t.Fatalf("empty trace_id = payload %+v error %q, want validation error", validationPayload, validationErr)
	}
	if _, errText = callMCPTool(t, session, operator, "reanalyze_session", map[string]any{"session_id": ""}); !strings.Contains(errText, "session_id is required") {
		t.Fatalf("empty session_id error = %q, want validation error", errText)
	}
	if _, errText = callMCPTool(t, session, operator, "reanalyze_trace", map[string]any{"trace_id": "missing-trace-id"}); errText == "" {
		t.Fatalf("missing trace_id reanalysis unexpectedly succeeded")
	}
	if _, errText = callMCPTool(t, session, operator, "reanalyze_session", map[string]any{"session_id": "missing-session-id"}); errText == "" {
		t.Fatalf("missing session_id reanalysis unexpectedly succeeded")
	}

	rows := listMCPAuditRows(t, st)
	if len(rows) != 9 {
		t.Fatalf("audit rows = %d, want 9: %s", len(rows), dumpMCPAuditRows(t, rows))
	}
	byID := map[string]store.OperationAuditRecord{}
	for _, row := range rows {
		byID[row.ID] = row
		if row.Source != opaudit.SourceMCP {
			t.Fatalf("row %s source = %q, want mcp", row.ID, row.Source)
		}
		if row.ActorUserID != 7 || row.ActorUsername != "mcp-operator" || row.ActorRole != auth.RoleAdmin {
			t.Fatalf("row %s actor = %d/%q/%q, want 7/mcp-operator/admin", row.ID, row.ActorUserID, row.ActorUsername, row.ActorRole)
		}
		if row.ActorTokenID != 42 || row.ActorTokenPrefix != "sk-mcp-display" {
			t.Fatalf("row %s token = %d/%q, want 42/sk-mcp-display", row.ID, row.ActorTokenID, row.ActorTokenPrefix)
		}
	}

	// The in-memory transport has no HTTP middleware, so request metadata is
	// blank here; the HTTP integration test covers its propagation.
	if rows[0].RequestID != "" || rows[0].HTTPMethod != "" || rows[0].RoutePattern != "" || rows[0].ClientIP != "" || rows[0].UserAgent != "" {
		t.Fatalf("in-memory row unexpectedly carried request metadata: %+v", rows[0])
	}

	traceActions := 0
	sessionActions := 0
	var successRows []store.OperationAuditRecord
	var failureRows []store.OperationAuditRecord
	for _, row := range rows {
		switch row.Action {
		case opaudit.ActionTraceReanalyze:
			traceActions++
			if row.TargetType != "trace" {
				t.Fatalf("trace row target_type = %q, want trace", row.TargetType)
			}
		case opaudit.ActionSessionReanalyze:
			sessionActions++
			if row.TargetType != "session" {
				t.Fatalf("session row target_type = %q, want session", row.TargetType)
			}
		default:
			t.Fatalf("unexpected audit action %q", row.Action)
		}
		if row.Outcome == opaudit.OutcomeSuccess {
			successRows = append(successRows, row)
		} else {
			failureRows = append(failureRows, row)
		}
	}
	if traceActions != 5 || sessionActions != 4 {
		t.Fatalf("trace/session audit rows = %d/%d, want 5/4: %s", traceActions, sessionActions, dumpMCPAuditRows(t, rows))
	}
	if len(successRows) != 5 || len(failureRows) != 4 {
		t.Fatalf("success/failure rows = %d/%d, want 5/4: %s", len(successRows), len(failureRows), dumpMCPAuditRows(t, rows))
	}

	// Check every success summary shape is the exact documented whitelist and
	// that no trace/session ids, bodies, or raw error text leak into rows.
	for _, row := range successRows {
		var summary map[string]any
		if err := json.Unmarshal([]byte(row.ChangeSummaryJSON), &summary); err != nil {
			t.Fatalf("row %s change_summary_json invalid: %v", row.ID, err)
		}
		if row.Action == opaudit.ActionTraceReanalyze {
			if summary["mode"] == nil || summary["reparse"] == nil || summary["scan"] == nil || summary["repair_usage"] == nil {
				t.Fatalf("trace success summary = %+v, want mode/reparse/scan/repair_usage", summary)
			}
			if len(summary) != 4 {
				t.Fatalf("trace success summary has unexpected keys: %+v", summary)
			}
		} else {
			if summary["mode"] == nil || summary["reparse"] == nil || summary["scan"] == nil {
				t.Fatalf("session success summary = %+v, want mode/reparse/scan", summary)
			}
			if _, ok := summary["repair_usage"]; ok || len(summary) != 3 {
				t.Fatalf("session success summary has unexpected keys: %+v", summary)
			}
		}
		if row.ErrorCode != "" {
			t.Fatalf("success row %s error_code = %q, want empty", row.ID, row.ErrorCode)
		}
	}

	// Verify specific flag projections on the three trace success rows.
	traceSuccessSummaries := make([]map[string]any, 0, 3)
	for _, row := range successRows {
		if row.Action != opaudit.ActionTraceReanalyze {
			continue
		}
		var summary map[string]any
		_ = json.Unmarshal([]byte(row.ChangeSummaryJSON), &summary)
		traceSuccessSummaries = append(traceSuccessSummaries, summary)
	}
	wantTraceSummaries := []map[string]any{
		{"mode": "sync", "reparse": true, "scan": true, "repair_usage": false},
		{"mode": "async", "reparse": false, "scan": false, "repair_usage": true},
		{"mode": "sync", "reparse": true, "scan": false, "repair_usage": false},
	}
	if len(traceSuccessSummaries) != len(wantTraceSummaries) {
		t.Fatalf("trace success summaries = %d, want %d", len(traceSuccessSummaries), len(wantTraceSummaries))
	}
	// Rows are newest-first and may share a timestamp, so compare the set of
	// semantic summaries rather than relying on row order.
	sort.Slice(traceSuccessSummaries, func(i, j int) bool {
		left, _ := json.Marshal(traceSuccessSummaries[i])
		right, _ := json.Marshal(traceSuccessSummaries[j])
		return string(left) < string(right)
	})
	sort.Slice(wantTraceSummaries, func(i, j int) bool {
		left, _ := json.Marshal(wantTraceSummaries[i])
		right, _ := json.Marshal(wantTraceSummaries[j])
		return string(left) < string(right)
	})
	for i := range wantTraceSummaries {
		if !reflect.DeepEqual(traceSuccessSummaries[i], wantTraceSummaries[i]) {
			t.Fatalf("trace success summary[%d] = %+v, want %+v", i, traceSuccessSummaries[i], wantTraceSummaries[i])
		}
	}

	validationFailures := 0
	notFoundFailures := 0
	for _, row := range failureRows {
		if row.Outcome != opaudit.OutcomeFailure {
			t.Fatalf("failure row %s outcome = %q, want failure", row.ID, row.Outcome)
		}
		switch row.ErrorCode {
		case "validation_failed":
			validationFailures++
		case "not_found":
			notFoundFailures++
		default:
			t.Fatalf("failure row %s error_code = %q, want closed code", row.ID, row.ErrorCode)
		}
	}
	if validationFailures != 2 || notFoundFailures != 2 {
		t.Fatalf("validation/not_found failure rows = %d/%d, want 2/2: %s", validationFailures, notFoundFailures, dumpMCPAuditRows(t, rows))
	}

	raw := dumpMCPAuditRows(t, rows)
	for _, marker := range []string{
		"SECRET_TRACE_BODY_MARKER", "SECRET_RESPONSE_BODY_MARKER",
		"sql: no rows", "session id is required",
	} {
		if strings.Contains(raw, marker) {
			t.Fatalf("audit rows leaked %q: %s", marker, raw)
		}
	}
}

// TestMCPWriteToolAuditFailureDoesNotHideSuccess pins the best-effort contract:
// a failed audit write logs a warning but the reanalysis result still returns.
func TestMCPWriteToolAuditFailureDoesNotHideSuccess(t *testing.T) {
	outputDir := t.TempDir()
	tracePath := filepath.Join(outputDir, "audit-failure.http")
	if err := os.WriteFile(tracePath, buildRecordFixture(t, fixtureSpec{
		URL:          "/v1/chat/completions",
		Status:       "200 OK",
		SessionID:    "sess-audit-failure",
		RequestID:    "req-audit-failure",
		RequestBody:  `{"messages":[{"role":"user","content":"hello"}]}`,
		ResponseBody: `{"choices":[{"message":{"content":"ok"}}]}`,
	}), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	if err := st.Sync(); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	entry, err := st.GetByRequestID("req-audit-failure")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}

	server := New(st, Options{auditRecorder: opaudit.NewRecorder(nil)})
	session, err := connectClient(mcpTestAdminContext(), server)
	if err != nil {
		t.Fatalf("connectClient() error = %v", err)
	}
	defer session.Close()

	payload, errText := callMCPTool(t, session, mcpTestAdminContext(), "reanalyze_trace", map[string]any{"trace_id": entry.ID})
	if errText != "" {
		t.Fatalf("reanalyze_trace error = %q, want success despite audit write failure", errText)
	}
	if payload["job"] == nil {
		t.Fatalf("reanalyze_trace payload = %+v, want job", payload)
	}
	if rows := listMCPAuditRows(t, st); len(rows) != 0 {
		t.Fatalf("audit rows = %d, want 0 when recorder writes fail: %s", len(rows), dumpMCPAuditRows(t, rows))
	}
}

func listMCPAuditRows(t *testing.T, st *store.Store) []store.OperationAuditRecord {
	t.Helper()
	page, err := st.ListOperationAudits(context.Background(), store.OperationAuditFilter{Limit: 200})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	return page.Items
}

func dumpMCPAuditRows(t *testing.T, rows []store.OperationAuditRecord) string {
	t.Helper()
	encoded, err := json.Marshal(rows)
	if err != nil {
		return fmt.Sprintf("%+v", rows)
	}
	return string(encoded)
}
