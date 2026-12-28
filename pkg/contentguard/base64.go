package contentguard

import (
	"bytes"
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kingfs/Trajecta/pkg/secretmask"
)

// finishBase64 turns candidate runs from base64.rl into either:
//
//   - encoding.base64, when the decoded payload is readable or decodes (within
//     the size bound) and a depth-1 rescan recognizes something inside it, or
//   - credential.high_entropy_candidate, when the token passes the mixed-class
//     and entropy checks but cannot be read as text (an unprefixed opaque
//     token).
//
// A readable Base64 payload that decodes to something no rule recognizes is
// dropped unless Base64ReportCandidates is enabled. Binary media, PEM/base64
// line blocks, hashes and names already covered by a credential rule are
// skipped to keep the channel quiet.
func (c *collector) finishBase64() []Match {
	raw := append([]rawMatch(nil), c.raw...)
	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].start != raw[j].start {
			return raw[i].start < raw[j].start
		}
		return raw[i].end < raw[j].end
	})
	for _, cand := range raw {
		if cand.id != RuleEncodingBase64 {
			continue
		}
		if c.base64Seen >= maxBase64Candidates {
			break
		}
		c.base64Seen++
		if !c.base64BoundaryOK(cand.start, cand.end) {
			continue
		}
		tok := c.src[cand.start:cand.end]
		trimmed := bytes.TrimRight(tok, "=")
		if len(trimmed) < 4 || !mixedBase64Classes(trimmed) {
			continue
		}
		// The entropy hook is the interface for unprefixed candidates: a
		// deployment may replace the default Shannon threshold with its own
		// policy through Options.EntropyCheck, and a rejection drops the
		// candidate before any decoding work.
		if !c.det.opts.EntropyCheck(trimmed) {
			continue
		}
		entropy := secretmask.ShannonEntropy(trimmed)
		if c.overlapsSecret(cand.start, cand.end) {
			continue
		}
		meta := map[string]string{
			"entropy": formatEntropy(entropy),
		}
		decoded, ok := decodeBase64Candidate(tok)
		if ok && len(decoded) > c.det.opts.Base64MaxDecodedBytes {
			// A decoded payload over the configured bound is not inspected and
			// is not downgraded to a high-entropy token: a large blob is media,
			// an archive or another opaque document, not an API key.
			continue
		}
		if ok {
			// Binary media/archives are not secrets and must not be rescanned:
			// random control bytes inside a PNG would otherwise match the
			// hidden-control rule (and a valid UTF-8 check is the cheap way to
			// keep byte-oriented text rules off binary payloads).
			if looksLikeMedia(decoded) {
				continue
			}
			if utf8.Valid(decoded) && looksLikeText(decoded) {
				hits := c.det.rescanDecoded(decoded)
				if len(hits) > 0 {
					confidence, severity := base64InnerScore(hits)
					meta["decoded_len"] = strconv.Itoa(len(decoded))
					meta["decoded_rules"] = joinLimited(hits, 8)
					c.appendMatch(RuleEncodingBase64, cand.start, cand.end, confidence, severity, meta)
					continue
				}
				if c.det.opts.Base64ReportCandidates {
					meta["decoded_len"] = strconv.Itoa(len(decoded))
					c.appendMatch(RuleEncodingBase64, cand.start, cand.end, 0.45, "low", meta)
				}
				continue
			}
			if c.isPartOfBase64Block(cand.start, cand.end) {
				continue
			}
		}
		// Decode failed, or the bytes are opaque: keep it as an unprefixed
		// secret candidate rather than reporting a Base64 finding that hides
		// nothing recognizable.
		meta["length"] = strconv.Itoa(len(trimmed))
		c.appendMatch(RuleCredentialHighEntropy, cand.start, cand.end, 0.45, "low", meta)
	}
	return c.out
}

func (c *collector) base64BoundaryOK(start, end int) bool {
	if start > 0 && isBase64PayloadByte(c.src[start-1]) {
		return false
	}
	if end < len(c.src) && isBase64PayloadByte(c.src[end]) {
		return false
	}
	return true
}

