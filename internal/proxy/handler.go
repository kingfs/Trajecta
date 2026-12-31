package proxy

import (
	"bytes"
	"context"

	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/chaos"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/gateway"
	"github.com/kingfs/Trajecta/internal/limit"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/redaction"
	responsesaudit "github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/responses/httpapi"
	"github.com/kingfs/Trajecta/internal/responses/protocol"
	responsesruntime "github.com/kingfs/Trajecta/internal/responses/runtime"
	mcptools "github.com/kingfs/Trajecta/internal/responses/tools/mcp"
	"github.com/kingfs/Trajecta/internal/responses/tools/websearch"
	"github.com/kingfs/Trajecta/internal/routeplan"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/secretmask"
	"github.com/kingfs/Trajecta/pkg/session"
	pkgupstream "github.com/kingfs/Trajecta/pkg/upstream"
)

type aggregatedModelListResponse struct {
	Object string                     `json:"object,omitempty"`
	Data   []aggregatedModelListEntry `json:"data"`
}

// ollamaShowRequest mirrors the request body POST /api/show accepts. Ollama's current API
// documentation sends `{"model": "..."}` (its own ShowRequest moved from `name` to `model`), while
// older clients still send `name`, so both are read and `model` wins when both are present.
type ollamaShowRequest struct {
	Model string `json:"model"`
	Name  string `json:"name"`
}

// modelName returns the model the caller asked about, preferring the documented `model` field.
func (req ollamaShowRequest) modelName() string {
	if model := strings.TrimSpace(req.Model); model != "" {
		return model
	}
	return strings.TrimSpace(req.Name)
}

type aggregatedModelListEntry struct {
	ID string `json:"id"`
	// Created is required by the OpenAI model schema; every entry reports the same fixed value
	// because the catalog is a projection of the routing configuration (see
	// aggregatedModelCreatedAt).
	Created          int64                        `json:"created"`
	CanonicalSlug    string                       `json:"canonical_slug,omitempty"`
	Name             string                       `json:"name,omitempty"`
	Object           string                       `json:"object,omitempty"`
	OwnedBy          string                       `json:"owned_by,omitempty"`
	Provider         string                       `json:"provider,omitempty"`
	Description      string                       `json:"description,omitempty"`
	Summary          string                       `json:"summary,omitempty"`
	Family           string                       `json:"family,omitempty"`
	Series           string                       `json:"series,omitempty"`
	Tags             []string                     `json:"tags,omitempty"`
	ContextLength    int                          `json:"context_length,omitempty"`
	ContextWindow    int                          `json:"context_window,omitempty"`
	MaxModelLen      int                          `json:"max_model_len,omitempty"`
	MaxOutput        int                          `json:"max_output,omitempty"`
	MaxOutputTokens  int                          `json:"max_output_tokens,omitempty"`
	InputModalities  []string                     `json:"input_modalities,omitempty"`
	OutputModalities []string                     `json:"output_modalities,omitempty"`
	Architecture     *aggregatedModelArchitecture `json:"architecture,omitempty"`
	TopProvider      *aggregatedModelTopProvider  `json:"top_provider,omitempty"`
}

type aggregatedModelArchitecture struct {
	Modality         string   `json:"modality,omitempty"`
	InputModalities  []string `json:"input_modalities,omitempty"`
	OutputModalities []string `json:"output_modalities,omitempty"`
}

type aggregatedModelTopProvider struct {
	ContextLength       *int `json:"context_length,omitempty"`
	MaxCompletionTokens *int `json:"max_completion_tokens,omitempty"`
}

const (
	upstreamRetryBudget              = 30 * time.Second
	upstreamRetryWaitCapacity        = 16
	localResponsesUnavailableMessage = "Local Responses server unavailable"
)

type retrySleeper func(context.Context, time.Duration) bool

var sleepForRetry retrySleeper = defaultSleepForRetry

var upstreamRetryWaitSlots = make(chan struct{}, upstreamRetryWaitCapacity)

type limitDecision struct {
	Scope    string
	Key      string
	Identity router.CredentialDecisionInfo
}

type responsesRouteDecision struct {
	strategy        routeplan.ResponsesStrategy
	useLocal        bool
	nativeAvailable bool
	nativePresent   bool
	localAvailable  bool
	rejectReason    string
	// quotaError is set when the decision rejected because every candidate on
	// the relevant surface is already in a provider quota cooldown. The caller
	// answers the canonical 429 + Retry-After instead of waiting out a health
	// window or reporting a configuration failure.
	quotaError *router.SelectionError
	// retryAfter is non-zero when the rejection is transient because every
	// capable upstream is inside an open circuit window.
	retryAfter      time.Duration
	blockedByHealth bool
}

// failureReason maps the decision onto the router's selection failure vocabulary
// so traces, monitor filters and clients see `all_targets_open` instead of a
// generic "no supporting target".
func (d responsesRouteDecision) failureReason() string {
	if d.blockedByHealth {
		return router.SelectionFailureAllTargetsOpen
	}
	return router.SelectionFailureNoSupportingTarget
}

type proxyRoutingSettings struct {
	ResponsesStrategy string `json:"responses_strategy"`
}

const proxyRoutingSettingsKey = "routing.settings"

// maxRequestBodyBytes is the finite guard against an unbounded request body that the
// proxy buffers on the forwarding path. It reports the configured limit, or zero when
// the handler has no configuration, in which case the caller applies no bound.
//
// The local Responses runtime bounds its own reads through
// responses/httpapi.WithMaxBodyBytes, but the body the proxy buffers before routing is
// read here, and that read had no bound at all: a client could make the proxy allocate
// as much memory as it cared to send.
func (h *Handler) maxRequestBodyBytes() int64 {
	if h == nil || h.cfg == nil {
		return 0
	}
	return h.cfg.ResponsesMaxRequestBodyBytes()
}

// writeRequestBodyError reports a request-body read failure with the status that
// describes it: a body over the configured limit is 413, anything else is 400.
//
// The response carries the same protocol-shaped envelope as every other error the proxy
// produces. `http.Error` was used here, so the one failure a client reaches by sending
// too much - a base64 image input over `server.responses_max_request_body_bytes`, which is
// the documented reason that limit exists - arrived as `text/plain` and each SDK raised a
// parse error instead of the documented `request_too_large` / `INVALID_ARGUMENT` /
// `invalid_request_error` body that names the cause.
func writeRequestBodyError(w http.ResponseWriter, r *http.Request, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeProxyError(w, r, http.StatusRequestEntityTooLarge, "request_body_too_large", "request body exceeds the configured limit")
		return
	}
	writeProxyError(w, r, http.StatusBadRequest, "invalid_request_body", "Failed to read request body")
}

func readAndNormalizeRequestBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}

	bodyBytes, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}

	bodyBytes = gateway.InjectStreamOptions(req, bodyBytes)
	req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	req.ContentLength = int64(len(bodyBytes))
	if len(bodyBytes) > 0 {
		req.Header.Set("Content-Length", fmt.Sprint(len(bodyBytes)))
	}
	return bodyBytes, nil
}

// InstrumentedResponseWriter 保持不变
type InstrumentedResponseWriter struct {
	w            http.ResponseWriter
	statusCode   int
	bytesWritten int64
	startTime    time.Time
	ttft         int64
	firstByte    bool
}

func NewInstrumentedResponseWriter(w http.ResponseWriter) *InstrumentedResponseWriter {
	return &InstrumentedResponseWriter{
		w:          w,
		statusCode: 200,
		startTime:  time.Now(),
		firstByte:  true,
		ttft:       -1,
	}
}
func (rw *InstrumentedResponseWriter) Header() http.Header { return rw.w.Header() }
func (rw *InstrumentedResponseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.w.WriteHeader(code)
}
func (rw *InstrumentedResponseWriter) Write(b []byte) (int, error) {
	if rw.firstByte {
		rw.ttft = time.Since(rw.startTime).Milliseconds()
		rw.firstByte = false
	}
	n, err := rw.w.Write(b)
	rw.bytesWritten += int64(n)
	return n, err
}
func (rw *InstrumentedResponseWriter) Flush() {
	if f, ok := rw.w.(http.Flusher); ok {
		f.Flush()
	}
}

// flushAfterWrite flushes the response after every write it forwards.
//
// The forwarding path writes the upstream body itself instead of handing the response to
// httputil.ReverseProxy, so the flush contract that a streamed response depends on is
// this code's to keep: the server buffers a write that is smaller than its output buffer
// rather than sending it, which for a stream means the client receives nothing - not even
// the response headers - until the handler returns or the buffer fills. A streamed chat
// completion is exactly the case where that is fatal: `stream: true` would deliver the
// whole answer at once, after the last token, with a time to first byte equal to the
// total duration.
type flushAfterWrite struct {
	w *InstrumentedResponseWriter
}

func (f flushAfterWrite) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if n > 0 {
		f.w.Flush()
	}
	return n, err
}
func (rw *InstrumentedResponseWriter) GetMetrics() (int, int64, int64) {
	return rw.statusCode, rw.bytesWritten, rw.ttft
}

type Handler struct {
	transport    *http.Transport
	recorder     *recorder.Recorder
	chaosManager *chaos.Manager
	cfg          *config.Config
	router       *router.Router
	authVerifier auth.TokenVerifier
	limiter      *limit.Limiter
	tokenRPM     *limit.RPMWindow
	store        *store.Store

	responsesPath    string
	responsesBuilder func() (http.Handler, error)
	responsesMu      sync.Mutex
	responsesHandler http.Handler

	// secretVault renders and reverses the stand-ins for credentials in request
	// and response bodies. It is nil when secret_masking is off, which is the
	// only check each call site makes.
	secretVault *secretmask.Vault
	// maskRef holds the request-side masker. It defaults to the vault and is
	// upgraded to the detection-plugin coordinator by SetDetectorRuntime. The
	// lazily built local Responses adapter captures the same holder, so a runtime
	// wired after construction is still seen by both forwarding paths.
	maskRef *maskerHolder
	// detectorRuntime supplies the enabled detection plugins to the masker.
	detectorRuntime *detector.Runtime
}

// maskerHolder lets the request-side masker be replaced after construction while
// every capture site (the pass-through path and the local Responses adapter)
// reads the current value through the shared pointer.
type maskerHolder struct {
	m gateway.Masker
}

// SetDetectorRuntime wires the detection-plugin runtime into the request-side
// masking path. With a runtime and a vault, masking runs the enabled detector
// plugins and renders through the Vault; without one, the vault's builtin
// detector is used unchanged. It is called once at startup after the handler is
// built and the runtime is loaded.
func (h *Handler) SetDetectorRuntime(rt *detector.Runtime) {
	if h == nil {
		return
	}
	h.detectorRuntime = rt
	if h.secretVault != nil && rt != nil && h.maskRef != nil {
		maxScopeBytes := 0
		if h.cfg != nil {
			maxScopeBytes = h.cfg.SecretMasking.IRMaxBodyBytes
		}
		h.maskRef.m = detector.NewMasker(h.secretVault, rt, maxScopeBytes)
	}
}

// hotPathProtocol returns the wire protocol to hand the masker only when the
// operator opted into XIR field scoping (secret_masking.hot_path_scope: ir).
// Otherwise it returns empty, keeping the zero-parse byte fast path: the
// gateway then calls Mask rather than MaskWithProtocol.
func (h *Handler) hotPathProtocol(protocol string) string {
	if h != nil && h.cfg != nil && strings.EqualFold(strings.TrimSpace(h.cfg.SecretMasking.HotPathScope), "ir") {
		return protocol
	}
	return ""
}

// hopByHopHeaders are connection-scoped headers that must not be forwarded to
// an upstream. The forwarding path writes the upstream exchange itself instead
// of delegating to httputil.ReverseProxy, so this list is the proxy's copy of
// the RFC 7230 section 6.1 rule; the Connection header can name further
// connection-scoped fields and those are dropped too.
var hopByHopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

