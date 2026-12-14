package usagecounter

// Package usagecounter records how often the deprecated endpoints are called, so the
// contract window ("two releases and at least 30 days with no reads") can be
// decided from evidence instead of from a grep.
//
// It is deliberately in-memory and lock-only on the request path: a counter
// must never turn a slow or unavailable database into a failed proxy response.
// A periodic flush mirrors the running totals into one system_events row per
// (pattern, day); the row keeps the cumulative count in details_json, which the
// upsert overwrites on every flush, so repeated flushes are idempotent.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

const (
	usageCounterSource   = "usage_counter"
	usageCounterCategory = "usage"
)

type usageKey struct {
	pattern string
	day     string
}

type Counter struct {
	mu     sync.Mutex
	counts map[usageKey]int
}

func New() *Counter {
	return &Counter{counts: map[usageKey]int{}}
}

// observe records one call. It is O(1), allocation-light and never blocks on I/O.
func (c *Counter) observe(pattern string, at time.Time) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return
	}
	day := at.UTC().Format("2006-01-02")
	c.mu.Lock()
	c.counts[usageKey{pattern: pattern, day: day}]++
	c.mu.Unlock()
}

// snapshot returns a copy so a flush never holds the lock while writing.
func (c *Counter) snapshot() map[usageKey]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[usageKey]int, len(c.counts))
	for key, count := range c.counts {
		out[key] = count
	}
	return out
}

// Wrap records every call to a deprecated handler under pattern. The recording
// happens before the handler runs: a response that 404s or 500s is still a
// caller that has not migrated.
func (c *Counter) Wrap(pattern string, next http.HandlerFunc) http.HandlerFunc {
	if c == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		c.observe(pattern, time.Now())
		next(w, r)
	}
}

// Default is the process-wide counter the deprecated handlers record into.
var Default = New()

// Observe records one call on Default.
func Observe(pattern string) { Default.observe(pattern, time.Now()) }

// Wrap records calls on Default.
func Wrap(pattern string, next http.HandlerFunc) http.HandlerFunc { return Default.Wrap(pattern, next) }

// Start flushes Default every interval. It returns immediately.
func Start(ctx context.Context, st *store.Store, interval time.Duration) {
	StartFlusher(ctx, st, Default, interval)
}

// FlushUsage mirrors the in-memory totals into system_events. Failures are
// returned for the caller to log; a failed flush leaves the counts in memory,
// so the next tick retries with the full total.
func Flush(ctx context.Context, st *store.Store, counter *Counter) error {
	if st == nil || counter == nil {
		return nil
	}
	counts := counter.snapshot()
	if len(counts) == 0 {
		return nil
	}
	keys := make([]usageKey, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].day != keys[j].day {
			return keys[i].day < keys[j].day
		}
		return keys[i].pattern < keys[j].pattern
	})

	for _, key := range keys {
		details, err := json.Marshal(map[string]any{
			"pattern": key.pattern,
			"day":     key.day,
			"count":   counts[key],
		})
		if err != nil {
			return fmt.Errorf("monitor: encode usage details: %w", err)
		}
		if _, err := st.UpsertSystemEvent(store.SystemEvent{
			Fingerprint: "usage:" + key.pattern + ":" + key.day,
			Source:      usageCounterSource,
			Category:    usageCounterCategory,
			Severity:    "info",
			Status:      "read",
			Title:       "Deprecated endpoint usage",
			Message:     key.pattern,
			DetailsJSON: details,
			LastSeenAt:  time.Now().UTC(),
		}); err != nil {
			return fmt.Errorf("monitor: write usage counter %s: %w", key.pattern, err)
		}
	}
	_ = ctx
	return nil
}

// StartUsageFlusher flushes the counters every interval until ctx is done.
func StartFlusher(ctx context.Context, st *store.Store, counter *Counter, interval time.Duration) {
	if st == nil || counter == nil || interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = Flush(ctx, st, counter)
			}
		}
	}()
}

// UsageCountSince sums the flushed counts for one pattern whose day is on or
// after since. It reads the usage rows only, so it stays cheap even when the
// event feed is large.
func CountSince(st *store.Store, pattern string, since time.Time) (int, error) {
	if st == nil {
		return 0, nil
	}
	page, err := st.ListSystemEvents(store.SystemEventFilter{
		Category: usageCounterCategory,
		Source:   usageCounterSource,
		Since:    since,
		Page:     1,
		PageSize: 500,
	})
	if err != nil {
		return 0, err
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
	return total, nil
}
