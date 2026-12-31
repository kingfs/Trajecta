package observeworker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestParserHandleTraceParsesQueuedJob(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedResponseTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}

	if err := NewParser(st, Options{}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Parser != "xir" || summary.Status != "parsed" {
		t.Fatalf("summary = %+v", summary)
	}
	if summary.ExchangeKind != "model" || summary.ExchangeRole != "primary_model_call" {
		t.Fatalf("exchange summary = %+v, want model primary_model_call fallback", summary)
	}
	// The worker writes the summary; the node tree is rebuilt from the cassette on
	// demand. Parsing the same trace again is therefore how the tree is observed
	// now, and it also pins that the tree is still produced.
	nodes := observe.FlattenObservationNodes(reparseForTest(t, st, traceID))
	if len(nodes) == 0 {
		t.Fatalf("semantic nodes empty")
	}
}

func TestParserHandleTraceParsesEntryExchange(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedEntryTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}

	if err := NewParser(st, Options{}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Parser != "entry" || summary.Status != "parsed" {
		t.Fatalf("summary = %+v", summary)
	}
	if summary.ExchangeKind != "entry" || summary.ExchangeRole != "client_request" || summary.RequestAuditID != "audit-entry" || summary.ResponseID != "resp_entry_1" {
		t.Fatalf("exchange summary = %+v", summary)
	}
	obs := reparseForTest(t, st, traceID)
	if obs.ExchangeKind != "entry" || obs.ResponseID != "resp_entry_1" {
		t.Fatalf("observation exchange fields = %+v", obs)
	}
	if nodes := observe.FlattenObservationNodes(obs); len(nodes) == 0 {
		t.Fatalf("semantic nodes empty")
	}
}

func TestParserHandleTraceRecordsPlainTextProxyError(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedPlainTextProxyErrorTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}

	if err := NewParser(st, Options{}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	jobs, err := st.ListParseJobs("failed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(failed) error = %v", err)
	}
	if len(jobs) != 0 {
		t.Fatalf("failed jobs = %+v", jobs)
	}
	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Parser != "entry" || summary.Status != "parsed" {
		t.Fatalf("summary = %+v", summary)
	}
	obs := reparseForTest(t, st, traceID)
	if len(obs.Warnings) != 1 || obs.Warnings[0].Code != "http_error_response" {
		t.Fatalf("warnings = %+v", obs.Warnings)
	}
	nodes := observe.FlattenObservationNodes(obs)
	var foundError bool
	for _, node := range nodes {
		if node.Node.NormalizedType == observe.NodeError && node.Node.ProviderType == "http_error" {
			foundError = true
			if node.Node.Text == "" {
				t.Fatalf("http error node text empty: %+v", node.Node)
			}
		}
	}
	if !foundError {
		t.Fatalf("semantic error node missing: %+v", nodes)
	}
}

func TestParserHandleTraceParsesAnthropicTrace(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedAnthropicTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}

	if err := NewParser(st, Options{}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Parser != "xir" || summary.Status != "parsed" {
		t.Fatalf("summary = %+v", summary)
	}
}

func TestParserHandleTraceParsesGeminiTrace(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedGeminiTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}

	if err := NewParser(st, Options{}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Parser != "xir" || summary.Status != "parsed" {
		t.Fatalf("summary = %+v", summary)
	}
}

func writeIndexedPlainTextProxyErrorTrace(t *testing.T, st *store.Store, dir string) string {
	t.Helper()
	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: local.trajecta\r\nContent-Type: application/json\r\n\r\n"
	reqBody := `{"model":"qwen3.6-35b-a3b","input":"hi"}`
	resHead := "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nX-Content-Type-Options: nosniff\r\n\r\n"
	resBody := `Proxy Error: upstream 3a4c1531-4540-4fa2-ae29-10ea554bbec3 returned status 404 for model "qwen3.6-35b-a3b"`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:    "req-worker-proxy-error",
			ExchangeKind: "entry",
			ExchangeRole: "client_request",
			Time:         time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model:        "qwen3.6-35b-a3b",
			Provider:     "openai_compatible",
			Operation:    "responses",
			Endpoint:     "/v1/responses",
			URL:          "/v1/responses",
			Method:       "POST",
			StatusCode:   502,
			DurationMs:   20,
			ClientIP:     "127.0.0.1",
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, "worker-proxy-error-trace.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

func writeIndexedResponseTrace(t *testing.T, st *store.Store, dir string) string {
	t.Helper()
	return writeIndexedResponseTraceAt(t, st, dir, "worker-trace", "req-worker", time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC), "")
}

