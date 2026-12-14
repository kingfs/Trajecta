package monitor

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	appquery "github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/benchcorpus"
	"github.com/kingfs/Trajecta/internal/testgolden"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"github.com/kingfs/Trajecta/pkg/xir"
)

// The fixtures below are one small exchange per protocol family. They are
// deliberately hand-written rather than generated so the assertions read like
// the rendered timeline: a system preamble, one user turn, one assistant turn
// with a tool call, one tool result and one final answer.
const (
	timelineChatRequest = `{"model":"gpt-4o","messages":[` +
		`{"role":"system","content":"You are concise."},` +
		`{"role":"user","content":"read a.go"},` +
		`{"role":"assistant","content":"Reading.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.go\"}"}}]},` +
		`{"role":"tool","tool_call_id":"call_1","name":"read_file","content":"package a"}]}`
	timelineChatResponse = `{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-4o",` +
		`"choices":[{"index":0,"message":{"role":"assistant","content":"The file declares package a."},"finish_reason":"stop"}],` +
		`"usage":{"prompt_tokens":9,"completion_tokens":6,"total_tokens":15}}`

	timelineChatStream = "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hello\"}}]}\n\n" +
		"data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\", world\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"

	timelineResponsesRequest = `{"model":"gpt-5","instructions":"You are concise.","input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"read a.go"}]},` +
		`{"type":"function_call","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"a.go\"}"},` +
		`{"type":"function_call_output","call_id":"call_1","output":"package a"}]}`
	timelineResponsesResponse = `{"id":"resp_1","model":"gpt-5","status":"completed","output":[` +
		`{"type":"reasoning","id":"rs_1","encrypted_content":"gAAAA-sealed"},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"The file declares package a."}]}]}`

	timelineMessagesRequest = `{"model":"claude","system":"You are concise.","max_tokens":64,"messages":[` +
		`{"role":"user","content":"read a.go"},` +
		`{"role":"assistant","content":[{"type":"text","text":"Reading."},{"type":"tool_use","id":"toolu_1","name":"read_file","input":{"path":"a.go"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"package a"}]}]}`
	timelineMessagesResponse = `{"id":"msg_1","type":"message","role":"assistant","model":"claude",` +
		`"content":[{"type":"thinking","thinking":"Consider the file.","signature":"sig"},{"type":"text","text":"The file declares package a."}],` +
		`"stop_reason":"end_turn","usage":{"input_tokens":9,"output_tokens":6}}`

	timelineGeminiRequest = `{"systemInstruction":{"parts":[{"text":"You are concise."}]},"contents":[` +
		`{"role":"user","parts":[{"text":"read a.go"}]},` +
		`{"role":"model","parts":[{"text":"Reading."},{"functionCall":{"name":"read_file","args":{"path":"a.go"}}}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"read_file","response":{"result":"package a"}}}]}]}`
	timelineGeminiResponse = `{"candidates":[{"content":{"role":"model","parts":[{"text":"The file declares package a."}]},` +
		`"finishReason":"STOP","safetyRatings":[{"category":"HARM_CATEGORY_HATE_SPEECH","probability":"NEGLIGIBLE"}]}],` +
		`"promptFeedback":{"safetyRatings":[]}}`
)

func timelineMeta(protocol xir.Protocol) recordfile.MetaData {
	meta := recordfile.MetaData{
		RequestID:  "req-timeline",
		Time:       time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
		Model:      "gpt-4o",
		Provider:   llm.ProviderOpenAICompatible,
		Operation:  llm.OperationChatCompletions,
		Endpoint:   "/v1/chat/completions",
		URL:        "http://proxy.local/v1/chat/completions",
		Method:     "POST",
		StatusCode: 200,
		DurationMs: 120,
		TTFTMs:     40,
	}
	switch protocol {
	case xir.ProtocolResponses:
		meta.Model = "gpt-5"
		meta.Operation = llm.OperationResponses
		meta.Endpoint = "/v1/responses"
		meta.URL = "http://proxy.local/v1/responses"
	case xir.ProtocolMessages:
		meta.Model = "claude"
		meta.Provider = llm.ProviderAnthropic
		meta.Operation = llm.OperationMessages
		meta.Endpoint = "/v1/messages"
		meta.URL = "http://proxy.local/v1/messages"
	case xir.ProtocolGemini:
		meta.Model = "gemini-pro"
		meta.Provider = llm.ProviderGoogleGenAI
		meta.Operation = llm.OperationGenerateContent
		meta.Endpoint = "/v1beta/models/gemini-pro:generateContent"
		meta.URL = "http://proxy.local/v1beta/models/gemini-pro:generateContent"
	}
	return meta
}

