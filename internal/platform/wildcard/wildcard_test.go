package wildcard

import "testing"

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern string
		value   string
		want    bool
	}{
		{"", "gpt-5", false},
		{"*", "gpt-5", true},
		{"*", "", true},
		{"gpt-*", "GPT-5", true},
		{"gpt-*", "claude-4", false},
		{"gpt-?", "gpt-5", true},
		{"gpt-?", "gpt-55", false},
		{"*-mini", "GPT-4O-MINI", true},
		{"*o*m*", "gpt-4o-mini", true},
		{"  gpt-5  ", " gpt-5 ", true},
		{"gpt-5", "gpt-5.1", false},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXbYY", false},
	}
	for _, tc := range cases {
		if got := Match(tc.pattern, tc.value); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.pattern, tc.value, got, tc.want)
		}
	}
}
