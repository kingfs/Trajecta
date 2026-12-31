package router

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/routeplan"
	"github.com/kingfs/Trajecta/internal/upstream"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/protocolconvert"
	"github.com/kingfs/Trajecta/pkg/session"
	"github.com/kingfs/Trajecta/pkg/xir"
)

const (
	PolicyFirstAvailable = "first_available"
	PolicyP2C            = "p2c"

	ModelDiscoveryListModels = "list_models"
	ModelDiscoveryStaticOnly = "static_only"
	ModelDiscoveryDisabled   = "disabled"
)

const (
	HealthHealthy   = "healthy"
	HealthDegraded  = "degraded"
	HealthOpen      = "open"
	HealthProbation = "probation"
)

const probationInflightLimit int64 = 1

// probationRetryHint is how long the availability diagnostic tells a client to
// wait when a probation window is full. The real release depends on an
// in-flight request finishing, so a short, fixed hint is more honest than a
// made-up exact timestamp.
const probationRetryHint = time.Second

func normalizeModelKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

// modelProbationFullLocked reports whether the model's own probation probe is
// already in flight. The caller holds t.mu.
func (t *Target) modelProbationFullLocked(modelKey string) bool {
	if modelKey == "" {
		return false
	}
	state := t.modelHealth[modelKey]
	if state == nil || state.healthState != HealthProbation {
		return false
	}
	return t.modelInflight[modelKey] >= probationInflightLimit
}

type costConfig struct {
	FastAlpha           float64
	SlowAlpha           float64
	Epsilon             float64
	MinCostFloor        float64
	TTFTDegradedRatio   float64
	ErrorRateDegraded   float64
	TimeoutRateDegraded float64
	ErrorRateOpen       float64
	TimeoutRateOpen     float64
}

type HealthThresholds struct {
	TTFTDegradedRatio   float64       `json:"ttft_degraded_ratio"`
	ErrorRateDegraded   float64       `json:"error_rate_degraded"`
	TimeoutRateDegraded float64       `json:"timeout_rate_degraded"`
	ErrorRateOpen       float64       `json:"error_rate_open"`
	TimeoutRateOpen     float64       `json:"timeout_rate_open"`
	FailureThreshold    int64         `json:"failure_threshold"`
	OpenWindow          time.Duration `json:"open_window"`
}

func defaultCostConfig() costConfig {
	return costConfig{
		FastAlpha:           0.30,
		SlowAlpha:           0.05,
		Epsilon:             0.02,
		MinCostFloor:        0.001,
		TTFTDegradedRatio:   1.5,
		ErrorRateDegraded:   0.15,
		TimeoutRateDegraded: 0.10,
		ErrorRateOpen:       0.35,
		TimeoutRateOpen:     0.25,
	}
}

func DefaultHealthThresholds() HealthThresholds {
	costs := defaultCostConfig()
	return HealthThresholds{
		TTFTDegradedRatio:   costs.TTFTDegradedRatio,
		ErrorRateDegraded:   costs.ErrorRateDegraded,
		TimeoutRateDegraded: costs.TimeoutRateDegraded,
		ErrorRateOpen:       costs.ErrorRateOpen,
		TimeoutRateOpen:     costs.TimeoutRateOpen,
		FailureThreshold:    3,
		OpenWindow:          15 * time.Second,
	}
}

type Router struct {
	mu                 sync.RWMutex
	reloadMu           sync.Mutex
	targets            []*Target
	credentialPools    map[string]*credentialPoolRuntime
	modelToTargets     map[string][]*Target
	policy             string
	openWindow         time.Duration
	failureThreshold   int64
	refreshInterval    time.Duration
	discoveryEnabled   bool
	costs              costConfig
	sticky             *StickyBindingStore
	stickyMaxCostRatio float64
	// conversionEnabled lets candidatesForRequest select an upstream that
	// cannot serve the client's protocol natively, for later conversion by
	// the proxy. Off by default (config router.selection.protocol_conversion).
	conversionEnabled bool
	// strictPriority interprets Target.Priority as a tier instead of a
	// tie-breaker. Off by default: existing installations keep the historical
	// cost-first behaviour (priority_mode=compat).
	strictPriority bool
	// planEngine selects the final candidate ranking implementation: legacy
	// (router cost) or route (pkg/route.Plan). Empty is legacy.
	planEngine string
	// responsesStrategy is the process-local snapshot of the routing.settings
	// responses_strategy that decides native versus local Responses execution.
	// The proxy reads it per request without touching the database; startup and
	// a successful Monitor PATCH replace it atomically. A nil pointer (router
	// built outside a handler) reads as the historical auto default.
	responsesStrategy atomic.Pointer[routeplan.ResponsesStrategy]
	stopCh            chan struct{}
	stopOnce          sync.Once
	refreshMu         sync.Mutex
	refreshCond       *sync.Cond
	refreshing        bool
}

