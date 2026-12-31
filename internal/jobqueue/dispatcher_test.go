package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

type publishedMessage struct {
	topic queue.Topic
	msg   queue.Message
}

type publishedEvent struct {
	topic queue.EventTopic
	event queue.Event
}

// fakeBackend implements queue.Backend and records every publish without
// delivering anything. Parse dispatches are events and analysis dispatches are
// task messages; both land in separate slices so a test can assert which lane
// actually carried the work.
type fakeBackend struct {
	mu     sync.Mutex
	pubs   []publishedMessage
	events []publishedEvent
	// failNextEvent only fails the next PublishEvent; failNextPublish only fails
	// the next Publish. Tests use them to exercise relay recovery separately.
	failNextEvent   error
	failNextPublish error
}

var _ queue.Backend = (*fakeBackend)(nil)

func (f *fakeBackend) Publish(_ context.Context, topic queue.Topic, msg queue.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNextPublish != nil {
		err := f.failNextPublish
		f.failNextPublish = nil
		return err
	}
	f.pubs = append(f.pubs, publishedMessage{topic: topic, msg: msg})
	return nil
}

func (f *fakeBackend) Consume(context.Context, queue.Topic, queue.ConsumeOptions, queue.Handler) error {
	return nil
}

func (f *fakeBackend) PublishEvent(_ context.Context, topic queue.EventTopic, event queue.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNextEvent != nil {
		err := f.failNextEvent
		f.failNextEvent = nil
		return err
	}
	f.events = append(f.events, publishedEvent{topic: topic, event: event})
	return nil
}

func (f *fakeBackend) SubscribeEvent(context.Context, queue.EventTopic, queue.EventConsumeOptions, queue.EventHandler) error {
	return nil
}

func (f *fakeBackend) Notify(context.Context, queue.Notification) error { return nil }

func (f *fakeBackend) SubscribeNotify(context.Context, queue.NotificationTopic, queue.NotificationHandler) error {
	return nil
}

func (f *fakeBackend) Close(context.Context) error { return nil }

func (f *fakeBackend) published() []publishedMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]publishedMessage, len(f.pubs))
	copy(out, f.pubs)
	return out
}

func (f *fakeBackend) publishedEvents() []publishedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]publishedEvent, len(f.events))
	copy(out, f.events)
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

func decodeCassetteRecorded(t *testing.T, event queue.Event) queue.CassetteRecorded {
	t.Helper()
	var payload queue.CassetteRecorded
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		t.Fatalf("decode CassetteRecorded payload %s: %v", event.Payload, err)
	}
	return payload
}

