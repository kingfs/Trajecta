package proxy

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/pkg/llm"
)

// Token policy runs after authentication and before routing or recording:
// a rejected request never selects a channel, never reaches an upstream and
// never writes a trace cassette. Existing auth (401) and concurrency-limit
// rejections keep their own behaviour; these token-policy rejections are
// deliberately answered before any attempt log is prepared.
const tokenRetryAfterHeader = "Retry-After"

// tokenModelResolver resolves the model names a request may legitimately be
// routed as. A token allow-list matches either the client-requested model or
// any configured resolution of it: a model alias target, a channel wire model
// (`channel_models.upstream_model` / protocol wire alias), or a Responses
// model-profile `upstream_model` rewrite.
type tokenModelResolver struct {
	router *router.Router
	cfg    *config.Config
}

func normalizeModelKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

// candidates returns the requested model plus every configured mapping of it.
// The order is deterministic so diagnostics and tests are stable.
func (p tokenModelResolver) candidates(requestModel string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, 4)
	add := func(model string) {
		model = strings.TrimSpace(model)
		key := normalizeModelKey(model)
		if key == "" {
			return
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, model)
	}
	add(requestModel)
	key := normalizeModelKey(requestModel)
	if key == "" {
		return out
	}
	if p.router != nil {
		for _, target := range p.router.Targets() {
			if target == nil {
				continue
			}
			alias := strings.TrimSpace(target.ModelAliases[key])
			if alias != "" {
				add(alias)
				aliasKey := normalizeModelKey(alias)
				if wire := strings.TrimSpace(target.ModelWireNames[aliasKey]); wire != "" {
					add(wire)
				}
				// An alias resolves through the canonical model's protocol wire
				// aliases as well as its plain upstream_model mapping, matching
				// Target.ResolveModelAliasForProtocol.
				for _, protocolAliases := range target.ProtocolModelAliases {
					if wire := strings.TrimSpace(protocolAliases[aliasKey]); wire != "" {
						add(wire)
					}
				}
			}
			if wire := strings.TrimSpace(target.ModelWireNames[key]); wire != "" {
				add(wire)
			}
			for _, protocolAliases := range target.ProtocolModelAliases {
				if wire := strings.TrimSpace(protocolAliases[key]); wire != "" {
					add(wire)
				}
			}
		}
	}
	if p.cfg != nil {
		if match := p.cfg.MatchResponsesModelProfile(requestModel); match.Matched {
			add(match.Profile.UpstreamModel)
		}
	}
	return out
}

func (p tokenModelResolver) allowSet(principal auth.Principal) map[string]struct{} {
	allowed := auth.NormalizeAllowedModels(principal.AllowedModels)
	if len(allowed) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(allowed))
	for _, model := range allowed {
		set[normalizeModelKey(model)] = struct{}{}
	}
	return set
}

// allows reports whether any of the supplied model names (the client request
// and, for an internal local-Responses model call, the entry request model) is
// allowed, either by its own name or by a configured resolution.
func (p tokenModelResolver) allows(principal auth.Principal, models ...string) bool {
	allowed := p.allowSet(principal)
	if len(allowed) == 0 {
		return true
	}
	for _, model := range models {
		for _, candidate := range p.candidates(model) {
			if _, ok := allowed[normalizeModelKey(candidate)]; ok {
				return true
			}
		}
	}
	return false
}

func (h *Handler) tokenModelResolver() tokenModelResolver {
	if h == nil {
		return tokenModelResolver{}
	}
	return tokenModelResolver{router: h.router, cfg: h.cfg}
}

