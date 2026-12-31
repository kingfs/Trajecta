package recorder

import (
	"context"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func waitForMaskAuditPendingDrain(t *testing.T, st *store.Store, traceID string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		page, err := st.ListCredentialMaskAudits(store.CredentialMaskAuditFilter{TraceID: traceID})
		if err == nil && page.Total == 1 {
			return
		}
		if time.Now().After(deadline) {
			if err != nil {
				t.Fatalf("ListCredentialMaskAudits() error = %v", err)
			}
			t.Fatalf("mask audit row for trace %s was not written within %s (rows=%d)", traceID, timeout, page.Total)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestMaskAuditPendingLedgerSurvivesLostEventAndRestart pins the end-to-end
// durability contract: UpdateLogFile commits the trace index and pending row
// together, the published event is never delivered (simulating broker loss or a
// consumer that died), and a new process over the same database drains the
// backlog with the pending worker.
func TestMaskAuditPendingLedgerSurvivesLostEventAndRestart(t *testing.T) {
	dir := t.TempDir()
	st1, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}

	bus := &fakeEventBus{}
	rec1 := New(dir, false, st1)
	rec1.SetEventBus(bus)
	info := prepareMaskAuditRecording(t, rec1)
	if err := rec1.UpdateLogFile(info); err != nil {
		t.Fatalf("UpdateLogFile() error = %v", err)
	}
	traceID := traceIDForRecording(t, st1, info)

	if published := bus.publishedEvents(); len(published) != 1 {
		t.Fatalf("published events = %d, want 1", len(published))
	}
	// The event was accepted by the broker but never consumed: only the pending
	// ledger and the trace index exist.
	if pending, err := st1.MaskAuditPendingCount(); err != nil || pending != 1 {
		t.Fatalf("MaskAuditPendingCount() = %d, err=%v, want 1", pending, err)
	}
	page, err := st1.ListCredentialMaskAudits(store.CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 0 {
		t.Fatalf("audit rows before drain = %d, want 0", page.Total)
	}

	// Simulate a process restart: close the first store and reopen the same
	// on-disk database from a fresh Recorder.
	if err := st1.Close(); err != nil {
		t.Fatalf("st1.Close() error = %v", err)
	}
	st2, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() reopen error = %v", err)
	}
	defer st2.Close()
	rec2 := New(dir, false, st2)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- rec2.RunMaskAuditPendingWorkerWithOptions(ctx, discardLogger(), MaskAuditPendingOptions{
			Interval:          5 * time.Millisecond,
			BatchSize:         10,
			MaxBatchesPerTick: 2,
		})
	}()

	waitForMaskAuditPendingDrain(t, st2, traceID, 2*time.Second)
	if pending, err := st2.MaskAuditPendingCount(); err != nil || pending != 0 {
		t.Fatalf("MaskAuditPendingCount() after drain = %d, err=%v, want 0", pending, err)
	}
	assertMaskAuditRow(t, st2, traceID, maskAuditTestOriginal, maskAuditTestStandIn)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunMaskAuditPendingWorkerWithOptions() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending worker did not exit after cancel")
	}

	stats := rec2.FinalizeStats()
	if stats.MaskAuditBatches < 1 || stats.MaskAuditRecords != 1 || stats.MaskAuditPending != 0 {
		t.Fatalf("finalize stats after drain = %+v, want batches>=1 records=1 pending=0", stats)
	}
	if pending := rec2.MaskAuditPendingStats(); pending.Failures != 0 || pending.Retries != 0 {
		t.Fatalf("pending stats after clean drain = %+v, want no failures or retries", pending)
	}
}

