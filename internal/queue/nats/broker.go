// Package natsqueue implements queue.Broker on top of NATS JetStream.
//
// One JetStream WorkQueue stream per topic holds the messages and one durable
// explicit-ack pull consumer per worker name drains it. The backend can run an
// embedded nats-server in process (DontListen, JetStream file storage in
// StoreDir, in-process connection; no TCP port is opened) or connect to an
// external NATS deployment. Both modes share the same stream/consumer naming,
// creation, publishing and consumption logic.
package natsqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kingfs/Trajecta/internal/queue"
)

const (
	modeEmbedded = "embedded"
	modeExternal = "external"

	defaultStreamPrefix = "trajecta"

	defaultAckWait       = 2 * time.Minute
	defaultMaxDeliver    = 10
	defaultFetchTimeout  = time.Second
	defaultBatchSize     = 10
	defaultPauseInterval = 250 * time.Millisecond
	defaultRetryDelay    = 200 * time.Millisecond

	// minHeartbeatInterval keeps an aggressively small AckWait (mostly in
	// tests) from starting a busy ticker; every real AckWait is much larger.
	minHeartbeatInterval = 10 * time.Millisecond

	embeddedReadyTimeout = 15 * time.Second
	connectTimeout       = 5 * time.Second
	setupTimeout         = 15 * time.Second
	publishTimeout       = 10 * time.Second
	fetchFailureBackoff  = 250 * time.Millisecond
	queueStatsTimeout    = 2 * time.Second

	// Generated names stay well below NATS limits. Both are enforced by
	// boundName so an oversized caller value cannot make stream creation fail.
	maxPrefixLength = 64
	maxDurableToken = 64
)

// ErrClosed is returned when Publish or Consume is called on a closed broker.
var ErrClosed = errors.New("queue/nats: broker is closed")

// Options configures Open.
type Options struct {
	// Mode selects the backend: "embedded" (the empty value and its alias
	// "embed") or "external" (alias "nats").
	Mode string
	// StoreDir is the embedded JetStream file store. It is required in
	// embedded mode, created with 0700 when missing, and must be on a
	// persistent filesystem if queued work should survive a restart.
	StoreDir string
	// URL is the external NATS URL (required in external mode).
	URL string
	// CredsFile is an optional NATS credentials file for external mode.
	CredsFile string
	// TLSCA is an optional CA bundle for external mode.
	TLSCA string
	// StreamPrefix namespaces streams and durable consumers in a shared NATS
	// account. Empty means "trajecta"; characters outside [A-Za-z0-9_] are
	// normalised to '_'.
	StreamPrefix string
	// ServerName optionally names the embedded nats-server.
	ServerName string
	// Logger receives queue warnings/errors. Nil means slog.Default().
	Logger *slog.Logger
}

// Broker is a queue.Broker backed by JetStream work queues.
type Broker struct {
	logger *slog.Logger
	prefix string

	nc  *nats.Conn
	js  jetstream.JetStream
	srv *server.Server

	closed   atomic.Bool
	closedCh chan struct{} // closed once by Close to unblock consumers

	closeOnce sync.Once
	closeErr  error

	streamMu sync.Mutex
	streams  map[queue.Topic]struct{}

	consumerMu sync.Mutex
}

// Compile-time check that *Broker satisfies the shared contract.
var _ queue.Broker = (*Broker)(nil)

// Compile-time check that *Broker can feed the Monitor's queue view.
var _ queue.StatsProvider = (*Broker)(nil)

// knownTopics are the queues prepared eagerly by Open. Any other valid topic is
// prepared lazily on first use so the backend stays a general work queue.
var knownTopics = [...]queue.Topic{
	queue.TopicParseFresh,
	queue.TopicParseBackfill,
	queue.TopicAnalysis,
}

