package upstream

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	openCodeGoFiveHourBody = `{"error":{"type":"GoUsageLimitError","message":"5 hour limit reached. Resets in 2hr 15min."},"metadata":{"limitName":"5 hour"}}`
	openCodeGoWeeklyBody   = `{"type":"error","error":{"type":"GoUsageLimitError","message":"Weekly limit reached. Resets in 3 days."},"metadata":{"limitName":"weekly"}}`
	openCodeGoMonthlyBody  = `{"error":{"type":"GoUsageLimitError","message":"Monthly limit reached. Resets in 45min."},"metadata":{"limitName":"monthly"}}`
)

func TestOpenCodeGoQuotaErrorUsageLimitVerdicts(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		header     http.Header
		wantReason string
		wantRetry  time.Duration
	}{
		{
			name:       "five hour with reset phrase",
			body:       openCodeGoFiveHourBody,
			wantReason: "OpenCode Go 5-hour usage limit reached",
			wantRetry:  2*time.Hour + 15*time.Minute,
		},
		{
			name:       "weekly anthropic error shape",
			body:       openCodeGoWeeklyBody,
			wantReason: "OpenCode Go weekly usage limit reached",
			wantRetry:  3 * 24 * time.Hour,
		},
		{
			name:       "monthly prefers Retry-After over message",
			body:       openCodeGoMonthlyBody,
			header:     http.Header{"Retry-After": []string{"120"}},
			wantReason: "OpenCode Go monthly usage limit reached",
			wantRetry:  120 * time.Second,
		},
		{
			name:       "monthly without reset hint",
			body:       `{"error":{"type":"GoUsageLimitError","message":"Monthly limit reached."},"metadata":{"limitName":"monthly"}}`,
			wantReason: "OpenCode Go monthly usage limit reached",
			wantRetry:  0,
		},
		{
			name:       "top-level type",
			body:       `{"type":"GoUsageLimitError","message":"limit reached"}`,
			wantReason: "OpenCode Go usage limit reached",
			wantRetry:  0,
		},
		{
			name:       "case-insensitive type",
			body:       `{"error":{"type":"gousagelimiterror","message":"limit reached"}}`,
			wantReason: "OpenCode Go usage limit reached",
			wantRetry:  0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := quotaTestInput(http.StatusTooManyRequests, tc.body)
			if tc.header != nil {
				input.Header = tc.header
			}
			verdict := ClassifyQuotaError("opencode_go", "", input)
			if !verdict.Exhausted {
				t.Fatalf("GoUsageLimitError must be exhaustion, got %+v", verdict)
			}
			if verdict.Kind != QuotaErrorQuota {
				t.Errorf("kind = %q, want %q", verdict.Kind, QuotaErrorQuota)
			}
			if verdict.Reason != tc.wantReason {
				t.Errorf("reason = %q, want %q", verdict.Reason, tc.wantReason)
			}
			if verdict.RetryAfter != tc.wantRetry {
				t.Errorf("RetryAfter = %v, want %v", verdict.RetryAfter, tc.wantRetry)
			}
			if !verdict.ResetsAt.IsZero() {
				t.Errorf("ResetsAt = %v, want zero", verdict.ResetsAt)
			}
		})
	}
}

func TestOpenCodeGoQuotaErrorRetryAfterHTTPDate(t *testing.T) {
	until := time.Now().Add(2 * time.Minute).UTC().Truncate(time.Second)
	header := http.Header{}
	header.Set("Retry-After", until.Format(http.TimeFormat))
	input := quotaTestInput(http.StatusTooManyRequests, openCodeGoMonthlyBody)
	input.Header = header
	verdict := ClassifyQuotaError("opencode_go", "", input)
	if !verdict.Exhausted || verdict.Kind != QuotaErrorQuota {
		t.Fatalf("expected quota verdict, got %+v", verdict)
	}
	if verdict.RetryAfter <= time.Minute || verdict.RetryAfter > 2*time.Minute {
		t.Errorf("RetryAfter = %v, want about 2m from HTTP-date", verdict.RetryAfter)
	}
}

