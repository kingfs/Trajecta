package upstream

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// QuotaErrorKind classifies the kind of credential exhaustion an upstream
// error reports.
type QuotaErrorKind string

const (
	// QuotaErrorNone means the error does not indicate per-key exhaustion.
	QuotaErrorNone QuotaErrorKind = ""
	// QuotaErrorQuota means a plan, usage window or request quota is used up.
	QuotaErrorQuota QuotaErrorKind = "quota"
	// QuotaErrorCredit means the account balance or credits are insufficient.
	QuotaErrorCredit QuotaErrorKind = "credit"
)

// QuotaErrorInput is the upstream error response passed to a provider plugin's
// quota classifier. ClassifyQuotaError fills PresetID and PlanID with the
// canonical preset and plan before running a hook.
type QuotaErrorInput struct {
	PresetID   string
	PlanID     string
	StatusCode int
	Header     http.Header
	Body       []byte
}

// QuotaErrorVerdict is a provider plugin's classification of an upstream error
// response. A zero verdict means "not exhausted and not transient". Reason is a
// short message safe to show to an operator; it must never contain the API key
// or sensitive upstream error text. RetryAfter and ResetsAt are zero when
// unknown.
type QuotaErrorVerdict struct {
	Exhausted bool
	// Transient reports that the plugin confirmed this is not per-key quota
	// exhaustion but a transient budget or rate condition (for example
	// OpenRouter's in-flight budget). Exhausted stays false, so callers must
	// not cool the key; callers may retry within their retry budget, using
	// RetryAfter/ResetsAt as the retry delay hint. The zero value is false.
	Transient  bool
	Kind       QuotaErrorKind
	Reason     string
	RetryAfter time.Duration
	ResetsAt   time.Time
}

// QuotaErrorFunc classifies an upstream error response for one provider. A
// provider plugin sets it on its Preset; callers should use
// ClassifyQuotaError so preset aliases and hidden legacy presets resolve to
// the canonical hook.
type QuotaErrorFunc func(QuotaErrorInput) QuotaErrorVerdict

// defaultQuotaCodes is the closed set of structured 429 error codes/types that
// the conservative generic classifier accepts as explicit quota exhaustion. A
// generic 429 or an unlisted code such as RESOURCE_EXHAUSTED stays an ordinary
// rate limit.
var defaultQuotaCodes = map[string]struct {
	kind   QuotaErrorKind
	reason string
}{
	"insufficient_quota":         {QuotaErrorCredit, "upstream reported insufficient quota (429)"},
	"usage_limit_reached":        {QuotaErrorQuota, "upstream reported usage limit reached (429)"},
	"quota_exceeded":             {QuotaErrorQuota, "upstream reported quota exceeded (429)"},
	"billing_hard_limit_reached": {QuotaErrorCredit, "upstream reported billing hard limit reached (429)"},
}

// ClassifyQuotaError classifies an upstream error response for the given
// preset and plan. It resolves aliases and hidden legacy presets before
// running the plugin hook: a hidden preset with a Replacement is mapped to its
// canonical preset, and an empty planID adopts the replacement plan. Plans are
// normalized to their canonical slug (lowercase, spaces and hyphens become
// underscores), matching internal/upstream.Resolve. The canonical preset ID
// and plan are then written into input before the preset's QuotaError hook is
// called. When the preset has no hook or is unknown, the conservative generic
// defaultQuotaError is used.
//
// It never panics on an unknown preset, a nil body, a nil header or empty
// input.
func ClassifyQuotaError(presetID, planID string, input QuotaErrorInput) QuotaErrorVerdict {
	canonicalID, canonicalPlan := resolveQuotaTarget(presetID, planID)
	input.PresetID = canonicalID
	input.PlanID = canonicalPlan
	if canonicalID != "" {
		if preset, ok := LookupPreset(canonicalID); ok && preset.QuotaError != nil {
			return preset.QuotaError(input)
		}
	}
	return defaultQuotaError(input)
}

// resolveQuotaTarget resolves a preset alias and hidden replacement chain to
// the canonical preset ID and plan. An explicit planID wins over the
// replacement's plan. Both explicit and replacement plans are normalized with
// the same slug rules as the runtime resolver: lowercase, trimmed, with spaces
// and hyphens converted to underscores. An empty plan stays empty.
func resolveQuotaTarget(presetID, planID string) (string, string) {
	id := strings.TrimSpace(presetID)
	plan := normalizeKey(planID)
	seen := make(map[string]struct{})
	for {
		preset, ok := LookupPreset(id)
		if !ok {
			return id, plan
		}
		id = preset.ID
		if !preset.Hidden || preset.Replacement == nil {
			return id, plan
		}
		key := normalizeKey(id) + "\x00" + normalizeKey(plan)
		if _, loop := seen[key]; loop {
			return id, plan
		}
		seen[key] = struct{}{}
		id = preset.Replacement.PresetID
		if plan == "" {
			plan = normalizeKey(preset.Replacement.Plan)
		}
	}
}

