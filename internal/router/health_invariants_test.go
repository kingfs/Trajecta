package router

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
)

// TestProbationAdmissionIsAtomic pins the invariant the TLA+ RouterHealth model
// checks: at most one request may be admitted while a channel is in probation.
//
// Selection used to gate with canSelect and reserve with onStart in two separate
// critical sections, so a burst of concurrent callers all observed inflight==0.
func TestProbationAdmissionIsAtomic(t *testing.T) {
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			{
				ID:             "primary",
				Enabled:        boolPtr(true),
				Priority:       100,
				ModelDiscovery: ModelDiscoveryStaticOnly,
				StaticModels:   []string{"gpt-5.5"},
				Upstream: config.UpstreamConfig{
					BaseURL:        "https://api.openai.com/v1",
					ProviderPreset: "openai",
				},
			},
		},
	}
	cfg.Router.Selection.FailureThreshold = 1
	cfg.Router.Selection.OpenWindow = time.Hour

	rtr, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := rtr.Initialize(); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	newRequest := func() *http.Request {
		req, reqErr := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", strings.NewReader(`{"model":"gpt-5.5"}`))
		if reqErr != nil {
			t.Fatalf("http.NewRequest() error = %v", reqErr)
		}
		return req
	}

	failure, err := rtr.Select(newRequest())
	if err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	rtr.Complete(failure, Outcome{Success: false, StatusCode: 0})
	if _, err := rtr.RefreshNow(); err != nil {
		t.Fatalf("RefreshNow() error = %v", err)
	}
	if state := rtr.Snapshots()[0].HealthState; state != HealthProbation {
		t.Fatalf("health state = %q, want %q", state, HealthProbation)
	}

	const callers = 32
	var (
		wg        sync.WaitGroup
		start     = make(chan struct{})
		mu        sync.Mutex
		succeeded []*Selection
	)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			// Each Select reads and restores the request body, so every caller
			// needs its own request (a real server never shares one).
			selection, err := rtr.Select(newRequest())
			if err != nil {
				return
			}
			mu.Lock()
			succeeded = append(succeeded, selection)
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()

	if len(succeeded) != 1 {
		t.Fatalf("probation admitted %d concurrent probes, want exactly 1", len(succeeded))
	}
	if got := rtr.Snapshots()[0].Inflight; got != 1 {
		t.Fatalf("inflight = %d, want 1", got)
	}
	rtr.Complete(succeeded[0], Outcome{Success: true, StatusCode: http.StatusOK})
}

// TestRefreshDiscoveryNowDoesNotHealCircuits pins the separation between the
// operator refresh and the retry-path inventory refresh. The proxy used to call
// RefreshNow after every failed retry round; a static target reports refresh
// success without a network call, which decayed every open breaker to probation
// and zeroed its window.
func TestRefreshDiscoveryNowDoesNotHealCircuits(t *testing.T) {
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			{
				ID:             "primary",
				Enabled:        boolPtr(true),
				Priority:       100,
				ModelDiscovery: ModelDiscoveryStaticOnly,
				StaticModels:   []string{"gpt-5.5"},
				Upstream: config.UpstreamConfig{
					BaseURL:        "https://api.openai.com/v1",
					ProviderPreset: "openai",
				},
			},
		},
	}
	cfg.Router.Selection.FailureThreshold = 1
	cfg.Router.Selection.OpenWindow = time.Hour
	rtr, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := rtr.Initialize(); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	req, _ := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", strings.NewReader(`{"model":"gpt-5.5"}`))
	selection, err := rtr.Select(req)
	if err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	rtr.Complete(selection, Outcome{Success: false, StatusCode: 0})
	if got := rtr.Snapshots()[0].HealthState; got != HealthOpen {
		t.Fatalf("health state = %q, want open", got)
	}

	if _, err := rtr.RefreshDiscoveryNow(); err != nil {
		t.Fatalf("RefreshDiscoveryNow() error = %v", err)
	}
	if got := rtr.Snapshots()[0].HealthState; got != HealthOpen {
		t.Fatalf("discovery refresh changed health to %q, want open", got)
	}

	if _, err := rtr.RefreshNow(); err != nil {
		t.Fatalf("RefreshNow() error = %v", err)
	}
	if got := rtr.Snapshots()[0].HealthState; got != HealthProbation {
		t.Fatalf("operator refresh must heal to probation, got %q", got)
	}
}