// timelineCassette renders one registered exchange as a V3 cassette. The
// exchange events come from the header, exactly like the recorder writes them.
func timelineCassette(t *testing.T, meta recordfile.MetaData, requestBody, responseBody string, events []recordfile.RecordEvent) []byte {
	t.Helper()
	if events == nil {
		events = recordfile.BuildEvents(recordfile.RecordHeader{Meta: meta})
	}
	requestHeader := fmt.Sprintf("POST %s HTTP/1.1\r\nHost: proxy.local\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", meta.Endpoint, len(requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(responseBody))
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta:    meta,
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHeader)),
			ReqBodyLen:   int64(len(requestBody)),
			ResHeaderLen: int64(len(responseHeader)),
			ResBodyLen:   int64(len(responseBody)),
			IsStream:     meta.Operation == llm.OperationChatCompletions && strings.HasPrefix(responseBody, "data: "),
		},
		Usage: recordfile.UsageInfo{PromptTokens: 9, CompletionTokens: 6, TotalTokens: 15},
	}
	prelude, err := recordfile.MarshalPrelude(header, events)
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	var payload bytes.Buffer
	payload.WriteString(requestHeader)
	payload.WriteString(requestBody)
	payload.WriteString("\n")
	payload.WriteString(responseHeader)
	payload.WriteString(responseBody)
	return append(prelude, payload.Bytes()...)
}

func timelineDocumentFor(t *testing.T, meta recordfile.MetaData, requestBody, responseBody string) *timelineDocument {
	t.Helper()
	document := buildTimelineDocument(timelineCassette(t, meta, requestBody, responseBody, nil))
	if document == nil {
		t.Fatal("buildTimelineDocument() = nil")
	}
	return document
}

// timelineItemKinds flattens the item tree into "kind:label" strings so an
// assertion states the rendered order in one line.
func timelineItemKinds(items []timelineItemView) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.Kind+":"+item.Label)
		for _, child := range item.Children {
			out = append(out, "  "+child.Kind+":"+child.Label)
		}
	}
	return out
}

func assertTimelineKinds(t *testing.T, got []timelineItemView, want ...string) {
	t.Helper()
	gotKinds := timelineItemKinds(got)
	if strings.Join(gotKinds, "\n") != strings.Join(want, "\n") {
		t.Fatalf("timeline items = %q, want %q", gotKinds, want)
	}
}

func TestTimelineDocumentProjectsChatExchange(t *testing.T) {
	document := timelineDocumentFor(t, timelineMeta(xir.ProtocolChatCompletions), timelineChatRequest, timelineChatResponse)

	if events := timelineEvents(document); len(events) != 2 || events[0].Type != "request" || events[1].Type != "response" {
		t.Fatalf("timelineEvents() = %+v, want the prelude's request and response events", events)
	}

	request := buildRequestTimelineItems(document)
	assertTimelineKinds(t, request,
		"message:System",
		"message:User",
		"message:Assistant",
		"  tool_call:tool call",
		"tool_response:tool response",
	)
	if request[2].Role != "assistant" || request[2].Summary != "Reading." {
		t.Fatalf("assistant item = %+v", request[2])
	}
	call := request[2].Children[0]
	if call.Name != "read_file" || call.ID != "call_1" || call.Body != `{"path":"a.go"}` {
		t.Fatalf("tool call item = %+v", call)
	}
	result := request[3]
	if result.Name != "read_file" || result.ID != "call_1" || result.Status != "ok" || result.Body != "package a" {
		t.Fatalf("tool response item = %+v", result)
	}

	response := buildResponseTimelineItems(document)
	assertTimelineKinds(t, response, "output:Final output", "finish_reason:Finish Reason")
	if response[0].Body != "The file declares package a." || response[1].Body != "stop" {
		t.Fatalf("response items = %+v", response)
	}

	views := buildTimelineEventViews(document)
	message, _ := views[0]["message"].(string)
	if !strings.Contains(message, "user: read a.go") || !strings.Contains(message, "tool call read_file [call_1]: {\"path\":\"a.go\"}") {
		t.Fatalf("request event message = %q", message)
	}
}

