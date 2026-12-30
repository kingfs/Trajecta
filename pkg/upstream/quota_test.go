package upstream

import (
	"net/http"
	"strings"
	"testing"
)

func quotaTestInput(status int, body string) QuotaErrorInput {
	return QuotaErrorInput{
		StatusCode: status,
		Header:     http.Header{},
		Body:       []byte(body),
	}
}

func TestClassifyQuotaErrorDefault402(t *testing.T) {
	body := `{"error":{"message":"insufficient balance for key sk-or-v1-secret-should-not-leak"}}`
	verdict := ClassifyQuotaError("openai", "", quotaTestInput(http.StatusPaymentRequired, body))
	if !verdict.Exhausted {
		t.Fatal("default 402 must be classified as exhausted")
	}
	if verdict.Kind != QuotaErrorCredit {
		t.Errorf("default 402 kind = %q, want %q", verdict.Kind, QuotaErrorCredit)
	}
	if verdict.Reason == "" {
		t.Error("default 402 reason is empty")
	}
	for _, leaked := range []string{"sk-or-v1-secret", "insufficient balance"} {
		if strings.Contains(verdict.Reason, leaked) {
			t.Errorf("default 402 reason %q leaks upstream text %q", verdict.Reason, leaked)
		}
	}
	if verdict.RetryAfter != 0 || !verdict.ResetsAt.IsZero() {
		t.Errorf("default 402 must leave RetryAfter/ResetsAt zero, got %v/%v", verdict.RetryAfter, verdict.ResetsAt)
	}
}

func TestClassifyQuotaErrorDefault402NilHeaderAndBody(t *testing.T) {
	verdict := ClassifyQuotaError("openai", "", QuotaErrorInput{StatusCode: http.StatusPaymentRequired})
	if !verdict.Exhausted || verdict.Kind != QuotaErrorCredit {
		t.Fatalf("default 402 with nil header/body = %+v, want exhausted credit", verdict)
	}
}

func TestClassifyQuotaErrorDefault429ExplicitQuotaCodes(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantKind QuotaErrorKind
	}{
		{"insufficient_quota code", `{"error":{"code":"insufficient_quota","message":"x"}}`, QuotaErrorCredit},
		{"insufficient_quota type", `{"error":{"type":"insufficient_quota"}}`, QuotaErrorCredit},
		{"usage_limit_reached type", `{"error":{"type":"usage_limit_reached"}}`, QuotaErrorQuota},
		{"quota_exceeded upper case", `{"error":{"code":"QUOTA_EXCEEDED"}}`, QuotaErrorQuota},
		{"mixed case type", `{"error":{"type":"Usage_Limit_Reached"}}`, QuotaErrorQuota},
		{"billing_hard_limit_reached code", `{"error":{"code":"billing_hard_limit_reached"}}`, QuotaErrorCredit},
		{"top-level quota code", `{"code":"quota_exceeded"}`, QuotaErrorQuota},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verdict := ClassifyQuotaError("openai", "", quotaTestInput(http.StatusTooManyRequests, tc.body))
			if !verdict.Exhausted {
				t.Fatalf("default 429 with explicit quota code must be exhausted, got %+v", verdict)
			}
			if verdict.Kind != tc.wantKind {
				t.Errorf("kind = %q, want %q", verdict.Kind, tc.wantKind)
			}
			if verdict.Reason == "" {
				t.Error("reason is empty")
			}
			if verdict.RetryAfter != 0 || !verdict.ResetsAt.IsZero() {
				t.Errorf("default classifier must leave RetryAfter/ResetsAt zero, got %v/%v", verdict.RetryAfter, verdict.ResetsAt)
			}
		})
	}
}

func TestClassifyQuotaErrorDefault429NotQuota(t *testing.T) {
	bodies := []struct {
		name string
		body string
	}{
		{"ordinary rate limit", `{"error":{"type":"rate_limit_error","message":"Rate limit exceeded"}}`},
		{"resource exhausted error type", `{"error":{"type":"RESOURCE_EXHAUSTED","message":"quota"}}`},
		{"google resource exhausted status", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Resource exhausted"}}`},
		{"unrelated code", `{"error":{"code":"too_many_requests"}}`},
		{"plain text", `insufficient_quota used to live here`},
		{"empty", ``},
		{"html", `<html><body>429 Too Many Requests</body></html>`},
		{"json array", `[{"error":{"code":"insufficient_quota"}}]`},
		{"malformed json", `{"error":{"code":"insufficient_quota"`},
	}
	for _, tc := range bodies {
		t.Run(tc.name, func(t *testing.T) {
			verdict := ClassifyQuotaError("openai", "", quotaTestInput(http.StatusTooManyRequests, tc.body))
			if verdict.Exhausted {
				t.Fatalf("ordinary 429 must not be exhaustion, got %+v", verdict)
			}
			if verdict.Kind != QuotaErrorNone || verdict.Reason != "" || verdict.RetryAfter != 0 || !verdict.ResetsAt.IsZero() {
				t.Errorf("ordinary 429 verdict must be zero, got %+v", verdict)
			}
		})
	}
}

func TestClassifyQuotaErrorDefaultOtherStatusesNotExhausted(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 408, 418, 500, 502, 503, 504} {
		for _, body := range []string{
			`{"error":{"message":"boom"}}`,
			`{"error":{"code":"insufficient_quota"}}`,
		} {
			verdict := ClassifyQuotaError("openai", "", quotaTestInput(status, body))
			if verdict.Exhausted || verdict.Kind != QuotaErrorNone || verdict.Reason != "" {
				t.Errorf("status %d body %q must not be exhaustion, got %+v", status, body, verdict)
			}
		}
	}
}

