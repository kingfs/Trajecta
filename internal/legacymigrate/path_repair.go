package legacymigrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kingfs/Trajecta/internal/cassettepath"
)

// PathRepairOptions configures the one-time ':' -> '_' cassette path repair.
type PathRepairOptions struct {
	// Root is the cassette vault root on this filesystem.
	Root string
	// DBPrefix is the prefix under which the database stores cassette paths.
	// Empty means "the same path as Root".
	DBPrefix string
	// PostgresDSN is the trace index database. Empty disables database access.
	PostgresDSN string
	// RequireDatabase refuses an apply run without a database, because moving
	// files without repointing the index leaves every detail view broken.
	RequireDatabase bool
	// DryRun reports what would happen and touches nothing.
	DryRun bool
	// Workers is the number of files scanned and moved concurrently.
	Workers int
	// Progress receives throttled progress observations.
	Progress ProgressFunc
	// Limit caps how many moves are applied; the rest is reported as remaining.
	Limit int
	// Sample caps how many applied moves are kept in the report.
	Sample int
}

// CassettePathRepairReport describes a one-time colon path repair. Apply holds
// the move/index report produced by the shared layout apply machinery.
type CassettePathRepairReport struct {
	Root                       string             `json:"root"`
	DBPrefix                   string             `json:"db_prefix"`
	DryRun                     bool               `json:"dry_run"`
	Database                   bool               `json:"database"`
	FilesScanned               int64              `json:"files_scanned"`
	DatabasePathsWithColon     int64              `json:"database_paths_with_colon"`
	DatabasePathsUnderPrefix   int64              `json:"database_paths_under_prefix,omitempty"`
	DatabasePathsOutsidePrefix int64              `json:"database_paths_outside_prefix,omitempty"`
	MovesPlanned               int64              `json:"moves_planned"`
	Apply                      *LayoutApplyReport `json:"apply,omitempty"`
	EmptyDirsRemoved           int64              `json:"empty_dirs_removed,omitempty"`
	DurationMS                 int64              `json:"duration_ms"`
}

// Failed reports whether any planned move needs human attention.
func (r *CassettePathRepairReport) Failed() bool {
	return r != nil && r.Apply != nil && r.Apply.Failed()
}

