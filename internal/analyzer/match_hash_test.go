package analyzer

import (
	"context"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// The audit read groups the same value found in several nodes. The analyzer
// keeps one finding per node (each has its own evidence path), so the two
// findings must carry the same match hash and different node ids.
func TestCredentialDetectorMatchHashIsStableAcrossNodes(t *testing.T) {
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
	if findings[0].MatchHash == "" || findings[0].MatchHash != findings[1].MatchHash {
		t.Fatalf("match hashes = %q, %q; want one shared non-empty hash", findings[0].MatchHash, findings[1].MatchHash)
	}
	if findings[0].NodeID == findings[1].NodeID {
		t.Fatalf("node ids = %q, %q; want distinct nodes", findings[0].NodeID, findings[1].NodeID)
	}
}

// Different values of the same rule must not collapse into one group.
func TestCredentialDetectorMatchHashSeparatesValues(t *testing.T) {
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
	if findings[0].MatchHash == "" || findings[0].MatchHash == findings[1].MatchHash {
		t.Fatalf("match hashes = %q, %q; want two different non-empty hashes", findings[0].MatchHash, findings[1].MatchHash)
	}
}
