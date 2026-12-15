package httpx

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestDecodeJSONDecodesAValidBody(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(`{"name":"alpha","enabled":true}`))
	var payload struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}
	if err := DecodeJSON(nil, request, &payload, DefaultMaxBodyBytes); err != nil {
		t.Fatalf("DecodeJSON() error = %v", err)
	}
	if payload.Name != "alpha" || !payload.Enabled {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestDecodeJSONRejectsAnOversizedBodyWith413(t *testing.T) {
	body := strings.NewReader(`{"payload":"` + strings.Repeat("a", 4096) + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/x", body)
	var payload map[string]any
	err := DecodeJSON(nil, request, &payload, 64)
	if err == nil {
		t.Fatal("DecodeJSON() accepted a body over the limit")
	}
	if status := StatusForError(err); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("StatusForError() = %d, want 413", status)
	}
	var tooLarge *http.MaxBytesError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("error %T does not wrap http.MaxBytesError", err)
	}
}

func TestDecodeJSONReportsMalformedBodiesAs400(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(`{not json`))
	var payload map[string]any
	err := DecodeJSON(nil, request, &payload, DefaultMaxBodyBytes)
	if err == nil {
		t.Fatal("DecodeJSON() accepted malformed JSON")
	}
	if status := StatusForError(err); status != http.StatusBadRequest {
		t.Fatalf("StatusForError() = %d, want 400", status)
	}
}

func TestDecodeJSONRejectsAnEmptyBody(t *testing.T) {
	requestWithoutBody := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(`{"name":"alpha"}`))
	requestWithoutBody.Body = nil
	cases := []struct {
		name    string
		request *http.Request
	}{
		{name: "http.NoBody", request: httptest.NewRequest(http.MethodPost, "/api/x", http.NoBody)},
		{name: "nil request", request: nil},
		{name: "nil body", request: requestWithoutBody},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var payload map[string]any
			if err := DecodeJSON(nil, testCase.request, &payload, DefaultMaxBodyBytes); err == nil {
				t.Fatal("DecodeJSON() accepted an empty body")
			}
		})
	}
}

func TestDecodeJSONDoesNotReadBeyondTheLimit(t *testing.T) {
	const limit = 32
	request := httptest.NewRequest(http.MethodPost, "/api/x",
		io.MultiReader(strings.NewReader(`{"payload":"`), io.LimitReader(zeroReader{}, 1<<20)))
	var payload map[string]any
	err := DecodeJSON(nil, request, &payload, limit)
	if err == nil {
		t.Fatal("DecodeJSON() accepted a stream larger than the limit")
	}
	// httptest.NewRequest wraps a reader in io.NopCloser without a ContentLength,
	// so the only bound is MaxBytesReader. Reaching 413 proves it stopped early;
	// TestDecodeJSONBoundsAllocationForAHundredMegabyteBody is the allocation gate.
	if status := StatusForError(err); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("StatusForError() = %d, want 413", status)
	}
}

func TestDecodeJSONBoundsAllocationForAHundredMegabyteBody(t *testing.T) {
	const bodySize = 100 << 20
	request := httptest.NewRequest(http.MethodPost, "/api/x",
		io.MultiReader(strings.NewReader(`{"payload":"`), io.LimitReader(zeroReader{}, bodySize)))

	var payload map[string]any
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	err := DecodeJSON(nil, request, &payload, DefaultMaxBodyBytes)
	runtime.ReadMemStats(&after)

	if err == nil {
		t.Fatal("DecodeJSON() accepted a 100 MiB body")
	}
	if status := StatusForError(err); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("StatusForError() = %d, want 413", status)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 50<<20 {
		t.Fatalf("DecodeJSON() allocated %.1f MiB for a 100 MiB body, want under 50 MiB",
			float64(allocated)/(1<<20))
	}
}

