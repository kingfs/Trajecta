package natsqueue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kingfs/Trajecta/internal/queue"
)

// --- test helpers -----------------------------------------------------------

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

func captureLogger() (*slog.Logger, *lockedBuffer) {
	buf := &lockedBuffer{}
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

func openTestBroker(t *testing.T, opts Options) *Broker {
	t.Helper()
	if opts.StoreDir == "" {
		opts.StoreDir = t.TempDir()
	}
	if opts.Logger == nil {
		opts.Logger = discardLogger()
	}
	b, err := Open(context.Background(), opts)
	if err != nil {
		t.Fatalf("Open(%+v): %v", opts, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := b.Close(ctx); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return b
}

func runConsumer(t *testing.T, b *Broker, topic queue.Topic, opts queue.ConsumeOptions, handler queue.Handler) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- b.Consume(ctx, topic, opts, handler)
	}()
	t.Cleanup(cancel)
	return cancel, done
}

func awaitValue[T any](t *testing.T, ch <-chan T, timeout time.Duration, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(timeout):
		t.Fatalf("timed out after %s waiting for %s", timeout, what)
		var zero T
		return zero
	}
}

func awaitConsumeExit(t *testing.T, done <-chan error, timeout time.Duration) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Consume returned error: %v", err)
		}
	case <-time.After(timeout):
		t.Fatalf("Consume did not exit within %s", timeout)
	}
}

func mustPublish(t *testing.T, b *Broker, topic queue.Topic, msg queue.Message) {
	t.Helper()
	if err := b.Publish(context.Background(), topic, msg); err != nil {
		t.Fatalf("Publish(%s, %q): %v", topic, msg.ID, err)
	}
}

func waitFor(t *testing.T, timeout time.Duration, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// --- Open / topology --------------------------------------------------------

func TestEmbeddedStartsWithoutTCPListener(t *testing.T) {
	b := openTestBroker(t, Options{})
	if b.srv == nil {
		t.Fatal("embedded mode did not start an in-process NATS server")
	}
	// DontListen leaves the listener nil, which is the direct proof that no
	// TCP port was bound even though the embedded server is serving JetStream.
	if addr := b.srv.Addr(); addr != nil {
		t.Fatalf("embedded server must not listen on TCP, got %v", addr)
	}
	if b.nc == nil || !b.nc.IsConnected() {
		t.Fatal("embedded broker is not connected in process")
	}
	if b.prefix != "trajecta" {
		t.Fatalf("default prefix = %q, want trajecta", b.prefix)
	}
}

func TestEmbeddedCreatesStoreDirWith0700(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "nested", "queue-store")
	b := openTestBroker(t, Options{StoreDir: storeDir})
	if b.srv == nil {
		t.Fatal("embedded mode did not start a server")
	}
	info, err := os.Stat(storeDir)
	if err != nil {
		t.Fatalf("Stat(%q): %v", storeDir, err)
	}
	if !info.IsDir() {
		t.Fatalf("%q is not a directory", storeDir)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("store dir permissions = %o, want 700", perm)
	}
}

