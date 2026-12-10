package upstream

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"

	"github.com/kingfs/Trajecta/pkg/session"
)

// OpenCode's gateway (Zen's pay-as-you-go surface and Go's subscription
// surface) is not a plain OpenAI-compatible API: since September 2026 it
// refuses a chat, Responses or Messages request that does not name a
// conversation in x-opencode-session with 400 MissingSessionID, and it routes
// and prompt-caches by that id. It also expects the client identity OpenCode
// itself sends (User-Agent, x-opencode-client). The catalog preset carries the
// static headers; this file derives the per-request session headers.
const (
	// OpenCodeSessionHeader is the header OpenCode's gateway requires on every
	// chat, Responses and Messages request.
	OpenCodeSessionHeader = "x-opencode-session"

	// OpenCodeVersion is the OpenCode release whose client identity the gateway
	// is told. OpenCode's gateway refuses old client shapes, so this tracks a
	// current release rather than a historical one.
	OpenCodeVersion = "2.4.4"

	openCodeUserAgent = "opencode/latest/" + OpenCodeVersion + "/cli"

	// openCodeSessionPrefix is the id shape OpenCode lays a session out as.
	openCodeSessionPrefix = "ses_"
)

// IsOpenCodeGateway reports whether rawURL points at one of OpenCode's gateway
// hosts (opencode.ai or a name under it). Zen and Go serve different paths on
// the same host, so host detection is what decides whether the client identity
// headers apply; a channel that overrides only some protocol endpoints still
// matches through the base URL or any endpoint.
func IsOpenCodeGateway(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	return host == "opencode.ai" || strings.HasSuffix(host, ".opencode.ai")
}

// OpenCodeSessionID derives the session id OpenCode's gateway routes and caches
// by. A client that already names a conversation keeps its own id, so OpenCode
// itself and any harness that forwards OpenCode's header stay on the same
// session. Otherwise the session signal pkg/session resolves (product session
// headers, then body fields such as prompt_cache_key) is hashed, and a request
// that names no conversation at all falls back to a hash of its body so
// identical stateless requests share a session and different ones do not.
func OpenCodeSessionID(header http.Header, body []byte) string {
	if header != nil {
		if value := strings.TrimSpace(header.Get(OpenCodeSessionHeader)); value != "" {
			return value
		}
		// OpenCode's own client names the session in both spellings; a harness
		// that forwards only the id still keeps the conversation.
		if value := strings.TrimSpace(header.Get("x-opencode-session-id")); value != "" {
			return value
		}
	}
	if ref := session.Resolve(header, body); ref.Valid() {
		return openCodeSessionPrefix + openCodeHash(ref.Key)
	}
	return openCodeSessionPrefix + openCodeHash(string(body))
}

func openCodeHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:12])
}

// ApplyOpenCodeHeaders sets OpenCode's client identity headers on a request to
// its gateway. It is a no-op for any other upstream. The session headers are
// the ones the gateway routes and caches by; a client that already sent
// x-opencode-session keeps its value, and the other spellings are filled in so
// a harness reading any of them agrees.
func ApplyOpenCodeHeaders(header http.Header, gatewayURL string, body []byte) {
	if header == nil || !IsOpenCodeGateway(gatewayURL) {
		return
	}
	if header.Get("User-Agent") == "" {
		header.Set("User-Agent", openCodeUserAgent)
	}
	header.Set("x-opencode-client", "cli")
	if header.Get("Accept") == "" {
		header.Set("Accept", "*/*")
	}
	sessionID := OpenCodeSessionID(header, body)
	header.Set(OpenCodeSessionHeader, sessionID)
	header.Set("x-opencode-session-id", sessionID)
	header.Set("x-session-id", sessionID)
	header.Set("x-session-affinity", sessionID)
}
