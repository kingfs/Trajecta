package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/store"
)

func channelProbeTestStore(t *testing.T, baseURL string, lastProbe time.Time, models []store.ChannelModelRecord) *store.Store {
	t.Helper()
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	record := store.ChannelConfigRecord{
		ID:               "primary",
		Name:             "Primary",
		BaseURL:          baseURL,
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-probe"),
		HeadersJSON:      "{}",
		Enabled:          true,
		ModelDiscovery:   "list_models",
	}
	if !lastProbe.IsZero() {
		record.LastProbeAt = lastProbe
		record.LastProbeStatus = "success"
	}
	if _, err := st.UpsertChannelConfig(record); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if len(models) > 0 {
		if err := st.ReplaceChannelModels("primary", models); err != nil {
			t.Fatalf("ReplaceChannelModels() error = %v", err)
		}
	}
	return st
}

func postChannelProbe(t *testing.T, handler http.Handler, payload string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/channels/primary/probe", strings.NewReader(payload)))
	return rr
}

// A hanging /models probe must not hold the configuration transaction: a
// concurrent channel PATCH has to complete while the probe is still waiting on
// the upstream. Once the channel changed, the late probe result is stale and
// must not be persisted over the newer configuration.
func TestChannelProbeHangingModelsDoesNotBlockConcurrentChannelPatch(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	var releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			startedOnce.Do(func() { close(started) })
			<-release
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer func() {
		releaseProbe()
		upstreamServer.Close()
	}()

	lastProbe := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	st := channelProbeTestStore(t, upstreamServer.URL+"/v1", lastProbe, nil)
	handler := channelDetailAPIHandler(st, nil, nil)

	probeDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		probeDone <- postChannelProbe(t, handler, `{"detect_provider":false,"enable_discovered":true}`)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("probe never reached the upstream /models endpoint")
	}
	// Give the probe a distinct timestamp before the concurrent channel write.
	time.Sleep(10 * time.Millisecond)

	patchDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/channels/primary", strings.NewReader(`{"name":"Primary Renamed"}`))
		handler.ServeHTTP(rr, req)
		patchDone <- rr
	}()
	select {
	case rr := <-patchDone:
		if rr.Code != http.StatusOK {
			t.Fatalf("PATCH /api/channels while probe hangs: status = %d, body = %s", rr.Code, rr.Body.String())
		}
	case <-time.After(2 * time.Second):
		releaseProbe()
		t.Fatal("PATCH /api/channels blocked behind a hanging probe (probe still holds the configuration transaction)")
	}

	renamed, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if renamed.Name != "Primary Renamed" {
		t.Fatalf("channel name = %q, want Primary Renamed", renamed.Name)
	}

	releaseProbe()
	select {
	case rr := <-probeDone:
		if rr.Code != http.StatusConflict {
			t.Fatalf("stale probe status = %d, want 409; body = %s", rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), "changed while the probe was running") {
			t.Fatalf("stale probe body = %s", rr.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale probe did not finish after the upstream was released")
	}

	// The stale probe wrote neither models nor diagnostics over the newer config.
	record, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if record.Name != "Primary Renamed" || record.LastProbeStatus != "success" || !record.LastProbeAt.Equal(lastProbe) {
		t.Fatalf("stale probe changed the channel row: %+v", record)
	}
	models, err := st.ListChannelModels("primary", false)
	if err != nil {
		t.Fatalf("ListChannelModels() error = %v", err)
	}
	if len(models) != 0 {
		t.Fatalf("stale probe wrote models: %+v", models)
	}
	runs, err := st.ListChannelProbeRuns("primary", 10)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns() error = %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("stale probe wrote probe runs: %+v", runs)
	}
	if _, err := st.GetModelCatalog("gpt-5"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetModelCatalog(gpt-5) error = %v, want sql.ErrNoRows", err)
	}
}

