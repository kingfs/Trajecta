package audit

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeEventBatchCall struct {
	events    []ExecutionEvent
	toolCalls []ToolCallAudit
}

type fakeEventBatchStore struct {
	mu            sync.Mutex
	directEvents  []ExecutionEvent
	directTools   []ToolCallAudit
	batches       []fakeEventBatchCall
	failRemaining int
	failErr       error
	batchesSeen   int
}

func (f *fakeEventBatchStore) RecordExecutionEvent(ctx context.Context, event ExecutionEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.directEvents = append(f.directEvents, event)
	return nil
}

func (f *fakeEventBatchStore) RecordToolCallAudit(ctx context.Context, entry ToolCallAudit) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if entry.ID == "" {
		entry.ID = newToolCallAuditID()
	}
	f.directTools = append(f.directTools, entry)
	return entry.ID, nil
}

func (f *fakeEventBatchStore) RecordExecutionEvents(ctx context.Context, events []ExecutionEvent, toolCalls []ToolCallAudit) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batchesSeen++
	if f.failRemaining > 0 {
		f.failRemaining--
		if f.failErr != nil {
			return f.failErr
		}
		return errors.New("injected batch failure")
	}
	f.batches = append(f.batches, fakeEventBatchCall{
		events:    append([]ExecutionEvent(nil), events...),
		toolCalls: append([]ToolCallAudit(nil), toolCalls...),
	})
	return nil
}

func (f *fakeEventBatchStore) snapshot() []fakeEventBatchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeEventBatchCall(nil), f.batches...)
}