func TestOpenValidation(t *testing.T) {
	ctx := context.Background()

	t.Run("embedded requires store dir", func(t *testing.T) {
		if _, err := Open(ctx, Options{Logger: discardLogger()}); err == nil || !strings.Contains(err.Error(), "StoreDir") {
			t.Fatalf("Open(embedded, no store dir) error = %v, want StoreDir error", err)
		}
	})

	t.Run("external requires URL", func(t *testing.T) {
		_, err := Open(ctx, Options{Mode: "external", Logger: discardLogger()})
		if err == nil || !strings.Contains(err.Error(), "URL") {
			t.Fatalf("Open(external, no URL) error = %v, want URL error", err)
		}
	})

	t.Run("unsupported mode", func(t *testing.T) {
		_, err := Open(ctx, Options{Mode: "carrier-pigeon", StoreDir: t.TempDir(), Logger: discardLogger()})
		if err == nil || !strings.Contains(err.Error(), "unsupported mode") {
			t.Fatalf("Open(invalid mode) error = %v, want unsupported mode error", err)
		}
	})

	t.Run("external invalid URL", func(t *testing.T) {
		_, err := Open(ctx, Options{Mode: "external", URL: "://bad-url", Logger: discardLogger()})
		if err == nil {
			t.Fatal("Open(external, invalid URL) succeeded, want error")
		}
	})

	t.Run("external TLS CA is loaded", func(t *testing.T) {
		missingCA := filepath.Join(t.TempDir(), "missing-ca.pem")
		_, err := Open(ctx, Options{
			Mode:   "external",
			URL:    "nats://127.0.0.1:4222",
			TLSCA:  missingCA,
			Logger: discardLogger(),
		})
		if err == nil || !strings.Contains(err.Error(), "rootCA") {
			t.Fatalf("Open(external, missing TLSCA) error = %v, want rootCA error", err)
		}
	})

	t.Run("mode aliases", func(t *testing.T) {
		b := openTestBroker(t, Options{Mode: "embed", StoreDir: t.TempDir()})
		if b.srv == nil {
			t.Fatal("expected embedded mode for 'embed' alias")
		}
	})

	t.Run("nil logger is accepted", func(t *testing.T) {
		b, err := Open(ctx, Options{StoreDir: t.TempDir()})
		if err != nil {
			t.Fatalf("Open with nil Logger: %v", err)
		}
		if err := b.Close(ctx); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestNormalizePrefixAndGeneratedNames(t *testing.T) {
	namePattern := regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	prefixCases := map[string]string{
		"":                "trajecta",
		"   ":             "trajecta",
		"trajecta":        "trajecta",
		"team_a":          "team_a",
		"my-prefix.v2":    "my_prefix_v2",
		"!!!":             "trajecta",
		"..trailing_..":   "trailing",
		"spaces and tabs": "spaces_and_tabs",
	}
	for raw, want := range prefixCases {
		if got := normalizePrefix(raw); got != want {
			t.Errorf("normalizePrefix(%q) = %q, want %q", raw, got, want)
		}
	}

	wantStreams := map[queue.Topic]string{
		queue.TopicAnalysis:        "trajecta_analysis",
		queue.Topic("custom.work"): "trajecta_custom_work",
	}
	for topic, want := range wantStreams {
		if got := streamName("trajecta", topic); got != want {
			t.Errorf("streamName(trajecta, %q) = %q, want %q", topic, got, want)
		}
	}

	prefix := normalizePrefix("Team A.v2!")
	if prefix != "Team_A_v2" {
		t.Fatalf("normalizePrefix = %q, want Team_A_v2", prefix)
	}
	for _, topic := range knownTopics {
		stream := streamName(prefix, topic)
		if !namePattern.MatchString(stream) {
			t.Errorf("stream name %q contains disallowed characters", stream)
		}
		consumer := consumerName(prefix, topic, "parse-worker.v1")
		if !namePattern.MatchString(consumer) {
			t.Errorf("consumer name %q contains disallowed characters", consumer)
		}
	}

	long := strings.Repeat("x", 200)
	if got := normalizePrefix(long); len(got) > maxPrefixLength || !namePattern.MatchString(got) {
		t.Errorf("normalizePrefix(long) = %q (len %d), want <= %d", got, len(got), maxPrefixLength)
	}
	stream := streamName("trajecta", queue.TopicAnalysis)
	if got := consumerName("trajecta", queue.TopicAnalysis, long); len(got) > len(stream)+1+maxDurableToken || !namePattern.MatchString(got) {
		t.Errorf("long durable consumer name = %q (len %d), want bounded", got, len(got))
	}
	if normalizePrefix(strings.Repeat("a", 200)) == normalizePrefix(strings.Repeat("a", 199)+"b") {
		t.Error("truncated prefixes collided despite the hash suffix")
	}
}

func TestTopologyUsesWorkQueueStreamsAndExplicitAckConsumer(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// analysis is prepared eagerly by Open; an arbitrary dotted topic is
	// prepared lazily by Publish. Both are ordinary WorkQueue streams.
	customTopic := queue.Topic("custom.work")
	mustPublish(t, b, customTopic, queue.Message{ID: "custom-1", Kind: "custom"})

	topics := []struct {
		topic   queue.Topic
		stream  string
		subject string
	}{
		{queue.TopicAnalysis, "trajecta_analysis", "trajecta.analysis"},
		{customTopic, "trajecta_custom_work", "trajecta.custom.work"},
	}
	for _, tc := range topics {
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
		if info.Config.Retention != jetstream.WorkQueuePolicy {
			t.Errorf("stream %q retention = %v, want WorkQueuePolicy", tc.stream, info.Config.Retention)
		}
		if info.Config.Storage != jetstream.FileStorage {
			t.Errorf("stream %q storage = %v, want FileStorage", tc.stream, info.Config.Storage)
		}
		if len(info.Config.Subjects) != 1 || info.Config.Subjects[0] != tc.subject {
			t.Errorf("stream %q subjects = %v, want [%s]", tc.stream, info.Config.Subjects, tc.subject)
		}
	}

	runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "analysis-worker",
		AckWait:      3 * time.Second,
		MaxDeliver:   4,
		FetchTimeout: 150 * time.Millisecond,
	}, func(context.Context, queue.Message) error { return nil })

	wantConsumer := consumerName("trajecta", queue.TopicAnalysis, "analysis-worker")
	var consumerInfo *jetstream.ConsumerInfo
	waitFor(t, 5*time.Second, "consumer creation", func() bool {
		stream, err := b.js.Stream(ctx, "trajecta_analysis")
		if err != nil {
			return false
		}
		consumer, err := stream.Consumer(ctx, wantConsumer)
		if err != nil {
			return false
		}
		info, err := consumer.Info(ctx)
		if err != nil {
			return false
		}
		consumerInfo = info
		return true
	})
	if consumerInfo.Config.Durable != wantConsumer {
		t.Errorf("consumer durable = %q, want %q", consumerInfo.Config.Durable, wantConsumer)
	}
	if consumerInfo.Config.AckPolicy != jetstream.AckExplicitPolicy {
		t.Errorf("consumer ack policy = %v, want AckExplicitPolicy", consumerInfo.Config.AckPolicy)
	}
	if consumerInfo.Config.DeliverPolicy != jetstream.DeliverAllPolicy {
		t.Errorf("consumer deliver policy = %v, want DeliverAllPolicy", consumerInfo.Config.DeliverPolicy)
	}
	if consumerInfo.Config.FilterSubject != "trajecta.analysis" {
		t.Errorf("consumer filter subject = %q, want trajecta.analysis", consumerInfo.Config.FilterSubject)
	}
	if consumerInfo.Config.AckWait != 3*time.Second {
		t.Errorf("consumer ack wait = %s, want 3s", consumerInfo.Config.AckWait)
	}
	if consumerInfo.Config.MaxDeliver != 4 {
		t.Errorf("consumer max deliver = %d, want 4", consumerInfo.Config.MaxDeliver)
	}
	if consumerInfo.Config.DeliverSubject != "" {
		t.Errorf("consumer deliver subject = %q, want pull consumer", consumerInfo.Config.DeliverSubject)
	}
}

func TestCustomStreamPrefixRoundTrip(t *testing.T) {
	b := openTestBroker(t, Options{StreamPrefix: "Team A.v2!"})
	if b.prefix != "Team_A_v2" {
		t.Fatalf("broker prefix = %q, want Team_A_v2", b.prefix)
	}
	delivered := make(chan queue.Message, 1)
	runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "analysis-worker",
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		delivered <- msg
		return nil
	})
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "prefix-1", Kind: "reanalyze"})
	if got := awaitValue(t, delivered, 5*time.Second, "message with custom prefix"); got.ID != "prefix-1" {
		t.Fatalf("delivered message ID = %q, want prefix-1", got.ID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := b.js.Stream(ctx, streamName("Team_A_v2", queue.TopicAnalysis)); err != nil {
		t.Fatalf("stream under normalized prefix: %v", err)
	}
}

func TestConsumerDefaults(t *testing.T) {
	b := openTestBroker(t, Options{})
	runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "defaults",
		FetchTimeout: 100 * time.Millisecond,
	}, func(context.Context, queue.Message) error { return nil })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wantConsumer := consumerName("trajecta", queue.TopicAnalysis, "defaults")
	var info *jetstream.ConsumerInfo
	waitFor(t, 5*time.Second, "consumer with default settings", func() bool {
		stream, err := b.js.Stream(ctx, "trajecta_analysis")
		if err != nil {
			return false
		}
		consumer, err := stream.Consumer(ctx, wantConsumer)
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
	if info.Config.AckWait != defaultAckWait {
		t.Errorf("default AckWait = %s, want %s", info.Config.AckWait, defaultAckWait)
	}
	if info.Config.MaxDeliver != defaultMaxDeliver {
		t.Errorf("default MaxDeliver = %d, want %d", info.Config.MaxDeliver, defaultMaxDeliver)
	}
	if info.Config.AckPolicy != jetstream.AckExplicitPolicy {
		t.Errorf("default AckPolicy = %v, want AckExplicitPolicy", info.Config.AckPolicy)
	}
	if info.Config.DeliverPolicy != jetstream.DeliverAllPolicy {
		t.Errorf("default DeliverPolicy = %v, want DeliverAllPolicy", info.Config.DeliverPolicy)
	}
}

// --- publish / consume / ack ------------------------------------------------

func TestPublishConsumeAck(t *testing.T) {
	b := openTestBroker(t, Options{})
	delivered := make(chan queue.Message, 8)
	cancel, done := runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "analysis-workers",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		delivered <- msg
		return nil
	})

	first := queue.Message{
		ID:            "msg-1",
		Kind:          "reanalyze",
		TraceID:       "trace-1",
		AnalysisJobID: 42,
		Payload:       json.RawMessage(`{"path":"trace.http"}`),
	}
	mustPublish(t, b, queue.TopicAnalysis, first)
	got := awaitValue(t, delivered, 5*time.Second, "first message")
	if got.ID != first.ID || got.Kind != first.Kind || got.Lane != first.Lane ||
		got.TraceID != first.TraceID || got.AnalysisJobID != first.AnalysisJobID ||
		string(got.Payload) != string(first.Payload) {
		t.Fatalf("delivered = %+v, want %+v", got, first)
	}

	// An envelope without an ID still round-trips (omitempty).
	second := queue.Message{Kind: "reanalyze", TraceID: "trace-2"}
	mustPublish(t, b, queue.TopicAnalysis, second)
	gotSecond := awaitValue(t, delivered, 5*time.Second, "second message")
	if gotSecond.ID != "" || gotSecond.Kind != "reanalyze" || gotSecond.TraceID != "trace-2" {
		t.Fatalf("delivered second = %+v", gotSecond)
	}

	// Both messages were acknowledged, so neither is redelivered.
	select {
	case extra := <-delivered:
		t.Fatalf("unexpected redelivery: %+v", extra)
	case <-time.After(350 * time.Millisecond):
	}
	cancel()
	awaitConsumeExit(t, done, 3*time.Second)
}

