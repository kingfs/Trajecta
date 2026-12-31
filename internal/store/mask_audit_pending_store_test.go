package store

import (
	"strings"
	"testing"
	"time"

	"os"
	"path/filepath"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func seedPendingMaskAuditTrace(t *testing.T, st *Store, dir, name string, records []CredentialMaskAuditRecord, detectedAt time.Time) (string, string) {
	t.Helper()
	path := filepath.Join(dir, name+".http")
	if err := os.WriteFile(path, []byte("# trajecta/v3\n"), 0o600); err != nil {
		t.Fatalf("write cassette %s: %v", name, err)
	}
	meta := recordfile.MetaData{
		RequestID:  "req_" + name,
		Method:     "POST",
		URL:        "https://api.openai.com/v1/responses",
		StatusCode: 200,
		Model:      "gpt-test",
		Time:       detectedAt,
	}
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3", Meta: meta}
	traceID, err := st.UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits(path, header, GroupingInfo{}, records)
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits(%s) error = %v", name, err)
	}
	if traceID == "" {
		t.Fatalf("trace id for %s is empty", name)
	}
	return traceID, path
}

func pendingMaskAuditCount(t *testing.T, st *Store) int {
	t.Helper()
	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM credential_mask_audit_pending`).Scan(&count); err != nil {
		t.Fatalf("count pending mask audits: %v", err)
	}
	return count
}

func finalMaskAuditCount(t *testing.T, st *Store) int {
	t.Helper()
	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM credential_mask_audits`).Scan(&count); err != nil {
		t.Fatalf("count credential mask audits: %v", err)
	}
	return count
}

// TestUpsertLogWithPendingMaskAuditCommitsIndexAndPendingAtomically pins the
// core durability contract: the trace index row and the "this trace has mask
// audit rows to write" pending rows are written in one transaction. The final
// credential_mask_audits table stays empty until a drain path runs, and a
// failure to write the pending rows rolls the trace index back too.
func TestUpsertLogWithPendingMaskAuditCommitsIndexAndPendingAtomically(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	records := []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "test.rule", Vendor: "TestVendor", Kind: "api_key", Confidence: "high", Score: 95, Reasons: "shape", Start: 10, End: 22, Original: "secret-value-1", StandIn: "fake--value-1", DetectedAt: base},
		{EventIndex: 1, Rule: "test.other", Vendor: "TestVendor", Kind: "token", Confidence: "medium", Score: 60, Reasons: "context", Start: 30, End: 39, Original: "secret-v2", StandIn: "fake--v2", DetectedAt: base.Add(time.Second)},
	}
	traceID, path := seedPendingMaskAuditTrace(t, st, dir, "atomic", records, base)

	if got := pendingMaskAuditCount(t, st); got != 2 {
		t.Fatalf("pending rows = %d, want 2", got)
	}
	if got := finalMaskAuditCount(t, st); got != 0 {
		t.Fatalf("final audit rows before drain = %d, want 0", got)
	}

	var (
		rawOriginal string
		rawStandIn  string
		storageMode string
		detectedAt  string
		attempts    int
	)
	if err := st.db.QueryRow(`
		SELECT original_value, stand_in_value, storage_mode, detected_at, attempts
		FROM credential_mask_audit_pending
		WHERE trace_id = ? AND event_index = 0
	`, traceID).Scan(&rawOriginal, &rawStandIn, &storageMode, &detectedAt, &attempts); err != nil {
		t.Fatalf("read pending row: %v", err)
	}
	if rawOriginal == "" || strings.Contains(rawOriginal, "secret-value-1") {
		t.Fatalf("pending original_value = %q, want sealed value", rawOriginal)
	}
	if rawStandIn == "" || strings.Contains(rawStandIn, "fake--value-1") {
		t.Fatalf("pending stand_in_value = %q, want sealed value", rawStandIn)
	}
	if storageMode != "encrypted-local" {
		t.Fatalf("pending storage_mode = %q, want encrypted-local", storageMode)
	}
	if attempts != 0 {
		t.Fatalf("pending attempts = %d, want 0", attempts)
	}

	var logsTraceID string
	if err := st.db.QueryRow(`SELECT trace_id FROM logs WHERE path = ?`, path).Scan(&logsTraceID); err != nil {
		t.Fatalf("read logs row: %v", err)
	}
	if logsTraceID != traceID {
		t.Fatalf("logs.trace_id = %q, want %q", logsTraceID, traceID)
	}

	// Failure injection: without the pending table the trace index write must
	// fail and roll back, so the database never holds an indexed trace whose
	// audit requirement was not recorded.
	stBroken := configTransactionTestStore(t)
	if _, err := stBroken.db.Exec(`DROP TABLE credential_mask_audit_pending`); err != nil {
		t.Fatalf("drop pending table: %v", err)
	}
	brokenPath := filepath.Join(dir, "broken.http")
	if err := os.WriteFile(brokenPath, []byte("# trajecta/v3\n"), 0o600); err != nil {
		t.Fatalf("write broken cassette: %v", err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta:    recordfile.MetaData{RequestID: "req_broken", Method: "POST", URL: "https://api.openai.com/v1/responses", StatusCode: 200, Time: base},
	}
	if _, err := stBroken.UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits(brokenPath, header, GroupingInfo{}, records); err == nil {
		t.Fatal("UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits() error = nil, want pending-table failure")
	}
	var logCount int
	if err := stBroken.db.QueryRow(`SELECT COUNT(*) FROM logs`).Scan(&logCount); err != nil {
		t.Fatalf("count logs after rollback: %v", err)
	}
	if logCount != 0 {
		t.Fatalf("logs rows after rollback = %d, want 0", logCount)
	}
	if got := finalMaskAuditCount(t, stBroken); got != 0 {
		t.Fatalf("final audit rows after rollback = %d, want 0", got)
	}
}