func TestClassifyQuotaErrorUnknownPresetAndEmptyInput(t *testing.T) {
	for _, tc := range []struct{ preset, plan string }{
		{"", ""},
		{"   ", "   "},
		{"not_a_real_preset", ""},
		{"not_a_real_preset", "some-plan"},
	} {
		verdict := ClassifyQuotaError(tc.preset, tc.plan, QuotaErrorInput{})
		if verdict.Exhausted || verdict.Kind != QuotaErrorNone || verdict.Reason != "" || verdict.RetryAfter != 0 || !verdict.ResetsAt.IsZero() {
			t.Errorf("ClassifyQuotaError(%q, %q, empty) = %+v, want zero verdict", tc.preset, tc.plan, verdict)
		}
	}
	verdict := ClassifyQuotaError("not_a_real_preset", "", quotaTestInput(http.StatusPaymentRequired, ""))
	if !verdict.Exhausted || verdict.Kind != QuotaErrorCredit {
		t.Fatalf("unknown preset 402 = %+v, want default exhausted credit", verdict)
	}
}

func TestResolveQuotaTarget(t *testing.T) {
	tests := []struct {
		preset     string
		plan       string
		wantPreset string
		wantPlan   string
	}{
		{"qwen_coding", "", "alibaba", "coding"},
		{"qwen_coding", "custom-plan", "alibaba", "custom_plan"},
		{"qwen_coding", "  Custom Plan  ", "alibaba", "custom_plan"},
		{"qwen_coding_anthropic", "", "alibaba", "coding"},
		{"qwen_coding_intl_anthropic", "", "alibaba_intl", "coding"},
		{"kimi_coding", "", "moonshot", "kimi_code"},
		{"  qwen_coding  ", "   ", "alibaba", "coding"},
		{"dashscope", "", "alibaba", ""},
		{"openrouter", "", "openrouter", ""},
		{"opencode_go", "", "opencode_go", ""},
		{"unknown_preset", "p", "unknown_preset", "p"},
		{"", "", "", ""},
	}
	for _, tc := range tests {
		gotPreset, gotPlan := resolveQuotaTarget(tc.preset, tc.plan)
		if gotPreset != tc.wantPreset || gotPlan != tc.wantPlan {
			t.Errorf("resolveQuotaTarget(%q, %q) = (%q, %q), want (%q, %q)",
				tc.preset, tc.plan, gotPreset, gotPlan, tc.wantPreset, tc.wantPlan)
		}
	}
}

