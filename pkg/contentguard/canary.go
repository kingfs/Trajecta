package contentguard

import (
	"bytes"
	"strconv"
)

// scanCanary finds exact, case-sensitive canary tokens. A canary is configured
// at deployment time, so it cannot be compiled into the static Ragel tables;
// bytes.Index is the linear-time literal matcher for this dynamic rule. The
// token itself is never put in the metadata or the finding title.
func (d *Detector) scanCanary(src []byte) []Match {
	if d == nil || len(src) == 0 || len(d.opts.CanaryTokens) == 0 {
		return nil
	}
	if d.disabled[ruleTable[RulePromptCanary].Name] {
		return nil
	}
	rule := ruleTable[RulePromptCanary].Rule
	var matches []Match
	for index, token := range d.opts.CanaryTokens {
		needle := []byte(token)
		for from := 0; from < len(src); {
			i := bytes.Index(src[from:], needle)
			if i < 0 {
				break
			}
			start := from + i
			end := start + len(needle)
			matches = append(matches, Match{
				Start:      start,
				End:        end,
				Rule:       rule.Name,
				Confidence: rule.Confidence,
				Severity:   rule.Severity,
				Metadata:   map[string]string{"token_index": strconv.Itoa(index + 1)},
			})
			// Advance past this occurrence; overlapping tokens are reported by
			// their own loop iteration if their span differs.
			from = end
		}
	}
	sortMatches(matches)
	return dedupeMatches(matches)
}
