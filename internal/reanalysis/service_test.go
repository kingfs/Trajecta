package reanalysis

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestServiceReanalyzeTraceRebuildsObservationFindingsAndJob(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	result, err := New(st, Options{}).ReanalyzeTrace(context.Background(), traceID)
	if err != nil {
		t.Fatalf("ReanalyzeTrace() error = %v", err)
	}
	if result.Job.Status != "completed" || result.Job.JobType != JobTypeTraceReanalyze {
		t.Fatalf("job = %+v, want completed trace_reanalyze", result.Job)
	}
	// A synchronous run marks its own job running, so the attempt count and
	// started_at are recorded the same way a delivery start records them.
	if result.Job.Attempts != 1 || result.Job.StartedAt.IsZero() {
		t.Fatalf("job attempts = %d started_at = %v, want one marked attempt", result.Job.Attempts, result.Job.StartedAt)
	}
	if result.Observation == nil || result.Observation.Parser != "xir" || result.RequestNodes == 0 || result.ResponseNodes == 0 {
		t.Fatalf("observation result = %+v request=%d response=%d", result.Observation, result.RequestNodes, result.ResponseNodes)
	}
	if result.Findings == nil || result.Findings.Count != 1 || result.HighFindings != 1 {
		t.Fatalf("findings result = %+v high=%d", result.Findings, result.HighFindings)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Status != "parsed" {
		t.Fatalf("summary status = %q, want parsed", summary.Status)
	}
	findings, err := st.ListFindings(traceID, store.FindingFilter{Category: "credential_leak"})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("findings = %+v, want one credential finding", findings)
	}
	// A reparse also refreshes the resource index: it is the path that fills the
	// index for a trace recorded before the index existed.
	indexed, err := st.ListTraceResources(traceID)
	if err != nil {
		t.Fatalf("ListTraceResources() error = %v", err)
	}
	if len(indexed) != 2 {
		t.Fatalf("indexed resources = %+v, want the path and the URL", indexed)
	}
}

// TestServiceRescanTraceParsesCassetteWithoutStoringObservation pins the
// difference between the two trace jobs now that the node table is gone: both
// parse the cassette, but a rescan leaves the stored observation alone. It used to
// fail here because a rescan read the node table, which nothing had filled yet.
func TestServiceRescanTraceParsesCassetteWithoutStoringObservation(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	result, err := New(st, Options{}).RescanTrace(context.Background(), traceID)
	if err != nil {
		t.Fatalf("RescanTrace() error = %v", err)
	}
	if result.Findings == nil || result.Findings.Count == 0 {
		t.Fatalf("rescan findings = %+v, want findings from the cassette", result.Findings)
	}
	jobs, err := st.ListAnalysisJobs("completed", "trace", traceID, 10)
	if err != nil {
		t.Fatalf("ListAnalysisJobs() error = %v", err)
	}
	if len(jobs) != 1 || jobs[0].JobType != JobTypeTraceRescan {
		t.Fatalf("jobs = %+v, want one completed rescan job", jobs)
	}
	if _, err := st.GetObservationSummary(traceID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetObservationSummary() error = %v, want a rescan to leave no stored observation", err)
	}
}

func TestServiceRepairTraceUsageUpdatesIndex(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	result, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{})
	if err != nil {
		t.Fatalf("RepairTraceUsage() error = %v", err)
	}
	if result.Usage == nil || !result.Usage.Changed || !result.Usage.IndexUpdated || result.Usage.CassetteRewrote {
		t.Fatalf("usage result = %+v", result.Usage)
	}
	if result.Usage.After.PromptTokens != 1 || result.Usage.After.CompletionTokens != 1 || result.Usage.After.TotalTokens != 2 {
		t.Fatalf("usage after = %+v", result.Usage.After)
	}
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 2 {
		t.Fatalf("indexed usage = %+v, want total 2", entry.Header.Usage)
	}
}

