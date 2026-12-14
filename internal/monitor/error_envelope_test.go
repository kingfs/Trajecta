package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestErrorEnvelope(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{http.StatusBadRequest, "invalid_request"},
		{http.StatusUnauthorized, "unauthorized"},
		{http.StatusForbidden, "forbidden"},
		{http.StatusNotFound, "not_found"},
		{http.StatusMethodNotAllowed, "method_not_allowed"},
		{http.StatusConflict, "conflict"},
		{http.StatusRequestEntityTooLarge, "request_body_too_large"},
		{http.StatusTooManyRequests, "rate_limited"},
		{http.StatusInternalServerError, "internal"},
		{http.StatusServiceUnavailable, "unavailable"},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		writeJSON(recorder, tc.status, map[string]string{"error": "existing message"})
		var body struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("status %d: decode: %v", tc.status, err)
		}
		// The legacy string stays; the code is the addition.
		if body.Error != "existing message" {
			t.Fatalf("status %d: error = %q, want the legacy message", tc.status, body.Error)
		}
		if body.Code != tc.code {
			t.Fatalf("status %d: code = %q, want %q", tc.status, body.Code, tc.code)
		}
	}

	// A typed payload is not an error envelope and must not be rewritten.
	recorder := httptest.NewRecorder()
	writeJSON(recorder, http.StatusOK, map[string]string{"error": "not an error status"})
	var ok struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &ok)
	if ok.Code != "" {
		t.Fatalf("success response was given a code %q", ok.Code)
	}
}
