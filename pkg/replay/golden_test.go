package replay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/testgolden"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// goldenScenario is one recorded exchange. The same scenario is emitted twice,
// once as a V3 cassette and once as the legacy 2 KiB-header V2 layout, so the
// pair proves replay reads both formats and returns the same answer.
type goldenScenario struct {
	name         string
	requestPath  string
	requestBody  string
	status       string
	statusCode   int
	contentType  string
	responseBody string
	stream       bool
}

var goldenScenarios = []goldenScenario{
	{
		name:         "basic",
		requestPath:  "/v1/chat/completions",
		requestBody:  `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		status:       "200 OK",
		statusCode:   http.StatusOK,
		contentType:  "application/json",
		responseBody: `{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
	},
	{
		name:         "stream",
		requestPath:  "/v1/chat/completions",
		requestBody:  `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"stream":true}`,
		status:       "200 OK",
		statusCode:   http.StatusOK,
		contentType:  "text/event-stream",
		responseBody: "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"he\"}}]}\n\ndata: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"llo\"}}]}\n\ndata: [DONE]\n\n",
		stream:       true,
	},
	{
		name:         "tools",
		requestPath:  "/v1/chat/completions",
		requestBody:  `{"model":"gpt-4o","messages":[{"role":"user","content":"look up trajecta"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`,
		status:       "200 OK",
		statusCode:   http.StatusOK,
		contentType:  "application/json",
		responseBody: `{"id":"chatcmpl-2","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"trajecta\"}"}}]},"finish_reason":"tool_calls"}]}`,
	},
	{
		name:         "usage",
		requestPath:  "/v1/chat/completions",
		requestBody:  `{"model":"gpt-4o","messages":[{"role":"user","content":"summarize"}],"stream_options":{"include_usage":true}}`,
		status:       "200 OK",
		statusCode:   http.StatusOK,
		contentType:  "application/json",
		responseBody: `{"id":"chatcmpl-3","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":45,"total_tokens":165,"prompt_tokens_details":{"cached_tokens":64}}}`,
	},
	{
		name:         "masked",
		requestPath:  "/v1/chat/completions",
		requestBody:  `{"model":"gpt-4o","messages":[{"role":"user","content":"email me at a***@example.test"}]}`,
		status:       "200 OK",
		statusCode:   http.StatusOK,
		contentType:  "application/json",
		responseBody: `{"id":"chatcmpl-4","choices":[{"index":0,"message":{"role":"assistant","content":"contact a***@example.test with key sk-<MASKED-1>"},"finish_reason":"stop"}]}`,
	},
}

// replayGolden is the contract view of one replayed cassette.
type replayGolden struct {
	Method      string `json:"request_method"`
	URL         string `json:"request_url"`
	Status      int    `json:"status_code"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
	Stream      bool   `json:"is_stream"`
}

func TestGolden(t *testing.T) {
	formats := []struct {
		prefix string
		legacy bool
	}{
		{prefix: "v3", legacy: false},
		{prefix: "v2", legacy: true},
	}
	for _, format := range formats {
		for _, scenario := range goldenScenarios {
			scenario := scenario
			name := format.prefix + "-" + scenario.name
			t.Run(name, func(t *testing.T) {
				path := filepath.Join("testdata", "golden", name+".http")
				fixture := buildGoldenCassette(t, scenario, format.legacy)
				writeOrVerifyFixture(t, path, fixture)

				committed, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read fixture: %v", err)
				}
				if isV3 := recordfile.IsV3Prelude(committed); isV3 != !format.legacy {
					t.Fatalf("fixture %s: IsV3Prelude = %v, want %v", path, isV3, !format.legacy)
				}
				if format.legacy && !strings.Contains(string(committed[:recordfile.LegacyHeaderLen]), "LLM_PROXY_V2") {
					t.Fatalf("fixture %s: legacy header does not name LLM_PROXY_V2", path)
				}

				summary, err := ReplayFile(path, SummaryOptions{BodyLimit: 20000})
				if err != nil {
					t.Fatalf("ReplayFile() error = %v", err)
				}
				testgolden.AssertJSON(t, name, replayGolden{
					Method:      summary.RequestMethod,
					URL:         summary.RequestURL,
					Status:      summary.StatusCode,
					ContentType: summary.ContentType,
					Body:        summary.Body,
					Stream:      summary.IsStream,
				})
			})
		}
	}
}

// TestGoldenTransportServesRecordedExchange pins the RoundTripper path the SDK
// tests actually use, on top of the file-level ReplayFile assertions above.
func TestGoldenTransportServesRecordedExchange(t *testing.T) {
	scenario := goldenScenarios[0]
	transport := NewTransport(filepath.Join("testdata", "golden", "v3-basic.http"))
	transport.StrictRequest = true

	request, err := http.NewRequest(http.MethodPost, "http://replay.test"+scenario.requestPath, strings.NewReader(scenario.requestBody))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if response.StatusCode != scenario.statusCode {
		t.Fatalf("StatusCode = %d, want %d", response.StatusCode, scenario.statusCode)
	}
	if string(body) != scenario.responseBody {
		t.Fatalf("body = %q, want %q", body, scenario.responseBody)
	}
}

func writeOrVerifyFixture(t *testing.T, path string, fixture []byte) {
	t.Helper()
	if testgolden.Updating() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create fixture directory: %v", err)
		}
		if err := os.WriteFile(path, fixture, 0o644); err != nil {
			t.Fatalf("write fixture %s: %v", path, err)
		}
		return
	}
	committed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("fixture %s is missing or unreadable (%v); regenerate with `go test ./pkg/replay -run TestGolden -update`", path, err)
	}
	if !bytes.Equal(committed, fixture) {
		t.Fatalf("fixture %s drifted from its generator; run `go test ./pkg/replay -run TestGolden -update` and review the diff", path)
	}
}

func buildGoldenCassette(t *testing.T, scenario goldenScenario, legacy bool) []byte {
	t.Helper()

	requestHeader := fmt.Sprintf("POST %s HTTP/1.1\r\nHost: replay.test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n",
		scenario.requestPath, len(scenario.requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 %s\r\nContent-Type: %s\r\nContent-Length: %d\r\n\r\n",
		scenario.status, scenario.contentType, len(scenario.responseBody))
	payload := requestHeader + scenario.requestBody + "\n" + responseHeader + scenario.responseBody

	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "golden-" + scenario.name,
			Time:          time.Date(2026, 4, 21, 8, 0, 0, 0, time.UTC),
			Model:         "gpt-4o",
			URL:           scenario.requestPath,
			Method:        http.MethodPost,
			StatusCode:    scenario.statusCode,
			DurationMs:    100,
			TTFTMs:        10,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(scenario.responseBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHeader)),
			ReqBodyLen:   int64(len(scenario.requestBody)),
			ResHeaderLen: int64(len(responseHeader)),
			ResBodyLen:   int64(len(scenario.responseBody)),
			IsStream:     scenario.stream,
		},
	}

	if !legacy {
		prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
		if err != nil {
			t.Fatalf("MarshalPrelude() error = %v", err)
		}
		return append(prelude, payload...)
	}

	header.Version = "LLM_PROXY_V2"
	encoded, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal legacy header: %v", err)
	}
	if len(encoded) >= recordfile.LegacyHeaderLen {
		t.Fatalf("legacy header is %d bytes, must stay below %d", len(encoded), recordfile.LegacyHeaderLen)
	}
	cassette := make([]byte, 0, recordfile.LegacyHeaderLen+len(payload))
	cassette = append(cassette, encoded...)
	cassette = append(cassette, bytes.Repeat([]byte(" "), recordfile.LegacyHeaderLen-1-len(encoded))...)
	cassette = append(cassette, '\n')
	return append(cassette, payload...)
}
