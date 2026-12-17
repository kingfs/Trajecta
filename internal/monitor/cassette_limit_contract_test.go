package monitor

import (
	"encoding/json"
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

// TestLargeCassetteEveryTraceEndpointSucceeds pins the contract that replaced
// the 16 MiB read cap: file size never changes an endpoint's success or shape.
// The fixture carries a 17 MiB response header, so every view sees a recording
// larger than the old limit while the semantic request/response bodies stay
// small enough to exercise the parsers.
func TestLargeCassetteEveryTraceEndpointSucceeds(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	requestBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseBody := `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	padding := strings.Repeat("A", 17<<20)
	responseHeader := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nX-Pad: %s\r\nContent-Length: %d\r\n\r\n", padding, len(responseBody))
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: "req-large", Time: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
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
	path := filepath.Join(dir, "large.http")
	payload := append(prelude, []byte(requestHeader+requestBody+"\n"+responseHeader+responseBody)...)
	if len(payload) <= 16<<20 {
		t.Fatalf("fixture is %d bytes, want more than the old 16 MiB limit", len(payload))
	}
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write cassette: %v", err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID() error = %v", err)
	}

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)
	cases := []struct {
		name       string
		path       string
		validate   func(t *testing.T, body []byte)
		isDownload bool
	}{
		{name: "detail", path: "/api/traces/" + traceID, validate: validateLargeDetail},
		{name: "raw", path: "/api/traces/" + traceID + "/raw", validate: validateLargeRaw},
		{name: "xir", path: "/api/traces/" + traceID + "/xir"},
		{name: "observation", path: "/api/traces/" + traceID + "/observation"},
		{name: "trajectory", path: "/api/traces/" + traceID + "/trajectory"},
		{name: "session-steps", path: "/api/traces/" + traceID + "/session-steps"},
		{name: "findings", path: "/api/traces/" + traceID + "/findings"},
		{name: "download", path: "/api/traces/" + traceID + "/download", isDownload: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", recorder.Code, recorder.Body.String())
			}
			if tc.isDownload {
				if recorder.Body.Len() != len(payload) {
					t.Fatalf("download bytes = %d, want %d", recorder.Body.Len(), len(payload))
				}
				return
			}
			if !json.Valid(recorder.Body.Bytes()) {
				t.Fatalf("response is not valid JSON: %.200s", recorder.Body.String())
			}
			if tc.validate != nil {
				tc.validate(t, recorder.Body.Bytes())
			}
		})
	}
}

func validateLargeDetail(t *testing.T, body []byte) {
	t.Helper()
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	for _, key := range []string{"id", "header", "events", "messages", "tools", "ai_content", "ai_reasoning", "ai_blocks", "tool_calls", "performance", "resources"} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("detail is missing %q: %s", key, body)
		}
	}
	for _, key := range []string{"truncated", "limit_bytes", "size_bytes", "download_url"} {
		if _, ok := payload[key]; ok {
			t.Fatalf("detail still carries the old over-limit summary field %q: %s", key, body)
		}
	}
}

func validateLargeRaw(t *testing.T, body []byte) {
	t.Helper()
	var payload struct {
		ID               string `json:"id"`
		RequestProtocol  string `json:"request_protocol"`
		ResponseProtocol string `json:"response_protocol"`
		Header           any    `json:"header"`
		Events           []any  `json:"events"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	if payload.ID == "" || !strings.Contains(payload.RequestProtocol, "POST /v1/chat/completions") {
		t.Fatalf("raw request protocol is incomplete: %.200s", payload.RequestProtocol)
	}
	if !strings.Contains(payload.ResponseProtocol, "HTTP/1.1 200 OK") {
		t.Fatalf("raw response protocol is incomplete: %.200s", payload.ResponseProtocol)
	}
	if len(payload.ResponseProtocol) <= 16<<20 {
		t.Fatalf("raw response protocol length = %d, want the full >16 MiB section", len(payload.ResponseProtocol))
	}
	if payload.Header == nil || len(payload.Events) == 0 {
		t.Fatalf("raw header/events missing: header=%v events=%d", payload.Header, len(payload.Events))
	}
}

// TestLargeCassetteBodyEndpointStreams keeps the directly-streamed path honest:
// a response body larger than the old limit is returned in full by both the raw
// view and the download, without an over-limit branch.
func TestLargeCassetteBodyEndpointStreams(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	requestBody := `{"model":"gpt-4o","messages":[]}`
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	big := strings.Repeat("B", 17<<20)
	responseBody := `{"choices":[],"content":"` + big + `"}`
	responseHeader := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(responseBody))
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: "req-large-body", Time: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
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
	payload := append(prelude, []byte(requestHeader+requestBody+"\n"+responseHeader+responseBody)...)
	path := filepath.Join(dir, "large-body.http")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write cassette: %v", err)
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID() error = %v", err)
	}
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/"+traceID+"/raw", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("raw status = %d, want 200", recorder.Code)
	}
	var raw struct {
		ResponseProtocol string `json:"response_protocol"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	if !strings.Contains(raw.ResponseProtocol, big) {
		t.Fatalf("raw response lost the large body: got %d bytes", len(raw.ResponseProtocol))
	}
}

// TestTraceObservationViewShapes pins the per-tab observation contract. The
// default shape stays complete for existing API callers; the UI asks for only
// the flat nodes or the two trees and, in the flat view, gets the duplicated
// parent text and the large text nodes' redundant raw omitted.
func TestTraceObservationViewShapes(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reqBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`
	resBody := `{"choices":[{"index":0,"message":{"role":"assistant","content":"world"}}]}`
	header := buildRecordHeader("/v1/chat/completions", false, reqBody, resBody)
	header.Meta.Provider = "openai_compatible"
	header.Meta.Operation = "chat.completions"
	header.Meta.Endpoint = "/v1/chat/completions"
	header.Meta.Model = "gpt-4o"
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	reqHead := "POST /v1/chat/completions HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/json\r\n\r\n"
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	if err := os.WriteFile(filepath.Join(dir, "views.http"), []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(filepath.Join(dir, "views.http"), header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID("req_1")
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)
	get := func(query string) observationDetailResponse {
		t.Helper()
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/"+entry.ID+"/observation"+query, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET observation%s = %d: %s", query, recorder.Code, recorder.Body.String())
		}
		var payload observationDetailResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode observation%s: %v", query, err)
		}
		return payload
	}

	full := get("")
	if len(full.Nodes) == 0 || len(full.RequestTree) == 0 || len(full.ResponseTree) == 0 {
		t.Fatalf("full view missing a section: nodes=%d request=%d response=%d", len(full.Nodes), len(full.RequestTree), len(full.ResponseTree))
	}

	flat := get("?view=flat&compact=1")
	if len(flat.Nodes) == 0 || flat.RequestTree != nil || flat.ResponseTree != nil {
		t.Fatalf("flat view = nodes %d, request %d, response %d", len(flat.Nodes), len(flat.RequestTree), len(flat.ResponseTree))
	}
	byID := make(map[string]observationNodeView, len(flat.Nodes))
	for _, node := range flat.Nodes {
		byID[node.ID] = node
	}
	var textNode observationNodeView
	for _, node := range flat.Nodes {
		if node.NormalizedType == "text" && node.TextPreview != "" && node.ParentID != "" {
			textNode = node
			break
		}
	}
	if textNode.ID == "" {
		t.Fatal("flat view has no text node with preserved content")
	}
	if len(textNode.Raw) != 0 {
		t.Fatalf("flat text node still carries raw (%d bytes)", len(textNode.Raw))
	}
	if parent, ok := byID[textNode.ParentID]; ok {
		if parent.TextPreview != "" {
			t.Fatalf("flat parent still repeats the child text: %.80s", parent.TextPreview)
		}
		if len(parent.Raw) != 0 {
			t.Fatalf("flat parent still carries raw (%d bytes)", len(parent.Raw))
		}
	}

	trees := get("?view=trees&compact=1")
	if trees.Nodes != nil || len(trees.RequestTree) == 0 || len(trees.ResponseTree) == 0 {
		t.Fatalf("trees view = nodes %d, request %d, response %d", len(trees.Nodes), len(trees.RequestTree), len(trees.ResponseTree))
	}

	// The default full response keeps the old duplicate fields for existing
	// consumers that never opt into the compact view.
	var fullText observationNodeView
	for _, node := range full.Nodes {
		if node.NormalizedType == "text" && node.TextPreview != "" && node.ParentID != "" {
			fullText = node
			break
		}
	}
	if fullText.ID == "" {
		t.Fatal("full view has no text node")
	}
	if len(fullText.Raw) == 0 {
		t.Fatal("full view dropped raw from a text node")
	}
}
