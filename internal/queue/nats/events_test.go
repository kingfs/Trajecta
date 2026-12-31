package natsqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kingfs/Trajecta/internal/queue"
)

// --- helpers ----------------------------------------------------------------

func runEventSubscriber(t *testing.T, b *Broker, topic queue.EventTopic, opts queue.EventConsumeOptions, handler queue.EventHandler) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- b.SubscribeEvent(ctx, topic, opts, handler)
	}()
	t.Cleanup(cancel)
	return cancel, done
}

func awaitExit(t *testing.T, done <-chan error, timeout time.Duration, what string) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s returned error: %v", what, err)
		}
	case <-time.After(timeout):
		t.Fatalf("%s did not exit within %s", what, timeout)
	}
}

func mustPublishEvent(t *testing.T, b *Broker, topic queue.EventTopic, event queue.Event) {
	t.Helper()
	if err := b.PublishEvent(context.Background(), topic, event); err != nil {
		t.Fatalf("PublishEvent(%s, %q): %v", topic, event.ID, err)
	}
}

func eventStreamInfo(t *testing.T, b *Broker, topic queue.EventTopic) *jetstream.StreamInfo {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	name := eventStreamName(b.prefix, topic)
	stream, err := b.js.Stream(ctx, name)
	if err != nil {
		t.Fatalf("Stream(%q): %v", name, err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatalf("Stream(%q).Info: %v", name, err)
	}
	return info
}

func eventConsumerInfo(t *testing.T, b *Broker, topic queue.EventTopic, group string) *jetstream.ConsumerInfo {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := b.js.Stream(ctx, eventStreamName(b.prefix, topic))
	if err != nil {
		t.Fatalf("Stream(%q): %v", eventStreamName(b.prefix, topic), err)
	}
	consumer, err := stream.Consumer(ctx, eventConsumerName(b.prefix, topic, group))
	if err != nil {
		t.Fatalf("Consumer(%q): %v", eventConsumerName(b.prefix, topic, group), err)
	}
	info, err := consumer.Info(ctx)
	if err != nil {
		t.Fatalf("Consumer(%q).Info: %v", eventConsumerName(b.prefix, topic, group), err)
	}
	return info
}

func awaitEventConsumerInfo(t *testing.T, b *Broker, topic queue.EventTopic, group string) *jetstream.ConsumerInfo {
	t.Helper()
	var info *jetstream.ConsumerInfo
	waitFor(t, 5*time.Second, "event consumer creation", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		stream, err := b.js.Stream(ctx, eventStreamName(b.prefix, topic))
		if err != nil {
			return false
		}
		consumer, err := stream.Consumer(ctx, eventConsumerName(b.prefix, topic, group))
		if err != nil {
			return false
		}
		got, err := consumer.Info(ctx)
		if err != nil {
			return false
		}
		info = got
		return true
	})
	return info
}

// --- naming / topology ------------------------------------------------------

func TestEventNaming(t *testing.T) {
	namePattern := regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	topics := []struct {
		topic   queue.EventTopic
		stream  string
		subject string
	}{
		{queue.EventCassetteRecordedFresh, "trajecta_event_cassette_recorded_fresh", "trajecta.event.cassette.recorded.fresh"},
		{queue.EventCassetteRecordedBackfill, "trajecta_event_cassette_recorded_backfill", "trajecta.event.cassette.recorded.backfill"},
		{queue.EventMaskAudit, "trajecta_event_mask_audit", "trajecta.event.mask.audit"},
	}
	for _, tc := range topics {
		if got := eventStreamName("trajecta", tc.topic); got != tc.stream {
			t.Errorf("eventStreamName(trajecta, %q) = %q, want %q", tc.topic, got, tc.stream)
		}
		if got, err := eventSubject("trajecta", tc.topic); err != nil || got != tc.subject {
			t.Errorf("eventSubject(trajecta, %q) = (%q, %v), want (%q, nil)", tc.topic, got, err, tc.subject)
		}
		if !namePattern.MatchString(tc.stream) {
			t.Errorf("event stream name %q contains disallowed characters", tc.stream)
		}
		// Event streams must never share a name with a work-queue stream.
		if taskStream := streamName("trajecta", queue.TopicAnalysis); tc.stream == taskStream {
			t.Errorf("event stream %q collides with task stream %q", tc.stream, taskStream)
		}
	}

	consumerA := eventConsumerName("trajecta", queue.EventMaskAudit, "writers-a")
	if consumerA != "trajecta_event_mask_audit_writers_a" {
		t.Errorf("eventConsumerName = %q, want trajecta_event_mask_audit_writers_a", consumerA)
	}
	if consumerB := eventConsumerName("trajecta", queue.EventMaskAudit, "writers-b"); consumerA == consumerB {
		t.Errorf("distinct groups produced the same consumer name %q", consumerA)
	}
	if got := eventConsumerName("trajecta", queue.EventMaskAudit, "mask-audit-workers"); got != "trajecta_event_mask_audit_mask_audit_workers" {
		t.Errorf("eventConsumerName(sanitised group) = %q", got)
	}
	if taskConsumer := consumerName("trajecta", queue.TopicAnalysis, "writers-a"); consumerA == taskConsumer {
		t.Errorf("event consumer %q collides with task consumer %q", consumerA, taskConsumer)
	}

	long := strings.Repeat("g", 200)
	bounded := eventConsumerName("trajecta", queue.EventMaskAudit, long)
	if len(bounded) > len("trajecta_event_mask_audit_")+maxDurableToken || !namePattern.MatchString(bounded) {
		t.Errorf("long event consumer name = %q (len %d), want bounded and safe", bounded, len(bounded))
	}
	if bounded == eventConsumerName("trajecta", queue.EventMaskAudit, long+"x") {
		t.Error("truncated event groups collided despite the hash suffix")
	}

	for _, bad := range []queue.EventTopic{"", "bad topic", "wild*", "full>", "trailing.", ".leading", "double..dot", queue.EventTopic(strings.Repeat("x", 65))} {
		if _, err := eventSubject("trajecta", bad); err == nil {
			t.Errorf("eventSubject(%q) succeeded, want validation error", bad)
		}
	}
}