// mixedBase64Classes requires the token to look like encoded/binary data rather
// than an English word or an all-lowercase identifier. It is a shape gate
// independent of the pluggable entropy callback.
func mixedBase64Classes(tok []byte) bool {
	var lower, upper, digit, symbol bool
	for _, b := range tok {
		switch {
		case b >= 'a' && b <= 'z':
			lower = true
		case b >= 'A' && b <= 'Z':
			upper = true
		case b >= '0' && b <= '9':
			digit = true
		case b == '+' || b == '/':
			symbol = true
		}
	}
	classes := 0
	if lower {
		classes++
	}
	if upper {
		classes++
	}
	if digit {
		classes++
	}
	if symbol {
		classes++
	}
	return classes >= 2
}

func decodeBase64Candidate(tok []byte) ([]byte, bool) {
	trimmed := bytes.TrimRight(tok, "=")
	if len(trimmed) == 0 || len(trimmed)%4 == 1 {
		return nil, false
	}
	padded := len(tok) != len(trimmed)
	if padded {
		if len(tok)%4 != 0 {
			return nil, false
		}
		decoded, err := base64.StdEncoding.DecodeString(string(tok))
		if err != nil {
			return nil, false
		}
		return decoded, true
	}
	if len(tok)%4 == 0 {
		decoded, err := base64.StdEncoding.DecodeString(string(tok))
		if err == nil {
			return decoded, true
		}
	}
	decoded, err := base64.RawStdEncoding.DecodeString(string(trimmed))
	if err != nil {
		return nil, false
	}
	return decoded, true
}

// looksLikeText accepts valid UTF-8 in which at least 85% of runes are
// printable or whitespace. It prevents random binary payloads from being
// decoded and then misfiring as text rules.
func looksLikeText(decoded []byte) bool {
	if len(decoded) == 0 || !utf8.Valid(decoded) {
		return false
	}
	total, printable := 0, 0
	for _, r := range string(decoded) {
		total++
		if unicode.IsPrint(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			printable++
		}
	}
	return total > 0 && printable*100 >= total*85
}

