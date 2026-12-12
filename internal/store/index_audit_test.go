package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestIndexCountBaseline pins the number of indexes on `logs` in the SQLite
// schema. The Postgres baseline is 9; changing either schema must update this
// test and docs/POSTGRES_OPERATIONS.md together (Task 1.20).
func TestIndexCountBaseline(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	source, err := os.ReadFile(filepath.Join(filepath.Dir(file), "sqlite_schema.go"))
	if err != nil {
		t.Fatalf("read sqlite schema: %v", err)
	}
	var names []string
	for _, line := range strings.Split(string(source), "\n") {
		if !strings.Contains(line, " ON logs") {
			continue
		}
		start := strings.Index(line, "INDEX IF NOT EXISTS ")
		if start < 0 {
			continue
		}
		rest := line[start+len("INDEX IF NOT EXISTS "):]
		name := strings.TrimSpace(strings.Fields(rest)[0])
		names = append(names, name)
	}
	if len(names) != 6 {
		t.Fatalf("logs index count = %d (%v), want the 6-index baseline; update docs/POSTGRES_OPERATIONS.md and this test together", len(names), names)
	}
}
