package redaction

import "strings"

// credentialHintRevealThreshold is the shortest API key for which a hint may
// expose a prefix and suffix. Shorter keys would leak most of their material
// (a 9-character key showed seven of nine characters under the old 3...4
// shape), so they are masked completely instead.
const credentialHintRevealThreshold = 12

// APIKeyHint builds the operator-facing hint for an API key. It is the single
// policy used by the Monitor's channel/credential forms and by bundle import;
// callers must never reuse a client-supplied or historical hint as-is.
func APIKeyHint(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if len(secret) <= credentialHintRevealThreshold {
		return strings.Repeat("*", len(secret))
	}
	return secret[:3] + "..." + secret[len(secret)-4:]
}

// SanitizeStoredAPIKeyHint protects hints written before APIKeyHint existed.
// The old implementation returned keys of eight characters or fewer verbatim,
// so a stored value without the "..." separator and at most the reveal
// threshold long is treated as raw material and replaced with stars of the
// same length. Newly written star-only hints are unchanged, and long-key hints
// keep their existing shape.
func SanitizeStoredAPIKeyHint(hint string) string {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return ""
	}
	if !strings.Contains(hint, "...") && len(hint) <= credentialHintRevealThreshold {
		return strings.Repeat("*", len(hint))
	}
	return hint
}
