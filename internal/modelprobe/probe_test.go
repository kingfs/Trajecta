package modelprobe

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/upstream"
)

func declaredProtocols(declared ...Protocol) map[Protocol]bool {
	out := map[Protocol]bool{
		ProtocolChatCompletions: false,
		ProtocolResponses:       false,
		ProtocolMessages:        false,
		ProtocolGenerateContent: false,
	}
	for _, protocol := range declared {
		out[protocol] = true
	}
	return out
}

func openAITarget(baseURL string) Target {
	return Target{
		ChannelID:       "nvidia-nim",
		Model:           "deepseek-v4.1-flash",
		WireModel:       "deepseek-ai/deepseek-v4.1-flash",
		ProtocolFamily:  upstream.ProtocolFamilyOpenAICompatible,
		ChannelEnabled:  true,
		ModelEnabled:    true,
		ModelState:      "enabled",
		Routable:        true,
		Declared:        declaredProtocols(ProtocolChatCompletions, ProtocolResponses),
		NativeResponses: true,
		Resolved: upstream.ResolvedUpstream{
			BaseURL:        strings.TrimRight(baseURL, "/") + "/v1",
			APIKey:         "sk-test-secret",
			ProviderPreset: "openai",
			APIType:        upstream.APITypeChatCompletions,
			ProtocolFamily: upstream.ProtocolFamilyOpenAICompatible,
			RoutingProfile: upstream.RoutingProfileOpenAIDefault,
		},
	}
}

func familyTarget(baseURL, family, apiType, routingProfile string, protocols ...Protocol) Target {
	target := openAITarget(baseURL)
	target.ProtocolFamily = family
	target.Declared = declaredProtocols(protocols...)
	target.Resolved.BaseURL = baseURL
	target.Resolved.ProtocolFamily = family
	target.Resolved.APIType = apiType
	target.Resolved.RoutingProfile = routingProfile
	target.Resolved.ProviderPreset = ""
	return target
}

