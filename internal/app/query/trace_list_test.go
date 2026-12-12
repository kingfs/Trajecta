package query

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func seedListTrace(t *testing.T, dir string, st *store.Store, index int, deleteAfter bool) string {
	t.Helper()
	request := `{"model":"gpt-4o","messages":[{"role":"user","content":"hello from the list"}]}`
	response := `{"ok":true}`
	requestHead := "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\n\r\n"
	responseHead := "HTTP/1.1 200 OK\r\n\r\n"
	recorded := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC).Add(time.Duration(index) * time.Minute)
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: fmt.Sprintf("req-app-%d", index), Time: recorded, Method: "POST",
			URL: "/v1/chat/completions", Provider: "openai", Model: "gpt-4o", StatusCode: 200,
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
	path := filepath.Join(dir, fmt.Sprintf("app-%03d.http", index))
	if err := os.WriteFile(path, append(prelude, []byte(requestHead+request+"\n"+responseHead+response)...), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLog: %v", err)
	}
	if deleteAfter {
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove: %v", err)
		}
	}
	return traceID
}

func TestLoadTraceList(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	seedListTrace(t, dir, st, 0, false)
	seedListTrace(t, dir, st, 1, true) // cassette missing: preview must be empty, not an error

	list, err := LoadTraceList(context.Background(), st, cassette.NewReader(cassette.ReaderOptions{}), TraceListQuery{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("LoadTraceList() error = %v", err)
	}
	if list.Total != 2 || len(list.Items) != 2 {
		t.Fatalf("list = %+v, want two items", list)
	}
	previews := 0
	for _, item := range list.Items {
		if item.Preview == "hello from the list" {
			previews++
		}
	}
	if previews != 1 {
		t.Fatalf("previews = %d, want exactly one readable cassette", previews)
	}
}
