//go:build !unix

package recorder

// freeBytes is unavailable on this platform; the disk guard stays off rather
// than blocking every recording.
func freeBytes(string) (int64, error) { return 0, nil }
