package httpmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/app/dto"
)

type fakeProvider struct {
	detail dto.TraceDetail
	legacy map[string]any
	err    error
	seen   string
}

func (p *fakeProvider) TraceDetail(_ context.Context, id string) (map[string]any, dto.TraceDetail, error) {
	p.seen = id
	return p.legacy, p.detail, p.err
}

func TestTraceDetailHandler(t *testing.T) {
	provider := &fakeProvider{
		detail: dto.TraceDetail{Header: dto.TraceHeader{ID: "t1", Model: "gpt-4o"}},
		legacy: map[string]any{"id": "t1", "ai_content": "hello"},
	}
	mux := http.NewServeMux()
	mux.Handle("GET /api/traces/{id}", NewTraceDetailHandler(provider, nil))

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/t1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		ID     string          `json:"id"`
		AICont string          `json:"ai_content"`
		V2     dto.TraceDetail `json:"v2"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ID != "t1" || body.AICont != "hello" || body.V2.Header.ID != "t1" || provider.seen != "t1" {
		t.Fatalf("body = %+v, provider saw %q", body, provider.seen)
	}
}

func TestTraceDetailHandlerLegacyFlag(t *testing.T) {
	provider := &fakeProvider{err: errors.New("must not be called")}
	legacyCalled := false
	mux := http.NewServeMux()
	mux.Handle("GET /api/traces/{id}", NewTraceDetailHandler(provider, func(w http.ResponseWriter, r *http.Request) {
		legacyCalled = true
		_, _ = w.Write([]byte(`{"legacy":true}`))
	}))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/t1?legacy=1", nil))
	if !legacyCalled || recorder.Code != http.StatusOK {
		t.Fatalf("legacy handler not used: called=%v status=%d", legacyCalled, recorder.Code)
	}
}

func TestTraceDetailHandlerNotFound(t *testing.T) {
	provider := &fakeProvider{err: fs.ErrNotExist}
	mux := http.NewServeMux()
	mux.Handle("GET /api/traces/{id}", NewTraceDetailHandler(provider, nil))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/missing", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}

func TestExactRouteWinsOverLegacyPrefix(t *testing.T) {
	provider := &fakeProvider{detail: dto.TraceDetail{Header: dto.TraceHeader{ID: "t1"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/traces/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	mux.Handle("GET /api/traces/{id}", NewTraceDetailHandler(provider, nil))

	exact := httptest.NewRecorder()
	mux.ServeHTTP(exact, httptest.NewRequest(http.MethodGet, "/api/traces/t1", nil))
	if exact.Code != http.StatusOK {
		t.Fatalf("exact route status = %d, want the new handler", exact.Code)
	}
	sub := httptest.NewRecorder()
	mux.ServeHTTP(sub, httptest.NewRequest(http.MethodGet, "/api/traces/t1/raw", nil))
	if sub.Code != http.StatusTeapot {
		t.Fatalf("subresource status = %d, want the legacy prefix handler", sub.Code)
	}
}
