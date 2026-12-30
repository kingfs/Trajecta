package jobqueue

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

type runnerBroker struct {
	mu       sync.Mutex
	messages map[queue.Topic][]queue.Message
	started  map[queue.Topic]chan struct{}
	options  map[queue.Topic]queue.ConsumeOptions
}

func newRunnerBroker() *runnerBroker {
	b := &runnerBroker{
		messages: make(map[queue.Topic][]queue.Message),
		started:  make(map[queue.Topic]chan struct{}),
		options:  make(map[queue.Topic]queue.ConsumeOptions),
	}
	for _, topic := range []queue.Topic{queue.TopicParseFresh, queue.TopicParseBackfill, queue.TopicAnalysis} {
		b.started[topic] = make(chan struct{})
	}
	return b
}

func (b *runnerBroker) Publish(context.Context, queue.Topic, queue.Message) error { return nil }
func (b *runnerBroker) Close(context.Context) error                               { return nil }

func (b *runnerBroker) Consume(ctx context.Context, topic queue.Topic, opts queue.ConsumeOptions, handler queue.Handler) error {
	b.mu.Lock()
	b.options[topic] = opts
	started := b.started[topic]
	b.mu.Unlock()
	close(started)
	for _, msg := range b.messages[topic] {
		if err := handler(ctx, msg); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return nil
}

type recordingTraceHandler struct {
	mu     sync.Mutex
	traces []string
	seen   chan struct{}
}

func (h *recordingTraceHandler) HandleTrace(_ context.Context, traceID string) error {
	h.mu.Lock()
	h.traces = append(h.traces, traceID)
	h.mu.Unlock()
	select {
	case h.seen <- struct{}{}:
	default:
	}
	return nil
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

func TestRunnerRoutesEachTopicToItsHandler(t *testing.T) {
	broker := newRunnerBroker()
	broker.messages[queue.TopicParseFresh] = []queue.Message{{Kind: "parse", TraceID: "fresh-trace"}}
	broker.messages[queue.TopicParseBackfill] = []queue.Message{{Kind: "parse", TraceID: "backfill-trace"}}
	broker.messages[queue.TopicAnalysis] = []queue.Message{{Kind: "analysis", AnalysisJobID: 42}}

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
		Broker:   broker,
		Parser:   traceHandler,
		Planner:  planner,
		Analysis: analysisHandler,
		Settings: settings,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()

	for _, topic := range []queue.Topic{queue.TopicParseFresh, queue.TopicParseBackfill, queue.TopicAnalysis} {
		select {
		case <-broker.started[topic]:
		case <-time.After(5 * time.Second):
			t.Fatalf("consumer for %s did not start", topic)
		}
	}
	select {
	case <-planner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("backfill planner did not start")
	}
	for i := 0; i < 2; i++ {
		select {
		case <-traceHandler.seen:
		case <-time.After(5 * time.Second):
			t.Fatal("parse handler did not receive both lanes")
		}
	}
	select {
	case <-analysisHandler.seen:
	case <-time.After(5 * time.Second):
		t.Fatal("analysis handler did not receive its message")
	}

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

	broker.mu.Lock()
	backfillOpts := broker.options[queue.TopicParseBackfill]
	freshOpts := broker.options[queue.TopicParseFresh]
	broker.mu.Unlock()
	if backfillOpts.BatchPolicy == nil {
		t.Fatal("backfill consumer has no batch policy")
	}
	if batch, interval := backfillOpts.BatchPolicy(); batch != 3 || interval != 750*time.Millisecond {
		t.Fatalf("backfill policy = (%d, %s), want (3, 750ms)", batch, interval)
	}
	if freshOpts.BatchPolicy != nil {
		t.Fatal("fresh parse lane should use the default immediate batch policy")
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

func TestBackfillPolicyPausesWhenDisabled(t *testing.T) {
	runner := &Runner{settings: staticSettings(store.AnalysisQueueSettings{
		BackfillEnabled:    false,
		BackfillBatchSize:  2,
		BackfillIntervalMs: 500,
	})}
	batch, wait := runner.backfillBatchPolicy()()
	if batch != 0 || wait <= 0 {
		t.Fatalf("paused policy = (%d, %s), want batch 0 and a positive wait", batch, wait)
	}
}
