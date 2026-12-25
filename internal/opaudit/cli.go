package opaudit

import (
	"context"
	"os"
	"strings"
)

// CLIMeta identifies an offline CLI operator. There is no logged-in
// application user in this process, so actor_user_id stays 0 and the OS user
// is recorded as actor_username; no token/prefix exists.
func CLIMeta() Meta {
	username := strings.TrimSpace(os.Getenv("USER"))
	if username == "" {
		username = strings.TrimSpace(os.Getenv("LOGNAME"))
	}
	if username == "" {
		username = strings.TrimSpace(os.Getenv("USERNAME"))
	}
	if username == "" {
		username = "cli"
	}
	return Meta{
		Source:        SourceCLI,
		ActorUsername: username,
	}
}

// RecordCLI appends one CLI audit row for a completed operation. Like the auth
// store path, the CLI mutation and its audit row are separate connections, so
// callers treat a failed write as a warning on an already-completed operation;
// the non-atomic window is documented in docs/ARCHITECTURE.md.
func RecordCLI(ctx context.Context, writer Writer, action, targetType, targetID, targetLabel, outcome, errorCode string, summary map[string]any) error {
	entry := EntryFromMeta(CLIMeta(), summary)
	entry.Action = action
	entry.TargetType = targetType
	entry.TargetID = targetID
	entry.TargetLabel = targetLabel
	entry.Outcome = outcome
	entry.ErrorCode = errorCode
	return NewRecorder(writer).Record(ctx, entry)
}

// RecordCLISuccess records a successful CLI operation.
func RecordCLISuccess(ctx context.Context, writer Writer, action, targetType, targetID, targetLabel string, summary map[string]any) error {
	return RecordCLI(ctx, writer, action, targetType, targetID, targetLabel, OutcomeSuccess, "", summary)
}

// RecordCLIFailure records a failed CLI attempt. errorCode must be a closed,
// safe code; raw error text is never persisted.
func RecordCLIFailure(ctx context.Context, writer Writer, action, targetType, targetID, targetLabel, errorCode string, summary map[string]any) error {
	return RecordCLI(ctx, writer, action, targetType, targetID, targetLabel, OutcomeFailure, errorCode, summary)
}
