package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

// runnerBackend is a fake queue.Backend that records each consumer's options
// and replays preloaded events/tasks through the handler. It lets the runner
// tests check that parse lanes subscribe to the cassette.recorded event streams
// and that analysis still consumes its task queue, without coupling to the real
// NATS or memory backends.
type runnerBackend struct {
	mu sync.Mutex

	events       map[queue.EventTopic][]queue.Event
	eventStarts  map[queue.EventTopic]chan struct{}
	eventOptions map[queue.EventTopic]queue.EventConsumeOptions
	eventErrors  map[queue.EventTopic][]error
	eventStartEr map[queue.EventTopic]error

	tasks       map[queue.Topic][]queue.Message
	taskStarts  map[queue.Topic]chan struct{}
	taskOptions map[queue.Topic]queue.ConsumeOptions
	taskErrors  map[queue.Topic][]error
}

var _ queue.Backend = (*runnerBackend)(nil)

func newRunnerBackend() *runnerBackend {
	b := &runnerBackend{
		events:       make(map[queue.EventTopic][]queue.Event),
		eventStarts:  make(map[queue.EventTopic]chan struct{}),
		eventOptions: make(map[queue.EventTopic]queue.EventConsumeOptions),
		eventErrors:  make(map[queue.EventTopic][]error),
		eventStartEr: make(map[queue.EventTopic]error),
		tasks:        make(map[queue.Topic][]queue.Message),
		taskStarts:   make(map[queue.Topic]chan struct{}),
		taskOptions:  make(map[queue.Topic]queue.ConsumeOptions),
		taskErrors:   make(map[queue.Topic][]error),
	}
	for _, topic := range []queue.EventTopic{queue.EventCassetteRecordedFresh, queue.EventCassetteRecordedBackfill} {
		b.eventStarts[topic] = make(chan struct{})
	}
	b.taskStarts[queue.TopicAnalysis] = make(chan struct{})
	return b
}

func (b *runnerBackend) Publish(context.Context, queue.Topic, queue.Message) error { return nil }
func (b *runnerBackend) PublishEvent(context.Context, queue.EventTopic, queue.Event) error {
	return nil
}
func (b *runnerBackend) Notify(context.Context, queue.Notification) error { return nil }
func (b *runnerBackend) SubscribeNotify(context.Context, queue.NotificationTopic, queue.NotificationHandler) error {
	return nil
}
func (b *runnerBackend) Close(context.Context) error { return nil }

func (b *runnerBackend) SubscribeEvent(ctx context.Context, topic queue.EventTopic, opts queue.EventConsumeOptions, handler queue.EventHandler) error {
	b.mu.Lock()
	b.eventOptions[topic] = opts
	startErr := b.eventStartEr[topic]
	started := b.eventStarts[topic]
	events := append([]queue.Event(nil), b.events[topic]...)
	b.mu.Unlock()
	if startErr != nil {
		return startErr
	}
	if started != nil {
		close(started)
	}
	for _, event := range events {
		if err := handler(ctx, event); err != nil {
			b.mu.Lock()
			b.eventErrors[topic] = append(b.eventErrors[topic], err)
			b.mu.Unlock()
		}
	}
	<-ctx.Done()
	return nil
}

func (b *runnerBackend) Consume(ctx context.Context, topic queue.Topic, opts queue.ConsumeOptions, handler queue.Handler) error {
	b.mu.Lock()
	b.taskOptions[topic] = opts
	started := b.taskStarts[topic]
	messages := append([]queue.Message(nil), b.tasks[topic]...)
	b.mu.Unlock()
	if started != nil {
		close(started)
	}
	for _, msg := range messages {
		if err := handler(ctx, msg); err != nil {
			b.mu.Lock()
			b.taskErrors[topic] = append(b.taskErrors[topic], err)
			b.mu.Unlock()
		}
	}
	<-ctx.Done()
	return nil
}

func (b *runnerBackend) eventResult(topic queue.EventTopic) (queue.EventConsumeOptions, []error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	opts := b.eventOptions[topic]
	errs := append([]error(nil), b.eventErrors[topic]...)
	return opts, errs
}

func (b *runnerBackend) taskResult(topic queue.Topic) (queue.ConsumeOptions, []error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	opts := b.taskOptions[topic]
	errs := append([]error(nil), b.taskErrors[topic]...)
	return opts, errs
}

type recordingTraceHandler struct {
	mu       sync.Mutex
	traces   []string
	seen     chan struct{}
	failWith error
}

func (h *recordingTraceHandler) HandleTrace(_ context.Context, traceID string) error {
	h.mu.Lock()
	h.traces = append(h.traces, traceID)
	failWith := h.failWith
	h.mu.Unlock()
	select {
	case h.seen <- struct{}{}:
	default:
	}
	return failWith
}