// Open connects to (or starts) the NATS backend and prepares the known work
// queues. The returned Broker owns its connection and, in embedded mode, the
// in-process server; call Close to release them.
func Open(ctx context.Context, opts Options) (*Broker, error) {
	mode, err := normalizeMode(opts.Mode)
	if err != nil {
		return nil, err
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	b := &Broker{
		logger:   logger,
		prefix:   normalizePrefix(opts.StreamPrefix),
		closedCh: make(chan struct{}),
		streams:  make(map[queue.Topic]struct{}, len(knownTopics)),
	}
	cleanup := func() {
		if b.nc != nil {
			b.nc.Close()
		}
		if b.srv != nil {
			b.srv.Shutdown()
			b.srv.WaitForShutdown()
		}
	}

	switch mode {
	case modeEmbedded:
		if strings.TrimSpace(opts.StoreDir) == "" {
			return nil, errors.New("queue/nats: embedded mode requires Options.StoreDir")
		}
		if err := os.MkdirAll(opts.StoreDir, 0o700); err != nil {
			return nil, fmt.Errorf("queue/nats: create embedded store directory: %w", err)
		}
		serverOpts := &server.Options{
			DontListen: true,
			JetStream:  true,
			StoreDir:   opts.StoreDir,
			NoSigs:     true,
			NoLog:      true,
		}
		if name := strings.TrimSpace(opts.ServerName); name != "" {
			serverOpts.ServerName = name
		}
		srv, err := server.NewServer(serverOpts)
		if err != nil {
			return nil, fmt.Errorf("queue/nats: create embedded server: %w", err)
		}
		b.srv = srv
		go srv.Start()
		if !srv.ReadyForConnections(embeddedReadyTimeout) {
			cleanup()
			return nil, fmt.Errorf("queue/nats: embedded server not ready after %s", embeddedReadyTimeout)
		}
		// An in-process connection bypasses TCP entirely: the server has
		// DontListen set, so no port is bound anywhere.
		nc, err := nats.Connect("", nats.InProcessServer(srv), nats.Timeout(connectTimeout), nats.NoReconnect())
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("queue/nats: connect to embedded server: %w", err)
		}
		b.nc = nc
	case modeExternal:
		url := strings.TrimSpace(opts.URL)
		if url == "" {
			return nil, errors.New("queue/nats: external mode requires Options.URL")
		}
		connectOpts := []nats.Option{
			nats.Timeout(connectTimeout),
			nats.Name("trajecta-queue"),
		}
		if creds := strings.TrimSpace(opts.CredsFile); creds != "" {
			connectOpts = append(connectOpts, nats.UserCredentials(creds))
		}
		if ca := strings.TrimSpace(opts.TLSCA); ca != "" {
			connectOpts = append(connectOpts, nats.RootCAs(ca))
		}
		// A failed initial connect fails immediately (RetryOnFailedConnect is
		// off by default), so a misconfigured external URL cannot hang serve
		// startup in an endless retry loop.
		nc, err := nats.Connect(url, connectOpts...)
		if err != nil {
			return nil, fmt.Errorf("queue/nats: connect to external NATS: %w", err)
		}
		b.nc = nc
	}

	js, err := jetstream.New(b.nc)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("queue/nats: create JetStream client: %w", err)
	}
	b.js = js

	setupCtx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	for _, topic := range knownTopics {
		if err := b.ensureStream(setupCtx, topic); err != nil {
			cleanup()
			return nil, fmt.Errorf("queue/nats: prepare stream for topic %q: %w", topic, err)
		}
	}
	return b, nil
}

// Publish serialises msg to JSON and stores it on the topic's work queue. A
// non-empty msg.ID becomes the Nats-Msg-Id header, which JetStream uses for
// duplicate suppression within its duplicate window.
func (b *Broker) Publish(ctx context.Context, topic queue.Topic, msg queue.Message) error {
	if b.closed.Load() {
		return ErrClosed
	}
	subject, err := topicSubject(b.prefix, topic)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("queue/nats: encode message: %w", err)
	}
	publishCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		publishCtx, cancel = context.WithTimeout(ctx, publishTimeout)
		defer cancel()
	}
	if err := b.ensureStream(publishCtx, topic); err != nil {
		return fmt.Errorf("queue/nats: prepare stream for topic %q: %w", topic, err)
	}
	natsMsg := &nats.Msg{Subject: subject, Data: payload}
	if msg.ID != "" {
		natsMsg.Header = nats.Header{}
		natsMsg.Header.Set(jetstream.MsgIDHeader, msg.ID)
	}
	if _, err := b.js.PublishMsg(publishCtx, natsMsg); err != nil {
		if b.closed.Load() {
			return ErrClosed
		}
		return fmt.Errorf("queue/nats: publish to topic %q: %w", topic, err)
	}
	return nil
}

