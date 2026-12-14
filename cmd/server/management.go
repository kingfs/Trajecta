package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/kingfs/Trajecta/internal/app/dto"
	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/mcpserver"
	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/tlscert"
	"github.com/kingfs/Trajecta/internal/transport/httpmonitor"
	"github.com/kingfs/Trajecta/internal/usagecounter"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newManagementMuxWithSecretMappings is the serve-time constructor. Both admin
// values are surfaces of the proxy handler's live vault, which does not exist in
// test callers; nil is a valid answer and makes the mapping and suppression
// endpoints report that the store is unavailable. detectorRuntime is the
// detection-plugin runtime; nil falls back to builtin detectors in test callers.
func newManagementMuxWithSecretMappings(
	traceStore *store.Store,
	rtr *router.Router,
	cfg *config.Config,
	functionExecutorManager *functionexec.Manager,
	secretMappings monitor.SecretMappingAdmin,
	secretSuppressions monitor.SecretSuppressionAdmin,
	detectorRuntime *detector.Runtime,
	analysisQueue *observeworker.RuntimeSettings,
	authStore ...*auth.Store,
) *http.ServeMux {
	mux := http.NewServeMux()
	var authStorePtr *auth.Store
	var verifier auth.TokenVerifier
	var monitorJWT *auth.JWTManager
	var monitorVerifier auth.TokenVerifier
	if len(authStore) > 0 {
		authStorePtr = authStore[0]
	}
	if authStorePtr != nil {
		verifier = authStorePtr
		var err error
		monitorJWT, err = newMonitorJWTManager(traceStore, cfg.AuthSessionTTL())
		if err != nil {
			panic(err)
		}
		// The JWT is stateless, so a password reset, a disabled user or a role
		// change would otherwise not take effect until it expired. The session
		// verifier re-reads those facts from the auth store on every request.
		monitorVerifier = auth.NewSessionVerifier(monitorJWT, authStorePtr)
	}
	if cfg.MCP.Enabled {
		server := mcpserver.New(traceStore, mcpserver.Options{Router: rtr, ParserEngine: cfg.Analysis.ParserEngine})
		mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
			return server
		}, &mcp.StreamableHTTPOptions{
			// MCP 2026-07-28 is sessionless: peer information is carried in
			// per-request metadata and server/discover replaces initialization.
			// The SDK continues to negotiate legacy protocol revisions on this
			// endpoint for older clients.
			Stateless: true,
		})
		mux.Handle(config.EffectiveMCPPath(cfg), auth.Middleware(mcpHandler, "trajecta-mcp", auth.ScopedVerifier(verifier, auth.ScopeMCP)))
	}
	functionExecutorConfig := cfg.ResponsesFunctionExecutorsConfig()
	if functionExecutorManager != nil {
		functionExecutorConfig = functionExecutorManager.Config()
	}
	// The slow-query ring is off unless debug.slow_query_threshold is positive;
	// arming it here keeps the switch in one place next to the pprof switch.
	store.SetSlowQueryThreshold(cfg.DebugSlowQueryThreshold())
	// The build identity is injected at link time into this package (see the
	// Taskfile's LDFLAGS), so it is handed to the Monitor from here rather than
	// read there.
	// The imported Monitor certificate is persisted in the database and also
	// materialised for the Caddy in front of it. Materialising at startup means
	// a fresh certificate volume (or a restarted Caddy) serves the imported pair
	// without waiting for another upload.
	tlsCertificates := tlscert.NewService(traceStore, tlscert.Options{
		CertDir:       cfg.TLSCertDir(),
		CaddyAdminURL: cfg.TLSCaddyAdminURL(),
		CaddyfilePath: cfg.TLSCaddyfilePath(),
	})
	if traceStore != nil {
		if err := tlsCertificates.Sync(context.Background()); err != nil {
			slog.Warn("Monitor certificate could not be materialised", "error", err)
		}
	}
	recorder.SetCapacityLimits(cfg.Trace.MinFreeBytes, cfg.Trace.ResponseBodyLimitBytes)
	if traceStore != nil {
		// Deprecated endpoints write their counts into the database through this
		// flusher; without it the in-memory counters never become evidence.
		usagecounter.Start(context.Background(), traceStore, time.Minute)
	}
	monitor.RegisterRoutes(mux, traceStore, monitor.RouteOptions{
		Router:                           rtr,
		ParserEngine:                     cfg.Analysis.ParserEngine,
		ChannelService:                   channel.NewService(traceStore),
		AuthVerifier:                     verifier,
		MonitorAuthVerifier:              monitorVerifier,
		MonitorJWT:                       monitorJWT,
		AuthStore:                        authStorePtr,
		SessionTTL:                       cfg.AuthSessionTTL(),
		SecureMonitorCookie:              cfg.AuthCookieSecure(),
		TLSCertificates:                  tlsCertificates,
		ResponsesFunctionExecutors:       functionExecutorConfig,
		ResponsesFunctionExecutorStore:   traceStore,
		ResponsesFunctionExecutorManager: functionExecutorManager,
		SecretMappings:                   secretMappings,
		SecretSuppressions:               secretSuppressions,
		Detectors:                        detectorRuntime,
		AnalysisQueue:                    analysisQueue,
		Location:                         cfg.MonitorLocation(),
		DebugPprofEnabled:                cfg.DebugPprofEnabled(),
		About: monitor.AboutOptions{
			Build: monitor.BuildInfo{
				Name:    "Trajecta",
				Version: Version,
				Commit:  Commit,
				Date:    Date,
				Branch:  Branch,
			},
			UpdateCheckEnabled: cfg.UpdateCheckEnabled(),
		},
	})
	// Task 1.15: the exact route is more specific than the legacy
	// `/api/traces/` prefix dispatcher, so it wins for GET /api/traces/{id}.
	// `?legacy=1` is forwarded to the old handler for one release.
	if traceStore != nil {
		provider := traceDetailProvider{store: traceStore, router: rtr}
		mux.Handle("GET /api/traces/{id}", monitor.RequireMonitorAuth(
			httpmonitor.NewTraceDetailHandler(provider, monitor.TraceDetailLegacy(traceStore, rtr)).ServeHTTP,
			monitorVerifier,
		))
		// Task 1.37: the list read model moves to app/query; ?legacy=1 still
		// reaches the Monitor handler for one release.
		listProvider := traceListProvider{store: traceStore}
		mux.Handle("GET /api/traces", monitor.RequireMonitorAuth(
			httpmonitor.NewTraceListHandler(listProvider, monitor.TraceListLegacy(traceStore)).ServeHTTP,
			monitorVerifier,
		))
		channelProvider := channelListProvider{store: traceStore}
		mux.Handle("GET /api/channels", monitor.RequireMonitorAuth(
			httpmonitor.NewChannelListHandler(channelProvider, monitor.ChannelListLegacy(traceStore)).ServeHTTP,
			monitorVerifier,
		))
		modelProvider := modelListProvider{store: traceStore}
		mux.Handle("GET /api/models", monitor.RequireMonitorAuth(
			httpmonitor.NewModelListHandler(modelProvider, monitor.ModelListLegacy(traceStore)).ServeHTTP,
			monitorVerifier,
		))
		sessionProvider := sessionListProvider{store: traceStore}
		mux.Handle("GET /api/sessions", monitor.RequireMonitorAuth(
			httpmonitor.NewSessionListHandler(sessionProvider, monitor.SessionListLegacy(traceStore)).ServeHTTP,
			monitorVerifier,
		))
	}
	return mux
}