// copyEndToEndHeaders copies the client's end-to-end headers to the outbound
// request. Hop-by-hop headers are dropped, including every header named by the
// client's Connection field: a proxy that forwards them can confuse the next
// hop and leak proxy credentials (Proxy-Authorization) to the upstream.
func copyEndToEndHeaders(dst, src http.Header) {
	drop := make(map[string]struct{}, len(hopByHopHeaders))
	for _, name := range hopByHopHeaders {
		drop[name] = struct{}{}
	}
	for _, value := range src.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if token = strings.TrimSpace(token); token != "" {
				drop[http.CanonicalHeaderKey(token)] = struct{}{}
			}
		}
	}
	for key, values := range src {
		if _, skip := drop[http.CanonicalHeaderKey(key)]; skip {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

// appendForwardedFor appends the client IP to X-Forwarded-For, folding
// multiple inbound fields into one comma+space separated list. When the remote
// address cannot be split into host and port the inbound header is left
// untouched, which is what the historical Director path did.
func appendForwardedFor(header http.Header, remoteAddr string) {
	clientIP, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return
	}
	if prior := header.Values("X-Forwarded-For"); len(prior) > 0 {
		clientIP = strings.Join(prior, ", ") + ", " + clientIP
	}
	header.Set("X-Forwarded-For", clientIP)
}

// applyForwardingHeaders is the request-side header policy of the forwarding
// path: end-to-end client headers pass through (Forwarded, X-Forwarded-Host and
// X-Forwarded-Proto included), connection-scoped fields are stripped, and the
// client IP is appended to X-Forwarded-For.
func applyForwardingHeaders(outreq, original *http.Request) {
	copyEndToEndHeaders(outreq.Header, original.Header)
	appendForwardedFor(outreq.Header, original.RemoteAddr)
}

func newHandler(cfg *config.Config, st *store.Store, functionExecutorManager *functionexec.Manager, provided ...*router.Router) (*Handler, error) {
	var rtr *router.Router
	if len(provided) > 0 {
		rtr = provided[0]
	}
	var err error
	if rtr == nil {
		rtr, err = router.New(cfg)
		if err != nil {
			return nil, fmt.Errorf("build router: %w", err)
		}
		if err := rtr.Initialize(); err != nil {
			return nil, fmt.Errorf("initialize router: %w", err)
		}
	}
	// One startup read of routing.settings feeds the process-local strategy
	// snapshot every request reads; a failed or missing read stays on auto.
	if err := rtr.SetResponsesStrategy(loadStoredResponsesStrategy(context.Background(), st)); err != nil {
		return nil, fmt.Errorf("apply routing settings: %w", err)
	}

	// Build the vault before the recorder: opening the mapping store can fail
	// (locked file, unwritable path), and the recorder starts background
	// workers that would otherwise have to be torn down on that error path.
	secretVault, err := newSecretVault(cfg, st)
	if err != nil {
		return nil, fmt.Errorf("initialize secret masking: %w", err)
	}
	// The request-side masker defaults to the vault itself; SetDetectorRuntime
	// upgrades it to the plugin coordinator once the runtime is loaded.
	var defaultMasker gateway.Masker
	if secretVault != nil {
		defaultMasker = secretVault
	}
	maskRef := &maskerHolder{m: defaultMasker}
	// TraceOutputDir() resolves trace.output_dir with a debug.output_dir fallback, which is
	// what the store, the default SQLite path and the startup log already use. Reading
	// Debug.OutputDir directly here meant a configuration that set only trace.output_dir
	// recorded into the process working directory: the cassettes and their index rows landed
	// somewhere other than the configured directory, and a read-only working directory failed
	// every request, because a recording error returns 500.
	rec := recorder.New(cfg.TraceOutputDir(), cfg.Debug.MaskKey, st)
	cm := chaos.New(cfg)
	localLimiter := limit.New(limit.Config{
		MaxConcurrent: cfg.Limits.MaxConcurrent,
		MaxQueued:     cfg.Limits.MaxQueued,
	})
	if !cfg.Limits.LocalConcurrencyEnabled() {
		localLimiter = nil
	}

	transport := &http.Transport{
		// The proxy decision is read per request from the policy the
		// Monitor's System page publishes, so enabling or editing the
		// proxy needs no restart.
		Proxy: netproxy.ProxyFunc,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: cfg.UpstreamResponseHeaderTimeout(),
	}

	responsesPath := cfg.ResponsesServerPath()
	// The local Responses runtime is built lazily on the first request that
	// actually needs it. Building it eagerly would turn optional provider
	// configuration (web search, function executors, model profiles) into a
	// startup requirement even for deployments that never serve /v1/responses.
	buildLocalResponses := func() (http.Handler, error) {
		responseStore := responsesruntime.Store(responsesruntime.NewMemoryStore())
		var requestAuditor responsesaudit.RequestAuditor
		var upstreamExchangeRecorder responsesaudit.UpstreamExchangeRecorder
		var executionEventRecorder responsesaudit.ExecutionEventRecorder
		var toolCallAuditRecorder responsesaudit.ToolCallAuditRecorder
		if st != nil {
			if entClient := st.EntClient(); entClient != nil {
				responseStore = responsesruntime.NewEntStore(entClient)
				entAuditor := responsesaudit.NewEntAuditor(entClient)
				requestAuditor = entAuditor
				upstreamExchangeRecorder = entAuditor
				// Execution events and tool call audits are request-buffered and
				// committed in batches; the same wrapper is shared by the HTTP
				// handler, the runtime and the internal chat adapter so every
				// producer lands in the request's batch.
				batchRecorder := responsesaudit.NewBatchRecorder(entAuditor)
				executionEventRecorder = batchRecorder
				toolCallAuditRecorder = batchRecorder
			}
		}
		modelProfiles, err := responsesRuntimeModelProfiles(cfg, st)
		if err != nil {
			return nil, err
		}
		runtimeConfig := responsesruntime.Config{
			DefaultModel:                cfg.ResponsesDefaultModel(),
			ForceStore:                  cfg.ResponsesForceStore(),
			WebSearchEnabled:            cfg.WebSearchEnabled(),
			WebSearchMaxResults:         cfg.WebSearchConfig().MaxResults,
			AutoCompact:                 cfg.ResponsesAutoCompactEnabled(),
			CompactHistoryItemThreshold: cfg.ResponsesCompactHistoryItemThreshold(),
			ModelProfiles:               modelProfiles,
		}
		runtimeOptions := []responsesruntime.Option{}
		if executionEventRecorder != nil {
			runtimeOptions = append(runtimeOptions, responsesruntime.WithExecutionEventRecorder(executionEventRecorder))
		}
		if toolCallAuditRecorder != nil {
			runtimeOptions = append(runtimeOptions, responsesruntime.WithToolCallAuditRecorder(toolCallAuditRecorder))
		}
		tokenizeEstimatorOption, err := responsesTokenizeEstimatorOption(cfg, rtr, nil)
		if err != nil {
			return nil, err
		}
		if tokenizeEstimatorOption != nil {
			runtimeOptions = append(runtimeOptions, tokenizeEstimatorOption)
		}
		if cfg.WebSearchEnabled() {
			webSearchConfig := cfg.WebSearchConfig()
			if webSearchConfig.Provider == websearch.ProviderDisabled {
				return nil, errors.New("build web_search provider: provider is disabled")
			}
			provider, err := websearch.NewProvider(websearch.Options{
				Provider:   webSearchConfig.Provider,
				BaseURL:    webSearchConfig.BaseURL,
				TimeoutMS:  webSearchConfig.TimeoutMS,
				UserAgent:  webSearchConfig.UserAgent,
				MaxResults: webSearchConfig.MaxResults,
			})
			if err != nil {
				return nil, fmt.Errorf("build web_search provider: %w", err)
			}
			runtimeOptions = append(runtimeOptions, responsesruntime.WithWebSearchProvider(provider))
		}
		if cfg.MCPToolsEnabled() {
			mcpOptions := mcpHostedExecutorOptions(cfg.MCPToolsConfig())
			if mcpOptions.Enabled {
				runtimeOptions = append(runtimeOptions, responsesruntime.WithMCPHostedExecutor(mcptools.NewExecutor(mcpOptions)))
			}
		}
		if functionExecutorManager == nil {
			functionExecutorManager, err = functionexec.NewManager(cfg.ResponsesFunctionExecutorsConfig())
			if err != nil {
				return nil, err
			}
		}
		runtimeOptions = append(runtimeOptions, responsesruntime.WithFunctionToolExecutorRegistry(functionExecutorManager.Registry()))
		rt := responsesruntime.New(runtimeConfig, &responsesChatCompletionsAdapter{
			router:          rtr,
			recorder:        rec,
			routingPolicy:   routerPolicy(rtr),
			auditor:         upstreamExchangeRecorder,
			events:          executionEventRecorder,
			secretVault:     secretVault,
			maskRef:         maskRef,
			irScope:         strings.EqualFold(strings.TrimSpace(cfg.SecretMasking.HotPathScope), "ir"),
			minimalCassette: cfg.Trace.MinimalCassette,
			tokenResolver:   &tokenModelResolver{router: rtr, cfg: cfg},
		}, responseStore, runtimeOptions...)
		return httpapi.NewHandler(
			rt,
			httpapi.WithMaxBodyBytes(cfg.ResponsesMaxRequestBodyBytes()),
			httpapi.WithRequestAuditor(requestAuditor),
			httpapi.WithExecutionEventRecorder(executionEventRecorder),
			httpapi.WithCodexCompat(responsesCodexCompatHTTPOptions(cfg)),
		), nil
	}

	return &Handler{
		transport:        transport,
		recorder:         rec,
		chaosManager:     cm,
		cfg:              cfg,
		router:           rtr,
		store:            st,
		limiter:          localLimiter,
		tokenRPM:         limit.NewRPMWindow(limit.DefaultRPMWindow),
		responsesPath:    responsesPath,
		responsesBuilder: buildLocalResponses,
		secretVault:      secretVault,
		maskRef:          maskRef,
	}, nil
}

// localResponsesHandler returns the lazily built local Responses runtime. The
// runtime is constructed at most once; construction failures are surfaced to
// the request that triggered the build instead of blocking startup. Failures
// are not cached, so a transient cause (for example a database read during
// model profile adoption) can recover on a later request.
func (h *Handler) localResponsesHandler() (http.Handler, error) {
	if h == nil || h.responsesBuilder == nil {
		return nil, errors.New("local Responses server is not configured")
	}
	h.responsesMu.Lock()
	defer h.responsesMu.Unlock()
	if h.responsesHandler != nil {
		return h.responsesHandler, nil
	}
	handler, err := h.responsesBuilder()
	if err != nil {
		return nil, err
	}
	h.responsesHandler = handler
	return handler, nil
}

func responsesCodexCompatHTTPOptions(cfg *config.Config) httpapi.CodexCompatOptions {
	if cfg == nil {
		return httpapi.CodexCompatOptions{}
	}
	compat := cfg.ResponsesCodexCompatConfig()
	injectWhenToolsAbsent := compat.InjectWhenToolsAbsent != nil && *compat.InjectWhenToolsAbsent
	preserveClientTools := compat.PreserveClientTools != nil && *compat.PreserveClientTools
	return httpapi.CodexCompatOptions{
		Enabled:               compat.Enabled,
		InjectWhenToolsAbsent: injectWhenToolsAbsent,
		PreserveClientTools:   preserveClientTools,
		AvailableHostedTools:  responsesCodexCompatAvailableHostedTools(cfg, compat),
		DefaultToolChoice:     compat.DefaultToolChoice,
	}
}

func responsesCodexCompatAvailableHostedTools(cfg *config.Config, compat config.ResponsesCodexCompatConfig) []protocol.Tool {
	if cfg == nil || !compat.Enabled {
		return nil
	}
	tools := make([]protocol.Tool, 0, len(compat.AutoInjectHostedTools))
	seen := map[string]struct{}{}
	for _, toolType := range compat.AutoInjectHostedTools {
		normalized := strings.ToLower(strings.TrimSpace(toolType))
		if normalized == "web_search_preview" {
			normalized = "web_search"
		}
		if normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		switch normalized {
		case "web_search":
			if cfg.WebSearchEnabled() {
				tools = append(tools, protocol.Tool{
					Type:          "web_search",
					MaxNumResults: cfg.WebSearchConfig().MaxResults,
				})
			}
		}
	}
	return tools
}

func responsesRuntimeModelProfiles(cfg *config.Config, st *store.Store) ([]responsesruntime.ModelProfile, error) {
	if cfg == nil {
		return nil, nil
	}
	profiles := cfg.ResponsesModelProfiles()
	out := make([]responsesruntime.ModelProfile, 0, len(profiles))
	for _, profile := range profiles {
		out = append(out, responsesruntime.ModelProfile{
			Name:          profile.Name,
			Pattern:       profile.Pattern,
			UpstreamModel: profile.UpstreamModel,
			Budget: responsesruntime.ContextBudget{
				ContextWindowTokens:         profile.ContextWindowTokens,
				MaxOutputTokens:             profile.MaxOutputTokens,
				CompactHistoryItemThreshold: profile.CompactHistoryItemThreshold,
			},
		})
	}
	if !cfg.ResponsesAdoptChannelModelProfilesEnabled() || st == nil {
		return out, nil
	}
	adopted, err := st.ListAdoptedChannelModelProfiles()
	if err != nil {
		return nil, fmt.Errorf("load adopted channel model profiles: %w", err)
	}
	byModel := map[string]responsesruntime.ModelProfile{}
	conflicted := map[string]struct{}{}
	for _, record := range adopted {
		model := strings.TrimSpace(record.Model)
		if model == "" || cfg.MatchResponsesModelProfile(model).Matched {
			continue
		}
		// Profile matching is case-insensitive, so the duplicate check has to be too: two channel
		// models that differ only in case would otherwise both become profiles, and the first one
		// would win silently instead of being reported as the conflict it is.
		key := strings.ToLower(model)
		profile := channelModelRuntimeProfile(record)
		if existing, ok := byModel[key]; ok {
			if !sameRuntimeModelProfile(existing, profile) {
				delete(byModel, key)
				conflicted[key] = struct{}{}
			}
			continue
		}
		if _, conflict := conflicted[key]; conflict {
			continue
		}
		byModel[key] = profile
	}
	for _, record := range adopted {
		key := strings.ToLower(strings.TrimSpace(record.Model))
		profile, ok := byModel[key]
		if !ok {
			continue
		}
		out = append(out, profile)
		delete(byModel, key)
	}
	return out, nil
}

func channelModelRuntimeProfile(record store.ChannelModelRecord) responsesruntime.ModelProfile {
	profile := responsesruntime.ModelProfile{
		Name:          strings.TrimSpace(record.Model),
		UpstreamModel: strings.TrimSpace(record.UpstreamModel),
	}
	if record.ContextWindow != nil {
		profile.Budget.ContextWindowTokens = *record.ContextWindow
	}
	if record.MaxOutputTokens != nil {
		profile.Budget.MaxOutputTokens = *record.MaxOutputTokens
	}
	if record.CompactHistoryItemThreshold != nil {
		profile.Budget.CompactHistoryItemThreshold = *record.CompactHistoryItemThreshold
	}
	return profile
}

func sameRuntimeModelProfile(left responsesruntime.ModelProfile, right responsesruntime.ModelProfile) bool {
	return left.Name == right.Name &&
		left.Pattern == right.Pattern &&
		left.UpstreamModel == right.UpstreamModel &&
		left.Budget.ContextWindowTokens == right.Budget.ContextWindowTokens &&
		left.Budget.MaxOutputTokens == right.Budget.MaxOutputTokens &&
		left.Budget.CompactHistoryItemThreshold == right.Budget.CompactHistoryItemThreshold
}

func mcpHostedExecutorOptions(cfg config.MCPToolConfig) mcptools.Options {
	timeout := time.Duration(cfg.DefaultTimeoutMS) * time.Millisecond
	servers := make([]mcptools.ServerDescriptor, 0, len(cfg.Servers))
	enabledServers := 0
	for _, server := range cfg.Servers {
		enabled := server.EnabledOrDefault()
		if enabled {
			enabledServers++
		}
		servers = append(servers, mcptools.ServerDescriptor{
			ID:             server.ID,
			Label:          server.Label,
			Enabled:        enabled,
			URL:            server.URL,
			BearerTokenEnv: server.BearerTokenEnv,
			Timeout:        timeout,
			MaxResultBytes: cfg.MaxResultBytes,
			AllowedTools:   append([]string(nil), server.EnabledTools...),
			DeniedTools:    append([]string(nil), server.DisabledTools...),
		})
	}
	return mcptools.Options{
		Enabled: cfg.Enabled && enabledServers > 0,
		Servers: servers,
	}
}

func NewHandlerWithAuth(cfg *config.Config, st *store.Store, rtr *router.Router, verifier auth.TokenVerifier, managers ...*functionexec.Manager) (*Handler, error) {
	var manager *functionexec.Manager
	if len(managers) > 0 {
		manager = managers[0]
	}
	h, err := newHandler(cfg, st, manager, rtr)
	if err != nil {
		return nil, err
	}
	h.authVerifier = verifier
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.serve(w, r, false)
}

// ServeTrusted runs one request through the proxy on behalf of an in-process
// caller that has already authenticated the principal (the Monitor playground).
// It skips bearer-token verification but otherwise follows the exact same
// routing, forwarding and recording path as ServeHTTP, so a playground request
// lands as a normal trace in the vault.
func (h *Handler) ServeTrusted(w http.ResponseWriter, r *http.Request, principal auth.Principal) {
	if h == nil || r == nil {
		writeProxyError(w, r, http.StatusServiceUnavailable, "proxy_not_configured", "proxy handler is not configured")
		return
	}
	if strings.TrimSpace(principal.Username) == "" && principal.TokenID <= 0 {
		writeProxyError(w, r, http.StatusUnauthorized, "invalid_api_key", "Unauthorized")
		return
	}
	r = r.WithContext(auth.WithPrincipal(r.Context(), principal))
	h.serve(w, r, true)
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, trusted bool) {
	start := time.Now()
	normalizeClientEntrypoint(r)

	// /healthz is the only path answered before authentication: a container
	// runtime or load balancer cannot hold an operator token, and previously
	// every proxy-port probe was rejected with 401. It reports one fixed object
	// and reads neither the body nor the store.
	if pathClean(r.URL.Path) == "/healthz" {
		writeProxyHealth(w, r)
		return
	}

	// Bound the request body before anything reads it, so every path that reads it -
	// the buffer the routing decision needs, the pass-through transport and the
	// locally answered endpoints - is finite. A declared size over the limit is
	// rejected without reading the body at all.
	if limit := h.maxRequestBodyBytes(); limit > 0 {
		if r.ContentLength > limit {
			writeRequestBodyError(w, r, &http.MaxBytesError{Limit: limit})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}

	// Authenticate once and keep the full principal on the request context: the
	// token policy (RPMLimit, AllowedModels) is derived from it.
	var authenticated bool
	if trusted {
		_, authenticated = auth.PrincipalFromContext(r.Context())
	} else {
		r, authenticated = h.authenticateProxyRequest(w, r)
	}
	if !authenticated {
		return
	}
	if h.enforceTokenRPM(w, r) {
		return
	}

	if h.serveEntrypointShortcuts(w, r, start) {
		return
	}

	// [Step 1] 读取请求体并自动注入 stream_options，后续 router/recorder 复用同一份 bytes。
	bodyBytes, err := readAndNormalizeRequestBody(r)
	if err != nil {
		slog.Error("Failed to read request body", "error", err)
		writeRequestBodyError(w, r, err)
		return
	}
	// The body is final from here on: stream_options injection and every body
	// rewrite return a new slice rather than mutating this one. Attach one
	// request-scoped envelope cache so token policy, the /v1/responses probes,
	// route selection, route-plan resolution and recorder model extraction share
	// a single wire-tree parse; a rewritten body (alias rewrite, conversion)
	// starts a new version and re-parses on demand.
	r = router.WithRequestParseCache(r)
	// Token policy runs after authentication (and the per-token RPM check) and
	// before target selection or recording, so a denied model never reaches an
	// upstream and never creates a cassette.
	if h.enforceTokenModelPolicy(w, r, bodyBytes) {
		return
	}
	if h.rejectWhenNoUpstreamTargets(w, r, start) {
		return
	}
	if h.responsesBuilder != nil && h.localResponsesPath(r.URL.Path) {
		var finished bool
		if r, finished = h.serveLocalResponsesWhenChosen(w, r, bodyBytes, start); finished {
			return
		}
	}
	if release, rejected := h.acquirePreSelectionLimit(w, r, bodyBytes, start); rejected {
		return
	} else if release != nil {
		defer release()
	}

	irw := NewInstrumentedResponseWriter(w)

	var (
		lastErr       error
		logInfo       *recorder.LogInfo
		selection     *router.Selection
		round         candidateRound
		retryAttempt  int
		retryDeadline = start.Add(upstreamRetryBudget)
		retryEvents   []recorder.RecordEvent
		waitSlotHeld  bool
		// A chaos rule is evaluated once per client request, not once per
		// attempt: retrying must not multiply a configured delay or make an
		// independent injection decision on the next candidate.
		chaosEvaluated bool
		chaosRes       chaos.Result
	)
	defer func() {
		if waitSlotHeld {
			releaseRetryWaitSlot()
		}
	}()

	// One lease per client request, not one per attempt. The lease is released
	// at the top of the next iteration; a handler that retried three times used
	// to hold three concurrency slots (possibly in different buckets) until it
	// returned, throttling itself and every other request behind it.
	var releaseAttemptLease = func() {}
	defer func() { releaseAttemptLease() }()

	// Keep the client's original path for path-carried model rewrites: a retry
	// may select another target with a different wire model, and the previous
	// attempt already rewrote r.URL.Path.
	clientPath := r.URL.Path
	// 重试循环：优先快速尝试候选上游目标；所有候选短时不可用时，在
	// 30s 预算内做指数退避后重新选择，避免把短暂上游抖动直接暴露成 502。
	for {
		releaseAttemptLease()
		releaseAttemptLease = func() {}
		var selErr error
		if len(round.tried) == 0 {
			selection, selErr = h.router.SelectWithBody(r, bodyBytes)
			if selErr == nil {
				round.startWithCount(selection.CandidateCount)
			}
		} else {
			selection, selErr = h.router.SelectWithExclusion(r, bodyBytes, round.tried)
		}
		if selErr != nil {
			if router.SelectionFailureReason(selErr) == router.SelectionFailureAllTargetsOpen && time.Now().Before(retryDeadline) {
				if !waitSlotHeld {
					if !tryAcquireRetryWaitSlot() {
						retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_queue_saturated", retryAttempt, 0, "", 0, "all_targets_open", false)
						slog.Warn("Upstream retry wait queue saturated")
						h.recordSelectionFailureWithBody(r, start, http.StatusServiceUnavailable, selErr, bodyBytes, retryEvents)
						writeProxyError(w, r, http.StatusServiceUnavailable, "retry_queue_saturated", "Proxy overloaded: upstream retry wait queue saturated")
						return
					}
					waitSlotHeld = true
				}
				delay := retryDelay(retryAttempt, nil, retryDeadline)
				retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_wait", retryAttempt, delay, "", 0, "all_targets_open", true)
				if !sleepBeforeRetry(r.Context(), delay) {
					if r.Context().Err() != nil {
						return
					}
				} else {
					retryAttempt++
					round.reset()
					_, _ = h.router.RefreshDiscoveryNow()
					retryEvents = h.appendRetryEvent(retryEvents, "routing.refresh", retryAttempt, 0, "", 0, "all_targets_open", true)
					continue
				}
			}
			slog.Error("Failed to select upstream target", "error", selErr)
			// 如果是第一次就失败，保持原有的 selection-failure 记录行为。
			if len(round.tried) == 0 {
				if h.shouldSynthesizeAnthropicCountTokens(r, selErr, 0) {
					h.writeSyntheticAnthropicCountTokens(irw, r, start, bodyBytes, nil, selErr, retryEvents)
					return
				}
				status := selectionFailureStatus(selErr)
				h.recordSelectionFailureWithBody(r, start, status, selErr, bodyBytes, retryEvents)
				applySelectionRetryAfter(w, selErr)
				writeProxyError(w, r, status, router.SelectionFailureReason(selErr), selErr.Error())
				return
			}
			lastErr = selErr
			break
		}
		if h.limiter != nil {
			if decision, ok := h.postSelectionLimitDecision(selection); ok {
				lease, rejectReason := h.limiter.Acquire(r.Context(), decision.Key)
				if rejectReason != limit.RejectNone {
					h.router.Release(selection)
					statusCode, eventType := limitRejectionHTTP(rejectReason)
					h.recordLimitRejectionWithBody(r, start, statusCode, eventType, rejectReason, decision, bodyBytes)
					writeProxyError(w, r, statusCode, "rate_limited", http.StatusText(statusCode))
					return
				}
				if lease != nil {
					held := lease
					releaseAttemptLease = func() { held.Release() }
				}
			}
		}
		round.record(selection.Target.ID)
		// Gemini and Vertex carry the model in the path instead of the body.
		// Rewrite that segment before the recorder writes the request line and
		// before the upstream call, so the wire model is the one the target
		// actually serves. chat/messages/responses keep the body rewrite in
		// RequestTransform below.
		upstreamModel := selection.Target.ResolveModelAliasForProtocol(selection.Request.ModelName, string(selection.Request.Protocol))
		if strings.EqualFold(string(selection.Request.Protocol), "gemini") {
			if rewritten, ok := gateway.RewriteModelPath(clientPath, selection.Request.ModelName, upstreamModel); ok {
				cloned := *r
				clonedURL := *r.URL
				clonedURL.Path = rewritten
				clonedURL.RawPath = ""
				cloned.URL = &clonedURL
				r = &cloned
			}
		}
		// The request-side order lives in gateway: alias -> record body ->
		// conversion -> masking -> wire body. The cassette records the
		// post-alias, pre-conversion/pre-mask body.
		var masker gateway.Masker
		if h.maskRef != nil {
			masker = h.maskRef.m
		}
		transform := gateway.RequestTransform{
			RequestedModel: selection.Request.ModelName,
			UpstreamModel:  upstreamModel,
			ConverterFor: func(record []byte) (gateway.Converter, error) {
				conv, err := h.conversionForSelection(r, selection, record)
				if err != nil || conv == nil {
					return nil, err
				}
				return conv, nil
			},
			Masker:   masker,
			Protocol: h.hotPathProtocol(string(selection.Request.Protocol)),
		}
		transformResult, convErr := transform.Apply(bodyBytes)
		recordBody := transformResult.RecordBody
		sendBodyBytes := transformResult.Body.WireBytes()
		sendPathOverride := transformResult.PathOverride
		maskedEvents := transformResult.MaskEvents
		var conversion *protocolConversion
		if transformResult.Converter != nil {
			conversion, _ = transformResult.Converter.(*protocolConversion)
		}
		if convErr != nil {
			// A request we cannot translate is deterministic: every other
			// converting candidate will fail it the same way. Only a native
			// passthrough candidate (which needs no conversion at all) could
			// rescue it. Try the remaining candidates of this round, but do
			// NOT burn the retry budget (backoff + new selection round): a
			// malformed/compressed/multimodal body must fail fast, not spin
			// for the full upstream retry budget.
			slog.Warn("Protocol conversion failed, will try remaining candidates without retry budget",
				"upstream_id", selection.Target.ID,
				"model", selection.Request.ModelName,
				"error", convErr,
			)
			lastErr = convErr
			// The failure is local and deterministic (unsupported content or a
			// lossy field), not an upstream health signal: release the slot
			// without touching the target's error rate or circuit breaker.
			h.router.Release(selection)
			retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_candidate", retryAttempt, 0, selection.Target.ID, 0, convErr.Error(), false)
			if round.exhausted() {
				break // exhausted this round: report now, do not start a new round
			}
			continue
		}

		// 准备日志
		logInfo, err = h.recorder.PrepareLogFileWithOptionsAndBody(r, recorder.PrepareOptions{
			SiteURL:                        selection.Target.Upstream.BaseURL,
			SelectedUpstreamID:             selection.Target.ID,
			SelectedUpstreamProviderPreset: selection.Target.Upstream.ProviderPreset,
			RoutingPolicy:                  h.routerPolicy(),
			RoutingScore:                   selection.Score,
			RoutingCandidateCount:          selection.CandidateCount,
			MinimalCassette:                h.cfg.Trace.MinimalCassette,
			WireModel:                      upstreamModel,
		}, recordBody)
		if err != nil {
			slog.Error("Failed to prepare log file", "err", err)
			h.router.Complete(selection, router.Outcome{
				Success:    false,
				StatusCode: http.StatusInternalServerError,
				Stream:     selection.Request.Stream,
				// The cassette write failed on this host; the upstream was never
				// contacted, so this must not count against the channel.
				RequestError: true,
			})
			// Fail closed here rather than falling through to the exhausted-upstream
			// report: that path would try to write a failure cassette (impossible
			// for the same reason) and label a local recording failure as an
			// upstream error. Both the pass-through and local Responses paths use
			// the same 5xx + recording_prepare_failed event contract.
			h.failRecordingPrepare(w, r, "proxy_pass", err)
			return
		}
		applyDecisionRoutingDetail(&logInfo.Header.Meta, selection.Decision)
		if logInfo.CollectEvents() {
			logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
				Type: "routing.selection",
				Time: start,
				Attributes: map[string]interface{}{
					"upstream_id":       selection.Target.ID,
					"provider_preset":   selection.Target.Upstream.ProviderPreset,
					"candidate_count":   selection.CandidateCount,
					"routing_score":     selection.Score,
					"routing_policy":    h.routerPolicy(),
					"candidate_targets": selection.Candidates,
				},
			})
			logInfo.Events = append(logInfo.Events, routePlanEventForSelection(r, selection, start, h.routerPolicy(), h.routePlanStrategy(r)))
			logInfo.Events = append(logInfo.Events, routingDecisionEvents(selection.Decision, start)...)
			if conversion != nil {
				logInfo.Events = append(logInfo.Events, protocolConversionEvent(conversion, start))
			}
			logInfo.Events = append(logInfo.Events, secretMaskEvents(maskedEvents, start)...)
		}
		logInfo.MaskAudit = secretMaskAuditRecords(maskedEvents)

		// Chaos. The rule is evaluated and its delay waited at most once per
		// client request; a canceled delay drops this attempt without contacting
		// the upstream, and the failure has no channel health penalty.
		if !chaosEvaluated {
			chaosEvaluated = true
			chaosRes = h.evaluateChaos(logInfo.Header.Meta.Model)
			if chaosRes.ShouldInject && chaosRes.Action == "delay" {
				if !waitForChaos(r.Context(), chaosRes.Delay) {
					// The upstream was never contacted and the client is gone:
					// release the selection slot without touching channel health.
					h.router.Release(selection)
					h.closeLogFile(logInfo)
					return
				}
			}
		}
		if chaosRes.ShouldInject && chaosRes.Action == "error" {
			// Fault injection: answer with a synthetic upstream response so
			// the exchange is still recorded and the failure is visible in
			// the trace list, instead of silently passing through.
			logInfo.Header.Meta.Error = redaction.MetadataText(chaosRes.Message)
			logInfo.AddEvents(chaosInjectedEvent(chaosRes, start))
			slog.Warn("Chaos error injected",
				"model", selection.Request.ModelName,
				"status", chaosRes.StatusCode,
				"rule", chaosRes.RuleDescription,
			)
			h.writeUpstreamResponse(irw, syntheticChaosResponse(r, selection, chaosRes), logInfo, selection, start, r, retryEvents, false)
			return
		}

		// 发送请求到上游
		resp, reqErr := h.sendUpstreamRequestWithPath(r, selection.Target, sendBodyBytes, sendPathOverride, conversion)
		if reqErr != nil {
			// 网络层面错误（TCP 连接失败、TLS 握手失败、超时等）→ 可重试
			logInfo.Header.Meta.Error = reqErr.Error()
			slog.Warn("Upstream request failed, will retry with next candidate",
				"upstream_id", selection.Target.ID,
				"model", selection.Request.ModelName,
				"error", reqErr,
			)
			lastErr = reqErr
			h.router.Complete(selection, router.Outcome{
				Success:    false,
				StatusCode: 0,
				Stream:     selection.Request.Stream,
			})
			retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_candidate", retryAttempt, 0, selection.Target.ID, 0, reqErr.Error(), false)
			round.markTransientFailure()
			h.closeLogFile(logInfo)
			if round.exhausted() {
				delay := retryDelay(retryAttempt, nil, retryDeadline)
				retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_wait", retryAttempt, delay, selection.Target.ID, 0, reqErr.Error(), true)
				if !sleepBeforeRetry(r.Context(), delay) {
					if r.Context().Err() != nil {
						return
					}
					break
				}
				h.router.ProbeAfterRetry(round.tried)
				retryAttempt++
				round.reset()
				retryEvents = h.appendRetryEvent(retryEvents, "routing.refresh", retryAttempt, 0, selection.Target.ID, 0, reqErr.Error(), true)
			}
			continue
		}

		// Quota classification runs through the provider plugin before the
		// retry decision. A provider may put its spent-quota error on 403 (a
		// status the generic retry table deliberately passes through), so peek
		// at that body, restore it byte for byte for the normal pass-through
		// path, and let the plugin decide whether to fail over.
		var quotaVerdict pkgupstream.QuotaErrorVerdict
		quotaChecked := false
		if resp.StatusCode == http.StatusForbidden && quotaPoolEligible(selection.Target) {
			prefix, _ := io.ReadAll(io.LimitReader(resp.Body, upstreamErrorClassifyBytes))
			resp.Body = &prefixedResponseBody{Reader: io.MultiReader(bytes.NewReader(prefix), resp.Body), Closer: resp.Body}
			quotaVerdict = classifyCredentialQuota(selection.Target, resp.StatusCode, resp.Header, prefix)
			quotaChecked = true
		}
		quotaRetryable := quotaChecked && quotaVerdict.Exhausted
		quotaTransient := quotaChecked && quotaVerdict.Transient

		if isRetryableStatus(resp.StatusCode) || quotaRetryable || quotaTransient {
			failure := newUpstreamFailure(resp, selection.Target, selection.Request.ModelName)
			if !quotaChecked && (resp.StatusCode == http.StatusPaymentRequired || resp.StatusCode == http.StatusTooManyRequests) {
				quotaVerdict = classifyCredentialQuota(selection.Target, resp.StatusCode, resp.Header, []byte(failure.rawBody))
				quotaChecked = true
			}
			// The 402/429 verdict is classified inside the retry branch (the
			// 403 verdict was classified before it). Refresh both flags from
			// the final verdict so the round-exhaustion decision sees the
			// provider's exhausted/transient answer.
			quotaRetryable = quotaChecked && quotaVerdict.Exhausted
			quotaTransient = quotaChecked && quotaVerdict.Transient
			quotaApplied := false
			var quotaUntil time.Time
			if quotaChecked && quotaVerdict.Exhausted {
				quotaUntil, quotaApplied = applyCredentialQuota(h.router, selection.Target, quotaVerdict)
			}
			if failure.invalidEncryptedContent() {
				resp.Body = &prefixedResponseBody{Reader: io.MultiReader(strings.NewReader(failure.rawBody), resp.Body), Closer: resp.Body}
				logInfo.Header.Meta.Error = failure.summary
				h.writeUpstreamResponse(irw, resp, logInfo, selection, start, r, retryEvents, true)
				return
			}
			resp.Body.Close()
			if h.shouldSynthesizeAnthropicCountTokens(r, nil, resp.StatusCode) {
				logInfo.Header.Meta.Error = fmt.Sprintf("upstream returned status %d; synthetic count_tokens fallback", resp.StatusCode)
				h.router.Complete(selection, router.Outcome{
					Success:    false,
					StatusCode: resp.StatusCode,
					DurationMs: float64(time.Since(start).Milliseconds()),
					Stream:     selection.Request.Stream,
				})
				retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_candidate", retryAttempt, 0, selection.Target.ID, resp.StatusCode, "upstream returned status 404", false)
				h.closeLogFile(logInfo)
				h.writeSyntheticAnthropicCountTokens(irw, r, start, bodyBytes, selection, nil, retryEvents)
				return
			}
			logInfo.Header.Meta.Error = failure.summary
			slog.Warn("Upstream returned retryable status, will retry with next candidate",
				"upstream_id", selection.Target.ID,
				"upstream_name", selection.Target.DisplayName(),
				"upstream_path", failure.path,
				"model", selection.Request.ModelName,
				"status", resp.StatusCode,
				"upstream_body", failure.snippet,
			)
			lastErr = errors.New(failure.summary)
			h.router.Complete(selection, router.Outcome{
				Success:    false,
				StatusCode: resp.StatusCode,
				DurationMs: float64(time.Since(start).Milliseconds()),
				Stream:     selection.Request.Stream,
			})
			if h.collectEvents() {
				event := retryEvent("routing.retry_candidate", retryAttempt, 0, selection.Target.ID, resp.StatusCode, failure.summary, false)
				failure.decorate(event.Attributes)
				if quotaApplied {
					event.Attributes["credential_quota_exhausted"] = true
					event.Attributes["credential_quota_until"] = quotaUntil.UTC().Format(time.RFC3339)
					event.Attributes["credential_quota_kind"] = string(quotaVerdict.Kind)
					event.Attributes["credential_quota_reason"] = quotaVerdict.Reason
					event.Attributes["credential_id"] = selection.Target.CredentialID
				}
				retryEvents = append(retryEvents, event)
			}
			retryAfter := quotaRetryDelay(resp.Header, quotaVerdict, time.Now())
			// A 429 classified as quota exhaustion describes a key that is now
			// cooling; it is not a transient failure of the remaining candidates.
			// Only an ordinary 429 (or a provider-declared Transient budget) may
			// turn an otherwise terminal round into a backoff retry.
			failureTransient := (isTransientRetryStatus(resp.StatusCode) && !quotaRetryable) || quotaTransient
			if failureTransient {
				round.markTransientFailure()
			}
			h.closeLogFile(logInfo)
			if round.exhausted() {
				if quotaApplied {
					// The round is spent and this attempt applied a cooldown.
					// Ask the pool whether every candidate is now cooling: that
					// is the canonical fast 429. A mixed round still honours
					// its transient retry budget instead of ending here.
					if quotaErr, ok := h.router.CredentialQuotaExhaustedError(r, bodyBytes); ok {
						lastErr = quotaErr
						break
					}
				}
				if !failureTransient && (!quotaApplied || !round.hadTransientFailure()) {
					break
				}
				// A key that just entered quota cooldown is not retried in this
				// round; its own Retry-After describes when that key returns,
				// not when another transient candidate should be retried.
				delayHint := retryAfter
				if quotaRetryable {
					delayHint = nil
				}
				delay := retryDelay(retryAttempt, delayHint, retryDeadline)
				retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_wait", retryAttempt, delay, selection.Target.ID, resp.StatusCode, logInfo.Header.Meta.Error, true)
				if !sleepBeforeRetry(r.Context(), delay) {
					if r.Context().Err() != nil {
						return
					}
					break
				}
				h.router.ProbeAfterRetry(round.tried)
				retryAttempt++
				round.reset()
				retryEvents = h.appendRetryEvent(retryEvents, "routing.refresh", retryAttempt, 0, selection.Target.ID, resp.StatusCode, logInfo.Header.Meta.Error, true)
			}
			continue
		}

		// Successful upstream response. When this selection converted the
		// request, translate the response back before it reaches the client:
		// the cassette then records what the client actually saw, which is
		// what replay parses. A response that cannot be translated is a
		// candidate failure, never a wrong-protocol body for the client.
		if conversion != nil {
			convertedResp, convErr := conversion.convertResponseBody(resp, h.maxRequestBodyBytes())
			if convErr != nil {
				// Same rule as the request side: an untranslatable response
				// is deterministic, not a candidate-specific transient.
				// Try remaining candidates of this round; never burn the
				// retry budget on it.
				logInfo.Header.Meta.Error = convErr.Error()
				// convertResponseBody already closed the upstream body.
				lastErr = convErr
				// The upstream answered successfully; only the local
				// translation failed, so this is a success as far as the
				// target's health and latency are concerned.
				h.router.Complete(selection, router.Outcome{
					Success:    true,
					StatusCode: resp.StatusCode,
					DurationMs: float64(time.Since(start).Milliseconds()),
					Stream:     selection.Request.Stream,
				})
				retryEvents = h.appendRetryEvent(retryEvents, "routing.retry_candidate", retryAttempt, 0, selection.Target.ID, resp.StatusCode, convErr.Error(), false)
				h.closeLogFile(logInfo)
				logInfo = nil
				if round.exhausted() {
					break
				}
				continue
			}
			resp = convertedResp
			if len(conversion.responseWarnings) > 0 && logInfo.CollectEvents() {
				logInfo.Events = append(logInfo.Events, responseConversionEvent(conversion, start))
			}
		}

		// 成功 —— 将上游响应写入客户端
		h.writeUpstreamResponse(irw, resp, logInfo, selection, start, r, retryEvents, false)
		return
	}

	h.reportExhaustedUpstreams(w, r, bodyBytes, start, selection, round.tried, lastErr, retryEvents)
}