func TestRetryAfterRedeliversAfterDelay(t *testing.T) {
	b := openTestBroker(t, Options{})
	attempts := make(chan time.Time, 8)
	var count atomic.Int32
	cancel, done := runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "analysis-retry",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		n := count.Add(1)
		attempts <- time.Now()
		if n == 1 {
			return queue.RetryAfter(errors.New("temporary"), 150*time.Millisecond)
		}
		return nil
	})

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "retry-1", Kind: "reanalyze", AnalysisJobID: 7})
	firstAt := awaitValue(t, attempts, 5*time.Second, "first attempt")
	secondAt := awaitValue(t, attempts, 5*time.Second, "redelivery attempt")
	if gap := secondAt.Sub(firstAt); gap < 100*time.Millisecond {
		t.Fatalf("RetryAfter redelivered after %s, want at least ~150ms", gap)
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
	awaitConsumeExit(t, done, 3*time.Second)
}

func TestOtherErrorRetriesWithShortDelay(t *testing.T) {
	b := openTestBroker(t, Options{})
	attempts := make(chan time.Time, 8)
	var count atomic.Int32
	cancel, done := runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "backfill-retry",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		n := count.Add(1)
		attempts <- time.Now()
		if n == 1 {
			return errors.New("database hiccup")
		}
		return nil
	})

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "plain-1", Kind: "reanalyze"})
	firstAt := awaitValue(t, attempts, 5*time.Second, "first attempt")
	secondAt := awaitValue(t, attempts, 5*time.Second, "short-delay redelivery")
	if gap := secondAt.Sub(firstAt); gap < 100*time.Millisecond {
		t.Fatalf("plain error redelivered after %s, want the short retry delay", gap)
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
	awaitConsumeExit(t, done, 3*time.Second)
}

