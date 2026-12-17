package benchmonitor

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/store"
)

type benchEnv struct {
	server   *httptest.Server
	client   *http.Client
	traceID  string
	session  string
	seedTime time.Duration
}

func newBenchEnv(tb testing.TB, opts Options) *benchEnv {
	tb.Helper()
	started := time.Now()
	result, err := Seed(opts)
	if err != nil {
		tb.Fatalf("Seed() error = %v", err)
	}
	seedTime := time.Since(started)

	driver := opts.Driver
	if driver == "" {
		driver = "sqlite"
	}
	dsn := opts.DSN
	if driver == "sqlite" {
		dsn = filepath.Join(opts.OutputDir, "trace_index.sqlite3")
	}
	st, err := store.NewWithDatabase(opts.OutputDir, driver, dsn, 4, 4)
	if err != nil {
		tb.Fatalf("open seeded store: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })

	mux := http.NewServeMux()
	monitor.RegisterRoutes(mux, st, monitor.RouteOptions{MonitorAuthVerifier: auth.AllowAnonymousForTest()})
	server := httptest.NewServer(mux)
	tb.Cleanup(server.Close)

	env := &benchEnv{server: server, client: server.Client(), session: "bench-session-000", seedTime: seedTime}
	env.client.Timeout = 60 * time.Second

	traces := env.getJSON(tb, "/api/traces?limit=1")
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(traces, &list); err != nil {
		tb.Fatalf("decode trace list: %v", err)
	}
	if len(list.Items) == 0 {
		tb.Fatalf("seeded store returned no traces")
	}
	env.traceID = list.Items[0].ID
	tb.Logf("seeded %d traces / %d sessions in %s", result.Traces, result.Sessions, seedTime)
	return env
}

func (e *benchEnv) getJSON(tb testing.TB, path string) []byte {
	tb.Helper()
	body, status, err := e.get(path)
	if err != nil {
		tb.Fatalf("GET %s: %v", path, err)
	}
	if status != http.StatusOK {
		tb.Fatalf("GET %s = %d", path, status)
	}
	return body
}

func (e *benchEnv) get(path string) ([]byte, int, error) {
	response, err := e.client.Get(e.server.URL + path)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	return body, response.StatusCode, err
}

type latencyStats struct {
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	MaxMs float64 `json:"max_ms"`
	Count int     `json:"count"`
}

func measure(tb testing.TB, env *benchEnv, path string, iterations int) latencyStats {
	tb.Helper()
	samples := make([]float64, 0, iterations)
	for index := 0; index < iterations; index++ {
		started := time.Now()
		_, status, err := env.get(path)
		if err != nil {
			tb.Fatalf("GET %s: %v", path, err)
		}
		if status != http.StatusOK {
			tb.Fatalf("GET %s = %d", path, status)
		}
		samples = append(samples, float64(time.Since(started).Microseconds())/1000.0)
	}
	sort.Float64s(samples)
	return latencyStats{
		P50Ms: percentile(samples, 0.50),
		P95Ms: percentile(samples, 0.95),
		MaxMs: samples[len(samples)-1],
		Count: len(samples),
	}
}

func percentile(sorted []float64, fraction float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	index := int(float64(len(sorted)-1) * fraction)
	return sorted[index]
}

type benchReport struct {
	Scale       int                     `json:"scale"`
	SeedSeconds float64                 `json:"seed_seconds"`
	Endpoints   map[string]latencyStats `json:"endpoints"`
	Memory      memoryReport            `json:"memory"`
}

type memoryReport struct {
	HeapInuseMB float64 `json:"heap_inuse_mb"`
}

type endpointPath struct {
	name string
	path string
}

// benchEndpoints lists the five Monitor reads under the same relative windows
// the console uses. Session steps and trace detail are session/trace scoped.
func benchEndpoints(env *benchEnv) []endpointPath {
	return []endpointPath{
		{name: "traces_list", path: "/api/traces?limit=50&window=7d"},
		{name: "trace_detail", path: "/api/traces/" + env.traceID},
		{name: "session_steps", path: "/api/sessions/" + env.session + "/steps"},
		{name: "sessions_list", path: "/api/sessions?limit=50&window=7d"},
		{name: "overview", path: "/api/overview?window=30d&sections=traffic"},
	}
}

// TestBenchMonitorSmoke keeps the read paths alive in the ordinary test suite
// on a small dataset. It also asserts that the windowed endpoints actually see
// seeded rows: a fixed timestamp anchor would make them measure empty
// responses once the anchor aged out of the window.
func TestBenchMonitorSmoke(t *testing.T) {
	env := newBenchEnv(t, smokeOptions(t))
	for _, endpoint := range benchEndpoints(env) {
		body := env.getJSON(t, endpoint.path)
		switch endpoint.name {
		case "traces_list":
			var list struct {
				Total int `json:"total"`
			}
			if err := json.Unmarshal(body, &list); err != nil {
				t.Fatalf("decode %s: %v", endpoint.name, err)
			}
			if list.Total == 0 {
				t.Fatalf("%s returned no traces under window=7d; the seed anchor is outside the window", endpoint.name)
			}
		case "sessions_list":
			var list struct {
				Total int `json:"total"`
			}
			if err := json.Unmarshal(body, &list); err != nil {
				t.Fatalf("decode %s: %v", endpoint.name, err)
			}
			if list.Total == 0 {
				t.Fatalf("%s returned no sessions under window=7d; the seed anchor is outside the window", endpoint.name)
			}
		case "overview":
			var overview struct {
				Summary struct {
					RequestCount int `json:"request_count"`
				} `json:"summary"`
			}
			if err := json.Unmarshal(body, &overview); err != nil {
				t.Fatalf("decode %s: %v", endpoint.name, err)
			}
			if overview.Summary.RequestCount == 0 {
				t.Fatalf("%s counted no requests under window=30d; the seed anchor is outside the window", endpoint.name)
			}
		}
	}
}

// TestBenchMonitorReport writes internal/benchmonitor/out/latest.json, the
// snapshot `task bench:monitor` compares against baseline.json. The full 1/100
// dataset costs tens of seconds, so only the dedicated task (which sets the
// env) runs it; the ordinary suite runs TestBenchMonitorSmoke instead.
func TestBenchMonitorReport(t *testing.T) {
	if testing.Short() {
		t.Skip("bench report is skipped in -short mode")
	}
	if os.Getenv("TRAJECTA_BENCH_MONITOR") != "1" {
		t.Skip("full bench report is opt-in; run `task bench:monitor`")
	}
	env := newBenchEnv(t, DefaultOptions(t.TempDir()))
	const iterations = 50

	report := benchReport{
		Scale:       Scale,
		SeedSeconds: env.seedTime.Seconds(),
		Endpoints:   map[string]latencyStats{},
	}
	for _, endpoint := range benchEndpoints(env) {
		report.Endpoints[endpoint.name] = measure(t, env, endpoint.path, iterations)
	}

	// A short concurrent phase, because the RSS budget is about the streaming
	// read path under load, not a serial loop. The Monitor's trace reads go
	// through cassette.Source (prelude + per-section streaming), not the old
	// whole-file reader cache, so there is no cache hit-rate gate: the cache
	// stats reported here would always be zero and are deliberately omitted.
	var wg sync.WaitGroup
	for worker := 0; worker < 20; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for repeat := 0; repeat < 3; repeat++ {
				if _, status, err := env.get("/api/traces/" + env.traceID); err != nil || status != http.StatusOK {
					t.Errorf("concurrent detail: status=%d err=%v", status, err)
					return
				}
			}
		}()
	}
	wg.Wait()

	// Collect first so the budget reflects retained heap, not whatever garbage
	// happens to be waiting for the next GC.
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	report.Memory = memoryReport{HeapInuseMB: float64(mem.HeapInuse) / (1 << 20)}
	if report.Memory.HeapInuseMB >= 512 {
		t.Fatalf("heap in use = %.1f MB, want < 512 MB", report.Memory.HeapInuseMB)
	}

	// The report is machine-specific (these are wall-clock latencies), so only
	// the dedicated task writes it; the env gate above keeps a different-sized
	// runner from comparing its numbers against this baseline.
	if err := os.MkdirAll("out", 0o755); err != nil {
		t.Fatalf("create out directory: %v", err)
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatalf("encode report: %v", err)
	}
	if err := os.WriteFile(filepath.Join("out", "latest.json"), append(encoded, '\n'), 0o644); err != nil {
		t.Fatalf("write report: %v", err)
	}
	t.Logf("bench report: %+v", report.Endpoints)
}