// serveEntrypointShortcuts answers the requests that are decided before any
// upstream target is considered: authentication, the OpenAI model-detail call, the
// Ollama show call and the aggregated model list. It reports whether the request
// has been answered.
// writeProxyHealth answers GET/HEAD /healthz without consulting auth, the
// router or the store.
func writeProxyHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}
}

func (h *Handler) serveEntrypointShortcuts(w http.ResponseWriter, r *http.Request, start time.Time) bool {
	if isOpenAIModelDetailRequest(r) {
		h.serveOpenAIModelDetail(w, r, start)
		return true
	}
	if isOllamaShowRequest(r) {
		h.serveOllamaShow(w, r, start)
		return true
	}
	if llm.NormalizeEndpoint(r.URL.Path) == "/v1/models" {
		h.serveAggregatedModelList(w, r, start)
		return true
	}
	return false
}

// rejectWhenNoUpstreamTargets answers with a selection failure when no upstream
// target is configured, because nothing downstream can succeed.
func (h *Handler) rejectWhenNoUpstreamTargets(w http.ResponseWriter, r *http.Request, start time.Time) bool {
	if h.router != nil && len(h.router.Targets()) > 0 {
		return false
	}
	selectErr := &router.SelectionError{
		Reason:  router.SelectionFailureNoSupportingTarget,
		Message: "no upstream targets are configured; add a provider in Monitor",
	}
	status := selectionFailureStatus(selectErr)
	h.recordSelectionFailureWithBody(r, start, status, selectErr, nil, nil)
	writeProxyError(w, r, status, router.SelectionFailureReason(selectErr), selectErr.Error())
	return true
}

