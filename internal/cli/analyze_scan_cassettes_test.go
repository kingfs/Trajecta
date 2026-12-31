package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type scanCassettesEnvelope struct {
	OK       bool              `json:"ok"`
	Warnings []string          `json:"warnings"`
	Result   map[string]any    `json:"result"`
	Error    *scanCassettesErr `json:"error"`
}

type scanCassettesErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func decodeScanCassettesEnvelope(t *testing.T, stdout string) scanCassettesEnvelope {
	t.Helper()
	var envelope scanCassettesEnvelope
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &envelope); err != nil {
		t.Fatalf("decode scan-cassettes envelope: %v; stdout=%s", err, stdout)
	}
	return envelope
}

func scanResultNumber(t *testing.T, result map[string]any, key string) float64 {
	t.Helper()
	value, ok := result[key]
	if !ok {
		t.Fatalf("result missing %q: %#v", key, result)
	}
	number, ok := value.(float64)
	if !ok {
		t.Fatalf("result[%q] = %#v, want a number", key, value)
	}
	return number
}

func scanResultString(t *testing.T, result map[string]any, key string) string {
	t.Helper()
	value, ok := result[key]
	if !ok {
		t.Fatalf("result missing %q: %#v", key, result)
	}
	text, ok := value.(string)
	if !ok {
		t.Fatalf("result[%q] = %#v, want a string", key, value)
	}
	return text
}

func writeScanCassettesConfig(t *testing.T, dir, queueYAML string) (string, string) {
	t.Helper()
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	configPath := filepath.Join(dir, "config.yaml")
	body := fmt.Sprintf("trace:\n  output_dir: %q\ndatabase:\n  driver: sqlite\n  dsn: %q\n  auto_migrate: true\n", dir, dbPath)
	body += queueYAML
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return configPath, dbPath
}

func scanCassetteHeader(requestID string, at time.Time) recordfile.RecordHeader {
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = requestID
	header.Meta.Time = at.UTC()
	header.Meta.Model = "gpt-test"
	header.Meta.Provider = "openai_compatible"
	header.Meta.Endpoint = "/v1/chat/completions"
	header.Meta.URL = "/v1/chat/completions"
	header.Meta.Method = http.MethodPost
	header.Meta.StatusCode = http.StatusOK
	return header
}

func writeScanCassette(t *testing.T, path, requestID string, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir cassette dir: %v", err)
	}
	header := scanCassetteHeader(requestID, at)
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	body := string(prelude) +
		"POST /v1/chat/completions HTTP/1.1\r\nHost: example.test\r\n\r\n{}\n" +
		"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n{\"id\":\"resp\"}"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write cassette %s: %v", path, err)
	}
	if !at.IsZero() {
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatalf("Chtimes(%s) error = %v", path, err)
		}
	}
}

// indexScanCassette writes a cassette and inserts its logs row without a parse
// job, producing an "indexed but never queued" trace for the scan to find.
func indexScanCassette(t *testing.T, dir, name, requestID string, at time.Time) (string, string) {
	t.Helper()
	path := filepath.Join(dir, name)
	writeScanCassette(t, path, requestID, at)
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	defer st.Close()
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, scanCassetteHeader(requestID, at), store.GroupingInfo{
		SessionID:     "scan-session",
		SessionSource: "test",
	})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID() error = %v", err)
	}
	return path, traceID
}

func seedScanParseJobState(t *testing.T, dir, traceID, state string) {
	t.Helper()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	defer st.Close()
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob(%s) error = %v", traceID, err)
	}
	job, err := st.GetParseJobByTraceID(traceID)
	if err != nil {
		t.Fatalf("GetParseJobByTraceID(%s) error = %v", traceID, err)
	}
	switch state {
	case "queued":
		return
	case "running":
		if _, err := st.StartParseJob(job.ID); err != nil {
			t.Fatalf("StartParseJob() error = %v", err)
		}
	case "parsed":
		started, err := st.StartParseJob(job.ID)
		if err != nil {
			t.Fatalf("StartParseJob() error = %v", err)
		}
		if err := st.MarkParseJobDone(started.ID, started.Attempts); err != nil {
			t.Fatalf("MarkParseJobDone() error = %v", err)
		}
	case "degraded":
		started, err := st.StartParseJob(job.ID)
		if err != nil {
			t.Fatalf("StartParseJob() error = %v", err)
		}
		if err := st.MarkParseJobDegraded(started.ID, started.Attempts, "findings failed"); err != nil {
			t.Fatalf("MarkParseJobDegraded() error = %v", err)
		}
	case "failed":
		if err := st.MarkParseJobFailed(job.ID, "parse failed"); err != nil {
			t.Fatalf("MarkParseJobFailed() error = %v", err)
		}
	default:
		t.Fatalf("unknown parse job state %q", state)
	}
}

