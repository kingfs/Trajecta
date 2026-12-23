package router

import "testing"

// ResolveRequestModel is the shared contract between route selection and token
// authorization. It must keep the router's path-first precedence and flag
// duplicate or case-variant top-level model keys instead of silently choosing
// one parser's reading.
func TestResolveRequestModelPrecedenceAndAmbiguity(t *testing.T) {
	cases := []struct {
		name      string
		path      string
		body      string
		wantModel string
		wantAmb   bool
	}{
		{name: "chat body", path: "/v1/chat/completions", body: `{"model":"gpt-5"}`, wantModel: "gpt-5"},
		{name: "gemini path wins over body", path: "/v1beta/models/path-model:generateContent", body: `{"model":"body-model"}`, wantModel: "path-model"},
		{name: "gemini stream path", path: "/v1beta/models/path-model:streamGenerateContent", body: `{"model":"body-model"}`, wantModel: "path-model"},
		{name: "vertex express path", path: "/v1/models/express-model:generateContent", body: `{"model":"body-model"}`, wantModel: "express-model"},
		{name: "publisher path", path: "/v1/publishers/google/models/pub-model:generateContent", body: `{"model":"body-model"}`, wantModel: "pub-model"},
		{name: "project location publisher path", path: "/v1/projects/demo/locations/us-central1/publishers/google/models/proj-model:generateContent", body: `{"model":"body-model"}`, wantModel: "proj-model"},
		{name: "model list sentinel", path: "/v1/models", body: ``, wantModel: "list_models"},
		{name: "case variant alone falls back like before", path: "/v1/chat/completions", body: `{"MODEL":"upper-model"}`, wantModel: "upper-model"},
		{name: "model then uppercase variant is ambiguous", path: "/v1/chat/completions", body: `{"model":"evil-model","MODEL":"allowed-model"}`, wantModel: "evil-model", wantAmb: true},
		{name: "uppercase variant then model is ambiguous", path: "/v1/chat/completions", body: `{"MODEL":"allowed-model","model":"evil-model"}`, wantModel: "evil-model", wantAmb: true},
		{name: "duplicate exact model is ambiguous", path: "/v1/chat/completions", body: `{"model":"evil-model","model":"allowed-model"}`, wantModel: "allowed-model", wantAmb: true},
		{name: "path model keeps precedence but body ambiguity is still reported", path: "/v1beta/models/path-model:generateContent", body: `{"model":"a","MODEL":"b"}`, wantModel: "path-model", wantAmb: true},
		{name: "malformed body resolves empty", path: "/v1/chat/completions", body: `{"model":`, wantModel: "", wantAmb: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveRequestModel(tc.path, []byte(tc.body))
			if got.Model != tc.wantModel || got.ModelKeysAmbiguous != tc.wantAmb {
				t.Fatalf("ResolveRequestModel(%q, %s) = %+v, want model %q ambiguous %v", tc.path, tc.body, got, tc.wantModel, tc.wantAmb)
			}
		})
	}
}
