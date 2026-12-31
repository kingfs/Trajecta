package natsqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/nats-io/nats.go"

	"github.com/kingfs/Trajecta/internal/queue"
)

const (
	// notifySubjectInfix keeps notification subjects out of both the work-queue
	// (<prefix>.<topic>) and event (<prefix>.event.<topic>) subject spaces.
	notifySubjectInfix = "notify"

	// notifyBufferSize bounds how many notifications one subscriber may fall
	// behind before new ones are dropped. Notifications are change signals: a
	// slow web socket loses a signal and refetches state, it never applies
	// backpressure to the producer.
	notifyBufferSize = 64
)

func validateNotificationTopic(topic queue.NotificationTopic) error {
	return validateTopic(queue.Topic(topic))
}

// notifySubject returns the Core NATS subject for a notification topic.
func notifySubject(prefix string, topic queue.NotificationTopic) (string, error) {
	if err := validateNotificationTopic(topic); err != nil {
		return "", err
	}
	return prefix + "." + notifySubjectInfix + "." + string(topic), nil
}

// Notify publishes an ephemeral notification on Core NATS. It never touches
// JetStream: when no subscriber is connected the broker discards the message
// and Notify still succeeds, because a missed notification carries no state.
// Notify returns once the server has processed the publish so callers can rely
// on a subscriber that was already listening seeing the signal.
func (b *Broker) Notify(ctx context.Context, notification queue.Notification) error {
	if b.closed.Load() {
		return ErrClosed
	}
	subject, err := notifySubject(b.prefix, notification.Topic)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(notification)
	if err != nil {
		return fmt.Errorf("queue/nats: encode notification: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	publishCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		publishCtx, cancel = context.WithTimeout(ctx, publishTimeout)
		defer cancel()
	}
	if err := b.nc.Publish(subject, payload); err != nil {
		if b.closed.Load() {
			return ErrClosed
		}
		return fmt.Errorf("queue/nats: publish notification on topic %q: %w", notification.Topic, err)
	}
	// Core NATS publishes asynchronously; flushing makes the call observe
	// ctx cancellation and lets Notify return once the PUB was accepted.
	if err := b.nc.FlushWithContext(publishCtx); err != nil {
		if b.closed.Load() {
			return ErrClosed
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("queue/nats: publish notification on topic %q: %w", notification.Topic, err)
	}
	return nil
}

// SubscribeNotify listens for notifications on one topic until ctx is
// cancelled or the broker is closed. Core NATS delivers a copy to every
// subscriber (fan-out, not a consumer group). The subscription callback never
// blocks: when a subscriber falls more than notifyBufferSize notifications
// behind, the excess is dropped on the floor rather than applying backpressure
// to Notify or to the other subscribers.
func (b *Broker) SubscribeNotify(ctx context.Context, topic queue.NotificationTopic, handler queue.NotificationHandler) error {
	if handler == nil {
		return errors.New("queue/nats: notification handler is required")
	}
	if b.closed.Load() {
		return ErrClosed
	}
	subject, err := notifySubject(b.prefix, topic)
	if err != nil {
		return err
	}

	// runCtx is cancelled by the caller's ctx and by Close, so the handler and
	// the wait loop both observe shutdown promptly.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-b.closedCh:
			cancel()
		case <-runCtx.Done():
		}
	}()

	logger := b.logger.With("notify_topic", string(topic))
	deliveries := make(chan queue.Notification, notifyBufferSize)
	sub, err := b.nc.Subscribe(subject, func(msg *nats.Msg) {
		var notification queue.Notification
		if err := json.Unmarshal(msg.Data, &notification); err != nil {
			logger.Error("queue: dropping malformed notification", "error", err)
			return
		}
		select {
		case <-runCtx.Done():
		case deliveries <- notification:
		default:
			logger.Debug("queue: slow notification subscriber; dropping notification",
				"topic", string(topic))
		}
	})
	if err != nil {
		if b.closed.Load() {
			return ErrClosed
		}
		return fmt.Errorf("queue/nats: subscribe to notification topic %q: %w", topic, err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	// Flush the subscription registration before blocking so a Notify that
	// starts right after SubscribeNotify is called cannot race ahead of the
	// subscription. FlushWithContext requires a bounded context of its own.
	flushCtx, flushCancel := context.WithTimeout(runCtx, setupTimeout)
	err = b.nc.FlushWithContext(flushCtx)
	flushCancel()
	if err != nil {
		if b.stopping(runCtx) {
			return nil
		}
		return fmt.Errorf("queue/nats: subscribe to notification topic %q: %w", topic, err)
	}

	for {
		select {
		case <-runCtx.Done():
			return nil
		case notification := <-deliveries:
			invokeNotificationHandler(runCtx, logger, handler, notification)
		}
	}
}

// invokeNotificationHandler isolates a panicking notification handler so one
// bad callback cannot tear down the subscriber (or the process).
func invokeNotificationHandler(ctx context.Context, logger *slog.Logger, handler queue.NotificationHandler, notification queue.Notification) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.Error("queue: notification handler panicked",
				"panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
		}
	}()
	handler(ctx, notification)
}
