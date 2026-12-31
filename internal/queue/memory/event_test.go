package memory

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

type deliveredEvent struct {
	group string
	event queue.Event
}

func TestEventFanOutToGroupsAndNoSubscriberDrop(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedFresh
	received := make(chan deliveredEvent, 32)
	handlerFor := func(group string) queue.EventHandler {
		return func(_ context.Context, event queue.Event) error {
			received <- deliveredEvent{group: group, event: event}
			return nil
		}
	}
	runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "group-a"}, handlerFor("group-a"))
	runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "group-b"}, handlerFor("group-b"))
	waitForEventGroup(t, b, topic, "group-a")
	waitForEventGroup(t, b, topic, "group-b")

	for i := 1; i <= 3; i++ {
		mustPublishEvent(t, b, topic, queue.Event{
			ID:      fmt.Sprintf("e-%d", i),
			Kind:    "cassette.recorded",
			Payload: []byte(fmt.Sprintf(`{"n":%d}`, i)),
		})
	}

	byGroup := make(map[string][]string)
	for i := 0; i < 6; i++ {
		got := awaitValue(t, received, 2*time.Second, "event fan-out delivery")
		byGroup[got.group] = append(byGroup[got.group], got.event.ID)
		if got.event.Kind != "cassette.recorded" {
			t.Fatalf("event kind = %q, want cassette.recorded", got.event.Kind)
		}
	}
	want := []string{"e-1", "e-2", "e-3"}
	for _, group := range []string{"group-a", "group-b"} {
		got := byGroup[group]
		if len(got) != len(want) {
			t.Fatalf("%s received %v, want %v", group, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s received %v, want %v (one copy per group in order)", group, got, want)
			}
		}
	}
	assertNoValue(t, received, 80*time.Millisecond, "extra event delivery")

	// Events published before any group subscribes are dropped (documented
	// non-persistent policy) and are not replayed to a late subscriber.
	otherTopic := queue.EventMaskAudit
	mustPublishEvent(t, b, otherTopic, queue.Event{ID: "dropped", Kind: "mask.audit"})
	runEventSubscriber(t, b, otherTopic, queue.EventConsumeOptions{Group: "late-group"}, handlerFor("late-group"))
	waitForEventGroup(t, b, otherTopic, "late-group")
	assertNoValue(t, received, 80*time.Millisecond, "event published before the group subscribed")

	// A later event reaches the late group normally.
	mustPublishEvent(t, b, otherTopic, queue.Event{ID: "e-4", Kind: "mask.audit"})
	got := awaitValue(t, received, 2*time.Second, "late group event")
	if got.group != "late-group" || got.event.ID != "e-4" {
		t.Fatalf("late group got %+v, want late-group/e-4", got)
	}
}

func TestEventGroupCompetition(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedFresh
	const total = 24
	delivered := make(chan string, total+4)
	handler := func(_ context.Context, event queue.Event) error {
		delivered <- event.ID
		return nil
	}
	handles := make([]*exitHandle, 3)
	for i := range handles {
		handles[i] = runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "workers"}, handler)
	}
	waitForEventGroup(t, b, topic, "workers")

	for i := 0; i < total; i++ {
		mustPublishEvent(t, b, topic, queue.Event{ID: fmt.Sprintf("e-%02d", i), Kind: "cassette.recorded"})
	}
	seen := make(map[string]int, total)
	for i := 0; i < total; i++ {
		id := awaitValue(t, delivered, 5*time.Second, "event handled by competing workers")
		seen[id]++
	}
	if len(seen) != total {
		t.Fatalf("distinct events = %d, want %d", len(seen), total)
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("event %s handled %d times, want exactly once per group", id, count)
		}
	}
	assertNoValue(t, delivered, 80*time.Millisecond, "duplicate event delivery")
	for _, handle := range handles {
		handle.cancel()
		handle.await(t, "competing event subscriber")
	}
}

