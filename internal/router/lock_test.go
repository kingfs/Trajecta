package router

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// TestExpectedCostUsesReadLock pins the reason the cost comparison no longer
// serialises concurrent selects: expectedCost takes a read lock and works from
// one snapshot of the target's counters.
func TestExpectedCostUsesReadLock(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	source, err := os.ReadFile(strings.ReplaceAll(file, "lock_test.go", "router.go"))
	if err != nil {
		t.Fatalf("read router.go: %v", err)
	}
	start := strings.Index(string(source), "func (r *Router) expectedCost(")
	if start < 0 {
		t.Fatal("expectedCost not found")
	}
	body := string(source)[start:]
	if end := strings.Index(body, "\nfunc "); end > 0 {
		body = body[:end]
	}
	if !strings.Contains(body, "target.mu.RLock()") {
		t.Fatal("expectedCost does not take the read lock")
	}
	if strings.Contains(body, "target.mu.Lock()") {
		t.Fatal("expectedCost still takes a write lock")
	}
}

// TestSelectConcurrentReadWrite runs selects while another goroutine mutates a
// target's counters; -race turns any unsynchronised access into a failure.
func TestSelectConcurrentReadWrite(t *testing.T) {
	rtr := explainTestRouter(t,
		explainTestTarget("alpha", 100, "https://alpha.example/v1", "chat_completions", "gpt-5"),
		explainTestTarget("beta", 50, "https://beta.example/v1", "chat_completions", "gpt-5"),
	)
	targets := rtr.Targets()
	if len(targets) == 0 {
		t.Fatal("router has no targets")
	}
	const iterations = 500
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for index := 0; index < iterations; index++ {
			targets[0].mu.Lock()
			targets[0].ttftFastMs = float64(index % 900)
			targets[0].inflight = int64(index % 4)
			targets[0].mu.Unlock()
		}
	}()
	for index := 0; index < iterations; index++ {
		rtr.pick(targets, RequestFeatures{ModelName: "gpt-5", EstPromptTokens: 128})
	}
	wg.Wait()
}

// BenchmarkSelect is the concurrency probe referenced by Task 3.43. Run with
// -race for the contention check.
func BenchmarkSelect(b *testing.B) {
	rtr := explainTestRouter(b,
		explainTestTarget("alpha", 100, "https://alpha.example/v1", "chat_completions", "gpt-5"),
		explainTestTarget("beta", 50, "https://beta.example/v1", "chat_completions", "gpt-5"),
	)
	targets := rtr.Targets()
	features := RequestFeatures{ModelName: "gpt-5", EstPromptTokens: 128, RequestBytes: 512}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			rtr.pick(targets, features)
		}
	})
}
