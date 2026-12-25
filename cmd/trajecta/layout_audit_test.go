package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeLayoutAuditConfig(t *testing.T, root, dbPath string) string {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	body := fmt.Sprintf("trace:\n  output_dir: %q\ndatabase:\n  driver: sqlite\n  dsn: %q\n  auto_migrate: false\n", root, dbPath)
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(config) error = %v", err)
	}
	return configPath
}

// writeLayoutAuditCassette writes a current-magic V3 cassette at rel under root
// and returns its on-disk size.
func writeLayoutAuditCassette(t *testing.T, root, rel, requestID, model string) int64 {
	t.Helper()
	reqHead := []byte("POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n")
	reqBody := []byte("{}")
	resHead := []byte("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n")
	resBody := []byte(`{"id":"resp-layout-audit"}`)
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:  requestID,
			Time:       time.Date(2026, 4, 16, 10, 0, 0, 0, time.UTC),
			Model:      model,
			URL:        "/v1/responses",
			Method:     "POST",
			StatusCode: 200,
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
	content := append([]byte{}, prelude...)
	content = append(content, reqHead...)
	content = append(content, reqBody...)
	content = append(content, resHead...)
	content = append(content, resBody...)
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) error = %v", rel, err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", rel, err)
	}
	return int64(len(content))
}

