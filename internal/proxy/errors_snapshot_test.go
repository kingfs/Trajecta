package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/testgolden"
)

// TestErrorCodeSnapshot freezes the error a client receives for each protocol
// family: status code, the headers that carry the source, and the JSON shape.
// SDKs branch on both the status and the envelope, so a shape change under the
// same code is as breaking as a renamed code.
func TestErrorCodeSnapshot(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		status  int
		code    string
		message string
	}{
		{name: "openai-model-not-enabled", path: "/v1/chat/completions", status: http.StatusNotFound, code: "model_not_enabled", message: "The model is not enabled for this deployment."},
		{name: "openai-model-unknown", path: "/v1/chat/completions", status: http.StatusNotFound, code: "model_unknown", message: "No channel serves this model."},
		{name: "openai-conversion-unsupported", path: "/v1/chat/completions", status: http.StatusBadRequest, code: "protocol_conversion_unsupported", message: "This request cannot be converted without losing content."},
		{name: "openai-invalid-encrypted-content", path: "/v1/responses", status: http.StatusBadRequest, code: "invalid_encrypted_content", message: "The encrypted content could not be verified."},
		{name: "openai-rate-limited", path: "/v1/chat/completions", status: http.StatusTooManyRequests, code: "rate_limited", message: "Rate limit exceeded."},
		{name: "anthropic-invalid-request", path: "/v1/messages", status: http.StatusBadRequest, code: "invalid_request_body", message: "Failed to read request body"},
		{name: "gemini-rate-limited", path: "/v1beta/models/gemini-2.0-flash:generateContent", status: http.StatusTooManyRequests, code: "rate_limited", message: "Rate limit exceeded."},
		{name: "ollama-show-error", path: "/api/show", status: http.StatusNotFound, code: "model_unknown", message: "model not found"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, tc.path, nil)
			recorder := httptest.NewRecorder()
			writeProxyError(recorder, request, tc.status, tc.code, tc.message)

			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.status)
			}
			body := recorder.Body.Bytes()
			if !json.Valid(body) {
				t.Fatalf("body is not JSON: %s", body)
			}
			var envelope struct {
				Error json.RawMessage `json:"error"`
			}
			if err := json.Unmarshal(body, &envelope); err != nil || len(envelope.Error) == 0 {
				t.Fatalf("body has no error envelope: %s", body)
			}

			testgolden.AssertJSON(t, "errors/"+tc.name, errorSnapshot{
				Status:      recorder.Code,
				ContentType: recorder.Header().Get("Content-Type"),
				Source:      recorder.Header().Get("X-Trajecta-Error-Source"),
				Body:        json.RawMessage(body),
			})
		})
	}
}

type errorSnapshot struct {
	Status      int             `json:"status"`
	ContentType string          `json:"content_type"`
	Source      string          `json:"x_trajecta_error_source"`
	Body        json.RawMessage `json:"body"`
}
