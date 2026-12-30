package observeworker

import (
	"context"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
)

func TestProcessJobAtomic(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	if err := NewParser(st, Options{}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("observation was not committed: %v", err)
	}
	jobs, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs() error = %v", err)
	}
	found := false
	for _, job := range jobs {
		if job.TraceID == traceID {
			found = true
		}
	}
	if !found {
		t.Fatalf("parse job for %s was not marked parsed", traceID)
	}
}

// A findings failure must not roll the observation back, and it must not be
// silent: the job becomes degraded and a system event names the failed trace.
func TestFindingsFailureMarksJobDegradedAndRecordsEvent(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	queued, err := st.GetParseJobByTraceID(traceID)
	if err != nil {
		t.Fatalf("GetParseJobByTraceID() error = %v", err)
	}
	// Starting the delivery is what moves the row to running and returns the
	// attempts token the findings failure records against.
	job, err := st.StartParseJob(queued.ID)
	if err != nil {
		t.Fatalf("StartParseJob() error = %v", err)
	}

	// The observation transaction upserts the job to parsed before findings run,
	// so the degraded marker has to work from the parsed state too.
	if err := st.SaveObservation(observe.TraceObservation{
		TraceID:       traceID,
		Parser:        "observe",
		ParserVersion: "1",
		Status:        "ok",
		Provider:      "openai",
		Operation:     "chat_completions",
		Model:         "gpt-4o",
	}); err != nil {
		t.Fatalf("SaveObservation() error = %v", err)
	}

	rt, err := detector.NewRuntime(context.Background(), nil)
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	worker := NewParser(st, Options{Detectors: rt, AutoScan: true})
	// An empty observation trace id makes the findings write fail without
	// touching the store schema; the parse job itself still names the trace.
	worker.scanFindings(context.Background(), job, observe.TraceObservation{})

	degraded, err := st.ListParseJobs("degraded", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(degraded) error = %v", err)
	}
	var found *store.ParseJobRecord
	for i := range degraded {
		if degraded[i].ID == job.ID {
			found = &degraded[i]
		}
	}
	if found == nil {
		t.Fatalf("job %d is not degraded after a findings failure: %+v", job.ID, degraded)
	}
	if !strings.Contains(found.LastError, "trace id is required") {
		t.Fatalf("last_error = %q, want the findings failure", found.LastError)
	}

	event, err := st.GetSystemEventByFingerprint("parse:findings_failed:" + traceID)
	if err != nil {
		t.Fatalf("findings failure event missing: %v", err)
	}
	if event.Source != "parse_worker" || event.Category != "analysis" || event.Severity != "warning" ||
		event.TraceID != traceID || event.JobID == "" || event.Title != "Findings scan failed" {
		t.Fatalf("findings failure event = %+v", event)
	}
	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("observation rolled back with the findings failure: %v", err)
	}

	// A later successful findings write is the repair: the job returns to parsed.
	if err := st.SaveFindings(traceID, nil); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	repaired, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(parsed) error = %v", err)
	}
	for _, item := range repaired {
		if item.ID == job.ID {
			if item.LastError != "" {
				t.Fatalf("last_error = %q after repair, want empty", item.LastError)
			}
			return
		}
	}
	t.Fatalf("job %d was not repaired to parsed after SaveFindings", job.ID)
}
