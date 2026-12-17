package httpmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/app/query"
	auditpkg "github.com/kingfs/Trajecta/internal/audit"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type fakeTraceReader struct {
	detail      *query.DetailResponse
	raw         *query.RawTrace
	observation *query.ObservationDetailResponse
	xir         *query.TraceXIR
	err         error
	detailCalls int
	rawCalls    int
	obsCalls    int
	xirCalls    int
	lastOpts    query.ObservationOptions
}

func (f *fakeTraceReader) TraceDetail(context.Context, string) (*query.DetailResponse, error) {
	f.detailCalls++
	return f.detail, f.err
}

func (f *fakeTraceReader) TraceRaw(context.Context, string) (*query.RawTrace, error) {
	f.rawCalls++
	return f.raw, f.err
}

func (f *fakeTraceReader) TraceObservation(_ context.Context, _ string, opts query.ObservationOptions) (*query.ObservationDetailResponse, error) {
	f.obsCalls++
	f.lastOpts = opts
	return f.observation, f.err
}

func (f *fakeTraceReader) InspectTraceXIR(context.Context, string) (*query.TraceXIR, error) {
	f.xirCalls++
	return f.xir, f.err
}

func rawTraceFixture(body string) *query.RawTrace {
	return &query.RawTrace{
		ID: "t",
		Prelude: &recordfile.ParsedPrelude{Header: recordfile.RecordHeader{
			Version: "LLM_PROXY_V3",
		}},
		Request:  io.NopCloser(strings.NewReader("request")),
		Response: io.NopCloser(strings.NewReader(body)),
		Events:   []query.RecordEventView{},
	}
}

// TestTraceAPIHandlerClaimsOnlyTheFourStreamingReads pins the route split: the
// detail/raw/observation/xir GETs go to the read model, everything else
// (including a non-GET) reaches the Monitor's fallback unchanged.
func TestTraceAPIHandlerClaimsOnlyTheFourStreamingReads(t *testing.T) {
	reads := &fakeTraceReader{
		detail:      &query.DetailResponse{ID: "t"},
		raw:         rawTraceFixture("response"),
		observation: &query.ObservationDetailResponse{ID: "t"},
		xir:         &query.TraceXIR{ID: "t", Result: &auditpkg.Result{}},
	}
	fallbackCalls := 0
	handler := NewTraceAPIHandler(reads, func(w http.ResponseWriter, _ *http.Request) {
		fallbackCalls++
		WriteJSON(w, http.StatusTeapot, map[string]string{"error": "fallback"})
	})

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/api/traces/t", "detail"},
		{"/api/traces/t/raw", "raw"},
		{"/api/traces/t/observation", "observation"},
		{"/api/traces/t/xir", "xir"},
	} {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 (body=%s)", tc.path, recorder.Code, recorder.Body.String())
		}
		if fallbackCalls != 0 {
			t.Fatalf("GET %s called fallback %d times", tc.path, fallbackCalls)
		}
		if !json.Valid(recorder.Body.Bytes()) {
			t.Fatalf("GET %s is not JSON: %.200s", tc.path, recorder.Body.String())
		}
	}
	if reads.detailCalls != 1 || reads.rawCalls != 1 || reads.obsCalls != 1 || reads.xirCalls != 1 {
		t.Fatalf("read calls = detail %d raw %d obs %d xir %d, want one each",
			reads.detailCalls, reads.rawCalls, reads.obsCalls, reads.xirCalls)
	}

	// Other subpaths and non-GET methods are not this transport's routes.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/traces/t/findings"},
		{http.MethodPost, "/api/traces/t"},
		{http.MethodGet, "/api/traces/t/raw/extra"},
	} {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(tc.method, tc.path, nil))
		if recorder.Code != http.StatusTeapot {
			t.Fatalf("%s %s = %d, want the fallback status 418", tc.method, tc.path, recorder.Code)
		}
	}
	if fallbackCalls != 3 {
		t.Fatalf("fallback calls = %d, want 3", fallbackCalls)
	}
}