// A failed probe returns 502 and records only its channel status and diagnostic
// probe run; it never writes channel_models or model_catalog rows and does not
// move the successful-probe availability anchor.
func TestChannelProbeFailureWritesOnlyDiagnostics(t *testing.T) {
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
	}))
	defer upstreamServer.Close()

	anchor := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	st := channelProbeTestStore(t, upstreamServer.URL+"/v1", anchor, []store.ChannelModelRecord{
		{Model: "manual-model", Source: "manual", Enabled: true, LastProbeAt: anchor},
	})
	handler := channelDetailAPIHandler(st, nil, nil)

	rr := postChannelProbe(t, handler, `{"detect_provider":false}`)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("failed probe status = %d, want 502; body = %s", rr.Code, rr.Body.String())
	}
	var probe channelProbeResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &probe); err != nil {
		t.Fatalf("json.Unmarshal(probe) error = %v; body = %s", err, rr.Body.String())
	}
	if probe.Status != "failed" || probe.FailureReason != "upstream_error" || probe.DiscoveredCount != 0 {
		t.Fatalf("probe = %+v", probe)
	}
	if strings.Contains(rr.Body.String(), "sk-probe") {
		t.Fatalf("probe response leaked the API key: %s", rr.Body.String())
	}

	// Diagnostics are committed in their own short transaction and remain visible.
	runs, err := st.ListChannelProbeRuns("primary", 10)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns() error = %v", err)
	}
	if len(runs) != 1 || runs[0].Status != "failed" || !strings.Contains(runs[0].RequestMetaJSON, `"failure_reason":"upstream_error"`) {
		t.Fatalf("probe runs = %+v", runs)
	}
	record, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if record.LastProbeStatus != "failed" || record.LastProbeError == "" {
		t.Fatalf("channel probe status/error = %q/%q", record.LastProbeStatus, record.LastProbeError)
	}
	if !record.LastProbeAt.Equal(anchor) {
		t.Fatalf("failed probe moved last_probe_at: %s -> %s", anchor, record.LastProbeAt)
	}

	// No model or catalogue rows were written by the failed probe; the
	// operator-declared model is untouched.
	models, err := st.ListChannelModels("primary", false)
	if err != nil {
		t.Fatalf("ListChannelModels() error = %v", err)
	}
	if len(models) != 1 || models[0].Model != "manual-model" || !models[0].LastProbeAt.Equal(anchor) {
		t.Fatalf("failed probe changed channel models: %+v", models)
	}
	catalogCount, err := st.EntClient().ModelCatalog.Query().Count(context.Background())
	if err != nil {
		t.Fatalf("model catalog count error = %v", err)
	}
	if catalogCount != 0 {
		t.Fatalf("failed probe wrote model_catalog rows: %d", catalogCount)
	}
}

