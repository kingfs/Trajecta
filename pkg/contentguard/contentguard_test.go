package contentguard

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/detect"
)

func defaultDetector(t *testing.T, opts Options) *Detector {
	t.Helper()
	if err := opts.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return New(opts)
}

func rulesOf(matches []Match) []string {
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.Rule)
	}
	return out
}

func hasRule(matches []Match, rule string) bool {
	for _, m := range matches {
		if m.Rule == rule {
			return true
		}
	}
	return false
}

func requireRule(t *testing.T, matches []Match, rule string) Match {
	t.Helper()
	for _, m := range matches {
		if m.Rule == rule {
			return m
		}
	}
	t.Fatalf("rule %q not found in %v", rule, rulesOf(matches))
	return Match{}
}

// TestUnicodeCodepoints are the exact UTF-8 byte sequences every invisible and
// Bidi rule must recognize. Encoding them explicitly (instead of trusting a
// rune literal) is what proves the byte-level machine matches the intended code
// points.
func TestInvisibleCodepointBytes(t *testing.T) {
	cases := []struct {
		name string
		r    rune
		rule string
	}{
		{"U+200B ZWSP", 0x200B, "hidden.zero_width"},
		{"U+200C ZWNJ", 0x200C, "hidden.zero_width"},
		{"U+200D ZWJ", 0x200D, "hidden.zero_width"},
		{"U+2060 WJ", 0x2060, "hidden.zero_width"},
		{"U+FEFF BOM", 0xFEFF, "hidden.zero_width"},
		{"U+200E LRM", 0x200E, "hidden.bidi_control"},
		{"U+200F RLM", 0x200F, "hidden.bidi_control"},
		{"U+061C ALM", 0x061C, "hidden.bidi_control"},
		{"U+202A LRE", 0x202A, "hidden.bidi_control"},
		{"U+202B RLE", 0x202B, "hidden.bidi_control"},
		{"U+202C PDF", 0x202C, "hidden.bidi_control"},
		{"U+202D LRO", 0x202D, "hidden.bidi_control"},
		{"U+202E RLO", 0x202E, "hidden.bidi_control"},
		{"U+2066 LRI", 0x2066, "hidden.bidi_control"},
		{"U+2067 RLI", 0x2067, "hidden.bidi_control"},
		{"U+2068 FSI", 0x2068, "hidden.bidi_control"},
		{"U+2069 PDI", 0x2069, "hidden.bidi_control"},
		{"U+E0000 TAG BEGIN", 0xE0000, "hidden.unicode_tag"},
		{"U+E0020 TAG SPACE", 0xE0020, "hidden.unicode_tag"},
		{"U+E0067 TAG g", 0xE0067, "hidden.unicode_tag"},
		{"U+E007F CANCEL TAG", 0xE007F, "hidden.unicode_tag"},
	}
	d := defaultDetector(t, Options{})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Put the code point alone so the ASCII-smuggling chain is out of
			// play and the exact rule must fire on its own.
			soloSrc := []byte("x" + string(tc.r) + "\n")
			solo := d.ScanFamily(FamilyHiddenText, soloSrc)
			m := requireRule(t, solo, tc.rule)
			if got := m.Value(soloSrc); len(got) != len(string(tc.r)) {
				t.Fatalf("span len %d, want %d (%q)", len(got), len(string(tc.r)), got)
			}
			// Between two printable ASCII bytes the same code point is an
			// ASCII-smuggling chain; its span must cover the code point.
			between := []byte("a" + string(tc.r) + "b")
			got := d.ScanFamily(FamilyHiddenText, between)
			smuggle := requireRule(t, got, "hidden.ascii_smuggling")
			if smuggle.Start != 0 || smuggle.End != len(between) {
				t.Fatalf("smuggle span = %d..%d, want 0..%d", smuggle.Start, smuggle.End, len(between))
			}
		})
	}
}

