package cli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
)

type operationAuditQueryEnvelope struct {
	OK      bool   `json:"ok"`
	Command string `json:"command"`
	Result  struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
		Limit int              `json:"limit"`

		NextCursor  string `json:"next_cursor"`
		HasMore     bool   `json:"has_more"`
		RefreshedAt string `json:"refreshed_at"`
	} `json:"result"`
	Warnings []string `json:"warnings"`
	Error    *struct {
		Code     string `json:"code"`
		Category string `json:"category"`
		Message  string `json:"message"`
		Field    string `json:"field"`
	} `json:"error"`
}

// operationAuditSeedRows creates a SQLite-backed CLI config and four audit rows
// spanning two UTC days, two sources, two outcomes and several safe columns.
func operationAuditSeedRows(t *testing.T, dir string) string {
	t.Helper()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	base := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	rows := []store.OperationAuditRecord{
		{
			ID:                "row-a",
			OccurredAt:        base,
			CreatedAt:         base,
			Source:            "cli",
			ActorUsername:     "alice",
			Action:            "bundle.export",
			TargetType:        "bundle",
			TargetID:          "/tmp/a.tar.gz",
			Outcome:           "success",
			ChangeSummaryJSON: `{"cassettes":2,"tables":1}`,
		},
		{
			ID:                "row-b",
			OccurredAt:        base.Add(15*time.Hour + 30*time.Minute), // 2026-12-10T23:30:00Z
			CreatedAt:         base,
			Source:            "monitor",
			ActorUserID:       7,
			ActorUsername:     "bob",
			ActorRole:         "admin",
			ActorTokenID:      3,
			ActorTokenPrefix:  "sk-abc",
			Action:            "provider.probe_apply",
			TargetType:        "channel",
			TargetID:          "ch-1",
			Outcome:           "failure",
			ErrorCode:         "probe_apply_failed",
			HTTPMethod:        "POST",
			RoutePattern:      "/api/provider-probe/report/apply",
			RequestID:         "req-1",
			ClientIP:          "127.0.0.1",
			UserAgent:         "test-agent",
			ChangeSummaryJSON: `{"applied_count":1,"skipped_count":1}`,
		},
		{
			ID:                "row-c",
			OccurredAt:        base.Add(16 * time.Hour), // 2026-12-11T00:00:00Z
			CreatedAt:         base,
			Source:            "cli",
			ActorUsername:     "alice",
			Action:            "db.cleanup.requests",
			TargetType:        "cleanup",
			TargetID:          "requests",
			Outcome:           "success",
			ChangeSummaryJSON: `{}`,
		},
		{
			ID:                "row-d",
			OccurredAt:        base.Add(-20 * time.Hour), // 2026-12-09T12:00:00Z
			CreatedAt:         base,
			Source:            "mcp",
			ActorUserID:       9,
			ActorUsername:     "carol",
			ActorRole:         "viewer",
			ActorTokenID:      4,
			ActorTokenPrefix:  "sk-def",
			Action:            "trace.reanalyze",
			TargetType:        "trace",
			TargetID:          "tr-1",
			Outcome:           "denied",
			ErrorCode:         "forbidden",
			HTTPMethod:        "POST",
			RoutePattern:      "/mcp",
			ChangeSummaryJSON: `{}`,
		},
	}
	for _, row := range rows {
		if err := st.InsertOperationAudit(context.Background(), row); err != nil {
			t.Fatalf("InsertOperationAudit(%s) error = %v", row.ID, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	return configPath
}

func runOperationAuditsQueryJSON(t *testing.T, configPath string, extra ...string) (int, operationAuditQueryEnvelope, string, string) {
	t.Helper()
	args := append([]string{"-c", configPath, "--format", "json", "audit", "operation-audits"}, extra...)
	code, stdout, stderr := captureRunOutput(t, args)
	var envelope operationAuditQueryEnvelope
	if strings.TrimSpace(stdout) != "" {
		if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
			t.Fatalf("decode audit operation-audits envelope: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
		}
	}
	return code, envelope, stdout, stderr
}

func operationAuditResultIDs(t *testing.T, envelope operationAuditQueryEnvelope) []string {
	t.Helper()
	ids := make([]string, 0, len(envelope.Result.Items))
	for _, item := range envelope.Result.Items {
		id, _ := item["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func TestAuditOperationAuditsQueryFiltersAndFields(t *testing.T) {
	dir := t.TempDir()
	configPath := operationAuditSeedRows(t, dir)

	code, env, stdout, stderr := runOperationAuditsQueryJSON(t, configPath)
	if code != 0 {
		t.Fatalf("audit operation-audits exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !env.OK || env.Command != "audit.operation_audits" {
		t.Fatalf("envelope = %+v, want ok command audit.operation_audits", env)
	}
	if env.Result.Total != 4 || len(env.Result.Items) != 4 || env.Result.Limit != 50 || env.Result.HasMore {
		t.Fatalf("page = total=%d items=%d limit=%d has_more=%v, want 4/4/50/false", env.Result.Total, len(env.Result.Items), env.Result.Limit, env.Result.HasMore)
	}
	if env.Result.NextCursor != "" {
		t.Fatalf("next_cursor = %q, want empty on the last page", env.Result.NextCursor)
	}
	if env.Result.RefreshedAt == "" {
		t.Fatal("refreshed_at empty, want the response timestamp")
	}
	wantOrder := []string{"row-c", "row-b", "row-a", "row-d"}
	if got := operationAuditResultIDs(t, env); strings.Join(got, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("order = %v, want %v", got, wantOrder)
	}

	// The failure row mirrors the fields of the Monitor API item, change_summary
	// decoded as an object and no raw request body.
	rowB := env.Result.Items[1]
	if rowB["source"] != "monitor" || rowB["actor_username"] != "bob" || rowB["actor_user_id"] != float64(7) ||
		rowB["actor_role"] != "admin" || rowB["actor_token_id"] != float64(3) || rowB["actor_token_prefix"] != "sk-abc" ||
		rowB["action"] != "provider.probe_apply" || rowB["target_type"] != "channel" || rowB["target_id"] != "ch-1" ||
		rowB["outcome"] != "failure" || rowB["error_code"] != "probe_apply_failed" ||
		rowB["http_method"] != "POST" || rowB["route_pattern"] != "/api/provider-probe/report/apply" ||
		rowB["request_id"] != "req-1" || rowB["client_ip"] != "127.0.0.1" || rowB["user_agent"] != "test-agent" {
		t.Fatalf("row-b fields = %#v, want the safe API item fields", rowB)
	}
	summary, ok := rowB["change_summary"].(map[string]any)
	if !ok || summary["applied_count"] != float64(1) || summary["skipped_count"] != float64(1) {
		t.Fatalf("row-b change_summary = %#v, want object {applied_count:1, skipped_count:1}", rowB["change_summary"])
	}
	if _, ok := env.Result.Items[2]["change_summary"].(map[string]any); !ok {
		t.Fatalf("row-a change_summary = %#v, want an object", env.Result.Items[2]["change_summary"])
	}

	filterCases := []struct {
		name string
		args []string
		want []string
	}{
		{"actor-username", []string{"--actor", "alice"}, []string{"row-c", "row-a"}},
		{"actor-numeric-id", []string{"--actor", "7"}, []string{"row-b"}},
		{"action", []string{"--action", "bundle.export"}, []string{"row-a"}},
		{"action-case-insensitive", []string{"--action", "BUNDLE.EXPORT"}, []string{"row-a"}},
		{"target-type-and-id", []string{"--target-type", "channel", "--target-id", "ch-1"}, []string{"row-b"}},
		{"outcome", []string{"--outcome", "denied"}, []string{"row-d"}},
		{"source", []string{"--source", "mcp"}, []string{"row-d"}},
		{"source-case-insensitive", []string{"--source", "CLI"}, []string{"row-c", "row-a"}},
		{"q-matches-action", []string{"--q", "reanalyze"}, []string{"row-d"}},
		{"q-matches-target-id", []string{"--q", "ch-1"}, []string{"row-b"}},
		{"since-and-until-date-form", []string{"--since", "2026-12-10", "--until", "2026-12-10"}, []string{"row-b", "row-a"}},
		{"until-date-includes-whole-utc-day", []string{"--until", "2026-12-10"}, []string{"row-b", "row-a", "row-d"}},
		{"since-rfc3339", []string{"--since", "2026-12-10T22:00:00Z"}, []string{"row-c", "row-b"}},
		{"until-rfc3339-inclusive", []string{"--until", "2026-12-10T08:00:00Z"}, []string{"row-a", "row-d"}},
		{"limit-capped-at-200", []string{"--limit", "500"}, []string{"row-c", "row-b", "row-a", "row-d"}},
		{"no-match", []string{"--action", "no.such.action"}, nil},
	}
	for _, tc := range filterCases {
		t.Run(tc.name, func(t *testing.T) {
			code, env, stdout, stderr := runOperationAuditsQueryJSON(t, configPath, tc.args...)
			if code != 0 {
				t.Fatalf("exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
			}
			got := operationAuditResultIDs(t, env)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("ids = %v, want %v", got, tc.want)
			}
			if env.Result.Total != len(tc.want) {
				t.Fatalf("total = %d, want %d", env.Result.Total, len(tc.want))
			}
			if tc.name == "limit-capped-at-200" && env.Result.Limit != 200 {
				t.Fatalf("limit = %d, want 200 cap", env.Result.Limit)
			}
		})
	}
}

func TestAuditOperationAuditsQueryPaginationCursor(t *testing.T) {
	dir := t.TempDir()
	configPath := operationAuditSeedRows(t, dir)

	code, first, stdout, stderr := runOperationAuditsQueryJSON(t, configPath, "--limit", "2")
	if code != 0 {
		t.Fatalf("first page exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	firstIDs := operationAuditResultIDs(t, first)
	if strings.Join(firstIDs, ",") != "row-c,row-b" {
		t.Fatalf("first page ids = %v, want [row-c row-b]", firstIDs)
	}
	if !first.Result.HasMore || first.Result.NextCursor == "" || first.Result.Total != 4 || first.Result.Limit != 2 {
		t.Fatalf("first page = total=%d limit=%d has_more=%v next_cursor=%q, want 4/2/true/non-empty",
			first.Result.Total, first.Result.Limit, first.Result.HasMore, first.Result.NextCursor)
	}

	code, second, stdout, stderr := runOperationAuditsQueryJSON(t, configPath, "--limit", "2", "--cursor", first.Result.NextCursor)
	if code != 0 {
		t.Fatalf("second page exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	secondIDs := operationAuditResultIDs(t, second)
	if strings.Join(secondIDs, ",") != "row-a,row-d" {
		t.Fatalf("second page ids = %v, want [row-a row-d]", secondIDs)
	}
	if second.Result.HasMore || second.Result.NextCursor != "" || second.Result.Total != 4 {
		t.Fatalf("second page = total=%d has_more=%v next_cursor=%q, want 4/false/empty",
			second.Result.Total, second.Result.HasMore, second.Result.NextCursor)
	}
	seen := map[string]bool{}
	for _, id := range append(firstIDs, secondIDs...) {
		if seen[id] {
			t.Fatalf("cursor pagination returned duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestAuditOperationAuditsQueryInvalidParamsAreUsageErrors(t *testing.T) {
	dir := t.TempDir()
	configPath := operationAuditSeedRows(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	before := len(listAllOperationAuditsForTest(t, dir, dbPath))

	cases := []struct {
		name      string
		args      []string
		wantField string
	}{
		{"since", []string{"--since", "yesterday"}, "since"},
		{"until", []string{"--until", "2026-13-01"}, "until"},
		{"since-after-until", []string{"--since", "2026-12-11", "--until", "2026-12-10"}, "since"},
		{"outcome", []string{"--outcome", "maybe"}, "outcome"},
		{"source", []string{"--source", "web"}, "source"},
		{"limit-zero", []string{"--limit", "0"}, "limit"},
		{"limit-negative", []string{"--limit", "-2"}, "limit"},
		{"cursor", []string{"--cursor", "not-a-cursor!"}, "cursor"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"-c", configPath, "--format", "json", "audit", "operation-audits"}, tc.args...)
			code, stdout, stderr := captureRunOutput(t, args)
			if code != ExitCodeUsage {
				t.Fatalf("exit = %d, want %d (stdout=%s stderr=%s)", code, ExitCodeUsage, stdout, stderr)
			}
			var envelope operationAuditQueryEnvelope
			payload := strings.TrimSpace(stderr)
			if payload == "" {
				payload = strings.TrimSpace(stdout)
			}
			if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
				t.Fatalf("decode usage error envelope: %v; payload=%s", err, payload)
			}
			if envelope.OK || envelope.Error == nil {
				t.Fatalf("envelope = %+v, want ok=false with error", envelope)
			}
			if envelope.Error.Code != "USAGE_ERROR" || envelope.Error.Category != ErrorCategoryUsage {
				t.Fatalf("error = %+v, want USAGE_ERROR/usage", envelope.Error)
			}
			if envelope.Error.Field != tc.wantField {
				t.Fatalf("error.field = %q, want %q (message=%q)", envelope.Error.Field, tc.wantField, envelope.Error.Message)
			}
			if envelope.Error.Message == "" {
				t.Fatal("usage error message is empty")
			}
			if tc.wantField == "cursor" && strings.Contains(envelope.Error.Message, "not-a-cursor") {
				t.Fatalf("cursor usage error echoed the raw cursor: %q", envelope.Error.Message)
			}
		})
	}
	if got := len(listAllOperationAuditsForTest(t, dir, dbPath)); got != before {
		t.Fatalf("invalid queries changed audit row count from %d to %d", before, got)
	}
}

func TestAuditOperationAuditsQueryTextAndEmptyResult(t *testing.T) {
	dir := t.TempDir()
	configPath := operationAuditSeedRows(t, dir)

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "text", "audit", "operation-audits", "--source", "cli"})
	if code != 0 {
		t.Fatalf("text query exit = %d, stderr=%s", code, stderr)
	}
	for _, want := range []string{
		"operation_audits: 2 (total=2 limit=50 has_more=false)",
		"action=bundle.export",
		"action=db.cleanup.requests",
		"actor=alice",
		"target=bundle:/tmp/a.tar.gz",
		`change_summary: {"cassettes":2,"tables":1}`,
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("text output missing %q:\n%s", want, stdout)
		}
	}

	code, stdout, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "text", "audit", "operation-audits", "--action", "no.such.action"})
	if code != 0 {
		t.Fatalf("empty text query exit = %d, stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "operation_audits: 0 (total=0 limit=50 has_more=false)") || !strings.Contains(stdout, "no matching operation audit rows") {
		t.Fatalf("empty text output = %q, want the zero header and empty notice", stdout)
	}
}

func TestAuditOperationAuditsQuerySeesCLIAndMonitorRows(t *testing.T) {
	t.Setenv("USER", "cli-tester")
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	target := filepath.Join(dir, "bundle.tar.gz")
	if warn := auditCLISuccess(context.Background(), st, opaudit.ActionBundleExport, "bundle", target, "", map[string]any{
		"tables":    2,
		"cassettes": 3,
	}); warn != "" {
		t.Fatalf("auditCLISuccess() warning = %q, want success", warn)
	}
	longTarget := strings.Repeat("p", 400)
	if warn := auditCLISuccess(context.Background(), st, opaudit.ActionBundleImport, "bundle", longTarget, "", map[string]any{
		"tables":    1,
		"cassettes": 1,
	}); warn != "" {
		t.Fatalf("auditCLISuccess(long target) warning = %q, want success", warn)
	}
	monitorAt := time.Now().UTC().Add(-time.Hour)
	if err := st.InsertOperationAudit(context.Background(), store.OperationAuditRecord{
		ID:                "monitor-row",
		OccurredAt:        monitorAt,
		CreatedAt:         monitorAt,
		Source:            "monitor",
		ActorUserID:       5,
		ActorUsername:     "ops",
		ActorRole:         "admin",
		Action:            "channel.create",
		TargetType:        "channel",
		TargetID:          "ch-new",
		Outcome:           "success",
		ChangeSummaryJSON: `{"created":true}`,
	}); err != nil {
		t.Fatalf("InsertOperationAudit(monitor) error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}

	// The CLI query is offline and read-only: it returns both monitor and CLI
	// rows by default and does not append a row of its own.
	code, all, stdout, stderr := runOperationAuditsQueryJSON(t, configPath)
	if code != 0 {
		t.Fatalf("query all exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if all.Result.Total != 3 || len(all.Result.Items) != 3 {
		t.Fatalf("all total=%d items=%d, want 3/3", all.Result.Total, len(all.Result.Items))
	}

	code, cliRows, stdout, stderr := runOperationAuditsQueryJSON(t, configPath, "--source", "cli", "--action", "bundle.export")
	if code != 0 {
		t.Fatalf("cli row query exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if len(cliRows.Result.Items) != 1 {
		t.Fatalf("bundle.export items = %#v, want one", cliRows.Result.Items)
	}
	item := cliRows.Result.Items[0]
	if item["source"] != "cli" || item["actor_username"] != "cli-tester" || item["actor_user_id"] != float64(0) ||
		item["actor_role"] != "" || item["target_type"] != "bundle" || item["target_id"] != target ||
		item["outcome"] != "success" || item["error_code"] != "" {
		t.Fatalf("cli row = %#v, want source=cli actor=cli-tester target=bundle:%s", item, target)
	}
	summary, ok := item["change_summary"].(map[string]any)
	if !ok || summary["tables"] != float64(2) || summary["cassettes"] != float64(3) {
		t.Fatalf("cli row change_summary = %#v, want {tables:2, cassettes:3}", item["change_summary"])
	}

	// A long target id is bounded before it reaches the audit table.
	code, importRows, stdout, stderr := runOperationAuditsQueryJSON(t, configPath, "--action", "bundle.import")
	if code != 0 {
		t.Fatalf("import row query exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if len(importRows.Result.Items) != 1 {
		t.Fatalf("bundle.import items = %#v, want one", importRows.Result.Items)
	}
	storedTarget, _ := importRows.Result.Items[0]["target_id"].(string)
	if got := len([]rune(storedTarget)); got != cliAuditTargetIDLimit {
		t.Fatalf("stored long target_id length = %d, want %d", got, cliAuditTargetIDLimit)
	}

	// A repeat read still reports the same three rows: querying is not audited.
	code, again, stdout, stderr := runOperationAuditsQueryJSON(t, configPath, "--actor", "cli-tester")
	if code != 0 {
		t.Fatalf("actor query exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	if again.Result.Total != 2 {
		t.Fatalf("cli actor total = %d, want 2", again.Result.Total)
	}
	if got := len(listAllOperationAuditsForTest(t, dir, dbPath)); got != 3 {
		t.Fatalf("audit rows after queries = %d, want 3 (query must be read-only)", got)
	}
}

type failingAuditWriter struct{}

func (failingAuditWriter) InsertOperationAudit(context.Context, store.OperationAuditRecord) error {
	return errors.New("audit storage unavailable")
}

func TestAuditCLIRecordHelpersWarnWithoutInvertingOutcome(t *testing.T) {
	if warn := auditCLISuccess(context.Background(), failingAuditWriter{}, opaudit.ActionBundleExport, "bundle", "/tmp/x.tar.gz", "", map[string]any{"tables": 1}); warn == "" || !strings.Contains(warn, opaudit.ActionBundleExport) {
		t.Fatalf("auditCLISuccess() warning = %q, want a warning naming the action", warn)
	}
	if warn := auditCLIFailure(context.Background(), failingAuditWriter{}, opaudit.ActionBundleImport, "bundle", "/tmp/x.tar.gz", "", "import_failed", nil); warn == "" || !strings.Contains(warn, opaudit.ActionBundleImport) {
		t.Fatalf("auditCLIFailure() warning = %q, want a warning naming the action", warn)
	}
	if warn := auditCLISuccess(context.Background(), nil, opaudit.ActionBundleExport, "bundle", "/tmp/x.tar.gz", "", nil); warn != "" {
		t.Fatalf("auditCLISuccess(nil writer) warning = %q, want none", warn)
	}
	if got := boundCLIAuditTargetID("  " + strings.Repeat("x", 400) + "  "); len([]rune(got)) != cliAuditTargetIDLimit {
		t.Fatalf("boundCLIAuditTargetID length = %d, want %d", len([]rune(got)), cliAuditTargetIDLimit)
	}
}

func listAllOperationAuditsForTest(t *testing.T, dir, dbPath string) []store.OperationAuditRecord {
	t.Helper()
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	defer st.Close()
	page, err := st.ListOperationAudits(context.Background(), store.OperationAuditFilter{Limit: 200})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	return page.Items
}
