package contentguard

import (
	"bytes"
	"sort"
	"unicode/utf8"
)

// hiddenToken is one raw token from hidden.rl with its classification.
type hiddenToken struct {
	start, end int
	id         RuleID
}

func isInvisibleRule(id RuleID) bool {
	switch id {
	case RuleHiddenZeroWidth, RuleHiddenBidiControl, RuleHiddenUnicodeTag:
		return true
	}
	return false
}

func isTerminalRule(id RuleID) bool {
	return id == RuleTerminalANSICSI || id == RuleTerminalANSIOSC
}

// finishHidden groups the per-code-point tokens from hidden.rl into runs and
// ASCII-smuggling chains, applies the flag-emoji allowlist, and emits matches
// for one of the two families backed by the machine.
func (c *collector) finishHidden(family Family) []Match {
	if family == FamilyTerminalANSI {
		for _, raw := range c.raw {
			if isTerminalRule(raw.id) {
				c.appendRaw(raw.id, raw.start, raw.end, nil)
			}
		}
		return c.out
	}
	if family != FamilyHiddenText {
		return nil
	}

	// Sort all raw tokens by offset; the scanner normally emits in order, but
	// grouping must not depend on that.
	raw := append([]rawMatch(nil), c.raw...)
	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].start != raw[j].start {
			return raw[i].start < raw[j].start
		}
		return raw[i].end < raw[j].end
	})

	// Known flag emoji use a tag sequence after the black flag base; do not
	// report those as hidden payload. Only the three published subdivision
	// flags are allowed, so an attacker cannot use the prefix as a bypass.
	skip := make([]bool, len(raw))
	for i := 0; i < len(raw); {
		if raw[i].id != RuleHiddenUnicodeTag {
			i++
			continue
		}
		j := i + 1
		for j < len(raw) && raw[j].id == RuleHiddenUnicodeTag && raw[j].start == raw[j-1].end {
			j++
		}
		if isKnownFlagEmojiTagRun(c.src, raw[i].start, raw[j-1].end) {
			for k := i; k < j; k++ {
				skip[k] = true
			}
		}
		i = j
	}

	// Collect the remaining invisible tokens and merge contiguous ones into
	// runs. A tag run or zero-width run is reported as one span.
	var invis []hiddenToken
	var control []hiddenToken
	for i, tok := range raw {
		if skip[i] {
			continue
		}
		switch {
		case isInvisibleRule(tok.id):
			invis = append(invis, hiddenToken{start: tok.start, end: tok.end, id: tok.id})
		case tok.id == RuleHiddenControlChar:
			control = append(control, hiddenToken{start: tok.start, end: tok.end, id: tok.id})
		}
	}

	var runs []hiddenToken
	for _, tok := range invis {
		if n := len(runs); n > 0 && tok.start == runs[n-1].end {
			runs[n-1].end = tok.end
			continue
		}
		runs = append(runs, hiddenToken{start: tok.start, end: tok.end})
	}

	// A run of invisible characters sandwiched between printable ASCII is an
	// ASCII-smuggling chain. Adjacent qualified runs separated only by
	// printable ASCII are merged into one chain so `i<zw>g<zw>n` is one finding.
	type smuggleChain struct {
		start, end int
		// run index range [first, last] in runs
		first, last int
	}
	var chains []smuggleChain
	for i, run := range runs {
		leftOK := run.start > 0 && isPrintableASCII(c.src[run.start-1])
		rightOK := run.end < len(c.src) && isPrintableASCII(c.src[run.end])
		if !leftOK || !rightOK {
			continue
		}
		if n := len(chains); n > 0 {
			prev := chains[n-1]
			if prev.last == i-1 && allPrintableASCII(c.src[runs[i-1].end:run.start]) {
				// The gap between the previous run and this run is printable
				// ASCII (non-empty because runs are merged only when
				// contiguous). Fold the two into one chain.
				chains[n-1].end = run.end + 1
				chains[n-1].last = i
				continue
			}
		}
		chains = append(chains, smuggleChain{
			start: run.start - 1,
			end:   run.end + 1,
			first: i,
			last:  i,
		})
	}

	if !c.det.disabled[ruleTable[RuleHiddenASCIISmuggling].Name] {
		for _, chain := range chains {
			c.out = append(c.out, Match{
				Start:      chain.start,
				End:        chain.end,
				Rule:       ruleTable[RuleHiddenASCIISmuggling].Name,
				Confidence: ruleTable[RuleHiddenASCIISmuggling].Confidence,
				Severity:   ruleTable[RuleHiddenASCIISmuggling].Severity,
			})
		}
	}
	// If the smuggling rule is enabled, its chain replaces the per-character
	// findings inside the chain; otherwise keep the individual hidden findings
	// so disabling one rule cannot silently hide the content.
	suppressInChain := func(start, end int) bool {
		if c.det.disabled[ruleTable[RuleHiddenASCIISmuggling].Name] {
			return false
		}
		for _, chain := range chains {
			if start >= chain.start && end <= chain.end {
				return true
			}
		}
		return false
	}

	// Report the remaining invisible tokens grouped by contiguous same-rule
	// runs. Cropping to the invisible bytes keeps the span precise even when a
	// smuggled chain was not emitted.
	for i := 0; i < len(invis); {
		tok := invis[i]
		if suppressInChain(tok.start, tok.end) {
			i++
			continue
		}
		j := i + 1
		end := tok.end
		for j < len(invis) && invis[j].id == tok.id && invis[j].start == end {
			end = invis[j].end
			j++
		}
		if suppressInChain(tok.start, end) {
			i = j
			continue
		}
		c.appendRaw(tok.id, tok.start, end, nil)
		i = j
	}
	// Control characters are reported as contiguous runs as well: a binary
	// payload or a forged control sequence should not produce one finding per
	// byte.
	for i := 0; i < len(control); {
		tok := control[i]
		end := tok.end
		j := i + 1
		for j < len(control) && control[j].start == end {
			end = control[j].end
			j++
		}
		c.appendRaw(tok.id, tok.start, end, nil)
		i = j
	}
	return c.out
}