// serveLocalResponsesWhenChosen resolves the native-versus-local decision for a
// Responses entrypoint. It reports whether the request is finished, either because
// the local runtime answered it or because the decision rejected it; the returned
// request carries the route-plan event when the local runtime took it.
func (h *Handler) serveLocalResponsesWhenChosen(w http.ResponseWriter, r *http.Request, bodyBytes []byte, start time.Time) (*http.Request, bool) {
	decision := h.responsesRoutingDecision(r, bodyBytes)
	if decision.quotaError != nil {
		status := selectionFailureStatus(decision.quotaError)
		h.recordSelectionFailureWithBody(r, start, status, decision.quotaError, bodyBytes, nil)
		applySelectionRetryAfter(w, decision.quotaError)
		writeProxyError(w, r, status, router.SelectionFailureReason(decision.quotaError), decision.quotaError.Error())
		return r, true
	}
	// A closed circuit window is transient, not a configuration problem:
	// wait out the breaker (bounded by the upstream retry budget) and
	// re-evaluate once instead of failing the request in milliseconds.
	if decision.rejectReason != "" && decision.retryAfter > 0 {
		// Cap the wait by the same budget the chat path uses so a long
		// breaker window cannot stall a request indefinitely.
		wait := decision.retryAfter
		if wait > upstreamRetryBudget {
			wait = upstreamRetryBudget
		}
		if !sleepBeforeRetry(r.Context(), wait) && r.Context().Err() != nil {
			return r, true
		}
		decision = h.responsesRoutingDecision(r, bodyBytes)
	}
	if decision.useLocal {
		// The local runtime is built lazily. Carry that build out before taking
		// the local path so a construction failure can be handled inside this
		// request instead of failing a request a matching native target can
		// still serve. This build/fallback decision precedes any local-path
		// chaos injection: local chaos runs in serveLocalResponsesWithBody only
		// once the runtime built, while a native fallback is evaluated by the
		// ordinary pass-through loop (recorded as proxy_pass).
		if _, err := h.localResponsesHandler(); err != nil {
			slog.Error("Local Responses server unavailable", "path", r.URL.Path, "err", err)
			// Re-run the shared policy with the runtime marked unavailable: under
			// prefer_local_server a selectable native Responses target now wins and
			// the request continues as a normal native pass-through. Strategies that
			// require the local runtime still reject.
			fallback := h.responsesRoutingDecisionWithLocalAvailability(r, bodyBytes, false)
			if !fallback.useLocal && fallback.rejectReason == "" {
				return router.WithNativeResponsesPathRequirement(r), false
			}
			// Keep the same transient-availability hint a regular rejection
			// carries when the only native fallback is circuit-open or at its
			// probation limit. The build error itself stays in the log; the
			// client receives the stable message.
			applyTransientAvailabilityHeaders(w, fallback.retryAfter, fallback.blockedByHealth)
			writeProxyError(w, r, http.StatusBadGateway, "local_responses_unavailable", localResponsesUnavailableMessage)
			return r, true
		}
		if h.collectEvents() {
			r = requestWithRoutePlanEvent(r, routePlanEventForLocalResponsesEntry(r, bodyBytes, decision, h.routerPolicy(), start))
		}
		// The local runtime orchestrates internal Chat Completions calls; keep
		// the client's entry model beside the token identity so those calls can
		// apply the same allow-list semantics.
		r = r.WithContext(withTokenEntryModel(r.Context(), requestModelFromBody(r, bodyBytes)))
		h.serveLocalResponsesWithBody(w, r, bodyBytes)
		return r, true
	}
	if decision.rejectReason != "" {
		selectErr := &router.SelectionError{
			Reason:  decision.failureReason(),
			Message: decision.rejectReason,
		}
		applyTransientAvailabilityHeaders(w, decision.retryAfter, decision.blockedByHealth)
		status := selectionFailureStatus(selectErr)
		var rejectEvents []recorder.RecordEvent
		if h.collectEvents() {
			rejectEvents = []recorder.RecordEvent{
				routePlanEventForLocalResponsesEntry(r, bodyBytes, decision, h.routerPolicy(), start),
			}
		}
		h.recordSelectionFailureWithBody(r, start, status, selectErr, bodyBytes, rejectEvents)
		writeProxyError(w, r, status, router.SelectionFailureReason(selectErr), selectErr.Error())
		return r, true
	}
	// The decision landed on native pass-through, so this request is forwarded unchanged
	// and must reach a target that serves the Responses API itself. Marking it keeps the
	// selection - and the retry re-selection after a failing target - from choosing one
	// that could only serve the path through the local Chat Completions translation,
	// which would receive a Responses request it does not implement.
	return router.WithNativeResponsesPathRequirement(r), false
}

// acquirePreSelectionLimit takes a rate-limit lease before target selection. It
// returns the release function for the caller to defer, or reports that the request
// has already been rejected.
func (h *Handler) acquirePreSelectionLimit(w http.ResponseWriter, r *http.Request, bodyBytes []byte, start time.Time) (func(), bool) {
	if h.limiter == nil {
		return nil, false
	}
	decision, ok := h.preSelectionLimitDecision(r)
	if !ok {
		return nil, false
	}
	lease, rejectReason := h.limiter.Acquire(r.Context(), decision.Key)
	if rejectReason != limit.RejectNone {
		statusCode, eventType := limitRejectionHTTP(rejectReason)
		h.recordLimitRejectionWithBody(r, start, statusCode, eventType, rejectReason, decision, bodyBytes)
		writeProxyError(w, r, statusCode, "rate_limited", http.StatusText(statusCode))
		return nil, true
	}
	if lease == nil {
		return nil, false
	}
	return lease.Release, false
}

// reportExhaustedUpstreams answers when every candidate in every round failed. The
// per-attempt logs were already closed by closeLogFile inside the retry loop, so
// the failure is recorded with a fresh log file.
func (h *Handler) reportExhaustedUpstreams(w http.ResponseWriter, r *http.Request, bodyBytes []byte, start time.Time, selection *router.Selection, triedIDs []string, lastErr error, retryEvents []recorder.RecordEvent) {
	// 全部候选目标都已尝试且失败
	modelName := ""
	if selection != nil {
		modelName = selection.Request.ModelName
	}
	slog.Error("All upstream targets exhausted",
		"model", modelName,
		"tried", triedIDs,
		"last_error", lastErr,
	)
	// Record the failure with a fresh log file (previous attempt logs were already
	// closed by closeLogFile in the retry loop).
	retryAfter, blockedByHealth := h.transientAvailability(r, bodyBytes)
	applyTransientAvailabilityHeaders(w, retryAfter, blockedByHealth)
	applySelectionRetryAfter(w, lastErr)
	var conversionErr *protocolConversionRequestError
	if errors.As(lastErr, &conversionErr) {
		if h.recorder != nil {
			h.recordSelectionFailureWithSelection(r, start, http.StatusBadRequest, lastErr, bodyBytes, retryEvents, selection)
		}
		writeProxyError(w, r, http.StatusBadRequest, "protocol_conversion_unsupported", lastErr.Error())
		return
	}
	status := selectionFailureStatus(lastErr)
	if status == http.StatusNotFound {
		// Re-selection after a failed attempt found no target for the model (for
		// example the operator disabled it while the request was in flight). That
		// is an authorization answer, not an upstream failure.
		if h.recorder != nil {
			h.recordSelectionFailureWithBody(r, start, status, lastErr, bodyBytes, retryEvents)
		}
		writeProxyError(w, r, status, router.SelectionFailureReason(lastErr), lastErr.Error())
		return
	}
	if h.recorder != nil {
		// The failure came from an answered upstream attempt (its per-attempt
		// cassette was deleted by closeLogFile), so record the attempted target on
		// the failure row instead of losing which channel returned the error.
		h.recordSelectionFailureWithSelection(r, start, status, lastErr, bodyBytes, retryEvents, selection)
	}
	if router.SelectionFailureReason(lastErr) == router.SelectionFailureAllCredentialsQuota {
		writeProxyError(w, r, status, router.SelectionFailureReason(lastErr), lastErr.Error())
		return
	}
	writeProxyError(w, r, status, "upstream_error", "Proxy Error: "+lastErr.Error())
}

// selectionFailureStatus maps a selection failure to the HTTP status an
// OpenAI-compatible client understands. A model that is not enabled or not
// configured is a 404 (the same answer an OpenAI provider gives), while a
// routing/health failure stays 502.
func selectionFailureStatus(err error) int {
	switch router.SelectionFailureReason(err) {
	case router.SelectionFailureModelNotEnabled, router.SelectionFailureModelUnknown:
		return http.StatusNotFound
	case router.SelectionFailureAllCredentialsQuota:
		return http.StatusTooManyRequests
	default:
		return http.StatusBadGateway
	}
}

// applySelectionRetryAfter surfaces a quota-cooldown hint when every usable
// key of the selected providers is cooling. It deliberately only adds the
// header; the body and error code keep the existing protocol error envelope.
func applySelectionRetryAfter(w http.ResponseWriter, err error) {
	var selectionErr *router.SelectionError
	if w == nil || !errors.As(err, &selectionErr) || selectionErr.RetryAfter <= 0 {
		return
	}
	seconds := int(math.Ceil(selectionErr.RetryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
}

func (h *Handler) responsesRoutingDecision(r *http.Request, bodyBytes []byte) responsesRouteDecision {
	localAvailable := h.responsesBuilder != nil && h.responsesChatBackendAvailable(r, bodyBytes)
	return h.responsesRoutingDecisionWithLocalAvailability(r, bodyBytes, localAvailable)
}

// responsesRoutingDecisionWithLocalAvailability is the shared decision with an
// explicit local-runtime availability. The initial call derives it from the
// chat backend; a lazy runtime build failure calls it again with false so the
// same routeplan.DecideResponses policy decides whether a native target can
// serve the request. The Monitor's dry run uses the same decision function with
// the runtime assumed buildable, because a runtime construction failure is not
// knowable from configuration alone.
func (h *Handler) responsesRoutingDecisionWithLocalAvailability(r *http.Request, bodyBytes []byte, localAvailable bool) responsesRouteDecision {
	strategy := h.responsesStrategy()
	nativeAvailable := h.router != nil && h.router.HasSelectableNativeResponsesCandidateWithBody(r, bodyBytes)
	nativePresent := h.router != nil && h.router.HasNativeResponsesTargetWithBody(r, bodyBytes)
	decision := responsesRouteDecision{strategy: strategy, nativeAvailable: nativeAvailable, nativePresent: nativePresent, localAvailable: localAvailable}
	// The native-versus-local policy is shared with the Monitor's dry run, so the
	// inspector cannot describe a different decision or rejection message than the
	// one a client actually gets.
	shared := routeplan.DecideResponses(routeplan.ResponsesDecisionInput{
		Strategy:        strategy,
		NativeAvailable: nativeAvailable,
		NativePresent:   nativePresent,
		LocalAvailable:  localAvailable,
	})
	if shared.UseLocal {
		decision.useLocal = true
		return decision
	}
	if shared.RejectReason != "" {
		decision.quotaError = h.responsesRouteQuotaError(r, bodyBytes, decision)
		h.decorateWithHealthHint(r, bodyBytes, shared.RejectReason, &decision)
	}
	return decision
}

// responsesRouteQuotaError asks the router whether the surface that caused the
// rejection is entirely quota-rested. It runs before the health-wait branch so
// a cooled key pool with a health-open breaker answers 429 immediately instead
// of sleeping out the breaker window.
func (h *Handler) responsesRouteQuotaError(r *http.Request, body []byte, decision responsesRouteDecision) *router.SelectionError {
	if h == nil || h.router == nil || r == nil {
		return nil
	}
	probeNative := responsesQuotaProbeNative(decision.strategy, decision.nativePresent)
	if probeNative {
		if quotaErr, ok := h.router.CredentialQuotaExhaustedError(router.WithNativeResponsesPathRequirement(r), body); ok {
			return quotaErr
		}
		return nil
	}
	if quotaErr, ok := h.router.CredentialQuotaExhaustedError(responsesChatBackendRequest(r), body); ok {
		return quotaErr
	}
	return nil
}

// responsesQuotaProbeNative reports which surface a rejected Responses decision
// should be attributed to when checking for an all-credentials quota cooldown.
// Native-only and auto/prefer_native rejections with a native target present are
// native-surface decisions; local_server_only and prefer_local_server rejections
// are local-surface decisions. Auto/prefer_native without any native target
// reject on the local Chat Completions backend.
func responsesQuotaProbeNative(strategy routeplan.ResponsesStrategy, nativePresent bool) bool {
	switch strategy {
	case routeplan.ResponsesStrategyNativeOnly:
		return true
	case routeplan.ResponsesStrategyLocalServerOnly, routeplan.ResponsesStrategyPreferLocalServer:
		return false
	default:
		return nativePresent
	}
}

// decorateWithHealthHint rewrites a rejection caused by an open circuit into a
// transient-availability message and records how long the caller should wait.
// Without it a tripped breaker reads like a configuration error, which sends
// operators looking in the wrong place.
func (h *Handler) decorateWithHealthHint(r *http.Request, bodyBytes []byte, reason string, decision *responsesRouteDecision) {
	decision.rejectReason = reason
	if h == nil || h.router == nil {
		return
	}
	availableAt, ok := h.router.EarliestAvailabilityFor(r, bodyBytes)
	if !ok {
		return
	}
	delay := time.Until(availableAt)
	if delay < 0 {
		delay = 0
	}
	decision.blockedByHealth = true
	decision.retryAfter = delay
	decision.rejectReason = fmt.Sprintf(
		"%s: every upstream channel capable of this request is temporarily unavailable (circuit open or at its probation concurrency limit); retry in %s",
		reason, delay.Round(time.Second),
	)
}

// responsesStrategy reads the process-local routing.settings snapshot the proxy
// installed at startup and the Monitor refreshes after a committed PATCH.
// Reading app_settings per request put a database round trip (twice) on every
// /v1/responses request; a nil handler/router keeps the historical auto
// default, and a failed startup read leaves the snapshot at that same default.
func (h *Handler) responsesStrategy() routeplan.ResponsesStrategy {
	if h == nil || h.router == nil {
		return routeplan.ResponsesStrategyAuto
	}
	return h.router.ResponsesStrategy()
}

// loadStoredResponsesStrategy is the startup/PATCH read that feeds the router
// snapshot. It preserves the old per-request reader's fail-safe contract: a
// missing row, a read error, or an unrecognized value all yield auto.
func loadStoredResponsesStrategy(ctx context.Context, st *store.Store) routeplan.ResponsesStrategy {
	if st == nil {
		return routeplan.ResponsesStrategyAuto
	}
	var settings proxyRoutingSettings
	found, err := st.LoadAppSettingJSON(ctx, proxyRoutingSettingsKey, &settings)
	if err != nil || !found {
		return routeplan.ResponsesStrategyAuto
	}
	raw := strings.TrimSpace(settings.ResponsesStrategy)
	switch routeplan.ResponsesStrategy(raw) {
	case routeplan.ResponsesStrategyAuto, routeplan.ResponsesStrategyPreferNative, routeplan.ResponsesStrategyPreferLocalServer, routeplan.ResponsesStrategyNativeOnly, routeplan.ResponsesStrategyLocalServerOnly:
		return routeplan.ResponsesStrategy(raw)
	default:
		return routeplan.ResponsesStrategyAuto
	}
}

func (h *Handler) routePlanStrategy(r *http.Request) string {
	if clientEntrypoint(r) != "/v1/responses" {
		return ""
	}
	return string(h.responsesStrategy())
}

func (h *Handler) responsesChatBackendAvailable(r *http.Request, bodyBytes []byte) bool {
	if h == nil || h.router == nil || r == nil {
		return false
	}
	// Native-only: the local Responses runtime forwards a Chat Completions
	// body verbatim and never converts. A target that could only serve
	// it through protocol conversion would receive Chat JSON on a
	// Messages/Gemini surface and 404/400. (See HasSelectableNative...).
	return h.router.HasSelectableNativeCandidateWithBody(responsesChatBackendRequest(r), bodyBytes)
}

// responsesChatBackendRequest turns the Responses entry request into the
// Chat Completions request the local runtime routes internally. Used by both
// availability and quota-exhaustion probes so they see the same candidate set.
func responsesChatBackendRequest(r *http.Request) *http.Request {
	if r == nil {
		return nil
	}
	chatReq := r.Clone(r.Context())
	chatReq.URL = cloneURL(r.URL)
	chatReq.URL.Path = "/v1/chat/completions"
	chatReq.URL.RawPath = ""
	chatReq.RequestURI = chatReq.URL.RequestURI()
	return chatReq
}

func sleepBeforeRetry(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return false
	}
	return sleepForRetry(ctx, delay)
}

func defaultSleepForRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// waitForChaos waits out a chaos delay while honoring the client's context. It
// reports false when the client had already gone away or canceled during the
// wait, so the caller drops the request instead of forwarding it or starting
// the local runtime. A zero delay still checks the context.
func waitForChaos(ctx context.Context, delay time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if delay <= 0 {
		return true
	}
	return sleepBeforeRetry(ctx, delay)
}

func retryDelay(attempt int, retryAfter *time.Duration, deadline time.Time) time.Duration {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 0
	}
	delay := retryBackoffWithJitter(attempt)
	if retryAfter != nil && *retryAfter > delay {
		delay = *retryAfter
	}
	if delay > remaining {
		delay = remaining
	}
	return delay
}

func retryBackoff(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	delay := 250 * time.Millisecond
	for i := 0; i < attempt && delay < 5*time.Second; i++ {
		delay *= 2
	}
	if delay > 5*time.Second {
		return 5 * time.Second
	}
	return delay
}

func retryBackoffWithJitter(attempt int) time.Duration {
	base := retryBackoff(attempt)
	if base <= 0 {
		return 0
	}
	// 20% positive jitter prevents coordinated wakeups while preserving the
	// minimum backoff expected by tests and operators.
	jitter := time.Duration(rand.Int63n(int64(base/5) + 1))
	return base + jitter
}

