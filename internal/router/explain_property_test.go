package router

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/pkg/session"
)

// randomExplainTargets builds a random candidate set: 1-5 chat targets, the
// first always enabled, random priority, weight and enabled flag.
func randomExplainTargets(rng *rand.Rand) []config.UpstreamTargetConfig {
	count := 1 + rng.Intn(5)
	targets := make([]config.UpstreamTargetConfig, 0, count)
	for index := 0; index < count; index++ {
		// At least one target must be enabled or New() refuses to build.
		enabled := index == 0 || rng.Intn(10) > 1
		target := explainTestTarget(
			fmt.Sprintf("target-%d", index),
			rng.Intn(200),
			fmt.Sprintf("https://t%d.example/v1", index),
			"chat_completions",
			"gpt-5",
		)
		target.Enabled = &enabled
		target.Weight = float64(1 + rng.Intn(5))
		targets = append(targets, target)
	}
	return targets
}

// TestExplainProperty runs the inspector against 1,000 random candidate sets:
// every set has at least one enabled target serving the requested model, so
// Explain must succeed and choose one of the plan's selectable candidates.
func TestExplainProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for iteration := 0; iteration < 1000; iteration++ {
		targets := randomExplainTargets(rng)
		rtr := explainTestRouter(t, targets...)
		result := rtr.Explain(ExplainRequest{
			RawPath: "/v1/chat/completions",
			Body:    []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
		})
		if result.Error != "" {
			t.Fatalf("iteration %d: Explain() error = %q", iteration, result.Error)
		}
		selected := result.Result.Plan.SelectedRouteTargetID
		if selected == "" {
			t.Fatalf("iteration %d: Explain selected no target for an enabled candidate set", iteration)
		}
		found := false
		for _, candidate := range result.Result.Candidates {
			if candidate.Selectable && candidate.RouteTargetID == selected {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("iteration %d: selected %q is not a selectable candidate (%+v)", iteration, selected, result.Result.Candidates)
		}
	}
}

// TestExplainDegenerateCandidateSets pins the empty and all-disabled pools: an
// empty router must explain without naming a target, and a pool whose only
// target is disabled must be rejected by the constructor instead of producing a
// half-built router.
func TestExplainDegenerateCandidateSets(t *testing.T) {
	rtr, err := New(&config.Config{})
	if err != nil {
		t.Fatalf("New(empty) error = %v", err)
	}
	result := rtr.Explain(ExplainRequest{RawPath: "/v1/chat/completions", Body: []byte(`{"model":"gpt-5"}`)})
	if result.Result.Plan.SelectedRouteTargetID != "" {
		t.Fatalf("empty router selected %q", result.Result.Plan.SelectedRouteTargetID)
	}
	if result.Error == "" {
		t.Fatal("empty router Explain() returned no error, want an explicable failure")
	}

	disabled := false
	target := explainTestTarget("disabled", 10, "https://disabled.example/v1", "chat_completions", "gpt-5")
	target.Enabled = &disabled
	if _, err := New(&config.Config{Upstreams: []config.UpstreamTargetConfig{target}}); err == nil {
		t.Fatal("New() accepted an all-disabled upstream pool")
	}
}

