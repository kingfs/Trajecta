package router

import (
	"sort"
	"strings"
	"time"
)

const (
	// defaultCredentialQuotaRest is the fallback cooldown for a provider that
	// reports quota/credit exhaustion without saying when it comes back. A
	// shorter probe is safer than sleeping through a reset we cannot read: a
	// key that is still spent simply gets another cooldown when it is tried.
	defaultCredentialQuotaRest = 15 * time.Minute
	// maxCredentialQuotaRest bounds a provider-supplied reset timestamp so a
	// malformed or absurd date cannot sideline a key for months.
	maxCredentialQuotaRest = 8 * 24 * time.Hour
)

type credentialQuotaRest struct {
	Until  time.Time
	Kind   string
	Reason string
}

// credentialPoolRuntime is the in-memory drain state of a channel's key pool.
// The configured order follows the credential rows; the runtime order rotates
// exhausted or disabled keys to the back and is never pulled back by an earlier
// key recovering, which is the drain policy.
type credentialPoolRuntime struct {
	configuredOrder []string
	order           []string
	rests           map[string]credentialQuotaRest
}

// CredentialRuntimeStatus is the public read view of one pooled credential's
// routing state. The Monitor merges it with the stored credential rows.
type CredentialRuntimeStatus struct {
	ChannelID     string    `json:"channel_id"`
	CredentialID  string    `json:"credential_id"`
	TargetID      string    `json:"-"`
	RouteTargetID string    `json:"-"`
	Active        bool      `json:"active"`
	RestUntil     time.Time `json:"quota_rest_until,omitempty"`
	RestKind      string    `json:"quota_rest_kind,omitempty"`
	RestReason    string    `json:"quota_rest_reason,omitempty"`
}

// buildCredentialPoolsLocked computes the next pool state while preserving the
// runtime rotation and quota rests for credentials that survived a reload. The
// caller must hold r.mu for writing (or be constructing the router).
func buildCredentialPools(targets []*Target, previous map[string]*credentialPoolRuntime, oldTargets map[string]*Target) map[string]*credentialPoolRuntime {
	byChannel := map[string][]*Target{}
	for _, target := range targets {
		if target == nil || target.CredentialPoolSize <= 1 {
			continue
		}
		byChannel[target.ChannelID] = append(byChannel[target.ChannelID], target)
	}
	if len(byChannel) == 0 {
		return map[string]*credentialPoolRuntime{}
	}
	next := make(map[string]*credentialPoolRuntime, len(byChannel))
	now := time.Now()
	for channelID, group := range byChannel {
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].CredentialOrder != group[j].CredentialOrder {
				return group[i].CredentialOrder < group[j].CredentialOrder
			}
			return group[i].ID < group[j].ID
		})
		configured := make([]string, 0, len(group))
		for _, target := range group {
			configured = append(configured, target.ID)
		}
		runtimeOrder := append([]string(nil), configured...)
		var old *credentialPoolRuntime
		if previous != nil {
			old = previous[channelID]
		}
		if old != nil && relativeOrderUnchanged(old.configuredOrder, configured) {
			known := make(map[string]struct{}, len(configured))
			for _, id := range configured {
				known[id] = struct{}{}
			}
			preserved := make([]string, 0, len(configured))
			for _, id := range old.order {
				if _, ok := known[id]; ok {
					preserved = append(preserved, id)
				}
			}
			seen := make(map[string]struct{}, len(preserved))
			for _, id := range preserved {
				seen[id] = struct{}{}
			}
			for _, id := range configured {
				if _, ok := seen[id]; !ok {
					preserved = append(preserved, id)
				}
			}
			if len(preserved) == len(configured) {
				runtimeOrder = preserved
			}
		}
		state := &credentialPoolRuntime{
			configuredOrder: configured,
			order:           runtimeOrder,
			rests:           map[string]credentialQuotaRest{},
		}
		if old != nil {
			for _, target := range group {
				rest, ok := old.rests[target.ID]
				if !ok || !rest.Until.After(now) {
					continue
				}
				// A replaced key is a new credential for this purpose: an old
				// quota cooldown belongs to the old key material.
				if oldTarget := oldTargets[target.ID]; oldTarget != nil && oldTarget.Upstream.APIKey != target.Upstream.APIKey {
					continue
				}
				state.rests[target.ID] = rest
			}
		}
		next[channelID] = state
	}
	return next
}

// relativeOrderUnchanged reports whether the credentials shared by both
// configured orders keep the same relative order. Additions and removals do
// not reset the runtime rotation; an operator reordering the keys does.
func relativeOrderUnchanged(previous, next []string) bool {
	if len(previous) == 0 || len(next) == 0 {
		return len(previous) == 0 && len(next) == 0
	}
	nextPos := make(map[string]int, len(next))
	for i, id := range next {
		nextPos[id] = i
	}
	last := -1
	common := 0
	for _, id := range previous {
		pos, ok := nextPos[id]
		if !ok {
			continue
		}
		if pos < last {
			return false
		}
		last = pos
		common++
	}
	return common > 0
}

