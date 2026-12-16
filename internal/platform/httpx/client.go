package httpx

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ClientOptions configures the shared outbound client.
type ClientOptions struct {
	// Timeout bounds one attempt, including the body read. Zero means 10s.
	Timeout time.Duration
	// UserAgent is sent when the caller did not set one.
	UserAgent string
	// Transport lets the caller inject the outbound proxy policy (netproxy)
	// without this package importing it. Nil means a default transport.
	Transport http.RoundTripper
	// MaxRetries is the number of extra attempts for an idempotent request.
	// Zero means two retries; a negative value disables retries.
	MaxRetries int
	// RetryBackoff is the base delay; zero means 100ms.
	RetryBackoff time.Duration
	// CheckRedirect is passed through to http.Client; probes use it to report a
	// 3xx instead of following it.
	CheckRedirect func(*http.Request, []*http.Request) error
}

// Client is the single non-streaming HTTP client for probes, discovery,
// tokenize helpers and the Monitor's outbound calls. The data plane's SSE
// forwarding deliberately does not use it: that path must not have an overall
// timeout and must not be retried, and internal/proxy keeps its own transport.
type Client struct {
	http         *http.Client
	userAgent    string
	maxRetries   int
	retryBackoff time.Duration
}

// NewClient builds the shared client.
func NewClient(options ClientOptions) *Client {
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	retries := options.MaxRetries
	if retries == 0 {
		retries = 2
	}
	if retries < 0 {
		retries = 0
	}
	backoff := options.RetryBackoff
	if backoff <= 0 {
		backoff = 100 * time.Millisecond
	}
	return &Client{
		// Leave Transport nil when the caller provided none: http.Client then
		// resolves the current http.DefaultTransport per request. That matters
		// for the process-wide netproxy install and for the test loopback guard,
		// both of which replace http.DefaultTransport after some packages have
		// already built their clients.
		http:         &http.Client{Timeout: timeout, Transport: options.Transport, CheckRedirect: options.CheckRedirect},
		userAgent:    options.UserAgent,
		maxRetries:   retries,
		retryBackoff: backoff,
	}
}

// ProxyTransport builds the transport for a proxy resolver. A nil resolver
// means no proxy; the caller passes the netproxy policy so a channel-level
// override is never bypassed.
func ProxyTransport(proxy func(*http.Request) (*url.URL, error)) *http.Transport {
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	}
	transport.Proxy = proxy
	return transport
}

// HTTP exposes the underlying *http.Client for callers whose signature already
// takes one. The returned client keeps the timeout, transport and redirect
// policy, but it bypasses Do's retry loop and User-Agent default; use Do or
// GetJSON where those matter.
func (c *Client) HTTP() *http.Client { return c.http }

// Do sends one request, retrying only when the request is idempotent
// (GET/HEAD) and the failure is a transport error or 502/503/504. A 4xx is
// returned as-is: retrying a rejected request hides the client's mistake.
func (c *Client) Do(request *http.Request) (*http.Response, error) {
	if request == nil {
		return nil, fmt.Errorf("httpx: request is nil")
	}
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	if c.userAgent != "" && request.Header.Get("User-Agent") == "" {
		request.Header.Set("User-Agent", c.userAgent)
	}
	idempotent := request.Method == http.MethodGet || request.Method == http.MethodHead
	attempts := 1
	if idempotent {
		attempts += c.maxRetries
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 && request.GetBody == nil && request.Body != nil {
			// A consumed body cannot be replayed safely.
			return nil, lastErr
		}
		if attempt > 0 {
			if !sleepRetry(request.Context(), c.retryBackoff*time.Duration(attempt)) {
				return nil, request.Context().Err()
			}
			if request.GetBody != nil {
				body, err := request.GetBody()
				if err != nil {
					return nil, err
				}
				request.Body = body
			}
		}
		response, err := c.http.Do(request)
		if err != nil {
			lastErr = err
			if !idempotent || request.Context().Err() != nil {
				return nil, err
			}
			continue
		}
		if idempotent && (response.StatusCode == http.StatusBadGateway ||
			response.StatusCode == http.StatusServiceUnavailable ||
			response.StatusCode == http.StatusGatewayTimeout) && attempt < attempts-1 {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			lastErr = fmt.Errorf("httpx: upstream status %d", response.StatusCode)
			continue
		}
		return response, nil
	}
	return nil, lastErr
}

func sleepRetry(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx == nil || ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	if ctx == nil {
		<-timer.C
		return true
	}
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// GetJSON fetches one URL and decodes the JSON body into out.
func (c *Client) GetJSON(ctx context.Context, rawURL string, out any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	response, err := c.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("httpx: GET %s returned %d: %s", rawURL, response.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return json.NewDecoder(response.Body).Decode(out) // httpx-allowlist: the shared helper itself, called with an already-bounded response
}
