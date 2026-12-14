package store

// ExecutionEventStatuses is the closed lifecycle vocabulary for
// execution_events.status, matching the migration's CHECK constraint.
var ExecutionEventStatuses = []string{"started", "in_progress", "completed", "failed", "skipped"}

// NormalizeExecutionEventStatus maps a historical status to the closed
// vocabulary before the CHECK is added. Action-shaped legacy values become
// "started" (the action itself lives in event_type/phase); an unknown value is
// a failed lifecycle, not a dropped row.
func NormalizeExecutionEventStatus(status string) string {
	switch status {
	case "started", "in_progress", "completed", "failed", "skipped":
		return status
	case "model_call_started", "auto_triggered":
		return "started"
	default:
		return "failed"
	}
}
