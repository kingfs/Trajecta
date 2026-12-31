package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

// fakeNotificationSubscription is one in-flight SubscribeNotify call in the
// in-memory fake below.
type fakeNotificationSubscription struct {
	topic   queue.NotificationTopic
	ctx     context.Context
	handler queue.NotificationHandler
}

// fakeNotifier implements queue.Notifier in memory. SubscribeNotify blocks
// until its context is cancelled (like the real core-NATS subscription) so the
// hub's enable/disable lifecycle is observable; Notify fans out to the current
// subscribers and records every published notification.
type fakeNotifier struct {
	mu   sync.Mutex
	subs map[queue.NotificationTopic]map[*fakeNotificationSubscription]struct{}
	log  []queue.Notification
}

func newFakeNotifier() *fakeNotifier {
	return &fakeNotifier{subs: map[queue.NotificationTopic]map[*fakeNotificationSubscription]struct{}{}}
}

func (f *fakeNotifier) SubscribeNotify(ctx context.Context, topic queue.NotificationTopic, handler queue.NotificationHandler) error {
	if handler == nil {
		return errors.New("fake notifier: nil handler")
	}
	sub := &fakeNotificationSubscription{topic: topic, ctx: ctx, handler: handler}
	f.mu.Lock()
	if f.subs[topic] == nil {
		f.subs[topic] = map[*fakeNotificationSubscription]struct{}{}
	}
	f.subs[topic][sub] = struct{}{}
	f.mu.Unlock()

	<-ctx.Done()

	f.mu.Lock()
	if current, ok := f.subs[topic]; ok {
		delete(current, sub)
		if len(current) == 0 {
			delete(f.subs, topic)
		}
	}
	f.mu.Unlock()
	return nil
}

func (f *fakeNotifier) Notify(ctx context.Context, notification queue.Notification) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.log = append(f.log, notification)
	subs := make([]*fakeNotificationSubscription, 0, len(f.subs[notification.Topic]))
	for sub := range f.subs[notification.Topic] {
		subs = append(subs, sub)
	}
	f.mu.Unlock()
	for _, sub := range subs {
		// The subscriber's own lifecycle context is what a real backend passes
		// to its handler; the publisher's context does not cancel delivery.
		sub.handler(sub.ctx, notification)
	}
	return nil
}

func (f *fakeNotifier) subscribers(topic queue.NotificationTopic) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs[topic])
}

func (f *fakeNotifier) totalSubscribers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, subs := range f.subs {
		total += len(subs)
	}
	return total
}

func (f *fakeNotifier) recordedTopics() []queue.NotificationTopic {
	f.mu.Lock()
	defer f.mu.Unlock()
	topics := make([]queue.NotificationTopic, len(f.log))
	for i, notification := range f.log {
		topics[i] = notification.Topic
	}
	return topics
}

func hasNotificationTopic(topics []queue.NotificationTopic, want queue.NotificationTopic) bool {
	for _, topic := range topics {
		if topic == want {
			return true
		}
	}
	return false
}

// startRealtimeTopicReader consumes socket messages on a goroutine. A negative
// assertion needs to wait some time for an unexpected push without leaving a
// read timeout on the connection, which would fail every later read; the reader
// owns the only read loop and the test selects on its channel instead.
func startRealtimeTopicReader(t *testing.T, conn *websocket.Conn) <-chan string {
	t.Helper()
	topics := make(chan string, 16)
	go func() {
		defer close(topics)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
			_, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var message struct {
				Topic string `json:"topic"`
			}
			if err := json.Unmarshal(payload, &message); err != nil {
				continue
			}
			topics <- message.Topic
		}
	}()
	return topics
}

