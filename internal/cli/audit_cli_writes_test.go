package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/transfer"
)

func initAuditCLITestStore(t *testing.T, dir string) string {
	t.Helper()
	configPath := writeDBCleanupCLIConfig(t, dir)
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	return configPath
}

func operationAuditRowsBlob(rows []store.OperationAuditRecord) string {
	var b strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&b, "%+v\n", row)
	}
	return b.String()
}

func operationAuditRowsByAction(rows []store.OperationAuditRecord, action, outcome string) []store.OperationAuditRecord {
	var out []store.OperationAuditRecord
	for _, row := range rows {
		if row.Action == action && (outcome == "" || row.Outcome == outcome) {
			out = append(out, row)
		}
	}
	return out
}

// decodeTrailingJSONEnvelope reads the JSON envelope at the end of a command's
// stdout when the transfer logger wrote INFO lines before it.
func decodeTrailingJSONEnvelope(t *testing.T, out []byte, target any) {
	t.Helper()
	index := bytes.LastIndex(out, []byte("\n{"))
	if index < 0 {
		if bytes.HasPrefix(bytes.TrimSpace(out), []byte("{")) {
			index = -1
		} else {
			t.Fatalf("output has no JSON envelope: %s", string(out))
		}
	}
	payload := out[index+1:]
	if err := json.Unmarshal(payload, target); err != nil {
		t.Fatalf("decode trailing JSON envelope: %v; payload=%s", err, string(payload))
	}
}

func decodeOperationAuditSummary(t *testing.T, row store.OperationAuditRecord) map[string]any {
	t.Helper()
	var summary map[string]any
	if err := json.Unmarshal([]byte(row.ChangeSummaryJSON), &summary); err != nil {
		t.Fatalf("decode audit change summary %q: %v", row.ChangeSummaryJSON, err)
	}
	return summary
}

func requireCLIUsageErr(t *testing.T, err error, wantField string) {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want an exit-3 usage error")
	}
	var exit ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("error = %v (%T), want ExitError", err, err)
	}
	if exit.code != ExitCodeUsage || exit.category != ErrorCategoryUsage {
		t.Fatalf("exit = %+v, want exit %d category %s", exit, ExitCodeUsage, ErrorCategoryUsage)
	}
	if wantField != "" && exit.field != wantField {
		t.Fatalf("exit.field = %q, want %q (message=%q)", exit.field, wantField, exit.message)
	}
}