func parseRetryAfter(raw string, now time.Time) *time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if seconds, err := strconv.Atoi(raw); err == nil {
		if seconds <= 0 {
			zero := time.Duration(0)
			return &zero
		}
		delay := time.Duration(seconds) * time.Second
		return &delay
	}
	when, err := http.ParseTime(raw)
	if err != nil {
		return nil
	}
	delay := when.Sub(now)
	if delay < 0 {
		delay = 0
	}
	return &delay
}

func retryEvent(eventType string, attempt int, delay time.Duration, upstreamID string, statusCode int, reason string, refresh bool) recorder.RecordEvent {
	attrs := map[string]interface{}{
		"attempt":      attempt,
		"delay_ms":     delay.Milliseconds(),
		"refresh_next": refresh,
	}
	if upstreamID != "" {
		attrs["upstream_id"] = upstreamID
	}
	if statusCode > 0 {
		attrs["status_code"] = statusCode
	}
	if reason != "" {
		attrs["reason"] = reason
	}
	return recorder.RecordEvent{
		Type:       eventType,
		Time:       time.Now().UTC(),
		Attributes: attrs,
	}
}

// upstreamFailure is what the proxy keeps from a failed upstream attempt. The
// provider's own words are the only way to tell a retired model id from a wrong
// base_url, and the old code threw them away (the body was closed unread and
// the attempt cassette was deleted).
type upstreamFailure struct {
	summary string
	path    string
	name    string
	snippet string
	hint    string
	// rawBody is the bounded upstream error body used for machine-readable
	// classification (the displayed snippet is shortened and flattened).
	rawBody string
}

const (
	// upstreamErrorClassifyBytes bounds the bytes read from an upstream error
	// for machine classification (quota codes, provider metadata). It is
	// deliberately larger than the display snippet: a long human-readable
	// message must not push the structured fields past the read limit and turn
	// a non-exhausting budget error into a false credit/usage verdict.
	upstreamErrorClassifyBytes = 64 << 10
	upstreamErrorSnippetBytes  = 8 << 10
	upstreamErrorDisplayRunes  = 400
)

// The 404 hints split the two failures a bare status cannot tell apart: the
// provider does not serve the path (a router miss, or a protocol the channel
// does not implement for that model) versus the provider reached its handler
// and rejected the model id. Saying "unknown model id" for a path miss sends
// the operator to re-sync a model list that was never the problem.
const (
	upstreamHint404PathNotServed = "the provider does not serve this path for this model; check base_url, api_type and this model's protocol support (Responses vs Chat Completions)"
	upstreamHint404UnknownModel  = "the provider does not serve this model id; re-sync the provider's model list or set the model's upstream name"
	upstreamHint404NoBody        = "the provider returned 404 with no body; check base_url and api_type"
)

func newUpstreamFailure(resp *http.Response, target *router.Target, model string) upstreamFailure {
	path := ""
	if resp != nil && resp.Request != nil && resp.Request.URL != nil {
		path = redaction.DisplayURL(resp.Request.URL.Path)
	}
	snippet := ""
	// rawBody keeps the provider answer up to the classification limit. The
	// displayed snippet is capped separately at upstreamErrorDisplayRunes, so a
	// long JSON error envelope keeps its structured fields for classification
	// while the displayed summary stays bounded.
	rawBody := ""
	if resp != nil && resp.Body != nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, upstreamErrorClassifyBytes))
		rawBody = string(body)
		snippet = upstreamErrorSnippet(rawBody)
	}
	name := ""
	id := ""
	if target != nil {
		name = target.DisplayName()
		id = target.ID
	}
	hint := upstreamFailureHintForBody(resp, rawBody)
	summary := fmt.Sprintf("upstream %q (%s) returned status %d for model %q", name, id, resp.StatusCode, model)
	if path != "" {
		summary += " at " + path
	}
	if snippet != "" {
		summary += ": " + snippet
	}
	if hint != "" {
		summary += " — " + hint
	}
	return upstreamFailure{summary: summary, path: path, name: name, snippet: snippet, hint: hint, rawBody: rawBody}
}

// decorate adds the captured detail to a retry event so the cassette explains
// the same failure the client received.
func (f upstreamFailure) decorate(attrs map[string]interface{}) {
	if attrs == nil {
		return
	}
	if f.name != "" {
		attrs["upstream_name"] = f.name
	}
	if f.path != "" {
		attrs["upstream_path"] = f.path
	}
	if f.snippet != "" {
		attrs["upstream_body"] = f.snippet
	}
	if f.hint != "" {
		attrs["upstream_hint"] = f.hint
	}
}

func upstreamErrorSnippet(raw string) string {
	text := redaction.MetadataText(strings.TrimSpace(raw))
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) > upstreamErrorDisplayRunes {
		return string(runes[:upstreamErrorDisplayRunes]) + "…"
	}
	return text
}

// upstreamFailureHintForBody turns the provider's own answer into the next
// action, which is the difference between "404" and "the model id is wrong" or
// "the base URL points at the wrong path". The hot path passes the untruncated
// body so a long JSON envelope is classified before upstreamErrorSnippet
// shortens it.
func upstreamFailureHintForBody(resp *http.Response, body string) string {
	if resp == nil || resp.StatusCode != http.StatusNotFound {
		return ""
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return upstreamHint404NoBody
	}
	if upstream404LooksLikeRouteMiss(resp, body) {
		return upstreamHint404PathNotServed
	}
	if upstream404LooksLikeModelMiss(body) {
		return upstreamHint404UnknownModel
	}
	// A JSON error envelope that names neither the path nor the model is still a
	// path-level answer: the provider reached its error handler, so the request
	// never matched a route for this endpoint.
	return upstreamHint404PathNotServed
}

// upstream404LooksLikeRouteMiss separates a path-level miss - the provider's
// router never reached a handler, as with Go's mux `404 page not found` - from a
// handler-level 404 whose JSON body names the model. Content-Type is part of the
// signal because a text/plain or HTML body is an error page, not an API error.
func upstream404LooksLikeRouteMiss(resp *http.Response, body string) bool {
	normalized := strings.ToLower(strings.Join(strings.Fields(body), " "))
	if strings.HasPrefix(normalized, "404 page not found") || strings.HasPrefix(normalized, "page not found") {
		return true
	}
	if strings.HasPrefix(normalized, "<!doctype html") || strings.HasPrefix(normalized, "<html") {
		return true
	}
	if resp != nil {
		contentType := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(contentType, "text/plain") ||
			strings.Contains(contentType, "text/html") ||
			strings.Contains(contentType, "application/xhtml") {
			return true
		}
	}
	if !strings.HasPrefix(normalized, "{") && !strings.HasPrefix(normalized, "[") {
		// Everything that is not a JSON error envelope is a text error page.
		return true
	}
	return !looksLikeJSONErrorEnvelope(body)
}

// looksLikeJSONErrorEnvelope reports whether the body is a provider error
// object. Some providers wrap it in `error`, others answer with a flat
// code/message/detail object; a plain data object is not an error envelope.
// Because a long envelope may be truncated before it reaches this check, a
// truncated object that starts with an error key is still accepted.
func looksLikeJSONErrorEnvelope(body string) bool {
	trimmed := strings.TrimSpace(body)
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
		if _, ok := payload["error"]; ok {
			return true
		}
		_, hasCode := payload["code"]
		_, hasMessage := payload["message"]
		_, hasDetail := payload["detail"]
		return hasCode || hasMessage || hasDetail
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(lower, `"error"`) || strings.Contains(lower, `"message"`) || strings.Contains(lower, `"code"`)
}

// upstream404LooksLikeModelMiss reports a JSON 404 that blames the model id. The
// provider has to mention the model and one of the not-found expressions; a
// message such as "model gpt-5 is not available on this key" counts, while
// "404 page not found" has no model word and is a route miss.
func upstream404LooksLikeModelMiss(body string) bool {
	lower := strings.ToLower(body)
	if !strings.Contains(lower, "model") {
		return false
	}
	for _, phrase := range []string{
		"does not exist", "doesn't exist", "not exist", "not found", "not_found",
		"unknown", "unavailable", "not available", "no such",
	} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

func routingDecisionEvents(decision *router.DecisionTrace, eventTime time.Time) []recorder.RecordEvent {
	if decision == nil {
		return nil
	}
	events := []recorder.RecordEvent{
		{
			Type: "routing.classified",
			Time: eventTime,
			Attributes: map[string]interface{}{
				"model":          decision.ModelName,
				"endpoint":       decision.Endpoint,
				"routing_policy": decision.Policy,
				"excluded_ids":   decision.ExcludedIDs,
			},
		},
		{
			Type: "routing.candidates",
			Time: eventTime,
			Attributes: map[string]interface{}{
				"available_count": len(selectableCandidateIDs(decision.Candidates)),
				"candidates":      candidateEventAttributes(decision.Candidates),
			},
		},
	}
	if decision.SelectedID != "" {
		attrs := map[string]interface{}{
			"upstream_id":   decision.SelectedID,
			"routing_score": decision.SelectedScore,
			"priority_mode": decision.PriorityMode,
			"selected_tier": decision.SelectedTier,
		}
		addCredentialAttrs(attrs, router.CredentialDecisionInfo{
			RouteTargetID:  decision.SelectedRouteTargetID,
			ChannelID:      decision.SelectedChannelID,
			CredentialID:   decision.SelectedCredentialID,
			CredentialHint: decision.SelectedCredentialHint,
		})
		events = append(events, recorder.RecordEvent{
			Type:       "routing.selected",
			Time:       eventTime,
			Attributes: attrs,
		})
	}
	for _, sticky := range decision.StickyEvents {
		if sticky.Status == "" {
			continue
		}
		attrs := map[string]interface{}{
			"sticky_status": sticky.Status,
		}
		// The router hands over a fingerprint, not the client's session value.
		if sticky.KeyFingerprint != "" {
			attrs["sticky_key_fingerprint"] = sticky.KeyFingerprint
		}
		if sticky.TargetID != "" {
			attrs["upstream_id"] = sticky.TargetID
		}
		if sticky.BreakID != "" {
			attrs["previous_upstream_id"] = sticky.BreakID
		}
		addCredentialAttrs(attrs, router.CredentialDecisionInfo{
			RouteTargetID:  sticky.RouteTargetID,
			ChannelID:      sticky.ChannelID,
			CredentialID:   sticky.CredentialID,
			CredentialHint: sticky.CredentialHint,
		})
		events = append(events, recorder.RecordEvent{
			Type:       "routing.sticky." + sticky.Status,
			Time:       eventTime,
			Attributes: attrs,
		})
	}
	if decision.FailureReason != "" {
		events = append(events, recorder.RecordEvent{
			Type: "routing.filtered",
			Time: eventTime,
			Attributes: map[string]interface{}{
				"routing_failure_reason": decision.FailureReason,
				"filtered_count":         filteredCandidateCount(decision.Candidates),
			},
		})
	}
	return events
}

// routingDetailFromDecision mirrors the routing facts routingDecisionEvents
// would have emitted for this decision: the selected identity first, then each
// non-empty sticky decision in order. It feeds ApplyRoutingDetail directly so a
// minimal cassette - which builds no events - still indexes the same
// route_target_id/channel_id/credential_id/sticky columns as a full prelude.
func routingDetailFromDecision(decision *router.DecisionTrace) recorder.RoutingDetail {
	var detail recorder.RoutingDetail
	if decision == nil {
		return detail
	}
	if decision.SelectedID != "" {
		detail.SelectedUpstreamID = decision.SelectedID
		detail.RouteTargetID = decision.SelectedRouteTargetID
		detail.ChannelID = decision.SelectedChannelID
		detail.CredentialID = decision.SelectedCredentialID
	}
	for _, sticky := range decision.StickyEvents {
		if sticky.Status == "" {
			continue
		}
		detail.StickyStatus = sticky.Status
		if sticky.BreakID != "" {
			detail.StickyPreviousUpstreamID = sticky.BreakID
		}
		if sticky.RouteTargetID != "" {
			detail.RouteTargetID = sticky.RouteTargetID
		}
		if sticky.ChannelID != "" {
			detail.ChannelID = sticky.ChannelID
		}
		if sticky.CredentialID != "" {
			detail.CredentialID = sticky.CredentialID
		}
	}
	detail.FailureReason = decision.FailureReason
	return detail
}

// applyDecisionRoutingDetail writes the routing facts the prelude events would
// have mirrored onto the cassette header. It runs for full and minimal
// cassettes alike, so the index row does not depend on which prelude shape was
// recorded; the full-prelude event mirror then agrees with what is already set.
func applyDecisionRoutingDetail(meta *recorder.MetaData, decision *router.DecisionTrace) {
	if meta == nil || decision == nil {
		return
	}
	recorder.ApplyRoutingDetail(meta, routingDetailFromDecision(decision))
}

type routePlanEventContextKey struct{}

func requestWithRoutePlanEvent(r *http.Request, event recorder.RecordEvent) *http.Request {
	if r == nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), routePlanEventContextKey{}, event))
}

func routePlanEventFromContext(ctx context.Context) (recorder.RecordEvent, bool) {
	if ctx == nil {
		return recorder.RecordEvent{}, false
	}
	event, ok := ctx.Value(routePlanEventContextKey{}).(recorder.RecordEvent)
	return event, ok
}

func routePlanEventForSelection(r *http.Request, selection *router.Selection, eventTime time.Time, policy string, strategy string) recorder.RecordEvent {
	attrs := map[string]interface{}{
		"client_entrypoint": clientEntrypoint(r),
		"execution_mode":    "proxy_pass",
		"routing_policy":    policy,
	}
	if strategy != "" {
		attrs["strategy"] = strategy
	}
	if selection != nil {
		attrs["requested_model"] = selection.Request.ModelName
		attrs["upstream_model"] = upstreamModelForSelection(selection)
		attrs["selected_route_target_id"] = selection.Credential.RouteTargetID
		attrs["selected_channel_id"] = selection.Credential.ChannelID
		attrs["routing_score"] = selection.Score
		attrs["candidate_count"] = selection.CandidateCount
		if selection.Target != nil {
			attrs["selected_upstream_id"] = selection.Target.ID
			attrs["upstream_endpoint"] = redaction.DisplayURL(selection.Target.Upstream.BaseURL)
			if selection.Target.Upstream.APIType != "" {
				attrs["api_type"] = selection.Target.Upstream.APIType
			}
			if selection.Target.Upstream.Mode != "" {
				attrs["mode"] = selection.Target.Upstream.Mode
			}
		}
		if selection.Decision != nil {
			attrs["candidate_summary"] = routePlanCandidateSummary(selection.Decision.Candidates)
			if selection.Decision.PriorityMode != "" {
				attrs["priority_mode"] = selection.Decision.PriorityMode
			}
			attrs["selected_tier"] = selection.Decision.SelectedTier
		}
	}
	return recorder.RecordEvent{Type: "routing.route_plan", Time: eventTime, Attributes: attrs}
}

func routePlanEventForDecision(r *http.Request, bodyBytes []byte, decision *router.DecisionTrace, eventTime time.Time, policy string, failureReason string) recorder.RecordEvent {
	attrs := map[string]interface{}{
		"client_entrypoint": clientEntrypoint(r),
		"execution_mode":    "proxy_pass",
		"routing_policy":    policy,
		"requested_model":   requestModelFromBody(r, bodyBytes),
	}
	if decision != nil {
		attrs["requested_model"] = decision.ModelName
		attrs["upstream_model"] = decision.ModelName
		attrs["upstream_endpoint"] = decision.Endpoint
		attrs["candidate_summary"] = routePlanCandidateSummary(decision.Candidates)
		if decision.PriorityMode != "" {
			attrs["priority_mode"] = decision.PriorityMode
		}
		attrs["selected_tier"] = decision.SelectedTier
		if failureReason == "" {
			failureReason = decision.FailureReason
		}
	}
	if failureReason != "" {
		attrs["failure_reason"] = failureReason
	}
	return recorder.RecordEvent{Type: "routing.route_plan", Time: eventTime, Attributes: attrs}
}

func routePlanEventForLocalResponsesEntry(r *http.Request, bodyBytes []byte, decision responsesRouteDecision, policy string, eventTime time.Time) recorder.RecordEvent {
	attrs := map[string]interface{}{
		"client_entrypoint": clientEntrypoint(r),
		"execution_mode":    "responses_server",
		"requested_model":   requestModelFromBody(r, bodyBytes),
		"upstream_model":    requestModelFromBody(r, bodyBytes),
		"upstream_endpoint": "/v1/responses",
		"strategy":          string(decision.strategy),
		"routing_policy":    policy,
		"local_available":   decision.localAvailable,
		"native_available":  decision.nativeAvailable,
		"native_present":    decision.nativePresent,
	}
	if decision.rejectReason != "" {
		attrs["failure_reason"] = decision.rejectReason
	}
	return recorder.RecordEvent{Type: "routing.route_plan", Time: eventTime, Attributes: attrs}
}

func upstreamModelForSelection(selection *router.Selection) string {
	if selection == nil {
		return ""
	}
	requestedModel := strings.TrimSpace(selection.Request.ModelName)
	if selection.Target != nil {
		if upstreamModel := selection.Target.ResolveModelAliasForProtocol(requestedModel, string(selection.Request.Protocol)); upstreamModel != "" {
			return upstreamModel
		}
	}
	return requestedModel
}

func routePlanCandidateSummary(candidates []router.CandidateDecision) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(candidates))
	for _, candidate := range candidates {
		attrs := map[string]interface{}{
			"id":             candidate.ID,
			"selectable":     candidate.Selectable,
			"supports_path":  candidate.SupportsPath,
			"supports_model": candidate.SupportsModel,
		}
		if candidate.RouteTargetID != "" {
			attrs["route_target_id"] = candidate.RouteTargetID
		}
		if candidate.ChannelID != "" {
			attrs["channel_id"] = candidate.ChannelID
		}
		if candidate.FilterReason != "" {
			attrs["filter_reason"] = candidate.FilterReason
		}
		if candidate.APIType != "" {
			attrs["api_type"] = candidate.APIType
		}
		if candidate.Mode != "" {
			attrs["mode"] = candidate.Mode
		}
		out = append(out, attrs)
	}
	return out
}