func TestEventTopologyUsesLimitsStreamsIsolatedFromTasks(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	topics := []struct {
		topic   queue.EventTopic
		stream  string
		subject string
	}{
		{queue.EventCassetteRecordedFresh, "trajecta_event_cassette_recorded_fresh", "trajecta.event.cassette.recorded.fresh"},
		{queue.EventCassetteRecordedBackfill, "trajecta_event_cassette_recorded_backfill", "trajecta.event.cassette.recorded.backfill"},
		{queue.EventMaskAudit, "trajecta_event_mask_audit", "trajecta.event.mask.audit"},
	}
	for i, tc := range topics {
		mustPublishEvent(t, b, tc.topic, queue.Event{
			ID:      fmt.Sprintf("topology-%d", i),
			Kind:    "cassette.recorded",
			Payload: json.RawMessage(`{"trace_id":"trace-topology"}`),
		})
		stream, err := b.js.Stream(ctx, tc.stream)
		if err != nil {
			t.Fatalf("Stream(%q): %v", tc.stream, err)
		}
		info, err := stream.Info(ctx)
		if err != nil {
			t.Fatalf("Stream(%q).Info: %v", tc.stream, err)
		}
		if info.Config.Name != tc.stream {
			t.Errorf("stream name = %q, want %q", info.Config.Name, tc.stream)
		}
		if info.Config.Retention != jetstream.LimitsPolicy {
			t.Errorf("event stream %q retention = %v, want LimitsPolicy", tc.stream, info.Config.Retention)
		}
		if info.Config.Storage != jetstream.FileStorage {
			t.Errorf("event stream %q storage = %v, want FileStorage", tc.stream, info.Config.Storage)
		}
		if len(info.Config.Subjects) != 1 || info.Config.Subjects[0] != tc.subject {
			t.Errorf("event stream %q subjects = %v, want [%s]", tc.stream, info.Config.Subjects, tc.subject)
		}
		if info.Config.MaxAge != eventStreamMaxAge {
			t.Errorf("event stream %q MaxAge = %s, want %s", tc.stream, info.Config.MaxAge, eventStreamMaxAge)
		}
		if eventStreamMaxAge <= 0 || eventStreamMaxAge > 30*24*time.Hour {
			t.Errorf("eventStreamMaxAge = %s, want a bounded retention window", eventStreamMaxAge)
		}
		if info.State.Msgs != 1 {
			t.Errorf("event stream %q holds %d messages, want 1", tc.stream, info.State.Msgs)
		}
	}

	// The task queue stays a WorkQueue stream on its own subject. Publishing a
	// task must not land in any event stream, and event publishes must not land
	// in the task stream.
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "task-1", Kind: "reanalyze"})
	taskStream, err := b.js.Stream(ctx, "trajecta_analysis")
	if err != nil {
		t.Fatalf("Stream(trajecta_analysis): %v", err)
	}
	taskInfo, err := taskStream.Info(ctx)
	if err != nil {
		t.Fatalf("Stream(trajecta_analysis).Info: %v", err)
	}
	if taskInfo.Config.Retention != jetstream.WorkQueuePolicy {
		t.Errorf("task stream retention = %v, want WorkQueuePolicy", taskInfo.Config.Retention)
	}
	if taskInfo.Config.Storage != jetstream.FileStorage {
		t.Errorf("task stream storage = %v, want FileStorage", taskInfo.Config.Storage)
	}
	if len(taskInfo.Config.Subjects) != 1 || taskInfo.Config.Subjects[0] != "trajecta.analysis" {
		t.Errorf("task stream subjects = %v, want [trajecta.analysis]", taskInfo.Config.Subjects)
	}
	if taskInfo.State.Msgs != 1 {
		t.Errorf("task stream holds %d messages, want 1", taskInfo.State.Msgs)
	}
	for _, tc := range topics {
		if got := eventStreamInfo(t, b, tc.topic).State.Msgs; got != 1 {
			t.Errorf("event stream %q holds %d messages after task publish, want 1", tc.stream, got)
		}
	}
}