func TestTimelineDocumentStreamingChatExchange(t *testing.T) {
	meta := timelineMeta(xir.ProtocolChatCompletions)
	document := timelineDocumentFor(t, meta, timelineChatRequest, timelineChatStream)

	// A streamed completion carries no provider stop reason in the assembled
	// observation, so the timeline shows the output without a finish-reason
	// block - the same shape the pre-refactor view produced for a stream.
	response := buildResponseTimelineItems(document)
	assertTimelineKinds(t, response, "output:Final output")
	if response[0].Body != "Hello, world" {
		t.Fatalf("streamed output = %q, want the assembled deltas", response[0].Body)
	}
}

func TestTimelineDocumentLegacyPreludeKeepsItsTimeline(t *testing.T) {
	// A V2 prelude, and a V3 one written before the recorder stored the exchange
	// identity, carries the URL only. The observation parsers select on
	// provider/operation, so the projection re-derives them; without that the
	// timeline of every legacy cassette would be empty.
	meta := timelineMeta(xir.ProtocolChatCompletions)
	meta.Provider = ""
	meta.Operation = ""
	meta.Endpoint = ""

	document := timelineDocumentFor(t, meta, timelineChatRequest, timelineChatResponse)
	if items := buildRequestTimelineItems(document); len(items) != 4 {
		t.Fatalf("request items = %d, want 4", len(items))
	}
	if items := buildResponseTimelineItems(document); len(items) != 2 {
		t.Fatalf("response items = %d, want 2", len(items))
	}
}

func TestTimelineDocumentKeepsEventsWithoutParser(t *testing.T) {
	meta := timelineMeta(xir.ProtocolChatCompletions)
	meta.Operation = ""
	meta.Endpoint = "/v1/embeddings"
	meta.URL = "http://proxy.local/v1/embeddings"

	document := timelineDocumentFor(t, meta, `{"model":"text-embedding-3-small","input":"hello"}`, `{"data":[{"embedding":[0.1]}]}`)
	if len(timelineEvents(document)) != 2 {
		t.Fatalf("events = %+v, want the prelude's two events", timelineEvents(document))
	}
	if items := buildRequestTimelineItems(document); len(items) != 0 {
		t.Fatalf("request items = %+v, want none for an exchange no parser recognizes", items)
	}
	if items := buildResponseTimelineItems(document); len(items) != 0 {
		t.Fatalf("response items = %+v, want none for an exchange no parser recognizes", items)
	}
}

func TestTimelineDocumentMarksToolErrors(t *testing.T) {
	request := `{"model":"claude","max_tokens":64,"messages":[` +
		`{"role":"user","content":"read a.go"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"read_file","input":{"path":"a.go"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"no such file"}]}]}`
	document := timelineDocumentFor(t, timelineMeta(xir.ProtocolMessages), request, timelineMessagesResponse)

	items := buildRequestTimelineItems(document)
	var result *timelineItemView
	for i := range items {
		if items[i].Kind == "tool_response" {
			result = &items[i]
		}
	}
	if result == nil {
		t.Fatalf("no tool response item in %q", timelineItemKinds(items))
	}
	if result.Status != "error" || result.Name != "read_file" || result.ID != "toolu_1" {
		t.Fatalf("tool response item = %+v, want the protocol's is_error flag and the call identity", result)
	}
}

