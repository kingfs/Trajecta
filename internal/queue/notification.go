package queue

import (
	"context"
	"encoding/json"
)

// NotificationTopic names an ephemeral change signal. Notifications are not
// durable and are not addressed to one worker: they are broadcast to whoever is
// listening right now and dropped when nobody is. A browser that reconnects
// refetches the current state from the HTTP API; it never expects a missed
// notification to be replayed.
type NotificationTopic string

const (
	NotificationTraffic NotificationTopic = "traffic"
	NotificationEvents  NotificationTopic = "events"
	NotificationSystem  NotificationTopic = "system"
)

// Notification is a change signal. Payload is optional; the browser uses only
// the topic and refetches. It exists so a future producer can add a small safe
// hint without changing the envelope.
type Notification struct {
	Topic   NotificationTopic `json:"topic"`
	Payload json.RawMessage   `json:"payload,omitempty"`
}

// NotificationHandler receives one notification. It must not block: a slow
// consumer loses notifications rather than applying backpressure to the writer
// that produced them.
type NotificationHandler func(ctx context.Context, notification Notification)

// Notifier is the ephemeral broadcast contract. It is intentionally separate
// from EventBus:
//
//   - a notification is dropped when no subscriber is connected;
//   - every subscriber on the topic gets a copy (fan-out, not a consumer group);
//   - delivery is at-most-once and needs no acknowledgement or ledger.
type Notifier interface {
	Notify(ctx context.Context, notification Notification) error
	SubscribeNotify(ctx context.Context, topic NotificationTopic, handler NotificationHandler) error
}
