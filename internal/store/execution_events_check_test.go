package store

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

func TestExecutionEventsCleanupAndCheck(t *testing.T) {
	cases := map[string]string{
		"model_call_started": "started",
		"auto_triggered":     "started",
		"started":            "started",
		"in_progress":        "in_progress",
		"completed":          "completed",
		"failed":             "failed",
		"skipped":            "skipped",
		"mystery":            "failed",
	}
	for input, want := range cases {
		if got := NormalizeExecutionEventStatus(input); got != want {
			t.Fatalf("NormalizeExecutionEventStatus(%q) = %q, want %q", input, got, want)
		}
	}

	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("skipped: set TRAJECTA_TEST_POSTGRES_DSN to verify the CHECK constraint")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres): %v", err)
	}
	st, err := NewWithDatabaseOptions(t.TempDir(), "postgres", dsn, 2, 2, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("open postgres store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// The migration cleaned the historical values before adding the constraint;
	// a new value outside the vocabulary must be rejected.
	if _, err := st.db.ExecContext(context.Background(),
		`INSERT INTO execution_events (id, event_type, phase, status, occurred_at) VALUES ('exev_bad', 'response.request', 'request', 'mystery', now())`); err == nil {
		t.Fatal("CHECK constraint accepted an out-of-vocabulary status")
	}
}
