package monitor

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/transport/httpmonitor"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/secretmask"
)

type RouteOptions struct {
	Router *router.Router
	// ParserEngine selects the observation parser used by the on-demand
	// reparse/locate paths ("xir" default, "observe" rollback). It mirrors
	// analysis.parser_engine; empty means xir.
	ParserEngine        string
	ChannelService      *channel.Service
	AuthVerifier        auth.TokenVerifier
	MonitorAuthVerifier auth.TokenVerifier
	MonitorJWT          *auth.JWTManager
	AuthStore           *auth.Store
	SessionTTL          time.Duration
	// SecureMonitorCookie sets the Secure flag on the session cookie. It is
	// true in production; tests may leave it false.
	SecureMonitorCookie              bool
	ResponsesFunctionExecutors       config.ResponsesFunctionExecutorConfig
	ResponsesFunctionExecutorState   *ResponsesFunctionExecutorState
	ResponsesFunctionExecutorStore   *store.Store
	ResponsesFunctionExecutorManager *functionexec.Manager
	// SecretMappings is the proxy process's live vault. It is nil when secret
	// masking or the durable mapping store is off, and the mapping page reports
	// that instead of pretending the store is empty.
	SecretMappings SecretMappingAdmin
	// SecretSuppressions is the same vault's false-positive list. It is nil for
	// the same configurations, and the suppression page reports that state.
	SecretSuppressions SecretSuppressionAdmin
	// Detectors is the detection-plugin runtime. It backs the detector-plugins
	// admin API (enable/disable + republish) and supplies the audit projection's
	// detection engine. A nil value falls back to the builtin detectors.
	Detectors *detector.Runtime
	// AnalysisQueue is the live parse-queue policy the worker reads. The admin
	// API writes it here so a change paces the running worker without a restart;
	// nil means no worker is attached in this process (tests, CLI) and the panel
	// reports that.
	AnalysisQueue *observeworker.RuntimeSettings
	// QueueTransport describes the deployment-level queue transport (embedded
	// or external). It is read-only in the Monitor; the analysis queue page
	// renders it next to the live broker statistics.
	QueueTransport QueueTransport
	// QueueStats is the live broker snapshot for the analysis queue page. It is
	// optional: route tests and callers without a broker omit it, and the page
	// then shows the transport facts without topic statistics.
	QueueStats queue.StatsProvider
	// RealtimeNotifications drives the console WebSocket's traffic and events
	// topics from the shared notification bus. It is optional: when nil the
	// realtime hub subscribes to the store's in-process changes directly, which
	// is the single-instance behaviour. When set, serve must also run
	// StartStoreNotificationBridge (or RunStoreNotificationBridge) so local store
	// writes reach the notifier; the hub then stops subscribing to the store
	// itself, so one change is pushed once. System samples stay local to the
	// WebSocket hub and are never published or subscribed through this bus.
	RealtimeNotifications queue.Notifier
	// Location anchors the day-based windows and the calendar buckets. A nil
	// value keeps whatever SetDisplayLocation was last given, which defaults to
	// Asia/Shanghai.
	Location *time.Location
	// DebugPprofEnabled mounts net/http/pprof on this mux under /debug/pprof/.
	// It is off by default (debug.pprof_enabled); when it is off the /debug/
	// prefix answers 404 instead of falling through to the SPA index, so the
	// switch has an observable off state.
	DebugPprofEnabled bool
	// About is the About page's slice of configuration: the build identity
	// injected at link time into package main, plus the release-check switch the
	// page renders. A zero value is a valid, quiet answer - a version-less dev
	// build with the release check off.
	About AboutOptions
	// PlaygroundRunner forwards POST /api/playground/run through the proxy
	// handler in-process. It is nil in tests and CLI callers that do not mount a
	// proxy; the endpoint then answers 503 instead of pretending to run.
	PlaygroundRunner PlaygroundRunner
}

