package observeworker

import (
	"context"
	"testing"
)

// TestParserXirEngineParsesNonStreamingTrace pins the opt-in engine wiring:
// the worker parses through the XIR projection when analysis.parser_engine is
// xir, and the stored summary records the xir parser.
func TestParserXirEngineParsesNonStreamingTrace(t *testing.T) {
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
	if err := NewParser(st, Options{ParserEngine: "xir"}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Parser != "xir" || summary.Status != "parsed" {
		t.Fatalf("summary = %+v, want the xir parser", summary)
	}
}

// TestParserXirEngineFallsBackForEntryExchange pins the fallback boundary: an
// entry exchange has no XIR codec, so the worker must still store the observe
// entry observation instead of failing the parse job.
func TestParserXirEngineFallsBackForEntryExchange(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedEntryTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	if err := NewParser(st, Options{ParserEngine: "xir"}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Parser != "entry" || summary.Status != "parsed" {
		t.Fatalf("summary = %+v, want the observe entry fallback", summary)
	}
}
