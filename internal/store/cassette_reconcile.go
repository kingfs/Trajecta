package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CassetteReconcileReport is the three-way diff between the cassette vault and
// the index: files the index has never seen, index rows whose file is gone, and
// (as Missing) an index row that points outside the vault.
type CassetteReconcileReport struct {
	Scanned int  `json:"scanned"`
	Added   int  `json:"added"`
	Missing int  `json:"missing"`
	Orphan  int  `json:"orphan"`
	DryRun  bool `json:"dry_run"`
}

// ReconcileCassettes does the manual incremental pass Task 3.42 asks for: it
// never walks periodically, and a dry run only counts. An applied run indexes
// the new files through the same recovery path as Sync.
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
