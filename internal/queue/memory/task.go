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

// Publish enqueues msg on topic. The message is held until a consumer
// acknowledges it or the broker is closed, and Publish returns ErrQueueFull
// when the topic already holds Options.MaxPending messages. A non-empty
// msg.ID is preserved on the delivered message.
func (b *Broker) Publish(ctx context.Context, topic queue.Topic, msg queue.Message) error {
	if b.closed.Load() {
		return ErrClosed
	}
	if err := validateTopic("task", string(topic)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	encoded, err := encodeJSON("task message", msg)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return ErrClosed
	}
	t := b.tasks[topic]
	if t == nil {
		t = &taskTopic{q: newPendingQueue()}
		b.tasks[topic] = t
	}
	if stored := t.q.stored(); stored >= b.maxPending {
		return fmt.Errorf("%w: task topic %q holds %d messages (limit %d)", ErrQueueFull, topic, stored, b.maxPending)
	}
	t.q.ready = append(t.q.ready, &workItem{msg: cloneMessage(msg), bytes: len(encoded)})
	t.q.broadcastLocked()
	return nil
}

// Consume pulls messages from topic until ctx is cancelled or the broker is
// closed. Handler error semantics, BatchPolicy pausing, and shutdown rules are
// documented on queue.Handler and the package comment. Durable is required;
// all workers competing on one topic must use the same Durable value.
func (b *Broker) Consume(ctx context.Context, topic queue.Topic, opts queue.ConsumeOptions, handler queue.Handler) error {
	if handler == nil {
		return errors.New("queue/memory: task handler is required")
	}
	durable, err := validateName("ConsumeOptions.Durable", opts.Durable)
	if err != nil {
		return err
	}
	if b.closed.Load() {
		return ErrClosed
	}
	if err := validateTopic("task", string(topic)); err != nil {
		return err
	}
	if err := b.registerTaskConsumer(topic, durable); err != nil {
		return err
	}
	defer b.unregisterTaskConsumer(topic, durable)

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

	logger := b.logger.With("topic", string(topic), "durable", durable)
	return b.runConsumer(ctx, loopConfig{
		take: func() (*workItem, <-chan struct{}) {
			return b.takeTask(topic, maxDeliver)
		},
		handle: func(handlerCtx context.Context, item *workItem) {
			b.handleTask(handlerCtx, logger, topic, item, handler)
		},
		reclaim:      func(item *workItem) { b.requeueTask(topic, item) },
		batchPolicy:  batchPolicy,
		fetchTimeout: fetchTimeout,
	})
}

func (b *Broker) registerTaskConsumer(topic queue.Topic, durable string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return ErrClosed
	}
	t := b.tasks[topic]
	if t == nil {
		t = &taskTopic{q: newPendingQueue()}
		b.tasks[topic] = t
	}
	if t.durable != "" && t.durable != durable {
		return fmt.Errorf("queue/memory: task topic %q already has durable consumer %q; got %q", topic, t.durable, durable)
	}
	t.durable = durable
	q := t.q
	if _, ok := q.consumers[durable]; !ok {
		q.order = append(q.order, durable)
	}
	q.consumers[durable]++
	return nil
}

func (b *Broker) unregisterTaskConsumer(topic queue.Topic, durable string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tasks[topic]
	if t == nil {
		return
	}
	q := t.q
	remaining := q.consumers[durable] - 1
	if remaining > 0 {
		q.consumers[durable] = remaining
		return
	}
	delete(q.consumers, durable)
	for i, name := range q.order {
		if name == durable {
			q.order = append(q.order[:i], q.order[i+1:]...)
			break
		}
	}
}

// takeTask pops the next ready task and marks it in flight. When no task is
// ready it returns the queue wake channel. It runs under Broker.mu.
func (b *Broker) takeTask(topic queue.Topic, maxDeliver int) (*workItem, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tasks[topic]
	if t == nil {
		return nil, b.closedCh
	}
	q := t.q
	for len(q.ready) > 0 {
		item := q.ready[0]
		q.ready[0] = nil
		q.ready = q.ready[1:]
		item.deliveries++
		if item.deliveries > maxDeliver {
			b.logger.Error("queue/memory: task exceeded max deliveries; dropping",
				append([]any{"topic", string(topic), "max_deliver", maxDeliver}, messageFields(item.msg)...)...)
			continue
		}
		q.inflight[item] = struct{}{}
		return item, nil
	}
	return nil, q.wake
}

func (b *Broker) handleTask(ctx context.Context, logger *slog.Logger, topic queue.Topic, item *workItem, handler queue.Handler) {
	msg := item.msg
	fields := append([]any{"topic", string(topic)}, messageFields(msg)...)
	panicValue, stack, err := invokeHandler(ctx, handler, msg)
	if panicValue != nil {
		logger.Error("queue/memory: handler panicked; redelivering message",
			append(fields, "panic", fmt.Sprint(panicValue), "stack", string(stack))...)
		b.retryTask(topic, item, b.retryDelay)
		return
	}
	if err == nil {
		b.ackTask(topic, item)
		return
	}
	if ctx.Err() != nil {
		// The consumer or broker is stopping. Never acknowledge an
		// interrupted handler; put the message back for another delivery.
		b.requeueTask(topic, item)
		return
	}
	if delay, ok := queue.RetryDelay(err); ok {
		b.retryTask(topic, item, delay)
		return
	}
	if queue.IsTerminal(err) {
		logger.Error("queue/memory: terminal handler error; dropping message",
			append(fields, "error", err)...)
		b.ackTask(topic, item)
		return
	}
	if errors.Is(err, context.Canceled) {
		b.requeueTask(topic, item)
		return
	}
	logger.Warn("queue/memory: handler failed; redelivering message",
		append(fields, "error", err)...)
	b.retryTask(topic, item, b.retryDelay)
}

func (b *Broker) ackTask(topic queue.Topic, item *workItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tasks[topic]
	if t == nil {
		return
	}
	delete(t.q.inflight, item)
}

func (b *Broker) requeueTask(topic queue.Topic, item *workItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tasks[topic]
	if t == nil {
		return
	}
	q := t.q
	delete(q.inflight, item)
	if b.closed.Load() {
		return
	}
	q.ready = append(q.ready, item)
	q.broadcastLocked()
}

func (b *Broker) retryTask(topic queue.Topic, item *workItem, delay time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tasks[topic]
	if t == nil {
		return
	}
	q := t.q
	delete(q.inflight, item)
	if b.closed.Load() {
		return
	}
	b.scheduleLocked(q, item, delay)
}

func cloneMessage(msg queue.Message) queue.Message {
	clone := msg
	if msg.Payload != nil {
		clone.Payload = append(json.RawMessage(nil), msg.Payload...)
	}
	return clone
}