// RepairCassettePaths is the one-time repair for cassettes recorded before
// path segments stopped carrying colons. It scans both the vault (so files the
// server has not indexed yet are included) and the trace index (so a crash
// between a file rename and its index commit is repaired on a rerun), then
// applies the same per-move file+index transaction as layout apply.
func RepairCassettePaths(ctx context.Context, opts PathRepairOptions) (*CassettePathRepairReport, error) {
	root, err := resolveLayoutRoot(opts.Root)
	if err != nil {
		return nil, err
	}
	dsn := strings.TrimSpace(opts.PostgresDSN)
	if !opts.DryRun && opts.RequireDatabase && dsn == "" {
		return nil, errors.New("no Postgres DSN resolved; moving cassettes without repointing the trace index would break every detail view - pass --no-db to move files without updating the index")
	}
	dbPrefix := strings.TrimRight(filepath.ToSlash(strings.TrimSpace(opts.DBPrefix)), "/")
	if dbPrefix == "" {
		dbPrefix = strings.TrimRight(filepath.ToSlash(root), "/")
	}
	started := time.Now()
	report := &CassettePathRepairReport{
		Root:     root,
		DBPrefix: dbPrefix,
		DryRun:   opts.DryRun,
		Database: dsn != "",
	}

	moves := map[string]LayoutMove{}
	var mu sync.Mutex
	var scanned atomic.Int64
	if err := walkCassettes(ctx, root, func(path string) {
		scanned.Add(1)
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return
		}
		rel = filepath.ToSlash(rel)
		target, changed := cassettepath.SanitizeRelativePath(rel)
		if !changed {
			return
		}
		mu.Lock()
		moves[rel] = LayoutMove{From: rel, To: target}
		mu.Unlock()
	}, normalizeWorkers(opts.Workers)); err != nil {
		return nil, fmt.Errorf("scan cassette vault: %w", err)
	}
	report.FilesScanned = scanned.Load()

	if dsn != "" {
		index, err := openCassettePathIndex(ctx, dsn)
		if err != nil {
			return nil, err
		}
		storedPaths, listErr := index.ListPaths(ctx)
		closeErr := index.Close()
		if listErr != nil {
			return nil, listErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		for _, stored := range storedPaths {
			report.DatabasePathsWithColon++
			rel, ok := relativeCassetteDBPath(dbPrefix, stored)
			if !ok {
				report.DatabasePathsOutsidePrefix++
				continue
			}
			report.DatabasePathsUnderPrefix++
			target, changed := cassettepath.SanitizeRelativePath(rel)
			if !changed {
				continue
			}
			mu.Lock()
			if _, exists := moves[rel]; !exists {
				moves[rel] = LayoutMove{From: rel, To: target}
			}
			mu.Unlock()
		}
		// A wrong --db-prefix would move files and leave every index row pointing
		// at the old name. Refuse before touching anything when the index has
		// colon paths and none of them belongs to the configured prefix.
		if report.DatabasePathsWithColon > 0 && report.DatabasePathsUnderPrefix == 0 && len(moves) > 0 {
			return nil, fmt.Errorf("the trace index has %d cassette paths containing ':' but none is under database prefix %q; pass --db-prefix for the prefix the server stores (or --no-db to move files only)", report.DatabasePathsWithColon, dbPrefix)
		}
	}

	plan := make([]LayoutMove, 0, len(moves))
	for _, move := range moves {
		plan = append(plan, move)
	}
	sort.Slice(plan, func(i, j int) bool { return plan[i].From < plan[j].From })
	report.MovesPlanned = int64(len(plan))

	apply, err := ApplyCassetteLayout(ctx, ApplyOptions{
		Root:            root,
		DBPrefix:        dbPrefix,
		PostgresDSN:     dsn,
		RequireDatabase: opts.RequireDatabase,
		Moves:           plan,
		Workers:         opts.Workers,
		Progress:        opts.Progress,
		DryRun:          opts.DryRun,
		VerifyModel:     false,
		Limit:           opts.Limit,
		Sample:          opts.Sample,
	})
	if err != nil {
		return nil, err
	}
	report.Apply = apply
	if !opts.DryRun {
		report.EmptyDirsRemoved = pruneEmptyColonDirs(root)
	}
	report.DurationMS = time.Since(started).Milliseconds()
	return report, nil
}

// pruneEmptyColonDirs removes directories that became empty after their last
// cassette moved away. Only directories whose relative path still contains a
// colon are considered; a directory with any remaining file is left alone.
func pruneEmptyColonDirs(root string) int64 {
	var candidates []string
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() || path == root {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr == nil && strings.ContainsRune(filepath.ToSlash(rel), ':') {
			candidates = append(candidates, path)
		}
		return nil
	})
	// Deepest first: an old site directory can only be removed after its
	// children are gone.
	sort.Slice(candidates, func(i, j int) bool { return len(candidates[i]) > len(candidates[j]) })
	var removed int64
	for _, dir := range candidates {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			continue
		}
		if err := os.Remove(dir); err == nil {
			removed++
		}
	}
	return removed
}

// relativeCassetteDBPath turns a path stored by the index into a path relative
// to the configured database prefix. A path outside that prefix cannot be
// mapped to this vault and is reported rather than guessed.
func relativeCassetteDBPath(prefix, stored string) (string, bool) {
	prefix = strings.TrimRight(filepath.ToSlash(strings.TrimSpace(prefix)), "/")
	stored = strings.TrimSpace(filepath.ToSlash(stored))
	var rel string
	if prefix == "" {
		rel = strings.TrimLeft(stored, "/")
	} else {
		if stored == prefix || !strings.HasPrefix(stored, prefix+"/") {
			return "", false
		}
		rel = strings.TrimPrefix(stored, prefix+"/")
	}
	cleaned, err := cleanLayoutRelativePath(rel)
	if err != nil {
		return "", false
	}
	return cleaned, true
}
