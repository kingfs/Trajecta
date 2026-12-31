package reanalysis

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	_ "modernc.org/sqlite"
)

// Reanalysis outside the parse worker must commit the observation, its derived
// resource/project indexes and the terminal parse_jobs row as one unit. Before
// that, SaveObservation could commit parse_jobs=parsed and a later failure in
// PersistTraceDerivations left a current-generation terminal trace with no
// project row for the backfill watermark to skip.
func TestReanalyzeTraceCommitsObservationProjectAndParseJobTogether(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedProjectTraceForReanalysis(t, st, dir, "reanalysis-project", "req-reanalysis-project", "sess-reanalysis-project")
	result, err := New(st, Options{}).ReanalyzeTrace(context.Background(), traceID)
	if err != nil {
		t.Fatalf("ReanalyzeTrace() error = %v", err)
	}
	if result.Observation == nil || result.Job.Status != "completed" {
		t.Fatalf("result = %+v, want completed observation job", result)
	}
	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("observation was not written: %v", err)
	}
	project, ok, err := st.GetTraceProject(traceID)
	if err != nil || !ok {
		t.Fatalf("GetTraceProject() ok=%v err=%v, want the declared project", ok, err)
	}
	if project.Root != "/data/src/example/project" || project.SessionID != "sess-reanalysis-project" {
		t.Fatalf("project = %+v, want the declared root in its session", project)
	}
	rollup, ok, err := st.GetSessionProject("sess-reanalysis-project")
	if err != nil || !ok {
		t.Fatalf("GetSessionProject() ok=%v err=%v, want a session rollup", ok, err)
	}
	if rollup.Root != "/data/src/example/project" {
		t.Fatalf("session rollup = %+v", rollup)
	}
	parsed, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(parsed) error = %v", err)
	}
	found := false
	for _, job := range parsed {
		if job.TraceID == traceID && job.Status == "parsed" && job.LastError == "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("parsed jobs = %+v, want trace %s terminal with its derivation committed", parsed, traceID)
	}
}

// If a derived-index write fails during reanalysis, the observation and its
// terminal parse_jobs row must roll back with it: otherwise the trace would be
// marked parsed in this generation with no project row for the sweep to find.
func TestReanalyzeTraceDerivedFailureRollsBackObservationAndParseJob(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	sessionID := "sess-reanalysis-rollback"
	traceID := writeIndexedProjectTraceForReanalysis(t, st, dir, "reanalysis-project-fail", "req-reanalysis-project-fail", sessionID)
	// Inject a failure that happens after SaveObservation's internal writes
	// (observation + parse_jobs parsed) but before the transaction commits.
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "trace_index.sqlite3")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw sqlite connection: %v", err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TRIGGER fail_trace_project BEFORE INSERT ON trace_projects BEGIN SELECT RAISE(ABORT, 'injected project failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}

	if _, err := New(st, Options{}).ReanalyzeTrace(context.Background(), traceID); err == nil {
		t.Fatal("ReanalyzeTrace() succeeded despite an injected project write failure")
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("observation survived a failed reanalysis derivation write")
	}
	if _, ok, err := st.GetTraceProject(traceID); err != nil || ok {
		t.Fatalf("trace project ok=%v err=%v, want none after rollback", ok, err)
	}
	if _, ok, err := st.GetSessionProject(sessionID); err != nil || ok {
		t.Fatalf("session project ok=%v err=%v, want none after rollback", ok, err)
	}
	parsed, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(parsed) error = %v", err)
	}
	for _, job := range parsed {
		if job.TraceID == traceID {
			t.Fatalf("parse job %+v was committed as parsed despite the failed derivation", job)
		}
	}
}

// RegroupFindings rewrites only findings. Repairing a degraded job must keep
// its old terminal timestamp so the sweep treats a pre-generation trace as
// still needing derivation, not as settled in the current generation.
func TestRegroupFindingsDoesNotAdvanceDegradedJobTimestamp(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	job, err := st.GetParseJobByTraceID(traceID)
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	started, err := st.StartParseJob(job.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}
	if err := st.MarkParseJobDegraded(started.ID, started.Attempts, "detector failed"); err != nil {
		t.Fatalf("MarkParseJobDegraded() error = %v", err)
	}
	degraded, err := st.ListParseJobs("degraded", 10)
	if err != nil || len(degraded) != 1 {
		t.Fatalf("ListParseJobs(degraded) = %+v, %v", degraded, err)
	}
	before := degraded[0]

	// Make any timestamp rewrite observable even on a coarse clock.
	time.Sleep(5 * time.Millisecond)
	if _, err := New(st, Options{}).RegroupFindings(context.Background(), traceID); err != nil {
		t.Fatalf("RegroupFindings() error = %v", err)
	}
	parsed, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(parsed) error = %v", err)
	}
	var repaired *store.ParseJobRecord
	for i := range parsed {
		if parsed[i].TraceID == traceID {
			repaired = &parsed[i]
		}
	}
	if repaired == nil {
		t.Fatalf("parsed jobs = %+v, want trace %s repaired to parsed", parsed, traceID)
	}
	if repaired.LastError != "" {
		t.Fatalf("last_error = %q after repair, want empty", repaired.LastError)
	}
	if !repaired.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("updated_at advanced from %s to %s during findings regroup, want the degraded timestamp preserved", before.UpdatedAt, repaired.UpdatedAt)
	}
}

func writeIndexedProjectTraceForReanalysis(t *testing.T, st *store.Store, dir, name, requestID, sessionID string) string {
	t.Helper()
	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n"
	reqBody := `{"model":"gpt-5.1","input":[
		{"type":"message","role":"developer","content":[{"type":"input_text","text":"You are a coding agent."}]},
		{"type":"message","role":"user","content":[{"type":"input_text","text":"<system-reminder>\nThe following information describes your current session:\n\nCurrent working directory: \"/data/src/example/project\".\n</system-reminder>"}]},
		{"type":"message","role":"user","content":[{"type":"input_text","text":"fix the parse worker"}]}
	]}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"resp_project","object":"response","created_at":1741476777,"status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     requestID,
			Time:          time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC),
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
	logPath := filepath.Join(dir, name+".http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{SessionID: sessionID, SessionSource: "test"}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(requestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}