func (r *Router) initializeCredentialPoolsLocked() {
	r.credentialPools = buildCredentialPools(r.targets, nil, nil)
}

// rebuildCredentialPoolsLocked preserves the drain order and active rests for
// credentials that still exist and still carry the same key material.
func (r *Router) rebuildCredentialPoolsLocked(nextTargets []*Target) {
	oldTargets := make(map[string]*Target, len(r.targets))
	for _, target := range r.targets {
		oldTargets[target.ID] = target
	}
	r.credentialPools = buildCredentialPools(nextTargets, r.credentialPools, oldTargets)
}

// credentialRestActiveLocked reports an unexpired quota cooldown for a target.
// The caller holds r.mu (read or write).
func (r *Router) credentialRestActiveLocked(target *Target, now time.Time) (credentialQuotaRest, bool) {
	if r == nil || target == nil || target.CredentialPoolSize <= 1 {
		return credentialQuotaRest{}, false
	}
	pool := r.credentialPools[target.ChannelID]
	if pool == nil {
		return credentialQuotaRest{}, false
	}
	rest, ok := pool.rests[target.ID]
	if !ok || !rest.Until.After(now) {
		return credentialQuotaRest{}, false
	}
	return rest, true
}

// earliestCredentialRestFor returns the earliest active quota cooldown among
// targets that would otherwise be candidates, used to report a useful retry
// hint when every key is cooling.
func (r *Router) earliestCredentialRestFor(targets []*Target, now time.Time) (time.Time, bool) {
	var earliest time.Time
	for _, target := range targets {
		rest, ok := r.credentialRestActiveLocked(target, now)
		if !ok {
			continue
		}
		if earliest.IsZero() || rest.Until.Before(earliest) {
			earliest = rest.Until
		}
	}
	return earliest, !earliest.IsZero()
}

// reduceCredentialPoolsLocked picks the first eligible credential for every
// multi-key channel. Keys of one channel never compete through p2c: the channel
// remains one routing choice and its runtime queue decides which key goes
// first. Targets of channels without a pool pass through unchanged.
func (r *Router) reduceCredentialPoolsLocked(available []*Target) []*Target {
	if len(available) == 0 {
		return available
	}
	byID := make(map[string]*Target, len(available))
	poolChannels := make(map[string]struct{})
	for _, target := range available {
		byID[target.ID] = target
		if target.CredentialPoolSize > 1 {
			poolChannels[target.ChannelID] = struct{}{}
		}
	}
	if len(poolChannels) == 0 {
		return available
	}
	out := make([]*Target, 0, len(available))
	emitted := make(map[string]struct{}, len(poolChannels))
	for _, target := range available {
		if target.CredentialPoolSize <= 1 {
			out = append(out, target)
			continue
		}
		if _, done := emitted[target.ChannelID]; done {
			continue
		}
		emitted[target.ChannelID] = struct{}{}
		pool := r.credentialPools[target.ChannelID]
		if pool == nil {
			out = append(out, target)
			continue
		}
		picked := false
		for _, targetID := range pool.order {
			candidate := byID[targetID]
			if candidate == nil {
				continue
			}
			out = append(out, candidate)
			picked = true
			break
		}
		if !picked {
			// The pool state and the live target list can only diverge during
			// a transitional reload; never drop a channel that has a usable
			// key in that window.
			out = append(out, target)
		}
	}
	return out
}

// MarkCredentialQuotaExhausted applies a provider-classified quota/credit
// failure to a pooled key: it enters a quota cooldown and moves to the back of
// the channel's drain queue, and any sticky session bound to it is released.
// The operation is idempotent under concurrent failures of the same key.
//
// It returns false when the target is unknown or is not part of a key pool
// (single-key channels keep their historical failure behavior).
func (r *Router) MarkCredentialQuotaExhausted(targetID string, until time.Time, kind, reason string) bool {
	_, ok := r.markCredentialQuotaExhausted(targetID, "", false, until, kind, reason)
	return ok
}

// MarkCredentialQuotaExhaustedForTarget applies a quota failure only when the
// target's key material still matches the one that produced the failure. A
// request can finish after an operator replaced a credential's key via reload;
// the old key's quota verdict must not cool the replacement key. It returns the
// effective (clamped/merged) cooldown end so event attributes match runtime
// state.
func (r *Router) MarkCredentialQuotaExhaustedForTarget(target *Target, until time.Time, kind, reason string) (time.Time, bool) {
	if target == nil {
		return time.Time{}, false
	}
	return r.markCredentialQuotaExhausted(target.ID, target.Upstream.APIKey, true, until, kind, reason)
}

