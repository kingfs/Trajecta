package router

import (
	"context"
	"net/http"
	"sync"

	"github.com/kingfs/Trajecta/pkg/xir"
)

// requestParseCacheKey is the request-context key for the per-request envelope
// cache. Only the proxy (through WithRequestParseCache) attaches one, so direct
// router callers keep the stateless API and its existing semantics.
type requestParseCacheKey struct{}

// RequestParseCache reuses one XIR envelope parse for every probe, token-policy
// check and route plan in a single request chain. The proxy attaches it after
// the request body is normalized (stream_options injection) and once more
// whenever it replaces the body (alias rewrite), so a cached envelope always
// describes the exact body version it was parsed from.
//
// The cache stores the body slice it parsed and compares the slice identity on
// every lookup; a replaced body (a new allocation) misses and re-parses even if
// a caller forgot to invalidate explicitly. In-place mutation is not a pattern
// the forwarding path uses - every rewrite returns new bytes - and
// InvalidateRequestParseCache covers callers that intentionally reuse a buffer.
type RequestParseCache struct {
	mu    sync.Mutex
	body  []byte
	env   xir.Envelope
	err   error
	valid bool
}

// WithRequestParseCache attaches (or returns the existing) per-request envelope
// cache. It never parses eagerly; the first lookup does, and every later lookup
// for the same body version reuses that result.
func WithRequestParseCache(r *http.Request) *http.Request {
	if r == nil {
		return nil
	}
	if _, ok := r.Context().Value(requestParseCacheKey{}).(*RequestParseCache); ok {
		return r
	}
	cache := &RequestParseCache{}
	return r.WithContext(context.WithValue(r.Context(), requestParseCacheKey{}, cache))
}

// InvalidateRequestParseCache drops the cached envelope so the next lookup
// parses the current body again. Call it after rewriting the request body in
// place or when reusing one request object with a new body version.
func InvalidateRequestParseCache(r *http.Request) {
	if r == nil {
		return
	}
	if cache, ok := r.Context().Value(requestParseCacheKey{}).(*RequestParseCache); ok && cache != nil {
		cache.invalidate()
	}
}

func (c *RequestParseCache) invalidate() {
	c.mu.Lock()
	c.body = nil
	c.env = xir.Envelope{}
	c.err = nil
	c.valid = false
	c.mu.Unlock()
}

func sameBodyVersion(cached, current []byte) bool {
	if len(cached) != len(current) {
		return false
	}
	if len(cached) == 0 {
		return true
	}
	return &cached[0] == &current[0]
}

func (c *RequestParseCache) envelope(body []byte) (xir.Envelope, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.valid && sameBodyVersion(c.body, body) {
		return c.env, c.err
	}
	env, err := xir.ParseEnvelope(body)
	c.body = body
	c.env = env
	c.err = err
	c.valid = true
	return env, err
}

func requestParseCacheFrom(r *http.Request) *RequestParseCache {
	if r == nil {
		return nil
	}
	cache, _ := r.Context().Value(requestParseCacheKey{}).(*RequestParseCache)
	return cache
}

// requestEnvelope returns the envelope for body, reusing the request-scoped
// parse when one is attached.
func requestEnvelope(r *http.Request, body []byte) (xir.Envelope, error) {
	if cache := requestParseCacheFrom(r); cache != nil {
		return cache.envelope(body)
	}
	return xir.ParseEnvelope(body)
}

// requestFeaturesFor is extractRequestFeatures plus request-scoped envelope
// reuse. Path-dependent fields are still derived per call, so a probe against
// the same body on /v1/responses and on the synthesized /v1/chat/completions
// backend request shares the wire parse without sharing the wrong path flags.
func requestFeaturesFor(r *http.Request, rawPath string, body []byte) RequestFeatures {
	env, envErr := requestEnvelope(r, body)
	return featuresFromEnvelope(rawPath, body, env, envErr)
}
