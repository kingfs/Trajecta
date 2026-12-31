package memory

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

func TestOpenAndCloseLifecycle(t *testing.T) {
	b := openTestBroker(t, Options{})

	stats, err := b.Stats(context.Background())
	if err != nil {
		t.Fatalf("Stats() on open broker: %v", err)
	}
	if !stats.Connected {
		t.Fatal("open broker reported Connected = false")
	}
	if len(stats.Topics) != 1+len(knownEventTopics) {
		t.Fatalf("Stats().Topics = %d, want %d (analysis + event topics)", len(stats.Topics), 1+len(knownEventTopics))
	}
	analysis := topicStatsFor(t, stats, string(queue.TopicAnalysis))
	if analysis.Stream == "" || analysis.Subject == "" {
		t.Fatalf("empty analysis stats missing labels: %+v", analysis)
	}
	if analysis.Messages != 0 || analysis.Bytes != 0 || analysis.Consumers != 0 ||
		analysis.Pending != 0 || analysis.AckPending != 0 || analysis.Redelivered != 0 ||
		analysis.Consumer != "" || analysis.Error != "" {
		t.Fatalf("empty analysis stats = %+v, want zero values", analysis)
	}

	// Close is idempotent.
	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	stats, err = b.Stats(context.Background())
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("Stats() after Close error = %v, want ErrClosed", err)
	}
	if stats.Connected {
		t.Fatal("closed broker reported Connected = true")
	}
	if len(stats.Topics) != 1+len(knownEventTopics) {
		t.Fatalf("closed Stats().Topics = %d, want %d", len(stats.Topics), 1+len(knownEventTopics))
	}
	for _, item := range stats.Topics {
		if item.Stream == "" || item.Subject == "" || item.Error == "" {
			t.Fatalf("closed topic stats = %+v, want stream, subject and error", item)
		}
	}

	noopTask := func(context.Context, queue.Message) error { return nil }
	noopEvent := func(context.Context, queue.Event) error { return nil }
	noopNotify := func(context.Context, queue.Notification) {}
	cases := []struct {
		name string
		err  error
	}{
		{"Publish", b.Publish(context.Background(), queue.TopicAnalysis, queue.Message{Kind: "x"})},
		{"PublishEvent", b.PublishEvent(context.Background(), queue.EventCassetteRecordedFresh, queue.Event{Kind: "x"})},
		{"Notify", b.Notify(context.Background(), queue.Notification{Topic: queue.NotificationTraffic})},
		{"Consume", b.Consume(context.Background(), queue.TopicAnalysis, queue.ConsumeOptions{Durable: "w"}, noopTask)},
		{"SubscribeEvent", b.SubscribeEvent(context.Background(), queue.EventCassetteRecordedFresh, queue.EventConsumeOptions{Group: "g"}, noopEvent)},
		{"SubscribeNotify", b.SubscribeNotify(context.Background(), queue.NotificationTraffic, noopNotify)},
	}
	for _, tc := range cases {
		if !errors.Is(tc.err, ErrClosed) {
			t.Errorf("%s on closed broker error = %v, want ErrClosed", tc.name, tc.err)
		}
	}
}

func TestNewUsesDefaultOptions(t *testing.T) {
	b := New()
	if b == nil {
		t.Fatal("New() returned nil")
	}
	if b.maxPending != defaultMaxPending || b.retryDelay != defaultRetryDelay || b.notifyBuffer != defaultNotifyBuffer {
		t.Fatalf("New() defaults = maxPending %d, retryDelay %s, notifyBuffer %d", b.maxPending, b.retryDelay, b.notifyBuffer)
	}
	if b.logger == nil {
		t.Fatal("New() left logger nil")
	}
	if err := b.Publish(context.Background(), queue.TopicAnalysis, queue.Message{Kind: "x"}); err != nil {
		t.Fatalf("Publish on New(): %v", err)
	}
	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("Close on New(): %v", err)
	}
	if _, err := b.Stats(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Stats() after Close = %v, want ErrClosed", err)
	}
}

