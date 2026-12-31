package natsqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

func runNotifySubscriber(t *testing.T, b *Broker, topic queue.NotificationTopic, handler queue.NotificationHandler) (context.CancelFunc, <-chan error) {
	t.Helper()
	before := b.nc.NumSubscriptions()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- b.SubscribeNotify(ctx, topic, handler)
	}()
	waitFor(t, 5*time.Second, "notification subscription", func() bool {
		return b.nc.NumSubscriptions() > before
	})
	t.Cleanup(cancel)
	return cancel, done
}

func TestNotifyDroppedWithoutSubscribers(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()
	topics := []queue.NotificationTopic{
		queue.NotificationTraffic,
		queue.NotificationEvents,
		queue.NotificationSystem,
		queue.NotificationTopic("analysis"),
	}
	for _, topic := range topics {
		if err := b.Notify(ctx, queue.Notification{Topic: topic, Payload: json.RawMessage(`{"reason":"empty"}`)}); err != nil {
			t.Fatalf("Notify(%q) without subscribers: %v", topic, err)
		}
	}

	// Notifications never enter JetStream: no stream listens on their subjects
	// and the eagerly prepared task stream stays empty.
	probeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, topic := range topics {
		subject, err := notifySubject(b.prefix, topic)
		if err != nil {
			t.Fatalf("notifySubject(%q): %v", topic, err)
		}
		if _, err := b.js.StreamNameBySubject(probeCtx, subject); err == nil {
			t.Errorf("notification subject %q is captured by a JetStream stream", subject)
		}
	}
	stats, err := b.Stats(probeCtx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if analysis := topicStatsFor(t, stats, queue.TopicAnalysis); analysis.Messages != 0 {
		t.Fatalf("notifications were stored in the task stream: %+v", analysis)
	}
}

func TestNotifyFanOutToAllSubscribers(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.NotificationTraffic
	subA := make(chan queue.Notification, 8)
	subB := make(chan queue.Notification, 8)
	cancelA, doneA := runNotifySubscriber(t, b, topic, func(_ context.Context, n queue.Notification) { subA <- n })
	cancelB, doneB := runNotifySubscriber(t, b, topic, func(_ context.Context, n queue.Notification) { subB <- n })

	notifications := []queue.Notification{
		{Topic: topic, Payload: json.RawMessage(`{"seq":1}`)},
		{Topic: topic},
		{Topic: topic, Payload: json.RawMessage(`{"seq":3}`)},
	}
	for _, notification := range notifications {
		if err := b.Notify(context.Background(), notification); err != nil {
			t.Fatalf("Notify: %v", err)
		}
	}

	// Every subscriber receives its own copy in publication order.
	for name, ch := range map[string]chan queue.Notification{"sub-a": subA, "sub-b": subB} {
		for i, want := range notifications {
			got := awaitValue(t, ch, 5*time.Second, fmt.Sprintf("%s notification %d", name, i))
			if got.Topic != want.Topic || string(got.Payload) != string(want.Payload) {
				t.Fatalf("%s notification %d = %+v, want %+v", name, i, got, want)
			}
		}
		select {
		case extra := <-ch:
			t.Fatalf("%s received an unexpected extra notification: %+v", name, extra)
		case <-time.After(250 * time.Millisecond):
		}
	}

	cancelA()
	cancelB()
	awaitExit(t, doneA, 3*time.Second, "notification subscriber A")
	awaitExit(t, doneB, 3*time.Second, "notification subscriber B")
}

func TestNotifySlowSubscriberDropsWithoutBackpressure(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	topic := queue.NotificationEvents

	// The slow subscriber blocks on its first notification, so its delivery
	// buffer fills while Notify keeps publishing. Ten extra notifications must
	// be dropped at the buffer boundary instead of blocking the producer or
	// the fast subscriber.
	release := make(chan struct{})
	slowStarted := make(chan struct{}, 1)
	var slowCalls atomic.Int32
	cancelSlow, doneSlow := runNotifySubscriber(t, b, topic, func(_ context.Context, _ queue.Notification) {
		if slowCalls.Add(1) == 1 {
			slowStarted <- struct{}{}
			<-release
		}
	})

	var fastCalls atomic.Int32
	cancelFast, doneFast := runNotifySubscriber(t, b, topic, func(_ context.Context, _ queue.Notification) {
		fastCalls.Add(1)
	})

	const dropped = 10
	const totalPublished = 1 + notifyBufferSize + dropped
	if err := b.Notify(context.Background(), queue.Notification{Topic: topic, Payload: json.RawMessage(`{"seq":0}`)}); err != nil {
		t.Fatalf("Notify first: %v", err)
	}
	awaitValue(t, slowStarted, 5*time.Second, "slow notification handler to start")
	waitFor(t, 5*time.Second, "fast subscriber to receive the first notification", func() bool {
		return fastCalls.Load() == 1
	})

	start := time.Now()
	for i := 1; i < totalPublished; i++ {
		if err := b.Notify(context.Background(), queue.Notification{
			Topic:   topic,
			Payload: json.RawMessage(fmt.Sprintf(`{"seq":%d}`, i)),
		}); err != nil {
			t.Fatalf("Notify %d while subscriber is slow: %v", i, err)
		}
		// The fast subscriber keeps receiving every notification while the
		// slow one is blocked.
		wantFast := int32(i + 1)
		waitFor(t, 5*time.Second, "fast subscriber to keep up", func() bool {
			return fastCalls.Load() == wantFast
		})
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Notify took %s while one subscriber was slow, want no backpressure", elapsed)
	}

	// Wait until the slow subscription callback has seen every message and
	// logged the drops that overflow its buffer.
	waitFor(t, 5*time.Second, "slow subscriber drops to be logged", func() bool {
		return strings.Count(logs.String(), "slow notification subscriber") >= dropped
	})
	if got := strings.Count(logs.String(), "slow notification subscriber"); got != dropped {
		t.Fatalf("slow drops logged = %d, want %d", got, dropped)
	}
	if got := fastCalls.Load(); got != totalPublished {
		t.Fatalf("fast subscriber calls = %d, want %d", got, totalPublished)
	}

	close(release)
	waitFor(t, 5*time.Second, "slow subscriber to drain its buffer", func() bool {
		return slowCalls.Load() == int32(1+notifyBufferSize)
	})
	if got := slowCalls.Load(); got >= totalPublished {
		t.Fatalf("slow subscriber calls = %d, want fewer than the %d published (drops expected)", got, totalPublished)
	}

	cancelFast()
	cancelSlow()
	awaitExit(t, doneFast, 3*time.Second, "fast notification subscriber")
	awaitExit(t, doneSlow, 3*time.Second, "slow notification subscriber")
}

func TestNotifyCtxCancelExitsSubscriber(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.NotificationEvents
	received := make(chan queue.Notification, 4)
	before := b.nc.NumSubscriptions()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- b.SubscribeNotify(ctx, topic, func(_ context.Context, n queue.Notification) {
			received <- n
		})
	}()
	waitFor(t, 5*time.Second, "notification subscription", func() bool {
		return b.nc.NumSubscriptions() > before
	})

	if err := b.Notify(ctx, queue.Notification{Topic: topic, Payload: json.RawMessage(`{"seq":1}`)}); err != nil {
		t.Fatalf("Notify before cancel: %v", err)
	}
	if got := awaitValue(t, received, 5*time.Second, "notification before cancel"); got.Topic != topic {
		t.Fatalf("received topic = %q, want %q", got.Topic, topic)
	}

	start := time.Now()
	cancel()
	awaitExit(t, done, 2*time.Second, "cancelled notification subscriber")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("SubscribeNotify took %s to exit after cancellation", elapsed)
	}
	waitFor(t, 2*time.Second, "notification subscription removal", func() bool {
		return b.nc.NumSubscriptions() == before
	})
	// With the subscriber gone, later notifications are dropped silently.
	if err := b.Notify(context.Background(), queue.Notification{Topic: topic}); err != nil {
		t.Fatalf("Notify after subscriber exit: %v", err)
	}

	// An already-cancelled context exits normally right away.
	preCtx, preCancel := context.WithCancel(context.Background())
	preCancel()
	preDone := make(chan error, 1)
	go func() {
		preDone <- b.SubscribeNotify(preCtx, topic, func(context.Context, queue.Notification) {})
	}()
	awaitExit(t, preDone, 2*time.Second, "pre-cancelled notification subscriber")
}

