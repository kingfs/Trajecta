package cli

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/store"
)

type recoverStuckEnvelope struct {
	OK       bool                      `json:"ok"`
	Warnings []string                  `json:"warnings"`
	Result   analyzeRecoverStuckResult `json:"result"`
	Error    *scanCassettesErr         `json:"error"`
}

type recoverStuckFixture struct {
	dir        string
	configPath string
	dbPath     string
}

// seedRecoverStuckFixture creates the queued/running rows the recovery command
// reports: one old queued row per ledger, one stuck running row per ledger and
// one freshly running row per ledger that must never be selected.
func seedRecoverStuckFixture(t *testing.T) recoverStuckFixture {
	t.Helper()
	dir := t.TempDir()
	configPath, dbPath := writeScanCassettesConfig(t, dir, "")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 4, 4)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	for _, traceID := range []string{"parse-queued-old", "parse-stuck", "parse-running-fresh"} {
		if err := st.EnqueueParseJobInLane(traceID, store.ParsePriorityBackfill); err != nil {
			t.Fatalf("EnqueueParseJobInLane(%s) error = %v", traceID, err)
		}
	}
	for _, traceID := range []string{"parse-stuck", "parse-running-fresh"} {
		job, err := st.GetParseJobByTraceID(traceID)
		if err != nil {
			t.Fatalf("GetParseJobByTraceID(%s) error = %v", traceID, err)
		}
		if _, err := st.StartParseJob(job.ID); err != nil {
			t.Fatalf("StartParseJob(%s) error = %v", traceID, err)
		}
	}
	for _, target := range []string{"analysis-queued-old", "analysis-stuck", "analysis-running-fresh"} {
		if _, err := st.CreateAnalysisJob(store.AnalysisJobRecord{
			JobType:    "trace_reanalyze",
			TargetType: "trace",
			TargetID:   target,
		}); err != nil {
			t.Fatalf("CreateAnalysisJob(%s) error = %v", target, err)
		}
	}
	for _, target := range []string{"analysis-stuck", "analysis-running-fresh"} {
		jobs, err := st.ListAnalysisJobs("", "trace", target, 10)
		if err != nil {
			t.Fatalf("load analysis job %s: %v", target, err)
		}
		if len(jobs) != 1 {
			t.Fatalf("analysis jobs for %s = %d, want 1", target, len(jobs))
		}
		job := jobs[0]
		if _, err := st.StartAnalysisJob(job.ID); err != nil {
			t.Fatalf("StartAnalysisJob(%s) error = %v", target, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}

	now := time.Now().UTC()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	for _, update := range []struct {
		query string
		trace string
		at    time.Time
	}{
		{`UPDATE parse_jobs SET updated_at = ? WHERE trace_id = ?`, "parse-queued-old", now.Add(-10 * time.Minute)},
		{`UPDATE parse_jobs SET updated_at = ? WHERE trace_id = ?`, "parse-stuck", now.Add(-45 * time.Minute)},
		{`UPDATE parse_jobs SET updated_at = ? WHERE trace_id = ?`, "parse-running-fresh", now.Add(-1 * time.Minute)},
		{`UPDATE analysis_jobs SET updated_at = ? WHERE target_id = ?`, "analysis-queued-old", now.Add(-5 * time.Minute)},
		{`UPDATE analysis_jobs SET updated_at = ? WHERE target_id = ?`, "analysis-stuck", now.Add(-40 * time.Minute)},
		{`UPDATE analysis_jobs SET updated_at = ? WHERE target_id = ?`, "analysis-running-fresh", now.Add(-1 * time.Minute)},
	} {
		if _, err := db.Exec(update.query, update.at, update.trace); err != nil {
			t.Fatalf("age %s: %v", update.trace, err)
		}
	}
	return recoverStuckFixture{dir: dir, configPath: configPath, dbPath: dbPath}
}

func decodeRecoverStuckEnvelope(t *testing.T, stdout string) recoverStuckEnvelope {
	t.Helper()
	var envelope recoverStuckEnvelope
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &envelope); err != nil {
		t.Fatalf("decode recover-stuck envelope: %v; stdout=%s", err, stdout)
	}
	return envelope
}

