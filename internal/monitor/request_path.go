// Structure-preserving path handling for Monitor write requests.
//
// Several Monitor routes are registered as Go 1.22 ServeMux prefixes
// (/api/channels/, /api/model-aliases/, /api/plugins/, /api/detector-plugins/,
// /api/auth/tokens/) and their handlers re-dispatch from pathClean(r.URL.Path),
// which is already URL-decoded and filepath-cleaned. The operation-audit
// middleware also classifies the decoded path so a request such as
// /api/channels/primary%2Fprobe (encoded slash), /api/channels/primary/x/%2e%2e
// (encoded dot segment) or /api/channels/secondary/models/%2e%2e cannot reach a
// write handler with a different segment structure than the audit classifier
// saw.
//
// Only structural ambiguity is rejected: percent-encoding that decodes to an
// ordinary character (for example team%3Aprod or a%20b) is NOT ambiguous,
// because both the middleware and the handler decode it exactly once and see
// the same segment. Harmless encoded identifiers (custom channel/alias IDs,
// session IDs, model names) and non-audited endpoints (for example
// /api/sessions/{id}/reanalyze and /api/models/{model}/spec-lookup) keep their
// existing behavior. The guard applies only to audited phase-1 write routes,
// where structural changes (encoded slash, dot segments, empty segments,
// trailing slash, control characters/backslash) could bypass or misattribute
// the audit row; those requests get 404 before routing/auth/audit state and do
// not mutate state or write an audit row.
//
// The one structural exception is the {model} segment of
// /api/channels/{id}/models/{model}: model names may legitimately contain "/"
// and are addressed as one escaped segment (for example
// vip%2Fdeepseek-v4-pro); dot/empty components, backslashes and control
// characters remain rejected there.
package monitor

import (
	"net/http"
	"net/url"
	"strings"
)

// isMonitorWriteMethod reports whether method is a state-changing request
// method. GET/HEAD/OPTIONS keep their existing read behavior and are never
// rejected by the write-path guards.
func isMonitorWriteMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

// structuralNonCanonicalWritePath reports whether a write request's escaped or
// decoded path can change segment structure under URL decoding/pathClean, or
// carries ambiguous separators/control characters. Ordinary percent-encoding
// of identifier/static characters is allowed.
func structuralNonCanonicalWritePath(method, escapedPath, decodedPath string) bool {
	if !isMonitorWriteMethod(method) {
		return false
	}
	if escapedPath == "" || decodedPath == "" ||
		!strings.HasPrefix(escapedPath, "/") || !strings.HasPrefix(decodedPath, "/") {
		return true
	}
	// A trailing slash is a different (non-canonical) write path for audited
	// routes; non-audited handlers keep their own trim/normalize semantics.
	if strings.HasSuffix(escapedPath, "/") || strings.HasSuffix(decodedPath, "/") {
		return true
	}
	// pathClean collapses empty segments, "."/".." segments and trailing
	// slashes. If it would change the decoded path, the handler's re-dispatch
	// sees a different segment sequence than the raw requested path.
	if pathClean(decodedPath) != decodedPath {
		return true
	}
	rawSegments := strings.Split(strings.TrimPrefix(escapedPath, "/"), "/")
	decodedSegments := make([]string, 0, len(rawSegments))
	for _, raw := range rawSegments {
		if raw == "" {
			return true
		}
		decoded, err := url.PathUnescape(raw)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." || containsControlOrBackslash(decoded) {
			return true
		}
		decodedSegments = append(decodedSegments, decoded)
	}
	// Defense in depth: the raw-segment decoding must reconstruct the decoded
	// path the handler will use.
	if "/"+strings.Join(decodedSegments, "/") != decodedPath {
		return true
	}
	for i, decoded := range decodedSegments {
		if !strings.Contains(decoded, "/") {
			continue
		}
		if !isChannelModelPathSegment(decodedSegments, i) {
			return true
		}
		// The model name is one raw segment that may carry "/" (and other
		// encoded characters), but no dot/empty components or controls.
		for _, part := range strings.Split(decoded, "/") {
			if part == "" || part == "." || part == ".." || containsControlOrBackslash(part) {
				return true
			}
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

func isChannelModelPathSegment(decodedSegments []string, index int) bool {
	return len(decodedSegments) == 5 &&
		decodedSegments[0] == "api" &&
		decodedSegments[1] == "channels" &&
		decodedSegments[2] != "" &&
		decodedSegments[3] == "models" &&
		index == 4
}

// rejectStructuralNonCanonicalWritePath answers 404 for a structural path
// anomaly inside an audited prefix handler. Those handlers only serve audited
// phase-1 write routes, so the guard is applied directly without reclassifying
// the route; the middleware applies the same predicate only when the request is
// classified as audited.
func rejectStructuralNonCanonicalWritePath(w http.ResponseWriter, r *http.Request) bool {
	if r == nil || r.URL == nil || !structuralNonCanonicalWritePath(r.Method, r.URL.EscapedPath(), r.URL.Path) {
		return false
	}
	http.NotFound(w, r)
	return true
}

// rejectAuditedNonCanonicalWritePath answers 404 when a write request is
// classified as an audited phase-1 operation by either the escaped path or the
// decoded pathClean(r.URL.Path) the handler will dispatch from, and its path
// has a structural encoding anomaly. Non-audited routes are left to their
// existing handlers.
func rejectAuditedNonCanonicalWritePath(w http.ResponseWriter, r *http.Request) bool {
	if r == nil || r.URL == nil || !isMonitorWriteMethod(r.Method) {
		return false
	}
	_, rawAction, _, _, _ := monitorOperationRoute(r.Method, r.URL.EscapedPath())
	_, cleanAction, _, _, _ := monitorOperationRouteDecoded(r.Method, pathClean(r.URL.Path))
	if rawAction == "" && cleanAction == "" {
		return false
	}
	if !structuralNonCanonicalWritePath(r.Method, r.URL.EscapedPath(), r.URL.Path) {
		return false
	}
	http.NotFound(w, r)
	return true
}

// rejectNonCanonicalAuditedWritePaths wraps a handler for the no-recorder case
// in RegisterRoutes, where operationAuditMiddleware is not installed.
func rejectNonCanonicalAuditedWritePaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rejectAuditedNonCanonicalWritePath(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}