func TestEventGroupBacklogRetainedAndBounded(t *testing.T) {
	t.Run("group retains events while it has no consumer", func(t *testing.T) {
		b := openTestBroker(t, Options{})
		topic := queue.EventCassetteRecordedBackfill
		first := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "backfill"}, func(_ context.Context, _ queue.Event) error { return nil })
		waitForEventGroup(t, b, topic, "backfill")
		first.cancel()
		first.await(t, "first backfill consumer")

		mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "cassette.recorded"})
		mustPublishEvent(t, b, topic, queue.Event{ID: "e-2", Kind: "cassette.recorded"})
		if got := eventGroupStored(b, topic, "backfill"); got != 2 {
			t.Fatalf("stored events while consumer is away = %d, want 2", got)
		}

		received := make(chan string, 4)
		second := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "backfill"}, func(_ context.Context, event queue.Event) error {
			received <- event.ID
			return nil
		})
		firstEvent := awaitValue(t, received, 2*time.Second, "retained backfill event")
		secondEvent := awaitValue(t, received, 2*time.Second, "second retained backfill event")
		if firstEvent != "e-1" || secondEvent != "e-2" {
			t.Fatalf("retained events = [%q, %q], want [e-1, e-2]", firstEvent, secondEvent)
		}
		waitFor(t, 2*time.Second, "retained events to be acknowledged", func() bool {
			return eventGroupStored(b, topic, "backfill") == 0
		})
		second.cancel()
		second.await(t, "second backfill consumer")
	})

	t.Run("group backlog is bounded and drops the oldest ready event", func(t *testing.T) {
		b := openTestBroker(t, Options{MaxPending: 2})
		topic := queue.EventCassetteRecordedBackfill
		first := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "bounded"}, func(_ context.Context, _ queue.Event) error { return nil })
		waitForEventGroup(t, b, topic, "bounded")
		first.cancel()
		first.await(t, "first bounded consumer")

		for _, id := range []string{"e-1", "e-2", "e-3"} {
			mustPublishEvent(t, b, topic, queue.Event{ID: id, Kind: "cassette.recorded"})
		}
		if got := eventGroupStored(b, topic, "bounded"); got != 2 {
			t.Fatalf("stored events after overflow = %d, want 2", got)
		}

		received := make(chan string, 4)
		second := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "bounded"}, func(_ context.Context, event queue.Event) error {
			received <- event.ID
			return nil
		})
		firstEvent := awaitValue(t, received, 2*time.Second, "bounded event")
		secondEvent := awaitValue(t, received, 2*time.Second, "second bounded event")
		if firstEvent != "e-2" || secondEvent != "e-3" {
			t.Fatalf("events after overflow = [%q, %q], want [e-2, e-3] (oldest dropped)", firstEvent, secondEvent)
		}
		assertNoValue(t, received, 80*time.Millisecond, "fourth event after overflow")
		second.cancel()
		second.await(t, "second bounded consumer")
	})
}

func TestEventRetryAfterIsPerGroup(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 10 * time.Millisecond})
	topic := queue.EventCassetteRecordedFresh
	groupATimes := make(chan time.Time, 4)
	var groupAAttempts atomic.Int32
	groupADone := make(chan struct{}, 1)
	runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "group-a"}, func(_ context.Context, _ queue.Event) error {
		groupATimes <- time.Now()
		if groupAAttempts.Add(1) == 1 {
			return queue.RetryAfter(errors.New("temporary failure"), 100*time.Millisecond)
		}
		groupADone <- struct{}{}
		return nil
	})
	var groupBCalls atomic.Int32
	groupBDone := make(chan struct{}, 1)
	runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "group-b"}, func(_ context.Context, _ queue.Event) error {
		groupBCalls.Add(1)
		groupBDone <- struct{}{}
		return nil
	})
	waitForEventGroup(t, b, topic, "group-a")
	waitForEventGroup(t, b, topic, "group-b")

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "cassette.recorded"})

	// group-b acknowledges its copy immediately and is not affected by group-a.
	awaitValue(t, groupBDone, 2*time.Second, "group-b delivery")
	if got := groupBCalls.Load(); got != 1 {
		t.Fatalf("group-b calls = %d, want 1", got)
	}

	first := awaitValue(t, groupATimes, 2*time.Second, "group-a first attempt")
	assertNoValue(t, groupATimes, 40*time.Millisecond, "early redelivery in group-a")
	second := awaitValue(t, groupATimes, 2*time.Second, "group-a retried attempt")
	if elapsed := second.Sub(first); elapsed < 70*time.Millisecond {
		t.Fatalf("group-a RetryAfter redelivery after %s, want at least ~100ms", elapsed)
	}
	awaitValue(t, groupADone, 2*time.Second, "group-a second attempt")
	if got := groupAAttempts.Load(); got != 2 {
		t.Fatalf("group-a attempts = %d, want 2", got)
	}
	if got := groupBCalls.Load(); got != 1 {
		t.Fatalf("group-b calls after group-a retry = %d, want 1", got)
	}
	waitFor(t, 2*time.Second, "group-a copy to be acknowledged", func() bool {
		return eventGroupStored(b, topic, "group-a") == 0
	})
	waitFor(t, 2*time.Second, "group-b copy to be acknowledged", func() bool {
		return eventGroupStored(b, topic, "group-b") == 0
	})
}

