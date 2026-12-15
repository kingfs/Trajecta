//go:build linux || android || darwin || ios || freebsd || dragonfly || aix

package recorder

import (
	"fmt"
	"syscall"
)

// freeBytes reports the space available to unprivileged writes on the
// filesystem holding dir.
func freeBytes(dir string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, fmt.Errorf("statfs %s: %w", dir, err)
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}