func TestParseProtocol(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Protocol
	}{
		{"", ProtocolAuto},
		{"auto", ProtocolAuto},
		{"AUTO", ProtocolAuto},
		{" chat_completions ", ProtocolChatCompletions},
		{"responses", ProtocolResponses},
		{"messages", ProtocolMessages},
		{"generate_content", ProtocolGenerateContent},
		{"generate-content", ProtocolGenerateContent},
	} {
		got, err := ParseProtocol(tc.in)
		if err != nil {
			t.Fatalf("ParseProtocol(%q) error = %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseProtocol(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, invalid := range []string{"grpc", "chat", "openai"} {
		if _, err := ParseProtocol(invalid); err == nil {
			t.Fatalf("ParseProtocol(%q) error = nil, want an error", invalid)
		}
	}
}

func TestRunChatCompletionsSendsMinimalBodyAndAuth(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q, want /v1/chat/completions", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"pong"}}]}`))
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	target.Declared = declaredProtocols(ProtocolChatCompletions)
	report := Run(context.Background(), target, ProtocolAuto, nil)

	if report.Status != ReportStatusOK {
		t.Fatalf("status = %q, want ok; results = %+v", report.Status, report.Results)
	}
	if len(report.Results) != 1 || report.Results[0].Status != StatusOK {
		t.Fatalf("results = %+v", report.Results)
	}
	result := report.Results[0]
	if result.HTTPStatus != http.StatusOK || result.LatencyMS < 0 || result.Error != "" {
		t.Fatalf("result = %+v", result)
	}
	if !strings.HasSuffix(result.URL, "/v1/chat/completions") || result.Method != http.MethodPost {
		t.Fatalf("result url/method = %q/%q", result.URL, result.Method)
	}
	if gotAuth != "Bearer sk-test-secret" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotBody["model"] != "deepseek-ai/deepseek-v4.1-flash" {
		t.Fatalf("body.model = %v", gotBody["model"])
	}
	if gotBody["max_tokens"] != float64(16) || gotBody["stream"] != false {
		t.Fatalf("body = %v", gotBody)
	}
	messages, ok := gotBody["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("body.messages = %v", gotBody["messages"])
	}
	message := messages[0].(map[string]any)
	if message["role"] != "user" || message["content"] != "ping" {
		t.Fatalf("body.messages[0] = %v", message)
	}
	if len(report.Suggestions) != 0 {
		t.Fatalf("suggestions = %+v, want none", report.Suggestions)
	}
}

func TestRunLeavesNVIDIAResponsesPlain404Unknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"chat.completion","choices":[]}`))
		case "/v1/responses":
			// NVIDIA NIM's plain-text answer for a route it does not serve. A
			// reverse proxy or a wrong base URL answers the same way, so it
			// cannot prove the endpoint or model is missing.
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	report := Run(context.Background(), openAITarget(server.URL), ProtocolAuto, nil)

	if report.Status != ReportStatusPartial {
		t.Fatalf("status = %q, want partial; results = %+v", report.Status, report.Results)
	}
	byProtocol := map[Protocol]Result{}
	for _, result := range report.Results {
		byProtocol[result.Protocol] = result
	}
	if byProtocol[ProtocolChatCompletions].Status != StatusOK {
		t.Fatalf("chat result = %+v", byProtocol[ProtocolChatCompletions])
	}
	responses := byProtocol[ProtocolResponses]
	if responses.Status != StatusUnknown {
		t.Fatalf("responses status = %q, want unknown; result = %+v", responses.Status, responses)
	}
	if responses.HTTPStatus != http.StatusNotFound {
		t.Fatalf("responses http status = %d", responses.HTTPStatus)
	}
	if !responses.Declared {
		t.Fatalf("responses declared = false")
	}
	if !strings.Contains(responses.Hint, "left unchanged") {
		t.Fatalf("responses hint = %q, want the inconclusive hint", responses.Hint)
	}
	if len(report.Suggestions) != 0 {
		t.Fatalf("suggestions = %+v, want none for an inconclusive 404", report.Suggestions)
	}
}

// A reverse proxy, a wrong base URL or an upstream that answers plain 404s can
// leave every tried protocol unknown. That report is inconclusive, not failed:
// no answer proved an endpoint or model is missing, and nothing may be written
// from it. A definite failure mixed with unknown still reports failed.
func TestRunReportsAllUnknownAsInconclusive(t *testing.T) {
	plainNotFound := func(t *testing.T) *httptest.Server {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found\n"))
		}))
		t.Cleanup(server.Close)
		return server
	}

	t.Run("single declared protocol", func(t *testing.T) {
		server := plainNotFound(t)
		target := openAITarget(server.URL)
		target.Declared = declaredProtocols(ProtocolResponses)
		report := Run(context.Background(), target, ProtocolAuto, nil)

		if len(report.Results) != 1 || report.Results[0].Protocol != ProtocolResponses ||
			report.Results[0].Status != StatusUnknown {
			t.Fatalf("results = %+v, want one unknown responses result", report.Results)
		}
		if report.Status != ReportStatusInconclusive {
			t.Fatalf("status = %q, want inconclusive", report.Status)
		}
		if len(report.Suggestions) != 0 {
			t.Fatalf("suggestions = %+v, want none", report.Suggestions)
		}
	})

	t.Run("every declared protocol", func(t *testing.T) {
		server := plainNotFound(t)
		target := openAITarget(server.URL)
		target.Declared = declaredProtocols(ProtocolChatCompletions, ProtocolResponses)
		report := Run(context.Background(), target, ProtocolAuto, nil)

		if len(report.Results) != 2 {
			t.Fatalf("results = %+v, want chat and responses", report.Results)
		}
		for _, result := range report.Results {
			if result.Status != StatusUnknown {
				t.Fatalf("result = %+v, want unknown", result)
			}
		}
		if report.Status != ReportStatusInconclusive {
			t.Fatalf("status = %q, want inconclusive", report.Status)
		}
	})

	t.Run("forced single protocol", func(t *testing.T) {
		server := plainNotFound(t)
		target := openAITarget(server.URL)
		target.Declared = declaredProtocols()
		report := RunForced(context.Background(), target, []Protocol{ProtocolResponses}, nil)

		if len(report.Results) != 1 || report.Results[0].Status != StatusUnknown {
			t.Fatalf("results = %+v, want one unknown result", report.Results)
		}
		if report.Status != ReportStatusInconclusive {
			t.Fatalf("status = %q, want inconclusive", report.Status)
		}
	})

	t.Run("definite failure mixed with unknown stays failed", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/chat/completions":
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("404 page not found\n"))
			case "/v1/responses":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"unauthorized"}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		target := openAITarget(server.URL)
		target.Declared = declaredProtocols(ProtocolChatCompletions, ProtocolResponses)
		report := Run(context.Background(), target, ProtocolAuto, nil)

		byProtocol := map[Protocol]Result{}
		for _, result := range report.Results {
			byProtocol[result.Protocol] = result
		}
		if byProtocol[ProtocolChatCompletions].Status != StatusUnknown {
			t.Fatalf("chat result = %+v, want unknown", byProtocol[ProtocolChatCompletions])
		}
		if byProtocol[ProtocolResponses].Status != StatusAuthFailed {
			t.Fatalf("responses result = %+v, want auth_failed", byProtocol[ProtocolResponses])
		}
		if report.Status != ReportStatusFailed {
			t.Fatalf("status = %q, want failed when a definite failure is mixed with unknown", report.Status)
		}
	})
}

func TestRunAutoProbesDeclaredNonNativeResponses(t *testing.T) {
	// The incident shape: the channel declares Responses support, but the gateway will
	// not pass `/v1/responses` through natively. The probe must still test the route so
	// the operator learns that the declaration is not backed by the upstream.
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		switch r.URL.Path {
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[]}`))
		case "/v1/responses":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	target.NativeResponses = false
	report := Run(context.Background(), target, ProtocolAuto, nil)

	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("upstream calls = %d, want chat and responses", got)
	}
	if report.Status != ReportStatusPartial {
		t.Fatalf("status = %q, want partial; results = %+v", report.Status, report.Results)
	}
	var responses *Result
	for i := range report.Results {
		if report.Results[i].Protocol == ProtocolResponses {
			responses = &report.Results[i]
		}
	}
	if responses == nil || responses.Status != StatusUnknown || !responses.Declared {
		t.Fatalf("responses result = %+v", responses)
	}
	const nativeHint = "declared Responses is not used natively; the gateway will answer /v1/responses through the local runtime unless the model is marked supports_responses=true"
	if !containsString(report.Warnings, nativeHint) {
		t.Fatalf("warnings = %#v", report.Warnings)
	}
	if !strings.Contains(responses.Hint, nativeHint) {
		t.Fatalf("responses hint = %q, want the native-runtime hint", responses.Hint)
	}
	if len(report.Suggestions) != 0 {
		t.Fatalf("suggestions = %+v, want none for a plain-text 404", report.Suggestions)
	}
}

