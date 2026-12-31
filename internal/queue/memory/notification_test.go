package memory

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

func TestNotifyFanOutAndNoSubscriberDrop(t *testing.T) {
	b := openTestBroker(t, Options{})
	trafficA := make(chan queue.Notification, 4)
	trafficB := make(chan queue.Notification, 4)
	events := make(chan queue.Notification, 4)
	runNotifySubscriber(t, b, queue.NotificationTraffic, func(_ context.Context, n queue.Notification) { trafficA <- n })
	runNotifySubscriber(t, b, queue.NotificationTraffic, func(_ context.Context, n queue.Notification) { trafficB <- n })
	runNotifySubscriber(t, b, queue.NotificationEvents, func(_ context.Context, n queue.Notification) { events <- n })
	waitForNotifySubscribers(t, b, queue.NotificationTraffic, 2)
	waitForNotifySubscribers(t, b, queue.NotificationEvents, 1)

	mustNotify(t, b, queue.NotificationTraffic, `{"seq":1}`)
	for name, ch := range map[string]chan queue.Notification{"traffic-a": trafficA, "traffic-b": trafficB} {
		got := awaitValue(t, ch, 2*time.Second, "notification subscriber "+name)
		if got.Topic != queue.NotificationTraffic || string(got.Payload) != `{"seq":1}` {
			t.Fatalf("%s received %+v, want traffic with payload", name, got)
		}
	}
	assertNoValue(t, events, 80*time.Millisecond, "notification on an unrelated topic")

	// Notifying a topic with no subscriber is a silent drop, not an error.
	if err := b.Notify(context.Background(), queue.Notification{
		Topic:   queue.NotificationSystem,
		Payload: []byte(`{"seq":2}`),
	}); err != nil {
		t.Fatalf("Notify with no subscriber: %v", err)
	}

	// A subscriber that connects later never sees notifications published
	// before it subscribed.
	late := make(chan queue.Notification, 1)
	runNotifySubscriber(t, b, queue.NotificationSystem, func(_ context.Context, n queue.Notification) { late <- n })
	waitForNotifySubscribers(t, b, queue.NotificationSystem, 1)
	assertNoValue(t, late, 80*time.Millisecond, "notification replayed to a late subscriber")

	mustNotify(t, b, queue.NotificationSystem, `{"seq":3}`)
	got := awaitValue(t, late, 2*time.Second, "late subscriber notification")
	if got.Topic != queue.NotificationSystem || string(got.Payload) != `{"seq":3}` {
		t.Fatalf("late subscriber received %+v", got)
	}
}

func TestNotifySlowSubscriberDropsInsteadOfBlocking(t *testing.T) {
	b := openTestBroker(t, Options{NotifyBuffer: 1})
	entered := make(chan struct{})
	gate := make(chan struct{})
	received := make(chan queue.Notification, 8)
	var first sync.Once
	handle := runNotifySubscriber(t, b, queue.NotificationTraffic, func(_ context.Context, n queue.Notification) {
		first.Do(func() {
			close(entered)
			<-gate
		})
		received <- n
	})
	waitForNotifySubscribers(t, b, queue.NotificationTraffic, 1)

	mustNotify(t, b, queue.NotificationTraffic, `{"seq":1}`)
	awaitValue(t, entered, 2*time.Second, "slow notification handler to block")

	// With the handler blocked and a buffer of one, seq 2 fills the buffer and
	// seq 3 and seq 4 are dropped. None of the Notify calls may block.
	start := time.Now()
	for _, payload := range []string{`{"seq":2}`, `{"seq":3}`, `{"seq":4}`} {
		mustNotify(t, b, queue.NotificationTraffic, payload)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Notify blocked on a slow subscriber for %s", elapsed)
	}

	close(gate)
	firstNotification := awaitValue(t, received, 2*time.Second, "first notification")
	secondNotification := awaitValue(t, received, 2*time.Second, "buffered notification")
	if string(firstNotification.Payload) != `{"seq":1}` || string(secondNotification.Payload) != `{"seq":2}` {
		t.Fatalf("slow subscriber received %q then %q, want seq 1 then seq 2",
			firstNotification.Payload, secondNotification.Payload)
	}
	assertNoValue(t, received, 100*time.Millisecond, "notification that should have been dropped")

	// The subscriber remains usable after recovering; a new notification is
	// delivered once the handler is free.
	mustNotify(t, b, queue.NotificationTraffic, `{"seq":5}`)
	resumed := awaitValue(t, received, 2*time.Second, "notification after recovery")
	if string(resumed.Payload) != `{"seq":5}` {
		t.Fatalf("notification after recovery = %q, want seq 5", resumed.Payload)
	}
	handle.cancel()
	handle.await(t, "notification subscriber")
}

