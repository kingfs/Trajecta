package monitor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/usagecounter"
)

func TestDeprecatedUsage(t *testing.T) {
	usagecounter.Default = usagecounter.New()
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)
	for _, path := range []string{"/api/xir/structure", "/api/resources"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		mux.ServeHTTP(httptest.NewRecorder(), req)
	}
	if err := usagecounter.Flush(context.Background(), st, usagecounter.Default); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	for pattern, want := range map[string]int{"api.xir.structure": 1, "api.resources": 1} {
		got, err := usagecounter.CountSince(st, pattern, time.Now().UTC().Add(-24*time.Hour))
		if err != nil {
			t.Fatalf("CountSince(%s) error = %v", pattern, err)
		}
		if got != want {
			t.Fatalf("CountSince(%s) = %d, want %d", pattern, got, want)
		}
	}
}
