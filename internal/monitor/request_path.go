// Canonical-path handling for Monitor write requests.
//
// Several Monitor routes are registered as Go 1.22 ServeMux prefixes
// (/api/channels/, /api/model-aliases/, /api/plugins/, /api/detector-plugins/,
// /api/auth/tokens/) and their handlers re-dispatch from pathClean(r.URL.Path),
// which is already URL-decoded and filepath-cleaned. The operation-audit
// middleware classifies routes from the escaped path. A request such as
// /api/channels/primary%2Fprobe (encoded slash), or
// /api/channels/primary/x/%2e%2e (encoded dot segment), therefore reached a
// write handler with a different segment structure than the audit classifier
// saw.
//
// Write methods are rejected before routing/auth (404, no state, no audit row)
// when their escaped path can change segment structure: encoded separators in
// control/static/identifier segments, encoded or literal dot segments, trailing
// slashes, empty segments or percent-encoded control segments. The one
// deliberate exception is the {model} segment of /api/channels/{id}/models/{model}:
// model names may legitimately contain "/" (and other URL-escaped characters)
// and are addressed as one escaped segment, e.g. vip%2Fdeepseek-v4-pro; dot
// components, empty components, backslashes and NUL remain rejected there.
package monitor

import (
	"net/http"
	"net/url"
	"strings"
)

// nonCanonicalWritePath reports whether an unsafe request path can change its
// segment structure under URL decoding/pathClean or otherwise route
// ambiguously. GET/HEAD/OPTIONS are not write attempts and keep their existing
// read behavior.
func nonCanonicalWritePath(method, escapedPath string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if escapedPath == "" || !strings.HasPrefix(escapedPath, "/") || strings.HasSuffix(escapedPath, "/") {
		return true
	}
	rawSegments := strings.Split(strings.TrimPrefix(escapedPath, "/"), "/")
	for i, raw := range rawSegments {
		if raw == "" {
			return true
		}
		decoded, err := url.PathUnescape(raw)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." {
			return true
		}
		if isChannelModelPathSegment(rawSegments, i) {
			// The model is a single raw segment, but it may contain an encoded
			// slash (or other legitimate encoded characters). Refuse dot
			// components, empty components and ambiguous separators so a decoded
			// model can never collapse into a different route or path segment.
			for _, part := range strings.Split(decoded, "/") {
				if part == "" || part == "." || part == ".." ||
					containsControlOrBackslash(part) {
					return true
				}
			}
			continue
		}
		// Static route words, ids and sub-resources have canonical literal
		// spellings; percent-encoding there is ambiguity (including a%2Fb,
		// primary%2Fprobe, %2e%2e or a%70i).
		if strings.Contains(raw, "%") || containsControlOrBackslash(decoded) {
			return true
		}
	}
	return false
}

func containsControlOrBackslash(value string) bool {
	for _, r := range value {
		if r == '\\' || r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isChannelModelPathSegment(rawSegments []string, index int) bool {
	return len(rawSegments) == 5 &&
		rawSegments[0] == "api" &&
		rawSegments[1] == "channels" &&
		rawSegments[2] != "" &&
		rawSegments[3] == "models" &&
		index == 4
}

// rejectNonCanonicalWritePath answers 404 for a non-canonical write request.
// It is used at the middleware edge and at prefix handlers that dispatch via
// pathClean(r.URL.Path), so direct handler callers get the same boundary as
// routed requests.
func rejectNonCanonicalWritePath(w http.ResponseWriter, r *http.Request) bool {
	if r == nil || r.URL == nil || !nonCanonicalWritePath(r.Method, r.URL.EscapedPath()) {
		return false
	}
	http.NotFound(w, r)
	return true
}

// rejectNonCanonicalWritePaths wraps a handler for the no-recorder case in
// RegisterRoutes, where operationAuditMiddleware is not installed.
func rejectNonCanonicalWritePaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rejectNonCanonicalWritePath(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}
