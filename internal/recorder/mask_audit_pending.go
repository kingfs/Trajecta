package recorder

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

const (
	// MaskAuditPendingInterval is the worst-case delay between a trace index
	// commit and its audit rows appearing when the mask.audit event path did not
	// deliver (broker loss, expiry, MaxDeliver or an in-process queue drop). It is
	// the polling fallback for the durable pending ledger, not the primary path:
	// a healthy deployment settles rows through the event consumer first.
	MaskAuditPendingInterval = 2 * time.Second

	// MaskAuditPendingBatchSize is how many pending rows one pass claims. It
	// bounds both the final write transaction and the memory used by the pass;
	// the remaining rows stay in the ledger for the following pass.
	MaskAuditPendingBatchSize = 64

	// maskAuditPendingMaxBatchesPerTick bounds how much backlog one tick drains
	// so a large backlog cannot monopolise a database connection. A full batch
	// continues with the next batch until this cap or an empty pass.
	maskAuditPendingMaxBatchesPerTick = 8

	// maskAuditPendingLogInterval throttles the worker's warning log when the
	// database itself is unreachable and the failure cannot be recorded in the
	// ledger yet.
	maskAuditPendingLogInterval = 30 * time.Second

	// maskAuditPendingErrorBackoffMax caps the in-memory pause after a failed
	// pass (a failed pass that cannot even record next_attempt_at, for example
	// because the database is down). Rows that were readable are scheduled with
	// their own exponential backoff in the ledger.
	maskAuditPendingErrorBackoffMax = 30 * time.Second
)

// MaskAuditPendingOptions configures the pending-mask-audit worker. Zero fields
// use the package defaults; tests pass shorter intervals or a smaller batch.
type MaskAuditPendingOptions struct {
	Interval          time.Duration
	BatchSize         int
	MaxBatchesPerTick int
}

// MaskAuditPendingStats is a snapshot of the pending-audit worker counters.
// Batches counts committed passes, Records the final audit rows they wrote and
// Traces the distinct traces those records belonged to; Failures counts passes
// that returned an error and Retries the rows scheduled for a later attempt.
// Pending is the last observed depth of the durable pending ledger.
type MaskAuditPendingStats struct {
	Batches   int64 `json:"batches"`
	Records   int64 `json:"records"`
	Traces    int64 `json:"traces"`
	Failures  int64 `json:"failures"`
	Retries   int64 `json:"retries"`
	Pending   int64 `json:"pending"`
	LastBatch int   `json:"last_batch"`
}

// maskAuditPendingCounters is the atomic counter block embedded in Recorder.
type maskAuditPendingCounters struct {
	batches   atomic.Int64
	records   atomic.Int64
	traces    atomic.Int64
	failures  atomic.Int64
	retries   atomic.Int64
	pending   atomic.Int64
	lastBatch atomic.Int64
}

// ProcessMaskAuditPendingOnce runs one bounded pass over the durable pending
// ledger and updates the worker counters. It is safe to call from tests or from
// a caller that wants to drain immediately; the background worker calls it on
// its interval.
func (r *Recorder) ProcessMaskAuditPendingOnce(now time.Time, limit int) (store.MaskAuditPendingResult, error) {
	if r == nil || r.store == nil {
		return store.MaskAuditPendingResult{}, nil
	}
	if limit <= 0 {
		limit = MaskAuditPendingBatchSize
	}
	result, err := r.store.ProcessMaskAuditPending(now, limit)
	if err != nil {
		r.pendingAudit.failures.Add(1)
		r.pendingAudit.retries.Add(int64(result.Failed))
	} else if result.Selected > 0 {
		r.pendingAudit.batches.Add(1)
		r.pendingAudit.records.Add(int64(result.Written))
		r.pendingAudit.traces.Add(int64(result.Traces))
		r.pendingAudit.retries.Add(int64(result.Failed))
		r.pendingAudit.lastBatch.Store(int64(result.Selected))
	} else {
		r.pendingAudit.lastBatch.Store(0)
	}
	if pending, countErr := r.store.MaskAuditPendingCount(); countErr == nil {
		r.pendingAudit.pending.Store(int64(pending))
	}
	return result, err
}