func awaitRealtimeTopic(t *testing.T, topics <-chan string, want string) {
	t.Helper()
	select {
	case topic, ok := <-topics:
		if !ok {
			t.Fatalf("socket reader closed while waiting for topic %q", want)
		}
		if topic != want {
			t.Fatalf("pushed topic = %q, want %q", topic, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for topic %q", want)
	}
}

func expectNoRealtimeTopic(t *testing.T, topics <-chan string, window time.Duration) {
	t.Helper()
	select {
	case topic, ok := <-topics:
		if !ok {
			t.Fatal("socket reader closed while expecting no push")
		}
		t.Fatalf("unexpected realtime push %q", topic)
	case <-time.After(window):
	}
}

// TestRealtimeSocketUsesInjectedNotifier drives the hub through a fake
// notifier: it subscribes only while a tab is connected, is driven by the
// notifier rather than the store, never subscribes to system, and releases the
// notifier subscriptions when the last tab leaves.
func TestRealtimeSocketUsesInjectedNotifier(t *testing.T) {
	t.Parallel()
	st := newRealtimeTestStore(t)
	notifier := newFakeNotifier()
	hub := newRealtimeHub(st, notifier)

	if got := notifier.totalSubscribers(); got != 0 {
		t.Fatalf("notifier subscribers before any client = %d, want 0", got)
	}

	mux := http.NewServeMux()
	mux.HandleFunc(realtimeSocketPath, realtimeSocketAPIHandler(hub))
	server := httptest.NewServer(mux)
	defer server.Close()

	conn := dialRealtimeSocket(t, server.URL, "")
	subscribeRealtimeTopics(t, conn, realtimeTopicTraffic, realtimeTopicEvents)
	// Consume the subscription's catch-up pushes; anything after this is a
	// change signal.
	readRealtimeTopics(t, conn, realtimeTopicTraffic, realtimeTopicEvents)

	waitFor(t, func() bool {
		return notifier.subscribers(queue.NotificationTraffic) == 1 &&
			notifier.subscribers(queue.NotificationEvents) == 1
	}, "hub did not subscribe to the injected notifier")
	if got := notifier.subscribers(queue.NotificationSystem); got != 0 {
		t.Fatalf("notifier system subscribers = %d, want 0", got)
	}
	hub.mu.Lock()
	storeFallback := hub.unsubscribe != nil
	hub.mu.Unlock()
	if storeFallback {
		t.Fatal("hub subscribed to store changes while a notifier was injected")
	}

	topics := startRealtimeTopicReader(t, conn)

	// With a notifier injected the hub does not subscribe to the store; a
	// local write only reaches the browser through the serve-time bridge
	// (which this test deliberately does not run), so nothing is pushed here.
	if _, err := st.SaveAnalysisRun(store.AnalysisRunRecord{Kind: "test", Analyzer: "test"}); err != nil {
		t.Fatalf("SaveAnalysisRun() error = %v", err)
	}
	expectNoRealtimeTopic(t, topics, 150*time.Millisecond)

	if err := notifier.Notify(context.Background(), queue.Notification{Topic: queue.NotificationTraffic}); err != nil {
		t.Fatalf("Notify(traffic) error = %v", err)
	}
	awaitRealtimeTopic(t, topics, realtimeTopicTraffic)

	if err := notifier.Notify(context.Background(), queue.Notification{Topic: queue.NotificationEvents}); err != nil {
		t.Fatalf("Notify(events) error = %v", err)
	}
	awaitRealtimeTopic(t, topics, realtimeTopicEvents)

	if err := conn.Close(); err != nil {
		t.Fatalf("close socket: %v", err)
	}
	waitFor(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.clients) == 0 && hub.notifyCancel == nil
	}, "hub kept its notifier subscription after the last tab left")
	waitFor(t, func() bool {
		return notifier.totalSubscribers() == 0
	}, "notifier subscriptions outlived the last tab")
}

// TestRealtimeSystemTopicStaysLocal pins the boundary that system samples are
// never sourced from the shared notifier: the hub does not subscribe to system,
// a notifier system notification reaches nobody, and the local publish path
// still reaches a system-subscribed client.
func TestRealtimeSystemTopicStaysLocal(t *testing.T) {
	t.Parallel()
	st := newRealtimeTestStore(t)
	notifier := newFakeNotifier()
	hub := newRealtimeHub(st, notifier)

	// Add a client subscribed to system without calling setTopics, so the local
	// sample timer is not started for this unit-level check.
	client := &realtimeClient{hub: hub, out: make(chan string, 16), topics: map[string]bool{realtimeTopicSystem: true}}
	hub.add(client)
	t.Cleanup(func() {
		hub.remove(client)
		client.close()
	})

	waitFor(t, func() bool {
		return notifier.subscribers(queue.NotificationTraffic) == 1 &&
			notifier.subscribers(queue.NotificationEvents) == 1
	}, "hub did not subscribe to traffic/events")
	if got := notifier.subscribers(queue.NotificationSystem); got != 0 {
		t.Fatalf("notifier system subscribers = %d, want 0", got)
	}

	if err := notifier.Notify(context.Background(), queue.Notification{Topic: queue.NotificationSystem}); err != nil {
		t.Fatalf("Notify(system) error = %v", err)
	}
	select {
	case topic := <-client.out:
		t.Fatalf("notifier system notification reached the client: %q", topic)
	case <-time.After(100 * time.Millisecond):
	}

	// The local sampler's publish call is the only system source.
	hub.publish(realtimeTopicSystem)
	select {
	case topic := <-client.out:
		if topic != realtimeTopicSystem {
			t.Fatalf("local publish topic = %q, want %q", topic, realtimeTopicSystem)
		}
	case <-time.After(time.Second):
		t.Fatal("local system publish did not reach the client")
	}
}

