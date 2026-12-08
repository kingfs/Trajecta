package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// The operator decision is stored next to nothing derived: the table is keyed by
// the read path's group fingerprint, so saving, changing and clearing a decision
// must round-trip without ever touching trace_findings.
func TestFindingTriageRoundTrip(t *testing.T) {
	st := configTransactionTestStore(t)

	note := "rotated the leaked key; checked with the client"
	updated, err := st.SaveFindingTriage([]string{"fp-a", "fp-b", "fp-a", " "}, FindingTriageRead, &note, "alice")
	if err != nil {
		t.Fatalf("SaveFindingTriage() error = %v", err)
	}
	if updated != 2 {
		t.Fatalf("SaveFindingTriage() updated = %d, want 2 de-duplicated fingerprints", updated)
	}
	states, err := st.ListFindingTriage([]string{"fp-a", "fp-b", "fp-missing"})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if len(states) != 2 {
		t.Fatalf("ListFindingTriage() = %d rows, want 2", len(states))
	}
	first, ok := states["fp-a"]
	if !ok {
		t.Fatal("fp-a missing from the list")
	}
	if first.Status != FindingTriageRead || first.Note != note || first.Actor != "alice" {
		t.Fatalf("fp-a = %+v", first)
	}
	if first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() {
		t.Fatalf("fp-a timestamps = %+v", first)
	}

	// A status-only action keeps the explanation. It must not look like the
	// operator retracted what they wrote.
	if _, err := st.SaveFindingTriage([]string{"fp-a"}, FindingTriageIgnored, nil, "bob"); err != nil {
		t.Fatalf("SaveFindingTriage(status only) error = %v", err)
	}
	states, err = st.ListFindingTriage([]string{"fp-a"})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if got := states["fp-a"]; got.Status != FindingTriageIgnored || got.Note != note || got.Actor != "bob" {
		t.Fatalf("after status update = %+v, want the note kept and the actor replaced", got)
	}

	// An explicit empty note is how an operator clears the text.
	empty := ""
	if _, err := st.SaveFindingTriage([]string{"fp-a"}, FindingTriageSuppressed, &empty, "bob"); err != nil {
		t.Fatalf("SaveFindingTriage(clear note) error = %v", err)
	}
	states, err = st.ListFindingTriage([]string{"fp-a"})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if got := states["fp-a"]; got.Status != FindingTriageSuppressed || got.Note != "" {
		t.Fatalf("after clearing the note = %+v", got)
	}

	removed, err := st.DeleteFindingTriage([]string{"fp-a", "fp-missing"})
	if err != nil {
		t.Fatalf("DeleteFindingTriage() error = %v", err)
	}
	if removed != 1 {
		t.Fatalf("DeleteFindingTriage() removed = %d, want 1", removed)
	}
	states, err = st.ListFindingTriage([]string{"fp-a", "fp-b"})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if _, ok := states["fp-a"]; ok {
		t.Fatal("fp-a still stored after delete")
	}
	if removed, err := st.DeleteFindingTriage([]string{"fp-a"}); err != nil || removed != 0 {
		t.Fatalf("second delete = (%d, %v), want (0, nil)", removed, err)
	}
}

// "open" is the write-side verb that deletes a row; it is not a column value.
func TestSaveFindingTriageRejectsOpenStatus(t *testing.T) {
	st := configTransactionTestStore(t)
	if _, err := st.SaveFindingTriage([]string{"fp-a"}, FindingTriageStatus("open"), nil, "alice"); !errors.Is(err, ErrFindingTriageStatus) {
		t.Fatalf("SaveFindingTriage(open) error = %v, want ErrFindingTriageStatus", err)
	}
	states, err := st.ListFindingTriage([]string{"fp-a"})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if len(states) != 0 {
		t.Fatalf("a rejected status wrote %d rows", len(states))
	}
}

