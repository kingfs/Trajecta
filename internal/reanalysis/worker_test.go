package reanalysis

// Worker delivery-handler tests: HandleJob starts one row, executes it through
// the Service, and reports ack (nil) or retry (error) for the queue. The old
// ticker/claim/batch-size tests are gone with the polling loop; what remains is
// the job lifecycle they covered plus the redelivery and cancellation cases the
// NATS consumer depends on.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/analyzer"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	_ "modernc.org/sqlite"
)

func newWorkerTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, dir
}

// writeWorkerTestTrace writes a minimal valid V3 cassette and indexes it so the
// real Service parses it.
func writeWorkerTestTrace(t *testing.T, st *store.Store, dir, requestID string) string {
	t.Helper()
	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n"
	reqBody := `{"model":"gpt-5.1","input":"hello"}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"resp_1","object":"response","created_at":1741476777,"status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     requestID,
			Time:          time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
			Model:         "gpt-5.1",
			Provider:      "openai_compatible",
			Operation:     "responses",
			Endpoint:      "/v1/responses",
			URL:           "/v1/responses",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    20,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, requestID+".http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile(trace) error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(requestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

// writeWorkerTestSessionTrace indexes a trace inside a session.
func writeWorkerTestSessionTrace(t *testing.T, st *store.Store, dir, requestID, sessionID string) string {
	t.Helper()
	traceID := writeWorkerTestTrace(t, st, dir, requestID)
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(entry.LogPath, entry.Header, store.GroupingInfo{SessionID: sessionID, SessionSource: "test"}); err != nil {
		t.Fatalf("UpsertLogWithGrouping(session) error = %v", err)
	}
	return traceID
}

// blockingDetector parks a scan inside ExecuteJob until the test releases it.
// It lets the test observe the row while a delivery is genuinely in flight.
type blockingDetector struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func newBlockingDetector() *blockingDetector {
	return &blockingDetector{started: make(chan struct{}), release: make(chan struct{})}
}

func (d *blockingDetector) Name() string    { return "test.blocking" }
func (d *blockingDetector) Version() string { return "1" }

func (d *blockingDetector) Detect(ctx context.Context, _ observe.TraceObservation) ([]observe.Finding, error) {
	d.once.Do(func() { close(d.started) })
	select {
	case <-d.release:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func newBlockingWorker(t *testing.T, st *store.Store, det *blockingDetector) *Worker {
	t.Helper()
	svc := New(st, Options{Runner: analyzer.NewRunnerList([]analyzer.Detector{det})})
	return NewWorker(st, WorkerOptions{Service: svc})
}

func TestWorkerHandleJobCompletesQueuedTraceJob(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	traceID := writeWorkerTestTrace(t, st, dir, "req-worker-complete")
	job, err := New(st, Options{}).EnqueueTraceReanalyze(traceID)
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze() error = %v", err)
	}
	w := NewWorker(st, WorkerOptions{})
	if err := w.HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("HandleJob() error = %v", err)
	}

	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	// Starting the delivery records one attempt and started_at; completion
	// records finished_at and the result summary.
	if got.Status != "completed" {
		t.Fatalf("job status = %q, want completed: %+v", got.Status, got)
	}
	if got.Attempts != 1 || got.StartedAt.IsZero() || got.FinishedAt.IsZero() {
		t.Fatalf("job lifecycle = %+v, want one attempt with started/finished stamps", got)
	}
	if got.LastError != "" {
		t.Fatalf("completed job carries last_error %q", got.LastError)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(got.ResultJSON), &summary); err != nil {
		t.Fatalf("ResultJSON not valid JSON: %v", err)
	}
	if _, ok := summary["observation"]; !ok {
		t.Fatalf("ResultJSON missing observation summary: %s", got.ResultJSON)
	}
	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}

	// A duplicate delivery for the completed job is acknowledged and changes
	// nothing: starting it again would fail the terminal check anyway.
	if err := w.HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("duplicate HandleJob() error = %v", err)
	}
	again, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(duplicate) error = %v", err)
	}
	if again.Attempts != 1 || again.Status != "completed" {
		t.Fatalf("duplicate delivery changed the completed job: %+v", again)
	}
}

func TestWorkerHandleJobAcksUnknownJob(t *testing.T) {
	st, _ := newWorkerTestStore(t)
	if err := NewWorker(st, WorkerOptions{}).HandleJob(context.Background(), 424242); err != nil {
		t.Fatalf("HandleJob(unknown) error = %v, want ack", err)
	}
}

func TestWorkerHandleJobAcksCanceledJob(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	svc := New(st, Options{})
	w := NewWorker(st, WorkerOptions{})

	// Canceling a queued row leaves it untouched by a late delivery.
	queuedTrace := writeWorkerTestTrace(t, st, dir, "req-worker-cancel-queued")
	queuedJob, err := svc.EnqueueTraceReanalyze(queuedTrace)
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze() error = %v", err)
	}
	if err := st.MarkAnalysisJobCanceled(queuedJob.ID); err != nil {
		t.Fatalf("MarkAnalysisJobCanceled(queued) error = %v", err)
	}
	if err := w.HandleJob(context.Background(), queuedJob.ID); err != nil {
		t.Fatalf("HandleJob(canceled queued) error = %v, want ack", err)
	}
	gotQueued, err := st.GetAnalysisJob(queuedJob.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(queued) error = %v", err)
	}
	if gotQueued.Status != "canceled" || gotQueued.Attempts != 0 {
		t.Fatalf("queued cancel job = %+v, want canceled with no attempt", gotQueued)
	}

	// Canceled after a delivery already started: the row is terminal, so the
	// delivery is acknowledged instead of starting a second attempt.
	runningTrace := writeWorkerTestTrace(t, st, dir, "req-worker-cancel-running")
	runningJob, err := svc.EnqueueTraceReanalyze(runningTrace)
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze(running) error = %v", err)
	}
	if _, err := st.StartAnalysisJob(runningJob.ID); err != nil {
		t.Fatalf("StartAnalysisJob() error = %v", err)
	}
	if err := st.MarkAnalysisJobCanceled(runningJob.ID); err != nil {
		t.Fatalf("MarkAnalysisJobCanceled(running) error = %v", err)
	}
	if err := w.HandleJob(context.Background(), runningJob.ID); err != nil {
		t.Fatalf("HandleJob(canceled running) error = %v, want ack", err)
	}
	gotRunning, err := st.GetAnalysisJob(runningJob.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(running) error = %v", err)
	}
	if gotRunning.Status != "canceled" || gotRunning.Attempts != 1 {
		t.Fatalf("running cancel job = %+v, want canceled with the original attempt", gotRunning)
	}
}

func TestWorkerHandleJobContinuesRunningRowAfterCrash(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	traceID := writeWorkerTestTrace(t, st, dir, "req-worker-redelivery")
	job, err := New(st, Options{}).EnqueueTraceReanalyze(traceID)
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze() error = %v", err)
	}
	// Simulate a worker that started the row and died before acking: the row is
	// left running under attempt 1 and the message is redelivered.
	crashed, err := st.StartAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("StartAnalysisJob(crash) error = %v", err)
	}
	if crashed.Status != "running" || crashed.Attempts != 1 {
		t.Fatalf("crashed row = %+v, want running attempt 1", crashed)
	}

	if err := NewWorker(st, WorkerOptions{}).HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("HandleJob(redelivery) error = %v", err)
	}
	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "completed" || got.Attempts != 2 {
		t.Fatalf("redelivered job = %+v, want completed under attempt 2", got)
	}
	if got.StartedAt.IsZero() || got.FinishedAt.IsZero() {
		t.Fatalf("redelivered job lifecycle = %+v, want started and finished stamps", got)
	}
	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
}

func TestWorkerHandleJobAcksDuplicateWhileRunning(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	traceID := writeWorkerTestTrace(t, st, dir, "req-worker-duplicate")
	job, err := New(st, Options{}).EnqueueTraceReanalyze(traceID)
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze() error = %v", err)
	}
	det := newBlockingDetector()
	w := newBlockingWorker(t, st, det)
	done := make(chan error, 1)
	go func() { done <- w.HandleJob(context.Background(), job.ID) }()
	select {
	case <-det.started:
	case <-time.After(5 * time.Second):
		t.Fatal("first delivery never reached the detector")
	}

	running, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(running) error = %v", err)
	}
	if running.Status != "running" || running.Attempts != 1 {
		t.Fatalf("in-flight row = %+v, want running attempt 1", running)
	}

	// The in-process per-job guard acknowledges the duplicate without starting
	// the row a second time.
	if err := w.HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("duplicate HandleJob() error = %v, want ack", err)
	}
	afterDuplicate, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(duplicate) error = %v", err)
	}
	if afterDuplicate.Status != "running" || afterDuplicate.Attempts != 1 {
		t.Fatalf("duplicate delivery changed the in-flight row: %+v", afterDuplicate)
	}

	close(det.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("first HandleJob() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first delivery did not finish")
	}
	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "completed" || got.Attempts != 1 {
		t.Fatalf("completed job = %+v, want completed under the original attempt", got)
	}
}

func TestWorkerHandleJobAcksAfterCancelDuringExecution(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	traceID := writeWorkerTestTrace(t, st, dir, "req-worker-cancel-inflight")
	job, err := New(st, Options{}).EnqueueTraceReanalyze(traceID)
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze() error = %v", err)
	}
	det := newBlockingDetector()
	w := newBlockingWorker(t, st, det)
	done := make(chan error, 1)
	go func() { done <- w.HandleJob(context.Background(), job.ID) }()
	select {
	case <-det.started:
	case <-time.After(5 * time.Second):
		t.Fatal("delivery never reached the detector")
	}

	// Cancel only changes the row status. The in-flight completion then loses
	// its CAS and the handler sees the terminal canceled state: ack, no retry.
	if err := st.MarkAnalysisJobCanceled(job.ID); err != nil {
		t.Fatalf("MarkAnalysisJobCanceled() error = %v", err)
	}
	close(det.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("HandleJob() error = %v, want ack after a canceled completion", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delivery did not finish")
	}
	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "canceled" || got.Attempts != 1 || got.FinishedAt.IsZero() {
		t.Fatalf("canceled job = %+v, want canceled with one finished attempt", got)
	}
}

func TestWorkerHandleJobAcksRecordedFailure(t *testing.T) {
	st, _ := newWorkerTestStore(t)
	// The target trace does not exist: the real Service fails and records the
	// terminal failure, so the delivery is acknowledged.
	job, err := New(st, Options{}).EnqueueTraceReanalyze("trace-does-not-exist")
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze() error = %v", err)
	}
	w := NewWorker(st, WorkerOptions{})
	if err := w.HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("HandleJob() error = %v, want ack for a recorded failure", err)
	}

	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "failed" {
		t.Fatalf("job status = %q, want failed: %+v", got.Status, got)
	}
	if got.LastError == "" {
		t.Fatalf("failed job has empty last_error: %+v", got)
	}
	if got.Attempts != 1 || got.FinishedAt.IsZero() {
		t.Fatalf("failed job lifecycle = %+v, want one attempt and finished stamp", got)
	}
	// A redelivery of the failed job is a no-op and does not rerun it.
	if err := w.HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("HandleJob(redelivery) error = %v, want ack", err)
	}
	again, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(second) error = %v", err)
	}
	if again.Attempts != got.Attempts || again.Status != "failed" {
		t.Fatalf("failed job was restarted: %+v", again)
	}
}

func TestWorkerHandleJobRetriesWhenFailureNotRecorded(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "trace_index.sqlite3")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw sqlite connection: %v", err)
	}
	defer raw.Close()
	// Make the service's terminal-failure write fail so the row stays running
	// with no recorded failure; the handler must leave the message unacked.
	if _, err := raw.Exec(`CREATE TRIGGER fail_analysis_job_failed BEFORE UPDATE OF status ON analysis_jobs WHEN NEW.status = 'failed' BEGIN SELECT RAISE(ABORT, 'injected analysis failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	job, err := New(st, Options{}).EnqueueTraceReanalyze("trace-does-not-exist")
	if err != nil {
		t.Fatalf("EnqueueTraceReanalyze() error = %v", err)
	}
	if err := NewWorker(st, WorkerOptions{}).HandleJob(context.Background(), job.ID); err == nil {
		t.Fatal("HandleJob() = nil, want an error so the queue redelivers")
	}
	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "running" || got.Attempts != 1 {
		t.Fatalf("job = %+v, want the row still running so redelivery can retry", got)
	}

	// Once the storage failure clears, the redelivered message picks the running
	// row up under a new attempt and records the terminal failure.
	if _, err := raw.Exec(`DROP TRIGGER fail_analysis_job_failed`); err != nil {
		t.Fatalf("drop failure trigger: %v", err)
	}
	if err := NewWorker(st, WorkerOptions{}).HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("HandleJob(retry) error = %v, want ack once the failure is recorded", err)
	}
	retried, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob(retry) error = %v", err)
	}
	if retried.Status != "failed" || retried.Attempts != 2 {
		t.Fatalf("retried job = %+v, want failed under attempt 2", retried)
	}
}

