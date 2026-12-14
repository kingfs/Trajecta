package proxy

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/usagecounter"
)

func TestDeprecatedUsage(t *testing.T) {
	usagecounter.Default = usagecounter.New()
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

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := usagecounter.Flush(context.Background(), st, usagecounter.Default); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}
	count, err := usagecounter.CountSince(st, "proxy.tokenize", time.Now().UTC().Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("CountSince() error = %v", err)
	}
	if count != 1 {
		t.Fatalf("CountSince(proxy.tokenize) = %d, want 1", count)
	}
}
