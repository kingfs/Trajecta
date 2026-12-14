// Package wildcard matches case-insensitive `*` / `?` patterns.
//
// It exists because the same matcher had been copied into the config loader,
// the tokenize counter and the local Responses runtime: three identical
// implementations drifted apart once already, and the model-name surfaces they
// feed (CLI profile report, proxy routing, runtime) must agree on what a
// pattern means. One implementation is the contract.
package wildcard

import "strings"

// Match reports whether value matches pattern, ignoring case and surrounding
// whitespace in both arguments.
//
// Supported syntax is deliberately minimal: `*` matches any run of bytes, `?`
// matches exactly one byte, everything else matches literally. An empty
// pattern never matches (an unset filter must not silently select everything),
// while a lone `*` matches any non-empty value.
func Match(pattern, value string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	value = strings.ToLower(strings.TrimSpace(value))
	if pattern == "" {
		return false
	}
	if pattern == "*" {
		return true
	}
	pi, vi := 0, 0
	star, match := -1, 0
	for vi < len(value) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == value[vi]) {
			pi++
			vi++
			continue
		}
		if pi < len(pattern) && pattern[pi] == '*' {
			star = pi
			match = vi
			pi++
			continue
		}
		if star != -1 {
			pi = star + 1
			match++
			vi = match
			continue
		}
		return false
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}
