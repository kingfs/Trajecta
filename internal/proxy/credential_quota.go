package proxy

import (
	"net/http"
	"time"

	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/pkg/upstream"
)

// quotaPoolEligible reports whether this target belongs to a multi-key channel.
// Single-key channels deliberately keep their historical failure behavior, so
// none of the quota classification or key rotation below applies to them.
func quotaPoolEligible(target *router.Target) bool {
	return target != nil && target.CredentialPoolSize > 1
}

// classifyCredentialQuota asks the provider plugin how to read an upstream
// failure. The path code never branches on provider names: the preset's
// QuotaError hook decides, and ClassifyQuotaError supplied the conservative
// default for providers without their own hook.
func classifyCredentialQuota(target *router.Target, status int, header http.Header, body []byte) upstream.QuotaErrorVerdict {
	if !quotaPoolEligible(target) {
		return upstream.QuotaErrorVerdict{}
	}
	return upstream.ClassifyQuotaError(target.Upstream.ProviderPreset, target.Upstream.Plan, upstream.QuotaErrorInput{
		PresetID:   target.Upstream.ProviderPreset,
		PlanID:     target.Upstream.Plan,
		StatusCode: status,
		Header:     header,
		Body:       body,
	})
}

// quotaRestUntil converts a provider verdict into the key's cooldown end. An
// explicit provider reset wins; a Retry-After / parsed "Resets in ..." is next;
// otherwise a conservative fallback lets the key be probed later.
func quotaRestUntil(verdict upstream.QuotaErrorVerdict, now time.Time) time.Time {
	if !verdict.ResetsAt.IsZero() && verdict.ResetsAt.After(now) {
		return verdict.ResetsAt
	}
	if verdict.RetryAfter > 0 {
		return now.Add(verdict.RetryAfter)
	}
	return now.Add(15 * time.Minute)
}

// applyCredentialQuota marks the selected key exhausted and moves it to the
// back of its channel's drain queue. It returns the cooldown end when applied.
func applyCredentialQuota(rtr *router.Router, target *router.Target, verdict upstream.QuotaErrorVerdict) (time.Time, bool) {
	if rtr == nil || !quotaPoolEligible(target) || !verdict.Exhausted {
		return time.Time{}, false
	}
	until := quotaRestUntil(verdict, time.Now())
	return rtr.MarkCredentialQuotaExhaustedForTarget(target, until, string(verdict.Kind), verdict.Reason)
}

// quotaRetryDelay resolves the retry hint a provider verdict carries for a
// transient (non-exhausted) condition. The plugin already parsed the provider's
// preferred shape; the raw header remains a fallback for verdicts that only
// expose the standard header. A missing or past hint yields nil so callers keep
// their normal backoff.
func quotaRetryDelay(header http.Header, verdict upstream.QuotaErrorVerdict, now time.Time) *time.Duration {
	var delay time.Duration
	switch {
	case verdict.RetryAfter > 0:
		delay = verdict.RetryAfter
	case verdict.ResetsAt.After(now):
		delay = verdict.ResetsAt.Sub(now)
	default:
		if parsed := parseRetryAfter(header.Get("Retry-After"), now); parsed != nil {
			delay = *parsed
		}
	}
	if delay <= 0 {
		return nil
	}
	return &delay
}