func TestTerminalErrorDropsAndLogs(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	delivered := make(chan queue.Message, 4)
	var calls atomic.Int32
	cancel, done := runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "backfill-terminal",
		AckWait:      2 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		calls.Add(1)
		delivered <- msg
		if msg.ID == "terminal-1" {
			return queue.Terminal(errors.New("corrupt cassette"))
		}
		return nil
	})

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "terminal-1", Kind: "reanalyze"})
	if got := awaitValue(t, delivered, 5*time.Second, "terminal message"); got.ID != "terminal-1" {
		t.Fatalf("delivered ID = %q, want terminal-1", got.ID)
	}

	// The consumer stays healthy after a terminal error: a later message is
	// processed, and the terminal message is never redelivered.
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "healthy-1", Kind: "reanalyze"})
	if got := awaitValue(t, delivered, 5*time.Second, "message after terminal drop"); got.ID != "healthy-1" {
		t.Fatalf("delivered ID = %q, want healthy-1", got.ID)
	}
	select {
	case extra := <-delivered:
		t.Fatalf("terminal message was redelivered: %+v", extra)
	case <-time.After(450 * time.Millisecond):
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("handler calls = %d, want 2", got)
	}
	if text := logs.String(); !strings.Contains(text, "terminal handler error") || !strings.Contains(text, "terminal-1") {
		t.Fatalf("terminal drop was not logged with the message id: %s", text)
	}
	cancel()
	awaitConsumeExit(t, done, 3*time.Second)
}

