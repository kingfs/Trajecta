package query

import (
	"net/url"
	"testing"
	"time"
)

// The traffic list endpoints use the operator's local calendar day for 今天,
// while 24h remains the trailing span used by the Live page and the other
// analytics windows keep their rolling "today".
func TestTrafficListWindowTodayStartsAtLocalMidnight(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("Asia/Shanghai is unavailable: %v", err)
	}
	now := time.Now().UTC()
	want := time.Date(now.In(shanghai).Year(), now.In(shanghai).Month(), now.In(shanghai).Day(), 0, 0, 0, 0, shanghai)

	filter := ParseListFilter(url.Values{"window": {"today"}}, shanghai)
	if !filter.Since.Equal(want) {
		t.Fatalf("ParseListFilter(window=today).Since = %s, want %s", filter.Since, want)
	}
	if local := filter.Since.In(shanghai); local.Hour() != 0 || local.Minute() != 0 || local.Second() != 0 {
		t.Fatalf("ParseListFilter(window=today).Since = %s, want local midnight", local)
	}

	rolling := ParseListFilter(url.Values{"window": {"24h"}}, shanghai)
	if delta := rolling.Since.Sub(now.Add(-24 * time.Hour)); delta > time.Minute || delta < -time.Minute {
		t.Fatalf("ParseListFilter(window=24h).Since = %s, want about %s", rolling.Since, now.Add(-24*time.Hour))
	}

	// Analytics pages keep the rolling 24-hour 今天.
	_, analyticsSince := analyticsWindowFor("today")
	if delta := analyticsSince.Sub(now.Add(-24 * time.Hour)); delta > time.Minute || delta < -time.Minute {
		t.Fatalf("analyticsWindowFor(today).Since = %s, want about %s", analyticsSince, now.Add(-24*time.Hour))
	}
}
