//go:build !linux && !android && !darwin && !ios && !freebsd && !dragonfly && !aix && !openbsd && !windows

package recorder

// isNoSpaceError is unavailable on this platform, matching freeBytes: capacity
// classification needs platform errno values that this build does not have.
func isNoSpaceError(error) bool {
	return false
}
