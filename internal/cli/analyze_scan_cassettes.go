package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/appdb"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/jobqueue"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/queue/factory"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/spf13/cobra"
)

// analyzeScanCassettesOptions holds the resolved flags of `analyze
// scan-cassettes`. sinceTime is the validated cutoff produced by
// resolveAnalyzeScanCassettes before the store is opened.
type analyzeScanCassettesOptions struct {
	configPath string
	format     string
	stdout     io.Writer
	apply      bool
	dryRun     bool
	limit      int
	window     string
	windowSet  bool
	since      string
	sinceSet   bool
	sinceTime  time.Time
}

// analyzeScanCassettesResult is the command's machine-readable answer: the
// store's scan report plus how (and whether) queued ledger rows were published.
type analyzeScanCassettesResult struct {
	store.CassetteParseScanResult
	PublishBackend string `json:"publish_backend"`
	PublishStatus  string `json:"publish_status"`
	Published      int    `json:"published"`
	Message        string `json:"message,omitempty"`
}

// scanCassettePublishFunc publishes queued ledger rows to the external
// backend. It is a dependency so tests can assert the publish step without a
// live NATS deployment.
type scanCassettePublishFunc func(ctx context.Context, cfg *config.Config, st *store.Store, limit int) (int, error)

type analyzeScanCassettesDeps struct {
	publishPending scanCassettePublishFunc
}

