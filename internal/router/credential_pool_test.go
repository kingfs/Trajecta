package router

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
)

func credentialPoolTestRouter(t *testing.T) *Router {
	t.Helper()
	enabled := true
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{{
			ID:             "chan",
			Enabled:        &enabled,
			Priority:       10,
			ModelDiscovery: ModelDiscoveryStaticOnly,
			StaticModels:   []string{"shared"},
			Upstream: config.UpstreamConfig{
				BaseURL:        "https://upstream.example/v1",
				ProviderPreset: "openai",
				APIType:        "chat_completions",
			},
			Credentials: []config.CredentialConfig{
				{ID: "one", ApiKey: "sk-one", Enabled: &enabled},
				{ID: "two", ApiKey: "sk-two", Enabled: &enabled},
			},
		}},
	}
	cfg.Router.Selection.Policy = PolicyFirstAvailable
	rtr, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := rtr.Initialize(); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	return rtr
}

func credentialPoolSelect(t *testing.T, rtr *Router) *Selection {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	selection, err := rtr.SelectWithBody(req, []byte(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("SelectWithBody() error = %v", err)
	}
	return selection
}

func TestCredentialPoolDrainsInOrderAndSkipsQuotaRests(t *testing.T) {
	rtr := credentialPoolTestRouter(t)
	first := credentialPoolSelect(t, rtr)
	if first.Target.CredentialID != "one" {
		t.Fatalf("first key = %q, want one", first.Target.CredentialID)
	}
	if first.CandidateCount != 2 {
		t.Fatalf("CandidateCount = %d, want 2 (both ready keys count for retries)", first.CandidateCount)
	}
	rtr.Release(first)

	until := time.Now().Add(time.Minute)
	if !rtr.MarkCredentialQuotaExhausted(first.Target.ID, until, "quota", "test quota") {
		t.Fatal("MarkCredentialQuotaExhausted returned false")
	}
	// Repeating the same failure must not rotate the queue again.
	rtr.MarkCredentialQuotaExhausted(first.Target.ID, until.Add(time.Second), "quota", "test quota")
	pool := rtr.credentialPools["chan"]
	if got := strings.Join(pool.order, ","); got != "chan:two,chan:one" {
		t.Fatalf("runtime order after duplicate failure = %q, want chan:two,chan:one", got)
	}

	second := credentialPoolSelect(t, rtr)
	if second.Target.CredentialID != "two" {
		t.Fatalf("after one rests, selected key = %q, want two", second.Target.CredentialID)
	}
	rtr.Release(second)
	statuses := rtr.CredentialRuntimeStatuses()
	active := map[string]bool{}
	for _, status := range statuses {
		active[status.CredentialID] = status.Active
		if status.CredentialID == "one" {
			if status.RestUntil.IsZero() || status.RestReason != "test quota" {
				t.Fatalf("rested key status = %+v, want rest until and reason", status)
			}
		}
	}
	if active["two"] != true || active["one"] != false {
		t.Fatalf("active statuses = %v, want two active and one rested", active)
	}
}

func TestCredentialPoolWaitsForCurrentKeyBeforeUsingRecoveredEarlierKey(t *testing.T) {
	rtr := credentialPoolTestRouter(t)
	first := credentialPoolSelect(t, rtr)
	rtr.Release(first)
	// A short rest expires while key two is current; key one must stay at the
	// back (drain), not pre-empt the active key.
	short := time.Now().Add(30 * time.Millisecond)
	rtr.MarkCredentialQuotaExhausted(first.Target.ID, short, "quota", "short")
	time.Sleep(60 * time.Millisecond)

	second := credentialPoolSelect(t, rtr)
	if second.Target.CredentialID != "two" {
		t.Fatalf("recovered earlier key pre-empted active key: selected %q, want two", second.Target.CredentialID)
	}
	rtr.Release(second)

	// When the active key is exhausted, the earlier recovered key becomes the
	// next choice again.
	rtr.MarkCredentialQuotaExhausted(second.Target.ID, time.Now().Add(time.Minute), "quota", "second")
	third := credentialPoolSelect(t, rtr)
	if third.Target.CredentialID != "one" {
		t.Fatalf("after second key rests, selected key = %q, want recovered one", third.Target.CredentialID)
	}
	rtr.Release(third)
}

func TestCredentialPoolReportsAllQuotaExhausted(t *testing.T) {
	rtr := credentialPoolTestRouter(t)
	for _, credential := range []string{"one", "two"} {
		selection := credentialPoolSelect(t, rtr)
		if selection.Target.CredentialID != credential {
			t.Fatalf("selected %q, want %q", selection.Target.CredentialID, credential)
		}
		rtr.Release(selection)
		rtr.MarkCredentialQuotaExhausted(selection.Target.ID, time.Now().Add(time.Minute), "quota", "spent")
	}
	req, _ := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions",
		strings.NewReader(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	_, err := rtr.SelectWithBody(req, []byte(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`))
	if err == nil {
		t.Fatal("SelectWithBody() succeeded while every key was quota-rested")
	}
	if SelectionFailureReason(err) != SelectionFailureAllCredentialsQuota {
		t.Fatalf("selection failure = %q, want %q (err: %v)", SelectionFailureReason(err), SelectionFailureAllCredentialsQuota, err)
	}
	selectionErr, ok := err.(*SelectionError)
	if !ok || selectionErr.RetryAfter <= 0 {
		t.Fatalf("SelectionError = %#v, want positive RetryAfter", err)
	}
}

func TestCredentialPoolDoesNotReportQuotaWhenActiveKeyIsOnlyExcluded(t *testing.T) {
	rtr := credentialPoolTestRouter(t)
	first := credentialPoolSelect(t, rtr)
	rtr.Release(first)
	rtr.MarkCredentialQuotaExhausted(first.Target.ID, time.Now().Add(time.Minute), "quota", "spent")

	// Key one is quota-rested; key two is active but was already tried for this
	// request. The selector must not turn that into "all keys quota exhausted":
	// key two failed for another reason, so the client would get the wrong
	// recovery hint.
	body := []byte(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	_, err = rtr.SelectWithExclusion(req, body, []string{"chan:two"})
	if err == nil {
		t.Fatal("SelectWithExclusion() succeeded while the quota-rested key was the only remaining one")
	}
	if reason := SelectionFailureReason(err); reason != SelectionFailureAllTargetsExcluded {
		t.Fatalf("selection failure = %q, want %q (err: %v)", reason, SelectionFailureAllTargetsExcluded, err)
	}
}

func TestCredentialPoolKeepsLegacySingleKeyShape(t *testing.T) {
	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{{
		ID:             "solo",
		Enabled:        &enabled,
		ModelDiscovery: ModelDiscoveryStaticOnly,
		StaticModels:   []string{"shared"},
		Upstream: config.UpstreamConfig{
			BaseURL:        "https://upstream.example/v1",
			ProviderPreset: "openai",
			APIType:        "chat_completions",
		},
	}}}
	rtr, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := rtr.Initialize(); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	targets := rtr.Targets()
	if len(targets) != 1 || targets[0].CredentialPoolSize != 0 || targets[0].ID != "solo" {
		t.Fatalf("single-key targets = %+v, want the legacy solo target", targets)
	}
	if got := rtr.CredentialRuntimeStatuses(); len(got) != 0 {
		t.Fatalf("single-key runtime statuses = %+v, want none", got)
	}
}

func TestCredentialPoolDoesNotCoolReplacementKeyFromStaleRequest(t *testing.T) {
	rtr := credentialPoolTestRouter(t)
	inFlight := credentialPoolSelect(t, rtr)
	rtr.Release(inFlight)
	if inFlight.Target.CredentialID != "one" {
		t.Fatalf("selected credential = %q, want one", inFlight.Target.CredentialID)
	}

	enabled := true
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{{
		ID:             "chan",
		Enabled:        &enabled,
		Priority:       10,
		ModelDiscovery: ModelDiscoveryStaticOnly,
		StaticModels:   []string{"shared"},
		Upstream: config.UpstreamConfig{
			BaseURL:        "https://upstream.example/v1",
			ProviderPreset: "openai",
			APIType:        "chat_completions",
		},
		Credentials: []config.CredentialConfig{
			{ID: "one", ApiKey: "sk-one-rotated", Enabled: &enabled},
			{ID: "two", ApiKey: "sk-two", Enabled: &enabled},
		},
	}}}
	if err := rtr.Reload(cfg.Upstreams); err != nil {
		t.Fatalf("Reload() error = %v", err)
	}

	// The request selected the old key material before the reload. Its quota
	// verdict must not cool the replacement key that now carries the same id.
	if _, ok := rtr.MarkCredentialQuotaExhaustedForTarget(inFlight.Target, time.Now().Add(time.Minute), "quota", "old key spent"); ok {
		t.Fatal("MarkCredentialQuotaExhaustedForTarget cooled a replacement key")
	}
	for _, status := range rtr.CredentialRuntimeStatuses() {
		if status.CredentialID == "one" && !status.RestUntil.IsZero() {
			t.Fatalf("replacement key entered quota cooldown: %+v", status)
		}
	}

	var current *Target
	for _, target := range rtr.Targets() {
		if target.ID == inFlight.Target.ID {
			current = target
			break
		}
	}
	if current == nil {
		t.Fatalf("router lost target %q after reload", inFlight.Target.ID)
	}
	until, ok := rtr.MarkCredentialQuotaExhaustedForTarget(current, time.Now().Add(time.Minute), "quota", "new key spent")
	if !ok || !until.After(time.Now()) {
		t.Fatalf("MarkCredentialQuotaExhaustedForTarget(current) = (%v, %v), want effective cooldown", until, ok)
	}
}

func TestHasSelectableNativeCandidateIgnoresQuotaRestedKeys(t *testing.T) {
	rtr := credentialPoolTestRouter(t)
	body := []byte(`{"model":"shared","messages":[{"role":"user","content":"hi"}]}`)
	req, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	if !rtr.HasSelectableNativeCandidateWithBody(req, body) {
		t.Fatal("availability helper reported no selectable backend before any quota rest")
	}
	for _, status := range rtr.CredentialRuntimeStatuses() {
		if !rtr.MarkCredentialQuotaExhausted(status.TargetID, time.Now().Add(time.Hour), "quota", "spent") {
			t.Fatalf("MarkCredentialQuotaExhausted(%q) returned false", status.TargetID)
		}
	}
	if rtr.HasSelectableNativeCandidateWithBody(req, body) {
		t.Fatal("availability helper still reports a selectable backend while every key is quota-rested")
	}
}
