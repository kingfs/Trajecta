package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	// failEvents/failPublishes fail every publish until cleared, modelling a
	// broker that stays unavailable across multiple relay ticks.
	failEvents    error
	failPublishes error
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
	if f.failPublishes != nil {
		return f.failPublishes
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
	if f.failEvents != nil {
		return f.failEvents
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

// The relay's limit is a per-tick batch, not a permanent window: a queued
// parse backlog larger than the default 500 must be visited to the end, and a
// row that becomes queued while the relay is part-way through the backlog must
// still be announced on the next sweep rather than starved.
func TestRelayWalksParseBacklogBeyondLimit(t *testing.T) {
	st := newTestStore(t)
	traceIDs := make([]string, 0, defaultRelayLimit+1)
	for i := 0; i < defaultRelayLimit+5; i++ {
		traceIDs = append(traceIDs, fmt.Sprintf("trace-backlog-%04d", i))
	}
	if _, err := st.EnqueueParseJobsInLane(traceIDs, store.ParsePriorityBackfill); err != nil {
		t.Fatalf("EnqueueParseJobsInLane() error = %v", err)
	}

	backend := &fakeBackend{}
	dispatcher := NewDispatcher(backend)
	ctx := context.Background()

	if n, err := dispatcher.PublishPending(ctx, st, defaultRelayLimit); err != nil || n != defaultRelayLimit {
		t.Fatalf("first PublishPending() = %d, %v; want the default limit", n, err)
	}
	if got := len(backend.publishedEvents()); got != defaultRelayLimit {
		t.Fatalf("events after first tick = %d, want %d", got, defaultRelayLimit)
	}

	// A new queued row must not push the remaining older rows out of the scan.
	if err := st.EnqueueParseJob("trace-arrived-during-sweep"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	if n, err := dispatcher.PublishPending(ctx, st, defaultRelayLimit); err != nil || n != 6 {
		t.Fatalf("second PublishPending() = %d, %v; want the remaining 5 plus the new row", n, err)
	}
	// The next tick starts a fresh sweep; every row is still queued and seen,
	// so it must not re-announce them (no duplicate storm inside the TTL).
	if n, err := dispatcher.PublishPending(ctx, st, defaultRelayLimit); err != nil || n != 0 {
		t.Fatalf("third PublishPending() = %d, %v; want 0, nil", n, err)
	}

	recovered := map[string]int{}
	for _, event := range backend.publishedEvents() {
		if event.topic != queue.EventCassetteRecordedBackfill && event.topic != queue.EventCassetteRecordedFresh {
			t.Fatalf("unexpected parse event topic %q", event.topic)
		}
		payload := decodeCassetteRecorded(t, event.event)
		recovered[payload.TraceID]++
	}
	if len(recovered) != defaultRelayLimit+6 {
		t.Fatalf("relayed %d distinct traces, want %d", len(recovered), defaultRelayLimit+6)
	}
	for _, traceID := range append(traceIDs, "trace-arrived-during-sweep") {
		if recovered[traceID] != 1 {
			t.Fatalf("trace %s relayed %d times, want once", traceID, recovered[traceID])
		}
	}
}

func TestRelayWalksAnalysisBacklogBeyondLimit(t *testing.T) {
	st := newTestStore(t)
	jobIDs := make(map[int64]struct{}, defaultRelayLimit+6)
	for i := 0; i < defaultRelayLimit+5; i++ {
		job, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
			JobType:    "trace_reanalyze",
			TargetType: "trace",
			TargetID:   fmt.Sprintf("trace-analysis-backlog-%04d", i),
		})
		if err != nil {
			t.Fatalf("CreateAnalysisJob(%d) error = %v", i, err)
		}
		jobIDs[job.ID] = struct{}{}
	}

	backend := &fakeBackend{}
	dispatcher := NewDispatcher(backend)
	ctx := context.Background()

	if n, err := dispatcher.PublishPending(ctx, st, defaultRelayLimit); err != nil || n != defaultRelayLimit {
		t.Fatalf("first PublishPending() = %d, %v; want the default limit", n, err)
	}
	extra, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-analysis-arrived-during-sweep",
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob(extra) error = %v", err)
	}
	jobIDs[extra.ID] = struct{}{}
	if n, err := dispatcher.PublishPending(ctx, st, defaultRelayLimit); err != nil || n != 6 {
		t.Fatalf("second PublishPending() = %d, %v; want the remaining 5 plus the new row", n, err)
	}
	if n, err := dispatcher.PublishPending(ctx, st, defaultRelayLimit); err != nil || n != 0 {
		t.Fatalf("third PublishPending() = %d, %v; want 0, nil", n, err)
	}

	recovered := map[int64]int{}
	for _, published := range backend.published() {
		if published.topic != queue.TopicAnalysis || published.msg.Kind != "analysis" {
			t.Fatalf("unexpected analysis publish = %+v", published)
		}
		recovered[published.msg.AnalysisJobID]++
	}
	if len(recovered) != len(jobIDs) {
		t.Fatalf("relayed %d distinct analysis jobs, want %d", len(recovered), len(jobIDs))
	}
	for id := range jobIDs {
		if recovered[id] != 1 {
			t.Fatalf("analysis job %d relayed %d times, want once", id, recovered[id])
		}
	}
}

