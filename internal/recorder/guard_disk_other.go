//go:build !linux && !android && !darwin && !ios && !freebsd && !dragonfly && !aix && !openbsd

package recorder

import "errors"

// freeBytes is unavailable on this platform. Return an error instead of a zero
// value: a configured trace.min_free_bytes must fail closed with
// free_space_unknown, not report an empty disk.
func freeBytes(string) (int64, error) {
	return 0, errors.New("free-space check is not supported on this platform")
}
