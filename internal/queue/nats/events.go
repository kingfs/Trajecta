package natsqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kingfs/Trajecta/internal/queue"
)

const (
	// eventSubjectInfix and eventStreamInfix separate event streams from work
	// queues in both the subject tree and the JetStream namespace. Notifications
	// use their own "notify" infix and never create a stream.
	eventSubjectInfix = "event"
	eventStreamInfix  = "event"

	// eventStreamMaxAge bounds how long an event stays replayable for a group
	// that joins later. Events are durable facts, not an unbounded log: seven
	// days covers a restarted or briefly offline subscriber without letting a
	// topic grow forever when a producer outpaces its consumers.
	eventStreamMaxAge = 7 * 24 * time.Hour
)

// eventSubject returns the NATS subject for an event topic. Dots in the topic
// stay dotted in the subject so a deployment can filter by sub-topic; the
// leading "event" token keeps events out of the work-queue subject space.
func eventSubject(prefix string, topic queue.EventTopic) (string, error) {
	if err := validateEventTopic(topic); err != nil {
		return "", err
	}
	return prefix + "." + eventSubjectInfix + "." + string(topic), nil
}

// eventStreamName derives the per-topic JetStream Limits stream name. Dots in
// the topic become underscores; the "_event_" infix keeps the name disjoint
// from work-queue stream names.
func eventStreamName(prefix string, topic queue.EventTopic) string {
	token := strings.ReplaceAll(string(topic), ".", "_")
	return prefix + "_" + eventStreamInfix + "_" + sanitizeName(token)
}

// eventConsumerName derives the durable consumer name for one subscriber group
// on an event stream. The stream name is part of the durable name, so groups
// on different topics or deployments cannot collide; workers sharing a Group
// join the same durable consumer and compete for events.
func eventConsumerName(prefix string, topic queue.EventTopic, group string) string {
	token := sanitizeName(group)
	if token == "" {
		token = "group"
	}
	return eventStreamName(prefix, topic) + "_" + boundName(token, maxDurableToken)
}

func validateEventTopic(topic queue.EventTopic) error {
	return validateTopic(queue.Topic(topic))
}

// PublishEvent durably appends one event to the topic's Limits stream. A
// non-empty Event.ID becomes the Nats-Msg-Id header so JetStream suppresses
// duplicates within its duplicate window, matching Publish for tasks.
func (b *Broker) PublishEvent(ctx context.Context, topic queue.EventTopic, event queue.Event) error {
	if b.closed.Load() {
		return ErrClosed
	}
	subject, err := eventSubject(b.prefix, topic)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("queue/nats: encode event: %w", err)
	}
	publishCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		publishCtx, cancel = context.WithTimeout(ctx, publishTimeout)
		defer cancel()
	}
	if err := b.ensureEventStream(publishCtx, topic); err != nil {
		return fmt.Errorf("queue/nats: prepare event stream for topic %q: %w", topic, err)
	}
	natsMsg := &nats.Msg{Subject: subject, Data: payload}
	if event.ID != "" {
		natsMsg.Header = nats.Header{}
		natsMsg.Header.Set(jetstream.MsgIDHeader, event.ID)
	}
	if _, err := b.js.PublishMsg(publishCtx, natsMsg); err != nil {
		if b.closed.Load() {
			return ErrClosed
		}
		return fmt.Errorf("queue/nats: publish event to topic %q: %w", topic, err)
	}
	return nil
}

