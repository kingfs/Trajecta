package contentguard

import "bytes"

// isExternalMarkdownImage validates a syntactically matched `![alt](target)`
// span and reports whether target is an external http(s) URL. A Markdown image
// pointing at a dangerous scheme is covered by RuleOutputDangerousScheme; a
// relative path or data URI is not an external fetch and is left alone here.
func (c *collector) isExternalMarkdownImage(start, end int) bool {
	if start < 0 || end > len(c.src) || start >= end {
		return false
	}
	span := c.src[start:end]
	// Locate the "](" separating alt text from the target.
	sep := bytes.Index(span, []byte("]("))
	if sep < 0 || !bytes.HasSuffix(span, []byte(")")) {
		return false
	}
	target := span[sep+2 : len(span)-1]
	target = bytes.TrimSpace(target)
	if len(target) == 0 {
		return false
	}
	// Markdown allows <url> for destinations containing spaces.
	if target[0] == '<' && target[len(target)-1] == '>' {
		target = bytes.TrimSpace(target[1 : len(target)-1])
	}
	// A destination may carry a title: ![alt](url "title"). The first
	// whitespace ends the destination; validate that prefix.
	if i := bytes.IndexAny(target, " \t\r\n"); i >= 0 {
		target = target[:i]
	}
	return hasHTTPScheme(target)
}

func hasHTTPScheme(target []byte) bool {
	if len(target) < 8 {
		return false
	}
	if bytes.HasPrefix(target, []byte("http://")) || bytes.HasPrefix(target, []byte("https://")) {
		return true
	}
	lower := make([]byte, len(target))
	for i, b := range target {
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		lower[i] = b
	}
	return bytes.HasPrefix(lower, []byte("http://")) || bytes.HasPrefix(lower, []byte("https://"))
}

// schemeBoundaryOK rejects a dangerous-scheme match that is the tail of a
// longer word (for example `myjavascript:` is not a URL scheme). A scheme may
// follow whitespace, punctuation, quotes or an opening bracket.
func (c *collector) schemeBoundaryOK(start int) bool {
	if start <= 0 {
		return true
	}
	prev := c.src[start-1]
	return !isASCIIAlnum(prev) && prev != '_' && prev != '-' && prev != '.'
}
