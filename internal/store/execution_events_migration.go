package store

// ExecutionEventStatuses is the closed event-status vocabulary for new
// execution_events rows, matching the migration's CHECK constraint. It includes
// every value the HTTP layer, the local Responses runtime and the upstream
// adapter write today, plus the two action-shaped values older versions wrote
// and that an old export/import may still carry.
var ExecutionEventStatuses = []string{
	"accepted", "started", "in_progress", "completed", "failed",
	"cancelled", "skipped", "fallback", "requested", "submitted",
	"model_call_started", "auto_triggered",
}