// TestStoreNotificationBridgeForwardsOnlyTrafficAndEvents covers the serve-time
// store->notifier helper and its removal of the store subscription on stop.
func TestStoreNotificationBridgeForwardsOnlyTrafficAndEvents(t *testing.T) {
	t.Parallel()
	if _, ok := storeChangeNotificationTopic(realtimeTopicSystem); ok {
		t.Fatal("system topic must never be bridged to the notifier")
	}

	st := newRealtimeTestStore(t)
	notifier := newFakeNotifier()
	stop := StartStoreNotificationBridge(context.Background(), st, notifier)

	if _, err := st.SaveAnalysisRun(store.AnalysisRunRecord{Kind: "test", Analyzer: "test"}); err != nil {
		t.Fatalf("SaveAnalysisRun() error = %v", err)
	}
	if _, err := st.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: "realtime-bridge-test:events",
		Source:      "parser",
		Category:    "parse_failure",
		Severity:    "warning",
		Title:       "bridge test",
	}); err != nil {
		t.Fatalf("UpsertSystemEvent() error = %v", err)
	}
	waitFor(t, func() bool {
		topics := notifier.recordedTopics()
		return hasNotificationTopic(topics, queue.NotificationTraffic) &&
			hasNotificationTopic(topics, queue.NotificationEvents)
	}, "bridge did not publish both traffic and events")
	for _, topic := range notifier.recordedTopics() {
		if topic != queue.NotificationTraffic && topic != queue.NotificationEvents {
			t.Fatalf("bridge published %q, want only traffic or events", topic)
		}
	}

	stop()
	stoppedAt := len(notifier.recordedTopics())
	if _, err := st.SaveAnalysisRun(store.AnalysisRunRecord{Kind: "test", Analyzer: "after-stop"}); err != nil {
		t.Fatalf("SaveAnalysisRun() after stop error = %v", err)
	}
	// Stop waits for the bridge goroutine and removes the store subscription,
	// so the write after stop cannot be forwarded.
	if got := len(notifier.recordedTopics()); got != stoppedAt {
		t.Fatalf("bridge published after stop: notifications %d -> %d", stoppedAt, got)
	}
	stop() // idempotent
}

// TestRealtimeNotifierBridgeDrivesHubOnce wires the bridge and the hub together:
// a single store write must reach the browser exactly once, proving the hub
// uses only the notifier path and the bridge is the one store subscriber.
func TestRealtimeNotifierBridgeDrivesHubOnce(t *testing.T) {
	t.Parallel()
	st := newRealtimeTestStore(t)
	notifier := newFakeNotifier()
	stop := StartStoreNotificationBridge(context.Background(), st, notifier)
	t.Cleanup(stop)
	hub := newRealtimeHub(st, notifier)

	mux := http.NewServeMux()
	mux.HandleFunc(realtimeSocketPath, realtimeSocketAPIHandler(hub))
	server := httptest.NewServer(mux)
	defer server.Close()

	conn := dialRealtimeSocket(t, server.URL, "")
	subscribeRealtimeTopics(t, conn, realtimeTopicTraffic, realtimeTopicEvents)
	readRealtimeTopics(t, conn, realtimeTopicTraffic, realtimeTopicEvents)
	waitFor(t, func() bool {
		return notifier.subscribers(queue.NotificationTraffic) == 1 &&
			notifier.subscribers(queue.NotificationEvents) == 1
	}, "hub did not subscribe to the notifier")

	topics := startRealtimeTopicReader(t, conn)

	if _, err := st.SaveAnalysisRun(store.AnalysisRunRecord{Kind: "test", Analyzer: "test"}); err != nil {
		t.Fatalf("SaveAnalysisRun() error = %v", err)
	}
	awaitRealtimeTopic(t, topics, realtimeTopicTraffic)
	expectNoRealtimeTopic(t, topics, 150*time.Millisecond)

	if _, err := st.UpsertSystemEvent(store.SystemEvent{
		Fingerprint: "realtime-bridge-once:events",
		Source:      "parser",
		Category:    "parse_failure",
		Severity:    "warning",
		Title:       "bridge once",
	}); err != nil {
		t.Fatalf("UpsertSystemEvent() error = %v", err)
	}
	awaitRealtimeTopic(t, topics, realtimeTopicEvents)
	expectNoRealtimeTopic(t, topics, 150*time.Millisecond)
}

// TestRouteOptionsWireRealtimeNotifications checks the RegisterRoutes seam: a
// notifier provided through RouteOptions reaches the realtime hub.
func TestRouteOptionsWireRealtimeNotifications(t *testing.T) {
	// Not parallel: RegisterRoutes writes package-level display/parser state.
	st := newRealtimeTestStore(t)
	notifier := newFakeNotifier()
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st, RouteOptions{RealtimeNotifications: notifier})
	server := httptest.NewServer(mux)
	defer server.Close()

	conn := dialRealtimeSocket(t, server.URL, "")
	subscribeRealtimeTopics(t, conn, realtimeTopicTraffic)
	readRealtimeTopics(t, conn, realtimeTopicTraffic)
	waitFor(t, func() bool {
		return notifier.subscribers(queue.NotificationTraffic) == 1
	}, "route hub did not subscribe to the injected notifier")
	if err := notifier.Notify(context.Background(), queue.Notification{Topic: queue.NotificationTraffic}); err != nil {
		t.Fatalf("Notify(traffic) error = %v", err)
	}
	readRealtimeTopics(t, conn, realtimeTopicTraffic)
}
