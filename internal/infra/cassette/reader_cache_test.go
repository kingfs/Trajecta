package cassette

import (
	"context"
	"os"
	"path/filepath"
	"testing"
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