func TestNotifySubscribeExitsOnContextCancelAndClose(t *testing.T) {
	b, err := Open(Options{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	noop := func(context.Context, queue.Notification) {}

	// A context that is already cancelled returns nil promptly.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.SubscribeNotify(canceledCtx, queue.NotificationTraffic, noop); err != nil {
		t.Fatalf("SubscribeNotify with cancelled context: %v", err)
	}
	waitFor(t, 2*time.Second, "cancelled subscription to unregister", func() bool {
		return notifySubscriberCount(b, queue.NotificationTraffic) == 0
	})

	// Cancelling the context ends the subscriber and unregisters it.
	ctxHandle := runNotifySubscriber(t, b, queue.NotificationTraffic, noop)
	waitForNotifySubscribers(t, b, queue.NotificationTraffic, 1)
	ctxHandle.cancel()
	ctxHandle.await(t, "context-canceled notification subscriber")
	waitFor(t, 2*time.Second, "context-canceled subscriber to unregister", func() bool {
		return notifySubscriberCount(b, queue.NotificationTraffic) == 0
	})
	// No subscriber remains: a notification is dropped without panicking.
	mustNotify(t, b, queue.NotificationTraffic, `{"seq":1}`)

	// Close ends a blocking subscriber as well.
	closeHandle := runNotifySubscriber(t, b, queue.NotificationEvents, noop)
	waitForNotifySubscribers(t, b, queue.NotificationEvents, 1)
	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closeHandle.await(t, "Close-unblocked notification subscriber")
	waitFor(t, 2*time.Second, "closed subscriber to unregister", func() bool {
		return notifySubscriberCount(b, queue.NotificationEvents) == 0
	})

	if err := b.Notify(context.Background(), queue.Notification{Topic: queue.NotificationTraffic}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Notify after Close error = %v, want ErrClosed", err)
	}
	if err := b.SubscribeNotify(context.Background(), queue.NotificationTraffic, noop); !errors.Is(err, ErrClosed) {
		t.Fatalf("SubscribeNotify after Close error = %v, want ErrClosed", err)
	}
}

func TestNotifyHandlerPanicDoesNotStopSubscription(t *testing.T) {
	b := openTestBroker(t, Options{})
	var calls atomic.Int32
	received := make(chan string, 4)
	handle := runNotifySubscriber(t, b, queue.NotificationTraffic, func(_ context.Context, n queue.Notification) {
		if calls.Add(1) == 1 {
			panic("subscriber exploded")
		}
		received <- string(n.Payload)
	})
	waitForNotifySubscribers(t, b, queue.NotificationTraffic, 1)

	mustNotify(t, b, queue.NotificationTraffic, `{"seq":1}`)
	mustNotify(t, b, queue.NotificationTraffic, `{"seq":2}`)
	if got := awaitValue(t, received, 2*time.Second, "notification after recovered panic"); got != `{"seq":2}` {
		t.Fatalf("received %q, want seq 2", got)
	}

	// The subscription is still alive after the recovered panic.
	mustNotify(t, b, queue.NotificationTraffic, `{"seq":3}`)
	if got := awaitValue(t, received, 2*time.Second, "later notification"); got != `{"seq":3}` {
		t.Fatalf("received %q, want seq 3", got)
	}
	handle.cancel()
	handle.await(t, "notification subscriber")
}

func TestNotifyValidation(t *testing.T) {
	b := openTestBroker(t, Options{})

	if err := b.SubscribeNotify(context.Background(), queue.NotificationTraffic, nil); err == nil {
		t.Fatal("SubscribeNotify with nil handler succeeded, want error")
	}
	if err := b.Notify(context.Background(), queue.Notification{}); !errors.Is(err, ErrInvalidTopic) {
		t.Fatalf("Notify with empty topic error = %v, want ErrInvalidTopic", err)
	}
	// Empty payload is allowed.
	if err := b.Notify(context.Background(), queue.Notification{Topic: queue.NotificationTraffic}); err != nil {
		t.Fatalf("Notify with empty payload: %v", err)
	}
}
