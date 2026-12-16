package runtime

// Execution event status vocabulary.
//
// execution_events.status is a closed event state for new writes, not an action
// name: the action lives in event_type/phase/details. Besides the lifecycle
// states, the audit readers rely on accepted, cancelled, fallback, requested and
// submitted, so those belong to the same vocabulary. Historical action values
// ("model_call_started", "auto_triggered") are preserved in existing data and
// old import bundles; NormalizeExecutionEventStatus is only a compatibility
// helper for an old in-process caller, not a migration or import path.
const (
	ExecutionEventAccepted   = "accepted"
	ExecutionEventStarted    = "started"
	ExecutionEventInProgress = "in_progress"
	ExecutionEventCompleted  = "completed"
	ExecutionEventFailed     = "failed"
	ExecutionEventCancelled  = "cancelled"
	ExecutionEventSkipped    = "skipped"
	ExecutionEventFallback   = "fallback"
	ExecutionEventRequested  = "requested"
	ExecutionEventSubmitted  = "submitted"

	// legacyExecutionStatusModelCallStarted and
	// legacyExecutionStatusAutoTriggered are the two action-shaped values the
	// runtime used to write. They are inputs to the normalizer only.
	legacyExecutionStatusModelCallStarted = "model_call_started"
	legacyExecutionStatusAutoTriggered    = "auto_triggered"
)

// NormalizeExecutionEventStatus maps a legacy action-shaped value to "started".
// A value that is already a lifecycle state (or unknown) is returned unchanged
// so the writer never invents a state. Stored history is not rewritten by this.
func NormalizeExecutionEventStatus(status string) string {
	switch status {
	case legacyExecutionStatusModelCallStarted, legacyExecutionStatusAutoTriggered:
		return ExecutionEventStarted
	default:
		return status
	}
}