func (r *Router) HealthThresholds() HealthThresholds {
	if r == nil {
		return DefaultHealthThresholds()
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return HealthThresholds{
		TTFTDegradedRatio:   r.costs.TTFTDegradedRatio,
		ErrorRateDegraded:   r.costs.ErrorRateDegraded,
		TimeoutRateDegraded: r.costs.TimeoutRateDegraded,
		ErrorRateOpen:       r.costs.ErrorRateOpen,
		TimeoutRateOpen:     r.costs.TimeoutRateOpen,
		FailureThreshold:    r.failureThreshold,
		OpenWindow:          r.openWindow,
	}
}

type Target struct {
	ID             string
	Name           string
	RouteTargetID  string
	ChannelID      string
	CredentialID   string
	CredentialHint string
	// CredentialOrder is the configured order of this credential inside its
	// channel's key pool (0-based). CredentialPoolSize is the number of
	// credentials configured for the channel; values above one mean the channel
	// runs the credential-pool policy instead of independent p2c candidates.
	CredentialOrder    int
	CredentialPoolSize int
	Enabled            bool
	Priority           int
	Weight             float64
	CapacityHint       float64
	ModelDiscovery     string
	StaticModels       []string
	// UpstreamModelNames are wire names mapped by a channel model. They are
	// routable but not listed by /v1/models.
	UpstreamModelNames   []string
	ModelAliases         map[string]string
	ProtocolModelAliases map[string]map[string]string
	// ModelWireNames maps a canonical (client-facing) model to the channel
	// row's upstream_model. It is the fallback after a protocol-specific
	// wire_model and before the model name itself.
	ModelWireNames       map[string]string
	disabledModels       map[string]struct{}
	configuredModelsOnly bool
	// allowUndeclaredModels is set only for the in-memory single-upstream
	// projection (no upstreams list). Database-managed channels always declare
	// their models and stay strict.
	allowUndeclaredModels bool
	Upstream              upstream.ResolvedUpstream

	mu                sync.RWMutex
	inflight          int64
	inflightStreaming int64
	inflightNonStream int64
	// modelInflight counts the in-flight requests of one model. Per-model
	// probation must gate on this, not on the channel total: a busy model on
	// the same channel would otherwise starve a recovering model forever.
	modelInflight       map[string]int64
	consecutiveFailures int64
	openUntil           time.Time
	models              map[string]struct{}
	lastRefreshAt       time.Time
	lastRefreshStatus   string
	lastRefreshError    string
	ttftFastMs          float64
	ttftSlowMs          float64
	reqLatencyFastMs    float64
	reqLatencySlowMs    float64
	errorRate           float64
	timeoutRate         float64
	cancelRate          float64
	healthState         string
	modelHealth         map[string]*modelHealthState
}

type modelHealthState struct {
	consecutiveFailures int64
	openUntil           time.Time
	healthState         string
	errorRate           float64
}

type Snapshot struct {
	ID                string    `json:"id"`
	Name              string    `json:"name,omitempty"`
	RouteTargetID     string    `json:"route_target_id,omitempty"`
	ChannelID         string    `json:"channel_id,omitempty"`
	CredentialID      string    `json:"credential_id,omitempty"`
	CredentialHint    string    `json:"credential_hint,omitempty"`
	Enabled           bool      `json:"enabled"`
	Priority          int       `json:"priority"`
	Weight            float64   `json:"weight"`
	CapacityHint      float64   `json:"capacity_hint"`
	ModelDiscovery    string    `json:"model_discovery"`
	BaseURL           string    `json:"base_url"`
	ProviderPreset    string    `json:"provider_preset"`
	APIType           string    `json:"api_type"`
	Mode              string    `json:"mode,omitempty"`
	ProtocolFamily    string    `json:"protocol_family"`
	RoutingProfile    string    `json:"routing_profile"`
	HealthState       string    `json:"health_state"`
	Inflight          int64     `json:"inflight"`
	InflightStreaming int64     `json:"inflight_streaming"`
	InflightNonStream int64     `json:"inflight_non_stream"`
	TTFTFastMs        float64   `json:"ttft_fast_ms"`
	TTFTSlowMs        float64   `json:"ttft_slow_ms"`
	LatencyFastMs     float64   `json:"latency_fast_ms"`
	LatencySlowMs     float64   `json:"latency_slow_ms"`
	ErrorRate         float64   `json:"error_rate"`
	TimeoutRate       float64   `json:"timeout_rate"`
	CancelRate        float64   `json:"cancel_rate"`
	LastRefreshAt     time.Time `json:"last_refresh_at"`
	LastRefreshStatus string    `json:"last_refresh_status"`
	LastRefreshError  string    `json:"last_refresh_error,omitempty"`
	OpenUntil         time.Time `json:"open_until,omitempty"`
	Models            []string  `json:"models"`
	// ModelHealth carries the per-model breakers, keyed by lower-cased model
	// name. The target-level HealthState above stays healthy when only a single
	// model trips its own breaker, so a reader that wants to explain a
	// `model_open` filter needs this map.
	ModelHealth map[string]ModelHealthSnapshot `json:"model_health,omitempty"`
}

// ModelHealthSnapshot is the per-model breaker state at snapshot time.
type ModelHealthSnapshot struct {
	HealthState string    `json:"health_state"`
	OpenUntil   time.Time `json:"open_until,omitempty"`
	ErrorRate   float64   `json:"error_rate,omitempty"`
}

type Selection struct {
	Target         *Target
	Score          float64
	CandidateCount int
	Candidates     []string
	// RankedIDs is the order the selection core would consider the ready
	// candidates for the first pick: channel-level candidates before the
	// standby credentials of a key pool. Explaining uses it for candidate
	// ranks so pool backups cannot rank ahead of the queue head.
	RankedIDs  []string
	Request    RequestFeatures
	Decision   *DecisionTrace
	Credential CredentialDecisionInfo
}

type SelectionError struct {
	Reason   string
	Message  string
	Decision *DecisionTrace
	// RetryAfter is set when the selection failed because every usable key is
	// in a provider-classified quota cooldown. It is the wait until the earliest
	// key becomes eligible again.
	RetryAfter time.Duration
}

func (e *SelectionError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	return e.Reason
}

const (
	SelectionFailureNilRequest          = "nil_request"
	SelectionFailureNoSupportingTarget  = "no_supporting_target"
	SelectionFailureModelNotEnabled     = "model_not_enabled"
	SelectionFailureModelUnknown        = "model_unknown"
	SelectionFailureAllTargetsOpen      = "all_targets_open"
	SelectionFailureAllTargetsExcluded  = "all_targets_excluded"
	SelectionFailureAllCredentialsQuota = "all_credentials_quota_exhausted"
	SelectionFailureUnknown             = "unknown"
)

const LocalResponsesServerBackendRequiredError = "local Responses execution mode requires at least one enabled OpenAI-compatible chat completions-compatible upstream"

func LocalResponsesServerBackendRequired() error {
	return errors.New(LocalResponsesServerBackendRequiredError)
}

func SelectionFailureReason(err error) string {
	var selectionErr *SelectionError
	if errors.As(err, &selectionErr) && strings.TrimSpace(selectionErr.Reason) != "" {
		return selectionErr.Reason
	}
	return SelectionFailureUnknown
}

func SelectionDecision(err error) *DecisionTrace {
	var selectionErr *SelectionError
	if errors.As(err, &selectionErr) {
		return selectionErr.Decision
	}
	return nil
}

type RequestFeatures struct {
	ModelName           string
	RequestBytes        int64
	EstPromptTokens     float64
	MaxTokens           float64
	Stream              bool
	Protocol            xir.Protocol
	HasTools            bool
	HasStructuredOutput bool
}

type DecisionTrace struct {
	ModelName              string              `json:"model_name,omitempty"`
	Endpoint               string              `json:"endpoint,omitempty"`
	Policy                 string              `json:"policy,omitempty"`
	PriorityMode           string              `json:"priority_mode,omitempty"`
	SelectedTier           int                 `json:"selected_tier,omitempty"`
	ExcludedIDs            []string            `json:"excluded_ids,omitempty"`
	Candidates             []CandidateDecision `json:"candidates,omitempty"`
	AvailableCount         int                 `json:"available_count"`
	SelectedID             string              `json:"selected_id,omitempty"`
	SelectedRouteTargetID  string              `json:"route_target_id,omitempty"`
	SelectedChannelID      string              `json:"channel_id,omitempty"`
	SelectedCredentialID   string              `json:"credential_id,omitempty"`
	SelectedCredentialHint string              `json:"credential_hint,omitempty"`
	SelectedScore          float64             `json:"selected_score,omitempty"`
	FailureReason          string              `json:"failure_reason,omitempty"`
	// StickyKeyFingerprint identifies the composed session+model binding key
	// without carrying the client's session value, which must never appear in
	// a trace, a cassette, or the database.
	StickyKeyFingerprint string           `json:"sticky_key_fingerprint,omitempty"`
	StickyStatus         string           `json:"sticky_status,omitempty"`
	StickyTargetID       string           `json:"sticky_target_id,omitempty"`
	StickyBreakID        string           `json:"sticky_break_id,omitempty"`
	StickyEvents         []StickyDecision `json:"sticky_events,omitempty"`
}

type CandidateDecision struct {
	ID                     string  `json:"id"`
	RouteTargetID          string  `json:"route_target_id,omitempty"`
	ChannelID              string  `json:"channel_id,omitempty"`
	CredentialID           string  `json:"credential_id,omitempty"`
	CredentialHint         string  `json:"credential_hint,omitempty"`
	CredentialHealthState  string  `json:"credential_health_state,omitempty"`
	CredentialSelectable   *bool   `json:"credential_selectable,omitempty"`
	CredentialFilterReason string  `json:"credential_filter_reason,omitempty"`
	ProviderPreset         string  `json:"provider_preset,omitempty"`
	APIType                string  `json:"api_type,omitempty"`
	Mode                   string  `json:"mode,omitempty"`
	BaseURL                string  `json:"base_url,omitempty"`
	Priority               int     `json:"priority"`
	Weight                 float64 `json:"weight"`
	HealthState            string  `json:"health_state,omitempty"`
	// ModelHealthState and ModelOpenUntil carry the per-model breaker that
	// `model_open`/`model_probation_full` filter on. Without them the decision
	// lists look healthy while the model itself is filtered out, and a reader
	// cannot tell a configuration problem from an open model circuit.
	ModelHealthState string     `json:"model_health_state,omitempty"`
	ModelOpenUntil   *time.Time `json:"model_open_until,omitempty"`
	// OpenUntil is the target-level breaker window, exposed so a dry run can
	// explain circuit_open/available_at without a second health projection.
	OpenUntil *time.Time `json:"open_until,omitempty"`
	// CredentialQuotaRestUntil is the provider-classified quota cooldown end
	// for a pooled credential. It is separate from health: the key is rested
	// by its provider's quota verdict, not by the circuit breaker.
	CredentialQuotaRestUntil *time.Time `json:"credential_quota_rest_until,omitempty"`
	SupportsPath             bool       `json:"supports_path"`
	SupportsModel            bool       `json:"supports_model"`
	SupportsTools            bool       `json:"supports_tools"`
	Excluded                 bool       `json:"excluded,omitempty"`
	Selectable               bool       `json:"selectable"`
	FilterReason             string     `json:"filter_reason,omitempty"`
}

type StickyDecision struct {
	Status string `json:"status,omitempty"`
	// KeyFingerprint is the fingerprint of the session+model binding key, never
	// the client-supplied session value itself.
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	TargetID       string `json:"target_id,omitempty"`
	BreakID        string `json:"break_id,omitempty"`
	RouteTargetID  string `json:"route_target_id,omitempty"`
	ChannelID      string `json:"channel_id,omitempty"`
	CredentialID   string `json:"credential_id,omitempty"`
	CredentialHint string `json:"credential_hint,omitempty"`
}

type CredentialDecisionInfo struct {
	RouteTargetID  string
	ChannelID      string
	CredentialID   string
	CredentialHint string
}

type Outcome struct {
	Success        bool
	ClientCanceled bool
	StatusCode     int
	DurationMs     float64
	TTFTMs         float64
	Stream         bool
	// RequestError marks a deterministic request/context rejection (for
	// example invalid_encrypted_content) that the provider returned as a 5xx.
	// It must not count against the channel's health: retrying the repaired
	// request can succeed, and treating it as an outage would open the model
	// breaker and block that retry.
	RequestError bool
}

func New(cfg *config.Config) (*Router, error) {
	targetCfgs := cfg.EffectiveUpstreams()
	if len(cfg.Upstreams) > 0 && strings.TrimSpace(cfg.Upstream.BaseURL) != "" {
		return nil, errors.New("config cannot define both upstream and upstreams")
	}

	r := &Router{
		modelToTargets:     make(map[string][]*Target),
		policy:             normalizePolicy(cfg.Router.Selection.Policy),
		openWindow:         cfg.Router.Selection.OpenWindow,
		failureThreshold:   cfg.Router.Selection.FailureThreshold,
		refreshInterval:    cfg.Router.ModelDiscovery.RefreshInterval,
		discoveryEnabled:   cfg.Router.ModelDiscovery.Enabled == nil || *cfg.Router.ModelDiscovery.Enabled,
		costs:              defaultCostConfig(),
		stickyMaxCostRatio: defaultStickyMaxCostRatio,
		conversionEnabled:  cfg.Router.Selection.ProtocolConversion,
		strictPriority:     normalizePriorityMode(cfg.Router.Selection.PriorityMode) == "strict",
		planEngine:         normalizePlanEngine(cfg.Router.Selection.PlanEngine),
		stopCh:             make(chan struct{}),
	}
	r.refreshCond = sync.NewCond(&r.refreshMu)
	// nil means "use the 0.02 default"; an explicit zero disables cost
	// exploration. A pointer is required here: a plain float64 could not tell
	// "omitted" from "set to zero", which made the deterministic selection
	// tests flaky at a 2% exploration rate.
	if cfg.Router.Selection.Epsilon != nil {
		r.costs.Epsilon = *cfg.Router.Selection.Epsilon
	}
	// nil means enabled: a deployment that never mentions sticky keeps the
	// historical behaviour. false is the explicit opt-out, not a missing value.
	if cfg.Router.Selection.Sticky == nil || *cfg.Router.Selection.Sticky {
		stickyTTL := cfg.Router.Selection.StickyTTL
		if stickyTTL <= 0 {
			stickyTTL = defaultStickyBindingTTL
		}
		r.sticky = NewStickyBindingStore(stickyTTL)
	}
	if ratio := cfg.Router.Selection.StickyMaxCostRatio; ratio != nil {
		r.stickyMaxCostRatio = *ratio
	}
	if r.openWindow <= 0 {
		r.openWindow = 15 * time.Second
	}
	if r.refreshInterval <= 0 {
		r.refreshInterval = 10 * time.Minute
	}
	if r.failureThreshold <= 0 {
		r.failureThreshold = 3
	}
	if len(targetCfgs) == 0 {
		return r, nil
	}

	targets, err := buildTargets(targetCfgs)
	if err != nil {
		return nil, err
	}
	if len(cfg.Upstreams) == 0 && strings.TrimSpace(cfg.Upstream.BaseURL) != "" {
		for _, target := range targets {
			target.allowUndeclaredModels = true
		}
	}
	r.targets = targets
	r.initializeCredentialPoolsLocked()
	return r, nil
}

func buildTargets(targetCfgs []config.UpstreamTargetConfig) ([]*Target, error) {
	if len(targetCfgs) == 0 {
		return nil, nil
	}
	seenIDs := map[string]struct{}{}
	targets := make([]*Target, 0, len(targetCfgs))
	for idx, targetCfg := range targetCfgs {
		enabled := true
		if targetCfg.Enabled != nil {
			enabled = *targetCfg.Enabled
		}
		if !enabled {
			continue
		}

		resolved, err := upstream.Resolve(targetCfg.Upstream)
		if err != nil {
			return nil, fmt.Errorf("resolve upstream target %q: %w", targetID(targetCfg, idx), err)
		}

		channelID := targetID(targetCfg, idx)
		credentials := explicitCredentials(targetCfg.Credentials)
		if len(credentials) == 0 {
			target := newTargetFromConfig(targetCfg, resolved, channelID, routeTargetID(channelID, "default"), channelID, "default", credentialHintFromUpstream(resolved))
			if err := appendTarget(&targets, seenIDs, target); err != nil {
				return nil, err
			}
			continue
		}
		for credIdx, credential := range credentials {
			// A disabled credential takes no part in routing, the same way
			// cmd/server/provider.go leaves one out when it picks the credential for a probe. A
			// channel whose credentials are all disabled therefore contributes no route target at
			// all, instead of falling back to the channel-level key, which would keep sending
			// traffic through the key an operator just turned off. The entry is skipped in place
			// rather than filtered out of the slice so the credential index - and with it the
			// generated route target ID - stays stable when one of several credentials is
			// disabled and the remaining targets keep the names their cassettes already use.
			if credential.Enabled != nil && !*credential.Enabled {
				continue
			}
			credentialID := credentialID(credential, credIdx)
			resolvedForCredential := resolved
			if strings.TrimSpace(credential.ApiKey) != "" {
				resolvedForCredential.APIKey = credential.ApiKey
			}
			routeTargetID := routeTargetID(channelID, credentialID)
			target := newTargetFromConfig(targetCfg, resolvedForCredential, routeTargetID, routeTargetID, channelID, credentialID, credentialHint(credential, resolvedForCredential))
			target.CredentialOrder = credIdx
			if len(credentials) > 1 {
				target.CredentialPoolSize = len(credentials)
			}
			if err := appendTarget(&targets, seenIDs, target); err != nil {
				return nil, err
			}
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("no enabled upstream targets configured")
	}
	sortTargets(targets)
	return targets, nil
}

func newTargetFromConfig(targetCfg config.UpstreamTargetConfig, resolved upstream.ResolvedUpstream, id string, routeTargetID string, channelID string, credentialID string, credentialHint string) *Target {
	return &Target{
		ID:                   id,
		Name:                 targetCfg.Name,
		RouteTargetID:        routeTargetID,
		ChannelID:            channelID,
		CredentialID:         credentialID,
		CredentialHint:       credentialHint,
		Enabled:              true,
		Priority:             targetCfg.Priority,
		Weight:               defaultFloat(targetCfg.Weight, 1),
		CapacityHint:         defaultFloat(targetCfg.CapacityHint, 1),
		ModelDiscovery:       normalizeDiscoveryMode(targetCfg.ModelDiscovery),
		StaticModels:         normalizeModels(targetCfg.StaticModels),
		ModelAliases:         normalizeModelAliases(targetCfg.ModelAliases),
		ProtocolModelAliases: normalizeProtocolModelAliases(targetCfg.ProtocolModelAliases),
		ModelWireNames:       normalizeModelWireNames(targetCfg.ModelWireNames),
		configuredModelsOnly: targetCfg.ConfiguredModelsOnly,
		disabledModels:       modelSet(targetCfg.DisabledModels),
		Upstream:             resolved,
		UpstreamModelNames:   normalizeModels(targetCfg.UpstreamModelNames),
		// The declared set is known at build time; a refresh replaces it with the
		// discovered/authorized set. Without this, a router that has not been
		// initialized yet would authorize nothing (New alone, not production).
		models:           modelSet(append(append([]string(nil), targetCfg.StaticModels...), targetCfg.UpstreamModelNames...)),
		ttftFastMs:       500,
		ttftSlowMs:       500,
		reqLatencyFastMs: 800,
		reqLatencySlowMs: 800,
		healthState:      HealthHealthy,
		modelHealth:      map[string]*modelHealthState{},
		modelInflight:    map[string]int64{},
	}
}

// DisplayName is what an operator reads in an error or a snapshot: the channel
// name when the target was projected from one, and the target id otherwise.
func (t *Target) DisplayName() string {
	if t == nil {
		return ""
	}
	if strings.TrimSpace(t.Name) != "" {
		return t.Name
	}
	return t.ID
}

func (t *Target) ResolveModelAlias(model string) string {
	if t == nil {
		return ""
	}
	key := strings.ToLower(strings.TrimSpace(model))
	if key == "" {
		return ""
	}
	if alias := t.ModelAliases[key]; alias != "" {
		return alias
	}
	return t.ModelWireNames[key]
}

// ResolveModelAliasForProtocol resolves the model name that must be sent to
// the upstream for one wire protocol. The precedence is deliberate:
//
//  1. a protocol entry that names a wire_model for the requested model;
//  2. a model_alias expansion (request -> canonical model), followed by that
//     canonical model's protocol wire_model;
//  3. the canonical row's upstream_model;
//  4. the alias target itself (so an alias with no wire mapping still reaches
//     the upstream under the target's name).
//
// An empty result means the bytes stay untouched.
func (t *Target) ResolveModelAliasForProtocol(model, protocol string) string {
	if t == nil {
		return ""
	}
	key := strings.ToLower(strings.TrimSpace(model))
	if key == "" {
		return ""
	}
	protocolKey := strings.ToLower(strings.TrimSpace(protocol))
	if wire := t.protocolWire(protocolKey, key); wire != "" {
		return wire
	}
	canonical := key
	if alias := t.ModelAliases[key]; alias != "" {
		canonical = strings.ToLower(strings.TrimSpace(alias))
	}
	if canonical != "" && canonical != key {
		if wire := t.protocolWire(protocolKey, canonical); wire != "" {
			return wire
		}
	}
	if wire := t.ModelWireNames[canonical]; wire != "" {
		return wire
	}
	if canonical != key {
		return canonical
	}
	return ""
}

func (t *Target) protocolWire(protocol, model string) string {
	if protocol == "" || len(t.ProtocolModelAliases) == 0 {
		return ""
	}
	return t.ProtocolModelAliases[protocol][model]
}

func normalizeModelWireNames(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for model, wire := range in {
		model = strings.ToLower(strings.TrimSpace(model))
		wire = strings.TrimSpace(wire)
		if model != "" && wire != "" {
			out[model] = wire
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeProtocolModelAliases(in map[string]map[string]string) map[string]map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(in))
	for protocol, aliases := range in {
		key := strings.ToLower(strings.TrimSpace(protocol))
		if key == "" || len(aliases) == 0 {
			continue
		}
		normalized := make(map[string]string, len(aliases))
		for model, wire := range aliases {
			model = strings.ToLower(strings.TrimSpace(model))
			wire = strings.TrimSpace(wire)
			if model != "" && wire != "" {
				normalized[model] = wire
			}
		}
		if len(normalized) > 0 {
			out[key] = normalized
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func appendTarget(targets *[]*Target, seenIDs map[string]struct{}, target *Target) error {
	if target == nil {
		return nil
	}
	if _, exists := seenIDs[target.ID]; exists {
		return fmt.Errorf("duplicate upstream target id %q", target.ID)
	}
	seenIDs[target.ID] = struct{}{}
	*targets = append(*targets, target)
	return nil
}

func sortTargets(targets []*Target) {
	slices.SortFunc(targets, func(a, b *Target) int {
		if a.Priority != b.Priority {
			return b.Priority - a.Priority
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// nativeResponsesPathKey marks a request whose raw /v1/responses request the proxy has
// decided to forward as-is, instead of answering it through the local Responses runtime.
type nativeResponsesPathKey struct{}

// WithNativeResponsesPathRequirement marks a request that must be served by a target which
// speaks the Responses API itself, not by one that could only serve it through the local
// Chat Completions translation.
//
// The proxy marks the request when its native-versus-local decision lands on pass-through.
// The distinction matters because the two questions are different: "can this model be
// served at all" is answered by ResolvedUpstream.SupportsEndpointForModel, which
// deliberately accepts a Chat Completions backend for /v1/responses because the local
// runtime can translate, while pass-through forwards the request unchanged - so such a
// backend would receive a Responses request it does not implement. The mark survives into
// the retry re-selection, so a target that fails cannot degrade into a protocol mismatch.
func WithNativeResponsesPathRequirement(r *http.Request) *http.Request {
	if r == nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), nativeResponsesPathKey{}, true))
}

// requiresNativeResponsesPath reports whether this request is a marked pass-through of the
// Responses create path.
func requiresNativeResponsesPath(ctx context.Context, rawPath string) bool {
	if ctx == nil {
		return false
	}
	required, _ := ctx.Value(nativeResponsesPathKey{}).(bool)
	return required && llm.NormalizeEndpoint(rawPath) == "/v1/responses"
}

// blockedByNativeResponsesRequirement reports whether a target has to be left out because
// the request is a marked pass-through that this target cannot serve natively.
func blockedByNativeResponsesRequirement(target *Target, model string, requireNativeResponses bool) bool {
	if !requireNativeResponses || target == nil {
		return false
	}
	return !target.Upstream.SupportsResponsesAPIForModel(model)
}

// Initialize runs the first discovery pass.
//
// A target whose discovery failed is not a reason to refuse startup: the
// operator needs the Monitor to fix the provider, and a request that names an
// unknown or disabled model is answered with a clear 404 instead of a process
// that never listened. Invalid configuration still fails in buildTargets.
func (r *Router) Initialize() error {
	if r == nil {
		return nil
	}
	if len(r.Targets()) == 0 {
		return nil
	}
	if _, err := r.refreshAll(true); err != nil {
		return err
	}
	r.mu.Lock()
	r.rebuildCatalog()
	r.mu.Unlock()
	return nil
}

func (r *Router) Reload(targetCfgs []config.UpstreamTargetConfig) error {
	if r == nil {
		return errors.New("router is nil")
	}
	return r.ReloadWithCommit(targetCfgs, nil)
}

// ReloadWithCommit prepares the next snapshot before committing configuration.
// A failed preparation or commit leaves the running snapshot unchanged.
//
// The router never writes the application database: the configuration
// transaction owns every configuration row, and the routing snapshot is a
// projection of those rows that lives in memory. The commit callback is still
// invoked before publication so a request can never be routed by a snapshot
// whose configuration the database rejected.
func (r *Router) ReloadWithCommit(targetCfgs []config.UpstreamTargetConfig, commit func() error) error {
	if r == nil {
		return errors.New("router is nil")
	}
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	nextTargets, err := buildTargets(targetCfgs)
	if err != nil {
		return err
	}

	r.mu.RLock()
	existing := make(map[string]*Target, len(r.targets))
	for _, target := range r.targets {
		existing[target.ID] = target
	}
	r.mu.RUnlock()
	for _, target := range nextTargets {
		if old := existing[target.ID]; old != nil {
			target.inheritRuntimeState(old)
		}
	}

	r.refreshTargetsInMemory(nextTargets, true)

	// Commit before publishing: the running snapshot must never describe
	// configuration the database rejected, while a failed commit has to leave
	// the previous snapshot in place. Publishing after the commit keeps the
	// router lock out of the database transaction.
	if commit != nil {
		if err := commit(); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.rebuildCredentialPoolsLocked(nextTargets)
	r.targets = nextTargets
	r.rebuildCatalog()
	r.mu.Unlock()
	return nil
}

func (r *Router) Targets() []*Target {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]*Target(nil), r.targets...)
}

func ValidateLocalResponsesServerBackendConfig(cfg *config.Config) error {
	if cfg == nil {
		return nil
	}
	if len(cfg.Upstreams) > 0 && strings.TrimSpace(cfg.Upstream.BaseURL) != "" {
		return errors.New("config cannot define both upstream and upstreams")
	}
	targets := cfg.EffectiveUpstreams()
	if len(targets) == 0 {
		return nil
	}
	for idx, targetCfg := range targets {
		enabled := true
		if targetCfg.Enabled != nil {
			enabled = *targetCfg.Enabled
		}
		if !enabled {
			continue
		}
		resolved, err := upstream.Resolve(targetCfg.Upstream)
		if err != nil {
			return fmt.Errorf("resolve upstream target %q: %w", targetID(targetCfg, idx), err)
		}
		if SupportsLocalResponsesServerBackend(resolved) {
			return nil
		}
	}
	return LocalResponsesServerBackendRequired()
}

func SupportsLocalResponsesServerBackend(resolved upstream.ResolvedUpstream) bool {
	if resolved.ProtocolFamily != upstream.ProtocolFamilyOpenAICompatible {
		return false
	}
	return resolved.SupportsChatCompletionsAPI()
}

func (r *Router) Policy() string {
	if r == nil {
		return ""
	}
	return r.policy
}

func (r *Router) StartBackgroundRefresh() {
	if r == nil || !r.discoveryEnabled || r.refreshInterval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(r.refreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if _, err := r.refreshAll(true); err != nil {
					continue
				}
				r.mu.Lock()
				r.rebuildCatalog()
				r.mu.Unlock()
			case <-r.stopCh:
				return
			}
		}
	}()
}

// RefreshNow is the operator refresh: it re-discovers model inventory and lets
// a successful discovery decay a troubled channel to probation.
func (r *Router) RefreshNow() (int, error) {
	return r.refreshNow(true)
}

// RefreshDiscoveryNow refreshes model inventory without touching health.
//
// The all-targets-open branch of the retry loop uses it: a request waiting for
// a window to elapse should still see a provider that added models, but a
// discovery refresh is not evidence that an open circuit recovered, so it must
// not decay the breaker. RefreshNow (the operator action) keeps that decay.
func (r *Router) RefreshDiscoveryNow() (int, error) {
	return r.refreshNow(false)
}

// ProbeAfterRetry re-admits the targets a request has already tried, after a
// backoff, as probation probes.
//
// The proxy used to call RefreshNow here, which decayed *every* troubled target
// and every per-model breaker to probation on every failed round: an unrelated
// channel's open window disappeared because one client retried. This variant
// refreshes inventory only, then moves exactly the tried targets (and their
// model-scoped breakers) from open to probation, so the retry gets one probe of
// the thing it actually failed on and nothing else changes.
func (r *Router) ProbeAfterRetry(targetIDs []string) {
	if r == nil || len(targetIDs) == 0 {
		return
	}
	_, _ = r.refreshAll(false)
	try := make(map[string]struct{}, len(targetIDs))
	for _, id := range targetIDs {
		try[id] = struct{}{}
	}
	r.mu.RLock()
	targets := append([]*Target(nil), r.targets...)
	r.mu.RUnlock()
	for _, target := range targets {
		if _, ok := try[target.ID]; !ok {
			continue
		}
		target.reopenAsProbation()
	}
	r.mu.Lock()
	r.rebuildCatalog()
	r.mu.Unlock()
}

// reopenAsProbation gives one retry probe to a breaker this request opened.
func (t *Target) reopenAsProbation() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.healthState == HealthOpen {
		t.healthState = HealthProbation
		t.openUntil = time.Time{}
		t.consecutiveFailures = 0
	}
	for _, state := range t.modelHealth {
		if state == nil || state.healthState != HealthOpen {
			continue
		}
		state.healthState = HealthProbation
		state.openUntil = time.Time{}
		state.consecutiveFailures = 0
	}
}

func (r *Router) refreshNow(heal bool) (int, error) {
	if r == nil {
		return 0, nil
	}
	r.refreshMu.Lock()
	if r.refreshing {
		for r.refreshing {
			r.refreshCond.Wait()
		}
		r.refreshMu.Unlock()
		return 0, nil
	}
	r.refreshing = true
	r.refreshMu.Unlock()
	defer func() {
		r.refreshMu.Lock()
		r.refreshing = false
		r.refreshCond.Broadcast()
		r.refreshMu.Unlock()
	}()

	usable, err := r.refreshAll(heal)
	if err != nil {
		return usable, err
	}
	r.mu.Lock()
	r.rebuildCatalog()
	r.mu.Unlock()
	return usable, nil
}

func (r *Router) Close() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		close(r.stopCh)
	})
}