// TestProcessMaskAuditPendingBatchesMultipleTracesInOneTransaction exercises
// the background drain: one pass moves pending rows for several traces into the
// final table and its system events, preserving metadata and one notification
// per trace/rule, then clears only the rows it committed.
func TestProcessMaskAuditPendingBatchesMultipleTracesInOneTransaction(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	trace1, _ := seedPendingMaskAuditTrace(t, st, dir, "batch-1", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.alpha", Vendor: "VendorA", Kind: "api_key", Confidence: "high", Score: 90, Reasons: "a", Start: 1, End: 8, Original: "alpha-secret", StandIn: "alpha-fake"},
		{EventIndex: 1, Rule: "rule.beta", Vendor: "VendorB", Kind: "token", Confidence: "medium", Score: 50, Reasons: "b", Start: 9, End: 16, Original: "beta-secret", StandIn: "beta-fake"},
	}, base)
	trace2, _ := seedPendingMaskAuditTrace(t, st, dir, "batch-2", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.alpha", Vendor: "VendorA", Kind: "api_key", Confidence: "high", Score: 91, Reasons: "a2", Start: 2, End: 9, Original: "alpha-secret-2", StandIn: "alpha-fake-2"},
	}, base.Add(time.Minute))

	now := base.Add(time.Minute)
	result, err := st.ProcessMaskAuditPending(now, 16)
	if err != nil {
		t.Fatalf("ProcessMaskAuditPending() error = %v", err)
	}
	if result.Selected != 3 || result.Records != 3 || result.Traces != 2 || result.Written != 3 || result.Cleared != 3 || result.Failed != 0 {
		t.Fatalf("result = %+v, want selected=3 records=3 traces=2 written=3 cleared=3 failed=0", result)
	}
	if got := pendingMaskAuditCount(t, st); got != 0 {
		t.Fatalf("pending rows after drain = %d, want 0", got)
	}
	if got := finalMaskAuditCount(t, st); got != 3 {
		t.Fatalf("final audit rows after drain = %d, want 3", got)
	}

	page, err := st.ListCredentialMaskAudits(CredentialMaskAuditFilter{TraceID: trace1})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits(trace1) error = %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("trace1 audit rows = %d, want 2", page.Total)
	}
	byIndex := map[int]CredentialMaskAudit{}
	for _, item := range page.Items {
		byIndex[item.EventIndex] = item
	}
	if got := byIndex[0]; got.Rule != "rule.alpha" || got.Vendor != "VendorA" || got.Original != "alpha-secret" || got.StandIn != "alpha-fake" || !got.DetectedAt.Equal(base) {
		t.Fatalf("trace1 event 0 row = %+v", got)
	}
	if got := byIndex[1]; got.Rule != "rule.beta" || got.Original != "beta-secret" || got.StandIn != "beta-fake" || !got.DetectedAt.Equal(base) {
		t.Fatalf("trace1 event 1 row = %+v", got)
	}

	page2, err := st.ListCredentialMaskAudits(CredentialMaskAuditFilter{TraceID: trace2})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits(trace2) error = %v", err)
	}
	if page2.Total != 1 || page2.Items[0].Original != "alpha-secret-2" || !page2.Items[0].DetectedAt.Equal(base.Add(time.Minute)) {
		t.Fatalf("trace2 audit rows = %+v, want the original alpha-secret-2 at its own detected_at", page2)
	}

	alphaEvent, err := st.GetSystemEventByFingerprint("secretmask:rule:rule_alpha")
	if err != nil {
		t.Fatalf("GetSystemEventByFingerprint(rule.alpha) error = %v", err)
	}
	if alphaEvent.OccurrenceCount != 2 {
		t.Fatalf("rule.alpha occurrence_count = %d, want 2 (one per trace)", alphaEvent.OccurrenceCount)
	}
	if alphaEvent.TraceID != trace2 {
		t.Fatalf("rule.alpha trace_id = %q, want latest trace %q", alphaEvent.TraceID, trace2)
	}
	betaEvent, err := st.GetSystemEventByFingerprint("secretmask:rule:rule_beta")
	if err != nil {
		t.Fatalf("GetSystemEventByFingerprint(rule.beta) error = %v", err)
	}
	if betaEvent.OccurrenceCount != 1 || betaEvent.TraceID != trace1 {
		t.Fatalf("rule.beta event = %+v, want one occurrence on trace1", betaEvent)
	}
}

