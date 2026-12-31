package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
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
	// BeforeBatchDelete, when set, runs after a batch's delete plan is computed
	// and before that batch's database rows are deleted. It is the retention
	// sweep's hook for unlinking the batch's cassettes first: returning an error
	// stops the sweep without deleting the batch, so its rows remain selectable
	// for a rerun. It is not called for a dry run.
	BeforeBatchDelete func(plan RequestCleanupPlan) error
}

// RetentionTrace is one expired recording the sweep will remove.
type RetentionTrace struct {
	TraceID string
	Path    string
	Bytes   int64
}

// RetentionReport is the database half of a retention sweep. The store never
// unlinks cassettes: CassettePaths is the delete set for the caller, which
// applies its own output-directory containment and .http checks before deleting.
type RetentionReport struct {
	Cutoff                   time.Time      `json:"cutoff"`
	DryRun                   bool           `json:"dry_run"`
	Traces                   int            `json:"traces"`
	Cassettes                int            `json:"cassettes"`
	MissingCassettes         int            `json:"missing_cassettes,omitempty"`
	Bytes                    int64          `json:"bytes"`
	DeletedLogs              int            `json:"deleted_logs,omitempty"`
	DeletedDerived           map[string]int `json:"deleted_derived,omitempty"`
	DeletedUpstreamExchanges int            `json:"deleted_upstream_exchanges,omitempty"`
	DeletedAnalysisJobs      int            `json:"deleted_analysis_jobs,omitempty"`
	RebuiltSessions          int            `json:"rebuilt_sessions,omitempty"`
	RemovedSessionSummaries  int            `json:"removed_session_summaries,omitempty"`
	PrunedResources          int            `json:"pruned_resources,omitempty"`

	// CassettePaths is the machine-readable delete set, not serialized: the
	// manual CLI sweep reports its own counts after removing it.
	CassettePaths []string `json:"-"`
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
	// recorded_at is stored as a timeLayout string on SQLite, so bind the same
	// layout. A raw time.Time binds as a different text shape there and a
	// lexicographic comparison then misses recordings earlier on the cutoff day.
	query := `SELECT trace_id, path FROM logs WHERE trace_id <> '' AND recorded_at < ? ORDER BY recorded_at ASC, trace_id ASC`
	args := []any{cutoff.UTC().Format(timeLayout)}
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
		if item.Path != "" {
			if info, statErr := os.Stat(item.Path); statErr == nil && !info.IsDir() {
				item.Bytes = info.Size()
			}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ApplyRetention deletes the expired rows through the same cascade the manual
// request cleanup uses, so every derived table is covered. The resulting
// recording ids and cassette paths are returned to the caller, which performs
// the filesystem step under its own containment rules.
//
// DryRun plans the same delete set without writing: each batch goes through
// PlanRequestCleanup so child model exchanges and their cassettes are included
// exactly as they would be in an applied run.
func (s *Store) ApplyRetention(ctx context.Context, options RetentionOptions) (RetentionReport, error) {
	report := RetentionReport{Cutoff: options.Cutoff, DryRun: options.DryRun, DeletedDerived: map[string]int{}}
	if s == nil || s.db == nil {
		return report, errors.New("store is not open")
	}
	if options.Cutoff.IsZero() {
		return report, errors.New("retention cutoff is required")
	}
	batchSize := options.BatchSize
	if batchSize <= 0 {
		batchSize = 200
	}

	traceSet := map[string]struct{}{}
	pathSet := map[string]struct{}{}
	addPlan := func(plan RequestCleanupPlan, stats map[string]cassetteFileStat) {
		for _, id := range plan.TraceIDs {
			if id != "" {
				traceSet[id] = struct{}{}
			}
		}
		for _, path := range plan.CassettePaths {
			if path == "" {
				continue
			}
			if _, ok := pathSet[path]; ok {
				continue
			}
			pathSet[path] = struct{}{}
			stat := stats[path]
			report.Cassettes++
			report.Bytes += stat.bytes
			if stat.missing {
				report.MissingCassettes++
			}
		}
	}

	if options.DryRun {
		candidates, err := s.RetentionCandidates(ctx, options.Cutoff, 0)
		if err != nil {
			return report, err
		}
		ids := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.TraceID)
		}
		for _, chunk := range chunkStrings(dedupeNonEmptyStrings(ids), batchSize) {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			plan, err := s.PlanRequestCleanup(RequestCleanupFilter{TraceIDs: chunk})
			if err != nil {
				return report, err
			}
			addPlan(plan, statRetentionCassettes(plan.CassettePaths))
		}
		finishRetentionReport(&report, traceSet, pathSet)
		return report, nil
	}

	for {
		if err := ctx.Err(); err != nil {
			finishRetentionReport(&report, traceSet, pathSet)
			return report, err
		}
		candidates, err := s.RetentionCandidates(ctx, options.Cutoff, batchSize)
		if err != nil {
			finishRetentionReport(&report, traceSet, pathSet)
			return report, err
		}
		if len(candidates) == 0 {
			break
		}
		ids := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.TraceID)
		}
		ids = dedupeNonEmptyStrings(ids)
		if len(ids) == 0 {
			break
		}
		plan, err := s.PlanRequestCleanup(RequestCleanupFilter{TraceIDs: ids})
		if err != nil {
			finishRetentionReport(&report, traceSet, pathSet)
			return report, err
		}
		// Defensive: the candidate query excludes empty trace ids and every
		// candidate still exists, so a batch that removes nothing means the
		// selection and the write disagreed. Stop instead of re-selecting it
		// forever.
		if plan.TotalLogRows == 0 {
			finishRetentionReport(&report, traceSet, pathSet)
			return report, fmt.Errorf("retention selected %d expired trace(s) but removed none", len(ids))
		}
		// Measure the cassette set while it still exists: the caller's hook
		// removes the files before the batch's rows are deleted.
		stats := statRetentionCassettes(plan.CassettePaths)
		if options.BeforeBatchDelete != nil {
			if err := options.BeforeBatchDelete(plan); err != nil {
				finishRetentionReport(&report, traceSet, pathSet)
				return report, err
			}
		}
		applied, err := s.applyRequestCleanupPlan(plan, RequestCleanupApplyOptions{})
		if err != nil {
			finishRetentionReport(&report, traceSet, pathSet)
			return report, err
		}
		addPlan(applied.Plan, stats)
		report.DeletedLogs += applied.DeletedLogs
		report.DeletedUpstreamExchanges += applied.DeletedUpstreamExchanges
		report.DeletedAnalysisJobs += applied.DeletedAnalysisJobs
		report.RebuiltSessions += applied.RebuiltSessions
		report.RemovedSessionSummaries += applied.RemovedSessionSummaries
		report.PrunedResources += applied.PrunedResources
		for table, deleted := range applied.DeletedDerived {
			report.DeletedDerived[table] += deleted
		}
	}
	finishRetentionReport(&report, traceSet, pathSet)
	return report, nil
}

type cassetteFileStat struct {
	bytes   int64
	missing bool
}

// statRetentionCassettes records the cassette sizes while the files still
// exist. The retention sweep unlinks a batch's files before deleting its rows,
// so statting the paths at report time would count already-removed files as
// missing.
func statRetentionCassettes(paths []string) map[string]cassetteFileStat {
	stats := make(map[string]cassetteFileStat, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			stats[path] = cassetteFileStat{missing: true}
			continue
		}
		stats[path] = cassetteFileStat{bytes: info.Size()}
	}
	return stats
}

func finishRetentionReport(report *RetentionReport, traceSet map[string]struct{}, pathSet map[string]struct{}) {
	paths := make([]string, 0, len(pathSet))
	for path := range pathSet {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	report.Traces = len(traceSet)
	report.CassettePaths = paths
}
