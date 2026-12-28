package analyzer

import (
	"regexp"
	"strings"

	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/secretmask"
)

// The locate half of the analyzer: a finding says what was wrong and in which
// node, but not which bytes inside that node proved it. The stored excerpt is
// redacted for personal data and the offsets belong to one text view, so the
// match is recomputed on demand from the same observation and returned as the
// exact text the reader should see highlighted.
//
// Findings are not changed by this: the findings table keeps its redacted
// excerpt and carries no match column. The value is returned to an
// authenticated Monitor session for the length of one read, which is the same
// content the trace view already shows.
type FindingMatch struct {
	NodeID   string
	NodePath string
	View     string
	Start    int
	End      int
	Text     string
}

// nodeTextViews is the same view list the detectors scan, with the label the
// locate response reports. observe.NodeTexts returns text, arguments, raw and
// json in this order.
var nodeTextViews = [...]string{"text", "arguments", "raw", "json"}

// The shell detector reuses the credential_leak category for a command that
// reads a credential file, so the detector name is what tells the two apart.
var dangerousShellDetectorName = DangerousShellDetector{}.Name()

// LocateFinding finds the bytes one finding was proven by. It reports false for
// a finding whose category has no single span - a safety block or a tool error
// is a whole-node judgement - and for a node the current parse no longer has.
func LocateFinding(obs observe.TraceObservation, finding observe.Finding) (FindingMatch, bool) {
	// A finding outlives the parser that produced it (the observation engine can
	// change between reparse runs), so a stored node ID may no longer exist.
	// Prefer the exact node; when it is gone, search the current parse for the
	// same evidence instead of answering with an empty location.
	node := findNodeByID(obs, finding.NodeID)
	candidates := []observe.SemanticNode{node}
	if node.ID == "" {
		candidates = allNodes(obs)
	}
	for _, candidate := range candidates {
		if candidate.ID == "" {
			continue
		}
		texts := nodeTexts(candidate)
		for index, text := range texts {
			if text == "" {
				continue
			}
			start, end, ok := locateInText(text, finding)
			if !ok {
				continue
			}
			view := "text"
			if index < len(nodeTextViews) {
				view = nodeTextViews[index]
			}
			return FindingMatch{
				NodeID:   candidate.ID,
				NodePath: candidate.Path,
				View:     view,
				Start:    start,
				End:      end,
				Text:     text[start:end],
			}, true
		}
	}
	return FindingMatch{}, false
}

func locateInText(text string, finding observe.Finding) (int, int, bool) {
	switch finding.Category {
	case "pii_leak":
		return locatePII(text, finding)
	case "credential_leak":
		if finding.Detector == dangerousShellDetectorName {
			return locateLiteral(text, ".ssh/id_rsa", ".aws/credentials", "security find-generic-password", "env | curl")
		}
		return locateCredential(text, finding)
	case "filesystem_destructive_operation":
		if loc := destructiveRMPattern.FindStringIndex(strings.ToLower(text)); loc != nil {
			return loc[0], loc[1], true
		}
		return locateLiteral(text, "sudo rm", "mkfs", "diskutil erase", "dd if=")
	case "dangerous_command":
		return locateLiteral(text, "chmod -r 777", "chown -r", "nc -e", "bash -i")
	case "unsafe_code_execution":
		if loc := shellPipePattern.FindStringIndex(text); loc != nil {
			return loc[0], loc[1], true
		}
		return locateLiteral(text, "| sh", "| bash")
	case "hidden_content", "terminal_escape", "prompt_injection", "canary_leak",
		"dangerous_link", "network_endpoint", "pii_candidate", "encoded_payload",
		"credential_candidate":
		return locateContentGuard(text, finding)
	}
	return 0, 0, false
}

func locatePII(text string, finding observe.Finding) (int, int, bool) {
	kind := strings.TrimPrefix(strings.TrimSpace(finding.Title), "Personal data: ")
	kind = strings.TrimSpace(kind)
	for _, match := range secretmask.Scan([]byte(text)) {
		rule, ok := match.Rule()
		if !ok || !rule.Kind.PII() || !match.Maskable() {
			continue
		}
		if kind != "" && rule.Kind.String() != kind {
			continue
		}
		return match.Start, match.End, true
	}
	return 0, 0, false
}

// locateCredential recomputes the credential span with the same compiled DFA
// the detector uses, so the highlighted bytes are exactly what the finding was
// proven by. The finding title carries the rule, and one node can hold several
// credentials, so the first match for that rule wins; a credentialed URL
// surfaces through the DSN userinfo-password rule rather than a separate URL
// regex.
func locateCredential(text string, finding observe.Finding) (int, int, bool) {
	ruleName := strings.TrimSpace(strings.TrimPrefix(finding.Title, "Credential: "))
	for _, match := range secretmask.Scan([]byte(text)) {
		rule, ok := match.Rule()
		if !ok || rule.Kind.PII() || !match.Maskable() {
			continue
		}
		if ruleName != "" && rule.Name != ruleName {
			continue
		}
		return match.Start, match.End, true
	}
	return 0, 0, false
}

var shellPipePattern = regexp.MustCompile(`(?i)(curl|wget)[^\n|]*\|\s*(sh|bash)`)

// locateLiteral returns the first of the lower-case literals found in text.
// The offsets are byte offsets; the literals are ASCII, so lowering the text
// cannot change the prefix length for the languages this console records.
func locateLiteral(text string, literals ...string) (int, int, bool) {
	lower := strings.ToLower(text)
	for _, literal := range literals {
		if index := strings.Index(lower, literal); index >= 0 {
			return index, index + len(literal), true
		}
	}
	return 0, 0, false
}