func (r *Router) Snapshots() []Snapshot {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	targets := append([]*Target(nil), r.targets...)
	r.mu.RUnlock()

	out := make([]Snapshot, 0, len(targets))
	for _, target := range targets {
		out = append(out, target.snapshot())
	}
	slices.SortFunc(out, func(a, b Snapshot) int {
		if a.Priority != b.Priority {
			return b.Priority - a.Priority
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (r *Router) AggregatedModels() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	targets := append([]*Target(nil), r.targets...)
	r.mu.RUnlock()

	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, target := range targets {
		if target.configuredModelsOnly || len(target.StaticModels) > 0 {
			for _, model := range normalizeModels(target.StaticModels) {
				if _, disabled := target.disabledModels[model]; disabled {
					continue
				}
				if model == "" {
					continue
				}
				if _, ok := seen[model]; ok {
					continue
				}
				seen[model] = struct{}{}
				out = append(out, model)
			}
			continue
		}
		target.mu.RLock()
		for model := range target.models {
			if model == "" {
				continue
			}
			if _, ok := seen[model]; ok {
				continue
			}
			seen[model] = struct{}{}
			out = append(out, model)
		}
		target.mu.RUnlock()
	}
	slices.Sort(out)
	return out
}

func (r *Router) Select(req *http.Request) (*Selection, error) {
	if req == nil {
		return nil, &SelectionError{
			Reason:  SelectionFailureNilRequest,
			Message: "nil request",
		}
	}
	body, err := readAndRestoreBody(req)
	if err != nil {
		return nil, err
	}
	return r.SelectWithBody(req, body)
}

// SelectWithExclusion works like SelectWithBody but excludes the given target IDs
// from consideration. This is used by the proxy handler to retry after an upstream
// failure with the next available candidate.
func (r *Router) SelectWithExclusion(req *http.Request, body []byte, excludeIDs []string) (*Selection, error) {
	if req == nil {
		return nil, &SelectionError{
			Reason:  SelectionFailureNilRequest,
			Message: "nil request",
		}
	}
	if len(excludeIDs) == 0 {
		return r.SelectWithBody(req, body)
	}
	return r.selectTargets(req, body, excludeIDs)
}

func (r *Router) SelectWithBody(req *http.Request, body []byte) (*Selection, error) {
	if req == nil {
		return nil, &SelectionError{
			Reason:  SelectionFailureNilRequest,
			Message: "nil request",
		}
	}
	return r.selectTargets(req, body, nil)
}

func (r *Router) HasSelectableCandidateWithBody(req *http.Request, body []byte) bool {
	if r == nil {
		return false
	}
	return r.hasSelectableCandidateWithBody(req, body, r.conversionEnabled)
}

// HasSelectableNativeCandidateWithBody reports whether a target can serve
// this request natively (no protocol conversion). The local Responses
// runtime uses it for its chat backend check: that runtime forwards a
// Chat Completions body verbatim and never converts, so a target that could
// only serve it through protocol conversion is not a usable backend.
func (r *Router) HasSelectableNativeCandidateWithBody(req *http.Request, body []byte) bool {
	return r.hasSelectableCandidateWithBody(req, body, false)
}

func (r *Router) hasSelectableCandidateWithBody(req *http.Request, body []byte, allowConversion bool) bool {
	if r == nil || req == nil {
		return false
	}
	rawPath := req.URL.Path
	features := requestFeaturesFor(req, rawPath, body)
	model := features.ModelName
	r.mu.RLock()
	defer r.mu.RUnlock()
	candidates := r.candidatesForRequestWithConversion(rawPath, model, features, false, allowConversion)
	now := time.Now()
	for _, candidate := range candidates {
		if _, rested := r.credentialRestActiveLocked(candidate, now); rested {
			continue
		}
		if candidate.canSelect(now, model) {
			return true
		}
	}
	return false
}

func (r *Router) HasSelectableNativeResponsesCandidateWithBody(req *http.Request, body []byte) bool {
	if r == nil || req == nil {
		return false
	}
	rawPath := req.URL.Path
	features := requestFeaturesFor(req, rawPath, body)
	model := features.ModelName
	r.mu.RLock()
	defer r.mu.RUnlock()
	candidates := r.candidatesForRequestWithConversion(rawPath, model, features, false, false)
	now := time.Now()
	for _, candidate := range candidates {
		if _, rested := r.credentialRestActiveLocked(candidate, now); rested {
			continue
		}
		if candidate.Upstream.SupportsResponsesAPIForModel(model) && candidate.canSelect(now, model) {
			return true
		}
	}
	return false
}

func (r *Router) HasNativeResponsesTargetWithBody(req *http.Request, body []byte) bool {
	if r == nil || req == nil {
		return false
	}
	rawPath := req.URL.Path
	features := requestFeaturesFor(req, rawPath, body)
	if llm.NormalizeEndpoint(rawPath) != "/v1/responses" {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, target := range r.targets {
		if target == nil {
			continue
		}
		// A responses-capable channel is only a native target for the models it
		// actually serves. Without this check a responses channel that declared
		// some other model made every chat-only model look like it had a native
		// Responses upstream, so the local Responses runtime was never selected
		// and /v1/responses answered 502 instead of translating.
		target.mu.RLock()
		servesModel := target.supportsModelLocked(features.ModelName)
		target.mu.RUnlock()
		if !servesModel || !target.Upstream.SupportsResponsesAPIForModel(features.ModelName) {
			continue
		}
		if supportsPath(target, rawPath, features) && supportsRequestFeatures(target, features) {
			return true
		}
	}
	return false
}

// EarliestAvailabilityFor reports the earliest moment at which a target that
// structurally supports this request may become selectable again. It lets a
// caller tell the client when to retry instead of reporting a configuration
// problem when the real cause is a temporarily open breaker.
//
// Both breaker scopes count. A target-level circuit covers every model on the
// channel, while the per-model breaker opens after EWMAs of that model's own
// failures cross the threshold even though the channel as a whole still looks
// healthy; only consulting the target scope made a model-scoped rejection read
// as "no target supports this request".
func (r *Router) EarliestAvailabilityFor(req *http.Request, body []byte) (time.Time, bool) {
	if r == nil || req == nil {
		return time.Time{}, false
	}
	rawPath := req.URL.Path
	features := requestFeaturesFor(req, rawPath, body)
	model := features.ModelName
	now := time.Now()

	r.mu.RLock()
	targets := append([]*Target(nil), r.targets...)
	r.mu.RUnlock()

	var earliest time.Time
	found := false
	consider := func(openUntil time.Time) {
		if openUntil.IsZero() || !openUntil.After(now) {
			return
		}
		if !found || openUntil.Before(earliest) {
			earliest = openUntil
			found = true
		}
	}
	requireNativeResponses := requiresNativeResponsesPath(req.Context(), rawPath)
	for _, target := range targets {
		if target == nil {
			continue
		}
		decision := target.candidateDecision(rawPath, model, now, features, requireNativeResponses, r.conversionEnabled)
		if !decision.SupportsPath || !decision.SupportsModel || !decision.SupportsTools ||
			blockedByNativeResponsesRequirement(target, model, requireNativeResponses) {
			continue
		}
		if decision.HealthState == HealthOpen {
			target.mu.RLock()
			openUntil := target.openUntil
			target.mu.RUnlock()
			consider(openUntil)
		}
		if decision.ModelHealthState == HealthOpen && decision.ModelOpenUntil != nil {
			consider(*decision.ModelOpenUntil)
		}
		if decision.FilterReason == "target_probation_full" || decision.FilterReason == "model_probation_full" {
			consider(now.Add(probationRetryHint))
		}
	}
	return earliest, found
}

// selectOptions tunes the shared selection core.
//
// DryRun is what Router.Explain passes: the candidate filtering, health rules
// and ranking are the same ones the forwarding path uses, but the call never
// reads or writes sticky bindings and never increments an inflight counter, so
// asking "what would happen" cannot change what happens next.
type selectOptions struct {
	DryRun bool
}

// selectTargets is the shared selection core used by SelectWithBody and SelectWithExclusion.
func (r *Router) selectTargets(req *http.Request, body []byte, excludeIDs []string) (*Selection, error) {
	return r.selectTargetsWith(req, body, excludeIDs, selectOptions{})
}

// selectTargetsWith is the real selection path; selectTargets is the forwarding
// wrapper and Explain is the dry-run wrapper.
func (r *Router) selectTargetsWith(req *http.Request, body []byte, excludeIDs []string, opts selectOptions) (*Selection, error) {
	rawPath := req.URL.Path
	features := requestFeaturesFor(req, rawPath, body)
	model := features.ModelName
	var (
		stickyKey         string
		stickyFingerprint string
		stickyTargetID    string
		hasStickyBinding  bool
	)
	if !opts.DryRun && r.sticky != nil {
		// Bind per (session, model): the binding chooses the upstream that keeps a
		// model's prompt cache warm, so two models on one session must not overwrite
		// each other's target. The raw session value never leaves this function; the
		// decision trace only carries its fingerprint. A nil store means the operator
		// turned affinity off, in which case no sticky state is read or written at all.
		stickyKey = session.Compose(extractStickyKey(req, body), model)
		stickyFingerprint = session.Fingerprint(stickyKey)
		stickyTargetID, hasStickyBinding = r.sticky.Lookup(stickyKey)
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	requireNativeResponses := requiresNativeResponsesPath(req.Context(), rawPath)
	decision := r.buildDecisionTrace(rawPath, model, excludeIDs, features, requireNativeResponses)
	candidates := r.candidatesForRequest(rawPath, model, features, requireNativeResponses)
	if len(candidates) == 0 {
		reason := SelectionFailureNoSupportingTarget
		message := fmt.Sprintf("no upstream target supports model %q for endpoint %q", model, llm.NormalizeEndpoint(rawPath))
		if model != "" && len(r.targets) > 0 {
			reason, message = r.noCandidateFailure(model, llm.NormalizeEndpoint(rawPath))
		}
		return nil, &SelectionError{
			Reason:   reason,
			Message:  message,
			Decision: decision.withFailure(reason),
		}
	}

	excludeSet := make(map[string]struct{}, len(excludeIDs))
	for _, id := range excludeIDs {
		excludeSet[id] = struct{}{}
	}

	now := time.Now()
	available := make([]*Target, 0, len(candidates))
	for _, candidate := range candidates {
		if _, rested := r.credentialRestActiveLocked(candidate, now); rested {
			continue
		}
		if !candidate.canSelect(now, model) {
			continue
		}
		if _, excluded := excludeSet[candidate.ID]; excluded {
			continue
		}
		available = append(available, candidate)
	}
	// Passthrough is a hard preference, not a cost heuristic: while any native
	// candidate is healthy and selectable, conversion candidates stay out of
	// the comparison. Only when every native candidate is unavailable does the
	// converting fallback take over, which keeps the common case byte-exact and
	// makes the choice independent of measured latency.
	available = preferNativeCandidates(available, rawPath, features)
	decision.markAvailable(available)
	if len(available) == 0 {
		// Every otherwise-selectable key is in a provider-classified quota
		// cooldown. Fail fast with the earliest recovery hint instead of
		// entering the generic all-targets-open wait loop, which would keep
		// retrying a key that cannot recover inside the retry budget.
		// Only report quota exhaustion when every candidate for this request
		// is resting on a provider-classified quota failure. An active key that
		// is merely excluded (already tried in this round) or unavailable for
		// another reason is not quota exhaustion, and silently mapping it to
		// 429 would send the client to sleep on the wrong recovery hint.
		if quotaErr := r.credentialQuotaSelectionErrorLocked(candidates, model, decision, now); quotaErr != nil {
			return nil, quotaErr
		}
		reason := SelectionFailureAllTargetsOpen
		msg := fmt.Sprintf("all upstream targets are temporarily unavailable for model %q", model)
		if len(excludeIDs) > 0 {
			reason = SelectionFailureAllTargetsExcluded
			msg = fmt.Sprintf("all upstream targets for model %q have been exhausted", model)
		}
		return nil, &SelectionError{
			Reason:   reason,
			Message:  msg,
			Decision: decision.withFailure(reason),
		}
	}

	// The candidate count stays the number of selectable candidates across
	// every tier. The proxy uses it to decide when a retry round is exhausted;
	// shrinking it to the winning tier would make a single-target top tier end
	// the round instead of failing over to the next tier in the same round.
	// For a key pool the count covers every ready key, including backups hidden
	// from the first pick, so a retry can reach the next key of the same
	// channel before the round is considered spent.
	allAvailable := available
	candidateCount := len(allAvailable)
	poolHeads := r.reduceCredentialPoolsLocked(allAvailable)
	decision.markCredentialStandby(allAvailable, poolHeads)
	available = poolHeads
	selectionPool := available
	if r.strictPriority {
		selectionPool = highestPriorityTier(available)
	}
	if len(selectionPool) == 0 {
		selectionPool = available
	}
	rankedIDs := r.rankCandidateOrder(selectionPool, allAvailable, features)

	var selected *Target
	var score float64
	stickyTarget := (*Target)(nil)
	if hasStickyBinding {
		stickyTarget = findTargetByRouteTargetID(candidates, stickyTargetID)
		// In strict mode soft affinity is scoped to the winning tier. A
		// binding on a lower tier must not override a recovered primary; the
		// request rebinds to the tier that actually wins. Hard affinity is
		// handled by the planner's stateful path, not here.
		if r.strictPriority && findTargetByRouteTargetID(selectionPool, stickyTargetID) == nil {
			hasStickyBinding = false
			stickyTarget = nil
		}
	}
	// An exclusion describes this attempt, not the session: the proxy passes the
	// targets it already tried. Keeping the binding when the excluded target is
	// the bound one stops a single transient upstream error from rewriting the
	// conversation onto the fallback for the whole TTL; if the target is really
	// down, its circuit breaker opens and the normal break/rebind path takes over.
	stickyHeld := hasStickyBinding && stickyTarget != nil && stringSliceContains(excludeIDs, stickyTarget.ID)
	// Admission and ranking are one loop because reservation can lose a race:
	// canSelect only observed the target earlier, and a sibling request may have
	// taken the last probation slot since. tryStart re-checks and reserves under
	// the same lock; a loss drops the target for this selection and re-ranks the
	// rest instead of over-admitting it.
	pool := selectionPool
	admissionExcluded := map[string]struct{}{}
	var shouldBind, emitBind bool
	for {
		selected = nil
		shouldBind = false
		emitBind = false
		switch {
		case stickyHeld:
			decision.withStickyTarget("hold", stickyFingerprint, nil, "", targetAlias(stickyTarget, stickyTargetID))
		case hasStickyBinding:
			if bound := findTargetByRouteTargetID(pool, stickyTargetID); bound != nil && stickyTargetBusy(bound) && len(pool) > 1 {
				// The bound target is already executing a request. A concurrent
				// sibling must not queue behind it just to keep the prompt cache:
				// this is exactly the heterogeneous pair where the slow target is
				// busy and the fast one is idle. Let the normal cost comparison
				// decide, but keep the binding (do not rebind) so sequential
				// traffic returns to it once it is free again.
				if picked, pickedScore := r.pick(pool, features); picked != bound {
					selected = picked
					score = pickedScore
					decision.withStickyTarget("spill", stickyFingerprint, nil, "", targetAlias(bound, stickyTargetID))
				} else {
					selected = bound
					score = pickedScore
					decision.withStickyTarget("hit", stickyFingerprint, bound, bound.ID, "")
				}
			} else if bound := findTargetByRouteTargetID(pool, stickyTargetID); bound != nil {
				selected = bound
				score = r.expectedCost(bound, features)
				if best := r.stickyRebalanceTarget(pool, bound, features); best != nil {
					selected = best
					score = r.expectedCost(best, features)
					shouldBind = !opts.DryRun && stickyKey != ""
					decision.withStickyTarget("rebalance", stickyFingerprint, best, best.ID, targetAlias(bound, stickyTargetID))
				} else {
					decision.withStickyTarget("hit", stickyFingerprint, bound, bound.ID, "")
				}
			} else {
				decision.withStickyTarget("break", stickyFingerprint, stickyTarget, targetAlias(stickyTarget, stickyTargetID), targetAlias(stickyTarget, stickyTargetID))
			}
		case stickyKey != "":
			decision.withSticky("miss", stickyFingerprint, "", "")
		}
		if selected == nil {
			selected, score = r.pick(pool, features)
			shouldBind = !opts.DryRun && stickyKey != "" && !stickyHeld
			emitBind = shouldBind
		}
		if opts.DryRun {
			break
		}
		if selected.tryStart(time.Now(), model, features) {
			break
		}
		admissionExcluded[selected.ID] = struct{}{}
		pool = filterTargetPool(pool, admissionExcluded)
		if len(pool) == 0 {
			// A pool's standby key may be the only one whose admission gate is
			// still open, so a lost admission race falls back to the full ready
			// set rather than ending the round.
			pool = filterTargetPool(allAvailable, admissionExcluded)
		}
		if len(pool) == 0 {
			reason := SelectionFailureAllTargetsOpen
			message := fmt.Sprintf("all upstream targets are temporarily unavailable for model %q", model)
			return nil, &SelectionError{
				Reason:   reason,
				Message:  message,
				Decision: decision.withFailure(reason),
			}
		}
	}
	if shouldBind {
		r.sticky.Bind(stickyKey, selected.RouteTargetID)
		if emitBind {
			if hasStickyBinding {
				previousTarget := findTargetByRouteTargetID(candidates, stickyTargetID)
				decision.withStickyTarget("bind", stickyFingerprint, selected, selected.ID, targetAlias(previousTarget, stickyTargetID))
			} else {
				decision.withStickyTarget("bind", stickyFingerprint, selected, selected.ID, "")
			}
		}
	}

	candidateIDs := make([]string, 0, len(allAvailable))
	for _, candidate := range allAvailable {
		candidateIDs = append(candidateIDs, candidate.ID)
	}
	decision = decision.withSelectedTarget(selected, score)
	decision.SelectedTier = selected.Priority
	decision.PriorityMode = r.priorityMode()
	return &Selection{
		Target:         selected,
		Score:          score,
		CandidateCount: candidateCount,
		Candidates:     candidateIDs,
		RankedIDs:      rankedIDs,
		Request:        features,
		Decision:       decision,
		Credential:     credentialDecisionFromTarget(selected),
	}, nil
}

// highestPriorityTier returns the targets in the highest priority tier.
// Callers pass a non-empty selectable list.
func highestPriorityTier(candidates []*Target) []*Target {
	if len(candidates) == 0 {
		return nil
	}
	max := candidates[0].Priority
	for _, candidate := range candidates[1:] {
		if candidate.Priority > max {
			max = candidate.Priority
		}
	}
	out := make([]*Target, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Priority == max {
			out = append(out, candidate)
		}
	}
	return out
}

// priorityMode is the normalized mode used in decision traces. Callers inside
// the selection read path already hold r.mu.
func (r *Router) priorityMode() string {
	if r != nil && r.strictPriority {
		return "strict"
	}
	return "compat"
}

// PriorityMode returns the live priority interpretation ("compat" or "strict").
func (r *Router) PriorityMode() string {
	if r == nil {
		return "compat"
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.priorityMode()
}

// SetPriorityMode changes how Target.Priority is interpreted while the router
// is running. The empty value means compat; an unknown value is rejected
// rather than silently changing routing. The change is visible to the next
// selection; in-flight selections keep the snapshot they started with.
func (r *Router) SetPriorityMode(mode string) error {
	if r == nil {
		return errors.New("router is nil")
	}
	raw := strings.ToLower(strings.TrimSpace(mode))
	switch raw {
	case "", "compat":
		raw = "compat"
	case "strict":
	default:
		return fmt.Errorf("unsupported priority_mode %q; use compat or strict", mode)
	}
	r.mu.Lock()
	r.strictPriority = raw == "strict"
	r.mu.Unlock()
	return nil
}

// SetPlanEngine hot-applies the candidate ranking engine.
func (r *Router) SetPlanEngine(engine string) error {
	if r == nil {
		return errors.New("router is nil")
	}
	raw := strings.ToLower(strings.TrimSpace(engine))
	switch raw {
	case "", "legacy":
		raw = "legacy"
	case "route":
	default:
		return fmt.Errorf("unsupported plan_engine %q; use legacy or route", engine)
	}
	r.mu.Lock()
	r.planEngine = raw
	r.mu.Unlock()
	return nil
}

// ResponsesStrategy returns the current responses_strategy snapshot used by the
// forwarding path. An unset snapshot (a router constructed outside the proxy)
// keeps the historical auto default.
func (r *Router) ResponsesStrategy() routeplan.ResponsesStrategy {
	if r == nil {
		return routeplan.ResponsesStrategyAuto
	}
	if snapshot := r.responsesStrategy.Load(); snapshot != nil {
		return *snapshot
	}
	return routeplan.ResponsesStrategyAuto
}

// SetResponsesStrategy validates and atomically installs the responses_strategy
// snapshot. The proxy calls it once at startup and the Monitor calls it after
// a routing.settings PATCH commits, so requests never read app_settings on the
// hot path; an empty or unknown value falls back to auto (fail-safe).
func (r *Router) SetResponsesStrategy(strategy routeplan.ResponsesStrategy) error {
	if r == nil {
		return errors.New("router is nil")
	}
	normalized := routeplan.ResponsesStrategy(strings.TrimSpace(string(strategy)))
	switch normalized {
	case "", routeplan.ResponsesStrategyAuto:
		normalized = routeplan.ResponsesStrategyAuto
	case routeplan.ResponsesStrategyPreferNative,
		routeplan.ResponsesStrategyPreferLocalServer,
		routeplan.ResponsesStrategyNativeOnly,
		routeplan.ResponsesStrategyLocalServerOnly:
	default:
		return fmt.Errorf("unsupported responses_strategy %q", strategy)
	}
	r.responsesStrategy.Store(&normalized)
	return nil
}

// normalizePriorityMode maps an empty or unknown value to the historical
// compat behaviour. Config validation rejects unknown values at load time;
// this helper keeps programmatic construction safe.
func normalizePriorityMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "strict":
		return "strict"
	default:
		return "compat"
	}
}

// stickyRebalanceTarget reports whether the session's bound target is so much
// slower than the best alternative that keeping the binding is worse than
// losing the upstream prompt cache. It answers nil when the check is disabled,
// there is no alternative, or the bound target is still within the configured
// factor. The comparison is a strict factor rather than a plain comparison, so
// an equal pair keeps its binding.
//
// The comparison deliberately uses the measured latency part of expectedCost
// (see targetLatencyCost) rather than the full cost: a momentary queue on the
// bound target - the inflight terms of the full cost - must not move a session
// and throw away its prompt cache. The question here is "is this hardware much
// slower", not "is it busy right now"; load spreading stays with P2C for new
// sessions.
func (r *Router) stickyRebalanceTarget(available []*Target, bound *Target, req RequestFeatures) *Target {
	if r.stickyMaxCostRatio <= 0 || bound == nil {
		return nil
	}
	boundCost := r.targetLatencyCost(bound, req)
	var best *Target
	var bestCost float64
	for _, candidate := range available {
		if candidate == nil || candidate == bound {
			continue
		}
		candidateCost := r.targetLatencyCost(candidate, req)
		if best == nil || candidateCost < bestCost {
			best, bestCost = candidate, candidateCost
		}
	}
	if best == nil || bestCost*r.stickyMaxCostRatio >= boundCost {
		return nil
	}
	return best
}

// targetLatencyCost is the latency component of expectedCost: measured TTFT and
// total duration for this request shape, scaled by the target's declared
// capacity. It is only used to decide whether a sticky binding is worth
// keeping; the forwarding path keeps using the full expectedCost.
func (r *Router) targetLatencyCost(target *Target, req RequestFeatures) float64 {
	target.mu.RLock()
	ttftFast := target.ttftFastMs
	ttftSlow := target.ttftSlowMs
	latencyFast := target.reqLatencyFastMs
	latencySlow := target.reqLatencySlowMs
	capacity := math.Max(1, target.Weight*target.CapacityHint)
	target.mu.RUnlock()

	queuePressure := 0.35*norm(ttftFast, 1200) +
		0.20*maxFloat(0, norm(ttftFast, 1200)-norm(ttftSlow, 1200))
	decodePressure := 0.35*norm(latencyFast, 4000) +
		0.25*maxFloat(0, norm(latencyFast, 4000)-norm(latencySlow, 4000))
	cost := (queuePressure*estimatePrefillCost(req) + decodePressure*estimateDecodeCost(req)) / capacity
	if cost < r.costs.MinCostFloor {
		return r.costs.MinCostFloor
	}
	return cost
}

// stickyTargetBusy reports whether the bound target is already executing at
// least one request. The counter is maintained by onStart/onFinish/onRelease,
// so a concurrent sibling sees it, while a sequential request after the previous
// one finished does not.
func stickyTargetBusy(target *Target) bool {
	if target == nil {
		return false
	}
	target.mu.RLock()
	defer target.mu.RUnlock()
	return target.inflight > 0
}

func stringSliceContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func filterTargetPool(pool []*Target, excluded map[string]struct{}) []*Target {
	out := make([]*Target, 0, len(pool))
	for _, target := range pool {
		if target == nil {
			continue
		}
		if _, skip := excluded[target.ID]; skip {
			continue
		}
		out = append(out, target)
	}
	return out
}

func findTargetByRouteTargetID(targets []*Target, routeTargetID string) *Target {
	for _, target := range targets {
		if target != nil && target.RouteTargetID == routeTargetID {
			return target
		}
	}
	return nil
}

func targetAlias(target *Target, fallback string) string {
	if target != nil && target.ID != "" {
		return target.ID
	}
	return fallback
}

func (r *Router) buildDecisionTrace(rawPath string, model string, excludeIDs []string, features RequestFeatures, requireNativeResponses bool) *DecisionTrace {
	decision := &DecisionTrace{
		ModelName:   model,
		Endpoint:    llm.NormalizeEndpoint(rawPath),
		Policy:      r.policy,
		ExcludedIDs: append([]string(nil), excludeIDs...),
		Candidates:  make([]CandidateDecision, 0, len(r.targets)),
	}
	excludeSet := make(map[string]struct{}, len(excludeIDs))
	for _, id := range excludeIDs {
		excludeSet[id] = struct{}{}
	}
	now := time.Now()
	for _, target := range r.targets {
		candidate := target.candidateDecision(rawPath, model, now, features, requireNativeResponses, r.conversionEnabled)
		if rest, rested := r.credentialRestActiveLocked(target, now); rested {
			until := rest.Until
			candidate.CredentialQuotaRestUntil = &until
			candidate.Selectable = false
			candidate.FilterReason = "credential_quota_rested"
		}
		if _, excluded := excludeSet[target.ID]; excluded {
			candidate.Excluded = true
			candidate.Selectable = false
			candidate.FilterReason = "excluded"
		}
		decision.Candidates = append(decision.Candidates, candidate)
	}
	return decision
}

// credentialQuotaSelectionErrorLocked returns the canonical selection error
// when every candidate for the request is in an active provider-classified
// quota cooldown. The caller must hold r.mu (read or write).
func (r *Router) credentialQuotaSelectionErrorLocked(candidates []*Target, model string, decision *DecisionTrace, now time.Time) *SelectionError {
	if len(candidates) == 0 {
		return nil
	}
	rested := make([]*Target, 0, len(candidates))
	for _, candidate := range candidates {
		if _, ok := r.credentialRestActiveLocked(candidate, now); !ok {
			return nil
		}
		rested = append(rested, candidate)
	}
	until, ok := r.earliestCredentialRestFor(rested, now)
	retryAfter := time.Second
	if ok {
		if remaining := until.Sub(now); remaining > retryAfter {
			retryAfter = remaining
		}
	}
	return &SelectionError{
		Reason:     SelectionFailureAllCredentialsQuota,
		Message:    fmt.Sprintf("every key for model %q is in quota cooldown; retry after the earliest cooldown ends", model),
		Decision:   decision.withFailure(SelectionFailureAllCredentialsQuota),
		RetryAfter: retryAfter,
	}
}

// CredentialQuotaExhaustedError reports the canonical all-credentials-quota
// selection error for a request when every candidate is in an active quota
// cooldown. Retry loops call it after exhausting a round so they can fail fast
// with 429 + Retry-After when every key is cooling, while keeping their normal
// transient backoff when an active non-quota candidate still exists.
func (r *Router) CredentialQuotaExhaustedError(req *http.Request, body []byte) (*SelectionError, bool) {
	if r == nil || req == nil || req.URL == nil {
		return nil, false
	}
	rawPath := req.URL.Path
	features := requestFeaturesFor(req, rawPath, body)
	model := features.ModelName
	requireNativeResponses := requiresNativeResponsesPath(req.Context(), rawPath)

	r.mu.RLock()
	defer r.mu.RUnlock()
	candidates := r.candidatesForRequest(rawPath, model, features, requireNativeResponses)
	if len(candidates) == 0 {
		return nil, false
	}
	now := time.Now()
	for _, candidate := range candidates {
		if _, rested := r.credentialRestActiveLocked(candidate, now); !rested {
			return nil, false
		}
	}
	decision := r.buildDecisionTrace(rawPath, model, nil, features, requireNativeResponses)
	return r.credentialQuotaSelectionErrorLocked(candidates, model, decision, now), true
}

func (d *DecisionTrace) markAvailable(available []*Target) {
	if d == nil {
		return
	}
	availableSet := make(map[string]struct{}, len(available))
	for _, target := range available {
		if target != nil {
			availableSet[target.ID] = struct{}{}
		}
	}
	d.AvailableCount = len(availableSet)
	for i := range d.Candidates {
		if _, ok := availableSet[d.Candidates[i].ID]; ok {
			d.Candidates[i].Selectable = true
			d.Candidates[i].FilterReason = ""
		}
	}
}

// markCredentialStandby labels the ready keys that a channel keeps behind its
// current queue head. They remain available to retries (Selectable stays true)
// but are not initial-pick candidates, so the inspector must not present them
// as selected or rank them ahead of the head.
func (d *DecisionTrace) markCredentialStandby(allAvailable, poolHeads []*Target) {
	if d == nil {
		return
	}
	available := make(map[string]struct{}, len(allAvailable))
	for _, target := range allAvailable {
		if target != nil {
			available[target.ID] = struct{}{}
		}
	}
	heads := make(map[string]struct{}, len(poolHeads))
	for _, target := range poolHeads {
		if target != nil {
			heads[target.ID] = struct{}{}
		}
	}
	for i := range d.Candidates {
		if !d.Candidates[i].Selectable {
			continue
		}
		if _, ok := available[d.Candidates[i].ID]; !ok {
			continue
		}
		if _, ok := heads[d.Candidates[i].ID]; ok {
			continue
		}
		d.Candidates[i].FilterReason = "credential_standby"
	}
}

// rankCandidateOrder returns the selection-consideration order for the ready
// candidates: the current channel-level pool first (cost order), then every
// other ready key (pool standby keys and lower priority tiers). Pool backups
// therefore never rank ahead of the queue head that would actually serve the
// first attempt.
func (r *Router) rankCandidateOrder(selectionPool, allAvailable []*Target, features RequestFeatures) []string {
	order := make([]string, 0, len(allAvailable))
	seen := make(map[string]struct{}, len(allAvailable))
	appendSorted := func(targets []*Target) {
		sorted := append([]*Target(nil), targets...)
		slices.SortFunc(sorted, func(a, b *Target) int {
			return compareScore(a, r.expectedCost(a, features), b, r.expectedCost(b, features))
		})
		for _, target := range sorted {
			if target == nil {
				continue
			}
			if _, ok := seen[target.ID]; ok {
				continue
			}
			seen[target.ID] = struct{}{}
			order = append(order, target.ID)
		}
	}
	appendSorted(selectionPool)
	appendSorted(allAvailable)
	return order
}

func (d *DecisionTrace) withSelection(selectedID string, score float64) *DecisionTrace {
	if d == nil {
		return nil
	}
	d.SelectedID = selectedID
	d.SelectedRouteTargetID = selectedID
	d.SelectedScore = score
	return d
}

func (d *DecisionTrace) withSelectedTarget(target *Target, score float64) *DecisionTrace {
	if d == nil {
		return nil
	}
	if target == nil {
		return d.withSelection("", score)
	}
	d.SelectedID = target.ID
	d.SelectedRouteTargetID = target.RouteTargetID
	d.SelectedChannelID = target.ChannelID
	d.SelectedCredentialID = target.CredentialID
	d.SelectedCredentialHint = target.CredentialHint
	d.SelectedScore = score
	return d
}

func (d *DecisionTrace) withFailure(reason string) *DecisionTrace {
	if d == nil {
		return nil
	}
	d.FailureReason = reason
	return d
}

func (d *DecisionTrace) withSticky(status string, keyFingerprint string, targetID string, breakID string) *DecisionTrace {
	if d == nil {
		return nil
	}
	return d.withStickyTarget(status, keyFingerprint, nil, targetID, breakID)
}

func (d *DecisionTrace) withStickyTarget(status string, keyFingerprint string, target *Target, targetID string, breakID string) *DecisionTrace {
	if d == nil {
		return nil
	}
	d.StickyStatus = status
	d.StickyKeyFingerprint = keyFingerprint
	d.StickyTargetID = targetID
	d.StickyBreakID = breakID
	event := StickyDecision{
		Status:         status,
		KeyFingerprint: keyFingerprint,
		TargetID:       targetID,
		BreakID:        breakID,
	}
	if target != nil {
		event.RouteTargetID = target.RouteTargetID
		event.ChannelID = target.ChannelID
		event.CredentialID = target.CredentialID
		event.CredentialHint = target.CredentialHint
	}
	d.StickyEvents = append(d.StickyEvents, event)
	return d
}

func (r *Router) Complete(selection *Selection, outcome Outcome) {
	if selection == nil || selection.Target == nil {
		return
	}
	selection.Target.onFinish(selection.Request, outcome, r.costs, r.failureThreshold, r.openWindow)
}

func (r *Router) Release(selection *Selection) {
	if selection == nil || selection.Target == nil {
		return
	}
	selection.Target.onRelease(selection.Request)
}

func (r *Router) pick(candidates []*Target, req RequestFeatures) (*Target, float64) {
	if r.planEngine == "route" {
		if picked, score, ok := r.pickRoute(candidates, req); ok {
			return picked, score
		}
	}
	if len(candidates) == 1 || r.policy == PolicyFirstAvailable {
		best := candidates[0]
		bestScore := r.expectedCost(best, req)
		for _, candidate := range candidates[1:] {
			candidateScore := r.expectedCost(candidate, req)
			if compareScore(candidate, candidateScore, best, bestScore) < 0 {
				best = candidate
				bestScore = candidateScore
			}
		}
		return best, bestScore
	}

	return r.pickCostAware(candidates, req)
}

func (r *Router) pickCostAware(candidates []*Target, req RequestFeatures) (*Target, float64) {
	if len(candidates) == 1 {
		return candidates[0], r.expectedCost(candidates[0], req)
	}
	// math/rand/v2's package-level functions are safe for concurrent use
	// (per-P state), which matters because selectTargets holds the router's
	// read lock rather than an exclusive one, so several selectors run at once.
	// A shared *rand.Rand here was a data race on the default policy.
	if rand.Float64() < r.costs.Epsilon {
		idx := rand.IntN(len(candidates))
		return candidates[idx], r.expectedCost(candidates[idx], req)
	}

	aIdx := rand.IntN(len(candidates))
	bIdx := rand.IntN(len(candidates) - 1)
	if bIdx >= aIdx {
		bIdx++
	}
	a := candidates[aIdx]
	b := candidates[bIdx]
	scoreA := r.expectedCost(a, req)
	scoreB := r.expectedCost(b, req)
	if compareScore(a, scoreA, b, scoreB) <= 0 {
		return a, scoreA
	}
	return b, scoreB
}

func (r *Router) candidatesForRequest(rawPath string, model string, features RequestFeatures, requireNativeResponses bool) []*Target {
	return r.candidatesForRequestWithConversion(rawPath, model, features, requireNativeResponses, r.conversionEnabled)
}

func (r *Router) candidatesForRequestWithConversion(rawPath string, model string, features RequestFeatures, requireNativeResponses bool, allowConversion bool) []*Target {
	if model == ModelDiscoveryListModels {
		candidates := make([]*Target, 0, len(r.targets))
		for _, target := range r.targets {
			if r.supportsPathWithConversion(target, rawPath, features, allowConversion) && supportsRequestFeatures(target, features) &&
				!blockedByNativeResponsesRequirement(target, model, requireNativeResponses) {
				candidates = append(candidates, target)
			}
		}
		return candidates
	}

	var candidates []*Target
	if model != "" {
		for _, target := range r.modelToTargets[strings.ToLower(model)] {
			if _, disabled := target.disabledModels[strings.ToLower(strings.TrimSpace(model))]; disabled {
				continue
			}
			if r.supportsPathWithConversion(target, rawPath, features, allowConversion) && supportsRequestFeatures(target, features) &&
				!blockedByNativeResponsesRequirement(target, model, requireNativeResponses) {
				candidates = append(candidates, target)
			}
		}
	}
	if len(candidates) > 0 {
		return candidates
	}

	var fallback []*Target
	for _, target := range r.targets {
		// A database-managed channel only serves the models the operator
		// enabled. It is either declared and enabled, declared and disabled, or
		// not configured at all; none of those may borrow another target.
		if target.configuredModelsOnly && model != "" {
			continue
		}
		if model != "" && !target.allowUndeclaredModels {
			continue
		}
		if !r.supportsPathWithConversion(target, rawPath, features, allowConversion) || !supportsRequestFeatures(target, features) {
			continue
		}
		if blockedByNativeResponsesRequirement(target, model, requireNativeResponses) {
			continue
		}
		fallback = append(fallback, target)
	}
	return fallback
}

// noCandidateFailure explains why no target can serve a named model without
// contacting an upstream. The order matters: a model that at least one target
// serves but no target can serve *this request* is a support problem, while a
// model that only appears in disabled lists is an authorization problem the
// operator can fix, and a model that appears nowhere is usually a client typo.
func (r *Router) noCandidateFailure(model, endpoint string) (string, string) {
	key := strings.ToLower(strings.TrimSpace(model))
	var enabledOn, disabledOn []string
	for _, target := range r.targets {
		if _, disabled := target.disabledModels[key]; disabled {
			disabledOn = append(disabledOn, target.ChannelID)
			continue
		}
		target.mu.RLock()
		_, enabled := target.models[key]
		target.mu.RUnlock()
		if enabled {
			enabledOn = append(enabledOn, target.ChannelID)
		}
	}
	if len(enabledOn) > 0 {
		slices.Sort(enabledOn)
		return SelectionFailureNoSupportingTarget, fmt.Sprintf(
			"no upstream target supports model %q for endpoint %q (enabled on %s, but no provider supports this endpoint or request shape)",
			model, endpoint, strings.Join(enabledOn, ", "))
	}
	if len(disabledOn) > 0 {
		slices.Sort(disabledOn)
		return SelectionFailureModelNotEnabled, fmt.Sprintf(
			"model %q is not enabled on any provider (declared but disabled on %s); enable it under that provider's models in Monitor",
			model, strings.Join(disabledOn, ", "))
	}
	return SelectionFailureModelUnknown, fmt.Sprintf(
		"model %q is not configured on any provider; sync the provider's model list and enable it in Monitor",
		model)
}

func modelSet(models []string) map[string]struct{} {
	set := make(map[string]struct{}, len(models))
	for _, model := range normalizeModels(models) {
		set[model] = struct{}{}
	}
	return set
}

func (r *Router) refreshTarget(target *Target) ([]string, string, error) {
	// Discovery is inventory, never authorization, for database-managed targets.
	if target.configuredModelsOnly {
		candidates := make([]string, 0, len(target.StaticModels)+len(target.UpstreamModelNames))
		candidates = append(candidates, target.StaticModels...)
		candidates = append(candidates, target.UpstreamModelNames...)
		models := make([]string, 0, len(candidates))
		for _, model := range candidates {
			if _, disabled := target.disabledModels[model]; !disabled {
				models = append(models, model)
			}
		}
		status := "static"
		if len(models) == 0 {
			status = "empty"
		}
		return models, status, nil
	}
	modelSet := map[string]struct{}{}
	for _, model := range target.StaticModels {
		modelSet[strings.ToLower(model)] = struct{}{}
	}
	for _, model := range target.UpstreamModelNames {
		modelSet[strings.ToLower(model)] = struct{}{}
	}

	status := "static"
	var discoverErr error
	if target.ModelDiscovery != ModelDiscoveryDisabled && target.ModelDiscovery != ModelDiscoveryStaticOnly {
		discovered, err := upstream.DiscoverModelsResolved(target.Upstream, target.Upstream.HTTPClient(nil))
		if err != nil {
			discoverErr = err
			status = "error"
		} else {
			status = "ready"
			for _, model := range discovered {
				modelSet[strings.ToLower(strings.TrimSpace(model))] = struct{}{}
			}
		}
	}

	models := make([]string, 0, len(modelSet))
	for model := range modelSet {
		if model != "" {
			models = append(models, model)
		}
	}
	slices.Sort(models)
	if len(models) == 0 && discoverErr == nil {
		status = "empty"
	}
	return models, status, discoverErr
}

func (r *Router) refreshAll(heal bool) (int, error) {
	r.mu.RLock()
	targets := append([]*Target(nil), r.targets...)
	r.mu.RUnlock()
	return r.refreshTargets(targets, heal)
}

// refreshTargets is the background and proxy entry point. The router only
// updates its in-memory snapshot: upstream discovery results are not
// configuration, and the legacy upstream_targets/upstream_models tables are no
// longer written by the router.
func (r *Router) refreshTargets(targets []*Target, heal ...bool) (int, error) {
	return r.refreshTargetsInMemory(targets, heal...), nil
}

// refreshTargetsInMemory refreshes targets over the network and applies the
// result to the running targets.
func (r *Router) refreshTargetsInMemory(targets []*Target, heal ...bool) int {
	wantHeal := len(heal) == 0 || heal[0]
	var usable int
	for _, target := range targets {
		models, status, refreshErr := r.refreshTarget(target)
		if refreshErr == nil || len(models) > 0 {
			usable++
		}
		target.setRefreshResult(models, status, refreshErr, r.failureThreshold, r.openWindow, r.costs, wantHeal)
	}
	return usable
}

func (r *Router) rebuildCatalog() {
	catalog := make(map[string][]*Target)
	for _, target := range r.targets {
		// Each target's model set is read under that target's own lock. The refresh
		// path replaces it with setRefreshResult while holding only that lock, so
		// reading it here while holding only the router's lock would be a data race on
		// a plain map - one Go escalates to "concurrent map read and map write", which
		// takes the process down. The lock order (router lock, then target lock) is the
		// one expectedCost and selectTargets already use.
		for _, model := range target.modelNames() {
			catalog[model] = append(catalog[model], target)
		}
	}
	for _, targets := range catalog {
		slices.SortFunc(targets, func(a, b *Target) int {
			return compareScore(a, r.expectedCost(a, RequestFeatures{}), b, r.expectedCost(b, RequestFeatures{}))
		})
	}
	r.modelToTargets = catalog
}

// modelNames returns a copy of the target's model set. The caller must not already
// hold t.mu. It exists for callers that iterate the models while holding the router's
// lock: the copy is taken under the target's lock, so it cannot race with the refresh
// path that replaces the set.
func (t *Target) modelNames() []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	models := make([]string, 0, len(t.models))
	for model := range t.models {
		models = append(models, model)
	}
	return models
}

func (t *Target) setRefreshResult(models []string, status string, refreshErr error, failureThreshold int64, openWindow time.Duration, costs costConfig, heal ...bool) {
	wantHeal := len(heal) == 0 || heal[0]
	t.mu.Lock()
	defer t.mu.Unlock()
	t.models = make(map[string]struct{}, len(models))
	for _, model := range models {
		if model != "" {
			t.models[strings.ToLower(model)] = struct{}{}
		}
	}
	t.lastRefreshAt = time.Now().UTC()
	t.lastRefreshStatus = status
	if refreshErr != nil {
		t.lastRefreshError = refreshErr.Error()
	} else {
		t.lastRefreshError = ""
	}
	if wantHeal {
		t.applyRefreshHealthLocked(models, status, refreshErr, failureThreshold, openWindow, costs)
	}
}

func (t *Target) applyRefreshHealthLocked(models []string, status string, refreshErr error, failureThreshold int64, openWindow time.Duration, costs costConfig) {
	if status != "ready" && status != "empty" && status != "static" && status != "error" {
		return
	}
	if failureThreshold <= 0 {
		failureThreshold = 3
	}
	if openWindow <= 0 {
		openWindow = 15 * time.Second
	}
	if refreshErr != nil {
		t.consecutiveFailures++
		if t.errorRate > 0 {
			t.errorRate = ewma(t.errorRate, 1, costs.FastAlpha)
		}
		if t.consecutiveFailures >= failureThreshold {
			t.healthState = HealthOpen
			t.openUntil = time.Now().Add(openWindow)
			t.consecutiveFailures = 0
			return
		}
		if t.healthState != HealthOpen {
			t.healthState = HealthDegraded
		}
		return
	}
	t.errorRate = ewma(t.errorRate, 0, costs.FastAlpha)
	t.timeoutRate = ewma(t.timeoutRate, 0, costs.FastAlpha)
	t.consecutiveFailures = 0
	if t.healthState == HealthOpen || t.healthState == HealthDegraded || t.healthState == HealthProbation {
		t.healthState = HealthProbation
		t.openUntil = time.Time{}
	}
	for _, model := range models {
		state := t.modelHealth[strings.ToLower(strings.TrimSpace(model))]
		if state == nil {
			continue
		}
		if state.healthState == HealthOpen || state.healthState == HealthDegraded || state.healthState == HealthProbation {
			state.healthState = HealthProbation
			state.openUntil = time.Time{}
			state.consecutiveFailures = 0
			state.errorRate = ewma(state.errorRate, 0, costs.FastAlpha)
		}
	}
}

func (t *Target) inheritRuntimeState(old *Target) {
	if t == nil || old == nil {
		return
	}
	old.mu.RLock()
	defer old.mu.RUnlock()
	t.consecutiveFailures = old.consecutiveFailures
	t.openUntil = old.openUntil
	t.lastRefreshAt = old.lastRefreshAt
	t.lastRefreshStatus = old.lastRefreshStatus
	t.lastRefreshError = old.lastRefreshError
	t.ttftFastMs = old.ttftFastMs
	t.ttftSlowMs = old.ttftSlowMs
	t.reqLatencyFastMs = old.reqLatencyFastMs
	t.reqLatencySlowMs = old.reqLatencySlowMs
	t.errorRate = old.errorRate
	t.timeoutRate = old.timeoutRate
	t.cancelRate = old.cancelRate
	t.healthState = old.healthState
	// Per-model breakers are health state, not configuration. Dropping them let
	// any unrelated management write (a display-name edit, enabling one model)
	// reset a recovering model to healthy. In-flight counters are deliberately
	// not copied: they belong to the retired objects and would never be released
	// on the new target.
	if len(old.modelHealth) > 0 {
		t.modelHealth = make(map[string]*modelHealthState, len(old.modelHealth))
		for model, state := range old.modelHealth {
			if state == nil {
				continue
			}
			copied := *state
			t.modelHealth[model] = &copied
		}
	}
}

func (t *Target) snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	// The monitor reads this snapshot to decide whether a channel is healthy.
	// Reporting an elapsed window as still open would tell an operator to keep
	// waiting for a channel that routing would already use again.
	t.promoteAllElapsedWindowsLocked(time.Now())
	models := make([]string, 0, len(t.models))
	for model := range t.models {
		models = append(models, model)
	}
	slices.Sort(models)
	health := t.healthState
	if health == "" {
		health = HealthHealthy
	}
	var modelHealth map[string]ModelHealthSnapshot
	if len(t.modelHealth) > 0 {
		modelHealth = make(map[string]ModelHealthSnapshot, len(t.modelHealth))
		for model, state := range t.modelHealth {
			if state == nil {
				continue
			}
			stateHealth := state.healthState
			if stateHealth == "" {
				stateHealth = HealthHealthy
			}
			modelHealth[model] = ModelHealthSnapshot{
				HealthState: stateHealth,
				OpenUntil:   state.openUntil,
				ErrorRate:   state.errorRate,
			}
		}
	}
	return Snapshot{
		ID:                t.ID,
		Name:              t.DisplayName(),
		RouteTargetID:     t.RouteTargetID,
		ChannelID:         t.ChannelID,
		CredentialID:      t.CredentialID,
		CredentialHint:    t.CredentialHint,
		Enabled:           t.Enabled,
		Priority:          t.Priority,
		Weight:            t.Weight,
		CapacityHint:      t.CapacityHint,
		ModelDiscovery:    t.ModelDiscovery,
		BaseURL:           t.Upstream.BaseURL,
		ProviderPreset:    t.Upstream.ProviderPreset,
		APIType:           t.Upstream.APIType,
		Mode:              t.Upstream.Mode,
		ProtocolFamily:    t.Upstream.ProtocolFamily,
		RoutingProfile:    t.Upstream.RoutingProfile,
		HealthState:       health,
		Inflight:          t.inflight,
		InflightStreaming: t.inflightStreaming,
		InflightNonStream: t.inflightNonStream,
		TTFTFastMs:        t.ttftFastMs,
		TTFTSlowMs:        t.ttftSlowMs,
		LatencyFastMs:     t.reqLatencyFastMs,
		LatencySlowMs:     t.reqLatencySlowMs,
		ErrorRate:         t.errorRate,
		TimeoutRate:       t.timeoutRate,
		CancelRate:        t.cancelRate,
		LastRefreshAt:     t.lastRefreshAt,
		LastRefreshStatus: t.lastRefreshStatus,
		LastRefreshError:  t.lastRefreshError,
		OpenUntil:         t.openUntil,
		Models:            models,
		ModelHealth:       modelHealth,
	}
}

// promoteElapsedWindowsLocked moves every open circuit whose window has already
// ended to probation, at both health scopes. Selection and the routing
// diagnostics both need the same answer, so both call this rather than reading
// the raw state.
func (t *Target) promoteElapsedWindowsLocked(now time.Time, model string) {
	t.promoteTargetWindowLocked(now)
	if modelKey := strings.ToLower(strings.TrimSpace(model)); modelKey != "" {
		t.promoteModelWindowLocked(now, modelKey)
	}
}

// promoteAllElapsedWindowsLocked is the model-agnostic form used by the
// snapshot the monitor reads, which reports every model's health at once.
func (t *Target) promoteAllElapsedWindowsLocked(now time.Time) {
	t.promoteTargetWindowLocked(now)
	for modelKey := range t.modelHealth {
		t.promoteModelWindowLocked(now, modelKey)
	}
}

func (t *Target) promoteTargetWindowLocked(now time.Time) {
	// `!now.Before` rather than `now.After`: canSelect treats the circuit as
	// closed at now == openUntil, so promotion has to happen at the same instant
	// or the decision trace reports an open channel next to selectable=true.
	if t.healthState == HealthOpen && !t.openUntil.IsZero() && !now.Before(t.openUntil) {
		t.healthState = HealthProbation
		t.openUntil = time.Time{}
	}
}

func (t *Target) promoteModelWindowLocked(now time.Time, modelKey string) {
	if state := t.modelHealth[modelKey]; state != nil {
		if state.healthState == HealthOpen && !state.openUntil.IsZero() && !now.Before(state.openUntil) {
			state.healthState = HealthProbation
			state.openUntil = time.Time{}
		}
	}
}

func (t *Target) canSelect(now time.Time, model string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.promoteElapsedWindowsLocked(now, model)
	if t.healthState == HealthOpen && !t.openUntil.IsZero() && now.Before(t.openUntil) {
		return false
	}
	if t.healthState == HealthProbation && t.inflight >= probationInflightLimit {
		return false
	}
	modelKey := strings.ToLower(strings.TrimSpace(model))
	if modelKey != "" {
		if state := t.modelHealth[modelKey]; state != nil {
			if state.healthState == HealthOpen && !state.openUntil.IsZero() && now.Before(state.openUntil) {
				return false
			}
			if state.healthState == HealthProbation && t.modelProbationFullLocked(modelKey) {
				return false
			}
		}
	}
	return true
}

func (t *Target) candidateDecision(rawPath string, model string, now time.Time, features RequestFeatures, requireNativeResponses bool, conversionEnabled bool) CandidateDecision {
	t.mu.Lock()
	defer t.mu.Unlock()

	// An open window that has already elapsed is no longer open. `canSelect`
	// promotes it lazily, and this diagnostic must apply the same promotion:
	// otherwise the first request after a window ends records
	// `health_state=open` next to `selectable=true`, which reads as a
	// contradiction to anyone triaging the cassette.
	t.promoteElapsedWindowsLocked(now, model)

	decision := CandidateDecision{
		ID:             t.ID,
		RouteTargetID:  t.RouteTargetID,
		ChannelID:      t.ChannelID,
		CredentialID:   t.CredentialID,
		CredentialHint: t.CredentialHint,
		ProviderPreset: t.Upstream.ProviderPreset,
		APIType:        t.Upstream.APIType,
		Mode:           t.Upstream.Mode,
		BaseURL:        t.Upstream.BaseURL,
		Priority:       t.Priority,
		Weight:         t.Weight,
		HealthState:    t.healthState,
		SupportsPath:   convertAwareSupportsPath(t, rawPath, features, conversionEnabled),
		SupportsModel:  t.supportsModelLocked(model),
		SupportsTools:  supportsRequestFeatures(t, features),
		Selectable:     true,
	}
	if !t.openUntil.IsZero() {
		openUntil := t.openUntil
		decision.OpenUntil = &openUntil
	}
	if modelKey := strings.ToLower(strings.TrimSpace(model)); modelKey != "" {
		if state := t.modelHealth[modelKey]; state != nil {
			decision.ModelHealthState = state.healthState
			if !state.openUntil.IsZero() {
				openUntil := state.openUntil
				decision.ModelOpenUntil = &openUntil
			}
		}
	}
	if !decision.SupportsPath {
		decision.Selectable = false
		decision.FilterReason = "unsupported_path"
		return decision
	}
	if !decision.SupportsModel {
		decision.Selectable = false
		decision.FilterReason = "unsupported_model"
		return decision
	}
	if !decision.SupportsTools {
		decision.Selectable = false
		decision.FilterReason = "unsupported_tools"
		return decision
	}
	// A marked pass-through needs the Responses surface itself. SupportsPath stays true:
	// the target can serve the model on this path through the local runtime, it just
	// cannot receive the request unchanged. The distinct reason says which of the two
	// excluded it.
	if blockedByNativeResponsesRequirement(t, model, requireNativeResponses) {
		decision.Selectable = false
		decision.FilterReason = "native_responses_required"
		return decision
	}
	if t.healthState == HealthOpen && !t.openUntil.IsZero() && now.Before(t.openUntil) {
		decision.Selectable = false
		decision.FilterReason = "target_open"
		return decision
	}
	if t.healthState == HealthProbation && t.inflight >= probationInflightLimit {
		decision.Selectable = false
		decision.FilterReason = "target_probation_full"
		return decision
	}
	modelKey := strings.ToLower(strings.TrimSpace(model))
	if modelKey != "" {
		if state := t.modelHealth[modelKey]; state != nil {
			if state.healthState == HealthOpen && !state.openUntil.IsZero() && now.Before(state.openUntil) {
				decision.Selectable = false
				decision.FilterReason = "model_open"
				if decision.ModelHealthState == "" {
					decision.ModelHealthState = state.healthState
				}
				return decision
			}
			if state.healthState == HealthProbation && t.modelProbationFullLocked(modelKey) {
				decision.Selectable = false
				decision.FilterReason = "model_probation_full"
				return decision
			}
		}
	}
	return decision
}

func credentialDecisionFromTarget(target *Target) CredentialDecisionInfo {
	if target == nil {
		return CredentialDecisionInfo{}
	}
	return CredentialDecisionInfo{
		RouteTargetID:  target.RouteTargetID,
		ChannelID:      target.ChannelID,
		CredentialID:   target.CredentialID,
		CredentialHint: target.CredentialHint,
	}
}

func (t *Target) supportsModelLocked(model string) bool {
	modelKey := strings.ToLower(strings.TrimSpace(model))
	if _, disabled := t.disabledModels[modelKey]; disabled {
		return false
	}
	if modelKey == "" || modelKey == ModelDiscoveryListModels {
		return true
	}
	_, ok := t.models[modelKey]
	return ok || t.allowUndeclaredModels
}

func (t *Target) onStart(req RequestFeatures) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.startLocked(req)
}

// startLocked increments the in-flight counters. The caller holds t.mu.
func (t *Target) startLocked(req RequestFeatures) {
	t.inflight++
	if req.Stream {
		t.inflightStreaming++
	} else {
		t.inflightNonStream++
	}
	if modelKey := normalizeModelKey(req.ModelName); modelKey != "" {
		if t.modelInflight == nil {
			t.modelInflight = make(map[string]int64)
		}
		t.modelInflight[modelKey]++
	}
}

// tryStart is canSelect and onStart in one critical section.
//
// Selection used to check the gate with canSelect and reserve later with
// onStart, two separate acquisitions of t.mu. Two concurrent requests for a
// target in probation both saw inflight == 0 and both were admitted, so the
// documented "one probe per probation window" invariant held only for
// sequential callers. This re-checks the same gates under the lock that
// performs the increment, so losing the race simply makes the candidate
// unavailable for this request.
func (t *Target) tryStart(now time.Time, model string, req RequestFeatures) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.promoteElapsedWindowsLocked(now, model)
	if t.healthState == HealthOpen && !t.openUntil.IsZero() && now.Before(t.openUntil) {
		return false
	}
	if t.healthState == HealthProbation && t.inflight >= probationInflightLimit {
		return false
	}
	modelKey := normalizeModelKey(model)
	if modelKey != "" {
		if state := t.modelHealth[modelKey]; state != nil {
			if state.healthState == HealthOpen && !state.openUntil.IsZero() && now.Before(state.openUntil) {
				return false
			}
			if state.healthState == HealthProbation && t.modelInflight[modelKey] >= probationInflightLimit {
				return false
			}
		}
	}
	t.startLocked(req)
	return true
}