func TestRunAutoWarnsWhenResponsesIsTranslatedToChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	target.Declared = declaredProtocols(ProtocolChatCompletions)
	target.NativeResponses = true
	report := Run(context.Background(), target, ProtocolAuto, nil)

	if !containsString(report.Warnings, "/v1/responses is not declared; the local Responses runtime will translate /v1/responses requests into /v1/chat/completions") {
		t.Fatalf("warnings = %#v", report.Warnings)
	}
}

func TestRunExplicitUndeclaredProtocolSkipsWithoutCalling(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	target.Declared = declaredProtocols(ProtocolChatCompletions)
	report := Run(context.Background(), target, ProtocolResponses, nil)

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("upstream calls = %d, want 0 for an undeclared protocol", got)
	}
	if report.Status != ReportStatusUnsupported {
		t.Fatalf("status = %q, want unsupported", report.Status)
	}
	if len(report.Results) != 1 || report.Results[0].Status != StatusSkipped || report.Results[0].Declared {
		t.Fatalf("results = %+v", report.Results)
	}
}

func TestRunProtocolFamilyMismatchIsUnsupportedWithoutCalling(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer server.Close()

	target := familyTarget(server.URL, upstream.ProtocolFamilyAnthropicMessages, upstream.APITypeMessages, upstream.RoutingProfileAnthropicDefault, ProtocolMessages)
	target.WireModel = "claude-test"
	report := Run(context.Background(), target, ProtocolChatCompletions, nil)

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("upstream calls = %d, want 0", got)
	}
	if report.Status != ReportStatusUnsupported {
		t.Fatalf("status = %q, want unsupported", report.Status)
	}
	if len(report.Results) != 1 || report.Results[0].Status != StatusUnsupportedProtocol {
		t.Fatalf("results = %+v", report.Results)
	}
}