func clientEntrypoint(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	return llm.NormalizeEndpoint(r.URL.Path)
}

func requestModelFromBody(r *http.Request, bodyBytes []byte) string {
	// Share the router's effective-model resolution (path-carried Gemini/Vertex
	// model first, then the body `model`) so route-plan events, the local
	// Responses entry model and token authorization all name the same model.
	path := ""
	if r != nil && r.URL != nil {
		path = r.URL.Path
	}
	return strings.TrimSpace(router.ResolveRequestModelForRequest(r, path, bodyBytes).Model)
}

// recordWireModel resolves the model a recording should name without making the
// recorder decode the request body again. It reuses the request-scoped envelope
// parse; a body with duplicate/case-variant model keys is left empty so the
// recorder keeps its historical adapter fallback (the same body would otherwise
// name a different model on the success and failure paths).
func recordWireModel(r *http.Request, bodyBytes []byte) string {
	path := ""
	if r != nil && r.URL != nil {
		path = r.URL.Path
	}
	resolution := router.ResolveRequestModelForRequest(r, path, bodyBytes)
	if resolution.ModelKeysAmbiguous {
		return ""
	}
	return strings.TrimSpace(resolution.Model)
}

func hasRoutePlanEvent(events []recorder.RecordEvent) bool {
	for _, event := range events {
		if event.Type == "routing.route_plan" {
			return true
		}
	}
	return false
}

func routingOutcomeEvent(selection *router.Selection, statusCode int, duration time.Duration, errText string) recorder.RecordEvent {
	attrs := map[string]interface{}{
		"status_code": statusCode,
		"duration_ms": duration.Milliseconds(),
	}
	if selection != nil && selection.Target != nil {
		attrs["upstream_id"] = selection.Target.ID
		attrs["model"] = selection.Request.ModelName
		addCredentialAttrs(attrs, selection.Credential)
	}
	if errText != "" {
		attrs["error"] = redaction.MetadataText(errText)
	}
	return recorder.RecordEvent{
		Type:       "routing.outcome",
		Time:       time.Now().UTC(),
		Attributes: attrs,
	}
}

func candidateEventAttributes(candidates []router.CandidateDecision) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(candidates))
	for _, candidate := range candidates {
		attrs := map[string]interface{}{
			"id":              candidate.ID,
			"provider_preset": candidate.ProviderPreset,
			"api_type":        candidate.APIType,
			"priority":        candidate.Priority,
			"weight":          candidate.Weight,
			"health_state":    candidate.HealthState,
			"supports_path":   candidate.SupportsPath,
			"supports_model":  candidate.SupportsModel,
			"selectable":      candidate.Selectable,
		}
		if candidate.BaseURL != "" {
			attrs["base_url"] = redaction.DisplayURL(candidate.BaseURL)
		}
		if candidate.Mode != "" {
			attrs["mode"] = candidate.Mode
		}
		addCredentialAttrs(attrs, router.CredentialDecisionInfo{
			RouteTargetID:  candidate.RouteTargetID,
			ChannelID:      candidate.ChannelID,
			CredentialID:   candidate.CredentialID,
			CredentialHint: candidate.CredentialHint,
		})
		if candidate.CredentialHealthState != "" {
			attrs["credential_health_state"] = candidate.CredentialHealthState
		}
		if candidate.CredentialSelectable != nil {
			attrs["credential_selectable"] = *candidate.CredentialSelectable
		}
		if candidate.CredentialFilterReason != "" {
			attrs["credential_filter_reason"] = candidate.CredentialFilterReason
		}
		if candidate.Excluded {
			attrs["excluded"] = true
		}
		if candidate.FilterReason != "" {
			attrs["filter_reason"] = candidate.FilterReason
		}
		out = append(out, attrs)
	}
	return out
}

func addCredentialAttrs(attrs map[string]interface{}, info router.CredentialDecisionInfo) {
	if attrs == nil {
		return
	}
	if info.RouteTargetID != "" {
		attrs["route_target_id"] = info.RouteTargetID
	}
	if info.ChannelID != "" {
		attrs["channel_id"] = info.ChannelID
	}
	if info.CredentialID != "" {
		attrs["credential_id"] = info.CredentialID
	}
	if hint := redaction.SafeCredentialHint(info.CredentialHint); hint != "" {
		attrs["credential_hint"] = hint
	}
}

// addAttemptedTargetAttrs names the upstream target a failed request was
// dispatched to, plus the channel/route-target/credential it belongs to. It is
// the failure-side counterpart of the routing.selected event attributes, so a
// routing.failure event still says "this is the channel that returned 404".
func addAttemptedTargetAttrs(attrs map[string]interface{}, selection *router.Selection) {
	if attrs == nil || selection == nil {
		return
	}
	info := selection.Credential
	if target := selection.Target; target != nil {
		if target.ID != "" {
			attrs["upstream_id"] = target.ID
		}
		if info.RouteTargetID == "" {
			info.RouteTargetID = target.RouteTargetID
		}
		if info.ChannelID == "" {
			info.ChannelID = target.ChannelID
		}
		if info.CredentialID == "" {
			info.CredentialID = target.CredentialID
		}
	}
	addCredentialAttrs(attrs, info)
}

func selectableCandidateIDs(candidates []router.CandidateDecision) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Selectable {
			out = append(out, candidate.ID)
		}
	}
	return out
}

func filteredCandidateCount(candidates []router.CandidateDecision) int {
	count := 0
	for _, candidate := range candidates {
		if !candidate.Selectable {
			count++
		}
	}
	return count
}

func tryAcquireRetryWaitSlot() bool {
	select {
	case upstreamRetryWaitSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func releaseRetryWaitSlot() {
	select {
	case <-upstreamRetryWaitSlots:
	default:
	}
}

// sendUpstreamRequest prepares a request targeting the given upstream and executes it.
// It creates a fresh outgoing request (not cloning the original, because http.Request.Clone
// discards the Body), applies the director logic (URL rewrite, auth headers), and returns
// the upstream response. The caller is responsible for closing resp.Body.
// sendUpstreamRequestWithPath sends a request with an explicit upstream path,
// used when protocol conversion rewrote the request for a different protocol
// surface. The client query string is not carried over
// for converted requests: query options belong to the client protocol.
// An empty pathOverride preserves the passthrough behaviour exactly.
// conv, when non-nil, carries the target protocol so protocol-scoped
// headers can be fixed up (Anthropic version/beta, Gemini API key).
func (h *Handler) sendUpstreamRequestWithPath(original *http.Request, target *router.Target, bodyBytes []byte, pathOverride string, conv *protocolConversion) (*http.Response, error) {
	clientPath := original.URL.Path
	if original.URL.RawQuery != "" {
		clientPath += "?" + original.URL.RawQuery
	}
	if pathOverride != "" {
		clientPath = pathOverride
	}

	var (
		fullURL string
		err     error
	)
	if conv != nil {
		fullURL, err = target.Upstream.BuildURLForProtocol(string(conv.upstreamProtocol), clientPath)
	} else {
		fullURL, err = target.Upstream.BuildURL(clientPath)
	}
	if err != nil {
		return nil, fmt.Errorf("build target URL: %w", err)
	}

	var body io.Reader
	if bodyBytes != nil {
		body = bytes.NewReader(bodyBytes)
	}
	// Inherit the caller's context so that a cancelled or timed-out client
	// request also cancels the upstream call. Using context.Background() here
	// detached the two: an SDK timeout, a browser disconnect or a proxy-level
	// server timeout left the outbound request running, pinning a handler
	// goroutine, an upstream connection and the upstream's own token spend until
	// the upstream chose to finish on its own.
	outreq, err := http.NewRequestWithContext(netproxy.WithResolver(original.Context(), target.Upstream.Proxy), original.Method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("create outbound request: %w", err)
	}

	// Copy the client's end-to-end headers and rewrite X-Forwarded-For. The
	// connection-scoped fields (Proxy-Authorization included) are dropped here;
	// see applyForwardingHeaders.
	applyForwardingHeaders(outreq, original)
	if conv != nil && pathOverride != "" {
		gateway.ApplyConvertedHeaders(outreq, original, conv.upstreamProtocol)
	}

	target.Upstream.ApplyAuthHeaders(outreq.Header)
	// OpenCode's gateway routes and prompt-caches by x-opencode-session and
	// refuses a request without it, so the header is derived per request after
	// auth (a channel-level static value still wins when one is configured).
	target.Upstream.ApplyOpenCodeHeaders(outreq.Header, bodyBytes)
	outreq.Header.Set("Accept-Encoding", "identity")

	if bodyBytes != nil {
		outreq.ContentLength = int64(len(bodyBytes))
	}

	return h.transport.RoundTrip(outreq)
}

// writeUpstreamResponse writes a successful upstream response to the client response writer,
// recording metrics and usage along the way (equivalent to the old ModifyResponse + defer block).
func (h *Handler) writeUpstreamResponse(
	irw *InstrumentedResponseWriter,
	resp *http.Response,
	logInfo *recorder.LogInfo,
	selection *router.Selection,
	start time.Time,
	originalReq *http.Request,
	retryEvents []recorder.RecordEvent,
	requestError bool,
) {
	logInfo.AddEvents(retryEvents...)

	isStream := llm.DetectStreamingResponse(resp.Header)

	// Write separator and response header to log file. A failed write makes the
	// record structurally unreadable, so the incomplete cassette is closed and
	// removed instead of being indexed. The response is still delivered to the
	// client below: a local recording failure must not alter the wire response.
	headerBuf := bytes.NewBufferString(fmt.Sprintf("%s %s\r\n", resp.Proto, resp.Status))
	resp.Header.Write(headerBuf)
	headerBuf.WriteString("\r\n")
	logInfo.Header.Layout.IsStream = isStream
	if logInfo.File != nil {
		if _, err := responseCassetteWrite(logInfo.File, []byte("\n")); err != nil {
			logInfo.Header.Meta.Error = "failed to write response separator to cassette: " + err.Error()
			abortRecordingWrite(h.recorder, logInfo, "write response separator to cassette", err)
		} else {
			n, headerErr := responseCassetteWrite(logInfo.File, headerBuf.Bytes())
			logInfo.Header.Layout.ResHeaderLen = int64(n)
			if headerErr != nil {
				logInfo.Header.Meta.Error = "failed to write response header to cassette: " + headerErr.Error()
				abortRecordingWrite(h.recorder, logInfo, "write response header to cassette", headerErr)
			}
		}
	}

	// Wrap response body with UsageSniffer. The restorer goes underneath the
	// sniffer rather than around it: UsageSniffer writes the bytes it read into
	// the cassette, so a restorer wrapped on the outside would leave stand-ins in
	// the recorded response while the client saw the real values.
	vault := h.secretVault
	if requestError {
		vault = nil
	}
	pipelineEvents := &logInfo.Events
	if !logInfo.CollectEvents() {
		pipelineEvents = nil
	}
	responsePipeline := gateway.NewResponsePipeline(gateway.ResponsePipelineOptions{
		Upstream:    resp.Body,
		Vault:       vault,
		File:        responseCassetteBody(h.recorder, logInfo, "write response body to cassette"),
		Count:       &logInfo.Header.Layout.ResBodyLen,
		Usage:       &logInfo.Usage,
		RecordUsage: &logInfo.Header.Usage,
		Pipeline: llm.NewResponsePipelineWithOptions(
			logInfo.Header.Meta.Provider, logInfo.Header.Meta.Endpoint, isStream,
			llm.ResponsePipelineOptions{SkipEvents: !logInfo.CollectEvents()},
		),
		Events: pipelineEvents,
	})
	resp.Body = responsePipeline.Reader()

	// Copy response headers to client.
	for key, vals := range resp.Header {
		for _, val := range vals {
			irw.Header().Add(key, val)
		}
	}

	// Write status code then body. A streamed response, and any response whose length is
	// not known in advance, is flushed after every write so each event reaches the client
	// as the upstream produces it - the same rule httputil.ReverseProxy applies when it
	// owns the copy.
	irw.WriteHeader(resp.StatusCode)
	var bodyWriter io.Writer = irw
	if isStream || resp.ContentLength < 0 {
		bodyWriter = flushAfterWrite{w: irw}
	}
	if _, err := io.Copy(bodyWriter, resp.Body); err != nil && err != io.EOF {
		switch {
		case errors.Is(err, context.Canceled) || originalReq.Context().Err() != nil:
			// The client went away. The cassette is a prefix by definition, and
			// saying so is what keeps it from reading as a complete exchange.
			logInfo.Header.Meta.Error = "client disconnected before the response completed"
		default:
			logInfo.Header.Meta.Error = "failed to copy response body: " + err.Error()
		}
	}
	// Close the sniffer so Finalize() runs before we call UpdateLogFile.
	resp.Body.Close()

	// The response body was written by a bounded background goroutine. Wait for
	// it before finalizing so a body write failure is classified (and the
	// partial cassette discarded) instead of indexing a short body; the disk
	// writes themselves overlapped the client stream.
	bodyWriteErr := responsePipeline.WriteError()
	if bodyWriteErr == nil {
		bodyWriteErr = h.recorder.WaitBodyWriter(logInfo)
	}
	if bodyWriteErr != nil {
		// A cassette write failure is not an upstream read failure or a client
		// disconnect: only this case must discard the incomplete recording.
		if logInfo.Header.Meta.Error == "" {
			logInfo.Header.Meta.Error = "failed to write response body to cassette: " + bodyWriteErr.Error()
		}
		abortRecordingWrite(h.recorder, logInfo, "write response body to cassette", bodyWriteErr)
	}
	if restored := responsePipeline.Restored(); restored > 0 && logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, secretRestoredEvent(restored, start))
	}

	// Finalize metrics and log (equivalent to old defer block).
	duration := time.Since(start)
	code, written, ttft := irw.GetMetrics()
	if logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, routingOutcomeEvent(selection, code, duration, logInfo.Header.Meta.Error))
	}

	logInfo.Header.Meta.DurationMs = duration.Milliseconds()
	logInfo.Header.Meta.StatusCode = code
	logInfo.Header.Meta.ContentLength = written
	logInfo.Header.Meta.TTFTMs = ttft

	if logInfo.File != nil {
		if uErr := h.recorder.SubmitLogFile(logInfo); uErr != nil {
			slog.Error("Failed to update log file", "path", logInfo.Path, "err", uErr)
		}
	}
	h.router.Complete(selection, router.Outcome{
		Success:        code >= 200 && code < 300 && logInfo.Header.Meta.Error == "",
		ClientCanceled: originalReq.Context().Err() != nil,
		RequestError:   requestError,
		StatusCode:     code,
		DurationMs:     float64(duration.Milliseconds()),
		TTFTMs:         float64(ttft),
		Stream:         logInfo.Header.Layout.IsStream || selection.Request.Stream,
	})

	slog.Info("Request completed",
		"request_id", logInfo.Header.Meta.RequestID,
		"model", logInfo.Header.Meta.Model,
		"endpoint", logInfo.Header.Meta.Endpoint,
		"selected_upstream_id", logInfo.Header.Meta.SelectedUpstreamID,
		"status", code,
		"duration_ms", logInfo.Header.Meta.DurationMs,
		"ttft_ms", logInfo.Header.Meta.TTFTMs,
		"stream", logInfo.Header.Layout.IsStream || selection.Request.Stream,
		"content_length", written,
		"tokens_total", logInfo.Header.Usage.TotalTokens,
	)
}

func (h *Handler) shouldSynthesizeAnthropicCountTokens(r *http.Request, selectErr error, upstreamStatus int) bool {
	if r == nil || r.Method != http.MethodPost || llm.NormalizeEndpoint(r.URL.Path) != "/v1/messages/count_tokens" {
		return false
	}
	if selectErr != nil {
		return router.SelectionFailureReason(selectErr) == router.SelectionFailureNoSupportingTarget
	}
	return upstreamStatus == http.StatusNotFound
}