type recordingAnalysisHandler struct {
	mu   sync.Mutex
	jobs []int64
	seen chan struct{}
}

func (h *recordingAnalysisHandler) HandleJob(_ context.Context, jobID int64) error {
	h.mu.Lock()
	h.jobs = append(h.jobs, jobID)
	h.mu.Unlock()
	select {
	case h.seen <- struct{}{}:
	default:
	}
	return nil
}

type recordingPlanner struct {
	started chan struct{}
}

func (p *recordingPlanner) Run(ctx context.Context) {
	close(p.started)
	<-ctx.Done()
}

type staticSettings store.AnalysisQueueSettings

func (s staticSettings) Get() store.AnalysisQueueSettings { return store.AnalysisQueueSettings(s) }

type mutableSettings struct {
	mu      sync.Mutex
	current store.AnalysisQueueSettings
}

func (s *mutableSettings) Get() store.AnalysisQueueSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

func (s *mutableSettings) Set(settings store.AnalysisQueueSettings) {
	s.mu.Lock()
	s.current = settings
	s.mu.Unlock()
}

func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not start", what)
	}
}

func waitForSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not arrive", what)
	}
}

func cassetteRecordedEvent(t *testing.T, traceID, lane string) queue.Event {
	t.Helper()
	payload, err := json.Marshal(queue.CassetteRecorded{TraceID: traceID, Lane: lane})
	if err != nil {
		t.Fatalf("marshal CassetteRecorded: %v", err)
	}
	return queue.Event{ID: "parse:" + traceID + ":1", Kind: eventKindCassetteRecorded, Payload: payload}
}