func TestPanicIsRecoveredAndRetried(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	delivered := make(chan queue.Message, 4)
	var attempts atomic.Int32
	cancel, done := runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "parse-panic",
		AckWait:      5 * time.Second,
		MaxDeliver:   5,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		if attempts.Add(1) == 1 {
			panic("handler exploded")
		}
		delivered <- msg
		return nil
	})

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "panic-1", Kind: "reanalyze"})
	if got := awaitValue(t, delivered, 5*time.Second, "retry after panic"); got.ID != "panic-1" {
		t.Fatalf("delivered ID = %q, want panic-1", got.ID)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	if text := logs.String(); !strings.Contains(text, "handler panicked") || !strings.Contains(text, "handler exploded") {
		t.Fatalf("panic was not logged with the recovered value: %s", text)
	}
	cancel()
	awaitConsumeExit(t, done, 3*time.Second)
}

func TestContextCancelDoesNotAck(t *testing.T) {
	b := openTestBroker(t, Options{})
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "cancel-1", Kind: "reanalyze"})

	started := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{
			Durable:      "parse-cancel",
			AckWait:      2 * time.Second,
			MaxDeliver:   5,
			FetchTimeout: 150 * time.Millisecond,
		}, func(ctx context.Context, msg queue.Message) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return ctx.Err()
		})
	}()

	awaitValue(t, started, 5*time.Second, "handler to start")
	cancel()
	awaitConsumeExit(t, done, 3*time.Second)

	// The interrupted message must still be available to a later consumer.
	redelivered := make(chan queue.Message, 1)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() {
		done2 <- b.Consume(ctx2, queue.TopicAnalysis, queue.ConsumeOptions{
			Durable:      "parse-cancel",
			AckWait:      2 * time.Second,
			MaxDeliver:   5,
			FetchTimeout: 150 * time.Millisecond,
		}, func(_ context.Context, msg queue.Message) error {
			redelivered <- msg
			return nil
		})
	}()
	got := awaitValue(t, redelivered, 5*time.Second, "redelivery of the cancelled message")
	if got.ID != "cancel-1" {
		t.Fatalf("redelivered ID = %q, want cancel-1", got.ID)
	}
	cancel2()
	awaitConsumeExit(t, done2, 3*time.Second)
}

func TestContextCancelExitsPromptlyWhileIdle(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{
			Durable:      "analysis-idle",
			FetchTimeout: 5 * time.Second,
		}, func(context.Context, queue.Message) error { return nil })
	}()

	waitFor(t, 5*time.Second, "idle consumer creation", func() bool {
		probeCtx, probeCancel := context.WithTimeout(context.Background(), time.Second)
		defer probeCancel()
		stream, err := b.js.Stream(probeCtx, "trajecta_analysis")
		if err != nil {
			return false
		}
		_, err = stream.Consumer(probeCtx, consumerName("trajecta", queue.TopicAnalysis, "analysis-idle"))
		return err == nil
	})
	// Leave the Fetch waiting on its 5s timeout, then cancel. The loop must
	// unblock from the context instead of waiting out FetchTimeout.
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	cancel()
	awaitConsumeExit(t, done, 2*time.Second)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Consume took %s to exit after cancellation", elapsed)
	}
}

func TestConsumeWithCancelledContextExitsNormally(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() {
		done <- b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{
			Durable:      "analysis-pre-cancelled",
			FetchTimeout: 150 * time.Millisecond,
		}, func(context.Context, queue.Message) error { return nil })
	}()
	awaitConsumeExit(t, done, 3*time.Second)
}

// --- pacing -----------------------------------------------------------------

func TestBatchPolicyPauseDelaysDelivery(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.Topic("test.backfill.pause")
	mustPublish(t, b, topic, queue.Message{ID: "pause-1", Kind: "reanalyze"})

	var policyCalls atomic.Int32
	secondPause := make(chan time.Time, 1)
	delivered := make(chan time.Time, 1)
	cancel, done := runConsumer(t, b, topic, queue.ConsumeOptions{
		Durable:      "backfill-pause",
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
	}, func(context.Context, queue.Message) error {
		delivered <- time.Now()
		return nil
	})

	pauseAt := awaitValue(t, secondPause, 5*time.Second, "second paused policy evaluation")
	deliveredAt := awaitValue(t, delivered, 5*time.Second, "delivery after pause")
	if gap := deliveredAt.Sub(pauseAt); gap < 40*time.Millisecond {
		t.Fatalf("message delivered %s after a 60ms pause, want the pause to be honoured", gap)
	}
	if calls := policyCalls.Load(); calls < 3 {
		t.Fatalf("policy calls = %d, want at least 3 before delivery", calls)
	}
	cancel()
	awaitConsumeExit(t, done, 3*time.Second)
}

