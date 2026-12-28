// Code generated from hidden.rl by ragel. DO NOT EDIT.
//
// Regenerate with:
//
//	go generate ./pkg/contentguard/...
//
// Source of truth: pkg/contentguard/hidden.rl
//
// Hidden text and terminal control sequences. The machine works on UTF-8 bytes
// directly so one pass covers non-ASCII format characters without decoding
// runes. Every alternative is a fixed byte sequence or a bounded regular shape,
// which is what makes the compile-time DFA both fast and free of backtracking.
//
// The machine emits one token per code point/sequence; grouping runs (for
// example a whole tag-payload run or an ASCII-smuggling chain), the flag-emoji
// allowlist and suppression of individual characters inside a smuggling chain
// are native post-processing in hidden.go. Keeping those out of the state
// table is why this machine stays small (a few hundred states instead of the
// six-figure line count a `+`-over-alternatives pattern produced).

package contentguard

%%{
machine hidden;

# Zero-width / format characters:
#   U+200B ZERO WIDTH SPACE      E2 80 8B
#   U+200C ZERO WIDTH NON-JOINER E2 80 8C
#   U+200D ZERO WIDTH JOINER     E2 80 8D
#   U+2060 WORD JOINER           E2 81 A0
#   U+FEFF BOM / ZWNBSP          EF BB BF
zw = 0xE2 0x80 (0x8B..0x8D) | 0xE2 0x81 0xA0 | 0xEF 0xBB 0xBF;

# Bidirectional controls:
#   U+200E LRM / U+200F RLM       E2 80 8E-8F
#   U+202A..U+202E LRE/RLE/PDF/LRO/RLO  E2 80 AA-AE
#   U+2066..U+2069 LRI/RLI/FSI/PDI      E2 81 A6-A9
#   U+061C ARABIC LETTER MARK     D8 9C
bidi = 0xE2 0x80 (0x8E..0x8F) | 0xE2 0x80 (0xAA..0xAE) | 0xE2 0x81 (0xA6..0xA9) | 0xD8 0x9C;

# Unicode Tags block U+E0000..U+E007F:
#   U+E0000 = F3 A0 80 80, U+E007F = F3 A0 81 BF.
tag = 0xF3 0xA0 (0x80..0x81) (0x80..0xBF);

# C0 controls excluding TAB/LF/CR, DEL, and the C1 range encoded in UTF-8
# (U+0080..U+009F = C2 80..9F). ESC (0x1B) is included here; a valid CSI/OSC
# sequence is longer and therefore wins the longest-match rule.
ctrl = (0x00..0x08) | (0x0B..0x0C) | (0x0E..0x1F) | 0x7F | 0xC2 (0x80..0x9F);

# ANSI CSI: ESC [ parameter-bytes* intermediate-bytes* final-byte.
#   parameter bytes 0x30..0x3F, intermediate 0x20..0x2F, final 0x40..0x7E.
csi = 0x1B 0x5B (0x30..0x3F)* (0x20..0x2F)* (0x40..0x7E);

# ANSI OSC: ESC ] payload (BEL | ESC \) . The unterminated alternative makes a
# truncated OSC visible too; for a terminated sequence the longer pattern wins.
osc_body = (0x00..0xFF) - 0x07 - 0x1B;
osc = 0x1B 0x5D osc_body* (0x07 | 0x1B 0x5C);
osc_open = 0x1B 0x5D osc_body*;

main := |*
    csi      => { sink.emit(RuleTerminalANSICSI, ts, te) };
    osc      => { sink.emit(RuleTerminalANSIOSC, ts, te) };
    osc_open => { sink.emit(RuleTerminalANSIOSC, ts, te) };
    tag      => { sink.emit(RuleHiddenUnicodeTag, ts, te) };
    bidi     => { sink.emit(RuleHiddenBidiControl, ts, te) };
    zw       => { sink.emit(RuleHiddenZeroWidth, ts, te) };
    ctrl     => { sink.emit(RuleHiddenControlChar, ts, te) };
    any;
*|;
}%%

%% write data;

// scanHiddenDFA runs the hidden-character and terminal-escape machine over
// data, appending raw candidates to sink. Grouping, allowlists and reporting
// checks live in hidden.go.
func scanHiddenDFA(data []byte, sink *collector) {
	cs, p, pe, eof := 0, 0, len(data), len(data)
	ts, te, act := 0, 0, 0
	_ = act
	_ = te
	%% write init;
	%% write exec;
	_ = cs
	_ = p
	_ = pe
	_ = eof
	_ = ts
}