func (h *Handler) writeSyntheticAnthropicCountTokens(
	irw *InstrumentedResponseWriter,
	r *http.Request,
	start time.Time,
	bodyBytes []byte,
	selection *router.Selection,
	selectErr error,
	retryEvents []recorder.RecordEvent,
) {
	if h == nil || h.recorder == nil {
		writeProxyError(irw, r, http.StatusInternalServerError, "internal_error", "count_tokens recording unavailable")
		return
	}

	inputTokens := estimateAnthropicCountTokensInput(bodyBytes)
	responseBody, err := json.Marshal(map[string]int{"input_tokens": inputTokens})
	if err != nil {
		writeProxyError(irw, r, http.StatusInternalServerError, "internal_error", "failed to build count_tokens response")
		return
	}
	responseBody = append(responseBody, '\n')

	opts := recorder.PrepareOptions{
		RoutingPolicy:   h.routerPolicy(),
		MinimalCassette: h.cfg.Trace.MinimalCassette,
		WireModel:       recordWireModel(r, bodyBytes),
	}
	if selection != nil && selection.Target != nil {
		opts.SiteURL = selection.Target.Upstream.BaseURL
		opts.SelectedUpstreamID = selection.Target.ID
		opts.SelectedUpstreamProviderPreset = selection.Target.Upstream.ProviderPreset
		opts.RoutingScore = selection.Score
		opts.RoutingCandidateCount = selection.CandidateCount
	}
	if selectErr != nil {
		opts.RoutingFailureReason = router.SelectionFailureReason(selectErr)
	}
	logInfo, err := h.recorder.PrepareLogFileWithOptionsAndBody(r, opts, bodyBytes)
	if err != nil {
		slog.Error("Failed to prepare synthetic count_tokens log file", "err", err)
		h.recordRecordingPrepareFailure(r, "synthetic_count_tokens", err)
		writeProxyError(irw, r, http.StatusInternalServerError, "internal_error", "failed to record count_tokens response")
		return
	}

	headerBuf := bytes.NewBufferString("HTTP/1.1 200 OK\r\n")
	headerBuf.WriteString("Content-Type: application/json\r\n")
	fmt.Fprintf(headerBuf, "Content-Length: %d\r\n", len(responseBody))
	headerBuf.WriteString("\r\n")

	if _, err := responseCassetteWrite(logInfo.File, []byte("\n")); err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write synthetic count_tokens response separator", err)
		writeProxyError(irw, r, http.StatusInternalServerError, "internal_error", "failed to record count_tokens response")
		return
	}
	nHead, err := responseCassetteWrite(logInfo.File, headerBuf.Bytes())
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write synthetic count_tokens response header", err)
		writeProxyError(irw, r, http.StatusInternalServerError, "internal_error", "failed to record count_tokens response")
		return
	}
	nBody, err := responseCassetteWrite(logInfo.File, responseBody)
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write synthetic count_tokens response body", err)
		writeProxyError(irw, r, http.StatusInternalServerError, "internal_error", "failed to record count_tokens response")
		return
	}

	irw.Header().Set("Content-Type", "application/json")
	irw.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))
	irw.WriteHeader(http.StatusOK)
	_, _ = irw.Write(responseBody)

	duration := time.Since(start)
	code, written, ttft := irw.GetMetrics()
	logInfo.Header.Meta.StatusCode = code
	logInfo.Header.Meta.DurationMs = duration.Milliseconds()
	logInfo.Header.Meta.ContentLength = written
	logInfo.Header.Meta.TTFTMs = ttft
	logInfo.Header.Layout.ResHeaderLen = int64(nHead)
	logInfo.Header.Layout.ResBodyLen = int64(nBody)
	logInfo.Header.Usage.PromptTokens = inputTokens
	logInfo.Header.Usage.TotalTokens = inputTokens
	if selection != nil {
		applyDecisionRoutingDetail(&logInfo.Header.Meta, selection.Decision)
	}
	if selectErr != nil {
		applyDecisionRoutingDetail(&logInfo.Header.Meta, router.SelectionDecision(selectErr))
	}
	if logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, retryEvents...)
		if selection != nil && selection.Decision != nil {
			logInfo.Events = append(logInfo.Events, routingDecisionEvents(selection.Decision, start)...)
		}
		if selectErr != nil {
			if decision := router.SelectionDecision(selectErr); decision != nil {
				logInfo.Events = append(logInfo.Events, routingDecisionEvents(decision, start)...)
			}
		}
		logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
			Type:    "count_tokens.synthetic",
			Time:    time.Now().UTC(),
			Message: "synthetic Anthropic count_tokens response",
			Attributes: map[string]interface{}{
				"input_tokens": inputTokens,
				"reason":       syntheticCountTokensReason(selectErr, retryEvents),
			},
		})
		if selection != nil {
			logInfo.Events = append(logInfo.Events, routingOutcomeEvent(selection, code, duration, ""))
		}
	}

	if err := h.recorder.SubmitLogFile(logInfo); err != nil {
		slog.Error("Failed to update synthetic count_tokens log file", "path", logInfo.Path, "err", err)
	}

	slog.Info("Synthetic count_tokens response completed",
		"model", logInfo.Header.Meta.Model,
		"tokens_input", inputTokens,
	)
}

func syntheticCountTokensReason(selectErr error, retryEvents []recorder.RecordEvent) string {
	if selectErr != nil {
		return router.SelectionFailureReason(selectErr)
	}
	if len(retryEvents) > 0 {
		return "upstream_404"
	}
	return "fallback"
}

// estimateAnthropicCountTokensInput synthesizes the input-token count for
// /v1/messages/count_tokens when no upstream serves the endpoint. The body is
// parsed once: the same decoded value yields both the canonical re-encoded
// length and the structural overhead. Only a body the generic decoder rejects
// (for example a number that overflows float64, which the raw-map decode still
// accepts) falls back to the second, raw-map parse.
func estimateAnthropicCountTokensInput(body []byte) int {
	if len(body) == 0 {
		return 1
	}
	canonicalLen := len(body)
	var overhead int
	var payload any
	if err := json.Unmarshal(body, &payload); err == nil {
		if encoded, marshalErr := json.Marshal(payload); marshalErr == nil && len(encoded) > 0 {
			canonicalLen = len(encoded)
		}
		overhead = anthropicCountTokensOverheadFromPayload(payload)
	} else {
		overhead = anthropicCountTokensStructuralOverhead(body)
	}
	estimated := (canonicalLen + 3) / 4
	if estimated < 1 {
		return 1
	}
	return estimated + overhead
}

// anthropicCountTokensOverheadFromPayload derives the structural overhead from
// the already-decoded body, matching anthropicCountTokensStructuralOverhead
// byte for byte: a present key always carried a non-empty RawMessage, a null
// `messages` decodes to a nil slice (zero extra), and a non-array `messages`
// failed the []RawMessage decode exactly when the []any assertion fails here.
// A payload that is not a JSON object (including null) keeps the base overhead,
// which is what the raw-map decode produced for both its failure and its nil
// map success.
func anthropicCountTokensOverheadFromPayload(payload any) int {
	object, ok := payload.(map[string]any)
	if !ok {
		return 8
	}
	overhead := 8
	if _, ok := object["system"]; ok {
		overhead += 4
	}
	if _, ok := object["tools"]; ok {
		overhead += 8
	}
	if messages, ok := object["messages"].([]any); ok {
		overhead += len(messages) * 4
	}
	return overhead
}

// anthropicCountTokensStructuralOverhead is the raw-map fallback for bodies the
// generic any-decoder rejects; the fast path reads the overhead from the single
// decoded payload instead.
func anthropicCountTokensStructuralOverhead(body []byte) int {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return 8
	}
	overhead := 8
	if raw := payload["system"]; len(raw) > 0 {
		overhead += 4
	}
	if raw := payload["tools"]; len(raw) > 0 {
		overhead += 8
	}
	if raw := payload["messages"]; len(raw) > 0 {
		var messages []json.RawMessage
		if err := json.Unmarshal(raw, &messages); err == nil {
			overhead += len(messages) * 4
		}
	}
	return overhead
}

// closeLogFile closes and removes the log file for a failed attempt so stale
// recordings from retried targets do not interfere with later lookup.
// StartFinalizeWorkers turns on the background finalize queue. A handler that
// never calls it finalises every recording inline, which is what the tests and
// every short-lived caller want: nothing is queued behind a worker they would
// have to wait for.
func (h *Handler) StartFinalizeWorkers() {
	if h == nil || h.recorder == nil {
		return
	}
	h.recorder.StartFinalizeWorkers()
}

// SetEventBus wires the durable event bus into the recorder so completed
// recordings publish mask.audit events instead of writing the credential mask
// audit rows from the finalize worker. Without a bus the recorder keeps using
// its in-process audit queue.
func (h *Handler) SetEventBus(bus queue.EventBus) {
	if h == nil || h.recorder == nil {
		return
	}
	h.recorder.SetEventBus(bus)
}

// ConsumeMaskAuditEvents runs the mask-audit-writers consumer group for this
// process, writing credential_mask_audits rows from published mask.audit
// events. It blocks until ctx is cancelled or the subscription fails, and is a
// no-op when no event bus is configured.
func (h *Handler) ConsumeMaskAuditEvents(ctx context.Context, logger *slog.Logger) error {
	if h == nil || h.recorder == nil {
		return nil
	}
	return h.recorder.ConsumeMaskAuditEvents(ctx, logger)
}

// RunMaskAuditPendingWorker drains the durable credential-mask audit pending
// ledger until ctx is cancelled. The pending rows are committed with each
// trace index, so this worker repairs audits whose mask.audit event was lost,
// expired or exhausted its delivery budget; the event consumer remains the
// low-latency path.
func (h *Handler) RunMaskAuditPendingWorker(ctx context.Context, logger *slog.Logger) error {
	if h == nil || h.recorder == nil {
		return nil
	}
	return h.recorder.RunMaskAuditPendingWorker(ctx, logger)
}

// FinalizeRecordings waits for the background finalize queue to drain. The
// server calls it during shutdown, after the HTTP servers stopped accepting
// requests and before the store is closed, because finalising a recording writes
// its trace index row and enqueues its parse job.
func (h *Handler) FinalizeRecordings(ctx context.Context) error {
	if h == nil || h.recorder == nil {
		return nil
	}
	return h.recorder.Close(ctx)
}

// SecretVault returns the process-wide credential vault, or nil when secret
// masking is off. The Monitor uses it to list and prune the live mapping store
// without opening the bbolt file a second time, which bbolt would refuse while
// this process holds it.
func (h *Handler) SecretVault() *secretmask.Vault {
	if h == nil {
		return nil
	}
	return h.secretVault
}

// Close releases the handler's process-wide resources. Today that is the secret
// mapping store, whose pending appends must be flushed before the process exits
// or the next start renders a different fake for a value the model already saw.
// Call it after the HTTP servers have stopped and recordings have been
// finalised. It is safe to call on a handler whose masking is off.
func (h *Handler) Close() error {
	if h == nil || h.secretVault == nil {
		return nil
	}
	return h.secretVault.Close()
}

// FinalizeStats reports how the finalize queue has been used.
func (h *Handler) FinalizeStats() recorder.FinalizeStats {
	if h == nil || h.recorder == nil {
		return recorder.FinalizeStats{}
	}
	return h.recorder.FinalizeStats()
}

func (h *Handler) closeLogFile(logInfo *recorder.LogInfo) {
	if logInfo == nil {
		return
	}
	// Stop any background body writer before closing and removing the file.
	h.recorder.AbortBodyWriter(logInfo)
	if logInfo.File == nil {
		return
	}
	_ = logInfo.File.Close()
	if logInfo.Path != "" {
		if err := os.Remove(logInfo.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("Failed to remove a discarded retry cassette", "path", logInfo.Path, "err", err)
		}
	}
}

// isRetryableStatus returns true for HTTP status codes that indicate the upstream may be
// temporarily unable to serve this specific model but another upstream might succeed.
func isRetryableStatus(code int) bool {
	switch code {
	case http.StatusNotFound: // 404 — model not available on this upstream
		return true
	case http.StatusPaymentRequired: // 402 — the channel is out of balance/quota
		// The account behind this channel cannot pay for the request, but the
		// same model is usually served by another channel. This is a per-channel
		// failure, not a client error, so it must fail over instead of being
		// passed through. It is deliberately not transient: the balance does not
		// recover within the retry budget, so the retry round ends after every
		// candidate has been tried once.
		return true
	case http.StatusTooManyRequests: // 429 — rate limited on this upstream
		return true
	case http.StatusInternalServerError, // 500
		http.StatusBadGateway,         // 502
		http.StatusServiceUnavailable, // 503
		http.StatusGatewayTimeout:     // 504
		return true
	default:
		return code >= http.StatusInternalServerError
	}
}

func isTransientRetryStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusRequestTimeout,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return code >= http.StatusInternalServerError
	}
}

func isOpenAIModelDetailRequest(r *http.Request) bool {
	if r == nil || r.Method != http.MethodGet {
		return false
	}
	// `/v1/models/{model}:generateContent` is an operation on one model, not a
	// retrieve-model call, so an action suffix disqualifies the detail view.
	if modelsPathHasAction(pathClean(r.URL.Path)) {
		return false
	}
	model := llm.ModelFromPath(r.URL.Path)
	return strings.HasPrefix(pathClean(r.URL.Path), "/v1/models/") && model != ""
}

// modelsPathHasAction reports whether a models path carries a `:action` suffix.
func modelsPathHasAction(cleanPath string) bool {
	idx := strings.LastIndex(cleanPath, ":")
	return idx >= 0 && idx < len(cleanPath)-1 && !strings.Contains(cleanPath[idx+1:], "/")
}

// modelDetailKnown reports whether the detail view has anything to say about a model: the proxy can
// route it, or the model registry has metadata for it. The routable check is case-insensitive, like
// every other model lookup in the router, and the registry check is the same exact lookup
// newAggregatedModelListEntry uses to enrich the entry, so "known" means "the answer is meaningful"
// rather than "the request parsed".
func (h *Handler) modelDetailKnown(model string) bool {
	key := strings.ToLower(strings.TrimSpace(model))
	if key == "" {
		return false
	}
	if modelMetadataKnown(model) {
		return true
	}
	if h == nil || h.router == nil {
		return false
	}
	for _, catalogued := range h.router.AggregatedModels() {
		if strings.ToLower(strings.TrimSpace(catalogued)) == key {
			return true
		}
	}
	return false
}

func isOllamaShowRequest(r *http.Request) bool {
	if r == nil || r.Method != http.MethodPost {
		return false
	}
	return llm.NormalizeEndpoint(r.URL.Path) == "/api/show"
}

func pathClean(rawPath string) string {
	clean := path.Clean(rawPath)
	if clean == "." {
		return "/"
	}
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	return clean
}

func (h *Handler) serveOpenAIModelDetail(w http.ResponseWriter, r *http.Request, start time.Time) {
	model := llm.ModelFromPath(r.URL.Path)
	if principal, ok := auth.PrincipalFromContext(r.Context()); ok && !h.tokenModelResolver().allows(principal, model) {
		writeTokenModelDenied(w, r, model)
		return
	}
	if !h.modelDetailKnown(model) {
		// Answering 200 with a synthesized object made a typo indistinguishable from a real model,
		// and the OpenAI clients treat an unknown id as 404 model_not_found, so the detail view
		// refuses ids this deployment knows nothing about.
		writeProxyError(w, r, http.StatusNotFound, "model_not_found", fmt.Sprintf("model %q is not known to this proxy; GET /v1/models lists the models it can route", model))
		return
	}
	body, err := json.Marshal(newAggregatedModelListEntry(model))
	if err != nil {
		writeProxyError(w, r, http.StatusInternalServerError, "internal_error", "failed to marshal model detail")
		return
	}
	var events []recorder.RecordEvent
	if h.collectEvents() {
		events = []recorder.RecordEvent{{
			Type: "routing.model_detail",
			Time: start,
			Attributes: map[string]interface{}{
				"endpoint": "/v1/models",
				"model":    model,
			},
		}}
	}
	h.serveSyntheticModelJSON(w, r, start, body, "/v1/models", nil, events)
}

func (h *Handler) serveOllamaShow(w http.ResponseWriter, r *http.Request, start time.Time) {
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(bodyBytes))

	var payload ollamaShowRequest
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		writeProxyError(w, r, http.StatusBadRequest, "invalid_request_body", "invalid JSON body")
		return
	}
	if router.ResolveRequestModel(r.URL.Path, bodyBytes).ModelKeysAmbiguous {
		writeProxyError(w, r, http.StatusBadRequest, "invalid_request_body",
			"request body defines multiple model keys; send exactly one model")
		return
	}
	model := payload.modelName()
	if model == "" {
		writeProxyError(w, r, http.StatusBadRequest, "missing_model", "missing model name")
		return
	}
	if principal, ok := auth.PrincipalFromContext(r.Context()); ok && !h.tokenModelResolver().allows(principal, model) {
		writeTokenModelDenied(w, r, model)
		return
	}
	if !h.modelDetailKnown(model) {
		// Same rule as GET /v1/models/{id}: Ollama answers 404 for a model it does not have, and a
		// synthesized manifest for a typo is indistinguishable from a real one. The error body stays
		// the `{"error": "<message>"}` string shape proxyErrorEnvelope gives this endpoint.
		writeProxyError(w, r, http.StatusNotFound, "model_not_found", fmt.Sprintf("model %q is not known to this proxy; GET /v1/models lists the models it can route", model))
		return
	}

	body, err := json.Marshal(newAggregatedModelListEntry(model))
	if err != nil {
		writeProxyError(w, r, http.StatusInternalServerError, "internal_error", "failed to marshal model detail")
		return
	}
	var events []recorder.RecordEvent
	if h.collectEvents() {
		events = []recorder.RecordEvent{{
			Type: "routing.model_show",
			Time: start,
			Attributes: map[string]interface{}{
				"endpoint": "/api/show",
				"model":    model,
			},
		}}
	}
	h.serveSyntheticModelJSON(w, r, start, body, "/api/show", bodyBytes, events)
}

func (h *Handler) serveAggregatedModelList(w http.ResponseWriter, r *http.Request, start time.Time) {
	var models []string
	if h != nil && h.router != nil {
		models = h.router.AggregatedModels()
	}
	if principal, ok := auth.PrincipalFromContext(r.Context()); ok {
		resolver := h.tokenModelResolver()
		filtered := make([]string, 0, len(models))
		for _, model := range models {
			// A listed model (including an alias name, which RuntimeTargets also
			// lists) is visible when the same rule used for requests permits it.
			if resolver.allows(principal, model) {
				filtered = append(filtered, model)
			}
		}
		models = filtered
	}
	payload := aggregatedModelListResponse{
		Object: "list",
		Data:   make([]aggregatedModelListEntry, 0, len(models)),
	}
	for _, model := range models {
		payload.Data = append(payload.Data, newAggregatedModelListEntry(model))
	}
	body, err := json.Marshal(payload)
	if err != nil {
		writeProxyError(w, r, http.StatusInternalServerError, "internal_error", "failed to marshal model list")
		return
	}
	var events []recorder.RecordEvent
	if h.collectEvents() {
		events = []recorder.RecordEvent{{
			Type: "routing.aggregate",
			Time: start,
			Attributes: map[string]interface{}{
				"endpoint":    "/v1/models",
				"model_count": len(models),
			},
		}}
	}
	h.serveSyntheticModelJSON(w, r, start, body, "/v1/models", nil, events)
}

