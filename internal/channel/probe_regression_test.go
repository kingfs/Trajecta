package channel

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// TestProbeRegression pins the behaviour the probe consolidation must not
// change: a successful probe discovers and enables models, a failed probe keeps
// the operator's existing models and records one failed run with its
// classification.
func TestProbeRegression(t *testing.T) {
	t.Run("success discovers models", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"},{"id":"gpt-4.1"}]}`))
		}))
		defer server.Close()
		st, err := newTestStore(t.TempDir())
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		defer st.Close()
		if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
			ID: "regression-ok", Name: "Reg OK", BaseURL: server.URL + "/v1",
			ProviderPreset: "openai", APIKeyCiphertext: []byte("sk-test"), HeadersJSON: "{}", Enabled: true,
		}); err != nil {
			t.Fatalf("UpsertChannelConfig: %v", err)
		}
		enable := true
		result, err := NewService(st).ProbeWithOptions(context.Background(), "regression-ok", ProbeOptions{EnableDiscovered: &enable})
		if err != nil {
			t.Fatalf("ProbeWithOptions() error = %v", err)
		}
		if result.Status != "success" || len(result.Models) != 2 {
			t.Fatalf("result = %+v", result)
		}
		if result.EnabledCount != 2 {
			t.Fatalf("EnabledCount = %d, want the two discovered models enabled", result.EnabledCount)
		}
		models, err := st.ListChannelModels("regression-ok", true)
		if err != nil {
			t.Fatalf("ListChannelModels: %v", err)
		}
		if len(models) != 2 {
			t.Fatalf("enabled models after success = %+v, want 2", models)
		}
	})

	t.Run("failure keeps models and records the classification", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}))
		defer server.Close()
		st, err := newTestStore(t.TempDir())
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		defer st.Close()
		if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
			ID: "regression-fail", Name: "Reg Fail", BaseURL: server.URL + "/v1",
			ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true,
		}); err != nil {
			t.Fatalf("UpsertChannelConfig: %v", err)
		}
		if err := st.ReplaceChannelModels("regression-fail", []store.ChannelModelRecord{
			{Model: "manual-model", Source: "manual", Enabled: true},
		}); err != nil {
			t.Fatalf("ReplaceChannelModels: %v", err)
		}
		result, err := NewService(st).ProbeWithOptions(context.Background(), "regression-fail", ProbeOptions{})
		if err == nil || result.Status != "failed" {
			t.Fatalf("ProbeWithOptions() = %+v, %v; want a failed status", result, err)
		}
		if result.FailureReason != "upstream_error" {
			t.Fatalf("FailureReason = %q, want upstream_error", result.FailureReason)
		}
		models, err := st.ListChannelModels("regression-fail", true)
		if err != nil {
			t.Fatalf("ListChannelModels: %v", err)
		}
		if len(models) != 1 || models[0].Model != "manual-model" {
			t.Fatalf("models after failed probe = %+v", models)
		}
		runs, err := st.ListChannelProbeRuns("regression-fail", 10)
		if err != nil || len(runs) != 1 {
			t.Fatalf("probe runs = %+v, %v", runs, err)
		}
		if runs[0].Status != "failed" || !strings.Contains(runs[0].RequestMetaJSON, `"failure_reason":"upstream_error"`) {
			t.Fatalf("probe run = %+v", runs[0])
		}
	})
}

// PersistProbe's failure branch pins the invariant at the persistence boundary:
// even a probe result that carries model names on failure must write only the
// diagnostic rows, never channel_models or model_catalog.
func TestPersistProbeFailureNeverWritesModelsOrCatalog(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "failure-shape", Name: "Failure Shape", BaseURL: "https://example.invalid/v1",
		ProviderPreset: "openai", HeadersJSON: "{}", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if err := st.ReplaceChannelModels("failure-shape", []store.ChannelModelRecord{
		{Model: "existing-model", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceChannelModels() error = %v", err)
	}
	record, err := st.GetChannelConfig("failure-shape")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}

	probeErr := errors.New("upstream status: 503 Service Unavailable")
	completedAt := time.Now().UTC()
	result, err := NewService(st).PersistProbe(&ChannelProbe{
		ChannelUpdatedAt: record.UpdatedAt,
		Result: ProbeResult{
			ChannelID:       "failure-shape",
			Status:          "failed",
			ErrorText:       probeErr.Error(),
			FailureReason:   "upstream_error",
			Models:          []string{"should-not-be-written"},
			DiscoveredCount: 1,
			StartedAt:       completedAt.Add(-time.Millisecond),
			CompletedAt:     completedAt,
		},
		Err: probeErr,
	})
	if err != nil {
		t.Fatalf("PersistProbe() error = %v", err)
	}
	if result.Status != "failed" {
		t.Fatalf("PersistProbe() result status = %q, want failed", result.Status)
	}
	models, err := st.ListChannelModels("failure-shape", false)
	if err != nil {
		t.Fatalf("ListChannelModels() error = %v", err)
	}
	if len(models) != 1 || models[0].Model != "existing-model" {
		t.Fatalf("failed probe wrote channel models: %+v", models)
	}
	if _, err := st.GetModelCatalog("should-not-be-written"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed probe wrote model_catalog: error = %v, want sql.ErrNoRows", err)
	}
	runs, err := st.ListChannelProbeRuns("failure-shape", 10)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns() error = %v", err)
	}
	if len(runs) != 1 || runs[0].Status != "failed" {
		t.Fatalf("probe runs = %+v, want one failed diagnostic run", runs)
	}
	if !strings.Contains(runs[0].RequestMetaJSON, `"failure_reason":"upstream_error"`) {
		t.Fatalf("probe run meta = %q", runs[0].RequestMetaJSON)
	}
	after, err := st.GetChannelConfig("failure-shape")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if after.LastProbeStatus != "failed" || !after.LastProbeAt.IsZero() {
		t.Fatalf("channel after failed probe: status=%q anchor=%s", after.LastProbeStatus, after.LastProbeAt)
	}
}