// TestProcessMaskAuditPendingBatchFailureKeepsPendingAndSchedulesRetry pins the
// failure path: a failed final write rolls the whole transaction back, leaves
// every pending row in place, records attempts and a future next_attempt_at with
// no final audit row, and the next pass before that time selects nothing.
func TestProcessMaskAuditPendingBatchFailureKeepsPendingAndSchedulesRetry(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	traceID, _ := seedPendingMaskAuditTrace(t, st, dir, "retry", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.retry", Vendor: "Vendor", Kind: "api_key", Original: "retry-secret", StandIn: "retry-fake"},
		{EventIndex: 1, Rule: "rule.retry", Vendor: "Vendor", Kind: "api_key", Original: "retry-secret-2", StandIn: "retry-fake-2"},
	}, base)

	// Fail the final write transaction by removing the table it must write its
	// notification into. Nothing in either table may change.
	if _, err := st.db.Exec(`DROP TABLE system_events`); err != nil {
		t.Fatalf("drop system_events: %v", err)
	}
	result, err := st.ProcessMaskAuditPending(base, 10)
	if err == nil {
		t.Fatal("ProcessMaskAuditPending() error = nil, want final-write failure")
	}
	if result.Selected != 2 || result.Written != 0 || result.Failed != 2 {
		t.Fatalf("result = %+v, want selected=2 written=0 failed=2", result)
	}
	if got := pendingMaskAuditCount(t, st); got != 2 {
		t.Fatalf("pending rows after failed batch = %d, want 2", got)
	}
	if got := finalMaskAuditCount(t, st); got != 0 {
		t.Fatalf("final audit rows after failed batch = %d, want 0", got)
	}
	var (
		attempts  int
		nextRaw   any
		lastError string
	)
	if err := st.db.QueryRow(`SELECT attempts, next_attempt_at, last_error FROM credential_mask_audit_pending WHERE trace_id = ? AND event_index = 0`, traceID).Scan(&attempts, &nextRaw, &lastError); err != nil {
		t.Fatalf("read retried pending row: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts after failed batch = %d, want 1", attempts)
	}
	next, err := timeParseNullableValue(nextRaw)
	if err != nil {
		t.Fatalf("parse next_attempt_at: %v", err)
	}
	if !next.Equal(base.Add(MaskAuditPendingBackoff(1))) {
		t.Fatalf("next_attempt_at = %s, want %s", next, base.Add(MaskAuditPendingBackoff(1)))
	}
	if lastError == "" {
		t.Fatal("last_error is empty, want the failed batch cause")
	}

	// Before the backoff elapses, the worker must not pick the rows again.
	early, err := st.ProcessMaskAuditPending(base.Add(time.Second), 10)
	if err != nil {
		t.Fatalf("early ProcessMaskAuditPending() error = %v", err)
	}
	if early.Selected != 0 {
		t.Fatalf("selected before backoff = %d, want 0", early.Selected)
	}
	if got := pendingMaskAuditCount(t, st); got != 2 {
		t.Fatalf("pending rows after early pass = %d, want 2", got)
	}
}

