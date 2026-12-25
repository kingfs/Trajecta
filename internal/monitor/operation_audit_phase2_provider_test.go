package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
)

func phase2ProviderProbeApplyMux(t *testing.T, st *store.Store) *http.ServeMux {
	t.Helper()
	return muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{
		ChannelService: channel.NewService(st),
	})
}

// Provider probe apply commits its success row in the same configuration
// transaction as the persisted channel suggestions; target_id is the requested
// channel or "all", and applied/skipped counts count the per-channel outcomes.
func TestOperationAuditRecordsProviderProbeApplyWrites(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
		case "/v1/chat/completions":
			http.Error(w, "missing model", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "apply-channel",
		Name:             "Apply Channel",
		BaseURL:          upstream.URL + "/v1",
		APIKeyCiphertext: []byte("sk-apply-audit-secret"),
		HeadersJSON:      `{"Authorization":"Bearer header-audit-secret"}`,
		Enabled:          true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}

	mux := phase2ProviderProbeApplyMux(t, st)

	// Empty channel_id applies to every probeable channel ("all").
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-probe/report/apply", `{}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST provider-probe apply (all) = %d, body=%s", rr.Code, rr.Body.String())
	}
	var first channel.ProviderProbeApplyResult
	if err := json.Unmarshal(rr.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode provider probe apply result: %v", err)
	}
	if len(first.Applied) != 1 || !first.Applied[0].Applied {
		t.Fatalf("first provider probe apply = %+v, want one applied channel", first.Applied)
	}
	rows := operationAuditsByAction(t, st, opaudit.ActionProviderProbeApply)
	if len(rows) != 1 {
		t.Fatalf("provider.probe_apply rows = %d, want 1; rows=%s", len(rows), dumpOperationAudits(t, st))
	}
	assertMonitorSuccessAudit(t, rows[0], opaudit.ActionProviderProbeApply, http.MethodPost,
		"/api/provider-probe/report/apply", "channel", "all", "", `{"applied_count":1,"skipped_count":0}`)

	// Re-applying the same channel now has no missing fields: one skipped item.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-probe/report/apply", `{"channel_id":"apply-channel"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST provider-probe apply (channel) = %d, body=%s", rr.Code, rr.Body.String())
	}
	var second channel.ProviderProbeApplyResult
	if err := json.Unmarshal(rr.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second provider probe apply result: %v", err)
	}
	if len(second.Applied) != 1 || second.Applied[0].Applied {
		t.Fatalf("second provider probe apply = %+v, want one skipped channel", second.Applied)
	}
	rows = operationAuditsByAction(t, st, opaudit.ActionProviderProbeApply)
	if len(rows) != 2 {
		t.Fatalf("provider.probe_apply rows = %d, want 2; rows=%s", len(rows), dumpOperationAudits(t, st))
	}
	assertMonitorSuccessAudit(t, rows[0], opaudit.ActionProviderProbeApply, http.MethodPost,
		"/api/provider-probe/report/apply", "channel", "apply-channel", "", `{"applied_count":0,"skipped_count":1}`)

	// Unknown channel: 400 failure row keeps the requested channel target.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-probe/report/apply", `{"channel_id":"missing-channel"}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("provider-probe apply missing channel = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	failure := auditRowByActionOutcome(t, st, opaudit.ActionProviderProbeApply, opaudit.OutcomeFailure)
	if failure.ErrorCode != "validation_failed" || failure.TargetType != "channel" ||
		failure.TargetID != "missing-channel" || failure.TargetLabel != "" || failure.ChangeSummaryJSON != `{}` ||
		failure.RoutePattern != "/api/provider-probe/report/apply" {
		t.Fatalf("provider-probe apply failure row = %+v", failure)
	}

	// Viewer attempt: denied row carries the route-derived target type and actor.
	viewerMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()}, RouteOptions{
		ChannelService: channel.NewService(st),
	})
	rr = httptest.NewRecorder()
	viewerMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-probe/report/apply", `{}`))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer provider-probe apply = %d, want 403", rr.Code)
	}
	denied := auditRowByActionOutcome(t, st, opaudit.ActionProviderProbeApply, opaudit.OutcomeDenied)
	if denied.ErrorCode != "forbidden" || denied.ActorUsername != "viewer" ||
		denied.TargetType != "channel" || denied.ChangeSummaryJSON != `{}` {
		t.Fatalf("provider-probe apply denied row = %+v", denied)
	}

	if raw := dumpOperationAudits(t, st); strings.Contains(raw, "sk-apply-audit-secret") || strings.Contains(raw, "header-audit-secret") {
		t.Fatalf("provider proceed audit rows leaked channel credentials: %s", raw)
	}
}

