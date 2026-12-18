package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CassetteReconcileReport is the diff between the cassette vault and the
// index: files the index has never seen, index rows whose cassette is outside
// the scanned vault, and index rows whose cassette file no longer exists.
//
// Scanned counts every .http cassette under the trace output directory that
// matches the optional --since cutoff. Added counts the ones missing from the
// logs index. Missing counts index rows that point at an existing file
// outside the scanned vault (plus, when --since is set, files older than the
// cutoff). Orphan counts indexed rows whose file is gone; they are reported
// only and never deleted.
type CassetteReconcileReport struct {
	Scanned int  `json:"scanned"`
	Added   int  `json:"added"`
	Missing int  `json:"missing"`
	Orphan  int  `json:"orphan"`
	DryRun  bool `json:"dry_run"`
}

// ReconcileCassettes does the manual incremental pass: it never walks
// periodically, and a dry run only counts without touching the index. An
// applied run indexes new files through the same recovery path as Sync.
//
// A non-zero since limits the walk to cassettes modified at or after that
// instant. The vault comparison still reports index rows outside the scanned
// set, so an index row for an older cassette is counted as missing rather than
// silently ignored. Apply always calls Sync, which rechecks the freshness of
// every cassette it walks and skips files it has already indexed unchanged.
func (s *Store) ReconcileCassettes(since time.Time, dryRun bool) (CassetteReconcileReport, error) {
	report := CassetteReconcileReport{DryRun: dryRun}
	if s == nil || s.db == nil {
		return report, errors.New("store is not open")
	}

	onDisk := map[string]struct{}{}
	err := filepath.Walk(s.outputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			base := info.Name()
			if strings.HasPrefix(base, "session-steps-cache") || strings.HasPrefix(base, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(info.Name(), ".http") {
			return nil
		}
		if !since.IsZero() && info.ModTime().Before(since) {
			return nil
		}
		report.Scanned++
		onDisk[path] = struct{}{}
		return nil
	})
	if err != nil {
		return report, err
	}

	rows, err := s.db.Query(`SELECT path FROM logs`)
	if err != nil {
		return report, err
	}
	defer rows.Close()
	indexed := map[string]struct{}{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return report, err
		}
		indexed[path] = struct{}{}
		if _, ok := onDisk[path]; !ok {
			if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
				report.Orphan++
			} else {
				report.Missing++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return report, err
	}
	for path := range onDisk {
		if _, ok := indexed[path]; !ok {
			report.Added++
		}
	}
	if !dryRun {
		if err := s.Sync(); err != nil {
			return report, err
		}
	}
	return report, nil
}
