//go:build linux || android || darwin || ios || freebsd || dragonfly || aix

package recorder

import (
	"errors"
	"syscall"
)

// isNoSpaceError reports whether err means the filesystem cannot accept more
// bytes: out of space (ENOSPC) or over the user/group quota (EDQUOT). Both are
// classified as capacity events so a full disk never looks like a generic
// recording bug.
func isNoSpaceError(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
