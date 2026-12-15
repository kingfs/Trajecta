package cli

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestDBCleanupRetentionSQLiteDryRunThenApply(t *testing.T) {
	dir := t.TempDir()
	configPath := writeDBCleanupCLIConfig(t, dir)
	dbPath := filepath.Join(dir, "trace_index.sqlite3")
	st, err := store.NewWithDatabase(dir, "sqlite", dbPath, 1, 1)
	if err != nil {
		t.Fatalf("store.NewWithDatabase() error = %v", err)
	}
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	oldPath := writeDBCleanupCLILog(t, st, dir, "retention-old.http", "sess-retention", 200, base.Add(-48*time.Hour))
	newPath := writeDBCleanupCLILog(t, st, dir, "retention-new.http", "sess-retention", 200, base.Add(-time.Hour))
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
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
	dry := dbCleanupEnvelopeResult(t, dryOut.Bytes())
	if dry["dry_run"] != true || dry["traces"].(float64) != 1 || dry["cassettes"].(float64) != 1 {
		t.Fatalf("dry run result = %#v", dry)
	}
	if !fileExists(oldPath) || !fileExists(newPath) {
		t.Fatal("dry run removed a cassette file")
	}
	if got := dbCleanupConfigLogCount(t, dbPath); got != 2 {
		t.Fatalf("logs after dry run = %d, want 2", got)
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
	applied := dbCleanupEnvelopeResult(t, applyOut.Bytes())
	if applied["dry_run"] != false || applied["deleted_logs"].(float64) != 1 ||
		applied["deleted_cassettes"].(float64) != 1 {
		t.Fatalf("apply result = %#v", applied)
	}
	if fileExists(oldPath) {
		t.Fatal("the expired cassette survived an applied run")
	}
	if !fileExists(newPath) {
		t.Fatal("the unexpired cassette was removed")
	}
	if got := dbCleanupConfigLogCount(t, dbPath); got != 1 {
		t.Fatalf("logs after apply = %d, want 1", got)
	}
}

func TestDBCleanupRetentionFlagValidation(t *testing.T) {
	cases := []dbCleanupRetentionOptions{
		{apply: true, dryRun: true},
		{days: -1},
	}
	for _, opts := range cases {
		code, wrote, err := runDBCleanupRetentionWithOptions(opts)
		if code != 0 || wrote {
			t.Fatalf("runDBCleanupRetentionWithOptions(%+v) = code=%d wrote=%v, want no result", opts, code, wrote)
		}
		var exit ExitError
		if !errors.As(err, &exit) || exit.code != ExitCodeUsage {
			t.Fatalf("err = %v, want an exit-3 usage error", err)
		}
	}
	if _, err := retentionCutoff(dbCleanupRetentionOptions{}, 0); err == nil {
		t.Fatal("retentionCutoff() with no window = nil error, want usage error")
	}
}
