// Operation-audit wiring for the offline CLI auth commands. The auth store has
// its own connection and the CLI opens the application database separately to
// append rows to operation_audit_logs; the non-atomic window between the auth
// write and the audit row is documented in docs/ARCHITECTURE.md.

package cli

import (
	"os"
	"strings"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/opaudit"
)

// cliAuthAuditMeta identifies an offline CLI operator. There is no logged-in
// application user in this process, so actor_user_id stays 0 and the OS user is
// recorded as actor_username; no token/prefix exists.
func cliAuthAuditMeta() opaudit.Meta {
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
	return opaudit.Meta{
		Source:        opaudit.SourceCLI,
		ActorUsername: username,
	}
}

// authAuditSink builds the auth-store sink shared by the CLI auth commands. It
// is a function so a test can observe the default metadata without touching
// environment variables.
func authAuditSink(recorder *opaudit.Recorder) auth.AuditSink {
	return opaudit.NewAuthSink(recorder, cliAuthAuditMeta())
}