// TestProcessMaskAuditPendingCorruptRowBacksOffAndRecovers pins per-row failure
// isolation and recovery: a value that cannot be unsealed is skipped for this
// pass and backed off without blocking a healthy row, and once the row is
// repaired it drains on a later due pass.
func TestProcessMaskAuditPendingCorruptRowBacksOffAndRecovers(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	traceID, _ := seedPendingMaskAuditTrace(t, st, dir, "corrupt", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.corrupt", Original: "corrupt-secret", StandIn: "corrupt-fake"},
	}, base)

	// Make the stored value un-openable while leaving the metadata readable.
	if _, err := st.db.Exec(`UPDATE credential_mask_audit_pending SET original_value = ? WHERE trace_id = ? AND event_index = 0`, secretEnvelopeV2+"missing-key:AAAA", traceID); err != nil {
		t.Fatalf("corrupt pending original: %v", err)
	}
	result, err := st.ProcessMaskAuditPending(base, 10)
	if err != nil {
		t.Fatalf("ProcessMaskAuditPending(corrupt) error = %v", err)
	}
	if result.Selected != 1 || result.Failed != 1 || result.Written != 0 {
		t.Fatalf("corrupt pass result = %+v, want selected=1 failed=1 written=0", result)
	}
	if got := pendingMaskAuditCount(t, st); got != 1 {
		t.Fatalf("pending rows after corrupt pass = %d, want 1", got)
	}
	var attempts int
	if err := st.db.QueryRow(`SELECT attempts FROM credential_mask_audit_pending WHERE trace_id = ? AND event_index = 0`, traceID).Scan(&attempts); err != nil {
		t.Fatalf("read attempts: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts after corrupt pass = %d, want 1", attempts)
	}

	// A pass before the backoff delays it, and a due pass tries again.
	early, err := st.ProcessMaskAuditPending(base.Add(500*time.Millisecond), 10)
	if err != nil || early.Selected != 0 {
		t.Fatalf("early pass = %+v, err=%v, want selected=0", early, err)
	}
	second, err := st.ProcessMaskAuditPending(base.Add(MaskAuditPendingBackoff(1)+time.Millisecond), 10)
	if err != nil {
		t.Fatalf("second corrupt pass error = %v", err)
	}
	if second.Selected != 1 || second.Failed != 1 {
		t.Fatalf("second corrupt pass = %+v, want selected=1 failed=1", second)
	}
	if err := st.db.QueryRow(`SELECT attempts FROM credential_mask_audit_pending WHERE trace_id = ? AND event_index = 0`, traceID).Scan(&attempts); err != nil {
		t.Fatalf("read attempts after second pass: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("attempts after second corrupt pass = %d, want 2", attempts)
	}

	// Repair the stored value and let the next due pass write the final row.
	repaired, err := st.encryptMaskAuditValue("corrupt-secret")
	if err != nil {
		t.Fatalf("encrypt repaired original: %v", err)
	}
	if _, err := st.db.Exec(`UPDATE credential_mask_audit_pending SET original_value = ? WHERE trace_id = ? AND event_index = 0`, repaired, traceID); err != nil {
		t.Fatalf("repair pending original: %v", err)
	}
	recovered, err := st.ProcessMaskAuditPending(base.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("recovery ProcessMaskAuditPending() error = %v", err)
	}
	if recovered.Selected != 1 || recovered.Written != 1 || recovered.Cleared != 1 || recovered.Failed != 0 {
		t.Fatalf("recovery pass = %+v, want selected=1 written=1 cleared=1 failed=0", recovered)
	}
	page, err := st.ListCredentialMaskAudits(CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 1 || page.Items[0].Original != "corrupt-secret" || page.Items[0].StandIn != "corrupt-fake" {
		t.Fatalf("recovered audit rows = %+v, want the repaired pair", page)
	}
	if got := pendingMaskAuditCount(t, st); got != 0 {
		t.Fatalf("pending rows after recovery = %d, want 0", got)
	}
}

// TestApplyCredentialMaskAuditRecordsIsIdempotentForDuplicates pins the
// duplicate-consumption contract: settling the same pending row twice writes the
// audit row once and increments the rule notification only once, while a
// historical record with no pending row still writes its missing row.
func TestApplyCredentialMaskAuditRecordsIsIdempotentForDuplicates(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	traceID, _ := seedPendingMaskAuditTrace(t, st, dir, "duplicate", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.duplicate", Vendor: "Vendor", Kind: "api_key", Confidence: "high", Score: 80, Original: "dup-secret", StandIn: "dup-fake"},
	}, base)
	record := CredentialMaskAuditRecord{
		TraceID: traceID, EventIndex: 0, Rule: "rule.duplicate", Vendor: "Vendor", Kind: "api_key",
		Confidence: "high", Score: 80, Original: "dup-secret", StandIn: "dup-fake", DetectedAt: base,
	}

	first, err := st.ApplyCredentialMaskAuditRecords([]CredentialMaskAuditRecord{record})
	if err != nil {
		t.Fatalf("first ApplyCredentialMaskAuditRecords() error = %v", err)
	}
	if first.Written != 1 || first.PendingCleared != 1 || first.Duplicates != 0 {
		t.Fatalf("first apply = %+v, want written=1 pending_cleared=1 duplicates=0", first)
	}
	second, err := st.ApplyCredentialMaskAuditRecords([]CredentialMaskAuditRecord{record})
	if err != nil {
		t.Fatalf("second ApplyCredentialMaskAuditRecords() error = %v", err)
	}
	if second.Written != 0 || second.Duplicates != 1 || second.PendingCleared != 0 {
		t.Fatalf("duplicate apply = %+v, want written=0 duplicates=1 pending_cleared=0", second)
	}
	if got := finalMaskAuditCount(t, st); got != 1 {
		t.Fatalf("final audit rows = %d, want 1", got)
	}
	event, err := st.GetSystemEventByFingerprint("secretmask:rule:rule_duplicate")
	if err != nil {
		t.Fatalf("GetSystemEventByFingerprint() error = %v", err)
	}
	if event.OccurrenceCount != 1 {
		t.Fatalf("occurrence_count after duplicate = %d, want 1", event.OccurrenceCount)
	}

	// Historical event backlog: no pending row and no final row still writes.
	legacy := CredentialMaskAuditRecord{
		TraceID: "trace-legacy", EventIndex: 0, Rule: "rule.legacy", Vendor: "Vendor", Kind: "api_key",
		Original: "legacy-secret", StandIn: "legacy-fake",
	}
	legacyResult, err := st.ApplyCredentialMaskAuditRecords([]CredentialMaskAuditRecord{legacy})
	if err != nil {
		t.Fatalf("legacy ApplyCredentialMaskAuditRecords() error = %v", err)
	}
	if legacyResult.Written != 1 || legacyResult.PendingCleared != 0 {
		t.Fatalf("legacy apply = %+v, want written=1 pending_cleared=0", legacyResult)
	}
	if got := finalMaskAuditCount(t, st); got != 2 {
		t.Fatalf("final audit rows after legacy write = %d, want 2", got)
	}
}

