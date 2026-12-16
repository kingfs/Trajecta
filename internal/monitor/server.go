package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/platform/apierr"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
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
	// injected at link time into package main, plus the two switches the page
	// renders. A zero value is a valid, quiet answer - a version-less dev build
	// with the release check and the install ping off.
	About AboutOptions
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
	// Telemetry is reported to the page verbatim. See TelemetryOptions.
	Telemetry TelemetryOptions
}

// TelemetryOptions is the install ping, as the browser is told about it.
//
// It is a struct rather than a set of booleans because the page has to build a
// request, and the shape it builds depends on the provider: a JSON POST, a
// Measurement Protocol body, or an image whose path carries the version.
type TelemetryOptions struct {
	Enabled    bool   `json:"enabled"`
	Provider   string `json:"provider"`
	Endpoint   string `json:"endpoint"`
	PathPrefix string `json:"path_prefix"`
	// IntervalSeconds is the shortest gap between two pings from one browser. It
	// is seconds rather than a duration string so the page reads no layout of
	// Go's Duration JSON.
	IntervalSeconds int `json:"interval_seconds"`
}

// displayLocation anchors every day-based window ("today") and every calendar
// bucket boundary in the Monitor.
//
// Those windows used to be computed in UTC, which is only correct for an
// operator at UTC+0: for the deployment this serves, "today" started at 08:00
// local and the first eight hours of the operator's day were reported under
// yesterday. The default is therefore a real timezone rather than UTC, and the
// config layer falls back to the default rather than to UTC when the setting is
// unset or unparseable.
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
	mux.HandleFunc("/api/auth/status", authStatusAPIHandler(monitorVerifier))
	mux.HandleFunc("/api/auth/login", authLoginAPIHandler(opt.AuthStore, opt.MonitorJWT, opt.SessionTTL, opt.SecureMonitorCookie))
	mux.HandleFunc("/api/auth/logout", authLogoutAPIHandler(opt.SecureMonitorCookie))
	// A liveness probe must not require an operator token (a container runtime
	// cannot hold one) and must not report anything about the deployment: one
	// fixed JSON object, no store reads.
	mux.HandleFunc("/healthz", healthAPIHandler())
	mux.HandleFunc("/api/auth/check", monitorAuthRequired(authCheckAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/auth/me", monitorAuthRequired(authMeAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/auth/password", monitorAuthRequired(authChangePasswordAPIHandler(opt.AuthStore), monitorVerifier))
	mux.HandleFunc("/api/auth/tokens", monitorAuthRequired(authTokensAPIHandler(opt.AuthStore), monitorVerifier))
	mux.HandleFunc("/api/auth/tokens/", monitorAuthRequired(authTokenDetailAPIHandler(opt.AuthStore), monitorVerifier))
	mux.HandleFunc("/api/overview", monitorAuthRequired(overviewAPIHandler(st), monitorVerifier))
	// The About page is the one page every signed-in role may open: it reports
	// which build is running and where the project lives, and nothing about the
	// deployment. The release lookup behind it is user-initiated and cached; see
	// server_about_release.go.
	mux.HandleFunc("/api/about", monitorAuthRequired(aboutAPIHandler(opt.About, &installIdentity{store: st}), monitorVerifier))
	mux.HandleFunc("/api/version/latest", monitorAuthRequired(versionCheckAPIHandler(opt.About, newReleaseChecker(releaseFeedURL, opt.About.Build)), monitorVerifier))
	mux.HandleFunc("/api/events/summary", monitorAuthRequired(systemEventSummaryAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/events/read-all", monitorAuthRequired(systemEventReadAllAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/events/stream", monitorAuthRequired(systemEventStreamAPIHandler(st), monitorVerifier))
	// The console reads the realtime socket; /api/events/stream stays for
	// integrations that already speak SSE.
	realtime := newRealtimeHub(st)
	mux.HandleFunc("/api/events/ws", monitorAuthRequired(realtimeSocketAPIHandler(realtime), monitorVerifier))
	mux.HandleFunc("/api/events", monitorAuthRequired(systemEventListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/events/", monitorAuthRequired(systemEventDetailAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/responses/function-executors", monitorAdminRequired(responsesFunctionExecutorsAPIHandler(functionExecutorState), monitorVerifier))
	mux.HandleFunc("/api/responses/audit/trace", monitorAuthRequired(responsesAuditTraceAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/responses/audit/tool-calls", monitorAuthRequired(responsesToolCallAuditsAPIHandler(st), monitorVerifier))
	// /api/routing/exchanges and /api/routing/summary were retired (P3 API-only
	// dead-endpoint audit): no UI, MCP or CLI caller remained. Unregistered
	// /api/* paths fall through to appHandler and answer 404.
	mux.HandleFunc("/api/routing/inspect", monitorAuthRequired(routingInspectAPIHandler(st, opt.Router), monitorVerifier))
	mux.HandleFunc("/api/settings/routing", monitorAdminRequired(routingSettingsAPIHandler(st, opt.Router), monitorVerifier))
	mux.HandleFunc("/api/settings/analysis-queue", monitorAdminRequired(analysisQueueAPIHandler(st, opt.AnalysisQueue), monitorVerifier))
	mux.HandleFunc("/api/settings/analysis-queue/reset-backfill", monitorAdminRequired(analysisQueueAPIHandler(st, opt.AnalysisQueue), monitorVerifier))
	mux.HandleFunc("/api/settings/channels", monitorAuthRequired(channelBootstrapSettingsAPIHandler(st, opt.ChannelService), monitorVerifier))
	// The proxy URL may carry credentials and changing it moves every outbound
	// request, so this is admin-only like the rest of the system surface.
	mux.HandleFunc("/api/settings/network-proxy", monitorAdminRequired(networkProxySettingsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/settings/rates-alerts", monitorAdminRequired(ratesAlertsSettingsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/model-aliases/validate", monitorAuthRequired(modelAliasValidateAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/model-aliases", monitorAdminRequired(configurationAPIHandler(st, opt.Router, opt.ChannelService, func(st *store.Store, _ *router.Router, _ *channel.Service) http.HandlerFunc {
		return modelAliasListCreateAPIHandler(st)
	}), monitorVerifier))
	mux.HandleFunc("/api/model-aliases/", monitorAdminRequired(configurationAPIHandler(st, opt.Router, opt.ChannelService, func(st *store.Store, _ *router.Router, _ *channel.Service) http.HandlerFunc {
		return modelAliasDetailAPIHandler(st)
	}), monitorVerifier))
	mux.HandleFunc("/api/traces", monitorAuthRequired(listAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/traces/", monitorAuthRequired(traceAPIHandlerWithSuppression(st, opt.Router, suppressionCheckerFrom(opt.SecretSuppressions), opt.Detectors), monitorVerifier))
	mux.HandleFunc("/api/resources", monitorAuthRequired(resourcesAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/resources/backfill", monitorAdminRequired(resourceBackfillAPIHandler(st), monitorVerifier))
	// Project attribution: the directory a harness declared in its prompt, per
	// session (the list this page reads) and per trace (the detail field).
	mux.HandleFunc("/api/projects", monitorAuthRequired(projectsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/projects/detection", monitorAuthRequired(projectDetectionAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/project-aliases", monitorAdminRequired(projectAliasesAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/projects/backfill", monitorAdminRequired(projectBackfillAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/sessions", monitorAuthRequired(sessionListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/sessions/", monitorAuthRequired(sessionDetailAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/findings", monitorAuthRequired(findingListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis/batch/reanalyze", monitorAdminRequired(analysisBatchReanalyzeAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis/jobs", monitorAuthRequired(analysisJobListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis/jobs/", monitorAuthRequired(analysisJobDetailAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis", monitorAuthRequired(analysisListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/models", monitorAuthRequired(modelListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/models/", monitorAuthRequired(modelDetailAPIHandler(st), monitorVerifier))
	// The model square is the configuration-facing list: every model an enabled
	// channel exposes, with its catalogue card. /api/models above stays the
	// traffic-facing list and is unchanged.
	mux.HandleFunc("/api/model-square", monitorAuthRequired(modelSquareAPIHandler(st), monitorVerifier))
	// /api/secrets/local-key was retired (P3): the CLI `db secret` reads the
	// store directly and was the only operator entry point.
	mux.HandleFunc("/api/secret-masks", monitorAdminRequired(credentialMaskAuditListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/secret-masks/", monitorAdminRequired(credentialMaskAuditDetailAPIHandler(st), monitorVerifier))
	// The global real-to-stand-in mapping file behind 质量 → 遮蔽映射. Unlike the
	// audit rows above, these pairs are not tied to one trace; they are what the
	// vault consults before rendering a new fake.
	mux.HandleFunc("/api/secret-mappings", monitorAdminRequired(secretMappingListAPIHandler(opt.SecretMappings), monitorVerifier))
	mux.HandleFunc("/api/secret-mappings/", monitorAdminRequired(secretMappingDeleteAPIHandler(opt.SecretMappings), monitorVerifier))
	// The false-positive list consulted before a replacement is rendered. It is
	// policy, not an audit: an entry stops masking, and removing it re-enables
	// the rule the next time the value appears.
	mux.HandleFunc("/api/secret-suppressions", monitorAdminRequired(secretSuppressionAPIHandler(opt.SecretSuppressions), monitorVerifier))
	mux.HandleFunc("/api/secret-suppressions/", monitorAdminRequired(secretSuppressionDeleteAPIHandler(opt.SecretSuppressions), monitorVerifier))
	// /api/provider-setup/ (validate/apply) was retired (P3): the create dialog
	// now uses /api/provider-probe plus /api/channels; no live caller remained.
	mux.HandleFunc("/api/provider-probe/report/apply", monitorAdminRequired(providerProbeReportApplyAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-probe/report", monitorAdminRequired(providerProbeReportAPIHandler(st, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-probe", monitorAdminRequired(providerProbeAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/provider-model-test", monitorAdminRequired(providerModelTestAPIHandler(st, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-model-detect", monitorAdminRequired(providerModelDetectAPIHandler(st, opt.ChannelService, opt.Router), monitorVerifier))
	mux.HandleFunc("/api/channels", monitorAdminRequired(channelListCreateAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/channels/", monitorAdminRequired(channelDetailAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-presets", monitorAuthRequired(providerPresetAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/catalog/providers", monitorAuthRequired(providerCatalogAPIHandler(st), monitorVerifier))
	// Channel plugins gate the official catalog only; routing never depends on
	// them. The management surface is admin-only like the other settings.
	mux.HandleFunc("/api/plugins", monitorAdminRequired(pluginsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/plugins/", monitorAdminRequired(pluginDetailAPIHandler(st), monitorVerifier))
	// Detection plugins gate which detectors run (masking, audit, reanalysis);
	// the forwarding core never depends on a plugin identity. Admin-only.
	mux.HandleFunc("/api/detector-plugins", monitorAdminRequired(detectorPluginsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/detector-plugins/stats", monitorAdminRequired(detectorPluginStatsAPIHandler(st, opt.Detectors, opt.SecretMappings, opt.SecretSuppressions), monitorVerifier))
	mux.HandleFunc("/api/detector-plugins/secretmask/test", monitorAdminRequired(detectorSandboxAPIHandler(opt.SecretSuppressions), monitorVerifier))
	mux.HandleFunc("/api/detector-plugins/", monitorAdminRequired(detectorPluginDetailAPIHandler(st, opt.Detectors, opt.SecretMappings), monitorVerifier))
	// The static XIR structure map (质量 → XIR 结构): metadata only, no traffic
	// and no store reads, so any signed-in role can render it. The plugin
	// overlay comes from the admin-only detector-plugins catalog above.
	mux.HandleFunc("/api/xir/structure", monitorAuthRequired(xirStructureAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/upstreams", monitorAuthRequired(upstreamListAPIHandler(st, opt.Router), monitorVerifier))
	mux.HandleFunc("/api/upstreams/", monitorAuthRequired(upstreamDetailAPIHandler(st, opt.Router), monitorVerifier))
	// The system page is admin-only: it exposes process internals, the database
	// statistics and (when armed) statement text.
	mux.HandleFunc("/api/system/runtime", monitorAdminRequired(systemRuntimeAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/system/db", monitorAdminRequired(systemDatabaseAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/system/slow-queries", monitorAdminRequired(systemSlowQueriesAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/system/host", monitorAdminRequired(systemHostAPIHandler(), monitorVerifier))
	// pprof is mounted on the Monitor mux; see registerPprofHandlers.
	if opt.DebugPprofEnabled {
		registerPprofHandlers(mux, monitorVerifier)
	} else {
		mux.HandleFunc("/debug/", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	mux.Handle("/", appHandler())
}

func parseAnalyticsWindow(value string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", startOfDisplayDay(now)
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
func startOfDisplayDay(now time.Time) time.Time {
	year, month, day := now.In(displayLocation).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, displayLocation)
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
	query := r.URL.Query()
	// The window is opt-in rather than defaulted: `GET /api/traces` without the
	// parameter means "every recorded request" and always has, and the console
	// sends the parameter explicitly. Defaulting it here would silently
	// reinterpret every existing caller's request as "today".
	var since time.Time
	if raw := strings.TrimSpace(query.Get("window")); raw != "" {
		_, since = parseAnalyticsWindow(raw)
	}
	return store.ListFilter{
		Since:             since,
		Query:             strings.TrimSpace(query.Get("q")),
		Provider:          strings.TrimSpace(query.Get("provider")),
		Model:             strings.TrimSpace(query.Get("model")),
		Endpoint:          strings.TrimSpace(query.Get("endpoint")),
		SelectedUpstream:  strings.TrimSpace(query.Get("upstream")),
		Harness:           strings.TrimSpace(query.Get("harness")),
		Status:            strings.TrimSpace(query.Get("status")),
		ObservationStatus: strings.TrimSpace(firstNonEmptyLocal(query.Get("observation"), query.Get("observation_status"))),
		MissingUsage:      parseBool(query.Get("missing_usage")),
		MinDurationMs:     int64(parseInt(query.Get("min_duration_ms"), 0)),
		MaxDurationMs:     int64(parseInt(query.Get("max_duration_ms"), 0)),
		MinTTFTMs:         int64(parseInt(query.Get("min_ttft_ms"), 0)),
		MaxTTFTMs:         int64(parseInt(query.Get("max_ttft_ms"), 0)),
		MinTokens:         parseInt(query.Get("min_tokens"), 0),
		MaxTokens:         parseInt(query.Get("max_tokens"), 0),
	}
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status >= 400 {
		payload = withErrorCode(status, payload)
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// withErrorCode adds the stable `code` field to a map-shaped error body. The
// existing `error` string stays exactly as it was (screens and external scripts
// read it); `code` is the machine-readable addition. Non-map payloads are left
// alone: a typed response is not an error envelope.
func withErrorCode(status int, payload interface{}) interface{} {
	code := errorCodeForStatus(status)
	switch typed := payload.(type) {
	case map[string]string:
		out := make(map[string]any, len(typed)+1)
		for key, value := range typed {
			out[key] = value
		}
		if _, ok := out["code"]; !ok {
			out["code"] = code
		}
		return out
	case map[string]any:
		if _, ok := typed["code"]; ok {
			return typed
		}
		out := make(map[string]any, len(typed)+1)
		for key, value := range typed {
			out[key] = value
		}
		out["code"] = code
		return out
	default:
		return payload
	}
}

// errorCodeForStatus is the status-to-code table for handlers that still write
// a plain `{"error": "..."}` body. New code uses apierr and keeps the same
// values, so a client can branch on `code` regardless of which writer answered.
func errorCodeForStatus(status int) apierr.Code {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return apierr.CodeInvalidRequest
	case http.StatusUnauthorized:
		return apierr.CodeMonitorUnauthorized
	case http.StatusForbidden:
		return apierr.CodeForbidden
	case http.StatusNotFound:
		return apierr.CodeNotFound
	case http.StatusMethodNotAllowed:
		return apierr.CodeMethodNotAllowed
	case http.StatusConflict:
		return apierr.CodeConflict
	case http.StatusRequestEntityTooLarge:
		return apierr.CodeRequestTooLarge
	case http.StatusTooManyRequests:
		return apierr.CodeRateLimited
	case http.StatusBadGateway:
		return apierr.CodeBadGateway
	case http.StatusServiceUnavailable:
		return apierr.CodeUnavailable
	case http.StatusGatewayTimeout:
		return apierr.CodeGatewayTimeout
	default:
		return apierr.CodeInternal
	}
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
	if v == "" {
		return "/"
	}
	clean := filepath.ToSlash(filepath.Clean(v))
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	return clean
}
