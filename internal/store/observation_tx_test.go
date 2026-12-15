package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/observe"
)

func openTxTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func txTestObservation(traceID string) observe.TraceObservation {
	return observe.TraceObservation{
		TraceID:       traceID,
		Parser:        "observe",
		ParserVersion: "1",
		Status:        "ok",
		Provider:      "openai",
		Operation:     "chat_completions",
		Model:         "gpt-4o",
	}
}

func TestSaveObservationAndDerivedCommitsTogether(t *testing.T) {
	st := openTxTestStore(t)
	traceID := "trace-atomic-1"
	project := &ProjectRecord{Root: "/work/app", RootKey: "/work/app", Source: "harness"}
	err := st.SaveObservationAndDerived(context.Background(), txTestObservation(traceID),
		[]ResourceAccess{{Kind: "path", Value: "/work/app/main.go"}},
		"session-1", project)
	if err != nil {
		t.Fatalf("SaveObservationAndDerived() error = %v", err)
	}

	if _, err := st.GetObservationSummary(traceID); err != nil {
		t.Fatalf("observation was not written: %v", err)
	}
	resources, err := st.ListTraceResources(traceID)
	if err != nil {
		t.Fatalf("ListTraceResources() error = %v", err)
	}
	if len(resources) != 1 || resources[0].Value != "/work/app/main.go" {
		t.Fatalf("resources = %+v, want the one derived path", resources)
	}
	item, ok, err := st.GetTraceProject(traceID)
	if err != nil || !ok {
		t.Fatalf("GetTraceProject() = %+v, %v, %v", item, ok, err)
	}
	if item.Root != "/work/app" {
		t.Fatalf("project root = %q", item.Root)
	}
}

func TestSaveObservationAndDerivedRollsBackOnDerivedFailure(t *testing.T) {
	st := openTxTestStore(t)
	traceID := "trace-atomic-2"
	// A declared project with an empty root fails validation inside the same
	// transaction, so the observation and resources must roll back with it.
	err := st.SaveObservationAndDerived(context.Background(), txTestObservation(traceID),
		[]ResourceAccess{{Kind: "path", Value: "/work/app/main.go"}},
		"session-1", &ProjectRecord{Source: "harness"})
	if err == nil {
		t.Fatal("SaveObservationAndDerived() accepted an invalid project")
	}
	if _, err := st.GetObservationSummary(traceID); err == nil {
		t.Fatal("observation survived a failed transaction")
	}
	resources, err := st.ListTraceResources(traceID)
	if err != nil {
		t.Fatalf("ListTraceResources() error = %v", err)
	}
	if len(resources) != 0 {
		t.Fatalf("resources = %+v, want none after rollback", resources)
	}
}

func TestSaveObservationAndDerivedHonoursCancelledContext(t *testing.T) {
	st := openTxTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := st.SaveObservationAndDerived(ctx, txTestObservation("trace-atomic-3"), nil, "", nil)
	if err == nil {
		t.Fatal("SaveObservationAndDerived() ignored a cancelled context")
	}
}

// A single-connection pool is a supported SQLite configuration. Inside the
// transaction the helper must only use the transaction's connection: reading
// the trace timestamp through s.db would wait forever for the connection the
// transaction is already holding.
func TestSaveObservationAndDerivedSingleConnectionPool(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 1, 1)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	done := make(chan error, 1)
	go func() {
		done <- st.SaveObservationAndDerived(context.Background(), txTestObservation("trace-atomic-single"),
			[]ResourceAccess{{Kind: "path", Value: "/work/app/main.go"}}, "session-1", nil)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SaveObservationAndDerived() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SaveObservationAndDerived() blocked with a single-connection pool: it must not borrow a second connection inside its transaction")
	}
	if _, err := st.GetObservationSummary("trace-atomic-single"); err != nil {
		t.Fatalf("observation was not written: %v", err)
	}
}

func TestSaveFindingsRepairsOnlyDegradedJob(t *testing.T) {
	st := openTxTestStore(t)
	if err := st.EnqueueParseJob("trace-repair"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	claimed, err := st.ClaimParseJobs(1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimParseJobs() = %v, %v", claimed, err)
	}
	degraded := claimed[0]
	if err := st.MarkParseJobDegraded(degraded.ID, degraded.Attempts, "detector failed"); err != nil {
		t.Fatalf("MarkParseJobDegraded() error = %v", err)
	}

	if err := st.EnqueueParseJob("trace-running"); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	running, err := st.ClaimParseJobs(1)
	if err != nil || len(running) != 1 {
		t.Fatalf("ClaimParseJobs() = %v, %v", running, err)
	}

	if err := st.SaveFindings("trace-repair", nil); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}

	parsed, err := st.ListParseJobs("parsed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(parsed) error = %v", err)
	}
	var repaired *ParseJobRecord
	for i := range parsed {
		if parsed[i].ID == degraded.ID {
			repaired = &parsed[i]
		}
	}
	if repaired == nil {
		t.Fatalf("degraded job %d was not repaired to parsed", degraded.ID)
	}
	if repaired.LastError != "" {
		t.Fatalf("last_error = %q after repair, want empty", repaired.LastError)
	}

	stillRunning, err := st.ListParseJobs("running", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(running) error = %v", err)
	}
	if len(stillRunning) != 1 || stillRunning[0].ID != running[0].ID {
		t.Fatalf("running jobs = %+v, want only job %d", stillRunning, running[0].ID)
	}
}
