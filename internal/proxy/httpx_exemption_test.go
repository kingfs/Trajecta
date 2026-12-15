package proxy

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDataPlaneExemption pins the structural half of the data-plane exemption:
// internal/proxy does not depend on internal/platform/httpx (whose timeout and
// retry policy is the opposite of what streaming needs), and a non-retryable
// upstream 400 reaches the client after exactly one call. The streaming
// properties themselves are covered by TestForwardedStreamReachesTheClientAsItIsProduced,
// and the per-request channel proxy override by
// TestChannelProxyRoutesOnlyThatChannelsTraffic.
func TestDataPlaneExemption(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s) error = %v", dir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("ReadFile(%s) error = %v", name, err)
		}
		if strings.Contains(string(content), "internal/platform/httpx") {
			t.Fatalf("%s imports the shared HTTP client; the data plane must stay out of it", name)
		}
	}

	var upstreamCalls int32
	server := proxyForUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"bad request"}}`)
	}))

	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want the upstream 400", response.StatusCode)
	}
	// A non-retryable upstream status reaches the client after exactly one
	// call. (The proxy's own failover only retries retryable statuses across
	// candidate targets; the shared httpx client never sees this request.)
	if got := atomic.LoadInt32(&upstreamCalls); got != 1 {
		t.Fatalf("upstream calls = %d, want 1", got)
	}
}