func (r *Router) markCredentialQuotaExhausted(targetID, apiKey string, checkKey bool, until time.Time, kind, reason string) (time.Time, bool) {
	if r == nil {
		return time.Time{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	var target *Target
	for _, candidate := range r.targets {
		if candidate.ID == targetID {
			target = candidate
			break
		}
	}
	if target == nil || target.CredentialPoolSize <= 1 {
		return time.Time{}, false
	}
	if checkKey && target.Upstream.APIKey != apiKey {
		return time.Time{}, false
	}
	pool := r.credentialPools[target.ChannelID]
	if pool == nil {
		return time.Time{}, false
	}
	now := time.Now()
	if !until.After(now) {
		until = now.Add(defaultCredentialQuotaRest)
	}
	if max := now.Add(maxCredentialQuotaRest); until.After(max) {
		until = max
	}
	previous, hadRest := pool.rests[target.ID]
	activeRest := hadRest && previous.Until.After(now)
	if !activeRest {
		pool.order = moveCredentialToBack(pool.order, target.ID)
	}
	rest := credentialQuotaRest{Until: until, Kind: strings.TrimSpace(kind), Reason: strings.TrimSpace(reason)}
	if hadRest && previous.Until.After(rest.Until) {
		rest.Until = previous.Until
	}
	pool.rests[target.ID] = rest
	if r.sticky != nil {
		r.sticky.ForgetTarget(target.RouteTargetID)
	}
	return rest.Until, true
}

// ClearCredentialQuotaRest removes an active quota cooldown without reordering
// the queue. It is useful for an operator-supplied reset after a top-up or for
// tests; normal expiry is lazy and needs no call.
func (r *Router) ClearCredentialQuotaRest(targetID string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, target := range r.targets {
		if target.ID != targetID {
			continue
		}
		pool := r.credentialPools[target.ChannelID]
		if pool == nil {
			return false
		}
		if _, ok := pool.rests[target.ID]; ok {
			delete(pool.rests, target.ID)
			return true
		}
		return false
	}
	return false
}

func moveCredentialToBack(order []string, targetID string) []string {
	next := make([]string, 0, len(order)+1)
	for _, id := range order {
		if id == targetID {
			continue
		}
		next = append(next, id)
	}
	// A target that predates the pool (or arrived through a live projection)
	// is appended too, so it is represented when the queue rotates later.
	next = append(next, targetID)
	return next
}

// CredentialRuntimeStatuses returns the live queue/rest view for every pooled
// credential. The Monitor merges this with persisted credential rows; disabled
// credentials have no route target and therefore no runtime row.
func (r *Router) CredentialRuntimeStatuses() []CredentialRuntimeStatus {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	now := time.Now()
	byID := make(map[string]*Target, len(r.targets))
	for _, target := range r.targets {
		byID[target.ID] = target
	}
	channels := make([]string, 0, len(r.credentialPools))
	for channelID := range r.credentialPools {
		channels = append(channels, channelID)
	}
	sort.Strings(channels)
	out := make([]CredentialRuntimeStatus, 0)
	seen := map[string]struct{}{}
	for _, channelID := range channels {
		pool := r.credentialPools[channelID]
		if pool == nil {
			continue
		}
		// The first ready credential in runtime order is the one the next
		// unbound request will use. Health states are deliberately separate:
		// an unhealthy front key is still the drain head while it recovers.
		activeID := ""
		for _, id := range pool.order {
			target := byID[id]
			if target == nil {
				continue
			}
			if _, rested := pool.rests[id]; rested && pool.rests[id].Until.After(now) {
				continue
			}
			activeID = id
			break
		}
		for _, id := range pool.order {
			target := byID[id]
			if target == nil {
				continue
			}
			seen[id] = struct{}{}
			status := CredentialRuntimeStatus{
				ChannelID:     target.ChannelID,
				CredentialID:  target.CredentialID,
				TargetID:      target.ID,
				RouteTargetID: target.RouteTargetID,
				Active:        id == activeID,
			}
			if rest, ok := pool.rests[id]; ok && rest.Until.After(now) {
				status.RestUntil = rest.Until
				status.RestKind = rest.Kind
				status.RestReason = rest.Reason
			}
			out = append(out, status)
		}
	}
	// Targets that somehow predate the recorded order still get a row, so the
	// Monitor does not silently hide a key.
	for _, target := range r.targets {
		if target.CredentialPoolSize <= 1 {
			continue
		}
		if _, ok := seen[target.ID]; ok {
			continue
		}
		out = append(out, CredentialRuntimeStatus{
			ChannelID:     target.ChannelID,
			CredentialID:  target.CredentialID,
			TargetID:      target.ID,
			RouteTargetID: target.RouteTargetID,
		})
	}
	return out
}
