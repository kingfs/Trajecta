package audit

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultEventBatchThreshold is how many execution events and tool call
	// audits one request may buffer before a mid-request flush. A response with a
	// handful of tool iterations stays below it and commits one batch at request
	// end; a long agent loop commits in small batches instead of letting the
	// buffer grow without bound.
	DefaultEventBatchThreshold = 16

	// DefaultEventBatchRetryAttempts and DefaultEventBatchRetryDelay control the
	// retry of one failed batch transaction. The batch is atomic, so a retry
	// cannot duplicate rows; a still-failing batch keeps its records buffered and
	// is retried by the next flush, and the error is logged by the caller.
	DefaultEventBatchRetryAttempts = 3
	DefaultEventBatchRetryDelay    = 25 * time.Millisecond
)

// EventBatchStore is the batch-aware audit write surface. EntAuditor implements
// it with a single database transaction; tests can plug a fake.
type EventBatchStore interface {
	ExecutionEventRecorder
	ToolCallAuditRecorder
	RecordExecutionEvents(ctx context.Context, events []ExecutionEvent, toolCalls []ToolCallAudit) error
}

// BatchRecorder decorates a batch-capable audit store with request-scoped
// buffering. It is the recorder wired into the local Responses runtime, the chat
// adapter and the HTTP handler: every one of them calls the same interface, and
// whichever call runs inside an HTTP request finds the request's EventBatch in
// the context and appends to it instead of writing a row per event.
//
// Outside a request (direct runtime tests, a call site that passed no batch
// context) the call goes straight to the store, so existing synchronous
// behaviour is preserved.
type BatchRecorder struct {
	store      EventBatchStore
	threshold  int
	attempts   int
	retryDelay time.Duration

	batches   atomic.Int64
	events    atomic.Int64
	toolCalls atomic.Int64
	retries   atomic.Int64
	failures  atomic.Int64
}

// BatchOption tunes a BatchRecorder.
type BatchOption func(*BatchRecorder)

// WithBatchThreshold overrides the mid-request flush threshold. Values <= 0
// keep the default.
func WithBatchThreshold(threshold int) BatchOption {
	return func(r *BatchRecorder) {
		if threshold > 0 {
			r.threshold = threshold
		}
	}
}

// WithBatchRetry overrides the per-batch retry attempts and delay. Attempts
// below 1 are treated as 1; a zero delay retries immediately.
func WithBatchRetry(attempts int, delay time.Duration) BatchOption {
	return func(r *BatchRecorder) {
		if attempts > 0 {
			r.attempts = attempts
		}
		if delay >= 0 {
			r.retryDelay = delay
		}
	}
}

// NewBatchRecorder creates a request-batching audit recorder around store.
func NewBatchRecorder(store EventBatchStore, opts ...BatchOption) *BatchRecorder {
	r := &BatchRecorder{
		store:      store,
		threshold:  DefaultEventBatchThreshold,
		attempts:   DefaultEventBatchRetryAttempts,
		retryDelay: DefaultEventBatchRetryDelay,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

// BatchRecorderStats is a snapshot of the batch recorder counters.
type BatchRecorderStats struct {
	Batches   int64 `json:"batches"`
	Events    int64 `json:"events"`
	ToolCalls int64 `json:"tool_calls"`
	Retries   int64 `json:"retries"`
	Failures  int64 `json:"failures"`
}

// Stats reports the recorder counters.
func (r *BatchRecorder) Stats() BatchRecorderStats {
	if r == nil {
		return BatchRecorderStats{}
	}
	return BatchRecorderStats{
		Batches:   r.batches.Load(),
		Events:    r.events.Load(),
		ToolCalls: r.toolCalls.Load(),
		Retries:   r.retries.Load(),
		Failures:  r.failures.Load(),
	}
}

// RequestEventBatchStarter is implemented by BatchRecorder. The HTTP handler
// checks for it before dispatching a request to attach one request-scoped batch
// and flush it on every exit path (including errors and cancellation).
type RequestEventBatchStarter interface {
	BeginRequestEventBatch(ctx context.Context) (context.Context, *EventBatch)
}

// BeginRequestEventBatch attaches a new empty EventBatch to ctx and returns it.
func (r *BatchRecorder) BeginRequestEventBatch(ctx context.Context) (context.Context, *EventBatch) {
	if ctx == nil {
		ctx = context.Background()
	}
	if r == nil {
		r = &BatchRecorder{threshold: DefaultEventBatchThreshold, attempts: 1}
	}
	batch := &EventBatch{recorder: r}
	return context.WithValue(ctx, eventBatchContextKey{}, batch), batch
}

type eventBatchContextKey struct{}

func eventBatchFromContext(ctx context.Context) *EventBatch {
	if ctx == nil {
		return nil
	}
	batch, _ := ctx.Value(eventBatchContextKey{}).(*EventBatch)
	return batch
}

// FlushRequestEventBatch flushes the request-scoped batch found in ctx, if any.
// The HTTP handler calls it before the request_audit Completed write so the
// existing "completed backfills response_id on execution events" update sees
// every buffered event, and once more on the way out for the remaining events.
func FlushRequestEventBatch(ctx context.Context) error {
	batch := eventBatchFromContext(ctx)
	if batch == nil {
		return nil
	}
	return batch.Flush(ctx)
}

// EventBatch is the request-scoped buffer of execution events and tool call
// audits. It is safe for concurrent use, though the local Responses runtime
// records from the request goroutine.
type EventBatch struct {
	recorder  *BatchRecorder
	mu        sync.Mutex
	events    []ExecutionEvent
	toolCalls []ToolCallAudit
}

// Pending reports how many records are waiting in the buffer.
func (b *EventBatch) Pending() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.events) + len(b.toolCalls)
}

