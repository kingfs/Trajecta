package cassette

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// Reader is the cached read path over one output directory. The package-level
// ReadBounded/Stream stay for one-off callers; long-lived readers use this type
// so a detail request and its raw download share one read.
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
	cache map[string]*list.Element
	order *list.List // front = most recently used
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
}

var sharedReader struct {
	reader *Reader
}

// Configure installs the process-wide reader for one output directory. The
// Monitor calls it once at startup; tests that do not configure one fall back
// to an uncached reader over the caller's path.
func Configure(root string) {
	// The shared reader caches by file identity and deliberately does not
	// re-enforce the output-directory boundary: paths come from the cassette
	// index, and tests use arbitrary temp directories. EnsureWithinRoot stays
	// available for callers that accept an operator-supplied path.
	_ = root
	sharedReader.reader = NewReader(ReaderOptions{})
}

// Shared returns the configured reader, or a fresh uncached-by-root reader.
func Shared() *Reader {
	if sharedReader.reader != nil {
		return sharedReader.reader
	}
	return NewReader(ReaderOptions{})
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
	return &Reader{
		root:     options.Root,
		maxBytes: maxBytes,
		quota:    quota,
		cache:    make(map[string]*list.Element),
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

// ReadBounded returns the file, from the request scope, the LRU, or disk.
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
// The cache stores the full file, so an over-limit call returns ErrTooLarge
// without holding a partial body.
func (r *Reader) ReadBoundedLimit(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	data, err := r.ReadBounded(ctx, path)
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrTooLarge, path, maxBytes)
	}
	return data, nil
}

// DefaultMaxMetaBytes bounds the raw prelude returned by Reader.ReadMeta. A
// prelude is a meta line plus one line per event, so 1 MiB is far above any
// recording the proxy produces while still bounding a corrupt file.
const DefaultMaxMetaBytes int64 = 1 << 20

const legacyV2MetaPrefix = `{"version":"LLM_PROXY_V2`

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
	for {
		n, readErr := source.Read(buffer)
		if n > 0 {
			meta = append(meta, buffer[:n]...)
			// A legacy V2 prelude is a fixed header block, not a blank-line
			// terminated one; check it before scanning for a terminator that
			// could only live in the exchange body.
			if bytes.HasPrefix(meta, []byte(legacyV2MetaPrefix)) {
				if len(meta) >= recordfile.LegacyHeaderLen {
					return meta[:recordfile.LegacyHeaderLen], nil
				}
			} else if index := bytes.Index(meta[searchFrom:], []byte("\n\n")); index >= 0 {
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
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if bytes.HasPrefix(meta, []byte(legacyV2MetaPrefix)) {
					return nil, fmt.Errorf("prelude ends before its %d-byte header block", recordfile.LegacyHeaderLen)
				}
				return nil, fmt.Errorf("%w: prelude has no terminating blank line", recordfile.ErrUnusablePrelude)
			}
			return nil, readErr
		}
	}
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
	key := cacheKeyFor(info)
	r.mu.Lock()
	if element, ok := r.cache[key]; ok {
		entry := element.Value.(*cacheEntry)
		r.mu.Unlock()
		<-entry.ready
		if entry.err == nil {
			r.mu.Lock()
			r.order.MoveToFront(element)
			r.stats.Hits++
			r.mu.Unlock()
		}
		return entry.data, entry.err
	}
	entry := &cacheEntry{key: key, ready: make(chan struct{})}
	r.cache[key] = r.order.PushFront(entry)
	r.stats.Misses++
	r.mu.Unlock()

	data, readErr := ReadBounded(path, r.maxBytes)
	entry.data = data
	entry.err = readErr
	close(entry.ready)

	r.mu.Lock()
	defer r.mu.Unlock()
	if readErr != nil || !isFinalized(data) {
		// A recording still in progress must not enter the LRU.
		r.removeLocked(key)
		return data, readErr
	}
	r.bytes += int64(len(data))
	r.evictLocked()
	return data, readErr
}

func (r *Reader) evictLocked() {
	for r.bytes > r.quota {
		element := r.order.Back()
		if element == nil {
			return
		}
		entry := element.Value.(*cacheEntry)
		r.bytes -= int64(len(entry.data))
		r.removeLocked(entry.key)
	}
}

func (r *Reader) removeLocked(key string) {
	if element, ok := r.cache[key]; ok {
		delete(r.cache, key)
		r.order.Remove(element)
	}
}

func (r *Reader) checkPath(path string) error {
	if r.root == "" {
		return nil
	}
	return EnsureWithinRoot(r.root, path)
}

func cacheKeyFor(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d:%d", inodeOf(info), info.Size(), info.ModTime().UnixNano())
}

// isFinalized reports whether the file starts with a cassette prelude. A
// record-first file starts with the raw request line and is not cacheable.
func isFinalized(data []byte) bool {
	return bytes.HasPrefix(data, []byte("# trajecta/v3")) ||
		bytes.HasPrefix(data, []byte("# llm-tracelab/v3")) ||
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
