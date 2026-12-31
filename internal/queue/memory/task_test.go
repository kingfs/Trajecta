package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

func TestTaskPublishBeforeConsumeRetained(t *testing.T) {
	b := openTestBroker(t, Options{})
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{
		ID:      "m-1",
		Kind:    "reanalyze",
		TraceID: "trace-1",
		Payload: []byte(`{"n":1}`),
	})
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-2", Kind: "reanalyze"})

	stats := analysisStats(t, b)
	if stats.Messages != 2 || stats.Bytes == 0 {
		t.Fatalf("pending stats = %+v, want two stored messages with bytes", stats)
	}
	if stats.Consumers != 0 || stats.Pending != 0 || stats.AckPending != 0 {
		t.Fatalf("pending stats before consumer = %+v, want no consumer counters", stats)
	}

	received := make(chan queue.Message, 2)
	var attempts atomic.Int32
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "workers"}, func(_ context.Context, msg queue.Message) error {
		attempts.Add(1)
		received <- msg
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)

	first := awaitValue(t, received, 2*time.Second, "first task")
	second := awaitValue(t, received, 2*time.Second, "second task")
	if first.ID != "m-1" || second.ID != "m-2" {
		t.Fatalf("delivery order = [%q, %q], want [m-1, m-2]", first.ID, second.ID)
	}
	if first.TraceID != "trace-1" || string(first.Payload) != `{"n":1}` {
		t.Fatalf("first message envelope = %+v, want payload and trace preserved", first)
	}
	waitFor(t, 2*time.Second, "tasks to be acknowledged", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	if attempts.Load() != 2 {
		t.Fatalf("handler attempts = %d, want 2", attempts.Load())
	}

	handle.cancel()
	handle.await(t, "task consumer")
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 0)
}

