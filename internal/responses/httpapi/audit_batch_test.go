package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/responses/protocol"
)

type recordedAuditBatch struct {
	events    []audit.ExecutionEvent
	toolCalls []audit.ToolCallAudit
}

type batchingAuditor struct {
	mu             sync.Mutex
	acceptedCalls  int
	completedID    string
	rejectedID     string
	eventsAtDone   int
	eventsAtReject int
	directEvents   []audit.ExecutionEvent
	directTools    []audit.ToolCallAudit
	batches        []recordedAuditBatch
}

func (a *batchingAuditor) Accepted(ctx context.Context, entry audit.RequestEntry) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.acceptedCalls++
	return "audit_1", nil
}

func (a *batchingAuditor) Completed(ctx context.Context, id string, result audit.Completion) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.completedID = id
	a.eventsAtDone = a.totalEventsLocked()
	return nil
}

func (a *batchingAuditor) Rejected(ctx context.Context, id string, failure audit.Failure) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rejectedID = id
	a.eventsAtReject = a.totalEventsLocked()
	return nil
}

func (a *batchingAuditor) totalEventsLocked() int {
	total := len(a.directEvents)
	for _, batch := range a.batches {
		total += len(batch.events)
	}
	return total
}

func (a *batchingAuditor) RecordExecutionEvent(ctx context.Context, event audit.ExecutionEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.directEvents = append(a.directEvents, event)
	return nil
}

func (a *batchingAuditor) RecordToolCallAudit(ctx context.Context, entry audit.ToolCallAudit) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if entry.ID == "" {
		entry.ID = "tcaud_direct"
	}
	a.directTools = append(a.directTools, entry)
	return entry.ID, nil
}

func (a *batchingAuditor) RecordExecutionEvents(ctx context.Context, events []audit.ExecutionEvent, toolCalls []audit.ToolCallAudit) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.batches = append(a.batches, recordedAuditBatch{
		events:    append([]audit.ExecutionEvent(nil), events...),
		toolCalls: append([]audit.ToolCallAudit(nil), toolCalls...),
	})
	return nil
}

func (a *batchingAuditor) allEvents() []audit.ExecutionEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := append([]audit.ExecutionEvent(nil), a.directEvents...)
	for _, batch := range a.batches {
		out = append(out, batch.events...)
	}
	return out
}

func (a *batchingAuditor) allToolCalls() []audit.ToolCallAudit {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := append([]audit.ToolCallAudit(nil), a.directTools...)
	for _, batch := range a.batches {
		out = append(out, batch.toolCalls...)
	}
	return out
}

// TestHandlerBatchesExecutionEventsAndFlushesBeforeCompleted pins the handler
// side of the batching contract on the success path: the accepted event is
// buffered, flushed before request_audit Completed (so the existing response_id
// backfill can see it), and the completed event is flushed when the request
// returns; the client still receives the response synchronously.
func TestHandlerBatchesExecutionEventsAndFlushesBeforeCompleted(t *testing.T) {
	rt := &fakeRuntime{
		createResp: protocol.Response{
			ID:     "resp_batch",
			Object: "response",
			Status: "completed",
			Model:  "gpt-test",
		},
	}
	auditor := &batchingAuditor{}
	recorder := audit.NewBatchRecorder(auditor)
	handler := NewHandler(rt, WithRequestAuditor(auditor), WithExecutionEventRecorder(recorder))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-test","input":"hello"}`))
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if auditor.completedID != "audit_1" {
		t.Fatalf("completed id = %q, want audit_1", auditor.completedID)
	}
	if auditor.eventsAtDone != 1 {
		t.Fatalf("events committed before Completed = %d, want 1 (the accepted event)", auditor.eventsAtDone)
	}
	events := auditor.allEvents()
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2: %#v", len(events), events)
	}
	if events[0].EventType != "response.request" || events[0].Status != "accepted" {
		t.Fatalf("event[0] = %+v, want accepted response.request", events[0])
	}
	if events[0].DetailsJSON["request_audit_id"] != "audit_1" {
		t.Fatalf("event[0] request_audit_id details = %#v, want audit_1", events[0].DetailsJSON)
	}
	if events[1].EventType != "response.request" || events[1].Status != "completed" || events[1].ResponseID != "resp_batch" {
		t.Fatalf("event[1] = %+v, want completed response.request for resp_batch", events[1])
	}
	if stats := recorder.Stats(); stats.Batches != 2 || stats.Events != 2 || stats.Retries != 0 || stats.Failures != 0 {
		t.Fatalf("batch stats = %+v, want batches=2 events=2", stats)
	}
}

