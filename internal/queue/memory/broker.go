// Package memory implements queue.Backend entirely in process.
//
// It is intended for single-process deployments, tests, and an explicit
// in-memory queue mode. Nothing is durable: closing the broker discards queued
// tasks, delayed retries, event backlogs, and notifications.
//
// # Policy
//
// Tasks are work queues. A published message stays pending until a consumer
// acknowledges it, is redelivered until acknowledged or until MaxDeliver is
// reached, and is bounded per topic by Options.MaxPending; Publish returns
// ErrQueueFull when that bound is reached. A task topic admits one durable
// consumer name, so every worker competing on the topic must use the same
// Durable value.
//
// Events are broadcast to consumer groups. A group is created by its first
// SubscribeEvent call and each group keeps its own bounded queue; workers in
// one group compete for events while different groups each receive every
// event. Events are not persistent: an event published before a topic has any
// registered group is dropped, and when a group's backlog reaches
// Options.MaxPending its oldest *ready* event is dropped. A group that has
// subscribed retains events while it has no active consumer (until the bound
// or Close), so a restarted consumer can drain them.
//
// Notifications are best-effort fan-out to the subscribers currently connected
// on a topic. Every subscriber has a bounded channel (Options.NotifyBuffer); a
// slow subscriber loses notifications instead of applying backpressure to
// Notify, and a notification with no subscriber is dropped. Notifications are
// never replayed.
//
// # Contract details specific to this backend
//
// AckWait is accepted for queue contract compatibility but has no effect: a
// handler runs synchronously in the consumer goroutine, so a message stays in
// flight until its handler returns rather than being redelivered at AckWait.
// FetchTimeout bounds how long an idle consumer waits before re-reading
// BatchPolicy, and MaxDeliver caps deliveries. Handler error semantics match
// the NATS backend: nil acknowledges, RetryAfter redelivers after its delay,
// Terminal acknowledges and drops, a plain error or panic redelivers after a
// short delay, and an interrupted handler is never acknowledged.
package memory

