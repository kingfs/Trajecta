package apierr

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/testgolden"
)

func TestRendererGolden(t *testing.T) {
	cases := []struct {
		file   string
		family Family
		err    *Error
	}{
		{file: "openai-404.json", family: OpenAI, err: New(CodeModelNotEnabled)},
		{file: "openai-429.json", family: OpenAI, err: New(CodeRateLimited)},
		{file: "anthropic-400.json", family: Anthropic, err: New(CodeInvalidRequest)},
		{file: "gemini-429.json", family: Gemini, err: New(CodeRateLimited)},
		{file: "ollama-404.json", family: Ollama, err: New(CodeModelUnknown)},
		{file: "monitor-400.json", family: Monitor, err: New(CodeInvalidRequest).WithDetails(map[string]any{"field": "model"})},
	}
	for _, tc := range cases {
		testgolden.AssertBytes(t, "render/"+tc.file, Render(tc.family, tc.err))
	}
}

func TestWriteSetsTheContractHeaders(t *testing.T) {
	recorder := httptest.NewRecorder()
	Write(recorder, OpenAI, New(CodeModelNotEnabled))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff = %q", got)
	}
	if got := recorder.Header().Get("X-Trajecta-Error-Source"); got != "proxy" {
		t.Fatalf("source = %q", got)
	}
}

func TestRenderFallsBackToStatusTextAndKeepsJSON(t *testing.T) {
	body := Render(OpenAI, &Error{Code: CodeNotFound, Status: http.StatusNotFound})
	if !strings.Contains(string(body), "Not Found") {
		t.Fatalf("empty message did not fall back to status text: %s", body)
	}
	if !strings.HasSuffix(string(body), "\n") {
		t.Fatalf("rendered body has no trailing newline: %q", body)
	}
}

func TestRenderNilErrorIsInternal(t *testing.T) {
	body := Render(OpenAI, nil)
	if !strings.Contains(string(body), string(CodeInternal)) {
		t.Fatalf("nil error rendered as %s, want the internal code", body)
	}
}

func TestDataPlaneEnvelopesDoNotLeakDetails(t *testing.T) {
	err := New(CodeInvalidRequest).WithDetails(map[string]any{"field": "model"})
	for _, family := range []Family{OpenAI, Anthropic, Gemini, Ollama} {
		if body := string(Render(family, err)); strings.Contains(body, `"details"`) || strings.Contains(body, "field") {
			t.Fatalf("%s envelope carries Monitor details: %s", family, body)
		}
	}
}

func TestMonitorEnvelopeDetailsAndHeader(t *testing.T) {
	recorder := httptest.NewRecorder()
	err := New(CodeInvalidRequest).WithDetails(map[string]any{"field": "model"})
	Write(recorder, Monitor, err)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if got := recorder.Header().Get("X-Trajecta-Error-Source"); got != "" {
		t.Fatalf("Monitor response carries proxy source header %q", got)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"details":{"field":"model"}`) {
		t.Fatalf("Monitor envelope is missing details: %s", body)
	}
}

func TestMonitorRenderDropsNonJSONDetailsInsteadOfBreakingTheEnvelope(t *testing.T) {
	body := Render(Monitor, New(CodeInvalidRequest).WithDetails(map[string]any{"bad": func() {}}))
	if !strings.Contains(string(body), string(CodeInvalidRequest)) {
		t.Fatalf("non-JSON details destroyed the envelope: %s", body)
	}
	if !strings.HasPrefix(string(body), "{") {
		t.Fatalf("non-JSON details produced a non-JSON body: %s", body)
	}
}

func TestWriteNormalisesAnInvalidStatus(t *testing.T) {
	recorder := httptest.NewRecorder()
	Write(recorder, OpenAI, &Error{Code: CodeInternal, Status: 0})
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
}
