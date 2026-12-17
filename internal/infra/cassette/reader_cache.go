package cassette

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// Reader is the cached read path over one output directory. The package-level
// ReadBounded/Stream stay for one-off callers; long-lived readers use this type
// so repeated reads of the same recording within one HTTP request share a disk
// read, and a finalized recording is served from the bounded LRU. A raw
// download deliberately bypasses both the cache and the request scope and
// streams the file from disk.
//
// Only finalized recordings are cached. A recording is written record-first and
// gets its prelude during finalize, so a file that does not start with a known
// prelude is still in progress and must not be cached: caching it would pin the
// truncated window forever (the cache key would not change on rewrite).
type Reader struct {
	root     string
	maxBytes int64
	quota    int64

	mu    sync.Mutex
	cache map[string]*cacheEntry
	order *list.List // front = most recently used; holds cached (ready) entries only
	bytes int64

	stats Stats
}

// ReaderOptions configures a Reader.
type ReaderOptions struct {
	// Root rejects paths that escape the recording tree. Empty disables the
	// check (tests with arbitrary temp paths).
	Root string
	// MaxBytes bounds one read (DefaultMaxBytes when zero).
	MaxBytes int64
	// CacheQuota bounds the cached bytes (64 MiB when zero).
	CacheQuota int64
}

// Stats reports cache behaviour.
type Stats struct {
	Hits   int64 `json:"hits"`
	Misses int64 `json:"misses"`
	Reads  int64 `json:"reads"`
	Bytes  int64 `json:"bytes"`
}

type cacheEntry struct {
	key   string
	data  []byte
	ready chan struct{}
	err   error
	// elem is set while the entry is in the LRU. Entries that are still loading
	// are in cache (so concurrent readers can share the read) but not in order,
	// because they do not hold cached bytes yet and must not be evicted.
	elem *list.Element
}

var (
	sharedMu     sync.RWMutex
	sharedReader = NewReader(ReaderOptions{})
)

// Configure installs the process-wide reader for one output directory. The
// Monitor calls it once at startup. The configured root is enforced for every
// path passed to Shared(). Tests that never configure a reader use the default
// reader, which has no root check.
func Configure(root string) {
	reader := NewReader(ReaderOptions{Root: root})
	sharedMu.Lock()
	sharedReader = reader
	sharedMu.Unlock()
}

// Shared returns the process-wide reader.
func Shared() *Reader {
	sharedMu.RLock()
	reader := sharedReader
	sharedMu.RUnlock()
	return reader
}

// NewReader builds a reader. A nil error is impossible today, but the
// constructor shape keeps callers from forgetting the root check.
func NewReader(options ReaderOptions) *Reader {
	quota := options.CacheQuota
	if quota <= 0 {
		quota = 64 << 20
	}
	maxBytes := options.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	root := options.Root
	if root != "" {
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
	}
	return &Reader{
		root:     root,
		maxBytes: maxBytes,
		quota:    quota,
		cache:    make(map[string]*cacheEntry),
		order:    list.New(),
	}
}

// Stats returns a snapshot.
func (r *Reader) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := r.stats
	stats.Bytes = r.bytes
	return stats
}

// ReadBounded returns the file, from the request scope, the LRU, or disk. The
// returned slice may be shared with the cache and other readers of the same
// request; callers must not modify it.
func (r *Reader) ReadBounded(ctx context.Context, path string) ([]byte, error) {
	if err := r.checkPath(path); err != nil {
		return nil, err
	}
	if scope := requestScopeFrom(ctx); scope != nil {
		return scope.read(ctx, path, func() ([]byte, error) { return r.read(path) })
	}
	return r.read(path)
}

// ReadBoundedLimit applies a caller-specific budget on top of the cached read.
// The file size is checked before the read, so a file larger than the budget is
// rejected with ErrTooLarge without loading the body or placing it in the
// cache. A caller budget larger than Reader.MaxBytes is still capped by it.
func (r *Reader) ReadBoundedLimit(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	if err := r.checkPath(path); err != nil {
		return nil, err
	}
	limit := r.maxBytes
	if limit <= 0 {
		limit = DefaultMaxBytes
	}
	if maxBytes > 0 && maxBytes < limit {
		limit = maxBytes
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat cassette %s: %w", path, err)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrTooLarge, path, limit)
	}

	data, err := r.ReadBounded(ctx, path)
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrTooLarge, path, maxBytes)
	}
	return data, nil
}

