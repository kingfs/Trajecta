// Package retention owns the filesystem half of the manual retention command.
// For each batch the store computes the delete plan, this package applies the
// same output-directory containment and .http checks the manual request cleanup
// uses to unlink the batch's cassettes, and only then does the store delete the
// batch's database rows. A failure therefore leaves the rows selectable instead
// of orphaning a cassette that no row points at; a rerun finishes the sweep.
// Nothing here runs on a timer or from serve startup.
package retention

import (
	"context"
	"errors"
	"time"

	"github.com/kingfs/Trajecta/internal/cassettefiles"
	"github.com/kingfs/Trajecta/internal/store"
)

// Options bound one retention sweep.
type Options struct {
	Cutoff    time.Time
	DryRun    bool
	BatchSize int
}

// Report is the database report plus the filesystem outcome. The embedded
// store.RetentionReport keeps the dry-run/apply shape stable.
type Report struct {
	store.RetentionReport
	DeletedCassettes   int      `json:"deleted_cassettes,omitempty"`
	FreedCassetteBytes int64    `json:"freed_cassette_bytes,omitempty"`
	FailedRemovals     []string `json:"failed_removals,omitempty"`
	SkippedCassettes   []string `json:"skipped_cassettes,omitempty"`
}

// errCassetteRemovalFailed aborts one batch before its database rows are
// deleted. The sweep turns it into a partial Report with FailedRemovals, and
// the untouched rows make the batch selectable again on the next run.
var errCassetteRemovalFailed = errors.New("cassette removal failed")

// Sweep deletes expired recordings and their cassettes. A dry run only counts.
// Callers must stop serve before an applied sweep.
func Sweep(ctx context.Context, st *store.Store, outputDir string, opts Options) (Report, error) {
	report := Report{}
	if st == nil {
		return report, errors.New("store is not open")
	}
	if outputDir == "" {
		outputDir = st.OutputDir()
	}
	var removals cassettefiles.RemovalResult
	var beforeBatchDelete func(plan store.RequestCleanupPlan) error
	if !opts.DryRun {
		beforeBatchDelete = func(plan store.RequestCleanupPlan) error {
			// Unlink the batch's cassettes before deleting its index rows: a
			// crash or removal failure between the two steps leaves the rows in
			// logs, so the next sweep selects and finishes the batch instead of
			// losing the cassette path with the row. Missing files are a no-op.
			removed := cassettefiles.Remove(outputDir, plan.CassettePaths)
			removals.Deleted += removed.Deleted
			removals.FreedBytes += removed.FreedBytes
			removals.Failures = append(removals.Failures, removed.Failures...)
			removals.Skipped = append(removals.Skipped, removed.Skipped...)
			if len(removed.Failures) > 0 {
				return errCassetteRemovalFailed
			}
			return nil
		}
	}
	stored, err := st.ApplyRetention(ctx, store.RetentionOptions{
		Cutoff:            opts.Cutoff,
		DryRun:            opts.DryRun,
		BatchSize:         opts.BatchSize,
		BeforeBatchDelete: beforeBatchDelete,
	})
	report.RetentionReport = stored
	report.DeletedCassettes = removals.Deleted
	report.FreedCassetteBytes = removals.FreedBytes
	report.FailedRemovals = removals.Failures
	report.SkippedCassettes = removals.Skipped
	if err != nil {
		if errors.Is(err, errCassetteRemovalFailed) {
			// The affected batch was not deleted from the database; report the
			// completed batches plus the failed removals so the operator can fix
			// the filesystem and rerun the command.
			return report, nil
		}
		return report, err
	}
	return report, nil
}
