package memory

import (
	"context"
	"errors"

	"github.com/kingfs/Trajecta/internal/queue"
)

// Notify fans notification out to every subscriber currently connected on its
// topic without blocking. A notification with no subscriber is dropped, and a
// subscriber whose buffer is full loses the notification rather than applying
// backpressure. Notifications are never stored or replayed.
func (b *Broker) Notify(ctx context.Context, notification queue.Notification) error {
	if b.closed.Load() {
		return ErrClosed
	}
	if err := validateTopic("notification", string(notification.Topic)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return ErrClosed
	}
	topic := b.notifies[notification.Topic]
	if topic == nil || len(topic.subs) == 0 {
		// No subscriber is connected: the notification is dropped.
		return nil
	}
	for sub := range topic.subs {
		// Each subscriber gets its own payload copy so one handler cannot
		// mutate the bytes delivered to another.
		delivered := cloneNotification(notification)
		select {
		case sub.ch <- delivered:
		default:
			// The subscriber's handler is behind; drop at-most-once rather
			// than blocking the producer.
			b.logger.Debug("queue/memory: dropping notification for slow subscriber",
				"topic", string(notification.Topic))
		}
	}
	return nil
}

// SubscribeNotify registers handler for topic and blocks until ctx is
// cancelled, the broker is closed, or handler processing returns for the last
// time. The handler is called sequentially for that subscriber and receives a
// context that is cancelled on shutdown. It must not block; notifications
// arriving while it is busy fill the buffer and are then dropped.
func (b *Broker) SubscribeNotify(ctx context.Context, topic queue.NotificationTopic, handler queue.NotificationHandler) error {
	if handler == nil {
		return errors.New("queue/memory: notification handler is required")
	}
	if b.closed.Load() {
		return ErrClosed
	}
	if err := validateTopic("notification", string(topic)); err != nil {
		return err
	}

	sub := &notifySubscriber{ch: make(chan queue.Notification, b.notifyBuffer)}
	b.mu.Lock()
	if b.closed.Load() {
		b.mu.Unlock()
		return ErrClosed
	}
	state := b.notifies[topic]
	if state == nil {
		state = &notifyTopic{subs: make(map[*notifySubscriber]struct{})}
		b.notifies[topic] = state
	}
	state.subs[sub] = struct{}{}
	b.mu.Unlock()
	defer b.unsubscribeNotify(topic, sub)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-b.closedCh:
			cancel()
		case <-runCtx.Done():
		}
	}()

	for {
		if runCtx.Err() != nil {
			return nil
		}
		select {
		case <-runCtx.Done():
			return nil
		case notification := <-sub.ch:
			// Do not hand buffered notifications to the handler once shutdown
			// has started; the consumer is exiting and delivery is best-effort.
			if runCtx.Err() != nil {
				return nil
			}
			panicValue, stack := invokeNotificationHandler(runCtx, handler, notification)
			if panicValue != nil {
				b.logger.Error("queue/memory: notification handler panicked",
					"topic", string(topic), "panic", panicValue, "stack", string(stack))
			}
		}
	}
}

func (b *Broker) unsubscribeNotify(topic queue.NotificationTopic, sub *notifySubscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.notifies[topic]
	if state == nil {
		return
	}
	delete(state.subs, sub)
	if len(state.subs) == 0 {
		delete(b.notifies, topic)
	}
}

func cloneNotification(notification queue.Notification) queue.Notification {
	clone := notification
	if notification.Payload != nil {
		clone.Payload = append([]byte(nil), notification.Payload...)
	}
	return clone
}