func listLayoutAudits(t *testing.T, outputDir, dbPath string) []store.OperationAuditRecord {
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

func createLayoutAuditDatabase(t *testing.T, outputDir, dbPath string) {
	t.Helper()
	st, err := store.NewWithDatabase(outputDir, "sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
}

type layoutAuditEnvelope struct {
	OK       bool     `json:"ok"`
	Command  string   `json:"command"`
	Warnings []string `json:"warnings"`
}

func expectLayoutAuditSummary(t *testing.T, record store.OperationAuditRecord, want map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal expected summary: %v", err)
	}
	if record.ChangeSummaryJSON != string(encoded) {
		t.Fatalf("%s summary = %s, want %s", record.Action, record.ChangeSummaryJSON, string(encoded))
	}
}

func TestLayoutApplyAuditsOnlyAppliedRuns(t *testing.T) {
	root := filepath.Join(t.TempDir(), "traces")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(root) error = %v", err)
	}
	dbPath := filepath.Join(t.TempDir(), "app.sqlite3")
	createLayoutAuditDatabase(t, root, dbPath)
	configPath := writeLayoutAuditConfig(t, root, dbPath)

	cassetteSize := writeLayoutAuditCassette(t, root, "gpt-5.4/2026/04/16/a.http", "req-layout-audit", "gpt-5.4")
	planPath := filepath.Join(t.TempDir(), "plan.json")

	// `layout plan` is read-only: no audit row.
	stdout, stderr, err := executeTrajecta(t, "--config", configPath, "--no-env", "--format", "json", "layout", "plan", "--out", planPath)
	if err != nil {
		t.Fatalf("layout plan error = %v, stderr=%s", err, stderr)
	}
	var planEnvelope layoutAuditEnvelope
	if err := json.Unmarshal([]byte(stdout), &planEnvelope); err != nil {
		t.Fatalf("decode layout plan envelope %q: %v", stdout, err)
	}
	if !planEnvelope.OK || planEnvelope.Command != "layout plan" {
		t.Fatalf("layout plan envelope = %+v", planEnvelope)
	}
	if _, err := os.Stat(planPath); err != nil {
		t.Fatalf("layout plan did not write the plan: %v", err)
	}
	if records := listLayoutAudits(t, root, dbPath); len(records) != 0 {
		t.Fatalf("layout plan wrote audit rows: %+v", records)
	}

	// A dry-run apply must not move files or write an audit row.
	stdout, stderr, err = executeTrajecta(t, "--config", configPath, "--no-env", "--format", "json", "layout", "apply", "--plan", planPath, "--no-db")
	if err != nil {
		t.Fatalf("layout apply dry-run error = %v, stderr=%s", err, stderr)
	}
	var dryEnvelope layoutAuditEnvelope
	if err := json.Unmarshal([]byte(stdout), &dryEnvelope); err != nil {
		t.Fatalf("decode layout apply dry-run envelope %q: %v", stdout, err)
	}
	if !dryEnvelope.OK {
		t.Fatalf("layout apply dry-run envelope = %+v", dryEnvelope)
	}
	if _, err := os.Stat(filepath.Join(root, "gpt-5.4/2026/04/16/a.http")); err != nil {
		t.Fatalf("dry-run moved the cassette: %v", err)
	}
	if records := listLayoutAudits(t, root, dbPath); len(records) != 0 {
		t.Fatalf("layout apply dry-run wrote audit rows: %+v", records)
	}

	// An applied run moves the cassette and records one success row.
	stdout, stderr, err = executeTrajecta(t, "--config", configPath, "--no-env", "--format", "json", "layout", "apply", "--plan", planPath, "--apply", "--no-db")
	if err != nil {
		t.Fatalf("layout apply error = %v, stderr=%s", err, stderr)
	}
	var applyEnvelope layoutAuditEnvelope
	if err := json.Unmarshal([]byte(stdout), &applyEnvelope); err != nil {
		t.Fatalf("decode layout apply envelope %q: %v", stdout, err)
	}
	if !applyEnvelope.OK || applyEnvelope.Command != "layout apply" {
		t.Fatalf("layout apply envelope = %+v", applyEnvelope)
	}
	if _, err := os.Stat(filepath.Join(root, "unknown-site/gpt-5.4/2026/04/16/a.http")); err != nil {
		t.Fatalf("layout apply did not move the cassette: %v", err)
	}

	records := listLayoutAudits(t, root, dbPath)
	if len(records) != 1 {
		t.Fatalf("audit rows = %d, want 1: %+v", len(records), records)
	}
	record := records[0]
	if record.Action != opaudit.ActionLayoutApply || record.Outcome != opaudit.OutcomeSuccess || record.ErrorCode != "" {
		t.Fatalf("audit row = %+v, want layout.apply success", record)
	}
	if record.Source != opaudit.SourceCLI || strings.TrimSpace(record.ActorUsername) == "" {
		t.Fatalf("audit source/actor = %q/%q, want cli and the OS user", record.Source, record.ActorUsername)
	}
	if record.TargetType != "layout" || record.TargetID != "cassettes" || record.TargetLabel != "plan.json" {
		t.Fatalf("audit target = %s/%s/%s, want layout/cassettes/plan.json", record.TargetType, record.TargetID, record.TargetLabel)
	}
	expectLayoutAuditSummary(t, record, map[string]any{
		"moves": 1, "applied_count": 1, "skipped_count": 0, "failed": 0, "bytes": cassetteSize, "rows": 0,
	})
}