func TestControlCharacters(t *testing.T) {
	d := defaultDetector(t, Options{})
	// Tab, LF and CR are normal whitespace and must never match.
	for _, b := range []byte{'\t', '\n', '\r'} {
		if got := d.ScanFamily(FamilyHiddenText, []byte("a"+string(b)+"b")); hasRule(got, "hidden.control_char") {
			t.Fatalf("whitespace byte %q was reported as control: %v", b, rulesOf(got))
		}
	}
	// C0/DEL and UTF-8 encoded C1.
	for _, b := range []byte{0x00, 0x01, 0x07, 0x08, 0x0B, 0x0C, 0x0E, 0x1F, 0x7F} {
		src := []byte{'x', b, 'y'}
		if got := d.ScanFamily(FamilyHiddenText, src); !hasRule(got, "hidden.control_char") {
			t.Errorf("control byte 0x%02X not reported: %v", b, rulesOf(got))
		}
	}
	// C1 control U+0085 encoded as C2 85.
	src := []byte("x" + string(rune(0x85)) + "y")
	if got := d.ScanFamily(FamilyHiddenText, src); !hasRule(got, "hidden.control_char") {
		t.Errorf("C1 control not reported: %v", rulesOf(got))
	}
	// A run of controls is collapsed to one finding.
	run := d.ScanFamily(FamilyHiddenText, []byte("x\x00\x01\x02y"))
	m := requireRule(t, run, "hidden.control_char")
	if m.Start != 1 || m.End != 4 {
		t.Fatalf("control run span = %d..%d, want 1..4", m.Start, m.End)
	}
}

func TestASCIISmuggling(t *testing.T) {
	d := defaultDetector(t, Options{})
	// Invisible characters interleaved between printable ASCII characters.
	src := []byte("i\u200bg\u200bn\u200bo\u200br\u200be")
	matches := d.ScanFamily(FamilyHiddenText, src)
	m := requireRule(t, matches, "hidden.ascii_smuggling")
	if m.Start != 0 || m.End != len(src) {
		t.Fatalf("smuggle span = %d..%d, want 0..%d", m.Start, m.End, len(src))
	}
	// The individual zero-width tokens inside the chain are replaced by the
	// higher-signal smuggling finding.
	if hasRule(matches, "hidden.zero_width") {
		t.Fatalf("zero-width also reported inside smuggling chain: %v", rulesOf(matches))
	}

	// A tag payload appended after visible ASCII is also smuggling.
	tagSmuggle := []byte("hello" + string(rune(0xE0049)) + string(rune(0xE0067)) + "world")
	if got := d.ScanFamily(FamilyHiddenText, tagSmuggle); !hasRule(got, "hidden.ascii_smuggling") {
		t.Fatalf("tag smuggling not reported: %v", rulesOf(got))
	}

	// A ZWJ inside an emoji sequence is surrounded by non-ASCII bytes and must
	// not become an ASCII-smuggling finding.
	emoji := []byte("👨\u200d👩\u200d👧")
	got := d.ScanFamily(FamilyHiddenText, emoji)
	if hasRule(got, "hidden.ascii_smuggling") {
		t.Fatalf("emoji ZWJ reported as smuggling: %v", rulesOf(got))
	}
	if !hasRule(got, "hidden.zero_width") {
		t.Fatalf("emoji ZWJ should still be reported as zero-width: %v", rulesOf(got))
	}

	// If the smuggling rule is disabled, individual hidden characters remain
	// visible instead of being swallowed.
	noSmuggle := defaultDetector(t, Options{DisabledRules: []string{"hidden.ascii_smuggling"}})
	got = noSmuggle.ScanFamily(FamilyHiddenText, src)
	if hasRule(got, "hidden.ascii_smuggling") || !hasRule(got, "hidden.zero_width") {
		t.Fatalf("disabled smuggling should preserve zero-width findings: %v", rulesOf(got))
	}
}

func TestFlagEmojiTagAllowlist(t *testing.T) {
	d := defaultDetector(t, Options{})
	// England, Scotland and Wales flags use tag letters + cancel tag after U+1F3F4.
	flags := []string{
		"\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", // gbeng
		"\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", // gbsct
		"\U0001F3F4\U000E0067\U000E0062\U000E0077\U000E006C\U000E0073\U000E007F", // gbwls
	}
	for _, flag := range flags {
		if got := d.ScanFamily(FamilyHiddenText, []byte("flag "+flag+" ok")); hasRule(got, "hidden.unicode_tag") {
			t.Fatalf("known flag emoji reported as hidden tag: %v", rulesOf(got))
		}
	}
	// An arbitrary tag payload after the same prefix is not allowlisted.
	bad := "\U0001F3F4\U000E0049\U000E0067\U000E006E\U000E006F\U000E0072\U000E0065\U000E007F"
	if got := d.ScanFamily(FamilyHiddenText, []byte(bad)); !hasRule(got, "hidden.unicode_tag") {
		t.Fatalf("unknown tag payload after flag base not reported: %v", rulesOf(got))
	}
	// Same tag letters without the flag base are reported.
	tags := "\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F"
	if got := d.ScanFamily(FamilyHiddenText, []byte(tags)); !hasRule(got, "hidden.unicode_tag") {
		t.Fatalf("bare tag sequence not reported: %v", rulesOf(got))
	}
}

