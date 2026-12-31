package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

/*
 * The console's realtime socket.
 *
 * Every reading the pages used to poll now arrives as a push. There is one
 * socket per browser tab at GET /api/events/ws; the browser announces which
 * topics it is showing and the server sends a short message whenever one of
 * them changes. The message names the topic and carries no data, so a change
 * never re-serialises a page's worth of records and two tabs cannot disagree
 * about the shape of anything - they refetch what they already know how to
 * render, through the same HTTP endpoints they render it from today.
 *
 * Topics:
 *
 *   traffic - a request was indexed, parsed, or analysed
 *   events  - the runtime event feed changed
 *   system  - the host, process and database samples are due again, which is
 *             the one genuinely periodic reading in the console. It is sampled
 *             here, on one timer shared by every open tab, and only while a tab
 *             is actually showing it; a browser that is not on a system page
 *             cannot make the server read process and database statistics.
 *
 * The one message the browser sends is {"topics":["traffic","events"]}.
 *
 * Where traffic and events come from depends on the deployment. Without an
 * injected notifier the hub subscribes to the store's in-process change
 * notifications, which is the single-instance path. With a queue.Notifier the
 * hub instead subscribes to the shared notification bus while at least one tab
 * is connected; the serve-time store->notifier bridge is then the only store
 * subscriber, so a change is pushed once rather than twice. system is never
 * sourced from the notifier: it is sampled locally while a tab watches it.
 */

// realtimeSocketPath is the console socket. The browser authenticates it with
// the HttpOnly session cookie; the token never appears in the URL.
const realtimeSocketPath = "/api/events/ws"

const (
	realtimeTopicTraffic = "traffic"
	realtimeTopicEvents  = "events"
	realtimeTopicSystem  = "system"
)

// realtimeTopics is the set a client may subscribe to. An unknown topic in a
// subscribe message is dropped rather than answered with an error: the console
// ships a new topic with the server that publishes it, and a stale bundle should
// keep working instead of failing its whole connection.
var realtimeTopics = map[string]bool{
	realtimeTopicTraffic: true,
	realtimeTopicEvents:  true,
	realtimeTopicSystem:  true,
}

const (
	// realtimeSystemSampleInterval is the tick the system page's charts are
	// drawn at. It is five seconds because the page plots a five-minute trend
	// from the samples the server takes while a tab is watching, and a coarser
	// tick would draw a straight line through the spike a reader opened the page
	// to see. The tick only runs while a tab subscribes, so an unwatched server
	// samples nothing, and the PostgreSQL panels on that page only refetch while
	// they are the visible tab.
	realtimeSystemSampleInterval = 5 * time.Second
	realtimePingInterval         = 25 * time.Second
	realtimePongWait             = 70 * time.Second
	realtimeWriteWait            = 10 * time.Second
	realtimeMaxMessageSize       = 4 << 10
	// A WebSocket handshake authenticates once, but the connection must not
	// outlive the session lease that admitted it. Close it when the current
	// token's rolling renewal becomes due; the client performs an ordinary
	// authenticated HTTP check (which renews the cookie) and reconnects. The
	// fallback keeps a verifier without lease metadata bounded as well.
	realtimeReauthFallback = 5 * time.Minute
	realtimeCloseReauth    = 4001
)

var realtimeUpgrader = websocket.Upgrader{
	// The console is served from the same origin as the socket, including when a
	// reverse proxy terminates TLS. Browser handshakes carry Origin; reject a
	// cross-origin upgrade even when the session cookie would authenticate it.
	// Non-browser clients without Origin remain supported and still need auth.
	CheckOrigin: func(r *http.Request) bool {
		if strings.TrimSpace(r.Header.Get("Origin")) == "" {
			return true
		}
		return monitorRequestSameOrigin(r)
	},
}