// TestExplainScoreRankingInvariant checks the inspector's cost ordering: every
// selectable candidate gets a unique, contiguous 1-based rank, every filtered
// candidate stays unranked (0), and the selected target is the rank-1 candidate
// under the deterministic first_available policy.
func TestExplainScoreRankingInvariant(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for iteration := 0; iteration < 500; iteration++ {
		targets := randomExplainTargets(rng)
		rtr := explainTestRouter(t, targets...)
		result := rtr.Explain(ExplainRequest{
			RawPath: "/v1/chat/completions",
			Body:    []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
		})
		if result.Error != "" {
			t.Fatalf("iteration %d: Explain() error = %q", iteration, result.Error)
		}
		selected := result.Result.Plan.SelectedRouteTargetID
		if selected == "" {
			t.Fatalf("iteration %d: Explain selected no target for an enabled candidate set", iteration)
		}
		ranks := make(map[int]string)
		selectedRank := 0
		selectable := 0
		for _, candidate := range result.Result.Candidates {
			if !candidate.Selectable {
				if candidate.Rank != 0 {
					t.Fatalf("iteration %d: filtered candidate %q has rank %d, want 0", iteration, candidate.CandidateID, candidate.Rank)
				}
				continue
			}
			selectable++
			if candidate.Rank <= 0 {
				t.Fatalf("iteration %d: selectable candidate %q has no rank", iteration, candidate.CandidateID)
			}
			if previous, duplicate := ranks[candidate.Rank]; duplicate {
				t.Fatalf("iteration %d: candidates %q and %q share rank %d", iteration, previous, candidate.CandidateID, candidate.Rank)
			}
			ranks[candidate.Rank] = candidate.CandidateID
			if candidate.RouteTargetID == selected {
				selectedRank = candidate.Rank
			}
		}
		for rank := 1; rank <= selectable; rank++ {
			if _, ok := ranks[rank]; !ok {
				t.Fatalf("iteration %d: ranks are not contiguous 1..%d: %+v", iteration, selectable, ranks)
			}
		}
		if selectedRank != 1 {
			t.Fatalf("iteration %d: selected %q has rank %d, want 1", iteration, selected, selectedRank)
		}
	}
}

// TestExplainDoesNotConsultStickyBindings pins the dry run's sticky contract:
// a session bound to an expensive target still explains from cost alone, and
// Explain never reads, rewrites or creates a binding.
func TestExplainDoesNotConsultStickyBindings(t *testing.T) {
	rtr := explainTestRouter(t,
		explainTestTarget("alpha", 100, "https://alpha.example/v1", "chat_completions", "gpt-5"),
		explainTestTarget("beta", 50, "https://beta.example/v1", "chat_completions", "gpt-5"),
	)
	targets := rtr.Targets()
	byID := make(map[string]*Target, len(targets))
	for _, target := range targets {
		byID[target.ID] = target
	}
	alpha, beta := byID["alpha"], byID["beta"]
	if alpha == nil || beta == nil {
		t.Fatalf("router targets = %+v, want alpha and beta", targets)
	}
	body := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}],"prompt_cache_key":"sticky-property-key"}`)
	key := session.Compose(extractStickyKeyFromBody(body), "gpt-5")
	if key == "" {
		t.Fatal("test body did not resolve a sticky key")
	}
	rtr.sticky.Bind(key, beta.RouteTargetID)
	rtr.sticky.mu.Lock()
	before := len(rtr.sticky.bindings)
	rtr.sticky.mu.Unlock()
	if before != 1 {
		t.Fatalf("sticky bindings before Explain = %d, want 1", before)
	}

	for iteration := 0; iteration < 10; iteration++ {
		result := rtr.Explain(ExplainRequest{RawPath: "/v1/chat/completions", Body: body})
		if result.Error != "" {
			t.Fatalf("Explain() error = %q", result.Error)
		}
		if got := result.Result.Plan.SelectedRouteTargetID; got != alpha.RouteTargetID {
			t.Fatalf("iteration %d: Explain selected %q, want the cost winner %q (sticky binding %q must not be consulted)", iteration, got, alpha.RouteTargetID, beta.RouteTargetID)
		}
	}
	rtr.sticky.mu.Lock()
	after := len(rtr.sticky.bindings)
	bound, ok := rtr.sticky.bindings[key]
	rtr.sticky.mu.Unlock()
	if after != before || !ok || bound.targetID != beta.RouteTargetID {
		t.Fatalf("sticky bindings changed by Explain: before=%d after=%d binding=%+v ok=%v", before, after, bound, ok)
	}
}
