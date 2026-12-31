package router

import (
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
)

func staticRefreshTarget(id string, models ...string) config.UpstreamTargetConfig {
	return config.UpstreamTargetConfig{
		ID:             id,
		Enabled:        boolPtr(true),
		Priority:       100,
		ModelDiscovery: ModelDiscoveryStaticOnly,
		StaticModels:   models,
		Upstream: config.UpstreamConfig{
			BaseURL:        "https://api.openai.com/v1",
			ProviderPreset: "openai",
		},
	}
}

// Committing configuration can take a database round trip. Routing must keep
// working while it settles: the router lock has to be released before commit.
func TestReloadWithCommitReleasesRouterLockWhileCommitting(t *testing.T) {
	rtr, err := New(&config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rtr.Reload([]config.UpstreamTargetConfig{staticRefreshTarget("primary", "gpt-5")}); err != nil {
		t.Fatal(err)
	}

	committing := make(chan struct{})
	allowCommit := make(chan struct{})
	reloaded := make(chan error, 1)
	go func() {
		reloaded <- rtr.ReloadWithCommit([]config.UpstreamTargetConfig{staticRefreshTarget("next", "gpt-5")}, func() error {
			close(committing)
			<-allowCommit
			return nil
		})
	}()
	<-committing

	targets := make(chan int, 1)
	go func() { targets <- len(rtr.Targets()) }()
	select {
	case count := <-targets:
		if count != 1 {
			t.Fatalf("targets visible during commit = %d, want the previous snapshot with 1", count)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("router lock is held while the configuration transaction commits")
	}

	close(allowCommit)
	if err := <-reloaded; err != nil {
		t.Fatalf("ReloadWithCommit() error = %v", err)
	}
	got := rtr.Targets()
	if len(got) != 1 || got[0].ID != "next" {
		t.Fatalf("published targets = %v, want next", got)
	}
}
