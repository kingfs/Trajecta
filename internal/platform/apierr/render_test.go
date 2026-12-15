package apierr

import (
	"net/http"
	"net/http/httptest"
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
