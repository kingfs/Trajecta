package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// A partially failed retention run reports the failed removal, keeps the
// affected rows (so the cassette path is not lost), and a rerun after fixing
// the filesystem finishes the cleanup.
func TestDBCleanupRetentionPartialFailureReportsAndRerunFinishes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	lockedDir := filepath.Join(dir, "locked")
	if err := os.MkdirAll(lockedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(locked) error = %v", err)
	}
	firstPath := writeDBCleanupCLILog(t, st, dir, "retention-partial-first.http", "sess-retention", 200, base.Add(-48*time.Hour))
	secondPath := writeDBCleanupCLILog(t, st, lockedDir, "retention-partial-second.http", "sess-retention", 200, base.Add(-47*time.Hour))
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := os.Chmod(lockedDir, 0o555); err != nil {
		t.Fatalf("Chmod(locked) error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockedDir, 0o755) })
	before := base.Add(-24 * time.Hour).Format(time.RFC3339)

	var failedOut bytes.Buffer
	code, wrote, err := runDBCleanupRetentionWithOptions(dbCleanupRetentionOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &failedOut,
		before:     before,
		apply:      true,
	})
	if err != nil || code != 1 || !wrote {
		t.Fatalf("partial run code=%d wrote=%v err=%v output=%s", code, wrote, err, failedOut.String())
	}
	var failedEnv Envelope
	if err := json.Unmarshal(failedOut.Bytes(), &failedEnv); err != nil {
		t.Fatalf("json.Unmarshal() error = %v; output=%s", err, failedOut.String())
	}
	if failedEnv.OK {
		t.Fatalf("partial run envelope ok = true, want false; output=%s", failedOut.String())
	}
	partial, ok := failedEnv.Result.(map[string]any)
	if !ok {
		t.Fatalf("partial result = %#v, want a map", failedEnv.Result)
	}
	// The CLI uses the default batch size, so both expired rows are in the same
	// batch: the already-unlinked cassette is reported, but no row is deleted
	// because the batch's removal failed.
	if deletedLogs, _ := partial["deleted_logs"].(float64); deletedLogs != 0 {
		t.Fatalf("partial result = %#v, want no row deleted from the failed batch", partial)
	}
	if deletedCassettes, _ := partial["deleted_cassettes"].(float64); deletedCassettes != 1 {
		t.Fatalf("partial result = %#v, want one cassette unlinked before the failure", partial)
	}
	failedRemovals, _ := partial["failed_removals"].([]any)
	if len(failedRemovals) != 1 {
		t.Fatalf("failed_removals = %#v, want one failed cassette", partial["failed_removals"])
	}
	if len(failedEnv.Warnings) == 0 || !strings.Contains(strings.Join(failedEnv.Warnings, " "), "left in place") {
		t.Fatalf("warnings = %v, want the rerun guidance", failedEnv.Warnings)
	}
	if fileExists(firstPath) {
		t.Fatal("first cassette survived its completed batch")
	}
	if !fileExists(secondPath) {
		t.Fatal("locked cassette disappeared despite the removal failure")
	}
	if got := dbCleanupConfigLogCount(t, dbPath); got != 2 {
		t.Fatalf("logs after partial run = %d, want 2 (the failed batch kept both rows)", got)
	}

	if err := os.Chmod(lockedDir, 0o755); err != nil {
		t.Fatalf("Chmod(locked restore) error = %v", err)
	}
	var rerunOut bytes.Buffer
	code, wrote, err = runDBCleanupRetentionWithOptions(dbCleanupRetentionOptions{
		configPath: configPath,
		format:     "json",
		stdout:     &rerunOut,
		before:     before,
		apply:      true,
	})
	if err != nil || code != 0 || !wrote {
		t.Fatalf("rerun code=%d wrote=%v err=%v output=%s", code, wrote, err, rerunOut.String())
	}
	rerun := dbCleanupEnvelopeResult(t, rerunOut.Bytes())
	if rerun["deleted_logs"].(float64) != 2 || rerun["deleted_cassettes"].(float64) != 1 {
		t.Fatalf("rerun result = %#v, want the remaining batch deleted", rerun)
	}
	if fileExists(secondPath) {
		t.Fatal("second cassette survived the rerun")
	}
	if got := dbCleanupConfigLogCount(t, dbPath); got != 0 {
		t.Fatalf("logs after rerun = %d, want 0", got)
	}
}