func (t *Target) onRelease(req RequestFeatures) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.releaseLocked(req)
}

func (t *Target) onFinish(req RequestFeatures, outcome Outcome, costs costConfig, failureThreshold int64, openWindow time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.releaseLocked(req)

	if outcome.DurationMs > 0 {
		t.reqLatencyFastMs = ewma(t.reqLatencyFastMs, outcome.DurationMs, costs.FastAlpha)
		t.reqLatencySlowMs = ewma(t.reqLatencySlowMs, outcome.DurationMs, costs.SlowAlpha)
	}
	if outcome.TTFTMs > 0 {
		t.ttftFastMs = ewma(t.ttftFastMs, outcome.TTFTMs, costs.FastAlpha)
		t.ttftSlowMs = ewma(t.ttftSlowMs, outcome.TTFTMs, costs.SlowAlpha)
	}

	if outcome.ClientCanceled {
		t.cancelRate = ewma(t.cancelRate, 1, costs.FastAlpha)
		return
	}
	t.cancelRate = ewma(t.cancelRate, 0, costs.FastAlpha)

	healthFailure := countsAsUpstreamHealthFailure(outcome)
	modelScoped := shouldUpdateModelHealth(req, outcome)
	if modelScoped {
		t.updateModelHealthLocked(req.ModelName, outcome, costs, failureThreshold, openWindow)
	}
	if outcome.Success {
		t.errorRate = ewma(t.errorRate, 0, costs.FastAlpha)
		t.timeoutRate = ewma(t.timeoutRate, 0, costs.FastAlpha)
		t.consecutiveFailures = 0
	} else if healthFailure && !modelScoped {
		t.errorRate = ewma(t.errorRate, 1, costs.FastAlpha)
		t.consecutiveFailures++
		if countsAsUpstreamTimeout(outcome) {
			t.timeoutRate = ewma(t.timeoutRate, 1, costs.FastAlpha)
		} else {
			t.timeoutRate = ewma(t.timeoutRate, 0, costs.FastAlpha)
		}
	}

	ttftRatio := ratio(t.ttftFastMs, t.ttftSlowMs)
	switch {
	case t.healthState == HealthProbation && outcome.Success:
		t.healthState = HealthHealthy
		t.openUntil = time.Time{}
		t.consecutiveFailures = 0
	case t.healthState == HealthProbation && healthFailure:
		// A failed probation probe is evidence the channel is still broken, so it
		// must re-open the window. Without this case the switch fell through to the
		// default branch and reported the channel healthy again: a single failed
		// request after a refresh heal restored full concurrency for every model.
		// The per-model scope has always opened on the same event.
		t.healthState = HealthOpen
		t.openUntil = time.Now().Add(openWindow)
		t.consecutiveFailures = 0
	case t.consecutiveFailures >= failureThreshold || t.errorRate >= costs.ErrorRateOpen || t.timeoutRate >= costs.TimeoutRateOpen:
		t.healthState = HealthOpen
		t.openUntil = time.Now().Add(openWindow)
		t.consecutiveFailures = 0
	case t.errorRate >= costs.ErrorRateDegraded || t.timeoutRate >= costs.TimeoutRateDegraded || ttftRatio >= costs.TTFTDegradedRatio:
		if t.healthState != HealthProbation {
			t.healthState = HealthDegraded
		}
	default:
		if t.healthState != HealthOpen {
			t.healthState = HealthHealthy
		}
	}
}

