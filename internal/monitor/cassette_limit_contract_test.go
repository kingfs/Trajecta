package monitor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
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
	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "detail", path: "/api/traces/" + traceID},
		{name: "raw", path: "/api/traces/" + traceID + "/raw"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", recorder.Code, recorder.Body.String())
			}
			var summary struct {
				ID          string `json:"id"`
				Truncated   bool   `json:"truncated"`
				LimitBytes  int64  `json:"limit_bytes"`
				SizeBytes   int64  `json:"size_bytes"`
				DownloadURL string `json:"download_url"`
				Message     string `json:"message"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &summary); err != nil {
				t.Fatalf("decode summary: %v (body: %s)", err, recorder.Body.String())
			}
			if summary.ID != traceID || !summary.Truncated || summary.LimitBytes != 10 ||
				summary.SizeBytes != int64(len(payload)) || summary.DownloadURL != "/api/traces/"+traceID+"/download" ||
				summary.Message == "" {
				t.Fatalf("unexpected summary: %+v", summary)
			}
		})
	}
}

// TestTraceDetailUsesSharedCassetteReader pins the P-04b wiring: the Monitor
// detail read must go through the long-lived Reader (and its cache), not a
// package-level one-off read. Without this, Reader stays dead code and every
// view re-reads the same cassette from disk.
func TestTraceDetailUsesSharedCassetteReader(t *testing.T) {
	outputDir := t.TempDir()
	content := buildRecordFixture(t, "/v1/chat/completions", false,
		`{"model":"gpt-4o","messages":[]}`,
		`{"choices":[]}`,
	)
	writeTraceFixture(t, outputDir, "cache.http", content)

	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	syncStore(t, st)

	entry, err := st.GetByRequestID("req_1")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	traceID := entry.ID
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	request := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/"+traceID, nil))
		return recorder
	}

	before := cassette.Shared().Stats()
	if recorder := request(); recorder.Code != http.StatusOK {
		t.Fatalf("first request status = %d, body: %s", recorder.Code, recorder.Body.String())
	}
	first := cassette.Shared().Stats()
	if first.Misses != before.Misses+1 || first.Reads != before.Reads+1 || first.Hits != before.Hits {
		t.Fatalf("first read stats = %+v, before = %+v, want one cache miss/read", first, before)
	}

	if recorder := request(); recorder.Code != http.StatusOK {
		t.Fatalf("second request status = %d, body: %s", recorder.Code, recorder.Body.String())
	}
	second := cassette.Shared().Stats()
	if second.Hits != first.Hits+1 || second.Misses != first.Misses || second.Reads != first.Reads {
		t.Fatalf("second read stats = %+v, after first = %+v, want one cache hit", second, first)
	}
}