// observationParserEngine is the process-wide parser engine for on-demand
// reparse/locate paths. It is set once by RegisterRoutes from
// analysis.parser_engine; a zero value means xir.
var observationParserEngine atomic.Value

func setObservationParserEngine(engine string) {
	if strings.EqualFold(strings.TrimSpace(engine), "observe") {
		observationParserEngine.Store("observe")
		return
	}
	observationParserEngine.Store("xir")
}

func currentObservationParserEngine() string {
	if value, ok := observationParserEngine.Load().(string); ok && value != "" {
		return value
	}
	return "xir"
}

// reparseTraceWithConfiguredEngine is the shared on-demand reparse used by the
// trace detail, locate and resource handlers, so they agree with the stored
// observation instead of always re-parsing with observe.
func reparseTraceWithConfiguredEngine(ctx context.Context, st *store.Store, traceID string) (observe.TraceObservation, error) {
	return observeworker.ReparseTraceWithEngine(ctx, st, nil, currentObservationParserEngine(), traceID)
}

// SecretMappingAdmin is the live administrative surface of the proxy's secret
// mapping store. The concrete implementation is *secretmask.Vault; the interface
// keeps the Monitor from depending on the proxy package and makes a nil value a
// clear "masking or the durable store is off" signal.
type SecretMappingAdmin interface {
	ListMappings(newestFirst bool, fn func(secretmask.MappingRow) error) error
	DeleteMappingBySeq(seq uint64) (secretmask.MappingRow, bool, error)
	MappingStats() (secretmask.MappingAdminStats, error)
	FlushMappings() error
}

// SecretSuppressionAdmin is the live false-positive list. The concrete
// implementation is also *secretmask.Vault; keeping it separate from
// SecretMappingAdmin lets a caller supply one without the other in tests.
type SecretSuppressionAdmin interface {
	ListSuppressions(newestFirst bool, fn func(secretmask.Suppression) error) error
	AddSuppression(rule, real, reason string) (secretmask.Suppression, error)
	DeleteSuppression(id uint64) (secretmask.Suppression, bool, error)
}

// AboutOptions is what the About page and the release check read.
type AboutOptions struct {
	Build BuildInfo
	// UpdateCheckEnabled turns the release lookup off for a deployment that
	// cannot reach GitHub. The check only ever runs when a person presses the
	// button, so this default is about air gaps, not about privacy. The
	// release feed URL itself is a project constant.
	UpdateCheckEnabled bool
}

// displayLocation anchors every calendar bucket boundary in the Monitor.
//
// Windows are rolling spans ("today" is the trailing 24 hours), while the
// charts that draw them bucket by local calendar boundaries. The default is a
// real timezone rather than UTC, and the config layer falls back to the default
// rather than to UTC when the setting is unset or unparseable.
var displayLocation = time.UTC

// SetDisplayLocation sets the zone used for day-based windows. Passing nil
// leaves the current value in place, so callers that have no configuration can
// keep the default instead of silently reverting to UTC.
func SetDisplayLocation(loc *time.Location) {
	if loc != nil {
		displayLocation = loc
	}
}

// DisplayLocation reports the zone the day-based windows are computed in.
func DisplayLocation() *time.Location { return displayLocation }

