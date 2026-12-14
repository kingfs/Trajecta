package usagecounter

import (
	"context"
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
	count, err := CountSince(st, "GET /api/deprecated", time.Now().UTC().Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("CountSince() error = %v", err)
	}
	if count != 5 {
		t.Fatalf("CountSince() = %d, want 5", count)
	}

	// A second flush carries the cumulative total, not a duplicate count.
	if err := Flush(context.Background(), st, counter); err != nil {
		t.Fatalf("second Flush() error = %v", err)
	}
	count, err = CountSince(st, "GET /api/deprecated", time.Now().UTC().Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("CountSince() after second flush error = %v", err)
	}
	if count != 5 {
		t.Fatalf("CountSince() after second flush = %d, want 5 (idempotent)", count)
	}
}

func TestCountSinceIgnoresOtherPatterns(t *testing.T) {
	st := testStore(t)
	counter := New()
	counter.observe("a", time.Now())
	counter.observe("a", time.Now())
	counter.observe("b", time.Now())
	if err := Flush(context.Background(), st, counter); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	count, err := CountSince(st, "a", time.Now().UTC().Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("CountSince() error = %v", err)
	}
	if count != 2 {
		t.Fatalf("CountSince(a) = %d, want 2", count)
	}
	count, err = CountSince(st, "b", time.Now().UTC().Add(-24*time.Hour))
	if err != nil || count != 1 {
		t.Fatalf("CountSince(b) = %d, %v, want 1", count, err)
	}
}

func TestDefaultCounterIsUsable(t *testing.T) {
	Default = New()
	st := testStore(t)
	Wrap("GET /x", func(w http.ResponseWriter, r *http.Request) {})(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	Observe("GET /x")
	if err := Flush(context.Background(), st, Default); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	count, err := CountSince(st, "GET /x", time.Now().UTC().Add(-24*time.Hour))
	if err != nil || count != 2 {
		t.Fatalf("CountSince(Default) = %d, %v, want 2", count, err)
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