func TestRunnerRoutesEachEventLaneAndAnalysisTask(t *testing.T) {
	backend := newRunnerBackend()
	backend.events[queue.EventCassetteRecordedFresh] = []queue.Event{cassetteRecordedEvent(t, "fresh-trace", store.ParsePriorityFresh)}
	backend.events[queue.EventCassetteRecordedBackfill] = []queue.Event{cassetteRecordedEvent(t, "backfill-trace", store.ParsePriorityBackfill)}
	backend.tasks[queue.TopicAnalysis] = []queue.Message{{Kind: "analysis", AnalysisJobID: 42}}

	traceHandler := &recordingTraceHandler{seen: make(chan struct{}, 2)}
	analysisHandler := &recordingAnalysisHandler{seen: make(chan struct{}, 1)}
	planner := &recordingPlanner{started: make(chan struct{})}
	settings := staticSettings(store.AnalysisQueueSettings{
		BackfillEnabled:      true,
		BackfillBatchSize:    3,
		BackfillIntervalMs:   750,
		BackfillChunkSize:    10,
		BackfillLowWatermark: 5,
		BackfillScope:        store.BackfillScopeDeclarers,
	})

	runner := NewRunner(RunnerOptions{
		Backend:  backend,
		Parser:   traceHandler,
		Planner:  planner,
		Analysis: analysisHandler,
		Settings: settings,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()

	for _, topic := range []queue.EventTopic{queue.EventCassetteRecordedFresh, queue.EventCassetteRecordedBackfill} {
		waitFor(t, backend.eventStarts[topic], "event consumer for "+string(topic))
	}
	waitFor(t, backend.taskStarts[queue.TopicAnalysis], "analysis consumer")
	waitFor(t, planner.started, "backfill planner")

	for i := 0; i < 2; i++ {
		waitForSignal(t, traceHandler.seen, "parse handler delivery")
	}
	waitForSignal(t, analysisHandler.seen, "analysis handler delivery")

	traceHandler.mu.Lock()
	gotTraces := append([]string(nil), traceHandler.traces...)
	traceHandler.mu.Unlock()
	sort.Strings(gotTraces)
	if len(gotTraces) != 2 || gotTraces[0] != "backfill-trace" || gotTraces[1] != "fresh-trace" {
		t.Fatalf("handled traces = %v, want both lanes", gotTraces)
	}
	analysisHandler.mu.Lock()
	gotJobs := append([]int64(nil), analysisHandler.jobs...)
	analysisHandler.mu.Unlock()
	if len(gotJobs) != 1 || gotJobs[0] != 42 {
		t.Fatalf("handled analysis jobs = %v, want [42]", gotJobs)
	}
	if _, errs := backend.eventResult(queue.EventCassetteRecordedFresh); len(errs) != 0 {
		t.Fatalf("fresh event handler errors = %v", errs)
	}
	if _, errs := backend.eventResult(queue.EventCassetteRecordedBackfill); len(errs) != 0 {
		t.Fatalf("backfill event handler errors = %v", errs)
	}
	if _, errs := backend.taskResult(queue.TopicAnalysis); len(errs) != 0 {
		t.Fatalf("analysis handler errors = %v", errs)
	}

	freshOpts, _ := backend.eventResult(queue.EventCassetteRecordedFresh)
	backfillOpts, _ := backend.eventResult(queue.EventCassetteRecordedBackfill)
	analysisOpts, _ := backend.taskResult(queue.TopicAnalysis)
	if freshOpts.Group != "parse-workers" || backfillOpts.Group != "parse-workers" {
		t.Fatalf("event consumer groups = fresh %q, backfill %q; want parse-workers", freshOpts.Group, backfillOpts.Group)
	}
	if freshOpts.AckWait != 2*time.Minute || freshOpts.MaxDeliver != 100 || freshOpts.FetchTimeout != time.Second {
		t.Fatalf("fresh event consumer options = %+v, want AckWait 2m, MaxDeliver 100, FetchTimeout 1s", freshOpts)
	}
	if backfillOpts.AckWait != 2*time.Minute || backfillOpts.MaxDeliver != 100 || backfillOpts.FetchTimeout != time.Second {
		t.Fatalf("backfill event consumer options = %+v, want AckWait 2m, MaxDeliver 100, FetchTimeout 1s", backfillOpts)
	}
	if freshOpts.BatchPolicy != nil {
		t.Fatal("fresh parse lane must not be throttled")
	}
	if backfillOpts.BatchPolicy == nil {
		t.Fatal("backfill consumer has no batch policy")
	}
	if batch, interval := backfillOpts.BatchPolicy(); batch != 3 || interval != 750*time.Millisecond {
		t.Fatalf("backfill policy = (%d, %s), want (3, 750ms)", batch, interval)
	}
	if analysisOpts.Durable != "analysis-workers" || analysisOpts.AckWait != 2*time.Minute ||
		analysisOpts.MaxDeliver != 10 || analysisOpts.FetchTimeout != time.Second || analysisOpts.BatchPolicy != nil {
		t.Fatalf("analysis consumer options = %+v, want durable analysis-workers, AckWait 2m, MaxDeliver 10, FetchTimeout 1s", analysisOpts)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Runner.Run() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Runner.Run() did not stop after cancellation")
	}
}

func TestBackfillEventLaneFollowsLiveSettingsWhileFreshIsUnthrottled(t *testing.T) {
	backend := newRunnerBackend()
	settings := &mutableSettings{current: store.AnalysisQueueSettings{
		BackfillEnabled:    false,
		BackfillBatchSize:  2,
		BackfillIntervalMs: 500,
	}}
	runner := NewRunner(RunnerOptions{
		Backend:  backend,
		Parser:   &recordingTraceHandler{seen: make(chan struct{}, 1)},
		Settings: settings,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()

	waitFor(t, backend.eventStarts[queue.EventCassetteRecordedFresh], "fresh event consumer")
	waitFor(t, backend.eventStarts[queue.EventCassetteRecordedBackfill], "backfill event consumer")

	freshOpts, _ := backend.eventResult(queue.EventCassetteRecordedFresh)
	backfillOpts, _ := backend.eventResult(queue.EventCassetteRecordedBackfill)
	if freshOpts.BatchPolicy != nil {
		t.Fatal("fresh parse lane must stay unthrottled while backfill is paused")
	}
	if backfillOpts.BatchPolicy == nil {
		t.Fatal("backfill consumer has no batch policy")
	}

	// Paused: batch 0 makes the event consumer idle, with a positive wait.
	if batch, wait := backfillOpts.BatchPolicy(); batch != 0 || wait <= 0 {
		t.Fatalf("paused backfill policy = (%d, %s), want batch 0 and a positive wait", batch, wait)
	}

	// Re-enabling backfill changes the pacing without restarting the consumer.
	settings.Set(store.AnalysisQueueSettings{
		BackfillEnabled:    true,
		BackfillBatchSize:  4,
		BackfillIntervalMs: 900,
	})
	if batch, wait := backfillOpts.BatchPolicy(); batch != 4 || wait != 900*time.Millisecond {
		t.Fatalf("resumed backfill policy = (%d, %s), want (4, 900ms)", batch, wait)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Runner.Run() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Runner.Run() did not stop after cancellation")
	}
}

func TestBackfillBatchPolicyDefaultsAndPause(t *testing.T) {
	runner := &Runner{}
	if batch, wait := runner.backfillBatchPolicy()(); batch != 2 || wait != 5*time.Second {
		t.Fatalf("nil settings policy = (%d, %s), want (2, 5s)", batch, wait)
	}

	runner = &Runner{settings: staticSettings(store.AnalysisQueueSettings{
		BackfillEnabled:    false,
		BackfillBatchSize:  2,
		BackfillIntervalMs: 500,
	})}
	batch, wait := runner.backfillBatchPolicy()()
	if batch != 0 || wait <= 0 {
		t.Fatalf("paused policy = (%d, %s), want batch 0 and a positive wait", batch, wait)
	}
}

func TestHandleCassetteRecordedDecodesAndRejectsMalformedEvents(t *testing.T) {
	traceHandler := &recordingTraceHandler{seen: make(chan struct{}, 1)}
	runner := &Runner{parser: traceHandler}

	if err := runner.handleCassetteRecorded(context.Background(), cassetteRecordedEvent(t, "trace-ok", store.ParsePriorityFresh)); err != nil {
		t.Fatalf("handleCassetteRecorded(valid) error = %v", err)
	}
	traceHandler.mu.Lock()
	traces := append([]string(nil), traceHandler.traces...)
	traceHandler.mu.Unlock()
	if len(traces) != 1 || traces[0] != "trace-ok" {
		t.Fatalf("parsed traces = %v, want [trace-ok]", traces)
	}

	malformed := []struct {
		name  string
		event queue.Event
	}{
		{name: "empty payload", event: queue.Event{Kind: eventKindCassetteRecorded}},
		{name: "invalid json", event: queue.Event{Kind: eventKindCassetteRecorded, Payload: json.RawMessage(`not-json`)}},
		{name: "missing trace id", event: queue.Event{Kind: eventKindCassetteRecorded, Payload: json.RawMessage(`{"lane":"fresh"}`)}},
	}
	for _, tc := range malformed {
		t.Run(tc.name, func(t *testing.T) {
			err := runner.handleCassetteRecorded(context.Background(), tc.event)
			if err == nil {
				t.Fatal("handleCassetteRecorded() returned nil, want a terminal error")
			}
			if !queue.IsTerminal(err) {
				t.Fatalf("handleCassetteRecorded() error = %v, want a queue.Terminal error", err)
			}
		})
	}

	// A real parse failure keeps its retry semantics: it is not wrapped as
	// terminal, so the event backend redelivers the event.
	sentinel := errors.New("cassette temporarily unavailable")
	failing := &Runner{parser: &recordingTraceHandler{seen: make(chan struct{}, 1), failWith: sentinel}}
	err := failing.handleCassetteRecorded(context.Background(), cassetteRecordedEvent(t, "trace-fail", store.ParsePriorityFresh))
	if !errors.Is(err, sentinel) {
		t.Fatalf("handleCassetteRecorded(parse failure) error = %v, want %v", err, sentinel)
	}
	if queue.IsTerminal(err) {
		t.Fatalf("parse failure was wrapped as terminal: %v", err)
	}
}

func TestRunnerExitsWhenIdleAndCancelled(t *testing.T) {
	backend := newRunnerBackend()
	runner := NewRunner(RunnerOptions{
		Backend:  backend,
		Parser:   &recordingTraceHandler{seen: make(chan struct{}, 1)},
		Analysis: &recordingAnalysisHandler{seen: make(chan struct{}, 1)},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()

	waitFor(t, backend.eventStarts[queue.EventCassetteRecordedFresh], "fresh event consumer")
	waitFor(t, backend.eventStarts[queue.EventCassetteRecordedBackfill], "backfill event consumer")
	waitFor(t, backend.taskStarts[queue.TopicAnalysis], "analysis consumer")

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Runner.Run() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Runner.Run() did not exit after cancellation with idle consumers")
	}
}

func TestRunnerRequiresBackend(t *testing.T) {
	if err := NewRunner(RunnerOptions{}).Run(context.Background()); err == nil {
		t.Fatal("Run() without a backend returned nil error")
	}
	var nilRunner *Runner
	if err := nilRunner.Run(context.Background()); err == nil {
		t.Fatal("nil Runner.Run() returned nil error")
	}
}

func TestRunnerReturnsConsumerSetupError(t *testing.T) {
	backend := newRunnerBackend()
	setupErr := errors.New("cannot subscribe to backfill events")
	backend.eventStartEr[queue.EventCassetteRecordedBackfill] = setupErr
	runner := NewRunner(RunnerOptions{
		Backend:  backend,
		Parser:   &recordingTraceHandler{seen: make(chan struct{}, 1)},
		Analysis: &recordingAnalysisHandler{seen: make(chan struct{}, 1)},
	})
	done := make(chan error, 1)
	go func() { done <- runner.Run(context.Background()) }()
	select {
	case err := <-done:
		if !errors.Is(err, setupErr) {
			t.Fatalf("Runner.Run() error = %v, want %v", err, setupErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Runner.Run() did not return the consumer setup error")
	}
}
