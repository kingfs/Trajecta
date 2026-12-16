package upstream

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestDefaultConnectivityHTTPClientVerifiesTLSByDefault(t *testing.T) {
	t.Parallel()

	client := defaultConnectivityHTTPClient()
	if client.Timeout == 0 {
		t.Fatal("default connectivity client has no timeout")
	}
	transport, _ := client.Transport.(*http.Transport)
	if transport != nil && transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("default connectivity client disables TLS certificate verification")
	}
}

type failingReadCloser struct{}

func (failingReadCloser) Read([]byte) (int, error) {
	return 0, errors.New("connection reset")
}

func (failingReadCloser) Close() error { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestDiscoverModelsResolvedReturnsBodyReadError(t *testing.T) {
	resolved := ResolvedUpstream{
		BaseURL:        "http://probe.invalid/v1",
		ProtocolFamily: ProtocolFamilyOpenAICompatible,
		RoutingProfile: RoutingProfileOpenAIDefault,
	}
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       failingReadCloser{},
			Request:    request,
		}, nil
	})}
	_, err := DiscoverModelsResolved(resolved, client)
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("error = %v, want the body read failure", err)
	}
}