func TestEventTerminalDropsWithoutRetry(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 10 * time.Millisecond})
	topic := queue.EventMaskAudit
	var attempts atomic.Int32
	processed := make(chan string, 2)
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "writers"}, func(_ context.Context, event queue.Event) error {
		if attempts.Add(1) == 1 {
			processed <- "terminal:" + event.ID
			return queue.Terminal(errors.New("corrupt payload"))
		}
		processed <- "ok:" + event.ID
		return nil
	})
	waitForEventGroup(t, b, topic, "writers")

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "mask.audit"})
	if got := awaitValue(t, processed, 2*time.Second, "terminal event attempt"); got != "terminal:e-1" {
		t.Fatalf("processed = %q", got)
	}
	waitFor(t, 2*time.Second, "terminal event to be dropped", func() bool {
		return eventGroupStored(b, topic, "writers") == 0
	})
	time.Sleep(80 * time.Millisecond)
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts after Terminal = %d, want 1", got)
	}

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-2", Kind: "mask.audit"})
	if got := awaitValue(t, processed, 2*time.Second, "event after terminal drop"); got != "ok:e-2" {
		t.Fatalf("processed = %q", got)
	}
	waitFor(t, 2*time.Second, "event after terminal drop acknowledged", func() bool {
		return eventGroupStored(b, topic, "writers") == 0
	})
	handle.cancel()
	handle.await(t, "event subscriber")
}

func TestEventPlainErrorRetriesAfterShortDelay(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 30 * time.Millisecond})
	topic := queue.EventMaskAudit
	times := make(chan time.Time, 3)
	var attempts atomic.Int32
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "writers"}, func(_ context.Context, _ queue.Event) error {
		times <- time.Now()
		if attempts.Add(1) == 1 {
			return errors.New("transient failure")
		}
		return nil
	})
	waitForEventGroup(t, b, topic, "writers")
	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "mask.audit"})

	first := awaitValue(t, times, 2*time.Second, "first event attempt")
	second := awaitValue(t, times, 2*time.Second, "plain-error event retry")
	if elapsed := second.Sub(first); elapsed < 20*time.Millisecond {
		t.Fatalf("plain error redelivery after %s, want at least ~30ms", elapsed)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	waitFor(t, 2*time.Second, "event to be acknowledged", func() bool {
		return eventGroupStored(b, topic, "writers") == 0
	})
	handle.cancel()
	handle.await(t, "event subscriber")
}

func TestEventPanicRetriesAndKeepsSubscriberAlive(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 20 * time.Millisecond})
	topic := queue.EventMaskAudit
	var attempts atomic.Int32
	processed := make(chan string, 3)
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "writers"}, func(_ context.Context, event queue.Event) error {
		if attempts.Add(1) == 1 {
			panic("event handler exploded")
		}
		processed <- event.ID
		return nil
	})
	waitForEventGroup(t, b, topic, "writers")

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "mask.audit"})
	if got := awaitValue(t, processed, 2*time.Second, "event retry after panic"); got != "e-1" {
		t.Fatalf("processed = %q, want e-1", got)
	}
	waitFor(t, 2*time.Second, "event acknowledged after panic", func() bool {
		return eventGroupStored(b, topic, "writers") == 0
	})
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-2", Kind: "mask.audit"})
	if got := awaitValue(t, processed, 2*time.Second, "event after recovered panic"); got != "e-2" {
		t.Fatalf("processed = %q, want e-2", got)
	}
	waitFor(t, 2*time.Second, "second event acknowledged", func() bool {
		return eventGroupStored(b, topic, "writers") == 0
	})
	handle.cancel()
	handle.await(t, "event subscriber")
}

