package proxy

import (
	"net/http"
	"strings"

	"github.com/kingfs/Trajecta/internal/platform/apierr"
	"github.com/kingfs/Trajecta/pkg/llm"
)

// proxyErrorEnvelope renders the error body for errors the proxy itself
// produced (routing failures, upstream transport failures, overload). Clients
// and the official SDKs parse `{"error":{...}}`, so a plain-text body makes the
// real cause unreadable on the caller side. The shape follows the protocol
// family of the incoming endpoint.
func proxyErrorEnvelope(r *http.Request, statusCode int, code, message string) []byte {
	message = strings.TrimSpace(message)
	if message == "" {
		message = http.StatusText(statusCode)
	}
	if code == "" {
		code = "proxy_error"
	}
	path := ""
	if r != nil && r.URL != nil {
		path = r.URL.Path
	}
	// The envelope shape follows the same endpoint classification the router,
	// recorder and observer use. Ollama's compatibility surface is the one
	// exception: its clients unmarshal `error` as a string.
	family := apierr.OpenAI
	if path != "" {
		if llm.NormalizeEndpoint(path) == "/api/show" {
			family = apierr.Ollama
		} else {
			switch llm.ClassifyPath(path, "").Provider {
			case llm.ProviderAnthropic:
				family = apierr.Anthropic
			case llm.ProviderGoogleGenAI, llm.ProviderVertexNative:
				family = apierr.Gemini
			}
		}
	}
	return apierr.Render(family, &apierr.Error{
		Code:    apierr.Code(code),
		Status:  statusCode,
		Message: message,
	})
}

func writeProxyError(w http.ResponseWriter, r *http.Request, statusCode int, code, message string) {
	body := proxyErrorEnvelope(r, statusCode, code, message)
	// Rate-limit answers carry Retry-After. Token RPM sets its exact window
	// value before calling this; the concurrency limiter has no schedule, so it
	// gets the conventional one-second hint instead of an empty header.
	if statusCode == http.StatusTooManyRequests && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", "1")
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Trajecta-Error-Source", "proxy")
	w.WriteHeader(statusCode)
	_, _ = w.Write(body)
}

// proxyErrorContentType reports the content type of proxyErrorEnvelope so
// synthetic recordings match what the client received.
func proxyErrorContentType() string { return "application/json" }