// TestBatchRecorderBuffersAndFlushesInOneTransaction pins the request-scoped
// buffer contract: events and tool call audits recorded through the shared
// recorder accumulate without touching the store, fill request_audit_id and
// timestamps at record time, preserve order, and land as one transaction call.
func TestBatchRecorderBuffersAndFlushesInOneTransaction(t *testing.T) {
	store := &fakeEventBatchStore{}
	recorder := NewBatchRecorder(store)
	ctx, batch := recorder.BeginRequestEventBatch(ContextWithRequestAuditID(context.Background(), "audit_1"))
	if batch == nil {
		t.Fatal("BeginRequestEventBatch() returned nil batch")
	}
	events := []ExecutionEvent{
		{EventType: "response.request", Phase: "request", Status: "accepted", DetailsJSON: map[string]any{"step": 1}},
		{EventType: "response.model_call", Phase: "model_call", Status: "started", ResponseID: "resp_1"},
		{EventType: "response.model_call", Phase: "model_call", Status: "completed", OccurredAt: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)},
	}
	for _, event := range events {
		if err := recorder.RecordExecutionEvent(ctx, event); err != nil {
			t.Fatalf("RecordExecutionEvent(%s) error = %v", event.Status, err)
		}
	}
	toolEntries := []ToolCallAudit{
		{ResponseID: "resp_1", CallID: "call_1", ToolType: "function", ToolName: "lookup", Executor: "function_executor:lookup", Status: "started", Phase: "tool_call", InputJSON: map[string]any{"q": "a"}},
		{ResponseID: "resp_1", CallID: "call_1", ToolType: "function", ToolName: "lookup", Executor: "function_executor:lookup", Status: "completed", Phase: "tool_call", CreatedAt: time.Date(2026, 12, 31, 10, 0, 1, 0, time.UTC)},
	}
	ids := make([]string, 0, len(toolEntries))
	for _, entry := range toolEntries {
		id, err := recorder.RecordToolCallAudit(ctx, entry)
		if err != nil {
			t.Fatalf("RecordToolCallAudit(%s) error = %v", entry.Status, err)
		}
		if id == "" || !strings.HasPrefix(id, "tcaud_") {
			t.Fatalf("RecordToolCallAudit id = %q, want tcaud_ prefix", id)
		}
		ids = append(ids, id)
	}
	if ids[0] == ids[1] {
		t.Fatalf("tool call ids collided: %q", ids)
	}
	if len(store.snapshot()) != 0 {
		t.Fatalf("store batches before flush = %d, want 0", len(store.snapshot()))
	}
	if pending := batch.Pending(); pending != 5 {
		t.Fatalf("Pending() = %d, want 5", pending)
	}

	if err := batch.Flush(ctx); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	batches := store.snapshot()
	if len(batches) != 1 {
		t.Fatalf("store batches = %d, want 1", len(batches))
	}
	got := batches[0]
	if len(got.events) != 3 || len(got.toolCalls) != 2 {
		t.Fatalf("batch sizes = events %d tool calls %d, want 3/2", len(got.events), len(got.toolCalls))
	}
	for i, event := range got.events {
		if event.EventType != events[i].EventType || event.Status != events[i].Status {
			t.Fatalf("event[%d] = %s/%s, want %s/%s", i, event.EventType, event.Status, events[i].EventType, events[i].Status)
		}
		if event.RequestAuditID != "audit_1" {
			t.Fatalf("event[%d] RequestAuditID = %q, want audit_1", i, event.RequestAuditID)
		}
		if event.OccurredAt.IsZero() {
			t.Fatalf("event[%d] OccurredAt is zero", i)
		}
		if i < 2 && !event.OccurredAt.After(time.Time{}) {
			t.Fatalf("event[%d] has invalid timestamp", i)
		}
	}
	if !got.events[2].OccurredAt.Equal(events[2].OccurredAt) {
		t.Fatalf("explicit OccurredAt = %s, want preserved %s", got.events[2].OccurredAt, events[2].OccurredAt)
	}
	if got.events[0].DetailsJSON["step"] != 1 {
		t.Fatalf("event details lost: %#v", got.events[0].DetailsJSON)
	}
	for i, entry := range got.toolCalls {
		if entry.ID != ids[i] {
			t.Fatalf("tool call[%d] ID = %q, want returned %q", i, entry.ID, ids[i])
		}
		if entry.RequestAuditID != "audit_1" {
			t.Fatalf("tool call[%d] RequestAuditID = %q, want audit_1", i, entry.RequestAuditID)
		}
		if entry.CreatedAt.IsZero() {
			t.Fatalf("tool call[%d] CreatedAt is zero", i)
		}
		if entry.CallID != toolEntries[i].CallID || entry.Status != toolEntries[i].Status || entry.ToolName != toolEntries[i].ToolName {
			t.Fatalf("tool call[%d] fields = %+v, want %+v", i, entry, toolEntries[i])
		}
		if entry.InputJSON == nil && toolEntries[i].InputJSON != nil {
			t.Fatalf("tool call[%d] input lost: %#v", i, entry.InputJSON)
		}
	}
	if !got.toolCalls[1].CreatedAt.Equal(toolEntries[1].CreatedAt) {
		t.Fatalf("explicit CreatedAt = %s, want preserved %s", got.toolCalls[1].CreatedAt, toolEntries[1].CreatedAt)
	}
	if pending := batch.Pending(); pending != 0 {
		t.Fatalf("Pending() after flush = %d, want 0", pending)
	}
	if err := batch.Flush(ctx); err != nil {
		t.Fatalf("second Flush() error = %v", err)
	}
	if len(store.snapshot()) != 1 {
		t.Fatalf("empty flush wrote another batch: %d", len(store.snapshot()))
	}
	stats := recorder.Stats()
	if stats.Batches != 1 || stats.Events != 3 || stats.ToolCalls != 2 || stats.Retries != 0 || stats.Failures != 0 {
		t.Fatalf("recorder stats = %+v", stats)
	}
}

