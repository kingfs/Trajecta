package limit

import (
	"sync"
	"time"
)

// DefaultRPMWindow is the per-token requests-per-minute window.
const DefaultRPMWindow = time.Minute

// RPMWindow enforces one sliding minute per API token, in process memory.
//
// State is intentionally process-local: a restart forgets the window and
// multiple serve instances do not share it. Token verification still reads the
// auth store on every request, so expiration, revocation and disabling take
// effect immediately; only the request counter is in memory.
type RPMWindow struct {
	mu        sync.Mutex
	window    time.Duration
	now       func() time.Time
	hits      map[int][]time.Time
	lastSweep time.Time
}

// NewRPMWindow returns a window over the given duration; a non-positive
// duration falls back to one minute.
func NewRPMWindow(window time.Duration) *RPMWindow {
	if window <= 0 {
		window = DefaultRPMWindow
	}
	return &RPMWindow{
		window: window,
		now:    time.Now,
		hits:   make(map[int][]time.Time),
	}
}

// Allow records one request for tokenID when it fits inside its per-minute
// limit. A non-positive limit or tokenID means "unlimited" and records nothing,
// so old tokens and monitor principals keep working unchanged.
//
// When the request is rejected it returns false and the duration until the
// oldest request leaves the window; no timestamp is recorded for the rejected
// request, so a client that retries after Retry-After is not penalised twice.
func (w *RPMWindow) Allow(tokenID int, limit int) (bool, time.Duration) {
	if w == nil || tokenID <= 0 || limit <= 0 {
		return true, 0
	}
	now := w.now()
	cutoff := now.Add(-w.window)

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hits == nil {
		w.hits = make(map[int][]time.Time)
	}
	if w.lastSweep.IsZero() || now.Sub(w.lastSweep) >= w.window {
		w.sweepLocked(cutoff)
		w.lastSweep = now
	}
	hits := pruneHits(w.hits[tokenID], cutoff)
	if len(hits) >= limit {
		w.hits[tokenID] = hits
		wait := hits[0].Add(w.window).Sub(now)
		if wait < 0 {
			wait = 0
		}
		return false, wait
	}
	hits = append(hits, now)
	w.hits[tokenID] = hits
	return true, 0
}

// pruneHits drops timestamps at or before cutoff. Hits are appended in time
// order, so one linear pass is enough.
func pruneHits(hits []time.Time, cutoff time.Time) []time.Time {
	drop := 0
	for drop < len(hits) && !hits[drop].After(cutoff) {
		drop++
	}
	if drop == 0 {
		return hits
	}
	if drop == len(hits) {
		return nil
	}
	// Copy rather than reslicing so an old backing array is not kept alive by a
	// long-lived map entry.
	return append([]time.Time(nil), hits[drop:]...)
}

func (w *RPMWindow) sweepLocked(cutoff time.Time) {
	for tokenID, hits := range w.hits {
		pruned := pruneHits(hits, cutoff)
		if len(pruned) == 0 {
			delete(w.hits, tokenID)
			continue
		}
		w.hits[tokenID] = pruned
	}
}