func TestDispatcherPublishesParseEventAndAnalysisTaskOnWrite(t *testing.T) {
	st := newTestStore(t)
	backend := &fakeBackend{}
	dispatcher := NewDispatcher(backend)
	st.SetTaskDispatcher(dispatcher)

	if err := st.EnqueueParseJob("trace-fresh"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	parseJob, err := st.GetParseJobByTraceID("trace-fresh")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	job, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-fresh",
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}

	events := backend.publishedEvents()
	if len(events) != 1 {
		t.Fatalf("published %d events, want one cassette.recorded event", len(events))
	}
	if events[0].topic != queue.EventCassetteRecordedFresh {
		t.Fatalf("parse event topic = %q, want %q", events[0].topic, queue.EventCassetteRecordedFresh)
	}
	if events[0].event.Kind != "cassette.recorded" {
		t.Fatalf("parse event kind = %q, want cassette.recorded", events[0].event.Kind)
	}
	if want := parseMessageID(parseJob); events[0].event.ID != want {
		t.Fatalf("parse event id = %q, want %q", events[0].event.ID, want)
	}
	if events[0].event.ID == "" || !strings.HasPrefix(events[0].event.ID, "parse:trace-fresh") {
		t.Fatalf("parse event id = %q, want parse:<trace id> rule", events[0].event.ID)
	}
	if got := decodeCassetteRecorded(t, events[0].event); got != (queue.CassetteRecorded{TraceID: "trace-fresh", Lane: "fresh"}) {
		t.Fatalf("parse event payload = %+v, want trace-fresh/fresh", got)
	}

	published := backend.published()
	if len(published) != 1 {
		t.Fatalf("published %d task messages, want one analysis task", len(published))
	}
	if published[0].topic != queue.TopicAnalysis || published[0].msg.Kind != "analysis" ||
		published[0].msg.AnalysisJobID != job.ID || published[0].msg.ID != "analysis:1" {
		t.Fatalf("analysis publish = %+v, want analysis task for job %d", published[0], job.ID)
	}

	// The ledger rows are still queued (no worker ran). The relay must not
	// re-publish rows the write path already announced.
	if n, err := dispatcher.PublishPending(context.Background(), st, 100); err != nil || n != 0 {
		t.Fatalf("PublishPending() = %d, %v; want 0, nil", n, err)
	}
	if got := len(backend.publishedEvents()); got != 1 {
		t.Fatalf("relay re-published parse event: have %d events, want 1", got)
	}

	// A second enqueue is a new generation and must be published immediately
	// with a new event id derived from the new updated_at.
	if err := st.EnqueueParseJob("trace-fresh"); err != nil {
		t.Fatalf("EnqueueParseJob(second) error = %v", err)
	}
	rejob, err := st.GetParseJobByTraceID("trace-fresh")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(second) error = %v", err)
	}
	events = backend.publishedEvents()
	if len(events) != 2 {
		t.Fatalf("published %d events after re-enqueue, want 2", len(events))
	}
	if want := parseMessageID(rejob); events[1].event.ID != want {
		t.Fatalf("second parse event id = %q, want %q", events[1].event.ID, want)
	}
	if events[1].event.ID == events[0].event.ID {
		t.Fatalf("re-enqueue reused event id %q; want a new generation", events[1].event.ID)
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

	backend := &fakeBackend{}
	dispatcher := NewDispatcher(backend)
	n, err := dispatcher.PublishPending(context.Background(), st, 100)
	if err != nil {
		t.Fatalf("PublishPending() error = %v", err)
	}
	if n != 2 {
		t.Fatalf("PublishPending() = %d, want backfill parse event + queued analysis task only", n)
	}
	events := backend.publishedEvents()
	if len(events) != 1 {
		t.Fatalf("published %d events, want one backfill parse event", len(events))
	}
	if events[0].topic != queue.EventCassetteRecordedBackfill {
		t.Fatalf("backfill event topic = %q, want %q", events[0].topic, queue.EventCassetteRecordedBackfill)
	}
	if got := decodeCassetteRecorded(t, events[0].event); got != (queue.CassetteRecorded{TraceID: "trace-backfill", Lane: "backfill"}) {
		t.Fatalf("backfill event payload = %+v, want trace-backfill/backfill", got)
	}
	published := backend.published()
	if len(published) != 1 || published[0].topic != queue.TopicAnalysis {
		t.Fatalf("analysis publishes = %+v, want one analysis task", published)
	}
	if n, err = dispatcher.PublishPending(context.Background(), st, 100); err != nil || n != 0 {
		t.Fatalf("second PublishPending() = %d, %v; want 0, nil", n, err)
	}

	// A parse event that failed to publish on the direct path stays recoverable.
	st.SetTaskDispatcher(dispatcher)
	backend.failNextEvent = errors.New("event bus down")
	if err := st.EnqueueParseJob("trace-retry"); err != nil {
		t.Fatalf("EnqueueParseJob(retry) error = %v", err)
	}
	if got := len(backend.publishedEvents()); got != 1 {
		t.Fatalf("failed event publish leaked an event: have %d, want 1", got)
	}
	if n, err = dispatcher.PublishPending(context.Background(), st, 100); err != nil || n != 1 {
		t.Fatalf("PublishPending() after event failure = %d, %v; want 1, nil", n, err)
	}
	events = backend.publishedEvents()
	if len(events) != 2 || decodeCassetteRecorded(t, events[1].event).TraceID != "trace-retry" {
		t.Fatalf("recovered events = %+v, want trace-retry backfill/fresh event", events)
	}
	if events[1].topic != queue.EventCassetteRecordedFresh {
		t.Fatalf("recovered event topic = %q, want %q", events[1].topic, queue.EventCassetteRecordedFresh)
	}

	// An analysis task that failed to publish is recovered the same way.
	backend.failNextPublish = errors.New("task broker down")
	job, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-retry",
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(analysis retry) error = %v", err)
	}
	if got := len(backend.published()); got != 1 {
		t.Fatalf("failed task publish leaked a message: have %d, want 1", got)
	}
	if n, err = dispatcher.PublishPending(context.Background(), st, 100); err != nil || n != 1 {
		t.Fatalf("PublishPending() after task failure = %d, %v; want 1, nil", n, err)
	}
	published = backend.published()
	if len(published) != 2 || published[1].msg.AnalysisJobID != job.ID {
		t.Fatalf("recovered task publishes = %+v, want analysis job %d", published, job.ID)
	}
}

