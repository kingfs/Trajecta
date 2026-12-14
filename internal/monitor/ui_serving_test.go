package monitor

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// requireBuiltUI skips embed-dependent serving tests when the checkout carries
// only the placeholder index.html. The dist directory is build output (see
// Taskfile ui:build); CI builds it before go test, and a local checkout builds
// it with `cd web/monitor-ui && bun run build`.
//
// The assets directory is part of the check on purpose: a committed index.html
// that still names hashed assets which were never built (the shape a stray
// build artifact committed by hand leaves behind) must skip, not fail every Go
// test run with a 404 on an asset this checkout never had.
func requireBuiltUI(t *testing.T) {
	t.Helper()
	index, err := fs.ReadFile(uiFS, "ui/dist/index.html")
	if err != nil || !strings.Contains(string(index), `<div id="root">`) {
		t.Skip("embedded Monitor UI is the placeholder build; run `cd web/monitor-ui && bun run build`")
	}
	if assets, err := fs.ReadDir(uiFS, "ui/dist/assets"); err != nil || len(assets) == 0 {
		t.Skip("embedded Monitor UI has an index.html but no built assets; run `cd web/monitor-ui && bun run build`")
	}
}

// The console white-screened after a UI rebuild when a browser held a cached
// pre-rebuild index.html: the old hashed asset names no longer exist in the
// new embed, and the SPA fallback answered those module-script requests with
// index.html (200, text/html), which the browser rejects on MIME type. These
// tests pin the serving contract that prevents it: the entry point is always
// revalidated, hashed assets are immutable, and a missing asset is a 404.

func TestEmbeddedIndexIsNotCacheable(t *testing.T) {
	t.Parallel()

	handler := appHandler()
	for _, route := range []string{"/", "/overview", "/traces/example-trace"} {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", route, rr.Code)
		}
		if got := rr.Header().Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s Cache-Control = %q, want no-cache", route, got)
		}
	}
}

func TestEmbeddedHashedAssetsAreImmutable(t *testing.T) {
	t.Parallel()
	requireBuiltUI(t)

	entries, err := fs.ReadDir(uiFS, "ui/dist/assets")
	if err != nil {
		t.Fatalf("read embedded assets: %v", err)
	}
	var name string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".js") {
			name = e.Name()
			break
		}
	}
	if name == "" {
		t.Fatal("no embedded .js asset found")
	}

	handler := appHandler()
	req := httptest.NewRequest(http.MethodGet, "/assets/"+name, nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("/assets/%s status = %d, want 200", name, rr.Code)
	}
	if got := rr.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("/assets/%s Cache-Control = %q, want immutable", name, got)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("/assets/%s Content-Type = %q, want javascript", name, ct)
	}
}

func TestMissingAssetIs404NotIndexFallback(t *testing.T) {
	t.Parallel()

	handler := appHandler()
	// A plausible stale hash from a previous build, and a plain missing file.
	for _, path := range []string{"/assets/index-00000000.js", "/assets/index-00000000.css"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404 (SPA fallback must not answer missing assets with HTML)", path, rr.Code)
		}
		if ct := rr.Header().Get("Content-Type"); strings.Contains(ct, "text/html") {
			t.Fatalf("%s Content-Type = %q, want non-HTML 404", path, ct)
		}
	}
}

func TestSPAFallbackStillServesIndexForRoutes(t *testing.T) {
	t.Parallel()
	requireBuiltUI(t)

	handler := appHandler()
	// Extensionless client routes keep the index fallback, including model
	// names with dots and escaped slashes.
	for _, route := range []string{"/channels/abc", "/models/dev%2Fgpt-5.5", "/upstreams/42"} {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", route, rr.Code)
		}
		if !strings.Contains(rr.Body.String(), `<div id="root"></div>`) {
			t.Fatalf("%s did not return the monitor index", route)
		}
	}
}
