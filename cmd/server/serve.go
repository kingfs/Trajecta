package main

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kingfs/Trajecta/internal/appdb"
	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/cli"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/httpsecurity"
	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/jobqueue"
	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/proxy"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/queue/factory"
	"github.com/kingfs/Trajecta/internal/reanalysis"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/tlsutil"
	"github.com/spf13/cobra"
)

func newServeCommand(runtime *cli.Runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Start the proxy, recorder, monitor, and MCP management endpoints",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cli.RunCode(func() int {
				return runServeWithConfig(runtime.ConfigPath())
			})
		},
	}
}

func runServeWithConfig(configPath string) int {
	cfg, err := config.Load(configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", configPath, "error", err)
		return 1
	}
	// The trace readers must enforce the configured output directory for every
	// path the Monitor and the parse workers open. This used to be described as
	// a startup call in the cassette package but was never wired, so the root
	// check was effectively disabled.
	cassette.Configure(cfg.TraceOutputDir())
	if err := config.ValidateServe(cfg); err != nil {
		slog.Error("Invalid serve config", "error", err)
		return 1
	}
	proxyCert, proxyKey := cfg.ProxyTLSPair()
	monitorCert, monitorKey := cfg.MonitorTLSPair()
	for _, pair := range [][2]string{{proxyCert, proxyKey}, {monitorCert, monitorKey}} {
		if pair[0] == "" {
			continue
		}
		created, err := tlsutil.EnsureSelfSigned(pair[0], pair[1])
		if err != nil {
			slog.Error("Listener TLS certificate is unusable", "cert", pair[0], "error", err)
			return 1
		}
		if created {
			slog.Warn("Generated a self-signed listener certificate; replace it with a trusted pair", "cert", pair[0], "key", pair[1])
		}
		if _, err := tls.LoadX509KeyPair(pair[0], pair[1]); err != nil {
			slog.Error("Invalid listener TLS certificate/key", "cert", pair[0], "error", err)
			return 1
		}
	}

	if cfg.DatabaseAutoMigrate() {
		// Announce it before blocking. Migrations run ahead of the first
		// "Starting LLM Proxy..." line, so a migration that takes minutes - or
		// that never returns, which is what a pathological plan looks like from
		// the outside - otherwise presents as a process that started cleanly,
		// printed nothing, and sat at 0% CPU while the database burned a core.
		slog.Info("Applying application database migrations...", "driver", cfg.DatabaseDriver())
		if err := appdb.MigrateUp(cfg, 0); err != nil {
			slog.Error("Failed to migrate application database", "error", err)
			return 1
		}
	}

	slog.Info("Starting LLM Proxy...", "version", Version, "go_version", "1.26+")

	authStore, err := appdb.OpenAuthStore(cfg)
	if err != nil {
		slog.Error("Failed to initialize auth store", "error", err)
		return 1
	}
	defer authStore.Close()

	traceStore, err := store.NewWithDatabaseOptions(
		cfg.TraceOutputDir(),
		cfg.DatabaseDriver(),
		cfg.DatabaseDSN(),
		cfg.DatabaseMaxOpenConns(),
		cfg.DatabaseMaxIdleConns(),
		store.DatabaseOptions{
			AutoMigrate:           false,
			UseSessionSummaryRead: cfg.DatabaseUseSessionSummaryRead(),
			// The Monitor's list and analytics reads share this process with the
			// proxy. A separate, bounded pool keeps a cold page - a 30-day
			// Overview measured 14 s on this deployment's rotational disk - from
			// holding every connection the proxy needs to persist a recording.
			ReadMaxOpenConns:     cfg.DatabaseReadMaxOpenConns(),
			ReadMaxIdleConns:     cfg.DatabaseReadMaxIdleConns(),
			ReadStatementTimeout: cfg.DatabaseReadStatementTimeout(),
		},
	)
	if err != nil {
		slog.Error("Failed to initialize trace store", "error", err)
		return 1
	}
	defer func() {
		// The derived read models are maintained through a deferred queue, so a
		// clean shutdown settles it before the database handle goes away.
		traceStore.FlushDerivedRefresh()
		traceStore.Close()
	}()

	// The task ledger lives in the application database; the queue only wakes
	// workers. Open the broker before anything can enqueue work. The embedded
	// mode starts a NATS server inside this process and connects in process (no
	// TCP port); external mode uses the configured NATS deployment.
	queueBackendName := cfg.QueueBackend()
	queueMode := cfg.QueueMode()
	queueBroker, err := factory.FromConfig(context.Background(), cfg, slog.Default(), "trajecta-serve")
	if err != nil {
		slog.Error("Failed to start task queue", "backend", queueBackendName, "mode", queueMode, "error", err)
		return 1
	}
	// Registered before the background-wait defer: on shutdown the queue stays
	// up while in-flight handlers, the relay and the recorder's finalize queue
	// drain, and closes after those goroutines have stopped.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := queueBroker.Close(closeCtx); err != nil {
			slog.Warn("Task queue did not close cleanly", "error", err)
		}
	}()
	dispatcher := jobqueue.NewDispatcher(queueBroker)
	traceStore.SetTaskDispatcher(dispatcher)
	queueLogAttrs := []any{"backend", queueBackendName}
	if queueBackendName == config.QueueBackendNATS {
		queueLogAttrs = append(queueLogAttrs, "mode", queueMode, "stream_prefix", cfg.QueueStreamPrefix())
		if queueMode == config.QueueModeEmbedded {
			queueLogAttrs = append(queueLogAttrs, "embedded_store_dir", cfg.QueueEmbeddedStoreDir())
		}
	}
	slog.Info("Task queue started", queueLogAttrs...)

	// The outbound proxy is an application setting, so it can only be read once
	// the store exists. Install the default transport here, before the first
	// outbound call: every client without an explicit transport follows it, and
	// http.DefaultTransport's proxy function reads the policy per request, so a
	// settings update takes effect without a restart.
	if err := netproxy.Load(context.Background(), traceStore); err != nil {
		slog.Warn("Failed to load network proxy settings; outbound requests stay direct", "error", err)
	}
	netproxy.InstallDefaultTransport()
	if settings := netproxy.Current(); settings.Enabled {
		slog.Info("Outbound network proxy enabled",
			"http_proxy", netproxy.RedactedProxyURL(settings.HTTPProxy),
			"https_proxy", netproxy.RedactedProxyURL(settings.EffectiveHTTPSProxy()),
			"no_proxy", settings.NoProxy,
		)
	}

	syncCtx, cancelSync := context.WithCancel(context.Background())
	var background sync.WaitGroup
	defer func() {
		cancelSync()
		background.Wait()
	}()
	// The detection-plugin runtime publishes the enabled detector set to the
	// masking coordinator, the audit projection and the reanalysis runner. A
	// load failure is non-fatal: those paths fall back to the builtin vault
	// detector and the builtin analysis runner, so a bad settings row cannot
	// block startup.
	detectorRuntime, err := detector.NewRuntime(context.Background(), traceStore)
	if err != nil {
		// Keep masking running with the compiled defaults rather than disabling
		// the runtime: a nil runtime makes the hot path fall back to a bare
		// Vault, which would silently ignore disabled_rules and disable_pii.
		slog.Error("Failed to compile stored detection plugins; using builtin defaults", "error", err)
		fallback, fallbackErr := detector.NewRuntimeFromConfig(detector.DefaultConfig())
		if fallbackErr != nil {
			slog.Error("Failed to compile builtin detection defaults", "error", fallbackErr)
			detectorRuntime = nil
		} else {
			detectorRuntime = fallback
		}
	}
	// One policy holder is shared by the consumer runtime and the Monitor: the
	// backfill pacing and parse retry bound can change while the process runs.
	// Fresh parse and reanalysis are dispatched by the queue and have no polling
	// cadence to tune.
	analysisQueueSettings := observeworker.NewRuntimeSettings(traceStore.LoadAnalysisQueueSettings(context.Background()))
	parseWorker := observeworker.NewParser(traceStore, observeworker.Options{
		Settings:  analysisQueueSettings,
		Detectors: detectorRuntime,
		AutoScan:  cfg.Analysis.AutoScanFindings,
	})
	backfillPlanner := observeworker.NewBackfillPlanner(traceStore, analysisQueueSettings)
	analysisWorker := reanalysis.NewWorker(traceStore, reanalysis.WorkerOptions{
		DetectorRuntime: detectorRuntime,
	})
	runner := jobqueue.NewRunner(jobqueue.RunnerOptions{
		Backend:  queueBroker,
		Parser:   parseWorker,
		Planner:  backfillPlanner,
		Analysis: analysisWorker,
		Settings: analysisQueueSettings,
	})
	// The relay only re-announces queued ledger rows whose publish did not
	// happen on the write path (CLI enqueues, imports, a failed publish). It
	// never claims or executes work; workers consume broker messages.
	background.Add(1)
	go func() {
		defer background.Done()
		dispatcher.RunRelay(syncCtx, traceStore, time.Second)
	}()
	background.Add(1)
	go func() {
		defer background.Done()
		if err := runner.Run(syncCtx); err != nil && syncCtx.Err() == nil {
			slog.Error("Task queue runner stopped", "error", err)
		}
	}()
	// One startup reconciliation heals credential-masked notifications written by
	// older builds. Live writes are handled atomically by the mask.audit event
	// consumer, so no periodic scan is needed.
	startCredentialMaskEventReconciliation(syncCtx, traceStore, 0, &background)

	channelService := channel.NewService(traceStore)
	routerCfg, err := routerConfigFromChannels(cfg, channelService)
	if err != nil {
		slog.Error("Failed to build router config from channels", "error", err)
		return 1
	}
	if err := validateServeRouterConfig(cfg, routerCfg); err != nil {
		// Non-fatal by design: without an eligible chat completions upstream the
		// local Responses server simply cannot serve /v1/responses, but the
		// process must still start so operators can reach the management UI and
		// fix channel configuration. Request-time routing reports the concrete
		// per-request failure when no Responses route is available.
		slog.Warn("Local Responses server has no eligible chat completions upstream; starting anyway", "error", err)
	}

	rtr, err := router.New(routerCfg)
	if err != nil {
		slog.Error("Invalid upstream config", "error", err)
		return 1
	}
	if err := rtr.Initialize(); err != nil {
		slog.Error("Failed to initialize upstream router", "error", err)
		return 1
	}
	defer rtr.Close()
	rtr.StartBackgroundRefresh()
	logResolvedTargets(rtr)

	functionExecutorManager, err := buildResponsesFunctionExecutorManager(context.Background(), cfg, traceStore)
	if err != nil {
		slog.Error("Failed to initialize responses function executor registry", "error", err)
		return 1
	}

	// A personal token handed to an SDK only needs the forwarding plane. The
	// scoped verifier keeps a proxy token out of /mcp even though both surfaces
	// share the same auth store.
	// The recorder's capacity policy is process-wide and operator-set once at
	// startup: trace.min_free_bytes refuses a recording before it starts and
	// trace.response_body_limit_bytes refuses one whose response is over budget.
	// Both refuse rather than truncate; the cassette is the evidence of record.
	recorder.SetCapacityLimits(cfg.Trace.MinFreeBytes, cfg.Trace.ResponseBodyLimitBytes)
	handler, err := proxy.NewHandlerWithAuth(cfg, traceStore, rtr, auth.ScopedVerifier(authStore, auth.ScopeProxy), functionExecutorManager)
	if err != nil {
		slog.Error("Failed to create proxy handler", "error", err)
		return 1
	}
	handler.SetDetectorRuntime(detectorRuntime)
	// The recorder publishes mask.audit events once a trace has its final id.
	// The matching consumer runs in this process and writes the audit rows; the
	// trace index transaction also committed the durable pending rows, so the
	// pending worker below repairs any event that is lost, expires or exhausts
	// its delivery budget, and a publish failure still falls back to the
	// recorder's in-process audit queue.
	handler.SetEventBus(queueBroker)
	background.Add(1)
	go func() {
		defer background.Done()
		if err := handler.ConsumeMaskAuditEvents(syncCtx, slog.Default()); err != nil && syncCtx.Err() == nil {
			slog.Error("Mask audit event consumer stopped", "error", err)
		}
	}()
	background.Add(1)
	go func() {
		defer background.Done()
		handler.RunMaskAuditPendingWorker(syncCtx, slog.Default())
	}()
	// Registered after the trace store's cleanup, so it runs first: the mapping
	// append queue must be flushed while its file is still open, and the trace
	// store close that follows is unrelated to it.
	defer func() {
		if err := handler.Close(); err != nil {
			slog.Warn("Secret mapping store did not close cleanly", "error", err)
		}
	}()

	// The management server is built after the proxy handler because the
	// 质量 → 遮蔽映射 / 抑制名单 pages read the vault the handler owns: bbolt
	// holds an exclusive lock, so the Monitor cannot open the mapping file
	// itself.
	var managementSrv *http.Server
	var queueStats queue.StatsProvider
	if provider, ok := queueBroker.(queue.StatsProvider); ok {
		queueStats = provider
	}
	// Store writes are turned into ephemeral traffic/events notifications on the
	// shared bus. The Monitor WebSocket hub subscribes to that bus while tabs are
	// connected; with no tabs the notifications are simply dropped. System
	// samples are produced locally by the hub and never cross this bridge.
	background.Add(1)
	go func() {
		defer background.Done()
		monitor.RunStoreNotificationBridge(syncCtx, traceStore, queueBroker)
	}()
	if cfg.Monitor.Port != "" {
		var secretMappings monitor.SecretMappingAdmin
		var secretSuppressions monitor.SecretSuppressionAdmin
		if vault := handler.SecretVault(); vault != nil && vault.MappingAdmin() != nil {
			secretMappings = vault
			secretSuppressions = vault
		}
		mux := newManagementMuxWithPlayground(traceStore, rtr, cfg, functionExecutorManager, secretMappings, secretSuppressions, detectorRuntime, parseWorker.Settings(), queueStats, queueBroker, handler, authStore)
		managementSrv = newManagementHTTPServer(cfg, httpsecurity.Monitor(mux))
		go func(srv *http.Server, certFile, keyFile string) {
			addr := srv.Addr
			slog.Info("Management server started", "addr", addr, "monitor_url", cfg.MonitorScheme()+"localhost"+addr, "mcp_path", effectiveMCPPath(cfg))
			if err := serveHTTP(srv, certFile, keyFile); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("Monitor server failed", "error", err)
			}
		}(managementSrv, monitorCert, monitorKey)
	}

	// Cassettes are indexed when they are recorded; the vault is no longer
	// walked on a timer. `trajecta analyze scan-cassettes` is the explicit
	// one-off recovery/backfill path for recordings that were never indexed or
	// parsed (see docs/NATS_QUEUE.md).

	// Finalising a recording rewrites the whole cassette to put its prelude in
	// front of the record, then writes the trace index row and enqueues the parse
	// job. That work is as large as the response body, so it runs on a bounded
	// background queue instead of on the request goroutine, which would otherwise
	// hold the client connection long after the last byte was delivered. The
	// queue falls back to finalising inline when it is full, so a recording is
	// never dropped for the sake of latency.
	handler.StartFinalizeWorkers()

	// The derived read models (session summaries) are rebuilt by a background
	// flusher rather than by whichever read happens to arrive next. The write path
	// already defers that rebuild because it costs about as much as the rest of the
	// recording; without this the cost simply moved to a page render.
	traceStore.StartDerivedRefresh()

	addr := ":" + cfg.Server.Port
	srv := newProxyHTTPServer(cfg, httpsecurity.Common(handler))

	// SIGTERM/SIGINT drain the in-flight requests before the deferred cleanup runs.
	// Without this the process died on the first signal: http.Server never stopped
	// accepting, the request that was being proxied was cut mid-stream, and every
	// deferred step below - settling the derived read models, closing the store,
	// stopping the parse and analysis workers - was skipped, so a recording that had
	// been written but not yet finalised with its prelude stayed unusable. A second
	// signal ends the process immediately, which is what an operator reaching for a
	// stuck shutdown expects.
	shutdownCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	go func() {
		<-shutdownCtx.Done()
		stopSignals()
		slog.Info("Shutdown signal received, draining in-flight requests", "timeout", gracefulShutdownTimeout)
		gracefulShutdown(gracefulShutdownTimeout, srv, managementSrv)
	}()

	warnRawCassetteStorage(cfg.TraceOutputDir())
	warnInsecureListeners(cfg)
	slog.Info("Server listening", "addr", addr, "trace_output_dir", cfg.TraceOutputDir(), "database_driver", cfg.DatabaseDriver())
	if err := serveHTTP(srv, proxyCert, proxyKey); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("Server failed", "error", err)
		return 1
	}

	// The HTTP servers have stopped, so nothing new can be queued. Drain the
	// finalize queue before the deferred cleanup closes the store: finalising a
	// recording writes its index row and enqueues its parse job, and both need a
	// live store. A recording that is still a record-first fragment after a hard
	// kill cannot be repaired, because the metadata that becomes its prelude only
	// ever existed in memory.
	finalizeCtx, cancelFinalize := context.WithTimeout(context.Background(), recorder.FinalizeTimeout)
	defer cancelFinalize()
	if err := handler.FinalizeRecordings(finalizeCtx); err != nil {
		slog.Warn("Recorder finalize queue did not drain cleanly", "error", err)
	}
	if stats := handler.FinalizeStats(); stats.Queued > 0 || stats.Inline > 0 || stats.AuditQueued > 0 || stats.AuditInline > 0 ||
		stats.MaskAuditBatches > 0 || stats.MaskAuditFailures > 0 || stats.MaskAuditPending > 0 {
		slog.Info("Recorder queues drained",
			"queued", stats.Queued, "inline", stats.Inline, "still_queued", stats.Depth,
			"audit_queued", stats.AuditQueued, "audit_inline", stats.AuditInline,
			"audit_retried", stats.AuditRetried, "audit_still_queued", stats.AuditDepth,
			"mask_audit_batches", stats.MaskAuditBatches, "mask_audit_records", stats.MaskAuditRecords,
			"mask_audit_failures", stats.MaskAuditFailures, "mask_audit_retries", stats.MaskAuditRetries,
			"mask_audit_pending", stats.MaskAuditPending)
	}
	return 0
}