func TestRunAnthropicMessagesUsesXAPIKey(t *testing.T) {
	var gotAPIKey string
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-api-key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg-1","type":"message","content":[{"type":"text","text":"pong"}]}`))
	}))
	defer server.Close()

	target := familyTarget(server.URL, upstream.ProtocolFamilyAnthropicMessages, upstream.APITypeMessages, upstream.RoutingProfileAnthropicDefault, ProtocolMessages)
	target.WireModel = "claude-test"
	target.Resolved.APIVersion = upstream.DefaultAnthropicAPIVersion
	report := Run(context.Background(), target, ProtocolAuto, nil)

	if report.Status != ReportStatusOK {
		t.Fatalf("status = %q, results = %+v", report.Status, report.Results)
	}
	if gotPath != "/v1/messages" || gotAPIKey != "sk-test-secret" {
		t.Fatalf("path/api-key = %q/%q", gotPath, gotAPIKey)
	}
}

func TestRunGenerateContentPaths(t *testing.T) {
	for _, tc := range []struct {
		name           string
		family         string
		routingProfile string
		wireModel      string
		wantPath       string
	}{
		{
			name:           "google",
			family:         upstream.ProtocolFamilyGoogleGenAI,
			routingProfile: upstream.RoutingProfileGoogleAIStudio,
			wireModel:      "gemini-2.5-flash",
			wantPath:       "/v1beta/models/gemini-2.5-flash:generateContent",
		},
		{
			name:           "vertex",
			family:         upstream.ProtocolFamilyVertexNative,
			routingProfile: upstream.RoutingProfileVertexExpress,
			wireModel:      "gemini-2.5-pro",
			wantPath:       "/v1/publishers/google/models/gemini-2.5-pro:generateContent",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			var gotBody map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					t.Errorf("decode body: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"pong"}]}}]}`))
			}))
			defer server.Close()

			target := familyTarget(server.URL, tc.family, upstream.APITypeGemini, tc.routingProfile, ProtocolGenerateContent)
			target.WireModel = tc.wireModel
			report := Run(context.Background(), target, ProtocolAuto, nil)

			if report.Status != ReportStatusOK {
				t.Fatalf("status = %q, results = %+v", report.Status, report.Results)
			}
			if gotPath != tc.wantPath {
				t.Fatalf("path = %q, want %q", gotPath, tc.wantPath)
			}
			contents, ok := gotBody["contents"].([]any)
			if !ok || len(contents) != 1 {
				t.Fatalf("body.contents = %v", gotBody["contents"])
			}
			parts := contents[0].(map[string]any)["parts"].([]any)
			if parts[0].(map[string]any)["text"] != "ping" {
				t.Fatalf("body.parts = %v", parts)
			}
			generationConfig, ok := gotBody["generationConfig"].(map[string]any)
			if !ok || generationConfig["maxOutputTokens"] != float64(16) {
				t.Fatalf("body.generationConfig = %v", gotBody["generationConfig"])
			}
		})
	}
}

