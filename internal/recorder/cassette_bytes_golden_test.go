package recorder

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/testgolden"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TestCassetteBytesGolden freezes the bytes the recorder writes for a completed
// V3 exchange. It drives UpdateLogFile, which is the half that owns the prelude
// and the record-first rewrite: the initial record is staged on disk exactly as
// the request path leaves it, then finalised with a fixed clock and fixed
// identifiers so the whole file is deterministic.
func TestCassetteBytesGolden(t *testing.T) {
	requestBody := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	responseBody := []byte(`{"id":"chatcmpl-1","choices":[{"index":0,"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: api.openai.com\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(responseBody))
	payload := requestHeader + string(requestBody) + "\n" + responseHeader + string(responseBody)

	cases := []struct {
		name     string
		minimal  bool
		fileName string
	}{
		{name: "cassette-full", minimal: false, fileName: "cassette-full.http"},
		{name: "cassette-minimal", minimal: true, fileName: "cassette-minimal.http"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := finalizeFixedCassette(t, payload, requestHeader, requestBody, responseHeader, responseBody, tc.minimal)

			if !recordfile.IsV3Prelude(got) {
				t.Fatalf("finalised cassette does not start with a V3 prelude:\n%s", firstBytes(got, 120))
			}
			if !bytes.Contains(got, []byte(`"version":"LLM_PROXY_V3"`)) {
				t.Fatalf("finalised cassette lost the LLM_PROXY_V3 meta version")
			}
			testgolden.AssertBytes(t, tc.fileName, got)
		})
	}
}

// TestCassetteBytesGoldenIsStable pins the "no map-order or clock drift"
// requirement by finalising the same exchange twice and comparing the files.
func TestCassetteBytesGoldenIsStable(t *testing.T) {
	requestBody := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	responseBody := []byte(`{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"hello"}}]}`)
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: api.openai.com\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(responseBody))
	payload := requestHeader + string(requestBody) + "\n" + responseHeader + string(responseBody)

	first := finalizeFixedCassette(t, payload, requestHeader, requestBody, responseHeader, responseBody, false)
	second := finalizeFixedCassette(t, payload, requestHeader, requestBody, responseHeader, responseBody, false)
	if !bytes.Equal(first, second) {
		t.Fatalf("two finalisations of the same exchange differ:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func finalizeFixedCassette(t *testing.T, payload, requestHeader string, requestBody []byte, responseHeader string, responseBody []byte, minimal bool) []byte {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "trace.http")
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatalf("stage record: %v", err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open staged record: %v", err)
	}

	header := RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: MetaData{
			RequestID:                      "req-golden-1",
			Time:                           time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC),
			Model:                          "gpt-4o",
			Provider:                       "openai",
			Operation:                      "chat_completions",
			Endpoint:                       "/v1/chat/completions",
			URL:                            "http://proxy.local/v1/chat/completions",
			Method:                         "POST",
			StatusCode:                     200,
			DurationMs:                     123,
			TTFTMs:                         45,
			ClientIP:                       "127.0.0.1",
			ContentLength:                  int64(len(responseBody)),
			SelectedUpstreamID:             "channel:openai",
			SelectedUpstreamBaseURL:        "https://api.openai.com/v1",
			SelectedUpstreamProviderPreset: "openai",
			RoutingPolicy:                  "p2c",
			RoutingScore:                   0.75,
			RoutingCandidateCount:          2,
			RouteTargetID:                  "target-openai",
			ChannelID:                      "channel-openai",
			CredentialID:                   "default",
			StickyStatus:                   "hit",
			ClientHarness:                  "codex-cli",
			ClientHarnessName:              "Codex CLI",
			ClientHarnessTags:              []string{"streaming"},
		},
		Layout: LayoutInfo{
			ReqHeaderLen: int64(len(requestHeader)),
			ReqBodyLen:   int64(len(requestBody)),
			ResHeaderLen: int64(len(responseHeader)),
			ResBodyLen:   int64(len(responseBody)),
		},
		Usage: UsageInfo{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5},
	}

	recorder := New(dir, false, nil)
	if err := recorder.UpdateLogFile(&LogInfo{
		File:            file,
		Path:            path,
		Header:          header,
		MinimalCassette: minimal,
	}); err != nil {
		t.Fatalf("UpdateLogFile() error = %v", err)
	}

	finalised, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read finalised cassette: %v", err)
	}
	return finalised
}

func firstBytes(data []byte, limit int) string {
	if len(data) <= limit {
		return string(data)
	}
	return string(data[:limit])
}
