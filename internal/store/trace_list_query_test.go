package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeListTrace(t *testing.T, dir string, st *Store, index int, model string) string {
	t.Helper()
	return writeListTraceAt(t, dir, st, index, model, time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC).Add(time.Duration(index)*time.Minute))
}

func writeListTraceAt(t *testing.T, dir string, st *Store, index int, model string, recorded time.Time) string {
	t.Helper()
	request := `{"model":"` + model + `","messages":[{"role":"user","content":"hello"}]}`
	response := `{"ok":true}`
	requestHead := "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\n\r\n"
	responseHead := "HTTP/1.1 200 OK\r\n\r\n"
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: fmt.Sprintf("req-list-%d", index), Time: recorded, Method: "POST",
			URL: "/v1/chat/completions", Provider: "openai", Model: model, StatusCode: 200, DurationMs: 10,
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHead)), ReqBodyLen: int64(len(request)),
			ResHeaderLen: int64(len(responseHead)), ResBodyLen: int64(len(response)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, nil)
	if err != nil {
		t.Fatalf("MarshalPrelude: %v", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("list-%03d.http", index))
	if err := os.WriteFile(path, append(prelude, []byte(requestHead+request+"\n"+responseHead+response)...), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLog: %v", err)
	}
	return traceID
}

func TestQueryTraceListRows(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	for index := 0; index < 3; index++ {
		writeListTrace(t, dir, st, index, "gpt-4o")
	}
	writeListTrace(t, dir, st, 3, "gpt-5")

	page, err := st.QueryTraceListRows(context.Background(), TraceListQuery{Page: 1, PageSize: 2, Filter: ListFilter{Model: "gpt-4o"}})
	if err != nil {
		t.Fatalf("QueryTraceListRows() error = %v", err)
	}
	if page.Total != 3 || len(page.Rows) != 2 {
		t.Fatalf("page = %+v, want total 3 and two rows", page)
	}
	if page.Rows[0].Model != "gpt-4o" || page.Rows[0].Path == "" || page.Rows[0].RecordedAt.IsZero() {
		t.Fatalf("row = %+v", page.Rows[0])
	}
}

func TestTraceListQueryHasNoSelectStar(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	source, err := os.ReadFile(filepath.Join(filepath.Dir(file), "trace_list_query.go"))
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	if strings.Contains(strings.ToUpper(string(source)), "SELECT *") {
		t.Fatal("trace_list_query.go contains SELECT *")
	}
}

func TestKeysetPagination(t *testing.T) {
	dir := t.TempDir()
	st, err := NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 6 traces, two of them at the same recorded_at so the tie-break is exercised.
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	for index := 0; index < 6; index++ {
		recorded := base.Add(time.Duration(index) * time.Minute)
		if index == 3 {
			recorded = base.Add(2 * time.Minute) // same timestamp as index 2
		}
		writeListTraceAt(t, dir, st, index, "gpt-4o", recorded)
	}

	seen := map[string]bool{}
	var cursor TraceCursor
	for page := 0; page < 6; page++ {
		result, err := st.QueryTraceListRows(context.Background(), TraceListQuery{PageSize: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		for _, row := range result.Rows {
			if seen[row.TraceID] {
				t.Fatalf("duplicate trace %s", row.TraceID)
			}
			seen[row.TraceID] = true
		}
		if len(result.Rows) < 2 {
			break
		}
		last := result.Rows[len(result.Rows)-1]
		cursor = TraceCursor{RecordedAt: last.RecordedAt, TraceID: last.TraceID}
	}
	if len(seen) != 6 {
		t.Fatalf("keyset walk saw %d traces, want 6", len(seen))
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
		time.Now().UTC().Format(time.RFC3339Nano), "00000000-0000-0000-0000-000000000000")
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
	if strings.Contains(strings.ToLower(plan), "offset") {
		t.Fatalf("keyset plan uses OFFSET:\n%s", plan)
	}
}