// Flush writes every buffered record in one batch transaction. A failed write
// keeps the records buffered so the caller can retry with another Flush; the
// error is returned rather than swallowed. Flush uses a detached context so a
// cancelled client request still persists its audit events.
func (b *EventBatch) Flush(ctx context.Context) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.flushLocked(ctx)
}

func (b *EventBatch) flushLocked(ctx context.Context) error {
	if len(b.events) == 0 && len(b.toolCalls) == 0 {
		return nil
	}
	if b.recorder == nil || b.recorder.store == nil {
		b.events = nil
		b.toolCalls = nil
		return nil
	}
	events := append([]ExecutionEvent(nil), b.events...)
	toolCalls := append([]ToolCallAudit(nil), b.toolCalls...)
	if err := b.recorder.writeBatch(detachedContext(ctx), events, toolCalls); err != nil {
		return err
	}
	b.events = nil
	b.toolCalls = nil
	return nil
}

func (b *EventBatch) addEvent(ctx context.Context, event ExecutionEvent) error {
	event = prepareBufferedExecutionEvent(ctx, event)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, event)
	if len(b.events)+len(b.toolCalls) >= b.recorder.threshold {
		if err := b.flushLocked(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (b *EventBatch) addToolCall(ctx context.Context, entry ToolCallAudit) error {
	entry = prepareBufferedToolCall(ctx, entry)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.toolCalls = append(b.toolCalls, entry)
	if len(b.events)+len(b.toolCalls) >= b.recorder.threshold {
		if err := b.flushLocked(ctx); err != nil {
			return err
		}
	}
	return nil
}

// RecordExecutionEvent buffers the event when ctx carries a request batch,
// otherwise it writes directly to the store.
func (r *BatchRecorder) RecordExecutionEvent(ctx context.Context, event ExecutionEvent) error {
	if r == nil || r.store == nil {
		return nil
	}
	if batch := eventBatchFromContext(ctx); batch != nil {
		return batch.addEvent(ctx, event)
	}
	return r.store.RecordExecutionEvent(ctx, event)
}

// RecordToolCallAudit assigns the id up front (so the synchronous return value
// is unchanged), buffers the entry when ctx carries a request batch, and
// otherwise writes it directly to the store.
func (r *BatchRecorder) RecordToolCallAudit(ctx context.Context, entry ToolCallAudit) (string, error) {
	if r == nil || r.store == nil {
		return entry.ID, nil
	}
	if batch := eventBatchFromContext(ctx); batch != nil {
		if entry.ID == "" {
			entry.ID = newToolCallAuditID()
		}
		if err := batch.addToolCall(ctx, entry); err != nil {
			return entry.ID, err
		}
		return entry.ID, nil
	}
	return r.store.RecordToolCallAudit(ctx, entry)
}

// writeBatch retries one atomic transaction. Because the store writes the whole
// batch in a single transaction, a retry after a failed commit cannot leave
// partial rows or duplicates behind.
func (r *BatchRecorder) writeBatch(ctx context.Context, events []ExecutionEvent, toolCalls []ToolCallAudit) error {
	if r == nil || r.store == nil || (len(events) == 0 && len(toolCalls) == 0) {
		return nil
	}
	attempts := r.attempts
	if attempts <= 0 {
		attempts = 1
	}
	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		err = r.store.RecordExecutionEvents(ctx, events, toolCalls)
		if err == nil {
			r.batches.Add(1)
			r.events.Add(int64(len(events)))
			r.toolCalls.Add(int64(len(toolCalls)))
			return nil
		}
		if attempt == attempts {
			break
		}
		r.retries.Add(1)
		if r.retryDelay > 0 {
			delay := r.retryDelay
			for i := 1; i < attempt; i++ {
				delay *= 2
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				r.failures.Add(1)
				return err
			case <-timer.C:
			}
		}
	}
	r.failures.Add(1)
	return err
}

func detachedContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}

// prepareBufferedExecutionEvent captures the two values the direct writer fills
// at insert time so deferring the insert does not move timestamps or drop the
// request audit id that only the in-flight context carries.
func prepareBufferedExecutionEvent(ctx context.Context, event ExecutionEvent) ExecutionEvent {
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now()
	}
	if event.RequestAuditID == "" {
		if id, ok := RequestAuditIDFromContext(ctx); ok {
			event.RequestAuditID = id
		}
	}
	return event
}

// prepareBufferedToolCall is prepareBufferedExecutionEvent for tool audits:
// the direct writer assigns CreatedAt and RequestAuditID at insert time, so the
// buffer does it when the call is recorded.
func prepareBufferedToolCall(ctx context.Context, entry ToolCallAudit) ToolCallAudit {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	if entry.RequestAuditID == "" {
		if id, ok := RequestAuditIDFromContext(ctx); ok {
			entry.RequestAuditID = id
		}
	}
	return entry
}
