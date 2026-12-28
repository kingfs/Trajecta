package contentguard

import (
	"fmt"
	"strings"

	"github.com/kingfs/Trajecta/pkg/secretmask"
)

// Match is one report-only content-safety candidate.
//
// Start/End are byte offsets into the scanned buffer, half-open. Rule is the
// stable rule name from rule.go. Confidence and Severity may be overridden by
// native classification (for example an IPv4 address in a cloud-metadata range
// is high severity while a public address is low); the zero values fall back to
// the rule metadata.
type Match struct {
	Start      int
	End        int
	Rule       string
	Confidence float64
	Severity   string
	// Metadata carries evidence that is safe to show: an address class, the
	// names of rules matched inside a decoded Base64 payload, or an entropy
	// reading. It never carries decoded secret text.
	Metadata map[string]string
}

// Value returns the matched bytes from src, or nil when the span does not fit.
func (m Match) Value(src []byte) []byte {
	if m.Start < 0 || m.End > len(src) || m.Start >= m.End {
		return nil
	}
	return src[m.Start:m.End]
}

// RescanFunc receives the decoded bytes of a Base64 candidate and returns the
// rule names that matched. The default implementation runs pkg/secretmask plus
// every non-Base64 contentguard family with the detector's own options; a
// caller may override it to add its own rules or to stub the rescan in tests.
type RescanFunc func(decoded []byte) []string

// Defaults for the Base64 / high-entropy candidate scanner.
const (
	// DefaultBase64MinLength is the shortest Base64-shaped run considered.
	DefaultBase64MinLength = 32
	// DefaultBase64MinEntropy is the default Shannon entropy floor in bits per
	// byte for unprefixed candidates. Pure hex (16 symbols) tops out at 4.0 and
	// is therefore excluded, while random Base64/opaque keys sit above it.
	DefaultBase64MinEntropy = 4.5
	// DefaultBase64MaxDecodedBytes bounds one decoded payload so a giant Base64
	// blob cannot allocate or rescan unbounded bytes.
	DefaultBase64MaxDecodedBytes = 64 << 10
	// DefaultCanaryMinLength is the shortest canary token an operator may
	// configure; shorter values would collide with ordinary text.
	DefaultCanaryMinLength = 8
	// MaxCanaryTokens bounds the configured canary list.
	MaxCanaryTokens = 64
	// maxBase64CandidateBytes bounds a single Base64 candidate before decoding.
	// Longer runs are treated as binary blobs/media and left alone.
	maxBase64CandidateBytes = 4096
	// maxBase64Candidates bounds decode/rescan work per scanned buffer.
	maxBase64Candidates = 128
)

// Options configures a Detector. The zero value selects every family, applies
// the default thresholds above and enables no canary tokens.
type Options struct {
	// DisabledRules drops individual rules by stable name. The DFA still runs;
	// the named rule is simply not reported.
	DisabledRules []string
	// CanaryTokens are the deployment-specific literal tokens for prompt.canary.
	// They are matched case-sensitively and exactly, never compiled into a
	// static DFA.
	CanaryTokens []string
	// Base64MinLength overrides the Base64 candidate length floor. Zero uses
	// DefaultBase64MinLength.
	Base64MinLength int
	// Base64MinEntropy overrides the default entropy floor when EntropyCheck is
	// nil. Zero uses DefaultBase64MinEntropy.
	Base64MinEntropy float64
	// Base64MaxDecodedBytes bounds one decoded payload. Zero uses
	// DefaultBase64MaxDecodedBytes.
	Base64MaxDecodedBytes int
	// Base64ReportCandidates reports a readable Base64 payload even when the
	// decoded rescan finds nothing. It is off by default: the useful signal is
	// "the payload hides something another detector recognizes", not "Base64
	// exists".
	Base64ReportCandidates bool
	// EntropyCheck is the Shannon entropy hook for unprefixed candidates. Nil
	// uses secretmask.AtLeastEntropy(Base64MinEntropy).
	EntropyCheck secretmask.EntropyCheck
	// Rescan overrides the Base64 decoded-content rescan. Nil uses the built-in
	// pkg/secretmask + non-Base64 contentguard rescan (depth 1).
	Rescan RescanFunc
}

// Validate checks the option values. Empty settings are valid; errors name the
// offending field so a Monitor PATCH can report them verbatim.
func (o Options) Validate() error {
	if o.Base64MinLength != 0 && (o.Base64MinLength < 16 || o.Base64MinLength > 4096) {
		return fmt.Errorf("base64_min_length %d is outside 16..4096", o.Base64MinLength)
	}
	if o.Base64MinEntropy != 0 && (o.Base64MinEntropy < 0 || o.Base64MinEntropy > 8) {
		return fmt.Errorf("base64_min_entropy %v is outside 0..8", o.Base64MinEntropy)
	}
	if o.Base64MaxDecodedBytes != 0 && (o.Base64MaxDecodedBytes < 1024 || o.Base64MaxDecodedBytes > 4<<20) {
		return fmt.Errorf("base64_max_decoded_bytes %d is outside 1024..4194304", o.Base64MaxDecodedBytes)
	}
	if len(o.CanaryTokens) > MaxCanaryTokens {
		return fmt.Errorf("canary_tokens has %d entries, maximum is %d", len(o.CanaryTokens), MaxCanaryTokens)
	}
	for _, token := range o.CanaryTokens {
		if len(token) < DefaultCanaryMinLength {
			return fmt.Errorf("canary token of length %d is shorter than %d", len(token), DefaultCanaryMinLength)
		}
		if len(token) > 256 {
			return fmt.Errorf("canary token of length %d exceeds 256", len(token))
		}
		if strings.TrimSpace(token) == "" {
			return fmt.Errorf("canary token is blank")
		}
	}
	for _, name := range o.DisabledRules {
		if _, ok := RuleByName(name); !ok {
			return fmt.Errorf("disabled_rules contains unknown rule %q", name)
		}
	}
	return nil
}

// normalized copies the options, applies defaults and deduplicates lists.
func (o Options) normalized() Options {
	out := o
	out.DisabledRules = append([]string(nil), o.DisabledRules...)
	out.CanaryTokens = append([]string(nil), o.CanaryTokens...)
	if out.Base64MinLength == 0 {
		out.Base64MinLength = DefaultBase64MinLength
	}
	if out.Base64MinEntropy == 0 {
		out.Base64MinEntropy = DefaultBase64MinEntropy
	}
	if out.Base64MaxDecodedBytes == 0 {
		out.Base64MaxDecodedBytes = DefaultBase64MaxDecodedBytes
	}
	if out.EntropyCheck == nil {
		out.EntropyCheck = secretmask.AtLeastEntropy(out.Base64MinEntropy)
	}
	// Deduplicate canary tokens while preserving order; duplicates would only
	// produce duplicate matches that the Engine normalizes away anyway.
	if len(out.CanaryTokens) > 1 {
		seen := make(map[string]struct{}, len(out.CanaryTokens))
		tokens := out.CanaryTokens[:0]
		for _, token := range out.CanaryTokens {
			if _, ok := seen[token]; ok {
				continue
			}
			seen[token] = struct{}{}
			tokens = append(tokens, token)
		}
		out.CanaryTokens = tokens
	}
	return out
}