func TestBatchPolicyIntervalSleepsBetweenBatches(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.Topic("test.backfill.interval")
	deliveredAt := make(chan time.Time, 4)
	deliveredIDs := make(chan string, 4)
	cancel, done := runConsumer(t, b, topic, queue.ConsumeOptions{
		Durable:      "backfill-interval",
		AckWait:      5 * time.Second,
		FetchTimeout: 100 * time.Millisecond,
		BatchPolicy:  func() (int, time.Duration) { return 1, 120 * time.Millisecond },
	}, func(_ context.Context, msg queue.Message) error {
		deliveredIDs <- msg.ID
		deliveredAt <- time.Now()
		return nil
	})

	mustPublish(t, b, topic, queue.Message{ID: "batch-1", Kind: "reanalyze"})
	mustPublish(t, b, topic, queue.Message{ID: "batch-2", Kind: "reanalyze"})

	if got := awaitValue(t, deliveredIDs, 5*time.Second, "first batch delivery"); got != "batch-1" {
		t.Fatalf("first delivery = %q, want batch-1", got)
	}
	firstAt := awaitValue(t, deliveredAt, 5*time.Second, "first batch timestamp")
	if got := awaitValue(t, deliveredIDs, 5*time.Second, "second batch delivery"); got != "batch-2" {
		t.Fatalf("second delivery = %q, want batch-2", got)
	}
	secondAt := awaitValue(t, deliveredAt, 5*time.Second, "second batch timestamp")
	if gap := secondAt.Sub(firstAt); gap < 80*time.Millisecond {
		t.Fatalf("second batch started %s after the first, want the 120ms interval to be honoured", gap)
	}
	cancel()
	awaitConsumeExit(t, done, 3*time.Second)
}

// --- close / restart --------------------------------------------------------

func TestCloseIsIdempotentAndUnblocksConsume(t *testing.T) {
	b, err := Open(context.Background(), Options{StoreDir: t.TempDir(), Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = b.Close(ctx)
	})

	handlerStarted := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{
			Durable:      "analysis-close",
			AckWait:      5 * time.Second,
			MaxDeliver:   5,
			FetchTimeout: 5 * time.Second,
		}, func(ctx context.Context, msg queue.Message) error {
			handlerStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "close-1", Kind: "reanalyze"})
	awaitValue(t, handlerStarted, 5*time.Second, "handler start")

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
	if !b.nc.IsClosed() {
		t.Fatal("Close left the NATS connection open")
	}
	// Close unblocks the handler through the consumer context and lets the
	// Consume loop exit with a normal nil return.
	awaitConsumeExit(t, done, 3*time.Second)
	if err := b.Publish(context.Background(), queue.TopicAnalysis, queue.Message{Kind: "reanalyze"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Publish after Close = %v, want ErrClosed", err)
	}
	if err := b.Consume(context.Background(), queue.TopicAnalysis, queue.ConsumeOptions{Durable: "after-close"}, func(context.Context, queue.Message) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("Consume after Close = %v, want ErrClosed", err)
	}
}

func TestEmbeddedRestartIsIdempotentAndPersistsProgress(t *testing.T) {
	storeDir := t.TempDir()
	ctx := context.Background()

	b1 := openTestBroker(t, Options{StoreDir: storeDir})
	mustPublish(t, b1, queue.TopicAnalysis, queue.Message{
		ID: "persist-1", Kind: "reanalyze", TraceID: "trace-persist",
	})
	if err := b1.Close(ctx); err != nil {
		t.Fatalf("Close first broker: %v", err)
	}

	// Reopening the same store must update the existing stream instead of
	// failing with "stream exists", and the stored message must survive.
	b2 := openTestBroker(t, Options{StoreDir: storeDir})
	delivered := make(chan queue.Message, 2)
	cancel, done := runConsumer(t, b2, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "analysis-persist",
		AckWait:      5 * time.Second,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		delivered <- msg
		return nil
	})
	if got := awaitValue(t, delivered, 5*time.Second, "persisted message"); got.ID != "persist-1" {
		t.Fatalf("delivered ID = %q, want persist-1", got.ID)
	}
	cancel()
	awaitConsumeExit(t, done, 3*time.Second)
	if err := b2.Close(ctx); err != nil {
		t.Fatalf("Close second broker: %v", err)
	}

	// A third open recreates the same durable consumer; the acknowledged
	// message must not come back.
	b3 := openTestBroker(t, Options{StoreDir: storeDir})
	redelivered := make(chan queue.Message, 1)
	cancel3, done3 := runConsumer(t, b3, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:      "analysis-persist",
		AckWait:      5 * time.Second,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		redelivered <- msg
		return nil
	})
	select {
	case got := <-redelivered:
		t.Fatalf("acked message was redelivered after restart: %+v", got)
	case <-time.After(500 * time.Millisecond):
	}
	cancel3()
	awaitConsumeExit(t, done3, 3*time.Second)
}

