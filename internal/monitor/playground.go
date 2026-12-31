package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/pkg/usage"
)

// The Browser Playground (#13b): the Monitor answers POST /api/playground/run
// by forwarding a synthesized request through the proxy handler in-process, so
// the exchange follows the ordinary routing, masking and recording path and
// lands as a normal .http cassette + trace. No new forwarding code exists here;
// this file only validates the form, builds the protocol body, relays the
// response and reports the finalized trace metadata.

const (
	playgroundProtocolChat      = "chat_completions"
	playgroundProtocolResponses = "responses"
	playgroundProtocolAnthropic = "anthropic_messages"

	playgroundMaxBodyBytes   = 1 << 20
	playgroundMaxPromptChars = 200_000
	playgroundMaxModelLen    = 256
	playgroundMaxTokensLimit = 32768
	// Anthropic Messages requires max_tokens; the other two families omit it
	// unless the caller supplied one.
	playgroundDefaultAnthropicMaxTokens = 1024
	// How long the handler waits for the recording's finalize worker to index
	// the cassette. Normal finalization is a local rewrite well under 100 ms;
	// the bound keeps a stalled disk from holding the HTTP response forever.
	playgroundFinalizeWait = 5 * time.Second
)

// PlaygroundRunner is the in-process proxy surface the playground needs.
// *proxy.Handler implements it: ServeTrusted skips bearer-token verification
// because monitorAuthRequired already authenticated the signed-in user, and
// otherwise runs the exact same proxy path as a normal data-plane request.
type PlaygroundRunner interface {
	ServeTrusted(w http.ResponseWriter, r *http.Request, principal auth.Principal)
}

type playgroundRunRequest struct {
	Protocol     string `json:"protocol"`
	Model        string `json:"model"`
	SystemPrompt string `json:"system_prompt"`
	UserPrompt   string `json:"user_prompt"`
	Stream       bool   `json:"stream"`
	MaxTokens    int    `json:"max_tokens"`
}