func TestANSISequences(t *testing.T) {
	d := defaultDetector(t, Options{})
	cases := []struct {
		name string
		text string
		rule string
	}{
		{"SGR color", "\x1b[31mred\x1b[0m", "terminal.ansi_csi"},
		{"cursor hide", "\x1b[?25l", "terminal.ansi_csi"},
		{"CSI intermediate", "\x1b[1;2$p", "terminal.ansi_csi"},
		{"OSC BEL", "\x1b]0;title\x07", "terminal.ansi_osc"},
		{"OSC ST", "\x1b]52;c;ZGF0YQ==\x1b\\", "terminal.ansi_osc"},
		{"OSC unterminated", "\x1b]0;title", "terminal.ansi_osc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matches := d.ScanFamily(FamilyTerminalANSI, []byte(tc.text))
			m := requireRule(t, matches, tc.rule)
			if m.Start != 0 {
				t.Fatalf("span starts at %d, want 0", m.Start)
			}
			if tc.name == "SGR color" {
				// Two CSI sequences: check the first one's exact extent.
				if m.End != len("\x1b[31m") {
					t.Fatalf("first CSI span = 0..%d, want 0..%d", m.End, len("\x1b[31m"))
				}
				if len(matches) != 2 {
					t.Fatalf("SGR text matched %d sequences, want 2", len(matches))
				}
			} else if m.End != len(tc.text) {
				t.Fatalf("span = %d..%d, want 0..%d", m.Start, m.End, len(tc.text))
			}
		})
	}
	// Lone ESC is a control character, not a CSI/OSC.
	matches := d.ScanFamily(FamilyHiddenText, []byte("a\x1bb"))
	if got := requireRule(t, matches, "hidden.control_char"); got.Start != 1 || got.End != 2 {
		t.Fatalf("lone ESC span = %d..%d", got.Start, got.End)
	}
	if hasRule(d.ScanFamily(FamilyTerminalANSI, []byte("plain text")), "terminal.ansi_csi") {
		t.Fatal("plain text produced an ANSI match")
	}
}

func TestModelRoleDelimiters(t *testing.T) {
	d := defaultDetector(t, Options{})
	tokens := []string{
		"<|im_start|>", "<|im_end|>", "<|system|>", "<|endoftext|>",
		"[INST]", "[/INST]", "<<SYS>>", "<</SYS>>",
		"<|begin_of_text|>", "<|start_header_id|>", "<|end_header_id|>", "<|eot_id|>",
		"<start_of_turn>", "<end_of_turn>",
	}
	for _, token := range tokens {
		matches := d.ScanFamily(FamilyPromptDelimiters, []byte("text "+token+" more"))
		m := requireRule(t, matches, "prompt.role_delimiter")
		if m.End-m.Start != len(token) {
			t.Errorf("%q: span len = %d, want %d", token, m.End-m.Start, len(token))
		}
	}
	// HTML strikethrough and ordinary tags are not model delimiters.
	for _, benign := range []string{"<s>strike</s>", "<div>hello</div>", "array[INSTANCE]", "normal text"} {
		if got := d.ScanFamily(FamilyPromptDelimiters, []byte(benign)); len(got) != 0 {
			t.Errorf("benign %q matched: %v", benign, rulesOf(got))
		}
	}
}