func TestRunClassifiesStatusCodeFamilies(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		content    string
		want       string
	}{
		{"unauthorized", http.StatusUnauthorized, `{"error":{"message":"missing key"}}`, "application/json", StatusAuthFailed},
		{"bad request auth keyword", http.StatusBadRequest, `{"error":{"message":"Incorrect API key provided"}}`, "application/json", StatusAuthFailed},
		{"bad request", http.StatusBadRequest, `{"error":{"message":"unknown field messages"}}`, "application/json", StatusInvalidRequest},
		{"unprocessable", http.StatusUnprocessableEntity, `{"error":{"message":"unprocessable"}}`, "application/json", StatusInvalidRequest},
		{"bad request model not supported", http.StatusBadRequest, `{"error":{"message":"The model gpt-x is not supported"}}`, "application/json", StatusModelNotFound},
		{"bad request unknown model", http.StatusBadRequest, `{"error":{"message":"unknown model: gpt-x"}}`, "application/json", StatusModelNotFound},
		{"unprocessable model not found", http.StatusUnprocessableEntity, `{"error":{"message":"model foo not found"}}`, "application/json", StatusModelNotFound},
		{"bad request model code", http.StatusBadRequest, `{"error":{"code":"model_not_found","message":"no such model"}}`, "application/json", StatusModelNotFound},
		{"model not found code", http.StatusNotFound, `{"error":{"code":"model_not_found","message":"no route"}}`, "application/json", StatusModelNotFound},
		{"model does not exist", http.StatusNotFound, `{"error":{"message":"The model does not exist"}}`, "application/json", StatusModelNotFound},
		{"structured endpoint not supported code", http.StatusNotFound, `{"error":{"code":"endpoint_not_supported","message":"endpoint not served"}}`, "application/json", StatusEndpointNotSupported},
		{"structured endpoint code with model wording", http.StatusNotFound, `{"error":{"code":"endpoint_not_supported","message":"model x is not supported on this endpoint"}}`, "application/json", StatusEndpointNotSupported},
		{"structured invalid url", http.StatusNotFound, `{"error":{"type":"invalid_request_error","message":"Invalid URL (POST /v1/responses)"}}`, "application/json", StatusEndpointNotSupported},
		{"structured anthropic not found error", http.StatusNotFound, `{"type":"error","error":{"type":"not_found_error","message":"Not Found"}}`, "application/json", StatusEndpointNotSupported},
		{"structured anthropic model not found", http.StatusNotFound, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-x not found"}}`, "application/json", StatusModelNotFound},
		{"structured google status not found", http.StatusNotFound, `{"error":{"code":404,"message":"Requested entity was not found","status":"NOT_FOUND"}}`, "application/json", StatusEndpointNotSupported},
		{"structured azure deployment not found", http.StatusNotFound, `{"error":{"code":"DeploymentNotFound","message":"The API deployment for this resource does not exist."}}`, "application/json", StatusModelNotFound},
		{"structured endpoint wording wins over model mention", http.StatusNotFound, `{"error":{"message":"model gpt-5 is not supported on this endpoint"}}`, "application/json", StatusEndpointNotSupported},
		{"structured generic not found stays unknown", http.StatusNotFound, `{"error":{"message":"Not Found"}}`, "application/json", StatusUnknown},
		{"plain page not found", http.StatusNotFound, "404 page not found\n", "text/plain; charset=utf-8", StatusUnknown},
		{"html not found", http.StatusNotFound, "<html><head><title>404</title></head></html>", "text/html", StatusUnknown},
		{"empty not found", http.StatusNotFound, "", "", StatusUnknown},
		{"plain model not found stays unknown", http.StatusNotFound, "model not found", "text/plain", StatusUnknown},
		{"fastapi detail not found stays unknown", http.StatusNotFound, `{"detail":"Not Found"}`, "application/json", StatusUnknown},
		{"method not allowed", http.StatusMethodNotAllowed, "not allowed", "text/plain", StatusEndpointNotSupported},
		{"not implemented", http.StatusNotImplemented, "", "", StatusEndpointNotSupported},
		{"rate limited", http.StatusTooManyRequests, `{"error":{"message":"slow down"}}`, "application/json", StatusRateLimited},
		{"upstream 5xx", http.StatusBadGateway, "bad gateway", "text/plain", StatusUpstream5xx},
		{"redirect", http.StatusFound, "", "", StatusInvalidResponse},
		{"invalid response text", http.StatusOK, "pong", "text/plain", StatusInvalidResponse},
		{"invalid response shape", http.StatusOK, `{"id":"x"}`, "application/json", StatusInvalidResponse},
		{"invalid response error envelope", http.StatusOK, `{"error":{"message":"boom"}}`, "application/json", StatusInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.content != "" {
					w.Header().Set("Content-Type", tc.content)
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			target := openAITarget(server.URL)
			target.Declared = declaredProtocols(ProtocolChatCompletions)
			report := Run(context.Background(), target, ProtocolChatCompletions, nil)

			if len(report.Results) != 1 {
				t.Fatalf("results = %+v", report.Results)
			}
			result := report.Results[0]
			if result.Status != tc.want {
				t.Fatalf("status = %q, want %q (http %d body %q)", result.Status, tc.want, tc.statusCode, tc.body)
			}
			if result.HTTPStatus != tc.statusCode {
				t.Fatalf("http status = %d, want %d", result.HTTPStatus, tc.statusCode)
			}
			if tc.want == StatusOK && result.Error != "" {
				t.Fatalf("ok result carried an error: %q", result.Error)
			}
			if tc.want != StatusOK && result.Hint == "" {
				t.Fatalf("non-ok result has no hint: %+v", result)
			}
		})
	}
}

