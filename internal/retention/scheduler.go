package retention

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// DefaultSweepInterval is how often serve runs the retention sweep while
// trace.retention_days is positive. It also runs once at startup.
const DefaultSweepInterval = time.Hour

// SchedulerOptions configures the serve-side retention task.
type SchedulerOptions struct {
	OutputDir     string
	RetentionDays int
	Interval      time.Duration
}

// StartScheduler runs the retention sweep at startup and then on the interval
// while ctx is live. A zero RetentionDays leaves retention disabled. The run
// is observable through its log line and through system events for deleted
// recordings, incomplete file removal and failures.
func StartScheduler(ctx context.Context, st *store.Store, opts SchedulerOptions, wg *sync.WaitGroup) {
	if st == nil || opts.RetentionDays <= 0 {
		return
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = DefaultSweepInterval
	}
	slog.Info("Retention sweep scheduled", "retention_days", opts.RetentionDays, "interval", interval.String())
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		if wg != nil {
			defer wg.Done()
		}
		run := func(reason string) {
			if ctx.Err() != nil {
				return
			}
			start := time.Now()
			cutoff := time.Now().UTC().AddDate(0, 0, -opts.RetentionDays)
			report, err := Sweep(ctx, st, opts.OutputDir, Options{Cutoff: cutoff})
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Error("Retention sweep failed", "reason", reason, "error", err)
				recordRetentionEvent(st, store.SystemEvent{
					Fingerprint: "retention.sweep:error",
					Source:      "retention",
					Category:    "retention",
					Severity:    "error",
					Title:       "Retention sweep failed",
					Message:     fmt.Sprintf("reason=%s: %v", reason, err),
				})
				return
			}
			slog.Info("Retention sweep finished",
				"reason", reason,
				"traces", report.Traces,
				"cassettes", report.Cassettes,
				"deleted_cassettes", report.DeletedCassettes,
				"deleted_logs", report.DeletedLogs,
				"failed_removals", len(report.FailedRemovals),
				"skipped_cassettes", len(report.SkippedCassettes),
				"duration", time.Since(start).String(),
			)
			recordSweepReport(st, report)
		}
		run("startup")
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run("periodic")
			}
		}
	}()
}

func recordSweepReport(st *store.Store, report Report) {
	if report.Traces == 0 && len(report.FailedRemovals) == 0 && len(report.SkippedCassettes) == 0 {
		return
	}
	severity := "info"
	fingerprint := "retention.sweep:deleted"
	title := "Retention sweep deleted expired recordings"
	if len(report.FailedRemovals) > 0 || len(report.SkippedCassettes) > 0 {
		severity = "warning"
		fingerprint = "retention.sweep:incomplete"
		title = "Retention sweep left cassette files behind"
	}
	details, err := json.Marshal(report)
	if err != nil {
		details = nil
	}
	recordRetentionEvent(st, store.SystemEvent{
		Fingerprint: fingerprint,
		Source:      "retention",
		Category:    "retention",
		Severity:    severity,
		Title:       title,
		Message: fmt.Sprintf("traces=%d cassettes=%d deleted_cassettes=%d deleted_logs=%d failed_removals=%d skipped_cassettes=%d",
			report.Traces, report.Cassettes, report.DeletedCassettes, report.DeletedLogs,
			len(report.FailedRemovals), len(report.SkippedCassettes)),
		DetailsJSON: details,
	})
}

func recordRetentionEvent(st *store.Store, event store.SystemEvent) {
	if st == nil {
		return
	}
	if _, err := st.UpsertSystemEvent(event); err != nil {
		slog.Warn("Record retention system event failed", "fingerprint", event.Fingerprint, "error", err)
	}
}
