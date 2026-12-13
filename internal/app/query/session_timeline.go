package query

import (
	"sync"
	"time"
)

// SessionTimeline is the shared shape the session read models converge on.
// With the 0.49 decision gate at SKIP there is no session_timeline table: the
// second request for the same window is served from this process cache.
type SessionTimeline struct {
	SessionID string    `json:"session_id"`
	Version   int       `json:"builder_version"`
	BuiltAt   time.Time `json:"built_at"`
	Payload   []byte    `json:"-"`
}

// ProcessCache is the in-process, TTL-bounded cache used instead of the skipped
// table. It satisfies sessionsteps.Cache (Load/Store) and is safe for
// concurrent readers.
type ProcessCache struct {
	ttl time.Duration

	mu      sync.Mutex
	entries map[string]processEntry
	now     func() time.Time
}

type processEntry struct {
	data    []byte
	expires time.Time
}

// NewProcessCache builds a cache with the given TTL (30s in production).
func NewProcessCache(ttl time.Duration) *ProcessCache {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &ProcessCache{ttl: ttl, entries: map[string]processEntry{}, now: time.Now}
}

// Load returns a cached payload while it is still fresh.
func (c *ProcessCache) Load(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if c.now().After(entry.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return entry.data, true
}

// Store keeps a payload for one TTL window.
func (c *ProcessCache) Store(key string, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = processEntry{data: append([]byte(nil), data...), expires: c.now().Add(c.ttl)}
	return nil
}

var (
	defaultTimelineCacheOnce sync.Once
	defaultTimelineCache     *ProcessCache
)

// DefaultSessionTimelineCache is the process-wide 30s cache the Monitor uses
// for step windows.
func DefaultSessionTimelineCache() *ProcessCache {
	defaultTimelineCacheOnce.Do(func() {
		defaultTimelineCache = NewProcessCache(30 * time.Second)
	})
	return defaultTimelineCache
}
