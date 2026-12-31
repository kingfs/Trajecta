package router

import (
	"net/http/httptest"
	"testing"
)

const cacheGateChatBody = `{"model":"gpt-5.1","stream":true,"stream_options":{"include_usage":true},` +
	`"max_completion_tokens":2048,"response_format":{"type":"json_object"},` +
	`"tools":[{"type":"function","function":{"name":"read_file","parameters":{"type":"object"}}}],` +
	`"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":"world"}]}`

func TestRequestParseCacheReusesOneEnvelopeParse(t *testing.T) {
	body := []byte(cacheGateChatBody)
	req := WithRequestParseCache(httptest.NewRequest("POST", "http://proxy.local/v1/chat/completions", nil))
	// Warm the cache once.
	if got := requestFeaturesFor(req, "/v1/chat/completions", body); got.ModelName != "gpt-5.1" || !got.Stream || !got.HasTools {
		t.Fatalf("cached features = %+v", got)
	}
	// A cache hit derives path features from the stored envelope without
	// re-parsing the wire tree. Uncached extraction allocates ~190 objects for
	// this body, so a small ceiling proves the parse was reused.
	cached := testing.AllocsPerRun(100, func() {
		_ = requestFeaturesFor(req, "/v1/chat/completions", body)
	})
	uncached := testing.AllocsPerRun(50, func() {
		_ = extractRequestFeatures("/v1/chat/completions", body)
	})
	if cached > 20 {
		t.Fatalf("cached feature lookup allocs/op = %.0f, want <= 20; uncached = %.0f", cached, uncached)
	}
	if cached >= uncached/2 {
		t.Fatalf("cached feature lookup allocs/op = %.0f, uncached = %.0f; cache is not saving the parse", cached, uncached)
	}
}

func TestRequestParseCacheInvalidatesOnBodyAndPathChanges(t *testing.T) {
	req := WithRequestParseCache(httptest.NewRequest("POST", "http://proxy.local/v1/responses", nil))
	body1 := []byte(`{"model":"first","stream":false}`)
	if got := requestFeaturesFor(req, "/v1/responses", body1); got.ModelName != "first" {
		t.Fatalf("first model = %q", got.ModelName)
	}

	// A rewritten body is a new allocation; the cache must not serve the old
	// envelope even when the request object is reused.
	body2 := []byte(`{"model":"second","stream":true}`)
	if got := requestFeaturesFor(req, "/v1/responses", body2); got.ModelName != "second" || !got.Stream {
		t.Fatalf("second features = %+v", got)
	}

	// The same body on another path keeps the reused envelope but recomputes
	// path-dependent fields (Gemini path model and streaming signal).
	geminiPath := "/v1beta/models/path-model:streamGenerateContent"
	if got := requestFeaturesFor(req, geminiPath, body2); got.ModelName != "path-model" || !got.Stream {
		t.Fatalf("gemini path features = %+v", got)
	}

	// An in-place body rewrite is not a pattern production uses, but explicit
	// invalidation makes it safe: the next lookup re-parses the same buffer.
	buf := []byte(`{"model":"alpha"}`)
	req2 := WithRequestParseCache(httptest.NewRequest("POST", "http://proxy.local/v1/responses", nil))
	if got := requestFeaturesFor(req2, "/v1/responses", buf); got.ModelName != "alpha" {
		t.Fatalf("in-place initial model = %q", got.ModelName)
	}
	copy(buf, []byte(`{"model":"omega"}`))
	InvalidateRequestParseCache(req2)
	if got := requestFeaturesFor(req2, "/v1/responses", buf); got.ModelName != "omega" {
		t.Fatalf("in-place invalidated model = %q", got.ModelName)
	}
}

func TestRequestParseCacheKeepsModelKeyAmbiguity(t *testing.T) {
	req := WithRequestParseCache(httptest.NewRequest("POST", "http://proxy.local/v1/chat/completions", nil))
	body := []byte(`{"model":"evil-model","MODEL":"allowed-model","messages":[]}`)

	cached := ResolveRequestModelForRequest(req, "/v1/chat/completions", body)
	want := ResolveRequestModel("/v1/chat/completions", body)
	if cached != want {
		t.Fatalf("cached resolution = %+v, want %+v", cached, want)
	}
	if !cached.ModelKeysAmbiguous || cached.Model != "evil-model" {
		t.Fatalf("ambiguity lost: %+v", cached)
	}

	// A later request with a different body version resolves independently.
	other := ResolveRequestModelForRequest(req, "/v1/chat/completions", []byte(`{"model":"only"}`))
	if other.Model != "only" || other.ModelKeysAmbiguous {
		t.Fatalf("second body resolution = %+v", other)
	}
}

func TestRequestParseCacheWithoutAttachmentIsStateless(t *testing.T) {
	req := httptest.NewRequest("POST", "http://proxy.local/v1/chat/completions", nil)
	body := []byte(`{"model":"gpt-5"}`)
	if got := requestFeaturesFor(req, "/v1/chat/completions", body); got.ModelName != "gpt-5" {
		t.Fatalf("stateless features = %+v", got)
	}
	// WithRequestParseCache is idempotent per request.
	attached := WithRequestParseCache(req)
	if again := WithRequestParseCache(attached); again != attached {
		t.Fatal("WithRequestParseCache replaced an already attached cache")
	}
	if requestParseCacheFrom(attached) == nil {
		t.Fatal("attached request has no parse cache")
	}
}
