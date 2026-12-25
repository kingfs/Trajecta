package monitor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/testgolden"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TestAPIGolden freezes the JSON of the ten endpoints the Monitor calls most.
// The seed is small but touches every table those handlers read, so a field
// rename, a dropped key or a changed count shows up as a golden diff.
func TestAPIGolden(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	traceID := seedAPIGoldenDataset(t, st, outputDir)

	mux := http.NewServeMux()
	registerRoutesForTest(mux, st)

	// Timestamps, window bounds and the wall-clock-relative rates move with the
	// clock; the rest of the payload is fixed by the seed.
	baseOptions := []testgolden.Option{
		testgolden.WithVolatileKeys("since", "until", "from", "to", "window_start", "window_end", "generated_at", "first_seen", "last_seen", "avg_rpm", "avg_tpm", "rpm", "tpm", "current_rpm", "current_tpm"),
	}
	// The store mints a random UUID per trace. Those ids cannot be pinned by a
	// seed, so the endpoints that expose them blank them while still asserting
	// the key is present.
	randomIDOptions := append([]testgolden.Option{}, baseOptions...)
	randomIDOptions = append(randomIDOptions, testgolden.WithVolatileKeys("id", "trace_id"))

	endpoints := []struct {
		name    string
		path    string
		options []testgolden.Option
	}{
		{name: "traces-list", path: "/api/traces?limit=10", options: randomIDOptions},
		{name: "trace-detail", path: "/api/traces/" + traceID, options: randomIDOptions},
		{name: "sessions", path: "/api/sessions?limit=10", options: baseOptions},
		{name: "models", path: "/api/models", options: baseOptions},
		{name: "model-square", path: "/api/model-square", options: baseOptions},
		{name: "channels", path: "/api/channels", options: baseOptions},
		{name: "findings", path: "/api/findings?limit=10", options: randomIDOptions},
		{name: "overview", path: "/api/overview?window=7d&sections=traffic", options: randomIDOptions},
		{name: "usage-endpoints", path: "/api/usage/endpoints?window=7d", options: baseOptions},
		{name: "settings-routing", path: "/api/settings/routing", options: baseOptions},
		{name: "events", path: "/api/events?limit=10", options: randomIDOptions},
		{name: "operation-audits", path: "/api/operation-audits", options: baseOptions},
	}
	for _, endpoint := range endpoints {
		endpoint := endpoint
		t.Run(endpoint.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, endpoint.path, nil)
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200 (body: %s)", endpoint.path, recorder.Code, recorder.Body.String())
			}
			if !json.Valid(recorder.Body.Bytes()) {
				t.Fatalf("GET %s did not return JSON: %s", endpoint.path, recorder.Body.String())
			}
			testgolden.AssertJSON(t, filepath.ToSlash(filepath.Join("api", endpoint.name)), json.RawMessage(recorder.Body.Bytes()), endpoint.options...)
		})
	}
}