// TestMaskAuditEventRedeliveryAfterPendingDrainIsIdempotent pins that the event
// consumer and the pending worker can settle the same rows in either order: once
// the pending worker wrote the audit row, a redelivered mask.audit event neither
// duplicates the row nor increments the rule notification again.
func TestMaskAuditEventRedeliveryAfterPendingDrainIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	bus := &fakeEventBus{}
	rec := New(dir, false, st)
	rec.SetEventBus(bus)
	info := prepareMaskAuditRecording(t, rec)
	if err := rec.UpdateLogFile(info); err != nil {
		t.Fatalf("UpdateLogFile() error = %v", err)
	}
	traceID := traceIDForRecording(t, st, info)
	published := bus.publishedEvents()
	if len(published) != 1 {
		t.Fatalf("published events = %d, want 1", len(published))
	}

	// The pending worker wins the race first.
	result, err := rec.ProcessMaskAuditPendingOnce(time.Now(), 10)
	if err != nil {
		t.Fatalf("ProcessMaskAuditPendingOnce() error = %v", err)
	}
	if result.Written != 1 || result.Cleared != 1 {
		t.Fatalf("pending pass result = %+v, want written=1 cleared=1", result)
	}
	assertMaskAuditRow(t, st, traceID, maskAuditTestOriginal, maskAuditTestStandIn)
	before, err := st.GetSystemEventByFingerprint("secretmask:rule:test_secret")
	if err != nil {
		t.Fatalf("GetSystemEventByFingerprint() error = %v", err)
	}
	if before.OccurrenceCount != 1 {
		t.Fatalf("occurrence_count after pending drain = %d, want 1", before.OccurrenceCount)
	}

	// The redelivered event arrives afterwards and must be a no-op.
	for i := 0; i < 2; i++ {
		if err := rec.HandleMaskAuditEvent(context.Background(), published[0].event); err != nil {
			t.Fatalf("HandleMaskAuditEvent(redelivery %d) error = %v", i+1, err)
		}
	}
	page, err := st.ListCredentialMaskAudits(store.CredentialMaskAuditFilter{TraceID: traceID})
	if err != nil {
		t.Fatalf("ListCredentialMaskAudits() error = %v", err)
	}
	if page.Total != 1 {
		t.Fatalf("audit rows after redelivery = %d, want 1", page.Total)
	}
	after, err := st.GetSystemEventByFingerprint("secretmask:rule:test_secret")
	if err != nil {
		t.Fatalf("GetSystemEventByFingerprint() error = %v", err)
	}
	if after.OccurrenceCount != 1 {
		t.Fatalf("occurrence_count after redelivery = %d, want 1", after.OccurrenceCount)
	}
	if pending, err := st.MaskAuditPendingCount(); err != nil || pending != 0 {
		t.Fatalf("MaskAuditPendingCount() = %d, err=%v, want 0", pending, err)
	}
}

// TestProcessMaskAuditPendingOnceHonorsBatchSize pins the bounded pass: a
// backlog larger than one pass is split across passes instead of written in one
// unbounded transaction.
func TestProcessMaskAuditPendingOnceHonorsBatchSize(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	bus := &fakeEventBus{}
	rec := New(dir, false, st)
	rec.SetEventBus(bus)
	var traceIDs []string
	for i := 0; i < 3; i++ {
		info := prepareMaskAuditRecording(t, rec)
		info.Header.Meta.RequestID = "req-batch-" + string(rune('a'+i))
		if err := rec.UpdateLogFile(info); err != nil {
			t.Fatalf("UpdateLogFile(%d) error = %v", i, err)
		}
		traceIDs = append(traceIDs, traceIDForRecording(t, st, info))
	}
	if pending, err := st.MaskAuditPendingCount(); err != nil || pending != 3 {
		t.Fatalf("MaskAuditPendingCount() = %d, err=%v, want 3", pending, err)
	}

	first, err := rec.ProcessMaskAuditPendingOnce(time.Now(), 2)
	if err != nil {
		t.Fatalf("first pass error = %v", err)
	}
	if first.Selected != 2 || first.Written != 2 {
		t.Fatalf("first pass = %+v, want selected=2 written=2", first)
	}
	if pending, err := st.MaskAuditPendingCount(); err != nil || pending != 1 {
		t.Fatalf("pending after first pass = %d, err=%v, want 1", pending, err)
	}
	second, err := rec.ProcessMaskAuditPendingOnce(time.Now(), 2)
	if err != nil {
		t.Fatalf("second pass error = %v", err)
	}
	if second.Selected != 1 || second.Written != 1 {
		t.Fatalf("second pass = %+v, want selected=1 written=1", second)
	}
	for _, traceID := range traceIDs {
		assertMaskAuditRow(t, st, traceID, maskAuditTestOriginal, maskAuditTestStandIn)
	}
	stats := rec.FinalizeStats()
	if stats.MaskAuditBatches != 2 || stats.MaskAuditRecords != 3 || stats.MaskAuditPending != 0 {
		t.Fatalf("finalize stats = %+v, want batches=2 records=3 pending=0", stats)
	}
}