// gracefulShutdownTimeout bounds how long a drain may take. The container's own grace
// period is the outer bound: a stream that legitimately runs longer than this is cut
// here, and one that runs longer than the grace period is killed by the runtime.
const gracefulShutdownTimeout = 30 * time.Second

// gracefulShutdown stops each server from accepting new connections and waits for the
// requests already in flight to finish, up to timeout. Anything still running when the
// timeout expires is dropped, so a stuck upstream cannot hold the process open.
func gracefulShutdown(timeout time.Duration, servers ...*http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, srv := range servers {
		if srv == nil {
			continue
		}
		wg.Add(1)
		go func(srv *http.Server) {
			defer wg.Done()
			if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
				slog.Warn("HTTP server shutdown did not complete cleanly", "addr", srv.Addr, "error", err)
			}
		}(srv)
	}
	wg.Wait()
}

// serveHTTP starts srv, terminating TLS itself when a certificate pair is
// supplied. The pair is re-read when its files change, so replacing a
// certificate does not require a restart. A certificate without a key (or the
// reverse) is a configuration error, not a silent downgrade to plaintext.
func serveHTTP(srv *http.Server, certFile, keyFile string) error {
	certFile, keyFile = strings.TrimSpace(certFile), strings.TrimSpace(keyFile)
	if certFile == "" && keyFile == "" {
		return srv.ListenAndServe()
	}
	reloader, err := tlsutil.NewReloader(certFile, keyFile)
	if err != nil {
		return err
	}
	srv.TLSConfig = &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: reloader.GetCertificate,
	}
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	// Empty file names keep net/http's HTTP/2 setup and make it use
	// TLSConfig.GetCertificate instead of reading the files a second time.
	return srv.ServeTLS(listener, "", "")
}