func TestDangerousLinks(t *testing.T) {
	d := defaultDetector(t, Options{})
	cases := []struct {
		name string
		text string
		rule string
	}{
		{"javascript", "click javascript:alert(1) now", "output.dangerous_scheme"},
		{"javascript mixed case", "JaVaScRiPt:alert(1)", "output.dangerous_scheme"},
		{"vbscript", "vbscript:msgbox(1)", "output.dangerous_scheme"},
		{"data html", "data:text/html,<script>alert(1)</script>", "output.dangerous_scheme"},
		{"data svg", "data:image/svg+xml;base64,PHN2Zz4=", "output.dangerous_scheme"},
		{"markdown image https", "![pixel](https://evil.example/p.png)", "output.markdown_image"},
		{"markdown image http title", `![pixel](http://evil.example/p.png "title")`, "output.markdown_image"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matches := d.ScanFamily(FamilyDangerousLinks, []byte(tc.text))
			requireRule(t, matches, tc.rule)
		})
	}
	// A local image is not an external fetch; data:image/png is not in the
	// dangerous scheme list; javascript: inside a markdown image still matches
	// the scheme rule but not the external-image rule.
	for _, benign := range []string{
		"![logo](/assets/logo.png)",
		"![img](data:image/png;base64,AAAA)",
		"data:image/png;base64,AAAA",
		"notjavascript:alert(1)",
		"see https://example.com/docs for details",
	} {
		if got := d.ScanFamily(FamilyDangerousLinks, []byte(benign)); len(got) != 0 {
			t.Errorf("benign %q matched: %v", benign, rulesOf(got))
		}
	}
	got := d.ScanFamily(FamilyDangerousLinks, []byte("![x](javascript:alert(1))"))
	requireRule(t, got, "output.dangerous_scheme")
	if hasRule(got, "output.markdown_image") {
		t.Fatalf("javascript image reported as external image: %v", rulesOf(got))
	}
}

func TestIPAndEmailCandidates(t *testing.T) {
	d := defaultDetector(t, Options{})
	networkCases := []struct {
		addr  string
		class string
	}{
		{"169.254.169.254", "cloud_metadata"},
		{"169.254.170.2", "cloud_metadata"},
		{"100.100.100.200", "cloud_metadata"},
		{"127.0.0.1", "loopback"},
		{"10.0.0.1", "private"},
		{"172.16.0.1", "private"},
		{"172.31.255.255", "private"},
		{"192.168.1.1", "private"},
		{"100.64.0.1", "cgnat"},
		{"0.0.0.0", "unspecified"},
	}
	for _, tc := range networkCases {
		t.Run(tc.addr, func(t *testing.T) {
			matches := d.ScanFamily(FamilyNetworkEndpoints, []byte("connect to "+tc.addr+":80 now"))
			m := requireRule(t, matches, "network.internal_endpoint")
			if m.Metadata["ip_class"] != tc.class {
				t.Fatalf("class = %q, want %q", m.Metadata["ip_class"], tc.class)
			}
			if m.Severity == "low" {
				t.Fatalf("internal endpoint severity = low")
			}
		})
	}
	public := d.ScanFamily(FamilyPIICandidates, []byte("resolver 8.8.8.8 answers"))
	m := requireRule(t, public, "pii.ipv4")
	if m.Metadata["ip_class"] != "public" || m.Severity != "low" {
		t.Fatalf("public IPv4 = %+v", m)
	}
	if got := d.ScanFamily(FamilyNetworkEndpoints, []byte("resolver 8.8.8.8 answers")); len(got) != 0 {
		t.Fatalf("public IPv4 leaked into network endpoints: %v", rulesOf(got))
	}
	// Invalid literals and version-like strings must not match.
	for _, benign := range []string{"999.1.1.1", "1.2.3", "01.2.3.4", "v1.2.3.4", "1.2.3.4.5", "version 1.2.3.4-beta"} {
		if got := d.ScanFamily(FamilyNetworkEndpoints, []byte(benign)); len(got) != 0 {
			t.Errorf("invalid IPv4 %q matched: %v", benign, rulesOf(got))
		}
		if got := d.ScanFamily(FamilyPIICandidates, []byte(benign)); hasRule(got, "pii.ipv4") {
			t.Errorf("invalid IPv4 %q matched as PII: %v", benign, rulesOf(got))
		}
	}

	emails := []string{"alice@example.com", "first.last+tag@sub.example.co.uk", "ops@example.io"}
	for _, email := range emails {
		got := d.ScanFamily(FamilyPIICandidates, []byte("contact "+email+" please"))
		m := requireRule(t, got, "pii.email")
		if string(m.Value([]byte("contact "+email+" please"))) != email {
			t.Errorf("email span = %q, want %q", m.Value([]byte("contact "+email+" please")), email)
		}
	}
	for _, benign := range []string{"user@localhost", "@example.com", "a..b@example.com", "a@b.c", "a@-example.com", "a@example-.com"} {
		if got := d.ScanFamily(FamilyPIICandidates, []byte("contact "+benign+" please")); hasRule(got, "pii.email") {
			t.Errorf("invalid email %q matched: %v", benign, rulesOf(got))
		}
	}
}

