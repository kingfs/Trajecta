package router

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/routeplan"
)

func explainQuotaRequest() ExplainRequest {
	return ExplainRequest{
		RawPath: "/v1/chat/completions",
		Body:    []byte(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`),
	}
}

func explainQuotaCandidate(t *testing.T, candidates []routeplan.PlanCandidate, id string) routeplan.PlanCandidate {
	t.Helper()
	for _, candidate := range candidates {
		if candidate.CandidateID == id {
			return candidate
		}
	}
	t.Fatalf("candidate %q not found in %+v", id, candidates)
	return routeplan.PlanCandidate{}
}

func TestExplainShowsPoolHeadStandbyAndQuotaRest(t *testing.T) {
	rtr := credentialPoolTestRouter(t)

	// With two ready keys in one channel, the queue head is the selected
	// candidate and the second key is explicitly standby rather than a second
	// cost-ranked first choice.
	result := rtr.Explain(explainQuotaRequest())
	if result.Error != "" {
		t.Fatalf("Explain() error = %q", result.Error)
	}
	if result.Result.Plan.SelectedRouteTargetID != "chan:one" {
		t.Fatalf("selected route target = %q, want chan:one", result.Result.Plan.SelectedRouteTargetID)
	}
	head := explainQuotaCandidate(t, result.Result.Candidates, "chan:one")
	standby := explainQuotaCandidate(t, result.Result.Candidates, "chan:two")
	if !head.Selectable || head.Rank != 1 || head.Reason != routeplan.ReasonSelected {
		t.Fatalf("head candidate = %+v, want selectable rank 1 selected", head)
	}
	if !standby.Selectable || standby.Rank != 2 || standby.Reason != routeplan.ReasonCredentialStandby {
		t.Fatalf("standby candidate = %+v, want selectable rank 2 credential_standby", standby)
	}

	// Put the head into quota cooldown: the inspector must not present it as
	// selectable and must select the next key, with the cooldown end exposed.
	first := credentialPoolSelect(t, rtr)
	rtr.Release(first)
	until := time.Now().Add(10 * time.Minute).UTC().Truncate(time.Second)
	if !rtr.MarkCredentialQuotaExhausted(first.Target.ID, until, "quota", "spent") {
		t.Fatal("MarkCredentialQuotaExhausted() returned false")
	}
	result = rtr.Explain(explainQuotaRequest())
	if result.Error != "" {
		t.Fatalf("Explain() after rest error = %q", result.Error)
	}
	if result.Result.Plan.SelectedRouteTargetID != "chan:two" {
		t.Fatalf("selected route target after rest = %q, want chan:two", result.Result.Plan.SelectedRouteTargetID)
	}
	rested := explainQuotaCandidate(t, result.Result.Candidates, "chan:one")
	if rested.Selectable || rested.Rank != 0 || rested.Reason != routeplan.ReasonCredentialQuotaRested {
		t.Fatalf("rested candidate = %+v, want unselectable rank 0 credential_quota_rested", rested)
	}
	if rested.AvailableAt == nil || !rested.AvailableAt.Equal(until) {
		t.Fatalf("rested candidate available_at = %v, want %v", rested.AvailableAt, until)
	}
	next := explainQuotaCandidate(t, result.Result.Candidates, "chan:two")
	if !next.Selectable || next.Rank != 1 || next.Reason != routeplan.ReasonSelected {
		t.Fatalf("next candidate = %+v, want selectable rank 1 selected", next)
	}

	// Rest the second key too: the plan must report the quota failure instead
	// of a generic no-candidate diagnosis.
	second := credentialPoolSelect(t, rtr)
	rtr.Release(second)
	if !rtr.MarkCredentialQuotaExhausted(second.Target.ID, until, "quota", "spent") {
		t.Fatal("MarkCredentialQuotaExhausted(second) returned false")
	}
	result = rtr.Explain(explainQuotaRequest())
	if result.Error == "" || !strings.Contains(result.Error, "quota cooldown") {
		t.Fatalf("Explain() all-quota error = %q, want quota cooldown message", result.Error)
	}
	if result.Result.Plan.Reason != routeplan.ReasonAllCredentialsQuota {
		t.Fatalf("all-quota plan reason = %q, want %q", result.Result.Plan.Reason, routeplan.ReasonAllCredentialsQuota)
	}
	for _, id := range []string{"chan:one", "chan:two"} {
		candidate := explainQuotaCandidate(t, result.Result.Candidates, id)
		if candidate.Selectable || candidate.Reason != routeplan.ReasonCredentialQuotaRested {
			t.Fatalf("all-quota candidate %s = %+v, want unselectable credential_quota_rested", id, candidate)
		}
	}
}

func TestCredentialQuotaExhaustedErrorRequiresEveryCandidateRested(t *testing.T) {
	rtr := credentialPoolTestRouter(t)
	body := []byte(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rtr.CredentialQuotaExhaustedError(req, body); ok {
		t.Fatal("CredentialQuotaExhaustedError() reported all quota before any key was rested")
	}
	first := credentialPoolSelect(t, rtr)
	rtr.Release(first)
	rtr.MarkCredentialQuotaExhausted(first.Target.ID, time.Now().Add(time.Minute), "quota", "spent")
	if _, ok := rtr.CredentialQuotaExhaustedError(req, body); ok {
		t.Fatal("CredentialQuotaExhaustedError() reported all quota while one key was still ready")
	}
	second := credentialPoolSelect(t, rtr)
	rtr.Release(second)
	rtr.MarkCredentialQuotaExhausted(second.Target.ID, time.Now().Add(time.Minute), "quota", "spent")
	quotaErr, ok := rtr.CredentialQuotaExhaustedError(req, body)
	if !ok || quotaErr == nil || quotaErr.Reason != SelectionFailureAllCredentialsQuota || quotaErr.RetryAfter <= 0 {
		t.Fatalf("CredentialQuotaExhaustedError() = (%+v, %v), want quota selection error", quotaErr, ok)
	}
}

func TestResponsesQuotaAvailabilityAndWhyNeedsEveryNativeKeyRested(t *testing.T) {
	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{{
		ID:             "native",
		Enabled:        &enabled,
		Priority:       10,
		ModelDiscovery: ModelDiscoveryStaticOnly,
		StaticModels:   []string{"shared"},
		Upstream: config.UpstreamConfig{
			BaseURL:        "https://upstream.example/v1",
			ProviderPreset: "openrouter",
			APIType:        "responses",
		},
		Credentials: []config.CredentialConfig{
			{ID: "default", ApiKey: "sk-one", Enabled: &enabled},
			{ID: "backup", ApiKey: "sk-two", Enabled: &enabled},
		},
	}}}
	cfg.Router.Selection.Policy = PolicyFirstAvailable
	rtr, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := rtr.Initialize(); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}

	body := []byte(`{"model":"shared","input":"hi"}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/responses", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	if !rtr.HasSelectableNativeResponsesCandidateWithBody(req, body) {
		t.Fatal("native Responses helper reported unavailable before any quota rest")
	}
	for _, status := range rtr.CredentialRuntimeStatuses() {
		if !rtr.MarkCredentialQuotaExhausted(status.TargetID, time.Now().Add(time.Hour), "quota", "spent") {
			t.Fatalf("MarkCredentialQuotaExhausted(%q) returned false", status.TargetID)
		}
	}
	if rtr.HasSelectableNativeResponsesCandidateWithBody(req, body) {
		t.Fatal("native Responses helper still reports a selectable target after every key entered quota cooldown")
	}
	result := rtr.Explain(ExplainRequest{RawPath: "/v1/responses", Body: body, Strategy: routeplan.ResponsesStrategyAuto, LocalAvailable: true})
	if result.Error == "" {
		t.Fatal("Explain() returned no error with every native key quota-rested")
	}
	if result.Result.Plan.Reason != routeplan.ReasonAllCredentialsQuota {
		t.Fatalf("plan reason = %q, want %q (error=%q)", result.Result.Plan.Reason, routeplan.ReasonAllCredentialsQuota, result.Error)
	}
	for _, candidate := range result.Result.Candidates {
		if candidate.Selectable || candidate.Reason != routeplan.ReasonCredentialQuotaRested {
			t.Fatalf("candidate %s = selectable:%v reason:%q, want quota-rested", candidate.CandidateID, candidate.Selectable, candidate.Reason)
		}
	}
}