// isNonLoopbackListenAddress reports whether addr binds beyond loopback.
// An empty host, 0.0.0.0 and :: all mean every interface.
func isNonLoopbackListenAddress(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" || host == "0.0.0.0" || host == "::" {
		return true
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

func warnInsecureListeners(cfg *config.Config) {
	if cfg == nil {
		return
	}
	if cfg.Server.Port != "" && isNonLoopbackListenAddress(":"+cfg.Server.Port) && cfg.ProxyScheme() != "https://" {
		slog.Warn("Proxy listener is bound to a non-loopback interface without TLS; set server.tls_cert/server.tls_key or firewall the port",
			"addr", ":"+cfg.Server.Port)
	}
	if cfg.Monitor.Port != "" && isNonLoopbackListenAddress(":"+cfg.Monitor.Port) && cfg.MonitorScheme() != "https://" {
		slog.Warn("Monitor listener is bound to a non-loopback interface without TLS; set monitor.tls_cert/monitor.tls_key or firewall the port",
			"addr", ":"+cfg.Monitor.Port)
	}
}

// warnRawCassetteStorage tells the operator what the trace directory contains
// and warns when the root is readable by group or other users. Cassettes
// themselves are private (0700 directories, 0600 files), but a permissive root
// and its backups still expose them.
func warnRawCassetteStorage(outputDir string) {
	slog.Warn("Cassette recordings preserve original HTTP request and response data, including credentials and user content; protect the trace directory, database, backups, and mounted volumes",
		"trace_output_dir", outputDir,
		"debug_mask_key", "deprecated and does not redact recordings")
	info, err := os.Stat(outputDir)
	if err == nil && info.IsDir() && info.Mode().Perm()&0o077 != 0 {
		slog.Warn("Trace output directory is accessible to group/other users; cassette subdirectories are created private, but restrict this root and its backups",
			"trace_output_dir", outputDir, "mode", info.Mode().Perm())
	}
}

// newProxyHTTPServer builds the HTTP server that serves proxied model traffic.
//
// It carries no write deadline by default. `http.Server.WriteTimeout` spans the
// whole response write rather than the gap between writes, so a fixed value
// truncates every response that legitimately runs longer, which for this server
// is the normal case: a proxied chat completion, the local Responses runtime's
// SSE stream and a long reasoning turn all can. The client saw the connection
// close mid-body with no protocol error it could interpret. What bounds a
// request instead is the caller (the outbound upstream request carries the
// incoming request context, so a cancelled SDK call cancels the upstream call)
// plus the transport's dial and TLS timeouts. An operator that wants a hard cap
// sets `server.write_timeout`.
func newProxyHTTPServer(cfg *config.Config, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              ":" + cfg.Server.Port,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.ServerReadTimeout(),
		WriteTimeout:      cfg.ServerWriteTimeout(),
		IdleTimeout:       2 * time.Minute,
	}
}

