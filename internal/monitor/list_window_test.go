package monitor

import (
	"net/http/httptest"
	"testing"
	"time"
)

// The list endpoints take the Monitor's window as an opt-in parameter. It has to
// stay opt-in: `GET /api/traces` without it means every recorded request, which
// is what the API has always answered and what an external caller still gets,
// while the console always sends the parameter its range control holds.
func TestParseListFilterTakesTheWindowOnlyWhenItIsSent(t *testing.T) {
	unbounded := parseListFilter(httptest.NewRequest("GET", "/api/traces", nil))
	if !unbounded.Since.IsZero() {
		t.Errorf("parseListFilter(no window).Since = %v, want the zero time", unbounded.Since)
	}

	blank := parseListFilter(httptest.NewRequest("GET", "/api/traces?window=", nil))
	if !blank.Since.IsZero() {
		t.Errorf("parseListFilter(window=).Since = %v, want the zero time", blank.Since)
	}

	all := parseListFilter(httptest.NewRequest("GET", "/api/traces?window=all", nil))
	if !all.Since.IsZero() {
		t.Errorf("parseListFilter(window=all).Since = %v, want the zero time", all.Since)
	}

	now := time.Now().UTC()
	for _, tc := range []struct {
		window string
		want   time.Time
	}{
		{"today", startOfDisplayDay(now)},
		{"24h", now.Add(-24 * time.Hour)},
		{"7d", now.Add(-7 * 24 * time.Hour)},
		{"30d", now.Add(-30 * 24 * time.Hour)},
	} {
		filter := parseListFilter(httptest.NewRequest("GET", "/api/sessions?window="+tc.window, nil))
		if filter.Since.IsZero() {
			t.Fatalf("parseListFilter(window=%s).Since is zero", tc.window)
		}
		if delta := filter.Since.Sub(tc.want); delta > time.Minute || delta < -time.Minute {
			t.Errorf("parseListFilter(window=%s).Since = %v, want about %v", tc.window, filter.Since, tc.want)
		}
	}
}

// The traffic list's 今天 is the operator's local calendar day, while 24h
// stays the trailing span the Live page asks for through the same route.
func TestTrafficListWindowTodayStartsAtLocalMidnight(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("Asia/Shanghai is unavailable: %v", err)
	}
	SetDisplayLocation(shanghai)
	t.Cleanup(func() { SetDisplayLocation(time.UTC) })

	now := time.Now().UTC()
	filter := parseListFilter(httptest.NewRequest("GET", "/api/traces?window=today", nil))
	if want := startOfDisplayDay(now); !filter.Since.Equal(want) {
		t.Fatalf("parseListFilter(window=today).Since = %s, want %s", filter.Since, want)
	}
	if local := filter.Since.In(shanghai); local.Hour() != 0 || local.Minute() != 0 || local.Second() != 0 {
		t.Fatalf("parseListFilter(window=today).Since = %s, want local midnight", local)
	}

	rolling := parseListFilter(httptest.NewRequest("GET", "/api/traces?window=24h", nil))
	if delta := rolling.Since.Sub(now.Add(-24 * time.Hour)); delta > time.Minute || delta < -time.Minute {
		t.Fatalf("parseListFilter(window=24h).Since = %s, want about %s", rolling.Since, now.Add(-24*time.Hour))
	}

	label, projectSince := parseListWindow("today")
	if label != "today" || !projectSince.Equal(startOfDisplayDay(now)) {
		t.Fatalf("parseListWindow(today) = %q / %s, want today / local midnight", label, projectSince)
	}
}