func TestEventCustomStreamPrefix(t *testing.T) {
	b := openTestBroker(t, Options{StreamPrefix: "Team A.v2!"})
	if b.prefix != "Team_A_v2" {
		t.Fatalf("broker prefix = %q, want Team_A_v2", b.prefix)
	}
	mustPublishEvent(t, b, queue.EventMaskAudit, queue.Event{ID: "prefix-1", Kind: "mask.audit"})

	info := eventStreamInfo(t, b, queue.EventMaskAudit)
	if info.Config.Name != "Team_A_v2_event_mask_audit" {
		t.Fatalf("event stream name = %q, want Team_A_v2_event_mask_audit", info.Config.Name)
	}
	if len(info.Config.Subjects) != 1 || info.Config.Subjects[0] != "Team_A_v2.event.mask.audit" {
		t.Fatalf("event stream subjects = %v, want [Team_A_v2.event.mask.audit]", info.Config.Subjects)
	}

	delivered := make(chan queue.Event, 1)
	cancel, done := runEventSubscriber(t, b, queue.EventMaskAudit, queue.EventConsumeOptions{
		Group:        "prefix-group",
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		delivered <- event
		return nil
	})
	if got := awaitValue(t, delivered, 5*time.Second, "event under custom prefix"); got.ID != "prefix-1" {
		t.Fatalf("delivered event ID = %q, want prefix-1", got.ID)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "custom-prefix event subscriber")
}

func TestEventConsumerDefaultsAndParameters(t *testing.T) {
	b := openTestBroker(t, Options{})
	cancel, done := runEventSubscriber(t, b, queue.EventMaskAudit, queue.EventConsumeOptions{
		Group: "defaults",
	}, func(context.Context, queue.Event) error { return nil })

	info := awaitEventConsumerInfo(t, b, queue.EventMaskAudit, "defaults")
	if info.Config.Durable != eventConsumerName("trajecta", queue.EventMaskAudit, "defaults") {
		t.Errorf("consumer durable = %q, want %q", info.Config.Durable, eventConsumerName("trajecta", queue.EventMaskAudit, "defaults"))
	}
	if info.Config.FilterSubject != "trajecta.event.mask.audit" {
		t.Errorf("consumer filter subject = %q, want trajecta.event.mask.audit", info.Config.FilterSubject)
	}
	if info.Config.AckPolicy != jetstream.AckExplicitPolicy {
		t.Errorf("consumer ack policy = %v, want AckExplicitPolicy", info.Config.AckPolicy)
	}
	if info.Config.DeliverPolicy != jetstream.DeliverAllPolicy {
		t.Errorf("consumer deliver policy = %v, want DeliverAllPolicy", info.Config.DeliverPolicy)
	}
	if info.Config.AckWait != defaultAckWait {
		t.Errorf("default AckWait = %s, want %s", info.Config.AckWait, defaultAckWait)
	}
	if info.Config.MaxDeliver != defaultMaxDeliver {
		t.Errorf("default MaxDeliver = %d, want %d", info.Config.MaxDeliver, defaultMaxDeliver)
	}
	if info.Config.DeliverSubject != "" {
		t.Errorf("consumer deliver subject = %q, want pull consumer", info.Config.DeliverSubject)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "default event subscriber")

	// Explicit values are applied to the durable consumer.
	cancel2, done2 := runEventSubscriber(t, b, queue.EventMaskAudit, queue.EventConsumeOptions{
		Group:        "explicit",
		AckWait:      4 * time.Second,
		MaxDeliver:   7,
		FetchTimeout: 120 * time.Millisecond,
	}, func(context.Context, queue.Event) error { return nil })
	explicit := awaitEventConsumerInfo(t, b, queue.EventMaskAudit, "explicit")
	if explicit.Config.AckWait != 4*time.Second {
		t.Errorf("explicit AckWait = %s, want 4s", explicit.Config.AckWait)
	}
	if explicit.Config.MaxDeliver != 7 {
		t.Errorf("explicit MaxDeliver = %d, want 7", explicit.Config.MaxDeliver)
	}
	cancel2()
	awaitExit(t, done2, 3*time.Second, "explicit event subscriber")
}

// --- publish / consume / fan-out -------------------------------------------