// seedAPIGoldenDataset writes one disabled and one enabled channel, two
// recorded exchanges in two sessions, one finding and one system event.
func seedAPIGoldenDataset(t *testing.T, st *store.Store, outputDir string) string {
	t.Helper()
	// The rolling windows end their grids at the current bucket. Anchoring the
	// seed near the top of the current display-hour keeps every trace in the
	// last bucket of the 1h, 12h and 24h grids, so the frozen counts do not
	// depend on the wall-clock hour the test runs at.
	localNow := time.Now().In(DisplayLocation())
	hourStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), localNow.Hour(), 0, 0, 0, DisplayLocation())
	anchor := hourStart.Add(time.Second).UTC()

	channels := []store.ChannelConfigRecord{
		{ID: "alpha", Name: "Alpha", BaseURL: "https://alpha.invalid/v1", ProviderPreset: "openai", APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: true},
		{ID: "beta", Name: "Beta", BaseURL: "https://beta.invalid/v1", ProviderPreset: "openrouter", APIType: "chat_completions", ProtocolFamily: "openai_compatible", HeadersJSON: "{}", Enabled: false},
	}
	for _, channel := range channels {
		if _, err := st.UpsertChannelConfig(channel); err != nil {
			t.Fatalf("UpsertChannelConfig(%s) error = %v", channel.ID, err)
		}
	}
	if _, err := st.UpsertChannelModels("alpha", []store.ChannelModelRecord{
		{Model: "gpt-4o", DisplayName: "GPT-4o", Source: "manual", Enabled: true, UpstreamModel: "gpt-4o-2024-08-06", ContextWindow: intPtr(128000), MaxOutputTokens: intPtr(16384)},
		{Model: "gpt-4o-mini", DisplayName: "GPT-4o mini", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(alpha) error = %v", err)
	}
	if _, err := st.UpsertChannelModels("beta", []store.ChannelModelRecord{
		{Model: "claude-3-5-sonnet", DisplayName: "Claude 3.5 Sonnet", Source: "manual", Enabled: true},
	}); err != nil {
		t.Fatalf("UpsertChannelModels(beta) error = %v", err)
	}

	traces := []struct {
		file      string
		sessionID string
		recorded  time.Time
		status    int
		body      string
	}{
		{file: "alpha-gpt-4o-1.http", sessionID: "session-golden-1", recorded: anchor, status: 200, body: `{"id":"chatcmpl-golden-1","choices":[{"index":0,"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`},
		{file: "alpha-gpt-4o-2.http", sessionID: "session-golden-1", recorded: anchor.Add(time.Second), status: 200, body: `{"id":"chatcmpl-golden-2","choices":[{"index":0,"message":{"role":"assistant","content":"again"}}],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`},
		{file: "alpha-gpt-4o-mini-1.http", sessionID: "session-golden-2", recorded: anchor.Add(2 * time.Second), status: 200, body: `{"id":"chatcmpl-golden-3","choices":[{"index":0,"message":{"role":"assistant","content":"mini"}}],"usage":{"prompt_tokens":2,"completion_tokens":2,"total_tokens":4}}`},
	}

	var firstTraceID string
	for _, trace := range traces {
		path := filepath.Join(outputDir, trace.file)
		requestID := "req-golden-" + trace.file
		writeGoldenCassette(t, path, requestID, trace.recorded, trace.status, trace.body)
		header := goldenTraceHeader(requestID, trace.recorded, trace.status, len(trace.body))
		traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{
			SessionID:     trace.sessionID,
			SessionSource: "header",
		})
		if err != nil {
			t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", trace.file, err)
		}
		if firstTraceID == "" {
			firstTraceID = traceID
		}
	}

	if err := st.SaveFindings(firstTraceID, []observe.Finding{{
		ID:           "finding-golden-1",
		TraceID:      firstTraceID,
		Category:     "credential",
		Severity:     observe.SeverityHigh,
		Confidence:   0.9,
		Title:        "Credential-shaped value in the request",
		Description:  "A sk- value was found in the user message.",
		EvidencePath: "request.body.messages[0].content",
		NodeID:       "node-1",
	}}); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}

	eventTime := anchor.Add(time.Second)
	if _, err := st.UpsertSystemEvent(store.SystemEvent{
		ID:          "event-golden-1",
		Fingerprint: "fingerprint-golden-1",
		Source:      "parse_worker",
		Category:    "analysis",
		Severity:    "warning",
		Status:      "open",
		Title:       "Parse degraded",
		Message:     "A detector failed; the observation is still available.",
		TraceID:     firstTraceID,
		FirstSeenAt: eventTime,
		LastSeenAt:  eventTime,
	}); err != nil {
		t.Fatalf("UpsertSystemEvent() error = %v", err)
	}

	if err := st.RebuildSessionSummaries(); err != nil {
		t.Fatalf("RebuildSessionSummaries() error = %v", err)
	}
	return firstTraceID
}

func goldenTraceHeader(requestID string, recorded time.Time, status, bodyLength int) recordfile.RecordHeader {
	requestBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: alpha.invalid\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 %d OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", status, bodyLength)
	return recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     requestID,
			Time:          recorded,
			Model:         "gpt-4o",
			Provider:      "openai",
			Operation:     "chat_completions",
			Endpoint:      "/v1/chat/completions",
			URL:           "http://proxy.local/v1/chat/completions",
			Method:        http.MethodPost,
			StatusCode:    status,
			DurationMs:    120,
			TTFTMs:        40,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(bodyLength),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHeader)),
			ReqBodyLen:   int64(len(requestBody)),
			ResHeaderLen: int64(len(responseHeader)),
			ResBodyLen:   int64(bodyLength),
		},
		Usage: recordfile.UsageInfo{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5},
	}
}

func writeGoldenCassette(t *testing.T, path, requestID string, recorded time.Time, status int, responseBody string) {
	t.Helper()
	header := goldenTraceHeader(requestID, recorded, status, len(responseBody))
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	requestBody := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: alpha.invalid\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 %d OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", status, len(responseBody))
	var payload bytes.Buffer
	payload.WriteString(requestHeader)
	payload.WriteString(requestBody)
	payload.WriteString("\n")
	payload.WriteString(responseHeader)
	payload.WriteString(responseBody)
	if err := os.WriteFile(path, append(prelude, payload.Bytes()...), 0o600); err != nil {
		t.Fatalf("write cassette %s: %v", path, err)
	}
}
