package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProtocolRequests(t *testing.T) {
	cases := []struct {
		protocol Protocol
		path     string
		contains []string
	}{
		{ProtocolChatCompletions, "/v1/chat/completions", []string{`"messages"`, `"max_tokens"`}},
		{ProtocolResponses, "/v1/responses", []string{`"input"`, `"max_output_tokens"`}},
		{ProtocolMessages, "/v1/messages", []string{`"max_tokens"`, `"messages"`}},
		{ProtocolGenerateContent, "/models/gemini-2.0:generateContent", []string{`"contents"`, `"generationConfig"`}},
	}
	for _, tc := range cases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			var seenPath, seenAuth string
			var seenBody string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seenPath = r.URL.Path
				seenAuth = r.Header.Get("Authorization")
				data := make([]byte, 2048)
				n, _ := r.Body.Read(data)
				seenBody = string(data[:n])
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			defer server.Close()

			result := Run(context.Background(), tc.protocol, Target{
				BaseURL: server.URL + "/v1",
				APIKey:  "sk-test",
				Model:   "gemini-2.0",
			})
			if !result.OK || result.Class != ClassSuccess {
				t.Fatalf("result = %+v", result)
			}
			if !strings.HasSuffix(seenPath, tc.path) {
				t.Fatalf("path = %q, want suffix %q", seenPath, tc.path)
			}
			if seenAuth != "Bearer sk-test" {
				t.Fatalf("authorization = %q", seenAuth)
			}
			for _, needle := range tc.contains {
				if !strings.Contains(seenBody, needle) {
					t.Fatalf("body %q missing %q", seenBody, needle)
				}
			}
			if !json.Valid([]byte(seenBody)) {
				t.Fatalf("body is not valid JSON: %q", seenBody)
			}
		})
	}
}

func TestClassification(t *testing.T) {
	cases := map[int]Class{
		200: ClassSuccess,
		401: ClassAuth,
		403: ClassAuth,
		404: ClassNotFound,
		429: ClassRateLimited,
		500: ClassUpstream,
	}
	for status, want := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		result := Run(context.Background(), ProtocolChatCompletions, Target{
			BaseURL: server.URL + "/v1", Model: "gpt-5",
		})
		server.Close()
		if result.Class != want {
			t.Fatalf("status %d classified %q, want %q", status, result.Class, want)
		}
	}
}

func TestTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
	}))
	defer server.Close()
	result := Run(context.Background(), ProtocolChatCompletions, Target{
		BaseURL: server.URL + "/v1", Model: "gpt-5", Timeout: 10 * time.Millisecond,
	})
	if result.Class != ClassTimeout {
		t.Fatalf("class = %q, want timeout", result.Class)
	}
}

func TestInvalidTarget(t *testing.T) {
	result := Run(context.Background(), ProtocolChatCompletions, Target{})
	if result.Class != ClassInvalid || result.OK {
		t.Fatalf("result = %+v", result)
	}
}

func TestRawBodyIsKeptBeyondDisplayTruncation(t *testing.T) {
	payload := `{"choices":[],"padding":"` + strings.Repeat("x", 2048) + `"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()
	result := Run(context.Background(), ProtocolChatCompletions, Target{
		BaseURL: server.URL + "/v1", Model: "gpt-5", MaxBodyBytes: 8 << 10,
	})
	if !result.OK || result.Class != ClassSuccess {
		t.Fatalf("result = %+v", result)
	}
	if len(result.Body) != 512 {
		t.Fatalf("display body length = %d, want 512", len(result.Body))
	}
	if string(result.Raw) != payload {
		t.Fatalf("raw body was truncated: got %d bytes, want %d", len(result.Raw), len(payload))
	}
}
