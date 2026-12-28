package analyzer

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kingfs/Trajecta/pkg/contentguard"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/xir/hook"
)

// ContentGuardDetectorName returns the stable analyzer detector name for a
// contentguard family. The detector plugin layer registers one observation
// plugin per family under these names, so a finding's Detector field and the
// plugin ID stay in step.
func ContentGuardDetectorName(family contentguard.Family) string {
	switch family {
	case contentguard.FamilyHiddenText:
		return "content_hidden"
	case contentguard.FamilyTerminalANSI:
		return "terminal_ansi"
	case contentguard.FamilyPromptDelimiters:
		return "prompt_role_delimiters"
	case contentguard.FamilyCanary:
		return "prompt_canary"
	case contentguard.FamilyDangerousLinks:
		return "dangerous_links"
	case contentguard.FamilyNetworkEndpoints:
		return "network_endpoints"
	case contentguard.FamilyPIICandidates:
		return "pii_candidates"
	case contentguard.FamilyBase64Payloads:
		return "base64_payloads"
	default:
		return "contentguard"
	}
}

// isContentGuardDetectorName reports whether name is one of the content-safety
// observation detectors. Entry observations carry client request content only;
// these are exactly the kind of request-side signal those records exist to
// surface, alongside the credential/PII detectors.
func isContentGuardDetectorName(name string) bool {
	switch name {
	case "content_hidden", "terminal_ansi", "prompt_role_delimiters", "prompt_canary",
		"dangerous_links", "network_endpoints", "pii_candidates", "base64_payloads":
		return true
	}
	return false
}

// ContentGuardPoints returns the XIR hook points the observation detector for
// family reads. The plugin catalog declares the same list, so the XIR structure
// view and the observation filter agree.
func ContentGuardPoints(family contentguard.Family) []hook.Point {
	all := []hook.Point{
		hook.PointRequestSystem,
		hook.PointRequestMessage,
		hook.PointRequestToolDecl,
		hook.PointRequestToolCall,
		hook.PointRequestToolResult,
		hook.PointResponseOutput,
		hook.PointResponseReasoning,
		hook.PointResponseToolCall,
		hook.PointResponseToolResult,
	}
	switch family {
	case contentguard.FamilyHiddenText, contentguard.FamilyTerminalANSI:
		return append([]hook.Point(nil), all...)
	case contentguard.FamilyPromptDelimiters, contentguard.FamilyDangerousLinks,
		contentguard.FamilyNetworkEndpoints, contentguard.FamilyPIICandidates,
		contentguard.FamilyBase64Payloads:
		// System prompts are operator-owned context; scan message, tool and
		// output fields where untrusted content and generated output live.
		return append([]hook.Point(nil), all[1:]...)
	case contentguard.FamilyCanary:
		// The canary is planted in the system prompt by design and may be
		// mentioned in a tool declaration; exclude both so legitimate presence
		// is not reported as a leak. Conversation history, tool arguments,
		// tool results and every response field are included.
		return []hook.Point{
			hook.PointRequestMessage,
			hook.PointRequestToolCall,
			hook.PointRequestToolResult,
			hook.PointResponseOutput,
			hook.PointResponseReasoning,
			hook.PointResponseToolCall,
			hook.PointResponseToolResult,
		}
	default:
		return append([]hook.Point(nil), all...)
	}
}

// contentGuardDetector adapts one contentguard family to analyzer.Detector.
type contentGuardDetector struct {
	name     string
	version  string
	family   contentguard.Family
	points   map[hook.Point]bool
	detector *contentguard.Detector
}

// NewContentGuardDetector builds the observation detector for one family. The
// plugin factory in internal/detector calls this with the parsed plugin
// settings; DefaultDetectors uses the zero Options.
func NewContentGuardDetector(name string, family contentguard.Family, opts contentguard.Options) Detector {
	if name == "" {
		name = ContentGuardDetectorName(family)
	}
	points := make(map[hook.Point]bool)
	for _, p := range ContentGuardPoints(family) {
		points[p] = true
	}
	return &contentGuardDetector{
		name:     name,
		version:  "0.1.0",
		family:   family,
		points:   points,
		detector: contentguard.New(opts),
	}
}