// monitorRequestSameOrigin requires a browser Origin matching the external Host.
// A TLS-terminating reverse proxy must preserve Host. Forwarded headers are not
// trusted: this listener has no configured trusted-proxy boundary. Fetch Metadata
// also rejects same-site sibling origins (including a different scheme).
func monitorRequestSameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if len(r.Header.Values("Origin")) != 1 {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(r.Header.Get("Origin")))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if r.TLS != nil && u.Scheme != "https" {
		return false
	}
	// HTTP here can be the private hop behind an HTTPS terminator. Do not infer
	// the public scheme from untrusted X-Forwarded-Proto.
	return strings.EqualFold(u.Host, r.Host)
}

type realtimeHub struct {
	store    *store.Store
	notifier queue.Notifier

	// sampleInterval is a field rather than the constant so a test can drive the
	// one server-side timer without waiting half a minute for it.
	sampleInterval time.Duration

	mu       sync.Mutex
	clients  map[*realtimeClient]struct{}
	sampling bool
	// unsubscribe is non-nil exactly while a forwarding goroutine is reading the
	// store's change notifications, which is exactly while a tab is connected.
	// It is used only when no notifier was injected.
	unsubscribe func()
	// notifyCancel is non-nil exactly while the hub holds its traffic/events
	// subscriptions on the injected notifier, which is exactly while a tab is
	// connected. In this mode the hub never subscribes to the store directly:
	// the serve-time bridge is the one store->notifier path.
	notifyCancel context.CancelFunc
}

// newRealtimeHub builds the hub against a store and an optional shared
// notifier. The variadic parameter keeps the existing single-argument test
// callers working; a nil notifier selects the in-process store subscription.
func newRealtimeHub(st *store.Store, notifiers ...queue.Notifier) *realtimeHub {
	var notifier queue.Notifier
	if len(notifiers) > 0 {
		notifier = notifiers[0]
	}
	return &realtimeHub{
		store:          st,
		notifier:       notifier,
		clients:        map[*realtimeClient]struct{}{},
		sampleInterval: realtimeSystemSampleInterval,
	}
}

// publish fans one topic out to every client that subscribed to it.
func (h *realtimeHub) publish(topics ...string) {
	h.mu.Lock()
	targets := make(map[*realtimeClient][]string, len(h.clients))
	for client := range h.clients {
		for _, topic := range topics {
			if client.topics[topic] {
				targets[client] = append(targets[client], topic)
			}
		}
	}
	h.mu.Unlock()
	for client, matched := range targets {
		for _, topic := range matched {
			client.send(topic)
		}
	}
}

// add registers a client and, on the first one, starts forwarding store changes.
func (h *realtimeHub) add(client *realtimeClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[client] = struct{}{}
	h.syncForwardingLocked()
}

// remove deregisters a client, stopping the store subscription once the last tab
// is gone so an idle server holds no listener.
func (h *realtimeHub) remove(client *realtimeClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, client)
	h.syncForwardingLocked()
}

// syncForwardingLocked keeps the change subscription in step with the number of
// connected tabs: the injected notifier when there is one, otherwise the store's
// in-process changes. It is only ever called with h.mu held.
func (h *realtimeHub) syncForwardingLocked() {
	if len(h.clients) == 0 {
		h.stopForwardingLocked()
		return
	}
	if h.notifier != nil {
		h.startNotifierForwardingLocked()
		return
	}
	if h.unsubscribe == nil && h.store != nil {
		changes, unsubscribe := h.store.SubscribeChanges(64)
		h.unsubscribe = unsubscribe
		go func() {
			for topic := range changes {
				h.publish(topic)
			}
		}()
	}
}

// startNotifierForwardingLocked subscribes to the shared notification bus for
// the two externally produced topics. The subscription runs only while at least
// one tab is connected: with no subscribers the notifier drops notifications,
// and the hub keeps no backend subscription alive for nobody.
func (h *realtimeHub) startNotifierForwardingLocked() {
	if h.notifyCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.notifyCancel = cancel
	topics := []struct {
		notification queue.NotificationTopic
		realtime     string
	}{
		{queue.NotificationTraffic, realtimeTopicTraffic},
		{queue.NotificationEvents, realtimeTopicEvents},
	}
	for _, topic := range topics {
		topic := topic
		go h.forwardNotifications(ctx, topic.notification, topic.realtime)
	}
}