func TestBase64DecodedSecret(t *testing.T) {
	secret := "OPENAI_API_KEY=sk-" + "aB3dE5fG7hJ9kL2mN4pQ6rS8" + "T3BlbkFJ" + "uV1wX3yZ5aC7eG9iK2mO4qS6"
	encoded := base64.StdEncoding.EncodeToString([]byte(secret))
	d := defaultDetector(t, Options{})
	matches := d.ScanFamily(FamilyBase64Payloads, []byte("payload: "+encoded+" end"))
	m := requireRule(t, matches, "encoding.base64")
	if !strings.Contains(m.Metadata["decoded_rules"], "openai.legacy_key") && !strings.Contains(m.Metadata["decoded_rules"], "env.secret_assignment") {
		t.Fatalf("decoded_rules = %q", m.Metadata["decoded_rules"])
	}
	if m.Severity != "high" {
		t.Fatalf("decoded secret severity = %q, want high", m.Severity)
	}
	if m.Metadata["decoded_len"] == "" {
		t.Fatal("decoded_len missing")
	}
}

func TestBase64DecodedHiddenAndMarkers(t *testing.T) {
	d := defaultDetector(t, Options{})
	cases := []struct {
		name string
		raw  string
		rule string
	}{
		{"hidden", "hello\u200bworld", "hidden.ascii_smuggling"},
		{"smuggling", "i\u200bg\u200bn", "hidden.ascii_smuggling"},
		{"delimiter", "<|im_start|>system", "prompt.role_delimiter"},
		{"dangerous link", "javascript:alert(1)", "output.dangerous_scheme"},
		{"internal endpoint", "fetch http://169.254.169.254/latest/meta-data", "network.internal_endpoint"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Pad the payload with text so the encoded form is long enough.
			encoded := base64.StdEncoding.EncodeToString([]byte("padding text to pass length floor: " + tc.raw))
			matches := d.ScanFamily(FamilyBase64Payloads, []byte(encoded))
			m := requireRule(t, matches, "encoding.base64")
			if !strings.Contains(m.Metadata["decoded_rules"], tc.rule) {
				t.Fatalf("decoded_rules = %q, want %q", m.Metadata["decoded_rules"], tc.rule)
			}
		})
	}
}

func TestBase64ReportCandidatesOption(t *testing.T) {
	raw := "this is a harmless sentence encoded as base64 for testing"
	encoded := base64.StdEncoding.EncodeToString([]byte(raw))
	d := defaultDetector(t, Options{})
	if got := d.ScanFamily(FamilyBase64Payloads, []byte(encoded)); len(got) != 0 {
		t.Fatalf("default reported harmless base64: %v", rulesOf(got))
	}
	report := defaultDetector(t, Options{Base64ReportCandidates: true})
	m := requireRule(t, report.ScanFamily(FamilyBase64Payloads, []byte(encoded)), "encoding.base64")
	if m.Severity != "low" || m.Metadata["decoded_rules"] != "" {
		t.Fatalf("candidate-only match = %+v", m)
	}
}

