package analyzer

import (
	"context"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// The audit read groups the same value found in several nodes. The analyzer
// keeps one finding per node (each has its own evidence path), so the two
// findings must hand the store the same bytes and keep different node ids.
func TestCredentialDetectorReportsMatchedValueAcrossNodes(t *testing.T) {
	key := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	obs := observe.TraceObservation{
		TraceID: "trace-match-hash",
		Request: observe.ObservationRequest{Nodes: []observe.SemanticNode{
			{ID: "node-a", NormalizedType: observe.NodeText, Path: "$.messages[0].content", Text: "first " + key},
			{ID: "node-b", NormalizedType: observe.NodeText, Path: "$.messages[1].content", Text: "second " + key},
		}},
	}
	findings, err := CredentialDetector{}.Detect(context.Background(), obs)
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("findings = %d, want 2 (one per node)", len(findings))
	}
	if len(findings[0].Matched) == 0 || string(findings[0].Matched) != string(findings[1].Matched) {
		t.Fatalf("matched = %q, %q; want the one shared value", findings[0].Matched, findings[1].Matched)
	}
	if string(findings[0].Matched) != key {
		t.Fatalf("matched = %q, want the exact key bytes", findings[0].Matched)
	}
	// The digest is the store's business: the detector hands over bytes and must
	// not precompute a fingerprint of its own.
	if findings[0].MatchHash != "" {
		t.Fatalf("MatchHash = %q, want the store to fingerprint", findings[0].MatchHash)
	}
	if findings[0].NodeID == findings[1].NodeID {
		t.Fatalf("node ids = %q, %q; want distinct nodes", findings[0].NodeID, findings[1].NodeID)
	}
}

// Different values of the same rule must not collapse into one group.
func TestCredentialDetectorSeparatesMatchedValues(t *testing.T) {
	keyA := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	keyB := "sk-" + strings.Repeat("C", 20) + "T3BlbkFJ" + strings.Repeat("D", 20)
	obs := observe.TraceObservation{
		TraceID: "trace-match-hash-2",
		Request: observe.ObservationRequest{Nodes: []observe.SemanticNode{
			{ID: "node-a", NormalizedType: observe.NodeText, Path: "$.messages[0].content", Text: "first " + keyA},
			{ID: "node-b", NormalizedType: observe.NodeText, Path: "$.messages[1].content", Text: "second " + keyB},
		}},
	}
	findings, err := CredentialDetector{}.Detect(context.Background(), obs)
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(findings))
	}
	if len(findings[0].Matched) == 0 || string(findings[0].Matched) == string(findings[1].Matched) {
		t.Fatalf("matched = %q, %q; want two different non-empty values", findings[0].Matched, findings[1].Matched)
	}
}

// The projection copies a message's first text part onto the message node
// (xiroserve's firstTextNodeText), so a detector walking every node scans the
// same bytes twice. That is one occurrence at two levels of the tree, not two
// occurrences, and the precise child is the location to keep.
func TestCredentialDetectorCollapsesNestedNodeFindings(t *testing.T) {
	key := "sk-" + strings.Repeat("A", 20) + "T3BlbkFJ" + strings.Repeat("B", 20)
	child := observe.SemanticNode{
		ID:             "node-content",
		NormalizedType: observe.NodeText,
		Path:           "$.messages[0].content",
		Text:           "first " + key,
	}
	parent := observe.SemanticNode{
		ID:             "node-message",
		NormalizedType: observe.NodeMessage,
		Path:           "$.messages[0]",
		Text:           child.Text,
		Children:       []observe.SemanticNode{child},
	}
	obs := observe.TraceObservation{
		TraceID: "trace-nested",
		Request: observe.ObservationRequest{Nodes: []observe.SemanticNode{parent}},
	}
	findings, err := CredentialDetector{}.Detect(context.Background(), obs)
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("findings = %d, want 1 (the content part only): %+v", len(findings), findings)
	}
	if findings[0].NodeID != child.ID {
		t.Fatalf("finding node = %q, want %q", findings[0].NodeID, child.ID)
	}
	if !strings.HasSuffix(findings[0].EvidencePath, "#path#"+child.Path) {
		t.Fatalf("evidence path = %q, want the child path %q", findings[0].EvidencePath, child.Path)
	}
}

// A path is deeper when it sits below the same node; sibling indices that only
// share a text prefix (`$.input[1]` and `$.input[10]`) must not count.
func TestIsDeeperNodePath(t *testing.T) {
	cases := []struct {
		child, parent string
		want          bool
	}{
		{"$.messages[0].content", "$.messages[0]", true},
		{"$.messages[0]", "$.messages[0].content", false},
		{"$.messages[0]", "$.messages[0]", false},
		{"$.input[10]", "$.input[1]", false},
		{"$.input[1].content[0].text", "$.input[1]", true},
		{"", "$.input[1]", false},
		{"$.input[1]", "", false},
	}
	for _, tc := range cases {
		if got := isDeeperNodePath(tc.child, tc.parent); got != tc.want {
			t.Errorf("isDeeperNodePath(%q, %q) = %v, want %v", tc.child, tc.parent, got, tc.want)
		}
	}
}