func phase2ModelDetectMux(t *testing.T, st *store.Store, svc *channel.Service) *http.ServeMux {
	t.Helper()
	targets, err := svc.RuntimeTargets()
	if err != nil {
		t.Fatalf("RuntimeTargets() error = %v", err)
	}
	rtr, err := router.New(&config.Config{Upstreams: targets})
	if err != nil {
		t.Fatalf("router.New() error = %v", err)
	}
	if err := rtr.Initialize(); err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	t.Cleanup(rtr.Close)
	return muxWithPrincipal(t, st, staticPrincipalVerifier{principal: adminTestPrincipal()}, RouteOptions{
		Router:         rtr,
		ChannelService: svc,
	})
}

// Provider model detect persists its decisive supports_* values and its audit
// row in one configuration transaction. The summary carries the requested
// model/overwrite flag and per-model applied/skipped counts.
func TestOperationAuditRecordsProviderModelDetectWrites(t *testing.T) {
	upstream := modelDetectChatAndResponsesUpstream(t, true, nil)
	st := newModelDetectTestStore(t, upstream.URL+"/v1", "chat_completions", "openai_compatible", "", "", "{}", []store.ChannelModelRecord{
		{Model: "gpt-5", Source: "manual", Enabled: true},
	})
	svc := channel.NewService(st).WithHTTPClient(&http.Client{Timeout: 5 * time.Second})
	mux := phase2ModelDetectMux(t, st, svc)

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-model-detect", `{"channel_id":"nim","model":"gpt-5"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST provider-model-detect = %d, body=%s", rr.Code, rr.Body.String())
	}
	rows := operationAuditsByAction(t, st, opaudit.ActionProviderModelDetect)
	if len(rows) != 1 {
		t.Fatalf("provider.model_detect rows = %d, want 1; rows=%s", len(rows), dumpOperationAudits(t, st))
	}
	assertMonitorSuccessAudit(t, rows[0], opaudit.ActionProviderModelDetect, http.MethodPost,
		"/api/provider-model-detect", "channel", "nim", "",
		`{"applied_count":1,"model":"gpt-5","overwrite":false,"skipped_count":0}`)
	record := channelModelRecordFor(t, st, "gpt-5")
	if record.SupportsChatCompletions == nil || *record.SupportsChatCompletions == 0 {
		t.Fatalf("supports_chat_completions not persisted: %+v", record.SupportsChatCompletions)
	}
	if record.SupportsResponses == nil || *record.SupportsResponses != 0 {
		t.Fatalf("supports_responses not persisted: %+v", record.SupportsResponses)
	}

	// No overwrite and already configured: the model is skipped, not rewritten.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-model-detect", `{"channel_id":"nim","model":"gpt-5"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("second POST provider-model-detect = %d, body=%s", rr.Code, rr.Body.String())
	}
	rows = operationAuditsByAction(t, st, opaudit.ActionProviderModelDetect)
	if len(rows) != 2 {
		t.Fatalf("provider.model_detect rows = %d, want 2; rows=%s", len(rows), dumpOperationAudits(t, st))
	}
	assertMonitorSuccessAudit(t, rows[0], opaudit.ActionProviderModelDetect, http.MethodPost,
		"/api/provider-model-detect", "channel", "nim", "",
		`{"applied_count":0,"model":"gpt-5","overwrite":false,"skipped_count":1}`)

	// Unknown channel: 404 failure row carries the body channel target.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-model-detect", `{"channel_id":"missing-channel"}`))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("provider-model-detect missing channel = %d, want 404; body=%s", rr.Code, rr.Body.String())
	}
	failure := auditRowByActionOutcome(t, st, opaudit.ActionProviderModelDetect, opaudit.OutcomeFailure)
	if failure.ErrorCode != "not_found" || failure.TargetType != "channel" ||
		failure.TargetID != "missing-channel" || failure.ChangeSummaryJSON != `{}` ||
		failure.RoutePattern != "/api/provider-model-detect" {
		t.Fatalf("provider-model-detect failure row = %+v", failure)
	}

	// Missing channel_id: 400 failure row has no body-derived target.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-model-detect", `{"channel_id":" "}`))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("provider-model-detect empty channel = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	emptyFailure := auditRowByActionOutcome(t, st, opaudit.ActionProviderModelDetect, opaudit.OutcomeFailure)
	if emptyFailure.ErrorCode != "validation_failed" || emptyFailure.TargetType != "channel" ||
		emptyFailure.TargetID != "" || emptyFailure.ChangeSummaryJSON != `{}` {
		t.Fatalf("provider-model-detect empty-channel failure row = %+v", emptyFailure)
	}

	// Viewer attempt: denied row, no target body parsed.
	viewerMux := muxWithPrincipal(t, st, staticPrincipalVerifier{principal: viewerTestPrincipal()}, RouteOptions{
		Router:         nil,
		ChannelService: svc,
	})
	rr = httptest.NewRecorder()
	viewerMux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-model-detect", `{"channel_id":"nim"}`))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer provider-model-detect = %d, want 403", rr.Code)
	}
	denied := auditRowByActionOutcome(t, st, opaudit.ActionProviderModelDetect, opaudit.OutcomeDenied)
	if denied.ErrorCode != "forbidden" || denied.ActorUsername != "viewer" ||
		denied.TargetType != "channel" || denied.ChangeSummaryJSON != `{}` {
		t.Fatalf("provider-model-detect denied row = %+v", denied)
	}
}