func TestClassifyQuotaErrorResolvesAliasAndHiddenLegacyToCanonicalHook(t *testing.T) {
	originalPresets := builtinPresets
	originalIndex := presetIndex
	originalAliases := presetAliases
	defer func() {
		builtinPresets = originalPresets
		presetIndex = originalIndex
		presetAliases = originalAliases
	}()

	var captured QuotaErrorInput
	builtinPresets = append(append([]Preset(nil), originalPresets...),
		Preset{
			ID:   "quota_probe_target",
			Name: "Quota Probe",
			Kind: KindVendor,
			QuotaError: func(input QuotaErrorInput) QuotaErrorVerdict {
				captured = input
				return QuotaErrorVerdict{Exhausted: true, Kind: QuotaErrorQuota, Reason: "quota probe"}
			},
		},
		Preset{
			ID:     "quota_probe_legacy",
			Name:   "Quota Probe Legacy",
			Kind:   KindVendor,
			Hidden: true,
			Replacement: &PresetReplacement{
				PresetID: "quota_probe_target",
				Plan:     "legacy-plan",
			},
		},
		Preset{
			ID:     "quota_probe_kimi_legacy",
			Name:   "Quota Probe Kimi Legacy",
			Kind:   KindVendor,
			Hidden: true,
			Replacement: &PresetReplacement{
				PresetID: "quota_probe_target",
				Plan:     "kimi-code",
			},
		},
		Preset{
			ID:     "quota_probe_openrouter_legacy",
			Name:   "Quota Probe OpenRouter Legacy",
			Kind:   KindRelay,
			Hidden: true,
			Replacement: &PresetReplacement{
				PresetID: "openrouter",
				Plan:     "legacy-openrouter-plan",
			},
		},
	)
	presetIndex = make(map[string]int, len(builtinPresets))
	for i, preset := range builtinPresets {
		presetIndex[normalizeKey(preset.ID)] = i
	}
	presetAliases = make(map[string]string, len(originalAliases)+1)
	for alias, target := range originalAliases {
		presetAliases[alias] = target
	}
	presetAliases["quota_probe_alias"] = "quota_probe_target"

	// A hidden legacy preset with an empty plan adopts the replacement plan.
	verdict := ClassifyQuotaError("quota_probe_legacy", "", quotaTestInput(http.StatusTooManyRequests, "{}"))
	if !verdict.Exhausted || verdict.Reason != "quota probe" {
		t.Fatalf("hidden legacy preset did not use canonical hook: %+v", verdict)
	}
	if captured.PresetID != "quota_probe_target" || captured.PlanID != "legacy_plan" {
		t.Fatalf("canonical hook input = (%q, %q), want (quota_probe_target, legacy_plan)", captured.PresetID, captured.PlanID)
	}

	// An explicit plan wins over the replacement plan.
	verdict = ClassifyQuotaError("quota_probe_legacy", "explicit-plan", quotaTestInput(0, ""))
	if !verdict.Exhausted {
		t.Fatalf("hidden legacy preset with explicit plan did not reach hook: %+v", verdict)
	}
	if captured.PresetID != "quota_probe_target" || captured.PlanID != "explicit_plan" {
		t.Fatalf("canonical hook input = (%q, %q), want (quota_probe_target, explicit_plan)", captured.PresetID, captured.PlanID)
	}

	// A hidden legacy replacement plan is normalized the same way as runtime
	// resolution (kimi-code -> kimi_code) before reaching the hook.
	verdict = ClassifyQuotaError("quota_probe_kimi_legacy", "", quotaTestInput(0, ""))
	if !verdict.Exhausted {
		t.Fatalf("hidden legacy preset with kimi-code replacement did not reach hook: %+v", verdict)
	}
	if captured.PresetID != "quota_probe_target" || captured.PlanID != "kimi_code" {
		t.Fatalf("canonical hook input = (%q, %q), want (quota_probe_target, kimi_code)", captured.PresetID, captured.PlanID)
	}

	// An alias resolves to the canonical preset before calling its hook.
	verdict = ClassifyQuotaError("quota_probe_alias", "", quotaTestInput(0, ""))
	if !verdict.Exhausted {
		t.Fatalf("alias did not reach canonical hook: %+v", verdict)
	}
	if captured.PresetID != "quota_probe_target" || captured.PlanID != "" {
		t.Fatalf("canonical hook input = (%q, %q), want (quota_probe_target, empty plan)", captured.PresetID, captured.PlanID)
	}

	// A hidden legacy preset pointing at a real catalog preset reaches that
	// preset's hook: OpenRouter's in-flight 402 is not exhaustion even though
	// the generic 402 default would be.
	inFlightBody := `{"error":{"code":402,"metadata":{"limit_source":"openrouter_in_flight_budget"}}}`
	verdict = ClassifyQuotaError("quota_probe_openrouter_legacy", "", quotaTestInput(http.StatusPaymentRequired, inFlightBody))
	if verdict.Exhausted || verdict.Kind != QuotaErrorNone {
		t.Fatalf("hidden legacy OpenRouter preset did not use canonical OpenRouter hook: %+v", verdict)
	}
}

func TestQuotaErrorHooksAreRegisteredOnCatalogPresets(t *testing.T) {
	for _, id := range []string{"opencode_go", "openrouter"} {
		preset, ok := LookupPreset(id)
		if !ok {
			t.Fatalf("preset %q not found", id)
		}
		if preset.Hidden {
			t.Errorf("preset %q must be visible", id)
		}
		if preset.QuotaError == nil {
			t.Errorf("preset %q has no QuotaError hook", id)
		}
		if cloned := clonePreset(preset); cloned.QuotaError == nil {
			t.Errorf("cloned preset %q lost its QuotaError hook", id)
		}
	}
	for _, id := range []string{"openai", "anthropic", "deepseek", "opencode"} {
		preset, ok := LookupPreset(id)
		if !ok {
			continue
		}
		if preset.QuotaError != nil {
			t.Errorf("preset %q should use the generic default classifier, not a hook", id)
		}
	}
	for _, preset := range VisiblePresets() {
		if preset.ID == "openrouter" && preset.QuotaError == nil {
			t.Error("VisiblePresets copy of openrouter lost its QuotaError hook")
		}
	}
}
