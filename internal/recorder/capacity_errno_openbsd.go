//go:build openbsd

package recorder

import (
	"errors"
	"syscall"
)

// isNoSpaceError reports whether err means the filesystem cannot accept more
// bytes: out of space (ENOSPC) or over the user/group quota (EDQUOT).
func isNoSpaceError(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
