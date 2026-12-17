package benchmonitor

import (
	"os"
	"testing"
)

// TestDecisionGateMeasurements is the reproducible half of the P0-15 decision
// gate: it measures the numbers-only and content halves of
// GET /api/sessions/{id}/steps on the same 1/100 dataset. Run it with
// TRAJECTA_DECISION_GATE=1 when re-measuring the session-steps section split.
func TestDecisionGateMeasurements(t *testing.T) {
	if os.Getenv("TRAJECTA_DECISION_GATE") == "" {
		t.Skip("set TRAJECTA_DECISION_GATE=1 to run the decision-gate measurement")
	}
	env := newBenchEnv(t, DefaultOptions(t.TempDir()))
	for _, path := range []string{
		"/api/sessions/bench-session-000/steps",
		"/api/sessions/bench-session-000/steps?section=content",
	} {
		stats := measure(t, env, path, 10)
		t.Logf("%s p50=%.3fms p95=%.3fms max=%.3fms", path, stats.P50Ms, stats.P95Ms, stats.MaxMs)
	}
}
