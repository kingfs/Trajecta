package httpx

import (
	"path/filepath"
	"strings"
)

// CleanPath normalizes an HTTP path the way the Monitor's route dispatchers
// expect: slash-separated, rooted, and cleaned of dot segments.
func CleanPath(v string) string {
	if v == "" {
		return "/"
	}
	clean := filepath.ToSlash(filepath.Clean(v))
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	return clean
}
