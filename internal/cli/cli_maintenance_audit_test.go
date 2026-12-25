package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"github.com/kingfs/Trajecta/pkg/secretmask"
)

// writeMaintenanceSQLiteConfig writes a config whose application database is a
// local SQLite file, so the maintenance commands (and their audit rows) can be
// exercised without a Postgres instance.
func writeMaintenanceSQLiteConfig(t *testing.T, dir, dbPath string) string {
	t.Helper()
	configPath := filepath.Join(dir, "config.yaml")
	body := fmt.Sprintf("server:\n  port: \"8080\"\nmonitor:\n  port: \"\"\ndatabase:\n  driver: sqlite\n  dsn: %q\n  auto_migrate: false\ntrace:\n  output_dir: %q\n", dbPath, dir)
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(config) error = %v", err)
	}
	return configPath
}

func listMaintenanceAudits(t *testing.T, outputDir, dbPath string) []store.OperationAuditRecord {
	t.Helper()
	st, err := store.NewWithDatabase(outputDir, "sqlite", dbPath, 4, 4)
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

// expectAuditSummary compares the stored summary with a Go map through the same
// JSON encoding the audit row uses (keys sorted, integers without decimals).
func expectAuditSummary(t *testing.T, record store.OperationAuditRecord, want map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal expected summary: %v", err)
	}
	if record.ChangeSummaryJSON != string(encoded) {
		t.Fatalf("%s summary = %s, want %s", record.Action, record.ChangeSummaryJSON, string(encoded))
	}
}

func maintenanceAuditBlob(records []store.OperationAuditRecord) string {
	var builder strings.Builder
	for _, record := range records {
		builder.WriteString(record.Action)
		builder.WriteString("|")
		builder.WriteString(record.TargetType)
		builder.WriteString("|")
		builder.WriteString(record.TargetID)
		builder.WriteString("|")
		builder.WriteString(record.TargetLabel)
		builder.WriteString("|")
		builder.WriteString(record.ChangeSummaryJSON)
		builder.WriteString("|")
		builder.WriteString(record.ErrorCode)
		builder.WriteString("\n")
	}
	return builder.String()
}

func assertCLIMaintenanceAuditRow(t *testing.T, record store.OperationAuditRecord) {
	t.Helper()
	if record.Source != opaudit.SourceCLI {
		t.Errorf("%s source = %q, want cli", record.Action, record.Source)
	}
	if strings.TrimSpace(record.ActorUsername) == "" {
		t.Errorf("%s actor_username empty, want the CLI OS user", record.Action)
	}
	if record.ActorUserID != 0 || record.ActorTokenID != 0 || record.ActorTokenPrefix != "" {
		t.Errorf("%s unexpectedly carries application actor/token ids: %+v", record.Action, record)
	}
	if record.HTTPMethod != "" || record.RoutePattern != "" || record.RequestID != "" {
		t.Errorf("%s unexpectedly carries HTTP request facts: %+v", record.Action, record)
	}
}

func TestDBMigrateAndOptimizeIndexesWriteOperationAudit(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	configPath := writeMaintenanceSQLiteConfig(t, dir, dbPath)

	code, _, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "db", "migrate", "up"})
	if code != 0 {
		t.Fatalf("db migrate up exit = %d (stderr=%q)", code, stderr)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("db migrate up did not create the database: %v", err)
	}

	// status, dry-run and a no-op optimize-indexes must not add audit rows.
	for _, args := range [][]string{
		{"-c", configPath, "--format", "json", "db", "migrate", "status"},
		{"-c", configPath, "--format", "json", "db", "migrate", "up", "--dry-run"},
		{"-c", configPath, "--format", "json", "db", "migrate", "optimize-indexes"},
	} {
		if code, _, stderr := captureRunOutput(t, args); code != 0 {
			t.Fatalf("%v exit = %d (stderr=%q)", args, code, stderr)
		}
	}

	records := listMaintenanceAudits(t, dir, dbPath)
	if len(records) != 1 {
		t.Fatalf("audit rows = %d, want 1: %s", len(records), maintenanceAuditBlob(records))
	}
	record := records[0]
	assertCLIMaintenanceAuditRow(t, record)
	if record.Action != opaudit.ActionDBMigrateUp || record.Outcome != opaudit.OutcomeSuccess || record.ErrorCode != "" {
		t.Fatalf("audit row = %+v, want db.migrate.up success", record)
	}
	if record.TargetType != "database" || record.TargetID != "migrations" || record.TargetLabel != "sqlite" {
		t.Fatalf("audit target = %s/%s/%s, want database/migrations/sqlite", record.TargetType, record.TargetID, record.TargetLabel)
	}
	expectAuditSummary(t, record, map[string]any{"migrated": true})
}

