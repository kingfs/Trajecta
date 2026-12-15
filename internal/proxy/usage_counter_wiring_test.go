package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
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

	server := proxyForUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	// The alias is rewritten to /tokenize before routing; the counter records
	// the call even when no upstream declares the surface.
	response, err := http.Get(server.URL + "/v1/tokenize")
	if err != nil {
		t.Fatalf("GET /v1/tokenize: %v", err)
	}
	_ = response.Body.Close()

	// Ollama's `/api/show` is compatibility surface too; the count happens
	// before the local model-detail handler runs.
	response, err = http.Post(server.URL+"/api/show", "application/json", strings.NewReader(`{"model":"gpt-5"}`))
	if err != nil {
		t.Fatalf("POST /api/show: %v", err)
	}
	_ = response.Body.Close()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := usagecounter.Flush(context.Background(), st, usagecounter.Default); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	for pattern, want := range map[string]int{"proxy.tokenize": 1, "ollama.show": 1} {
		got := deprecatedUsageCount(t, st, pattern, time.Now().UTC().Add(-24*time.Hour))
		if got != want {
			t.Fatalf("usage count(%s) = %d, want %d", pattern, got, want)
		}
	}
}