// forwardNotifications runs one notifier subscription until its context is
// cancelled. The subscribed topic decides which browser topic is published: a
// notification payload or envelope cannot widen the externally driven surface,
// and system is deliberately absent from the subscription list.
func (h *realtimeHub) forwardNotifications(ctx context.Context, topic queue.NotificationTopic, realtimeTopic string) {
	err := h.notifier.SubscribeNotify(ctx, topic, func(context.Context, queue.Notification) {
		h.publish(realtimeTopic)
	})
	if err != nil && ctx.Err() == nil {
		slog.Warn("Monitor realtime notification subscription stopped",
			"topic", string(topic), "error", err)
	}
}

// stopForwardingLocked releases whichever change source the hub is holding.
func (h *realtimeHub) stopForwardingLocked() {
	if h.notifyCancel != nil {
		cancel := h.notifyCancel
		h.notifyCancel = nil
		// Cancelling ends SubscribeNotify, which unsubscribes from the backend.
		cancel()
	}
	if h.unsubscribe != nil {
		unsubscribe := h.unsubscribe
		h.unsubscribe = nil
		// Closing the channel ends the forwarding goroutine, so a server with no
		// open console has no realtime work at all.
		unsubscribe()
	}
}

// setTopics replaces one client's subscription set and answers it with one push
// per subscribed topic.
//
// That first push is not an acknowledgement, it is the catch-up: signals are
// dropped when they cannot be delivered and the server only reports changes it
// publishes after the subscription exists, so a tab that subscribes while
// traffic is being recorded would otherwise have to wait for the next request to
// arrive before it saw any of it. Answering the subscription with its own topics
// means "fetch what you are showing now", which is what the tab does on connect
// anyway.
func (h *realtimeHub) setTopics(client *realtimeClient, topics []string) {
	h.mu.Lock()
	client.topics = map[string]bool{}
	subscribed := make([]string, 0, len(topics))
	for _, topic := range topics {
		if realtimeTopics[topic] && !client.topics[topic] {
			client.topics[topic] = true
			subscribed = append(subscribed, topic)
		}
	}
	// The system sample is the only topic the server produces on its own, so it
	// is the only one that needs a timer, and only while someone is watching.
	if h.hasTopicLocked(realtimeTopicSystem) {
		h.startSamplerLocked()
	}
	h.mu.Unlock()
	for _, topic := range subscribed {
		client.send(topic)
	}
}

func (h *realtimeHub) hasTopicLocked(topic string) bool {
	for client := range h.clients {
		if client.topics[topic] {
			return true
		}
	}
	return false
}

func (h *realtimeHub) startSamplerLocked() {
	if h.sampling {
		return
	}
	h.sampling = true
	go h.sampleLoop()
}

func (h *realtimeHub) sampleLoop() {
	ticker := time.NewTicker(h.sampleInterval)
	defer ticker.Stop()
	for range ticker.C {
		h.mu.Lock()
		active := h.hasTopicLocked(realtimeTopicSystem)
		if !active {
			// The last tab stopped reading system samples, so the timer stops with
			// it; the next subscription starts a new one.
			h.sampling = false
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		// Take the reading before publishing it: the host sample is what the
		// trend is made of, and the push is what makes the open tab fetch it.
		// Sampling here rather than in the subscriber means every tab on the
		// page draws the same series, and it is the reason the series exists at
		// all when the reader has only just opened the page.
		buildSystemHost(time.Now())
		h.publish(realtimeTopicSystem)
	}
}

type realtimeClient struct {
	hub  *realtimeHub
	conn *websocket.Conn
	// reauth is armed by the authenticated socket handler. The writer closes
	// the connection when it fires so a long-lived socket can never become an
	// indefinite lease on its own.
	reauth <-chan time.Time

	// mu guards out and closed. Every send to the socket goes through out, so
	// the single writer goroutine owns the connection - a websocket allows one
	// concurrent writer - and the closed flag is what makes a publish racing
	// with a disconnect impossible rather than merely unlikely.
	mu     sync.Mutex
	out    chan string
	closed bool

	// topics is guarded by the hub's mutex, not by mu, so a subscribe can be
	// resolved against the client set without taking two locks.
	topics map[string]bool
}

func (h *realtimeHub) newClient(conn *websocket.Conn) *realtimeClient {
	return &realtimeClient{hub: h, conn: conn, out: make(chan string, 16), topics: map[string]bool{}}
}

func (c *realtimeClient) send(topic string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.out <- topic:
	default:
		// A tab that cannot keep up with the signal loses the signal, not the
		// connection: the next change publishes the next one.
	}
}

