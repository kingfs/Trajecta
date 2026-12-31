package reanalysis

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func repairFixtureBodies() (reqHead, reqBody, resHead, resBody string) {
	reqHead = "POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n"
	// The credential stays in the request (the findings detector scans it), while
	// the resources come from the model's own tool calls in the response.
	reqBody = `{"model":"gpt-5.1","input":"hello AKIAIOSFODNN7EXAMPLE"}`
	resHead = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody = `{"id":"resp_1","object":"response","created_at":1741476777,"status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]},{"type":"function_call","call_id":"call_1","name":"read_file","arguments":"{\"file_path\":\"/tmp/reanalysis.log\"}"},{"type":"function_call","call_id":"call_2","name":"web_fetch","arguments":"{\"url\":\"https://api.example.com/x\"}"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	return
}

var repairFixtureTime = time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)

// writeIndexedResponseTraceAt writes one V3 cassette at logPath and indexes it
// with the recorder's header usage left empty, so repair has work to do.
func writeIndexedResponseTraceAt(t *testing.T, st *store.Store, logPath string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) error = %v", filepath.Dir(logPath), err)
	}
	reqHead, reqBody, resHead, resBody := repairFixtureBodies()
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "req-reanalysis",
			Time:          repairFixtureTime,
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
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile(trace) error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID("req-reanalysis")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

// writeIndexedLegacyResponseTrace indexes one legacy fixed-header cassette with
// a recorded usage header (7/7/14) that differs from the response usage (1/1/2).
func writeIndexedLegacyResponseTrace(t *testing.T, st *store.Store, dir string) (traceID, logPath string, content []byte) {
	t.Helper()
	reqHead, reqBody, resHead, resBody := repairFixtureBodies()
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V2",
		Meta: recordfile.MetaData{
			RequestID:     "req-reanalysis-legacy",
			Time:          repairFixtureTime,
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
		Usage: recordfile.UsageInfo{PromptTokens: 7, CompletionTokens: 7, TotalTokens: 14},
	}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("json.Marshal(header) error = %v", err)
	}
	if len(headerJSON)+1 > recordfile.LegacyHeaderLen {
		t.Fatalf("legacy header is %d bytes, exceeds the %d-byte block", len(headerJSON), recordfile.LegacyHeaderLen)
	}
	block := make([]byte, recordfile.LegacyHeaderLen)
	copy(block, headerJSON)
	block[len(headerJSON)] = '\n'
	content = append(block, []byte(reqHead+reqBody+"\n"+resHead+resBody)...)
	logPath = filepath.Join(dir, "legacy-reanalysis.http")
	if err := os.WriteFile(logPath, content, 0o644); err != nil {
		t.Fatalf("WriteFile(legacy) error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping(legacy) error = %v", err)
	}
	entry, err := st.GetByRequestID("req-reanalysis-legacy")
	if err != nil {
		t.Fatalf("GetByRequestID(legacy) error = %v", err)
	}
	return entry.ID, logPath, content
}

// runRepairTestSQL executes one statement on a second SQLite connection so a
// test can inject a trigger without widening the production store surface.
func runRepairTestSQL(t *testing.T, dbPath, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(statement); err != nil {
		t.Fatalf("exec %q error = %v", statement, err)
	}
}

func assertNoRepairTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s) error = %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".usage-repair-") {
			t.Fatalf("temporary repair file left behind: %s", entry.Name())
		}
	}
}

func TestRepairUsageRewriteRejectedForV2WithoutIndexUpdate(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID, logPath, original := writeIndexedLegacyResponseTrace(t, st, dir)
	if _, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{RewriteCassette: true}); err == nil {
		t.Fatal("RepairTraceUsage(V2 rewrite) succeeded, want a rewrite rejection")
	} else if !strings.Contains(err.Error(), "LLM_PROXY_V3") {
		t.Fatalf("RepairTraceUsage(V2 rewrite) error = %v, want the V3 requirement", err)
	}
	afterContent, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(after) error = %v", err)
	}
	if !bytes.Equal(original, afterContent) {
		t.Fatal("rejected V2 rewrite changed the cassette")
	}
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 14 || entry.Header.Usage.PromptTokens != 7 || entry.Header.Usage.CompletionTokens != 7 {
		t.Fatalf("indexed usage = %+v, want the original 7/7/14", entry.Header.Usage)
	}
}

func TestRepairUsageWithoutRewriteOnlyUpdatesIndex(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(before) error = %v", err)
	}
	original, err := os.ReadFile(entry.LogPath)
	if err != nil {
		t.Fatalf("ReadFile(before) error = %v", err)
	}
	result, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{})
	if err != nil {
		t.Fatalf("RepairTraceUsage() error = %v", err)
	}
	if result.Usage == nil || !result.Usage.IndexUpdated || result.Usage.CassetteRewrote {
		t.Fatalf("usage result = %+v, want an index-only repair", result.Usage)
	}
	afterContent, err := os.ReadFile(entry.LogPath)
	if err != nil {
		t.Fatalf("ReadFile(after) error = %v", err)
	}
	if !bytes.Equal(original, afterContent) {
		t.Fatal("index-only repair changed the cassette")
	}
	entry, err = st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(after) error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 2 {
		t.Fatalf("indexed usage = %+v, want total 2", entry.Header.Usage)
	}
}

func TestRepairUsageWriteFailureLeavesIndexAndCassetteUntouched(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	cassetteDir := filepath.Join(dir, "cassettes")
	if err := os.MkdirAll(cassetteDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	logPath := filepath.Join(cassetteDir, "trace-reanalysis.http")
	traceID := writeIndexedResponseTraceAt(t, st, logPath)
	original, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(before) error = %v", err)
	}
	if err := os.Chmod(cassetteDir, 0o555); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(cassetteDir, 0o755) })

	if _, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{RewriteCassette: true}); err == nil {
		t.Fatal("RepairTraceUsage() succeeded with a read-only cassette directory, want a write error")
	}
	afterContent, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(after) error = %v", err)
	}
	if !bytes.Equal(original, afterContent) {
		t.Fatal("write failure changed the cassette")
	}
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 0 {
		t.Fatalf("indexed usage = %+v, want it untouched after a write failure", entry.Header.Usage)
	}
	if err := os.Chmod(cassetteDir, 0o755); err != nil {
		t.Fatalf("Chmod(restore) error = %v", err)
	}
	assertNoRepairTempFiles(t, cassetteDir)
}

func TestRepairUsageIndexFailureRestoresCassetteAndRerunSucceeds(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	cassetteDir := filepath.Join(dir, "cassettes")
	logPath := filepath.Join(cassetteDir, "trace-reanalysis.http")
	traceID := writeIndexedResponseTraceAt(t, st, logPath)
	original, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(before) error = %v", err)
	}
	if err := os.Chmod(logPath, 0o600); err != nil {
		t.Fatalf("Chmod(cassette) error = %v", err)
	}
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	const triggerName = "t2_fail_usage_update"
	runRepairTestSQL(t, dbPath, `CREATE TRIGGER `+triggerName+` BEFORE UPDATE ON logs BEGIN SELECT RAISE(ABORT, 'injected usage update failure'); END;`)

	if _, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{RewriteCassette: true}); err == nil {
		t.Fatal("RepairTraceUsage() succeeded despite the injected index failure")
	}
	restored, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(restored) error = %v", err)
	}
	if !bytes.Equal(original, restored) {
		t.Fatal("index failure did not restore the original cassette")
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("restored cassette mode = %o, want 600", info.Mode().Perm())
	}
	assertNoRepairTempFiles(t, cassetteDir)
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(after failure) error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 0 {
		t.Fatalf("indexed usage = %+v, want it untouched after the failed update", entry.Header.Usage)
	}

	runRepairTestSQL(t, dbPath, `DROP TRIGGER `+triggerName+`;`)
	result, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{RewriteCassette: true})
	if err != nil {
		t.Fatalf("RepairTraceUsage(rerun) error = %v", err)
	}
	if result.Usage == nil || !result.Usage.IndexUpdated || !result.Usage.CassetteRewrote {
		t.Fatalf("usage result = %+v, want a full rewrite", result.Usage)
	}
	entry, err = st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(rerun) error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 2 {
		t.Fatalf("indexed usage after rerun = %+v, want total 2", entry.Header.Usage)
	}
	repaired, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(repaired) error = %v", err)
	}
	parsed, err := recordfile.ParsePrelude(repaired)
	if err != nil {
		t.Fatalf("ParsePrelude(repaired) error = %v", err)
	}
	if parsed.Header.Usage.TotalTokens != 2 {
		t.Fatalf("rewritten header usage = %+v, want total 2", parsed.Header.Usage)
	}
	originalParsed, err := recordfile.ParsePrelude(original)
	if err != nil {
		t.Fatalf("ParsePrelude(original) error = %v", err)
	}
	if !bytes.Equal(repaired[parsed.PayloadOffset:], original[originalParsed.PayloadOffset:]) {
		t.Fatal("rerun rewrite changed the raw payload")
	}
	info, err = os.Stat(logPath)
	if err != nil {
		t.Fatalf("Stat(repaired) error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("repaired cassette mode = %o, want 600", info.Mode().Perm())
	}
	assertNoRepairTempFiles(t, cassetteDir)
}

// If the process dies after the atomic cassette rename and before the logs
// update, the file already carries the repaired usage while the row still holds
// the old value. A rerun recomputes the same usage and brings the row forward.
func TestRepairUsageRerunRecoversAfterFileRewriteBeforeIndexUpdate(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	entry, err := st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(before) error = %v", err)
	}
	original, err := os.ReadFile(entry.LogPath)
	if err != nil {
		t.Fatalf("ReadFile(before) error = %v", err)
	}
	parsed, err := recordfile.ParsePrelude(original)
	if err != nil {
		t.Fatalf("ParsePrelude(before) error = %v", err)
	}
	repairedUsage := recordfile.UsageInfo{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}
	rewrite, err := prepareCassetteUsageRewrite(entry.LogPath, parsed, repairedUsage)
	if err != nil {
		t.Fatalf("prepareCassetteUsageRewrite() error = %v", err)
	}
	if err := rewrite.apply(); err != nil {
		t.Fatalf("simulate file-first crash window: %v", err)
	}
	entry, err = st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(crash window) error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 0 {
		t.Fatalf("precondition: indexed usage = %+v, want the old value", entry.Header.Usage)
	}

	result, err := New(st, Options{}).RepairTraceUsage(context.Background(), traceID, RepairUsageOptions{RewriteCassette: true})
	if err != nil {
		t.Fatalf("RepairTraceUsage(rerun) error = %v", err)
	}
	if result.Usage == nil || !result.Usage.IndexUpdated || result.Usage.After.TotalTokens != 2 {
		t.Fatalf("usage result = %+v, want the rerun to update the index", result.Usage)
	}
	entry, err = st.GetByID(traceID)
	if err != nil {
		t.Fatalf("GetByID(after) error = %v", err)
	}
	if entry.Header.Usage.TotalTokens != 2 {
		t.Fatalf("indexed usage after rerun = %+v, want total 2", entry.Header.Usage)
	}
}
