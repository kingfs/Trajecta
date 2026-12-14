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
	"github.com/kingfs/Trajecta/internal/infra/cassette"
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
	Cache       cacheReport             `json:"cache"`
	Memory      memoryReport            `json:"memory"`
}

type cacheReport struct {
	Hits    int64   `json:"hits"`
	Misses  int64   `json:"misses"`
	HitRate float64 `json:"hit_rate"`
}

type memoryReport struct {
	HeapInuseMB float64 `json:"heap_inuse_mb"`
}

// TestBenchMonitorReport writes internal/benchmonitor/out/latest.json, the
// snapshot `task bench:monitor` compares against baseline.json.
func TestBenchMonitorReport(t *testing.T) {
	if testing.Short() {
		t.Skip("bench report is skipped in -short mode")
	}
	env := newBenchEnv(t, DefaultOptions(t.TempDir()))
	const iterations = 20

	report := benchReport{
		Scale:       Scale,
		SeedSeconds: env.seedTime.Seconds(),
		Endpoints:   map[string]latencyStats{},
	}
	paths := map[string]string{
		"traces_list":   "/api/traces?limit=50&window=7d",
		"trace_detail":  "/api/traces/" + env.traceID,
		"session_steps": "/api/sessions/" + env.session + "/steps",
		"sessions_list": "/api/sessions?limit=50&window=7d",
		"overview":      "/api/overview?window=30d&sections=traffic",
	}
	for name, path := range paths {
		report.Endpoints[name] = measure(t, env, path, iterations)
	}

	// A short concurrent phase, because the cache and the RSS budget are about
	// the shared reader under load, not a serial loop.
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

	stats := cassette.Shared().Stats()
	total := stats.Hits + stats.Misses
	hitRate := 0.0
	if total > 0 {
		hitRate = float64(stats.Hits) / float64(total)
	}
	report.Cache = cacheReport{Hits: stats.Hits, Misses: stats.Misses, HitRate: hitRate}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	report.Memory = memoryReport{HeapInuseMB: float64(mem.HeapInuse) / (1 << 20)}
	if total > 0 && hitRate < 0.80 {
		t.Fatalf("cassette cache hit rate = %.2f, want >= 0.80 (hits=%d misses=%d)", hitRate, stats.Hits, stats.Misses)
	}
	if report.Memory.HeapInuseMB >= 512 {
		t.Fatalf("heap in use = %.1f MB, want < 512 MB", report.Memory.HeapInuseMB)
	}

	// The report is machine-specific (these are wall-clock latencies), so a
	// plain `go test ./...` must not leave one behind for TestBaselineBudget to
	// compare against on a differently sized runner. Only the dedicated
	// `task bench:monitor` (which sets the env) writes it.
	if os.Getenv("TRAJECTA_BENCH_MONITOR") == "1" {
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

func smallBenchOptions(tb testing.TB) Options {
	tb.Helper()
	opts := DefaultOptions(tb.TempDir())
	opts.Traces = 2_000
	opts.Sessions = 20
	opts.StepsPerSession = 100
	return opts
}
