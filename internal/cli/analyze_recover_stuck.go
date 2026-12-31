package cli

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/appdb"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/spf13/cobra"
)

const (
	recoverStuckActionRequeue = "requeue"
	recoverStuckActionFail    = "fail"

	recoverStuckKindAll      = "all"
	recoverStuckKindParse    = "parse"
	recoverStuckKindAnalysis = "analysis"

	defaultRecoverStuckLimit = 100
)

// analyzeRecoverStuckOptions holds the resolved flags of `analyze
// recover-stuck`.
type analyzeRecoverStuckOptions struct {
	configPath string
	format     string
	stdout     io.Writer
	olderThan  time.Duration
	action     string
	kind       string
	limit      int
	apply      bool
	dryRun     bool
}

// analyzeRecoverStuckCandidate is one running row selected for recovery. The
// fields are safe identifiers only (no error text or cassette paths).
type analyzeRecoverStuckCandidate struct {
	Kind              string `json:"kind"`
	ID                int64  `json:"id"`
	TraceID           string `json:"trace_id,omitempty"`
	JobType           string `json:"job_type,omitempty"`
	TargetType        string `json:"target_type,omitempty"`
	TargetID          string `json:"target_id,omitempty"`
	Attempts          int    `json:"attempts"`
	RunningForSeconds int64  `json:"running_for_seconds"`
	Outcome           string `json:"outcome,omitempty"`
}

// analyzeRecoverStuckResult is the command's machine-readable answer. The
// queue snapshot makes a dry run a read-only way to see the same oldest-queued
// age and stuck-running counts the Monitor's analysis queue page shows. Only
// closed counters and safe identifiers are included; no error text.
type analyzeRecoverStuckResult struct {
	Mode             string `json:"mode"`
	Action           string `json:"action"`
	Kind             string `json:"kind"`
	OlderThan        string `json:"older_than"`
	OlderThanSeconds int64  `json:"older_than_seconds"`
	Cutoff           string `json:"cutoff"`
	Limit            int    `json:"limit"`

	// Read-only queue health snapshot.
	ParseQueued                    int   `json:"parse_queued"`
	ParseRunning                   int   `json:"parse_running"`
	AnalysisQueued                 int   `json:"analysis_queued"`
	AnalysisRunning                int   `json:"analysis_running"`
	OldestQueuedAgeSeconds         int64 `json:"oldest_queued_age_seconds"`
	OldestParseQueuedAgeSeconds    int64 `json:"oldest_parse_queued_age_seconds"`
	OldestAnalysisQueuedAgeSeconds int64 `json:"oldest_analysis_queued_age_seconds"`
	StuckRunning                   int   `json:"stuck_running"`
	StuckParseRunning              int   `json:"stuck_parse_running"`
	StuckAnalysisRunning           int   `json:"stuck_analysis_running"`

	// Selection and outcome. Limit applies per ledger, matching the relay's
	// per-ledger batch.
	Selected             int                            `json:"selected"`
	ParseSelected        int                            `json:"parse_selected"`
	AnalysisSelected     int                            `json:"analysis_selected"`
	Requeued             int                            `json:"requeued"`
	ParseRequeued        int                            `json:"parse_requeued"`
	AnalysisRequeued     int                            `json:"analysis_requeued"`
	MarkedFailed         int                            `json:"marked_failed"`
	ParseMarkedFailed    int                            `json:"parse_marked_failed"`
	AnalysisMarkedFailed int                            `json:"analysis_marked_failed"`
	Skipped              int                            `json:"skipped"`
	Candidates           []analyzeRecoverStuckCandidate `json:"candidates"`
	Message              string                         `json:"message,omitempty"`
}

