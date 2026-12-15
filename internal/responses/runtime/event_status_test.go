package runtime

import "testing"

func TestExecutionEventStatusVocabulary(t *testing.T) {
	cases := map[string]string{
		"model_call_started": ExecutionEventStarted,
		"auto_triggered":     ExecutionEventStarted,
		"accepted":           ExecutionEventAccepted,
		"started":            ExecutionEventStarted,
		"in_progress":        ExecutionEventInProgress,
		"completed":          ExecutionEventCompleted,
		"failed":             ExecutionEventFailed,
		"cancelled":          ExecutionEventCancelled,
		"skipped":            ExecutionEventSkipped,
		"fallback":           ExecutionEventFallback,
		"requested":          ExecutionEventRequested,
		"submitted":          ExecutionEventSubmitted,
	}
	for input, want := range cases {
		if got := NormalizeExecutionEventStatus(input); got != want {
			t.Fatalf("NormalizeExecutionEventStatus(%q) = %q, want %q", input, got, want)
		}
	}
	// Unknown values pass through instead of being coerced into a state the
	// writer did not mean.
	if got := NormalizeExecutionEventStatus("mystery"); got != "mystery" {
		t.Fatalf("unknown status was rewritten to %q", got)
	}
}