func TestEventPublishConsumeAckAndPayload(t *testing.T) {
	b := openTestBroker(t, Options{})
	delivered := make(chan queue.Event, 8)
	cancel, done := runEventSubscriber(t, b, queue.EventMaskAudit, queue.EventConsumeOptions{
		Group:        "mask-writers",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		delivered <- event
		return nil
	})

	first := queue.Event{
		ID:      "evt-1",
		Kind:    "mask.audit",
		Payload: json.RawMessage(`{"trace_id":"trace-1","records":[{"rule":"sk-test"}]}`),
	}
	mustPublishEvent(t, b, queue.EventMaskAudit, first)
	got := awaitValue(t, delivered, 5*time.Second, "first event")
	if got.ID != first.ID || got.Kind != first.Kind || string(got.Payload) != string(first.Payload) {
		t.Fatalf("delivered event = %+v, want %+v", got, first)
	}

	// An envelope without an ID still round-trips (omitempty).
	second := queue.Event{Kind: "cassette.recorded"}
	mustPublishEvent(t, b, queue.EventMaskAudit, second)
	gotSecond := awaitValue(t, delivered, 5*time.Second, "second event")
	if gotSecond.ID != "" || gotSecond.Kind != "cassette.recorded" || len(gotSecond.Payload) != 0 {
		t.Fatalf("delivered second event = %+v", gotSecond)
	}

	// Both events were acknowledged, so neither is redelivered.
	select {
	case extra := <-delivered:
		t.Fatalf("unexpected redelivery: %+v", extra)
	case <-time.After(350 * time.Millisecond):
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "mask-writers event subscriber")
}

func TestEventFanOutBetweenGroups(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedFresh
	groupA := make(chan queue.Event, 8)
	groupB := make(chan queue.Event, 8)
	cancelA, doneA := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group:        "group-a",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		groupA <- event
		return nil
	})
	cancelB, doneB := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group:        "group-b",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		groupB <- event
		return nil
	})

	events := []queue.Event{
		{ID: "fanout-1", Kind: "cassette.recorded", Payload: json.RawMessage(`{"trace_id":"trace-1"}`)},
		{ID: "fanout-2", Kind: "cassette.recorded", Payload: json.RawMessage(`{"trace_id":"trace-2"}`)},
	}
	for _, event := range events {
		mustPublishEvent(t, b, topic, event)
	}

	// Each group is an independent cursor: both receive every event once.
	for name, ch := range map[string]chan queue.Event{"group-a": groupA, "group-b": groupB} {
		for _, want := range events {
			got := awaitValue(t, ch, 5*time.Second, name+" fan-out delivery")
			if got.ID != want.ID || got.Kind != want.Kind || string(got.Payload) != string(want.Payload) {
				t.Fatalf("%s delivered %+v, want %+v", name, got, want)
			}
		}
		select {
		case extra := <-ch:
			t.Fatalf("%s received an unexpected extra delivery: %+v", name, extra)
		case <-time.After(300 * time.Millisecond):
		}
	}

	info := eventStreamInfo(t, b, topic)
	if info.State.Consumers != 2 {
		t.Fatalf("event stream consumers = %d, want 2 (one per group)", info.State.Consumers)
	}
	for _, group := range []string{"group-a", "group-b"} {
		consumer := eventConsumerInfo(t, b, topic, group)
		if consumer.Config.Durable != eventConsumerName("trajecta", topic, group) {
			t.Errorf("group %s durable = %q, want %q", group, consumer.Config.Durable, eventConsumerName("trajecta", topic, group))
		}
		if consumer.Config.FilterSubject != "trajecta.event.cassette.recorded.fresh" {
			t.Errorf("group %s filter subject = %q", group, consumer.Config.FilterSubject)
		}
		if consumer.Config.AckPolicy != jetstream.AckExplicitPolicy {
			t.Errorf("group %s ack policy = %v, want AckExplicitPolicy", group, consumer.Config.AckPolicy)
		}
		if consumer.Config.DeliverPolicy != jetstream.DeliverAllPolicy {
			t.Errorf("group %s deliver policy = %v, want DeliverAllPolicy", group, consumer.Config.DeliverPolicy)
		}
		if consumer.Config.DeliverSubject != "" {
			t.Errorf("group %s deliver subject = %q, want pull consumer", group, consumer.Config.DeliverSubject)
		}
	}
	cancelA()
	cancelB()
	awaitExit(t, doneA, 3*time.Second, "group-a subscriber")
	awaitExit(t, doneB, 3*time.Second, "group-b subscriber")
}

