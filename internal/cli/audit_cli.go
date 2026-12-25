// Shared operation-audit hooks for the offline CLI commands. CLI mutations are
// not covered by the Monitor request middleware, so each command appends its
// own success/failure row to the application database after the operation.
//
// The CLI mutation and its audit row are separate connections and the write is
// best-effort: a failed audit write is logged and surfaced as a warning, but
// never inverts an operation that already completed. Only safe identifiers,
// closed error codes and whitelisted summary counts are recorded; passwords,
// bundle passwords, credentials, DSNs, body bytes and raw error text never are.

package cli

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/kingfs/Trajecta/internal/opaudit"
)

// cliAuditTargetIDLimit matches the 256-rune bound the operation-audit store
// applies to target_id. Bounding here keeps an operator-supplied path from
// being silently cut at a different point in the recorded row.
const cliAuditTargetIDLimit = 256

func boundCLIAuditTargetID(value string) string {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) <= cliAuditTargetIDLimit {
		return value
	}
	return string([]rune(value)[:cliAuditTargetIDLimit])
}

// auditCLISuccess appends the success row for a completed CLI operation. It is
// best-effort: a failed write is logged and returned as a warning for the
// envelope, while the caller keeps the operation's result and exit code.
func auditCLISuccess(ctx context.Context, writer opaudit.Writer, action, targetType, targetID, targetLabel string, summary map[string]any) string {
	if writer == nil {
		return ""
	}
	if err := opaudit.RecordCLISuccess(ctx, writer, action, targetType, boundCLIAuditTargetID(targetID), targetLabel, summary); err != nil {
		slog.Warn("Record CLI operation audit success failed", "action", action, "error", err)
		return fmt.Sprintf("the operation succeeded but its %s success audit row could not be recorded", action)
	}
	return ""
}

// auditCLIFailure appends the failure row for a CLI operation that ran far
// enough to have a store. errorCode must be a closed, safe code; raw error text
// is never passed in.
func auditCLIFailure(ctx context.Context, writer opaudit.Writer, action, targetType, targetID, targetLabel, errorCode string, summary map[string]any) string {
	if writer == nil {
		return ""
	}
	if err := opaudit.RecordCLIFailure(ctx, writer, action, targetType, boundCLIAuditTargetID(targetID), targetLabel, errorCode, summary); err != nil {
		slog.Warn("Record CLI operation audit failure failed", "action", action, "error", err)
		return fmt.Sprintf("the %s failure audit row could not be recorded", action)
	}
	return ""
}
