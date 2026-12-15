//go:build openbsd

package recorder

import (
	"fmt"
	"syscall"
)

// freeBytes reports the space available to unprivileged writes on the
// filesystem holding dir. OpenBSD's statfs fields carry an F_ prefix.
func freeBytes(dir string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, fmt.Errorf("statfs %s: %w", dir, err)
	}
	return stat.F_bavail * int64(stat.F_bsize), nil
}