// --- message identity / robustness -----------------------------------------

func TestDuplicateMessageIDIsDeduplicated(t *testing.T) {
	b := openTestBroker(t, Options{})
	topic := queue.TopicAnalysis
	msg := queue.Message{ID: "dup-1", Kind: "reanalyze", TraceID: "trace-dup"}
	mustPublish(t, b, topic, msg)
	mustPublish(t, b, topic, msg)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := b.js.Stream(ctx, streamName(b.prefix, topic))
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatalf("Stream.Info: %v", err)
	}
	if info.State.Msgs != 1 {
		t.Fatalf("stream holds %d messages after publishing the same ID twice, want 1", info.State.Msgs)
	}

	delivered := make(chan queue.Message, 4)
	runConsumer(t, b, topic, queue.ConsumeOptions{
		Durable:      "parse-dedupe",
		AckWait:      5 * time.Second,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		delivered <- msg
		return nil
	})
	if got := awaitValue(t, delivered, 5*time.Second, "deduplicated message"); got.ID != "dup-1" {
		t.Fatalf("delivered ID = %q, want dup-1", got.ID)
	}
	select {
	case extra := <-delivered:
		t.Fatalf("duplicate message ID was delivered twice: %+v", extra)
	case <-time.After(350 * time.Millisecond):
	}
	mustPublish(t, b, topic, queue.Message{ID: "dup-2", Kind: "reanalyze"})
	if got := awaitValue(t, delivered, 5*time.Second, "message with a fresh ID"); got.ID != "dup-2" {
		t.Fatalf("delivered ID = %q, want dup-2", got.ID)
	}
}

func TestMalformedMessageIsDroppedOnce(t *testing.T) {
	logger, logs := captureLogger()
	b := openTestBroker(t, Options{Logger: logger})
	topic := queue.TopicAnalysis
	subject, err := topicSubject(b.prefix, topic)
	if err != nil {
		t.Fatalf("topicSubject: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := b.js.Publish(ctx, subject, []byte("{not-json")); err != nil {
		t.Fatalf("publish malformed message: %v", err)
	}
	mustPublish(t, b, topic, queue.Message{ID: "valid-1", Kind: "reanalyze"})

	delivered := make(chan queue.Message, 2)
	var calls atomic.Int32
	runConsumer(t, b, topic, queue.ConsumeOptions{
		Durable:      "parse-malformed",
		AckWait:      5 * time.Second,
		FetchTimeout: 150 * time.Millisecond,
	}, func(_ context.Context, msg queue.Message) error {
		calls.Add(1)
		delivered <- msg
		return nil
	})
	if got := awaitValue(t, delivered, 5*time.Second, "valid message after malformed one"); got.ID != "valid-1" {
		t.Fatalf("delivered ID = %q, want valid-1", got.ID)
	}
	time.Sleep(350 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("handler calls = %d, want 1 (malformed message must not reach the handler)", got)
	}
	if n := strings.Count(logs.String(), "dropping malformed message"); n != 1 {
		t.Fatalf("malformed drop logged %d times, want 1: %s", n, logs.String())
	}
}

func TestConsumeValidatesInput(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()
	if err := b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "d"}, nil); err == nil {
		t.Fatal("Consume with nil handler succeeded, want error")
	}
	if err := b.Consume(ctx, queue.TopicAnalysis, queue.ConsumeOptions{}, func(context.Context, queue.Message) error { return nil }); err == nil {
		t.Fatal("Consume without Durable succeeded, want error")
	}
	if err := b.Publish(ctx, queue.Topic("bad topic*"), queue.Message{Kind: "parse"}); err == nil {
		t.Fatal("Publish to an invalid topic succeeded, want error")
	}
}

// --- heartbeat --------------------------------------------------------------

type recordingMsg struct {
	jetstream.Msg
	progress atomic.Int32
}

func (m *recordingMsg) InProgress() error {
	m.progress.Add(1)
	return nil
}

func TestHeartbeatCallsInProgressUntilStopped(t *testing.T) {
	msg := &recordingMsg{}
	stop := startHeartbeat(context.Background(), msg, 20*time.Millisecond)
	time.Sleep(75 * time.Millisecond)
	stop()
	count := msg.progress.Load()
	if count < 2 {
		t.Fatalf("InProgress calls = %d, want at least 2", count)
	}
	time.Sleep(60 * time.Millisecond)
	if after := msg.progress.Load(); after != count {
		t.Fatalf("heartbeat kept ticking after stop: %d -> %d", count, after)
	}

	ctx, cancel := context.WithCancel(context.Background())
	msg2 := &recordingMsg{}
	stop2 := startHeartbeat(ctx, msg2, 20*time.Millisecond)
	cancel()
	time.Sleep(80 * time.Millisecond)
	stop2()
	if got := msg2.progress.Load(); got > 1 {
		t.Fatalf("InProgress calls after ctx cancel = %d, want at most 1", got)
	}
}