// newManagementHTTPServer builds the Monitor/API/MCP server. It carries no write
// deadline because `GET /api/events/stream` is a long-lived SSE response that a
// fixed deadline closed on schedule.
func newManagementHTTPServer(cfg *config.Config, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              ":" + cfg.Monitor.Port,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       2 * time.Minute,
	}
}

func buildResponsesFunctionExecutorManager(ctx context.Context, cfg *config.Config, traceStore *store.Store) (*functionexec.Manager, error) {
	base := cfg.ResponsesFunctionExecutorsConfig()
	if traceStore != nil {
		snapshot, ok, err := traceStore.LoadResponsesFunctionExecutorConfigSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		if ok {
			base = functionexec.ApplySafeOverlay(base, snapshot)
			slog.Info("Loaded persisted responses function executor overlay")
		}
	}
	return functionexec.NewManager(base)
}

// startCredentialMaskEventReconciliation heals a credential_masked notification
// that predates this build or whose live write was lost, without putting the
// scan on the request path. It runs once at startup so an existing audit table
// shows up in the event feed as soon as the server can answer. The pass inserts
// missing events only, so running it again cannot inflate an occurrence count or
// overwrite a status a reader set; the one-time repair before it only reopens
// events the old permanent-mute semantics left ignored.
//
// A positive interval keeps an optional slow backstop for deployments that want
// one; serve passes zero because the live mask.audit event consumer writes the
// audit row and its notification in one transaction.
func startCredentialMaskEventReconciliation(ctx context.Context, st *store.Store, interval time.Duration, wg *sync.WaitGroup) {
	if st == nil {
		return
	}
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		if wg != nil {
			defer wg.Done()
		}
		run := func(reason string) {
			inserted, err := st.ReconcileCredentialMaskEvents()
			if err != nil {
				slog.Warn("Credential mask event reconciliation failed", "reason", reason, "error", err)
				return
			}
			if inserted > 0 {
				slog.Info("Recovered credential mask events", "reason", reason, "inserted", inserted)
			}
		}

		repairCredentialMaskEventVisibilityOnce(ctx, st)
		backfillCredentialMaskEventStatesOnce(ctx, st)
		run("startup")
		if interval <= 0 {
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run("periodic")
			}
		}
	}()
}

