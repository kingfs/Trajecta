package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientTimesOut(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	client := NewClient(ClientOptions{Timeout: 20 * time.Millisecond, MaxRetries: -1})
	if err := client.GetJSON(context.Background(), server.URL, &map[string]any{}); err == nil {
		t.Fatal("GetJSON() ignored the timeout")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1 (negative MaxRetries disables retries)", got)
	}
}

func TestClientRetriesIdempotent503(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	client := NewClient(ClientOptions{MaxRetries: 2, RetryBackoff: time.Millisecond})
	var payload map[string]any
	if err := client.GetJSON(context.Background(), server.URL, &payload); err != nil {
		t.Fatalf("GetJSON() error = %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("calls = %d, want 3 (two retries)", got)
	}
	if payload["ok"] != true {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestClientDoesNotRetry4xx(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	client := NewClient(ClientOptions{MaxRetries: 2, RetryBackoff: time.Millisecond})
	if err := client.GetJSON(context.Background(), server.URL, &map[string]any{}); err == nil {
		t.Fatal("GetJSON() accepted a 400")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestClientDoesNotRetryAPost(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := NewClient(ClientOptions{MaxRetries: 2, RetryBackoff: time.Millisecond})
	request, err := http.NewRequest(http.MethodPost, server.URL, nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	_ = response.Body.Close()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1 (POST is not retried)", got)
	}
}

func TestProxyTransportUsesTheResolver(t *testing.T) {
	var proxied int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&proxied, 1)
		if r.URL.Host != "target.invalid" {
			t.Errorf("proxy saw host %q, want target.invalid", r.URL.Host)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"via":"proxy"}`))
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}

	client := NewClient(ClientOptions{
		MaxRetries: -1,
		Transport:  ProxyTransport(func(*http.Request) (*url.URL, error) { return proxyURL, nil }),
	})
	var payload map[string]any
	if err := client.GetJSON(context.Background(), "http://target.invalid/v1/models", &payload); err != nil {
		t.Fatalf("GetJSON() through proxy error = %v", err)
	}
	if atomic.LoadInt32(&proxied) != 1 || payload["via"] != "proxy" {
		t.Fatalf("proxy was not used: calls=%d payload=%+v", proxied, payload)
	}
}

func TestClientNegativeMaxRetriesDisablesGetRetry(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := NewClient(ClientOptions{MaxRetries: -1, RetryBackoff: time.Millisecond})
	if err := client.GetJSON(context.Background(), server.URL, &map[string]any{}); err == nil {
		t.Fatal("GetJSON() accepted a 503")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestClientUsesCurrentDefaultTransport(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })

	var calls int32
	http.DefaultTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			Request:    request,
		}, nil
	})

	client := NewClient(ClientOptions{MaxRetries: -1})
	var payload map[string]any
	if err := client.GetJSON(context.Background(), "http://example.invalid/", &payload); err != nil {
		t.Fatalf("GetJSON() error = %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 || payload["ok"] != true {
		t.Fatalf("calls = %d, payload = %+v", got, payload)
	}
}

func TestProxyTransportAcceptsACustomDefaultTransport(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("unexpected request")
	})

	proxyURL, err := url.Parse("http://proxy.invalid:8080")
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	transport := ProxyTransport(func(*http.Request) (*url.URL, error) { return proxyURL, nil })
	if transport == nil || transport.Proxy == nil {
		t.Fatal("ProxyTransport() did not return a transport with a proxy function")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}
