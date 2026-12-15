package usagecounter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// flushedCount sums the usage rows Flush wrote for one pattern. The counters'
// read side belongs to P-22; this helper reads system_events directly so the
// tests assert exactly what the flusher persisted.
func flushedCount(t *testing.T, st *store.Store, pattern string, since time.Time) int {
	t.Helper()
	page, err := st.ListSystemEvents(store.SystemEventFilter{
		Category: usageCounterCategory,
		Source:   usageCounterSource,
		Since:    since,
		Page:     1,
		PageSize: 500,
	})
	if err != nil {
		t.Fatalf("ListSystemEvents() error = %v", err)
	}
	cutoff := since.UTC().Format("2006-01-02")
	total := 0
	for _, event := range page.Items {
		var details struct {
			Pattern string `json:"pattern"`
			Day     string `json:"day"`
			Count   int    `json:"count"`
		}
		if err := json.Unmarshal(event.DetailsJSON, &details); err != nil {
			continue
		}
		if details.Pattern != pattern || details.Day < cutoff {
			continue
		}
		total += details.Count
	}
	return total
}

func TestObserveFlushAndCount(t *testing.T) {
	st := testStore(t)
	counter := New()
	handler := counter.Wrap("GET /api/deprecated", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	for index := 0; index < 5; index++ {
		handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/deprecated", nil))
	}
	if err := Flush(context.Background(), st, counter); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	count := flushedCount(t, st, "GET /api/deprecated", time.Now().UTC().Add(-24*time.Hour))
	if count != 5 {
		t.Fatalf("flushed count = %d, want 5", count)
	}

	// A second flush carries the cumulative total, not a duplicate count.
	if err := Flush(context.Background(), st, counter); err != nil {
		t.Fatalf("second Flush() error = %v", err)
	}
	count = flushedCount(t, st, "GET /api/deprecated", time.Now().UTC().Add(-24*time.Hour))
	if count != 5 {
		t.Fatalf("flushed count after second flush = %d, want 5 (idempotent)", count)
	}
}

func TestCountIgnoresOtherPatterns(t *testing.T) {
	st := testStore(t)
	counter := New()
	counter.observe("a", time.Now())
	counter.observe("a", time.Now())
	counter.observe("b", time.Now())
	if err := Flush(context.Background(), st, counter); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	if count := flushedCount(t, st, "a", time.Now().UTC().Add(-24*time.Hour)); count != 2 {
		t.Fatalf("count(a) = %d, want 2", count)
	}
	if count := flushedCount(t, st, "b", time.Now().UTC().Add(-24*time.Hour)); count != 1 {
		t.Fatalf("count(b) = %d, want 1", count)
	}
}

func TestDefaultCounterIsUsable(t *testing.T) {
	previous := Default
	Default = New()
	t.Cleanup(func() { Default = previous })

	st := testStore(t)
	Wrap("GET /x", func(w http.ResponseWriter, r *http.Request) {})(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	Observe("GET /x")
	if err := Flush(context.Background(), st, Default); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	if count := flushedCount(t, st, "GET /x", time.Now().UTC().Add(-24*time.Hour)); count != 2 {
		t.Fatalf("flushed count(Default) = %d, want 2", count)
	}
}

func TestConcurrentObserve(t *testing.T) {
	counter := New()
	var wg sync.WaitGroup
	for index := 0; index < 50; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			counter.observe("GET /x", time.Now())
		}()
	}
	wg.Wait()
	if got := counter.snapshot(); len(got) != 1 {
		t.Fatalf("snapshot keys = %d, want 1", len(got))
	}
	for _, count := range counter.snapshot() {
		if count != 50 {
			t.Fatalf("count = %d, want 50", count)
		}
	}
}