func newAnalyzeScanCassettesCommand(runtime *Runtime) *cobra.Command {
	var opts analyzeScanCassettesOptions
	cmd := &cobra.Command{
		Use:           "scan-cassettes",
		Short:         "Index unrecorded cassettes and queue backfill parses for unparsed traces",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		Long: `Walk trace.output_dir once and hand every unrecorded or unparsed cassette to
the historical backfill parse lane.

A cassette is a candidate when it has no logs row, when its indexed row has no
trace id, or when its trace has no parse_jobs row (or an unrecognized parse
status). The command indexes unrecorded files through the same prelude/grouping
path as the recovery Sync and queues the resulting trace ids with
EnqueueParseJobsInLane(..., "backfill"). Traces whose parse job is already
parsed, degraded or failed are left alone, and queued/running jobs are not
rewritten. Incomplete recordings (fragments) and unreadable files are reported
and skipped; no file is ever deleted or rewritten.

The command is a dry run unless --apply is passed: it reports the counts either
way, and only --apply writes index rows and parse_jobs rows. --limit caps one
run; because processed candidates leave the candidate set, repeating the
command continues where the previous run stopped. --window/--since filter by
cassette modification time (--window today and 24h both mean the trailing 24
hours; 7d/30d are trailing days; all has no lower bound; a date-only --since is
UTC midnight).

External NATS: when queue.mode is external and the configured backend is NATS,
--apply opens the external NATS backend after writing the ledger and calls
jobqueue.Dispatcher.PublishPending to announce the queued rows. Embedded NATS
and in-memory backends are never started by this command: it reports that the
rows are in the ledger and waits for serve's startup or outbox relay to publish
them.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.configPath = runtime.ConfigPath()
			opts.format = runtime.OutputFormat()
			opts.stdout = cmd.OutOrStdout()
			opts.windowSet = cmd.Flags().Changed("window")
			opts.sinceSet = cmd.Flags().Changed("since")
			since, err := resolveAnalyzeScanCassettes(opts, time.Now().UTC())
			if err != nil {
				return err
			}
			opts.sinceTime = since
			code, wrote := runAnalyzeScanCassettes(opts, analyzeScanCassettesDeps{})
			if code == 0 {
				return nil
			}
			if wrote {
				runtime.MarkResultWritten()
			}
			return ExitErrorFromCode(code)
		},
	}
	cmd.Flags().BoolVar(&opts.apply, "apply", false, "Index unrecorded cassettes and queue backfill parse jobs; without it the command only reports")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Explicitly report without writing (the default)")
	cmd.Flags().IntVar(&opts.limit, "limit", 0, "Index/queue at most this many cassettes; 0 means all")
	cmd.Flags().StringVar(&opts.window, "window", "all", "Cassette modification-time window: today or 24h (trailing 24 hours), 7d, 30d, or all")
	cmd.Flags().StringVar(&opts.since, "since", "", "Only cassettes modified at or after this time (RFC3339 or YYYY-MM-DD, UTC)")
	return cmd
}

// resolveAnalyzeScanCassettes validates the flags and computes the inclusive
// modification-time cutoff. A malformed invocation is an exit-3 usage error.
func resolveAnalyzeScanCassettes(opts analyzeScanCassettesOptions, now time.Time) (time.Time, error) {
	if opts.apply && opts.dryRun {
		return time.Time{}, UsageError("--apply and --dry-run are mutually exclusive", "dry-run")
	}
	if opts.limit < 0 {
		return time.Time{}, UsageError("--limit must not be negative", "limit")
	}
	if opts.windowSet && opts.sinceSet {
		return time.Time{}, UsageError("--window cannot be combined with --since", "window")
	}
	window := strings.ToLower(strings.TrimSpace(opts.window))
	if window == "" {
		if opts.windowSet {
			return time.Time{}, UsageError("--window must be one of: today, 24h, 7d, 30d, all", "window")
		}
		window = "all"
	}
	switch window {
	case "today", "24h", "7d", "30d", "all":
	default:
		return time.Time{}, UsageError("--window must be one of: today, 24h, 7d, 30d, all", "window")
	}
	if opts.sinceSet {
		since, err := parseAnalyzeScanCassettesSince(opts.since)
		if err != nil {
			return time.Time{}, err
		}
		return since, nil
	}
	now = now.UTC()
	switch window {
	case "today", "24h":
		return now.Add(-24 * time.Hour), nil
	case "7d":
		return now.Add(-7 * 24 * time.Hour), nil
	case "30d":
		return now.Add(-30 * 24 * time.Hour), nil
	default:
		return time.Time{}, nil
	}
}

func parseAnalyzeScanCassettesSince(raw string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, UsageError("--since must not be empty", "since")
	}
	if dateOnly, err := time.Parse("2006-01-02", value); err == nil {
		return dateOnly.UTC(), nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, UsageError("--since must be an RFC3339 timestamp or YYYY-MM-DD date, for example 2026-11-01T08:00:00Z", "since")
	}
	return parsed.UTC(), nil
}

func runAnalyzeScanCassettes(opts analyzeScanCassettesOptions, deps analyzeScanCassettesDeps) (int, bool) {
	cfg, err := config.Load(opts.configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", opts.configPath, "error", err)
		return 1, false
	}
	traceStore, err := appdb.Open(cfg)
	if err != nil {
		slog.Error("Failed to initialize trace store", "error", err)
		return 1, false
	}
	defer traceStore.Close()

	scanResult, err := traceStore.ScanCassettesForParse(store.CassetteParseScanOptions{
		Apply: opts.apply,
		Limit: opts.limit,
		Since: opts.sinceTime,
	})
	if err != nil {
		slog.Error("Failed to scan cassettes", "error", err)
		if opts.apply {
			recordMaintenanceAuditFailure(traceStore, opaudit.ActionAnalysisScanCassettes, "analysis", "scan_cassettes", "", "scan_cassettes_failed", scanCassettesAuditSummary(opts, analyzeScanCassettesResult{CassetteParseScanResult: scanResult}))
		}
		return 1, false
	}

	report := analyzeScanCassettesResult{CassetteParseScanResult: scanResult}
	report.PublishBackend = scanCassettesBackendName(cfg)
	externalNATS := scanCassettesUsesExternalNATS(cfg, report.PublishBackend)
	exitCode := 0
	if !opts.apply {
		report.PublishStatus = "dry_run"
		report.Message = "dry run: no cassettes were indexed or queued; rerun with --apply"
	} else if !externalNATS {
		report.PublishStatus = "deferred"
		report.Message = "ledger written; waiting for serve startup or its outbox relay to publish the queued parse jobs"
	} else {
		exitCode = publishScanCassettePending(opts, cfg, traceStore, deps, &report)
		if exitCode != 0 && report.Message != "" {
			report.Warnings = append(report.Warnings, report.Message)
		}
	}

	if opts.apply {
		summary := scanCassettesAuditSummary(opts, report)
		if exitCode == 0 {
			recordMaintenanceAuditSuccess(traceStore, opaudit.ActionAnalysisScanCassettes, "analysis", "scan_cassettes", "", summary)
		} else {
			recordMaintenanceAuditFailure(traceStore, opaudit.ActionAnalysisScanCassettes, "analysis", "scan_cassettes", "", "publish_failed", summary)
		}
	}

	if err := WriteResultWithState(stdoutOrDefault(opts.stdout), opts.format, "analyze scan-cassettes", exitCode == 0, report, report.Warnings, func(w io.Writer) error {
		writeAnalyzeScanCassettesText(w, report)
		return nil
	}); err != nil {
		slog.Error("Write command result failed", "error", err)
		return 1, false
	}
	return exitCode, true
}

// publishScanCassettePending announces the queued ledger rows through the
// external NATS backend. It returns a non-zero exit code when the ledger was
// written but the rows could not be announced.
func publishScanCassettePending(opts analyzeScanCassettesOptions, cfg *config.Config, traceStore *store.Store, deps analyzeScanCassettesDeps, report *analyzeScanCassettesResult) int {
	queued, err := traceStore.CountParseJobs("queued", "")
	if err != nil {
		slog.Error("Failed to count queued parse jobs", "error", err)
		report.PublishStatus = "failed"
		report.Message = "ledger rows were written but queued parse jobs could not be counted for external publishing"
		return 1
	}
	if queued == 0 {
		report.PublishStatus = "nothing_pending"
		report.Message = "no queued parse jobs to publish"
		return 0
	}
	publish := deps.publishPending
	if publish == nil {
		publish = publishPendingScanCassettes
	}
	limit := opts.limit
	if limit <= 0 {
		limit = queued
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	published, err := publish(ctx, cfg, traceStore, limit)
	report.Published = published
	if err != nil {
		slog.Error("Failed to publish pending parse jobs to external NATS", "error", err)
		report.PublishStatus = "failed"
		report.Message = "ledger rows were written but publishing to external NATS failed; the rows remain queued for the next relay"
		return 1
	}
	report.PublishStatus = "published"
	report.Message = "published queued parse jobs to external NATS"
	return 0
}

// scanCassettesBackendName reports the configured queue backend.
func scanCassettesBackendName(cfg *config.Config) string {
	if cfg == nil {
		return "unknown"
	}
	if backend := strings.ToLower(strings.TrimSpace(cfg.QueueBackend())); backend != "" {
		return backend
	}
	return config.QueueBackendNATS
}

// scanCassettesUsesExternalNATS is the only case in which this one-off command
// opens a queue backend itself. Embedded NATS and in-memory backends belong to
// serve; starting either from the CLI would not share its state with the server
// and could even contend for the embedded JetStream store.
func scanCassettesUsesExternalNATS(cfg *config.Config, backend string) bool {
	if cfg == nil {
		return false
	}
	return cfg.QueueMode() == config.QueueModeExternal && strings.EqualFold(strings.TrimSpace(backend), "nats")
}

// publishPendingScanCassettes is the external-NATS publishing step: open the
// configured deployment through the shared queue factory, wrap it in the same
// Dispatcher serve uses, and let the outbox relay announce queued ledger rows.
// Callers only invoke this for an external NATS deployment, so the factory
// never starts an embedded server or an in-process memory backend here.
func publishPendingScanCassettes(ctx context.Context, cfg *config.Config, st *store.Store, limit int) (int, error) {
	if cfg == nil || st == nil {
		return 0, errors.New("scan-cassettes publish: config and store are required")
	}
	backend, err := factory.FromConfig(ctx, cfg, nil, "trajecta-scan-cassettes")
	if err != nil {
		return 0, err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = backend.Close(closeCtx)
	}()
	dispatcher := jobqueue.NewDispatcher(backend)
	return dispatcher.PublishPending(ctx, st, limit)
}

func scanCassettesAuditSummary(opts analyzeScanCassettesOptions, report analyzeScanCassettesResult) map[string]any {
	summary := map[string]any{
		"mode":          "apply",
		"limit":         opts.limit,
		"count":         report.Selected,
		"applied_count": report.Indexed,
		"queued":        report.Enqueued,
		"skipped":       report.StillSkipped(),
		"status":        report.PublishStatus,
	}
	if opts.sinceSet {
		summary["window"] = "custom"
	} else if window := strings.TrimSpace(opts.window); window != "" {
		summary["window"] = window
	}
	return summary
}

func writeAnalyzeScanCassettesText(w io.Writer, report analyzeScanCassettesResult) {
	mode := "dry-run"
	if !report.DryRun {
		mode = "apply"
	}
	fmt.Fprintf(w, "cassette parse scan (%s)\n", mode)
	fmt.Fprintf(w, "scanned: %d\n", report.Scanned)
	fmt.Fprintf(w, "candidates: %d (unindexed=%d missing_trace_id=%d missing_parse_job=%d unknown_parse_job=%d)\n",
		report.Candidates, report.Unindexed, report.MissingTraceID, report.MissingParseJob, report.UnknownParseJob)
	fmt.Fprintf(w, "selected: %d (limit=%d)\n", report.Selected, report.Limit)
	fmt.Fprintf(w, "planned: index=%d enqueue=%d\n", report.PlannedIndex, report.PlannedEnqueue)
	fmt.Fprintf(w, "indexed: %d\n", report.Indexed)
	fmt.Fprintf(w, "enqueued: %d\n", report.Enqueued)
	fmt.Fprintf(w, "skipped: already_queued=%d running=%d parsed=%d degraded=%d failed=%d fragments=%d invalid=%d\n",
		report.AlreadyQueued, report.Running, report.Parsed, report.Degraded, report.Failed, report.Fragments, report.Invalid)
	if report.Since != "" {
		fmt.Fprintf(w, "since: %s\n", report.Since)
	}
	fmt.Fprintf(w, "publish_backend: %s\n", report.PublishBackend)
	fmt.Fprintf(w, "publish_status: %s\n", report.PublishStatus)
	if report.Published > 0 {
		fmt.Fprintf(w, "published: %d\n", report.Published)
	}
	if report.Message != "" {
		fmt.Fprintf(w, "message: %s\n", report.Message)
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(w, "warning: %s\n", warning)
	}
	if report.WarningsTruncated > 0 {
		fmt.Fprintf(w, "warning_truncated: %d more\n", report.WarningsTruncated)
	}
}