// MaskAuditPendingStats reports the pending-audit worker counters.
func (r *Recorder) MaskAuditPendingStats() MaskAuditPendingStats {
	if r == nil {
		return MaskAuditPendingStats{}
	}
	return MaskAuditPendingStats{
		Batches:   r.pendingAudit.batches.Load(),
		Records:   r.pendingAudit.records.Load(),
		Traces:    r.pendingAudit.traces.Load(),
		Failures:  r.pendingAudit.failures.Load(),
		Retries:   r.pendingAudit.retries.Load(),
		Pending:   r.pendingAudit.pending.Load(),
		LastBatch: int(r.pendingAudit.lastBatch.Load()),
	}
}

// RunMaskAuditPendingWorker drains the durable mask-audit pending ledger until
// ctx is cancelled. It is the polling safety net that makes credential mask
// audit independent of mask.audit event delivery: every recording's pending
// rows were committed with its trace index, and this worker retries any row
// that the event consumer has not settled.
//
// It runs one pass immediately on start (so a restart drains a backlog left by
// a crash without waiting for the first tick) and then one drain per tick. A
// pass that returns an error stops the tick and applies the recorded per-row
// backoff; a pass that cannot even record attempts (for example the database is
// unreachable) pauses in memory for an exponentially growing interval capped at
// maskAuditPendingErrorBackoffMax. No row is dropped: a failed pass leaves the
// pending rows in place for the next attempt.
func (r *Recorder) RunMaskAuditPendingWorker(ctx context.Context, logger *slog.Logger) error {
	return r.RunMaskAuditPendingWorkerWithOptions(ctx, logger, MaskAuditPendingOptions{})
}

// RunMaskAuditPendingWorkerWithOptions is RunMaskAuditPendingWorker with
// explicit tuning for tests and embedding callers.
func (r *Recorder) RunMaskAuditPendingWorkerWithOptions(ctx context.Context, logger *slog.Logger, opts MaskAuditPendingOptions) error {
	if r == nil || r.store == nil {
		return nil
	}
	if opts.Interval <= 0 {
		opts.Interval = MaskAuditPendingInterval
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = MaskAuditPendingBatchSize
	}
	if opts.MaxBatchesPerTick <= 0 {
		opts.MaxBatchesPerTick = maskAuditPendingMaxBatchesPerTick
	}
	if logger == nil {
		logger = slog.Default()
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		lastWarn     time.Time
		pauseUntil   time.Time
		errorStreak  int
		errorBackoff = func(streak int) time.Duration {
			delay := opts.Interval
			for i := 1; i < streak; i++ {
				delay *= 2
				if delay >= maskAuditPendingErrorBackoffMax {
					return maskAuditPendingErrorBackoffMax
				}
			}
			if delay > maskAuditPendingErrorBackoffMax {
				return maskAuditPendingErrorBackoffMax
			}
			return delay
		}
		warnFailure = func(err error, result store.MaskAuditPendingResult) {
			if time.Since(lastWarn) < maskAuditPendingLogInterval {
				return
			}
			lastWarn = time.Now()
			logger.Warn("Mask audit pending batch failed, will retry with backoff",
				"selected", result.Selected, "failed", result.Failed, "error", err)
		}
	)

	drain := func() {
		if !pauseUntil.IsZero() && time.Now().Before(pauseUntil) {
			return
		}
		for batch := 0; batch < opts.MaxBatchesPerTick; batch++ {
			if ctx.Err() != nil {
				return
			}
			result, err := r.ProcessMaskAuditPendingOnce(time.Now(), opts.BatchSize)
			if err != nil {
				errorStreak++
				pauseUntil = time.Now().Add(errorBackoff(errorStreak))
				warnFailure(err, result)
				return
			}
			errorStreak = 0
			pauseUntil = time.Time{}
			if result.Selected < opts.BatchSize {
				return
			}
		}
	}

	logger.Info("Mask audit pending worker started",
		"interval", opts.Interval.String(), "batch_size", opts.BatchSize)
	drain()
	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			drain()
		}
	}
}