func TestServiceRepairTraceUsageCanRewriteV3Prelude(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(before) error = %v", err)
	}
	beforeContent, err := os.ReadFile(entry.LogPath)
	if err != nil {
		t.Fatalf("ReadFile(before) error = %v", err)
	}
	beforeParsed, err := recordfile.ParsePrelude(beforeContent)
	if err != nil {
		t.Fatalf("ParsePrelude(before) error = %v", err)
	}
	beforePayload := string(beforeContent[beforeParsed.PayloadOffset:])

	result, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{RewriteCassette: true})
	if err != nil {
		t.Fatalf("RepairTraceUsage(rewrite) error = %v", err)
	}
	if result.Usage == nil || !result.Usage.CassetteRewrote {
		t.Fatalf("usage result = %+v", result.Usage)
	}
	afterContent, err := os.ReadFile(entry.LogPath)
	if err != nil {
		t.Fatalf("ReadFile(after) error = %v", err)
	}
	afterParsed, err := recordfile.ParsePrelude(afterContent)
	if err != nil {
		t.Fatalf("ParsePrelude(after) error = %v", err)
	}
	if afterParsed.Header.Usage.TotalTokens != 2 {
		t.Fatalf("rewritten header usage = %+v, want total 2", afterParsed.Header.Usage)
	}
	if got := string(afterContent[afterParsed.PayloadOffset:]); got != beforePayload {
		t.Fatalf("payload changed after rewrite")
	}
	if !strings.Contains(string(afterContent[:afterParsed.PayloadOffset]), `"total_tokens":2`) {
		t.Fatalf("rewritten prelude does not contain repaired total tokens")
	}
}

func TestWorkerExecutesQueuedTraceReanalyzeJob(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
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
	if got.Status != "completed" {
		t.Fatalf("job status = %q, want completed: %+v", got.Status, got)
	}
	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	findings, err := st.ListFindings(traceID, store.FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("findings = %d, want 1", len(findings))
	}
}

func TestServiceReanalyzeBatchExpandsTraceJobs(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	result, err := New(st, Options{}).ReanalyzeBatch(context.Background(), BatchOptions{
		Filter:  store.ListFilter{Model: "gpt-5.1"},
		Limit:   10,
		Reparse: true,
		Scan:    true,
	})
	if err != nil {
		t.Fatalf("ReanalyzeBatch() error = %v", err)
	}
	if result.Batch == nil || result.Batch.TraceCount != 1 || len(result.Batch.JobIDs) != 1 {
		t.Fatalf("batch result = %+v", result.Batch)
	}
	child, err := st.GetAnalysisJob(result.Batch.JobIDs[0])
	if err != nil {
		t.Fatalf("GetAnalysisJob(child) error = %v", err)
	}
	if child.TargetID != traceID || child.JobType != JobTypeTraceReanalyze || child.Status != "queued" {
		t.Fatalf("child job = %+v", child)
	}
}

func TestServiceReanalyzeSessionSavesAnalysisRun(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	header := entry.Header
	header.Meta.RequestID = "req-reanalysis-session"
	if err := st.UpsertLogWithGrouping(entry.LogPath, header, store.GroupingInfo{SessionID: "sess-reanalysis", SessionSource: "test"}); err != nil {
		t.Fatalf("UpsertLogWithGrouping(session) error = %v", err)
	}
	entry, err = st.GetByRequestID("req-reanalysis-session")
	if err != nil {
		t.Fatalf("GetByRequestID(session) error = %v", err)
	}

	result, err := New(st, Options{}).ReanalyzeSession(context.Background(), "sess-reanalysis", SessionOptions{Reparse: true, Scan: true})
	if err != nil {
		t.Fatalf("ReanalyzeSession() error = %v", err)
	}
	if result.Session == nil || result.Session.TraceCount != 1 || result.Session.AnalysisRunID == 0 || result.Session.FindingRefs != 1 {
		t.Fatalf("session result = %+v", result.Session)
	}
	runs, err := st.ListAnalysisRuns("sess-reanalysis", "", "session_summary", 10)
	if err != nil {
		t.Fatalf("ListAnalysisRuns() error = %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("analysis runs = %d, want 1", len(runs))
	}
	if _, err := st.GetObservationSummary(entry.ID); err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
}

func writeIndexedResponseTrace(t *testing.T, st *store.Store, dir string) string {
	t.Helper()
	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n"
	// The credential stays in the request (the findings detector scans it), while
	// the resources come from the model's own tool calls in the response.
	reqBody := `{"model":"gpt-5.1","input":"hello AKIAIOSFODNN7EXAMPLE"}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"resp_1","object":"response","created_at":1741476777,"status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]},{"type":"function_call","call_id":"call_1","name":"read_file","arguments":"{\"file_path\":\"/tmp/reanalysis.log\"}"},{"type":"function_call","call_id":"call_2","name":"web_fetch","arguments":"{\"url\":\"https://api.example.com/x\"}"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "req-reanalysis",
			Time:          time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model:         "gpt-5.1",
			Provider:      "openai_compatible",
			Operation:     "responses",
			Endpoint:      "/v1/responses",
			URL:           "/v1/responses",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    20,
			TTFTMs:        5,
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
	logPath := filepath.Join(dir, "trace-reanalysis.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile(trace) error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID("req-reanalysis")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}
