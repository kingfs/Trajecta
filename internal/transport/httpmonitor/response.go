package httpmonitor

import (
	"encoding/json"
	"net/http"

	"github.com/kingfs/Trajecta/internal/platform/apierr"
)

// WriteJSON is the Monitor's ordinary JSON response writer. The streaming trace
// views use streamJSONWriter instead; error envelopes and small payloads keep
// this exact shape (including the trailing newline and the derived code field).
func WriteJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status >= 400 {
		payload = withErrorCode(status, payload)
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func withErrorCode(status int, payload interface{}) interface{} {
	code := errorCodeForStatus(status)
	switch typed := payload.(type) {
	case map[string]string:
		out := make(map[string]any, len(typed)+1)
		for key, value := range typed {
			out[key] = value
		}
		if _, ok := out["code"]; !ok {
			out["code"] = code
		}
		return out
	case map[string]any:
		if _, ok := typed["code"]; ok {
			return typed
		}
		out := make(map[string]any, len(typed)+1)
		for key, value := range typed {
			out[key] = value
		}
		out["code"] = code
		return out
	default:
		return payload
	}
}

func errorCodeForStatus(status int) apierr.Code {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return apierr.CodeInvalidRequest
	case http.StatusUnauthorized:
		return apierr.CodeMonitorUnauthorized
	case http.StatusForbidden:
		return apierr.CodeForbidden
	case http.StatusNotFound:
		return apierr.CodeNotFound
	case http.StatusMethodNotAllowed:
		return apierr.CodeMethodNotAllowed
	case http.StatusConflict:
		return apierr.CodeConflict
	case http.StatusRequestEntityTooLarge:
		return apierr.CodeRequestTooLarge
	case http.StatusTooManyRequests:
		return apierr.CodeRateLimited
	case http.StatusBadGateway:
		return apierr.CodeBadGateway
	case http.StatusServiceUnavailable:
		return apierr.CodeUnavailable
	case http.StatusGatewayTimeout:
		return apierr.CodeGatewayTimeout
	default:
		return apierr.CodeInternal
	}
}