func TestNotifyCloseUnblocksSubscriberAndRejectsAfterClose(t *testing.T) {
	b, err := Open(context.Background(), Options{StoreDir: t.TempDir(), Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = b.Close(ctx)
	})

	before := b.nc.NumSubscriptions()
	doneTraffic := make(chan error, 1)
	doneSystem := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		doneTraffic <- b.SubscribeNotify(ctx, queue.NotificationTraffic, func(context.Context, queue.Notification) {})
	}()
	go func() {
		doneSystem <- b.SubscribeNotify(ctx, queue.NotificationSystem, func(context.Context, queue.Notification) {})
	}()
	waitFor(t, 5*time.Second, "notification subscriptions", func() bool {
		return b.nc.NumSubscriptions() >= before+2
	})

	closeCtx, closeCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer closeCancel()
	var wg sync.WaitGroup
	closeErrs := make([]error, 2)
	for i := range closeErrs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			closeErrs[i] = b.Close(closeCtx)
		}(i)
	}
	wg.Wait()
	for i, err := range closeErrs {
		if err != nil {
			t.Fatalf("concurrent Close[%d]: %v", i, err)
		}
	}
	if err := b.Close(closeCtx); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	awaitExit(t, doneTraffic, 3*time.Second, "traffic notification subscriber on Close")
	awaitExit(t, doneSystem, 3*time.Second, "system notification subscriber on Close")

	if err := b.Notify(context.Background(), queue.Notification{Topic: queue.NotificationTraffic}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Notify after Close = %v, want ErrClosed", err)
	}
	if err := b.SubscribeNotify(context.Background(), queue.NotificationTraffic, func(context.Context, queue.Notification) {}); !errors.Is(err, ErrClosed) {
		t.Fatalf("SubscribeNotify after Close = %v, want ErrClosed", err)
	}
}

