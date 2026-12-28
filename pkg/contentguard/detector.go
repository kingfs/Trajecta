package contentguard

import (
	"bytes"
	"sort"
)

// rawMatch is one token emitted by a generated Ragel machine before the native
// checks decide what (if anything) it becomes.
type rawMatch struct {
	id         RuleID
	start, end int
}

// collector receives raw matches from a generated machine. The generated
// action code only calls emit; all validation and grouping happens in the
// finish* methods so the state tables stay small and the byte semantics are
// testable in plain Go.
type collector struct {
	src    []byte
	det    *Detector
	family Family
	raw    []rawMatch
	out    []Match
	// secretSpans is filled lazily by finishBase64 when the first Base64
	// candidate needs the overlap check against credentials/PII.
	secretSpans        []span
	secretSpansChecked bool
	base64Seen         int
}

type span struct{ start, end int }

func (c *collector) emit(id RuleID, start, end int) {
	if id <= RuleUnknown || id >= ruleIDCount || start < 0 || end > len(c.src) || start >= end {
		return
	}
	// The Base64 machine matches every alphanumeric run; drop runs below the
	// configured floor (or above the single-candidate ceiling) here so a long
	// prose buffer does not fill the raw slice with every word.
	if id == RuleEncodingBase64 {
		if n := end - start; n < c.det.opts.Base64MinLength || n > maxBase64CandidateBytes {
			return
		}
	}
	c.raw = append(c.raw, rawMatch{id: id, start: start, end: end})
}

// Detector runs the contentguard machines over a byte buffer. It holds no
// mutable scan state and is safe for concurrent use.
type Detector struct {
	opts     Options
	disabled map[string]bool
	rescan   RescanFunc
}

// New builds a Detector from opts. The options are validated by callers that
// come from user settings (see Validate); New still normalizes defaults so a
// zero Options is usable.
func New(opts Options) *Detector {
	normalized := opts.normalized()
	d := &Detector{
		opts:     normalized,
		disabled: make(map[string]bool, len(normalized.DisabledRules)),
		rescan:   normalized.Rescan,
	}
	for _, name := range normalized.DisabledRules {
		d.disabled[name] = true
	}
	return d
}

// Options returns the normalized options the detector runs with.
func (d *Detector) Options() Options {
	if d == nil {
		return Options{}
	}
	return d.opts
}

// Scan runs every family over src and returns the merged matches ordered by
// start, end and rule.
func (d *Detector) Scan(src []byte) []Match {
	if d == nil || len(src) == 0 {
		return nil
	}
	var out []Match
	for _, family := range AllFamilies() {
		out = append(out, d.ScanFamily(family, src)...)
	}
	sortMatches(out)
	return dedupeMatches(out)
}

// ScanFamily runs only one family. The returned matches are ordered by start,
// end and rule.
func (d *Detector) ScanFamily(family Family, src []byte) []Match {
	if d == nil || len(src) == 0 {
		return nil
	}
	var out []Match
	switch family {
	case FamilyHiddenText, FamilyTerminalANSI:
		if !mayContainHidden(src) {
			return nil
		}
		c := &collector{src: src, det: d, family: family}
		scanHiddenDFA(src, c)
		out = c.finishHidden(family)
	case FamilyPromptDelimiters:
		if !mayContainMarkers(src) {
			return nil
		}
		c := &collector{src: src, det: d, family: family}
		scanMarkersDFA(src, c)
		out = c.finishSimple(family)
	case FamilyDangerousLinks:
		if !mayContainLinks(src) {
			return nil
		}
		c := &collector{src: src, det: d, family: family}
		scanLinksDFA(src, c)
		out = c.finishSimple(family)
	case FamilyNetworkEndpoints, FamilyPIICandidates:
		if !mayContainCandidates(src) {
			return nil
		}
		c := &collector{src: src, det: d, family: family}
		scanCandidatesDFA(src, c)
		out = c.finishCandidates(family)
	case FamilyBase64Payloads:
		if !mayContainBase64(src, d.opts.Base64MinLength) {
			return nil
		}
		c := &collector{src: src, det: d, family: family}
		scanBase64DFA(src, c)
		out = c.finishBase64()
	case FamilyCanary:
		out = d.scanCanary(src)
	default:
		return nil
	}
	sortMatches(out)
	return dedupeMatches(out)
}

// ScanRule is the single-rule probe used by the observation-finding locate
// path. It runs the family with default options and returns the first match for
// ruleName. Canary rules return false because the deployment tokens are not
// available to the read path; the finding still has its anchor.
func ScanRule(src []byte, ruleName string) (Match, bool) {
	family, ok := FamilyForRule(ruleName)
	if !ok || family == FamilyCanary {
		return Match{}, false
	}
	d := New(Options{})
	for _, m := range d.ScanFamily(family, src) {
		if m.Rule == ruleName {
			return m, true
		}
	}
	return Match{}, false
}