import (
	"container/heap"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

const (
	defaultMaxPending    = 1024
	defaultNotifyBuffer  = 64
	defaultRetryDelay    = 200 * time.Millisecond
	defaultPauseInterval = 250 * time.Millisecond
	defaultMaxDeliver    = 10
	defaultFetchTimeout  = time.Second
	defaultBatchSize     = 10
	maxTopicLength       = 64
)

var (
	// ErrClosed is returned when Publish, PublishEvent, Notify, Consume,
	// SubscribeEvent, or SubscribeNotify is called on a closed broker.
	ErrClosed = errors.New("queue/memory: broker is closed")
	// ErrQueueFull is returned by Publish when Options.MaxPending messages are
	// already stored on the topic.
	ErrQueueFull = errors.New("queue/memory: queue is full")
	// ErrInvalidTopic is wrapped by topic validation errors.
	ErrInvalidTopic = errors.New("queue/memory: invalid topic")
)

// knownTaskTopics are reported by Stats even before anything is published so
// the Monitor can show an empty row for every built-in work queue. Topics seen
// dynamically are appended in sorted order.
var knownTaskTopics = [...]queue.Topic{
	queue.TopicAnalysis,
}

// knownEventTopics are reported by Stats before the first subscriber attaches
// so the Monitor can show the durable event lanes alongside the task queue.
var knownEventTopics = [...]queue.EventTopic{
	queue.EventCassetteRecordedFresh,
	queue.EventCassetteRecordedBackfill,
	queue.EventMaskAudit,
}

// Options configures Open.
type Options struct {
	// Logger receives queue warnings and errors. Nil means slog.Default().
	Logger *slog.Logger
	// MaxPending bounds task messages per topic (pending, delayed and in
	// flight) and events per consumer group. Zero or negative means 1024.
	MaxPending int
	// RetryDelay is the redelivery delay for a plain handler error or a panic.
	// RetryAfter always overrides it. Zero or negative means 200ms.
	RetryDelay time.Duration
	// NotifyBuffer is the per-subscriber notification buffer. Zero or negative
	// means 64.
	NotifyBuffer int
}

// workItem is one queued task message or event. A task topic only fills msg and
// an event group only fills event.
type workItem struct {
	msg        queue.Message
	event      queue.Event
	bytes      int
	deliveries int
}

// delayedItem is a work item waiting for its redelivery delay to elapse.
type delayedItem struct {
	item *workItem
	due  time.Time
}

// delayedHeap is a min-heap ordered by due time.
type delayedHeap []*delayedItem

func (h delayedHeap) Len() int           { return len(h) }
func (h delayedHeap) Less(i, j int) bool { return h[i].due.Before(h[j].due) }
func (h delayedHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *delayedHeap) Push(x any) { *h = append(*h, x.(*delayedItem)) }

func (h *delayedHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	return item
}

// pendingQueue is one deliverable queue: the task queue of a topic or the
// queue of one event consumer group. It is always accessed with Broker.mu
// held. wake is closed and replaced whenever item availability may have
// changed, which wakes every consumer waiting on the queue.
type pendingQueue struct {
	ready     []*workItem
	delayed   delayedHeap
	timer     *time.Timer
	timerGen  uint64
	inflight  map[*workItem]struct{}
	wake      chan struct{}
	consumers map[string]int
	order     []string
}

func newPendingQueue() *pendingQueue {
	return &pendingQueue{
		inflight:  make(map[*workItem]struct{}),
		wake:      make(chan struct{}),
		consumers: make(map[string]int),
	}
}

// stored reports how many items are held in any state.
func (q *pendingQueue) stored() int {
	return len(q.ready) + len(q.delayed) + len(q.inflight)
}

func (q *pendingQueue) broadcastLocked() {
	close(q.wake)
	q.wake = make(chan struct{})
}

func (q *pendingQueue) bytesLocked() uint64 {
	var total uint64
	for _, item := range q.ready {
		total += uint64(item.bytes)
	}
	for _, entry := range q.delayed {
		total += uint64(entry.item.bytes)
	}
	for item := range q.inflight {
		total += uint64(item.bytes)
	}
	return total
}

type taskTopic struct {
	q       *pendingQueue
	durable string
}

type eventGroup struct {
	q *pendingQueue
}

type eventTopic struct {
	groups map[string]*eventGroup
	order  []string
}

type notifySubscriber struct {
	ch chan queue.Notification
}

type notifyTopic struct {
	subs map[*notifySubscriber]struct{}
}

// Broker is a queue.Backend held entirely in memory.
type Broker struct {
	logger        *slog.Logger
	maxPending    int
	retryDelay    time.Duration
	notifyBuffer  int
	pauseInterval time.Duration

	closed    atomic.Bool
	closedCh  chan struct{}
	closeOnce sync.Once

	mu       sync.Mutex
	tasks    map[queue.Topic]*taskTopic
	events   map[queue.EventTopic]*eventTopic
	notifies map[queue.NotificationTopic]*notifyTopic
}

// Compile-time checks that *Broker satisfies the shared messaging contracts.
var _ queue.Backend = (*Broker)(nil)
var _ queue.StatsProvider = (*Broker)(nil)

// Open creates an in-memory backend. Options may be zero-valued; the returned
// Broker starts with no tasks, events, or subscribers. Open never performs I/O
// and currently cannot fail; the error return matches the factory shape of
// other queue backends.
func Open(opts Options) (*Broker, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	maxPending := opts.MaxPending
	if maxPending <= 0 {
		maxPending = defaultMaxPending
	}
	retryDelay := opts.RetryDelay
	if retryDelay <= 0 {
		retryDelay = defaultRetryDelay
	}
	notifyBuffer := opts.NotifyBuffer
	if notifyBuffer <= 0 {
		notifyBuffer = defaultNotifyBuffer
	}
	return &Broker{
		logger:        logger,
		maxPending:    maxPending,
		retryDelay:    retryDelay,
		notifyBuffer:  notifyBuffer,
		pauseInterval: defaultPauseInterval,
		closedCh:      make(chan struct{}),
		tasks:         make(map[queue.Topic]*taskTopic),
		events:        make(map[queue.EventTopic]*eventTopic),
		notifies:      make(map[queue.NotificationTopic]*notifyTopic),
	}, nil
}

// New is Open with default options. It exists for tests and callers that do
// not need a logger or custom bounds.
func New() *Broker {
	broker, _ := Open(Options{})
	return broker
}

// Close marks the broker closed, stops retry timers, drops queued and delayed
// items, and wakes every consumer, event subscriber, and notification
// subscriber so they exit. It is idempotent and safe to call concurrently with
// any other method. Close does not wait for handlers that are still running;
// their context is cancelled and any error they return is classified after
// they return.
func (b *Broker) Close(ctx context.Context) error {
	_ = ctx
	if b == nil {
		return nil
	}
	b.closeOnce.Do(func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.closed.Store(true)
		close(b.closedCh)
		for _, topic := range b.tasks {
			if topic != nil {
				shutdownQueueLocked(topic.q)
			}
		}
		for _, topic := range b.events {
			if topic == nil {
				continue
			}
			for _, name := range topic.order {
				if group := topic.groups[name]; group != nil {
					shutdownQueueLocked(group.q)
				}
			}
		}
	})
	return nil
}

