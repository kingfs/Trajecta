// Package cassettepath holds the portable path rules shared by the recorder,
// transfer import and the one-time cassette path repair.
package cassettepath

import "strings"

// SanitizeSegment makes one path segment safe below the cassette root. A colon
// is replaced with an underscore: an upstream announced as "host:port" would
// otherwise put a colon in the site directory, and such a path cannot be
// restored on Windows or imported from a bundle because it looks like a volume
// prefix. The replacement is length-preserving.
func SanitizeSegment(segment string) string {
	return strings.ReplaceAll(segment, ":", "_")
}

// SanitizeRelativePath applies SanitizeSegment to every slash-separated
// component. It reports whether the path changed.
func SanitizeRelativePath(rel string) (string, bool) {
	if !strings.ContainsRune(rel, ':') {
		return rel, false
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		parts[i] = SanitizeSegment(parts[i])
	}
	return strings.Join(parts, "/"), true
}
