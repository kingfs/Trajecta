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

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeListTrace(t *testing.T, dir string, st *Store, index int, model string) string {
	t.Helper()
	request := `{"model":"` + model + `","messages":[{"role":"user","content":"hello"}]}`
	response := `{"ok":true}`
	requestHead := "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\n\r\n"
	responseHead := "HTTP/1.1 200 OK\r\n\r\n"
	recorded := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC).Add(time.Duration(index) * time.Minute)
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
	if page.Rows[0].Model != "gpt-4o" || page.Rows[0].Path == "" || page.Rows[0].TotalTokens != 0 {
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