func TestLayoutSanitizePathsAuditsOnlyAppliedRuns(t *testing.T) {
	root := filepath.Join(t.TempDir(), "traces")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(root) error = %v", err)
	}
	dbPath := filepath.Join(t.TempDir(), "app.sqlite3")
	createLayoutAuditDatabase(t, root, dbPath)
	configPath := writeLayoutAuditConfig(t, root, dbPath)

	cassetteSize := writeLayoutAuditCassette(t, root, "api.example.com:8443/gpt-5.4/2026/04/16/a.http", "req-sanitize-audit", "gpt-5.4")

	// Dry run: no audit row and no move.
	stdout, stderr, err := executeTrajecta(t, "--config", configPath, "--no-env", "--format", "json", "layout", "sanitize-paths", "--no-db")
	if err != nil {
		t.Fatalf("layout sanitize-paths dry-run error = %v, stderr=%s", err, stderr)
	}
	var dryEnvelope layoutAuditEnvelope
	if err := json.Unmarshal([]byte(stdout), &dryEnvelope); err != nil {
		t.Fatalf("decode sanitize dry-run envelope %q: %v", stdout, err)
	}
	if !dryEnvelope.OK {
		t.Fatalf("sanitize dry-run envelope = %+v", dryEnvelope)
	}
	if records := listLayoutAudits(t, root, dbPath); len(records) != 0 {
		t.Fatalf("sanitize dry-run wrote audit rows: %+v", records)
	}

	stdout, stderr, err = executeTrajecta(t, "--config", configPath, "--no-env", "--format", "json", "layout", "sanitize-paths", "--apply", "--no-db")
	if err != nil {
		t.Fatalf("layout sanitize-paths error = %v, stderr=%s", err, stderr)
	}
	var applyEnvelope layoutAuditEnvelope
	if err := json.Unmarshal([]byte(stdout), &applyEnvelope); err != nil {
		t.Fatalf("decode sanitize apply envelope %q: %v", stdout, err)
	}
	if !applyEnvelope.OK || applyEnvelope.Command != "layout sanitize-paths" {
		t.Fatalf("sanitize apply envelope = %+v", applyEnvelope)
	}
	if _, err := os.Stat(filepath.Join(root, "api.example.com_8443/gpt-5.4/2026/04/16/a.http")); err != nil {
		t.Fatalf("sanitize-paths did not move the cassette: %v", err)
	}

	records := listLayoutAudits(t, root, dbPath)
	if len(records) != 1 {
		t.Fatalf("audit rows = %d, want 1: %+v", len(records), records)
	}
	record := records[0]
	if record.Action != opaudit.ActionLayoutSanitizePaths || record.Outcome != opaudit.OutcomeSuccess || record.ErrorCode != "" {
		t.Fatalf("audit row = %+v, want layout.sanitize_paths success", record)
	}
	if record.Source != opaudit.SourceCLI || strings.TrimSpace(record.ActorUsername) == "" {
		t.Fatalf("audit source/actor = %q/%q, want cli and the OS user", record.Source, record.ActorUsername)
	}
	if record.TargetType != "layout" || record.TargetID != "cassettes" || record.TargetLabel != "traces" {
		t.Fatalf("audit target = %s/%s/%s, want layout/cassettes/traces", record.TargetType, record.TargetID, record.TargetLabel)
	}
	expectLayoutAuditSummary(t, record, map[string]any{
		"moves": 1, "applied_count": 1, "skipped_count": 0, "failed": 0, "bytes": cassetteSize, "rows": 0,
	})
}

func TestLayoutAuditWarnsWhenDatabaseUnavailable(t *testing.T) {
	root := filepath.Join(t.TempDir(), "traces")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(root) error = %v", err)
	}
	// No database file is created: the audit append must fail as a warning only.
	dbPath := filepath.Join(t.TempDir(), "missing.sqlite3")
	configPath := writeLayoutAuditConfig(t, root, dbPath)
	writeLayoutAuditCassette(t, root, "api.example.com:8443/gpt-5.4/2026/04/16/a.http", "req-sanitize-warn", "gpt-5.4")

	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previousLogger)

	stdout, stderr, err := executeTrajecta(t, "--config", configPath, "--no-env", "--format", "json", "layout", "sanitize-paths", "--apply", "--no-db")
	if err != nil {
		t.Fatalf("layout sanitize-paths without database error = %v, stderr=%s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "api.example.com_8443/gpt-5.4/2026/04/16/a.http")); err != nil {
		t.Fatalf("sanitize-paths did not move the cassette when audit was unavailable: %v", err)
	}
	var envelope layoutAuditEnvelope
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("decode envelope %q: %v", stdout, err)
	}
	if !envelope.OK {
		t.Fatalf("envelope = %+v, want ok despite unavailable audit database", envelope)
	}
	var foundWarning bool
	for _, warning := range envelope.Warnings {
		if strings.Contains(warning, "operation audit row was not written") {
			foundWarning = true
			break
		}
	}
	if !foundWarning {
		t.Fatalf("warnings = %+v, want the audit warning", envelope.Warnings)
	}
	if !strings.Contains(logs.String(), "Operation audit row was not written") {
		t.Fatalf("stderr log = %q, want the audit warning", logs.String())
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("audit open created a SQLite database at %s: err=%v", dbPath, err)
	}
}
