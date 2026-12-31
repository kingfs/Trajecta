package proxy

import (
	"context"
	"testing"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/routeplan"
)

func TestHandlerResponsesStrategyUsesProcessSnapshot(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.SaveAppSettingJSON(ctx, "routing.settings", map[string]string{"responses_strategy": "prefer_local_server"}); err != nil {
		t.Fatalf("SaveAppSettingJSON() error = %v", err)
	}
	cfg := &config.Config{}
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	if got := handler.responsesStrategy(); got != routeplan.ResponsesStrategyPreferLocalServer {
		t.Fatalf("startup snapshot = %q, want prefer_local_server", got)
	}

	// A direct row write is not a refresh: the hot path reads the in-process
	// snapshot until configuration publication updates it.
	if err := st.SaveAppSettingJSON(ctx, "routing.settings", map[string]string{"responses_strategy": "native_only"}); err != nil {
		t.Fatalf("SaveAppSettingJSON() error = %v", err)
	}
	if got := handler.responsesStrategy(); got != routeplan.ResponsesStrategyPreferLocalServer {
		t.Fatalf("hot path re-read app_settings: snapshot = %q", got)
	}

	// The Monitor PATCH path refreshes the same shared router snapshot.
	if err := handler.router.SetResponsesStrategy(routeplan.ResponsesStrategyNativeOnly); err != nil {
		t.Fatalf("SetResponsesStrategy() error = %v", err)
	}
	if got := handler.responsesStrategy(); got != routeplan.ResponsesStrategyNativeOnly {
		t.Fatalf("refreshed snapshot = %q, want native_only", got)
	}
}

func TestLoadStoredResponsesStrategyFailSafe(t *testing.T) {
	ctx := context.Background()
	if got := loadStoredResponsesStrategy(ctx, nil); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("nil store strategy = %q, want auto", got)
	}

	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	if got := loadStoredResponsesStrategy(ctx, st); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("missing row strategy = %q, want auto", got)
	}
	if err := st.SaveAppSettingJSON(ctx, "routing.settings", map[string]string{"responses_strategy": "bogus"}); err != nil {
		t.Fatalf("SaveAppSettingJSON() error = %v", err)
	}
	if got := loadStoredResponsesStrategy(ctx, st); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("invalid stored strategy = %q, want auto", got)
	}
	if err := st.SaveAppSettingJSON(ctx, "routing.settings", map[string]string{"responses_strategy": "native_only"}); err != nil {
		t.Fatalf("SaveAppSettingJSON() error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	// A read error keeps the historical fail-safe default instead of failing
	// the request or leaking an empty strategy.
	if got := loadStoredResponsesStrategy(ctx, st); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("closed-store strategy = %q, want auto", got)
	}
}
