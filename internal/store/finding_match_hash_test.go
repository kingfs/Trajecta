package store

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// findingFixture is the smallest complete finding row; each test varies the
// matched span and the fingerprint.
func findingFixture(traceID, id, nodeID, evidencePath string) observe.Finding {
	return observe.Finding{
		ID:              id,
		TraceID:         traceID,
		Category:        "credential_leak",
		Severity:        observe.SeverityHigh,
		Confidence:      0.9,
		Title:           "Credential: env.url_credential",
		EvidencePath:    evidencePath,
		EvidenceExcerpt: "…[redacted]…",
		NodeID:          nodeID,
		Detector:        "credential",
		DetectorVersion: "0.2.0",
	}
}

// match_hash is part of the persisted finding row: the audit read groups
// occurrences by it, so a reload must not lose it. The store derives it from the
// matched bytes; a caller-supplied digest is not trusted, and a finding with no
// matched span carries none.
func TestSaveFindingsDerivesMatchHash(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	const traceID = "trace-match-hash"
	const value = "postgres://user:hunter2@db/app"
	fingerprinted := findingFixture(traceID, "finding-fingerprinted", "node-a", "trace#"+traceID+"#node#node-a#path#$.input[1]")
	fingerprinted.Matched = []byte(value)
	fingerprinted.MatchHash = "caller-supplied-digest"
	noSpan := findingFixture(traceID, "finding-no-span", "node-b", "trace#"+traceID+"#node#node-b#path#$.input[2]")
	if err := st.SaveFindings(traceID, []observe.Finding{fingerprinted, noSpan}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	got, err := st.ListFindings(traceID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	byID := make(map[string]string, len(got))
	for _, finding := range got {
		byID[finding.ID] = finding.MatchHash
	}
	want := st.MatchFingerprint([]byte(value))
	if byID["finding-fingerprinted"] != want {
		t.Fatalf("fingerprinted = %q, want the store's %q", byID["finding-fingerprinted"], want)
	}
	if byID["finding-fingerprinted"] == "caller-supplied-digest" {
		t.Fatalf("the store persisted a caller-supplied digest")
	}
	if byID["finding-no-span"] != "" {
		t.Fatalf("a finding with no matched span got hash %q", byID["finding-no-span"])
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

	const traceID = "trace-fingerprint"
	const value = "13800138000"
	first := findingFixture(traceID, "finding-a", "node-a", "trace#"+traceID+"#node#node-a#path#$.input[1]")
	first.Matched = []byte(value)
	second := findingFixture(traceID, "finding-b", "node-b", "trace#"+traceID+"#node#node-b#path#$.input[2]")
	second.Matched = []byte(value)
	other := findingFixture(traceID, "finding-c", "node-c", "trace#"+traceID+"#node#node-c#path#$.input[3]")
	other.Matched = []byte("13900139000")

	if err := st.SaveFindings(traceID, []observe.Finding{first, second, other}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	got, err := st.ListFindings(traceID, FindingFilter{})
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

// A fingerprint is keyed by the local secret. Rotating that key makes every
// stored value unmatchable, so the rows are blanked in the same transaction and
// the audit read falls back to per-place grouping instead of splitting one issue
// into two cards.
func TestRotateLocalSecretKeyBlanksFindingFingerprints(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	const traceID = "trace-rotate"
	finding := findingFixture(traceID, "finding-rotate", "node-a", "trace#"+traceID+"#node#node-a#path#$.input[1]")
	finding.Title = "Credential: env.secret_assignment"
	finding.Matched = []byte("hunter2")
	if err := st.SaveFindings(traceID, []observe.Finding{finding}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}
	before, err := st.ListFindings(traceID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	if len(before) != 1 || before[0].MatchHash == "" {
		t.Fatalf("findings = %+v, want one fingerprinted row", before)
	}

	result, err := st.RotateLocalSecretKey()
	if err != nil {
		t.Fatalf("RotateLocalSecretKey() error = %v", err)
	}
	if result.FindingHashCount != 1 {
		t.Fatalf("FindingHashCount = %d, want 1", result.FindingHashCount)
	}
	after, err := st.ListFindings(traceID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() after rotation error = %v", err)
	}
	if len(after) != 1 {
		t.Fatalf("findings after rotation = %d, want 1", len(after))
	}
	if after[0].MatchHash != "" {
		t.Fatalf("MatchHash = %q after rotation, want it blanked", after[0].MatchHash)
	}
}
