package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/auth"
)

// ServeTrusted is an in-process entry point that skips bearer verification, so
// it must refuse a zero principal rather than treating it as authenticated.
func TestServeTrustedRejectsEmptyPrincipal(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	rr := httptest.NewRecorder()
	h.ServeTrusted(rr, req, auth.Principal{})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("ServeTrusted() = %d, want 401", rr.Code)
	}
}

func TestServeTrustedRejectsNilHandler(t *testing.T) {
	var h *Handler
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	h.ServeTrusted(rr, req, auth.Principal{Username: "admin"})
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil handler ServeTrusted() = %d, want 503", rr.Code)
	}
}
