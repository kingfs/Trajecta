package llm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type UsageSummary = recordfile.UsageInfo

type ResponsePipeline struct {
	provider  string
	endpoint  string
	isStream  bool
	startedAt time.Time

	lineBuf       []byte
	lineDiscarded bool
	tailBuf       []byte
	usage         UsageSummary
	hasUsage      bool
	events        []recordfile.RecordEvent
	// collectEvents builds the llm.* timeline events for the cassette prelude.
	// Minimal cassettes drop every event, so they use a usage-only pipeline: one
	// decode per SSE frame, no event allocation and no error-payload probe.
	collectEvents bool
}

// ResponsePipelineOptions tunes event collection. The zero value keeps the
// historical behaviour (usage plus llm.* event extraction).
type ResponsePipelineOptions struct {
	SkipEvents bool
}

func NewResponsePipeline(provider string, endpoint string, isStream bool) *ResponsePipeline {
	return NewResponsePipelineWithOptions(provider, endpoint, isStream, ResponsePipelineOptions{})
}

func NewResponsePipelineWithOptions(provider string, endpoint string, isStream bool, opts ResponsePipelineOptions) *ResponsePipeline {
	return &ResponsePipeline{
		provider:      provider,
		endpoint:      endpoint,
		isStream:      isStream,
		startedAt:     time.Now(),
		collectEvents: !opts.SkipEvents,
	}
}

func DetectStreamingResponse(header http.Header) bool {
	if header == nil {
		return false
	}
	if strings.Contains(header.Get("Content-Type"), "text/event-stream") {
		return true
	}
	return strings.EqualFold(header.Get("Transfer-Encoding"), "chunked")
}

func (p *ResponsePipeline) Feed(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	if p.isStream {
		p.feedStream(chunk)
		return
	}
	p.feedNonStream(chunk)
}

func (p *ResponsePipeline) Finalize() {
	if p.isStream || p.hasUsage {
		return
	}
	if usage, ok := ExtractUsageFromTail(p.tailBuf); ok {
		p.usage = usage
		p.hasUsage = true
		p.appendUsageEvent(usage)
	}
}

func (p *ResponsePipeline) Usage() (UsageSummary, bool) {
	return p.usage, p.hasUsage
}

func (p *ResponsePipeline) Events() []recordfile.RecordEvent {
	if len(p.events) == 0 {
		return nil
	}
	out := make([]recordfile.RecordEvent, len(p.events))
	copy(out, p.events)
	return out
}

func (p *ResponsePipeline) feedStream(chunk []byte) {

	if p.lineDiscarded {
		if idx := bytes.IndexByte(chunk, '\n'); idx >= 0 {
			p.lineDiscarded = false
			p.lineBuf = p.lineBuf[:0]
			p.Feed(chunk[idx+1:])
		}
		return
	}

	p.lineBuf = append(p.lineBuf, chunk...)
	if len(p.lineBuf) > recordfile.MaxStreamLineBytes {
		if idx := bytes.IndexByte(p.lineBuf, '\n'); idx == -1 {
			p.lineBuf = p.lineBuf[:0]
			p.lineDiscarded = true
			return
		}
	}

	for {
		idx := bytes.IndexByte(p.lineBuf, '\n')
		if idx == -1 {
			break
		}
		line := p.lineBuf[:idx]
		p.lineBuf = p.lineBuf[idx+1:]
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		data := bytes.TrimSpace(line[len("data:"):])
		if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
			continue
		}
		p.consumeStreamData(data)
	}
}

func (p *ResponsePipeline) feedNonStream(chunk []byte) {
	const maxBuf = 4096
	if len(p.tailBuf)+len(chunk) > maxBuf {
		combined := append(p.tailBuf, chunk...)
		start := len(combined) - maxBuf
		if start < 0 {
			start = 0
		}
		p.tailBuf = combined[start:]
		return
	}
	p.tailBuf = append(p.tailBuf, chunk...)
}

