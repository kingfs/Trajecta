package upstream

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

var openRouterTestResetsAtTime = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

const (
	openRouterInFlightBody              = `{"error":{"code":402,"message":"In-flight budget exhausted. Please retry shortly.","metadata":{"reason":"in_flight_budget_exhausted","limit_source":"openrouter_in_flight_budget","resets_at":"2030-01-02T03:04:05Z"}}}`
	openRouterInFlightMetadataRetryBody = `{"error":{"code":402,"message":"In-flight budget exhausted.","metadata":{"reason":"in_flight_budget_exhausted","limit_source":"openrouter_in_flight_budget","retry_after_seconds":7}}}`
	openRouterCreditsBody               = `{"error":{"code":402,"message":"Insufficient credits. Add credits to continue.","metadata":{"reason":"insufficient_credits","limit_source":"openrouter_credits"}}}`
	openRouterCredits403Body            = `{"error":{"code":403,"message":"Insufficient credits. Add credits to continue.","metadata":{"reason":"insufficient_credits","limit_source":"openrouter_credits"}}}`
	openRouterKeyLimit402Body           = `{"error":{"code":402,"message":"Key limit exceeded.","metadata":{"reason":"key_limit","limit_source":"openrouter_key_limit"}}}`
	openRouterKeyLimit403Body           = `{"error":{"code":403,"message":"Key limit exceeded.","metadata":{"reason":"key_limit","limit_source":"openrouter_key_limit"}}}`
	openRouterWorkspace403Body          = `{"error":{"code":403,"message":"Workspace budget exhausted.","metadata":{"reason":"workspace_budget_exhausted","limit_source":"openrouter_workspace_budget","resets_at":"2030-01-02T03:04:05Z"}}}`
	openRouterGuardrail403Body          = `{"error":{"code":403,"message":"Guardrail budget exhausted.","metadata":{"limit_source":"openrouter_guardrail_budget"}}}`
	openRouterRateLimitBody             = `{"error":{"code":429,"message":"Rate limit exceeded."}}`
)

func TestOpenRouterQuotaErrorPaymentRequired(t *testing.T) {
	t.Run("in-flight budget is transient, not exhaustion", func(t *testing.T) {
		header := http.Header{}
		header.Set("Retry-After", "15")
		verdict := ClassifyQuotaError("openrouter", "", QuotaErrorInput{
			StatusCode: http.StatusPaymentRequired,
			Header:     header,
			Body:       []byte(openRouterInFlightBody),
		})
		if verdict.Exhausted {
			t.Fatalf("in-flight budget must not exhaust the key, got %+v", verdict)
		}
		if !verdict.Transient {
			t.Fatalf("in-flight budget must be marked transient, got %+v", verdict)
		}
		if verdict.Kind != QuotaErrorNone {
			t.Errorf("kind = %q, want %q", verdict.Kind, QuotaErrorNone)
		}
		if verdict.RetryAfter != 15*time.Second {
			t.Errorf("RetryAfter = %v, want 15s", verdict.RetryAfter)
		}
		if !verdict.ResetsAt.Equal(openRouterTestResetsAtTime) {
			t.Errorf("ResetsAt = %v, want %v", verdict.ResetsAt, openRouterTestResetsAtTime)
		}
		if verdict.Reason == "" {
			t.Error("reason is empty")
		}
	})

	t.Run("in-flight metadata retry_after_seconds fallback", func(t *testing.T) {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, openRouterInFlightMetadataRetryBody))
		if verdict.Exhausted {
			t.Fatalf("in-flight budget must not exhaust the key, got %+v", verdict)
		}
		if !verdict.Transient {
			t.Fatalf("in-flight budget must be marked transient, got %+v", verdict)
		}
		if verdict.RetryAfter != 7*time.Second {
			t.Errorf("RetryAfter = %v, want 7s", verdict.RetryAfter)
		}
	})

	t.Run("header wins over metadata retry_after_seconds", func(t *testing.T) {
		header := http.Header{}
		header.Set("Retry-After", "15")
		input := quotaTestInput(http.StatusPaymentRequired, openRouterInFlightMetadataRetryBody)
		input.Header = header
		verdict := ClassifyQuotaError("openrouter", "", input)
		if !verdict.Transient {
			t.Fatalf("in-flight budget must be marked transient, got %+v", verdict)
		}
		if verdict.RetryAfter != 15*time.Second {
			t.Errorf("RetryAfter = %v, want 15s from header", verdict.RetryAfter)
		}
	})

	t.Run("credits exhausted", func(t *testing.T) {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, openRouterCreditsBody))
		if !verdict.Exhausted {
			t.Fatalf("openrouter_credits must be exhaustion, got %+v", verdict)
		}
		if verdict.Kind != QuotaErrorCredit {
			t.Errorf("kind = %q, want %q", verdict.Kind, QuotaErrorCredit)
		}
		if verdict.Transient {
			t.Errorf("credits exhaustion must not be transient, got %+v", verdict)
		}
		if !strings.Contains(strings.ToLower(verdict.Reason), "credit") {
			t.Errorf("reason = %q, want a credit explanation", verdict.Reason)
		}
	})

	t.Run("key limit", func(t *testing.T) {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, openRouterKeyLimit402Body))
		if !verdict.Exhausted {
			t.Fatalf("openrouter_key_limit must be exhaustion, got %+v", verdict)
		}
		if verdict.Kind != QuotaErrorQuota {
			t.Errorf("kind = %q, want %q", verdict.Kind, QuotaErrorQuota)
		}
		if verdict.Transient {
			t.Errorf("key limit must not be transient, got %+v", verdict)
		}
		if !strings.Contains(strings.ToLower(verdict.Reason), "key") {
			t.Errorf("reason = %q, want a key-limit explanation", verdict.Reason)
		}
	})

	t.Run("shared budget is not key exhaustion", func(t *testing.T) {
		body := `{"error":{"code":402,"metadata":{"limit_source":"openrouter_workspace_budget"}}}`
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, body))
		if verdict.Exhausted {
			t.Fatalf("shared budget must not exhaust the key, got %+v", verdict)
		}
		if verdict.Transient {
			t.Fatalf("shared budget must not be transient, got %+v", verdict)
		}
	})

	t.Run("unknown limit source is conservative", func(t *testing.T) {
		body := `{"error":{"code":402,"metadata":{"limit_source":"openrouter_team_budget"}}}`
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, body))
		if verdict.Exhausted {
			t.Fatalf("unknown shared budget must not exhaust the key, got %+v", verdict)
		}
		if verdict.Transient {
			t.Fatalf("unknown shared budget must not be transient, got %+v", verdict)
		}
	})

	t.Run("no metadata falls back to credit exhaustion", func(t *testing.T) {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, `{"error":{"code":402,"message":"Insufficient credits"}}`))
		if !verdict.Exhausted || verdict.Kind != QuotaErrorCredit {
			t.Fatalf("402 without metadata = %+v, want exhausted credit", verdict)
		}
	})

	t.Run("metadata without limit source falls back to credit exhaustion", func(t *testing.T) {
		body := `{"error":{"code":402,"metadata":{"reason":"insufficient_credits"}}}`
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, body))
		if !verdict.Exhausted || verdict.Kind != QuotaErrorCredit {
			t.Fatalf("402 with metadata but no limit_source = %+v, want exhausted credit", verdict)
		}
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{"empty body", ``},
		{"html body", `<html><body>Payment Required</body></html>`},
		{"malformed json", `{"error":`},
	} {
		t.Run("tolerant "+tc.name, func(t *testing.T) {
			verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, tc.body))
			if !verdict.Exhausted || verdict.Kind != QuotaErrorCredit {
				t.Fatalf("402 with %s = %+v, want exhausted credit", tc.name, verdict)
			}
		})
	}
}

