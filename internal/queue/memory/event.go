package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

// PublishEvent appends one event to every consumer group registered on topic.
// Each group receives an independent copy, so groups acknowledge and retry
// separately. In-memory events are not durable: an event published before any
// group has subscribed to topic is dropped and later subscribers never see it.
func (b *Broker) PublishEvent(ctx context.Context, topic queue.EventTopic, event queue.Event) error {
	if b.closed.Load() {
		return ErrClosed
	}
	if err := validateTopic("event", string(topic)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	encoded, err := encodeJSON("event", event)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return ErrClosed
	}
	et := b.events[topic]
	if et == nil || len(et.order) == 0 {
		// No group has ever subscribed on this topic. The event is dropped:
		// in-memory events are ephemeral and never replayed.
		return nil
	}
	for _, name := range et.order {
		group := et.groups[name]
		if group == nil {
			continue
		}
		item := &workItem{event: cloneEvent(event), bytes: len(encoded)}
		if b.enqueueEventLocked(group.q, item) {
			group.q.broadcastLocked()
		}
	}
	return nil
}

// enqueueEventLocked appends an event to a group's queue. When the group's
// bounded backlog is full, the oldest ready event is discarded to make room;
// if every stored event is delayed or in flight, the new event is discarded.
// Events are ephemeral, so dropping the older fact is preferred over stalling
// the producer or growing without bound.
func (b *Broker) enqueueEventLocked(q *pendingQueue, item *workItem) bool {
	if q.stored() >= b.maxPending {
		if len(q.ready) > 0 {
			dropped := q.ready[0]
			q.ready[0] = nil
			q.ready = q.ready[1:]
			b.logger.Warn("queue/memory: event group backlog full; dropping oldest event",
				"limit", b.maxPending, "dropped_bytes", dropped.bytes)
		} else {
			b.logger.Warn("queue/memory: event group backlog full; dropping event",
				"limit", b.maxPending, "bytes", item.bytes)
			return false
		}
	}
	q.ready = append(q.ready, item)
	return true
}

// SubscribeEvent consumes topic as one consumer group until ctx is cancelled
// or the broker is closed. Group is required; two groups on a topic each
// receive every event, while workers sharing a Group compete for events. The
// group is registered on the first call and retains queued events while it has
// no active consumer, so a restarted worker can drain them.
func (b *Broker) SubscribeEvent(ctx context.Context, topic queue.EventTopic, opts queue.EventConsumeOptions, handler queue.EventHandler) error {
	if handler == nil {
		return errors.New("queue/memory: event handler is required")
	}
	group, err := validateName("EventConsumeOptions.Group", opts.Group)
	if err != nil {
		return err
	}
	if b.closed.Load() {
		return ErrClosed
	}
	if err := validateTopic("event", string(topic)); err != nil {
		return err
	}
	if err := b.ensureEventGroup(topic, group); err != nil {
		return err
	}

	maxDeliver := opts.MaxDeliver
	if maxDeliver <= 0 {
		maxDeliver = defaultMaxDeliver
	}
	fetchTimeout := opts.FetchTimeout
	if fetchTimeout <= 0 {
		fetchTimeout = defaultFetchTimeout
	}
	batchPolicy := opts.BatchPolicy
	if batchPolicy == nil {
		batchPolicy = defaultBatchPolicy
	}

	logger := b.logger.With("event_topic", string(topic), "group", group)
	return b.runConsumer(ctx, loopConfig{
		take: func() (*workItem, <-chan struct{}) {
			return b.takeEvent(topic, group, maxDeliver)
		},
		handle: func(handlerCtx context.Context, item *workItem) {
			b.handleEvent(handlerCtx, logger, topic, group, item, handler)
		},
		reclaim:      func(item *workItem) { b.requeueEvent(topic, group, item) },
		batchPolicy:  batchPolicy,
		fetchTimeout: fetchTimeout,
	})
}