// Consume pulls messages from the topic's work queue until ctx is cancelled or
// the broker is closed. See queue.ConsumeOptions and queue.Handler for the
// pacing and error semantics. The durable consumer is created or updated here
// (not in Open) because its AckWait, MaxDeliver and durable name are part of
// ConsumeOptions; a work-queue topic admits one durable consumer, so all
// workers on the topic must pass the same Durable.
func (b *Broker) Consume(ctx context.Context, topic queue.Topic, opts queue.ConsumeOptions, handler queue.Handler) error {
	if handler == nil {
		return errors.New("queue/nats: handler is required")
	}
	durable := strings.TrimSpace(opts.Durable)
	if durable == "" {
		return errors.New("queue/nats: ConsumeOptions.Durable is required")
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

	consumer, err := b.ensureConsumer(ctx, topic, durable, ackWait, maxDeliver)
	if err != nil {
		// A consumer that was stopped while it was still starting up is a
		// normal shutdown, not a failure. Consume after Close is rejected at
		// the entry check above instead.
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) || b.closed.Load() {
			return nil
		}
		return err
	}

	// runCtx is cancelled both by the caller's ctx and by Close, so a handler
	// blocked on its context wakes up during shutdown and the loop can exit
	// without waiting for the current Fetch timeout.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-b.closedCh:
			cancel()
		case <-runCtx.Done():
		}
	}()

	logger := b.logger.With("topic", string(topic))
	heartbeatInterval := heartbeatIntervalFor(ackWait)

	for {
		if b.stopping(runCtx) {
			return nil
		}
		batch, interval := batchPolicy()
		if batch <= 0 {
			// The lane is paused. Wait (an interval of zero falls back to a
			// conservative one-second poll) and re-read the policy.
			pause := interval
			if pause <= 0 {
				pause = defaultPauseInterval
			}
			if !sleepContext(runCtx, pause) {
				return nil
			}
			continue
		}

		fetched, err := consumer.Fetch(batch, jetstream.FetchMaxWait(fetchTimeout))
		if err != nil {
			if b.stopping(runCtx) || isNormalExitError(err) {
				return nil
			}
			logger.Warn("queue: fetch failed; retrying", "error", err)
			if !sleepContext(runCtx, fetchFailureBackoff) {
				return nil
			}
			continue
		}

		// Fetch returns immediately with a channel that closes when the batch
		// is complete or the pull timeout elapses. Selecting on runCtx.Done
		// as well makes cancellation and Close prompt even with a long
		// FetchTimeout; any message not yet handed to the handler stays
		// unacknowledged and is redelivered.
		messages := fetched.Messages()
	consumeBatch:
		for {
			select {
			case <-runCtx.Done():
				break consumeBatch
			case jm, ok := <-messages:
				if !ok {
					break consumeBatch
				}
				b.handleMessage(runCtx, logger, jm, handler, heartbeatInterval)
				if runCtx.Err() != nil {
					break consumeBatch
				}
			}
		}
		if b.stopping(runCtx) {
			return nil
		}
		if fetchErr := fetched.Error(); fetchErr != nil {
			if isNormalExitError(fetchErr) {
				return nil
			}
			logger.Warn("queue: fetch batch failed; retrying", "error", fetchErr)
			if !sleepContext(runCtx, fetchFailureBackoff) {
				return nil
			}
			continue
		}
		if interval > 0 {
			if !sleepContext(runCtx, interval) {
				return nil
			}
		}
	}
}

// Close closes the connection and, in embedded mode, shuts down and waits for
// the in-process server. It is idempotent and does not wait for Consume loops
// (they are unblocked through closedCh and exit on their own).
func (b *Broker) Close(ctx context.Context) error {
	b.closeOnce.Do(func() {
		b.closed.Store(true)
		close(b.closedCh)
		nc, srv := b.nc, b.srv
		if nc != nil {
			nc.Close()
		}
		if srv != nil {
			srv.Shutdown()
			done := make(chan struct{})
			go func() {
				srv.WaitForShutdown()
				close(done)
			}()
			select {
			case <-done:
			case <-ctx.Done():
				b.closeErr = ctx.Err()
			}
		}
	})
	return b.closeErr
}

