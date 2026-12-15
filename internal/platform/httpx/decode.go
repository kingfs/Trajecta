// Package httpx holds the shared HTTP plumbing: bounded JSON decoding today,
// the single outbound client later. It depends on the standard library only.
package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
)

// DecodeJSON reads at most limit bytes of r.Body and decodes one JSON value
// into dst. It is the only sanctioned decoder for HTTP request bodies: the
// MaxBytesReader is what keeps an authenticated client from turning a large
// body into unbounded memory.
//
// w is used by MaxBytesReader to close the connection after an oversized read.
// A nil w is accepted for callers that decode synchronously and can live with
// the connection staying open (tests, CLI helpers).
//
// The returned error is the decoder error: an oversized body surfaces as
// *http.MaxBytesError, which StatusForError maps to 413.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	if r == nil || r.Body == nil || r.Body == http.NoBody {
		return errors.New("empty request body")
	}
	return NewDecoder(w, r, limit).Decode(dst)
}

// NewDecoder returns a bounded JSON decoder for callers that need decoder
// options (DisallowUnknownFields) or more than one Decode call. Prefer
// DecodeJSON for a single value. As with DecodeJSON, a nil request or body
// yields a decoder that reports EOF on its first Decode instead of panicking.
func NewDecoder(w http.ResponseWriter, r *http.Request, limit int64) *json.Decoder {
	if limit <= 0 {
		limit = DefaultMaxBodyBytes
	}
	if r == nil || r.Body == nil {
		return json.NewDecoder(http.MaxBytesReader(w, http.NoBody, limit))
	}
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
}

// StatusForError maps a decode failure to the status a handler should answer.
// Only an oversized body is a 413; everything else is a malformed request.
func StatusForError(err error) int {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}