// If the audit insert fails, the configuration transaction rolls back: neither
// provider probe suggestions nor model-detect supports_* values persist, and no
// success row is left behind.
func TestOperationAuditWriteFailureRollsBackProviderWrites(t *testing.T) {
	const failTrigger = `CREATE TRIGGER fail_operation_audit_insert BEFORE INSERT ON operation_audit_logs BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`

	t.Run("provider probe apply", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
			case "/v1/chat/completions":
				http.Error(w, "missing model", http.StatusBadRequest)
			default:
				http.NotFound(w, r)
			}
		}))
		defer upstream.Close()

		st, err := newTestStore(t.TempDir())
		if err != nil {
			t.Fatalf("newTestStore() error = %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
			ID:             "apply-channel",
			Name:           "Apply Channel",
			BaseURL:        upstream.URL + "/v1",
			HeadersJSON:    "{}",
			Enabled:        true,
			ModelDiscovery: "list_models",
		}); err != nil {
			t.Fatalf("UpsertChannelConfig() error = %v", err)
		}
		if _, err := st.EntClient().ExecContext(context.Background(), failTrigger); err != nil {
			t.Fatalf("create audit failure trigger: %v", err)
		}

		mux := phase2ProviderProbeApplyMux(t, st)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-probe/report/apply", `{}`))
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("provider-probe apply with failing audit = %d, want 500; body=%s", rr.Code, rr.Body.String())
		}
		record, err := st.GetChannelConfig("apply-channel")
		if err != nil {
			t.Fatalf("GetChannelConfig() error = %v", err)
		}
		if record.APIType != "" || record.ProtocolFamily != "" ||
			(strings.TrimSpace(record.CapabilitiesJSON) != "" && strings.TrimSpace(record.CapabilitiesJSON) != "{}") {
			t.Fatalf("provider-probe suggestions committed despite audit failure: %+v", record)
		}
		if rows := listAllOperationAudits(t, st); len(rows) != 0 {
			t.Fatalf("provider-probe audit rows written despite failing insert: %s", dumpOperationAudits(t, st))
		}
	})

	t.Run("provider model detect", func(t *testing.T) {
		upstream := modelDetectChatAndResponsesUpstream(t, false, nil)
		st := newModelDetectTestStore(t, upstream.URL+"/v1", "chat_completions", "openai_compatible", "", "", "{}", []store.ChannelModelRecord{
			{Model: "gpt-5", Source: "manual", Enabled: true},
		})
		svc := channel.NewService(st).WithHTTPClient(&http.Client{Timeout: 5 * time.Second})
		mux := phase2ModelDetectMux(t, st, svc)
		if _, err := st.EntClient().ExecContext(context.Background(), failTrigger); err != nil {
			t.Fatalf("create audit failure trigger: %v", err)
		}

		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authedRequest(http.MethodPost, "/api/provider-model-detect", `{"channel_id":"nim","model":"gpt-5"}`))
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("provider-model-detect with failing audit = %d, want 500; body=%s", rr.Code, rr.Body.String())
		}
		record := channelModelRecordFor(t, st, "gpt-5")
		if record.SupportsChatCompletions != nil || record.SupportsResponses != nil {
			t.Fatalf("detected supports_* values committed despite audit failure: %+v %+v", record.SupportsChatCompletions, record.SupportsResponses)
		}
		if rows := listAllOperationAudits(t, st); len(rows) != 0 {
			t.Fatalf("model-detect audit rows written despite failing insert: %s", dumpOperationAudits(t, st))
		}
	})
}