// TestHandlerFlushesBufferedEventsOnErrorAndCancelPaths pins that a rejected
// request still persists its execution events, in order, before the request
// audit is marked rejected, and that cancellation does not drop them.
func TestHandlerFlushesBufferedEventsOnErrorAndCancelPaths(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus string
	}{
		{name: "upstream error", err: errors.New("upstream failed"), wantStatus: "failed"},
		{name: "client cancel", err: context.Canceled, wantStatus: "cancelled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &fakeRuntime{createErr: tc.err}
			auditor := &batchingAuditor{}
			recorder := audit.NewBatchRecorder(auditor)
			handler := NewHandler(rt, WithRequestAuditor(auditor), WithExecutionEventRecorder(recorder))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-test","input":"hello"}`))
			handler.ServeHTTP(rec, req)

			if auditor.rejectedID != "audit_1" {
				t.Fatalf("rejected id = %q, want audit_1", auditor.rejectedID)
			}
			if auditor.eventsAtReject != 1 {
				t.Fatalf("events committed before Rejected = %d, want 1 (the accepted event)", auditor.eventsAtReject)
			}
			events := auditor.allEvents()
			if len(events) != 2 {
				t.Fatalf("events = %d, want 2: %#v", len(events), events)
			}
			if events[0].Status != "accepted" || events[1].Status != tc.wantStatus {
				t.Fatalf("event statuses = %q,%q, want accepted,%q", events[0].Status, events[1].Status, tc.wantStatus)
			}
			if events[1].DetailsJSON["request_audit_id"] != "audit_1" {
				t.Fatalf("failure event details = %#v, want request_audit_id audit_1", events[1].DetailsJSON)
			}
		})
	}
}

// runtimeRecordingBatch checks that the request batch is shared with the
// runtime: events and tool calls recorded through the runtime context land in
// the same recorder with the request audit id attached.
type runtimeRecordingBatch struct {
	recorder *audit.BatchRecorder
}

func (r *runtimeRecordingBatch) Create(ctx context.Context, req protocol.CreateResponseRequest) (protocol.Response, error) {
	if err := r.recorder.RecordExecutionEvent(ctx, audit.ExecutionEvent{
		EventType: "response.model_call", Phase: "model_call", Status: "started",
		DetailsJSON: map[string]any{"request_audit_id": "audit_1"},
	}); err != nil {
		return protocol.Response{}, err
	}
	if _, err := r.recorder.RecordToolCallAudit(ctx, audit.ToolCallAudit{
		ResponseID: "resp_runtime", CallID: "call_1", ToolType: "function", ToolName: "lookup",
		Executor: "function_executor:lookup", Status: "completed", Phase: "tool_call",
		MetadataJSON: map[string]any{"iterations": 1},
	}); err != nil {
		return protocol.Response{}, err
	}
	if err := r.recorder.RecordExecutionEvent(ctx, audit.ExecutionEvent{
		EventType: "response.model_call", Phase: "model_call", Status: "completed", ResponseID: "resp_runtime",
	}); err != nil {
		return protocol.Response{}, err
	}
	return protocol.Response{ID: "resp_runtime", Object: "response", Status: "completed", Model: "gpt-test"}, nil
}

func (r *runtimeRecordingBatch) Compact(ctx context.Context, req protocol.CompactResponseRequest) (protocol.Response, error) {
	return protocol.Response{}, errors.New("not implemented")
}

func (r *runtimeRecordingBatch) InputItems(ctx context.Context, id string) (protocol.InputItemList, bool, error) {
	return protocol.InputItemList{}, false, nil
}

func TestHandlerRequestBatchIsSharedWithRuntimeRecorder(t *testing.T) {
	auditor := &batchingAuditor{}
	recorder := audit.NewBatchRecorder(auditor)
	handler := NewHandler(&runtimeRecordingBatch{recorder: recorder},
		WithRequestAuditor(auditor), WithExecutionEventRecorder(recorder))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-test","input":"hello"}`))
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	events := auditor.allEvents()
	if len(events) != 4 {
		t.Fatalf("events = %d, want 4 (handler accepted/completed + runtime model_call started/completed): %#v", len(events), events)
	}
	for i, event := range events {
		if event.RequestAuditID != "audit_1" && i != 0 && i != len(events)-1 {
			// Runtime events carry the request audit id from the context; the
			// handler's own request events keep the historical column-empty shape
			// with the id in details_json.
			t.Fatalf("runtime event[%d] RequestAuditID = %q, want audit_1", i, event.RequestAuditID)
		}
	}
	tools := auditor.allToolCalls()
	if len(tools) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(tools))
	}
	if tools[0].RequestAuditID != "audit_1" {
		t.Fatalf("tool call RequestAuditID = %q, want audit_1", tools[0].RequestAuditID)
	}
	if tools[0].ID == "" || !strings.HasPrefix(tools[0].ID, "tcaud_") {
		t.Fatalf("tool call ID = %q, want generated tcaud_ id", tools[0].ID)
	}
	modelStart := events[1]
	if modelStart.EventType != "response.model_call" || modelStart.Status != "started" {
		t.Fatalf("event[1] = %+v, want model_call started", modelStart)
	}
	if auditor.eventsAtDone < 3 {
		t.Fatalf("events committed before Completed = %d, want runtime events flushed too", auditor.eventsAtDone)
	}
}
