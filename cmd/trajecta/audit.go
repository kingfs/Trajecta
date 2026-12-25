package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
)

// openMaintenanceAuditStore opens the application database for a maintenance
// command's operation-audit row without applying migrations. The layout
// commands already moved files on their own connection (or with --no-db), so
// the audit append is best-effort and must never migrate or create a database
// as a side effect.
func openMaintenanceAuditStore(cfg *config.Config) (*store.Store, error) {
	if cfg == nil {
		return nil, fmt.Errorf("configuration is not loaded")
	}
	if strings.EqualFold(strings.TrimSpace(cfg.DatabaseDriver()), "sqlite") {
		dbPath := config.SQLitePathFromDSN(cfg.DatabaseDSN())
		if strings.TrimSpace(dbPath) == "" {
			dbPath = config.ResolveDefaultSQLitePath(cfg.TraceOutputDir())
		}
		if dbPath != ":memory:" {
			if _, err := os.Stat(dbPath); err != nil {
				return nil, fmt.Errorf("sqlite application database is not available: %w", err)
			}
		}
	}
	return store.NewWithDatabaseOptions(
		cfg.TraceOutputDir(),
		cfg.DatabaseDriver(),
		cfg.DatabaseDSN(),
		cfg.DatabaseMaxOpenConns(),
		cfg.DatabaseMaxIdleConns(),
		store.DatabaseOptions{
			AutoMigrate:           false,
			UseSessionSummaryRead: cfg.DatabaseUseSessionSummaryRead(),
		},
	)
}

// recordLayoutAudit appends one best-effort operation-audit row for an applied
// layout command. It returns a warning string when the row could not be written
// so the caller can surface it without changing the command's result or exit
// code; the detailed error is logged to stderr.
func recordLayoutAudit(cfg *config.Config, action, targetID, targetLabel string, summary map[string]any, errorCode string) string {
	st, err := openMaintenanceAuditStore(cfg)
	if err != nil {
		slog.Warn("Operation audit row was not written", "action", action, "error", err)
		return "operation audit row was not written: application database unavailable"
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	if errorCode == "" {
		err = opaudit.RecordCLISuccess(ctx, st, action, "layout", targetID, targetLabel, summary)
	} else {
		err = opaudit.RecordCLIFailure(ctx, st, action, "layout", targetID, targetLabel, errorCode, summary)
	}
	if err != nil {
		slog.Warn("Operation audit row could not be written", "action", action, "error", err)
		return "operation audit row could not be written"
	}
	return ""
}

// layoutAuditLabel reduces an operator-provided path to a bounded basename for
// target_label; the audit row never stores a full path.
func layoutAuditLabel(path, fallback string) string {
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(path)))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return fallback
	}
	return base
}
