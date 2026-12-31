package main

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/mcpserver"
	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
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
	queueStats queue.StatsProvider,
	authStore ...*auth.Store,
) *http.ServeMux {
	return newManagementMux(traceStore, rtr, cfg, functionExecutorManager, secretMappings, secretSuppressions, detectorRuntime, analysisQueue, queueStats, nil, nil, authStore...)
}

// newManagementMuxWithPlayground is the serve-time constructor that also hands
// the Monitor the proxy handler used by POST /api/playground/run. Test callers
// that do not mount a proxy keep the nil runner and the endpoint answers 503.
func newManagementMuxWithPlayground(
	traceStore *store.Store,
	rtr *router.Router,
	cfg *config.Config,
	functionExecutorManager *functionexec.Manager,
	secretMappings monitor.SecretMappingAdmin,
	secretSuppressions monitor.SecretSuppressionAdmin,
	detectorRuntime *detector.Runtime,
	analysisQueue *observeworker.RuntimeSettings,
	queueStats queue.StatsProvider,
	notifications queue.Notifier,
	playground monitor.PlaygroundRunner,
	authStore ...*auth.Store,
) *http.ServeMux {
	return newManagementMux(traceStore, rtr, cfg, functionExecutorManager, secretMappings, secretSuppressions, detectorRuntime, analysisQueue, queueStats, notifications, playground, authStore...)
}

// newManagementMuxWithNotifications is the serve-time constructor for a
// deployment whose Monitor realtime socket reads traffic/events from the shared
// notification bus. The store-to-notifier bridge must also be running; tests
// and single-instance callers that omit it keep the old store subscription path.
func newManagementMuxWithNotifications(
	traceStore *store.Store,
	rtr *router.Router,
	cfg *config.Config,
	functionExecutorManager *functionexec.Manager,
	secretMappings monitor.SecretMappingAdmin,
	secretSuppressions monitor.SecretSuppressionAdmin,
	detectorRuntime *detector.Runtime,
	analysisQueue *observeworker.RuntimeSettings,
	queueStats queue.StatsProvider,
	notifications queue.Notifier,
	authStore ...*auth.Store,
) *http.ServeMux {
	return newManagementMux(traceStore, rtr, cfg, functionExecutorManager, secretMappings, secretSuppressions, detectorRuntime, analysisQueue, queueStats, notifications, nil, authStore...)
}

func newManagementMux(
	traceStore *store.Store,
	rtr *router.Router,
	cfg *config.Config,
	functionExecutorManager *functionexec.Manager,
	secretMappings monitor.SecretMappingAdmin,
	secretSuppressions monitor.SecretSuppressionAdmin,
	detectorRuntime *detector.Runtime,
	analysisQueue *observeworker.RuntimeSettings,
	queueStats queue.StatsProvider,
	notifications queue.Notifier,
	playground monitor.PlaygroundRunner,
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
		monitorJWT, err = newMonitorJWTManager(traceStore, cfg.AuthSessionTTL(), cfg.AuthSessionMaxLifetime())
		if err != nil {
			panic(err)
		}
		// The JWT is stateless, so a password reset, a disabled user or a role
		// change would otherwise not take effect until it expired. The session
		// verifier re-reads those facts from the auth store on every request.
		monitorVerifier = auth.NewSessionVerifier(monitorJWT, authStorePtr)
	}
	if cfg.MCP.Enabled {
		server := mcpserver.New(traceStore, mcpserver.Options{
			Router:       rtr,
			ParserEngine: cfg.Analysis.ParserEngine,
			TokenPrefix:  mcpTokenPrefixLookup(authStorePtr),
		})
		mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
			return server
		}, &mcp.StreamableHTTPOptions{
			// MCP 2026-07-28 is sessionless: peer information is carried in
			// per-request metadata and server/discover replaces initialization.
			// The SDK continues to negotiate legacy protocol revisions on this
			// endpoint for older clients.
			Stateless: true,
		})
		mcpPath := config.EffectiveMCPPath(cfg)
		// The request metadata middleware wraps the auth gate so both the
		// principal and the request id/method/route/IP/user agent reach the
		// stateless MCP session context the tool handlers receive.
		mux.Handle(mcpPath, mcpserver.RequestMetaMiddleware(
			auth.Middleware(mcpHandler, "trajecta-mcp", auth.ScopedVerifier(verifier, auth.ScopeMCP)),
			mcpPath,
		))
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
	queueTransport := monitor.QueueTransport{Backend: cfg.QueueBackend()}
	if cfg.QueueBackend() == config.QueueBackendMemory {
		queueTransport.Mode = "memory"
	} else {
		queueTransport.Mode = cfg.QueueMode()
		queueTransport.StreamPrefix = cfg.QueueStreamPrefix()
		if cfg.QueueMode() == config.QueueModeEmbedded {
			queueTransport.EmbeddedStoreDir = cfg.QueueEmbeddedStoreDir()
		} else {
			queueTransport.ExternalURL = cfg.Queue.Nats.URL
		}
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
		ResponsesFunctionExecutors:       functionExecutorConfig,
		ResponsesFunctionExecutorStore:   traceStore,
		ResponsesFunctionExecutorManager: functionExecutorManager,
		SecretMappings:                   secretMappings,
		SecretSuppressions:               secretSuppressions,
		Detectors:                        detectorRuntime,
		AnalysisQueue:                    analysisQueue,
		QueueTransport:                   queueTransport,
		QueueStats:                       queueStats,
		RealtimeNotifications:            notifications,
		Location:                         cfg.MonitorLocation(),
		DebugPprofEnabled:                cfg.DebugPprofEnabled(),
		PlaygroundRunner:                 playground,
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
	return mux
}

// mcpTokenPrefixLookup resolves the visible display prefix of the API token an
// MCP request authenticated with. Only the non-secret prefix is returned, for
// operation-audit actor attribution; a lookup failure leaves it blank and never
// fails the operation.
func mcpTokenPrefixLookup(authStore *auth.Store) func(context.Context, string, int) string {
	if authStore == nil {
		return nil
	}
	return func(ctx context.Context, username string, tokenID int) string {
		username = strings.TrimSpace(username)
		if tokenID <= 0 || username == "" {
			return ""
		}
		tokens, err := authStore.ListTokens(ctx, username)
		if err != nil {
			return ""
		}
		for _, token := range tokens {
			if token.ID == tokenID {
				return token.Prefix
			}
		}
		return ""
	}
}

func newMonitorJWTManager(traceStore *store.Store, ttl, maxLifetime time.Duration) (*auth.JWTManager, error) {
	if traceStore == nil {
		return auth.NewEphemeralJWTManager(ttl)
	}
	key, _, err := traceStore.ExportLocalSecretKey()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte("trajecta-monitor-jwt:"), key...))
	return auth.NewJWTManager(auth.JWTOptions{Secret: sum[:], TTL: ttl, MaxLifetime: maxLifetime})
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
