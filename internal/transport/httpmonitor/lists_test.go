package httpmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/kingfs/Trajecta/internal/app/query"
)

type fakeListReader struct {
	traceResp   query.TraceListLegacyResponse
	sessionResp query.SessionListLegacyResponse
	channelResp query.ChannelListLegacyResponse
	modelResp   query.ModelListLegacyResponse
	err         error

	traceCalls   int
	sessionCalls int
	channelCalls int
	modelCalls   int

	lastValues   url.Values
	lastPage     int
	lastPageSize int
	lastWindow   string
	lastInclude  bool
	lastQ        string
}

func (f *fakeListReader) TraceList(_ context.Context, values url.Values, page, pageSize int) (query.TraceListLegacyResponse, error) {
	f.traceCalls++
	f.lastValues, f.lastPage, f.lastPageSize = values, page, pageSize
	return f.traceResp, f.err
}

func (f *fakeListReader) SessionList(_ context.Context, values url.Values, page, pageSize int) (query.SessionListLegacyResponse, error) {
	f.sessionCalls++
	f.lastValues, f.lastPage, f.lastPageSize = values, page, pageSize
	return f.sessionResp, f.err
}

func (f *fakeListReader) ChannelList(_ context.Context, window string, includeUsage bool) (query.ChannelListLegacyResponse, error) {
	f.channelCalls++
	f.lastWindow = window
	f.lastInclude = includeUsage
	return f.channelResp, f.err
}

func (f *fakeListReader) ModelList(_ context.Context, window, q string) (query.ModelListLegacyResponse, error) {
	f.modelCalls++
	f.lastWindow, f.lastQ = window, q
	return f.modelResp, f.err
}

func TestListHandlersClaimGETAndLeaveOtherMethodsToLegacy(t *testing.T) {
	type routeCase struct {
		name   string
		build  func(ListReader, http.HandlerFunc) http.HandlerFunc
		path   string
		window string
		q      string
	}
	cases := []routeCase{
		{name: "traces", build: NewTraceListHandler, path: "/api/traces?window=all&page=2&page_size=999&model=gpt"},
		{name: "sessions", build: NewSessionListHandler, path: "/api/sessions?window=all&page=1&page_size=10"},
		{name: "channels", build: NewChannelListHandler, path: "/api/channels?window=7d", window: "7d"},
		{name: "models", build: NewModelListHandler, path: "/api/models?window=30d&q=gpt", window: "30d", q: "gpt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reads := &fakeListReader{}
			legacyCalls := 0
			handler := tc.build(reads, func(w http.ResponseWriter, _ *http.Request) {
				legacyCalls++
				WriteJSON(w, http.StatusTeapot, map[string]string{"error": "legacy"})
			})

			recorder := httptest.NewRecorder()
			handler(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200 (body=%s)", tc.path, recorder.Code, recorder.Body.String())
			}
			if legacyCalls != 0 {
				t.Fatalf("GET %s called legacy %d times", tc.path, legacyCalls)
			}
			if !json.Valid(recorder.Body.Bytes()) {
				t.Fatalf("GET %s is not JSON: %.200s", tc.path, recorder.Body.String())
			}
			switch tc.name {
			case "traces":
				if reads.traceCalls != 1 || reads.lastPage != 2 || reads.lastPageSize != 200 {
					t.Fatalf("TraceList call = %d, page=%d size=%d, want 1/2/200", reads.traceCalls, reads.lastPage, reads.lastPageSize)
				}
				if reads.lastValues.Get("model") != "gpt" {
					t.Fatalf("TraceList filter model = %q, want gpt", reads.lastValues.Get("model"))
				}
			case "sessions":
				if reads.sessionCalls != 1 || reads.lastPage != 1 || reads.lastPageSize != 10 {
					t.Fatalf("SessionList call = %d, page=%d size=%d, want 1/1/10", reads.sessionCalls, reads.lastPage, reads.lastPageSize)
				}
			case "channels":
				if reads.channelCalls != 1 || reads.lastWindow != tc.window {
					t.Fatalf("ChannelList call = %d, window=%q, want 1/%q", reads.channelCalls, reads.lastWindow, tc.window)
				}
				if !reads.lastInclude {
					t.Fatal("ChannelList default includeUsage = false, want true")
				}
			case "models":
				if reads.modelCalls != 1 || reads.lastWindow != tc.window || reads.lastQ != tc.q {
					t.Fatalf("ModelList call = %d, window=%q q=%q, want 1/%q/%q", reads.modelCalls, reads.lastWindow, reads.lastQ, tc.window, tc.q)
				}
			}

			// The retired ?legacy=1 read fallback is no longer special: it must
			// reach the read port like any other GET list request.
			before := reads.traceCalls + reads.sessionCalls + reads.channelCalls + reads.modelCalls
			recorder = httptest.NewRecorder()
			handler(recorder, httptest.NewRequest(http.MethodGet, tc.path+"&legacy=1", nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("GET %s&legacy=1 = %d, want 200 from the read port (body=%s)", tc.path, recorder.Code, recorder.Body.String())
			}
			after := reads.traceCalls + reads.sessionCalls + reads.channelCalls + reads.modelCalls
			if after == before {
				t.Fatalf("GET %s&legacy=1 bypassed the read port (%d -> %d)", tc.path, before, after)
			}

			// Non-GET methods stay on the legacy handler (the channel POST is a
			// write that the list transport must not claim).
			recorder = httptest.NewRecorder()
			handler(recorder, httptest.NewRequest(http.MethodPost, tc.path, nil))
			if recorder.Code != http.StatusTeapot {
				t.Fatalf("POST %s = %d, want legacy status 418", tc.path, recorder.Code)
			}
			afterPost := reads.traceCalls + reads.sessionCalls + reads.channelCalls + reads.modelCalls
			if afterPost != after {
				t.Fatalf("POST called the read port (%d -> %d)", after, afterPost)
			}
		})
	}
}

