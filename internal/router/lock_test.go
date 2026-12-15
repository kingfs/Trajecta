package router

import (
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/xir"
)

// TestExpectedCostAllowsConcurrentReaders pins the reason the cost comparison
// no longer serialises concurrent selects: expectedCost must be able to run
// while another goroutine holds the target's read lock. If it took the write
// lock, this call would block until the timeout.
func TestExpectedCostAllowsConcurrentReaders(t *testing.T) {
	rtr := explainTestRouter(t,
		explainTestTarget("alpha", 100, "https://alpha.example/v1", "chat_completions", "gpt-5"),
	)
	targets := rtr.Targets()
	if len(targets) == 0 {
		t.Fatal("router has no targets")
	}
	target := targets[0]
	features := RequestFeatures{ModelName: "gpt-5", EstPromptTokens: 128}

	target.mu.RLock()
	done := make(chan struct{})
	go func() {
		_ = rtr.expectedCost(target, features)
		close(done)
	}()
	select {
	case <-done:
		target.mu.RUnlock()
	case <-time.After(2 * time.Second):
		// Release the read lock so the blocked implementation can finish, then
		// report the failure.
		target.mu.RUnlock()
		t.Fatal("expectedCost blocked while another reader held mu.RLock; it must take a read lock, not the write lock")
	}
}

// TestSelectConcurrentReadWrite runs selects while another goroutine mutates a
// target's counters; -race turns any unsynchronised access into a failure.
func TestSelectConcurrentReadWrite(t *testing.T) {
	for _, engine := range []string{"legacy", "route"} {
		t.Run(engine, func(t *testing.T) {
			rtr := explainTestRouter(t,
				explainTestTarget("alpha", 100, "https://alpha.example/v1", "chat_completions", "gpt-5"),
				explainTestTarget("beta", 50, "https://beta.example/v1", "chat_completions", "gpt-5"),
			)
			rtr.planEngine = engine
			targets := rtr.Targets()
			if len(targets) == 0 {
				t.Fatal("router has no targets")
			}
			features := RequestFeatures{
				ModelName:       "gpt-5",
				EstPromptTokens: 128,
				Protocol:        xir.ProtocolChatCompletions,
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
				rtr.pick(targets, features)
			}
			wg.Wait()
		})
	}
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