// TestPendingMaskAuditClearedByRequestCleanup pins that deleting a trace removes
// its pending audit rows with it, so the worker cannot later resurrect an audit
// row for a trace the operator deleted.
func TestPendingMaskAuditClearedByRequestCleanup(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	traceID, _ := seedPendingMaskAuditTrace(t, st, dir, "cleanup", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.cleanup", Original: "cleanup-secret", StandIn: "cleanup-fake"},
	}, base)
	if got := pendingMaskAuditCount(t, st); got != 1 {
		t.Fatalf("pending rows before cleanup = %d, want 1", got)
	}
	result, err := st.ApplyRequestCleanup(RequestCleanupFilter{TraceIDs: []string{traceID}}, RequestCleanupApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyRequestCleanup() error = %v", err)
	}
	if result.DeletedDerived["credential_mask_audit_pending"] != 1 {
		t.Fatalf("deleted_derived[credential_mask_audit_pending] = %d, want 1 (map %+v)", result.DeletedDerived["credential_mask_audit_pending"], result.DeletedDerived)
	}
	if got := pendingMaskAuditCount(t, st); got != 0 {
		t.Fatalf("pending rows after cleanup = %d, want 0", got)
	}
	if got := finalMaskAuditCount(t, st); got != 0 {
		t.Fatalf("final audit rows after cleanup = %d, want 0", got)
	}
}