// shutdownQueueLocked stops a queue's retry timer and releases its references.
// The generation bump invalidates a timer callback that was already queued.
func shutdownQueueLocked(q *pendingQueue) {
	if q == nil {
		return
	}
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	q.timerGen++
	q.ready = nil
	q.delayed = nil
	q.inflight = make(map[*workItem]struct{})
}

// validateTopic accepts dotted topic tokens without wildcards, whitespace,
// empty tokens, or oversized names. The rules match the NATS backend so a
// topic that is valid in memory is also a valid NATS subject suffix.
func validateTopic(kind, raw string) error {
	if raw == "" {
		return fmt.Errorf("%w: %s topic must not be empty", ErrInvalidTopic, kind)
	}
	if len(raw) > maxTopicLength {
		return fmt.Errorf("%w: %s topic %q is too long", ErrInvalidTopic, kind, raw)
	}
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return fmt.Errorf("%w: %s topic %q contains unsupported characters", ErrInvalidTopic, kind, raw)
		}
	}
	if strings.HasPrefix(raw, ".") || strings.HasSuffix(raw, ".") || strings.Contains(raw, "..") {
		return fmt.Errorf("%w: %s topic %q contains an empty token", ErrInvalidTopic, kind, raw)
	}
	return nil
}

// validateName trims and checks a required Durable or Group value.
func validateName(kind, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", fmt.Errorf("queue/memory: %s is required", kind)
	}
	return trimmed, nil
}

func defaultBatchPolicy() (int, time.Duration) {
	return defaultBatchSize, 0
}

func messageFields(msg queue.Message) []any {
	return []any{
		"msg_id", msg.ID,
		"kind", msg.Kind,
		"trace_id", msg.TraceID,
		"analysis_job_id", msg.AnalysisJobID,
	}
}

func eventFields(event queue.Event) []any {
	return []any{
		"event_id", event.ID,
		"kind", event.Kind,
	}
}

// loopConfig supplies the mode-specific parts of the shared consumer loop.
type loopConfig struct {
	// take pops one ready item and marks it in flight, or returns the channel
	// that is closed when the queue may have an item. The returned channel is
	// only read when item is nil.
	take func() (*workItem, <-chan struct{})
	// handle runs the user handler and applies its error classification.
	handle func(context.Context, *workItem)
	// reclaim returns an in-flight item that was taken but not handled because
	// the consumer stopped.
	reclaim      func(*workItem)
	batchPolicy  func() (batch int, interval time.Duration)
	fetchTimeout time.Duration
}

