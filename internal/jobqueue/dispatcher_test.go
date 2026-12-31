package jobqueue

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

type publishedMessage struct {
	topic queue.Topic
	msg   queue.Message
}

type fakeBroker struct {
	mu       sync.Mutex
	pubs     []publishedMessage
	failNext error
}

func (f *fakeBroker) Publish(_ context.Context, topic queue.Topic, msg queue.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return err
	}
	f.pubs = append(f.pubs, publishedMessage{topic: topic, msg: msg})
	return nil
}

func (f *fakeBroker) Consume(context.Context, queue.Topic, queue.ConsumeOptions, queue.Handler) error {
	return nil
}

func (f *fakeBroker) Close(context.Context) error { return nil }

func (f *fakeBroker) published() []publishedMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]publishedMessage, len(f.pubs))
	copy(out, f.pubs)
	return out
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.NewWithDatabase(t.TempDir(), "sqlite", "", 1, 1)
	if err != nil {
		t.Fatalf("NewWithDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestDispatcherPublishesOnWriteAndRelaySkipsSeenRows(t *testing.T) {
	st := newTestStore(t)
	broker := &fakeBroker{}
	dispatcher := NewDispatcher(broker)
	st.SetTaskDispatcher(dispatcher)

	if err := st.EnqueueParseJob("trace-fresh"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	job, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-fresh",
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	published := broker.published()
	if len(published) != 2 {
		t.Fatalf("published %d messages, want parse + analysis", len(published))
	}
	if published[0].topic != queue.TopicParseFresh || published[0].msg.TraceID != "trace-fresh" {
		t.Fatalf("parse publish = %+v, want fresh trace-fresh", published[0])
	}
	if published[1].topic != queue.TopicAnalysis || published[1].msg.AnalysisJobID != job.ID {
		t.Fatalf("analysis publish = %+v, want job %d", published[1], job.ID)
	}

	// The ledger rows are still queued (no worker ran). The relay must not
	// re-publish rows the write path already announced.
	if n, err := dispatcher.PublishPending(context.Background(), st, 100); err != nil || n != 0 {
		t.Fatalf("PublishPending() = %d, %v; want 0, nil", n, err)
	}

	// A second enqueue is a new generation and must be published immediately.
	if err := st.EnqueueParseJob("trace-fresh"); err != nil {
		t.Fatalf("EnqueueParseJob(second) error = %v", err)
	}
	if published = broker.published(); len(published) != 3 {
		t.Fatalf("published %d messages after re-enqueue, want 3", len(published))
	}
}

func TestDispatcherRelayPublishesRowsWrittenWithoutDispatcher(t *testing.T) {
	st := newTestStore(t)
	if err := st.EnqueueParseJobInLane("trace-backfill", store.ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobInLane() error = %v", err)
	}
	if _, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-backfill",
	}); err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}
	if _, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-inline",
		Status:     store.AnalysisJobStatusRunning,
		Attempts:   1,
	}); err != nil {
		t.Fatalf("CreateAnalysisJob(running) error = %v", err)
	}

	broker := &fakeBroker{}
	dispatcher := NewDispatcher(broker)
	n, err := dispatcher.PublishPending(context.Background(), st, 100)
	if err != nil {
		t.Fatalf("PublishPending() error = %v", err)
	}
	if n != 2 {
		t.Fatalf("PublishPending() = %d, want backfill parse + queued analysis only", n)
	}
	published := broker.published()
	if published[0].topic != queue.TopicParseBackfill || published[0].msg.Lane != store.ParsePriorityBackfill {
		t.Fatalf("backfill publish = %+v", published[0])
	}
	if published[1].topic != queue.TopicAnalysis {
		t.Fatalf("analysis publish topic = %q, want analysis", published[1].topic)
	}
	if n, err = dispatcher.PublishPending(context.Background(), st, 100); err != nil || n != 0 {
		t.Fatalf("second PublishPending() = %d, %v; want 0, nil", n, err)
	}

	// A row that failed to publish on the direct path stays recoverable.
	st.SetTaskDispatcher(dispatcher)
	broker.failNext = errors.New("broker down")
	if err := st.EnqueueParseJob("trace-retry"); err != nil {
		t.Fatalf("EnqueueParseJob(retry) error = %v", err)
	}
	if published = broker.published(); len(published) != 2 {
		t.Fatalf("failed publish leaked a message: %+v", published)
	}
	if n, err = dispatcher.PublishPending(context.Background(), st, 100); err != nil || n != 1 {
		t.Fatalf("PublishPending() after failure = %d, %v; want 1, nil", n, err)
	}
}
