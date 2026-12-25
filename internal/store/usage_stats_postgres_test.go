package store

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

// TestPostgresUsageStatsMatchSQLite pins the SQLite and Postgres aggregation
// paths to the same answer.
//
// The usage queries are ordinary aggregate SQL, except the per-group p95 pass
// which relies on window functions plus integer rank arithmetic. That
// arithmetic must agree across both drivers (Postgres bigint division and
// SQLite integer division both truncate), and the shared WHERE clause must
// treat client-visible rows, case-insensitive filters, success, tokens and
// positive latency samples identically. The Postgres half is skipped unless
// TRAJECTA_TEST_POSTGRES_DSN points at a disposable test database; it needs no
// network beyond that local database.
func TestPostgresUsageStatsMatchSQLite(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}

	marker := fmt.Sprintf("usagepg%d", time.Now().UTC().UnixNano())
	anchor := time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)
	rows := usagePostgresFixture(marker, anchor)

	sqliteDir := t.TempDir()
	sqliteStore, err := newSQLiteTestStore(sqliteDir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = sqliteStore.Close() })
	seedUsageRows(t, sqliteStore, sqliteDir, rows)

	postgresDir := t.TempDir()
	postgresStore, err := NewWithDatabaseOptions(postgresDir, "postgres", dsn, 4, 4, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("NewWithDatabaseOptions(postgres) error = %v", err)
	}
	t.Cleanup(func() {
		if err := postgresStore.Close(); err != nil {
			t.Logf("Close(postgres store) error = %v", err)
		}
	})
	if postgresStore.driver != "postgres" {
		t.Fatalf("postgres store driver = %q", postgresStore.driver)
	}
	seedUsageRows(t, postgresStore, postgresDir, rows)

	sorts := []string{"requests", "tokens", "failures", "latency", "unknown"}
	dimensions := []UsageDimension{UsageDimensionEndpoint, UsageDimensionModel, UsageDimensionProvider}
	for _, dimension := range dimensions {
		for _, sortKey := range sorts {
			name := fmt.Sprintf("%s/%s", dimension, sortKey)
			t.Run(name, func(t *testing.T) {
				opts := UsageStatsOptions{
					Dimension:   dimension,
					Since:       anchor.Add(-24 * time.Hour),
					Anchor:      anchor,
					BucketSize:  time.Hour,
					BucketCount: 6,
					Location:    time.UTC,
					Model:       marker,
					Sort:        sortKey,
					Page:        1,
					PageSize:    2,
				}
				sqliteResult, err := sqliteStore.UsageStats(opts)
				if err != nil {
					t.Fatalf("UsageStats(sqlite) error = %v", err)
				}
				postgresResult, err := postgresStore.UsageStats(opts)
				if err != nil {
					t.Fatalf("UsageStats(postgres) error = %v", err)
				}
				// Sampling instants are wall-clock values taken by each read.
				sqliteResult.Summary.RatesSampledAt = time.Time{}
				postgresResult.Summary.RatesSampledAt = time.Time{}
				if !reflect.DeepEqual(sqliteResult, postgresResult) {
					t.Fatalf("usage stats differ between SQLite and Postgres:\nsqlite:   %+v\npostgres: %+v", sqliteResult, postgresResult)
				}
			})
		}
	}
}

func usagePostgresFixture(marker string, anchor time.Time) []usageTestRow {
	modelA := marker + "-model-a"
	modelB := marker + "-model-b"
	rows := []usageTestRow{
		{requestID: marker + "-1", at: anchor.Add(-time.Hour), endpoint: "/v1/" + marker + "/chat", provider: marker + "-openai", model: modelA, status: 200, tokens: 100, ttftMs: 100, durationMs: 500, exchangeKind: "entry"},
		{requestID: marker + "-2", at: anchor.Add(-time.Hour).Add(time.Second), endpoint: "/v1/" + marker + "/chat", provider: marker + "-openai", model: modelA, status: 500, errorText: "upstream", tokens: 50, exchangeKind: "entry"},
		{requestID: marker + "-3", at: anchor.Add(-time.Hour).Add(2 * time.Second), endpoint: "/v1/" + marker + "/chat", provider: marker + "-OpenAI", model: strings.ToUpper(modelA), status: 200, tokens: 30, ttftMs: 300, durationMs: 900, exchangeKind: "proxy"},
		{requestID: marker + "-4", at: anchor.Add(-2 * time.Hour), endpoint: "/v1/" + marker + "/messages", provider: marker + "-anthropic", model: modelB, status: 200, tokens: 200, ttftMs: 200, durationMs: 1500, exchangeKind: "entry"},
		{requestID: marker + "-5", at: anchor.Add(-2 * time.Hour).Add(time.Second), endpoint: "/v1/" + marker + "/messages", provider: marker + "-anthropic", model: modelB, status: 200, errorText: "stream broke", tokens: 10, ttftMs: 50, durationMs: 300, exchangeKind: "entry"},
		{requestID: marker + "-6", at: anchor.Add(-2 * time.Hour).Add(2 * time.Second), endpoint: "/v1/" + marker + "/messages", provider: marker + "-anthropic", model: modelB, status: 200, exchangeKind: "entry"},
		{requestID: marker + "-7", at: anchor.Add(-3 * time.Hour), endpoint: "/v1/" + marker + "/responses", provider: marker + "-openai", model: modelB, status: 200, tokens: 400, ttftMs: 400, durationMs: 1000, exchangeKind: "entry"},
		// Local Responses child: excluded from every aggregate.
		{requestID: marker + "-8", at: anchor.Add(-3 * time.Hour), endpoint: "/v1/" + marker + "/responses", provider: marker + "-openai", model: modelA, status: 200, tokens: 5000, ttftMs: 5000, durationMs: 5000, exchangeKind: "model"},
	}
	return rows
}