func TestNotifyValidationAndIsolation(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()

	if err := b.Notify(ctx, queue.Notification{Topic: ""}); err == nil {
		t.Fatal("Notify with an empty topic succeeded, want error")
	}
	if err := b.Notify(ctx, queue.Notification{Topic: "bad topic"}); err == nil {
		t.Fatal("Notify with an invalid topic succeeded, want error")
	}
	if err := b.Notify(ctx, queue.Notification{Topic: "wild*"}); err == nil {
		t.Fatal("Notify with a wildcard topic succeeded, want error")
	}
	if err := b.Notify(ctx, queue.Notification{Topic: "bad", Payload: json.RawMessage("{bad")}); err == nil {
		t.Fatal("Notify with an invalid payload succeeded, want encode error")
	}
	if err := b.SubscribeNotify(ctx, queue.NotificationTraffic, nil); err == nil {
		t.Fatal("SubscribeNotify with a nil handler succeeded, want error")
	}
	if err := b.SubscribeNotify(ctx, queue.NotificationTopic("wild*"), func(context.Context, queue.Notification) {}); err == nil {
		t.Fatal("SubscribeNotify on an invalid topic succeeded, want error")
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.Notify(canceledCtx, queue.Notification{Topic: queue.NotificationTraffic}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Notify with a cancelled context = %v, want context.Canceled", err)
	}

	subject, err := notifySubject(b.prefix, queue.NotificationTraffic)
	if err != nil || subject != "trajecta.notify.traffic" {
		t.Fatalf("notifySubject = (%q, %v), want trajecta.notify.traffic", subject, err)
	}

	// A notification that reuses an event/task topic name lives under the
	// notify subject space and reaches neither the event stream nor a task
	// consumer.
	eventCh := make(chan queue.Event, 2)
	evtCancel, evtDone := runEventSubscriber(t, b, queue.EventMaskAudit, queue.EventConsumeOptions{
		Group:        "iso-event",
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		eventCh <- event
		return nil
	})
	notifyCh := make(chan queue.Notification, 2)
	taskCh := make(chan queue.Message, 2)
	taskCancel, taskDone := runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "iso-task",
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		taskCh <- msg
		return nil
	})
	notifyTopic := queue.NotificationTopic("mask.audit")
	notifyCancel, notifyDone := runNotifySubscriber(t, b, notifyTopic, func(_ context.Context, n queue.Notification) {
		notifyCh <- n
	})
	taskNotifyCh := make(chan queue.Notification, 2)
	taskNotifyCancel, taskNotifyDone := runNotifySubscriber(t, b, queue.NotificationTopic("analysis"), func(_ context.Context, n queue.Notification) {
		taskNotifyCh <- n
	})

	if err := b.Notify(ctx, queue.Notification{Topic: notifyTopic, Payload: json.RawMessage(`{"kind":"notify"}`)}); err != nil {
		t.Fatalf("Notify(%q): %v", notifyTopic, err)
	}
	if err := b.Notify(ctx, queue.Notification{Topic: queue.NotificationTopic("analysis"), Payload: json.RawMessage(`{"kind":"task-notify"}`)}); err != nil {
		t.Fatalf("Notify(analysis): %v", err)
	}
	if got := awaitValue(t, notifyCh, 5*time.Second, "notification on mask.audit"); got.Topic != notifyTopic {
		t.Fatalf("notify topic = %q, want %q", got.Topic, notifyTopic)
	}
	if got := awaitValue(t, taskNotifyCh, 5*time.Second, "notification on analysis"); got.Topic != queue.NotificationTopic("analysis") {
		t.Fatalf("task notify topic = %q, want analysis", got.Topic)
	}
	select {
	case event := <-eventCh:
		t.Fatalf("event subscriber received an unexpected event: %+v", event)
	case msg := <-taskCh:
		t.Fatalf("task consumer received an unexpected message: %+v", msg)
	case <-time.After(300 * time.Millisecond):
	}

	// A real event on the same topic name reaches only the event subscriber,
	// and a real task reaches only the task consumer.
	mustPublishEvent(t, b, queue.EventMaskAudit, queue.Event{ID: "iso-event-1", Kind: "mask.audit"})
	if got := awaitValue(t, eventCh, 5*time.Second, "event on mask.audit"); got.ID != "iso-event-1" {
		t.Fatalf("event ID = %q, want iso-event-1", got.ID)
	}
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "iso-task-1", Kind: "reanalyze"})
	if got := awaitValue(t, taskCh, 5*time.Second, "task on analysis"); got.ID != "iso-task-1" {
		t.Fatalf("task ID = %q, want iso-task-1", got.ID)
	}
	select {
	case got := <-notifyCh:
		t.Fatalf("notification subscriber received a non-notification: %+v", got)
	case got := <-taskNotifyCh:
		t.Fatalf("task notification subscriber received an unexpected notification: %+v", got)
	case <-time.After(250 * time.Millisecond):
	}

	// No JetStream stream captures either notification subject.
	notifyProbe, err := notifySubject(b.prefix, notifyTopic)
	if err != nil {
		t.Fatalf("notifySubject(%q): %v", notifyTopic, err)
	}
	if _, err := b.js.StreamNameBySubject(ctx, notifyProbe); err == nil {
		t.Errorf("notification subject %q is captured by a JetStream stream", notifyProbe)
	}
	// The event stream holds only the event.
	if info := eventStreamInfo(t, b, queue.EventMaskAudit); info.State.Msgs != 1 {
		t.Fatalf("event stream holds %d messages, want 1", info.State.Msgs)
	}

	evtCancel()
	notifyCancel()
	taskNotifyCancel()
	taskCancel()
	awaitExit(t, evtDone, 3*time.Second, "isolation event subscriber")
	awaitExit(t, notifyDone, 3*time.Second, "isolation notification subscriber")
	awaitExit(t, taskNotifyDone, 3*time.Second, "isolation task notification subscriber")
	awaitConsumeExit(t, taskDone, 3*time.Second)
}