// The cursor must keep moving while the broker is unavailable: a failed publish
// is not recorded as seen, and the next sweep retries it. Once the broker is
// back, every queued row is eventually announced.
func TestRelayRetriesFailedPublishesAfterBrokerRecovery(t *testing.T) {
	st := newTestStore(t)
	for i := 0; i < 7; i++ {
		if err := st.EnqueueParseJob(fmt.Sprintf("trace-outage-%02d", i)); err != nil {
			t.Fatalf("EnqueueParseJob(%d) error = %v", i, err)
		}
	}
	analysisIDs := make(map[int64]string, 5)
	for i := 0; i < 5; i++ {
		job, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
			JobType:    "trace_reanalyze",
			TargetType: "trace",
			TargetID:   fmt.Sprintf("trace-outage-analysis-%02d", i),
		})
		if err != nil {
			t.Fatalf("CreateAnalysisJob(%d) error = %v", i, err)
		}
		analysisIDs[job.ID] = job.TargetID
	}

	backend := &fakeBackend{}
	dispatcher := NewDispatcher(backend)
	ctx := context.Background()
	backend.failEvents = errors.New("event stream down")
	backend.failPublishes = errors.New("task broker down")
	for tick := 0; tick < 3; tick++ {
		n, err := dispatcher.PublishPending(ctx, st, 3)
		if err == nil {
			t.Fatalf("tick %d while broker down returned nil error (published %d)", tick, n)
		}
		if n != 0 {
			t.Fatalf("tick %d while broker down published %d, want 0", tick, n)
		}
	}
	if got := len(backend.publishedEvents()); got != 0 {
		t.Fatalf("events accumulated during outage = %d, want 0", got)
	}
	if got := len(backend.published()); got != 0 {
		t.Fatalf("task messages accumulated during outage = %d, want 0", got)
	}

	// The broker is back. The first successful pass visits whatever the
	// outage ticks had skipped, and later ticks wrap to retry the failed rows.
	backend.failEvents = nil
	backend.failPublishes = nil
	total := 0
	for tick := 0; tick < 10; tick++ {
		n, err := dispatcher.PublishPending(ctx, st, 3)
		if err != nil {
			t.Fatalf("tick %d after recovery error = %v", tick, err)
		}
		total += n
	}
	if total != 12 {
		t.Fatalf("published %d rows after recovery, want 12", total)
	}
	recoveredTraces := map[string]int{}
	for _, event := range backend.publishedEvents() {
		payload := decodeCassetteRecorded(t, event.event)
		recoveredTraces[payload.TraceID]++
	}
	if len(recoveredTraces) != 7 {
		t.Fatalf("recovered %d distinct parse traces, want 7", len(recoveredTraces))
	}
	for i := 0; i < 7; i++ {
		traceID := fmt.Sprintf("trace-outage-%02d", i)
		if recoveredTraces[traceID] != 1 {
			t.Fatalf("parse trace %s recovered %d times, want once", traceID, recoveredTraces[traceID])
		}
	}
	recoveredJobs := map[int64]int{}
	for _, published := range backend.published() {
		recoveredJobs[published.msg.AnalysisJobID]++
	}
	if len(recoveredJobs) != len(analysisIDs) {
		t.Fatalf("recovered %d distinct analysis jobs, want %d", len(recoveredJobs), len(analysisIDs))
	}
	for id := range analysisIDs {
		if recoveredJobs[id] != 1 {
			t.Fatalf("analysis job %d recovered %d times, want once", id, recoveredJobs[id])
		}
	}
	// Further ticks stay quiet: successful publishes are remembered for the TTL.
	if n, err := dispatcher.PublishPending(ctx, st, 3); err != nil || n != 0 {
		t.Fatalf("PublishPending() after drain = %d, %v; want 0, nil", n, err)
	}
}