func TestNewDecoderSupportsDisallowUnknownFields(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/x",
		strings.NewReader(`{"name":"alpha","unexpected":true}`))
	var payload struct {
		Name string `json:"name"`
	}
	decoder := NewDecoder(nil, request, DefaultMaxBodyBytes)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&payload)
	if err == nil {
		t.Fatal("NewDecoder() accepted an unknown field with DisallowUnknownFields")
	}
	if !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("NewDecoder() error = %v, want an unknown-field error", err)
	}
	if status := StatusForError(err); status != http.StatusBadRequest {
		t.Fatalf("StatusForError() = %d, want 400", status)
	}
}

func TestNewDecoderRejectsAnOversizedBodyWith413(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/x",
		strings.NewReader(`{"payload":"`+strings.Repeat("a", 4096)+`"}`))
	var payload map[string]any
	err := NewDecoder(nil, request, 64).Decode(&payload)
	if err == nil {
		t.Fatal("NewDecoder() accepted a body over the limit")
	}
	if status := StatusForError(err); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("StatusForError() = %d, want 413", status)
	}
}

func TestNewDecoderHandlesAMissingRequestOrBody(t *testing.T) {
	requestWithoutBody := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(`{"name":"alpha"}`))
	requestWithoutBody.Body = nil
	cases := []struct {
		name    string
		request *http.Request
	}{
		{name: "nil request", request: nil},
		{name: "nil body", request: requestWithoutBody},
		{name: "http.NoBody", request: httptest.NewRequest(http.MethodPost, "/api/x", http.NoBody)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var payload map[string]any
			if err := NewDecoder(nil, testCase.request, DefaultMaxBodyBytes).Decode(&payload); err == nil {
				t.Fatal("NewDecoder() accepted an empty body")
			}
		})
	}
}

func TestDecodeJSONFollowsStreamingSemanticsForTrailingBytes(t *testing.T) {
	// DecodeJSON performs a single json.Decoder.Decode, matching PR #58: the
	// first JSON value is decoded and trailing bytes are left unconsumed, so
	// they neither fail the call nor overwrite the decoded value.
	for _, trailing := range []string{` {"name":"beta"}`, ` trailing bytes`, ` 1`} {
		request := httptest.NewRequest(http.MethodPost, "/api/x",
			strings.NewReader(`{"name":"alpha"}`+trailing))
		var payload struct {
			Name string `json:"name"`
		}
		if err := DecodeJSON(nil, request, &payload, DefaultMaxBodyBytes); err != nil {
			t.Fatalf("DecodeJSON() with trailing %q error = %v", trailing, err)
		}
		if payload.Name != "alpha" {
			t.Fatalf("DecodeJSON() with trailing %q payload = %+v, want name alpha", trailing, payload)
		}
	}
}

func TestDecodeJSONUsesActualBodyBytesNotContentLength(t *testing.T) {
	const body = `{"name":"alpha"}`

	t.Run("Content-Length smaller than body", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(body))
		request.ContentLength = 4
		var payload struct {
			Name string `json:"name"`
		}
		if err := DecodeJSON(nil, request, &payload, DefaultMaxBodyBytes); err != nil {
			t.Fatalf("DecodeJSON() error = %v", err)
		}
		if payload.Name != "alpha" {
			t.Fatalf("payload = %+v", payload)
		}
	})

	t.Run("Content-Length larger than body", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(body))
		request.ContentLength = 1 << 20
		var payload struct {
			Name string `json:"name"`
		}
		if err := DecodeJSON(nil, request, &payload, DefaultMaxBodyBytes); err != nil {
			t.Fatalf("DecodeJSON() error = %v", err)
		}
		if payload.Name != "alpha" {
			t.Fatalf("payload = %+v", payload)
		}
	})

	t.Run("a short Content-Length does not bypass the byte limit", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x",
			strings.NewReader(`{"payload":"`+strings.Repeat("a", 4096)+`"}`))
		request.ContentLength = 1
		var payload map[string]any
		err := DecodeJSON(nil, request, &payload, 64)
		if err == nil {
			t.Fatal("DecodeJSON() accepted a body over the limit")
		}
		if status := StatusForError(err); status != http.StatusRequestEntityTooLarge {
			t.Fatalf("StatusForError() = %d, want 413", status)
		}
	})
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for index := range p {
		p[index] = 'a'
	}
	return len(p), nil
}