func TestDispatcherParseMessageIDRule(t *testing.T) {
	t.Parallel()
	if got := parseMessageID(store.ParseJobRecord{TraceID: "trace-zero"}); got != "parse:trace-zero" {
		t.Fatalf("parseMessageID(zero updated_at) = %q, want parse:trace-zero", got)
	}
	updated := time.Date(2026, 1, 2, 3, 4, 5, 678, time.UTC)
	want := "parse:trace-1:1767323045000000678"
	if got := parseMessageID(store.ParseJobRecord{TraceID: "trace-1", UpdatedAt: updated}); got != want {
		t.Fatalf("parseMessageID(updated_at) = %q, want %q", got, want)
	}
}

func TestDispatcherDirectDispatchDefaultsToFreshAndHonoursNilBackend(t *testing.T) {
	backend := &fakeBackend{}
	dispatcher := NewDispatcher(backend)
	// A job record with no priority still targets the fresh event stream, and
	// an unset UpdatedAt falls back to the trace-only id.
	if err := dispatcher.DispatchParse(context.Background(), store.ParseJobRecord{TraceID: "trace-zero"}); err != nil {
		t.Fatalf("DispatchParse() error = %v", err)
	}
	events := backend.publishedEvents()
	if len(events) != 1 {
		t.Fatalf("DispatchParse() published %d events, want 1", len(events))
	}
	if events[0].topic != queue.EventCassetteRecordedFresh || events[0].event.ID != "parse:trace-zero" {
		t.Fatalf("event = %+v, want fresh topic and parse:trace-zero id", events[0])
	}
	if got := decodeCassetteRecorded(t, events[0].event); got != (queue.CassetteRecorded{TraceID: "trace-zero", Lane: "fresh"}) {
		t.Fatalf("payload = %+v, want trace-zero/fresh", got)
	}

	var nilDispatcher *Dispatcher
	if err := nilDispatcher.DispatchParse(context.Background(), store.ParseJobRecord{TraceID: "trace"}); err == nil {
		t.Fatal("nil dispatcher DispatchParse() returned nil error")
	}
	if err := nilDispatcher.DispatchAnalysis(context.Background(), store.AnalysisJobRecord{ID: 1}); err == nil {
		t.Fatal("nil dispatcher DispatchAnalysis() returned nil error")
	}
	if n, err := nilDispatcher.PublishPending(context.Background(), nil, 10); err != nil || n != 0 {
		t.Fatalf("nil dispatcher PublishPending() = %d, %v; want 0, nil", n, err)
	}
	unconfigured := NewDispatcher(nil)
	if err := unconfigured.DispatchParse(context.Background(), store.ParseJobRecord{TraceID: "trace"}); err == nil {
		t.Fatal("nil backend DispatchParse() returned nil error")
	}
	if n, err := unconfigured.PublishPending(context.Background(), newTestStore(t), 10); err != nil || n != 0 {
		t.Fatalf("nil backend PublishPending() = %d, %v; want 0, nil", n, err)
	}
}
