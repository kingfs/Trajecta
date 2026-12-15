package cassette

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestReaderCachesFinalizedOnly(t *testing.T) {
	dir := t.TempDir()
	reader := NewReader(ReaderOptions{Root: dir})

	finalized := writeCassette(t, dir)
	for index := 0; index < 2; index++ {
		if _, err := reader.ReadBounded(context.Background(), finalized); err != nil {
			t.Fatalf("ReadBounded() error = %v", err)
		}
	}
	stats := reader.Stats()
	if stats.Hits != 1 || stats.Misses != 1 {
		t.Fatalf("stats = %+v, want one miss and one hit", stats)
	}

	// A record-first file has no prelude yet; caching it would pin a truncated
	// window forever.
	rawPath := filepath.Join(dir, "in-progress.http")
	if err := os.WriteFile(rawPath, []byte("POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\n\r\n"), 0o600); err != nil {
		t.Fatalf("write raw: %v", err)
	}
	for index := 0; index < 2; index++ {
		if _, err := reader.ReadBounded(context.Background(), rawPath); err != nil {
			t.Fatalf("ReadBounded(raw) error = %v", err)
		}
	}
	after := reader.Stats()
	if after.Hits != 1 {
		t.Fatalf("in-progress file was cached: %+v", after)
	}
}

func TestReaderCacheKeyInvalidation(t *testing.T) {
	dir := t.TempDir()
	reader := NewReader(ReaderOptions{Root: dir})
	path := writeCassette(t, dir)

	if _, err := reader.ReadBounded(context.Background(), path); err != nil {
		t.Fatalf("first read: %v", err)
	}
	// Rewrite with a different payload; inode+size+mtime must miss.
	replacement := append([]byte("# trajecta/v3\n# meta: {}\n\n"), []byte("POST /x HTTP/1.1\r\n\r\n")...)
	if err := os.WriteFile(path, replacement, 0o600); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	data, err := reader.ReadBounded(context.Background(), path)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	if string(data) != string(replacement) {
		t.Fatal("cache served the stale bytes after the file changed")
	}
	if stats := reader.Stats(); stats.Misses != 2 {
		t.Fatalf("misses = %d, want 2", stats.Misses)
	}
}

func TestReaderByteQuotaEviction(t *testing.T) {
	first := writeCassette(t, t.TempDir())
	secondDir := t.TempDir()
	second := writeCassette(t, secondDir)
	info, err := os.Stat(first)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	quota := info.Size() + 1
	reader := NewReader(ReaderOptions{CacheQuota: quota})
	if _, err := reader.ReadBounded(context.Background(), first); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := reader.ReadBounded(context.Background(), second); err != nil {
		t.Fatalf("second: %v", err)
	}
	if stats := reader.Stats(); stats.Bytes > quota {
		t.Fatalf("cached bytes = %d, quota = %d", stats.Bytes, quota)
	}
	// The first entry was evicted, so reading it again is a miss.
	before := reader.Stats()
	if _, err := reader.ReadBounded(context.Background(), first); err != nil {
		t.Fatalf("third: %v", err)
	}
	if after := reader.Stats(); after.Misses != before.Misses+1 {
		t.Fatalf("expected an eviction; stats %+v -> %+v", before, after)
	}
}

func TestRequestScopeSharesOneRead(t *testing.T) {
	dir := t.TempDir()
	reader := NewReader(ReaderOptions{Root: dir})
	path := writeCassette(t, dir)
	ctx := WithRequestScope(context.Background())
	for index := 0; index < 2; index++ {
		if _, err := reader.ReadBounded(ctx, path); err != nil {
			t.Fatalf("read %d: %v", index, err)
		}
	}
	if stats := reader.Stats(); stats.Misses != 1 {
		t.Fatalf("misses = %d, want 1 for a request-scoped path", stats.Misses)
	}
}

func TestReaderRejectsPathOutsideRoot(t *testing.T) {
	dir := t.TempDir()
	reader := NewReader(ReaderOptions{Root: dir})
	if _, err := reader.ReadBounded(context.Background(), filepath.Join(dir, "..", "escape.http")); err == nil {
		t.Fatal("read outside the root was accepted")
	}
}

func TestReaderRejectsOverLimitWithoutCaching(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	reader := NewReader(ReaderOptions{Root: dir, MaxBytes: 10})
	if _, err := reader.ReadBounded(context.Background(), path); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadBounded() error = %v, want ErrTooLarge", err)
	}
	stats := reader.Stats()
	if stats.Misses != 1 || stats.Hits != 0 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want one miss and no cached bytes", stats)
	}
}