// TestBatchRecorderThresholdFlushesMidRequest pins the small-batch trigger: the
// configured number of records flushes immediately, and later records are
// appended to the next batch without reordering the earlier ones.
func TestBatchRecorderThresholdFlushesMidRequest(t *testing.T) {
	store := &fakeEventBatchStore{}
	recorder := NewBatchRecorder(store, WithBatchThreshold(3), WithBatchRetry(1, 0))
	ctx, batch := recorder.BeginRequestEventBatch(context.Background())
	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "e1", Status: "one"}); err != nil {
		t.Fatalf("record e1: %v", err)
	}
	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "e2", Status: "two"}); err != nil {
		t.Fatalf("record e2: %v", err)
	}
	if len(store.snapshot()) != 0 {
		t.Fatalf("flushed before threshold: %d batches", len(store.snapshot()))
	}
	if _, err := recorder.RecordToolCallAudit(ctx, ToolCallAudit{CallID: "c1", Status: "started"}); err != nil {
		t.Fatalf("record tool call: %v", err)
	}
	batches := store.snapshot()
	if len(batches) != 1 {
		t.Fatalf("batches after threshold = %d, want 1", len(batches))
	}
	if len(batches[0].events) != 2 || len(batches[0].toolCalls) != 1 {
		t.Fatalf("first batch sizes = %d/%d, want 2/1", len(batches[0].events), len(batches[0].toolCalls))
	}
	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "e3", Status: "three"}); err != nil {
		t.Fatalf("record e3: %v", err)
	}
	if _, err := recorder.RecordToolCallAudit(ctx, ToolCallAudit{CallID: "c2", Status: "completed"}); err != nil {
		t.Fatalf("record second tool call: %v", err)
	}
	if len(store.snapshot()) != 1 {
		t.Fatalf("flushed below threshold: %d batches", len(store.snapshot()))
	}
	if err := batch.Flush(ctx); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	batches = store.snapshot()
	if len(batches) != 2 {
		t.Fatalf("batches after final flush = %d, want 2", len(batches))
	}
	if got := []string{batches[0].events[0].EventType, batches[0].events[1].EventType, batches[1].events[0].EventType}; strings.Join(got, ",") != "e1,e2,e3" {
		t.Fatalf("event order across batches = %v, want e1,e2,e3", got)
	}
	if got := []string{batches[0].toolCalls[0].CallID, batches[1].toolCalls[0].CallID}; strings.Join(got, ",") != "c1,c2" {
		t.Fatalf("tool call order across batches = %v, want c1,c2", got)
	}
}

// TestBatchRecorderFallsBackDirectlyWithoutRequestBatch keeps callers that are
// not inside an HTTP request synchronous.
func TestBatchRecorderFallsBackDirectlyWithoutRequestBatch(t *testing.T) {
	store := &fakeEventBatchStore{}
	recorder := NewBatchRecorder(store)
	ctx := ContextWithRequestAuditID(context.Background(), "audit_direct")
	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "direct", Status: "ok"}); err != nil {
		t.Fatalf("RecordExecutionEvent() error = %v", err)
	}
	id, err := recorder.RecordToolCallAudit(ctx, ToolCallAudit{CallID: "c1", Status: "ok"})
	if err != nil {
		t.Fatalf("RecordToolCallAudit() error = %v", err)
	}
	if id == "" {
		t.Fatal("RecordToolCallAudit() returned empty id")
	}
	if len(store.directEvents) != 1 || store.directEvents[0].EventType != "direct" {
		t.Fatalf("direct events = %+v, want one", store.directEvents)
	}
	if len(store.directTools) != 1 || store.directTools[0].ID != id {
		t.Fatalf("direct tool calls = %+v, want one with id %q", store.directTools, id)
	}
	if len(store.snapshot()) != 0 {
		t.Fatalf("direct calls used batch writer: %d batches", len(store.snapshot()))
	}
}

