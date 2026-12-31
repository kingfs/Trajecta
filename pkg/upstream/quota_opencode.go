package upstream

import (
	"bytes"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// OpenCode Go reports subscription limit exhaustion as a 429 whose error type
// is GoUsageLimitError:
//
//	{"error":{"type":"GoUsageLimitError","message":"..."},"metadata":{"limitName":"5 hour"}}
//	{"type":"error","error":{"type":"GoUsageLimitError","message":"..."},"metadata":{...}}
//
// That typed error is the reliable signal; an ordinary 429 from the gateway is
// a rate limit.
const openCodeGoUsageLimitError = "GoUsageLimitError"

var (
	openCodeResetPrefixPattern = regexp.MustCompile(`(?i)resets?\s+in\s*:?\s+`)
	openCodeDurationPattern    = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)\s*([a-z]+)`)
)

// openCodeGoQuotaError classifies OpenCode Go's usage-limit errors. A response
// whose structured error type is GoUsageLimitError (or a non-JSON error page
// that names it) is quota exhaustion regardless of the HTTP status; the limit
// window comes from metadata.limitName and the reset delay from Retry-After
// (preferred) or a "Resets in ..." phrase in the error message. In JSON bodies
// only the structured type fields (error.type or top-level type) are trusted,
// so the identifier occurring in a message never triggers exhaustion. Every
// other OpenCode Go error is not a usage-limit exhaustion: ordinary 429s and
// 400/5xx responses stay false, while a generic 402 still falls back to the
// default credit classification.
func openCodeGoQuotaError(input QuotaErrorInput) QuotaErrorVerdict {
	if !openCodeGoBodyMentionsUsageLimit(input.Body) {
		if input.StatusCode == http.StatusPaymentRequired {
			return defaultQuotaError(input)
		}
		return QuotaErrorVerdict{}
	}
	root := decodeJSONObject(input.Body)
	message := openCodeErrorMessage(root, input.Body)
	verdict := QuotaErrorVerdict{
		Exhausted: true,
		Kind:      QuotaErrorQuota,
		Reason:    openCodeLimitReason(openCodeLimitName(root)),
	}
	if retryAfter := parseRetryAfter(input.Header); retryAfter > 0 {
		verdict.RetryAfter = retryAfter
	} else if retryAfter := parseOpenCodeResetDuration(message); retryAfter > 0 {
		verdict.RetryAfter = retryAfter
	}
	return verdict
}

// openCodeGoBodyMentionsUsageLimit reports whether the body carries the
// GoUsageLimitError structured error type. For a JSON object it inspects only
// error.type and the top-level type (case-insensitively) and never the message
// text, so a message that happens to mention the identifier is not exhaustion.
// A body that is not a JSON object (for example a plain-text or HTML error
// page) keeps a case-insensitive substring fallback on the identifier.
func openCodeGoBodyMentionsUsageLimit(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	if root := decodeJSONObject(body); root != nil {
		for _, source := range []map[string]any{nestedMap(root, "error"), root} {
			if source == nil {
				continue
			}
			if strings.EqualFold(stringField(source, "type"), openCodeGoUsageLimitError) {
				return true
			}
		}
		return false
	}
	return bytes.Contains(bytes.ToLower(body), []byte(strings.ToLower(openCodeGoUsageLimitError)))
}

// openCodeErrorMessage returns the error message used for reset parsing. JSON
// messages are unescaped first; non-JSON bodies fall back to the raw text.
func openCodeErrorMessage(root map[string]any, body []byte) string {
	if root != nil {
		for _, source := range []map[string]any{nestedMap(root, "error"), root} {
			if message := stringField(source, "message"); message != "" {
				return message
			}
		}
	}
	return string(body)
}

// openCodeLimitName returns metadata.limitName (or limit_name), preferentially
// from the top-level metadata object and then from error.metadata.
func openCodeLimitName(root map[string]any) string {
	if root == nil {
		return ""
	}
	for _, source := range []map[string]any{root, nestedMap(root, "error")} {
		metadata := nestedMap(source, "metadata")
		if metadata == nil {
			continue
		}
		for _, key := range []string{"limitName", "limit_name"} {
			if name := stringField(metadata, key); name != "" {
				return strings.ToLower(strings.Join(strings.Fields(name), " "))
			}
		}
	}
	return ""
}

// openCodeLimitReason maps a metadata limit window to a short operator-facing
// reason. Unknown names fall back to a generic phrase and are never echoed.
func openCodeLimitReason(limitName string) string {
	name := strings.ToLower(strings.TrimSpace(limitName))
	switch {
	case name == "":
		return "OpenCode Go usage limit reached"
	case strings.Contains(name, "5") &&
		(strings.Contains(name, "hour") || strings.Contains(name, "hr") || name == "5h"):
		return "OpenCode Go 5-hour usage limit reached"
	case strings.Contains(name, "week") || strings.Contains(name, "wk"):
		return "OpenCode Go weekly usage limit reached"
	case strings.Contains(name, "month") || name == "mo":
		return "OpenCode Go monthly usage limit reached"
	case strings.Contains(name, "day") || strings.Contains(name, "daily"):
		return "OpenCode Go daily usage limit reached"
	default:
		return "OpenCode Go usage limit reached"
	}
}

// parseOpenCodeResetDuration extracts a relative delay from an OpenCode-style
// message such as "Resets in 2hr 15min", "Resets in 45min" or
// "Resets in 3 days". It accepts hr/h/hour/min/m/day/d/week/w/month/mo and
// comma or "and" separators, and ignores trailing prose.
func parseOpenCodeResetDuration(message string) time.Duration {
	location := openCodeResetPrefixPattern.FindStringIndex(message)
	if location == nil {
		return 0
	}
	rest := message[location[1]:]
	var total float64
	found := false
	for {
		rest = strings.TrimLeft(rest, " \t\r\n,")
		if len(rest) >= 3 && strings.EqualFold(rest[:3], "and") &&
			(len(rest) == 3 || rest[3] == ' ' || rest[3] == '\t') {
			rest = rest[3:]
			continue
		}
		match := openCodeDurationPattern.FindStringSubmatch(rest)
		if match == nil {
			break
		}
		seconds, ok := openCodeDurationUnitSeconds(match[2])
		if !ok {
			break
		}
		value, err := strconv.ParseFloat(match[1], 64)
		if err != nil || value <= 0 {
			break
		}
		total += value * seconds
		found = true
		rest = rest[len(match[0]):]
	}
	if !found {
		return 0
	}
	return durationFromSeconds(total)
}

// openCodeDurationUnitSeconds maps a duration unit spelling to seconds.
func openCodeDurationUnitSeconds(unit string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "s", "sec", "secs", "second", "seconds":
		return 1, true
	case "m", "min", "mins", "minute", "minutes":
		return 60, true
	case "h", "hr", "hrs", "hour", "hours":
		return 3600, true
	case "d", "day", "days":
		return 86400, true
	case "w", "wk", "wks", "week", "weeks":
		return 7 * 86400, true
	case "mo", "mos", "month", "months":
		return 30 * 86400, true
	default:
		return 0, false
	}
}
