package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	client := NewClient(ClientOptions{Timeout: 20 * time.Millisecond, MaxRetries: 0})
	if err := client.GetJSON(context.Background(), server.URL, &map[string]any{}); err == nil {
		t.Fatal("GetJSON() ignored the timeout")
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
		MaxRetries: 0,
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
