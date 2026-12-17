package benchmonitor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// regressionThreshold is the relative slowdown that blocks a change. The gate
// is "20% worse than the recorded baseline" rather than an absolute millisecond
// budget, because machine speed varies.
const regressionThreshold = 1.20

type baselineFile struct {
	Scale      int    `json:"scale"`
	RecordedAt string `json:"recorded_at"`
	Endpoints  map[string]struct {
		P50Ms float64 `json:"p50_ms"`
		P95Ms float64 `json:"p95_ms"`
	} `json:"endpoints"`
}

func loadBaseline(t *testing.T) baselineFile {
	t.Helper()
	raw, err := os.ReadFile("baseline.json")
	if err != nil {
		t.Fatalf("read baseline.json: %v", err)
	}
	var baseline baselineFile
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatalf("decode baseline.json: %v", err)
	}
	return baseline
}

// TestBaselineShape always runs: the committed baseline must describe the five
// endpoints with records to compare against.
func TestBaselineShape(t *testing.T) {
	baseline := loadBaseline(t)
	if baseline.Scale != Scale {
		t.Fatalf("baseline scale = %d, want %d", baseline.Scale, Scale)
	}
	if baseline.RecordedAt == "" {
		t.Fatal("baseline recorded_at is empty")
	}
	if len(baseline.Endpoints) != 5 {
		t.Fatalf("baseline endpoints = %d, want 5", len(baseline.Endpoints))
	}
	for name, endpoint := range baseline.Endpoints {
		if endpoint.P95Ms <= 0 || endpoint.P50Ms <= 0 {
			t.Fatalf("baseline %s has non-positive latency: %+v", name, endpoint)
		}
		if endpoint.P50Ms > endpoint.P95Ms {
			t.Fatalf("baseline %s p50 %.3f > p95 %.3f", name, endpoint.P50Ms, endpoint.P95Ms)
		}
	}
}

// TestBaselineBudget compares the latest bench:monitor report against the
// committed baseline. A relative slowdown above 20% fails.
//
// It only runs in the dedicated, serial `task bench:monitor:gate`, which sets
// TRAJECTA_BENCH_MONITOR. Latency is wall-clock and the committed baseline was
// recorded on one machine, so comparing it inside a plain `go test ./...` (or on
// any differently sized runner) would fail or pass by hardware rather than by a
// regression; the 20% gate is meaningful only against the machine that recorded
// the baseline.
func TestBaselineBudget(t *testing.T) {
	if os.Getenv("TRAJECTA_BENCH_MONITOR") != "1" {
		t.Skip("perf budget is a serial gate; run `task bench:monitor:gate`")
	}
	raw, err := os.ReadFile(filepath.Join("out", "latest.json"))
	if os.IsNotExist(err) {
		t.Skip("no out/latest.json; run `task bench:monitor` first")
	}
	if err != nil {
		t.Fatalf("read out/latest.json: %v", err)
	}
	var latest benchReport
	if err := json.Unmarshal(raw, &latest); err != nil {
		t.Fatalf("decode out/latest.json: %v", err)
	}
	baseline := loadBaseline(t)
	if latest.Scale != baseline.Scale {
		t.Fatalf("report scale = %d, baseline scale = %d", latest.Scale, baseline.Scale)
	}

	for name, endpoint := range latest.Endpoints {
		recorded, ok := baseline.Endpoints[name]
		if !ok {
			t.Fatalf("endpoint %s is missing from baseline.json", name)
		}
		limit := recorded.P95Ms * regressionThreshold
		if endpoint.P95Ms > limit {
			t.Errorf("%s p95 = %.3fms, baseline %.3fms, limit %.3fms (%.0f%% worse); regenerate the baseline only for an accepted regression, and explain why in the PR",
				name, endpoint.P95Ms, recorded.P95Ms, limit, (endpoint.P95Ms/recorded.P95Ms-1)*100)
		}
	}
}