func newAnalyzeRecoverStuckCommand(runtime *Runtime) *cobra.Command {
	var opts analyzeRecoverStuckOptions
	cmd := &cobra.Command{
		Use:           "recover-stuck",
		Short:         "Requeue or fail parse/analysis jobs left running beyond a threshold",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		Long: `Report the queue's oldest waiting row and the parse/analysis jobs that have
stayed running beyond the stuck threshold, then let an operator explicitly
requeue or fail those rows.

This is a manual recovery tool, not a lease or an automatic reclaim: serve never
takes over a running row on its own. The command is a dry run unless --apply is
passed; a dry run only reports the queue snapshot and candidate list. Every
update re-checks status='running' AND updated_at < cutoff at write time, so a
row that finished or was restarted after the candidate list was read is left
alone.

--action requeue returns the selected row to queued:
  - parse_jobs: status=queued, attempts=0, last_error cleared, updated_at
    advanced (a fresh generation, like re-enqueueing the trace);
  - analysis_jobs: status=queued and attempts is preserved because it is the
    ownership token the state machine checks; updated_at advances so a stale
    worker's token cannot match the next delivery.
--action fail marks the row failed, records the last_error reason and writes
the same operator-visible failure system event as the worker's failure path.
A requeued row is published by serve's outbox relay on its next scan (or on the
next serve startup); the command itself does not start a queue backend and does
not delete any data.

--limit caps the candidate rows selected per ledger (0 means every match);
--older-than defaults to 30m. --apply writes one operation-audit row with
source=cli; dry runs and usage errors are not audited.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.configPath = runtime.ConfigPath()
			opts.format = runtime.OutputFormat()
			opts.stdout = cmd.OutOrStdout()
			opts.action = strings.ToLower(strings.TrimSpace(opts.action))
			opts.kind = strings.ToLower(strings.TrimSpace(opts.kind))
			if err := validateAnalyzeRecoverStuckOptions(opts); err != nil {
				return err
			}
			code, wrote := runAnalyzeRecoverStuck(opts)
			if code == 0 {
				return nil
			}
			if wrote {
				runtime.MarkResultWritten()
			}
			return ExitErrorFromCode(code)
		},
	}
	cmd.Flags().DurationVar(&opts.olderThan, "older-than", store.DefaultStuckRunningThreshold, "Consider parse/analysis jobs running longer than this stuck")
	cmd.Flags().StringVar(&opts.action, "action", recoverStuckActionRequeue, "Recovery action for selected rows: requeue or fail")
	cmd.Flags().StringVar(&opts.kind, "kind", recoverStuckKindAll, "Which ledger to recover: all, parse, or analysis")
	cmd.Flags().IntVar(&opts.limit, "limit", defaultRecoverStuckLimit, "Maximum rows selected per ledger; 0 means all")
	cmd.Flags().BoolVar(&opts.apply, "apply", false, "Apply the recovery; without it the command only reports")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Explicitly report without writing (the default)")
	return cmd
}

// validateAnalyzeRecoverStuckOptions returns a usage error (exit 3) for an
// invocation the operator should fix.
func validateAnalyzeRecoverStuckOptions(opts analyzeRecoverStuckOptions) error {
	if opts.apply && opts.dryRun {
		return UsageError("--apply and --dry-run are mutually exclusive", "dry-run")
	}
	if opts.olderThan <= 0 {
		return UsageError("--older-than must be positive", "older-than")
	}
	switch opts.action {
	case recoverStuckActionRequeue, recoverStuckActionFail:
	default:
		return UsageError("--action must be requeue or fail", "action")
	}
	switch opts.kind {
	case recoverStuckKindAll, recoverStuckKindParse, recoverStuckKindAnalysis:
	default:
		return UsageError("--kind must be all, parse, or analysis", "kind")
	}
	if opts.limit < 0 {
		return UsageError("--limit must not be negative", "limit")
	}
	return nil
}

func runAnalyzeRecoverStuck(opts analyzeRecoverStuckOptions) (int, bool) {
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

	now := time.Now().UTC()
	cutoff := now.Add(-opts.olderThan)
	result := analyzeRecoverStuckResult{
		Mode:             "dry-run",
		Action:           opts.action,
		Kind:             opts.kind,
		OlderThan:        opts.olderThan.String(),
		OlderThanSeconds: int64(opts.olderThan / time.Second),
		Cutoff:           cutoff.Format(time.RFC3339),
		Limit:            opts.limit,
		Candidates:       make([]analyzeRecoverStuckCandidate, 0),
	}
	// Read-only snapshot. A snapshot query failure fails the command rather than
	// reporting misleading zeros.
	if err := fillRecoverStuckQueueSnapshot(traceStore, now, &result); err != nil {
		slog.Error("Failed to read queue status", "error", err)
		return 1, false
	}

	var parseJobs []store.ParseJobRecord
	var analysisJobs []store.AnalysisJobRecord
	if opts.kind != recoverStuckKindAnalysis {
		parseJobs, err = traceStore.ListStuckRunningParseJobs(cutoff, opts.limit)
		if err != nil {
			slog.Error("Failed to list stuck parse jobs", "error", err)
			return 1, false
		}
	}
	if opts.kind != recoverStuckKindParse {
		analysisJobs, err = traceStore.ListStuckRunningAnalysisJobs(cutoff, opts.limit)
		if err != nil {
			slog.Error("Failed to list stuck analysis jobs", "error", err)
			return 1, false
		}
	}
	for _, job := range parseJobs {
		result.Candidates = append(result.Candidates, analyzeRecoverStuckCandidate{
			Kind:              recoverStuckKindParse,
			ID:                job.ID,
			TraceID:           job.TraceID,
			Attempts:          job.Attempts,
			RunningForSeconds: secondsSince(now, job.UpdatedAt),
		})
	}
	for _, job := range analysisJobs {
		result.Candidates = append(result.Candidates, analyzeRecoverStuckCandidate{
			Kind:              recoverStuckKindAnalysis,
			ID:                job.ID,
			JobType:           job.JobType,
			TargetType:        job.TargetType,
			TargetID:          job.TargetID,
			Attempts:          job.Attempts,
			RunningForSeconds: secondsSince(now, job.UpdatedAt),
		})
	}
	result.ParseSelected = len(parseJobs)
	result.AnalysisSelected = len(analysisJobs)
	result.Selected = result.ParseSelected + result.AnalysisSelected

	if !opts.apply {
		outcome := "would_" + opts.action
		if opts.action == recoverStuckActionFail {
			outcome = "would_fail"
		}
		for i := range result.Candidates {
			result.Candidates[i].Outcome = outcome
		}
		result.Message = "dry run: no rows were changed; rerun with --apply to " + opts.action + " them"
		code := writeRecoverStuckResult(opts, result, true, nil)
		return code, true
	}

	result.Mode = "apply"
	exitCode := 0
	var warnings []string
	appliedOutcome := "requeued"
	if opts.action == recoverStuckActionFail {
		appliedOutcome = "marked_failed"
	}
	for i := range result.Candidates {
		candidate := &result.Candidates[i]
		var (
			changed  bool
			applyErr error
		)
		switch candidate.Kind {
		case recoverStuckKindParse:
			if opts.action == recoverStuckActionFail {
				changed, applyErr = traceStore.FailStuckParseJob(candidate.ID, cutoff, "")
			} else {
				changed, applyErr = traceStore.RequeueStuckParseJob(candidate.ID, cutoff)
			}
		case recoverStuckKindAnalysis:
			if opts.action == recoverStuckActionFail {
				changed, applyErr = traceStore.FailStuckAnalysisJob(candidate.ID, cutoff, "")
			} else {
				changed, applyErr = traceStore.RequeueStuckAnalysisJob(candidate.ID, cutoff)
			}
		}
		if changed {
			switch candidate.Kind {
			case recoverStuckKindParse:
				if opts.action == recoverStuckActionFail {
					result.ParseMarkedFailed++
					result.MarkedFailed++
				} else {
					result.ParseRequeued++
					result.Requeued++
				}
			case recoverStuckKindAnalysis:
				if opts.action == recoverStuckActionFail {
					result.AnalysisMarkedFailed++
					result.MarkedFailed++
				} else {
					result.AnalysisRequeued++
					result.Requeued++
				}
			}
			candidate.Outcome = appliedOutcome
		}
		if applyErr != nil {
			exitCode = 1
			if !changed {
				candidate.Outcome = "error"
				warnings = append(warnings, fmt.Sprintf("%s job %d could not be %s", candidate.Kind, candidate.ID, recoveryOutcomeVerb(opts.action)))
			} else {
				// The ledger transition committed but recording the side effect
				// (the failure system event) failed; the row is still recovered.
				warnings = append(warnings, fmt.Sprintf("%s job %d was %s but recording the failure event failed", candidate.Kind, candidate.ID, recoveryOutcomeVerb(opts.action)))
			}
			slog.Error("Failed to recover stuck job", "kind", candidate.Kind, "job_id", candidate.ID, "error", applyErr)
			continue
		}
		if !changed {
			result.Skipped++
			candidate.Outcome = "skipped"
		}
	}

	summary := recoverStuckAuditSummary(result)
	if exitCode == 0 {
		recordMaintenanceAuditSuccess(traceStore, opaudit.ActionAnalysisRecoverStuck, "analysis", "recover_stuck", "", summary)
		if result.Action == recoverStuckActionRequeue && result.Requeued > 0 {
			result.Message = "requeued rows were written to the ledger; serve's relay publishes them on its next scan"
		}
	} else {
		recordMaintenanceAuditFailure(traceStore, opaudit.ActionAnalysisRecoverStuck, "analysis", "recover_stuck", "", "recover_stuck_failed", summary)
	}
	if result.Mode == "apply" && result.Selected == 0 {
		result.Message = "no running rows older than the threshold were selected"
	}
	code := writeRecoverStuckResult(opts, result, exitCode == 0, warnings)
	return code, true
}

func fillRecoverStuckQueueSnapshot(st *store.Store, now time.Time, result *analyzeRecoverStuckResult) error {
	if count, err := st.CountParseJobs("queued", ""); err != nil {
		return err
	} else {
		result.ParseQueued = count
	}
	if count, err := st.CountParseJobs("running", ""); err != nil {
		return err
	} else {
		result.ParseRunning = count
	}
	if count, err := st.CountAnalysisJobs(store.AnalysisJobStatusQueued); err != nil {
		return err
	} else {
		result.AnalysisQueued = count
	}
	if count, err := st.CountAnalysisJobs(store.AnalysisJobStatusRunning); err != nil {
		return err
	} else {
		result.AnalysisRunning = count
	}
	if job, ok, err := st.OldestQueuedParseJob(); err != nil {
		return err
	} else if ok {
		result.OldestParseQueuedAgeSeconds = secondsSince(now, job.UpdatedAt)
	}
	if job, ok, err := st.OldestQueuedAnalysisJob(); err != nil {
		return err
	} else if ok {
		result.OldestAnalysisQueuedAgeSeconds = secondsSince(now, job.UpdatedAt)
	}
	result.OldestQueuedAgeSeconds = result.OldestParseQueuedAgeSeconds
	if result.OldestAnalysisQueuedAgeSeconds > result.OldestQueuedAgeSeconds {
		result.OldestQueuedAgeSeconds = result.OldestAnalysisQueuedAgeSeconds
	}
	cutoff := now.Add(-store.DefaultStuckRunningThreshold)
	if count, err := st.CountStuckRunningParseJobs(cutoff); err != nil {
		return err
	} else {
		result.StuckParseRunning = count
	}
	if count, err := st.CountStuckRunningAnalysisJobs(cutoff); err != nil {
		return err
	} else {
		result.StuckAnalysisRunning = count
	}
	result.StuckRunning = result.StuckParseRunning + result.StuckAnalysisRunning
	return nil
}

// secondsSince converts an elapsed age to non-negative whole seconds.
func secondsSince(now, at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	elapsed := now.Sub(at)
	if elapsed <= 0 {
		return 0
	}
	return int64(elapsed / time.Second)
}

func recoveryOutcomeVerb(action string) string {
	if action == recoverStuckActionFail {
		return "marked failed"
	}
	return "requeued"
}

// recoverStuckAuditSummary is the whitelisted summary persisted in
// operation_audit_logs: only closed counters and the selected flags, never
// target ids or error text.
func recoverStuckAuditSummary(result analyzeRecoverStuckResult) map[string]any {
	return map[string]any{
		"mode":               "apply",
		"action_note":        result.Action,
		"scope":              result.Kind,
		"older_than_seconds": result.OlderThanSeconds,
		"limit":              result.Limit,
		"count":              result.Selected,
		"queued":             result.Requeued,
		"failed":             result.MarkedFailed,
		"skipped":            result.Skipped,
	}
}

func writeRecoverStuckResult(opts analyzeRecoverStuckOptions, result analyzeRecoverStuckResult, ok bool, warnings []string) int {
	if err := WriteResultWithState(stdoutOrDefault(opts.stdout), opts.format, "analyze recover-stuck", ok, result, warnings, func(w io.Writer) error {
		writeRecoverStuckText(w, result, warnings)
		return nil
	}); err != nil {
		slog.Error("Write command result failed", "error", err)
		return 1
	}
	if !ok {
		return 1
	}
	return 0
}

func writeRecoverStuckText(w io.Writer, result analyzeRecoverStuckResult, warnings []string) {
	fmt.Fprintf(w, "recover stuck jobs (%s)\n", result.Mode)
	fmt.Fprintf(w, "action: %s  kind: %s  older_than: %s  cutoff: %s  limit: %d\n",
		result.Action, result.Kind, result.OlderThan, result.Cutoff, result.Limit)
	fmt.Fprintf(w, "queue: parse queued=%d running=%d, analysis queued=%d running=%d\n",
		result.ParseQueued, result.ParseRunning, result.AnalysisQueued, result.AnalysisRunning)
	fmt.Fprintf(w, "oldest queued: %ds (parse %ds, analysis %ds)\n",
		result.OldestQueuedAgeSeconds, result.OldestParseQueuedAgeSeconds, result.OldestAnalysisQueuedAgeSeconds)
	fmt.Fprintf(w, "stuck running (>= %s): %d (parse %d, analysis %d)\n",
		store.DefaultStuckRunningThreshold, result.StuckRunning, result.StuckParseRunning, result.StuckAnalysisRunning)
	fmt.Fprintf(w, "selected: %d (parse %d, analysis %d)\n", result.Selected, result.ParseSelected, result.AnalysisSelected)
	for _, candidate := range result.Candidates {
		ref := candidate.TraceID
		if ref == "" {
			ref = candidate.TargetType + ":" + candidate.TargetID
			if candidate.JobType != "" {
				ref = candidate.JobType + " " + ref
			}
		}
		fmt.Fprintf(w, "  %s job %d %s running_for=%ds attempts=%d -> %s\n",
			candidate.Kind, candidate.ID, ref, candidate.RunningForSeconds, candidate.Attempts, candidate.Outcome)
	}
	if result.Mode == "dry-run" {
		fmt.Fprintf(w, "run again with --apply to %s them\n", result.Action)
		return
	}
	fmt.Fprintf(w, "requeued: %d (parse %d, analysis %d)\n", result.Requeued, result.ParseRequeued, result.AnalysisRequeued)
	fmt.Fprintf(w, "marked_failed: %d (parse %d, analysis %d)\n", result.MarkedFailed, result.ParseMarkedFailed, result.AnalysisMarkedFailed)
	fmt.Fprintf(w, "skipped: %d\n", result.Skipped)
	if result.Message != "" {
		fmt.Fprintln(w, result.Message)
	}
	for _, warning := range warnings {
		fmt.Fprintf(w, "warning: %s\n", warning)
	}
}
