package apierr

import (
	"encoding/json"
	"net/http"
)

// Family selects the wire envelope. The code and status are shared; only the
// JSON shell differs.
type Family string

const (
	OpenAI    Family = "openai"
	Anthropic Family = "anthropic"
	Gemini    Family = "gemini"
	Ollama    Family = "ollama"
)

// Render returns the protocol-shaped body for one error, including the trailing
// newline the proxy has always written.
func Render(family Family, err *Error) []byte {
	if err == nil {
		err = New(CodeInternal)
	}
	message := err.Message
	if message == "" {
		message = http.StatusText(err.Status)
	}
	var payload any
	switch family {
	case Anthropic:
		payload = map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    anthropicType(err.Status),
				"message": message,
			},
		}
	case Gemini:
		payload = map[string]any{
			"error": map[string]any{
				"code":    err.Status,
				"message": message,
				"status":  googleStatus(err.Status),
			},
		}
	case Ollama:
		payload = map[string]any{"error": message}
	default:
		payload = map[string]any{
			"error": map[string]any{
				"message": message,
				"type":    openAIType(err.Status),
				"code":    string(err.Code),
				"param":   nil,
			},
		}
	}
	body, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return []byte(message)
	}
	return append(body, '\n')
}

// Write renders the error and sets the status/headers both listeners use.
func Write(w http.ResponseWriter, family Family, err *Error) {
	if err == nil {
		err = New(CodeInternal)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Trajecta-Error-Source", "proxy")
	w.WriteHeader(err.Status)
	_, _ = w.Write(Render(family, err))
}

func openAIType(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= 500:
		return "api_error"
	case status >= 400:
		return "invalid_request_error"
	default:
		return "api_error"
	}
}

func anthropicType(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusServiceUnavailable, 529:
		return "overloaded_error"
	}
	if status >= 500 {
		return "api_error"
	}
	if status >= 400 {
		return "invalid_request_error"
	}
	return "api_error"
}

func googleStatus(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return "DEADLINE_EXCEEDED"
	case http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	case http.StatusInternalServerError:
		return "INTERNAL"
	}
	if status >= 500 {
		return "INTERNAL"
	}
	if status >= 400 {
		return "INVALID_ARGUMENT"
	}
	return "INTERNAL"
}