func RegisterRoutes(mux *http.ServeMux, st *store.Store, opts ...RouteOptions) {
	var opt RouteOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	SetDisplayLocation(opt.Location)
	setObservationParserEngine(opt.ParserEngine)
	monitorVerifier := opt.MonitorAuthVerifier
	if monitorVerifier == nil {
		monitorVerifier = opt.AuthVerifier
	}
	if monitorVerifier != nil && !auth.IsAnonymousForTest(monitorVerifier) {
		monitorVerifier = &monitorSessionAuth{verifier: monitorVerifier, secureCookie: opt.SecureMonitorCookie}
	}
	functionExecutorState := opt.ResponsesFunctionExecutorState
	if functionExecutorState == nil {
		stateOptions := []ResponsesFunctionExecutorStateOption{}
		functionExecutorStore := opt.ResponsesFunctionExecutorStore
		if functionExecutorStore == nil {
			functionExecutorStore = st
		}
		if functionExecutorStore != nil {
			stateOptions = append(stateOptions, WithResponsesFunctionExecutorPersistence(functionExecutorStore))
		}
		if opt.ResponsesFunctionExecutorManager != nil {
			stateOptions = append(stateOptions, WithResponsesFunctionExecutorManager(opt.ResponsesFunctionExecutorManager))
		}
		functionExecutorState = NewResponsesFunctionExecutorState(opt.ResponsesFunctionExecutors, stateOptions...)
	}
	// All Monitor routes live on an inner mux so the operation-audit middleware
	// can wrap every response without changing each handler signature. Calls in
	// this function still register literal patterns for the route-auth test.
	routes := http.NewServeMux()
	var routeRecorder *opaudit.Recorder
	if st != nil {
		routeRecorder = opaudit.NewRecorder(st)
		if opt.AuthStore != nil {
			// User/token writes on the auth store's own connection emit operation
			// audits through this sink; the non-atomic window is documented.
			opt.AuthStore.SetAuditSink(opaudit.NewAuthSink(routeRecorder, opaudit.Meta{Source: opaudit.SourceMonitor}))
		}
	}
	routes.HandleFunc("/api/auth/status", authStatusAPIHandler(monitorVerifier))
	routes.HandleFunc("/api/auth/login", authLoginAPIHandler(opt.AuthStore, opt.MonitorJWT, opt.SessionTTL, opt.SecureMonitorCookie))
	routes.HandleFunc("/api/auth/logout", authLogoutAPIHandler(opt.SecureMonitorCookie))
	// A liveness probe must not require an operator token (a container runtime
	// cannot hold one) and must not report anything about the deployment: one
	// fixed JSON object, no store reads.
	routes.HandleFunc("/healthz", healthAPIHandler())
	routes.HandleFunc("/api/auth/check", monitorAuthRequired(authCheckAPIHandler(), monitorVerifier))
	routes.HandleFunc("/api/auth/me", monitorAuthRequired(authMeAPIHandler(), monitorVerifier))
	routes.HandleFunc("/api/auth/password", monitorAuthRequired(authChangePasswordAPIHandler(opt.AuthStore), monitorVerifier))
	routes.HandleFunc("/api/auth/tokens", monitorAuthRequired(authTokensAPIHandler(opt.AuthStore), monitorVerifier))
	routes.HandleFunc("/api/auth/tokens/", monitorAuthRequired(authTokenDetailAPIHandler(opt.AuthStore), monitorVerifier))
	routes.HandleFunc("/api/overview", monitorAuthRequired(overviewAPIHandler(st), monitorVerifier))
	// Data-plane API usage quality statistics (#121): read-only aggregation over
	// the existing logs index; every signed-in role may read, like /api/overview.
	routes.HandleFunc("/api/usage/endpoints", monitorAuthRequired(usageAPIHandler(st, store.UsageDimensionEndpoint), monitorVerifier))
	routes.HandleFunc("/api/usage/models", monitorAuthRequired(usageAPIHandler(st, store.UsageDimensionModel), monitorVerifier))
	routes.HandleFunc("/api/usage/providers", monitorAuthRequired(usageAPIHandler(st, store.UsageDimensionProvider), monitorVerifier))
	routes.HandleFunc("/api/onboarding", monitorAuthRequired(onboardingAPIHandler(st, opt.AuthStore), monitorVerifier))
	// Browser Playground (#13b): forwards one synthesized request through the
	// in-process proxy handler so it is routed, masked and recorded like any
	// data-plane call. The route is authenticated like every other /api write.
	routes.HandleFunc("/api/playground/run", monitorAuthRequired(playgroundRunAPIHandler(opt.PlaygroundRunner), monitorVerifier))
	// The About page is the one page every signed-in role may open: it reports
	// which build is running and where the project lives, and nothing about the
	// deployment. The release lookup behind it is user-initiated and cached; see
	// server_about_release.go.
	routes.HandleFunc("/api/about", monitorAuthRequired(aboutAPIHandler(opt.About, &installIdentity{store: st}), monitorVerifier))
	routes.HandleFunc("/api/version/latest", monitorAuthRequired(versionCheckAPIHandler(opt.About, newReleaseChecker(releaseFeedURL, opt.About.Build)), monitorVerifier))
	routes.HandleFunc("/api/events/summary", monitorAuthRequired(systemEventSummaryAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/events/read-all", monitorAuthRequired(systemEventReadAllAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/events/stream", monitorAuthRequired(systemEventStreamAPIHandler(st), monitorVerifier))
	// The console reads the realtime socket; /api/events/stream stays for
	// integrations that already speak SSE.
	realtime := newRealtimeHub(st, opt.RealtimeNotifications)
	routes.HandleFunc("/api/events/ws", monitorAuthRequired(realtimeSocketAPIHandler(realtime), monitorVerifier))
	routes.HandleFunc("/api/events", monitorAuthRequired(systemEventListAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/events/", monitorAuthRequired(systemEventDetailAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/responses/function-executors", monitorAdminRequired(responsesFunctionExecutorsAPIHandler(functionExecutorState), monitorVerifier))
	routes.HandleFunc("/api/responses/audit/trace", monitorAuthRequired(responsesAuditTraceAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/responses/audit/tool-calls", monitorAuthRequired(responsesToolCallAuditsAPIHandler(st), monitorVerifier))
	// /api/routing/exchanges and /api/routing/summary were retired (P3 API-only
	// dead-endpoint audit): no UI, MCP or CLI caller remained. Unregistered
	// /api/* paths fall through to appHandler and answer 404.
	routes.HandleFunc("/api/routing/inspect", monitorAuthRequired(routingInspectAPIHandler(st, opt.Router), monitorVerifier))
	routes.HandleFunc("/api/settings/routing", monitorAdminRequired(routingSettingsAPIHandler(st, opt.Router), monitorVerifier))
	// Both routes share one handler so the PATCH publication mutex and the
	// reset path serialize against each other too, not only against themselves.
	analysisQueueHandler := analysisQueueAPIHandler(st, opt.AnalysisQueue, analysisQueueOptions{
		transport: opt.QueueTransport,
		stats:     opt.QueueStats,
	})
	routes.HandleFunc("/api/settings/analysis-queue", monitorAdminRequired(analysisQueueHandler, monitorVerifier))
	routes.HandleFunc("/api/settings/analysis-queue/reset-backfill", monitorAdminRequired(analysisQueueHandler, monitorVerifier))
	routes.HandleFunc("/api/settings/channels", monitorAuthRequired(channelBootstrapSettingsAPIHandler(st, opt.ChannelService), monitorVerifier))
	// The proxy URL may carry credentials and changing it moves every outbound
	// request, so this is admin-only like the rest of the system surface.
	routes.HandleFunc("/api/settings/network-proxy", monitorAdminRequired(networkProxySettingsAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/settings/rates-alerts", monitorAdminRequired(ratesAlertsSettingsAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/model-aliases/validate", monitorAuthRequired(modelAliasValidateAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/model-aliases", monitorAdminRequired(configurationAPIHandler(st, opt.Router, opt.ChannelService, func(st *store.Store, _ *router.Router, _ *channel.Service) http.HandlerFunc {
		return modelAliasListCreateAPIHandler(st)
	}), monitorVerifier))
	routes.HandleFunc("/api/model-aliases/", monitorAdminRequired(configurationAPIHandler(st, opt.Router, opt.ChannelService, func(st *store.Store, _ *router.Router, _ *channel.Service) http.HandlerFunc {
		return modelAliasDetailAPIHandler(st)
	}), monitorVerifier))
	// P-16b: the four list read routes go through the transport and the P-16a
	// read models; each pre-transport handler stays reachable via ?legacy=1.
	listReads := query.NewListReadService(query.ListReadOptions{Store: st, Location: DisplayLocation})
	routes.HandleFunc("/api/traces", monitorAuthRequired(httpmonitor.NewTraceListHandler(listReads, listAPIHandler(st)), monitorVerifier))
	// The window-scoped filter menu of the traffic lists. Registered before the
	// /api/traces/ subtree so the exact path is served by its own handler rather
	// than parsed as a trace id.
	routes.HandleFunc("/api/traces/filter-options", monitorAuthRequired(traceFilterOptionsAPIHandler(listReads), monitorVerifier))
	routes.HandleFunc("/api/traces/", monitorAuthRequired(traceAPIHandlerWithSuppression(st, opt.Router, suppressionCheckerFrom(opt.SecretSuppressions), opt.Detectors), monitorVerifier))
	routes.HandleFunc("/api/resources", monitorAuthRequired(resourcesAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/resources/backfill", monitorAdminRequired(resourceBackfillAPIHandler(st), monitorVerifier))
	// Project attribution: the directory a harness declared in its prompt, per
	// session (the list this page reads) and per trace (the detail field).
	routes.HandleFunc("/api/projects", monitorAuthRequired(projectsAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/projects/detection", monitorAuthRequired(projectDetectionAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/project-aliases", monitorAdminRequired(projectAliasesAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/projects/backfill", monitorAdminRequired(projectBackfillAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/sessions", monitorAuthRequired(httpmonitor.NewSessionListHandler(listReads, sessionListAPIHandler(st)), monitorVerifier))
	routes.HandleFunc("/api/sessions/", monitorAuthRequired(sessionDetailAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/findings", monitorAuthRequired(findingListAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/analysis/batch/reanalyze", monitorAdminRequired(analysisBatchReanalyzeAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/analysis/jobs", monitorAuthRequired(analysisJobListAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/analysis/jobs/", monitorAuthRequired(analysisJobDetailAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/analysis", monitorAuthRequired(analysisListAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/models", monitorAuthRequired(httpmonitor.NewModelListHandler(listReads, modelListAPIHandler(st)), monitorVerifier))
	routes.HandleFunc("/api/models/", monitorAuthRequired(modelDetailAPIHandler(st), monitorVerifier))
	// The model square is the configuration-facing list: every model an enabled
	// channel exposes, with its catalogue card. /api/models above stays the
	// traffic-facing list and is unchanged.
	routes.HandleFunc("/api/model-square", monitorAuthRequired(modelSquareAPIHandler(st), monitorVerifier))
	// /api/secrets/local-key was retired (P3): the CLI `db secret` reads the
	// store directly and was the only operator entry point.
	routes.HandleFunc("/api/secret-masks", monitorAdminRequired(credentialMaskAuditListAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/secret-masks/", monitorAdminRequired(credentialMaskAuditDetailAPIHandler(st), monitorVerifier))
	// The global real-to-stand-in mapping file behind 质量 → 遮蔽映射. Unlike the
	// audit rows above, these pairs are not tied to one trace; they are what the
	// vault consults before rendering a new fake.
	routes.HandleFunc("/api/secret-mappings", monitorAdminRequired(secretMappingListAPIHandler(opt.SecretMappings), monitorVerifier))
	routes.HandleFunc("/api/secret-mappings/", monitorAdminRequired(secretMappingDeleteAPIHandler(opt.SecretMappings), monitorVerifier))
	// The false-positive list consulted before a replacement is rendered. It is
	// policy, not an audit: an entry stops masking, and removing it re-enables
	// the rule the next time the value appears.
	routes.HandleFunc("/api/secret-suppressions", monitorAdminRequired(secretSuppressionAPIHandler(opt.SecretSuppressions), monitorVerifier))
	routes.HandleFunc("/api/secret-suppressions/", monitorAdminRequired(secretSuppressionDeleteAPIHandler(opt.SecretSuppressions), monitorVerifier))
	// /api/provider-setup/ (validate/apply) was retired (P3): the create dialog
	// now uses /api/provider-probe plus /api/channels; no live caller remained.
	routes.HandleFunc("/api/provider-probe/report/apply", monitorAdminRequired(providerProbeReportApplyAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	routes.HandleFunc("/api/provider-probe/report", monitorAdminRequired(providerProbeReportAPIHandler(st, opt.ChannelService), monitorVerifier))
	routes.HandleFunc("/api/provider-probe", monitorAdminRequired(providerProbeAPIHandler(), monitorVerifier))
	routes.HandleFunc("/api/provider-model-test", monitorAdminRequired(providerModelTestAPIHandler(st, opt.ChannelService), monitorVerifier))
	routes.HandleFunc("/api/provider-model-detect", monitorAdminRequired(providerModelDetectAPIHandler(st, opt.ChannelService, opt.Router), monitorVerifier))
	routes.HandleFunc("/api/channels", monitorAdminRequired(httpmonitor.NewChannelListHandler(listReads, channelListCreateAPIHandler(st, opt.Router, opt.ChannelService)), monitorVerifier))
	routes.HandleFunc("/api/channels/", monitorAdminRequired(channelDetailAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	routes.HandleFunc("/api/provider-presets", monitorAuthRequired(providerPresetAPIHandler(), monitorVerifier))
	routes.HandleFunc("/api/catalog/providers", monitorAuthRequired(providerCatalogAPIHandler(st), monitorVerifier))
	// Channel plugins gate the official catalog only; routing never depends on
	// them. The management surface is admin-only like the other settings.
	routes.HandleFunc("/api/plugins", monitorAdminRequired(pluginsAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/plugins/", monitorAdminRequired(pluginDetailAPIHandler(st), monitorVerifier))
	// Detection plugins gate which detectors run (masking, audit, reanalysis);
	// the forwarding core never depends on a plugin identity. Admin-only.
	routes.HandleFunc("/api/detector-plugins", monitorAdminRequired(detectorPluginsAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/detector-plugins/stats", monitorAdminRequired(detectorPluginStatsAPIHandler(st, opt.Detectors, opt.SecretMappings, opt.SecretSuppressions), monitorVerifier))
	routes.HandleFunc("/api/detector-plugins/secretmask/test", monitorAdminRequired(detectorSandboxAPIHandler(opt.SecretSuppressions), monitorVerifier))
	routes.HandleFunc("/api/detector-plugins/", monitorAdminRequired(detectorPluginDetailAPIHandler(st, opt.Detectors, opt.SecretMappings), monitorVerifier))
	// The static XIR structure map (质量 → XIR 结构): metadata only, no traffic
	// and no store reads, so any signed-in role can render it. The plugin
	// overlay comes from the admin-only detector-plugins catalog above.
	routes.HandleFunc("/api/xir/structure", monitorAuthRequired(xirStructureAPIHandler(), monitorVerifier))
	routes.HandleFunc("/api/upstreams", monitorAuthRequired(upstreamListAPIHandler(st, opt.Router), monitorVerifier))
	routes.HandleFunc("/api/upstreams/", monitorAuthRequired(upstreamDetailAPIHandler(st, opt.Router), monitorVerifier))
	// The system page is admin-only: it exposes process internals, the database
	// statistics and (when armed) statement text.
	routes.HandleFunc("/api/system/runtime", monitorAdminRequired(systemRuntimeAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/system/db", monitorAdminRequired(systemDatabaseAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/system/slow-queries", monitorAdminRequired(systemSlowQueriesAPIHandler(st), monitorVerifier))
	routes.HandleFunc("/api/system/host", monitorAdminRequired(systemHostAPIHandler(), monitorVerifier))
	// Admin-only operation-audit evidence query (#120 phase 1). Read-only; the
	// table has no update/delete management API.
	routes.HandleFunc("/api/operation-audits", monitorAdminRequired(operationAuditsAPIHandler(st), monitorVerifier))
	// pprof is mounted on the Monitor mux; see registerPprofHandlers.
	if opt.DebugPprofEnabled {
		registerPprofHandlers(mux, monitorVerifier)
	} else {
		mux.HandleFunc("/debug/", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	routes.Handle("/", appHandler())
	var routeHandler http.Handler
	if routeRecorder != nil {
		routeHandler = operationAuditMiddleware(routes, routeRecorder)
	} else {
		routeHandler = rejectNonCanonicalAuditedWritePaths(routes)
	}
	// The provided mux keeps caller-owned routes (MCP, fixtures, pprof); the
	// Monitor API and SPA fall through this single root handler.
	mux.Handle("/", routeHandler)
}

func parseAnalyticsWindow(value string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", now.Add(-24 * time.Hour)
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	case "all":
		return "all", time.Time{}
	default:
		return "today", now.Add(-24 * time.Hour)
	}
}

// parseListWindow is the window parser for the traffic list endpoints
// (/api/traces, /api/sessions, /api/projects and /api/projects/detection).
// Their 今天 starts at local midnight in the display timezone rather than
// trailing 24 hours; 24h remains available for callers that want the rolling
// span (the Live page reuses /api/traces and asks for 24h explicitly). The
// other reports keep parseAnalyticsWindow's rolling "today".
func parseListWindow(value string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "":
		return "today", startOfDisplayDay(now)
	case "24h":
		return "today", now.Add(-24 * time.Hour)
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	case "all":
		return "all", time.Time{}
	default:
		return "today", startOfDisplayDay(now)
	}
}

// startOfDisplayDay is midnight of now's calendar day in the display timezone.
// The traffic list endpoints anchor their 今天 window here; the trailing-window
// reports anchor their spans at now instead.
func startOfDisplayDay(now time.Time) time.Time {
	year, month, day := now.In(displayLocation).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, displayLocation)
}

// analyticsTrendAnchor returns the bucket-grid anchor for a parsed window
// label: rolling windows end at now, while "all" leaves the anchor zero so the
// read model can pick a shared latest record.
func analyticsTrendAnchor(windowLabel string) time.Time {
	if windowLabel == "all" {
		return time.Time{}
	}
	return time.Now().UTC()
}

// suppressionCheckerFrom adapts the vault's suppression list to the audit
// lane. The interface is optional so a test or a deployment without a vault
// simply reports every match.
func suppressionCheckerFrom(admin SecretSuppressionAdmin) func(rule string, value []byte) bool {
	checker, ok := admin.(interface {
		Suppressed(rule string, real []byte) bool
	})
	if !ok {
		return nil
	}
	return checker.Suppressed
}

func requestMode(mode string, fallback string) string {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		return fallback
	}
	return mode
}

func firstNonZero(values ...int) int {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}

func optionalTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}

func parseListFilter(r *http.Request) store.ListFilter {
	if r == nil {
		return store.ListFilter{}
	}
	// Delegate to the read model's parser so the transport path and the legacy
	// handler answer the same query string with the same filter, including the
	// display timezone used for the day-based windows.
	return query.ParseListFilter(r.URL.Query(), DisplayLocation())
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	httpmonitor.WriteJSON(w, status, payload)
}

// Page-size bounds for every list endpoint. They are exported because the MCP
// tool surface advertises the same contract over this API.
const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

// parsePageSize reads a `page_size` query parameter, clamped to
// [1, MaxPageSize].
//
// The value reaches a SQL LIMIT, so an unbounded one is a robustness problem
// rather than a formatting detail: `page_size=100000000` made the server read
// that many rows into memory, and a non-positive value relied on each store
// method happening to substitute its own default. The clamp keeps the HTTP API
// and the MCP tools on one contract.
func parsePageSize(v string) int {
	size := parseInt(v, DefaultPageSize)
	if size < 1 {
		return DefaultPageSize
	}
	if size > MaxPageSize {
		return MaxPageSize
	}
	return size
}

func parseInt(v string, fallback int) int {
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func firstNonEmptyLocal(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func pathClean(v string) string {
	return httpx.CleanPath(v)
}
