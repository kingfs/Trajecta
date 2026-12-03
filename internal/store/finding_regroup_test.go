package store

import (
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// Only the categories whose detector always carries a matched span are work:
// a tool error has no span by construction, so its empty fingerprint is correct
// and must not keep its trace in the set forever.
func TestListTracesNeedingRegroup(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	credential := func(traceID, id, nodeID string) observe.Finding {
		finding := findingFixture(traceID, id, nodeID, "trace#"+traceID+"#node#"+nodeID+"#path#$.input[1]")
		return finding
	}
	// trace-a: two legacy rows without a matched span -> both need the work.
	a1 := credential("trace-a", "a1", "node-a1")
	a2 := credential("trace-a", "a2", "node-a2")
	a2.Category = "pii_leak"
	a2.Title = "Personal data: mobile"
	if err := st.SaveFindings("trace-a", []observe.Finding{a1, a2}); err != nil {
		t.Fatalf("SaveFindings(trace-a) error = %v", err)
	}
	// trace-b: only a whole-node finding, which legitimately has no fingerprint.
	b := credential("trace-b", "b1", "node-b1")
	b.Category = "tool_error"
	b.Title = "Tool error"
	if err := st.SaveFindings("trace-b", []observe.Finding{b}); err != nil {
		t.Fatalf("SaveFindings(trace-b) error = %v", err)
	}
	// trace-c: already fingerprinted.
	c := credential("trace-c", "c1", "node-c1")
	c.Matched = []byte("sk-" + "abcdefghijklmnopqrstuvwxyz123456")
	if err := st.SaveFindings("trace-c", []observe.Finding{c}); err != nil {
		t.Fatalf("SaveFindings(trace-c) error = %v", err)
	}

	total, err := st.CountFindingsNeedingRegroup()
	if err != nil {
		t.Fatalf("CountFindingsNeedingRegroup() error = %v", err)
	}
	if total != 2 {
		t.Fatalf("counting = %d findings, want 2", total)
	}
	traces, err := st.ListTracesNeedingRegroup(0)
	if err != nil {
		t.Fatalf("ListTracesNeedingRegroup() error = %v", err)
	}
	if len(traces) != 1 || traces[0].TraceID != "trace-a" || traces[0].Findings != 2 {
		t.Fatalf("traces = %+v, want only trace-a with 2 findings", traces)
	}
	limited, err := st.ListTracesNeedingRegroup(1)
	if err != nil {
		t.Fatalf("ListTracesNeedingRegroup(1) error = %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("limited traces = %+v, want 1", limited)
	}

	// --all rebuilds every trace with stored findings, including the one that
	// already carries a fingerprint.
	all, err := st.ListTracesWithFindings(0)
	if err != nil {
		t.Fatalf("ListTracesWithFindings() error = %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("all traces = %+v, want 3", all)
	}
}