func (b *Broker) ensureEventGroup(topic queue.EventTopic, group string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return ErrClosed
	}
	et := b.events[topic]
	if et == nil {
		et = &eventTopic{groups: make(map[string]*eventGroup)}
		b.events[topic] = et
	}
	if _, ok := et.groups[group]; !ok {
		et.groups[group] = &eventGroup{q: newPendingQueue()}
		et.order = append(et.order, group)
	}
	return nil
}

func (b *Broker) eventQueueLocked(topic queue.EventTopic, group string) *pendingQueue {
	et := b.events[topic]
	if et == nil {
		return nil
	}
	g := et.groups[group]
	if g == nil {
		return nil
	}
	return g.q
}

// takeEvent pops the next ready event for a group and marks it in flight. When
// none is ready it returns the group queue wake channel. It runs under
// Broker.mu.
func (b *Broker) takeEvent(topic queue.EventTopic, group string, maxDeliver int) (*workItem, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.eventQueueLocked(topic, group)
	if q == nil {
		return nil, b.closedCh
	}
	for len(q.ready) > 0 {
		item := q.ready[0]
		q.ready[0] = nil
		q.ready = q.ready[1:]
		item.deliveries++
		if item.deliveries > maxDeliver {
			b.logger.Error("queue/memory: event exceeded max deliveries; dropping",
				append([]any{"event_topic", string(topic), "group", group, "max_deliver", maxDeliver}, eventFields(item.event)...)...)
			continue
		}
		q.inflight[item] = struct{}{}
		return item, nil
	}
	return nil, q.wake
}

func (b *Broker) handleEvent(ctx context.Context, logger *slog.Logger, topic queue.EventTopic, group string, item *workItem, handler queue.EventHandler) {
	event := item.event
	fields := append([]any{"event_topic", string(topic), "group", group}, eventFields(event)...)
	panicValue, stack, err := invokeEventHandler(ctx, handler, event)
	if panicValue != nil {
		logger.Error("queue/memory: event handler panicked; redelivering event",
			append(fields, "panic", fmt.Sprint(panicValue), "stack", string(stack))...)
		b.retryEvent(topic, group, item, b.retryDelay)
		return
	}
	if err == nil {
		b.ackEvent(topic, group, item)
		return
	}
	if ctx.Err() != nil {
		// Never acknowledge an interrupted handler; another delivery can
		// finish the event.
		b.requeueEvent(topic, group, item)
		return
	}
	if delay, ok := queue.RetryDelay(err); ok {
		b.retryEvent(topic, group, item, delay)
		return
	}
	if queue.IsTerminal(err) {
		logger.Error("queue/memory: terminal event handler error; dropping event",
			append(fields, "error", err)...)
		b.ackEvent(topic, group, item)
		return
	}
	if errors.Is(err, context.Canceled) {
		b.requeueEvent(topic, group, item)
		return
	}
	logger.Warn("queue/memory: event handler failed; redelivering event",
		append(fields, "error", err)...)
	b.retryEvent(topic, group, item, b.retryDelay)
}

func (b *Broker) ackEvent(topic queue.EventTopic, group string, item *workItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.eventQueueLocked(topic, group)
	if q == nil {
		return
	}
	delete(q.inflight, item)
}

func (b *Broker) requeueEvent(topic queue.EventTopic, group string, item *workItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.eventQueueLocked(topic, group)
	if q == nil {
		return
	}
	delete(q.inflight, item)
	if b.closed.Load() {
		return
	}
	q.ready = append(q.ready, item)
	q.broadcastLocked()
}

func (b *Broker) retryEvent(topic queue.EventTopic, group string, item *workItem, delay time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.eventQueueLocked(topic, group)
	if q == nil {
		return
	}
	delete(q.inflight, item)
	if b.closed.Load() {
		return
	}
	b.scheduleLocked(q, item, delay)
}

func cloneEvent(event queue.Event) queue.Event {
	clone := event
	if event.Payload != nil {
		clone.Payload = append(json.RawMessage(nil), event.Payload...)
	}
	return clone
}