// DefaultMaxMetaBytes bounds the raw prelude returned by Reader.ReadMeta. It
// matches recordfile.MaxPreludeBytes so a cassette the format parser accepts is
// not rejected by the reader on a different, smaller bound.
const DefaultMaxMetaBytes int64 = recordfile.MaxPreludeBytes

const legacyV2MetaPrefix = `{"version":"LLM_PROXY_V2"`

// ReadMeta reads only the prelude; the meta line is small and always fresh.
// It stops at the blank line that terminates a V3 prelude and never loads the
// exchange body. A legacy V2 prelude is a fixed 2 KiB JSON header block and
// returns that block. A V3 prelude that does not terminate within
// DefaultMaxMetaBytes fails with ErrTooLarge instead of returning a truncated
// window; a file that ends inside its prelude fails with
// recordfile.ErrUnusablePrelude.
func (r *Reader) ReadMeta(path string) ([]byte, error) {
	if err := r.checkPath(path); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open cassette %s: %w", path, err)
	}
	defer file.Close()

	data, err := readMetaBytes(file)
	if err != nil {
		return nil, fmt.Errorf("read cassette prelude %s: %w", path, err)
	}
	return data, nil
}

func readMetaBytes(source io.Reader) ([]byte, error) {
	// Read in bounded chunks so a corrupt file with no terminator never grows
	// the buffer past the limit.
	const chunkSize = 32 << 10
	meta := make([]byte, 0, chunkSize)
	buffer := make([]byte, chunkSize)
	searchFrom := 0
	kind := preludeUnknown
	for {
		n, readErr := source.Read(buffer)
		if n > 0 {
			meta = append(meta, buffer[:n]...)
			if kind == preludeUnknown {
				kind = classifyPreludeHead(meta)
				if kind == preludeV3 {
					searchFrom = 0
				}
			}
			switch kind {
			case preludeInvalid:
				return nil, fmt.Errorf("%w: prelude does not start with a cassette magic", recordfile.ErrUnusablePrelude)
			case preludeLegacyV2:
				// A legacy V2 prelude is a fixed header block, not a blank-line
				// terminated one; check it before scanning for a terminator that
				// could only live in the exchange body.
				if len(meta) >= recordfile.LegacyHeaderLen {
					return meta[:recordfile.LegacyHeaderLen], nil
				}
			case preludeV3:
				if index := bytes.Index(meta[searchFrom:], []byte("\n\n")); index >= 0 {
					end := searchFrom + index + 1
					if int64(end) > DefaultMaxMetaBytes {
						return nil, fmt.Errorf("%w: prelude exceeds %d bytes", ErrTooLarge, DefaultMaxMetaBytes)
					}
					return meta[:end], nil
				}
				// Keep one trailing byte so a terminator split across chunks is found.
				searchFrom = len(meta) - 1
				if int64(len(meta)) > DefaultMaxMetaBytes {
					return nil, fmt.Errorf("%w: prelude exceeds %d bytes without a terminator", ErrTooLarge, DefaultMaxMetaBytes)
				}
			case preludeUnknown:
				// Still inside the magic prefix; keep the boundary byte for a
				// prefix split across reads.
				searchFrom = len(meta) - 1
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if kind == preludeLegacyV2 {
					return nil, fmt.Errorf("prelude ends before its %d-byte header block", recordfile.LegacyHeaderLen)
				}
				return nil, fmt.Errorf("%w: prelude has no terminating blank line", recordfile.ErrUnusablePrelude)
			}
			return nil, readErr
		}
	}
}

type preludeKind uint8

const (
	preludeUnknown preludeKind = iota
	preludeV3
	preludeLegacyV2
	preludeInvalid
)

// classifyPreludeHead tells the three cassette prelude layouts apart from the
// leading bytes. preludeUnknown means the bytes read so far are a prefix of a
// known magic and the caller needs more data.
func classifyPreludeHead(data []byte) preludeKind {
	v3Current := []byte(recordfile.FileMagic + "\n")
	v3Legacy := []byte(recordfile.LegacyFileMagic + "\n")
	legacy := []byte(legacyV2MetaPrefix)
	switch {
	case bytes.HasPrefix(data, v3Current), bytes.HasPrefix(data, v3Legacy):
		return preludeV3
	case bytes.HasPrefix(data, legacy):
		return preludeLegacyV2
	}
	for _, prefix := range [][]byte{v3Current, v3Legacy, legacy} {
		if len(data) < len(prefix) && bytes.HasPrefix(prefix, data) {
			return preludeUnknown
		}
	}
	return preludeInvalid
}