func TestOpenCodeGoQuotaErrorLimitNames(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantReason string
	}{
		{
			name:       "missing metadata",
			body:       `{"error":{"type":"GoUsageLimitError","message":"limit reached"}}`,
			wantReason: "OpenCode Go usage limit reached",
		},
		{
			name:       "unknown limit name",
			body:       `{"error":{"type":"GoUsageLimitError"},"metadata":{"limitName":"custom window"}}`,
			wantReason: "OpenCode Go usage limit reached",
		},
		{
			name:       "hyphenated five hour",
			body:       `{"error":{"type":"GoUsageLimitError"},"metadata":{"limitName":"5-hour"}}`,
			wantReason: "OpenCode Go 5-hour usage limit reached",
		},
		{
			name:       "five h shorthand",
			body:       `{"error":{"type":"GoUsageLimitError"},"metadata":{"limitName":"5h"}}`,
			wantReason: "OpenCode Go 5-hour usage limit reached",
		},
		{
			name:       "metadata under error",
			body:       `{"error":{"type":"GoUsageLimitError","metadata":{"limitName":"weekly"}}}`,
			wantReason: "OpenCode Go weekly usage limit reached",
		},
		{
			name:       "snake case limit name",
			body:       `{"error":{"type":"GoUsageLimitError"},"metadata":{"limit_name":"monthly"}}`,
			wantReason: "OpenCode Go monthly usage limit reached",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verdict := ClassifyQuotaError("opencode_go", "", quotaTestInput(http.StatusTooManyRequests, tc.body))
			if !verdict.Exhausted || verdict.Kind != QuotaErrorQuota {
				t.Fatalf("expected quota exhaustion, got %+v", verdict)
			}
			if verdict.Reason != tc.wantReason {
				t.Errorf("reason = %q, want %q", verdict.Reason, tc.wantReason)
			}
		})
	}
}

func TestOpenCodeGoQuotaErrorReasonDoesNotLeakMessage(t *testing.T) {
	body := `{"error":{"type":"GoUsageLimitError","message":"5 hour limit reached for sk-secret-key. Resets in 30min."},"metadata":{"limitName":"5 hour"}}`
	verdict := ClassifyQuotaError("opencode_go", "", quotaTestInput(http.StatusTooManyRequests, body))
	if !verdict.Exhausted {
		t.Fatal("expected exhaustion")
	}
	if strings.Contains(verdict.Reason, "sk-secret-key") {
		t.Errorf("reason %q leaks key material", verdict.Reason)
	}
	if verdict.RetryAfter != 30*time.Minute {
		t.Errorf("RetryAfter = %v, want 30m", verdict.RetryAfter)
	}
}

func TestOpenCodeGoQuotaErrorIgnoresOtherErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"ordinary rate limit", http.StatusTooManyRequests, `{"error":{"type":"RateLimitError","message":"Too many requests. Resets in 10min."}}`},
		{"json message mentions identifier", http.StatusTooManyRequests, `{"error":{"type":"OtherError","message":"upstream GoUsageLimitError wrapper"}}`},
		{"json top-level message mentions identifier", http.StatusTooManyRequests, `{"message":"GoUsageLimitError: 5 hour limit reached. Resets in 20min."}`},
		{"resource exhausted", http.StatusTooManyRequests, `{"error":{"type":"RESOURCE_EXHAUSTED","message":"Resource exhausted"}}`},
		{"explicit quota code without GoUsageLimitError", http.StatusTooManyRequests, `{"error":{"type":"insufficient_quota","message":"quota"}}`},
		{"bad request", http.StatusBadRequest, `{"error":{"type":"UnknownError","message":"bad request"}}`},
		{"server error", http.StatusInternalServerError, `{"error":{"message":"internal error"}}`},
		{"html body", http.StatusTooManyRequests, `<html><body>Too Many Requests</body></html>`},
		{"empty body", http.StatusTooManyRequests, ``},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verdict := ClassifyQuotaError("opencode_go", "", quotaTestInput(tc.status, tc.body))
			if verdict.Exhausted || verdict.Kind != QuotaErrorNone || verdict.Reason != "" {
				t.Fatalf("non-GoUsageLimitError must not be exhaustion, got %+v", verdict)
			}
		})
	}
}

