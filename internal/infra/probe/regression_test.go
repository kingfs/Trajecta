package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestProbeRegression pins the four protocol judgements after the probe core
// consolidation: the same five outcomes must keep their classification.
func TestProbeRegression(t *testing.T) {
	protocols := []Protocol{ProtocolChatCompletions, ProtocolResponses, ProtocolMessages, ProtocolGenerateContent}
	for _, protocol := range protocols {
		t.Run(string(protocol)+"/success", func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()
			result := Run(context.Background(), protocol, Target{BaseURL: server.URL + "/v1", Model: "m", APIKey: "sk"})
			if !result.OK || result.Class != ClassSuccess {
				t.Fatalf("result = %+v", result)
			}
		})
	}

	cases := map[int]Class{
		http.StatusUnauthorized:       ClassAuth,
		http.StatusForbidden:          ClassAuth,
		http.StatusTooManyRequests:    ClassRateLimited,
		http.StatusNotFound:           ClassNotFound,
		http.StatusServiceUnavailable: ClassUpstream,
	}
	for status, want := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		result := Run(context.Background(), ProtocolChatCompletions, Target{BaseURL: server.URL + "/v1", Model: "m"})
		server.Close()
		if result.Class != want {
			t.Fatalf("status %d classified %q, want %q", status, result.Class, want)
		}
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	}))
	defer slow.Close()
	result := Run(context.Background(), ProtocolChatCompletions, Target{BaseURL: slow.URL + "/v1", Model: "m", Timeout: 5 * time.Millisecond})
	if result.Class != ClassTimeout {
		t.Fatalf("timeout classified %q", result.Class)
	}
}