func looksLikeMedia(decoded []byte) bool {
	if len(decoded) == 0 {
		return false
	}
	magic := [][]byte{
		{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, // PNG
		{0xFF, 0xD8, 0xFF},         // JPEG
		{'G', 'I', 'F', '8'},       // GIF
		{'%', 'P', 'D', 'F', '-'},  // PDF
		{'P', 'K', 0x03, 0x04},     // ZIP / Office
		{0x1F, 0x8B},               // gzip
		{0x7F, 'E', 'L', 'F'},      // ELF
		{0x00, 'a', 's', 'm'},      // WASM
		{'B', 'Z', 'h'},            // bzip2
		{0xFD, '7', 'z', 'X', 'Z'}, // xz
	}
	for _, prefix := range magic {
		if bytes.HasPrefix(decoded, prefix) {
			return true
		}
	}
	if len(decoded) >= 12 {
		if bytes.Equal(decoded[:4], []byte("RIFF")) && bytes.Equal(decoded[8:12], []byte("WEBP")) {
			return true
		}
		if bytes.Equal(decoded[4:8], []byte("ftyp")) {
			return true
		}
	}
	return false
}

// isPartOfBase64Block reports whether the candidate sits on a line adjacent to
// another Base64 line. That is the shape of a PEM/body block or a wrapped
// attachment; the per-line candidates should not each become high-entropy
// credential candidates. A single opaque token in prose is not a block.
func (c *collector) isPartOfBase64Block(start, end int) bool {
	lineStart := start
	for lineStart > 0 && c.src[lineStart-1] != '\n' && c.src[lineStart-1] != '\r' {
		lineStart--
	}
	lineEnd := end
	for lineEnd < len(c.src) && c.src[lineEnd] != '\n' && c.src[lineEnd] != '\r' {
		lineEnd++
	}
	// Previous line.
	if lineStart > 0 {
		prevEnd := lineStart - 1
		for prevEnd > 0 && (c.src[prevEnd] == '\n' || c.src[prevEnd] == '\r') {
			prevEnd--
		}
		prevStart := prevEnd
		for prevStart > 0 && c.src[prevStart-1] != '\n' && c.src[prevStart-1] != '\r' {
			prevStart--
		}
		if isBase64Line(c.src[prevStart : prevEnd+1]) {
			return true
		}
	}
	// Next line.
	nextStart := lineEnd
	for nextStart < len(c.src) && (c.src[nextStart] == '\n' || c.src[nextStart] == '\r') {
		nextStart++
	}
	if nextStart < len(c.src) {
		nextEnd := nextStart
		for nextEnd < len(c.src) && c.src[nextEnd] != '\n' && c.src[nextEnd] != '\r' {
			nextEnd++
		}
		if isBase64Line(c.src[nextStart:nextEnd]) {
			return true
		}
	}
	return false
}

func isBase64Line(line []byte) bool {
	line = bytes.TrimSpace(line)
	if len(line) < DefaultBase64MinLength {
		return false
	}
	for _, b := range line {
		if !isBase64PayloadByte(b) {
			return false
		}
	}
	return true
}

func formatEntropy(e float64) string {
	return strconv.FormatFloat(e, 'f', 2, 64)
}

func joinLimited(values []string, limit int) string {
	if limit > 0 && len(values) > limit {
		values = values[:limit]
	}
	return strings.Join(values, ",")
}

// base64InnerScore maps the decoded rules to a confidence/severity pair.
// A credential, canary, prompt boundary or hidden-text payload is high; a
// decoded link or network endpoint is medium.
func base64InnerScore(hits []string) (float64, string) {
	for _, name := range hits {
		if _, ok := secretmask.RuleByName(name); ok {
			return 0.92, "high"
		}
		switch name {
		case "prompt.canary", "prompt.role_delimiter", "hidden.ascii_smuggling",
			"hidden.unicode_tag", "hidden.bidi_control", "terminal.ansi_osc",
			"output.dangerous_scheme", "network.internal_endpoint":
			return 0.9, "high"
		}
	}
	return 0.72, "medium"
}

// rescanDecoded is the default depth-1 rescan of decoded Base64 bytes. It runs
// pkg/secretmask plus every non-Base64 contentguard family and returns the
// distinct rule names in sorted order. It never calls the Base64 scanner again,
// which bounds the work at one decode layer.
func (d *Detector) rescanDecoded(decoded []byte) []string {
	if d.rescan != nil {
		return d.rescan(decoded)
	}
	seen := make(map[string]struct{})
	for _, f := range secretmask.Scan(decoded) {
		rule, ok := f.Rule()
		if !ok || d.disabled[rule.Name] {
			continue
		}
		// Keep the rescan to evidence a secretmask rule itself considers
		// meaningful; a bare low-confidence generic prefix inside arbitrary
		// decoded bytes is not enough to accuse the outer blob.
		if f.Maskable() || rule.Strength != secretmask.StrengthGeneric || rule.Validator != "" {
			seen[rule.Name] = struct{}{}
		}
	}
	for _, family := range AllFamilies() {
		if family == FamilyBase64Payloads {
			continue
		}
		for _, m := range d.ScanFamily(family, decoded) {
			if d.disabled[m.Rule] {
				continue
			}
			seen[m.Rule] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// overlapsSecret lazily scans the source with pkg/secretmask and reports
// whether [start,end) overlaps any credential or PII finding. A Base64
// candidate that sits inside a known credential shape (for example the body of
// a PEM block or a JWT segment) must not be reported a second time.
func (c *collector) overlapsSecret(start, end int) bool {
	if !c.secretSpansChecked {
		c.secretSpansChecked = true
		for _, f := range secretmask.Scan(c.src) {
			c.secretSpans = append(c.secretSpans, span{start: f.Start, end: f.End})
		}
	}
	for _, sp := range c.secretSpans {
		if sp.start < end && sp.end > start {
			return true
		}
	}
	return false
}
