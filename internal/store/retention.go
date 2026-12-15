package store

import (
	"context"
	"errors"
	"os"
	"time"
)

// RetentionOptions bound one retention sweep. Cutoff is exclusive: a recording
// older than it is eligible.
type RetentionOptions struct {
	Cutoff time.Time
	// DryRun reports what would be deleted without touching rows or files.
	DryRun bool
	// BatchSize bounds one cleanup transaction; zero means 200.
	BatchSize int
}

// RetentionTrace is one expired recording the sweep will remove.
type RetentionTrace struct {
	TraceID string
	Path    string
	Bytes   int64
}

// RetentionReport is the result of a dry run or an applied sweep.
type RetentionReport struct {
	Cutoff         time.Time      `json:"cutoff"`
	DryRun         bool           `json:"dry_run"`
	Traces         int            `json:"traces"`
	Cassettes      int            `json:"cassettes"`
	Bytes          int64          `json:"bytes"`
	DeletedLogs    int            `json:"deleted_logs,omitempty"`
	DeletedDerived map[string]int `json:"deleted_derived,omitempty"`
	FailedRemovals []string       `json:"failed_removals,omitempty"`
}

// RetentionCandidates lists recordings older than cutoff, with the cassette
// size when the file is still on disk.
func (s *Store) RetentionCandidates(ctx context.Context, cutoff time.Time, limit int) ([]RetentionTrace, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store is not open")
	}
	if cutoff.IsZero() {
		return nil, errors.New("retention cutoff is required")
	}
	query := `SELECT trace_id, path FROM logs WHERE recorded_at < ? ORDER BY recorded_at ASC`
	args := []any{cutoff.UTC()}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RetentionTrace, 0, 128)
	for rows.Next() {
		var item RetentionTrace
		if err := rows.Scan(&item.TraceID, &item.Path); err != nil {
			return nil, err
		}
		if info, statErr := os.Stat(item.Path); statErr == nil {
			item.Bytes = info.Size()
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ApplyRetention deletes the expired recordings: rows first (through the same
// cascade the manual cleanup uses, so every derived table is covered), then the
// cassette files. A dry run only counts.
func (s *Store) ApplyRetention(ctx context.Context, options RetentionOptions) (RetentionReport, error) {
	report := RetentionReport{Cutoff: options.Cutoff, DryRun: options.DryRun, DeletedDerived: map[string]int{}}
	batchSize := options.BatchSize
	if batchSize <= 0 {
		batchSize = 200
	}
	if options.DryRun {
		candidates, err := s.RetentionCandidates(ctx, options.Cutoff, 0)
		if err != nil {
			return report, err
		}
		for _, candidate := range candidates {
			report.Traces++
			report.Bytes += candidate.Bytes
			if candidate.Path != "" {
				report.Cassettes++
			}
		}
		return report, nil
	}
	for {
		candidates, err := s.RetentionCandidates(ctx, options.Cutoff, batchSize)
		if err != nil {
			return report, err
		}
		if len(candidates) == 0 {
			break
		}
		ids := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.TraceID)
			report.Traces++
			report.Bytes += candidate.Bytes
			if candidate.Path != "" {
				report.Cassettes++
			}
		}
		applied, err := s.ApplyRequestCleanup(RequestCleanupFilter{TraceIDs: ids}, RequestCleanupApplyOptions{})
		if err != nil {
			return report, err
		}
		report.DeletedLogs += applied.DeletedLogs
		for table, deleted := range applied.DeletedDerived {
			report.DeletedDerived[table] += deleted
		}
		for _, candidate := range candidates {
			if candidate.Path == "" {
				continue
			}
			if err := os.Remove(candidate.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				report.FailedRemovals = append(report.FailedRemovals, candidate.Path)
			}
		}
	}
	return report, nil
}
