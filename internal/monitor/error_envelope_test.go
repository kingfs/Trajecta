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
		{http.StatusUnprocessableEntity, "invalid_request"},
		{http.StatusInternalServerError, "internal"},
		{http.StatusNotImplemented, "internal"},
		{http.StatusBadGateway, "bad_gateway"},
		{http.StatusServiceUnavailable, "unavailable"},
		{http.StatusGatewayTimeout, "gateway_timeout"},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		writeJSON(recorder, tc.status, map[string]string{"error": "existing message"})
		if recorder.Code != tc.status {
			t.Fatalf("status %d: HTTP status = %d", tc.status, recorder.Code)
		}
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

	// Success responses are not error envelopes and keep their shape. This
	// covers both map branches so the guard cannot regress for one of them.
	for _, payload := range []interface{}{
		map[string]string{"error": "not an error status"},
		map[string]any{"error": "not an error status"},
	} {
		recorder := httptest.NewRecorder()
		writeJSON(recorder, http.StatusOK, payload)
		var ok struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &ok); err != nil {
			t.Fatalf("success response decode: %v", err)
		}
		if ok.Code != "" {
			t.Fatalf("success response was given a code %q", ok.Code)
		}
	}
}

func TestErrorEnvelopeAddsCodeToMapAny(t *testing.T) {
	payload := map[string]any{
		"error":         "authentication is not configured",
		"message":       "details",
		"auth_required": true,
	}
	recorder := httptest.NewRecorder()
	writeJSON(recorder, http.StatusServiceUnavailable, payload)

	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["code"] != "unavailable" {
		t.Fatalf("code = %#v, want unavailable", body["code"])
	}
	if body["error"] != "authentication is not configured" {
		t.Fatalf("error = %#v, want the legacy message", body["error"])
	}
	if body["message"] != "details" || body["auth_required"] != true {
		t.Fatalf("existing fields changed: %#v", body)
	}
	if _, ok := payload["code"]; ok {
		t.Fatal("caller map was mutated with the added code")
	}
}

func TestErrorEnvelopePreservesExistingCode(t *testing.T) {
	for _, payload := range []interface{}{
		map[string]string{"error": "boom", "code": "custom"},
		map[string]any{"error": "boom", "code": "custom"},
	} {
		recorder := httptest.NewRecorder()
		writeJSON(recorder, http.StatusBadRequest, payload)
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if body["code"] != "custom" {
			t.Fatalf("code = %#v, want the existing code", body["code"])
		}
		if body["error"] != "boom" {
			t.Fatalf("error = %#v, want boom", body["error"])
		}
	}
}

func TestErrorEnvelopeLeavesTypedPayloadAlone(t *testing.T) {
	type typedError struct {
		Error string `json:"error"`
	}
	recorder := httptest.NewRecorder()
	writeJSON(recorder, http.StatusBadRequest, typedError{Error: "boom"})

	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := body["code"]; ok {
		t.Fatalf("typed error payload was given a code: %#v", body)
	}
	if body["error"] != "boom" {
		t.Fatalf("typed error payload changed: %#v", body)
	}
}