// The fingerprint is the table key, so it has to be stable for a given group
// identity across a restart, different for a different group, and opaque.
func TestFindingTriageFingerprintIsStableAndOpaque(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	const key = "credential_leak\x00openai_api_key\x00b3f1c0d2e4a59687"
	const other = "credential_leak\x00openai_api_key\x00a1b2c3d4e5f60718"
	fingerprint := st.FindingTriageFingerprint(key)
	if len(fingerprint) != 32 {
		t.Fatalf("fingerprint = %q, want a 32-character opaque id", fingerprint)
	}
	if fingerprint != st.FindingTriageFingerprint(key) {
		t.Fatal("the fingerprint is not deterministic within one store")
	}
	if fingerprint == st.FindingTriageFingerprint(other) {
		t.Fatal("two group identities share one fingerprint")
	}
	if st.FindingTriageFingerprint("") != "" {
		t.Fatal("an empty group key must not produce a fingerprint")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("reopen store error = %v", err)
	}
	defer reopened.Close()
	if got := reopened.FindingTriageFingerprint(key); got != fingerprint {
		t.Fatalf("fingerprint after restart = %q, want %q", got, fingerprint)
	}
}

// trace_findings is rewritten by every reparse, so the decision has to be
// reachable again from the re-derived group and must not be cascaded away when
// the derived rows disappear.
func TestFindingTriageSurvivesFindingsReparse(t *testing.T) {
	st := configTransactionTestStore(t)

	const traceID = "trace-triage-reparse"
	const value = "sk-live-0123456789abcdef"
	finding := findingFixture(traceID, "finding-a", "node-a", "trace#"+traceID+"#node#node-a#path#$.input[1]")
	finding.Matched = []byte(value)
	if err := st.SaveFindings(traceID, []observe.Finding{finding}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	// The monitor's group key is category + rule + the keyed match hash; this is
	// the same shape, so the store-level identity is exercised without importing
	// the monitor package.
	groupKey := func() string {
		rows, err := st.ListFindings(traceID, FindingFilter{})
		if err != nil {
			t.Fatalf("ListFindings() error = %v", err)
		}
		if len(rows) != 1 {
			t.Fatalf("ListFindings() = %d rows, want 1", len(rows))
		}
		return rows[0].Category + "\x00" + rows[0].Title + "\x00" + rows[0].MatchHash
	}
	fingerprint := st.FindingTriageFingerprint(groupKey())
	if fingerprint == "" {
		t.Fatal("no fingerprint for a stored finding")
	}
	if strings.Contains(fingerprint, value) {
		t.Fatalf("the fingerprint %q leaks the matched value", fingerprint)
	}
	note := "this one is a fixture key"
	if _, err := st.SaveFindingTriage([]string{fingerprint}, FindingTriageSuppressed, &note, "alice"); err != nil {
		t.Fatalf("SaveFindingTriage() error = %v", err)
	}

	// A reparse deletes and rewrites the trace's rows from the cassette.
	if err := st.SaveFindings(traceID, []observe.Finding{finding}); err != nil {
		t.Fatalf("SaveFindings(reparse) error = %v", err)
	}
	if got := st.FindingTriageFingerprint(groupKey()); got != fingerprint {
		t.Fatalf("fingerprint after reparse = %q, want %q", got, fingerprint)
	}
	states, err := st.ListFindingTriage([]string{fingerprint})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if state, ok := states[fingerprint]; !ok || state.Status != FindingTriageSuppressed || state.Note != note {
		t.Fatalf("state after reparse = %+v, want the decision still attached", state)
	}

	// Deleting the findings (trace cleanup, or a parse that now finds nothing)
	// must not delete the operator decision: there is no foreign key on purpose.
	if err := st.SaveFindings(traceID, nil); err != nil {
		t.Fatalf("SaveFindings(empty) error = %v", err)
	}
	states, err = st.ListFindingTriage([]string{fingerprint})
	if err != nil {
		t.Fatalf("ListFindingTriage() error = %v", err)
	}
	if _, ok := states[fingerprint]; !ok {
		t.Fatal("the decision was cascaded away with the derived findings")
	}
}
