package benchmonitor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func smallOptions(t *testing.T) Options {
	t.Helper()
	opts := DefaultOptions(t.TempDir())
	opts.Traces = 30
	opts.Sessions = 3
	opts.StepsPerSession = 10
	return opts
}

func TestSeedDeterministic(t *testing.T) {
	first, err := Seed(smallOptions(t))
	if err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	second, err := Seed(smallOptions(t))
	if err != nil {
		t.Fatalf("Seed() second error = %v", err)
	}
	if first.Hash != second.Hash {
		t.Fatalf("content hash changed between runs: %s vs %s", first.Hash, second.Hash)
	}
	if first.Traces != second.Traces || first.Sessions != second.Sessions || first.Cassettes != second.Cassettes || first.Bytes != second.Bytes {
		t.Fatalf("counts changed between runs: %+v vs %+v", first, second)
	}
}

func TestSeedCounts(t *testing.T) {
	opts := smallOptions(t)
	result, err := Seed(opts)
	if err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	if result.Traces != opts.Traces {
		t.Fatalf("Traces = %d, want %d", result.Traces, opts.Traces)
	}
	if result.Sessions != opts.Sessions {
		t.Fatalf("Sessions = %d, want %d", result.Sessions, opts.Sessions)
	}
	if result.Cassettes != opts.Traces {
		t.Fatalf("Cassettes = %d, want %d", result.Cassettes, opts.Traces)
	}
	if result.Scale != Scale {
		t.Fatalf("Scale = %d, want %d", result.Scale, Scale)
	}
	if result.Bytes <= 0 {
		t.Fatalf("Bytes = %d, want > 0", result.Bytes)
	}

	entries, err := os.ReadDir(filepath.Join(opts.OutputDir, "cassettes"))
	if err != nil {
		t.Fatalf("ReadDir(cassettes) error = %v", err)
	}
	if len(entries) != opts.Traces {
		t.Fatalf("cassette files = %d, want %d", len(entries), opts.Traces)
	}

	// The seed must stay inside its own root.
	rootEntries, err := os.ReadDir(opts.OutputDir)
	if err != nil {
		t.Fatalf("ReadDir(outputDir) error = %v", err)
	}
	for _, entry := range rootEntries {
		switch entry.Name() {
		case "cassettes", "trace_index.sqlite3", "trace_index.secret", "trace_index.keys.json", "trace_index.sqlite3-journal", "trace_index.sqlite3-wal", "trace_index.sqlite3-shm":
		default:
			t.Fatalf("unexpected file in seed root: %s", entry.Name())
		}
	}
}

func TestSeedPostgres(t *testing.T) {
	dsn := os.Getenv("TRAJECTA_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TRAJECTA_TEST_POSTGRES_DSN is not set")
	}
	opts := smallOptions(t)
	opts.Driver = "postgres"
	opts.DSN = dsn
	result, err := Seed(opts)
	if err != nil {
		t.Fatalf("Seed(postgres) error = %v", err)
	}
	if result.Traces != opts.Traces || result.Sessions != opts.Sessions {
		t.Fatalf("unexpected counts: %+v", result)
	}
}

// TestSeedDefaultShape is opt-in: it builds the full 1/100 dataset (18k
// cassettes) and takes tens of seconds, so CI and the short suite skip it.
// Run it with TRAJECTA_BENCH_FULL_SEED=1 when validating the benchmark data.
func TestSeedDefaultShape(t *testing.T) {
	if os.Getenv("TRAJECTA_BENCH_FULL_SEED") == "" {
		t.Skip("TRAJECTA_BENCH_FULL_SEED is not set")
	}
	opts := DefaultOptions(t.TempDir())
	started := time.Now()
	result, err := Seed(opts)
	if err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	if result.Traces != opts.Traces || result.Sessions != opts.Sessions {
		t.Fatalf("unexpected counts: %+v", result)
	}
	t.Logf("seeded %d traces / %d sessions / %d cassettes in %s", result.Traces, result.Sessions, result.Cassettes, time.Since(started))
}