func TestDBSecretRotateWritesOperationAuditWithoutKeyMaterial(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	configPath := writeMaintenanceSQLiteConfig(t, dir, dbPath)

	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}

	// Without --yes the command refuses before touching the key: no audit row.
	if code, _, _ := captureRunOutput(t, []string{"-c", configPath, "db", "secret", "rotate"}); code != ExitCodeUsage {
		t.Fatalf("db secret rotate without --yes exit = %d, want %d", code, ExitCodeUsage)
	}
	if records := listMaintenanceAudits(t, dir, dbPath); len(records) != 0 {
		t.Fatalf("refused rotation wrote audit rows: %s", maintenanceAuditBlob(records))
	}

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "db", "secret", "rotate", "--yes"})
	if code != 0 {
		t.Fatalf("db secret rotate --yes exit = %d (stderr=%q)", code, stderr)
	}
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			OldFingerprint string `json:"old_fingerprint"`
			NewFingerprint string `json:"new_fingerprint"`
			BackupPath     string `json:"backup_path"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("decode rotate envelope: %v, output=%q", err, stdout)
	}

	records := listMaintenanceAudits(t, dir, dbPath)
	if len(records) != 1 {
		t.Fatalf("audit rows = %d, want 1: %s", len(records), maintenanceAuditBlob(records))
	}
	record := records[0]
	assertCLIMaintenanceAuditRow(t, record)
	if record.Action != opaudit.ActionSettingsSecretRotate || record.Outcome != opaudit.OutcomeSuccess || record.ErrorCode != "" {
		t.Fatalf("audit row = %+v, want settings.secret.rotate success", record)
	}
	if record.TargetType != "settings" || record.TargetID != "secret" {
		t.Fatalf("audit target = %s/%s, want settings/secret", record.TargetType, record.TargetID)
	}
	expectAuditSummary(t, record, map[string]any{"rotated": true})

	blob := maintenanceAuditBlob(records)
	for _, forbidden := range []string{envelope.Result.OldFingerprint, envelope.Result.NewFingerprint, envelope.Result.BackupPath} {
		if forbidden != "" && strings.Contains(blob, forbidden) {
			t.Fatalf("audit rows leaked rotation material %q: %s", forbidden, blob)
		}
	}
	if strings.Contains(blob, "trace_index.keys") || strings.Contains(blob, "fingerprint") {
		t.Fatalf("audit rows leaked key path/fingerprint fields: %s", blob)
	}
}

func TestDBSecretMappingMutationsWriteOperationAudit(t *testing.T) {
	pairs := []secretmask.Mapping{
		secretMappingCLITestPair("cli-audit-one-", "A", "a"),
		secretMappingCLITestPair("cli-audit-two-", "B", "b"),
		secretMappingCLITestPair("cli-audit-three-", "C", "c"),
		secretMappingCLITestPair("cli-audit-four-", "D", "d"),
		secretMappingCLITestPair("cli-audit-five-", "E", "e"),
		secretMappingCLITestPair("cli-audit-keep-", "F", "f"),
	}
	base := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	audits := []dbSecretMappingAuditSeed{
		{rule: "env.secret_assignment", original: pairs[0].Real, standIn: pairs[0].Fake, detectedAt: base},
		{rule: "env.secret_assignment", original: pairs[1].Real, standIn: pairs[1].Fake, detectedAt: base.Add(time.Hour)},
	}
	fixture := newDBSecretMappingFixture(t, pairs, audits, true)

	// Dry runs and no-op applies must not create audit rows.
	for _, args := range [][]string{
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "delete", "--seq", "3"},
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "prune", "--rule", "env.secret_assignment"},
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "compact"},
	} {
		if code, _, stderr := captureRunOutput(t, args); code != 0 {
			t.Fatalf("%v exit = %d (stderr=%q)", args, code, stderr)
		}
	}
	if records := listMaintenanceAudits(t, fixture.dir, fixture.dbPath); len(records) != 0 {
		t.Fatalf("dry runs wrote audit rows: %s", maintenanceAuditBlob(records))
	}

	for _, args := range [][]string{
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "delete", "--seq", "3", "--apply"},
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "delete", "--contains", "cli-audit-four-", "--apply"},
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "delete", "--real", pairs[4].Real, "--apply"},
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "prune", "--rule", "env.secret_assignment", "--apply"},
		{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "compact", "--apply"},
	} {
		if code, _, stderr := captureRunOutput(t, args); code != 0 {
			t.Fatalf("%v exit = %d (stderr=%q)", args, code, stderr)
		}
	}
	// An apply that matched nothing is not a mutation and must not be audited.
	if code, _, stderr := captureRunOutput(t, []string{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "delete", "--seq", "999", "--apply"}); code != 0 {
		t.Fatalf("no-op delete exit = %d (stderr=%q)", code, stderr)
	}

	records := listMaintenanceAudits(t, fixture.dir, fixture.dbPath)
	if len(records) != 5 {
		t.Fatalf("audit rows = %d, want 5: %s", len(records), maintenanceAuditBlob(records))
	}
	byTarget := map[string]store.OperationAuditRecord{}
	for _, record := range records {
		assertCLIMaintenanceAuditRow(t, record)
		if record.Outcome != opaudit.OutcomeSuccess || record.ErrorCode != "" {
			t.Fatalf("audit row = %+v, want success", record)
		}
		if record.TargetType != "secret_mapping" {
			t.Fatalf("audit target type = %q, want secret_mapping", record.TargetType)
		}
		byTarget[record.Action+"|"+record.TargetID] = record
	}

	seqRecord, ok := byTarget[opaudit.ActionSecretMappingDelete+"|3"]
	if !ok {
		t.Fatalf("delete by seq row missing: %s", maintenanceAuditBlob(records))
	}
	expectAuditSummary(t, seqRecord, map[string]any{"deleted": true})

	containsRecord, ok := byTarget[opaudit.ActionSecretMappingDelete+"|contains"]
	if !ok {
		t.Fatalf("delete by contains row missing: %s", maintenanceAuditBlob(records))
	}
	expectAuditSummary(t, containsRecord, map[string]any{"count": 1})

	realRecord, ok := byTarget[opaudit.ActionSecretMappingDelete+"|real"]
	if !ok {
		t.Fatalf("delete by real row missing: %s", maintenanceAuditBlob(records))
	}
	expectAuditSummary(t, realRecord, map[string]any{"deleted": true})

	pruneRecord, ok := byTarget[opaudit.ActionSecretMappingPrune+"|env.secret_assignment"]
	if !ok {
		t.Fatalf("prune row missing: %s", maintenanceAuditBlob(records))
	}
	expectAuditSummary(t, pruneRecord, map[string]any{"count": 2, "rule": "env.secret_assignment"})

	compactRecord, ok := byTarget[opaudit.ActionSecretMappingCompact+"|compact"]
	if !ok {
		t.Fatalf("compact row missing: %s", maintenanceAuditBlob(records))
	}
	if compactRecord.TargetLabel != "secret_mask_mappings.db" {
		t.Fatalf("compact target_label = %q, want the store basename", compactRecord.TargetLabel)
	}
	var compactSummary map[string]any
	if err := json.Unmarshal([]byte(compactRecord.ChangeSummaryJSON), &compactSummary); err != nil {
		t.Fatalf("decode compact summary: %v", err)
	}
	if compactSummary["count"] != float64(1) {
		t.Fatalf("compact summary = %+v, want count 1", compactSummary)
	}
	if _, ok := compactSummary["freed_bytes"]; !ok {
		t.Fatalf("compact summary = %+v, want freed_bytes", compactSummary)
	}

	blob := maintenanceAuditBlob(records)
	for _, pair := range pairs {
		if strings.Contains(blob, pair.Real) || strings.Contains(blob, pair.Fake) {
			t.Fatalf("audit rows leaked mapping values: %s", blob)
		}
	}
	if strings.Contains(blob, "cli-audit-") {
		t.Fatalf("audit rows leaked a mapping value fragment: %s", blob)
	}
}

func TestDBSecretMappingCompactFailureRecordsOperationAudit(t *testing.T) {
	fixture := newDBSecretMappingFixture(t, []secretmask.Mapping{secretMappingCLITestPair("cli-audit-locked-", "A", "a")}, nil, true)

	// Hold the mapping file the way a running serve does so compact fails.
	st, err := store.NewWithDatabase(fixture.dir, "sqlite", fixture.dbPath, 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	held, err := st.OpenSecretMappingStore(fixture.mappingPath)
	if err != nil {
		_ = st.Close()
		t.Fatalf("OpenSecretMappingStore() error = %v", err)
	}

	code, _, _ := captureRunOutput(t, []string{"-c", fixture.configPath, "--format", "json", "db", "secret-mapping", "compact", "--apply"})
	if code == 0 {
		_ = held.Close()
		_ = st.Close()
		t.Fatal("compact --apply while locked exited 0, want failure")
	}
	_ = held.Close()
	_ = st.Close()

	records := listMaintenanceAudits(t, fixture.dir, fixture.dbPath)
	if len(records) != 1 {
		t.Fatalf("audit rows = %d, want 1: %s", len(records), maintenanceAuditBlob(records))
	}
	record := records[0]
	assertCLIMaintenanceAuditRow(t, record)
	if record.Action != opaudit.ActionSecretMappingCompact || record.Outcome != opaudit.OutcomeFailure || record.ErrorCode != "secret_mapping_compact_failed" {
		t.Fatalf("audit row = %+v, want secret_mapping.compact failure", record)
	}
	if record.TargetType != "secret_mapping" || record.TargetID != "compact" || record.TargetLabel != "secret_mask_mappings.db" {
		t.Fatalf("audit target = %s/%s/%s, want secret_mapping/compact/store basename", record.TargetType, record.TargetID, record.TargetLabel)
	}
}

// newAnalyzeAuditFixture builds one indexed trace (session sess-audit-cli) with
// a real cassette so the analyze write commands can run end to end.
func newAnalyzeAuditFixture(t *testing.T) (dir, configPath, traceID, sessionID string) {
	t.Helper()
	dir = t.TempDir()
	dbPath := filepath.Join(dir, "trajecta.sqlite3")
	configPath = writeMaintenanceSQLiteConfig(t, dir, dbPath)

	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: example.com\r\nSession_id: sess-audit-cli\r\n\r\n"
	reqBody := `{"model":"gpt-5.1","input":"hello with AKIAIOSFODNN7EXAMPLE"}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"resp_audit","object":"response","status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello from cli"}]}],"usage":{"input_tokens":2,"output_tokens":2,"total_tokens":4}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "req-analyze-audit",
			Time:          time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model:         "gpt-5.1",
			Provider:      "openai_compatible",
			Operation:     "responses",
			Endpoint:      "/v1/responses",
			URL:           "/v1/responses",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    20,
			TTFTMs:        5,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, "trace-analyze-audit.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile(trace) error = %v", err)
	}
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	sessionID = "sess-audit-cli"
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{SessionID: sessionID, SessionSource: "test"}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	traceID = mustTraceIDFromStore(t, st, logPath)
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	return dir, configPath, traceID, sessionID
}