func TestRunClassifiesTransportFailures(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[]}`))
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		target := openAITarget(server.URL)
		target.Declared = declaredProtocols(ProtocolChatCompletions)
		report := Run(ctx, target, ProtocolChatCompletions, nil)

		if len(report.Results) != 1 || report.Results[0].Status != StatusTimeout {
			t.Fatalf("results = %+v, want timeout", report.Results)
		}
	})

	t.Run("network error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := server.URL
		server.Close()

		target := openAITarget(closedURL)
		target.Declared = declaredProtocols(ProtocolChatCompletions)
		report := Run(context.Background(), target, ProtocolChatCompletions, nil)

		if len(report.Results) != 1 || report.Results[0].Status != StatusNetworkError {
			t.Fatalf("results = %+v, want network_error", report.Results)
		}
	})
}

func TestRunNeverLeaksAPIKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: sk-test-secret"}}`))
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	target.Declared = declaredProtocols(ProtocolChatCompletions)
	report := Run(context.Background(), target, ProtocolChatCompletions, nil)

	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal(report) error = %v", err)
	}
	if strings.Contains(string(encoded), "sk-test-secret") {
		t.Fatalf("API key leaked into the report: %s", encoded)
	}
	if len(report.Results) != 1 || report.Results[0].Status != StatusAuthFailed {
		t.Fatalf("results = %+v", report.Results)
	}
	if !strings.Contains(report.Results[0].Error, "REDACTED") {
		t.Fatalf("error was not redacted: %q", report.Results[0].Error)
	}
	if len(report.Results[0].Error) > 200 {
		t.Fatalf("error snippet is longer than 200 runes: %d", len([]rune(report.Results[0].Error)))
	}
}

func TestRunReportsAuthAndConfigSuggestions(t *testing.T) {
	t.Run("all auth failed", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"unauthorized"}}`))
		}))
		defer server.Close()

		target := openAITarget(server.URL)
		target.Declared = declaredProtocols(ProtocolChatCompletions, ProtocolResponses)
		report := Run(context.Background(), target, ProtocolAuto, nil)

		if !hasSuggestion(report.Suggestions, "verify_credentials", "channel") {
			t.Fatalf("suggestions = %+v, want verify_credentials", report.Suggestions)
		}
		if report.Status != ReportStatusFailed {
			t.Fatalf("status = %q, want failed", report.Status)
		}
	})

	t.Run("all model not found", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"model_not_found","message":"model not found"}}`))
		}))
		defer server.Close()

		target := openAITarget(server.URL)
		target.Declared = declaredProtocols(ProtocolChatCompletions, ProtocolResponses)
		report := Run(context.Background(), target, ProtocolAuto, nil)

		if !hasSuggestion(report.Suggestions, "resync_models", "channel") {
			t.Fatalf("suggestions = %+v, want resync_models", report.Suggestions)
		}
	})

	t.Run("all endpoint not supported", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"endpoint_not_supported","message":"endpoint not served"}}`))
		}))
		defer server.Close()

		target := openAITarget(server.URL)
		target.Declared = declaredProtocols(ProtocolChatCompletions, ProtocolResponses)
		report := Run(context.Background(), target, ProtocolAuto, nil)

		if !hasSuggestion(report.Suggestions, "check_channel_config", "channel") {
			t.Fatalf("suggestions = %+v, want check_channel_config", report.Suggestions)
		}
	})
}

// A 404 on a declared Responses surface that the provider structured as
// model_not_found or endpoint_not_supported is decisive either way, so a
// working chat surface must suggest clearing Responses support for both. A
// plain-text/reverse-proxy 404 stays unknown and suggests nothing.
func TestRunSuggestsDisablingResponsesForDecisiveResponses404(t *testing.T) {
	for _, tc := range []struct {
		name        string
		body        string
		contentType string
		wantStatus  string
	}{
		{"endpoint not supported", `{"error":{"code":"endpoint_not_supported","message":"endpoint not served"}}`, "application/json", StatusEndpointNotSupported},
		{"model not found", `{"error":{"code":"model_not_found","message":"model not found on this route"}}`, "application/json", StatusModelNotFound},
		{"plain reverse proxy 404", "404 page not found\n", "text/plain; charset=utf-8", StatusUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/chat/completions" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"choices":[]}`))
					return
				}
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			target := openAITarget(server.URL)
			target.Declared = declaredProtocols(ProtocolChatCompletions, ProtocolResponses)
			report := Run(context.Background(), target, ProtocolAuto, nil)

			byProtocol := map[Protocol]Result{}
			for _, result := range report.Results {
				byProtocol[result.Protocol] = result
			}
			if byProtocol[ProtocolChatCompletions].Status != StatusOK {
				t.Fatalf("chat result = %+v", byProtocol[ProtocolChatCompletions])
			}
			if byProtocol[ProtocolResponses].Status != tc.wantStatus {
				t.Fatalf("responses result = %+v, want status %q", byProtocol[ProtocolResponses], tc.wantStatus)
			}
			if tc.wantStatus == StatusUnknown {
				if len(report.Suggestions) != 0 {
					t.Fatalf("suggestions = %+v, want none for an unknown 404", report.Suggestions)
				}
				return
			}
			if report.Status != ReportStatusPartial {
				t.Fatalf("status = %q, want partial", report.Status)
			}
			if len(report.Suggestions) != 1 || report.Suggestions[0].Kind != "disable_capability" ||
				report.Suggestions[0].Capability != "responses" || report.Suggestions[0].Scope != "model" {
				t.Fatalf("suggestions = %+v, want one model-scoped disable_capability for responses", report.Suggestions)
			}
		})
	}
}