// TestEnsureCredentialMaskAuditPendingSchemaCreatesTableAndIndex exercises the
// auto-migrate ensure hook and the SQLite startup schema shape used by tests.
func TestEnsureCredentialMaskAuditPendingSchemaCreatesTableAndIndex(t *testing.T) {
	st := configTransactionTestStore(t)
	if _, err := st.db.Exec(`DROP TABLE credential_mask_audit_pending`); err != nil {
		t.Fatalf("drop credential_mask_audit_pending: %v", err)
	}
	if err := st.ensureCredentialMaskAuditPendingSchema(); err != nil {
		t.Fatalf("ensureCredentialMaskAuditPendingSchema() error = %v", err)
	}
	var tableExists, indexExists bool
	if err := st.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'credential_mask_audit_pending')`).Scan(&tableExists); err != nil {
		t.Fatalf("check table: %v", err)
	}
	if !tableExists {
		t.Fatal("ensureCredentialMaskAuditPendingSchema() did not create the table")
	}
	if err := st.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'credentialmaskauditpending_created_at')`).Scan(&indexExists); err != nil {
		t.Fatalf("check index: %v", err)
	}
	if !indexExists {
		t.Fatal("ensureCredentialMaskAuditPendingSchema() did not create the due-scan index")
	}
}

