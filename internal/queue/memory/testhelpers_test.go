package memory

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

// --- logging / broker helpers ----------------------------------------------

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

func openTestBroker(t *testing.T, opts Options) *Broker {
	t.Helper()
	if opts.Logger == nil {
		opts.Logger = discardLogger()
	}
	b, err := Open(opts)
	if err != nil {
		t.Fatalf("Open(%+v): %v", opts, err)
	}
	t.Cleanup(func() {
		if err := b.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return b
}

// exitHandle tracks one blocking consumer/subscriber call so tests can cancel
// it and wait for a clean nil exit.
type exitHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (h *exitHandle) await(t *testing.T, what string) {
	t.Helper()
	select {
	case <-h.done:
		if h.err != nil {
			t.Fatalf("%s returned error: %v", what, h.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s to exit", what)
	}
}

func startLoop(t *testing.T, run func(context.Context) error) *exitHandle {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h := &exitHandle{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		h.err = run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-h.done:
		case <-time.After(5 * time.Second):
			t.Errorf("consumer did not exit during cleanup")
		}
	})
	return h
}

func runTaskConsumer(t *testing.T, b *Broker, topic queue.Topic, opts queue.ConsumeOptions, handler queue.Handler) *exitHandle {
	t.Helper()
	return startLoop(t, func(ctx context.Context) error {
		return b.Consume(ctx, topic, opts, handler)
	})
}

func runEventSubscriber(t *testing.T, b *Broker, topic queue.EventTopic, opts queue.EventConsumeOptions, handler queue.EventHandler) *exitHandle {
	t.Helper()
	return startLoop(t, func(ctx context.Context) error {
		return b.SubscribeEvent(ctx, topic, opts, handler)
	})
}

func runNotifySubscriber(t *testing.T, b *Broker, topic queue.NotificationTopic, handler queue.NotificationHandler) *exitHandle {
	t.Helper()
	return startLoop(t, func(ctx context.Context) error {
		return b.SubscribeNotify(ctx, topic, handler)
	})
}

// --- polling / channel helpers ---------------------------------------------

func waitFor(t *testing.T, timeout time.Duration, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func awaitValue[T any](t *testing.T, ch <-chan T, timeout time.Duration, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(timeout):
		t.Fatalf("timed out after %s waiting for %s", timeout, what)
		var zero T
		return zero
	}
}

func assertNoValue[T any](t *testing.T, ch <-chan T, wait time.Duration, what string) {
	t.Helper()
	select {
	case value := <-ch:
		t.Fatalf("unexpected %s: %+v", what, value)
	case <-time.After(wait):
	}
}

func mustPublish(t *testing.T, b *Broker, topic queue.Topic, msg queue.Message) {
	t.Helper()
	if err := b.Publish(context.Background(), topic, msg); err != nil {
		t.Fatalf("Publish(%s, %q): %v", topic, msg.ID, err)
	}
}

func mustPublishEvent(t *testing.T, b *Broker, topic queue.EventTopic, event queue.Event) {
	t.Helper()
	if err := b.PublishEvent(context.Background(), topic, event); err != nil {
		t.Fatalf("PublishEvent(%s, %q): %v", topic, event.ID, err)
	}
}

func mustNotify(t *testing.T, b *Broker, topic queue.NotificationTopic, payload string) {
	t.Helper()
	notification := queue.Notification{Topic: topic}
	if payload != "" {
		notification.Payload = []byte(payload)
	}
	if err := b.Notify(context.Background(), notification); err != nil {
		t.Fatalf("Notify(%s): %v", topic, err)
	}
}

// --- internal-state helpers ------------------------------------------------

func taskConsumerCount(b *Broker, topic queue.Topic) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tasks[topic]
	if t == nil {
		return 0
	}
	return len(t.q.consumers)
}

func waitForTaskConsumers(t *testing.T, b *Broker, topic queue.Topic, count int) {
	t.Helper()
	waitFor(t, 2*time.Second, "task consumers to register", func() bool {
		return taskConsumerCount(b, topic) == count
	})
}

// taskWorkerCount is the number of active Consume loops on a topic (a durable
// may have several competing workers).
func taskWorkerCount(b *Broker, topic queue.Topic) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tasks[topic]
	if t == nil {
		return 0
	}
	total := 0
	for _, count := range t.q.consumers {
		total += count
	}
	return total
}

func eventGroupRegistered(b *Broker, topic queue.EventTopic, group string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	et := b.events[topic]
	if et == nil {
		return false
	}
	_, ok := et.groups[group]
	return ok
}

func waitForEventGroup(t *testing.T, b *Broker, topic queue.EventTopic, group string) {
	t.Helper()
	waitFor(t, 2*time.Second, "event group to register", func() bool {
		return eventGroupRegistered(b, topic, group)
	})
}

// eventGroupStored is the number of events the group holds in any state.
func eventGroupStored(b *Broker, topic queue.EventTopic, group string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.eventQueueLocked(topic, group)
	if q == nil {
		return 0
	}
	return q.stored()
}

func notifySubscriberCount(b *Broker, topic queue.NotificationTopic) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	nt := b.notifies[topic]
	if nt == nil {
		return 0
	}
	return len(nt.subs)
}

func waitForNotifySubscribers(t *testing.T, b *Broker, topic queue.NotificationTopic, count int) {
	t.Helper()
	waitFor(t, 2*time.Second, "notification subscribers to register", func() bool {
		return notifySubscriberCount(b, topic) == count
	})
}

func topicStatsFor(t *testing.T, stats queue.BrokerStats, topic string) queue.TopicStats {
	t.Helper()
	for _, item := range stats.Topics {
		if item.Topic == topic {
			return item
		}
	}
	t.Fatalf("topic %q not present in stats %+v", topic, stats.Topics)
	return queue.TopicStats{}
}

func analysisStats(t *testing.T, b *Broker) queue.TopicStats {
	t.Helper()
	stats, err := b.Stats(context.Background())
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	return topicStatsFor(t, stats, string(queue.TopicAnalysis))
}