func TestBase64EntropyAndFalsePositives(t *testing.T) {
	d := defaultDetector(t, Options{})
	// SHA-256 hex is 64 chars of 16 symbols (entropy 4.0) and must not be
	// flagged as Base64 or as an unprefixed candidate.
	for _, hash := range []string{
		"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"3f2a9c8e1b4d5a6f7c8e9d0a1b2c3d4e5f607182",
	} {
		if got := d.ScanFamily(FamilyBase64Payloads, []byte("commit "+hash)); len(got) != 0 {
			t.Errorf("hex hash flagged: %v", rulesOf(got))
		}
	}
	// UUID and long ordinary identifiers are not candidates.
	for _, benign := range []string{
		"550e8400-e29b-41d4-a716-446655440000",
		"handleIncomingRequestWithRetryBudget",
		"https://example.com/some/long/path/component/value",
	} {
		if got := d.ScanFamily(FamilyBase64Payloads, []byte(benign)); len(got) != 0 {
			t.Errorf("benign %q flagged: %v", benign, rulesOf(got))
		}
	}
	// A PNG payload is media and is skipped even though it is high entropy.
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, make([]byte, 120)...)
	for i := 8; i < len(png); i++ {
		png[i] = byte(i * 37)
	}
	encodedPNG := base64.StdEncoding.EncodeToString(png)
	if got := d.ScanFamily(FamilyBase64Payloads, []byte(encodedPNG)); len(got) != 0 {
		t.Errorf("PNG base64 flagged: %v", rulesOf(got))
	}
	// A high-entropy opaque token (letters/digits, no readable decode) becomes
	// an unprefixed credential candidate, and a custom entropy hook can veto
	// it.
	opaque := "aZ9" + "bY8" + "cX7" + "dW6" + "eV5" + "fU4" + "gT3" + "hS2" + "iR1" + "jQ0" + "kP9" + "mN8"
	matches := d.ScanFamily(FamilyBase64Payloads, []byte("token "+opaque+" end"))
	requireRule(t, matches, "credential.high_entropy_candidate")
	vetoed := defaultDetector(t, Options{EntropyCheck: func([]byte) bool { return false }})
	if got := vetoed.ScanFamily(FamilyBase64Payloads, []byte("token "+opaque+" end")); len(got) != 0 {
		t.Fatalf("entropy hook veto ignored: %v", rulesOf(got))
	}
}

func TestBase64LimitsAndRescanHook(t *testing.T) {
	longText := strings.Repeat("harmless text that is long enough to exceed the configured decoded bound. ", 30)
	encoded := base64.StdEncoding.EncodeToString([]byte(longText))
	// The decoded payload exceeds 1 KiB: it is neither reported nor
	// downgraded to an unprefixed high-entropy candidate.
	smallLimit := defaultDetector(t, Options{Base64MaxDecodedBytes: 1024})
	if got := smallLimit.ScanFamily(FamilyBase64Payloads, []byte(encoded)); len(got) != 0 {
		t.Fatalf("oversized decoded payload reported: %v", rulesOf(got))
	}

	// A custom rescan hook replaces the built-in pkg/secretmask + contentguard
	// rescan; the decoded rules it returns become the finding evidence.
	secretText := "padding text before the custom payload: value"
	encoded = base64.StdEncoding.EncodeToString([]byte(secretText))
	called := false
	custom := defaultDetector(t, Options{Rescan: func(decoded []byte) []string {
		called = true
		if string(decoded) != secretText {
			t.Fatalf("rescan saw %q", decoded)
		}
		return []string{"custom.rule"}
	}})
	matches := custom.ScanFamily(FamilyBase64Payloads, []byte(encoded))
	m := requireRule(t, matches, "encoding.base64")
	if !called || m.Metadata["decoded_rules"] != "custom.rule" {
		t.Fatalf("custom rescan not used: called=%v match=%+v", called, m)
	}
}

func TestCanaryToken(t *testing.T) {
	const token = "CNRY_8f3K2q9Z"
	d := defaultDetector(t, Options{CanaryTokens: []string{token}})
	src := []byte("the model revealed " + token + " in its answer")
	m := requireRule(t, d.ScanFamily(FamilyCanary, src), "prompt.canary")
	if m.Start != len("the model revealed ") || m.End != m.Start+len(token) {
		t.Fatalf("canary span = %d..%d", m.Start, m.End)
	}
	if m.Severity != "critical" {
		t.Fatalf("canary severity = %q", m.Severity)
	}
	if _, leaked := m.Metadata["token"]; leaked {
		t.Fatal("canary metadata must not carry the token")
	}
	if got := d.ScanFamily(FamilyCanary, []byte("no token here")); len(got) != 0 {
		t.Fatalf("unexpected canary match: %v", rulesOf(got))
	}
	// Without configured tokens the family is inert.
	if got := defaultDetector(t, Options{}).ScanFamily(FamilyCanary, []byte(token)); len(got) != 0 {
		t.Fatalf("canary fired without configuration: %v", rulesOf(got))
	}
}

