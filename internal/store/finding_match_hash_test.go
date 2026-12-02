package store

import (
	"crypto/sha256"
	"encoding/hex"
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

// The detector hands the store the matched bytes, never a digest: the store owns
// the local key, and an unkeyed digest of a mobile number is brute-forceable
// from the row. Two findings of the same bytes must still share a fingerprint,
// and the row must not carry the unkeyed one.
func TestSaveFindingsFingerprintsMatchedValueWithTheLocalKey(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	const value = "13800138000"
	base := observe.Finding{
		TraceID:         "trace-fingerprint",
		Category:        "pii_leak",
		Severity:        observe.SeverityHigh,
		Confidence:      0.95,
		Title:           "Personal data: mobile",
		EvidencePath:    "trace#trace-fingerprint#node#node-a#path#$.input[1]",
		EvidenceExcerpt: "…[redacted]…",
		Detector:        "pii",
		DetectorVersion: "0.1.0",
	}
	first := base
	first.ID = "finding-a"
	first.NodeID = "node-a"
	first.Matched = []byte(value)
	second := base
	second.ID = "finding-b"
	second.NodeID = "node-b"
	second.EvidencePath = "trace#trace-fingerprint#node#node-b#path#$.input[2]"
	second.Matched = []byte(value)
	other := base
	other.ID = "finding-c"
	other.NodeID = "node-c"
	other.EvidencePath = "trace#trace-fingerprint#node#node-c#path#$.input[3]"
	other.Matched = []byte("13900139000")

	if err := st.SaveFindings(base.TraceID, []observe.Finding{first, second, other}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	got, err := st.ListFindings(base.TraceID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	byID := make(map[string]string, len(got))
	for _, finding := range got {
		byID[finding.ID] = finding.MatchHash
	}
	if byID["finding-a"] == "" || byID["finding-a"] != byID["finding-b"] {
		t.Fatalf("hashes = %q, %q; the same value must share one non-empty fingerprint", byID["finding-a"], byID["finding-b"])
	}
	if byID["finding-c"] == "" || byID["finding-c"] == byID["finding-a"] {
		t.Fatalf("hashes = %q, %q; different values must differ", byID["finding-a"], byID["finding-c"])
	}
	sum := sha256.Sum256([]byte(value))
	if unkeyed := hex.EncodeToString(sum[:])[:16]; byID["finding-a"] == unkeyed {
		t.Fatalf("fingerprint = %q, want an HMAC keyed by the local secret", byID["finding-a"])
	}
	if len(got) != 3 {
		t.Fatalf("ListFindings() = %d rows, want 3", len(got))
	}
}