func (t *Target) releaseLocked(req RequestFeatures) {
	if t.inflight > 0 {
		t.inflight--
	}
	if req.Stream {
		if t.inflightStreaming > 0 {
			t.inflightStreaming--
		}
	} else if t.inflightNonStream > 0 {
		t.inflightNonStream--
	}
	if modelKey := normalizeModelKey(req.ModelName); modelKey != "" && t.modelInflight[modelKey] > 0 {
		t.modelInflight[modelKey]--
	}
}

func shouldUpdateModelHealth(req RequestFeatures, outcome Outcome) bool {
	if strings.TrimSpace(req.ModelName) == "" || outcome.ClientCanceled {
		return false
	}
	if outcome.Success {
		return true
	}
	if outcome.StatusCode == 0 {
		return false
	}
	return countsAsUpstreamHealthFailure(outcome)
}

func (t *Target) updateModelHealthLocked(model string, outcome Outcome, costs costConfig, failureThreshold int64, openWindow time.Duration) {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return
	}
	if t.modelHealth == nil {
		t.modelHealth = map[string]*modelHealthState{}
	}
	state := t.modelHealth[model]
	if state == nil {
		state = &modelHealthState{healthState: HealthHealthy}
		t.modelHealth[model] = state
	}
	if failureThreshold <= 0 {
		failureThreshold = 3
	}
	if openWindow <= 0 {
		openWindow = 15 * time.Second
	}
	if outcome.Success {
		state.errorRate = ewma(state.errorRate, 0, costs.FastAlpha)
		state.consecutiveFailures = 0
		if state.healthState == HealthOpen || state.healthState == HealthProbation || state.healthState == HealthDegraded {
			state.healthState = HealthHealthy
			state.openUntil = time.Time{}
		}
		return
	}
	state.errorRate = ewma(state.errorRate, 1, costs.FastAlpha)
	state.consecutiveFailures++
	switch {
	case state.healthState == HealthProbation:
		state.healthState = HealthOpen
		state.openUntil = time.Now().Add(openWindow)
		state.consecutiveFailures = 0
	case state.consecutiveFailures >= failureThreshold || state.errorRate >= costs.ErrorRateOpen:
		state.healthState = HealthOpen
		state.openUntil = time.Now().Add(openWindow)
		state.consecutiveFailures = 0
	case state.errorRate >= costs.ErrorRateDegraded:
		state.healthState = HealthDegraded
	}
}