// credentialMaskVisibilityRepairKey marks the one-time repair that reopens the
// credential_masked events an older build let a reader ignore permanently. The
// marker keeps a restart from undoing an ignore the reader makes under the new
// per-occurrence semantics.
const credentialMaskVisibilityRepairKey = "system_events.credential_mask_visibility_repaired_v1"

// repairCredentialMaskEventVisibilityOnce runs the repair at most once per
// database. A failed update leaves the marker unset, so the next startup retries;
// a failed marker write after a successful update only means the update runs
// again, and it is idempotent because it matches ignored credential events only.
func repairCredentialMaskEventVisibilityOnce(ctx context.Context, st *store.Store) {
	if st == nil {
		return
	}
	var done bool
	found, err := st.LoadAppSettingJSON(ctx, credentialMaskVisibilityRepairKey, &done)
	if err != nil {
		slog.Warn("Credential mask event visibility repair skipped", "error", err)
		return
	}
	if found && done {
		return
	}
	reopened, err := st.ReopenIgnoredCredentialMaskEvents()
	if err != nil {
		slog.Warn("Credential mask event visibility repair failed", "error", err)
		return
	}
	if err := st.SaveAppSettingJSON(ctx, credentialMaskVisibilityRepairKey, true); err != nil {
		slog.Warn("Credential mask event visibility repair marker not saved", "error", err)
		return
	}
	if reopened > 0 {
		slog.Info("Reopened ignored credential mask events", "count", reopened)
	}
}