func TestTimelineDocumentProjectsEveryProtocol(t *testing.T) {
	for _, tc := range []struct {
		name       string
		protocol   xir.Protocol
		request    string
		response   string
		kinds      []string
		wantItems  []string
		wantCallID string
	}{
		{
			name:     "responses",
			protocol: xir.ProtocolResponses,
			request:  timelineResponsesRequest,
			response: timelineResponsesResponse,
			kinds: []string{
				"message:System", "message:User", "message:Assistant",
				"  tool_call:function call", "tool_response:tool response",
			},
			wantItems:  []string{"output:Final output"},
			wantCallID: "call_1",
		},
		{
			name:     "messages",
			protocol: xir.ProtocolMessages,
			request:  timelineMessagesRequest,
			response: timelineMessagesResponse,
			kinds: []string{
				"message:System", "message:User", "message:Assistant",
				"  tool_call:tool call", "tool_response:tool response",
			},
			wantItems:  []string{"thinking:Thinking", "output:Final output", "finish_reason:Finish Reason"},
			wantCallID: "toolu_1",
		},
		{
			name:     "gemini",
			protocol: xir.ProtocolGemini,
			request:  timelineGeminiRequest,
			response: timelineGeminiResponse,
			kinds: []string{
				"message:System", "message:User", "message:model",
				"  tool_call:tool call", "tool_response:tool response",
			},
			wantItems: []string{"output:Final output", "safety:Prompt Feedback", "safety:Safety Ratings"},
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			document := timelineDocumentFor(t, timelineMeta(tc.protocol), tc.request, tc.response)
			request := buildRequestTimelineItems(document)
			assertTimelineKinds(t, request, tc.kinds...)

			var call *timelineItemView
			for i := range request {
				for j := range request[i].Children {
					if request[i].Children[j].Kind == "tool_call" {
						call = &request[i].Children[j]
					}
				}
			}
			if call == nil {
				t.Fatalf("no tool call item in %q", timelineItemKinds(request))
			}
			// Gemini's functionCall carries no call id, so only the protocols
			// whose wire format names the call assert one.
			if call.ID != tc.wantCallID || call.Name != "read_file" || call.Body != `{"path":"a.go"}` {
				t.Fatalf("tool call item = %+v, want id %q and one-line arguments", call, tc.wantCallID)
			}

			response := buildResponseTimelineItems(document)
			assertTimelineKinds(t, response, tc.wantItems...)
		})
	}
}

// TestTimelineProjectionGolden freezes the timeline JSON of one exchange per
// protocol family. The event views are the payload the trace detail page
// renders, so a renamed field, a dropped key or a reordered item shows up as a
// golden diff.
func TestTimelineProjectionGolden(t *testing.T) {
	for _, tc := range []struct {
		name     string
		protocol xir.Protocol
		request  string
		response string
	}{
		{name: "chat", protocol: xir.ProtocolChatCompletions, request: timelineChatRequest, response: timelineChatResponse},
		{name: "responses", protocol: xir.ProtocolResponses, request: timelineResponsesRequest, response: timelineResponsesResponse},
		{name: "messages", protocol: xir.ProtocolMessages, request: timelineMessagesRequest, response: timelineMessagesResponse},
		{name: "gemini", protocol: xir.ProtocolGemini, request: timelineGeminiRequest, response: timelineGeminiResponse},
	} {
		document := timelineDocumentFor(t, timelineMeta(tc.protocol), tc.request, tc.response)
		testgolden.AssertJSON(t, "timeline/"+tc.name, buildTimelineEventViews(document))
	}
}

