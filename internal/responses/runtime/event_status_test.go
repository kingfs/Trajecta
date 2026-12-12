package runtime

import "testing"

func TestExecutionEventStatusVocabulary(t *testing.T) {
	cases := map[string]string{
		"model_call_started": ExecutionEventStarted,
		"auto_triggered":     ExecutionEventStarted,
		"started":            ExecutionEventStarted,
		"in_progress":        ExecutionEventInProgress,
		"completed":          ExecutionEventCompleted,
		"failed":             ExecutionEventFailed,
		"skipped":            ExecutionEventSkipped,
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
