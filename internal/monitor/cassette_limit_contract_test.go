package monitor

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestCassetteLimitContract(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	requestBody := `{"model":"gpt-4o","messages":[]}`
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseBody := `{"ok":true}`
	responseHeader := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", len(responseBody))
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: "req-limit", Time: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
			URL: "/v1/chat/completions", Method: http.MethodPost, StatusCode: 200,
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHeader)), ReqBodyLen: int64(len(requestBody)),
			ResHeaderLen: int64(len(responseHeader)), ResBodyLen: int64(len(responseBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	path := filepath.Join(dir, "limit.http")
	payload := append(prelude, []byte(requestHeader+requestBody+"\n"+responseHeader+responseBody)...)
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write cassette: %v", err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID() error = %v", err)
	}

	previous := maxCassetteBytes
	maxCassetteBytes = 10
	t.Cleanup(func() { maxCassetteBytes = previous })

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/"+traceID, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, field := range []string{`"truncated":true`, `"download_url":`, `"limit_bytes":10`, `"size_bytes":`} {
		if !strings.Contains(body, field) {
			t.Fatalf("over-limit summary missing %s: %s", field, body)
		}
	}
}