func TestNotifyMalformedPayloadIsDropped(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	topic := queue.NotificationSystem
	subject, err := notifySubject(b.prefix, topic)
	if err != nil {
		t.Fatalf("notifySubject: %v", err)
	}
	received := make(chan queue.Notification, 2)
	var calls atomic.Int32
	cancel, done := runNotifySubscriber(t, b, topic, func(_ context.Context, n queue.Notification) {
		calls.Add(1)
		received <- n
	})

	if err := b.nc.Publish(subject, []byte("{not-json")); err != nil {
		t.Fatalf("publish malformed notification: %v", err)
	}
	if err := b.nc.Flush(); err != nil {
		t.Fatalf("flush malformed notification: %v", err)
	}
	valid := queue.Notification{Topic: topic, Payload: json.RawMessage(`{"ok":true}`)}
	if err := b.Notify(context.Background(), valid); err != nil {
		t.Fatalf("Notify valid: %v", err)
	}
	got := awaitValue(t, received, 5*time.Second, "valid notification after malformed one")
	if got.Topic != topic || string(got.Payload) != string(valid.Payload) {
		t.Fatalf("received = %+v, want %+v", got, valid)
	}
	time.Sleep(250 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("handler calls = %d, want 1 (malformed notification must not reach the handler)", got)
	}
	if text := logs.String(); strings.Count(text, "dropping malformed notification") != 1 {
		t.Fatalf("malformed notification drop logged %d times, want 1: %s", strings.Count(text, "dropping malformed notification"), text)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "malformed notification subscriber")
}

func TestNotifyHandlerPanicDoesNotKillSubscriber(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	topic := queue.NotificationTraffic
	received := make(chan queue.Notification, 4)
	var calls atomic.Int32
	cancel, done := runNotifySubscriber(t, b, topic, func(_ context.Context, _ queue.Notification) {
		if calls.Add(1) == 1 {
			panic("notification handler exploded")
		}
		received <- queue.Notification{Topic: topic}
	})

	for i := 0; i < 2; i++ {
		if err := b.Notify(context.Background(), queue.Notification{
			Topic:   topic,
			Payload: json.RawMessage(fmt.Sprintf(`{"seq":%d}`, i)),
		}); err != nil {
			t.Fatalf("Notify %d: %v", i, err)
		}
	}
	if got := awaitValue(t, received, 5*time.Second, "notification after handler panic"); got.Topic != topic {
		t.Fatalf("received topic = %q, want %q", got.Topic, topic)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("handler calls = %d, want 2", got)
	}
	text := logs.String()
	if !strings.Contains(text, "notification handler panicked") || !strings.Contains(text, "notification handler exploded") {
		t.Fatalf("notification handler panic was not logged: %s", text)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "panicking notification subscriber")
}
