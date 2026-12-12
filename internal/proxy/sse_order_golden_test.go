package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/testgolden"
)

// TestSSEOrderGolden freezes the bytes and the frame order a streamed response
// delivers to the client. The forwarding path writes the upstream body as it is
// produced, so the golden is the upstream fixture itself: any substitution,
// coalescing or reordering on the way through shows up as a diff.
func TestSSEOrderGolden(t *testing.T) {
	t.Run("chat_completions", testSSEOrderGoldenChat)
	t.Run("responses_native", testSSEOrderGoldenResponses)
}

func testSSEOrderGoldenChat(t *testing.T) {
	frames := []string{
		`data: {"id":"chatcmpl-golden","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
		`data: {"id":"chatcmpl-golden","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"he"}}]}`,
		`data: {"id":"chatcmpl-golden","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"llo"}}]}`,
		`data: {"id":"chatcmpl-golden","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: {"id":"chatcmpl-golden","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
		`data: [DONE]`,
	}

	var mu sync.Mutex
	var upstreamRequest string
	server := proxyForUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		upstreamRequest = string(body)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for _, frame := range frames {
			_, _ = io.WriteString(w, frame+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))

	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	client := server.Client()
	client.Timeout = 5 * time.Second
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", response.StatusCode)
	}
	if got := firstFrameValue(body); got != "[DONE]" {
		t.Fatalf("last frame = %q, want [DONE]", got)
	}

	// include_usage is the proxy's rewrite of the upstream request; the
	// response-side usage frame must stay exactly where the upstream put it.
	mu.Lock()
	sent := upstreamRequest
	mu.Unlock()
	if !strings.Contains(sent, `"include_usage":true`) {
		t.Fatalf("upstream request did not receive stream_options.include_usage: %s", sent)
	}

	testgolden.AssertBytes(t, "sse-chat-completion.sse", body)
	testgolden.AssertJSON(t, "sse-chat-completion-frames", splitSSEFrames(body))
}

func testSSEOrderGoldenResponses(t *testing.T) {
	const encrypted = "gAAA-golden-encrypted-blob-0123456789"
	upstreamBody := "event: response.output_item.done\n" +
		`data: {"type":"response.output_item.done","item":{"type":"reasoning","id":"rs_golden","encrypted_content":"` + encrypted + `"}}` + "\n\n" +
		"event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_golden","status":"completed"}}` + "\n\n"

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, upstreamBody)
	}))
	defer upstream.Close()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	cfg := &config.Config{}
	cfg.Upstream.BaseURL = upstream.URL + "/v1"
	cfg.Upstream.ApiKey = "placeholder-key"
	cfg.Upstream.APIType = "responses"
	cfg.Upstream.Capabilities = config.UpstreamCapabilitiesConfig{Responses: boolPtr(true)}
	cfg.Debug.OutputDir = t.TempDir()
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/responses",
		strings.NewReader(`{"model":"gpt-5","stream":true,"input":"hi"}`))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	client := server.Client()
	client.Timeout = 5 * time.Second
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200 (body: %s)", response.StatusCode, body)
	}
	if !strings.Contains(string(body), encrypted) {
		t.Fatalf("encrypted content was rewritten on the way to the client: %s", body)
	}
	if string(body) != upstreamBody {
		t.Fatalf("native responses stream differs from the upstream bytes:\nwant:\n%s\ngot:\n%s", upstreamBody, body)
	}
	testgolden.AssertBytes(t, "sse-responses-native.sse", body)
}

func splitSSEFrames(body []byte) []string {
	normalized := strings.ReplaceAll(string(body), "\r\n", "\n")
	parts := strings.Split(normalized, "\n\n")
	frames := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		frames = append(frames, part)
	}
	return frames
}

func firstFrameValue(body []byte) string {
	frames := splitSSEFrames(body)
	if len(frames) == 0 {
		return ""
	}
	return strings.TrimPrefix(frames[len(frames)-1], "data: ")
}
