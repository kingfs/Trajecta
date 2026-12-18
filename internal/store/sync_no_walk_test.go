package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TestSyncNoFullWalk pins the manual-reconcile contract: opening a store does
// not walk the vault or index files by itself. A cassette that appears on disk
// stays unindexed until an explicit Sync or reconcile runs; serve schedules its
// background Sync separately.
func TestSyncNoFullWalk(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = "no-walk"
	header.Meta.Time = time.Now().UTC()
	path := filepath.Join(st.OutputDir(), "no-walk.http")
	writeBackfillCassetteForTest(t, path, header)

	time.Sleep(150 * time.Millisecond)
	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE request_id = ?`, "no-walk").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("background indexing found %d rows before Sync; opening the store must not walk the vault", count)
	}

	report, err := st.ReconcileCassettes(time.Time{}, true)
	if err != nil {
		t.Fatalf("ReconcileCassettes(dry) error = %v", err)
	}
	if report.Added != 1 {
		t.Fatalf("dry reconcile added = %d, want 1", report.Added)
	}
	if _, err := st.ReconcileCassettes(time.Time{}, false); err != nil {
		t.Fatalf("ReconcileCassettes(apply) error = %v", err)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE request_id = ?`, "no-walk").Scan(&count); err != nil {
		t.Fatalf("count after sync: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows after explicit reconcile = %d, want 1", count)
	}
}