func TestOpenRouterQuotaErrorForbidden(t *testing.T) {
	t.Run("key limit", func(t *testing.T) {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusForbidden, openRouterKeyLimit403Body))
		if !verdict.Exhausted {
			t.Fatalf("403 openrouter_key_limit must be exhaustion, got %+v", verdict)
		}
		if verdict.Kind != QuotaErrorQuota {
			t.Errorf("kind = %q, want %q", verdict.Kind, QuotaErrorQuota)
		}
		if verdict.Transient {
			t.Errorf("403 key limit must not be transient, got %+v", verdict)
		}
		if !strings.Contains(strings.ToLower(verdict.Reason), "key") {
			t.Errorf("reason = %q, want a key-limit explanation", verdict.Reason)
		}
	})

	t.Run("credits exhausted", func(t *testing.T) {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusForbidden, openRouterCredits403Body))
		if !verdict.Exhausted {
			t.Fatalf("403 openrouter_credits must be exhaustion, got %+v", verdict)
		}
		if verdict.Kind != QuotaErrorCredit {
			t.Errorf("kind = %q, want %q", verdict.Kind, QuotaErrorCredit)
		}
		if verdict.Reason != "OpenRouter credits exhausted" {
			t.Errorf("reason = %q, want %q", verdict.Reason, "OpenRouter credits exhausted")
		}
		if verdict.Transient {
			t.Errorf("403 credits exhaustion must not be transient, got %+v", verdict)
		}
	})

	t.Run("workspace budget is not key exhaustion and keeps reset facts", func(t *testing.T) {
		header := http.Header{}
		header.Set("Retry-After", "60")
		input := quotaTestInput(http.StatusForbidden, openRouterWorkspace403Body)
		input.Header = header
		verdict := ClassifyQuotaError("openrouter", "", input)
		if verdict.Exhausted {
			t.Fatalf("workspace budget must not exhaust the key, got %+v", verdict)
		}
		if verdict.Kind != QuotaErrorNone {
			t.Errorf("kind = %q, want %q", verdict.Kind, QuotaErrorNone)
		}
		if verdict.Transient {
			t.Errorf("workspace budget must not be transient, got %+v", verdict)
		}
		if verdict.RetryAfter != 60*time.Second {
			t.Errorf("RetryAfter = %v, want 60s", verdict.RetryAfter)
		}
		if !verdict.ResetsAt.Equal(openRouterTestResetsAtTime) {
			t.Errorf("ResetsAt = %v, want %v", verdict.ResetsAt, openRouterTestResetsAtTime)
		}
	})

	t.Run("guardrail budget is not key exhaustion", func(t *testing.T) {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusForbidden, openRouterGuardrail403Body))
		if verdict.Exhausted {
			t.Fatalf("guardrail budget must not exhaust the key, got %+v", verdict)
		}
		if verdict.Transient {
			t.Fatalf("guardrail budget must not be transient, got %+v", verdict)
		}
	})

	t.Run("in-flight budget is transient, not key exhaustion", func(t *testing.T) {
		body := `{"error":{"code":403,"metadata":{"limit_source":"openrouter_in_flight_budget"}}}`
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusForbidden, body))
		if verdict.Exhausted {
			t.Fatalf("in-flight budget on 403 must not exhaust the key, got %+v", verdict)
		}
		if !verdict.Transient {
			t.Fatalf("in-flight budget on 403 must be marked transient, got %+v", verdict)
		}
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{"no metadata", `{"error":{"code":403,"message":"Forbidden"}}`},
		{"html body", `<html><body>Forbidden</body></html>`},
		{"malformed json", `{"error":`},
		{"empty body", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusForbidden, tc.body))
			if verdict.Exhausted {
				t.Fatalf("403 with %s must not exhaust the key, got %+v", tc.name, verdict)
			}
			if verdict.Transient {
				t.Fatalf("403 with %s must not be transient, got %+v", tc.name, verdict)
			}
		})
	}
}