func TestTopicValidation(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()
	taskHandler := func(context.Context, queue.Message) error { return nil }
	eventHandler := func(context.Context, queue.Event) error { return nil }
	notifyHandler := func(context.Context, queue.Notification) {}

	invalid := []string{
		"",
		" ",
		"bad topic",
		"bad*",
		"bad>",
		"bad/topic",
		"bad\\topic",
		"a..b",
		".leading",
		"trailing.",
		strings.Repeat("a", maxTopicLength+1),
	}
	for _, raw := range invalid {
		if err := b.Publish(ctx, queue.Topic(raw), queue.Message{Kind: "task"}); !errors.Is(err, ErrInvalidTopic) {
			t.Errorf("Publish(%q) error = %v, want ErrInvalidTopic", raw, err)
		}
		if err := b.Consume(ctx, queue.Topic(raw), queue.ConsumeOptions{Durable: "w"}, taskHandler); !errors.Is(err, ErrInvalidTopic) {
			t.Errorf("Consume(%q) error = %v, want ErrInvalidTopic", raw, err)
		}
		if err := b.PublishEvent(ctx, queue.EventTopic(raw), queue.Event{Kind: "event"}); !errors.Is(err, ErrInvalidTopic) {
			t.Errorf("PublishEvent(%q) error = %v, want ErrInvalidTopic", raw, err)
		}
		if err := b.SubscribeEvent(ctx, queue.EventTopic(raw), queue.EventConsumeOptions{Group: "g"}, eventHandler); !errors.Is(err, ErrInvalidTopic) {
			t.Errorf("SubscribeEvent(%q) error = %v, want ErrInvalidTopic", raw, err)
		}
		if err := b.Notify(ctx, queue.Notification{Topic: queue.NotificationTopic(raw)}); !errors.Is(err, ErrInvalidTopic) {
			t.Errorf("Notify(%q) error = %v, want ErrInvalidTopic", raw, err)
		}
		if err := b.SubscribeNotify(ctx, queue.NotificationTopic(raw), notifyHandler); !errors.Is(err, ErrInvalidTopic) {
			t.Errorf("SubscribeNotify(%q) error = %v, want ErrInvalidTopic", raw, err)
		}
	}

	valid := []string{"analysis", "a", "custom.topic_v1", "a-b.c_d", strings.Repeat("a", maxTopicLength)}
	for _, raw := range valid {
		if err := b.Publish(ctx, queue.Topic(raw), queue.Message{Kind: "task"}); err != nil {
			t.Errorf("Publish(%q) error = %v, want nil", raw, err)
		}
		if err := b.PublishEvent(ctx, queue.EventTopic(raw), queue.Event{Kind: "event"}); err != nil {
			t.Errorf("PublishEvent(%q) error = %v, want nil", raw, err)
		}
		if err := b.Notify(ctx, queue.Notification{Topic: queue.NotificationTopic(raw)}); err != nil {
			t.Errorf("Notify(%q) error = %v, want nil", raw, err)
		}
	}
}

func TestTopicTypesAreIsolated(t *testing.T) {
	b := openTestBroker(t, Options{})
	shared := "shared.topic"
	taskTopic := queue.Topic(shared)
	eventTopic := queue.EventTopic(shared)

	taskCh := make(chan queue.Message, 1)
	eventCh := make(chan queue.Event, 1)
	runTaskConsumer(t, b, taskTopic, queue.ConsumeOptions{Durable: "iso-workers"}, func(_ context.Context, msg queue.Message) error {
		taskCh <- msg
		return nil
	})
	runEventSubscriber(t, b, eventTopic, queue.EventConsumeOptions{Group: "iso-group"}, func(_ context.Context, event queue.Event) error {
		eventCh <- event
		return nil
	})
	waitForTaskConsumers(t, b, taskTopic, 1)
	waitForEventGroup(t, b, eventTopic, "iso-group")

	mustPublish(t, b, taskTopic, queue.Message{ID: "task-1", Kind: "task"})
	mustPublishEvent(t, b, eventTopic, queue.Event{ID: "event-1", Kind: "event"})

	task := awaitValue(t, taskCh, 2*time.Second, "task message on shared topic name")
	if task.ID != "task-1" || task.Kind != "task" {
		t.Fatalf("task consumer got %+v, want task-1/task", task)
	}
	event := awaitValue(t, eventCh, 2*time.Second, "event on shared topic name")
	if event.ID != "event-1" || event.Kind != "event" {
		t.Fatalf("event subscriber got %+v, want event-1/event", event)
	}
	// Neither consumer may observe the other kind's envelope.
	assertNoValue(t, taskCh, 80*time.Millisecond, "second task message")
	assertNoValue(t, eventCh, 80*time.Millisecond, "second event")
}