func (h *Handler) serveSyntheticModelJSON(w http.ResponseWriter, r *http.Request, start time.Time, body []byte, endpoint string, requestBody []byte, events []recorder.RecordEvent) {
	if h == nil || h.recorder == nil {
		writeProxyError(w, r, http.StatusInternalServerError, "internal_error", "Internal Logging Error")
		return
	}

	logInfo, err := h.recorder.PrepareLogFileWithOptionsAndBody(r, recorder.PrepareOptions{
		RoutingPolicy:   h.routerPolicy(),
		MinimalCassette: h.cfg.Trace.MinimalCassette,
		WireModel:       recordWireModel(r, requestBody),
	}, requestBody)
	if err != nil {
		slog.Error("Failed to prepare synthetic model-info log file", "err", err)
		h.recordRecordingPrepareFailure(r, "synthetic_model_info", err)
		writeProxyError(w, r, http.StatusInternalServerError, "internal_error", "Internal Logging Error")
		return
	}
	logInfo.AddEvents(events...)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(body); err != nil {
		slog.Error("Failed to write synthetic model-info response", "err", err)
	}

	headerBuf := bytes.NewBufferString(fmt.Sprintf("HTTP/1.1 %d %s\r\n", http.StatusOK, http.StatusText(http.StatusOK)))
	headerBuf.WriteString("Content-Type: application/json\r\n")
	fmt.Fprintf(headerBuf, "Content-Length: %d\r\n", len(body))
	headerBuf.WriteString("\r\n")
	if _, err := responseCassetteWrite(logInfo.File, []byte("\n")); err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write synthetic model-info response separator", err)
		return
	}
	nHead, err := responseCassetteWrite(logInfo.File, headerBuf.Bytes())
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write synthetic model-info response header", err)
		return
	}
	nBody, err := responseCassetteWrite(logInfo.File, body)
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write synthetic model-info response body", err)
		return
	}

	logInfo.Header.Meta.DurationMs = time.Since(start).Milliseconds()
	logInfo.Header.Meta.StatusCode = http.StatusOK
	logInfo.Header.Meta.Endpoint = endpoint
	logInfo.Header.Meta.Operation = llm.OperationModels
	logInfo.Header.Meta.ContentLength = int64(len(body))
	logInfo.Header.Layout.ResHeaderLen = int64(nHead)
	logInfo.Header.Layout.ResBodyLen = int64(nBody)
	logInfo.Header.Layout.IsStream = false
	if err := h.recorder.SubmitLogFile(logInfo); err != nil {
		slog.Error("Failed to update synthetic model-info log file", "path", logInfo.Path, "err", err)
	}
}

func (h *Handler) routerPolicy() string {
	if h == nil {
		return ""
	}
	return routerPolicy(h.router)
}

// collectEvents reports whether prelude events for this handler's recordings are
// serialized. Minimal cassettes discard every event, so callers skip building
// them and mirror the index-relevant routing fields into the header directly.
func (h *Handler) collectEvents() bool {
	return h == nil || h.cfg == nil || !h.cfg.Trace.MinimalCassette
}

// appendRetryEvent appends a retry-pipeline event only when prelude events are
// being recorded. Minimal cassettes discard every event, so the map-heavy event
// builder is skipped rather than built and thrown away.
func (h *Handler) appendRetryEvent(events []recorder.RecordEvent, typ string, attempt int, delay time.Duration, upstreamID string, status int, reason string, wait bool) []recorder.RecordEvent {
	if !h.collectEvents() {
		return events
	}
	return append(events, retryEvent(typ, attempt, delay, upstreamID, status, reason, wait))
}

func routerPolicy(rtr *router.Router) string {
	if rtr == nil {
		return ""
	}
	return rtr.Policy()
}

func (h *Handler) recordSelectionFailureWithBody(r *http.Request, start time.Time, statusCode int, selectErr error, bodyBytes []byte, retryEvents []recorder.RecordEvent) {
	h.recordSelectionFailure(r, start, statusCode, selectErr, bodyBytes, retryEvents, nil)
}

// recordSelectionFailureWithSelection is the attribution-carrying form: the
// request did reach an upstream target, and that attempt has to survive into the
// failure log even though its own attempt cassette was deleted. Without it the
// failure row is written by recordSelectionFailureWithBody and names an empty
// selected_upstream_id/base_url/preset while the error message names a channel.
func (h *Handler) recordSelectionFailureWithSelection(r *http.Request, start time.Time, statusCode int, selectErr error, bodyBytes []byte, retryEvents []recorder.RecordEvent, selection *router.Selection) {
	h.recordSelectionFailure(r, start, statusCode, selectErr, bodyBytes, retryEvents, selection)
}

func (h *Handler) recordSelectionFailure(r *http.Request, start time.Time, statusCode int, selectErr error, bodyBytes []byte, retryEvents []recorder.RecordEvent, selection *router.Selection) {
	if h == nil || h.recorder == nil || r == nil {
		return
	}
	reason := router.SelectionFailureReason(selectErr)
	options := recorder.PrepareOptions{
		RoutingPolicy:        h.routerPolicy(),
		RoutingFailureReason: reason,
		WireModel:            recordWireModel(r, bodyBytes),
	}
	var attempted *router.Target
	if selection != nil {
		attempted = selection.Target
		options.RoutingScore = selection.Score
		options.RoutingCandidateCount = selection.CandidateCount
	}
	if attempted != nil {
		// SiteURL is stored as the redacted/display base URL by the recorder, so the
		// failure row keeps the same upstream identity a successful trace would.
		options.SiteURL = attempted.Upstream.BaseURL
		options.SelectedUpstreamID = attempted.ID
		options.SelectedUpstreamProviderPreset = attempted.Upstream.ProviderPreset
	}
	options.MinimalCassette = h.cfg.Trace.MinimalCassette
	logInfo, err := h.recorder.PrepareLogFileWithOptionsAndBody(r, options, bodyBytes)
	if err != nil {
		slog.Error("Failed to prepare selection-failure log file", "err", err)
		h.recordRecordingPrepareFailure(r, "selection_failure", err)
		return
	}

	body := proxyErrorEnvelope(r, statusCode, reason, selectErr.Error())
	headerBuf := bytes.NewBufferString(fmt.Sprintf("HTTP/1.1 %d %s\r\n", statusCode, http.StatusText(statusCode)))
	headerBuf.WriteString("Content-Type: " + proxyErrorContentType() + "\r\n")
	headerBuf.WriteString("X-Content-Type-Options: nosniff\r\n")
	headerBuf.WriteString("X-Trajecta-Error-Source: proxy\r\n")
	fmt.Fprintf(headerBuf, "Content-Length: %d\r\n", len(body))
	headerBuf.WriteString("\r\n")

	if _, err := responseCassetteWrite(logInfo.File, []byte("\n")); err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write selection-failure response separator", err)
		return
	}
	nHead, err := responseCassetteWrite(logInfo.File, headerBuf.Bytes())
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write selection-failure response header", err)
		return
	}
	nBody, err := responseCassetteWrite(logInfo.File, body)
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write selection-failure response body", err)
		return
	}

	logInfo.Header.Meta.Error = redaction.MetadataText(selectErr.Error())
	logInfo.Header.Meta.StatusCode = statusCode
	logInfo.Header.Meta.DurationMs = time.Since(start).Milliseconds()
	logInfo.Header.Meta.ContentLength = int64(len(body))
	logInfo.Header.Layout.ResHeaderLen = int64(nHead)
	logInfo.Header.Layout.ResBodyLen = int64(nBody)
	// Prefer the re-selection failure's decision; when the failure is an upstream
	// answer rather than a selection answer (an exhausted target), fall back to
	// the attempted selection's decision. Its routing.selected event is what
	// fills route_target_id/channel_id/credential_id in the cassette meta, so the
	// failure row keeps the channel it names in its message.
	decision := router.SelectionDecision(selectErr)
	if decision == nil && selection != nil {
		decision = selection.Decision
	}
	// Minimal cassettes build no events, so mirror the same routing identity
	// straight into the header before submitting. Full cassettes also agree with
	// this via the event mirror in UpdateLogFile.
	applyDecisionRoutingDetail(&logInfo.Header.Meta, decision)
	if logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, retryEvents...)
		if decision != nil {
			if !hasRoutePlanEvent(logInfo.Events) {
				logInfo.Events = append(logInfo.Events, routePlanEventForDecision(r, bodyBytes, decision, start, h.routerPolicy(), reason))
			}
			logInfo.Events = append(logInfo.Events, routingDecisionEvents(decision, start)...)
		} else if !hasRoutePlanEvent(logInfo.Events) {
			logInfo.Events = append(logInfo.Events, routePlanEventForDecision(r, bodyBytes, nil, start, h.routerPolicy(), reason))
		}
		failureAttrs := map[string]interface{}{
			"routing_policy":         h.routerPolicy(),
			"routing_failure_reason": reason,
			"http_status":            statusCode,
		}
		addAttemptedTargetAttrs(failureAttrs, selection)
		logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
			Type:       "routing.failure",
			Time:       time.Now().UTC(),
			Message:    redaction.MetadataText(selectErr.Error()),
			Attributes: failureAttrs,
		})
	}

	if err := h.recorder.SubmitLogFile(logInfo); err != nil {
		slog.Error("Failed to update selection-failure log file", "path", logInfo.Path, "err", err)
	}
}

// transientAvailability reports how long a caller should wait when the failure
// was caused by open circuit breakers rather than by missing configuration.
func (h *Handler) transientAvailability(r *http.Request, bodyBytes []byte) (time.Duration, bool) {
	if h == nil || h.router == nil {
		return 0, false
	}
	availableAt, ok := h.router.EarliestAvailabilityFor(r, bodyBytes)
	if !ok {
		return 0, false
	}
	delay := time.Until(availableAt)
	if delay < 0 {
		delay = 0
	}
	return delay, true
}

// applyTransientAvailabilityHeaders tells the client when a failed request may
// be retried and that the cause is routing health, not its own payload.
func applyTransientAvailabilityHeaders(w http.ResponseWriter, delay time.Duration, blockedByHealth bool) {
	if w == nil || !blockedByHealth {
		return
	}
	seconds := int(math.Ceil(delay.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	w.Header().Set("X-Trajecta-Health", "open")
}

// syntheticChaosResponse builds the upstream-shaped response used by the chaos
// `error` action so the regular recording path can persist it.
func syntheticChaosResponse(r *http.Request, selection *router.Selection, res chaos.Result) *http.Response {
	statusCode := chaosStatusCode(res.StatusCode)
	body := proxyErrorEnvelope(r, statusCode, "chaos_injected", res.Message)
	header := http.Header{}
	header.Set("Content-Type", proxyErrorContentType())
	header.Set("Content-Length", strconv.Itoa(len(body)))
	header.Set("X-Trajecta-Chaos", "injected")
	if selection != nil && selection.Target.ID != "" {
		header.Set("X-Trajecta-Upstream-Id", selection.Target.ID)
	}
	return &http.Response{
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Status:        fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode)),
		StatusCode:    statusCode,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func (h *Handler) evaluateChaos(model string) chaos.Result {
	if h == nil || h.chaosManager == nil {
		return chaos.Result{}
	}
	return h.chaosManager.Evaluate(model)
}

// writeLocalResponsesChaosError answers a chaos `error` rule on the local
// Responses entry. It records the exchange as the ordinary entry cassette so
// the injected error is visible in the trace with a chaos.injected event, uses
// the same protocol error envelope as the pass-through path, and neither
// builds nor invokes the local runtime and contacts no upstream. The runtime
// may already have been built, or a native fallback decided, before this
// local entry; this helper is independent of that order.
func (h *Handler) writeLocalResponsesChaosError(w http.ResponseWriter, r *http.Request, body []byte, res chaos.Result) {
	start := time.Now()
	entryRecorder, err := h.prepareLocalResponsesEntryRecording(r, body, h.localResponsesTargetPath(r.URL.Path))
	if err != nil {
		// The entry cassette is the evidence of record; when it cannot be
		// prepared, fail closed with the same contract as any other local
		// Responses prepare failure instead of answering with only the
		// synthetic chaos envelope.
		h.failRecordingPrepare(w, r, "responses_entry", err)
		return
	}
	entryRecorder.logInfo.Header.Meta.Error = redaction.MetadataText(res.Message)
	entryRecorder.logInfo.AddEvents(chaosInjectedEvent(res, start))
	tee := newResponsesEntryRecordingResponseWriter(w, entryRecorder)
	defer tee.finalize()
	writeLocalChaosErrorResponse(tee, r, res)
}

// writeLocalChaosErrorResponse writes the same status, headers and protocol
// error envelope as the pass-through path's synthetic chaos response.
func writeLocalChaosErrorResponse(w http.ResponseWriter, r *http.Request, res chaos.Result) {
	statusCode := chaosStatusCode(res.StatusCode)
	body := proxyErrorEnvelope(r, statusCode, "chaos_injected", res.Message)
	w.Header().Set("Content-Type", proxyErrorContentType())
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("X-Trajecta-Chaos", "injected")
	w.WriteHeader(statusCode)
	_, _ = w.Write(body)
}

// chaosStatusCode keeps a fault-injection rule from taking the request handler down.
// net/http panics on WriteHeader with a code outside 100..999, and the injected response is
// written through the same path as a real upstream response, so `status_code: 1000` in a
// chaos rule used to panic while serving the request and hand the client a torn connection
// instead of an error. Load rejects such a rule, and this fallback covers a Config built in
// code, where the same panic was one typo away.
func chaosStatusCode(code int) int {
	if code < 100 || code > 999 {
		return http.StatusInternalServerError
	}
	return code
}

func chaosInjectedEvent(res chaos.Result, start time.Time) recorder.RecordEvent {
	return recorder.RecordEvent{
		Type:    "chaos.injected",
		Time:    time.Now().UTC(),
		Message: redaction.MetadataText(res.Message),
		Attributes: map[string]interface{}{
			"action":      res.Action,
			"rule":        res.RuleDescription,
			"http_status": chaosStatusCode(res.StatusCode),
			"duration_ms": time.Since(start).Milliseconds(),
		},
	}
}

func (h *Handler) preSelectionLimitDecision(r *http.Request) (limitDecision, bool) {
	if h == nil || h.cfg == nil {
		return limitDecision{Scope: "global", Key: "global"}, true
	}
	scope := h.cfg.Limits.ScopeOrDefault()
	switch scope {
	case "global":
		return limitDecision{Scope: scope, Key: "global"}, true
	case "header":
		headerName := strings.TrimSpace(h.cfg.Limits.ChannelKeyHeader)
		if headerName == "" {
			return limitDecision{Scope: "global", Key: "global"}, true
		}
		value := strings.TrimSpace(r.Header.Get(headerName))
		if value == "" {
			value = "missing"
		}
		return limitDecision{Scope: scope, Key: scope + ":" + value}, true
	default:
		return limitDecision{}, false
	}
}

func (h *Handler) postSelectionLimitDecision(selection *router.Selection) (limitDecision, bool) {
	if h == nil || h.cfg == nil || selection == nil {
		return limitDecision{}, false
	}
	scope := h.cfg.Limits.ScopeOrDefault()
	identity := selection.Credential
	switch scope {
	case "channel":
		if identity.ChannelID == "" {
			return limitDecision{}, false
		}
		return limitDecision{Scope: scope, Key: scope + ":" + identity.ChannelID, Identity: identity}, true
	case "route_target":
		if identity.RouteTargetID == "" {
			return limitDecision{}, false
		}
		return limitDecision{Scope: scope, Key: scope + ":" + identity.RouteTargetID, Identity: identity}, true
	case "credential":
		if identity.CredentialID == "" {
			return limitDecision{}, false
		}
		key := scope + ":" + identity.CredentialID
		if identity.ChannelID != "" {
			key = scope + ":" + identity.ChannelID + ":" + identity.CredentialID
		}
		return limitDecision{Scope: scope, Key: key, Identity: identity}, true
	default:
		return limitDecision{}, false
	}
}

func limitRejectionHTTP(reason limit.RejectReason) (int, string) {
	if reason == limit.RejectQueueSaturated {
		return http.StatusServiceUnavailable, "limit.queue_saturated"
	}
	return http.StatusTooManyRequests, "limit.concurrency_rejected"
}

func (h *Handler) recordLimitRejectionWithBody(r *http.Request, start time.Time, statusCode int, eventType string, reason limit.RejectReason, decision limitDecision, bodyBytes []byte) {
	if h == nil || h.recorder == nil || r == nil {
		return
	}
	logInfo, err := h.recorder.PrepareLogFileWithOptionsAndBody(r, recorder.PrepareOptions{
		RoutingPolicy:   h.routerPolicy(),
		MinimalCassette: h.cfg.Trace.MinimalCassette,
		WireModel:       recordWireModel(r, bodyBytes),
	}, bodyBytes)
	if err != nil {
		slog.Error("Failed to prepare limit-rejection log file", "err", err)
		h.recordRecordingPrepareFailure(r, "limit_rejection", err)
		return
	}

	body := []byte(http.StatusText(statusCode) + "\n")
	headerBuf := bytes.NewBufferString(fmt.Sprintf("HTTP/1.1 %d %s\r\n", statusCode, http.StatusText(statusCode)))
	headerBuf.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	headerBuf.WriteString("X-Content-Type-Options: nosniff\r\n")
	fmt.Fprintf(headerBuf, "Content-Length: %d\r\n", len(body))
	headerBuf.WriteString("\r\n")

	if _, err := responseCassetteWrite(logInfo.File, []byte("\n")); err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write limit-rejection response separator", err)
		return
	}
	nHead, err := responseCassetteWrite(logInfo.File, headerBuf.Bytes())
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write limit-rejection response header", err)
		return
	}
	nBody, err := responseCassetteWrite(logInfo.File, body)
	if err != nil {
		abortRecordingWrite(h.recorder, logInfo, "write limit-rejection response body", err)
		return
	}

	logInfo.Header.Meta.Error = string(reason)
	logInfo.Header.Meta.StatusCode = statusCode
	logInfo.Header.Meta.DurationMs = time.Since(start).Milliseconds()
	logInfo.Header.Meta.ContentLength = int64(len(body))
	logInfo.Header.Layout.ResHeaderLen = int64(nHead)
	logInfo.Header.Layout.ResBodyLen = int64(nBody)
	if logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
			Type:       eventType,
			Time:       time.Now().UTC(),
			Message:    string(reason),
			Attributes: limitEventAttributes(h.cfg.Limits, statusCode, decision),
		})
	}

	if err := h.recorder.SubmitLogFile(logInfo); err != nil {
		slog.Error("Failed to update limit-rejection log file", "path", logInfo.Path, "err", err)
	}
}

func limitEventAttributes(cfg config.LimitConfig, statusCode int, decision limitDecision) map[string]interface{} {
	attrs := map[string]interface{}{
		"http_status":           statusCode,
		"scope":                 decision.Scope,
		"limit_key_fingerprint": session.Fingerprint(decision.Key),
		"max_concurrent":        cfg.MaxConcurrent,
		"max_queued":            cfg.MaxQueued,
	}
	addCredentialAttrs(attrs, decision.Identity)
	return attrs
}