func TestTaskRetryAfterDelay(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 20 * time.Millisecond})
	attempts := make(chan time.Time, 4)
	var count atomic.Int32
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "retry-after"}, func(_ context.Context, _ queue.Message) error {
		attempts <- time.Now()
		if count.Add(1) == 1 {
			return queue.RetryAfter(errors.New("temporary failure"), 100*time.Millisecond)
		}
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})

	first := awaitValue(t, attempts, 2*time.Second, "first attempt")
	assertNoValue(t, attempts, 35*time.Millisecond, "early redelivery before RetryAfter delay")
	second := awaitValue(t, attempts, 2*time.Second, "retried attempt")
	if elapsed := second.Sub(first); elapsed < 70*time.Millisecond {
		t.Fatalf("RetryAfter redelivery after %s, want at least ~100ms", elapsed)
	}
	if got := count.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	waitFor(t, 2*time.Second, "message to be acknowledged after retry", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskTerminalDropsWithoutRetry(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 10 * time.Millisecond})
	var attempts atomic.Int32
	processed := make(chan string, 2)
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "terminal"}, func(_ context.Context, msg queue.Message) error {
		if attempts.Add(1) == 1 {
			processed <- "terminal:" + msg.ID
			return queue.Terminal(errors.New("poison message"))
		}
		processed <- "ok:" + msg.ID
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	if got := awaitValue(t, processed, 2*time.Second, "terminal attempt"); got != "terminal:m-1" {
		t.Fatalf("processed = %q", got)
	}
	waitFor(t, 2*time.Second, "terminal message to be dropped", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	time.Sleep(80 * time.Millisecond)
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts after Terminal = %d, want 1", got)
	}

	// The queue is not poisoned: the next message is delivered normally.
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-2", Kind: "reanalyze"})
	if got := awaitValue(t, processed, 2*time.Second, "next message after terminal drop"); got != "ok:m-2" {
		t.Fatalf("processed = %q", got)
	}
	waitFor(t, 2*time.Second, "next message to be acknowledged", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskPlainErrorRetriesAfterShortDelay(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 30 * time.Millisecond})
	times := make(chan time.Time, 3)
	var attempts atomic.Int32
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "plain-error"}, func(_ context.Context, _ queue.Message) error {
		times <- time.Now()
		if attempts.Add(1) == 1 {
			return errors.New("transient failure")
		}
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})

	first := awaitValue(t, times, 2*time.Second, "first attempt")
	second := awaitValue(t, times, 2*time.Second, "plain-error retry")
	if elapsed := second.Sub(first); elapsed < 20*time.Millisecond {
		t.Fatalf("plain error redelivery after %s, want at least ~30ms", elapsed)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	waitFor(t, 2*time.Second, "message to be acknowledged after retry", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskPanicRetriesAndKeepsConsumerAlive(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 20 * time.Millisecond})
	recovered := make(chan string, 3)
	var attempts atomic.Int32
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "panic"}, func(_ context.Context, msg queue.Message) error {
		if attempts.Add(1) == 1 {
			panic("handler exploded")
		}
		recovered <- msg.ID
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	if got := awaitValue(t, recovered, 2*time.Second, "retry after panic"); got != "m-1" {
		t.Fatalf("recovered with %q, want m-1", got)
	}
	waitFor(t, 2*time.Second, "message to be acknowledged after panic", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}

	// The consumer keeps running after a recovered panic.
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-2", Kind: "reanalyze"})
	if got := awaitValue(t, recovered, 2*time.Second, "next message after panic"); got != "m-2" {
		t.Fatalf("recovered with %q, want m-2", got)
	}
	waitFor(t, 2*time.Second, "second message to be acknowledged", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskCanceledErrorRequeuesImmediately(t *testing.T) {
	// A large plain retry delay proves the handler-returned context.Canceled
	// follows the immediate redelivery path instead of the plain-error delay.
	b := openTestBroker(t, Options{RetryDelay: 2 * time.Second})
	var attempts atomic.Int32
	redelivered := make(chan struct{})
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "canceled-error"}, func(_ context.Context, _ queue.Message) error {
		if attempts.Add(1) == 1 {
			return context.Canceled
		}
		close(redelivered)
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	select {
	case <-redelivered:
	case <-time.After(1 * time.Second):
		t.Fatal("context.Canceled was not requeued promptly")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	waitFor(t, 2*time.Second, "message to be acknowledged", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskMaxDeliverDropsPerMessage(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 5 * time.Millisecond})
	var attempts atomic.Int32
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:    "max-deliver",
		MaxDeliver: 3,
	}, func(_ context.Context, _ queue.Message) error {
		attempts.Add(1)
		return errors.New("always fails")
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	waitFor(t, 2*time.Second, "three delivery attempts", func() bool {
		return attempts.Load() == 3
	})
	waitFor(t, 2*time.Second, "message dropped after MaxDeliver", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	time.Sleep(80 * time.Millisecond)
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts after MaxDeliver = %d, want 3", got)
	}

	// The limit is per message: a new message gets its own three attempts.
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-2", Kind: "reanalyze"})
	waitFor(t, 2*time.Second, "second message to hit MaxDeliver", func() bool {
		return attempts.Load() == 6
	})
	waitFor(t, 2*time.Second, "second message dropped", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	time.Sleep(50 * time.Millisecond)
	if got := attempts.Load(); got != 6 {
		t.Fatalf("attempts after second MaxDeliver = %d, want 6", got)
	}
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskContextCancelDoesNotAck(t *testing.T) {
	b := openTestBroker(t, Options{})
	started := make(chan struct{})
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "worker"}, func(ctx context.Context, _ queue.Message) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	awaitValue(t, started, 2*time.Second, "handler to start")

	stats := analysisStats(t, b)
	if stats.AckPending != 1 || stats.Messages != 1 {
		t.Fatalf("stats while handler is in flight = %+v, want one ack-pending message", stats)
	}

	handle.cancel()
	handle.await(t, "task consumer")
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 0)

	stats = analysisStats(t, b)
	if stats.Messages != 1 || stats.AckPending != 0 {
		t.Fatalf("stats after interrupted handler = %+v, want the message still pending, not acked", stats)
	}

	received := make(chan queue.Message, 1)
	next := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "worker"}, func(_ context.Context, msg queue.Message) error {
		received <- msg
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	redelivered := awaitValue(t, received, 2*time.Second, "message redelivered after interrupted handler")
	if redelivered.ID != "m-1" {
		t.Fatalf("redelivered message = %+v, want m-1", redelivered)
	}
	waitFor(t, 2*time.Second, "redelivered message to be acknowledged", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	next.cancel()
	next.await(t, "second task consumer")
}

func TestTaskCancelledConsumerDoesNotConsume(t *testing.T) {
	b := openTestBroker(t, Options{})
	var calls atomic.Int32
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "worker"}, func(_ context.Context, _ queue.Message) error {
		calls.Add(1)
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	handle.cancel()
	handle.await(t, "task consumer")

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	time.Sleep(80 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("cancelled consumer handled %d messages, want 0", got)
	}
	stats := analysisStats(t, b)
	if stats.Messages != 1 || stats.Consumers != 0 {
		t.Fatalf("stats after publishing with no consumer = %+v, want one stored message", stats)
	}

	// A context that is already cancelled at entry is a normal shutdown and
	// must not consume the pending message.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.Consume(canceledCtx, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "worker"}, func(_ context.Context, _ queue.Message) error {
		calls.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("Consume with cancelled context: %v", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("caller-cancelled Consume handled %d messages, want 0", got)
	}
	if stats := analysisStats(t, b); stats.Messages != 1 {
		t.Fatalf("stats after cancelled Consume = %+v, want message still stored", stats)
	}

	received := make(chan queue.Message, 1)
	next := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "worker"}, func(_ context.Context, msg queue.Message) error {
		received <- msg
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	if msg := awaitValue(t, received, 2*time.Second, "pending message"); msg.ID != "m-1" {
		t.Fatalf("received %+v, want m-1", msg)
	}
	next.cancel()
	next.await(t, "task consumer")
}

func TestTaskBatchPolicyPause(t *testing.T) {
	b := openTestBroker(t, Options{})
	var paused atomic.Bool
	paused.Store(true)
	var calls atomic.Int32
	resumed := make(chan struct{}, 1)
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "paused",
		FetchTimeout: 30 * time.Millisecond,
		BatchPolicy: func() (int, time.Duration) {
			if paused.Load() {
				return 0, 15 * time.Millisecond
			}
			return 4, 0
		},
	}, func(_ context.Context, _ queue.Message) error {
		calls.Add(1)
		resumed <- struct{}{}
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})

	// The lane is paused: the message must stay queued even though a consumer
	// is attached and the batch policy is re-read periodically.
	time.Sleep(120 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("handler ran %d times while the batch policy was paused", got)
	}

	paused.Store(false)
	awaitValue(t, resumed, 2*time.Second, "consumer to resume after unpause")
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls after unpause = %d, want 1", got)
	}
	waitFor(t, 2*time.Second, "message to be acknowledged after unpause", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskBatchPolicyInterval(t *testing.T) {
	b := openTestBroker(t, Options{})
	const interval = 60 * time.Millisecond
	stamps := make(chan time.Time, 3)
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable: "interval",
		BatchPolicy: func() (int, time.Duration) {
			return 1, interval
		},
	}, func(_ context.Context, _ queue.Message) error {
		stamps <- time.Now()
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	for i := 0; i < 3; i++ {
		mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: fmt.Sprintf("m-%d", i), Kind: "reanalyze"})
	}
	first := awaitValue(t, stamps, 2*time.Second, "first batch")
	second := awaitValue(t, stamps, 2*time.Second, "second batch")
	third := awaitValue(t, stamps, 2*time.Second, "third batch")
	for i, gap := range []time.Duration{second.Sub(first), third.Sub(second)} {
		if gap < 40*time.Millisecond {
			t.Fatalf("gap %d between batches = %s, want at least ~%s", i+1, gap, interval)
		}
	}
	waitFor(t, 2*time.Second, "all messages to be acknowledged", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "task consumer")
}

func TestTaskConcurrentConsumersCompete(t *testing.T) {
	b := openTestBroker(t, Options{})
	const total = 30
	for i := 0; i < total; i++ {
		mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: fmt.Sprintf("m-%02d", i), Kind: "reanalyze"})
	}

	var mu sync.Mutex
	seen := make(map[string]int)
	var calls atomic.Int32
	handler := func(_ context.Context, msg queue.Message) error {
		calls.Add(1)
		mu.Lock()
		seen[msg.ID]++
		mu.Unlock()
		time.Sleep(time.Millisecond)
		return nil
	}
	handles := make([]*exitHandle, 3)
	for i := range handles {
		handles[i] = runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "workers"}, handler)
	}
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)

	waitFor(t, 5*time.Second, "all tasks handled and acknowledged", func() bool {
		return calls.Load() >= total && analysisStats(t, b).Messages == 0
	})
	if got := calls.Load(); got != total {
		t.Fatalf("total handler calls = %d, want %d (no duplicates)", got, total)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != total {
		t.Fatalf("distinct messages = %d, want %d", len(seen), total)
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("message %s handled %d times, want exactly once", id, count)
		}
	}
	for _, handle := range handles {
		handle.cancel()
		handle.await(t, "competing task consumer")
	}
}