func recoverStuckQueryInt(t *testing.T, dbPath, query string, args ...any) int {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	var value int
	if err := db.QueryRow(query, args...).Scan(&value); err != nil {
		t.Fatalf("query %q error = %v", query, err)
	}
	return value
}

func recoverStuckQueryString(t *testing.T, dbPath, query string, args ...any) string {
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

func TestAnalyzeRecoverStuckDryRunReportsBacklogAndChangesNothing(t *testing.T) {
	fixture := seedRecoverStuckFixture(t)

	code, stdout, stderr := captureRunOutput(t, []string{"-c", fixture.configPath, "--format", "json", "analyze", "recover-stuck"})
	if code != 0 {
		t.Fatalf("dry run exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope := decodeRecoverStuckEnvelope(t, stdout)
	if !envelope.OK || envelope.Result.Mode != "dry-run" || envelope.Result.Action != recoverStuckActionRequeue {
		t.Fatalf("dry run envelope = %+v", envelope)
	}
	result := envelope.Result
	if result.Kind != recoverStuckKindAll || result.Limit != defaultRecoverStuckLimit {
		t.Fatalf("dry run flags = kind %q limit %d", result.Kind, result.Limit)
	}
	if result.OlderThan != "30m0s" || result.OlderThanSeconds != 1800 {
		t.Fatalf("dry run older-than = %q / %d", result.OlderThan, result.OlderThanSeconds)
	}
	// Queue snapshot (the at-default-threshold view the Monitor page shows).
	if result.ParseQueued != 1 || result.ParseRunning != 2 || result.AnalysisQueued != 1 || result.AnalysisRunning != 2 {
		t.Fatalf("queue snapshot = parse %d/%d analysis %d/%d", result.ParseQueued, result.ParseRunning, result.AnalysisQueued, result.AnalysisRunning)
	}
	if result.OldestParseQueuedAgeSeconds < 600 || result.OldestAnalysisQueuedAgeSeconds < 300 || result.OldestQueuedAgeSeconds < 600 {
		t.Fatalf("oldest queued ages = overall %d parse %d analysis %d", result.OldestQueuedAgeSeconds, result.OldestParseQueuedAgeSeconds, result.OldestAnalysisQueuedAgeSeconds)
	}
	if result.StuckParseRunning != 1 || result.StuckAnalysisRunning != 1 || result.StuckRunning != 2 {
		t.Fatalf("stuck running = %d (parse %d analysis %d)", result.StuckRunning, result.StuckParseRunning, result.StuckAnalysisRunning)
	}
	if result.Selected != 2 || result.ParseSelected != 1 || result.AnalysisSelected != 1 {
		t.Fatalf("selected = %d (parse %d analysis %d), want one per ledger", result.Selected, result.ParseSelected, result.AnalysisSelected)
	}
	if len(result.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want two", result.Candidates)
	}
	seen := map[string]string{}
	for _, candidate := range result.Candidates {
		id := candidate.TraceID
		if id == "" {
			id = candidate.TargetID
		}
		seen[id] = candidate.Outcome
		if candidate.RunningForSeconds < 2400 {
			t.Fatalf("candidate %s running_for_seconds = %d, want the stuck row", id, candidate.RunningForSeconds)
		}
	}
	if seen["parse-stuck"] != "would_requeue" || seen["analysis-stuck"] != "would_requeue" {
		t.Fatalf("candidate outcomes = %+v, want would_requeue for both stuck rows", seen)
	}
	if _, ok := seen["parse-running-fresh"]; ok {
		t.Fatalf("fresh running row appeared in candidates: %+v", seen)
	}
	if _, ok := seen["analysis-running-fresh"]; ok {
		t.Fatalf("fresh running analysis row appeared in candidates: %+v", seen)
	}
	if !strings.Contains(result.Message, "dry run") {
		t.Fatalf("dry run message = %q", result.Message)
	}

	// Dry run must not mutate the ledger or write an audit row.
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, "parse-stuck"); got != "running" {
		t.Fatalf("parse-stuck status after dry run = %q, want running", got)
	}
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM analysis_jobs WHERE target_id = ?`, "analysis-stuck"); got != "running" {
		t.Fatalf("analysis-stuck status after dry run = %q, want running", got)
	}
	if rows := scanAuditRows(t, fixture.dir, fixture.dbPath); len(rows) != 0 {
		t.Fatalf("audit rows after dry run = %d, want 0", len(rows))
	}
}

func TestAnalyzeRecoverStuckApplyRequeuesBothLedgersAndAudits(t *testing.T) {
	fixture := seedRecoverStuckFixture(t)

	code, stdout, stderr := captureRunOutput(t, []string{"-c", fixture.configPath, "--format", "json", "analyze", "recover-stuck", "--apply"})
	if code != 0 {
		t.Fatalf("apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope := decodeRecoverStuckEnvelope(t, stdout)
	if !envelope.OK || envelope.Result.Mode != "apply" {
		t.Fatalf("apply envelope = %+v", envelope)
	}
	result := envelope.Result
	if result.Selected != 2 || result.Requeued != 2 || result.ParseRequeued != 1 || result.AnalysisRequeued != 1 {
		t.Fatalf("apply result = selected %d requeued %d (parse %d analysis %d)", result.Selected, result.Requeued, result.ParseRequeued, result.AnalysisRequeued)
	}
	if result.MarkedFailed != 0 || result.Skipped != 0 {
		t.Fatalf("apply result failed/skipped = %d/%d, want 0/0", result.MarkedFailed, result.Skipped)
	}

	// parse requeue is a fresh generation: attempts reset, last_error cleared.
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, "parse-stuck"); got != "queued" {
		t.Fatalf("parse-stuck status after apply = %q, want queued", got)
	}
	if got := recoverStuckQueryInt(t, fixture.dbPath, `SELECT attempts FROM parse_jobs WHERE trace_id = ?`, "parse-stuck"); got != 0 {
		t.Fatalf("parse-stuck attempts after apply = %d, want 0", got)
	}
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT last_error FROM parse_jobs WHERE trace_id = ?`, "parse-stuck"); got != "" {
		t.Fatalf("parse-stuck last_error after apply = %q, want empty", got)
	}
	// analysis requeue keeps the ownership token (attempts) and clears finished_at.
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM analysis_jobs WHERE target_id = ?`, "analysis-stuck"); got != "queued" {
		t.Fatalf("analysis-stuck status after apply = %q, want queued", got)
	}
	if got := recoverStuckQueryInt(t, fixture.dbPath, `SELECT attempts FROM analysis_jobs WHERE target_id = ?`, "analysis-stuck"); got != 1 {
		t.Fatalf("analysis-stuck attempts after apply = %d, want the original ownership token 1", got)
	}
	if got := recoverStuckQueryInt(t, fixture.dbPath, `SELECT COUNT(*) FROM analysis_jobs WHERE target_id = ? AND finished_at IS NULL`, "analysis-stuck"); got != 1 {
		t.Fatalf("analysis-stuck finished_at after apply is not NULL")
	}
	// Rows outside the threshold and rows of an unselected state stay untouched.
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, "parse-running-fresh"); got != "running" {
		t.Fatalf("parse-running-fresh status after apply = %q, want running", got)
	}
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM analysis_jobs WHERE target_id = ?`, "analysis-running-fresh"); got != "running" {
		t.Fatalf("analysis-running-fresh status after apply = %q, want running", got)
	}
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, "parse-queued-old"); got != "queued" {
		t.Fatalf("parse-queued-old status after apply = %q, want queued", got)
	}

	audits := scanAuditRows(t, fixture.dir, fixture.dbPath)
	if len(audits) != 1 {
		t.Fatalf("audit rows after apply = %d, want 1", len(audits))
	}
	audit := audits[0]
	if audit.Action != opaudit.ActionAnalysisRecoverStuck || audit.Outcome != opaudit.OutcomeSuccess || audit.Source != opaudit.SourceCLI {
		t.Fatalf("audit row = action %q outcome %q source %q", audit.Action, audit.Outcome, audit.Source)
	}
	if audit.TargetType != "analysis" || audit.TargetID != "recover_stuck" {
		t.Fatalf("audit target = %s/%s", audit.TargetType, audit.TargetID)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(audit.ChangeSummaryJSON), &summary); err != nil {
		t.Fatalf("decode audit summary %q: %v", audit.ChangeSummaryJSON, err)
	}
	if summary["mode"] != "apply" || summary["action_note"] != "requeue" || summary["scope"] != "all" ||
		summary["older_than_seconds"] != float64(1800) || summary["count"] != float64(2) ||
		summary["queued"] != float64(2) || summary["failed"] != float64(0) || summary["skipped"] != float64(0) {
		t.Fatalf("audit summary = %+v", summary)
	}

	// Repeating the apply is an idempotent no-op: the rows are queued now, not
	// stuck running, so nothing is selected or rewritten.
	code, stdout, stderr = captureRunOutput(t, []string{"-c", fixture.configPath, "--format", "json", "analyze", "recover-stuck", "--apply"})
	if code != 0 {
		t.Fatalf("second apply exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	second := decodeRecoverStuckEnvelope(t, stdout)
	if second.Result.Selected != 0 || second.Result.Requeued != 0 || second.Result.Skipped != 0 {
		t.Fatalf("second apply result = %+v, want nothing selected", second.Result)
	}
	if got := len(scanAuditRows(t, fixture.dir, fixture.dbPath)); got != 2 {
		t.Fatalf("audit rows after second apply = %d, want 2", got)
	}
}

func TestAnalyzeRecoverStuckApplyFailCanTargetOneLedger(t *testing.T) {
	fixture := seedRecoverStuckFixture(t)

	// --kind analysis and --older-than 10m select only the 40m-old analysis row;
	// the 45m-old parse row is left running.
	code, stdout, stderr := captureRunOutput(t, []string{
		"-c", fixture.configPath, "--format", "json", "analyze", "recover-stuck",
		"--apply", "--action", "fail", "--kind", "analysis", "--older-than", "10m",
	})
	if code != 0 {
		t.Fatalf("apply fail exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope := decodeRecoverStuckEnvelope(t, stdout)
	result := envelope.Result
	if !envelope.OK || result.Action != recoverStuckActionFail || result.Kind != "analysis" {
		t.Fatalf("apply fail envelope = %+v", envelope)
	}
	if result.ParseSelected != 0 || result.AnalysisSelected != 1 || result.MarkedFailed != 1 || result.AnalysisMarkedFailed != 1 || result.Requeued != 0 {
		t.Fatalf("apply fail result = %+v", result)
	}
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM analysis_jobs WHERE target_id = ?`, "analysis-stuck"); got != "failed" {
		t.Fatalf("analysis-stuck status after fail = %q, want failed", got)
	}
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT last_error FROM analysis_jobs WHERE target_id = ?`, "analysis-stuck"); !strings.Contains(got, "marked failed by operator") {
		t.Fatalf("analysis-stuck last_error = %q, want the operator failure reason", got)
	}
	if got := recoverStuckQueryInt(t, fixture.dbPath, `SELECT COUNT(*) FROM analysis_jobs WHERE target_id = ? AND finished_at IS NOT NULL`, "analysis-stuck"); got != 1 {
		t.Fatalf("analysis-stuck finished_at is NULL after fail")
	}
	if got := recoverStuckQueryString(t, fixture.dbPath, `SELECT status FROM parse_jobs WHERE trace_id = ?`, "parse-stuck"); got != "running" {
		t.Fatalf("parse-stuck status after analysis-only fail = %q, want running untouched", got)
	}
	if got := recoverStuckQueryInt(t, fixture.dbPath, `SELECT COUNT(*) FROM system_events WHERE category = 'analysis_job_failure'`); got != 1 {
		t.Fatalf("analysis failure system_events = %d, want 1", got)
	}
	audits := scanAuditRows(t, fixture.dir, fixture.dbPath)
	if len(audits) != 1 {
		t.Fatalf("audit rows after fail apply = %d, want 1", len(audits))
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(audits[0].ChangeSummaryJSON), &summary); err != nil {
		t.Fatalf("decode audit summary: %v", err)
	}
	if summary["action_note"] != "fail" || summary["scope"] != "analysis" || summary["older_than_seconds"] != float64(600) ||
		summary["count"] != float64(1) || summary["failed"] != float64(1) {
		t.Fatalf("audit summary = %+v", summary)
	}

	// Dry-run selection honours --kind and --limit: only the oldest parse row.
	code, stdout, stderr = captureRunOutput(t, []string{
		"-c", fixture.configPath, "--format", "json", "analyze", "recover-stuck",
		"--kind", "parse", "--limit", "1", "--older-than", "10m",
	})
	if code != 0 {
		t.Fatalf("dry run kind/limit exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope = decodeRecoverStuckEnvelope(t, stdout)
	if envelope.Result.ParseSelected != 1 || envelope.Result.AnalysisSelected != 0 || envelope.Result.Kind != "parse" {
		t.Fatalf("kind/limit result = %+v", envelope.Result)
	}
	if len(envelope.Result.Candidates) != 1 || envelope.Result.Candidates[0].Kind != recoverStuckKindParse || envelope.Result.Candidates[0].TraceID != "parse-stuck" {
		t.Fatalf("kind/limit candidates = %+v", envelope.Result.Candidates)
	}

	// A threshold above every row selects nothing.
	code, stdout, stderr = captureRunOutput(t, []string{
		"-c", fixture.configPath, "--format", "json", "analyze", "recover-stuck", "--older-than", "2h",
	})
	if code != 0 {
		t.Fatalf("high threshold dry run exit = %d, stdout=%s stderr=%s", code, stdout, stderr)
	}
	envelope = decodeRecoverStuckEnvelope(t, stdout)
	if envelope.Result.Selected != 0 || len(envelope.Result.Candidates) != 0 {
		t.Fatalf("high threshold result = %+v, want no candidates", envelope.Result)
	}
}

func TestAnalyzeRecoverStuckRejectsInvalidFlags(t *testing.T) {
	fixture := seedRecoverStuckFixture(t)
	cases := []struct {
		name string
		args []string
	}{
		{name: "apply and dry-run", args: []string{"--apply", "--dry-run"}},
		{name: "non-positive older-than", args: []string{"--older-than", "0s"}},
		{name: "negative older-than", args: []string{"--older-than", "-1m"}},
		{name: "unknown action", args: []string{"--action", "delete"}},
		{name: "unknown kind", args: []string{"--kind", "both"}},
		{name: "negative limit", args: []string{"--limit", "-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"-c", fixture.configPath, "--format", "json", "analyze", "recover-stuck"}, tc.args...)
			code, stdout, stderr := captureRunOutput(t, args)
			if code != 3 {
				t.Fatalf("exit = %d, want 3; stdout=%s stderr=%s", code, stdout, stderr)
			}
		})
	}
	if rows := scanAuditRows(t, fixture.dir, fixture.dbPath); len(rows) != 0 {
		t.Fatalf("audit rows after usage errors = %d, want 0", len(rows))
	}
}