func (p *ResponsePipeline) appendUsageEvent(usage UsageSummary) {
	p.appendEvent("llm.usage", "", map[string]interface{}{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"total_tokens":      usage.TotalTokens,
	})
}

func (p *ResponsePipeline) appendProviderEvent(jsonStr string) {
	switch NormalizeEndpoint(p.endpoint) {
	case "/v1/chat/completions":
		p.appendOpenAIChatEvent(jsonStr)
	case "/v1/responses":
		p.appendResponsesEvent(jsonStr)
	case "/v1/messages":
		p.appendAnthropicEvent(jsonStr)
	case "/v1beta/models:generateContent", "/v1beta/models:streamGenerateContent":
		p.appendGenerateContentEvent(jsonStr, parseGoogleStreamError)
	case "/v1/publishers/models:generateContent", "/v1/publishers/models:streamGenerateContent":
		p.appendGenerateContentEvent(jsonStr, parseVertexStreamError)
	}
}

func (p *ResponsePipeline) appendOpenAIChatEvent(jsonStr string) {
	if payload, ok := parseOpenAIStreamError(jsonStr); ok {
		p.appendProviderErrorEvent(payload)
		return
	}
	var chunk streamChatEvent
	if err := json.Unmarshal([]byte(jsonStr), &chunk); err != nil {
		return
	}
	p.emitChatEvent(&chunk)
}

func (p *ResponsePipeline) appendResponsesEvent(jsonStr string) {
	if payload, ok := parseOpenAIStreamError(jsonStr); ok {
		p.appendProviderErrorEvent(payload)
		return
	}
	var env streamResponsesEvent
	if err := json.Unmarshal([]byte(jsonStr), &env); err != nil {
		return
	}
	p.emitResponsesEvent(&env)
}

func (p *ResponsePipeline) appendAnthropicEvent(jsonStr string) {
	if payload, ok := parseAnthropicStreamError(jsonStr); ok {
		p.appendProviderErrorEvent(payload)
		return
	}
	var chunk streamAnthropicEvent
	if err := json.Unmarshal([]byte(jsonStr), &chunk); err != nil {
		return
	}
	p.emitAnthropicEvent(&chunk)
}

func (p *ResponsePipeline) appendGenerateContentEvent(jsonStr string, parseStreamError func(string) (map[string]any, bool)) {
	if payload, ok := parseStreamError(jsonStr); ok {
		p.appendProviderErrorEvent(payload)
		return
	}
	var chunk streamGeminiEvent
	if err := json.Unmarshal([]byte(jsonStr), &chunk); err != nil {
		return
	}
	p.emitGeminiEvent(&chunk)
}

func (p *ResponsePipeline) appendEvent(eventType string, message string, attrs map[string]interface{}) {
	if !p.collectEvents {
		return
	}
	p.events = append(p.events, recordfile.RecordEvent{
		Type:       eventType,
		Time:       time.Now(),
		IsStream:   p.isStream,
		Message:    message,
		Attributes: attrs,
	})
}