// finishSimple applies the per-rule native validation for the families that do
// not need custom grouping: markers and links.
func (c *collector) finishSimple(family Family) []Match {
	for _, raw := range c.raw {
		if ruleTable[raw.id].family != family {
			continue
		}
		if raw.id == RuleOutputMarkdownImage && !c.isExternalMarkdownImage(raw.start, raw.end) {
			continue
		}
		if raw.id == RuleOutputDangerousScheme && !c.schemeBoundaryOK(raw.start) {
			continue
		}
		c.appendRaw(raw.id, raw.start, raw.end, nil)
	}
	return c.out
}

// appendRaw turns one raw candidate into a Match with the rule's metadata
// defaults, unless the rule is disabled.
func (c *collector) appendRaw(id RuleID, start, end int, meta map[string]string) {
	rule := ruleTable[id].Rule
	if c.det.disabled[rule.Name] {
		return
	}
	confidence := rule.Confidence
	severity := rule.Severity
	c.out = append(c.out, Match{
		Start:      start,
		End:        end,
		Rule:       rule.Name,
		Confidence: confidence,
		Severity:   severity,
		Metadata:   meta,
	})
}

// appendMatch appends a match with an explicit confidence/severity, used when
// native classification overrides the rule defaults (IPv4 classes, Base64
// decode results).
func (c *collector) appendMatch(id RuleID, start, end int, confidence float64, severity string, meta map[string]string) {
	rule := ruleTable[id].Rule
	if c.det.disabled[rule.Name] {
		return
	}
	c.out = append(c.out, Match{
		Start:      start,
		End:        end,
		Rule:       rule.Name,
		Confidence: confidence,
		Severity:   severity,
		Metadata:   meta,
	})
}

// mayContainHidden is a conservative gate for the hidden/ANSI machine: a
// buffer made only of printable ASCII without ESC or DEL cannot produce a
// match.
func mayContainHidden(src []byte) bool {
	for _, b := range src {
		if b >= 0x80 || b == 0x7F || (b < 0x20 && b != '\t' && b != '\n' && b != '\r') {
			return true
		}
	}
	return false
}

// mayContainMarkers checks for the only two leading bytes any model delimiter
// starts with.
func mayContainMarkers(src []byte) bool {
	for _, b := range src {
		if b == '<' || b == '[' {
			return true
		}
	}
	return false
}

// mayContainLinks checks for the two shapes the link machine can match: a
// scheme colon or the start of a Markdown image.
func mayContainLinks(src []byte) bool {
	return bytes.IndexByte(src, ':') >= 0 || bytes.Contains(src, []byte("!["))
}

// mayContainCandidates gates the candidate machine. A period is one of the
// most common bytes in prose, so "contains a dot" would run the DFA on almost
// every node; instead the IPv4 check looks for the four dotted digit groups the
// machine could actually match, and email is gated on '@'.
func mayContainCandidates(src []byte) bool {
	if bytes.IndexByte(src, '@') >= 0 {
		return true
	}
	return mayContainIPv4Shape(src)
}

// mayContainIPv4Shape reports whether src contains four dot-separated digit
// groups (each at most three digits). It is an exact necessary condition for a
// valid IPv4 literal; octet range, leading zeros and word boundaries are left
// to the native validator.
func mayContainIPv4Shape(src []byte) bool {
	for i := 0; i < len(src); {
		if !isDigitByte(src[i]) {
			i++
			continue
		}
		if matchIPv4At(src, i) {
			return true
		}
		for i < len(src) && isDigitByte(src[i]) {
			i++
		}
	}
	return false
}

func matchIPv4At(src []byte, i int) bool {
	for part := 0; part < 4; part++ {
		start := i
		for i < len(src) && isDigitByte(src[i]) {
			i++
		}
		if i == start || i-start > 3 {
			return false
		}
		if part == 3 {
			return true
		}
		if i >= len(src) || src[i] != '.' {
			return false
		}
		i++
	}
	return false
}

func isDigitByte(b byte) bool { return b >= '0' && b <= '9' }

// mayContainBase64 reports whether src contains a run of at least minLen
// Base64 alphabet bytes. It is an O(n) prefilter that keeps the DFA away from
// ordinary text that cannot contain a candidate.
func mayContainBase64(src []byte, minLen int) bool {
	if minLen <= 0 {
		minLen = DefaultBase64MinLength
	}
	run := 0
	for _, b := range src {
		if isBase64Alphabet(b) {
			run++
			if run >= minLen {
				return true
			}
			continue
		}
		run = 0
	}
	return false
}

func isBase64Alphabet(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '+' || b == '/' || b == '='
}

func isBase64PayloadByte(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '+' || b == '/' || b == '='
}

func isASCIIAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

func isPrintableASCII(b byte) bool { return b >= 0x21 && b <= 0x7E }

func sortMatches(matches []Match) {
	sort.SliceStable(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		if a.End != b.End {
			return a.End < b.End
		}
		return a.Rule < b.Rule
	})
}

func dedupeMatches(matches []Match) []Match {
	if len(matches) < 2 {
		return matches
	}
	out := matches[:1]
	for _, m := range matches[1:] {
		last := out[len(out)-1]
		if last.Start == m.Start && last.End == m.End && last.Rule == m.Rule {
			continue
		}
		out = append(out, m)
	}
	return out
}