func (d *contentGuardDetector) Name() string    { return d.name }
func (d *contentGuardDetector) Version() string { return d.version }

type guardMatchGroup struct {
	first      contentguard.Match
	count      int
	confidence float64
	severity   string
	metadata   map[string]string
}

func (d *contentGuardDetector) Detect(ctx context.Context, obs observe.TraceObservation) ([]observe.Finding, error) {
	if d == nil || d.detector == nil {
		return nil, nil
	}
	points := observationNodePoints(obs)
	var findings []observe.Finding
	for _, node := range allNodes(obs) {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		point := points[node.ID]
		if point == "" {
			point = fallbackObservationPoint(node)
		}
		if len(d.points) > 0 && !d.points[point] {
			continue
		}
		text := preferredObservationText(node)
		if text == "" {
			continue
		}
		matches := d.detector.ScanFamily(d.family, []byte(text))
		if len(matches) == 0 {
			continue
		}
		// One finding per (node, rule): a text with twenty zero-width
		// characters is one occurrence at one place, not twenty cards. The
		// count is kept in the description; the span is the first match.
		order := make([]string, 0, len(matches))
		groups := make(map[string]*guardMatchGroup, len(matches))
		for _, m := range matches {
			group := groups[m.Rule]
			if group == nil {
				group = &guardMatchGroup{
					first:      m,
					count:      1,
					confidence: m.Confidence,
					severity:   m.Severity,
					metadata:   m.Metadata,
				}
				groups[m.Rule] = group
				order = append(order, m.Rule)
				continue
			}
			group.count++
			if m.Start < group.first.Start {
				group.first = m
				group.metadata = m.Metadata
			}
			if m.Confidence > group.confidence {
				group.confidence = m.Confidence
			}
			if severityRank(observe.Severity(m.Severity)) > severityRank(observe.Severity(group.severity)) {
				group.severity = m.Severity
			}
		}
		for _, ruleName := range order {
			group := groups[ruleName]
			rule, ok := contentguard.RuleByName(ruleName)
			if !ok {
				continue
			}
			severity := group.severity
			if severity == "" {
				severity = rule.Severity
			}
			confidence := group.confidence
			if confidence <= 0 {
				confidence = rule.Confidence
			}
			title := rule.Title + ": " + ruleName
			description := guardDescription(rule, group)
			evidence := guardEvidence(text, group.first, rule)
			f := finding(obs.TraceID, rule.Category, observe.Severity(severity), confidence,
				title, description, node, evidence, d.name, d.version)
			f.Matched = matchedBytes(text, group.first.Start, group.first.End)
			if f.Metadata == nil {
				f.Metadata = map[string]any{}
			}
			f.Metadata["rule"] = ruleName
			f.Metadata["action"] = rule.Recommendation
			f.Metadata["owasp"] = strings.Join(rule.OWASP, ",")
			if group.count > 1 {
				f.Metadata["occurrences"] = group.count
			}
			findings = append(findings, f)
		}
	}
	return dedupeFindings(findings), nil
}

func guardDescription(rule contentguard.Rule, group *guardMatchGroup) string {
	var b strings.Builder
	b.WriteString(rule.Description)
	if group.metadata != nil {
		if decoded := group.metadata["decoded_rules"]; decoded != "" {
			fmt.Fprintf(&b, " Decoded rules: %s.", decoded)
		}
		if class := group.metadata["ip_class"]; class != "" {
			fmt.Fprintf(&b, " Address class: %s.", class)
		}
		if entropy := group.metadata["entropy"]; entropy != "" && rule.Name == "credential.high_entropy_candidate" {
			fmt.Fprintf(&b, " Shannon entropy: %s bits/byte.", entropy)
		}
	}
	if group.count > 1 {
		fmt.Fprintf(&b, " %d occurrences in this text.", group.count)
	}
	if rule.Recommendation != "" {
		fmt.Fprintf(&b, " Recommended action: %s.", rule.Recommendation)
	}
	return b.String()
}

