package llm

import (
	"reflect"
	"testing"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type streamFrameParityFixture struct {
	name     string
	provider string
	endpoint string
	payload  string
}

func TestStreamFrameSingleDecodeMatchesLegacyExtraction(t *testing.T) {
	fixtures := []streamFrameParityFixture{
		{
			name:     "chat text and usage",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/chat/completions",
			payload:  `{"choices":[{"delta":{"content":"hello"}}],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`,
		},
		{
			name:     "chat reasoning spellings and tool calls",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/chat/completions",
			payload:  `{"choices":[{"delta":{"reasoning_content":"deep","reasoning":"fallback","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":1}"}}]}}]}`,
		},
		{
			name:     "chat malformed usage leaves event extraction intact",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/chat/completions",
			payload:  `{"choices":[{"delta":{"content":"still emitted"}}],"usage":{"prompt_tokens":"bad"}}`,
		},
		{
			name:     "chat top-level error",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/chat/completions",
			payload:  `{"error":{"message":"boom","type":"server_error","code":"bad","param":null}}`,
		},
		{
			name:     "responses text delta",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"type":"response.output_text.delta","delta":"hello"}`,
		},
		{
			name:     "responses refusal and reasoning",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"type":"response.refusal.delta","delta":"no"}`,
		},
		{
			name:     "responses reasoning summary",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"type":"response.reasoning_summary_text.delta","delta":"thinking"}`,
		},
		{
			name:     "responses function call arguments",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"a\":1}"}`,
		},
		{
			name:     "responses custom tool call item",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"type":"response.output_item.done","item":{"id":"ct_1","type":"custom_tool_call","call_id":"call_custom","name":"policy_guard","arguments":"{\"topic\":\"restricted\"}"}}`,
		},
		{
			name:     "responses completed usage",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"type":"response.completed","response":{"usage":{"input_tokens":7048,"output_tokens":28,"total_tokens":7076}}}`,
		},
		{
			name:     "responses failed error",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"type":"response.failed","response":{"error":{"message":"stream aborted","type":"server_error","code":"stream_aborted"}}}`,
		},
		{
			name:     "responses error and usage",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/responses",
			payload:  `{"error":{"message":"quota","type":"insufficient_quota"},"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`,
		},
		{
			name:     "anthropic text delta",
			provider: ProviderAnthropic,
			endpoint: "/v1/messages",
			payload:  `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
		},
		{
			name:     "anthropic thinking delta",
			provider: ProviderAnthropic,
			endpoint: "/v1/messages",
			payload:  `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}`,
		},
		{
			name:     "anthropic tool json delta and block start",
			provider: ProviderAnthropic,
			endpoint: "/v1/messages",
			payload:  `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"search"}}`,
		},
		{
			name:     "anthropic tool json delta",
			provider: ProviderAnthropic,
			endpoint: "/v1/messages",
			payload:  `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"q\":"}}`,
		},
		{
			name:     "anthropic message start ignores nested usage like before",
			provider: ProviderAnthropic,
			endpoint: "/v1/messages",
			payload:  `{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
		},
		{
			name:     "anthropic error",
			provider: ProviderAnthropic,
			endpoint: "/v1/messages",
			payload:  `{"type":"error","error":{"type":"overloaded_error","message":"stream overloaded"}}`,
		},
		{
			name:     "gemini text and thought and call",
			provider: ProviderGoogleGenAI,
			endpoint: "/v1beta/models:streamGenerateContent",
			payload:  `{"candidates":[{"content":{"role":"model","parts":[{"text":"answer"},{"text":"thinking","thought":true},{"functionCall":{"name":"weather","args":{"city":"SH"}}}]}}]}`,
		},
		{
			name:     "gemini safety and finish reason",
			provider: ProviderGoogleGenAI,
			endpoint: "/v1beta/models:streamGenerateContent",
			payload:  `{"candidates":[{"finishReason":"SAFETY","safetyRatings":[{"category":"HARM_CATEGORY_HATE_SPEECH","probability":"HIGH","blocked":true}]}]}`,
		},
		{
			name:     "gemini prompt feedback and usage",
			provider: ProviderGoogleGenAI,
			endpoint: "/v1beta/models:streamGenerateContent",
			payload:  `{"promptFeedback":{"blockReason":"SAFETY"},"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":7,"totalTokenCount":10}}`,
		},
		{
			name:     "gemini error",
			provider: ProviderGoogleGenAI,
			endpoint: "/v1beta/models:streamGenerateContent",
			payload:  `{"error":{"code":429,"message":"stream quota exceeded","status":"RESOURCE_EXHAUSTED"}}`,
		},
		{
			name:     "gemini string error code falls through to event decode",
			provider: ProviderGoogleGenAI,
			endpoint: "/v1beta/models:streamGenerateContent",
			payload:  `{"error":{"code":"bad"},"candidates":[{"content":{"role":"model","parts":[{"text":"still ok"}]}}]}`,
		},
		{
			name:     "vertex error",
			provider: ProviderVertexNative,
			endpoint: "/v1/publishers/models:streamGenerateContent",
			payload:  `{"error":{"code":403,"message":"vertex stream denied","status":"PERMISSION_DENIED"}}`,
		},
		{
			name:     "malformed json",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/chat/completions",
			payload:  `{"choices":[`,
		},
		{
			name:     "non-object json",
			provider: ProviderOpenAICompatible,
			endpoint: "/v1/chat/completions",
			payload:  `"just a string"`,
		},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			legacy := NewResponsePipeline(fixture.provider, fixture.endpoint, true)
			if usage, ok := ExtractUsageFromJSON([]byte(fixture.payload)); ok {
				legacy.recordUsage(usage, true)
			}
			legacy.appendProviderEvent(fixture.payload)

			got := NewResponsePipeline(fixture.provider, fixture.endpoint, true)
			got.Feed([]byte("data: " + fixture.payload + "\n"))

			legacyUsage, legacyHasUsage := legacy.Usage()
			gotUsage, gotHasUsage := got.Usage()
			if legacyHasUsage != gotHasUsage || legacyUsage != gotUsage {
				t.Fatalf("usage mismatch: legacy=(%+v,%v) got=(%+v,%v)", legacyUsage, legacyHasUsage, gotUsage, gotHasUsage)
			}
			legacyEvents := withoutEventTimes(legacy.Events())
			gotEvents := withoutEventTimes(got.Events())
			if !reflect.DeepEqual(legacyEvents, gotEvents) {
				t.Fatalf("events mismatch:\nlegacy=%#v\ngot=%#v", legacyEvents, gotEvents)
			}
		})
	}
}