func TestTaskDurableRules(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()
	noop := func(context.Context, queue.Message) error { return nil }

	if err := b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{}, noop); err == nil {
		t.Fatal("Consume without Durable succeeded, want error")
	}
	if err := b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "   "}, noop); err == nil {
		t.Fatal("Consume with blank Durable succeeded, want error")
	}
	if err := b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "alpha"}, nil); err == nil {
		t.Fatal("Consume with nil handler succeeded, want error")
	}

	alpha := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "alpha"}, noop)
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)

	// A second worker on the same topic must use the same durable.
	if err := b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "beta"}, noop); err == nil || !strings.Contains(err.Error(), "durable") {
		t.Fatalf("Consume with a different durable error = %v, want durable mismatch", err)
	}
	alpha2 := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "alpha"}, noop)
	waitFor(t, 2*time.Second, "two workers on one durable", func() bool {
		return taskWorkerCount(b, queue.TopicAnalysis) == 2
	})
	if got := analysisStats(t, b).Consumers; got != 1 {
		t.Fatalf("Stats().Consumers with two workers on one durable = %d, want 1", got)
	}

	alpha.cancel()
	alpha.await(t, "first alpha worker")
	alpha2.cancel()
	alpha2.await(t, "second alpha worker")
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 0)

	// The durable remains reserved on the topic even after its workers leave.
	if err := b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "beta"}, noop); err == nil {
		t.Fatal("Consume with a different durable after workers exited succeeded, want error")
	}
	alpha = runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "alpha"}, noop)
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	alpha.cancel()
	alpha.await(t, "restarted alpha worker")
}