func TestEventGroupWorkersCompete(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedBackfill
	const total = 8

	var mu sync.Mutex
	seen := make(map[string]int, total)
	handler := func(_ context.Context, event queue.Event) error {
		mu.Lock()
		seen[event.ID]++
		mu.Unlock()
		return nil
	}
	opts := queue.EventConsumeOptions{
		Group:        "shared-workers",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
		// Batch 1 makes it more likely both workers pull some events; the
		// assertion below never depends on the split.
		BatchPolicy: func() (int, time.Duration) { return 1, 0 },
	}
	cancelA, doneA := runEventSubscriber(t, b, topic, opts, handler)
	cancelB, doneB := runEventSubscriber(t, b, topic, opts, handler)

	for i := 0; i < total; i++ {
		mustPublishEvent(t, b, topic, queue.Event{
			ID:      fmt.Sprintf("comp-%d", i),
			Kind:    "cassette.recorded",
			Payload: json.RawMessage(`{"trace_id":"trace-comp"}`),
		})
	}
	waitFor(t, 10*time.Second, "all events handled by the shared group", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) == total
	})
	time.Sleep(200 * time.Millisecond) // catch a duplicate redelivery
	mu.Lock()
	for id, count := range seen {
		if count != 1 {
			t.Errorf("event %q handled %d times by group workers, want 1", id, count)
		}
	}
	mu.Unlock()

	info := eventStreamInfo(t, b, topic)
	if info.State.Consumers != 1 {
		t.Fatalf("event stream consumers = %d, want 1 for workers sharing a group", info.State.Consumers)
	}
	cancelA()
	cancelB()
	awaitExit(t, doneA, 3*time.Second, "shared group worker A")
	awaitExit(t, doneB, 3*time.Second, "shared group worker B")
}

// --- retry / terminal / panic / cancellation --------------------------------

func TestEventRetryAfterRedeliversAfterDelay(t *testing.T) {
	b := openTestBroker(t, Options{})
	attempts := make(chan time.Time, 8)
	var count atomic.Int32
	cancel, done := runEventSubscriber(t, b, queue.EventMaskAudit, queue.EventConsumeOptions{
		Group:        "retry-after",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		n := count.Add(1)
		attempts <- time.Now()
		if n == 1 {
			return queue.RetryAfter(errors.New("temporary"), 150*time.Millisecond)
		}
		return nil
	})

	mustPublishEvent(t, b, queue.EventMaskAudit, queue.Event{ID: "retry-1", Kind: "mask.audit"})
	firstAt := awaitValue(t, attempts, 5*time.Second, "first event attempt")
	secondAt := awaitValue(t, attempts, 5*time.Second, "event redelivery attempt")
	if gap := secondAt.Sub(firstAt); gap < 100*time.Millisecond {
		t.Fatalf("RetryAfter redelivered event after %s, want at least ~150ms", gap)
	}
	select {
	case at := <-attempts:
		t.Fatalf("unexpected third attempt at %v", at)
	case <-time.After(350 * time.Millisecond):
	}
	if got := count.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "retry-after event subscriber")
}

func TestEventPlainErrorRetriesWithShortDelay(t *testing.T) {
	b := openTestBroker(t, Options{})
	attempts := make(chan time.Time, 8)
	var count atomic.Int32
	cancel, done := runEventSubscriber(t, b, queue.EventCassetteRecordedFresh, queue.EventConsumeOptions{
		Group:        "plain-retry",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		n := count.Add(1)
		attempts <- time.Now()
		if n == 1 {
			return errors.New("database hiccup")
		}
		return nil
	})

	mustPublishEvent(t, b, queue.EventCassetteRecordedFresh, queue.Event{ID: "plain-1", Kind: "cassette.recorded"})
	firstAt := awaitValue(t, attempts, 5*time.Second, "first event attempt")
	secondAt := awaitValue(t, attempts, 5*time.Second, "short-delay event redelivery")
	if gap := secondAt.Sub(firstAt); gap < 100*time.Millisecond {
		t.Fatalf("plain error redelivered event after %s, want the short retry delay", gap)
	}
	select {
	case at := <-attempts:
		t.Fatalf("unexpected third attempt at %v", at)
	case <-time.After(350 * time.Millisecond):
	}
	if got := count.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "plain-retry event subscriber")
}

