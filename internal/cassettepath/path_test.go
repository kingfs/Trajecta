package cassettepath

import "testing"

func TestSanitizeSegment(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"mock:39099":      "mock_39099",
		"mock:39099:1234": "mock_39099_1234",
		"mock-gpt":        "mock-gpt",
		"":                "",
	}
	for input, want := range cases {
		if got := SanitizeSegment(input); got != want {
			t.Fatalf("SanitizeSegment(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSanitizeRelativePath(t *testing.T) {
	t.Parallel()
	got, changed := SanitizeRelativePath("mock:39099/feature:model/2026/12/15/a.http")
	if !changed {
		t.Fatal("SanitizeRelativePath() reported no change for a path with colons")
	}
	want := "mock_39099/feature_model/2026/12/15/a.http"
	if got != want {
		t.Fatalf("SanitizeRelativePath() = %q, want %q", got, want)
	}
	if got, changed := SanitizeRelativePath("api.example.com/gpt/2026/12/15/a.http"); changed || got != "api.example.com/gpt/2026/12/15/a.http" {
		t.Fatalf("colon-free path changed: %q, %v", got, changed)
	}
}
