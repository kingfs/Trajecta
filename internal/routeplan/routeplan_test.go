package routeplan

import (
	"encoding/json"
	"testing"
	"time"
)

// TestDecideResponses pins the one native-versus-local policy. The forwarding
// hot path and the Monitor's dry run both call it, so every branch here is a
// client-visible decision or rejection message.
func TestDecideResponses(t *testing.T) {
	const (
		noMatching      = "no matching Responses route is available for the requested model and strategy"
		nativePresent   = "native Responses upstream exists but is not selectable for this request"
		nativeOnly      = "responses_strategy native_only requires a matching native Responses upstream"
		localServerOnly = "responses_strategy local_server_only requires a matching chat completions backend"
	)

	tests := []struct {
		name       string
		in         ResponsesDecisionInput
		wantLocal  bool
		wantReject string
	}{
		{
			name:      "auto prefers a selectable native target",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyAuto, NativeAvailable: true, NativePresent: true, LocalAvailable: true},
			wantLocal: false,
		},
		{
			name:       "auto rejects when a native target exists but is not selectable",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategyAuto, NativePresent: true, LocalAvailable: true},
			wantReject: nativePresent,
		},
		{
			name:      "auto falls back to the local runtime",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyAuto, LocalAvailable: true},
			wantLocal: true,
		},
		{
			name:       "auto rejects when nothing is available",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategyAuto},
			wantReject: noMatching,
		},
		{
			name:      "prefer_native behaves like auto when native is selectable",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyPreferNative, NativeAvailable: true, LocalAvailable: true},
			wantLocal: false,
		},
		{
			name:       "prefer_native still rejects for a present but unselectable native target",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategyPreferNative, NativePresent: true, LocalAvailable: true},
			wantReject: nativePresent,
		},
		{
			name:      "prefer_native falls back to local",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyPreferNative, LocalAvailable: true},
			wantLocal: true,
		},
		{
			name:       "prefer_native rejects when nothing is available",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategyPreferNative},
			wantReject: noMatching,
		},
		{
			name:      "prefer_local_server prefers local",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyPreferLocalServer, NativeAvailable: true, LocalAvailable: true},
			wantLocal: true,
		},
		{
			name:      "prefer_local_server falls back to native",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyPreferLocalServer, NativeAvailable: true},
			wantLocal: false,
		},
		{
			name:       "prefer_local_server rejects when nothing is available",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategyPreferLocalServer, NativePresent: true},
			wantReject: noMatching,
		},
		{
			name:      "native_only accepts a native target",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyNativeOnly, NativeAvailable: true, LocalAvailable: true},
			wantLocal: false,
		},
		{
			name:       "native_only rejects without a native target even when local is available",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategyNativeOnly, LocalAvailable: true},
			wantReject: nativeOnly,
		},
		{
			name:      "local_server_only accepts the local runtime",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategyLocalServerOnly, NativeAvailable: true, LocalAvailable: true},
			wantLocal: true,
		},
		{
			name:       "local_server_only rejects without a local backend even when native is available",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategyLocalServerOnly, NativeAvailable: true},
			wantReject: localServerOnly,
		},
		{
			name:      "empty strategy behaves as auto",
			in:        ResponsesDecisionInput{NativeAvailable: true},
			wantLocal: false,
		},
		{
			name:       "empty strategy falls back to auto rejection",
			in:         ResponsesDecisionInput{},
			wantReject: noMatching,
		},
		{
			name:      "unknown strategy behaves as auto",
			in:        ResponsesDecisionInput{Strategy: ResponsesStrategy("bogus"), LocalAvailable: true},
			wantLocal: true,
		},
		{
			name:       "unknown strategy behaves as auto on rejection",
			in:         ResponsesDecisionInput{Strategy: ResponsesStrategy("bogus"), NativePresent: true},
			wantReject: nativePresent,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DecideResponses(tt.in)
			if got.UseLocal != tt.wantLocal {
				t.Fatalf("DecideResponses(%+v).UseLocal = %v, want %v", tt.in, got.UseLocal, tt.wantLocal)
			}
			if got.RejectReason != tt.wantReject {
				t.Fatalf("DecideResponses(%+v).RejectReason = %q, want %q", tt.in, got.RejectReason, tt.wantReject)
			}
		})
	}
}