type compatibleUsage struct {
	PromptTokens             int                            `json:"prompt_tokens"`
	CompletionTokens         int                            `json:"completion_tokens"`
	TotalTokens              int                            `json:"total_tokens"`
	InputTokens              int                            `json:"input_tokens"`
	OutputTokens             int                            `json:"output_tokens"`
	CacheCreationInputTokens int                            `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int                            `json:"cache_read_input_tokens"`
	InputTokenDetails        *recordfile.PromptTokenDetails `json:"input_tokens_details,omitempty"`
	PromptTokenDetails       *recordfile.PromptTokenDetails `json:"prompt_tokens_details,omitempty"`
	PromptTokenCount         int                            `json:"promptTokenCount"`
	CandidatesTokenCount     int                            `json:"candidatesTokenCount"`
	TotalTokenCount          int                            `json:"totalTokenCount"`
}

func (u compatibleUsage) toUsageSummary() (UsageSummary, bool) {
	promptTokens := u.PromptTokens
	completionTokens := u.CompletionTokens
	promptDetails := u.PromptTokenDetails

	if promptTokens == 0 && completionTokens == 0 && (u.InputTokens > 0 || u.OutputTokens > 0) {
		promptTokens = u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
		completionTokens = u.OutputTokens
		if promptDetails == nil {
			promptDetails = u.InputTokenDetails
		}
		if promptDetails == nil && (u.CacheCreationInputTokens > 0 || u.CacheReadInputTokens > 0) {
			promptDetails = &recordfile.PromptTokenDetails{
				CachedTokens: u.CacheReadInputTokens,
			}
		}
	}
	if promptTokens == 0 && completionTokens == 0 && (u.PromptTokenCount > 0 || u.CandidatesTokenCount > 0) {
		promptTokens = u.PromptTokenCount
		completionTokens = u.CandidatesTokenCount
	}

	totalTokens := u.TotalTokens
	if totalTokens == 0 && u.TotalTokenCount > 0 {
		totalTokens = u.TotalTokenCount
	}
	if totalTokens == 0 && (promptTokens > 0 || completionTokens > 0) {
		totalTokens = promptTokens + completionTokens
	}
	if totalTokens == 0 && promptTokens == 0 && completionTokens == 0 {
		return UsageSummary{}, false
	}

	return UsageSummary{
		PromptTokens:       promptTokens,
		CompletionTokens:   completionTokens,
		TotalTokens:        totalTokens,
		PromptTokenDetails: promptDetails,
	}, true
}

func ExtractUsageFromJSON(data []byte) (UsageSummary, bool) {
	var direct compatibleUsage
	if err := json.Unmarshal(data, &direct); err == nil {
		if usage, ok := direct.toUsageSummary(); ok {
			return usage, true
		}
	}

	var payload struct {
		Usage         *compatibleUsage `json:"usage"`
		UsageMetadata *compatibleUsage `json:"usageMetadata"`
		Response      *struct {
			Usage         *compatibleUsage `json:"usage"`
			UsageMetadata *compatibleUsage `json:"usageMetadata"`
		} `json:"response"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return UsageSummary{}, false
	}
	if payload.Usage != nil {
		if usage, ok := payload.Usage.toUsageSummary(); ok {
			return usage, true
		}
	}
	if payload.UsageMetadata != nil {
		if usage, ok := payload.UsageMetadata.toUsageSummary(); ok {
			return usage, true
		}
	}
	if payload.Response != nil && payload.Response.Usage != nil {
		if usage, ok := payload.Response.Usage.toUsageSummary(); ok {
			return usage, true
		}
	}
	if payload.Response != nil && payload.Response.UsageMetadata != nil {
		if usage, ok := payload.Response.UsageMetadata.toUsageSummary(); ok {
			return usage, true
		}
	}
	return UsageSummary{}, false
}

func ExtractUsageFromTail(data []byte) (UsageSummary, bool) {
	if len(data) == 0 {
		return UsageSummary{}, false
	}
	str := string(data)
	idx := strings.LastIndex(str, `"usage"`)
	if usageMetaIdx := strings.LastIndex(str, `"usageMetadata"`); usageMetaIdx > idx {
		idx = usageMetaIdx
	}
	if idx == -1 {
		return UsageSummary{}, false
	}
	segment := str[idx:]
	startBrace := strings.Index(segment, "{")
	if startBrace == -1 {
		return UsageSummary{}, false
	}
	jsonPart := segment[startBrace:]
	depth := 0
	endBrace := -1
	for i, r := range jsonPart {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				endBrace = i + 1
				return ExtractUsageFromJSON([]byte(jsonPart[:endBrace]))
			}
		}
	}
	if endBrace == -1 {
		return UsageSummary{}, false
	}
	return ExtractUsageFromJSON([]byte(jsonPart[:endBrace]))
}