func TestReaderReadBoundedLimit(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	reader := NewReader(ReaderOptions{Root: dir})
	if _, err := reader.ReadBoundedLimit(context.Background(), path, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadBoundedLimit() error = %v, want ErrTooLarge", err)
	}
	// The budget is checked before the body is loaded, so the over-limit call
	// neither reads nor caches the file.
	if stats := reader.Stats(); stats.Misses != 0 || stats.Hits != 0 || stats.Reads != 0 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want no read for an over-limit call", stats)
	}
	data, err := reader.ReadBoundedLimit(context.Background(), path, 1<<20)
	if err != nil {
		t.Fatalf("ReadBoundedLimit() error = %v", err)
	}
	if !bytes.HasPrefix(data, []byte("# trajecta/v3")) {
		t.Fatalf("unexpected cassette head: %q", data[:14])
	}
	if stats := reader.Stats(); stats.Misses != 1 || stats.Reads != 1 || stats.Hits != 0 || stats.Bytes <= 0 {
		t.Fatalf("stats = %+v, want one miss and one disk read", stats)
	}
}

func TestReaderDoesNotMixSameSizeFilesByPath(t *testing.T) {
	dir := t.TempDir()
	first := writeCassetteNamed(t, dir, "first.http")
	raw, err := readTestFile(first)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	second := writeCassetteNamed(t, dir, "second.http")
	modified := append([]byte(nil), raw...)
	modified[len(modified)-1] ^= 0xff
	if err := os.WriteFile(second, modified, 0o600); err != nil {
		t.Fatalf("write second cassette: %v", err)
	}
	info, err := os.Stat(first)
	if err != nil {
		t.Fatalf("stat first cassette: %v", err)
	}
	if err := os.Chtimes(second, info.ModTime(), info.ModTime()); err != nil {
		t.Fatalf("set second mtime: %v", err)
	}
	if info2, err := os.Stat(second); err != nil || info2.Size() != info.Size() || info2.ModTime().UnixNano() != info.ModTime().UnixNano() {
		t.Fatalf("second cassette does not share size and mtime with the first: %v", err)
	}

	reader := NewReader(ReaderOptions{Root: dir})
	for _, tc := range []struct {
		path string
		want []byte
	}{
		{path: first, want: raw},
		{path: second, want: modified},
	} {
		got, err := reader.ReadBounded(context.Background(), tc.path)
		if err != nil {
			t.Fatalf("ReadBounded(%s) error = %v", tc.path, err)
		}
		if !bytes.Equal(got, tc.want) {
			t.Fatalf("ReadBounded(%s) returned the other file's bytes", tc.path)
		}
	}
	if stats := reader.Stats(); stats.Misses != 2 || stats.Hits != 0 {
		t.Fatalf("stats = %+v, want one miss per path", stats)
	}
}

func TestCacheKeyIncludesPath(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat cassette: %v", err)
	}
	if cacheKeyFor(path, info) == cacheKeyFor(path+"-other", info) {
		t.Fatal("cache key ignored the path and can collide across files without an inode")
	}
}

func TestConfigureEnforcesRootOnSharedReader(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	outsideDir := t.TempDir()
	outside := writeCassette(t, outsideDir)

	sharedMu.RLock()
	previous := sharedReader
	sharedMu.RUnlock()
	t.Cleanup(func() {
		sharedMu.Lock()
		sharedReader = previous
		sharedMu.Unlock()
	})

	Configure(dir)
	first := Shared()
	second := Shared()
	if first != second {
		t.Fatal("Shared() returned different readers")
	}
	if _, err := Shared().ReadBounded(context.Background(), path); err != nil {
		t.Fatalf("ReadBounded(inside root) error = %v", err)
	}
	if _, err := Shared().ReadBounded(context.Background(), outside); err == nil {
		t.Fatal("Shared().ReadBounded accepted a path outside the configured root")
	}
	if _, err := Shared().ReadMeta(outside); err == nil {
		t.Fatal("Shared().ReadMeta accepted a path outside the configured root")
	}
	stream, err := Shared().Stream(outside)
	if err == nil {
		stream.Close()
		t.Fatal("Shared().Stream accepted a path outside the configured root")
	}
}

func TestReaderReadMetaRejectsNonCassette(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "in-progress.http")
	payload := []byte("POST /v1/chat/completions HTTP/1.1\r\nHost: example.test\r\n\r\n{\"body\":\"x\"}\n\nmore")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write non-cassette: %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	if _, err := reader.ReadMeta(path); !errors.Is(err, recordfile.ErrUnusablePrelude) {
		t.Fatalf("ReadMeta() error = %v, want ErrUnusablePrelude", err)
	}
	if _, err := reader.ReadBounded(context.Background(), path); err != nil {
		t.Fatalf("ReadBounded() error = %v", err)
	}
	if stats := reader.Stats(); stats.Bytes != 0 {
		t.Fatalf("non-cassette was cached: %+v", stats)
	}
}

