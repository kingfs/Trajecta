package opaudit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/store"
)

type recordingWriter struct {
	records []store.OperationAuditRecord
	err     error
}

func (w *recordingWriter) InsertOperationAudit(_ context.Context, record store.OperationAuditRecord) error {
	if w.err != nil {
		return w.err
	}
	w.records = append(w.records, record)
	return nil
}

func TestSanitizeChangeSummaryDropsSensitiveAndUnsafeValues(t *testing.T) {
	summary := map[string]any{
		"enabled":             false,
		"name":                "Alpha",
		"models_added":        []string{"gpt-4o", "claude-3-5-sonnet"},
		"credentials_updated": true,
		// Everything below must never reach change_summary_json.
		"api_key":        "sk-secret",
		"password":       "hunter2",
		"token":          "sk-token",
		"token_hash":     "deadbeef",
		"proxy_url":      "http://user:pass@proxy",
		"headers":        map[string]any{"Authorization": "Bearer secret"},
		"nested":         map[string]any{"a": "b"},
		"description":    "arbitrary text",
		"change_summary": map[string]any{"x": "y"},
	}
	got := SanitizeChangeSummary(summary)
	if len(got) != 4 {
		t.Fatalf("sanitized keys = %v, want only enabled/name/models_added/credentials_updated", got)
	}
	for _, forbidden := range []string{"api_key", "password", "token", "token_hash", "proxy_url", "headers", "nested", "description", "change_summary"} {
		if _, ok := got[forbidden]; ok {
			t.Fatalf("sensitive key %q survived sanitization", forbidden)
		}
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal sanitized summary: %v", err)
	}
	raw := string(encoded)
	for _, secret := range []string{"sk-secret", "hunter2", "sk-token", "deadbeef", "user:pass", "Bearer secret"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("serialized summary leaked %q: %s", secret, raw)
		}
	}
}

func TestSanitizeChangeSummaryKeepsOperationAndTokenPolicyFields(t *testing.T) {
	summary := map[string]any{
		"provider_preset":     "qwen_coding",
		"prefix":              "sk-abcdefgh",
		"allowed_models":      []string{"gpt-4o", "claude-3-5-sonnet"},
		"rpm_limit":           60,
		"timeout":             "3s",
		"max_result_bytes":    512,
		"redaction_arguments": true,
		"redaction_output":    false,
		"executor_count":      2,
	}
	got := SanitizeChangeSummary(summary)
	if len(got) != len(summary) {
		t.Fatalf("sanitized keys = %v, want all of %v", got, summary)
	}
	for key, want := range summary {
		if key == "allowed_models" {
			values, ok := got[key].([]string)
			if !ok || len(values) != 2 || values[0] != "claude-3-5-sonnet" || values[1] != "gpt-4o" {
				t.Fatalf("allowed_models = %#v, want sorted list", got[key])
			}
			continue
		}
		if got[key] != want {
			t.Fatalf("%s = %#v, want %#v", key, got[key], want)
		}
	}
}

func TestSanitizeChangeSummaryKeepsCredentialAuditFieldsAndOrder(t *testing.T) {
	summary := map[string]any{
		"credential_id":       "cred-1",
		"credential_name":     "backup",
		"credential_order":    []string{" cred-z ", "", "cred-a", "cred-m"},
		"key_replaced":        true,
		"position":            2,
		"enabled":             false,
		"credentials_updated": true,
		// Everything below must never reach change_summary_json.
		"api_key":             "sk-secret",
		"api_key_ciphertext":  "sk-secret",
		"credential_secret":   "sk-secret",
		"password":            "hunter2",
		"token":               "tok-secret",
		"credential_password": "hunter2",
	}
	got := SanitizeChangeSummary(summary)
	if len(got) != 7 {
		t.Fatalf("sanitized keys = %v, want the seven credential audit fields", got)
	}
	for _, forbidden := range []string{"api_key", "api_key_ciphertext", "credential_secret", "password", "token", "credential_password"} {
		if _, ok := got[forbidden]; ok {
			t.Fatalf("sensitive key %q survived sanitization", forbidden)
		}
	}
	if got["credential_id"] != "cred-1" || got["credential_name"] != "backup" || got["key_replaced"] != true ||
		got["position"] != 2 || got["enabled"] != false || got["credentials_updated"] != true {
		t.Fatalf("credential audit fields = %#v", got)
	}
	order, ok := got["credential_order"].([]string)
	if !ok || len(order) != 3 || order[0] != "cred-z" || order[1] != "cred-a" || order[2] != "cred-m" {
		t.Fatalf("credential_order = %#v, want trimmed input order [cred-z cred-a cred-m]", got["credential_order"])
	}
	raw := ChangeSummaryJSON(summary)
	for _, secret := range []string{"sk-secret", "hunter2", "tok-secret"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("serialized summary leaked %q: %s", secret, raw)
		}
	}
	if !strings.Contains(raw, `"credential_order":["cred-z","cred-a","cred-m"]`) {
		t.Fatalf("serialized credential_order is not in input order: %s", raw)
	}
}