// TestResultJSONKeepsTheInspectorShape pins the wire shape the Monitor frontend
// reads (result.plan and result.candidates). The package no longer plans, but
// the DTOs are the API contract.
func TestResultJSONKeepsTheInspectorShape(t *testing.T) {
	availableAt := time.Now().Add(time.Minute)
	result := Result{
		Plan: RoutePlan{
			ClientEntrypoint:        EntrypointResponses,
			RequestedModel:          "gpt-5",
			ResolvedModelCandidates: []ResolvedModelCandidate{{Model: "gpt-5", Source: "request"}},
			ExecutionMode:           ExecutionModeProxyPass,
			UpstreamEndpoint:        UpstreamEndpointResponses,
			SelectedCandidateID:     "primary",
			SelectedRouteTargetID:   "primary",
			SelectedChannelID:       "primary",
			UpstreamModel:           "gpt-5",
			Strategy:                ResponsesStrategyAuto,
			Reason:                  ReasonSelected,
			FallbacksConsidered: []PlanCandidate{{
				CandidateID:   "primary",
				Weight:        2.5,
				Priority:      100,
				Selectable:    true,
				Reason:        ReasonSelected,
				HealthState:   "healthy",
				AvailableAt:   &availableAt,
				ExecutionMode: ExecutionModeProxyPass,
			}},
		},
		Candidates: []PlanCandidate{{
			CandidateID:      "primary",
			Weight:           2.5,
			Priority:         100,
			Selectable:       true,
			Reason:           ReasonSelected,
			ExecutionMode:    ExecutionModeProxyPass,
			UpstreamEndpoint: UpstreamEndpointResponses,
		}},
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	for _, key := range []string{"plan", "candidates"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("result JSON keys = %v, want %q (the frontend reads result.%s)", keysOf(decoded), key, key)
		}
	}
	var plan map[string]json.RawMessage
	if err := json.Unmarshal(decoded["plan"], &plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	for _, key := range []string{
		"client_entrypoint", "requested_model", "resolved_model_candidates",
		"execution_mode", "upstream_endpoint", "selected_candidate_id",
		"selected_route_target_id", "selected_channel_id", "upstream_model",
		"strategy", "reason", "fallbacks_considered",
	} {
		if _, ok := plan[key]; !ok {
			t.Fatalf("plan JSON keys = %v, missing %q", keysOf(plan), key)
		}
	}
	var fallbacks []PlanCandidate
	if err := json.Unmarshal(plan["fallbacks_considered"], &fallbacks); err != nil {
		t.Fatalf("decode fallbacks_considered: %v", err)
	}
	if len(fallbacks) != 1 || fallbacks[0].Weight != 2.5 || fallbacks[0].Priority != 100 {
		t.Fatalf("fallbacks_considered = %+v, want weight 2.5 and priority 100", fallbacks)
	}
}

// TestPlanCandidateDecodesResponseWithoutWeightOrPriority pins the additive
// wire contract: a candidate payload from an older build has no weight or
// priority keys and must still decode, leaving the fields at their zero
// values. Consumers that predate those fields likewise ignore them.
func TestPlanCandidateDecodesResponseWithoutWeightOrPriority(t *testing.T) {
	legacy := []byte(`{
		"candidate_id": "primary",
		"route_target_id": "primary",
		"channel_id": "chan",
		"execution_mode": "proxy_pass",
		"upstream_endpoint": "responses",
		"upstream_model": "gpt-5",
		"selectable": true,
		"reason": "selected",
		"rank": 1,
		"health_state": "healthy"
	}`)
	var candidate PlanCandidate
	if err := json.Unmarshal(legacy, &candidate); err != nil {
		t.Fatalf("decode legacy candidate: %v", err)
	}
	if candidate.CandidateID != "primary" || !candidate.Selectable || candidate.Reason != ReasonSelected {
		t.Fatalf("legacy candidate decoded as %+v", candidate)
	}
	if candidate.Weight != 0 || candidate.Priority != 0 {
		t.Fatalf("legacy candidate weight/priority = %v/%v, want zero defaults", candidate.Weight, candidate.Priority)
	}

	// A response sending the new fields to a consumer that only knows the old
	// shape must not fail: unknown JSON fields are ignored by encoding/json.
	withNewFields := []byte(`{"candidate_id":"primary","selectable":true,"weight":2.5,"priority":100}`)
	var legacyShape struct {
		CandidateID string `json:"candidate_id"`
		Selectable  bool   `json:"selectable"`
	}
	if err := json.Unmarshal(withNewFields, &legacyShape); err != nil {
		t.Fatalf("decode new response into legacy shape: %v", err)
	}
	if legacyShape.CandidateID != "primary" || !legacyShape.Selectable {
		t.Fatalf("legacy shape decoded as %+v", legacyShape)
	}
}

// TestPlanCandidateSerializesZeroPriorityAndWeight pins that the new fields
// are unconditional in responses: priority 0 is a legitimate tier (the channel
// schema defaults to it and strict mode treats it as the lowest tier), so it
// must not be dropped by omitempty the way it was before this fix.
func TestPlanCandidateSerializesZeroPriorityAndWeight(t *testing.T) {
	encoded, err := json.Marshal(PlanCandidate{
		CandidateID: "zero",
		Selectable:  true,
		Reason:      ReasonSelected,
		Rank:        1,
	})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	for key, want := range map[string]string{"priority": "0", "weight": "0"} {
		got, ok := decoded[key]
		if !ok {
			t.Fatalf("candidate JSON keys = %v, missing %q (encoded: %s)", keysOf(decoded), key, encoded)
		}
		if string(got) != want {
			t.Fatalf("candidate %s = %s, want %s (encoded: %s)", key, got, want, encoded)
		}
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	return out
}