// SubscribeEvent consumes an event topic as one durable consumer group until
// ctx is cancelled or the broker is closed. Every distinct Group gets its own
// durable consumer and therefore its own copy of every event (fan-out); calls
// that share a Group pull from the same consumer and compete for events.
//
// AckWait, MaxDeliver, FetchTimeout, BatchPolicy and handler error semantics
// match Consume for tasks, including the in-flight heartbeat and context
// cancellation rules. See queue.EventConsumeOptions and queue.EventHandler.
func (b *Broker) SubscribeEvent(ctx context.Context, topic queue.EventTopic, opts queue.EventConsumeOptions, handler queue.EventHandler) error {
	if handler == nil {
		return errors.New("queue/nats: event handler is required")
	}
	group := strings.TrimSpace(opts.Group)
	if group == "" {
		return errors.New("queue/nats: EventConsumeOptions.Group is required")
	}
	if b.closed.Load() {
		return ErrClosed
	}

	ackWait := opts.AckWait
	if ackWait <= 0 {
		ackWait = defaultAckWait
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
		batchPolicy = func() (int, time.Duration) { return defaultBatchSize, 0 }
	}

	consumer, err := b.ensureEventConsumer(ctx, topic, group, ackWait, maxDeliver)
	if err != nil {
		// A subscriber stopped while still starting up is a normal shutdown;
		// SubscribeEvent after Close is rejected at the entry check above.
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) || b.closed.Load() {
			return nil
		}
		return err
	}

	// runCtx is cancelled by both the caller's ctx and Close, so an in-flight
	// handler wakes up during shutdown and the loop can exit without waiting
	// out the current Fetch timeout.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-b.closedCh:
			cancel()
		case <-runCtx.Done():
		}
	}()

	logger := b.logger.With("event_topic", string(topic), "group", group)
	heartbeatInterval := heartbeatIntervalFor(ackWait)
	return b.consumeLoop(runCtx, logger, consumer, fetchTimeout, batchPolicy, func(ctx context.Context, logger *slog.Logger, jm jetstream.Msg) {
		b.handleEvent(ctx, logger, jm, handler, heartbeatInterval)
	})
}

func (b *Broker) ensureEventStream(ctx context.Context, topic queue.EventTopic) error {
	subject, err := eventSubject(b.prefix, topic)
	if err != nil {
		return err
	}
	b.streamMu.Lock()
	defer b.streamMu.Unlock()
	if _, ok := b.eventStreams[topic]; ok {
		return nil
	}
	// CreateOrUpdateStream keeps Open/Publish idempotent across restarts and
	// updates the bounded MaxAge if a deployment changes it. LimitsPolicy lets
	// several independent durable consumers each read the whole stream.
	if _, err := b.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      eventStreamName(b.prefix, topic),
		Subjects:  []string{subject},
		Retention: jetstream.LimitsPolicy,
		Storage:   jetstream.FileStorage,
		MaxAge:    eventStreamMaxAge,
	}); err != nil {
		return err
	}
	b.eventStreams[topic] = struct{}{}
	return nil
}

func (b *Broker) ensureEventConsumer(ctx context.Context, topic queue.EventTopic, group string, ackWait time.Duration, maxDeliver int) (jetstream.Consumer, error) {
	subject, err := eventSubject(b.prefix, topic)
	if err != nil {
		return nil, err
	}
	setupCtx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	if err := b.ensureEventStream(setupCtx, topic); err != nil {
		return nil, fmt.Errorf("queue/nats: prepare event stream for topic %q: %w", topic, err)
	}
	cfg := jetstream.ConsumerConfig{
		Durable:       eventConsumerName(b.prefix, topic, group),
		FilterSubject: subject,
		// Explicit acks give every group its own cursor over the stream.
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
		MaxDeliver:    maxDeliver,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	}
	// Serialise consumer creation so two workers in one group starting at once
	// do not race the create/update request; a durable consumer can have
	// several pullers.
	b.consumerMu.Lock()
	defer b.consumerMu.Unlock()
	consumer, err := b.js.CreateOrUpdateConsumer(setupCtx, eventStreamName(b.prefix, topic), cfg)
	if err != nil {
		return nil, fmt.Errorf("queue/nats: prepare event consumer %q: %w", cfg.Durable, err)
	}
	return consumer, nil
}

// handleEvent decodes one event delivery and applies the same error semantics
// as a task message. A malformed envelope is dropped once rather than
// redelivered forever.
func (b *Broker) handleEvent(ctx context.Context, logger *slog.Logger, jm jetstream.Msg, handler queue.EventHandler, heartbeatInterval time.Duration) {
	var event queue.Event
	if err := json.Unmarshal(jm.Data(), &event); err != nil {
		logger.Error("queue: dropping malformed event", "error", err)
		ack(logger, jm)
		return
	}
	stopHeartbeat := startHeartbeat(ctx, jm, heartbeatInterval)
	panicValue, stack, err := invokeHandler(ctx, handler, event)
	stopHeartbeat()
	fields := []any{
		"event_id", event.ID,
		"kind", event.Kind,
	}
	finishDelivery(ctx, logger, jm, fields, "event", err, panicValue, stack)
}