// authenticateProxyRequest verifies the bearer token once and retains the full
// principal on the request context so downstream token policy can see TokenID,
// AllowedModels and RPMLimit. The 401 contract stays exactly as before.
func (h *Handler) authenticateProxyRequest(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	principal, ok := auth.VerifyRequest(r, h.authVerifier)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="trajecta-proxy"`)
		// The proxy surface is consumed by LLM SDKs, so the rejection must use
		// the protocol error envelope; a bare text/plain "Unauthorized" is the
		// first failure a misconfigured SDK hits and it cannot be parsed.
		writeProxyError(w, r, http.StatusUnauthorized, "invalid_api_key", "Unauthorized")
		return r, false
	}
	return r.WithContext(auth.WithPrincipal(r.Context(), principal)), true
}

// enforceTokenRPM enforces the token's process-local requests-per-minute limit.
// It counts every authenticated proxy request, including model-list calls. A
// token with RPMLimit 0 (or a non-token principal) is unlimited.
func (h *Handler) enforceTokenRPM(w http.ResponseWriter, r *http.Request) bool {
	if h == nil || h.tokenRPM == nil {
		return false
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.TokenID <= 0 || principal.RPMLimit <= 0 {
		return false
	}
	allowed, retryAfter := h.tokenRPM.Allow(principal.TokenID, principal.RPMLimit)
	if allowed {
		return false
	}
	seconds := int(math.Ceil(retryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set(tokenRetryAfterHeader, strconv.Itoa(seconds))
	writeProxyError(w, r, http.StatusTooManyRequests, "rate_limited",
		fmt.Sprintf("API token request rate limit exceeded (%d requests per minute)", principal.RPMLimit))
	return true
}

// enforceTokenModelPolicy checks the request model against the token's
// allowed_models after the body is available and before route selection or
// recording. A restricted token fails closed: a missing model is 403
// model_not_allowed and duplicate/case-variant model keys are 400
// invalid_request_body; the non-model exceptions are the aggregated /v1/models
// list and the GET Responses input_items read. A token with an empty allow-list
// is unrestricted.
func (h *Handler) enforceTokenModelPolicy(w http.ResponseWriter, r *http.Request, bodyBytes []byte) bool {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		return false
	}
	resolver := h.tokenModelResolver()
	if len(resolver.allowSet(principal)) == 0 {
		return false
	}
	// Two surfaces are not model calls: the aggregated model list (filtered by
	// the same allow-list in serveAggregatedModelList) and the local Responses
	// read-only input_items subresource. Everything else must resolve to one
	// model while a restricted token is in use: a missing model would otherwise
	// fail open on an upstream with a default model.
	if h.tokenPolicyExemptModelPath(r) {
		return false
	}
	resolution := router.ResolveRequestModelForRequest(r, tokenPolicyRequestPath(r), bodyBytes)
	if resolution.ModelKeysAmbiguous {
		writeProxyError(w, r, http.StatusBadRequest, "invalid_request_body",
			"request body defines multiple model keys; send exactly one model")
		return true
	}
	model := strings.TrimSpace(resolution.Model)
	if model == "" {
		writeProxyError(w, r, http.StatusForbidden, "model_not_allowed",
			"request has no resolvable model for this API token's model allow-list")
		return true
	}
	if resolver.allows(principal, model) {
		return false
	}
	writeTokenModelDenied(w, r, model)
	return true
}

func tokenPolicyRequestPath(r *http.Request) string {
	if r != nil && r.URL != nil {
		return r.URL.Path
	}
	return ""
}

// tokenPolicyExemptModelPath reports the non-model proxy surfaces that carry no
// model at all: the aggregated model list (/v1/models, including the Gemini
// list alias) and the local Responses read-only input_items subresource. A
// model-detail path such as /v1/models/{id} or a model action must not match,
// even though NormalizeEndpoint collapses both to /v1/models; Responses creation
// and compact stay subject to the allow-list. The Responses base path comes
// from the handler's configured responses_server.path, never a hard-coded
// prefix, matching localResponsesPath.
func (h *Handler) tokenPolicyExemptModelPath(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	path := r.URL.Path
	if llm.ModelFromPath(path) == "" && llm.NormalizeEndpoint(path) == "/v1/models" {
		return true
	}
	if r.Method != http.MethodGet {
		return false
	}
	base := "/v1/responses"
	if h != nil && strings.TrimSpace(h.responsesPath) != "" {
		base = strings.TrimRight(strings.TrimSpace(h.responsesPath), "/")
	}
	rest, ok := strings.CutPrefix(pathClean(path), base+"/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) == 2 && parts[0] != "" && parts[1] == "input_items"
}

func writeTokenModelDenied(w http.ResponseWriter, r *http.Request, model string) {
	writeProxyError(w, r, http.StatusForbidden, "model_not_allowed",
		fmt.Sprintf("model %q is not allowed for this API token", strings.TrimSpace(model)))
}

type tokenEntryModelContextKey struct{}

// withTokenEntryModel records the model the client asked for at a local
// Responses entry so internal model calls can inherit it alongside the token
// identity carried by the request context.
func withTokenEntryModel(ctx context.Context, model string) context.Context {
	model = strings.TrimSpace(model)
	if model == "" {
		return ctx
	}
	return context.WithValue(ctx, tokenEntryModelContextKey{}, model)
}

func tokenEntryModelFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	model, _ := ctx.Value(tokenEntryModelContextKey{}).(string)
	return strings.TrimSpace(model)
}