// TestBatchRecorderRetriesFailedBatchAndKeepsRecords pins rollback/retry
// behaviour: a transient failure is retried without duplicate rows, and a batch
// that still fails keeps its records buffered (in order) for the next flush
// instead of dropping them silently.
func TestBatchRecorderRetriesFailedBatchAndKeepsRecords(t *testing.T) {
	store := &fakeEventBatchStore{failRemaining: 1, failErr: errors.New("db unavailable")}
	recorder := NewBatchRecorder(store, WithBatchRetry(2, 0))
	ctx, batch := recorder.BeginRequestEventBatch(context.Background())

	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "first", Status: "ok"}); err != nil {
		t.Fatalf("record first: %v", err)
	}
	if err := batch.Flush(ctx); err != nil {
		t.Fatalf("Flush() error = %v, want a retry to succeed", err)
	}
	batches := store.snapshot()
	if len(batches) != 1 || len(batches[0].events) != 1 || batches[0].events[0].EventType != "first" {
		t.Fatalf("batches after retry = %+v", batches)
	}
	if stats := recorder.Stats(); stats.Batches != 1 || stats.Retries != 1 || stats.Failures != 0 {
		t.Fatalf("stats after one retry = %+v, want batches=1 retries=1 failures=0", stats)
	}

	// Now fail every attempt of the next batch. The record stays buffered.
	store.mu.Lock()
	store.failRemaining = 100
	store.mu.Unlock()
	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "second", Status: "ok"}); err != nil {
		t.Fatalf("record second: %v", err)
	}
	if err := batch.Flush(ctx); err == nil {
		t.Fatal("Flush() error = nil, want the failed batch to surface")
	}
	if pending := batch.Pending(); pending != 1 {
		t.Fatalf("Pending() after failed flush = %d, want 1 retained record", pending)
	}
	if len(store.snapshot()) != 1 {
		t.Fatalf("failed batch became visible: %d batches", len(store.snapshot()))
	}
	// A later record keeps the original relative order behind the retained one.
	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "third", Status: "ok"}); err != nil {
		t.Fatalf("record third: %v", err)
	}
	store.mu.Lock()
	store.failRemaining = 0
	store.mu.Unlock()
	if err := batch.Flush(ctx); err != nil {
		t.Fatalf("Flush() recovery error = %v", err)
	}
	batches = store.snapshot()
	if len(batches) != 2 {
		t.Fatalf("batches after recovery = %d, want 2", len(batches))
	}
	got := []string{batches[1].events[0].EventType, batches[1].events[1].EventType}
	if strings.Join(got, ",") != "second,third" {
		t.Fatalf("recovered batch order = %v, want second,third", got)
	}
	if pending := batch.Pending(); pending != 0 {
		t.Fatalf("Pending() after recovery = %d, want 0", pending)
	}
	stats := recorder.Stats()
	if stats.Batches != 2 || stats.Events != 3 || stats.Failures != 1 {
		t.Fatalf("stats after failed batch = %+v, want batches=2 events=3 failures=1", stats)
	}
}

// TestBatchRecorderFlushesWithDetachedContext pins that cancellation of the
// client request does not lose the buffered audit events: the write context has
// no deadline/cancel while keeping the request context values.
func TestBatchRecorderFlushesWithDetachedContext(t *testing.T) {
	store := &fakeEventBatchStore{}
	recorder := NewBatchRecorder(store)
	requestCtx, cancel := context.WithCancel(ContextWithRequestAuditID(context.Background(), "audit_cancel"))
	ctx, batch := recorder.BeginRequestEventBatch(requestCtx)
	if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "response.request", Status: "cancelled"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	cancel()
	if err := batch.Flush(ctx); err != nil {
		t.Fatalf("Flush(cancelled ctx) error = %v", err)
	}
	batches := store.snapshot()
	if len(batches) != 1 || len(batches[0].events) != 1 {
		t.Fatalf("batches after cancelled flush = %+v", batches)
	}
	if batches[0].events[0].RequestAuditID != "audit_cancel" {
		t.Fatalf("event RequestAuditID = %q, want audit_cancel", batches[0].events[0].RequestAuditID)
	}
}

// TestBatchRecorderConcurrentRecordsPreserveAll pins that concurrent producers
// sharing a request batch do not lose records.
func TestBatchRecorderConcurrentRecordsPreserveAll(t *testing.T) {
	store := &fakeEventBatchStore{}
	recorder := NewBatchRecorder(store, WithBatchThreshold(64), WithBatchRetry(1, 0))
	ctx, batch := recorder.BeginRequestEventBatch(context.Background())
	const producers = 8
	var wg sync.WaitGroup
	for i := 0; i < producers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := recorder.RecordExecutionEvent(ctx, ExecutionEvent{EventType: "event", Status: "ok"}); err != nil {
				t.Errorf("RecordExecutionEvent(%d) error = %v", i, err)
			}
			if _, err := recorder.RecordToolCallAudit(ctx, ToolCallAudit{CallID: "call", Status: "ok"}); err != nil {
				t.Errorf("RecordToolCallAudit(%d) error = %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	if err := batch.Flush(ctx); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	batches := store.snapshot()
	totalEvents, totalTools := 0, 0
	for _, b := range batches {
		totalEvents += len(b.events)
		totalTools += len(b.toolCalls)
	}
	if totalEvents != producers || totalTools != producers {
		t.Fatalf("records written = events %d tools %d, want %d each", totalEvents, totalTools, producers)
	}
}
