package redaction

import "testing"

func TestAPIKeyHintMasksShortKeysAndKeepsLongShape(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{name: "empty", key: "  ", want: ""},
		{name: "one", key: "a", want: "*"},
		{name: "eight", key: "12345678", want: "********"},
		{name: "nine", key: "123456789", want: "*********"},
		{name: "twelve", key: "123456789012", want: "************"},
		{name: "thirteen", key: "sk-1234567890", want: "sk-...7890"},
		{name: "provider key", key: "sk-or-v1-abcdefghijklmnopqrstuvwxyz", want: "sk-...wxyz"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := APIKeyHint(tc.key); got != tc.want {
				t.Fatalf("APIKeyHint(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

func TestSanitizeStoredAPIKeyHintMasksLegacyRawHints(t *testing.T) {
	tests := []struct {
		name string
		hint string
		want string
	}{
		{name: "empty", hint: " ", want: ""},
		{name: "legacy raw short", hint: "sk-1234", want: "*******"},
		{name: "already masked", hint: "********", want: "********"},
		{name: "normal long shape", hint: "sk-...wxyz", want: "sk-...wxyz"},
		{name: "long raw-looking hint", hint: "1234567890123", want: "1234567890123"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeStoredAPIKeyHint(tc.hint); got != tc.want {
				t.Fatalf("SanitizeStoredAPIKeyHint(%q) = %q, want %q", tc.hint, got, tc.want)
			}
		})
	}
}