func TestEventCanceledErrorRequeuesImmediately(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 2 * time.Second})
	topic := queue.EventMaskAudit
	var attempts atomic.Int32
	redelivered := make(chan struct{})
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "writers"}, func(_ context.Context, _ queue.Event) error {
		if attempts.Add(1) == 1 {
			return context.Canceled
		}
		close(redelivered)
		return nil
	})
	waitForEventGroup(t, b, topic, "writers")
	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "mask.audit"})
	select {
	case <-redelivered:
	case <-time.After(1 * time.Second):
		t.Fatal("context.Canceled was not requeued promptly")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	waitFor(t, 2*time.Second, "event acknowledged", func() bool {
		return eventGroupStored(b, topic, "writers") == 0
	})
	handle.cancel()
	handle.await(t, "event subscriber")
}

func TestEventMaxDeliverDropsPerGroupEvent(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 5 * time.Millisecond})
	topic := queue.EventMaskAudit
	var attempts atomic.Int32
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group:      "max",
		MaxDeliver: 3,
	}, func(_ context.Context, _ queue.Event) error {
		attempts.Add(1)
		return errors.New("always fails")
	})
	waitForEventGroup(t, b, topic, "max")

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "mask.audit"})
	waitFor(t, 2*time.Second, "three event attempts", func() bool {
		return attempts.Load() == 3
	})
	waitFor(t, 2*time.Second, "event dropped after MaxDeliver", func() bool {
		return eventGroupStored(b, topic, "max") == 0
	})
	time.Sleep(80 * time.Millisecond)
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts after MaxDeliver = %d, want 3", got)
	}

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-2", Kind: "mask.audit"})
	waitFor(t, 2*time.Second, "second event to hit MaxDeliver", func() bool {
		return attempts.Load() == 6
	})
	waitFor(t, 2*time.Second, "second event dropped", func() bool {
		return eventGroupStored(b, topic, "max") == 0
	})
	time.Sleep(50 * time.Millisecond)
	if got := attempts.Load(); got != 6 {
		t.Fatalf("attempts after second MaxDeliver = %d, want 6", got)
	}
	handle.cancel()
	handle.await(t, "event subscriber")
}

func TestEventContextCancelDoesNotAck(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedFresh
	started := make(chan struct{})
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "workers"}, func(ctx context.Context, _ queue.Event) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	waitForEventGroup(t, b, topic, "workers")
	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "cassette.recorded"})
	awaitValue(t, started, 2*time.Second, "event handler to start")

	handle.cancel()
	handle.await(t, "event subscriber")
	if got := eventGroupStored(b, topic, "workers"); got != 1 {
		t.Fatalf("stored events after interrupted handler = %d, want 1 (not acked)", got)
	}

	received := make(chan queue.Event, 1)
	next := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "workers"}, func(_ context.Context, event queue.Event) error {
		received <- event
		return nil
	})
	got := awaitValue(t, received, 2*time.Second, "event redelivered after interrupted handler")
	if got.ID != "e-1" {
		t.Fatalf("redelivered event = %+v, want e-1", got)
	}
	waitFor(t, 2*time.Second, "redelivered event acknowledged", func() bool {
		return eventGroupStored(b, topic, "workers") == 0
	})
	next.cancel()
	next.await(t, "second event subscriber")
}

func TestEventCancelledSubscriberDoesNotConsume(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedFresh
	first := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "workers"}, func(_ context.Context, _ queue.Event) error { return nil })
	waitForEventGroup(t, b, topic, "workers")
	first.cancel()
	first.await(t, "first event subscriber")

	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "cassette.recorded"})
	if got := eventGroupStored(b, topic, "workers"); got != 1 {
		t.Fatalf("stored events with no consumer = %d, want 1", got)
	}

	var calls atomic.Int32
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.SubscribeEvent(canceledCtx, topic, queue.EventConsumeOptions{Group: "workers"}, func(_ context.Context, _ queue.Event) error {
		calls.Add(1)
		return nil
	}); err != nil {
		t.Fatalf("SubscribeEvent with cancelled context: %v", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("caller-cancelled subscriber handled %d events, want 0", got)
	}
	if got := eventGroupStored(b, topic, "workers"); got != 1 {
		t.Fatalf("stored events after cancelled SubscribeEvent = %d, want 1", got)
	}

	received := make(chan queue.Event, 1)
	next := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "workers"}, func(_ context.Context, event queue.Event) error {
		received <- event
		return nil
	})
	if got := awaitValue(t, received, 2*time.Second, "pending event"); got.ID != "e-1" {
		t.Fatalf("received %+v, want e-1", got)
	}
	next.cancel()
	next.await(t, "second event subscriber")
}

