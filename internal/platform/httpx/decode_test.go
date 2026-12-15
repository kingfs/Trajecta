package httpx

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
	request := httptest.NewRequest(http.MethodPost, "/api/x", http.NoBody)
	var payload map[string]any
	if err := DecodeJSON(nil, request, &payload, DefaultMaxBodyBytes); err == nil {
		t.Fatal("DecodeJSON() accepted an empty body")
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
	// the allocation gate is the RSS test in the task's acceptance.
	if status := StatusForError(err); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("StatusForError() = %d, want 413", status)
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
