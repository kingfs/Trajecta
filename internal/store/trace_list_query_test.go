package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// writeKeysetTrace seeds one indexed trace at an explicit recorded_at so the
// keyset walk can exercise ties and filters deterministically.
func writeKeysetTrace(t *testing.T, st *Store, dir, name, model string, recorded time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name+".http")
	if err := os.WriteFile(path, []byte("# trajecta/v3\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", name, err)
	}
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = "req_" + name
	header.Meta.Time = recorded
	header.Meta.Method = "POST"
	header.Meta.URL = "https://api.openai.com/v1/chat/completions"
	header.Meta.Provider = "openai"
	header.Meta.Model = model
	header.Meta.StatusCode = 200
	header.Meta.DurationMs = 10
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", name, err)
	}
	return traceID
}

func TestListPageAfterKeysetWalk(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	seeded := make(map[string]bool, 6)
	for index := 0; index < 6; index++ {
		recorded := base.Add(time.Duration(index) * time.Minute)
		if index == 3 {
			recorded = base.Add(2 * time.Minute) // same timestamp as index 2
		}
		seeded[writeKeysetTrace(t, st, dir, fmt.Sprintf("keyset-%d", index), "gpt-4o", recorded)] = true
	}

	seen := make(map[string]bool, len(seeded))
	var cursor TraceCursor
	var previous time.Time
	for attempt := 0; attempt < len(seeded)+1; attempt++ {
		page, err := st.ListPageAfter(2, ListFilter{}, cursor)
		if err != nil {
			t.Fatalf("ListPageAfter(page %d) error = %v", attempt, err)
		}
		if page.Total != len(seeded) || page.Page != 1 || page.PageSize != 2 || page.TotalPages != 3 {
			t.Fatalf("page %d metadata = %+v, want total %d, page 1/2, 3 total pages", attempt, page, len(seeded))
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate trace %s across keyset pages", item.ID)
			}
			if !seeded[item.ID] {
				t.Fatalf("keyset page returned unknown trace %s", item.ID)
			}
			if !previous.IsZero() && item.Header.Meta.Time.After(previous) {
				t.Fatalf("keyset page order moved forward: %v after %v", item.Header.Meta.Time, previous)
			}
			previous = item.Header.Meta.Time
			seen[item.ID] = true
		}
		if !page.HasMore {
			break
		}
		if len(page.Items) != 2 {
			t.Fatalf("HasMore with %d items, want a full page", len(page.Items))
		}
		last := page.Items[len(page.Items)-1]
		cursor = TraceCursor{RecordedAt: last.Header.Meta.Time, TraceID: last.ID}
	}
	if len(seen) != len(seeded) {
		t.Fatalf("keyset walk saw %d traces, want %d", len(seen), len(seeded))
	}
}

func TestListPageAfterKeysetKeepsFilterTotal(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	for index := 0; index < 3; index++ {
		writeKeysetTrace(t, st, dir, fmt.Sprintf("gpt-%d", index), "gpt-4o", base.Add(time.Duration(index)*time.Minute))
	}
	for index := 0; index < 2; index++ {
		writeKeysetTrace(t, st, dir, fmt.Sprintf("claude-%d", index), "claude-4", base.Add(time.Duration(index)*time.Minute))
	}

	filter := ListFilter{Model: "gpt-4o"}
	first, err := st.ListPageAfter(2, filter, TraceCursor{})
	if err != nil {
		t.Fatalf("ListPageAfter(first) error = %v", err)
	}
	if first.Total != 3 || first.TotalPages != 2 || len(first.Items) != 2 {
		t.Fatalf("first page = %+v, want 2 of 3 filtered items", first)
	}
	last := first.Items[len(first.Items)-1]
	second, err := st.ListPageAfter(2, filter, TraceCursor{RecordedAt: last.Header.Meta.Time, TraceID: last.ID})
	if err != nil {
		t.Fatalf("ListPageAfter(second) error = %v", err)
	}
	if second.Total != 3 || second.TotalPages != 2 || len(second.Items) != 1 {
		t.Fatalf("second page = %+v, want the remaining filtered item", second)
	}
	if second.Items[0].ID == last.ID || second.Items[0].Header.Meta.Model != "gpt-4o" {
		t.Fatalf("second page item = %+v, want a different gpt-4o trace", second.Items[0])
	}
}