func TestOpenRouterQuotaErrorTooManyRequestsIsNotExhaustion(t *testing.T) {
	header := http.Header{}
	header.Set("Retry-After", "5")
	bodies := []string{
		openRouterRateLimitBody,
		`{"error":{"code":429,"message":"rate limit","metadata":{"limit_source":"openrouter_key_limit"}}}`,
		`{"error":{"code":429,"message":"rate limit","metadata":{"limit_source":"openrouter_credits"}}}`,
		`{"error":{"code":429,"type":"insufficient_quota"}}`,
	}
	for _, body := range bodies {
		verdict := ClassifyQuotaError("openrouter", "", QuotaErrorInput{
			StatusCode: http.StatusTooManyRequests,
			Header:     header,
			Body:       []byte(body),
		})
		if verdict.Exhausted || verdict.Transient || verdict.Kind != QuotaErrorNone {
			t.Errorf("OpenRouter 429 must not be quota exhaustion, body %q gave %+v", body, verdict)
		}
	}
}

func TestOpenRouterQuotaErrorOtherStatusesAreNotExhaustion(t *testing.T) {
	for _, status := range []int{400, 401, 404, 500, 502, 503} {
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(status, openRouterKeyLimit402Body))
		if verdict.Exhausted {
			t.Errorf("OpenRouter %d must not be quota exhaustion, got %+v", status, verdict)
		}
	}
}

func TestOpenRouterQuotaErrorResetsAtParsing(t *testing.T) {
	t.Run("valid resets_at on key limit", func(t *testing.T) {
		body := `{"error":{"code":403,"metadata":{"limit_source":"openrouter_key_limit","resets_at":"2030-01-02T03:04:05Z"}}}`
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusForbidden, body))
		if !verdict.Exhausted || !verdict.ResetsAt.Equal(openRouterTestResetsAtTime) {
			t.Fatalf("403 key limit with resets_at = %+v", verdict)
		}
	})

	t.Run("malformed resets_at is ignored", func(t *testing.T) {
		body := `{"error":{"code":402,"metadata":{"limit_source":"openrouter_credits","resets_at":"not-a-time"}}}`
		verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, body))
		if !verdict.Exhausted || !verdict.ResetsAt.IsZero() {
			t.Fatalf("402 credits with malformed resets_at = %+v", verdict)
		}
	})
}

func TestOpenRouterQuotaErrorTopLevelMetadataTolerated(t *testing.T) {
	body := `{"type":"error","error":{"type":"forbidden"},"metadata":{"limit_source":"openrouter_key_limit"}}`
	verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusForbidden, body))
	if !verdict.Exhausted || verdict.Kind != QuotaErrorQuota {
		t.Fatalf("top-level metadata key limit = %+v, want exhausted quota", verdict)
	}
}

func TestOpenRouterQuotaErrorReasonDoesNotLeakBody(t *testing.T) {
	body := `{"error":{"code":402,"message":"secret sk-or-v1-should-not-leak","metadata":{"limit_source":"openrouter_custom_secret_source"}}}`
	verdict := ClassifyQuotaError("openrouter", "", quotaTestInput(http.StatusPaymentRequired, body))
	if verdict.Exhausted {
		t.Fatalf("unknown limit source must not exhaust the key, got %+v", verdict)
	}
	for _, leaked := range []string{"sk-or-v1", "custom_secret_source"} {
		if strings.Contains(verdict.Reason, leaked) {
			t.Errorf("reason %q leaks body content %q", verdict.Reason, leaked)
		}
	}
}
