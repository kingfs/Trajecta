package router

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/kingfs/Trajecta/internal/config"
)

// TestExplainProperty runs the inspector against 1,000 random candidate sets:
// the chosen target must always be one of the plan's selectable candidates (or
// the plan must be explicably empty), and it must never panic.
func TestExplainProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for iteration := 0; iteration < 1000; iteration++ {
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
		rtr := explainTestRouter(t, targets...)
		result := rtr.Explain(ExplainRequest{
			RawPath: "/v1/chat/completions",
			Body:    []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
		})
		if result.Error != "" {
			// An explicable failure is fine; a panic or a silent nil result is not.
			continue
		}
		selected := result.Result.Plan.SelectedRouteTargetID
		if selected == "" {
			continue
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

// TestExplainDegenerateCandidateSets pins the empty/disabled pool: Explain must
// answer with a plan (or an explicable error), never panic.
func TestExplainDegenerateCandidateSets(t *testing.T) {
	// An empty pool has no selectable candidate. Whatever the constructor
	// decides, Explain must answer without panicking and must not name a target.
	rtr, err := New(&config.Config{})
	if err == nil {
		result := rtr.Explain(ExplainRequest{RawPath: "/v1/chat/completions", Body: []byte(`{"model":"gpt-5"}`)})
		if result.Result.Plan.SelectedRouteTargetID != "" {
			t.Fatalf("empty router selected %q", result.Result.Plan.SelectedRouteTargetID)
		}
	}

	disabled := false
	target := explainTestTarget("disabled", 10, "https://disabled.example/v1", "chat_completions", "gpt-5")
	target.Enabled = &disabled
	disabledRouter, err := New(&config.Config{Upstreams: []config.UpstreamTargetConfig{target}})
	if err != nil {
		return
	}
	result := disabledRouter.Explain(ExplainRequest{RawPath: "/v1/chat/completions", Body: []byte(`{"model":"gpt-5"}`)})
	if result.Result.Plan.SelectedRouteTargetID != "" {
		t.Fatalf("disabled-only pool selected %q", result.Result.Plan.SelectedRouteTargetID)
	}
}
