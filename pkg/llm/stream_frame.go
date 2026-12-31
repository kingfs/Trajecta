package llm

import (
	"bytes"
	"encoding/json"
)

// One SSE `data:` payload currently feeds two consumers: usage extraction
// (ExtractUsageFromJSON, which unmarshals the frame once or twice) and timeline
// event extraction (appendProviderEvent, which runs an error probe and then a
// second decode into an event-shaped struct). These frame types decode all of
// the fields both consumers need in one json.Unmarshal. Whenever that combined
// decode fails, the pipeline falls back to the original separate decoders, so
// odd payloads keep their historical behaviour byte for byte.

type streamUsageEnvelope struct {
	compatibleUsage
	Usage         *compatibleUsage        `json:"usage"`
	UsageMetadata *compatibleUsage        `json:"usageMetadata"`
	Response      *streamResponseEnvelope `json:"response"`
}

type streamResponseEnvelope struct {
	Usage         *compatibleUsage   `json:"usage"`
	UsageMetadata *compatibleUsage   `json:"usageMetadata"`
	Error         *streamErrorFields `json:"error"`
}

type streamErrorFields struct {
	Message string          `json:"message"`
	Type    string          `json:"type"`
	Code    json.RawMessage `json:"code"`
	Param   json.RawMessage `json:"param"`
	Status  string          `json:"status"`
	Details json.RawMessage `json:"details"`
}

func (u *streamUsageEnvelope) usage() (UsageSummary, bool) {
	if usage, ok := u.compatibleUsage.toUsageSummary(); ok {
		return usage, true
	}
	if u.Usage != nil {
		if usage, ok := u.Usage.toUsageSummary(); ok {
			return usage, true
		}
	}
	if u.UsageMetadata != nil {
		if usage, ok := u.UsageMetadata.toUsageSummary(); ok {
			return usage, true
		}
	}
	if u.Response != nil {
		if u.Response.Usage != nil {
			if usage, ok := u.Response.Usage.toUsageSummary(); ok {
				return usage, true
			}
		}
		if u.Response.UsageMetadata != nil {
			if usage, ok := u.Response.UsageMetadata.toUsageSummary(); ok {
				return usage, true
			}
		}
	}
	return UsageSummary{}, false
}

