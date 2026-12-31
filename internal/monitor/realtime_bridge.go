package monitor

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

const (
	// storeNotificationBridgeBuffer is the store's change-subscription buffer.
	// The store's notify path is already non-blocking and drops when this is
	// full, so a stalled bridge can never slow a database write.
	storeNotificationBridgeBuffer = 64
	// storeNotificationPublishTimeout bounds one notifier publish. A change
	// signal is idempotent and refetch-driven, so giving up on a slow publish is
	// better than stalling the bridge and dropping newer signals behind it.
	storeNotificationPublishTimeout = 2 * time.Second
)

// storeChangeNotificationTopic maps the store's in-process change topics onto
// the shared notification topics. Only traffic and events cross the boundary:
// system samples are produced locally by the WebSocket hub on its own timer and
// must never be published into the shared bus.
func storeChangeNotificationTopic(topic string) (queue.NotificationTopic, bool) {
	switch topic {
	case store.ChangeTraffic:
		return queue.NotificationTraffic, true
	case store.ChangeEvents:
		return queue.NotificationEvents, true
	default:
		return "", false
	}
}

// RunStoreNotificationBridge forwards the store's local traffic and events
// change notifications to notifier until ctx is cancelled. It is the serve-time
// glue between single-instance store writes and the shared notification bus:
// the Monitor WebSocket hub built with RouteOptions.RealtimeNotifications
// subscribes to the notifier, while this bridge is the only subscriber to
// store.SubscribeChanges, so each change is delivered once.
//
// Publishing is best-effort. The store drops a change when its subscription
// buffer is full and every publish is bounded by a short timeout, because a
// notification only wakes browsers to refetch and a missed one carries no
// state. Errors other than shutdown are logged. A nil store or notifier makes
// the call a no-op.
//
// Only traffic and events are bridged. system stays local to the realtime hub's
// connection sampler and is never sent through the notifier.
func RunStoreNotificationBridge(ctx context.Context, st *store.Store, notifier queue.Notifier) {
	if st == nil || notifier == nil {
		return
	}
	changes, unsubscribe := st.SubscribeChanges(storeNotificationBridgeBuffer)
	defer unsubscribe()
	forwardStoreChanges(ctx, notifier, changes)
}

// StartStoreNotificationBridge is RunStoreNotificationBridge for callers that
// want a stop function instead of owning a goroutine. The store subscription is
// already registered when Start returns, so a write made immediately afterwards
// cannot race past the bridge. The returned function is idempotent and waits for
// the bridge goroutine to exit; cancelling ctx stops the bridge and releases the
// store subscription as well. A nil store or notifier returns a no-op stop
// function.
func StartStoreNotificationBridge(ctx context.Context, st *store.Store, notifier queue.Notifier) func() {
	if st == nil || notifier == nil {
		return func() {}
	}
	runCtx, cancel := context.WithCancel(ctx)
	changes, unsubscribe := st.SubscribeChanges(storeNotificationBridgeBuffer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// The subscription is released whenever the loop exits, including a
		// parent-context cancellation where the caller never calls stop.
		defer unsubscribe()
		forwardStoreChanges(runCtx, notifier, changes)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			// Cancelling ends the forwarding loop (and any in-flight publish);
			// waiting guarantees no publish or store subscription outlives the
			// stop.
			cancel()
			<-done
		})
	}
}

func forwardStoreChanges(ctx context.Context, notifier queue.Notifier, changes <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case topic, ok := <-changes:
			if !ok {
				return
			}
			notificationTopic, ok := storeChangeNotificationTopic(topic)
			if !ok {
				continue
			}
			publishCtx, cancel := context.WithTimeout(ctx, storeNotificationPublishTimeout)
			err := notifier.Notify(publishCtx, queue.Notification{Topic: notificationTopic})
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("Monitor notification bridge could not publish store change",
					"topic", string(notificationTopic), "error", err)
			}
		}
	}
}
