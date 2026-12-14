package store

import (
	"context"
	"path/filepath"
	"testing"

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