func TestEventTerminalErrorDropsAndLogs(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	delivered := make(chan queue.Event, 4)
	var calls atomic.Int32
	cancel, done := runEventSubscriber(t, b, queue.EventCassetteRecordedFresh, queue.EventConsumeOptions{
		Group:        "terminal",
		AckWait:      2 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		calls.Add(1)
		delivered <- event
		if event.ID == "terminal-1" {
			return queue.Terminal(errors.New("corrupt event"))
		}
		return nil
	})

	mustPublishEvent(t, b, queue.EventCassetteRecordedFresh, queue.Event{ID: "terminal-1", Kind: "cassette.recorded"})
	if got := awaitValue(t, delivered, 5*time.Second, "terminal event"); got.ID != "terminal-1" {
		t.Fatalf("delivered ID = %q, want terminal-1", got.ID)
	}
	// The group stays healthy after a terminal error: a later event is
	// processed, and the terminal event is never redelivered.
	mustPublishEvent(t, b, queue.EventCassetteRecordedFresh, queue.Event{ID: "healthy-1", Kind: "cassette.recorded"})
	if got := awaitValue(t, delivered, 5*time.Second, "event after terminal drop"); got.ID != "healthy-1" {
		t.Fatalf("delivered ID = %q, want healthy-1", got.ID)
	}
	select {
	case extra := <-delivered:
		t.Fatalf("terminal event was redelivered: %+v", extra)
	case <-time.After(450 * time.Millisecond):
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("handler calls = %d, want 2", got)
	}
	text := logs.String()
	if !strings.Contains(text, "terminal handler error") || !strings.Contains(text, "terminal-1") || !strings.Contains(text, "dropping event") {
		t.Fatalf("terminal event drop was not logged with the event id: %s", text)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "terminal event subscriber")
}

func TestEventPanicIsRecoveredAndRetried(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	delivered := make(chan queue.Event, 4)
	var attempts atomic.Int32
	cancel, done := runEventSubscriber(t, b, queue.EventMaskAudit, queue.EventConsumeOptions{
		Group:        "event-panic",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		if attempts.Add(1) == 1 {
			panic("event handler exploded")
		}
		delivered <- event
		return nil
	})

	mustPublishEvent(t, b, queue.EventMaskAudit, queue.Event{ID: "panic-1", Kind: "mask.audit"})
	if got := awaitValue(t, delivered, 5*time.Second, "event delivery after panic"); got.ID != "panic-1" {
		t.Fatalf("delivered event ID = %q, want panic-1", got.ID)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	text := logs.String()
	if !strings.Contains(text, "handler panicked") || !strings.Contains(text, "event handler exploded") || !strings.Contains(text, "redelivering event") {
		t.Fatalf("panic was not logged with the recovered value: %s", text)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "panicking event subscriber")
}

func TestEventContextCancelDoesNotAck(t *testing.T) {
	b := openTestBroker(t, Options{})
	mustPublishEvent(t, b, queue.EventMaskAudit, queue.Event{ID: "cancel-1", Kind: "mask.audit"})

	started := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- b.SubscribeEvent(ctx, queue.EventMaskAudit, queue.EventConsumeOptions{
			Group:        "event-cancel",
			AckWait:      2 * time.Second,
			MaxDeliver:   5,
			FetchTimeout: 150 * time.Millisecond,
		}, func(ctx context.Context, event queue.Event) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return ctx.Err()
		})
	}()

	awaitValue(t, started, 5*time.Second, "event handler to start")
	cancel()
	awaitExit(t, done, 3*time.Second, "cancelled event subscriber")

	// The interrupted event must still be available to a later subscriber in
	// the same group.
	redelivered := make(chan queue.Event, 1)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() {
		done2 <- b.SubscribeEvent(ctx2, queue.EventMaskAudit, queue.EventConsumeOptions{
			Group:        "event-cancel",
			AckWait:      2 * time.Second,
			MaxDeliver:   5,
			FetchTimeout: 150 * time.Millisecond,
		}, func(_ context.Context, event queue.Event) error {
			redelivered <- event
			return nil
		})
	}()
	got := awaitValue(t, redelivered, 5*time.Second, "redelivery of the cancelled event")
	if got.ID != "cancel-1" {
		t.Fatalf("redelivered event ID = %q, want cancel-1", got.ID)
	}
	cancel2()
	awaitExit(t, done2, 3*time.Second, "redelivering event subscriber")
}

func TestEventCancelExitsPromptlyWhileIdle(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- b.SubscribeEvent(ctx, queue.EventMaskAudit, queue.EventConsumeOptions{
			Group:        "event-idle",
			FetchTimeout: 5 * time.Second,
		}, func(context.Context, queue.Event) error { return nil })
	}()

	awaitEventConsumerInfo(t, b, queue.EventMaskAudit, "event-idle")
	// Leave the Fetch waiting on its 5s timeout, then cancel. The loop must
	// unblock from the context instead of waiting out FetchTimeout.
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	cancel()
	awaitExit(t, done, 2*time.Second, "idle event subscriber")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("SubscribeEvent took %s to exit after cancellation", elapsed)
	}
}

func TestSubscribeEventWithCancelledContextExitsNormally(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() {
		done <- b.SubscribeEvent(ctx, queue.EventMaskAudit, queue.EventConsumeOptions{
			Group:        "event-pre-cancelled",
			FetchTimeout: 150 * time.Millisecond,
		}, func(context.Context, queue.Event) error { return nil })
	}()
	awaitExit(t, done, 3*time.Second, "pre-cancelled event subscriber")
}

// --- pacing -----------------------------------------------------------------