func TestEventBatchPolicyPause(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedBackfill
	var paused atomic.Bool
	paused.Store(true)
	var calls atomic.Int32
	resumed := make(chan struct{}, 1)
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group:        "paced",
		FetchTimeout: 30 * time.Millisecond,
		BatchPolicy: func() (int, time.Duration) {
			if paused.Load() {
				return 0, 15 * time.Millisecond
			}
			return 4, 0
		},
	}, func(_ context.Context, _ queue.Event) error {
		calls.Add(1)
		resumed <- struct{}{}
		return nil
	})
	waitForEventGroup(t, b, topic, "paced")
	mustPublishEvent(t, b, topic, queue.Event{ID: "e-1", Kind: "cassette.recorded"})

	time.Sleep(120 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("event handler ran %d times while paused", got)
	}
	if got := eventGroupStored(b, topic, "paced"); got != 1 {
		t.Fatalf("stored events while paused = %d, want 1", got)
	}

	paused.Store(false)
	awaitValue(t, resumed, 2*time.Second, "event consumer to resume after unpause")
	waitFor(t, 2*time.Second, "event acknowledged after unpause", func() bool {
		return eventGroupStored(b, topic, "paced") == 0
	})
	handle.cancel()
	handle.await(t, "event subscriber")
}

func TestEventBatchPolicyInterval(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedBackfill
	const interval = 60 * time.Millisecond
	stamps := make(chan time.Time, 3)
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group: "interval",
		BatchPolicy: func() (int, time.Duration) {
			return 1, interval
		},
	}, func(_ context.Context, _ queue.Event) error {
		stamps <- time.Now()
		return nil
	})
	waitForEventGroup(t, b, topic, "interval")
	for i := 0; i < 3; i++ {
		mustPublishEvent(t, b, topic, queue.Event{ID: fmt.Sprintf("e-%d", i), Kind: "cassette.recorded"})
	}
	first := awaitValue(t, stamps, 2*time.Second, "first event batch")
	second := awaitValue(t, stamps, 2*time.Second, "second event batch")
	third := awaitValue(t, stamps, 2*time.Second, "third event batch")
	for i, gap := range []time.Duration{second.Sub(first), third.Sub(second)} {
		if gap < 40*time.Millisecond {
			t.Fatalf("gap %d between event batches = %s, want at least ~%s", i+1, gap, interval)
		}
	}
	waitFor(t, 2*time.Second, "events acknowledged", func() bool {
		return eventGroupStored(b, topic, "interval") == 0
	})
	handle.cancel()
	handle.await(t, "event subscriber")
}

func TestEventValidation(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()
	topic := queue.EventCassetteRecordedFresh
	noop := func(context.Context, queue.Event) error { return nil }

	if err := b.SubscribeEvent(ctx, topic, queue.EventConsumeOptions{}, noop); err == nil {
		t.Fatal("SubscribeEvent without Group succeeded, want error")
	}
	if err := b.SubscribeEvent(ctx, topic, queue.EventConsumeOptions{Group: "   "}, noop); err == nil {
		t.Fatal("SubscribeEvent with blank Group succeeded, want error")
	}
	if err := b.SubscribeEvent(ctx, topic, queue.EventConsumeOptions{Group: "g"}, nil); err == nil {
		t.Fatal("SubscribeEvent with nil handler succeeded, want error")
	}

	// Group is trimmed before registration.
	handle := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{Group: "  trimmed  "}, noop)
	waitForEventGroup(t, b, topic, "trimmed")
	handle.cancel()
	handle.await(t, "trimmed group subscriber")
}