// Stats reports the live JetStream state for the built-in topic queues. It is
// read-only and never changes stream or consumer state.
//
// The whole snapshot is bounded by queueStatsTimeout so a slow or unreachable
// external broker cannot stall the Monitor page. A failure for one topic is
// kept in that TopicStats.Error while the remaining topics still report; only a
// closed or disconnected broker turns into a top-level error.
func (b *Broker) Stats(ctx context.Context) (queue.BrokerStats, error) {
	if b == nil {
		return queue.BrokerStats{}, errors.New("queue/nats: broker is nil")
	}
	connected := !b.closed.Load() && b.nc != nil && b.nc.IsConnected() && b.js != nil
	stats := queue.BrokerStats{
		Connected: connected,
		Topics:    make([]queue.TopicStats, 0, len(knownTopics)),
	}
	if !connected {
		for _, topic := range knownTopics {
			subject, _ := topicSubject(b.prefix, topic)
			stats.Topics = append(stats.Topics, queue.TopicStats{
				Topic:   string(topic),
				Stream:  streamName(b.prefix, topic),
				Subject: subject,
				Error:   "queue broker is not connected",
			})
		}
		return stats, errors.New("queue/nats: broker is not connected")
	}

	snapshotCtx, cancel := context.WithTimeout(ctx, queueStatsTimeout)
	defer cancel()
	for _, topic := range knownTopics {
		item := queue.TopicStats{Topic: string(topic)}
		subject, err := topicSubject(b.prefix, topic)
		if err != nil {
			item.Error = err.Error()
			stats.Topics = append(stats.Topics, item)
			continue
		}
		item.Subject = subject
		item.Stream = streamName(b.prefix, topic)
		stream, err := b.js.Stream(snapshotCtx, item.Stream)
		if err != nil {
			item.Error = err.Error()
			stats.Topics = append(stats.Topics, item)
			continue
		}
		if info := stream.CachedInfo(); info != nil {
			item.Messages = info.State.Msgs
			item.Bytes = info.State.Bytes
			item.Consumers = info.State.Consumers
		}
		lister := stream.ListConsumers(snapshotCtx)
		for consumer := range lister.Info() {
			if consumer == nil {
				continue
			}
			if item.Consumer == "" {
				item.Consumer = consumer.Name
			}
			item.Pending += consumer.NumPending
			item.AckPending += consumer.NumAckPending
			item.Redelivered += consumer.NumRedelivered
		}
		if err := lister.Err(); err != nil {
			item.Error = err.Error()
		}
		stats.Topics = append(stats.Topics, item)
	}
	return stats, nil
}

// stopping reports whether the consumer should exit: the caller cancelled,
// Close ran, or the underlying connection is closed.
func (b *Broker) stopping(ctx context.Context) bool {
	if ctx.Err() != nil || b.closed.Load() {
		return true
	}
	return b.nc == nil || b.nc.IsClosed()
}

func (b *Broker) ensureStream(ctx context.Context, topic queue.Topic) error {
	subject, err := topicSubject(b.prefix, topic)
	if err != nil {
		return err
	}
	b.streamMu.Lock()
	defer b.streamMu.Unlock()
	if _, ok := b.streams[topic]; ok {
		return nil
	}
	// CreateOrUpdateStream makes Open and Consume idempotent across restarts:
	// an existing stream is updated in place instead of failing with "exists".
	if _, err := b.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      streamName(b.prefix, topic),
		Subjects:  []string{subject},
		Retention: jetstream.WorkQueuePolicy,
		Storage:   jetstream.FileStorage,
	}); err != nil {
		return err
	}
	b.streams[topic] = struct{}{}
	return nil
}