func TestEventBatchPolicyPauseDelaysDelivery(t *testing.T) {
	b := openTestBroker(t, Options{})
	mustPublishEvent(t, b, queue.EventCassetteRecordedBackfill, queue.Event{
		ID:      "pause-1",
		Kind:    "cassette.recorded",
		Payload: json.RawMessage(`{"trace_id":"pause-trace","lane":"backfill"}`),
	})

	var policyCalls atomic.Int32
	secondPause := make(chan time.Time, 1)
	delivered := make(chan time.Time, 1)
	cancel, done := runEventSubscriber(t, b, queue.EventCassetteRecordedBackfill, queue.EventConsumeOptions{
		Group:        "backfill-pause",
		AckWait:      5 * time.Second,
		FetchTimeout: 200 * time.Millisecond,
		BatchPolicy: func() (int, time.Duration) {
			n := policyCalls.Add(1)
			if n <= 2 {
				if n == 2 {
					secondPause <- time.Now()
				}
				return 0, 60 * time.Millisecond
			}
			return 1, 0
		},
	}, func(context.Context, queue.Event) error {
		delivered <- time.Now()
		return nil
	})

	pauseAt := awaitValue(t, secondPause, 5*time.Second, "second paused event policy evaluation")
	deliveredAt := awaitValue(t, delivered, 5*time.Second, "event delivery after pause")
	if gap := deliveredAt.Sub(pauseAt); gap < 40*time.Millisecond {
		t.Fatalf("event delivered %s after a 60ms pause, want the pause to be honoured", gap)
	}
	if calls := policyCalls.Load(); calls < 3 {
		t.Fatalf("policy calls = %d, want at least 3 before delivery", calls)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "paused backfill event subscriber")
}

func TestEventBatchPolicyIntervalSleepsBetweenBatches(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedBackfill
	deliveredIDs := make(chan string, 4)
	deliveredAt := make(chan time.Time, 4)
	cancel, done := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group:        "backfill-interval",
		AckWait:      5 * time.Second,
		FetchTimeout: 100 * time.Millisecond,
		BatchPolicy:  func() (int, time.Duration) { return 1, 120 * time.Millisecond },
	}, func(_ context.Context, event queue.Event) error {
		deliveredIDs <- event.ID
		deliveredAt <- time.Now()
		return nil
	})

	mustPublishEvent(t, b, topic, queue.Event{ID: "batch-1", Kind: "cassette.recorded"})
	mustPublishEvent(t, b, topic, queue.Event{ID: "batch-2", Kind: "cassette.recorded"})

	if got := awaitValue(t, deliveredIDs, 5*time.Second, "first batch event"); got != "batch-1" {
		t.Fatalf("first delivery = %q, want batch-1", got)
	}
	firstAt := awaitValue(t, deliveredAt, 5*time.Second, "first batch timestamp")
	if got := awaitValue(t, deliveredIDs, 5*time.Second, "second batch event"); got != "batch-2" {
		t.Fatalf("second delivery = %q, want batch-2", got)
	}
	secondAt := awaitValue(t, deliveredAt, 5*time.Second, "second batch timestamp")
	if gap := secondAt.Sub(firstAt); gap < 80*time.Millisecond {
		t.Fatalf("second batch started %s after the first, want the 120ms interval to be honoured", gap)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "paced backfill event subscriber")
}

// --- identity / robustness ---------------------------------------------------

func TestEventDuplicateMessageIDIsDeduplicated(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.EventCassetteRecordedFresh
	event := queue.Event{
		ID:      "dup-1",
		Kind:    "cassette.recorded",
		Payload: json.RawMessage(`{"trace_id":"trace-dup"}`),
	}
	mustPublishEvent(t, b, topic, event)
	mustPublishEvent(t, b, topic, event)

	if info := eventStreamInfo(t, b, topic); info.State.Msgs != 1 {
		t.Fatalf("event stream holds %d messages after publishing the same ID twice, want 1", info.State.Msgs)
	}

	delivered := make(chan queue.Event, 4)
	cancel, done := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group:        "dedupe",
		AckWait:      5 * time.Second,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		delivered <- event
		return nil
	})
	if got := awaitValue(t, delivered, 5*time.Second, "deduplicated event"); got.ID != "dup-1" {
		t.Fatalf("delivered event ID = %q, want dup-1", got.ID)
	}
	select {
	case extra := <-delivered:
		t.Fatalf("duplicate event ID was delivered twice: %+v", extra)
	case <-time.After(350 * time.Millisecond):
	}
	mustPublishEvent(t, b, topic, queue.Event{ID: "dup-2", Kind: "cassette.recorded"})
	if got := awaitValue(t, delivered, 5*time.Second, "event with a fresh ID"); got.ID != "dup-2" {
		t.Fatalf("delivered event ID = %q, want dup-2", got.ID)
	}
	cancel()
	awaitExit(t, done, 3*time.Second, "dedupe event subscriber")
}