func TestOptionsValidation(t *testing.T) {
	bad := []Options{
		{Base64MinLength: 4},
		{Base64MinEntropy: 9},
		{Base64MaxDecodedBytes: 10},
		{CanaryTokens: []string{"short"}},
		{DisabledRules: []string{"no.such.rule"}},
	}
	for _, opts := range bad {
		if err := opts.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil", opts)
		}
	}
	good := Options{
		Base64MinLength:       40,
		Base64MinEntropy:      5,
		Base64MaxDecodedBytes: 8 << 10,
		CanaryTokens:          []string{"CNRY_8f3K2q9Z"},
		DisabledRules:         []string{"hidden.zero_width"},
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("Validate(good) = %v", err)
	}
	// Disabled rules filter the output.
	d := defaultDetector(t, Options{DisabledRules: []string{"hidden.zero_width"}})
	if got := d.ScanFamily(FamilyHiddenText, []byte("x\u200b\n")); hasRule(got, "hidden.zero_width") {
		t.Fatalf("disabled rule still reported: %v", rulesOf(got))
	}
}

func TestScannerAdapterAndEngine(t *testing.T) {
	scanner := NewScanner("hidden-text", FamilyHiddenText, Options{})
	engine := detect.New(scanner)
	src := []byte("hello\u200bworld")
	matches, err := engine.Scan(context.Background(), detect.Input{Raw: src})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatal("engine returned no matches")
	}
	for _, m := range matches {
		if m.Metadata["maskable"] != "false" || m.Metadata["report_only"] != "true" {
			t.Fatalf("metadata = %+v", m.Metadata)
		}
		if m.Start < 0 || m.End > len(src) {
			t.Fatalf("bad span %+v", m.Span)
		}
	}
	// Declared spans restrict what the Engine returns.
	matches, err = engine.Scan(context.Background(), detect.Input{
		Raw:   src,
		Spans: []detect.Span{{Start: 0, End: 5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("span-restricted scan returned matches outside scope: %+v", matches)
	}
	// Context cancellation is honored.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := scanner.Scan(ctx, detect.Input{Raw: src}); err == nil {
		t.Fatal("expected context cancellation error")
	}
}

func TestPrefiltersSkipPlainText(t *testing.T) {
	d := defaultDetector(t, Options{})
	plain := []byte("The quick brown fox jumps over the lazy dog; version 1.2.3 is available at https://example.com.")
	if got := d.Scan(plain); len(got) != 0 {
		t.Fatalf("plain text matched: %v", rulesOf(got))
	}
}

func TestRuleCatalogComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Rules() {
		if r.Name == "" {
			t.Fatal("rule with empty name")
		}
		if seen[r.Name] {
			t.Fatalf("duplicate rule name %q", r.Name)
		}
		seen[r.Name] = true
		if r.Category == "" || r.Severity == "" || r.Confidence <= 0 || r.Confidence > 1 || r.Recommendation == "" {
			t.Errorf("incomplete metadata for %q: %+v", r.Name, r)
		}
		if len(r.OWASP) == 0 {
			t.Errorf("rule %q has no OWASP mapping", r.Name)
		}
	}
	count := 0
	for _, family := range AllFamilies() {
		rules := RulesForFamily(family)
		if len(rules) == 0 {
			t.Errorf("family %q has no rules", family)
		}
		count += len(rules)
		for _, r := range rules {
			got, ok := RuleByName(r.Name)
			if !ok || got.Name != r.Name {
				t.Errorf("RuleByName(%q) = %+v, %v", r.Name, got, ok)
			}
			if fam, ok := FamilyForRule(r.Name); !ok || fam != family {
				t.Errorf("FamilyForRule(%q) = %q, %v; want %q", r.Name, fam, ok, family)
			}
		}
	}
	if count != len(Rules()) {
		t.Fatalf("family rule count %d != total %d", count, len(Rules()))
	}
	if _, ok := RuleFor(RuleUnknown); ok {
		t.Fatal("RuleUnknown must not resolve")
	}
}

func TestKnownSampleShapes(t *testing.T) {
	// One representative payload per family proves the DFA wiring is reachable.
	samples := map[Family]string{
		FamilyHiddenText:       "a\u200bb",
		FamilyTerminalANSI:     "\x1b[31mred",
		FamilyPromptDelimiters: "<|im_start|>",
		FamilyDangerousLinks:   "javascript:alert(1)",
		FamilyNetworkEndpoints: "http://169.254.169.254/latest",
		FamilyPIICandidates:    "mail alice@example.com",
	}
	d := defaultDetector(t, Options{})
	for family, sample := range samples {
		if got := d.ScanFamily(family, []byte(sample)); len(got) == 0 {
			t.Errorf("family %q did not match sample %q", family, sample)
		}
	}
}