func (b *Broker) ensureConsumer(ctx context.Context, topic queue.Topic, durable string, ackWait time.Duration, maxDeliver int) (jetstream.Consumer, error) {
	subject, err := topicSubject(b.prefix, topic)
	if err != nil {
		return nil, err
	}
	setupCtx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	if err := b.ensureStream(setupCtx, topic); err != nil {
		return nil, fmt.Errorf("queue/nats: prepare stream for topic %q: %w", topic, err)
	}
	cfg := jetstream.ConsumerConfig{
		Durable:       consumerName(b.prefix, topic, durable),
		FilterSubject: subject,
		// A work-queue stream requires explicit acks and DeliverAll.
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
		MaxDeliver:    maxDeliver,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	}
	// Serialise consumer creation so two workers starting at once do not race
	// the create/update request; a durable consumer can have several pullers.
	b.consumerMu.Lock()
	defer b.consumerMu.Unlock()
	consumer, err := b.js.CreateOrUpdateConsumer(setupCtx, streamName(b.prefix, topic), cfg)
	if err != nil {
		return nil, fmt.Errorf("queue/nats: prepare consumer %q: %w", cfg.Durable, err)
	}
	return consumer, nil
}

// handleMessage decodes one delivery and applies the handler error semantics.
func (b *Broker) handleMessage(ctx context.Context, logger *slog.Logger, jm jetstream.Msg, handler queue.Handler, heartbeatInterval time.Duration) {
	var msg queue.Message
	if err := json.Unmarshal(jm.Data(), &msg); err != nil {
		// The broker only publishes valid JSON envelopes. A malformed message
		// means an incompatible producer or corrupt stream; drop it instead of
		// redelivering it forever.
		logger.Error("queue: dropping malformed message", "error", err)
		ack(logger, jm)
		return
	}
	stopHeartbeat := startHeartbeat(ctx, jm, heartbeatInterval)
	panicValue, stack, err := invokeHandler(ctx, handler, msg)
	stopHeartbeat()
	b.complete(ctx, logger, jm, msg, err, panicValue, stack)
}

func (b *Broker) complete(ctx context.Context, logger *slog.Logger, jm jetstream.Msg, msg queue.Message, err error, panicValue any, stack []byte) {
	fields := []any{
		"msg_id", msg.ID,
		"kind", msg.Kind,
		"trace_id", msg.TraceID,
		"analysis_job_id", msg.AnalysisJobID,
	}
	if panicValue != nil {
		logger.Error("queue: handler panicked; redelivering message",
			append(fields, "panic", fmt.Sprint(panicValue), "stack", string(stack))...)
		nakWithDelay(logger, jm, defaultRetryDelay)
		return
	}
	if err == nil {
		ack(logger, jm)
		return
	}
	if ctx.Err() != nil {
		// The worker or broker is stopping. Never acknowledge an interrupted
		// handler; hand the message back so another delivery can finish it.
		nak(logger, jm)
		return
	}
	if delay, ok := queue.RetryDelay(err); ok {
		nakWithDelay(logger, jm, delay)
		return
	}
	if queue.IsTerminal(err) {
		logger.Error("queue: terminal handler error; dropping message",
			append(fields, "error", err)...)
		ack(logger, jm)
		return
	}
	if errors.Is(err, context.Canceled) {
		// The handler reported cancellation while the consumer is still
		// running; do not acknowledge, let it be retried.
		nak(logger, jm)
		return
	}
	logger.Warn("queue: handler failed; redelivering message",
		append(fields, "error", err)...)
	nakWithDelay(logger, jm, defaultRetryDelay)
}

func invokeHandler(ctx context.Context, handler queue.Handler, msg queue.Message) (panicValue any, stack []byte, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicValue = recovered
			stack = debug.Stack()
		}
	}()
	err = handler(ctx, msg)
	return
}

// heartbeatIntervalFor keeps an in-flight message alive at roughly a third of
// AckWait, leaving room for two lost heartbeats before the server redelivers.
func heartbeatIntervalFor(ackWait time.Duration) time.Duration {
	interval := ackWait / 3
	if interval < minHeartbeatInterval {
		return minHeartbeatInterval
	}
	return interval
}

// startHeartbeat calls InProgress periodically until the returned stop function
// runs or ctx is cancelled, which keeps a long-running handler from being
// redelivered at AckWait.
func startHeartbeat(ctx context.Context, msg jetstream.Msg, interval time.Duration) func() {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := msg.InProgress(); err != nil {
					// The connection is gone; stop ticking. The handler's
					// eventual ack/nak will report the failure (at debug level).
					return
				}
			}
		}
	}()
	return func() {
		close(done)
		wg.Wait()
	}
}