func TestOpenCodeGoQuotaErrorPaymentRequiredFallsBackToCredit(t *testing.T) {
	verdict := ClassifyQuotaError("opencode_go", "", quotaTestInput(http.StatusPaymentRequired, `{"error":{"message":"payment required"}}`))
	if !verdict.Exhausted || verdict.Kind != QuotaErrorCredit {
		t.Fatalf("OpenCode Go 402 = %+v, want default exhausted credit", verdict)
	}
}

func TestOpenCodeGoQuotaErrorPlainTextGoUsageLimit(t *testing.T) {
	body := "GoUsageLimitError: 5 hour limit reached. Resets in 20min"
	verdict := ClassifyQuotaError("opencode_go", "", quotaTestInput(http.StatusTooManyRequests, body))
	if !verdict.Exhausted || verdict.Kind != QuotaErrorQuota {
		t.Fatalf("plain-text GoUsageLimitError = %+v, want quota exhaustion", verdict)
	}
	if verdict.Reason != "OpenCode Go usage limit reached" {
		t.Errorf("reason = %q, want generic reason", verdict.Reason)
	}
	if verdict.RetryAfter != 20*time.Minute {
		t.Errorf("RetryAfter = %v, want 20m", verdict.RetryAfter)
	}
}

func TestOpenCodeGoQuotaErrorIgnoresInvalidRetryAfterAndFallsBackToMessage(t *testing.T) {
	header := http.Header{}
	header.Set("Retry-After", "not-a-delay")
	input := quotaTestInput(http.StatusTooManyRequests, openCodeGoFiveHourBody)
	input.Header = header
	verdict := ClassifyQuotaError("opencode_go", "", input)
	if verdict.RetryAfter != 2*time.Hour+15*time.Minute {
		t.Errorf("RetryAfter = %v, want message fallback 2h15m", verdict.RetryAfter)
	}
}

func TestParseOpenCodeResetDuration(t *testing.T) {
	tests := []struct {
		message string
		want    time.Duration
	}{
		{"Resets in 2hr 15min", 2*time.Hour + 15*time.Minute},
		{"Resets in 45min", 45 * time.Minute},
		{"Resets in 3 days", 3 * 24 * time.Hour},
		{"Resets in 2h 15m", 2*time.Hour + 15*time.Minute},
		{"Resets in 1 hour 30 minutes", 90 * time.Minute},
		{"Resets in 1.5 hours", 90 * time.Minute},
		{"Resets in 30 seconds", 30 * time.Second},
		{"Resets in 1 week", 7 * 24 * time.Hour},
		{"Resets in 2 months", 60 * 24 * time.Hour},
		{"5 hour limit reached. Resets in 2hr 15min. Upgrade for more.", 2*time.Hour + 15*time.Minute},
		{"Resets in 2hr 15min (5 hour limit)", 2*time.Hour + 15*time.Minute},
		{"Resets in 2hr, 15min", 2*time.Hour + 15*time.Minute},
		{"Resets in 2 hours and 15 minutes", 2*time.Hour + 15*time.Minute},
		{"Resets in 2 hrs 15 mins", 2*time.Hour + 15*time.Minute},
		{"Resets in: 45min", 45 * time.Minute},
		{"Resets in soon", 0},
		{"No reset information here", 0},
		{"", 0},
	}
	for _, tc := range tests {
		if got := parseOpenCodeResetDuration(tc.message); got != tc.want {
			t.Errorf("parseOpenCodeResetDuration(%q) = %v, want %v", tc.message, got, tc.want)
		}
	}
}