// The provider-probe apply endpoint also performs its route probes outside the
// configuration transaction, so a slow upstream cannot block a channel PATCH.
// The report carries each channel's snapshot updated_at; when the channel is
// edited while the route probe hangs, apply skips that channel instead of
// writing suggestions derived from the old configuration.
func TestProviderProbeApplySkipsChannelChangedDuringProbe(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	var releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseProbe()
	probeClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		startedOnce.Do(func() { close(started) })
		<-release
		status := http.StatusNotFound
		switch req.URL.Path {
		case "/v1/models":
			status = http.StatusOK
		case "/v1/responses":
			status = http.StatusBadRequest
		}
		return &http.Response{
			StatusCode: status,
			Status:     http.StatusText(status),
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{}`)),
			Request:    req,
		}, nil
	})}

	st := channelProbeTestStore(t, "https://probe.local/v1", time.Time{}, nil)
	handler := providerProbeReportApplyAPIHandler(st, nil, channel.NewService(st).WithHTTPClient(probeClient))

	applyDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/provider-probe/report/apply", strings.NewReader(`{"channel_id":"primary"}`))
		handler.ServeHTTP(rr, req)
		applyDone <- rr
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider probe apply never reached the upstream")
	}
	time.Sleep(10 * time.Millisecond)

	patchDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/channels/primary", strings.NewReader(`{"name":"Primary Renamed"}`))
		channelDetailAPIHandler(st, nil, nil).ServeHTTP(rr, req)
		patchDone <- rr
	}()
	select {
	case rr := <-patchDone:
		if rr.Code != http.StatusOK {
			t.Fatalf("PATCH /api/channels while provider probe hangs: status = %d, body = %s", rr.Code, rr.Body.String())
		}
	case <-time.After(2 * time.Second):
		releaseProbe()
		t.Fatal("PATCH /api/channels blocked behind a hanging provider probe apply")
	}

	releaseProbe()
	select {
	case rr := <-applyDone:
		if rr.Code != http.StatusOK {
			t.Fatalf("provider probe apply status = %d, body = %s", rr.Code, rr.Body.String())
		}
		var result channel.ProviderProbeApplyResult
		if err := json.Unmarshal(rr.Body.Bytes(), &result); err != nil {
			t.Fatalf("json.Unmarshal(result) error = %v; body = %s", err, rr.Body.String())
		}
		if len(result.Report.Reports) != 1 || result.Report.Reports[0].Status != "detected" {
			t.Fatalf("report = %+v, want one detected channel", result.Report.Reports)
		}
		if len(result.Applied) != 1 || result.Applied[0].Applied {
			t.Fatalf("applied = %+v, want the changed channel skipped", result.Applied)
		}
		if !strings.Contains(result.Applied[0].SkippedReason, "channel changed while the probe was running") {
			t.Fatalf("skipped_reason = %q, want the snapshot fence reason", result.Applied[0].SkippedReason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provider probe apply did not finish after the upstream was released")
	}

	record, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if record.Name != "Primary Renamed" {
		t.Fatalf("channel name = %q, want Primary Renamed", record.Name)
	}
	if record.APIType != "" || record.ProtocolFamily != "" {
		t.Fatalf("stale apply wrote suggestions: api_type=%q protocol_family=%q", record.APIType, record.ProtocolFamily)
	}
	if strings.TrimSpace(record.CapabilitiesJSON) != "{}" {
		t.Fatalf("stale apply wrote capabilities: %q", record.CapabilitiesJSON)
	}
}

// A failed probe whose channel was edited while the probe was running is
// rejected by the snapshot fence: it returns 409 and writes neither status nor
// diagnostics over the newer configuration.
func TestStaleFailedChannelProbeWritesNoDiagnostics(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	var releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startedOnce.Do(func() { close(started) })
		<-release
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
	}))
	defer func() {
		releaseProbe()
		upstreamServer.Close()
	}()

	anchor := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	st := channelProbeTestStore(t, upstreamServer.URL+"/v1", anchor, nil)
	handler := channelDetailAPIHandler(st, nil, nil)

	probeDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		probeDone <- postChannelProbe(t, handler, `{"detect_provider":false}`)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("failed probe never reached the upstream /models endpoint")
	}
	time.Sleep(10 * time.Millisecond)
	patchRR := httptest.NewRecorder()
	handler.ServeHTTP(patchRR, httptest.NewRequest(http.MethodPatch, "/api/channels/primary", strings.NewReader(`{"name":"Primary Renamed"}`)))
	if patchRR.Code != http.StatusOK {
		t.Fatalf("PATCH during failed probe status = %d, body = %s", patchRR.Code, patchRR.Body.String())
	}

	releaseProbe()
	select {
	case rr := <-probeDone:
		if rr.Code != http.StatusConflict {
			t.Fatalf("stale failed probe status = %d, want 409; body = %s", rr.Code, rr.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale failed probe did not finish after the upstream was released")
	}

	record, err := st.GetChannelConfig("primary")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if record.Name != "Primary Renamed" || record.LastProbeStatus != "success" || !record.LastProbeAt.Equal(anchor) {
		t.Fatalf("stale failed probe changed the channel row: %+v", record)
	}
	runs, err := st.ListChannelProbeRuns("primary", 10)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns() error = %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("stale failed probe wrote diagnostics: %+v", runs)
	}
}

// Deleting the channel while a probe is in flight must not surface a 500 with
// raw SQL error text: the probe write-back maps it to a clean 404.
func TestChannelDeletedDuringProbeReturnsNotFound(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	var releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			startedOnce.Do(func() { close(started) })
			<-release
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer func() {
		releaseProbe()
		upstreamServer.Close()
	}()

	st := channelProbeTestStore(t, upstreamServer.URL+"/v1", time.Time{}, nil)
	handler := channelDetailAPIHandler(st, nil, nil)

	probeDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		probeDone <- postChannelProbe(t, handler, `{"detect_provider":false,"enable_discovered":true}`)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("probe never reached the upstream /models endpoint")
	}
	deleteRR := httptest.NewRecorder()
	handler.ServeHTTP(deleteRR, httptest.NewRequest(http.MethodDelete, "/api/channels/primary", nil))
	if deleteRR.Code != http.StatusOK {
		t.Fatalf("DELETE during probe status = %d, body = %s", deleteRR.Code, deleteRR.Body.String())
	}

	releaseProbe()
	select {
	case rr := <-probeDone:
		if rr.Code != http.StatusNotFound {
			t.Fatalf("probe on deleted channel status = %d, want 404; body = %s", rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), "channel not found") || strings.Contains(rr.Body.String(), "sql:") {
			t.Fatalf("probe on deleted channel body = %s, want clean channel not found", rr.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("probe on deleted channel did not finish")
	}
	runs, err := st.ListChannelProbeRuns("primary", 10)
	if err != nil {
		t.Fatalf("ListChannelProbeRuns() error = %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("deleted channel probe wrote runs: %+v", runs)
	}
}

// The probe's request context deadline cancels an in-flight /models call
// instead of letting the handler wait for the client timeout.
func TestChannelProbeDeadlineCancelsHangingUpstream(t *testing.T) {
	previous := channelProbeTimeout
	channelProbeTimeout = 120 * time.Millisecond
	t.Cleanup(func() { channelProbeTimeout = previous })

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			http.Error(w, "slow upstream", http.StatusGatewayTimeout)
		}
	}))
	defer upstreamServer.Close()

	st := channelProbeTestStore(t, upstreamServer.URL+"/v1", time.Time{}, nil)
	handler := channelDetailAPIHandler(st, nil, nil)
	startedAt := time.Now()
	rr := postChannelProbe(t, handler, `{"detect_provider":false}`)
	elapsed := time.Since(startedAt)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("timed-out probe status = %d, want 502; body = %s", rr.Code, rr.Body.String())
	}
	var probe channelProbeResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &probe); err != nil {
		t.Fatalf("json.Unmarshal(probe) error = %v; body = %s", err, rr.Body.String())
	}
	if probe.Status != "failed" || probe.FailureReason != "network_error" {
		t.Fatalf("probe = %+v, want failed/network_error from the request deadline", probe)
	}
	if elapsed >= 1500*time.Millisecond {
		t.Fatalf("probe took %s; the request deadline did not cancel the upstream call", elapsed)
	}
	runs, err := st.ListChannelProbeRuns("primary", 10)
	if err != nil || len(runs) != 1 || runs[0].Status != "failed" {
		t.Fatalf("probe runs = %+v, %v; want one failed diagnostic run", runs, err)
	}
}