func newMonitorJWTManager(traceStore *store.Store, ttl time.Duration) (*auth.JWTManager, error) {
	if traceStore == nil {
		return auth.NewEphemeralJWTManager(ttl)
	}
	key, _, err := traceStore.ExportLocalSecretKey()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte("trajecta-monitor-jwt:"), key...))
	return auth.NewJWTManager(auth.JWTOptions{Secret: sum[:], TTL: ttl})
}

func effectiveMCPPath(cfg *config.Config) string {
	if !cfg.MCP.Enabled {
		return ""
	}
	return config.EffectiveMCPPath(cfg)
}

func logResolvedTargets(rtr *router.Router) {
	for _, target := range rtr.Targets() {
		diagnostics, err := target.Upstream.StartupDiagnostics()
		if err != nil {
			slog.Warn("Failed to build upstream startup diagnostics", "upstream_id", target.ID, "error", err)
			continue
		}
		slog.Info(
			"Resolved upstream target",
			"upstream_id", target.ID,
			"base_url", target.Upstream.BaseURL,
			"provider_preset", target.Upstream.ProviderPreset,
			"protocol_family", target.Upstream.ProtocolFamily,
			"routing_profile", target.Upstream.RoutingProfile,
			"api_version", target.Upstream.APIVersion,
			"deployment", target.Upstream.Deployment,
			"connectivity_endpoint", diagnostics.ConnectivityEndpoint,
			"connectivity_url", diagnostics.ConnectivityURL,
			"model_routing_hint", diagnostics.ModelRoutingHint,
		)
	}
}

// traceDetailProvider adapts the store + query package to the transport port.
// It lives in cmd/server because that is the composition root: the transport
// and the query package must not know about each other's wiring.
type channelListProvider struct {
	store *store.Store
}

func (p channelListProvider) ChannelList(ctx context.Context, window string) (query.ChannelListLegacyResponse, error) {
	return query.LoadChannelListLegacy(ctx, p.store, window, monitor.DisplayLocation())
}

type modelListProvider struct {
	store *store.Store
}

func (p modelListProvider) ModelList(ctx context.Context, window, q string) (query.ModelListLegacyResponse, error) {
	return query.LoadModelListLegacy(ctx, p.store, window, q)
}

type sessionListProvider struct {
	store *store.Store
}

func (p sessionListProvider) SessionList(ctx context.Context, values url.Values, page, pageSize int) (query.SessionListLegacyResponse, error) {
	filter := query.ParseListFilter(values)
	filter.Project = values.Get("project")
	return query.LoadSessionListLegacy(ctx, p.store, page, pageSize, filter)
}

type traceListProvider struct {
	store *store.Store
}

func (p traceListProvider) TraceList(ctx context.Context, values url.Values, page, pageSize int) (query.TraceListLegacyResponse, error) {
	return query.LoadTraceListLegacy(ctx, p.store, nil, page, pageSize, query.ParseListFilter(values))
}

type traceDetailProvider struct {
	store  *store.Store
	router *router.Router
}

func (p traceDetailProvider) TraceDetail(ctx context.Context, id string) (map[string]any, dto.TraceDetail, error) {
	entry, err := p.store.GetByID(id)
	if err != nil {
		return nil, dto.TraceDetail{}, err
	}
	detail, err := query.LoadTraceDetail(ctx, p.store, cassette.Shared(), entry)
	if err != nil {
		return nil, dto.TraceDetail{}, err
	}
	// Transitional: merge the legacy payload so every existing field (and the UI
	// built on it) survives until the DTO reaches parity (Task 1.16).
	legacyJSON, err := monitor.TraceDetailJSON(p.store, p.router, id)
	if err != nil {
		return nil, dto.TraceDetail{}, err
	}
	var legacy map[string]any
	if err := json.Unmarshal(legacyJSON, &legacy); err != nil {
		return nil, dto.TraceDetail{}, err
	}
	return legacy, detail, nil
}