func countsAsUpstreamHealthFailure(outcome Outcome) bool {
	if outcome.Success || outcome.ClientCanceled || outcome.RequestError {
		return false
	}
	if outcome.StatusCode == 0 {
		return true
	}
	if outcome.StatusCode == http.StatusTooManyRequests || outcome.StatusCode == http.StatusPaymentRequired {
		// 402 is the OpenAI-family answer for an account that is out of money
		// (DeepSeek says "Insufficient Balance"). The request may well be valid,
		// so it is the channel-model pair that is unhealthy: leaving 402 out
		// would keep a spent channel looking healthy and let it be selected
		// again on every request.
		return true
	}
	if outcome.StatusCode == http.StatusRequestTimeout ||
		outcome.StatusCode == http.StatusBadGateway ||
		outcome.StatusCode == http.StatusServiceUnavailable ||
		outcome.StatusCode == http.StatusGatewayTimeout {
		return true
	}
	return outcome.StatusCode >= 500
}

func countsAsUpstreamTimeout(outcome Outcome) bool {
	return outcome.StatusCode == http.StatusRequestTimeout ||
		outcome.StatusCode == http.StatusGatewayTimeout ||
		(outcome.Stream && outcome.TTFTMs <= 0)
}

func (r *Router) expectedCost(target *Target, req RequestFeatures) float64 {
	// One read lock and one snapshot: the cost comparison walks every
	// candidate, and taking a write lock per candidate serialised concurrent
	// selects on a counter update that only needs read access.
	target.mu.RLock()
	inflight := target.inflight
	inflightStreaming := target.inflightStreaming
	ttftFastMs := target.ttftFastMs
	ttftSlowMs := target.ttftSlowMs
	reqLatencyFastMs := target.reqLatencyFastMs
	reqLatencySlowMs := target.reqLatencySlowMs
	errorRate := target.errorRate
	timeoutRate := target.timeoutRate
	consecutiveFailures := target.consecutiveFailures
	healthState := target.healthState
	weight := target.Weight
	capacityHint := target.CapacityHint
	target.mu.RUnlock()

	prefillCost := estimatePrefillCost(req)
	decodeCost := estimateDecodeCost(req)
	queuePressure := 0.35*norm(float64(inflight), 8) +
		0.35*norm(ttftFastMs, 1200) +
		0.20*maxFloat(0, norm(ttftFastMs, 1200)-norm(ttftSlowMs, 1200))
	decodePressure := 0.40*norm(float64(inflightStreaming), 6) +
		0.35*norm(reqLatencyFastMs, 4000) +
		0.25*maxFloat(0, norm(reqLatencyFastMs, 4000)-norm(reqLatencySlowMs, 4000))
	healthPenalty := 0.45*errorRate + 0.35*timeoutRate + 0.10*norm(float64(consecutiveFailures), 4)
	switch healthState {
	case HealthDegraded:
		healthPenalty += 0.25
	case HealthProbation:
		healthPenalty += 0.15
	case HealthOpen:
		healthPenalty += 10
	}
	occupancy := 0.45*norm(float64(inflight), 8) + 0.55*norm(float64(inflightStreaming), 6)
	capacity := math.Max(1, weight*capacityHint)
	cost := (queuePressure*prefillCost + decodePressure*decodeCost + occupancy + healthPenalty) / capacity
	if cost < r.costs.MinCostFloor {
		return r.costs.MinCostFloor
	}
	return cost
}

