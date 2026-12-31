package audit

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/ent/dao/executionevent"
	"github.com/kingfs/Trajecta/ent/dao/toolcallaudit"
)

// TestEntAuditorRecordExecutionEventsBatchWritesInOneTransaction pins that the
// batch writer stores both kinds with the same fields, ids, request_audit_id and
// order as the per-row writers.
func TestEntAuditorRecordExecutionEventsBatchWritesInOneTransaction(t *testing.T) {
	ctx := ContextWithRequestAuditID(context.Background(), "audit_batch")
	client := openAuditTestClient(t)
	auditor := NewEntAuditor(client)
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	mustCreateRequestAudit(t, client, requestAuditSeed{
		id:        "audit_batch",
		method:    "POST",
		path:      "/v1/responses",
		status:    "accepted",
		createdAt: base,
	})

	events := []ExecutionEvent{
		{EventType: "response.request", Phase: "request", Status: "accepted", OccurredAt: base, DetailsJSON: map[string]any{"step": 1}},
		{EventType: "response.tool_call", Phase: "tool_call", Status: "started", OccurredAt: base.Add(time.Second)},
	}
	toolCalls := []ToolCallAudit{
		{
			ID: "tcaud_batch_1", CallID: "call_1", ToolType: "function", ToolName: "lookup",
			Executor: "function_executor:lookup", Status: "started", Phase: "tool_call",
			InputJSON: map[string]any{"q": "x"}, CreatedAt: base.Add(2 * time.Second),
		},
		{
			CallID: "call_1", ToolType: "function", ToolName: "lookup",
			Executor: "function_executor:lookup", Status: "completed", Phase: "tool_call",
			OutputJSON: map[string]any{"ok": true}, CreatedAt: base.Add(3 * time.Second),
		},
	}
	if err := auditor.RecordExecutionEvents(ctx, events, toolCalls); err != nil {
		t.Fatalf("RecordExecutionEvents() error = %v", err)
	}

	gotEvents, err := client.ExecutionEvent.Query().
		Where(executionevent.RequestAuditIDEQ("audit_batch")).
		Order(executionevent.ByOccurredAt(), executionevent.ByID()).
		All(context.Background())
	if err != nil {
		t.Fatalf("query execution events: %v", err)
	}
	if len(gotEvents) != 2 {
		t.Fatalf("execution events = %d, want 2", len(gotEvents))
	}
	for i, got := range gotEvents {
		if got.EventType != events[i].EventType || got.Phase != events[i].Phase || got.Status != events[i].Status {
			t.Fatalf("event[%d] = %s/%s/%s, want %s/%s/%s", i, got.EventType, got.Phase, got.Status, events[i].EventType, events[i].Phase, events[i].Status)
		}
		if !got.OccurredAt.Equal(events[i].OccurredAt) {
			t.Fatalf("event[%d] OccurredAt = %s, want %s", i, got.OccurredAt, events[i].OccurredAt)
		}
		if !strings.HasPrefix(got.ID, "exev_") {
			t.Fatalf("event[%d] ID = %q, want exev_ prefix", i, got.ID)
		}
		if got.RequestAuditID != "audit_batch" {
			t.Fatalf("event[%d] RequestAuditID = %q, want audit_batch", i, got.RequestAuditID)
		}
	}
	if gotEvents[0].DetailsJSON["step"] != float64(1) {
		t.Fatalf("event[0] DetailsJSON = %#v, want step=1", gotEvents[0].DetailsJSON)
	}

	gotTools, err := client.ToolCallAudit.Query().
		Where(toolcallaudit.RequestAuditIDEQ("audit_batch")).
		Order(toolcallaudit.ByCreatedAt(), toolcallaudit.ByID()).
		All(context.Background())
	if err != nil {
		t.Fatalf("query tool call audits: %v", err)
	}
	if len(gotTools) != 2 {
		t.Fatalf("tool call audits = %d, want 2", len(gotTools))
	}
	if gotTools[0].ID != "tcaud_batch_1" {
		t.Fatalf("explicit tool call ID = %q, want tcaud_batch_1", gotTools[0].ID)
	}
	if !strings.HasPrefix(gotTools[1].ID, "tcaud_") || gotTools[1].ID == gotTools[0].ID {
		t.Fatalf("generated tool call ID = %q, want a fresh tcaud_ id", gotTools[1].ID)
	}
	for i, got := range gotTools {
		if got.Status != toolCalls[i].Status || got.CallID != toolCalls[i].CallID || got.ToolName != toolCalls[i].ToolName || got.Executor != toolCalls[i].Executor {
			t.Fatalf("tool call[%d] = %+v, want %+v", i, got, toolCalls[i])
		}
		if got.RequestAuditID != "audit_batch" {
			t.Fatalf("tool call[%d] RequestAuditID = %q, want audit_batch", i, got.RequestAuditID)
		}
		if !got.CreatedAt.Equal(toolCalls[i].CreatedAt) {
			t.Fatalf("tool call[%d] CreatedAt = %s, want %s", i, got.CreatedAt, toolCalls[i].CreatedAt)
		}
	}
	if gotTools[0].InputJSON["q"] != "x" {
		t.Fatalf("tool call input = %#v, want q=x", gotTools[0].InputJSON)
	}
	if gotTools[1].OutputJSON["ok"] != true {
		t.Fatalf("tool call output = %#v, want ok=true", gotTools[1].OutputJSON)
	}
}

// TestEntAuditorRecordExecutionEventsBatchRollsBackOnError pins that the batch
// is one transaction: a failure halfway through leaves neither the event nor the
// earlier tool call behind, so the recorder's retry cannot duplicate rows.
func TestEntAuditorRecordExecutionEventsBatchRollsBackOnError(t *testing.T) {
	ctx := context.Background()
	client := openAuditTestClient(t)
	auditor := NewEntAuditor(client)
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	mustCreateRequestAudit(t, client, requestAuditSeed{
		id:        "audit_rollback",
		method:    "POST",
		path:      "/v1/responses",
		status:    "accepted",
		createdAt: base,
	})
	err := auditor.RecordExecutionEvents(
		ContextWithRequestAuditID(ctx, "audit_rollback"),
		[]ExecutionEvent{{EventType: "response.request", Phase: "request", Status: "accepted", OccurredAt: base}},
		[]ToolCallAudit{
			{ID: "tcaud_duplicate", CallID: "c1", Status: "started", CreatedAt: base},
			{ID: "tcaud_duplicate", CallID: "c2", Status: "completed", CreatedAt: base.Add(time.Second)},
		},
	)
	if err == nil {
		t.Fatal("RecordExecutionEvents() error = nil, want the duplicate id to fail the transaction")
	}
	eventCount, err := client.ExecutionEvent.Query().Count(context.Background())
	if err != nil {
		t.Fatalf("count execution events: %v", err)
	}
	if eventCount != 0 {
		t.Fatalf("execution events after rollback = %d, want 0", eventCount)
	}
	toolCount, err := client.ToolCallAudit.Query().Count(context.Background())
	if err != nil {
		t.Fatalf("count tool call audits: %v", err)
	}
	if toolCount != 0 {
		t.Fatalf("tool call audits after rollback = %d, want 0", toolCount)
	}
}
