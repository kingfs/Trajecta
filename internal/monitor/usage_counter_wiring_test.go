package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/usagecounter"
)

// deprecatedUsageCount reads the rows Flush wrote for one pattern. The counters'
// read command belongs to P-22, so this wiring test reads system_events itself.
func deprecatedUsageCount(t *testing.T, st *store.Store, pattern string, since time.Time) int {
	t.Helper()
	page, err := st.ListSystemEvents(store.SystemEventFilter{
		Category: "usage",
		Source:   "usage_counter",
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

func TestDeprecatedUsageCounter(t *testing.T) {
	previous := usagecounter.Default
	usagecounter.Default = usagecounter.New()
	t.Cleanup(func() { usagecounter.Default = previous })

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)
	for _, request := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/xir/structure"},
		{http.MethodGet, "/api/resources"},
		{http.MethodPost, "/api/resources/backfill"},
	} {
		req := httptest.NewRequest(request.method, request.path, nil)
		mux.ServeHTTP(httptest.NewRecorder(), req)
	}
	if err := usagecounter.Flush(context.Background(), st, usagecounter.Default); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	for pattern, want := range map[string]int{
		"api.xir.structure":      1,
		"api.resources":          1,
		"api.resources.backfill": 1,
	} {
		got := deprecatedUsageCount(t, st, pattern, time.Now().UTC().Add(-24*time.Hour))
		if got != want {
			t.Fatalf("usage count(%s) = %d, want %d", pattern, got, want)
		}
	}
}