func TestDBCleanupOperationAuditsDryRunApplyAndAuditRow(t *testing.T) {
	t.Setenv("USER", "cli-tester")
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	old1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	old2 := time.Date(2026, 12, 9, 23, 59, 59, 0, time.UTC)
	boundary := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	fresh := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	for i, at := range []time.Time{old1, old2, boundary, fresh} {
		if err := st.InsertOperationAudit(context.Background(), store.OperationAuditRecord{
			ID:                fmt.Sprintf("seed-audit-%d", i),
			OccurredAt:        at,
			CreatedAt:         at,
			Source:            "cli",
			ActorUsername:     "alice",
			Action:            "bundle.export",
			TargetType:        "bundle",
			TargetID:          fmt.Sprintf("/tmp/bundle-%d.tar.gz", i),
			Outcome:           "success",
			ChangeSummaryJSON: `{"cassettes":0,"tables":1}`,
		}); err != nil {
			t.Fatalf("InsertOperationAudit(seed %d) error = %v", i, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}

	// Dry run: counts rows strictly before the UTC date cutoff and writes nothing.
	var dryOut bytes.Buffer
	code, wrote, err := runDBCleanupOperationAuditsWithOptions(dbCleanupOperationAuditsOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &dryOut,
		before:     "2026-12-10",
	})
	if err != nil || code != 0 || !wrote {
		t.Fatalf("dry run code=%d wrote=%v err=%v output=%s", code, wrote, err, dryOut.String())
	}
	dry := dbCleanupEnvelopeResult(t, dryOut.Bytes())
	if dry["dry_run"] != true || dry["applied"] != false || dry["cutoff"] != "2026-12-10T00:00:00Z" || dry["count"].(float64) != 2 {
		t.Fatalf("dry run result = %#v, want dry_run=true applied=false cutoff=2026-12-10T00:00:00Z count=2", dry)
	}
	if _, ok := dry["deleted_count"]; ok {
		t.Fatalf("dry run reported deleted_count: %#v", dry)
	}
	if rows := listAllOperationAuditsForTest(t, dir, dbPath); len(rows) != 4 {
		t.Fatalf("audit rows after dry run = %d, want 4", len(rows))
	}

	// Text output for the same dry run.
	var dryText bytes.Buffer
	if code, wrote, err := runDBCleanupOperationAuditsWithOptions(dbCleanupOperationAuditsOptions{
		configPath: configPath,
		format:     "text",
		stdout:     &dryText,
		before:     "2026-12-10",
	}); err != nil || code != 0 || !wrote {
		t.Fatalf("dry run text code=%d wrote=%v err=%v output=%s", code, wrote, err, dryText.String())
	}
	for _, want := range []string{"cutoff: 2026-12-10T00:00:00Z", "dry run: true", "count: 2", "no changes applied; rerun with --apply"} {
		if !strings.Contains(dryText.String(), want) {
			t.Fatalf("dry run text missing %q:\n%s", want, dryText.String())
		}
	}
	if rows := listAllOperationAuditsForTest(t, dir, dbPath); len(rows) != 4 {
		t.Fatalf("audit rows after text dry run = %d, want 4", len(rows))
	}

	// Apply through the full command tree so the subcommand wiring and flags are exercised.
	code, stdout, stderr := captureRunOutput(t, []string{
		"-c", configPath, "--format", "json", "db", "cleanup", "operation-audits",
		"--before", "2026-12-10", "--apply",
	})
	if code != 0 {
		t.Fatalf("cli apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	applied := dbCleanupEnvelopeResult(t, []byte(stdout))
	if applied["dry_run"] != false || applied["applied"] != true || applied["cutoff"] != "2026-12-10T00:00:00Z" ||
		applied["count"].(float64) != 2 || applied["deleted_count"].(float64) != 2 {
		t.Fatalf("applied result = %#v, want applied counts 2", applied)
	}

	rows := listAllOperationAuditsForTest(t, dir, dbPath)
	if len(rows) != 3 {
		t.Fatalf("audit rows after apply = %d, want the boundary + fresh row + one cleanup row: %v", len(rows), operationAuditRowsBlob(rows))
	}
	cleanupRows := operationAuditRowsByAction(rows, opaudit.ActionDBCleanupOperationAudits, "")
	if len(cleanupRows) != 1 {
		t.Fatalf("cleanup audit rows = %d, want 1; rows=%s", len(cleanupRows), operationAuditRowsBlob(rows))
	}
	cleanup := cleanupRows[0]
	if cleanup.Source != "cli" || cleanup.ActorUsername != "cli-tester" || cleanup.TargetType != "operation_audit" ||
		cleanup.TargetID != "2026-12-10T00:00:00Z" || cleanup.Outcome != "success" || cleanup.ErrorCode != "" {
		t.Fatalf("cleanup audit row = %+v, want source=cli actor=cli-tester target=operation_audit:2026-12-10T00:00:00Z success", cleanup)
	}
	summary := decodeOperationAuditSummary(t, cleanup)
	if !reflect.DeepEqual(summary, map[string]any{"before": "2026-12-10T00:00:00Z", "deleted_count": float64(2)}) {
		t.Fatalf("cleanup summary = %#v, want {before:2026-12-10T00:00:00Z, deleted_count:2}", summary)
	}
	for _, row := range rows {
		if row.Action != opaudit.ActionDBCleanupOperationAudits && row.OccurredAt.Before(boundary) {
			t.Fatalf("pre-cutoff row survived: %+v", row)
		}
	}
	if cleanup.OccurredAt.IsZero() || cleanup.OccurredAt.Before(boundary) {
		t.Fatalf("cleanup row occurred_at = %s, want a current timestamp", cleanup.OccurredAt)
	}
}

func TestDBCleanupOperationAuditsDaysAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cutoff, err := operationAuditCleanupCutoff(dbCleanupOperationAuditsOptions{days: 5}, now)
	if err != nil {
		t.Fatalf("operationAuditCleanupCutoff(days=5) error = %v", err)
	}
	if want := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC); !cutoff.Equal(want) {
		t.Fatalf("cutoff = %s, want %s", cutoff, want)
	}
	cutoff, err = operationAuditCleanupCutoff(dbCleanupOperationAuditsOptions{before: "2026-12-10", days: 2}, now)
	if err != nil {
		t.Fatalf("operationAuditCleanupCutoff(before wins) error = %v", err)
	}
	if want := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC); !cutoff.Equal(want) {
		t.Fatalf("cutoff with --before = %s, want %s", cutoff, want)
	}
	cutoff, err = operationAuditCleanupCutoff(dbCleanupOperationAuditsOptions{before: "2026-12-10T08:00:00+08:00"}, now)
	if err != nil {
		t.Fatalf("operationAuditCleanupCutoff(offset before) error = %v", err)
	}
	if want := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC); !cutoff.Equal(want) {
		t.Fatalf("offset cutoff = %s, want UTC %s", cutoff, want)
	}

	validationCases := []struct {
		name      string
		opts      dbCleanupOperationAuditsOptions
		wantField string
	}{
		{"apply-and-dry-run", dbCleanupOperationAuditsOptions{apply: true, dryRun: true, before: "2026-12-10"}, "dry-run"},
		{"days-negative", dbCleanupOperationAuditsOptions{days: -1}, "days"},
		{"needs-before-or-days", dbCleanupOperationAuditsOptions{}, "before"},
		{"invalid-before", dbCleanupOperationAuditsOptions{before: "nope"}, "before"},
	}
	for _, tc := range validationCases {
		t.Run(tc.name, func(t *testing.T) {
			code, wrote, err := runDBCleanupOperationAuditsWithOptions(tc.opts)
			if code != 0 || wrote {
				t.Fatalf("runDBCleanupOperationAuditsWithOptions(%+v) = code=%d wrote=%v, want no result", tc.opts, code, wrote)
			}
			requireCLIUsageErr(t, err, tc.wantField)
		})
	}
	code, stdout, stderr := captureRunOutput(t, []string{"--format", "json", "db", "cleanup", "operation-audits"})
	if code != ExitCodeUsage {
		t.Fatalf("db cleanup operation-audits without a cutoff exit = %d, want %d (stdout=%s stderr=%s)", code, ExitCodeUsage, stdout, stderr)
	}
	if envelope := decodeCLIEnvelope(t, stderr); envelope.Error == nil || envelope.Error.Code != "USAGE_ERROR" {
		t.Fatalf("envelope = %+v, want USAGE_ERROR", envelope)
	}

	// --days end-to-end: the audit summary records the computed cutoff and the
	// deleted count, and the cutoff's same-named row is strictly before it.
	t.Setenv("USER", "cli-tester")
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	oldAt := time.Now().UTC().Add(-10 * 24 * time.Hour)
	newAt := time.Now().UTC().Add(-time.Hour)
	for i, at := range []time.Time{oldAt, newAt} {
		if err := st.InsertOperationAudit(context.Background(), store.OperationAuditRecord{
			ID:                fmt.Sprintf("days-seed-%d", i),
			OccurredAt:        at,
			CreatedAt:         at,
			Source:            "cli",
			Action:            "bundle.export",
			Outcome:           "success",
			ChangeSummaryJSON: `{}`,
		}); err != nil {
			t.Fatalf("InsertOperationAudit(days %d) error = %v", i, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	var daysOut bytes.Buffer
	code, wrote, err := runDBCleanupOperationAuditsWithOptions(dbCleanupOperationAuditsOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &daysOut,
		days:       5,
		apply:      true,
	})
	if err != nil || code != 0 || !wrote {
		t.Fatalf("days apply code=%d wrote=%v err=%v output=%s", code, wrote, err, daysOut.String())
	}
	report := dbCleanupEnvelopeResult(t, daysOut.Bytes())
	if report["deleted_count"].(float64) != 1 {
		t.Fatalf("days result = %#v, want one deleted row", report)
	}
	rows := operationAuditRowsByAction(listAllOperationAuditsForTest(t, dir, dbPath), opaudit.ActionDBCleanupOperationAudits, "success")
	if len(rows) != 1 {
		t.Fatalf("days cleanup audit rows = %d, want 1", len(rows))
	}
	summary := decodeOperationAuditSummary(t, rows[0])
	if summary["before"] != report["cutoff"] || summary["deleted_count"] != float64(1) {
		t.Fatalf("days cleanup summary = %#v, want before=%v deleted_count=1", summary, report["cutoff"])
	}
}

func TestDBCleanupRequestsApplyRecordsAuditRow(t *testing.T) {
	t.Setenv("USER", "cli-tester")
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	writeDBCleanupCLILog(t, st, dir, "requests-audit-404.http", "sess-audit", http.StatusNotFound, base)
	writeDBCleanupCLILog(t, st, dir, "requests-audit-200.http", "sess-audit", http.StatusOK, base.Add(time.Minute))
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	filter := store.RequestCleanupFilter{StatusCodes: []int{http.StatusNotFound}}

	// Dry run writes no audit row.
	var dryOut bytes.Buffer
	if code, _ := runDBCleanupRequestsWithOptions(dbCleanupRequestsOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &dryOut,
	}, filter); code != 0 {
		t.Fatalf("dry run code = %d, output=%s", code, dryOut.String())
	}
	if rows := listAllOperationAuditsForTest(t, dir, dbPath); len(rows) != 0 {
		t.Fatalf("dry run wrote %d audit rows, want 0", len(rows))
	}

	// Applied run records ActionDBCleanupRequests with the applied report counts.
	var applyOut bytes.Buffer
	if code, _ := runDBCleanupRequestsWithOptions(dbCleanupRequestsOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &applyOut,
		apply:      true,
	}, filter); code != 0 {
		t.Fatalf("apply code = %d, output=%s", code, applyOut.String())
	}
	report := dbCleanupEnvelopeResult(t, applyOut.Bytes())
	rows := listAllOperationAuditsForTest(t, dir, dbPath)
	if len(rows) != 1 {
		t.Fatalf("audit rows after apply = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Action != opaudit.ActionDBCleanupRequests || row.TargetType != "cleanup" || row.TargetID != "requests" ||
		row.Source != "cli" || row.ActorUsername != "cli-tester" || row.Outcome != "success" || row.ErrorCode != "" {
		t.Fatalf("requests cleanup audit row = %+v, want cleanup/requests success", row)
	}
	summary := decodeOperationAuditSummary(t, row)
	wantSummary := map[string]any{
		"matched_requests":           report["matched_requests"],
		"total_log_rows":             report["total_log_rows"],
		"cassette_count":             report["cassette_count"],
		"deleted_logs":               report["deleted_logs"],
		"deleted_cassettes":          report["deleted_cassettes"],
		"deleted_upstream_exchanges": report["deleted_upstream_exchanges"],
		"rebuilt_sessions":           report["rebuilt_sessions"],
		"freed_bytes":                report["freed_cassette_bytes"],
	}
	if !reflect.DeepEqual(summary, wantSummary) {
		t.Fatalf("requests cleanup summary = %#v, want %#v", summary, wantSummary)
	}
	if summary["matched_requests"] != float64(1) || summary["total_log_rows"] != float64(1) ||
		summary["cassette_count"] != float64(1) || summary["deleted_logs"] != float64(1) ||
		summary["deleted_cassettes"] != float64(1) {
		t.Fatalf("requests cleanup counts = %#v, want matched/total/cassette/deleted = 1", summary)
	}
}

func TestDBCleanupRetentionApplyRecordsAuditRow(t *testing.T) {
	t.Setenv("USER", "cli-tester")
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	writeDBCleanupCLILog(t, st, dir, "retention-audit-old.http", "sess-retention-audit", 200, base.Add(-48*time.Hour))
	writeDBCleanupCLILog(t, st, dir, "retention-audit-new.http", "sess-retention-audit", 200, base.Add(-time.Hour))
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	before := base.Add(-24 * time.Hour).Format(time.RFC3339)

	var dryOut bytes.Buffer
	code, wrote, err := runDBCleanupRetentionWithOptions(dbCleanupRetentionOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &dryOut,
		before:     before,
	})
	if err != nil || code != 0 || !wrote {
		t.Fatalf("dry run code=%d wrote=%v err=%v output=%s", code, wrote, err, dryOut.String())
	}
	if rows := listAllOperationAuditsForTest(t, dir, dbPath); len(rows) != 0 {
		t.Fatalf("retention dry run wrote %d audit rows, want 0", len(rows))
	}

	var applyOut bytes.Buffer
	code, wrote, err = runDBCleanupRetentionWithOptions(dbCleanupRetentionOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &applyOut,
		before:     before,
		apply:      true,
	})
	if err != nil || code != 0 || !wrote {
		t.Fatalf("apply code=%d wrote=%v err=%v output=%s", code, wrote, err, applyOut.String())
	}
	report := dbCleanupEnvelopeResult(t, applyOut.Bytes())
	rows := listAllOperationAuditsForTest(t, dir, dbPath)
	if len(rows) != 1 {
		t.Fatalf("audit rows after retention apply = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Action != opaudit.ActionDBCleanupRetention || row.TargetType != "cleanup" || row.TargetID != "retention" ||
		row.Source != "cli" || row.ActorUsername != "cli-tester" || row.Outcome != "success" || row.ErrorCode != "" {
		t.Fatalf("retention audit row = %+v, want cleanup/retention success", row)
	}
	summary := decodeOperationAuditSummary(t, row)
	wantSummary := map[string]any{
		"traces":            report["traces"],
		"cassettes":         report["cassettes"],
		"bytes":             report["bytes"],
		"deleted_logs":      report["deleted_logs"],
		"deleted_cassettes": report["deleted_cassettes"],
		"freed_bytes":       report["freed_cassette_bytes"],
	}
	if !reflect.DeepEqual(summary, wantSummary) {
		t.Fatalf("retention summary = %#v, want %#v", summary, wantSummary)
	}
	if summary["traces"] != float64(1) || summary["cassettes"] != float64(1) ||
		summary["deleted_logs"] != float64(1) || summary["deleted_cassettes"] != float64(1) ||
		summary["bytes"].(float64) == 0 || summary["freed_bytes"].(float64) == 0 {
		t.Fatalf("retention counts = %#v, want one trace/cassette deleted with byte counts", summary)
	}
}

func TestExportAndImportRecordOperationAuditRows(t *testing.T) {
	t.Setenv("USER", "cli-tester")
	srcDir := t.TempDir()
	srcConfig := initAuditCLITestStore(t, srcDir)
	bundleDir := filepath.Join(srcDir, "bundles")
	password := "bundle-secret-123"

	var exportOut bytes.Buffer
	code := runExportWithOptions(exportOptions{
		configPath: srcConfig,
		format:     "json",
		stdout:     &exportOut,
		out:        bundleDir,
		all:        true,
		password:   password,
	}, "test-version")
	if code != 0 {
		t.Fatalf("export code = %d, output=%s", code, exportOut.String())
	}
	var exportEnv struct {
		OK     bool `json:"ok"`
		Result struct {
			Bundle    string `json:"Bundle"`
			Tables    []any  `json:"Tables"`
			Cassettes struct {
				Count int64 `json:"count"`
			} `json:"Cassettes"`
		} `json:"result"`
	}
	decodeTrailingJSONEnvelope(t, exportOut.Bytes(), &exportEnv)
	if !exportEnv.OK || exportEnv.Result.Bundle == "" {
		t.Fatalf("export envelope = %+v", exportEnv)
	}
	if _, err := os.Stat(exportEnv.Result.Bundle); err != nil {
		t.Fatalf("exported bundle missing: %v", err)
	}
	exportRows := listAllOperationAuditsForTest(t, srcDir, filepath.Join(srcDir, "trace_index.sqlite3"))
	if len(exportRows) != 1 {
		t.Fatalf("export audit rows = %d, want 1", len(exportRows))
	}
	exportRow := exportRows[0]
	if exportRow.Action != opaudit.ActionBundleExport || exportRow.TargetType != "bundle" ||
		exportRow.TargetID != filepath.Base(exportEnv.Result.Bundle) || exportRow.Source != "cli" ||
		exportRow.ActorUsername != "cli-tester" || exportRow.Outcome != "success" || exportRow.ErrorCode != "" {
		t.Fatalf("export audit row = %+v, want bundle.export success on %s", exportRow, filepath.Base(exportEnv.Result.Bundle))
	}
	exportSummary := decodeOperationAuditSummary(t, exportRow)
	if exportSummary["tables"] != float64(len(exportEnv.Result.Tables)) || exportSummary["cassettes"] != float64(exportEnv.Result.Cassettes.Count) {
		t.Fatalf("export summary = %#v, want tables=%d cassettes=%d", exportSummary, len(exportEnv.Result.Tables), exportEnv.Result.Cassettes.Count)
	}
	if blob := operationAuditRowsBlob(exportRows); strings.Contains(blob, password) {
		t.Fatalf("export audit rows leaked the bundle password: %s", blob)
	}

	targetDir := t.TempDir()
	targetConfig := initAuditCLITestStore(t, targetDir)
	targetDB := filepath.Join(targetDir, "trace_index.sqlite3")

	// Import dry run must not write an audit row.
	var dryOut bytes.Buffer
	if code := runImportWithOptions(importOptions{
		configPath: targetConfig,
		format:     "json",
		stdout:     &dryOut,
		password:   password,
	}, exportEnv.Result.Bundle); code != 0 {
		t.Fatalf("import dry run code = %d, output=%s", code, dryOut.String())
	}
	if rows := listAllOperationAuditsForTest(t, targetDir, targetDB); len(rows) != 0 {
		t.Fatalf("import dry run wrote %d audit rows, want 0", len(rows))
	}

	var applyOut bytes.Buffer
	if code := runImportWithOptions(importOptions{
		configPath: targetConfig,
		format:     "json",
		stdout:     &applyOut,
		password:   password,
		apply:      true,
	}, exportEnv.Result.Bundle); code != 0 {
		t.Fatalf("import apply code = %d, output=%s", code, applyOut.String())
	}
	var importEnv struct {
		OK     bool                  `json:"ok"`
		Result transfer.ImportResult `json:"result"`
	}
	decodeTrailingJSONEnvelope(t, applyOut.Bytes(), &importEnv)
	importRows := listAllOperationAuditsForTest(t, targetDir, targetDB)
	if len(importRows) != 1 {
		t.Fatalf("import audit rows = %d, want 1; rows=%s", len(importRows), operationAuditRowsBlob(importRows))
	}
	importRow := importRows[0]
	if importRow.Action != opaudit.ActionBundleImport || importRow.TargetType != "bundle" ||
		importRow.TargetID != filepath.Base(exportEnv.Result.Bundle) || importRow.Source != "cli" ||
		importRow.Outcome != "success" || importRow.ErrorCode != "" {
		t.Fatalf("import audit row = %+v, want bundle.import success", importRow)
	}
	importSummary := decodeOperationAuditSummary(t, importRow)
	if importSummary["tables"] != float64(len(importEnv.Result.Tables)) ||
		importSummary["cassettes"] != float64(importEnv.Result.Cassettes.Processed) {
		t.Fatalf("import summary = %#v, want tables=%d cassettes=%d", importSummary, len(importEnv.Result.Tables), importEnv.Result.Cassettes.Processed)
	}
	if blob := operationAuditRowsBlob(importRows); strings.Contains(blob, password) {
		t.Fatalf("import audit rows leaked the bundle password: %s", blob)
	}

	// A failing import dry run writes no row; the same failure with --apply writes
	// a closed failure row.
	missingBundle := filepath.Join(targetDir, "missing-bundle.tar.gz")
	var missingDryOut bytes.Buffer
	if code := runImportWithOptions(importOptions{
		configPath: targetConfig,
		format:     "json",
		stdout:     &missingDryOut,
		password:   password,
	}, missingBundle); code == 0 {
		t.Fatal("importing a missing bundle exited 0")
	}
	if rows := listAllOperationAuditsForTest(t, targetDir, targetDB); len(rows) != 1 {
		t.Fatalf("failed import dry run changed audit rows to %d, want 1", len(rows))
	}
	var missingApplyOut bytes.Buffer
	if code := runImportWithOptions(importOptions{
		configPath: targetConfig,
		format:     "json",
		stdout:     &missingApplyOut,
		password:   password,
		apply:      true,
	}, missingBundle); code == 0 {
		t.Fatal("applying a missing bundle exited 0")
	}
	rowsAfterFailure := listAllOperationAuditsForTest(t, targetDir, targetDB)
	if len(rowsAfterFailure) != 2 {
		t.Fatalf("audit rows after failed apply = %d, want 2", len(rowsAfterFailure))
	}
	failures := operationAuditRowsByAction(rowsAfterFailure, opaudit.ActionBundleImport, "failure")
	if len(failures) != 1 {
		t.Fatalf("import failure audit rows = %d, want 1; rows=%s", len(failures), operationAuditRowsBlob(rowsAfterFailure))
	}
	failure := failures[0]
	if failure.TargetType != "bundle" || failure.TargetID != filepath.Base(missingBundle) || failure.ErrorCode != "import_failed" || failure.Source != "cli" {
		t.Fatalf("import failure row = %+v, want bundle basename with error_code import_failed", failure)
	}
	if failure.ChangeSummaryJSON != "{}" {
		t.Fatalf("import failure summary = %q, want empty object", failure.ChangeSummaryJSON)
	}
}

func TestExportFailureRecordsFailureAuditRowWithoutPassword(t *testing.T) {
	t.Setenv("USER", "cli-tester")
	dir := t.TempDir()
	configPath := initAuditCLITestStore(t, dir)
	secret := "export-failure-password-xyz"
	code, stdout, stderr := captureRunOutput(t, []string{
		"-c", configPath, "--format", "json", "export",
		"--out", filepath.Join(dir, "out"), "--all", "--allow-plaintext", "--password", secret,
	})
	if code == 0 {
		t.Fatalf("conflicting export flags exited 0, stdout=%s stderr=%s", stdout, stderr)
	}
	rows := listAllOperationAuditsForTest(t, dir, filepath.Join(dir, "trace_index.sqlite3"))
	if len(rows) != 1 {
		t.Fatalf("export failure audit rows = %d, want 1; rows=%s", len(rows), operationAuditRowsBlob(rows))
	}
	row := rows[0]
	if row.Action != opaudit.ActionBundleExport || row.TargetType != "bundle" || row.Outcome != "failure" ||
		row.ErrorCode != "export_failed" || row.Source != "cli" || row.TargetID == "" {
		t.Fatalf("export failure row = %+v, want bundle.export failure with target and error_code export_failed", row)
	}
	if row.ChangeSummaryJSON != "{}" {
		t.Fatalf("export failure summary = %q, want empty object", row.ChangeSummaryJSON)
	}
	if blob := operationAuditRowsBlob(rows); strings.Contains(blob, secret) {
		t.Fatalf("export failure audit row leaked the password: %s", blob)
	}
}

func TestProviderProbeApplyRecordsAuditRows(t *testing.T) {
	t.Setenv("USER", "cli-tester")
	detectedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-test"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"model is required"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer detectedServer.Close()
	skipServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer skipServer.Close()

	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	for _, channel := range []store.ChannelConfigRecord{
		{ID: "probe-detect", Name: "Probe Detect", BaseURL: detectedServer.URL + "/v1", HeadersJSON: "{}", CapabilitiesJSON: "{}", Enabled: true},
		{ID: "probe-skip", Name: "Probe Skip", BaseURL: skipServer.URL + "/v1", HeadersJSON: "{}", CapabilitiesJSON: "{}", Enabled: true},
	} {
		if _, err := st.UpsertChannelConfig(channel); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", channel.ID, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}

	var out bytes.Buffer
	code := runProviderProbeApplyWithOptions(providerProbeOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &out,
		timeout:    2 * time.Second,
		command:    "provider.probe_apply",
	})
	if code != 0 {
		t.Fatalf("probe-apply code = %d, output=%s", code, out.String())
	}
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			Applied []struct {
				ChannelID     string `json:"channel_id"`
				Applied       bool   `json:"applied"`
				SkippedReason string `json:"skipped_reason"`
			} `json:"applied"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("decode probe-apply envelope: %v; output=%s", err, out.String())
	}
	if !envelope.OK || len(envelope.Result.Applied) != 2 {
		t.Fatalf("probe-apply envelope = %+v, want two applied items", envelope)
	}
	appliedCount, skippedCount := 0, 0
	for _, item := range envelope.Result.Applied {
		if item.Applied {
			appliedCount++
		} else {
			skippedCount++
		}
	}
	if appliedCount != 1 || skippedCount != 1 {
		t.Fatalf("probe-apply counts applied=%d skipped=%d, want 1/1 (items=%+v)", appliedCount, skippedCount, envelope.Result.Applied)
	}

	rows := listAllOperationAuditsForTest(t, dir, dbPath)
	if len(rows) != 1 {
		t.Fatalf("probe-apply audit rows = %d, want 1; rows=%s", len(rows), operationAuditRowsBlob(rows))
	}
	row := rows[0]
	if row.Action != opaudit.ActionProviderProbeApply || row.TargetType != "channel" || row.TargetID != "all" ||
		row.Source != "cli" || row.ActorUsername != "cli-tester" || row.Outcome != "success" || row.ErrorCode != "" {
		t.Fatalf("probe-apply audit row = %+v, want provider.probe_apply on channel:all", row)
	}
	summary := decodeOperationAuditSummary(t, row)
	if !reflect.DeepEqual(summary, map[string]any{"applied_count": float64(1), "skipped_count": float64(1)}) {
		t.Fatalf("probe-apply summary = %#v, want {applied_count:1, skipped_count:1}", summary)
	}

	// A service failure with --apply-style mutation records a closed failure row.
	failDir := t.TempDir()
	failConfig := writeDBCleanupCLIConfig(t, failDir)
	failDBPath := filepath.Join(failDir, "trace_index.sqlite3")
	failStore, err := store.NewWithDatabase(failDir, "sqlite", failDBPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase(fail) error = %v", err)
	}
	if _, err := failStore.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "probe-invalid",
		Name:             "Probe Invalid",
		BaseURL:          detectedServer.URL + "/v1",
		HeadersJSON:      "{}",
		CapabilitiesJSON: "{not-json",
		Enabled:          true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(probe-invalid) error = %v", err)
	}
	if err := failStore.Close(); err != nil {
		t.Fatalf("failStore.Close() error = %v", err)
	}
	var failOut bytes.Buffer
	failCode := runProviderProbeApplyWithOptions(providerProbeOptions{
		configPath: failConfig,
		format:     "json",
		stdout:     &failOut,
		id:         "probe-invalid",
		timeout:    2 * time.Second,
		command:    "provider.probe_apply",
	})
	if failCode == 0 {
		t.Fatalf("probe-apply with invalid channel capabilities exited 0, output=%s", failOut.String())
	}
	failRows := listAllOperationAuditsForTest(t, failDir, failDBPath)
	if len(failRows) != 1 {
		t.Fatalf("probe-apply failure audit rows = %d, want 1; rows=%s", len(failRows), operationAuditRowsBlob(failRows))
	}
	failure := failRows[0]
	if failure.Action != opaudit.ActionProviderProbeApply || failure.TargetType != "channel" || failure.TargetID != "probe-invalid" ||
		failure.Outcome != "failure" || failure.ErrorCode != "probe_apply_failed" || failure.Source != "cli" {
		t.Fatalf("probe-apply failure row = %+v, want channel:probe-invalid failure probe_apply_failed", failure)
	}
}

func TestAuditCLICommandRegistrationAndHelp(t *testing.T) {
	cmd := newRootCommand()
	for _, want := range []string{"audit operation-audits", "db cleanup operation-audits", "db cleanup requests", "db cleanup retention"} {
		found, _, err := cmd.Find(strings.Fields(want))
		if err != nil || found.CommandPath() != rootName+" "+want {
			t.Fatalf("root command missing %q: found=%v err=%v", want, found, err)
		}
	}
	code, stdout, stderr := captureRunOutput(t, []string{"audit", "operation-audits", "--help"})
	if code != 0 {
		t.Fatalf("audit operation-audits --help exit = %d, stderr=%s", code, stderr)
	}
	for _, want := range []string{"--since", "--until", "--actor", "--action", "--target-type", "--target-id", "--outcome", "--source", "--q", "--limit", "--cursor"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("audit operation-audits --help missing %s:\n%s", want, stdout)
		}
	}
	code, stdout, stderr = captureRunOutput(t, []string{"db", "cleanup", "operation-audits", "--help"})
	if code != 0 {
		t.Fatalf("db cleanup operation-audits --help exit = %d, stderr=%s", code, stderr)
	}
	for _, want := range []string{"--before", "--days", "--apply", "--dry-run"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("db cleanup operation-audits --help missing %s:\n%s", want, stdout)
		}
	}
}
