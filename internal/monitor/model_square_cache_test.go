package monitor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestModelSquareCacheReusesSuccessfulAnswerUntilExpiry(t *testing.T) {
	t.Parallel()

	st := newModelSquareCacheTestStore(t)
	seedModelSquareChannel(t, st, "gpt-4o")

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cache := &modelSquareCache{
		ttl: modelSquareCacheTTL,
		now: func() time.Time { return now },
	}
	handler := modelSquareAPIHandlerWithCache(st, cache)

	first := decodeModelSquare(t, requestModelSquare(t, handler, "/api/model-square"))
	if len(first.Items) != 1 {
		t.Fatalf("first square items = %+v", first.Items)
	}

	// A channel edit while the entry is live is not visible until the entry
	// expires: the cached answer is reused without touching the store again.
	seedModelSquareChannel(t, st, "gpt-4o", "claude-3-5-sonnet")
	cached := decodeModelSquare(t, requestModelSquare(t, handler, "/api/model-square"))
	if len(cached.Items) != 1 {
		t.Fatalf("cached square items = %+v", cached.Items)
	}
	if !cached.RefreshedAt.Equal(first.RefreshedAt) {
		t.Fatalf("refreshed_at changed on cache hit: got %s want %s", cached.RefreshedAt, first.RefreshedAt)
	}

	// The key includes the normalized scope and query, so a different query is
	// not served the cached enabled-scope answer.
	all := decodeModelSquare(t, requestModelSquare(t, handler, "/api/model-square?scope=all"))
	if len(all.Items) != 2 {
		t.Fatalf("scope=all items = %+v", all.Items)
	}
	searched := decodeModelSquare(t, requestModelSquare(t, handler, "/api/model-square?q=claude"))
	if len(searched.Items) != 1 || searched.Items[0].Model != "claude-3-5-sonnet" {
		t.Fatalf("search items = %+v", searched.Items)
	}

	// Still inside the 30 second TTL.
	now = now.Add(modelSquareCacheTTL - time.Second)
	stillCached := decodeModelSquare(t, requestModelSquare(t, handler, "/api/model-square"))
	if len(stillCached.Items) != 1 {
		t.Fatalf("square items before expiry = %+v", stillCached.Items)
	}

	// Once the TTL has passed, the next read recomputes.
	now = now.Add(2 * time.Second)
	refreshed := decodeModelSquare(t, requestModelSquare(t, handler, "/api/model-square"))
	if len(refreshed.Items) != 2 {
		t.Fatalf("square items after expiry = %+v", refreshed.Items)
	}
}

func TestModelSquareCacheDoesNotCacheErrors(t *testing.T) {
	t.Parallel()

	broken, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	if err := broken.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	cache := &modelSquareCache{
		ttl: modelSquareCacheTTL,
		now: func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) },
	}
	failed := requestModelSquare(t, modelSquareAPIHandlerWithCache(broken, cache), "/api/model-square")
	if failed.Code != http.StatusInternalServerError {
		t.Fatalf("broken store status = %d, want 500", failed.Code)
	}
	cache.mu.Lock()
	entries := len(cache.entries)
	cache.mu.Unlock()
	if entries != 0 {
		t.Fatalf("cache stored %d entries after a failed aggregation", entries)
	}

	// The same key succeeds once a working store is behind the handler, proving
	// the failure did not leave a negative entry behind.
	st := newModelSquareCacheTestStore(t)
	seedModelSquareChannel(t, st, "gpt-4o")
	ok := decodeModelSquare(t, requestModelSquare(t, modelSquareAPIHandlerWithCache(st, cache), "/api/model-square"))
	if len(ok.Items) != 1 {
		t.Fatalf("square items after recovery = %+v", ok.Items)
	}
}

