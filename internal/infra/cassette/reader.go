// Package cassette is the single read entry point for recorded `.http` files.
//
// Every detail, audit, timeline and export path used to call os.ReadFile, so a
// single large cassette was read whole, several times per request, with no
// bound. The reader keeps the two shapes callers actually need: bounded bytes
// (metadata views and parse-on-demand) and a stream (raw download). Reader adds
// an LRU cache of finalized recordings, request-scoped singleflight and
// inode-aware invalidation on top of the package-level helpers.
package cassette

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// DefaultMaxBytes bounds a bounded read; 16 MiB is far above a real exchange
// and well below what would threaten the process.
const DefaultMaxBytes int64 = 16 << 20

// ErrTooLarge reports that the file is larger than the caller's budget. The
// caller is expected to return a summary plus a download link instead of the
// bytes.
var ErrTooLarge = errors.New("cassette exceeds the read limit")

// ReadMeta reads only the prelude. It never loads the exchange body.
func ReadMeta(path string) (*recordfile.ParsedPrelude, error) {
	parsed, err := recordfile.ReadPreludeFile(path)
	if err != nil {
		return nil, fmt.Errorf("read cassette prelude %s: %w", path, err)
	}
	return parsed, nil
}

// ReadBounded returns the whole file up to maxBytes. Over the limit it returns
// ErrTooLarge without returning a partial body.
func ReadBounded(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open cassette %s: %w", path, err)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read cassette %s: %w", path, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrTooLarge, path, maxBytes)
	}
	return data, nil
}

// Stream opens the file for a raw download; the caller closes it.
func Stream(path string) (io.ReadCloser, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open cassette %s: %w", path, err)
	}
	return file, nil
}

// EnsureWithinRoot rejects a path that escapes root after cleaning (for
// example a stored `../../etc/passwd`). The database stores absolute paths, so
// this is a guard against a corrupted or imported row, not path resolution.
func EnsureWithinRoot(root, path string) error {
	root = filepath.Clean(strings.TrimSpace(root))
	path = filepath.Clean(strings.TrimSpace(path))
	if root == "" || path == "" {
		return errors.New("cassette: root and path are required")
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return fmt.Errorf("cassette: resolve %s under %s: %w", path, root, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("cassette: %s escapes the output directory %s", path, root)
	}
	return nil
}