type playgroundMaskingRule struct {
	Rule   string `json:"rule,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Count  int    `json:"count"`
}

type playgroundMaskingSummary struct {
	Triggered bool                    `json:"triggered"`
	Count     int                     `json:"count"`
	Rules     []playgroundMaskingRule `json:"rules"`
}

type playgroundMetadata struct {
	TraceID            string                   `json:"trace_id"`
	SelectedUpstreamID string                   `json:"selected_upstream_id"`
	DurationMs         int64                    `json:"duration_ms"`
	TTFTMs             int64                    `json:"ttft_ms"`
	Usage              usage.Usage              `json:"usage"`
	SecretMasking      playgroundMaskingSummary `json:"secret_masking"`
	TraceError         string                   `json:"trace_error,omitempty"`
}

// playgroundRunAPIHandler answers POST /api/playground/run.
func playgroundRunAPIHandler(runner PlaygroundRunner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if runner == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "playground proxy is not configured"})
			return
		}
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || strings.TrimSpace(principal.Username) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}

		var req playgroundRunRequest
		if err := httpx.DecodeJSON(w, r, &req, playgroundMaxBodyBytes); err != nil {
			writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid request body: " + err.Error()})
			return
		}

		protocol, path, body, err := buildPlaygroundRequest(req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		var prepared atomic.Bool
		var childModels playgroundModelTracker
		finalizedCh := make(chan recorder.FinalizeNotification, 64)
		ctx := recorder.WithFinalizeObserver(r.Context(), recorder.FinalizeObserver{
			Prepared:      func() { prepared.Store(true) },
			ModelPrepared: func() { childModels.prepare() },
			Finalized: func(notification recorder.FinalizeNotification) {
				select {
				case finalizedCh <- notification:
				default:
				}
				if notification.ExchangeKind == "model" {
					childModels.finalized()
				}
			},
		})

		internalReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://trajecta.local"+path, bytes.NewReader(body))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to build playground request"})
			return
		}
		internalReq.Header.Set("Content-Type", "application/json")
		if req.Stream {
			internalReq.Header.Set("Accept", "text/event-stream")
		} else {
			internalReq.Header.Set("Accept", "application/json")
		}
		internalReq.Header.Set("User-Agent", "trajecta-playground")
		if protocol == playgroundProtocolAnthropic {
			internalReq.Header.Set("anthropic-version", "2023-06-01")
		}
		internalReq.ContentLength = int64(len(body))
		// Preserve the browser's address so the recorded trace and the
		// X-Forwarded-For sent upstream attribute the call to the real client,
		// not to a synthetic loopback address.
		internalReq.RemoteAddr = r.RemoteAddr

		pw := newPlaygroundResponseWriter(w)
		runner.ServeTrusted(pw, internalReq, principal)

		metadata := collectPlaygroundMetadata(finalizedCh, prepared.Load(), childModels.doneChannel(), r.Context())

		if pw.streaming {
			writePlaygroundStreamMetadata(pw, metadata, pw.statusCode(), req.Stream, protocol)
			return
		}
		writePlaygroundEnvelope(w, pw, metadata, req, protocol)
	}
}

// buildPlaygroundRequest validates the form and renders the protocol-specific
// wire body. It returns the canonical protocol name, the proxy path and the
// JSON body.
func buildPlaygroundRequest(req playgroundRunRequest) (protocol, path string, body []byte, err error) {
	protocol, err = normalizePlaygroundProtocol(req.Protocol)
	if err != nil {
		return "", "", nil, err
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		return "", "", nil, errors.New("model is required")
	}
	if utf8.RuneCountInString(model) > playgroundMaxModelLen {
		return "", "", nil, fmt.Errorf("model is too long (max %d characters)", playgroundMaxModelLen)
	}
	userPrompt := strings.TrimSpace(req.UserPrompt)
	if userPrompt == "" {
		return "", "", nil, errors.New("user_prompt is required")
	}
	systemPrompt := strings.TrimSpace(req.SystemPrompt)
	if utf8.RuneCountInString(userPrompt)+utf8.RuneCountInString(systemPrompt) > playgroundMaxPromptChars {
		return "", "", nil, fmt.Errorf("prompt is too long (max %d characters)", playgroundMaxPromptChars)
	}
	if req.MaxTokens < 0 || req.MaxTokens > playgroundMaxTokensLimit {
		return "", "", nil, fmt.Errorf("max_tokens must be between 0 and %d", playgroundMaxTokensLimit)
	}

	var payload map[string]any
	switch protocol {
	case playgroundProtocolChat:
		path = "/v1/chat/completions"
		messages := make([]map[string]any, 0, 2)
		if systemPrompt != "" {
			messages = append(messages, map[string]any{"role": "system", "content": systemPrompt})
		}
		messages = append(messages, map[string]any{"role": "user", "content": userPrompt})
		payload = map[string]any{
			"model":    model,
			"messages": messages,
			"stream":   req.Stream,
		}
		if req.MaxTokens > 0 {
			payload["max_tokens"] = req.MaxTokens
		}
	case playgroundProtocolResponses:
		path = "/v1/responses"
		input := make([]map[string]any, 0, 2)
		if systemPrompt != "" {
			input = append(input, map[string]any{
				"role":    "system",
				"content": []map[string]any{{"type": "input_text", "text": systemPrompt}},
			})
		}
		input = append(input, map[string]any{
			"role":    "user",
			"content": []map[string]any{{"type": "input_text", "text": userPrompt}},
		})
		payload = map[string]any{
			"model":  model,
			"input":  input,
			"stream": req.Stream,
		}
		if req.MaxTokens > 0 {
			payload["max_output_tokens"] = req.MaxTokens
		}
	case playgroundProtocolAnthropic:
		path = "/v1/messages"
		maxTokens := req.MaxTokens
		if maxTokens == 0 {
			maxTokens = playgroundDefaultAnthropicMaxTokens
		}
		payload = map[string]any{
			"model":      model,
			"max_tokens": maxTokens,
			"messages":   []map[string]any{{"role": "user", "content": userPrompt}},
			"stream":     req.Stream,
		}
		if systemPrompt != "" {
			payload["system"] = systemPrompt
		}
	default:
		return "", "", nil, fmt.Errorf("unsupported protocol %q", req.Protocol)
	}

	body, err = json.Marshal(payload)
	if err != nil {
		return "", "", nil, fmt.Errorf("failed to encode request body: %w", err)
	}
	return protocol, path, body, nil
}

func normalizePlaygroundProtocol(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case playgroundProtocolChat, "openai_chat", "openai_chat_completions", "chat":
		return playgroundProtocolChat, nil
	case playgroundProtocolResponses, "openai_responses", "response":
		return playgroundProtocolResponses, nil
	case playgroundProtocolAnthropic, "anthropic", "messages", "anthropic_messages_api":
		return playgroundProtocolAnthropic, nil
	default:
		return "", fmt.Errorf("protocol must be one of %s, %s, %s", playgroundProtocolChat, playgroundProtocolResponses, playgroundProtocolAnthropic)
	}
}

// playgroundResponseWriter buffers a non-streaming response so the handler can
// wrap it with metadata, and passes a streaming (SSE) response through to the
// client as the proxy writes it. Flush is implemented so the proxy's
// flush-after-write copy loop reaches the browser on every event.
type playgroundResponseWriter struct {
	w           http.ResponseWriter
	header      http.Header
	status      int
	streaming   bool
	wroteHeader bool
	committed   bool
	buf         bytes.Buffer
}

func newPlaygroundResponseWriter(w http.ResponseWriter) *playgroundResponseWriter {
	return &playgroundResponseWriter{w: w, header: make(http.Header)}
}

func (p *playgroundResponseWriter) Header() http.Header { return p.header }

func (p *playgroundResponseWriter) WriteHeader(code int) {
	if p.wroteHeader {
		return
	}
	p.wroteHeader = true
	p.status = code
	if strings.Contains(strings.ToLower(p.header.Get("Content-Type")), "text/event-stream") {
		p.streaming = true
		p.commitHeaders(code)
	}
}

func (p *playgroundResponseWriter) commitHeaders(code int) {
	if p.committed {
		return
	}
	p.committed = true
	dst := p.w.Header()
	for key, values := range p.header {
		if strings.EqualFold(key, "Content-Length") {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	// A trailing metadata event is appended after the upstream body, so any
	// declared length would be wrong.
	dst.Del("Content-Length")
	p.w.WriteHeader(code)
}

func (p *playgroundResponseWriter) Write(data []byte) (int, error) {
	if !p.wroteHeader {
		p.WriteHeader(http.StatusOK)
	}
	if p.streaming {
		n, err := p.w.Write(data)
		if flusher, ok := p.w.(http.Flusher); ok {
			flusher.Flush()
		}
		return n, err
	}
	return p.buf.Write(data)
}

func (p *playgroundResponseWriter) Flush() {
	if p.streaming {
		if flusher, ok := p.w.(http.Flusher); ok {
			flusher.Flush()
		}
	}
}

func (p *playgroundResponseWriter) statusCode() int {
	if p.status == 0 {
		return http.StatusOK
	}
	return p.status
}

// playgroundModelTracker counts internal model-call recordings prepared for
// one playground request and closes done once every one of them has been
// finalized. The local Responses runtime records the entry and its model calls
// separately; waiting for done keeps the child's selected upstream, usage and
// masking audit from being missed when the entry finalizes first.
type playgroundModelTracker struct {
	mu      sync.Mutex
	pending int
	done    chan struct{}
}

func (t *playgroundModelTracker) prepare() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending == 0 {
		t.done = make(chan struct{})
	}
	t.pending++
}

func (t *playgroundModelTracker) finalized() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending <= 0 {
		return
	}
	t.pending--
	if t.pending == 0 && t.done != nil {
		close(t.done)
	}
}

func (t *playgroundModelTracker) doneChannel() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.done
}

// collectPlaygroundMetadata waits for the recording's finalize notification
// (when the proxy prepared one) and for every prepared model-call child to
// finalize, then merges the entry exchange with the child exchanges of the
// local Responses runtime: the entry carries the client-facing trace id, the
// child carries the selected upstream and the request masking audit.
func collectPlaygroundMetadata(ch <-chan recorder.FinalizeNotification, prepared bool, modelDone <-chan struct{}, ctx context.Context) playgroundMetadata {
	var notes []recorder.FinalizeNotification
	drain := func() {
		for {
			select {
			case note := <-ch:
				notes = append(notes, note)
			default:
				return
			}
		}
	}
	primaryIndex := func() int {
		for index, note := range notes {
			if note.ExchangeKind != "model" {
				return index
			}
		}
		return -1
	}

	drain()
	waitPrimary := prepared && primaryIndex() < 0
	waitModels := modelDone != nil
	if waitPrimary || waitModels {
		timer := time.NewTimer(playgroundFinalizeWait)
		defer timer.Stop()
	waitLoop:
		for waitPrimary || waitModels {
			select {
			case note := <-ch:
				notes = append(notes, note)
				if waitPrimary && primaryIndex() >= 0 {
					waitPrimary = false
				}
			case <-modelDone:
				waitModels = false
				modelDone = nil
			case <-timer.C:
				break waitLoop
			case <-ctx.Done():
				break waitLoop
			}
		}
	}
	drain()

	var metadata playgroundMetadata
	var primary *recorder.FinalizeNotification
	if index := primaryIndex(); index >= 0 {
		primary = &notes[index]
	} else if len(notes) > 0 {
		// Only a child exchange was reported (for example the entry recording
		// failed to finalize): still return its trace rather than nothing.
		primary = &notes[len(notes)-1]
	}
	if primary != nil {
		metadata.TraceID = primary.TraceID
		metadata.SelectedUpstreamID = primary.SelectedUpstreamID
		metadata.DurationMs = primary.DurationMs
		metadata.TTFTMs = primary.TTFTMs
		metadata.Usage = primary.Usage
		metadata.TraceError = primary.Error
	}

	// The local Responses runtime records one entry exchange plus one child
	// "model" exchange per model-call attempt. Retries and tool calls can leave
	// several children: report the final successful exchange (or the final
	// failed one when every attempt failed), and never count an earlier failed
	// attempt's masking or error in a successful response.
	modelNotes := make([]recorder.FinalizeNotification, 0, len(notes))
	for _, note := range notes {
		if note.ExchangeKind == "model" {
			modelNotes = append(modelNotes, note)
		}
	}
	maskingNotes := notes
	if len(modelNotes) > 0 {
		last := modelNotes[len(modelNotes)-1]
		if playgroundExchangeSucceeded(last) {
			maskingNotes = make([]recorder.FinalizeNotification, 0, len(modelNotes))
			for _, note := range modelNotes {
				if playgroundExchangeSucceeded(note) {
					maskingNotes = append(maskingNotes, note)
				}
			}
			if metadata.SelectedUpstreamID == "" {
				metadata.SelectedUpstreamID = last.SelectedUpstreamID
			}
			if metadata.Usage.Empty() {
				metadata.Usage = last.Usage
			} else if playgroundUsageCountsMatch(metadata.Usage, last.Usage) {
				// The entry usage has the provider total; the child carries the
				// richer counters (cached/reasoning tokens).
				metadata.Usage = last.Usage
			}
		} else {
			maskingNotes = []recorder.FinalizeNotification{last}
			if metadata.SelectedUpstreamID == "" {
				metadata.SelectedUpstreamID = last.SelectedUpstreamID
			}
			if metadata.Usage.Empty() {
				metadata.Usage = last.Usage
			}
			if metadata.TraceError == "" {
				metadata.TraceError = last.Error
			}
		}
	}
	metadata.SecretMasking = summarizePlaygroundMasking(maskingNotes)
	return metadata
}

func playgroundExchangeSucceeded(note recorder.FinalizeNotification) bool {
	if strings.TrimSpace(note.Error) != "" {
		return false
	}
	return note.StatusCode == 0 || (note.StatusCode >= 200 && note.StatusCode < 300)
}

func playgroundUsageCountsMatch(left, right usage.Usage) bool {
	return left.InputTokens == right.InputTokens &&
		left.OutputTokens == right.OutputTokens &&
		left.TotalTokens == right.TotalTokens
}

func summarizePlaygroundMasking(notes []recorder.FinalizeNotification) playgroundMaskingSummary {
	summary := playgroundMaskingSummary{Rules: make([]playgroundMaskingRule, 0)}
	type ruleKey struct{ rule, vendor, kind string }
	counts := make(map[ruleKey]int)
	for _, note := range notes {
		for _, record := range note.MaskAudit {
			key := ruleKey{rule: record.Rule, vendor: record.Vendor, kind: record.Kind}
			counts[key]++
			summary.Count++
		}
	}
	summary.Triggered = summary.Count > 0
	keys := make([]ruleKey, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].rule != keys[j].rule {
			return keys[i].rule < keys[j].rule
		}
		if keys[i].vendor != keys[j].vendor {
			return keys[i].vendor < keys[j].vendor
		}
		return keys[i].kind < keys[j].kind
	})
	for _, key := range keys {
		summary.Rules = append(summary.Rules, playgroundMaskingRule{
			Rule:   key.rule,
			Vendor: key.vendor,
			Kind:   key.kind,
			Count:  counts[key],
		})
	}
	return summary
}

func writePlaygroundStreamMetadata(w *playgroundResponseWriter, metadata playgroundMetadata, status int, stream bool, protocol string) {
	payload := struct {
		playgroundMetadata
		OK       bool   `json:"ok"`
		Status   int    `json:"status"`
		Protocol string `json:"protocol"`
		Stream   bool   `json:"stream"`
	}{
		playgroundMetadata: metadata,
		OK:                 status >= 200 && status < 300,
		Status:             status,
		Protocol:           protocol,
		Stream:             stream,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// Always terminate the preceding event with a blank line: some upstream
	// streams end without one, and appending only a single newline would merge
	// the metadata event into the last data block, where the browser loses it.
	_, _ = fmt.Fprintf(w.w, "\n\nevent: playground.meta\ndata: %s\n\n", encoded)
	if flusher, ok := w.w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func writePlaygroundEnvelope(w http.ResponseWriter, pw *playgroundResponseWriter, metadata playgroundMetadata, req playgroundRunRequest, protocol string) {
	status := pw.statusCode()
	var response any
	body := pw.buf.Bytes()
	if len(body) > 0 {
		var parsed any
		if err := json.Unmarshal(body, &parsed); err == nil {
			response = parsed
		} else {
			response = string(body)
		}
	}
	envelope := map[string]any{
		"ok":                   status >= 200 && status < 300,
		"status":               status,
		"protocol":             protocol,
		"stream":               req.Stream,
		"trace_id":             metadata.TraceID,
		"selected_upstream_id": metadata.SelectedUpstreamID,
		"duration_ms":          metadata.DurationMs,
		"ttft_ms":              metadata.TTFTMs,
		"usage":                metadata.Usage,
		"secret_masking":       metadata.SecretMasking,
		"response":             response,
	}
	if metadata.TraceError != "" {
		envelope["trace_error"] = metadata.TraceError
	}
	if status >= 400 {
		if message := playgroundErrorMessage(response, body); message != "" {
			envelope["error"] = message
		}
	}
	writeJSON(w, http.StatusOK, envelope)
}

func playgroundErrorMessage(response any, raw []byte) string {
	if object, ok := response.(map[string]any); ok {
		if message, ok := object["error"].(string); ok && strings.TrimSpace(message) != "" {
			return message
		}
		if nested, ok := object["error"].(map[string]any); ok {
			if message, ok := nested["message"].(string); ok && strings.TrimSpace(message) != "" {
				return message
			}
		}
		if message, ok := object["message"].(string); ok && strings.TrimSpace(message) != "" {
			return message
		}
	}
	text := strings.TrimSpace(string(raw))
	if len(text) > 500 {
		text = text[:500]
	}
	return text
}

var _ io.Writer = (*playgroundResponseWriter)(nil)
var _ http.Flusher = (*playgroundResponseWriter)(nil)
