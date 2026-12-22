//go:build windows

package recorder

import (
	"errors"
	"syscall"
)

// Windows reports a full disk with ERROR_DISK_FULL or ERROR_HANDLE_DISK_FULL
// rather than the Unix ENOSPC errno, so all four are checked.
const (
	windowsErrorHandleDiskFull syscall.Errno = 39
	windowsErrorDiskFull       syscall.Errno = 112
)

func isNoSpaceError(err error) bool {
	return errors.Is(err, syscall.ENOSPC) ||
		errors.Is(err, syscall.EDQUOT) ||
		errors.Is(err, windowsErrorHandleDiskFull) ||
		errors.Is(err, windowsErrorDiskFull)
}
