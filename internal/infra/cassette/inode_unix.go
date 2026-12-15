//go:build unix

package cassette

import (
	"os"
	"syscall"
)

// inodeOf is part of the cache key: a rewrite can keep the same size and mtime
// resolution, but never the same inode, so a replaced recording invalidates the
// cached bytes.
func inodeOf(info os.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(stat.Ino)
	}
	return 0
}