func TestHeartbeatIntervalForAckWait(t *testing.T) {
	cases := []struct {
		ackWait time.Duration
		want    time.Duration
	}{
		{2 * time.Minute, 40 * time.Second},
		{300 * time.Millisecond, 100 * time.Millisecond},
		{time.Millisecond, minHeartbeatInterval},
	}
	for _, tc := range cases {
		if got := heartbeatIntervalFor(tc.ackWait); got != tc.want {
			t.Errorf("heartbeatIntervalFor(%s) = %s, want %s", tc.ackWait, got, tc.want)
		}
	}
}

// --- stats ------------------------------------------------------------------

func topicStatsFor(t *testing.T, stats queue.BrokerStats, topic queue.Topic) queue.TopicStats {
	t.Helper()
	for _, item := range stats.Topics {
		if item.Topic == string(topic) {
			return item
		}
	}
	t.Fatalf("stats missing topic %q: %+v", topic, stats.Topics)
	return queue.TopicStats{}
}

func TestStatsReportsStreamAndConsumerState(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()

	stats, err := b.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats() error = %v", err)
	}
	if !stats.Connected {
		t.Fatal("Stats().Connected = false, want true for an open embedded broker")
	}
	if len(stats.Topics) != len(knownTopics)+len(knownEventTopics) {
		t.Fatalf("Stats() topics = %d, want %d", len(stats.Topics), len(knownTopics)+len(knownEventTopics))
	}
	if analysis := topicStatsFor(t, stats, queue.TopicAnalysis); analysis.Stream != "trajecta_analysis" ||
		analysis.Subject != "trajecta.analysis" || analysis.Messages != 0 {
		t.Fatalf("empty analysis stats = %+v", analysis)
	}
	if audit := topicStatsFor(t, stats, queue.Topic(queue.EventMaskAudit)); audit.Stream != "trajecta_event_mask_audit" ||
		audit.Subject != "trajecta.event.mask.audit" || audit.Messages != 0 {
		t.Fatalf("empty mask.audit event stats = %+v", audit)
	}

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "stats-1", Kind: "reanalyze", TraceID: "trace-stats"})
	stats, err = b.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats() after publish error = %v", err)
	}
	analysis := topicStatsFor(t, stats, queue.TopicAnalysis)
	if analysis.Messages != 1 || analysis.Bytes == 0 {
		t.Fatalf("analysis stats after publish = %+v, want one stored message with bytes", analysis)
	}
	if analysis.Pending != 0 || analysis.AckPending != 0 || analysis.Consumers != 0 {
		t.Fatalf("analysis consumer counters before a consumer = %+v, want zero", analysis)
	}

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	runConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{
		Durable:    "stats-workers",
		AckWait:    time.Minute,
		MaxDeliver: 3,
	}, func(ctx context.Context, _ queue.Message) error {
		started <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	awaitValue(t, started, 5*time.Second, "analysis stats consumer to receive the message")

	stats, err = b.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats() with in-flight message error = %v", err)
	}
	analysis = topicStatsFor(t, stats, queue.TopicAnalysis)
	if analysis.Consumers != 1 || analysis.AckPending != 1 || analysis.Pending != 0 || analysis.Consumer == "" {
		t.Fatalf("analysis stats while message is in flight = %+v, want one consumer with one ack-pending message", analysis)
	}
	close(release)
	waitFor(t, 5*time.Second, "message to be acknowledged", func() bool {
		stats, err := b.Stats(ctx)
		if err != nil {
			return false
		}
		analysis := topicStatsFor(t, stats, queue.TopicAnalysis)
		return analysis.Messages == 0 && analysis.AckPending == 0
	})
}

func TestStatsReportsDisconnectedBroker(t *testing.T) {
	b := openTestBroker(t, Options{})
	if err := b.Close(context.Background()); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	stats, err := b.Stats(context.Background())
	if err == nil {
		t.Fatal("Stats() after Close returned nil error")
	}
	if stats.Connected {
		t.Fatal("Stats() after Close reports Connected = true")
	}
	for _, item := range stats.Topics {
		if item.Stream == "" || item.Subject == "" || item.Error == "" {
			t.Fatalf("closed topic stats = %+v, want stream/subject/error populated", item)
		}
	}
}