func TestReaderConcurrentCacheQuota(t *testing.T) {
	dir := t.TempDir()
	paths := make([]string, 4)
	for index := range paths {
		paths[index] = writeCassetteNamed(t, dir, fmt.Sprintf("trace-%d.http", index))
	}
	info, err := os.Stat(paths[0])
	if err != nil {
		t.Fatalf("stat cassette: %v", err)
	}
	quota := info.Size() * 2
	reader := NewReader(ReaderOptions{Root: dir, CacheQuota: quota})

	const workers = 16
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for _, path := range paths {
				if _, err := reader.ReadBounded(context.Background(), path); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("ReadBounded() error = %v", err)
	}

	stats := reader.Stats()
	if stats.Bytes > quota {
		t.Fatalf("cached bytes = %d, quota = %d", stats.Bytes, quota)
	}
	reader.mu.Lock()
	actual := int64(0)
	for _, entry := range reader.cache {
		actual += int64(len(entry.data))
	}
	orderLen := reader.order.Len()
	cacheLen := len(reader.cache)
	reader.mu.Unlock()
	if actual != stats.Bytes {
		t.Fatalf("Stats.Bytes = %d, cached entries hold %d bytes", stats.Bytes, actual)
	}
	if orderLen != cacheLen {
		t.Fatalf("LRU has %d entries but cache has %d", orderLen, cacheLen)
	}
}

func TestReaderReadMetaAndStream(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	reader := NewReader(ReaderOptions{Root: dir})
	raw, err := readTestFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	terminator := bytes.Index(raw, []byte("\n\n"))
	if terminator < 0 {
		t.Fatal("cassette has no prelude terminator")
	}
	meta, err := reader.ReadMeta(path)
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if !bytes.Equal(meta, raw[:terminator+1]) {
		t.Fatalf("ReadMeta() returned %d bytes, want the prelude only", len(meta))
	}
	stream, err := reader.Stream(path)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer stream.Close()
	streamed, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if !bytes.Equal(streamed, raw) {
		t.Fatal("Stream() did not return the whole file")
	}
}

func TestReaderReadMetaStopsAtPreludeOnLargeBody(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	raw, err := readTestFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	terminator := bytes.Index(raw, []byte("\n\n"))
	if terminator < 0 {
		t.Fatal("cassette has no prelude terminator")
	}
	largeBody := bytes.Repeat([]byte("x"), 4<<20)
	combined := append(append([]byte(nil), raw...), largeBody...)
	if err := os.WriteFile(path, combined, 0o600); err != nil {
		t.Fatalf("write large cassette: %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	meta, err := reader.ReadMeta(path)
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if !bytes.Equal(meta, raw[:terminator+1]) {
		t.Fatalf("ReadMeta() returned %d bytes, want the %d-byte prelude", len(meta), terminator+1)
	}
	// The helper must stop at the terminator instead of consuming the body.
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer file.Close()
	counter := &countingReader{reader: file}
	if _, err := readMetaBytes(counter); err != nil {
		t.Fatalf("readMetaBytes() error = %v", err)
	}
	if counter.bytesRead >= int64(len(combined)) {
		t.Fatalf("readMetaBytes read %d bytes of the %d-byte file", counter.bytesRead, len(combined))
	}
}

func TestReaderReadMetaRejectsUnterminatedPreludeOverLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "unterminated.http")
	content := append([]byte("# trajecta/v3\n# meta: {}\n"), bytes.Repeat([]byte("x"), int(DefaultMaxMetaBytes)+1)...)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write unterminated cassette: %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	meta, err := reader.ReadMeta(path)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadMeta() error = %v, want ErrTooLarge", err)
	}
	if meta != nil {
		t.Fatalf("ReadMeta() returned %d bytes with the error", len(meta))
	}
}