// TestTraceKeysetPredicateRendersPostgresPlaceholders catches the regression
// that broke the cursor API on Postgres without requiring a database: the
// predicate must render "$n" placeholders, not the literal "?" that ExprP left
// in the SQL.
func TestTraceKeysetPredicateRendersPostgresPlaceholders(t *testing.T) {
	selector := entsql.Dialect(dialect.Postgres).Select().From(entsql.Table("logs"))
	traceKeysetPredicate(TraceCursor{
		RecordedAt: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC),
		TraceID:    "trace-1",
	})(selector)

	query, args := selector.Query()
	if strings.Contains(query, "?") {
		t.Fatalf("Postgres keyset SQL still contains a literal '?' placeholder: %s", query)
	}
	for _, placeholder := range []string{"$1", "$2", "$3"} {
		if !strings.Contains(query, placeholder) {
			t.Fatalf("Postgres keyset SQL is missing %s: %s", placeholder, query)
		}
	}
	if len(args) != 3 {
		t.Fatalf("Postgres keyset SQL args = %d, want 3", len(args))
	}
}

// TestListPageAfterKeysetWalkPostgres runs the keyset query against a real
// Postgres database. The SQLite tests cannot catch a placeholder-dialect bug:
// "?" is native there, while Postgres requires "$n". The test uses the same
// disposable-DSN convention as the other Postgres-gated tests in this package.
func TestListPageAfterKeysetWalkPostgres(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}
	dir := t.TempDir()
	st, err := NewWithDatabaseOptions(dir, "postgres", dsn, 2, 2, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("open postgres store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	model := fmt.Sprintf("keyset-pg-%d", time.Now().UnixNano())
	seeded := make(map[string]bool, 5)
	for index := 0; index < 5; index++ {
		recorded := base.Add(time.Duration(index) * time.Second)
		if index == 3 {
			recorded = base.Add(2 * time.Second) // same timestamp as index 2
		}
		seeded[writeKeysetTrace(t, st, dir, fmt.Sprintf("pg-keyset-%d", index), model, recorded)] = true
	}

	filter := ListFilter{Model: model}
	var cursor TraceCursor
	seen := make(map[string]bool, len(seeded))
	for attempt := 0; attempt < len(seeded)+1; attempt++ {
		page, err := st.ListPageAfter(2, filter, cursor)
		if err != nil {
			t.Fatalf("ListPageAfter(page %d) error = %v", attempt, err)
		}
		if page.Total != len(seeded) {
			t.Fatalf("page %d total = %d, want %d", attempt, page.Total, len(seeded))
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate trace %s across Postgres keyset pages", item.ID)
			}
			if !seeded[item.ID] {
				t.Fatalf("Postgres keyset page returned unknown trace %s", item.ID)
			}
			seen[item.ID] = true
		}
		if !page.HasMore {
			break
		}
		if len(page.Items) != 2 {
			t.Fatalf("HasMore with %d items, want a full page", len(page.Items))
		}
		last := page.Items[len(page.Items)-1]
		cursor = TraceCursor{RecordedAt: last.Header.Meta.Time, TraceID: last.ID}
	}
	if len(seen) != len(seeded) {
		t.Fatalf("Postgres keyset walk saw %d traces, want %d", len(seen), len(seeded))
	}
}

func TestKeysetExplain(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}
	st, err := NewWithDatabaseOptions(t.TempDir(), "postgres", dsn, 2, 2, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("open postgres store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rows, err := st.db.Query(`EXPLAIN SELECT trace_id FROM logs
		WHERE recorded_at < $1 OR (recorded_at = $1 AND trace_id < $2)
		ORDER BY recorded_at DESC, trace_id DESC LIMIT 50`,
		time.Now().UTC().Format(timeLayout), "00000000-0000-0000-0000-000000000000")
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan += line + "\n"
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate plan: %v", err)
	}
	if strings.Contains(strings.ToLower(plan), "offset") {
		t.Fatalf("keyset plan uses OFFSET:\n%s", plan)
	}
}