func estimatePrefillCost(req RequestFeatures) float64 {
	cost := 0.70*norm(req.EstPromptTokens, 512) + 0.30*norm(float64(req.RequestBytes), 4096)
	if req.HasTools {
		cost += 0.2
	}
	return maxFloat(cost, 0.05)
}

func estimateDecodeCost(req RequestFeatures) float64 {
	streamFlag := 0.0
	if req.Stream {
		streamFlag = 1.0
	}
	structuredPenalty := 0.0
	if req.HasStructuredOutput {
		structuredPenalty = 0.2
	}
	cost := 0.70*norm(req.MaxTokens, 512) + 0.20*streamFlag + 0.10*structuredPenalty
	return maxFloat(cost, 0.05)
}

func compareScore(a *Target, scoreA float64, b *Target, scoreB float64) int {
	if scoreA < scoreB {
		return -1
	}
	if scoreA > scoreB {
		return 1
	}
	if a.Priority > b.Priority {
		return -1
	}
	if a.Priority < b.Priority {
		return 1
	}
	return strings.Compare(a.ID, b.ID)
}

// supportsPath reports whether the target can serve rawPath for the model named
// in features. The API-surface check is per-model so that a model which only
// declares one protocol surface is not selected for the other one.
func supportsPath(target *Target, rawPath string, features RequestFeatures) bool {
	if target == nil {
		return false
	}
	return target.Upstream.SupportsRawPath(rawPath, features.ModelName)
}