func TestModelSquareCacheEvictsExpiredEntriesAtCapacity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cache := &modelSquareCache{
		entries: map[string]modelSquareCacheEntry{},
		ttl:     modelSquareCacheTTL,
		now:     func() time.Time { return now },
	}
	for i := 0; i < modelSquareCacheMaxEntries; i++ {
		cache.put(fmt.Sprintf("enabled|old-%d", i), modelSquareResponse{})
	}

	// Every entry has expired, so one new key must purge the old set rather
	// than evict a live entry or grow past the cap.
	now = now.Add(modelSquareCacheTTL + time.Second)
	cache.put("enabled|fresh", modelSquareResponse{})
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.entries) != 1 {
		t.Fatalf("entries after expiry sweep = %d, want 1", len(cache.entries))
	}
	if _, ok := cache.entries["enabled|fresh"]; !ok {
		t.Fatal("fresh entry missing after expiry sweep")
	}
}

func TestModelSquareCacheEvictsWhenFullWithoutExpiredEntries(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cache := &modelSquareCache{
		entries: map[string]modelSquareCacheEntry{},
		ttl:     modelSquareCacheTTL,
		now:     func() time.Time { return now },
	}
	for i := 0; i < modelSquareCacheMaxEntries; i++ {
		cache.put(fmt.Sprintf("enabled|key-%d", i), modelSquareResponse{})
	}
	cache.put("enabled|overflow", modelSquareResponse{})

	cache.mu.Lock()
	if len(cache.entries) != modelSquareCacheMaxEntries {
		cache.mu.Unlock()
		t.Fatalf("entries after capacity eviction = %d, want %d", len(cache.entries), modelSquareCacheMaxEntries)
	}
	if _, ok := cache.entries["enabled|overflow"]; !ok {
		cache.mu.Unlock()
		t.Fatal("new entry missing after capacity eviction")
	}
	// Overwriting an existing key at capacity must not evict a healthy entry.
	before := len(cache.entries)
	cache.mu.Unlock()
	cache.put("enabled|overflow", modelSquareResponse{})
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(cache.entries) != before {
		t.Fatalf("entries after overwrite = %d, want %d", len(cache.entries), before)
	}
}

func TestModelSquareCacheConcurrentRequests(t *testing.T) {
	t.Parallel()

	st := newModelSquareCacheTestStore(t)
	seedModelSquareChannel(t, st, "gpt-4o", "claude-3-5-sonnet")

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cache := &modelSquareCache{
		ttl: modelSquareCacheTTL,
		now: func() time.Time { return now },
	}
	handler := modelSquareAPIHandlerWithCache(st, cache)
	targets := []string{
		"/api/model-square",
		"/api/model-square?scope=all",
		"/api/model-square?q=alpha",
		"/api/model-square?q=claude",
	}

	const (
		workers    = 16
		iterations = 8
	)
	var wg sync.WaitGroup
	errs := make(chan error, workers*iterations)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				target := targets[(worker+i)%len(targets)]
				req := httptest.NewRequest(http.MethodGet, target, nil)
				rr := httptest.NewRecorder()
				handler.ServeHTTP(rr, req)
				if rr.Code != http.StatusOK {
					errs <- fmt.Errorf("GET %s status = %d", target, rr.Code)
					continue
				}
				var response modelSquareResponse
				if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
					errs <- fmt.Errorf("GET %s decode error = %w", target, err)
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func newModelSquareCacheTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func seedModelSquareChannel(t *testing.T, st *store.Store, models ...string) {
	t.Helper()
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1",
		ProviderPreset: "openai", APIType: "chat_completions",
		ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	records := make([]store.ChannelModelRecord, 0, len(models))
	for _, model := range models {
		records = append(records, store.ChannelModelRecord{
			Model: model, DisplayName: model, Source: "manual", Enabled: true,
		})
	}
	if err := st.ReplaceChannelModels("alpha", records); err != nil {
		t.Fatalf("ReplaceChannelModels() error = %v", err)
	}
}

func requestModelSquare(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func decodeModelSquare(t *testing.T, rr *httptest.ResponseRecorder) modelSquareResponse {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("model square status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var response modelSquareResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	return response
}
