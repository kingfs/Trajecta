// Package retention owns the filesystem half of the manual retention command.
// The store deletes the database rows and reports the cassette paths it removed
// from the index; this package applies the same output-directory containment
// and .http checks the manual request cleanup uses before unlinking those
// files. Nothing here runs on a timer or from serve startup.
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
	stored, err := st.ApplyRetention(ctx, store.RetentionOptions{
		Cutoff:    opts.Cutoff,
		DryRun:    opts.DryRun,
		BatchSize: opts.BatchSize,
	})
	if err != nil {
		return report, err
	}
	report.RetentionReport = stored
	if opts.DryRun {
		return report, nil
	}
	removed := cassettefiles.Remove(outputDir, stored.CassettePaths)
	report.DeletedCassettes = removed.Deleted
	report.FreedCassetteBytes = removed.FreedBytes
	report.FailedRemovals = removed.Failures
	report.SkippedCassettes = removed.Skipped
	return report, nil
}