func ack(logger *slog.Logger, msg jetstream.Msg) {
	if err := msg.Ack(); err != nil {
		logger.Debug("queue: ack failed", "error", err)
	}
}

func nak(logger *slog.Logger, msg jetstream.Msg) {
	if err := msg.Nak(); err != nil {
		logger.Debug("queue: nak failed", "error", err)
	}
}

func nakWithDelay(logger *slog.Logger, msg jetstream.Msg, delay time.Duration) {
	if delay < 0 {
		delay = 0
	}
	if err := msg.NakWithDelay(delay); err != nil {
		logger.Debug("queue: nak with delay failed", "delay", delay, "error", err)
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// isNormalExitError reports fetch errors that mean the consumer should stop
// quietly: the connection closed with the broker or the fetch was cancelled.
func isNormalExitError(err error) bool {
	return errors.Is(err, nats.ErrConnectionClosed) ||
		errors.Is(err, nats.ErrConnectionDraining) ||
		errors.Is(err, context.Canceled)
}

func normalizeMode(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", modeEmbedded, "embed":
		return modeEmbedded, nil
	case modeExternal, "nats":
		return modeExternal, nil
	default:
		return "", fmt.Errorf("queue/nats: unsupported mode %q (want embedded or external)", value)
	}
}

// normalizePrefix maps a deployment prefix into a safe name token. Values that
// are empty after normalisation (or entirely invalid) fall back to the default
// so a misconfigured prefix can never make stream/consumer creation fail.
func normalizePrefix(raw string) string {
	value := sanitizeName(raw)
	if value == "" {
		return defaultStreamPrefix
	}
	return boundName(value, maxPrefixLength)
}

// sanitizeName keeps only [A-Za-z0-9_], replacing everything else with '_'
// and trimming edge underscores. JetStream stream/consumer names are stricter
// than subjects (no '.', '-', '*', '>', whitespace or path separators).
func sanitizeName(raw string) string {
	var out strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			out.WriteRune(r)
		default:
			out.WriteByte('_')
		}
	}
	return strings.Trim(out.String(), "_")
}

// boundName keeps generated names within a safe length. Truncation keeps a
// hash of the original value so two long, distinct inputs do not collapse onto
// the same stream/consumer.
func boundName(value string, max int) string {
	if len(value) <= max {
		return value
	}
	sum := fnv.New32a()
	_, _ = sum.Write([]byte(value))
	suffix := fmt.Sprintf("_%08x", sum.Sum32())
	if max <= len(suffix) {
		return suffix[len(suffix)-max:]
	}
	return value[:max-len(suffix)] + suffix
}

// validateTopic accepts dotted NATS subject tokens without wildcards or
// whitespace. The three built-in topics are simple names; dotted names are
// supported so a deployment can add sub-topics without code changes.
func validateTopic(topic queue.Topic) error {
	value := string(topic)
	if value == "" {
		return errors.New("queue/nats: topic must not be empty")
	}
	if len(value) > 64 {
		return fmt.Errorf("queue/nats: topic %q is too long", value)
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return fmt.Errorf("queue/nats: topic %q contains unsupported characters", value)
		}
	}
	if strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") || strings.Contains(value, "..") {
		return fmt.Errorf("queue/nats: topic %q contains an empty subject token", value)
	}
	return nil
}

func topicSubject(prefix string, topic queue.Topic) (string, error) {
	if err := validateTopic(topic); err != nil {
		return "", err
	}
	return prefix + "." + string(topic), nil
}

// streamName derives a JetStream stream name from the deployment prefix and
// the topic. Dots in a topic become underscores; the result only contains
// letters, digits and underscores.
func streamName(prefix string, topic queue.Topic) string {
	topicToken := strings.ReplaceAll(string(topic), ".", "_")
	return prefix + "_" + sanitizeName(topicToken)
}

// consumerName derives a durable name from the prefix, topic and the caller's
// durable. It is scoped to the stream (prefix+topic) so deployments sharing a
// NATS account cannot collide, and it stays a safe identifier.
func consumerName(prefix string, topic queue.Topic, durable string) string {
	token := sanitizeName(durable)
	if token == "" {
		token = "worker"
	}
	return streamName(prefix, topic) + "_" + boundName(token, maxDurableToken)
}