// TestFailedProbationProbeReopensChannel pins the channel-scope transition that
// the model scope already had: a failed probe is evidence the channel is still
// broken, so it must not fall through to healthy.
func TestFailedProbationProbeReopensChannel(t *testing.T) {
	target := &Target{
		ID:          "primary",
		models:      map[string]struct{}{"gpt-5.5": {}},
		healthState: HealthProbation,
	}
	target.onStart(RequestFeatures{ModelName: "gpt-5.5"})
	target.onFinish(RequestFeatures{ModelName: "gpt-5.5"}, Outcome{Success: false, StatusCode: http.StatusBadGateway}, defaultCostConfig(), 3, time.Minute)

	if got := target.snapshot().HealthState; got != HealthOpen {
		t.Fatalf("health state after a failed probation probe = %q, want open", got)
	}
	if target.openUntil.IsZero() || !target.openUntil.After(time.Now()) {
		t.Fatalf("openUntil = %v, want a fresh window", target.openUntil)
	}
}

// TestReloadCarriesPerModelHealth pins that an unrelated configuration write
// does not reset every per-model breaker.
func TestReloadCarriesPerModelHealth(t *testing.T) {
	old := &Target{
		modelHealth: map[string]*modelHealthState{
			"gpt-5.5": {healthState: HealthOpen, consecutiveFailures: 2, openUntil: time.Now().Add(time.Hour)},
		},
	}
	fresh := &Target{}
	fresh.inheritRuntimeState(old)

	state := fresh.modelHealth["gpt-5.5"]
	if state == nil {
		t.Fatal("per-model health was dropped across reload")
	}
	if state.healthState != HealthOpen || state.consecutiveFailures != 2 {
		t.Fatalf("inherited model state = %+v, want the open breaker", state)
	}
	state.healthState = HealthHealthy
	if old.modelHealth["gpt-5.5"].healthState != HealthOpen {
		t.Fatal("inherited model state aliases the retired target")
	}
}

// TestElapsedWindowPromotesAtTheBoundary pins the canSelect/promote boundary:
// both directions must agree at now == openUntil.
func TestElapsedWindowPromotesAtTheBoundary(t *testing.T) {
	boundary := time.Now()
	target := &Target{healthState: HealthOpen, openUntil: boundary}
	target.promoteTargetWindowLocked(boundary)
	if target.healthState != HealthProbation {
		t.Fatalf("state at openUntil = %q, want probation", target.healthState)
	}
	if !target.openUntil.IsZero() {
		t.Fatalf("openUntil = %v, want cleared on promotion", target.openUntil)
	}
}

// TestProbeAfterRetryOnlyReopensTriedTargets pins the scoped retry heal: one
// request's retry must not reopen circuits for channels it never contacted.
func TestProbeAfterRetryOnlyReopensTriedTargets(t *testing.T) {
	cfg := &config.Config{
		Upstreams: []config.UpstreamTargetConfig{
			{
				ID:             "a",
				Enabled:        boolPtr(true),
				Priority:       100,
				ModelDiscovery: ModelDiscoveryStaticOnly,
				StaticModels:   []string{"gpt-5.5"},
				Upstream:       config.UpstreamConfig{BaseURL: "https://a.example/v1", ProviderPreset: "openai"},
			},
			{
				ID:             "b",
				Enabled:        boolPtr(true),
				Priority:       90,
				ModelDiscovery: ModelDiscoveryStaticOnly,
				StaticModels:   []string{"gpt-5.5"},
				Upstream:       config.UpstreamConfig{BaseURL: "https://b.example/v1", ProviderPreset: "openai"},
			},
		},
	}
	rtr, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := rtr.Initialize(); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	open := func(target *Target) {
		target.mu.Lock()
		target.healthState = HealthOpen
		target.openUntil = time.Now().Add(time.Hour)
		target.modelHealth = map[string]*modelHealthState{
			"gpt-5.5": {healthState: HealthOpen, openUntil: time.Now().Add(time.Hour)},
		}
		target.mu.Unlock()
	}
	rtr.mu.Lock()
	open(rtr.targets[0])
	open(rtr.targets[1])
	idA := rtr.targets[0].ID
	rtr.mu.Unlock()

	rtr.ProbeAfterRetry([]string{idA})

	rtr.mu.RLock()
	states := map[string]string{}
	models := map[string]string{}
	for _, target := range rtr.targets {
		target.mu.Lock()
		states[target.ID] = target.healthState
		models[target.ID] = target.modelHealth["gpt-5.5"].healthState
		target.mu.Unlock()
	}
	rtr.mu.RUnlock()
	if states[idA] != HealthProbation || models[idA] != HealthProbation {
		t.Fatalf("tried target state = %s/%s, want probation at both scopes", states[idA], models[idA])
	}
	for _, id := range []string{"a", "b"} {
		if id == idA {
			continue
		}
		if states[id] != HealthOpen || models[id] != HealthOpen {
			t.Fatalf("untried target %s state = %s/%s, want open", id, states[id], models[id])
		}
	}
}