// TestTraceAPIHandlerParsesObservationViewQuery pins view=flat|nodes|trees and
// compact=1 reaching the read model with the old semantics.
func TestTraceAPIHandlerParsesObservationViewQuery(t *testing.T) {
	reads := &fakeTraceReader{observation: &query.ObservationDetailResponse{ID: "t"}}
	handler := NewTraceAPIHandler(reads, nil)

	cases := []struct {
		query   string
		nodes   bool
		trees   bool
		compact bool
	}{
		{"", true, true, false},
		{"?view=flat&compact=1", true, false, true},
		{"?view=nodes", true, false, false},
		{"?view=trees&compact=true", false, true, true},
		{"?compact=notabool", true, true, false},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(http.MethodGet, "/api/traces/t/observation"+tc.query, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET observation%s = %d", tc.query, recorder.Code)
		}
		if reads.lastOpts.IncludeNodes != tc.nodes || reads.lastOpts.IncludeTrees != tc.trees || reads.lastOpts.Compact != tc.compact {
			t.Fatalf("query %q options = %+v, want nodes=%v trees=%v compact=%v", tc.query, reads.lastOpts, tc.nodes, tc.trees, tc.compact)
		}
	}
}

// TestTraceAPIHandlerMapsReadErrors pins the historical status/message pairs.
func TestTraceAPIHandlerMapsReadErrors(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		status  int
		message string
		path    string
	}{
		{"trace missing", query.ErrTraceNotFound, http.StatusNotFound, "trace not found", "/api/traces/t"},
		{"cassette missing", query.ErrCassetteNotFound, http.StatusNotFound, "file not found", "/api/traces/t/raw"},
		{"cassette unreadable", query.ErrCassetteUnreadable, http.StatusInternalServerError, "parse error: trace cassette is unreadable", "/api/traces/t"},
		{"observation cassette missing", query.ErrObservationCassetteNotFound, http.StatusNotFound, "trace cassette not found", "/api/traces/t/observation"},
		{"xir unreadable", query.ErrTraceXIRUnreadable, http.StatusInternalServerError, "trace cassette is unreadable", "/api/traces/t/xir"},
		{"xir unsupported", auditpkg.ErrUnsupportedProtocol, http.StatusUnprocessableEntity, auditpkg.ErrUnsupportedProtocol.Error(), "/api/traces/t/xir"},
		{"other", errors.New("boom"), http.StatusInternalServerError, "boom", "/api/traces/t"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reads := &fakeTraceReader{err: tc.err}
			handler := NewTraceAPIHandler(reads, nil)
			recorder := httptest.NewRecorder()
			handler(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d (body=%s)", recorder.Code, tc.status, recorder.Body.String())
			}
			var body map[string]string
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode error body: %v", err)
			}
			if body["error"] != tc.message {
				t.Fatalf("error = %q, want %q", body["error"], tc.message)
			}
			if body["code"] == "" {
				t.Fatalf("error body lacks the stable code: %s", recorder.Body.String())
			}
		})
	}
}

type flushCountingWriter struct {
	header  http.Header
	status  int
	body    strings.Builder
	writes  int
	flushes int
}

func (w *flushCountingWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

func (w *flushCountingWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *flushCountingWriter) Write(p []byte) (int, error) {
	w.writes++
	return w.body.Write(p)
}

func (w *flushCountingWriter) Flush() {
	w.flushes++
}

// TestTraceRawStreamsLargeResponseWithoutOneBuffer proves the raw handler keeps
// the chunked path: a multi-megabyte response is encoded as it is read and the
// writer flushes repeatedly instead of assembling one response buffer.
func TestTraceRawStreamsLargeResponseWithoutOneBuffer(t *testing.T) {
	big := strings.Repeat("C", 1<<20)
	reads := &fakeTraceReader{raw: rawTraceFixture(big)}
	handler := NewTraceAPIHandler(reads, nil)
	writer := &flushCountingWriter{}
	handler(writer, httptest.NewRequest(http.MethodGet, "/api/traces/t/raw", nil))
	if writer.status != http.StatusOK {
		t.Fatalf("status = %d, want 200", writer.status)
	}
	if writer.flushes < 2 {
		t.Fatalf("flushes = %d, want the large response to be streamed in chunks", writer.flushes)
	}
	var body struct {
		ResponseProtocol string `json:"response_protocol"`
	}
	if err := json.Unmarshal([]byte(writer.body.String()), &body); err != nil {
		t.Fatalf("decode raw response: %v", err)
	}
	if body.ResponseProtocol != big {
		t.Fatalf("response_protocol = %d bytes, want %d", len(body.ResponseProtocol), len(big))
	}
}