// TestRotateLocalSecretKeyReencryptsPendingMaskAudits pins that a pending row
// that survived a crash stays readable after the local key is rotated: the
// rotation transaction re-seals both final and pending audit values, so the
// pending worker can settle it with the new key.
func TestRotateLocalSecretKeyReencryptsPendingMaskAudits(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	traceID, _ := seedPendingMaskAuditTrace(t, st, dir, "rotate", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.rotate", Vendor: "Vendor", Kind: "api_key", Original: "rotate-secret", StandIn: "rotate-fake"},
	}, base)
	if _, err := st.RotateLocalSecretKey(); err != nil {
		t.Fatalf("RotateLocalSecretKey() error = %v", err)
	}
	result, err := st.ProcessMaskAuditPending(base, 10)
	if err != nil {
		t.Fatalf("ProcessMaskAuditPending() after rotation error = %v", err)
	}
	if result.Written != 1 || result.Failed != 0 {
		t.Fatalf("pending pass after rotation = %+v, want written=1 failed=0", result)
	}
	page, err := st.ListCredentialMaskAudits(CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 1 || page.Items[0].Original != "rotate-secret" || page.Items[0].StandIn != "rotate-fake" {
		t.Fatalf("audit rows after rotation = %+v, want the original pair", page)
	}
}

// TestDeleteCredentialMaskAuditsClearsPendingRows pins that purging audit rows
// (for example `db secret-mapping prune --purge-audits`) also clears the
// matching pending rows, so the worker cannot later resurrect a purged audit.
func TestDeleteCredentialMaskAuditsClearsPendingRows(t *testing.T) {
	st := configTransactionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	traceID, _ := seedPendingMaskAuditTrace(t, st, dir, "purge", []CredentialMaskAuditRecord{
		{EventIndex: 0, Rule: "rule.purge", Original: "purge-secret", StandIn: "purge-fake"},
	}, base)
	deleted, err := st.DeleteCredentialMaskAudits(CredentialMaskAuditFilter{TraceID: traceID, Rule: "rule.purge"})
	if err != nil {
		t.Fatalf("DeleteCredentialMaskAudits() error = %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted final rows = %d, want 0 (only a pending row existed)", deleted)
	}
	if got := pendingMaskAuditCount(t, st); got != 0 {
		t.Fatalf("pending rows after purge = %d, want 0", got)
	}
	result, err := st.ProcessMaskAuditPending(base, 10)
	if err != nil {
		t.Fatalf("ProcessMaskAuditPending() error = %v", err)
	}
	if result.Selected != 0 {
		t.Fatalf("pending selected after purge = %d, want 0", result.Selected)
	}
	if got := finalMaskAuditCount(t, st); got != 0 {
		t.Fatalf("final audit rows after purge = %d, want 0", got)
	}
}

// TestMaskAuditPendingBackoffIsCapped pins the retry pace the worker relies on:
// the delay grows exponentially but never exceeds the five-minute cap, so a
// permanently failing row is retried rarely instead of spinning.
func TestMaskAuditPendingBackoffIsCapped(t *testing.T) {
	if got := MaskAuditPendingBackoff(1); got != 2*time.Second {
		t.Fatalf("backoff(1) = %s, want 2s", got)
	}
	if got := MaskAuditPendingBackoff(2); got != 4*time.Second {
		t.Fatalf("backoff(2) = %s, want 4s", got)
	}
	if got := MaskAuditPendingBackoff(100); got != 5*time.Minute {
		t.Fatalf("backoff(100) = %s, want the 5m cap", got)
	}
	previous := time.Duration(0)
	for attempts := 1; attempts <= 12; attempts++ {
		delay := MaskAuditPendingBackoff(attempts)
		if delay < previous {
			t.Fatalf("backoff(%d) = %s is smaller than backoff(%d) = %s", attempts, delay, attempts-1, previous)
		}
		if delay > 5*time.Minute {
			t.Fatalf("backoff(%d) = %s exceeds the cap", attempts, delay)
		}
		previous = delay
	}
}