func TestTaskQueueFullBoundsPending(t *testing.T) {
	b := openTestBroker(t, Options{MaxPending: 2})
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-2", Kind: "reanalyze"})
	if err := b.Publish(context.Background(), queue.TopicAnalysis, queue.Message{ID: "m-3", Kind: "reanalyze"}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("Publish over MaxPending error = %v, want ErrQueueFull", err)
	}
	if stats := analysisStats(t, b); stats.Messages != 2 {
		t.Fatalf("stats after rejected publish = %+v, want 2 messages", stats)
	}

	release := make(chan struct{})
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "bounded"}, func(ctx context.Context, msg queue.Message) error {
		if msg.ID == "m-2" {
			// Hold the second message so exactly one of the two stored
			// messages is acknowledged, freeing one slot.
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	waitFor(t, 2*time.Second, "one message acknowledged, one still stored", func() bool {
		return analysisStats(t, b).Messages == 1
	})
	if err := b.Publish(context.Background(), queue.TopicAnalysis, queue.Message{ID: "m-3", Kind: "reanalyze"}); err != nil {
		t.Fatalf("Publish after ack freed room: %v", err)
	}
	close(release)
	waitFor(t, 2*time.Second, "remaining messages acknowledged", func() bool {
		return analysisStats(t, b).Messages == 0
	})
	handle.cancel()
	handle.await(t, "bounded task consumer")
}