func withoutEventTimes(events []recordfile.RecordEvent) []recordfile.RecordEvent {
	if events == nil {
		return nil
	}
	out := make([]recordfile.RecordEvent, len(events))
	for i := range events {
		out[i] = recordfile.RecordEvent{
			Type:        events[i].Type,
			Method:      events[i].Method,
			URL:         events[i].URL,
			StatusCode:  events[i].StatusCode,
			IsStream:    events[i].IsStream,
			HeaderBytes: events[i].HeaderBytes,
			BodyBytes:   events[i].BodyBytes,
			Message:     events[i].Message,
			Attributes:  events[i].Attributes,
		}
	}
	return out
}

func TestResponsePipelineSkipEventsOnlyExtractsUsage(t *testing.T) {
	payload := []byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15}}}\n\n")
	pipeline := NewResponsePipelineWithOptions(ProviderOpenAICompatible, "/v1/responses", true, ResponsePipelineOptions{SkipEvents: true})
	pipeline.Feed(payload)
	pipeline.Finalize()
	usage, ok := pipeline.Usage()
	if !ok || usage.PromptTokens != 10 || usage.CompletionTokens != 5 || usage.TotalTokens != 15 {
		t.Fatalf("usage = %+v ok=%v", usage, ok)
	}
	if events := pipeline.Events(); len(events) != 0 {
		t.Fatalf("skip-events pipeline collected %d events: %+v", len(events), events)
	}
}
