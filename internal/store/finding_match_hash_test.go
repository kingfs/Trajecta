package store

import (
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// match_hash is part of the persisted finding row: the audit read groups
// occurrences by it, so a reload must not lose it.
func TestSaveFindingsPersistsMatchHash(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	finding := observe.Finding{
		ID:              "finding-match-hash",
		TraceID:         "trace-match-hash",
		Category:        "credential_leak",
		Severity:        observe.SeverityHigh,
		Confidence:      0.9,
		Title:           "Credential: env.url_credential",
		EvidencePath:    "trace#trace-match-hash#node#node-a#path#$.input[1]",
		EvidenceExcerpt: "…postgres://user:[redacted]@db/app…",
		NodeID:          "node-a",
		MatchHash:       "0123456789abcdef",
		Detector:        "credential",
		DetectorVersion: "0.2.0",
	}
	if err := st.SaveFindings(finding.TraceID, []observe.Finding{finding}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	got, err := st.ListFindings(finding.TraceID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListFindings() = %d rows, want 1", len(got))
	}
	if got[0].MatchHash != finding.MatchHash {
		t.Fatalf("MatchHash = %q, want %q", got[0].MatchHash, finding.MatchHash)
	}
}