func (r *Router) supportsPathWithConversion(target *Target, rawPath string, features RequestFeatures, allowConversion bool) bool {
	return convertAwareSupportsPath(target, rawPath, features, allowConversion)
}

// preferNativeCandidates drops conversion-only candidates while at least one
// native candidate is available. It is the hard passthrough-first rule; the
// candidate list it receives has already been filtered for health, exclusions
// and model support.
func preferNativeCandidates(available []*Target, rawPath string, features RequestFeatures) []*Target {
	if len(available) < 2 {
		return available
	}
	native := 0
	for _, target := range available {
		if supportsPath(target, rawPath, features) {
			native++
		}
	}
	if native == 0 || native == len(available) {
		return available
	}
	out := make([]*Target, 0, native)
	for _, target := range available {
		if supportsPath(target, rawPath, features) {
			out = append(out, target)
		}
	}
	return out
}

// convertAwareSupportsPath is supportsPath plus the optional conversion
// fallback. It is a free function because candidateDecision (a Target
// method) needs the same answer for the inspector's dry run.
func convertAwareSupportsPath(target *Target, rawPath string, features RequestFeatures, conversionEnabled bool) bool {
	if supportsPath(target, rawPath, features) {
		return true
	}
	if !conversionEnabled || target == nil {
		return false
	}
	client, err := protocolconvert.DetectFromPath(rawPath)
	if err != nil {
		// Endpoints with no conversion vocabulary (models, embeddings,
		// tokenize) keep the native rule only.
		return false
	}
	// The Responses entrypoint is owned by the local Responses runtime; the
	// forwarding path never converts it (see the proxy's conversion gate).
	if client == protocolconvert.ProtocolResponses {
		return false
	}
	decision, err := protocolconvert.PlanForRequest(protocolconvert.PlanRequest{
		Client: client,
		Caps:   target.Upstream.ProtocolCapabilitiesForModel(features.ModelName),
		Mode:   protocolconvert.ModePassthroughPreferred,
		Stream: features.Stream,
	})
	return err == nil && !decision.Reject()
}

func supportsRequestFeatures(target *Target, features RequestFeatures) bool {
	if target == nil {
		return false
	}
	if features.HasTools && !target.Upstream.SupportsToolCallingForModel(features.ModelName) {
		return false
	}
	return true
}

// requestModel resolves the request model with a single envelope parse. It is
// the entry point for callers that have no envelope yet; the selection hot path
// calls modelFromEnvelope with the envelope extractRequestFeatures already
// parsed, so the body is never parsed twice for one routing decision.
func requestModel(rawPath string, body []byte) string {
	env, err := xir.ParseEnvelope(body)
	return modelFromEnvelope(rawPath, body, env, err)
}

// RequestModelResolution is the effective route model plus the body-key
// ambiguity flag from the same envelope parse. Proxy token authorization calls
// ResolveRequestModel so it authorizes exactly the model route selection uses:
// the path-carried Gemini/Vertex model first, then the exact body `model`, then
// the /v1/models sentinel, then the llm.ModelFromBody fallback.
type RequestModelResolution struct {
	Model              string
	ModelKeysAmbiguous bool
}

// ResolveRequestModel is the single effective-model resolver shared by route
// selection and token policy. It must not be reimplemented with a second JSON
// parser: encoding/json matches `model` case-insensitively while the XIR
// envelope matches only the exact key, and a mismatch between the two would let
// a body such as {"model":"evil","MODEL":"allowed"} pass one layer and reach
// the other.
func ResolveRequestModel(rawPath string, body []byte) RequestModelResolution {
	env, envErr := xir.ParseEnvelope(body)
	return resolveModelFromEnvelope(rawPath, body, env, envErr)
}

// ResolveRequestModelForRequest is ResolveRequestModel with request-scoped
// envelope reuse: token authorization, route-plan events and recorder model
// resolution all read the same parse route selection used. It is a no-op
// wrapper (no cache) for requests that never attached one through
// WithRequestParseCache.
func ResolveRequestModelForRequest(req *http.Request, rawPath string, body []byte) RequestModelResolution {
	env, envErr := requestEnvelope(req, body)
	return resolveModelFromEnvelope(rawPath, body, env, envErr)
}

func resolveModelFromEnvelope(rawPath string, body []byte, env xir.Envelope, envErr error) RequestModelResolution {
	return RequestModelResolution{
		Model:              modelFromEnvelope(rawPath, body, env, envErr),
		ModelKeysAmbiguous: envErr == nil && env.ModelKeysAmbiguous,
	}
}

// modelFromEnvelope resolves the request model from an already-parsed routing
// envelope, preserving the historical precedence exactly: the Gemini/Vertex
// path model is authoritative, then the envelope's body model, then /v1/models
// normalises to list_models, and finally llm.ModelFromBody covers endpoints no
// adapter parses (embeddings and friends). envErr != nil means the body could
// not be parsed, so the envelope contributes nothing.
func modelFromEnvelope(rawPath string, body []byte, env xir.Envelope, envErr error) string {
	// The model in a Gemini/Vertex path is authoritative; a body model is the
	// normal case everywhere else. Reading the body through the span-preserving
	// envelope avoids the full adapter decode the router used to do here.
	if inferred := llm.ModelFromPath(rawPath); inferred != "" {
		return inferred
	}
	if envErr == nil && strings.TrimSpace(env.Model) != "" {
		return strings.TrimSpace(env.Model)
	}
	if llm.NormalizeEndpoint(rawPath) == "/v1/models" {
		return "list_models"
	}
	// No adapter covers this endpoint, so the body is read directly. Without this
	// fallback an /v1/embeddings request is reported as `model ""`, which hides
	// the model the client actually asked for from the routing error and the
	// decision trace.
	return llm.ModelFromBody(body)
}

// extractRequestFeatures parses the routing envelope and derives the routing
// features in one step. The forwarding path goes through requestFeaturesFor so
// every probe and selection in one request chain shares that single parse.
func extractRequestFeatures(rawPath string, body []byte) RequestFeatures {
	env, envErr := xir.ParseEnvelope(body)
	return featuresFromEnvelope(rawPath, body, env, envErr)
}

// featuresFromEnvelope derives the routing features from an already-parsed
// envelope. Path-dependent fields (protocol, Gemini path streaming, path-first
// model precedence) are recomputed from rawPath on every call so one cached
// envelope can serve both /v1/responses and its synthesized
// /v1/chat/completions backend request.
func featuresFromEnvelope(rawPath string, body []byte, env xir.Envelope, envErr error) RequestFeatures {
	features := RequestFeatures{
		RequestBytes:    int64(len(body)),
		EstPromptTokens: maxFloat(float64(len(body))/4.0, 1),
		MaxTokens:       256,
	}
	if protocol, err := protocolconvert.DetectFromPath(rawPath); err == nil {
		features.Protocol = xir.Protocol(protocol)
	}
	// P4 dedup: model resolution and feature extraction below share the envelope
	// the caller already parsed.
	features.ModelName = modelFromEnvelope(rawPath, body, env, envErr)
	if len(body) == 0 {
		return features
	}
	if envErr != nil {
		// A body that cannot be parsed cannot be proven non-streaming.
		// Treat it as streaming so protocol conversion stays disabled for
		// it (fail closed): converting an opaque body would either fail
		// in the adapter or buffer an SSE stream as JSON.
		features.Stream = true
		return features
	}
	features.Stream = env.Stream
	features.HasTools = env.Tools
	features.HasStructuredOutput = env.StructuredOutput
	if env.MaxTokens > 0 {
		features.MaxTokens = env.MaxTokens
	}
	// Google's generateContent family signals streaming in the request line
	// (`:streamGenerateContent`), not in the body, and the proxy answers it by streaming: it is
	// the same signal upstream.BuildURL uses to add `alt=sse` to the upstream URL. Reading only
	// the body counted a streaming Gemini request as non-streaming, which put it in the
	// non-streaming inflight bucket and estimated its decode cost from the empty default.
	if !features.Stream {
		switch llm.NormalizeEndpoint(rawPath) {
		case "/v1beta/models:streamGenerateContent", "/v1/publishers/models:streamGenerateContent":
			features.Stream = true
		}
	}
	return features
}

func readAndRestoreBody(req *http.Request) ([]byte, error) {
	if req == nil || req.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewBuffer(body))
	return body, nil
}

func normalizeModels(models []string) []string {
	out := make([]string, 0, len(models))
	seen := map[string]struct{}{}
	for _, model := range models {
		model = strings.ToLower(strings.TrimSpace(model))
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		out = append(out, model)
	}
	slices.Sort(out)
	return out
}

func normalizeModelAliases(aliases map[string]string) map[string]string {
	if len(aliases) == 0 {
		return nil
	}
	out := map[string]string{}
	for alias, targetModel := range aliases {
		alias = strings.ToLower(strings.TrimSpace(alias))
		targetModel = strings.ToLower(strings.TrimSpace(targetModel))
		if alias == "" || targetModel == "" {
			continue
		}
		out[alias] = targetModel
	}
	// New chains are rejected by the store's one-hop write check. Historical
	// rows are left untouched and keep resolving by a single map lookup, so a
	// stored chain never follows a second hop here.
	if len(out) == 0 {
		return nil
	}
	return out
}

func targetID(cfg config.UpstreamTargetConfig, idx int) string {
	if id := strings.TrimSpace(cfg.ID); id != "" {
		return id
	}
	return fmt.Sprintf("upstream-%d", idx+1)
}

// explicitCredentials keeps every non-empty credential entry, including disabled ones: the caller
// skips a disabled credential in place so the index used for a generated route target ID does not
// shift.
func explicitCredentials(credentials []config.CredentialConfig) []config.CredentialConfig {
	out := make([]config.CredentialConfig, 0, len(credentials))
	for _, credential := range credentials {
		if strings.TrimSpace(credential.ID) == "" && strings.TrimSpace(credential.Name) == "" && strings.TrimSpace(credential.ApiKey) == "" {
			continue
		}
		out = append(out, credential)
	}
	return out
}

func credentialID(credential config.CredentialConfig, idx int) string {
	if id := strings.TrimSpace(credential.ID); id != "" {
		return id
	}
	if name := strings.TrimSpace(credential.Name); name != "" {
		return slugID(name)
	}
	return fmt.Sprintf("credential-%d", idx+1)
}

func routeTargetID(channelID string, credentialID string) string {
	channelID = strings.TrimSpace(channelID)
	credentialID = strings.TrimSpace(credentialID)
	if credentialID == "" {
		credentialID = "default"
	}
	return channelID + ":" + credentialID
}

func credentialHint(credential config.CredentialConfig, resolved upstream.ResolvedUpstream) string {
	if id := strings.TrimSpace(credential.ID); id != "" {
		return id
	}
	if name := strings.TrimSpace(credential.Name); name != "" {
		return name
	}
	return credentialHintFromUpstream(resolved)
}

func credentialHintFromUpstream(resolved upstream.ResolvedUpstream) string {
	return "default"
}

func slugID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func normalizePolicy(policy string) string {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "", PolicyP2C:
		return PolicyP2C
	case PolicyFirstAvailable:
		return PolicyFirstAvailable
	default:
		return PolicyP2C
	}
}

func normalizeDiscoveryMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", ModelDiscoveryListModels:
		return ModelDiscoveryListModels
	case ModelDiscoveryStaticOnly:
		return ModelDiscoveryStaticOnly
	case ModelDiscoveryDisabled:
		return ModelDiscoveryDisabled
	default:
		return ModelDiscoveryListModels
	}
}

// defaultFloat applies the configuration convention that a non-positive number means "unset, use
// the default".
//
// Non-finite values fall back too: Load rejects them in a config file, but a value can still
// arrive from a stored row or a legacy import, and a NaN weight is not a harmless default here -
// it divides the target's expected cost, which turns the cost comparison into a non-total order
// (the affected target wins against every candidate) and makes the router snapshot un-marshallable
// for the Monitor.
func defaultFloat(v float64, fallback float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return fallback
	}
	return v
}

func ewma(old, sample, alpha float64) float64 {
	if sample < 0 {
		return old
	}
	if old <= 0 {
		return sample
	}
	return alpha*sample + (1-alpha)*old
}

func norm(v, scale float64) float64 {
	if scale <= 0 {
		return v
	}
	if v <= 0 {
		return 0
	}
	return v / scale
}

func ratio(a, b float64) float64 {
	if b <= 0 {
		return 1
	}
	return a / b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