// defaultQuotaError is the conservative generic fallback. Only a 402 (credit)
// or a 429 whose structured error code/type is explicitly quota-related is
// classified as exhaustion; ordinary 429s, 5xx, 401/403 and unparseable bodies
// are not. It leaves RetryAfter and ResetsAt unset because generic providers
// do not share a reliable reset format.
func defaultQuotaError(input QuotaErrorInput) QuotaErrorVerdict {
	switch input.StatusCode {
	case http.StatusPaymentRequired:
		return QuotaErrorVerdict{
			Exhausted: true,
			Kind:      QuotaErrorCredit,
			Reason:    "upstream reported insufficient credit (402)",
		}
	case http.StatusTooManyRequests:
		code, ok := explicitQuotaCode(input.Body)
		if !ok {
			return QuotaErrorVerdict{}
		}
		rule := defaultQuotaCodes[code]
		return QuotaErrorVerdict{
			Exhausted: true,
			Kind:      rule.kind,
			Reason:    rule.reason,
		}
	default:
		return QuotaErrorVerdict{}
	}
}

// explicitQuotaCode returns an explicit structured quota code from the body's
// error.code / error.type (with top-level code/type as a fallback),
// case-insensitively.
func explicitQuotaCode(body []byte) (string, bool) {
	root := decodeJSONObject(body)
	if root == nil {
		return "", false
	}
	for _, source := range []map[string]any{nestedMap(root, "error"), root} {
		if source == nil {
			continue
		}
		for _, key := range []string{"code", "type"} {
			value := strings.ToLower(stringField(source, key))
			if value == "" {
				continue
			}
			if _, ok := defaultQuotaCodes[value]; ok {
				return value, true
			}
		}
	}
	return "", false
}

// decodeJSONObject parses a JSON object body, tolerating empty bodies, a UTF-8
// BOM, non-JSON/HTML bodies and arrays. It returns nil when the body is not a
// JSON object.
func decodeJSONObject(body []byte) map[string]any {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var object map[string]any
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return nil
	}
	return object
}

// nestedMap returns parent[key] when it is a JSON object.
func nestedMap(parent map[string]any, key string) map[string]any {
	if parent == nil {
		return nil
	}
	value, ok := parent[key]
	if !ok {
		return nil
	}
	child, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	return child
}

// stringField returns parent[key] when it is a string, trimmed.
func stringField(parent map[string]any, key string) string {
	if parent == nil {
		return ""
	}
	value, ok := parent[key]
	if !ok {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

// numberField returns parent[key] when it is a JSON number or a numeric string.
func numberField(parent map[string]any, key string) float64 {
	if parent == nil {
		return 0
	}
	switch value := parent[key].(type) {
	case float64:
		return value
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}

// maxQuotaDelaySeconds caps parsed delays at roughly 31 years so a bogus
// value cannot overflow time.Duration.
const maxQuotaDelaySeconds = 1e9

// durationFromSeconds converts positive seconds to a Duration, returning 0 for
// non-positive or absurd values.
func durationFromSeconds(seconds float64) time.Duration {
	if seconds <= 0 || seconds > maxQuotaDelaySeconds {
		return 0
	}
	return time.Duration(seconds * float64(time.Second))
}

// headerValue reads a header case-insensitively, tolerating a non-canonical
// key map built by a caller or test.
func headerValue(header http.Header, name string) string {
	if header == nil {
		return ""
	}
	if value := strings.TrimSpace(header.Get(name)); value != "" {
		return value
	}
	for key, values := range header {
		if !strings.EqualFold(key, name) {
			continue
		}
		for _, value := range values {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// parseRetryAfter parses a Retry-After header given as delta-seconds or an
// HTTP-date. Invalid, non-positive or past values yield 0.
func parseRetryAfter(header http.Header) time.Duration {
	raw := headerValue(header, "Retry-After")
	if raw == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if seconds <= 0 {
			return 0
		}
		if seconds > int64(maxQuotaDelaySeconds) {
			seconds = int64(maxQuotaDelaySeconds)
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(raw); err == nil {
		if delay := time.Until(when); delay > 0 {
			return delay
		}
	}
	return 0
}

// parseRFC3339 parses an absolute RFC3339 timestamp; an empty or malformed
// value yields the zero time.
func parseRFC3339(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}
