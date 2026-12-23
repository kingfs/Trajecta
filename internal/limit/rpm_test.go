package limit

import (
	"testing"
	"time"
)

func TestRPMWindowSlidingMinuteAndRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	w := NewRPMWindow(time.Minute)
	w.now = func() time.Time { return now }

	allowed, retry := w.Allow(7, 2)
	if !allowed || retry != 0 {
		t.Fatalf("first Allow() = (%v, %s), want allowed", allowed, retry)
	}
	now = now.Add(20 * time.Second)
	allowed, retry = w.Allow(7, 2)
	if !allowed || retry != 0 {
		t.Fatalf("second Allow() = (%v, %s), want allowed", allowed, retry)
	}

	now = now.Add(5 * time.Second)
	allowed, retry = w.Allow(7, 2)
	if allowed {
		t.Fatalf("third Allow() allowed inside the sliding minute")
	}
	if want := 35 * time.Second; retry != want {
		t.Fatalf("retry after = %s, want %s", retry, want)
	}

	// The rejected request is not recorded; once the oldest request leaves the
	// window the next call succeeds.
	now = now.Add(36 * time.Second)
	allowed, retry = w.Allow(7, 2)
	if !allowed || retry != 0 {
		t.Fatalf("Allow() after oldest expired = (%v, %s), want allowed", allowed, retry)
	}
}

func TestRPMWindowIsPerTokenAndUnlimitedWhenZero(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	w := NewRPMWindow(time.Minute)
	w.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		if allowed, _ := w.Allow(1, 2); !allowed {
			t.Fatalf("token 1 request %d rejected", i+1)
		}
	}
	if allowed, _ := w.Allow(1, 2); allowed {
		t.Fatal("token 1 third request allowed")
	}
	if allowed, _ := w.Allow(2, 2); !allowed {
		t.Fatal("token 2 affected by token 1's window")
	}
	for i := 0; i < 10; i++ {
		if allowed, _ := w.Allow(3, 0); !allowed {
			t.Fatalf("zero limit request %d rejected", i+1)
		}
		if allowed, _ := w.Allow(0, 1); !allowed {
			t.Fatalf("zero token request %d rejected", i+1)
		}
	}
	var nilWindow *RPMWindow
	if allowed, _ := nilWindow.Allow(1, 1); !allowed {
		t.Fatal("nil window rejected a request")
	}
}

func TestRPMWindowSweepsExpiredEntries(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	w := NewRPMWindow(time.Minute)
	w.now = func() time.Time { return now }

	if allowed, _ := w.Allow(1, 1); !allowed {
		t.Fatal("first Allow() rejected")
	}
	now = now.Add(2 * time.Minute)
	if allowed, _ := w.Allow(2, 1); !allowed {
		t.Fatal("second token Allow() rejected")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.hits[1]; ok {
		t.Fatalf("expired token 1 entry survived sweep: %+v", w.hits)
	}
	if _, ok := w.hits[2]; !ok {
		t.Fatalf("fresh token 2 entry was swept: %+v", w.hits)
	}
}
