package xirobserve

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/analyzer"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func chatStreamChunk(t *testing.T, content string) string {
	t.Helper()
	payload := map[string]any{
		"id":    "chatcmpl-split",
		"model": "gpt-5-split",
		"choices": []any{
			map[string]any{
				"index": 0,
				"delta": map[string]any{"content": content},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return "data: " + string(raw) + "\n\n"
}

// TestStreamedDetectionReassemblesAcrossSSEFrames pins the product's answer to
// "scan SSE chunks": the SSE decoder and stream assembler join text deltas
// before the observation detectors run, so a credential or an ANSI sequence
// split across event frames is still detected as one value. Scanning raw SSE
// frames instead would miss it and would also feed JSON punctuation to the
// literal rules.
func TestStreamedDetectionReassemblesAcrossSSEFrames(t *testing.T) {
	const slack = "xox" +
		"b-" +
		"123456789012-" +
		"123456789012-" +
		"AbCdEfGhIjKlMnOpQrStUvWx"
	// Split the token between SSE frames, split the zero-width character from
	// the surrounding ASCII across a frame boundary, and split the CSI final
	// byte from its ESC [ prefix.
	sse := chatStreamChunk(t, "hello "+slack[:19]) +
		chatStreamChunk(t, slack[19:]+" i") +
		chatStreamChunk(t, "\u200bg\u200bn \x1b[") +
		chatStreamChunk(t, "31mred\x1b[0m") +
		"data: {\"id\":\"chatcmpl-split\",\"model\":\"gpt-5-split\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"

	input := observe.ParseInput{
		Header: recordfile.RecordHeader{Meta: recordfile.MetaData{
			Provider:  llm.ProviderOpenAICompatible,
			Operation: llm.OperationChatCompletions,
			Endpoint:  "/v1/chat/completions",
			Model:     "gpt-5-split",
		}},
		RequestBody:  []byte(`{"model":"gpt-5-split","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
		ResponseBody: []byte(sse),
		IsStream:     true,
	}
	obs, err := Parse(context.Background(), input)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !strings.Contains(obs.Stream.AccumulatedText, slack) {
		t.Fatalf("accumulated text did not reassemble the split token: %q", obs.Stream.AccumulatedText)
	}
	findings, err := analyzer.NewRunner().Analyze(context.Background(), obs)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	want := []struct {
		category string
		title    string
	}{
		{"credential_leak", "slack.token"},
		{"hidden_content", "hidden.ascii_smuggling"},
		{"terminal_escape", "terminal.ansi_csi"},
	}
	for _, tc := range want {
		found := false
		for _, f := range findings {
			if f.Category == tc.category && strings.Contains(f.Title, tc.title) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing split-frame finding %s/%s; got %v", tc.category, tc.title, findingSignatureForTest(findings))
		}
	}
}

func findingSignatureForTest(findings []observe.Finding) []string {
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Category+"/"+f.Title)
	}
	return out
}