func TestWorkerHandleJobReleasesOnCanceledDelivery(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	traceID := writeWorkerTestTrace(t, st, dir, "req-worker-ctx")
	// Usage repair checks the context before doing any work, so a canceled
	// delivery deterministically exercises the service release defer.
	job, err := New(st, Options{}).EnqueueTraceRepairUsage(traceID)
	if err != nil {
		t.Fatalf("EnqueueTraceRepairUsage() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = NewWorker(st, WorkerOptions{}).HandleJob(ctx, job.ID)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("HandleJob() error = %v, want context.Canceled", err)
	}
	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "queued" {
		t.Fatalf("job status = %q, want queued after release: %+v", got.Status, got)
	}
	if got.Attempts != 1 || got.StartedAt.IsZero() || !got.FinishedAt.IsZero() {
		t.Fatalf("released job = %+v, want one attempt kept and no finished stamp", got)
	}
}

func TestWorkerHandleJobSessionRunsInlineSubtrace(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	traceID := writeWorkerTestSessionTrace(t, st, dir, "req-worker-session", "sess-worker")
	job, err := New(st, Options{}).EnqueueSessionReanalyze("sess-worker", SessionOptions{Reparse: true, Scan: true})
	if err != nil {
		t.Fatalf("EnqueueSessionReanalyze() error = %v", err)
	}
	if job.Status != "queued" {
		t.Fatalf("enqueued session job status = %q, want queued", job.Status)
	}
	if err := NewWorker(st, WorkerOptions{}).HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("HandleJob() error = %v", err)
	}
	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "completed" || got.Attempts != 1 {
		t.Fatalf("session job = %+v, want completed attempt 1", got)
	}
	// The child trace job is still created and run inline by the service.
	children, err := st.ListAnalysisJobs("completed", "trace", traceID, 10)
	if err != nil {
		t.Fatalf("ListAnalysisJobs() error = %v", err)
	}
	if len(children) != 1 || children[0].JobType != JobTypeTraceReanalyze {
		t.Fatalf("inline trace jobs = %+v, want one completed trace_reanalyze", children)
	}
	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	runs, err := st.ListAnalysisRuns("sess-worker", "", "session_summary", 10)
	if err != nil {
		t.Fatalf("ListAnalysisRuns() error = %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("analysis runs = %d, want 1", len(runs))
	}
}

func TestWorkerHandleJobBatchEnqueuesChildTraceJobs(t *testing.T) {
	st, dir := newWorkerTestStore(t)
	writeWorkerTestTrace(t, st, dir, "req-worker-batch-a")
	writeWorkerTestTrace(t, st, dir, "req-worker-batch-b")
	job, err := New(st, Options{}).EnqueueBatchReanalyze(BatchOptions{
		Filter:  store.ListFilter{Model: "gpt-5.1"},
		Limit:   10,
		Reparse: true,
		Scan:    true,
	})
	if err != nil {
		t.Fatalf("EnqueueBatchReanalyze() error = %v", err)
	}
	w := NewWorker(st, WorkerOptions{})
	if err := w.HandleJob(context.Background(), job.ID); err != nil {
		t.Fatalf("HandleJob(batch) error = %v", err)
	}
	got, err := st.GetAnalysisJob(job.ID)
	if err != nil {
		t.Fatalf("GetAnalysisJob() error = %v", err)
	}
	if got.Status != "completed" || got.Attempts != 1 {
		t.Fatalf("batch job = %+v, want completed attempt 1", got)
	}
	var summary struct {
		Batch struct {
			TraceCount int     `json:"trace_count"`
			JobIDs     []int64 `json:"job_ids"`
		} `json:"batch"`
	}
	if err := json.Unmarshal([]byte(got.ResultJSON), &summary); err != nil {
		t.Fatalf("batch ResultJSON = %s: %v", got.ResultJSON, err)
	}
	if summary.Batch.TraceCount != 2 || len(summary.Batch.JobIDs) != 2 {
		t.Fatalf("batch summary = %+v, want two child jobs", summary.Batch)
	}
	for _, childID := range summary.Batch.JobIDs {
		child, err := st.GetAnalysisJob(childID)
		if err != nil {
			t.Fatalf("GetAnalysisJob(child %d) error = %v", childID, err)
		}
		if child.Status != "queued" || child.JobType != JobTypeTraceReanalyze {
			t.Fatalf("child job = %+v, want queued trace_reanalyze", child)
		}
		if err := w.HandleJob(context.Background(), childID); err != nil {
			t.Fatalf("HandleJob(child %d) error = %v", childID, err)
		}
		done, err := st.GetAnalysisJob(childID)
		if err != nil {
			t.Fatalf("GetAnalysisJob(completed child %d) error = %v", childID, err)
		}
		if done.Status != "completed" || done.Attempts != 1 {
			t.Fatalf("child job %d = %+v, want completed attempt 1", childID, done)
		}
	}
}