// writeIndexedResponseTraceAt is the same fixture with the identity and the
// recording time chosen by the caller, so a test can build a history the
// backfill sweep has to walk.
func writeIndexedResponseTraceAt(t *testing.T, st *store.Store, dir, name, requestID string, recordedAt time.Time, clientHarness string) string {
	t.Helper()
	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n"
	reqBody := `{"model":"gpt-5.1","input":"hello"}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"resp_1","object":"response","created_at":1741476777,"status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     requestID,
			ClientHarness: clientHarness,
			Time:          recordedAt,
			Model:         "gpt-5.1",
			Provider:      "openai_compatible",
			Operation:     "responses",
			Endpoint:      "/v1/responses",
			URL:           "/v1/responses",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    20,
			TTFTMs:        5,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, name+".http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

func writeIndexedEntryTrace(t *testing.T, st *store.Store, dir string) string {
	t.Helper()
	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: local.trajecta\r\n\r\n"
	reqBody := `{"model":"gpt-5.1","input":"hello"}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"resp_entry_1","status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:      "req-worker-entry",
			RequestAuditID: "audit-entry",
			ResponseID:     "resp_entry_1",
			ExchangeID:     "exchange-entry-1",
			ExchangeKind:   "entry",
			ExchangeRole:   "client_request",
			SequenceIndex:  0,
			Time:           time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model:          "gpt-5.1",
			Provider:       "openai_compatible",
			Operation:      "responses",
			Endpoint:       "/v1/responses",
			URL:            "/v1/responses",
			Method:         "POST",
			StatusCode:     200,
			DurationMs:     20,
			TTFTMs:         5,
			ClientIP:       "127.0.0.1",
			ContentLength:  int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, "worker-entry-trace.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

func writeIndexedGeminiTrace(t *testing.T, st *store.Store, dir string) string {
	t.Helper()
	reqHead := "POST /v1beta/models/gemini-2.5-flash:generateContent HTTP/1.1\r\nHost: generativelanguage.googleapis.com\r\n\r\n"
	reqBody := `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "req-worker-gemini",
			Time:          time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model:         "gemini-2.5-flash",
			Provider:      "google_genai",
			Operation:     "generate_content",
			Endpoint:      "/v1beta/models:generateContent",
			URL:           "/v1beta/models/gemini-2.5-flash:generateContent",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    20,
			TTFTMs:        5,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, "worker-gemini-trace.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

func writeIndexedAnthropicTrace(t *testing.T, st *store.Store, dir string) string {
	t.Helper()
	reqHead := "POST /v1/messages HTTP/1.1\r\nHost: api.anthropic.com\r\n\r\n"
	reqBody := `{"model":"claude-sonnet-4-5","system":"You are helpful.","messages":[{"role":"user","content":"hello"}],"max_tokens":64}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":1,"output_tokens":1}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "req-worker-anthropic",
			Time:          time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model:         "claude-sonnet-4-5",
			Provider:      "anthropic",
			Operation:     "messages",
			Endpoint:      "/v1/messages",
			URL:           "/v1/messages",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    20,
			TTFTMs:        5,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, "worker-anthropic-trace.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

// writeIndexedEmbeddingsTrace records an /v1/embeddings exchange, an operation
// the parser set has no parser for.
func writeIndexedEmbeddingsTrace(t *testing.T, st *store.Store, dir string) string {
	t.Helper()
	reqHead := "POST /v1/embeddings HTTP/1.1\r\nHost: example.com\r\n\r\n"
	reqBody := `{"model":"text-embedding-3-small","input":"hello"}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"model":"text-embedding-3-small"}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "req-embeddings",
			Time:          time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model:         "text-embedding-3-small",
			Provider:      "openai_compatible",
			Operation:     "embeddings",
			Endpoint:      "/v1/embeddings",
			URL:           "/v1/embeddings",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    12,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, "embeddings-trace.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}

// TestParserRecordsExchangeWithoutAParserAsUnsupported pins that an operation
// the parser set does not cover is parsed into a successful, non-failed
// observation.
//
// /v1/embeddings has no parser, so it was recorded as a failed observation and a
// failed parse job. That state is permanent: the payload is not malformed, so
// every later reanalysis of the trace failed again, and a batch reanalysis over
// failed traces could never succeed while such a trace existed. Recorded as
// unsupported, the trace is visibly "not parsed" instead of broken, and
// reanalysis completes.
func TestParserRecordsExchangeWithoutAParserAsUnsupported(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedEmbeddingsTrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}

	if err := NewParser(st, Options{}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	failed, err := st.ListParseJobs("failed", 10)
	if err != nil {
		t.Fatalf("ListParseJobs(failed) error = %v", err)
	}
	if len(failed) != 0 {
		t.Fatalf("failed jobs = %+v, want none: an unsupported operation is not a parse failure", failed)
	}

	summary, err := st.GetObservationSummary(traceID)
	if err != nil {
		t.Fatalf("GetObservationSummary() error = %v", err)
	}
	if summary.Status != string(observe.ParseStatusUnsupported) {
		t.Fatalf("observation status = %q, want %q", summary.Status, observe.ParseStatusUnsupported)
	}

	obs := reparseForTest(t, st, traceID)
	// The endpoint is not a column on trace_observations (it stays on the trace
	// row), so only the operation is asserted here.
	if obs.Operation != "embeddings" || obs.Provider != "openai_compatible" {
		t.Fatalf("observation identity = %+v, want the embeddings exchange", obs)
	}
	if len(obs.Warnings) != 1 || obs.Warnings[0].Code != "no_parser" {
		t.Fatalf("warnings = %+v, want one no_parser warning", obs.Warnings)
	}

	// Reanalysis must also succeed, which is what the failed status used to block.
	reparsed, err := ReparseTrace(context.Background(), st, nil, traceID)
	if err != nil {
		t.Fatalf("ReparseTrace() error = %v, want nil for an unsupported operation", err)
	}
	if reparsed.Status != observe.ParseStatusUnsupported {
		t.Fatalf("reparsed status = %q, want %q", reparsed.Status, observe.ParseStatusUnsupported)
	}
}

// reparseForTest re-reads a trace from its cassette, which is how the node tree
// is obtained now that it is no longer stored.
func reparseForTest(t *testing.T, st *store.Store, traceID string) observe.TraceObservation {
	t.Helper()
	obs, err := ReparseTrace(context.Background(), st, nil, traceID)
	if err != nil {
		t.Fatalf("ReparseTrace() error = %v", err)
	}
	return obs
}

// TestParserIndexesTraceResources pins the automatic half of the resource
// index: a normally recorded and parsed trace already has its paths and URLs in
// the database, with no analyze scan in the path.
func TestParserIndexesTraceResources(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	const requestID = "req-worker-resources"
	reqHead := "POST /v1/chat/completions HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/json\r\n\r\n"
	// The request carries the client's history, including an assistant tool call
	// from an earlier turn. History is still a call the model produced, so it is
	// indexed along with the two calls in the response.
	reqBody := `{"model":"gpt-5.1","messages":[{"role":"assistant","content":null,"tool_calls":[{"id":"call_0","type":"function","function":{"name":"read","arguments":"{\"file_path\":\"/old/history.txt\"}"}}]},{"role":"user","content":"read the readme"}]}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"choices":[{"message":{"content":"done","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"file_path\":\"/data/src/github.com/lyramakesmusic/neuron-explorer/README.md\"}"}},{"id":"call_2","type":"function","function":{"name":"web_fetch","arguments":"{\"url\":\"https://gist.github.com/shkr/5e38fedf265feccd733061ecc6a6ad03\"}"}}]}}]}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     requestID,
			Time:          time.Date(2026, 5, 13, 11, 0, 0, 0, time.UTC),
			Model:         "gpt-5.1",
			Provider:      "openai_compatible",
			Operation:     "chat.completions",
			Endpoint:      "/v1/chat/completions",
			URL:           "/v1/chat/completions",
			Method:        "POST",
			StatusCode:    200,
			DurationMs:    10,
			TTFTMs:        2,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)),
			ResBodyLen:   int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, "worker-resources.http")
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(requestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	if err := st.EnqueueParseJob(entry.ID); err != nil {
		t.Fatalf("EnqueueParseJob() error = %v", err)
	}
	if err := NewParser(st, Options{}).HandleTrace(context.Background(), entry.ID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	items, err := st.ListTraceResources(entry.ID)
	if err != nil {
		t.Fatalf("ListTraceResources() error = %v", err)
	}
	values := map[string]bool{}
	for _, item := range items {
		values[item.Value] = true
	}
	if !values["/data/src/github.com/lyramakesmusic/neuron-explorer/README.md"] {
		t.Fatalf("tool-call path was not indexed: %+v", items)
	}
	if !values["https://gist.github.com/shkr/5e38fedf265feccd733061ecc6a6ad03"] {
		t.Fatalf("tool-call URL was not indexed: %+v", items)
	}
	if !values["/old/history.txt"] {
		t.Fatalf("request history was not indexed: %+v", items)
	}
}

// A freshly parsed trace runs the enabled observation detectors and stores
// their findings without a manual reanalysis; switching AutoScan off keeps the
// old on-demand behaviour.
func TestParserAutoScanPersistsFindings(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()

	traceID := writeIndexedPIITrace(t, st, dir)
	if err := st.EnqueueParseJob(traceID); err != nil {
		t.Fatal(err)
	}
	rt, err := detector.NewRuntime(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewParser(st, Options{Detectors: rt, AutoScan: true}).HandleTrace(context.Background(), traceID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}

	findings, err := st.ListFindings(traceID, store.FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings() error = %v", err)
	}
	if len(findings) == 0 {
		t.Fatal("auto scan stored no findings for a trace with personal data")
	}

	// A second trace with AutoScan off must not write findings.
	otherStore, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer otherStore.Close()
	offDir := t.TempDir()
	offID := writeIndexedPIITraceNamed(t, otherStore, offDir, "worker-pii-off.http")
	if err := otherStore.EnqueueParseJob(offID); err != nil {
		t.Fatal(err)
	}
	if err := NewParser(otherStore, Options{Detectors: rt, AutoScan: false}).HandleTrace(context.Background(), offID); err != nil {
		t.Fatalf("HandleTrace() error = %v", err)
	}
	offFindings, err := otherStore.ListFindings(offID, store.FindingFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(offFindings) != 0 {
		t.Fatalf("AutoScan=false still stored %d findings", len(offFindings))
	}
}

func writeIndexedPIITrace(t *testing.T, st *store.Store, dir string) string {
	return writeIndexedPIITraceNamed(t, st, dir, "worker-pii-trace.http")
}

func writeIndexedPIITraceNamed(t *testing.T, st *store.Store, dir, name string) string {
	t.Helper()
	reqHead := "POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n"
	reqBody := `{"model":"gpt-5.1","input":"hello"}`
	resHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	resBody := `{"id":"resp_1","object":"response","created_at":1741476777,"status":"completed","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"身份证 11010519491231002X"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: "req-worker-pii", Time: time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC),
			Model: "gpt-5.1", Provider: "openai_compatible", Operation: "responses",
			Endpoint: "/v1/responses", URL: "/v1/responses", Method: "POST",
			StatusCode: 200, DurationMs: 20, TTFTMs: 5, ClientIP: "127.0.0.1",
			ContentLength: int64(len(reqBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHead)), ReqBodyLen: int64(len(reqBody)),
			ResHeaderLen: int64(len(resHead)), ResBodyLen: int64(len(resBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	logPath := filepath.Join(dir, name)
	if err := os.WriteFile(logPath, []byte(string(prelude)+reqHead+reqBody+"\n"+resHead+resBody), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := st.UpsertLogWithGrouping(logPath, header, store.GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping() error = %v", err)
	}
	entry, err := st.GetByRequestID(header.Meta.RequestID)
	if err != nil {
		t.Fatalf("GetByRequestID() error = %v", err)
	}
	return entry.ID
}