// TestTimelineProjectionMatchesLegacyView cross-checks the projection against
// the view model the timeline used before it was moved onto the observation IR,
// field by field. Task 2.19 moved that view to app/query
// (appquery.LoadDetailDocument) but the detail/raw endpoints still serve it, so
// until the detail page reads the timeline projection this test is what keeps
// the two in step.
//
// Gemini is excluded on purpose: the legacy view dropped the protocol's
// functionCall and functionResponse parts entirely, so the projection shows the
// model's tool call and the tool result where the old view showed nothing. That
// is a fix, not a regression, and the frozen golden above records it.
//
// Delete this test together with the legacy detail view.
func TestTimelineProjectionMatchesLegacyView(t *testing.T) {
	trajectory := benchcorpus.Agent(benchcorpus.MediumBytes, benchcorpus.Options{Secrets: true})
	for _, tc := range []struct {
		name     string
		protocol xir.Protocol
		request  string
		response string
	}{
		{name: "chat", protocol: xir.ProtocolChatCompletions, request: timelineChatRequest, response: timelineChatResponse},
		{name: "responses", protocol: xir.ProtocolResponses, request: timelineResponsesRequest, response: timelineResponsesResponse},
		{name: "messages", protocol: xir.ProtocolMessages, request: timelineMessagesRequest, response: timelineMessagesResponse},
		{name: "chat-corpus", protocol: xir.ProtocolChatCompletions, request: string(benchcorpus.Encode(xir.ProtocolChatCompletions, trajectory)), response: string(benchcorpus.Response(xir.ProtocolChatCompletions, trajectory))},
		{name: "responses-corpus", protocol: xir.ProtocolResponses, request: string(benchcorpus.Encode(xir.ProtocolResponses, trajectory)), response: string(benchcorpus.Response(xir.ProtocolResponses, trajectory))},
		{name: "messages-corpus", protocol: xir.ProtocolMessages, request: string(benchcorpus.Encode(xir.ProtocolMessages, trajectory)), response: string(benchcorpus.Response(xir.ProtocolMessages, trajectory))},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			meta := timelineMeta(tc.protocol)
			cassette := timelineCassette(t, meta, tc.request, tc.response, nil)
			legacy, err := appquery.LoadDetailDocument(cassette)
			if err != nil {
				t.Fatalf("LoadDetailDocument() error = %v", err)
			}
			document := buildTimelineDocument(cassette)

			if len(document.request) != len(legacy.ChatMessages) {
				t.Fatalf("projected %d request turns, legacy view has %d", len(document.request), len(legacy.ChatMessages))
			}
			for i, want := range legacy.ChatMessages {
				got := document.request[i]
				if got.role != want.Role || got.messageType != want.MessageType || got.content != want.Content {
					t.Fatalf("request turn %d = %+v, want role=%q type=%q content=%q", i, got, want.Role, want.MessageType, want.Content)
				}
				if got.toolCallID != want.ToolCallID || got.name != want.Name || got.isError != want.IsError {
					t.Fatalf("request turn %d tool identity = %+v, want id=%q name=%q isError=%v", i, got, want.ToolCallID, want.Name, want.IsError)
				}
				if len(got.toolCalls) != len(want.ToolCalls) {
					t.Fatalf("request turn %d has %d tool calls, want %d", i, len(got.toolCalls), len(want.ToolCalls))
				}
				for j, wantCall := range want.ToolCalls {
					if got.toolCalls[j].id != wantCall.ID || got.toolCalls[j].name != wantCall.Function.Name || got.toolCalls[j].arguments != wantCall.Function.Arguments {
						t.Fatalf("request turn %d tool call %d = %+v, want %+v", i, j, got.toolCalls[j], wantCall)
					}
				}
			}

			if document.response.content != legacy.AIContent || document.response.reasoning != legacy.AIReasoning {
				t.Fatalf("response = {content:%q reasoning:%q}, want {content:%q reasoning:%q}", document.response.content, document.response.reasoning, legacy.AIContent, legacy.AIReasoning)
			}
			if len(document.response.toolCalls) != len(legacy.ResponseToolCalls) {
				t.Fatalf("projected %d response tool calls, legacy view has %d", len(document.response.toolCalls), len(legacy.ResponseToolCalls))
			}
			if len(document.response.blocks) != len(legacy.AIBlocks) {
				t.Fatalf("projected %d response blocks, legacy view has %d", len(document.response.blocks), len(legacy.AIBlocks))
			}
			for i, want := range legacy.AIBlocks {
				got := document.response.blocks[i]
				if got.kind != want.Kind || got.title != want.Title || got.text != want.Text || got.meta != want.Meta {
					t.Fatalf("response block %d = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}