func TestEventMalformedMessageIsDroppedOnce(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	topic := queue.EventCassetteRecordedFresh
	mustPublishEvent(t, b, topic, queue.Event{ID: "valid-1", Kind: "cassette.recorded"})
	subject, err := eventSubject(b.prefix, topic)
	if err != nil {
		t.Fatalf("eventSubject: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := b.js.Publish(ctx, subject, []byte("{not-json")); err != nil {
		t.Fatalf("publish malformed event: %v", err)
	}

	delivered := make(chan queue.Event, 2)
	var calls atomic.Int32
	subCancel, done := runEventSubscriber(t, b, topic, queue.EventConsumeOptions{
		Group:        "malformed",
		AckWait:      5 * time.Second,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, event queue.Event) error {
		calls.Add(1)
		delivered <- event
		return nil
	})
	if got := awaitValue(t, delivered, 5*time.Second, "valid event after malformed one"); got.ID != "valid-1" {
		t.Fatalf("delivered event ID = %q, want valid-1", got.ID)
	}
	time.Sleep(350 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("handler calls = %d, want 1 (malformed event must not reach the handler)", got)
	}
	if n := strings.Count(logs.String(), "dropping malformed event"); n != 1 {
		t.Fatalf("malformed event drop logged %d times, want 1: %s", n, logs.String())
	}
	subCancel()
	awaitExit(t, done, 3*time.Second, "malformed event subscriber")
}

func TestEventValidation(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()
	ok := func(context.Context, queue.Event) error { return nil }

	if err := b.PublishEvent(ctx, queue.EventTopic("bad topic"), queue.Event{Kind: "x"}); err == nil {
		t.Fatal("PublishEvent to an invalid topic succeeded, want error")
	}
	if err := b.PublishEvent(ctx, queue.EventTopic("wild*"), queue.Event{Kind: "x"}); err == nil {
		t.Fatal("PublishEvent to a wildcard topic succeeded, want error")
	}
	if err := b.PublishEvent(ctx, "", queue.Event{Kind: "x"}); err == nil {
		t.Fatal("PublishEvent to an empty topic succeeded, want error")
	}
	if err := b.PublishEvent(ctx, queue.EventMaskAudit, queue.Event{Kind: "x", Payload: json.RawMessage("{bad")}); err == nil {
		t.Fatal("PublishEvent with an invalid payload succeeded, want encode error")
	}
	if err := b.SubscribeEvent(ctx, queue.EventMaskAudit, queue.EventConsumeOptions{Group: "g"}, nil); err == nil {
		t.Fatal("SubscribeEvent with a nil handler succeeded, want error")
	}
	if err := b.SubscribeEvent(ctx, queue.EventMaskAudit, queue.EventConsumeOptions{}, ok); err == nil {
		t.Fatal("SubscribeEvent without a Group succeeded, want error")
	}
	if err := b.SubscribeEvent(ctx, queue.EventMaskAudit, queue.EventConsumeOptions{Group: "   "}, ok); err == nil {
		t.Fatal("SubscribeEvent with a blank Group succeeded, want error")
	}
	if err := b.SubscribeEvent(ctx, queue.EventTopic("bad topic"), queue.EventConsumeOptions{Group: "g"}, ok); err == nil {
		t.Fatal("SubscribeEvent on an invalid topic succeeded, want error")
	}
}

func TestEventSubscribeExitsOnCloseAndRejectsAfterClose(t *testing.T) {
	b, err := Open(context.Background(), Options{StoreDir: t.TempDir(), Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = b.Close(ctx)
	})

	mustPublishEvent(t, b, queue.EventMaskAudit, queue.Event{ID: "close-1", Kind: "mask.audit"})
	handlerStarted := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- b.SubscribeEvent(ctx, queue.EventMaskAudit, queue.EventConsumeOptions{
			Group:        "close-group",
			AckWait:      5 * time.Second,
			MaxDeliver:   5,
			FetchTimeout: 5 * time.Second,
		}, func(ctx context.Context, event queue.Event) error {
			handlerStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	awaitValue(t, handlerStarted, 5*time.Second, "event handler start")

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
	// Close unblocks the in-flight event handler through its context and lets
	// the subscription exit with a normal nil return.
	awaitExit(t, done, 3*time.Second, "event subscriber on Close")
	if err := b.PublishEvent(context.Background(), queue.EventMaskAudit, queue.Event{Kind: "mask.audit"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("PublishEvent after Close = %v, want ErrClosed", err)
	}
	if err := b.SubscribeEvent(context.Background(), queue.EventMaskAudit, queue.EventConsumeOptions{Group: "after-close"}, func(context.Context, queue.Event) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("SubscribeEvent after Close = %v, want ErrClosed", err)
	}
}
