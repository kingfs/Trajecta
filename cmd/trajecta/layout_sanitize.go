package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/kingfs/Trajecta/internal/legacymigrate"
	"github.com/kingfs/Trajecta/internal/opaudit"
)

func newLayoutSanitizeCommand(runtime *cliRuntime, root *string) *cobra.Command {
	var (
		dbPrefix string
		noDB     bool
		limit    int
		sample   int
	)
	cmd := &cobra.Command{
		Use:     "sanitize-paths",
		Aliases: []string{"repair-paths"},
		Short:   "Move cassette directories containing ':' to '_' and repoint the trace index (dry run by default)",
		Long: `sanitize-paths is the one-time repair for recordings made before cassette directory segments stopped carrying colons.

An upstream announced as host:port used to put a colon in the directory below the trace root. New recordings replace ':' with '_'; this command moves the existing files the same way and repoints every index row that stores the path (logs.path and upstream_exchanges.cassette_path) in the same per-move transaction as layout apply.

It scans both the cassette vault (for files the index has not seen yet) and the trace index (so a crash between a file move and the index update is repaired on a rerun). Existing targets are never overwritten; conflicts are reported and need a manual decision. Nothing is moved or written without --apply. Stop serve before running.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, cfg, err := runtime.prepare()
			if err != nil {
				return err
			}
			dir, warnings, err := runtime.resolveCassetteRoot(cfg, *root)
			if err != nil {
				return err
			}

			dsn := ""
			if !noDB {
				if !strings.EqualFold(strings.TrimSpace(cfg.Database.Driver), "postgres") {
					return usageErr("--no-db", "the trace index must be Postgres, but the configuration resolves to %q; set TRAJECTA_DATABASE_DRIVER=postgres and TRAJECTA_DATABASE_DSN, or pass --no-db to move files without updating the index", cfg.Database.Driver)
				}
				dsn = cfg.Database.DSN
				if strings.TrimSpace(dsn) == "" {
					return usageErr("--no-db", "the Postgres DSN is empty; set TRAJECTA_DATABASE_DSN, or pass --no-db to move files without updating the index")
				}
			} else {
				warnings = append(warnings, "running with --no-db: cassette files move but the trace index is not updated")
			}

			report, err := legacymigrate.RepairCassettePaths(cmd.Context(), legacymigrate.PathRepairOptions{
				Root:            dir,
				DBPrefix:        dbPrefix,
				PostgresDSN:     dsn,
				RequireDatabase: !noDB,
				DryRun:          !runtime.opts.apply,
				Workers:         runtime.workers(),
				Progress:        runtime.progressFunc(),
				Limit:           limit,
				Sample:          sample,
			})
			if err != nil {
				return err
			}
			if !report.DryRun {
				errorCode := ""
				if report.Failed() {
					errorCode = "layout_sanitize_paths_failed"
				}
				if warning := recordLayoutAudit(cfg, opaudit.ActionLayoutSanitizePaths, "cassettes", layoutAuditLabel(dir, "cassettes"), layoutSanitizeAuditSummary(report), errorCode); warning != "" {
					warnings = append(warnings, warning)
				}
			}
			if report.DatabasePathsOutsidePrefix > 0 {
				warnings = append(warnings, fmt.Sprintf("%d index paths containing ':' are outside the database prefix %q and were left unchanged", report.DatabasePathsOutsidePrefix, report.DBPrefix))
			}
			ok := !report.Failed()
			if err := runtime.writeResult(cmd.OutOrStdout(), "layout sanitize-paths", ok, report, func(w io.Writer) error {
				printCassettePathRepair(w, report, sample)
				return nil
			}, warnings); err != nil {
				return err
			}
			if report.Failed() {
				return fail("%d planned moves failed; nothing else was changed", report.Apply.FailedMoves)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dbPrefix, "db-prefix", "", "path prefix the database stores for --root (default: --root itself)")
	cmd.Flags().BoolVar(&noDB, "no-db", false, "move files without updating the trace index")
	cmd.Flags().IntVar(&limit, "limit", 0, "apply at most this many moves (0 = all)")
	cmd.Flags().IntVar(&sample, "sample", 10, "how many moved entries to print")
	return cmd
}

// layoutSanitizeAuditSummary reports the applied colon-path repair counters in
// whitelisted keys; raw paths and failure messages are never recorded.
func layoutSanitizeAuditSummary(report *legacymigrate.CassettePathRepairReport) map[string]any {
	if report == nil {
		return nil
	}
	summary := map[string]any{"moves": report.MovesPlanned}
	if apply := report.Apply; apply != nil {
		summary["applied_count"] = apply.Moved
		summary["skipped_count"] = apply.AlreadyApplied + apply.MissingSource + apply.TargetExists
		summary["failed"] = apply.FailedMoves
		summary["bytes"] = apply.MovedBytes
		summary["rows"] = apply.DatabaseRows
	}
	return summary
}

func printCassettePathRepair(w io.Writer, report *legacymigrate.CassettePathRepairReport, sample int) {
	if report == nil {
		return
	}
	fmt.Fprintf(w, "files scanned     %d\n", report.FilesScanned)
	fmt.Fprintf(w, "db paths with ':' %d", report.DatabasePathsWithColon)
	if report.DatabasePathsOutsidePrefix > 0 {
		fmt.Fprintf(w, " (%d outside the database prefix)", report.DatabasePathsOutsidePrefix)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "planned moves     %d\n", report.MovesPlanned)
	if report.EmptyDirsRemoved > 0 {
		fmt.Fprintf(w, "empty dirs removed %d\n", report.EmptyDirsRemoved)
	}
	if report.Apply != nil {
		printLayoutApply(w, report.Apply, sample)
	}
}