// credentialMaskStateBackfillKey marks the one-time move from the old
// rule-level status to per-occurrence state. The visibility repair runs first,
// so ignored events it reopened are unread and are not seeded back as ignored.
const credentialMaskStateBackfillKey = "system_events.credential_mask_occurrence_states_backfilled_v1"

func backfillCredentialMaskEventStatesOnce(ctx context.Context, st *store.Store) {
	if st == nil {
		return
	}
	var done bool
	found, err := st.LoadAppSettingJSON(ctx, credentialMaskStateBackfillKey, &done)
	if err != nil {
		slog.Warn("Credential mask occurrence backfill skipped", "error", err)
		return
	}
	if found && done {
		return
	}
	inserted, err := st.BackfillCredentialMaskEventStates()
	if err != nil {
		slog.Warn("Credential mask occurrence backfill failed", "error", err)
		return
	}
	if err := st.SaveAppSettingJSON(ctx, credentialMaskStateBackfillKey, true); err != nil {
		slog.Warn("Credential mask occurrence backfill marker not saved", "error", err)
		return
	}
	if inserted > 0 {
		slog.Info("Backfilled credential mask occurrence states", "count", inserted)
	}
}

// validateServeRouterConfig reports router-level configuration problems that
// make the local Responses server unusable. It is a preflight diagnostic, not a
// startup gate: callers log the returned error as a warning so the process still
// boots and the management UI stays reachable for reconfiguration.
func validateServeRouterConfig(cfg *config.Config, routerCfg *config.Config) error {
	if cfg != nil {
		if err := router.ValidateLocalResponsesServerBackendConfig(routerCfg); err != nil {
			return err
		}
	}
	return nil
}

// routerConfigFromChannels builds the router input exclusively from the
// application database. YAML no longer configures channels: the configuration
// file only names the database and process settings.
func routerConfigFromChannels(cfg *config.Config, channelService *channel.Service) (*config.Config, error) {
	targets, err := channelService.RuntimeTargetsTolerant()
	if err != nil {
		return nil, err
	}
	routerCfg := *cfg
	routerCfg.Upstream = config.UpstreamConfig{}
	routerCfg.Upstreams = targets
	return &routerCfg, nil
}
