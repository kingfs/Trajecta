package benchmonitor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDistribution(t *testing.T) {
	opts := smallOptions(t)
	if _, err := Seed(opts); err != nil {
		t.Fatalf("Seed() error = %v", err)
	}

	sizes, err := CollectCassetteSizes(filepath.Join(opts.OutputDir, "cassettes"))
	if err != nil {
		t.Fatalf("CollectCassetteSizes() error = %v", err)
	}
	if len(sizes) != opts.Traces {
		t.Fatalf("cassette count = %d, want %d", len(sizes), opts.Traces)
	}

	steps := make([]int, opts.Sessions)
	for index := range steps {
		steps[index] = opts.StepsPerSession
	}
	distribution := ComputeDistribution(sizes, steps)
	if distribution.Cassette.Count != opts.Traces {
		t.Fatalf("Cassette.Count = %d, want %d", distribution.Cassette.Count, opts.Traces)
	}
	if distribution.Cassette.P50 <= 0 || distribution.Cassette.P95 <= 0 || distribution.Cassette.Max <= 0 {
		t.Fatalf("cassette sizes are not positive: %+v", distribution.Cassette)
	}
	if distribution.Cassette.P50 > distribution.Cassette.P95 {
		t.Fatalf("p50 %d > p95 %d", distribution.Cassette.P50, distribution.Cassette.P95)
	}
	if distribution.StepsPerSession.P99 != opts.StepsPerSession {
		t.Fatalf("p99 steps = %d, want %d", distribution.StepsPerSession.P99, opts.StepsPerSession)
	}
	if distribution.Scale != Scale {
		t.Fatalf("Scale = %d, want %d", distribution.Scale, Scale)
	}

	path := filepath.Join(t.TempDir(), "distribution.json")
	if err := WriteDistribution(path, distribution); err != nil {
		t.Fatalf("WriteDistribution() error = %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Fatalf("distribution.json was not written: %v", err)
	}
}

// TestWriteDistribution is opt-in and rewrites the committed
// distribution.json from the full 1/100 dataset.
func TestWriteDistribution(t *testing.T) {
	if os.Getenv("TRAJECTA_BENCH_FULL_SEED") == "" {
		t.Skip("TRAJECTA_BENCH_FULL_SEED is not set")
	}
	opts := DefaultOptions(t.TempDir())
	if _, err := Seed(opts); err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	sizes, err := CollectCassetteSizes(filepath.Join(opts.OutputDir, "cassettes"))
	if err != nil {
		t.Fatalf("CollectCassetteSizes() error = %v", err)
	}
	steps := make([]int, opts.Sessions)
	for index := range steps {
		steps[index] = opts.StepsPerSession
	}
	distribution := ComputeDistribution(sizes, steps)
	if err := WriteDistribution("distribution.json", distribution); err != nil {
		t.Fatalf("WriteDistribution() error = %v", err)
	}
	t.Logf("wrote distribution: %+v", distribution)
}