func TestCloseUnblocksBlockedConsumers(t *testing.T) {
	b, err := Open(Options{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	taskHandle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "blocked-task",
		FetchTimeout: 30 * time.Second,
	}, func(context.Context, queue.Message) error { return nil })
	eventHandle := runEventSubscriber(t, b, queue.EventCassetteRecordedFresh, queue.EventConsumeOptions{
		Group:        "blocked-event",
		FetchTimeout: 30 * time.Second,
	}, func(context.Context, queue.Event) error { return nil })
	notifyHandle := runNotifySubscriber(t, b, queue.NotificationTraffic, func(context.Context, queue.Notification) {})

	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	waitForEventGroup(t, b, queue.EventCassetteRecordedFresh, "blocked-event")
	waitForNotifySubscribers(t, b, queue.NotificationTraffic, 1)

	closeDone := make(chan error, 1)
	go func() { closeDone <- b.Close(context.Background()) }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return promptly")
	}

	taskHandle.await(t, "task consumer")
	eventHandle.await(t, "event subscriber")
	notifyHandle.await(t, "notification subscriber")

	// A second Close after consumers exited must still be safe.
	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestCloseWhileHandlerRunning(t *testing.T) {
	b := openTestBroker(t, Options{})
	started := make(chan struct{})
	returned := make(chan error, 1)
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "inflight"}, func(ctx context.Context, _ queue.Message) error {
		close(started)
		<-ctx.Done()
		err := ctx.Err()
		returned <- err
		return err
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "inflight-1", Kind: "reanalyze"})
	awaitValue(t, started, 2*time.Second, "handler to start")

	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("handler context error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler was not unblocked by Close")
	}
	handle.await(t, "task consumer")
}

func TestConcurrentClosePublishAndConsume(t *testing.T) {
	b, err := Open(Options{Logger: discardLogger(), MaxPending: 32})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	taskHandle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "race-workers"}, func(context.Context, queue.Message) error {
		return nil
	})
	eventHandle := runEventSubscriber(t, b, queue.EventCassetteRecordedFresh, queue.EventConsumeOptions{Group: "race-group"}, func(context.Context, queue.Event) error {
		return nil
	})
	notifyHandle := runNotifySubscriber(t, b, queue.NotificationTraffic, func(context.Context, queue.Notification) {})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	waitForEventGroup(t, b, queue.EventCassetteRecordedFresh, "race-group")
	waitForNotifySubscribers(t, b, queue.NotificationTraffic, 1)

	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 60; j++ {
				switch worker % 4 {
				case 0:
					err := b.Publish(ctx, queue.TopicAnalysis, queue.Message{Kind: "task"})
					if err != nil && !errors.Is(err, ErrClosed) && !errors.Is(err, ErrQueueFull) {
						t.Errorf("Publish during Close: %v", err)
					}
				case 1:
					err := b.PublishEvent(ctx, queue.EventCassetteRecordedFresh, queue.Event{Kind: "event"})
					if err != nil && !errors.Is(err, ErrClosed) {
						t.Errorf("PublishEvent during Close: %v", err)
					}
				case 2:
					err := b.Notify(ctx, queue.Notification{Topic: queue.NotificationTraffic})
					if err != nil && !errors.Is(err, ErrClosed) {
						t.Errorf("Notify during Close: %v", err)
					}
				case 3:
					if j == 0 {
						if err := b.Close(ctx); err != nil {
							t.Errorf("Close during publish: %v", err)
						}
						continue
					}
					err := b.Publish(ctx, queue.Topic("dynamic.topic"), queue.Message{Kind: "task"})
					if err != nil && !errors.Is(err, ErrClosed) && !errors.Is(err, ErrQueueFull) {
						t.Errorf("dynamic Publish during Close: %v", err)
					}
				}
			}
		}(i)
	}
	wg.Wait()

	var closeWG sync.WaitGroup
	for i := 0; i < 4; i++ {
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			if err := b.Close(context.Background()); err != nil {
				t.Errorf("concurrent Close: %v", err)
			}
		}()
	}
	closeWG.Wait()

	taskHandle.await(t, "task consumer")
	eventHandle.await(t, "event subscriber")
	notifyHandle.await(t, "notification subscriber")
}