func BenchmarkTracesList(b *testing.B) {
	env := newBenchEnv(b, smallBenchOptions(b))
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		if _, status, err := env.get("/api/traces?limit=50&window=7d"); err != nil || status != http.StatusOK {
			b.Fatalf("GET traces: status=%d err=%v", status, err)
		}
	}
}

func BenchmarkTraceDetail(b *testing.B) {
	env := newBenchEnv(b, smallBenchOptions(b))
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		if _, status, err := env.get("/api/traces/" + env.traceID); err != nil || status != http.StatusOK {
			b.Fatalf("GET detail: status=%d err=%v", status, err)
		}
	}
}

func BenchmarkSessionSteps(b *testing.B) {
	env := newBenchEnv(b, smallBenchOptions(b))
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		if _, status, err := env.get("/api/sessions/" + env.session + "/steps"); err != nil || status != http.StatusOK {
			b.Fatalf("GET steps: status=%d err=%v", status, err)
		}
	}
}

func BenchmarkOverview(b *testing.B) {
	env := newBenchEnv(b, smallBenchOptions(b))
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		if _, status, err := env.get("/api/overview?window=30d&sections=traffic"); err != nil || status != http.StatusOK {
			b.Fatalf("GET overview: status=%d err=%v", status, err)
		}
	}
}

func smokeOptions(tb testing.TB) Options {
	tb.Helper()
	opts := DefaultOptions(tb.TempDir())
	opts.Traces = 300
	opts.Sessions = 30
	opts.StepsPerSession = 10
	return opts
}

func smallBenchOptions(tb testing.TB) Options {
	tb.Helper()
	opts := DefaultOptions(tb.TempDir())
	opts.Traces = 2_000
	opts.Sessions = 20
	opts.StepsPerSession = 100
	return opts
}