// Manual recovery requeues a stuck row with a newer updated_at. Both the parse
// and analysis ledgers must treat that as a new generation and announce it
// again inside the seen TTL; otherwise the operator's requeue would sit
// invisible to the relay for up to 30 minutes.
func TestRelayRepublishesRequeuedStuckJobsWithinSeenTTL(t *testing.T) {
	st := newTestStore(t)
	if err := st.EnqueueParseJob("trace-requeued"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	parseJob, err := st.GetParseJobByTraceID("trace-requeued")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	analysisJob, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
		JobType:    "trace_reanalyze",
		TargetType: "trace",
		TargetID:   "trace-requeued",
	})
	if err != nil {
		t.Fatalf("CreateAnalysisJob() error = %v", err)
	}

	backend := &fakeBackend{}
	dispatcher := NewDispatcher(backend)
	ctx := context.Background()
	if n, err := dispatcher.PublishPending(ctx, st, 10); err != nil || n != 2 {
		t.Fatalf("initial PublishPending() = %d, %v; want parse event + analysis task", n, err)
	}
	firstEvents := backend.publishedEvents()
	if len(firstEvents) != 1 {
		t.Fatalf("first events = %+v, want 1", firstEvents)
	}
	firstEventID := firstEvents[0].event.ID

	if _, err := st.StartParseJob(parseJob.ID); err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	if _, err := st.StartAnalysisJob(analysisJob.ID); err != nil {
		t.Fatalf("StartAnalysisJob() error = %v", err)
	}
	// A cutoff in the future selects rows regardless of their real age, so this
	// test can simulate "stuck for longer than the threshold" without sleeping.
	cutoff := time.Now().UTC().Add(time.Hour)
	if ok, err := st.RequeueStuckParseJob(parseJob.ID, cutoff); err != nil || !ok {
		t.Fatalf("RequeueStuckParseJob() = %v, %v; want true, nil", ok, err)
	}
	if ok, err := st.RequeueStuckAnalysisJob(analysisJob.ID, cutoff); err != nil || !ok {
		t.Fatalf("RequeueStuckAnalysisJob() = %v, %v; want true, nil", ok, err)
	}

	if n, err := dispatcher.PublishPending(ctx, st, 10); err != nil || n != 2 {
		t.Fatalf("PublishPending() after requeue = %d, %v; want both requeued rows re-announced", n, err)
	}
	events := backend.publishedEvents()
	if len(events) != 2 {
		t.Fatalf("parse events after requeue = %d, want 2", len(events))
	}
	requeuedParse, err := st.GetParseJobByTraceID("trace-requeued")
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(after requeue) error = %v", err)
	}
	if want := parseMessageID(requeuedParse); events[1].event.ID != want {
		t.Fatalf("requeued parse event id = %q, want %q", events[1].event.ID, want)
	}
	if events[1].event.ID == firstEventID {
		t.Fatalf("requeued parse event reused id %q, want a new generation", firstEventID)
	}
	published := backend.published()
	if len(published) != 2 {
		t.Fatalf("analysis tasks after requeue = %d, want 2", len(published))
	}
	if published[1].msg.AnalysisJobID != analysisJob.ID || published[1].msg.ID != fmt.Sprintf("analysis:%d", analysisJob.ID) {
		t.Fatalf("requeued analysis message = %+v, want job %d", published[1], analysisJob.ID)
	}
	// Both new generations are now remembered.
	if n, err := dispatcher.PublishPending(ctx, st, 10); err != nil || n != 0 {
		t.Fatalf("PublishPending() after requeue drain = %d, %v; want 0, nil", n, err)
	}
}
