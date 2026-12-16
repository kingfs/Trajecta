// Package probe is the single "does this model answer on this protocol" core.
// It builds the smallest request each wire protocol accepts, sends it once and
// classifies the answer. It writes no database row, records no cassette and
// reads no configuration; modelprobe, providerprobe, discovery and the channel
// service adapt it rather than carrying their own HTTP logic.
package probe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/platform/httpx"
)

// Protocol is one wire surface the gateway can speak.
type Protocol string

const (
	ProtocolChatCompletions Protocol = "chat_completions"
	ProtocolResponses       Protocol = "responses"
	ProtocolMessages        Protocol = "messages"
	ProtocolGenerateContent Protocol = "generate_content"
)

// Target is everything the core needs to send one probe.
type Target struct {
	BaseURL string
	APIKey  string
	Model   string
	// Headers are protocol-appropriate auth headers, already resolved by the
	// caller (a channel may use x-api-key instead of bearer). The whole
	// http.Header shape is kept so repeated header values survive the adapter
	// hop.
	Headers http.Header
	// Timeout bounds the single attempt; zero means 10s.
	Timeout time.Duration
	// HTTPClient is injected so callers can apply the shared client policy.
	// Nil means a default client with the Timeout above.
	HTTPClient *http.Client
	// Method and Path override the protocol's default request. Adapters that
	// already own the wire shape (modelprobe/providerprobe) pass their own so
	// the transport core stays the single sender.
	Method string
	Path   string
	// URL is the fully resolved request URL. When set it wins over BaseURL+Path,
	// because a resolved upstream may add a version or publisher segment.
	URL string
	// Body overrides the minimal protocol payload when non-nil.
	Body []byte
	// MaxBodyBytes bounds the captured response body (default 4096). A body read
	// failure after the status line is reported through Result.Err while the
	// status classification still follows the HTTP status.
	MaxBodyBytes int64
}

// Class is the closed classification of one probe answer.
type Class string

const (
	ClassSuccess     Class = "success"
	ClassAuth        Class = "auth"
	ClassNotFound    Class = "not_found"
	ClassRateLimited Class = "rate_limited"
	ClassTimeout     Class = "timeout"
	ClassNetwork     Class = "network"
	ClassUpstream    Class = "upstream_error"
	ClassInvalid     Class = "invalid_response"
)

// Result is one probe outcome.
type Result struct {
	Protocol    Protocol
	Class       Class
	OK          bool
	StatusCode  int
	ContentType string
	Suggestion  string
	// Err is the underlying build or transport error, including a response body
	// read failure after the status line. Adapters that return transport errors
	// to the caller read it here.
	Err     error
	Latency time.Duration
	Body    string
	Raw     []byte
}

// Run sends one protocol-appropriate probe.
func Run(ctx context.Context, protocol Protocol, target Target) Result {
	started := time.Now()
	result := Result{Protocol: protocol}
	request, err := buildRequest(ctx, protocol, target)
	if err != nil {
		result.Class = ClassInvalid
		result.Suggestion = err.Error()
		result.Err = err
		result.Latency = time.Since(started)
		return result
	}
	client := target.HTTPClient
	if client == nil {
		timeout := target.Timeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		client = httpx.NewClient(httpx.ClientOptions{Timeout: timeout}).HTTP()
	}
	response, err := client.Do(request)
	result.Latency = time.Since(started)
	if err != nil {
		result.Class = classifyError(ctx, err)
		result.Suggestion = suggestionFor(result.Class)
		result.Err = err
		return result
	}
	defer response.Body.Close()
	result.StatusCode = response.StatusCode
	result.ContentType = response.Header.Get("Content-Type")
	limit := target.MaxBodyBytes
	if limit <= 0 {
		limit = 4096
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, limit))
	result.Raw = body
	result.Body = truncate(string(body), 512)
	result.Class, result.OK, result.Suggestion = classifyStatus(response.StatusCode, result.Body)
	if readErr != nil {
		result.Err = readErr
	}
	return result
}

func buildRequest(ctx context.Context, protocol Protocol, target Target) (*http.Request, error) {
	base := strings.TrimRight(strings.TrimSpace(target.BaseURL), "/")
	model := strings.TrimSpace(target.Model)
	if target.URL == "" && base == "" {
		return nil, errors.New("probe: base URL is required")
	}
	if target.URL != "" {
		method := target.Method
		if method == "" {
			method = http.MethodPost
		}
		request, err := http.NewRequestWithContext(ctx, method, target.URL, bytes.NewReader(target.Body))
		if err != nil {
			return nil, err
		}
		applyHeaders(request, target)
		return request, nil
	}
	if target.Path != "" {
		method := target.Method
		if method == "" {
			method = http.MethodPost
		}
		request, err := http.NewRequestWithContext(ctx, method, base+target.Path, bytes.NewReader(target.Body))
		if err != nil {
			return nil, err
		}
		applyHeaders(request, target)
		return request, nil
	}
	if model == "" {
		return nil, errors.New("probe: model is required")
	}
	var path, payload string
	switch protocol {
	case ProtocolChatCompletions:
		path = "/chat/completions"
		payload = fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}],"max_tokens":1}`, model)
	case ProtocolResponses:
		path = "/responses"
		payload = fmt.Sprintf(`{"model":%q,"input":[{"role":"user","content":"ping"}],"max_output_tokens":16}`, model)
	case ProtocolMessages:
		path = "/messages"
		payload = fmt.Sprintf(`{"model":%q,"max_tokens":1,"messages":[{"role":"user","content":"ping"}]}`, model)
	case ProtocolGenerateContent:
		path = "/models/" + model + ":generateContent"
		payload = `{"contents":[{"parts":[{"text":"ping"}]}],"generationConfig":{"maxOutputTokens":1}}`
	default:
		return nil, fmt.Errorf("probe: unsupported protocol %q", protocol)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	applyHeaders(request, target)
	return request, nil
}

func applyHeaders(request *http.Request, target Target) {
	for key, values := range target.Headers {
		request.Header.Del(key)
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}
	if target.APIKey != "" && request.Header.Get("Authorization") == "" && request.Header.Get("x-api-key") == "" {
		request.Header.Set("Authorization", "Bearer "+target.APIKey)
	}
}

func classifyError(ctx context.Context, err error) Class {
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded {
		return ClassTimeout
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ClassTimeout
	}
	return ClassNetwork
}

func classifyStatus(status int, body string) (Class, bool, string) {
	switch {
	case status >= 200 && status < 300:
		return ClassSuccess, true, "the model answered on this protocol"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return ClassAuth, false, "check the API key and its permissions"
	case status == http.StatusNotFound:
		return ClassNotFound, false, "the model or endpoint is not served; verify the model id"
	case status == http.StatusTooManyRequests:
		return ClassRateLimited, false, "the upstream rate-limited the probe; retry later"
	case status >= 500:
		return ClassUpstream, false, "the upstream failed; retry later"
	case status == http.StatusBadRequest:
		return ClassUpstream, false, "the upstream rejected the minimal probe: " + truncate(body, 160)
	default:
		return ClassUpstream, false, "unexpected upstream status " + fmt.Sprint(status)
	}
}

func suggestionFor(class Class) string {
	switch class {
	case ClassTimeout:
		return "the probe timed out; check the network path or raise the timeout"
	case ClassNetwork:
		return "the upstream could not be reached; check the base URL and proxy"
	default:
		return "the probe failed"
	}
}

func truncate(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