// allPrintableASCII reports whether src is non-empty and every byte is
// printable non-space ASCII. An empty gap between contiguous runs is handled by
// the caller (runs only merge when contiguous), so an empty slice here means
// the two runs were adjacent and must not be treated as a separate chain.
func allPrintableASCII(src []byte) bool {
	if len(src) == 0 {
		return false
	}
	for _, b := range src {
		if !isPrintableASCII(b) {
			return false
		}
	}
	return true
}

// flagEmojiBase is U+1F3F4 BLACK FLAG, the base of the tag-sequence
// subdivision flags (England, Scotland, Wales).
var flagEmojiBase = []byte{0xF0, 0x9F, 0x8F, 0xB4}

// knownFlagEmojiTags are the tag-letter sequences (plus the cancel tag
// U+E007F) for gbeng, gbsct and gbwls, each rendered as 4-byte UTF-8.
var knownFlagEmojiTags = func() [][]byte {
	var out [][]byte
	for _, name := range []string{"gbeng", "gbsct", "gbwls"} {
		var seq []byte
		for _, r := range name {
			seq = utf8.AppendRune(seq, 0xE0000+rune(r))
		}
		seq = utf8.AppendRune(seq, 0xE007F) // cancel tag
		out = append(out, seq)
	}
	return out
}()

// isKnownFlagEmojiTagRun reports whether the tag run at [start,end) is exactly
// the tag payload of a known subdivision flag immediately after U+1F3F4.
func isKnownFlagEmojiTagRun(src []byte, start, end int) bool {
	if start < len(flagEmojiBase) || !bytes.Equal(src[start-len(flagEmojiBase):start], flagEmojiBase) {
		return false
	}
	run := src[start:end]
	for _, seq := range knownFlagEmojiTags {
		if bytes.Equal(run, seq) {
			return true
		}
	}
	return false
}