func TestChannelListHandlerParsesIncludeUsage(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "default", path: "/api/channels?window=7d", want: true},
		{name: "one", path: "/api/channels?window=7d&include_usage=1", want: true},
		{name: "zero", path: "/api/channels?window=7d&include_usage=0", want: false},
		{name: "false", path: "/api/channels?window=7d&include_usage=false", want: false},
		{name: "off", path: "/api/channels?window=7d&include_usage=off", want: false},
		{name: "unrecognised keeps default", path: "/api/channels?window=7d&include_usage=maybe", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reads := &fakeListReader{}
			handler := NewChannelListHandler(reads, func(w http.ResponseWriter, _ *http.Request) {
				t.Fatal("legacy handler called")
			})
			recorder := httptest.NewRecorder()
			handler(recorder, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, body=%s", tc.path, recorder.Code, recorder.Body.String())
			}
			if reads.channelCalls != 1 || reads.lastInclude != tc.want {
				t.Fatalf("ChannelList calls=%d includeUsage=%v, want 1/%v", reads.channelCalls, reads.lastInclude, tc.want)
			}
		})
	}
}

func TestListHandlersWithoutReadPortFallBack(t *testing.T) {
	legacyCalls := 0
	legacy := func(w http.ResponseWriter, _ *http.Request) {
		legacyCalls++
		WriteJSON(w, http.StatusTeapot, map[string]string{"error": "legacy"})
	}
	for _, handler := range []http.HandlerFunc{
		NewTraceListHandler(nil, legacy),
		NewSessionListHandler(nil, legacy),
		NewChannelListHandler(nil, legacy),
		NewModelListHandler(nil, legacy),
	} {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(http.MethodGet, "/api/traces", nil))
		if recorder.Code != http.StatusTeapot {
			t.Fatalf("nil reader GET = %d, want legacy status 418", recorder.Code)
		}
	}
	if legacyCalls != 4 {
		t.Fatalf("legacy calls = %d, want 4", legacyCalls)
	}
}

func TestListHandlerErrorMapping(t *testing.T) {
	legacy := func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("legacy handler called for a read-port error")
	}
	cases := []struct {
		name       string
		build      func(ListReader, http.HandlerFunc) http.HandlerFunc
		err        error
		wantStatus int
		wantError  string
	}{
		{name: "traces invalid cursor", build: NewTraceListHandler, err: query.ErrInvalidCursor, wantStatus: http.StatusBadRequest, wantError: "invalid cursor"},
		{name: "traces cursor conflict", build: NewTraceListHandler, err: query.ErrCursorOffsetConflict, wantStatus: http.StatusBadRequest, wantError: query.ErrCursorOffsetConflict.Error()},
		{name: "traces store missing", build: NewTraceListHandler, err: query.ErrStoreNotConfigured, wantStatus: http.StatusInternalServerError, wantError: "store not configured"},
		{name: "traces query error", build: NewTraceListHandler, err: errors.New("boom"), wantStatus: http.StatusInternalServerError, wantError: "boom"},
		{name: "sessions store missing", build: NewSessionListHandler, err: query.ErrStoreNotConfigured, wantStatus: http.StatusInternalServerError, wantError: "store not configured"},
		{name: "sessions query error", build: NewSessionListHandler, err: errors.New("boom"), wantStatus: http.StatusInternalServerError, wantError: "boom"},
		{name: "channels query error", build: NewChannelListHandler, err: errors.New("boom"), wantStatus: http.StatusInternalServerError, wantError: "boom"},
		{name: "models query error", build: NewModelListHandler, err: errors.New("boom"), wantStatus: http.StatusInternalServerError, wantError: "boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := tc.build(&fakeListReader{err: tc.err}, legacy)
			recorder := httptest.NewRecorder()
			handler(recorder, httptest.NewRequest(http.MethodGet, "/api/anything", nil))
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			var payload struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode error body: %v", err)
			}
			if payload.Error != tc.wantError {
				t.Fatalf("error = %q, want %q", payload.Error, tc.wantError)
			}
		})
	}
}
