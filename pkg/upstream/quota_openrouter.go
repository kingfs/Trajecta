package upstream

import (
	"net/http"
	"strings"
	"time"
)

// OpenRouter budget identifiers carried in error.metadata.limit_source. Only a
// per-key limit or explicit credit exhaustion justifies retiring the key;
// in-flight, guardrail and workspace budgets are transient or shared and must
// not be mistaken for per-key exhaustion.
const (
	openRouterInFlightBudget  = "openrouter_in_flight_budget"
	openRouterCreditsLimit    = "openrouter_credits"
	openRouterKeyLimit        = "openrouter_key_limit"
	openRouterGuardrailBudget = "openrouter_guardrail_budget"
	openRouterWorkspaceBudget = "openrouter_workspace_budget"
)

// openRouterQuotaError classifies OpenRouter error responses. The body shape
// is:
//
//	{"error":{"code":402,"message":"...","metadata":{"limit_source":"...","resets_at":"..."}}}
//
// A 402 or 403 is interpreted through error.metadata.limit_source:
//
//   - openrouter_credits: credits exhausted (Credit).
//   - openrouter_key_limit: the per-key limit is exhausted (Quota).
//   - openrouter_in_flight_budget: a transient in-flight budget, not exhaustion
//     (Transient is set and Exhausted stays false; Retry-After/metadata delay
//     and resets_at are still surfaced).
//   - guardrail/workspace/other shared budgets: not per-key exhaustion and not
//     transient.
//
// A 402 with no limit_source falls back to the generic credit classification;
// a 403 with no limit_source stays non-exhausted. resets_at (RFC3339) and
// Retry-After are surfaced on 402/403 verdicts even when the key is not
// exhausted. A 429 is always ordinary rate limiting.
func openRouterQuotaError(input QuotaErrorInput) QuotaErrorVerdict {
	switch input.StatusCode {
	case http.StatusPaymentRequired:
		return openRouterPaymentRequiredVerdict(input)
	case http.StatusForbidden:
		return openRouterForbiddenVerdict(input)
	case http.StatusTooManyRequests:
		return QuotaErrorVerdict{}
	default:
		return defaultQuotaError(input)
	}
}

func openRouterPaymentRequiredVerdict(input QuotaErrorInput) QuotaErrorVerdict {
	metadata := openRouterErrorMetadata(input.Body)
	source := openRouterLimitSource(metadata)
	verdict := QuotaErrorVerdict{
		RetryAfter: openRouterRetryAfter(input, metadata),
		ResetsAt:   openRouterResetsAt(metadata),
	}
	switch source {
	case "":
		// No metadata/limit_source: generic 402 means insufficient credits.
		verdict.Exhausted = true
		verdict.Kind = QuotaErrorCredit
		verdict.Reason = "OpenRouter reported insufficient credits (402)"
	case openRouterInFlightBudget:
		verdict.Transient = true
		verdict.Reason = openRouterSharedBudgetReason(source)
	case openRouterCreditsLimit:
		verdict.Exhausted = true
		verdict.Kind = QuotaErrorCredit
		verdict.Reason = "OpenRouter credits exhausted"
	case openRouterKeyLimit:
		verdict.Exhausted = true
		verdict.Kind = QuotaErrorQuota
		verdict.Reason = "OpenRouter API key limit reached"
	default:
		verdict.Reason = openRouterSharedBudgetReason(source)
	}
	return verdict
}

func openRouterForbiddenVerdict(input QuotaErrorInput) QuotaErrorVerdict {
	metadata := openRouterErrorMetadata(input.Body)
	source := openRouterLimitSource(metadata)
	verdict := QuotaErrorVerdict{
		RetryAfter: openRouterRetryAfter(input, metadata),
		ResetsAt:   openRouterResetsAt(metadata),
	}
	switch source {
	case openRouterCreditsLimit:
		verdict.Exhausted = true
		verdict.Kind = QuotaErrorCredit
		verdict.Reason = "OpenRouter credits exhausted"
	case openRouterKeyLimit:
		verdict.Exhausted = true
		verdict.Kind = QuotaErrorQuota
		verdict.Reason = "OpenRouter API key limit reached"
	case openRouterInFlightBudget:
		verdict.Transient = true
		verdict.Reason = openRouterSharedBudgetReason(source)
	case "":
		// No limit_source: a bare 403 is not quota exhaustion.
	default:
		verdict.Reason = openRouterSharedBudgetReason(source)
	}
	return verdict
}

// openRouterErrorMetadata returns error.metadata, tolerating a top-level
// metadata object and unparseable bodies (nil).
func openRouterErrorMetadata(body []byte) map[string]any {
	root := decodeJSONObject(body)
	if root == nil {
		return nil
	}
	if metadata := nestedMap(nestedMap(root, "error"), "metadata"); metadata != nil {
		return metadata
	}
	return nestedMap(root, "metadata")
}

// openRouterLimitSource returns the normalized error.metadata.limit_source
// value.
func openRouterLimitSource(metadata map[string]any) string {
	return strings.ToLower(stringField(metadata, "limit_source"))
}

// openRouterResetsAt parses error.metadata.resets_at as RFC3339.
func openRouterResetsAt(metadata map[string]any) time.Time {
	return parseRFC3339(stringField(metadata, "resets_at"))
}

// openRouterRetryAfter returns the wait time from the Retry-After header,
// falling back to error.metadata.retry_after_seconds when the header is absent.
func openRouterRetryAfter(input QuotaErrorInput, metadata map[string]any) time.Duration {
	if retryAfter := parseRetryAfter(input.Header); retryAfter > 0 {
		return retryAfter
	}
	return durationFromSeconds(numberField(metadata, "retry_after_seconds"))
}

// openRouterSharedBudgetReason maps a non-key budget source to a short reason.
func openRouterSharedBudgetReason(source string) string {
	switch source {
	case openRouterInFlightBudget:
		return "OpenRouter in-flight budget temporarily exhausted"
	case openRouterGuardrailBudget:
		return "OpenRouter guardrail budget limit reached"
	case openRouterWorkspaceBudget:
		return "OpenRouter workspace budget limit reached"
	default:
		return "OpenRouter reported a non-key budget limit"
	}
}
