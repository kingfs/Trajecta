// Package cassettefiles holds the filesystem side of cassette maintenance.
//
// The application store deletes index rows and reports the cassette paths it
// no longer references; removing the files is deliberately separate so every
// caller applies the same containment rules. A path is only unlinked when it
// is a .http file below the configured trace output directory: a corrupt or
// hand-edited logs.path must not turn a cleanup run into an arbitrary delete.
package cassettefiles

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RemovalResult reports the filesystem half of one cleanup run.
type RemovalResult struct {
	Deleted    int
	FreedBytes int64
	// Failures carry "path: error" entries for files that should have been
	// removed but could not be.
	Failures []string
	// Skipped lists paths rejected by the .http/containment rules.
	Skipped []string
}

// Remove deletes the given cassette files. A missing file is not an error:
// the index can outlive a cassette moved away by hand. Paths outside outputDir
// and paths that are not .http files are skipped rather than deleted.
func Remove(outputDir string, paths []string) RemovalResult {
	result := RemovalResult{}
	if len(paths) == 0 {
		return result
	}
	root := filepath.Clean(outputDir)
	rootAbs, rootErr := filepath.Abs(root)
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		if !strings.EqualFold(filepath.Ext(path), ".http") {
			result.Skipped = append(result.Skipped, path)
			continue
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			result.Failures = append(result.Failures, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		if rootErr != nil || !PathWithin(rootAbs, abs) {
			result.Skipped = append(result.Skipped, path)
			continue
		}
		info, err := os.Stat(abs)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			result.Failures = append(result.Failures, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		size := info.Size()
		if err := os.Remove(abs); err != nil {
			result.Failures = append(result.Failures, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		result.Deleted++
		result.FreedBytes += size
	}
	return result
}

// PathWithin reports whether abs sits at or below root.
func PathWithin(root string, abs string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