func (c *realtimeClient) close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.out)
	}
	c.mu.Unlock()
}

// realtimeSocketAPIHandler upgrades one request into the realtime socket and
// serves it until the browser goes away.
func realtimeSocketAPIHandler(hub *realtimeHub) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		conn, err := realtimeUpgrader.Upgrade(w, r, nil)
		if err != nil {
			// Upgrade has already written the HTTP error.
			return
		}
		client := hub.newClient(conn)
		reauthAfter := realtimeReauthFallback
		if principal, ok := auth.PrincipalFromContext(r.Context()); ok && !principal.RenewAt.IsZero() {
			reauthAfter = time.Until(principal.RenewAt)
			if reauthAfter < 10*time.Millisecond {
				reauthAfter = 10 * time.Millisecond
			}
		}
		reauthTimer := time.NewTimer(reauthAfter)
		client.reauth = reauthTimer.C
		defer reauthTimer.Stop()
		hub.add(client)
		defer func() {
			hub.remove(client)
			client.close()
			_ = conn.Close()
		}()

		conn.SetReadLimit(realtimeMaxMessageSize)
		_ = conn.SetReadDeadline(time.Now().Add(realtimePongWait))
		conn.SetPongHandler(func(string) error {
			return conn.SetReadDeadline(time.Now().Add(realtimePongWait))
		})

		done := make(chan struct{})
		defer close(done)
		go client.writeLoop(done)
		client.readLoop()
	}
}

// readLoop consumes the browser's subscribe messages until the connection ends.
// The read deadline is what notices a browser that vanished without a close
// frame - a laptop that went to sleep, a network that dropped - and the pong
// handler extends it while the browser answers the pings.
func (c *realtimeClient) readLoop() {
	for {
		_, payload, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var message struct {
			Topics []string `json:"topics"`
		}
		if err := json.Unmarshal(payload, &message); err != nil {
			// A malformed frame is a client bug, not a reason to drop a working
			// connection; the subscription simply stays as it was.
			continue
		}
		if message.Topics != nil {
			c.hub.setTopics(c, message.Topics)
		}
	}
}

// writeLoop is the only writer on the connection: it interleaves the topic
// messages with the pings that keep the read deadline alive.
func (c *realtimeClient) writeLoop(done <-chan struct{}) {
	pings := time.NewTicker(realtimePingInterval)
	defer pings.Stop()
	for {
		select {
		case <-done:
			return
		case <-c.reauth:
			_ = c.conn.SetWriteDeadline(time.Now().Add(realtimeWriteWait))
			_ = c.conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(realtimeCloseReauth, "session reauthentication required"),
				time.Now().Add(realtimeWriteWait),
			)
			// Closing the transport wakes readLoop; the handler then removes the
			// client from the hub and stops the shared store subscription.
			_ = c.conn.Close()
			return
		case topic, ok := <-c.out:
			if !ok {
				return
			}
			payload, err := json.Marshal(map[string]string{"topic": topic})
			if err != nil {
				continue
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(realtimeWriteWait))
			if err := c.conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		case <-pings.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(realtimeWriteWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