func scanQueryInt(t *testing.T, dbPath, query string, args ...any) int {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("query %q error = %v", query, err)
	}
	return count
}

func scanQueryString(t *testing.T, dbPath, query string, args ...any) string {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(query, args...).Scan(&value); err != nil {
		t.Fatalf("query %q error = %v", query, err)
	}
	return value
}

func scanAuditRows(t *testing.T, dir, dbPath string) []store.OperationAuditRecord {
	t.Helper()
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	defer st.Close()
	page, err := st.ListOperationAudits(context.Background(), store.OperationAuditFilter{Limit: 100})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	return page.Items
}

func TestAnalyzeScanCassettesEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes"})
	if code != 0 {
		t.Fatalf("dry run exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope := decodeScanCassettesEnvelope(t, stdout)
	if !envelope.OK {
		t.Fatalf("dry run envelope not ok: %s", stdout)
	}
	if got := scanResultNumber(t, envelope.Result, "scanned"); got != 0 {
		t.Fatalf("scanned = %v, want 0", got)
	}
	if got := scanResultNumber(t, envelope.Result, "candidates"); got != 0 {
		t.Fatalf("candidates = %v, want 0", got)
	}
	if got := scanResultString(t, envelope.Result, "publish_status"); got != "dry_run" {
		t.Fatalf("publish_status = %q, want dry_run", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != 0 {
		t.Fatalf("logs after dry run = %d, want 0", got)
	}
	if got := len(scanAuditRows(t, dir, dbPath)); got != 0 {
		t.Fatalf("audit rows after dry run = %d, want 0", got)
	}

	code, stdout, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope = decodeScanCassettesEnvelope(t, stdout)
	if !envelope.OK {
		t.Fatalf("apply envelope not ok: %s", stdout)
	}
	if got := scanResultString(t, envelope.Result, "publish_status"); got != "deferred" {
		t.Fatalf("publish_status = %q, want deferred", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs`); got != 0 {
		t.Fatalf("parse_jobs after apply = %d, want 0", got)
	}
}

func TestAnalyzeScanCassettesUnindexedDryRunThenApply(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")
	cassettePath := filepath.Join(dir, "new.http")
	writeScanCassette(t, cassettePath, "scan-new", time.Now().UTC())

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes"})
	if code != 0 {
		t.Fatalf("dry run exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	dry := decodeScanCassettesEnvelope(t, stdout)
	if !dry.OK || dry.Result["dry_run"] != true {
		t.Fatalf("dry run envelope = %s", stdout)
	}
	for key, want := range map[string]float64{
		"scanned": 1, "candidates": 1, "selected": 1,
		"unindexed": 1, "planned_index": 1, "planned_enqueue": 1,
		"indexed": 0, "enqueued": 0,
	} {
		if got := scanResultNumber(t, dry.Result, key); got != want {
			t.Fatalf("dry run %s = %v, want %v", key, got, want)
		}
	}
	if got := scanResultString(t, dry.Result, "publish_status"); got != "dry_run" {
		t.Fatalf("dry run publish_status = %q, want dry_run", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != 0 {
		t.Fatalf("logs after dry run = %d, want 0", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs`); got != 0 {
		t.Fatalf("parse_jobs after dry run = %d, want 0", got)
	}
	if got := len(scanAuditRows(t, dir, dbPath)); got != 0 {
		t.Fatalf("audit rows after dry run = %d, want 0", got)
	}

	code, stdout, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	applied := decodeScanCassettesEnvelope(t, stdout)
	if !applied.OK || applied.Result["dry_run"] != false {
		t.Fatalf("apply envelope = %s", stdout)
	}
	for key, want := range map[string]float64{
		"scanned": 1, "candidates": 1, "selected": 1,
		"unindexed": 1, "planned_index": 1, "planned_enqueue": 1,
		"indexed": 1, "enqueued": 1,
	} {
		if got := scanResultNumber(t, applied.Result, key); got != want {
			t.Fatalf("apply %s = %v, want %v", key, got, want)
		}
	}
	if got := scanResultString(t, applied.Result, "publish_status"); got != "deferred" {
		t.Fatalf("apply publish_status = %q, want deferred", got)
	}
	if !strings.Contains(scanResultString(t, applied.Result, "message"), "waiting for serve") {
		t.Fatalf("apply message = %q, want the deferred-to-serve explanation", scanResultString(t, applied.Result, "message"))
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != 1 {
		t.Fatalf("logs after apply = %d, want 1", got)
	}
	traceID := scanQueryString(t, dbPath, `SELECT trace_id FROM logs WHERE path = ?`, cassettePath)
	if traceID == "" {
		t.Fatal("logs row has no trace id")
	}
	if got := scanQueryString(t, dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, traceID); got != "queued" {
		t.Fatalf("parse job status = %q, want queued", got)
	}
	if got := scanQueryString(t, dbPath, `SELECT priority FROM parse_jobs WHERE trace_id = ?`, traceID); got != store.ParsePriorityBackfill {
		t.Fatalf("parse job priority = %q, want backfill", got)
	}
	if _, err := os.Stat(cassettePath); err != nil {
		t.Fatalf("cassette was removed or rewritten: %v", err)
	}
	audits := scanAuditRows(t, dir, dbPath)
	if len(audits) != 1 || audits[0].Action != opaudit.ActionAnalysisScanCassettes || audits[0].Outcome != opaudit.OutcomeSuccess {
		t.Fatalf("audit rows = %+v, want one scan-cassettes success row", audits)
	}

	// Repeating the applied scan is a no-op: the trace is now indexed and its
	// parse job is already queued.
	code, stdout, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("second apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	second := decodeScanCassettesEnvelope(t, stdout)
	for key, want := range map[string]float64{
		"scanned": 1, "candidates": 0, "selected": 0, "indexed": 0, "enqueued": 0, "already_queued": 1,
	} {
		if got := scanResultNumber(t, second.Result, key); got != want {
			t.Fatalf("second apply %s = %v, want %v", key, got, want)
		}
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != 1 {
		t.Fatalf("logs after second apply = %d, want 1", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs`); got != 1 {
		t.Fatalf("parse_jobs after second apply = %d, want 1", got)
	}
}

func TestAnalyzeScanCassettesIndexedMissingParseJob(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")
	_, traceID := indexScanCassette(t, dir, "indexed.http", "scan-indexed", time.Now().UTC())

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope := decodeScanCassettesEnvelope(t, stdout)
	if !envelope.OK {
		t.Fatalf("apply envelope not ok: %s", stdout)
	}
	for key, want := range map[string]float64{
		"scanned": 1, "candidates": 1, "selected": 1,
		"missing_parse_job": 1, "planned_index": 0, "planned_enqueue": 1,
		"indexed": 0, "enqueued": 1,
	} {
		if got := scanResultNumber(t, envelope.Result, key); got != want {
			t.Fatalf("apply %s = %v, want %v", key, got, want)
		}
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != 1 {
		t.Fatalf("logs after apply = %d, want 1 (the existing row must not be duplicated)", got)
	}
	if got := scanQueryString(t, dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, traceID); got != "queued" {
		t.Fatalf("parse job status = %q, want queued", got)
	}
	if got := scanQueryString(t, dbPath, `SELECT priority FROM parse_jobs WHERE trace_id = ?`, traceID); got != store.ParsePriorityBackfill {
		t.Fatalf("parse job priority = %q, want backfill", got)
	}
}

func TestAnalyzeScanCassettesSkipsTerminalAndInFlightJobs(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")
	states := map[string]string{
		"parsed":   "parsed",
		"degraded": "degraded",
		"failed":   "failed",
		"queued":   "queued",
		"running":  "running",
	}
	traceByState := map[string]string{}
	for name, state := range states {
		_, traceID := indexScanCassette(t, dir, name+".http", "scan-"+name, time.Now().UTC())
		seedScanParseJobState(t, dir, traceID, state)
		traceByState[state] = traceID
	}

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope := decodeScanCassettesEnvelope(t, stdout)
	if !envelope.OK {
		t.Fatalf("apply envelope not ok: %s", stdout)
	}
	for key, want := range map[string]float64{
		"scanned": 5, "candidates": 0, "selected": 0, "indexed": 0, "enqueued": 0,
		"parsed": 1, "degraded": 1, "failed": 1, "already_queued": 1, "running": 1,
	} {
		if got := scanResultNumber(t, envelope.Result, key); got != want {
			t.Fatalf("apply %s = %v, want %v", key, got, want)
		}
	}
	for state, wantStatus := range map[string]string{
		"parsed": "parsed", "degraded": "degraded", "failed": "failed",
		"queued": "queued", "running": "running",
	} {
		traceID := traceByState[state]
		if got := scanQueryString(t, dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, traceID); got != wantStatus {
			t.Fatalf("parse job for %s trace status = %q, want %q", state, got, wantStatus)
		}
	}
	// The already-queued trace stays in the fresh lane: a backfill scan must not
	// demote work the proxy just queued.
	if got := scanQueryString(t, dbPath, `SELECT priority FROM parse_jobs WHERE trace_id = ?`, traceByState["queued"]); got != store.ParsePriorityFresh {
		t.Fatalf("queued trace priority = %q, want fresh", got)
	}
}

func TestAnalyzeScanCassettesLimitIsResumableAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")
	for _, name := range []string{"a", "b", "c"} {
		writeScanCassette(t, filepath.Join(dir, name+".http"), "scan-"+name, time.Now().UTC())
	}

	// A dry-run with a limit reports the plan without writing anything.
	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--limit", "1"})
	if code != 0 {
		t.Fatalf("dry run --limit 1 exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	dry := decodeScanCassettesEnvelope(t, stdout)
	for key, want := range map[string]float64{
		"scanned": 3, "candidates": 3, "selected": 1, "planned_index": 1, "planned_enqueue": 1, "indexed": 0, "enqueued": 0,
	} {
		if got := scanResultNumber(t, dry.Result, key); got != want {
			t.Fatalf("dry run %s = %v, want %v", key, got, want)
		}
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != 0 {
		t.Fatalf("logs after dry run = %d, want 0", got)
	}

	for run, want := range []map[string]float64{
		{"candidates": 3, "selected": 1, "indexed": 1, "enqueued": 1, "already_queued": 0},
		{"candidates": 2, "selected": 1, "indexed": 1, "enqueued": 1, "already_queued": 1},
		{"candidates": 1, "selected": 1, "indexed": 1, "enqueued": 1, "already_queued": 2},
	} {
		code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply", "--limit", "1"})
		if code != 0 {
			t.Fatalf("run %d exit = %d, stdout=%s stderr=%s", run+1, code, stdout, stderr)
		}
		envelope := decodeScanCassettesEnvelope(t, stdout)
		for key, expected := range want {
			if got := scanResultNumber(t, envelope.Result, key); got != expected {
				t.Fatalf("run %d %s = %v, want %v", run+1, key, got, expected)
			}
		}
		if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != run+1 {
			t.Fatalf("run %d logs = %d, want %d", run+1, got, run+1)
		}
	}
	// The sorted candidate order makes a bounded run deterministic.
	if got := scanQueryString(t, dbPath, `SELECT path FROM logs ORDER BY path LIMIT 1`); got != filepath.Join(dir, "a.http") {
		t.Fatalf("first indexed path = %q, want a.http", got)
	}

	code, stdout, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("final apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	final := decodeScanCassettesEnvelope(t, stdout)
	for key, want := range map[string]float64{
		"scanned": 3, "candidates": 0, "selected": 0, "indexed": 0, "enqueued": 0, "already_queued": 3,
	} {
		if got := scanResultNumber(t, final.Result, key); got != want {
			t.Fatalf("final apply %s = %v, want %v", key, got, want)
		}
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs`); got != 3 {
		t.Fatalf("parse_jobs after final apply = %d, want 3", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs WHERE status = 'queued' AND priority = 'backfill'`); got != 3 {
		t.Fatalf("queued backfill jobs = %d, want 3", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM (SELECT trace_id, COUNT(*) c FROM parse_jobs GROUP BY trace_id HAVING c > 1)`); got != 0 {
		t.Fatalf("duplicate parse job traces = %d, want 0", got)
	}
}

func TestAnalyzeScanCassettesSkipsFragmentsAndBadFiles(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")
	goodPath := filepath.Join(dir, "good.http")
	writeScanCassette(t, goodPath, "scan-good", time.Now().UTC())
	fragmentPath := filepath.Join(dir, "fragment.http")
	if err := os.WriteFile(fragmentPath, []byte("POST /v1/chat/completions HTTP/1.1\r\nHost: example.test\r\n\r\n{}"), 0o644); err != nil {
		t.Fatalf("write fragment: %v", err)
	}
	emptyPath := filepath.Join(dir, "empty.http")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatalf("write empty cassette: %v", err)
	}
	badPath := filepath.Join(dir, "bad.http")
	badContent := []byte("garbage without a cassette prelude")
	if err := os.WriteFile(badPath, badContent, 0o644); err != nil {
		t.Fatalf("write bad cassette: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o644); err != nil {
		t.Fatalf("write ignored file: %v", err)
	}

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope := decodeScanCassettesEnvelope(t, stdout)
	if !envelope.OK {
		t.Fatalf("apply envelope not ok: %s", stdout)
	}
	for key, want := range map[string]float64{
		"scanned": 4, "candidates": 1, "selected": 1, "unindexed": 1,
		"fragments": 2, "invalid": 1, "indexed": 1, "enqueued": 1,
	} {
		if got := scanResultNumber(t, envelope.Result, key); got != want {
			t.Fatalf("apply %s = %v, want %v", key, got, want)
		}
	}
	if len(envelope.Warnings) != 3 {
		t.Fatalf("envelope warnings = %v, want 3 skipped-file warnings", envelope.Warnings)
	}
	warnings := strings.Join(envelope.Warnings, "\n")
	for _, name := range []string{"fragment.http", "empty.http", "bad.http"} {
		if !strings.Contains(warnings, name) {
			t.Fatalf("warnings do not mention %s:\n%s", name, warnings)
		}
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM logs`); got != 1 {
		t.Fatalf("logs after apply = %d, want 1 (only the good cassette)", got)
	}
	if got := scanQueryString(t, dbPath, `SELECT path FROM logs`); got != goodPath {
		t.Fatalf("indexed path = %q, want %q", got, goodPath)
	}
	for _, path := range []string{fragmentPath, emptyPath, badPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("skipped cassette %s was removed: %v", path, err)
		}
	}
	if data, err := os.ReadFile(badPath); err != nil || !bytes.Equal(data, badContent) {
		t.Fatalf("bad cassette was rewritten: err=%v data=%q", err, data)
	}
}

func TestAnalyzeScanCassettesWindowSinceAndValidation(t *testing.T) {
	dir := t.TempDir()
	configPath, _ := writeScanCassettesConfig(t, dir, "")
	now := time.Now().UTC()
	writeScanCassette(t, filepath.Join(dir, "old.http"), "scan-old", now.Add(-48*time.Hour))
	writeScanCassette(t, filepath.Join(dir, "new.http"), "scan-new", now.Add(-time.Hour))

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--window", "24h"})
	if code != 0 {
		t.Fatalf("--window 24h exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	windowed := decodeScanCassettesEnvelope(t, stdout)
	for key, want := range map[string]float64{"scanned": 1, "candidates": 1, "unindexed": 1} {
		if got := scanResultNumber(t, windowed.Result, key); got != want {
			t.Fatalf("--window 24h %s = %v, want %v", key, got, want)
		}
	}

	code, stdout, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--since", now.Add(-2 * time.Hour).Format(time.RFC3339)})
	if code != 0 {
		t.Fatalf("--since exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	since := decodeScanCassettesEnvelope(t, stdout)
	for key, want := range map[string]float64{"scanned": 1, "candidates": 1} {
		if got := scanResultNumber(t, since.Result, key); got != want {
			t.Fatalf("--since %s = %v, want %v", key, got, want)
		}
	}

	code, stdout, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes"})
	if code != 0 {
		t.Fatalf("default window exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	all := decodeScanCassettesEnvelope(t, stdout)
	if got := scanResultNumber(t, all.Result, "scanned"); got != 2 {
		t.Fatalf("default window scanned = %v, want 2", got)
	}

	// Flag validation returns the documented exit-3 usage error before opening
	// the database.
	nowForResolve := time.Now().UTC()
	cases := []struct {
		name  string
		opts  analyzeScanCassettesOptions
		field string
	}{
		{"apply-and-dry-run", analyzeScanCassettesOptions{apply: true, dryRun: true}, "dry-run"},
		{"negative-limit", analyzeScanCassettesOptions{limit: -1}, "limit"},
		{"bad-window", analyzeScanCassettesOptions{window: "1y", windowSet: true}, "window"},
		{"empty-window", analyzeScanCassettesOptions{window: "", windowSet: true}, "window"},
		{"window-and-since", analyzeScanCassettesOptions{window: "24h", windowSet: true, sinceSet: true, since: nowForResolve.Format(time.RFC3339)}, "window"},
		{"bad-since", analyzeScanCassettesOptions{since: "yesterday", sinceSet: true}, "since"},
		{"empty-since", analyzeScanCassettesOptions{since: "", sinceSet: true}, "since"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveAnalyzeScanCassettes(tc.opts, nowForResolve)
			requireCLIUsageErr(t, err, tc.field)
		})
	}

	code, _, stderr = captureRunOutput(t, []string{"-c", configPath, "--format", "json", "analyze", "scan-cassettes", "--window", "1y"})
	if code != ExitCodeUsage {
		t.Fatalf("invalid --window exit = %d, want %d (stderr=%s)", code, ExitCodeUsage, stderr)
	}
	if envelope := decodeCLIEnvelope(t, strings.TrimSpace(stderr)); envelope.Error == nil || envelope.Error.Code != "USAGE_ERROR" {
		t.Fatalf("invalid --window error envelope = %+v", envelope)
	}
}

func TestAnalyzeScanCassettesEmbeddedBackendDoesNotPublish(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")
	writeScanCassette(t, filepath.Join(dir, "deferred.http"), "scan-deferred", time.Now().UTC())
	called := 0
	var out bytes.Buffer
	code, wrote := runAnalyzeScanCassettes(analyzeScanCassettesOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &out,
		apply:      true,
		window:     "all",
	}, analyzeScanCassettesDeps{
		publishPending: func(context.Context, *config.Config, *store.Store, int) (int, error) {
			called++
			return 0, errors.New("embedded mode must not open a queue backend from the CLI")
		},
	})
	if code != 0 || !wrote {
		t.Fatalf("code=%d wrote=%v output=%s", code, wrote, out.String())
	}
	if called != 0 {
		t.Fatalf("publishPending called %d times for embedded mode, want 0", called)
	}
	envelope := decodeScanCassettesEnvelope(t, out.String())
	if got := scanResultString(t, envelope.Result, "publish_backend"); got != "nats" {
		t.Fatalf("publish_backend = %q, want nats", got)
	}
	if got := scanResultString(t, envelope.Result, "publish_status"); got != "deferred" {
		t.Fatalf("publish_status = %q, want deferred", got)
	}
	if got := scanResultNumber(t, envelope.Result, "published"); got != 0 {
		t.Fatalf("published = %v, want 0", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs WHERE status = 'queued' AND priority = 'backfill'`); got != 1 {
		t.Fatalf("queued backfill jobs = %d, want 1", got)
	}
}

func TestAnalyzeScanCassettesExternalNATSPublishesPending(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "queue:\n  mode: external\n  nats:\n    url: nats://127.0.0.1:4222\n")
	writeScanCassette(t, filepath.Join(dir, "external.http"), "scan-external", time.Now().UTC())
	var out bytes.Buffer
	calls := 0
	var publishLimit int
	code, wrote := runAnalyzeScanCassettes(analyzeScanCassettesOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &out,
		apply:      true,
		window:     "all",
	}, analyzeScanCassettesDeps{
		publishPending: func(ctx context.Context, cfg *config.Config, st *store.Store, limit int) (int, error) {
			calls++
			publishLimit = limit
			if cfg.QueueBackend() != "nats" || cfg.QueueMode() != "external" {
				t.Fatalf("publish target = backend %q mode %q, want nats/external", cfg.QueueBackend(), cfg.QueueMode())
			}
			return st.CountParseJobs("queued", "")
		},
	})
	if code != 0 || !wrote {
		t.Fatalf("code=%d wrote=%v output=%s", code, wrote, out.String())
	}
	if calls != 1 {
		t.Fatalf("publish calls = %d, want 1", calls)
	}
	if publishLimit != 1 {
		t.Fatalf("publish limit = %d, want 1", publishLimit)
	}
	envelope := decodeScanCassettesEnvelope(t, out.String())
	if !envelope.OK {
		t.Fatalf("envelope not ok: %s", out.String())
	}
	if got := scanResultString(t, envelope.Result, "publish_backend"); got != "nats" {
		t.Fatalf("publish_backend = %q, want nats", got)
	}
	if got := scanResultString(t, envelope.Result, "publish_status"); got != "published" {
		t.Fatalf("publish_status = %q, want published", got)
	}
	if got := scanResultNumber(t, envelope.Result, "published"); got != 1 {
		t.Fatalf("published = %v, want 1", got)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs WHERE status = 'queued'`); got != 1 {
		t.Fatalf("queued parse jobs = %d, want 1", got)
	}
	audits := scanAuditRows(t, dir, dbPath)
	if len(audits) != 1 || audits[0].Outcome != opaudit.OutcomeSuccess {
		t.Fatalf("audit rows = %+v, want one success row", audits)
	}
}

func TestAnalyzeScanCassettesExternalNATSPublishFailureIsReported(t *testing.T) {
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "queue:\n  mode: external\n  nats:\n    url: nats://127.0.0.1:4222\n")
	writeScanCassette(t, filepath.Join(dir, "external-fail.http"), "scan-external-fail", time.Now().UTC())
	var out bytes.Buffer
	code, wrote := runAnalyzeScanCassettes(analyzeScanCassettesOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &out,
		apply:      true,
		window:     "all",
	}, analyzeScanCassettesDeps{
		publishPending: func(context.Context, *config.Config, *store.Store, int) (int, error) {
			return 0, errors.New("connect refused")
		},
	})
	if code != 1 || !wrote {
		t.Fatalf("code=%d wrote=%v output=%s, want exit 1 with a written envelope", code, wrote, out.String())
	}
	envelope := decodeScanCassettesEnvelope(t, out.String())
	if envelope.OK {
		t.Fatalf("envelope ok = true, want false: %s", out.String())
	}
	if got := scanResultString(t, envelope.Result, "publish_status"); got != "failed" {
		t.Fatalf("publish_status = %q, want failed", got)
	}
	if got := scanResultNumber(t, envelope.Result, "published"); got != 0 {
		t.Fatalf("published = %v, want 0", got)
	}
	if !strings.Contains(scanResultString(t, envelope.Result, "message"), "remain queued") {
		t.Fatalf("message = %q, want the queued-for-relay explanation", scanResultString(t, envelope.Result, "message"))
	}
	if len(envelope.Warnings) == 0 || !strings.Contains(strings.Join(envelope.Warnings, "\n"), "publishing to external NATS failed") {
		t.Fatalf("warnings = %v, want the publish failure", envelope.Warnings)
	}
	if got := scanQueryInt(t, dbPath, `SELECT COUNT(*) FROM parse_jobs WHERE status = 'queued' AND priority = 'backfill'`); got != 1 {
		t.Fatalf("queued backfill jobs = %d, want 1 (the ledger row must survive a publish failure)", got)
	}
	audits := scanAuditRows(t, dir, dbPath)
	if len(audits) != 1 || audits[0].Outcome != opaudit.OutcomeFailure || audits[0].ErrorCode != "publish_failed" {
		t.Fatalf("audit rows = %+v, want one publish_failed failure row", audits)
	}
}

func TestAnalyzeScanCassettesTextOutput(t *testing.T) {
	dir := t.TempDir()
	configPath, _ := writeScanCassettesConfig(t, dir, "")
	writeScanCassette(t, filepath.Join(dir, "text.http"), "scan-text", time.Now().UTC())

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "analyze", "scan-cassettes", "--apply"})
	if code != 0 {
		t.Fatalf("text apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	for _, want := range []string{
		"cassette parse scan (apply)",
		"scanned: 1",
		"candidates: 1",
		"indexed: 1",
		"enqueued: 1",
		"publish_status: deferred",
		"ledger written; waiting for serve startup",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("text output missing %q:\n%s", want, stdout)
		}
	}
}