func TestAnalyzeWriteCommandsRecordOperationAudit(t *testing.T) {
	dir, configPath, traceID, sessionID := newAnalyzeAuditFixture(t)
	dbPath := filepath.Join(dir, "trajecta.sqlite3")
	runJSON := func(args ...string) int {
		t.Helper()
		code, _, stderr := captureRunOutput(t, append([]string{"-c", configPath, "--format", "json"}, args...))
		if code != 0 {
			t.Fatalf("%v exit = %d (stderr=%q)", args, code, stderr)
		}
		return code
	}

	runJSON("analyze", "reparse", "--trace-id", traceID)
	runJSON("analyze", "scan", "--trace-id", traceID)
	runJSON("analyze", "repair-usage", "--trace-id", traceID)
	runJSON("analyze", "reanalyze", "--trace-id", traceID)
	runJSON("analyze", "reanalyze", "--session-id", sessionID)
	runJSON("analyze", "session", "--session-id", sessionID)
	runJSON("analyze", "batch", "--trace-id", traceID, "--reparse", "--scan")
	runJSON("analyze", "refresh", "--trace-id", traceID)
	// Dry-runs must not record success rows.
	runJSON("analyze", "backfill-exchanges", "--dry-run")
	runJSON("analyze", "regroup-findings")
	runJSON("analyze", "backfill-exchanges")
	runJSON("analyze", "regroup-findings", "--apply")

	// One failure path: an unknown trace must record a closed failure code and
	// must not record a success row for the same target.
	const missingTraceID = "trace-does-not-exist"
	if code, _, _ := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "reparse", "--trace-id", missingTraceID}); code == 0 {
		t.Fatal("analyze reparse for an unknown trace exited 0, want failure")
	}

	records := listMaintenanceAudits(t, dir, dbPath)
	if len(records) != 11 {
		t.Fatalf("audit rows = %d, want 11: %s", len(records), maintenanceAuditBlob(records))
	}
	blob := maintenanceAuditBlob(records)
	if strings.Contains(blob, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(blob, "hello with") || strings.Contains(blob, "hello from cli") {
		t.Fatalf("audit rows leaked request/response content: %s", blob)
	}

	var (
		reparseSuccess   *store.OperationAuditRecord
		reparseFailure   *store.OperationAuditRecord
		sessionAnalysis  []store.OperationAuditRecord
		sessionReanalyze []store.OperationAuditRecord
	)
	byAction := map[string][]store.OperationAuditRecord{}
	for i := range records {
		record := records[i]
		assertCLIMaintenanceAuditRow(t, record)
		byAction[record.Action] = append(byAction[record.Action], record)
		switch record.Action {
		case opaudit.ActionTraceReparse:
			if record.TargetID == missingTraceID {
				reparseFailure = &records[i]
			} else {
				reparseSuccess = &records[i]
			}
		case opaudit.ActionSessionReanalyze:
			sessionReanalyze = append(sessionReanalyze, record)
		case opaudit.ActionSessionAnalyze:
			sessionAnalysis = append(sessionAnalysis, record)
		}
	}

	if reparseSuccess == nil || reparseSuccess.Outcome != opaudit.OutcomeSuccess || reparseSuccess.ErrorCode != "" {
		t.Fatalf("reparse success row missing or invalid: %s", blob)
	}
	if reparseSuccess.TargetType != "trace" || reparseSuccess.TargetID != traceID {
		t.Fatalf("reparse target = %s/%s, want trace/%s", reparseSuccess.TargetType, reparseSuccess.TargetID, traceID)
	}
	expectAuditSummary(t, *reparseSuccess, map[string]any{"mode": "sync", "scan": false})

	if reparseFailure == nil || reparseFailure.Outcome != opaudit.OutcomeFailure || reparseFailure.ErrorCode != "reparse_failed" {
		t.Fatalf("reparse failure row missing or invalid: %s", blob)
	}
	if reparseFailure.TargetType != "trace" || reparseFailure.TargetID != missingTraceID {
		t.Fatalf("reparse failure target = %s/%s, want trace/%s", reparseFailure.TargetType, reparseFailure.TargetID, missingTraceID)
	}
	expectAuditSummary(t, *reparseFailure, map[string]any{"mode": "sync", "scan": false})

	superfluous := func(action string) {
		t.Helper()
		rows := byAction[action]
		if len(rows) != 1 || rows[0].Outcome != opaudit.OutcomeSuccess || rows[0].ErrorCode != "" {
			t.Fatalf("%s rows = %+v, want one success row: %s", action, rows, blob)
		}
	}
	superfluous(opaudit.ActionTraceScan)
	expectAuditSummary(t, byAction[opaudit.ActionTraceScan][0], map[string]any{"scan": true})
	if rows := byAction[opaudit.ActionTraceScan]; rows[0].TargetType != "trace" || rows[0].TargetID != traceID {
		t.Fatalf("scan target = %s/%s, want trace/%s", rows[0].TargetType, rows[0].TargetID, traceID)
	}

	superfluous(opaudit.ActionTraceRepairUsage)
	expectAuditSummary(t, byAction[opaudit.ActionTraceRepairUsage][0], map[string]any{"mode": "sync", "rewrite_cassette": false})
	if rows := byAction[opaudit.ActionTraceRepairUsage]; rows[0].TargetType != "trace" || rows[0].TargetID != traceID {
		t.Fatalf("repair-usage target = %s/%s, want trace/%s", rows[0].TargetType, rows[0].TargetID, traceID)
	}

	superfluous(opaudit.ActionTraceReanalyze)
	expectAuditSummary(t, byAction[opaudit.ActionTraceReanalyze][0], map[string]any{"mode": "sync", "reparse": true, "scan": true, "repair_usage": false})
	if rows := byAction[opaudit.ActionTraceReanalyze]; rows[0].TargetType != "trace" || rows[0].TargetID != traceID {
		t.Fatalf("reanalyze target = %s/%s, want trace/%s", rows[0].TargetType, rows[0].TargetID, traceID)
	}

	if len(sessionReanalyze) != 1 || sessionReanalyze[0].Outcome != opaudit.OutcomeSuccess {
		t.Fatalf("session reanalyze rows = %+v, want one success row", sessionReanalyze)
	}
	if sessionReanalyze[0].TargetType != "session" || sessionReanalyze[0].TargetID != sessionID {
		t.Fatalf("session reanalyze target = %s/%s, want session/%s", sessionReanalyze[0].TargetType, sessionReanalyze[0].TargetID, sessionID)
	}
	expectAuditSummary(t, sessionReanalyze[0], map[string]any{"mode": "sync", "reparse": true, "scan": true})

	if len(sessionAnalysis) != 1 || sessionAnalysis[0].Outcome != opaudit.OutcomeSuccess {
		t.Fatalf("analyze session rows = %+v, want one success row", sessionAnalysis)
	}
	if sessionAnalysis[0].TargetType != "session" || sessionAnalysis[0].TargetID != sessionID {
		t.Fatalf("analyze session target = %s/%s, want session/%s", sessionAnalysis[0].TargetType, sessionAnalysis[0].TargetID, sessionID)
	}
	var analysisSummary map[string]any
	if err := json.Unmarshal([]byte(sessionAnalysis[0].ChangeSummaryJSON), &analysisSummary); err != nil {
		t.Fatalf("decode analyze session summary: %v", err)
	}
	if analysisSummary["mode"] != "sync" || analysisSummary["reparse"] != false || analysisSummary["scan"] != false || analysisSummary["count"] != float64(1) {
		t.Fatalf("analyze session summary = %+v, want mode=sync reparse=false scan=false count=1", analysisSummary)
	}

	superfluous(opaudit.ActionAnalysisBatchReanalyze)
	batchRow := byAction[opaudit.ActionAnalysisBatchReanalyze][0]
	if batchRow.TargetType != "analysis" || batchRow.TargetID != "batch" {
		t.Fatalf("batch target = %s/%s, want analysis/batch", batchRow.TargetType, batchRow.TargetID)
	}
	expectAuditSummary(t, batchRow, map[string]any{
		"mode": "sync", "repair_usage": false, "reparse": true, "scan": true,
		"rewrite_cassette": false, "limit": 1000, "count": 1, "queued": 0, "failed": 0,
	})

	superfluous(opaudit.ActionAnalysisRefresh)
	refreshRow := byAction[opaudit.ActionAnalysisRefresh][0]
	if refreshRow.TargetType != "analysis" || refreshRow.TargetID != "refresh" {
		t.Fatalf("refresh target = %s/%s, want analysis/refresh", refreshRow.TargetType, refreshRow.TargetID)
	}
	expectAuditSummary(t, refreshRow, map[string]any{
		"mode": "sync", "repair_usage": false, "reparse": true, "scan": true,
		"rewrite_cassette": false, "limit": 1000, "count": 1, "queued": 0, "failed": 0,
	})

	superfluous(opaudit.ActionAnalysisBackfillExchanges)
	backfillRow := byAction[opaudit.ActionAnalysisBackfillExchanges][0]
	if backfillRow.TargetType != "analysis" || backfillRow.TargetID != "backfill_exchanges" {
		t.Fatalf("backfill target = %s/%s, want analysis/backfill_exchanges", backfillRow.TargetType, backfillRow.TargetID)
	}
	var backfillSummary map[string]any
	if err := json.Unmarshal([]byte(backfillRow.ChangeSummaryJSON), &backfillSummary); err != nil {
		t.Fatalf("decode backfill summary: %v", err)
	}
	if _, ok := backfillSummary["count"]; !ok {
		t.Fatalf("backfill summary = %+v, want count", backfillSummary)
	}
	if _, ok := backfillSummary["updated"]; !ok {
		t.Fatalf("backfill summary = %+v, want updated", backfillSummary)
	}

	superfluous(opaudit.ActionAnalysisRegroupFindings)
	regroupRow := byAction[opaudit.ActionAnalysisRegroupFindings][0]
	if regroupRow.TargetType != "analysis" || regroupRow.TargetID != "regroup_findings" {
		t.Fatalf("regroup target = %s/%s, want analysis/regroup_findings", regroupRow.TargetType, regroupRow.TargetID)
	}
	var regroupSummary map[string]any
	if err := json.Unmarshal([]byte(regroupRow.ChangeSummaryJSON), &regroupSummary); err != nil {
		t.Fatalf("decode regroup summary: %v", err)
	}
	if regroupSummary["mode"] != "apply" || regroupSummary["failed"] != float64(0) || regroupSummary["skipped"] != float64(0) {
		t.Fatalf("regroup summary = %+v, want mode=apply failed=0 skipped=0", regroupSummary)
	}

	// The expected actions were all seen exactly once (11 rows total, asserted
	// above), and there is no stray action string.
	for action := range byAction {
		switch action {
		case opaudit.ActionTraceReparse, opaudit.ActionTraceScan, opaudit.ActionTraceRepairUsage,
			opaudit.ActionTraceReanalyze, opaudit.ActionSessionReanalyze, opaudit.ActionSessionAnalyze,
			opaudit.ActionAnalysisBatchReanalyze, opaudit.ActionAnalysisRefresh,
			opaudit.ActionAnalysisBackfillExchanges, opaudit.ActionAnalysisRegroupFindings:
		default:
			t.Fatalf("unexpected audit action %q", action)
		}
	}
}