// Stream opens the file for a raw download, bypassing the cache.
func (r *Reader) Stream(path string) (io.ReadCloser, error) {
	if err := r.checkPath(path); err != nil {
		return nil, err
	}
	return os.Open(path)
}

func (r *Reader) read(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat cassette %s: %w", path, err)
	}
	key := cacheKeyFor(path, info)
	r.mu.Lock()
	if entry, ok := r.cache[key]; ok {
		r.mu.Unlock()
		<-entry.ready
		if entry.err == nil {
			r.mu.Lock()
			if r.cache[key] == entry && entry.elem != nil {
				r.order.MoveToFront(entry.elem)
				r.stats.Hits++
			}
			r.mu.Unlock()
		}
		return entry.data, entry.err
	}
	entry := &cacheEntry{key: key, ready: make(chan struct{})}
	r.cache[key] = entry
	r.stats.Misses++
	r.stats.Reads++
	r.mu.Unlock()

	data, readErr := ReadBounded(path, r.maxBytes)
	entry.data = data
	entry.err = readErr

	r.mu.Lock()
	if readErr != nil || !isFinalized(data) {
		// A recording still in progress must not enter the LRU.
		r.removeLocked(entry)
		r.mu.Unlock()
		close(entry.ready)
		return data, readErr
	}
	entry.elem = r.order.PushFront(entry)
	r.bytes += int64(len(data))
	r.evictLocked()
	r.mu.Unlock()
	close(entry.ready)
	return data, readErr
}

func (r *Reader) evictLocked() {
	for r.bytes > r.quota {
		element := r.order.Back()
		if element == nil {
			return
		}
		r.removeLocked(element.Value.(*cacheEntry))
	}
}

func (r *Reader) removeLocked(entry *cacheEntry) {
	if r.cache[entry.key] == entry {
		delete(r.cache, entry.key)
	}
	if entry.elem != nil {
		r.order.Remove(entry.elem)
		entry.elem = nil
		r.bytes -= int64(len(entry.data))
	}
}

func (r *Reader) checkPath(path string) error {
	if r.root == "" {
		return nil
	}
	return EnsureWithinRoot(r.root, path)
}

func cacheKeyFor(path string, info os.FileInfo) string {
	// The path is part of the key because on platforms without a usable inode
	// (and for distinct hard links) the file identity alone can collide.
	return fmt.Sprintf("%s\x00%d:%d:%d", path, inodeOf(info), info.Size(), info.ModTime().UnixNano())
}

// isFinalized reports whether the file starts with a cassette prelude. A
// record-first file starts with the raw request line and is not cacheable.
func isFinalized(data []byte) bool {
	return recordfile.IsV3Prelude(data) ||
		bytes.HasPrefix(data, []byte(legacyV2MetaPrefix))
}

// requestScope shares one read between the handlers of a single HTTP request.
type requestScope struct {
	mu    sync.Mutex
	reads map[string]*cacheEntry
}

type requestScopeKey struct{}

// WithRequestScope makes every Reader.ReadBounded in this context share a read
// per path. The scope is per request, never global: a global singleflight would
// let one large download hold every reader.
func WithRequestScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, requestScopeKey{}, &requestScope{reads: map[string]*cacheEntry{}})
}

func requestScopeFrom(ctx context.Context) *requestScope {
	if ctx == nil {
		return nil
	}
	scope, _ := ctx.Value(requestScopeKey{}).(*requestScope)
	return scope
}

func (s *requestScope) read(ctx context.Context, path string, load func() ([]byte, error)) ([]byte, error) {
	s.mu.Lock()
	entry, ok := s.reads[path]
	if ok {
		s.mu.Unlock()
		<-entry.ready
		return entry.data, entry.err
	}
	entry = &cacheEntry{key: path, ready: make(chan struct{})}
	s.reads[path] = entry
	s.mu.Unlock()

	data, err := load()
	entry.data = data
	entry.err = err
	close(entry.ready)
	return data, err
}