func TestRunWithoutDeclaredProtocolsIsUnsupported(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	target.Declared = declaredProtocols()
	report := Run(context.Background(), target, ProtocolAuto, nil)

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("upstream calls = %d, want 0", got)
	}
	if report.Status != ReportStatusUnsupported || len(report.Results) != 0 {
		t.Fatalf("report = %+v", report)
	}
	if report.Declared == nil || len(report.Declared) != 4 {
		t.Fatalf("declared = %+v, want all four protocols present", report.Declared)
	}
}

func TestRunCopiesTargetFieldsIntoReport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	target.ChannelID = "chan"
	target.Model = "client-model"
	target.WireModel = "wire-model"
	target.ProtocolFamily = upstream.ProtocolFamilyOpenAICompatible
	target.ModelState = "unverified"
	target.Routable = true
	target.ChannelEnabled = false
	target.ModelEnabled = true
	target.NativeResponses = false
	target.Declared = declaredProtocols(ProtocolChatCompletions)
	report := Run(context.Background(), target, ProtocolAuto, nil)

	if report.ChannelID != "chan" || report.Model != "client-model" || report.WireModel != "wire-model" {
		t.Fatalf("identity = %+v", report)
	}
	if report.ModelState != "unverified" || !report.Routable || report.ChannelEnabled || !report.ModelEnabled {
		t.Fatalf("state fields = %+v", report)
	}
	if report.NativeResponses {
		t.Fatalf("native_responses = true")
	}
	if report.StartedAt.IsZero() || report.CompletedAt.IsZero() || report.DurationMS < 0 {
		t.Fatalf("timing = %+v", report)
	}
	if report.Results == nil || report.Suggestions == nil || report.Warnings == nil {
		t.Fatalf("nil slices in report: %+v", report)
	}
	// The report must not materialize the resolved upstream (which carries the
	// decrypted API key).
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal(report) error = %v", err)
	}
	if strings.Contains(string(encoded), "sk-test-secret") {
		t.Fatalf("API key leaked into the report JSON: %s", encoded)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func hasSuggestion(suggestions []Suggestion, kind, scope string) bool {
	for _, suggestion := range suggestions {
		if suggestion.Kind == kind && suggestion.Scope == scope {
			return true
		}
	}
	return false
}

func TestRunForcedIgnoresDeclaredProtocols(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		switch r.URL.Path {
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[]}`))
		case "/v1/responses":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	// The declarations are wrong/empty on purpose: forced detection must not care.
	target.Declared = declaredProtocols()
	report := RunForced(context.Background(), target, []Protocol{ProtocolChatCompletions, ProtocolResponses}, nil)

	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("upstream calls = %d, want both protocols probed", got)
	}
	if len(report.Results) != 2 {
		t.Fatalf("results = %+v", report.Results)
	}
	byProtocol := map[Protocol]Result{}
	for _, result := range report.Results {
		byProtocol[result.Protocol] = result
	}
	if byProtocol[ProtocolChatCompletions].Status != StatusOK {
		t.Fatalf("chat result = %+v", byProtocol[ProtocolChatCompletions])
	}
	if byProtocol[ProtocolResponses].Status != StatusUnknown {
		t.Fatalf("responses result = %+v", byProtocol[ProtocolResponses])
	}
	if byProtocol[ProtocolChatCompletions].Declared {
		t.Fatalf("forced probe reported declared = true for an undeclared protocol")
	}
	if report.Status != ReportStatusPartial {
		t.Fatalf("status = %q, want partial (chat ok, responses not served)", report.Status)
	}
}

func TestRunForcedCollapsesDuplicatesAndKeepsOrder(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()

	target := openAITarget(server.URL)
	report := RunForced(context.Background(), target, []Protocol{
		ProtocolChatCompletions, ProtocolAuto, ProtocolChatCompletions,
	}, nil)
	if len(report.Results) != 1 || len(paths) != 1 {
		t.Fatalf("results = %+v, paths = %v", report.Results, paths)
	}
}

func TestRunForcedFamilyMismatchIsUnsupportedWithoutCalling(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer server.Close()

	target := familyTarget(server.URL, upstream.ProtocolFamilyAnthropicMessages, upstream.APITypeMessages, upstream.RoutingProfileAnthropicDefault, ProtocolMessages)
	report := RunForced(context.Background(), target, []Protocol{ProtocolChatCompletions, ProtocolResponses}, nil)

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("upstream calls = %d, want 0", got)
	}
	if len(report.Results) != 2 {
		t.Fatalf("results = %+v", report.Results)
	}
	for _, result := range report.Results {
		if result.Status != StatusUnsupportedProtocol {
			t.Fatalf("%s result = %+v", result.Protocol, result)
		}
	}
	if report.Status != ReportStatusUnsupported {
		t.Fatalf("status = %q, want unsupported", report.Status)
	}
}

// TestRunSendsOpenCodeSession pins the header OpenCode's gateway requires: the
// probe is a stateless call, so it derives a session id and sends it. The
// target's base URL keeps the real host because that is what decides whether
// the headers apply.
func TestRunSendsOpenCodeSession(t *testing.T) {
	t.Parallel()

	var received http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","choices":[]}`))
	}))
	defer server.Close()

	target := Target{
		ChannelID:       "opencode-go",
		Model:           "glm-5.3",
		WireModel:       "glm-5.3",
		ProtocolFamily:  upstream.ProtocolFamilyOpenAICompatible,
		ChannelEnabled:  true,
		ModelEnabled:    true,
		ModelState:      "enabled",
		Routable:        true,
		Declared:        declaredProtocols(ProtocolChatCompletions),
		NativeResponses: false,
		Resolved: upstream.ResolvedUpstream{
			BaseURL:        "http://opencode.ai/inference/go/openai/v1",
			APIKey:         "oc_sk_test",
			ProviderPreset: "opencode_go",
			APIType:        upstream.APITypeChatCompletions,
			ProtocolFamily: upstream.ProtocolFamilyOpenAICompatible,
			RoutingProfile: upstream.RoutingProfileOpenAIDefault,
		},
	}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}}
	report := Run(context.Background(), target, ProtocolChatCompletions, client)
	if report.Status != ReportStatusOK {
		t.Fatalf("Status = %q, want ok (results %+v)", report.Status, report.Results)
	}
	if got := received.Get("x-opencode-session"); got == "" {
		t.Fatal("x-opencode-session was not sent")
	}
	if got := received.Get("x-opencode-client"); got != "cli" {
		t.Fatalf("x-opencode-client = %q, want cli", got)
	}
}