type streamChatEvent struct {
	Choices []struct {
		Delta struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
			Reasoning        *string `json:"reasoning"`
			ToolCalls        []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
}

type streamResponsesEvent struct {
	Type      string `json:"type"`
	Delta     string `json:"delta"`
	Arguments string `json:"arguments"`
	ItemID    string `json:"item_id"`
	Item      struct {
		ID        string `json:"id"`
		Type      string `json:"type"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"item"`
}

type streamAnthropicEvent struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
	ContentBlock struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
}

type streamGeminiEvent struct {
	PromptFeedback map[string]any `json:"promptFeedback"`
	Candidates     []struct {
		FinishReason  string               `json:"finishReason"`
		SafetyRatings []GeminiSafetyRating `json:"safetyRatings,omitempty"`
		Content       struct {
			Role  string `json:"role"`
			Parts []struct {
				Text         string              `json:"text"`
				Thought      bool                `json:"thought"`
				FunctionCall *GeminiFunctionCall `json:"functionCall"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

type chatStreamFrame struct {
	streamUsageEnvelope
	Type  string             `json:"type"`
	Error *streamErrorFields `json:"error"`
	streamChatEvent
}

type responsesStreamFrame struct {
	streamUsageEnvelope
	Error *streamErrorFields `json:"error"`
	streamResponsesEvent
}

type anthropicStreamFrame struct {
	streamUsageEnvelope
	Error *streamErrorFields `json:"error"`
	streamAnthropicEvent
}

type geminiStreamFrame struct {
	streamUsageEnvelope
	Error *streamErrorFields `json:"error"`
	streamGeminiEvent
}

func rawJSONPresent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func openAIErrorPresent(fields *streamErrorFields) bool {
	return fields != nil &&
		(fields.Message != "" || fields.Type != "" || rawJSONPresent(fields.Code) || rawJSONPresent(fields.Param))
}

func (f *chatStreamFrame) potentialError() bool {
	return f.Type == "response.failed" || openAIErrorPresent(f.Error)
}

func (f *responsesStreamFrame) potentialError() bool {
	return f.Type == "response.failed" || openAIErrorPresent(f.Error)
}

func (f *anthropicStreamFrame) potentialError() bool {
	return f.Type == "error" || (f.Error != nil && (f.Error.Message != "" || f.Error.Type != ""))
}

func (f *geminiStreamFrame) potentialError() bool {
	e := f.Error
	if e == nil {
		return false
	}
	if e.Message != "" || e.Status != "" || rawJSONPresent(e.Details) {
		return true
	}
	if raw := bytes.TrimSpace(e.Code); rawJSONPresent(raw) {
		var code int
		if json.Unmarshal(raw, &code) == nil && code != 0 {
			return true
		}
	}
	return false
}

// decodeStreamUsage extracts usage from one payload with a single decode. A
// payload the combined struct cannot decode falls back to the original
// ExtractUsageFromJSON probes so malformed/surprising fields keep their old
// result.
func decodeStreamUsage(data []byte) (UsageSummary, bool) {
	var envelope streamUsageEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ExtractUsageFromJSON(data)
	}
	return envelope.usage()
}

func (p *ResponsePipeline) recordUsage(usage UsageSummary, ok bool) {
	if !ok {
		return
	}
	p.usage = usage
	p.hasUsage = true
	p.appendUsageEvent(usage)
}

func (p *ResponsePipeline) appendProviderErrorEvent(payload map[string]any) {
	p.appendEvent("llm.output_block", marshalCompactString(payload), map[string]interface{}{"kind": "provider_error"})
}

func (p *ResponsePipeline) fallbackStreamData(data []byte) {
	if usage, ok := ExtractUsageFromJSON(data); ok {
		p.recordUsage(usage, true)
	}
	p.appendProviderEvent(string(data))
}

func (p *ResponsePipeline) consumeStreamData(data []byte) {
	if !p.collectEvents {
		if usage, ok := decodeStreamUsage(data); ok {
			p.recordUsage(usage, true)
		}
		return
	}
	switch NormalizeEndpoint(p.endpoint) {
	case "/v1/chat/completions":
		var frame chatStreamFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			p.fallbackStreamData(data)
			return
		}
		p.recordUsage(frame.usage())
		if frame.potentialError() {
			if payload, ok := parseOpenAIStreamError(string(data)); ok {
				p.appendProviderErrorEvent(payload)
				return
			}
		}
		p.emitChatEvent(&frame.streamChatEvent)
	case "/v1/responses":
		var frame responsesStreamFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			p.fallbackStreamData(data)
			return
		}
		p.recordUsage(frame.usage())
		if frame.potentialError() {
			if payload, ok := parseOpenAIStreamError(string(data)); ok {
				p.appendProviderErrorEvent(payload)
				return
			}
		}
		p.emitResponsesEvent(&frame.streamResponsesEvent)
	case "/v1/messages":
		var frame anthropicStreamFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			p.fallbackStreamData(data)
			return
		}
		p.recordUsage(frame.usage())
		if frame.potentialError() {
			if payload, ok := parseAnthropicStreamError(string(data)); ok {
				p.appendProviderErrorEvent(payload)
				return
			}
		}
		p.emitAnthropicEvent(&frame.streamAnthropicEvent)
	case "/v1beta/models:generateContent", "/v1beta/models:streamGenerateContent":
		var frame geminiStreamFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			p.fallbackStreamData(data)
			return
		}
		p.recordUsage(frame.usage())
		if frame.potentialError() {
			if payload, ok := parseGoogleStreamError(string(data)); ok {
				p.appendProviderErrorEvent(payload)
				return
			}
		}
		p.emitGeminiEvent(&frame.streamGeminiEvent)
	case "/v1/publishers/models:generateContent", "/v1/publishers/models:streamGenerateContent":
		var frame geminiStreamFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			p.fallbackStreamData(data)
			return
		}
		p.recordUsage(frame.usage())
		if frame.potentialError() {
			if payload, ok := parseVertexStreamError(string(data)); ok {
				p.appendProviderErrorEvent(payload)
				return
			}
		}
		p.emitGeminiEvent(&frame.streamGeminiEvent)
	default:
		if usage, ok := decodeStreamUsage(data); ok {
			p.recordUsage(usage, true)
		}
	}
}

func (p *ResponsePipeline) emitChatEvent(chunk *streamChatEvent) {
	if chunk == nil {
		return
	}
	for _, choice := range chunk.Choices {
		if choice.Delta.Content != nil && *choice.Delta.Content != "" {
			p.appendEvent("llm.output_text.delta", *choice.Delta.Content, nil)
		}
		if reasoning := firstNonEmpty(derefString(choice.Delta.ReasoningContent), derefString(choice.Delta.Reasoning)); reasoning != "" {
			p.appendEvent("llm.reasoning.delta", reasoning, nil)
		}
		for _, tc := range choice.Delta.ToolCalls {
			p.appendEvent("llm.tool_call.delta", "", map[string]interface{}{
				"id":        tc.ID,
				"type":      firstNonEmpty(tc.Type, "function"),
				"name":      tc.Function.Name,
				"arguments": tc.Function.Arguments,
			})
		}
	}
}

func (p *ResponsePipeline) emitResponsesEvent(env *streamResponsesEvent) {
	if env == nil {
		return
	}
	switch env.Type {
	case "response.output_text.delta":
		p.appendEvent("llm.output_text.delta", env.Delta, nil)
	case "response.refusal.delta":
		p.appendEvent("llm.output_text.delta", env.Delta, map[string]interface{}{"kind": "refusal"})
	case "response.reasoning_text.delta":
		p.appendEvent("llm.reasoning.delta", env.Delta, nil)
	case "response.reasoning_summary_text.delta":
		p.appendEvent("llm.reasoning.delta", env.Delta, nil)
	case "response.function_call_arguments.delta":
		p.appendEvent("llm.tool_call.delta", "", map[string]interface{}{
			"id":        env.ItemID,
			"arguments": env.Delta,
		})
	case "response.output_item.added", "response.output_item.done":
		if env.Item.Type == "function_call" || hasCallSuffix(env.Item.Type) {
			attrs := map[string]interface{}{
				"id":   firstNonEmpty(env.Item.CallID, env.Item.ID),
				"name": firstNonEmpty(env.Item.Name, env.Item.Type),
				"type": env.Item.Type,
			}
			if env.Item.Arguments != "" {
				attrs["arguments"] = env.Item.Arguments
			}
			p.appendEvent("llm.tool_call", "", attrs)
		}
	}
}

func hasCallSuffix(value string) bool {
	const suffix = "_call"
	return len(value) >= len(suffix) && value[len(value)-len(suffix):] == suffix
}

func (p *ResponsePipeline) emitAnthropicEvent(chunk *streamAnthropicEvent) {
	if chunk == nil {
		return
	}
	switch chunk.Type {
	case "content_block_delta":
		switch chunk.Delta.Type {
		case "text_delta":
			p.appendEvent("llm.output_text.delta", chunk.Delta.Text, nil)
		case "thinking_delta":
			p.appendEvent("llm.reasoning.delta", firstNonEmpty(chunk.Delta.Thinking, chunk.Delta.Text), nil)
		case "input_json_delta":
			p.appendEvent("llm.tool_call.delta", "", map[string]interface{}{
				"index":     chunk.Index,
				"arguments": chunk.Delta.PartialJSON,
			})
		}
	case "content_block_start":
		if chunk.ContentBlock.Type == "tool_use" {
			p.appendEvent("llm.tool_call", "", map[string]interface{}{
				"id":   chunk.ContentBlock.ID,
				"name": chunk.ContentBlock.Name,
			})
		}
	}
}

func (p *ResponsePipeline) emitGeminiEvent(chunk *streamGeminiEvent) {
	if chunk == nil {
		return
	}
	if len(chunk.PromptFeedback) > 0 {
		p.appendEvent("llm.output_block", marshalCompactString(chunk.PromptFeedback), map[string]interface{}{
			"kind": "prompt_feedback",
		})
	}
	for _, candidate := range chunk.Candidates {
		for _, part := range candidate.Content.Parts {
			role := firstNonEmpty(candidate.Content.Role, "model")
			switch {
			case part.FunctionCall != nil:
				p.appendEvent("llm.tool_call.delta", "", map[string]interface{}{
					"id":        "",
					"type":      "function",
					"name":      part.FunctionCall.Name,
					"arguments": part.FunctionCall.argsText(),
					"role":      role,
				})
			case part.Thought:
				if part.Text != "" {
					p.appendEvent("llm.reasoning.delta", part.Text, map[string]interface{}{"role": role})
				}
			case part.Text != "":
				p.appendEvent("llm.output_text.delta", part.Text, map[string]interface{}{
					"role": role,
				})
			}
		}
		for _, rating := range candidate.SafetyRatings {
			if !rating.Blocked {
				continue
			}
			p.appendEvent("llm.output_block", marshalCompactString(rating), map[string]interface{}{
				"kind":        "safety",
				"category":    rating.Category,
				"probability": rating.Probability,
			})
		}
		if candidate.FinishReason != "" && candidate.FinishReason != "STOP" {
			p.appendEvent("llm.output_block", candidate.FinishReason, map[string]interface{}{
				"kind": "finish_reason",
			})
		}
	}
}