func TestReaderReadMetaRejectsTruncatedPrelude(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	raw, err := readTestFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	terminator := bytes.Index(raw, []byte("\n\n"))
	if terminator < 0 {
		t.Fatal("cassette has no prelude terminator")
	}
	if err := os.WriteFile(path, raw[:terminator], 0o600); err != nil {
		t.Fatalf("write truncated cassette: %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	if _, err := reader.ReadMeta(path); !errors.Is(err, recordfile.ErrUnusablePrelude) {
		t.Fatalf("ReadMeta() error = %v, want ErrUnusablePrelude", err)
	}
}

func TestReaderReadMetaLegacyV2Header(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.http")
	header := []byte(`{"version":"LLM_PROXY_V2","meta":{"request_id":"req-legacy"}}`)
	block := make([]byte, recordfile.LegacyHeaderLen)
	copy(block, header)
	block[len(header)] = '\n'
	payload := append(append([]byte(nil), block...), []byte("POST /v1/chat/completions HTTP/1.1\r\n\r\n{}")...)
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write legacy cassette: %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	meta, err := reader.ReadMeta(path)
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if !bytes.Equal(meta, block) {
		t.Fatalf("ReadMeta() returned %d bytes, want the %d-byte legacy header", len(meta), recordfile.LegacyHeaderLen)
	}
}

type countingReader struct {
	reader    io.Reader
	bytesRead int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.bytesRead += int64(n)
	return n, err
}

func TestReaderConcurrentSingleflight(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	expected, err := readTestFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	ctx := WithRequestScope(context.Background())

	const workers = 32
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for index := 0; index < workers; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			data, err := reader.ReadBounded(ctx, path)
			if err != nil {
				errs <- err
				return
			}
			if !bytes.Equal(data, expected) {
				errs <- fmt.Errorf("bytes differ: got %d bytes, want %d", len(data), len(expected))
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("ReadBounded() error = %v", err)
	}
	// One request scope performs exactly one disk read and shares it with every
	// handler of the request.
	if stats := reader.Stats(); stats.Misses != 1 || stats.Hits != 0 {
		t.Fatalf("stats = %+v, want one disk read and no cache hits inside the scope", stats)
	}
}

func TestRequestScopeDedupesNonFinalizedReads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "in-progress.http")
	payload := []byte("POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\n\r\n")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write raw: %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	ctx := WithRequestScope(context.Background())

	const workers = 16
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for index := 0; index < workers; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			data, err := reader.ReadBounded(ctx, path)
			if err != nil {
				errs <- err
				return
			}
			if !bytes.Equal(data, payload) {
				errs <- fmt.Errorf("bytes differ: got %q", data)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("ReadBounded() error = %v", err)
	}
	// The file is not finalized, so it must not enter the LRU; the request
	// scope still serves a later read in the same request from its own entry.
	if _, err := reader.ReadBounded(ctx, path); err != nil {
		t.Fatalf("follow-up read: %v", err)
	}
	if stats := reader.Stats(); stats.Misses != 1 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want one miss and no cached bytes", stats)
	}
	// A different request has a different scope and reads again.
	if _, err := reader.ReadBounded(WithRequestScope(context.Background()), path); err != nil {
		t.Fatalf("new scope read: %v", err)
	}
	if stats := reader.Stats(); stats.Misses != 2 {
		t.Fatalf("stats = %+v, want the request scope not to be shared globally", stats)
	}
}

func TestReaderCacheInvalidationByMtime(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	reader := NewReader(ReaderOptions{Root: dir})
	if _, err := reader.ReadBounded(context.Background(), path); err != nil {
		t.Fatalf("first read: %v", err)
	}
	// Only the mtime changes. The key includes it, so the cached bytes must not
	// be served for the new timestamp.
	modified := info.ModTime().Add(time.Minute)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if _, err := reader.ReadBounded(context.Background(), path); err != nil {
		t.Fatalf("second read: %v", err)
	}
	if stats := reader.Stats(); stats.Misses != 2 {
		t.Fatalf("mtime-only change did not invalidate the cache: %+v", stats)
	}
}

func TestReaderCacheInvalidationByInode(t *testing.T) {
	dir := t.TempDir()
	path := writeCassette(t, dir)
	original, err := readTestFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if inodeOf(info) == 0 {
		t.Skip("file identity is not available on this platform")
	}
	reader := NewReader(ReaderOptions{Root: dir})
	if _, err := reader.ReadBounded(context.Background(), path); err != nil {
		t.Fatalf("first read: %v", err)
	}

	// Replace the file atomically with same-size, same-mtime, different content;
	// only the inode distinguishes it.
	replacement := append([]byte(nil), original...)
	replacement[len(replacement)-1] ^= 0xff
	tmp := filepath.Join(dir, "replacement.tmp")
	if err := os.WriteFile(tmp, replacement, 0o600); err != nil {
		t.Fatalf("write replacement: %v", err)
	}
	if err := os.Chtimes(tmp, info.ModTime(), info.ModTime()); err != nil {
		t.Fatalf("chtimes replacement: %v", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatalf("rename replacement: %v", err)
	}
	replaced, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat replacement: %v", err)
	}
	if replaced.Size() != info.Size() || replaced.ModTime().UnixNano() != info.ModTime().UnixNano() {
		t.Fatalf("replacement changed size or mtime: %d/%d vs %d/%d",
			replaced.Size(), replaced.ModTime().UnixNano(), info.Size(), info.ModTime().UnixNano())
	}
	if inodeOf(replaced) == inodeOf(info) {
		t.Skip("filesystem reused the inode")
	}

	data, err := reader.ReadBounded(context.Background(), path)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	if !bytes.Equal(data, replacement) {
		t.Fatal("cache served stale bytes after the inode was replaced")
	}
	if stats := reader.Stats(); stats.Misses != 2 {
		t.Fatalf("inode change did not invalidate the cache: %+v", stats)
	}
}