func TestSanitizeChangeSummaryCredentialOrderBoundsAndNormalListSorting(t *testing.T) {
	long := strings.Repeat("x", 200)
	order := []string{"first", long}
	for i := 0; i < 60; i++ {
		order = append(order, "cred-"+string(rune('A'+i%26))+string(rune('a'+i/26)))
	}
	got := SanitizeChangeSummary(map[string]any{
		"credential_order": order,
		"allowed_models":   []string{"z-model", "a-model"},
	})
	values, ok := got["credential_order"].([]string)
	if !ok {
		t.Fatalf("credential_order = %#v, want a string list", got["credential_order"])
	}
	if len(values) != 50 {
		t.Fatalf("credential_order length = %d, want 50", len(values))
	}
	if values[0] != "first" || values[1] != strings.Repeat("x", 128) || values[2] != order[2] {
		t.Fatalf("credential_order prefix = %#v, want first entry, truncated long entry, then original order", values[:3])
	}
	models, ok := got["allowed_models"].([]string)
	if !ok || len(models) != 2 || models[0] != "a-model" || models[1] != "z-model" {
		t.Fatalf("allowed_models = %#v, want the existing sorted behavior", got["allowed_models"])
	}
}

func TestRecorderBuildRecordDefaultsAndSanitizes(t *testing.T) {
	writer := &recordingWriter{}
	recorder := NewRecorder(writer)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	recorder.now = func() time.Time { return now }
	err := recorder.Record(context.Background(), Entry{
		Source:        " MONITOR ",
		Action:        " channel.update ",
		Outcome:       "SUCCESS",
		ErrorCode:     "should-be-cleared",
		TargetType:    "CHANNEL",
		ChangeSummary: map[string]any{"enabled": false, "password": "hunter2"},
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}
	if len(writer.records) != 1 {
		t.Fatalf("wrote %d records, want 1", len(writer.records))
	}
	got := writer.records[0]
	if got.ID == "" || got.CreatedAt.IsZero() || got.OccurredAt.IsZero() {
		t.Fatalf("defaults not filled: %+v", got)
	}
	if got.Source != SourceMonitor || got.Outcome != OutcomeSuccess {
		t.Fatalf("source/outcome = %q/%q, want monitor/success", got.Source, got.Outcome)
	}
	if got.ErrorCode != "" {
		t.Fatalf("error_code on success = %q, want empty", got.ErrorCode)
	}
	if got.TargetType != "channel" {
		t.Fatalf("target_type = %q, want lowercased channel", got.TargetType)
	}
	if got.ChangeSummaryJSON != `{"enabled":false}` {
		t.Fatalf("change_summary_json = %q, want only whitelisted enabled", got.ChangeSummaryJSON)
	}
	if strings.Contains(got.ChangeSummaryJSON, "hunter2") {
		t.Fatal("change summary leaked password")
	}
}

func TestRecorderRequiresActionAndDefaultsOutcomeConservatively(t *testing.T) {
	writer := &recordingWriter{}
	recorder := NewRecorder(writer)
	if err := recorder.Record(context.Background(), Entry{Outcome: OutcomeSuccess}); err == nil {
		t.Fatal("Record(missing action) succeeded, want error")
	}
	if err := recorder.Record(context.Background(), Entry{Action: "channel.update"}); err != nil {
		t.Fatalf("Record(empty outcome) error = %v", err)
	}
	if writer.records[0].Outcome != OutcomeFailure {
		t.Fatalf("empty outcome stored as %q, want conservative failure", writer.records[0].Outcome)
	}
}

func TestErrorCodeAndOutcomeMapping(t *testing.T) {
	cases := []struct {
		status  int
		outcome string
		code    string
	}{
		{401, OutcomeDenied, "unauthorized"},
		{403, OutcomeDenied, "forbidden"},
		{400, OutcomeFailure, "validation_failed"},
		{404, OutcomeFailure, "not_found"},
		{409, OutcomeFailure, "conflict"},
		{413, OutcomeFailure, "payload_too_large"},
		{429, OutcomeFailure, "rate_limited"},
		{500, OutcomeFailure, "internal_error"},
		{503, OutcomeFailure, "unavailable"},
		{302, OutcomeFailure, "http_302"},
		{307, OutcomeFailure, "http_307"},
	}
	for _, tc := range cases {
		if got := OutcomeForStatus(tc.status); got != tc.outcome {
			t.Errorf("OutcomeForStatus(%d) = %q, want %q", tc.status, got, tc.outcome)
		}
		if got := ErrorCodeForStatus(tc.status); got != tc.code {
			t.Errorf("ErrorCodeForStatus(%d) = %q, want %q", tc.status, got, tc.code)
		}
	}
	if got := ErrorCodeForAuthError(errors.New("user \"bob\" already exists")); got != "user_exists" {
		t.Errorf("ErrorCodeForAuthError(exists) = %q", got)
	}
	if got := ErrorCodeForAuthError(errors.New("password must be at least 8 characters")); got != "password_too_short" {
		t.Errorf("ErrorCodeForAuthError(password) = %q", got)
	}
	if got := ErrorCodeForAuthError(errors.New("super secret sk-123 invalid")); got == "super secret sk-123 invalid" || got != "auth_write_failed" {
		t.Errorf("ErrorCodeForAuthError(unknown) = %q, want stable auth_write_failed", got)
	}
	if got := ErrorCodeForAuthError(context.Canceled); got != "canceled" {
		t.Errorf("ErrorCodeForAuthError(canceled) = %q", got)
	}
}

func TestAuthSinkRecordsSuccessFailureAndMarksRequestHandled(t *testing.T) {
	writer := &recordingWriter{}
	recorder := NewRecorder(writer)
	sink := NewAuthSink(recorder, Meta{Source: SourceCLI, ActorUsername: "os-user"})

	// CLI path: no request state, default CLI metadata supplies the actor.
	if err := sink.RecordAudit(context.Background(), auth.AuditEvent{
		Action: "auth.user.create", TargetType: "user", TargetID: "admin", TargetLabel: "admin",
		ChangeSummary: map[string]any{"role": "admin", "password": "hunter2"},
	}); err != nil {
		t.Fatalf("RecordAudit(cli) error = %v", err)
	}
	cliRecord := writer.records[0]
	if cliRecord.Source != SourceCLI || cliRecord.ActorUsername != "os-user" || cliRecord.Outcome != OutcomeSuccess {
		t.Fatalf("CLI audit record = %+v", cliRecord)
	}
	if cliRecord.ChangeSummaryJSON != `{"role":"admin"}` {
		t.Fatalf("CLI change summary = %q, want role only", cliRecord.ChangeSummaryJSON)
	}

	// Monitor path: request state overrides source/actor/route and is marked handled.
	state := NewRequestState(Meta{
		Source: SourceMonitor, RequestID: "req-1", HTTPMethod: "PATCH",
		RoutePattern: "/api/channels/{channel_id}", ClientIP: "192.0.2.9", UserAgent: "test-agent",
	})
	state.SetActor(7, "carol", "admin")
	ctx := WithRequestState(context.Background(), state)
	if err := sink.RecordAudit(ctx, auth.AuditEvent{
		Action: "auth.token.create", TargetType: "api_token", TargetID: "12", TargetLabel: "agent",
		ChangeSummary: map[string]any{"name": "agent", "scope": "all"},
	}); err != nil {
		t.Fatalf("RecordAudit(monitor success) error = %v", err)
	}
	monitorRecord := writer.records[1]
	if monitorRecord.Source != SourceMonitor || monitorRecord.ActorUserID != 7 || monitorRecord.ActorUsername != "carol" ||
		monitorRecord.ActorRole != "admin" || monitorRecord.RequestID != "req-1" || monitorRecord.RoutePattern != "/api/channels/{channel_id}" {
		t.Fatalf("Monitor audit record = %+v", monitorRecord)
	}
	if _, _, handled := state.Snapshot(); !handled {
		t.Fatal("state was not marked handled after auth audit row")
	}

	// Failure maps the raw error to a stable code and never persists the error text.
	failState := NewRequestState(Meta{Source: SourceMonitor, Action: "auth.user.create"})
	failCtx := WithRequestState(context.Background(), failState)
	if err := sink.RecordAudit(failCtx, auth.AuditEvent{
		Action: "auth.user.create", TargetType: "user", TargetID: "bob",
		Err: errors.New("user \"bob\" already exists; sk-should-not-be-stored"),
	}); err != nil {
		t.Fatalf("RecordAudit(monitor failure) error = %v", err)
	}
	failRecord := writer.records[2]
	if failRecord.Outcome != OutcomeFailure || failRecord.ErrorCode != "user_exists" {
		t.Fatalf("failure outcome/code = %q/%q, want failure/user_exists", failRecord.Outcome, failRecord.ErrorCode)
	}
	if strings.Contains(failRecord.ErrorCode, "sk-") || strings.Contains(failRecord.TargetLabel, "sk-") {
		t.Fatalf("failure record leaked raw error text: %+v", failRecord)
	}
}

func TestEntryFromMetaAndRecordSuccessInTx(t *testing.T) {
	writer := &recordingWriter{}
	recorder := NewRecorder(writer)
	state := NewRequestState(Meta{
		Source: SourceMonitor, Action: "channel.update", TargetType: "channel", TargetID: "alpha",
		HTTPMethod: "PATCH", RoutePattern: "/api/channels/{channel_id}", RequestID: "req-9",
	})
	state.SetActor(3, "dana", "admin")
	state.SetTarget("channel", "alpha", "Alpha")
	state.SetChangeSummary(map[string]any{"enabled": true})
	ctx := WithRequestState(context.Background(), state)
	if err := RecordSuccessInTx(ctx, recorder, writer); err != nil {
		t.Fatalf("RecordSuccessInTx() error = %v", err)
	}
	if len(writer.records) != 1 {
		t.Fatalf("wrote %d records, want 1", len(writer.records))
	}
	got := writer.records[0]
	if got.Action != "channel.update" || got.Outcome != OutcomeSuccess || got.TargetLabel != "Alpha" ||
		got.ActorUsername != "dana" || got.RequestID != "req-9" || got.ChangeSummaryJSON != `{"enabled":true}` {
		t.Fatalf("atomic success record = %+v", got)
	}
	if _, _, handled := state.Snapshot(); handled {
		t.Fatal("RecordSuccessInTx must not mark handled before the transaction commits")
	}
	MarkHandled(ctx)
	if _, _, handled := state.Snapshot(); !handled {
		t.Fatal("MarkHandled() did not mark the request")
	}
}

func TestRequestStateClearChangeSummary(t *testing.T) {
	state := NewRequestState(Meta{Source: SourceMonitor, Action: "channel.update"})
	state.SetChangeSummary(map[string]any{"enabled": true, "name": "Alpha"})
	state.ClearChangeSummary()
	meta, summary, handled := state.Snapshot()
	if meta.Action != "channel.update" || meta.Source != SourceMonitor {
		t.Fatalf("meta after clear = %+v", meta)
	}
	if len(summary) != 0 || handled {
		t.Fatalf("summary after clear = %+v handled=%v, want empty/false", summary, handled)
	}
	// A later handler can still stage its own summary after a rollback.
	state.SetChangeSummary(map[string]any{"deleted": true})
	if _, summary, _ = state.Snapshot(); summary["deleted"] != true {
		t.Fatalf("summary after re-stage = %+v, want deleted=true", summary)
	}
}
