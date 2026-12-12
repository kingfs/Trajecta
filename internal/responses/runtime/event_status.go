package runtime

// Execution event status vocabulary.
//
// execution_events.status is a lifecycle column, not an action name: the action
// lives in event_type/phase. Two legacy rows wrote the action into status
// ("model_call_started", "auto_triggered"), which made filtering by lifecycle
// state miss them. New writes go through NormalizeExecutionEventStatus; the
// legacy spellings survive in this one map so an importer or an old caller
// still lands on a valid value.
const (
	ExecutionEventStarted    = "started"
	ExecutionEventInProgress = "in_progress"
	ExecutionEventCompleted  = "completed"
	ExecutionEventFailed     = "failed"
	ExecutionEventSkipped    = "skipped"

	// legacyExecutionStatusModelCallStarted and
	// legacyExecutionStatusAutoTriggered are the two action-shaped values the
	// runtime used to write. They are inputs to the normalizer only.
	legacyExecutionStatusModelCallStarted = "model_call_started"
	legacyExecutionStatusAutoTriggered    = "auto_triggered"
)

// NormalizeExecutionEventStatus maps a status value to the closed vocabulary.
// A value that is already in the vocabulary (or unknown) is returned unchanged
// so the writer never invents a state.
func NormalizeExecutionEventStatus(status string) string {
	switch status {
	case legacyExecutionStatusModelCallStarted, legacyExecutionStatusAutoTriggered:
		return ExecutionEventStarted
	default:
		return status
	}
}