// guardEvidence renders a bounded excerpt for one finding. Hidden/control text
// is escaped so it cannot act on a terminal or log viewer; secret-shaped
// candidates and canaries are redacted.
func guardEvidence(text string, m contentguard.Match, rule contentguard.Rule) string {
	if rule.Escape {
		return escapedExcerpt(text, m.Start, m.End)
	}
	if rule.Redact {
		return excerptRedacted(text, m.Start, m.End)
	}
	return excerptWindow(text, m.Start, m.End, 80)
}

// excerptWindow returns a short window around one match with visible ellipses.
func excerptWindow(text string, start, end, radius int) string {
	if start < 0 || end > len(text) || start >= end {
		return excerpt(text)
	}
	lo := start - radius
	if lo < 0 {
		lo = 0
	}
	hi := end + radius
	if hi > len(text) {
		hi = len(text)
	}
	for lo > 0 && !utf8.RuneStart(text[lo]) {
		lo--
	}
	for hi < len(text) && !utf8.RuneStart(text[hi]) {
		hi++
	}
	var b strings.Builder
	if lo > 0 {
		b.WriteString("…")
	}
	b.WriteString(text[lo:hi])
	if hi < len(text) {
		b.WriteString("…")
	}
	if b.Len() > excerptLimit {
		s := b.String()
		cut := excerptLimit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return s[:cut] + "…"
	}
	return strings.TrimSpace(b.String())
}

// escapedExcerpt renders a window with every non-printable rune escaped, so
// zero-width, Bidi, tag and escape characters are visible in the finding card
// without being rendered as terminal control or invisible text.
func escapedExcerpt(text string, start, end int) string {
	if start < 0 || end > len(text) || start >= end {
		return excerpt(text)
	}
	const radius = 40
	lo := start - radius
	if lo < 0 {
		lo = 0
	}
	hi := end + radius
	if hi > len(text) {
		hi = len(text)
	}
	for lo > 0 && !utf8.RuneStart(text[lo]) {
		lo--
	}
	for hi < len(text) && !utf8.RuneStart(text[hi]) {
		hi++
	}
	var b strings.Builder
	if lo > 0 {
		b.WriteString("…")
	}
	for _, r := range text[lo:hi] {
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if unicode.IsPrint(r) && !unicode.Is(unicode.Cf, r) {
				b.WriteRune(r)
			} else if r <= 0xFF {
				fmt.Fprintf(&b, `\x%02x`, r)
			} else if r <= 0xFFFF {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				fmt.Fprintf(&b, `\U%08x`, r)
			}
		}
	}
	if hi < len(text) {
		b.WriteString("…")
	}
	s := b.String()
	if len(s) > excerptLimit {
		cut := excerptLimit
		if cut < len(s) {
			s = s[:cut]
		}
	}
	return s
}

// locateContentGuard recomputes the span of a contentguard finding for the
// locate endpoint. Canary tokens are deployment-specific and unavailable to the
// read path, so a canary finding gets its anchor but no recomputed highlight.
func locateContentGuard(text string, finding observe.Finding) (int, int, bool) {
	rule := contentGuardRuleFromTitle(finding.Title)
	if rule == "" || rule == "prompt.canary" {
		return 0, 0, false
	}
	match, ok := contentguard.ScanRule([]byte(text), rule)
	if !ok {
		return 0, 0, false
	}
	return match.Start, match.End, true
}

func contentGuardRuleFromTitle(title string) string {
	i := strings.LastIndex(title, ": ")
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(title[i+2:])
}