// runConsumer is the shared task/event consumer loop. It returns nil for a
// normal shutdown (context cancellation or Close) and never panics.
func (b *Broker) runConsumer(ctx context.Context, cfg loopConfig) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-b.closedCh:
			cancel()
		case <-runCtx.Done():
		}
	}()

	for {
		if runCtx.Err() != nil {
			return nil
		}
		batch, interval := cfg.batchPolicy()
		if batch <= 0 {
			// The lane is paused. An interval of zero falls back to a
			// conservative pause before the policy is read again.
			pause := interval
			if pause <= 0 {
				pause = b.pauseInterval
			}
			if !sleepContext(runCtx, pause) {
				return nil
			}
			continue
		}

		var item *workItem
		for {
			if runCtx.Err() != nil {
				return nil
			}
			var wake <-chan struct{}
			item, wake = cfg.take()
			if item != nil {
				break
			}
			if !waitForWake(runCtx, wake, cfg.fetchTimeout) {
				if runCtx.Err() != nil {
					return nil
				}
				break // fetch timeout: re-read the batch policy
			}
		}
		if item == nil {
			if interval > 0 && !sleepContext(runCtx, interval) {
				return nil
			}
			continue
		}

		processed := 0
		for {
			if runCtx.Err() != nil {
				cfg.reclaim(item)
				return nil
			}
			cfg.handle(runCtx, item)
			processed++
			if processed >= batch {
				break
			}
			if runCtx.Err() != nil {
				return nil
			}
			next, _ := cfg.take()
			if next == nil {
				break
			}
			item = next
		}
		if runCtx.Err() != nil {
			return nil
		}
		if interval > 0 && !sleepContext(runCtx, interval) {
			return nil
		}
	}
}

// scheduleLocked puts item back for redelivery after delay. Zero or negative
// delays make the item ready immediately.
func (b *Broker) scheduleLocked(q *pendingQueue, item *workItem, delay time.Duration) {
	if delay <= 0 {
		q.ready = append(q.ready, item)
		q.broadcastLocked()
		return
	}
	heap.Push(&q.delayed, &delayedItem{item: item, due: time.Now().Add(delay)})
	b.armTimerLocked(q)
}

// armTimerLocked ensures exactly one retry timer is armed for the earliest
// delayed item. Old timers are stopped and their generation invalidated so a
// callback that was already queued cannot interfere with the new timer.
func (b *Broker) armTimerLocked(q *pendingQueue) {
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	q.timerGen++
	if len(q.delayed) == 0 {
		return
	}
	generation := q.timerGen
	wait := time.Until(q.delayed[0].due)
	if wait < 0 {
		wait = 0
	}
	q.timer = time.AfterFunc(wait, func() { b.drainRetries(q, generation) })
}

// drainRetries moves every due delayed item to the ready queue and re-arms the
// timer for the next item.
func (b *Broker) drainRetries(q *pendingQueue, generation uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if q.timerGen != generation {
		return
	}
	q.timer = nil
	if b.closed.Load() {
		return
	}
	now := time.Now()
	moved := false
	for len(q.delayed) > 0 && !q.delayed[0].due.After(now) {
		entry := heap.Pop(&q.delayed).(*delayedItem)
		q.ready = append(q.ready, entry.item)
		moved = true
	}
	if moved {
		q.broadcastLocked()
	}
	if len(q.delayed) > 0 {
		b.armTimerLocked(q)
	}
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// waitForWake waits until the queue signals availability, the consumer stops,
// or the fetch timeout elapses. It returns true when woken by the queue.
func waitForWake(ctx context.Context, wake <-chan struct{}, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
		return true
	case <-timer.C:
		return false
	}
}

// invokeHandler calls a task handler and turns a panic into a value plus stack
// so the consumer can redeliver instead of crashing the process.
func invokeHandler(ctx context.Context, handler queue.Handler, msg queue.Message) (panicValue any, stack []byte, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicValue = recovered
			stack = debug.Stack()
		}
	}()
	err = handler(ctx, msg)
	return
}

// invokeEventHandler is the event counterpart of invokeHandler.
func invokeEventHandler(ctx context.Context, handler queue.EventHandler, event queue.Event) (panicValue any, stack []byte, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicValue = recovered
			stack = debug.Stack()
		}
	}()
	err = handler(ctx, event)
	return
}

// invokeNotificationHandler isolates a panicking notification subscriber so
// one bad handler cannot stop its subscription or crash the process.
func invokeNotificationHandler(ctx context.Context, handler queue.NotificationHandler, notification queue.Notification) (panicValue any, stack []byte) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicValue = recovered
			stack = debug.Stack()
		}
	}()
	handler(ctx, notification)
	return
}

// encodeJSON encodes a wire envelope so Publish/PublishEvent reject values
// that cannot be serialised and so Stats can report their encoded size.
func encodeJSON(what string, value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("queue/memory: encode %s: %w", what, err)
	}
	return encoded, nil
}
