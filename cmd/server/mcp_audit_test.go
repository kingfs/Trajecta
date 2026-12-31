package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestManagementMuxMCPAuditPropagatesPrincipalAndRequestMeta drives the real
// streamable HTTP endpoint with an MCP-scoped API token. It proves that the
// authentication middleware's principal and the request-metadata middleware's
// request id/method/route/client IP/user agent reach the stateless MCP tool
// context and are persisted on the operation-audit row, and that the admin-only
// query tool refuses a viewer token end to end.
func TestManagementMuxMCPAuditPropagatesPrincipalAndRequestMeta(t *testing.T) {
	t.Parallel()

	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	cfg := &config.Config{}
	cfg.Monitor.Port = "8081"
	cfg.MCP.Enabled = true
	cfg.MCP.Path = "/mcp"
	authStore := newTestAuthStore(t)
	defer authStore.Close()

	ctx := context.Background()
	adminToken, err := authStore.CreateToken(ctx, "admin", "mcp-audit-client", auth.ScopeMCP, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(admin) error = %v", err)
	}
	adminPrincipal, ok, err := authStore.VerifyToken(ctx, adminToken.Token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken(admin) ok=%v error=%v", ok, err)
	}
	if _, err := authStore.CreateUserWithRole(ctx, "viewer", "viewer-password-123", auth.RoleViewer); err != nil {
		t.Fatalf("CreateUserWithRole(viewer) error = %v", err)
	}
	viewerToken, err := authStore.CreateToken(ctx, "viewer", "mcp-viewer", auth.ScopeMCP, time.Hour)
	if err != nil {
		t.Fatalf("CreateToken(viewer) error = %v", err)
	}

	httpServer := httptest.NewServer(newManagementMuxWithSecretMappings(st, nil, cfg, nil, nil, nil, nil, nil, nil, authStore))
	defer httpServer.Close()

	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:   httpServer.URL + "/mcp",
			HTTPClient: &http.Client{Transport: authTransport{Token: token}},
		}, nil)
		if err != nil {
			t.Fatalf("client.Connect() error = %v", err)
		}
		return session
	}

	adminSession := connect(adminToken.Token)
	defer adminSession.Close()

	// A blank trace id reaches the handler (it is a required-but-unbounded
	// schema string) and exercises the failure-audit path with real metadata.
	result, err := adminSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "reanalyze_trace",
		Arguments: map[string]any{"trace_id": "   "},
	})
	if err != nil {
		t.Fatalf("CallTool(reanalyze_trace) error = %v", err)
	}
	if !result.IsError {
		t.Fatalf("reanalyze_trace with blank trace_id unexpectedly succeeded")
	}

	page, err := st.ListOperationAudits(ctx, store.OperationAuditFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("audit rows = %d, want 1: %s", len(page.Items), dumpServerAuditRows(t, page.Items))
	}
	row := page.Items[0]
	if row.Source != opaudit.SourceMCP {
		t.Fatalf("source = %q, want mcp", row.Source)
	}
	if row.Action != opaudit.ActionTraceReanalyze || row.TargetType != "trace" || row.TargetID != "" {
		t.Fatalf("action/target = %q/%q/%q, want trace.reanalyze/trace/empty", row.Action, row.TargetType, row.TargetID)
	}
	if row.Outcome != opaudit.OutcomeFailure || row.ErrorCode != "validation_failed" {
		t.Fatalf("outcome/error_code = %q/%q, want failure/validation_failed", row.Outcome, row.ErrorCode)
	}
	if row.ActorUserID != adminPrincipal.UserID || row.ActorUsername != "admin" || row.ActorRole != auth.RoleAdmin {
		t.Fatalf("actor = %d/%q/%q, want %d/admin/admin", row.ActorUserID, row.ActorUsername, row.ActorRole, adminPrincipal.UserID)
	}
	if row.ActorTokenID != adminPrincipal.TokenID || row.ActorTokenID == 0 {
		t.Fatalf("actor_token_id = %d, want non-zero %d", row.ActorTokenID, adminPrincipal.TokenID)
	}
	if row.ActorTokenPrefix != adminToken.Prefix {
		t.Fatalf("actor_token_prefix = %q, want %q", row.ActorTokenPrefix, adminToken.Prefix)
	}
	if row.RequestID == "" {
		t.Fatalf("request_id is empty; want request metadata propagated to the MCP tool context")
	}
	if row.HTTPMethod != http.MethodPost {
		t.Fatalf("http_method = %q, want POST", row.HTTPMethod)
	}
	if row.RoutePattern != "/mcp" {
		t.Fatalf("route_pattern = %q, want /mcp (normalized configured path)", row.RoutePattern)
	}
	if row.ClientIP != "127.0.0.1" {
		t.Fatalf("client_ip = %q, want 127.0.0.1", row.ClientIP)
	}
	if strings.TrimSpace(row.UserAgent) == "" {
		t.Fatalf("user_agent is empty; want the HTTP client's user agent")
	}
	if got := row.ChangeSummaryJSON; got != `{"mode":"sync","repair_usage":false,"reparse":true,"scan":true}` {
		t.Fatalf("change_summary_json = %q, want the whitelisted trace reanalyze flags", got)
	}
	if raw := dumpServerAuditRows(t, page.Items); strings.Contains(raw, adminToken.Token) || strings.Contains(raw, viewerToken.Token) {
		t.Fatalf("audit row leaked a raw token: %s", raw)
	}

	// The admin query tool reads the row back through the Monitor admin gate.
	queryResult, err := adminSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "query_operation_audits",
		Arguments: map[string]any{"action": opaudit.ActionTraceReanalyze},
	})
	if err != nil {
		t.Fatalf("CallTool(query_operation_audits) error = %v", err)
	}
	if queryResult.IsError {
		t.Fatalf("query_operation_audits as admin failed: %v", queryResult.Content)
	}
	queryPayload, ok := queryResult.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("query_operation_audits structured content = %T, want map", queryResult.StructuredContent)
	}
	queryItems := queryPayload["items"].([]any)
	if len(queryItems) != 1 {
		t.Fatalf("query_operation_audits items = %d, want 1", len(queryItems))
	}
	item := queryItems[0].(map[string]any)
	if item["id"] != row.ID || item["request_id"] != row.RequestID || item["actor_token_prefix"] != adminToken.Prefix {
		t.Fatalf("query item = %+v, want row %s with request metadata and token prefix", item, row.ID)
	}

	// A viewer-scoped MCP token is authenticated for MCP but must be denied the
	// admin-only audit query.
	viewerSession := connect(viewerToken.Token)
	defer viewerSession.Close()
	denied, err := viewerSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "query_operation_audits",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool(query_operation_audits viewer) transport error = %v", err)
	}
	if !denied.IsError {
		t.Fatalf("viewer query_operation_audits succeeded, want admin denial")
	}
	deniedText := ""
	for _, content := range denied.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			deniedText += text.Text
		}
	}
	if !strings.Contains(deniedText, "admin role required") {
		t.Fatalf("viewer denial = %q, want admin role required", deniedText)
	}
	if strings.Contains(deniedText, row.ID) || strings.Contains(deniedText, row.RequestID) || strings.Contains(deniedText, adminToken.Prefix) {
		t.Fatalf("viewer denial leaked audit data: %q", deniedText)
	}

	// The viewer query is read-only: it must not create another audit row.
	afterPage, err := st.ListOperationAudits(ctx, store.OperationAuditFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListOperationAudits() after viewer query error = %v", err)
	}
	if len(afterPage.Items) != 1 {
		t.Fatalf("audit rows after viewer query = %d, want 1: %s", len(afterPage.Items), dumpServerAuditRows(t, afterPage.Items))
	}
}

func dumpServerAuditRows(t *testing.T, rows []store.OperationAuditRecord) string {
	t.Helper()
	encoded, err := json.Marshal(rows)
	if err != nil {
		return ""
	}
	return string(encoded)
}
