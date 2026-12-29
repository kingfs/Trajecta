package cli

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/spf13/cobra"
)

const (
	statusTargetMonitor  = "monitor"
	statusTargetProxy    = "proxy"
	statusHealthPath     = "/healthz"
	statusDefaultTimeout = 3 * time.Second
	statusMaxBodyBytes   = 4 << 10
)

type statusOptions struct {
	configPath string
	format     string
	stdout     io.Writer
	target     string
	timeout    time.Duration
}

// statusResult is the machine-readable answer of `trajecta status`. It reports
// only the probed listener and the fixed health endpoint, never request or
// configuration secrets.
type statusResult struct {
	Target     string `json:"target"`
	URL        string `json:"url"`
	Status     string `json:"status"`
	StatusCode int    `json:"status_code"`
	LatencyMS  int64  `json:"latency_ms"`
}

type statusTarget struct {
	name string
	url  string
}

func newStatusCommand(runtime *Runtime) *cobra.Command {
	opts := statusOptions{}
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Probe a running server's /healthz endpoint",
		Long: `Probe a running listener's /healthz endpoint and exit 0 only when it
answers HTTP 200 with {"status":"ok"}.

The command reads the same configuration as serve, including TRAJECTA_*
environment overrides, so it follows the configured port, TLS pair and scheme.
It is intended as the container healthcheck: unlike a TCP connect check, the
probe completes the TLS handshake and the HTTP exchange, so the TLS listener
does not log a handshake EOF for every probe interval.

By default the Monitor listener is probed; use --target proxy to probe the LLM
proxy listener instead. The probe connects to 127.0.0.1 and is a local liveness
check, not a remote API client: HTTPS certificate verification is deliberately
skipped because the default deployment serves a generated self-signed pair and
an operator pair may only name an external host.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.configPath = runtime.ConfigPath()
			opts.format = runtime.OutputFormat()
			opts.stdout = cmd.OutOrStdout()
			if err := validateStatusOptions(opts); err != nil {
				return err
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return RunCode(func() int {
				return runStatusWithOptions(ctx, opts)
			})
		},
	}
	cmd.Flags().StringVar(&opts.target, "target", statusTargetMonitor, "Listener to probe: monitor or proxy")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", statusDefaultTimeout, "Probe timeout (for example 3s)")
	return cmd
}

func validateStatusOptions(opts statusOptions) error {
	switch strings.ToLower(strings.TrimSpace(opts.target)) {
	case statusTargetMonitor, statusTargetProxy:
	default:
		return UsageError("--target must be one of: monitor, proxy", "target")
	}
	if opts.timeout <= 0 {
		return UsageError("--timeout must be greater than 0", "timeout")
	}
	return nil
}

func runStatusWithOptions(ctx context.Context, opts statusOptions) int {
	cfg, err := config.Load(opts.configPath)
	if err != nil {
		slog.Error("Failed to load config", "path", opts.configPath, "error", err)
		return 1
	}
	target, err := resolveStatusTarget(cfg, opts.target)
	if err != nil {
		slog.Error("Resolve health probe target failed", "target", opts.target, "error", err)
		return 1
	}
	result, err := probeStatus(ctx, target, opts.timeout)
	if err != nil {
		slog.Error("Health check failed", "target", target.name, "url", target.url, "error", err)
		return 1
	}
	if err := WriteResult(stdoutOrDefault(opts.stdout), opts.format, "status", result, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "%s %s: healthy (%dms)\n", result.Target, result.URL, result.LatencyMS)
		return err
	}); err != nil {
		slog.Error("Write status result failed", "error", err)
		return 1
	}
	return 0
}

// resolveStatusTarget maps the configured listener to its loopback health URL.
// The port and scheme come from the same Config helpers serve uses, so a
// Monitor that inherits server.tls_* or an env override is probed correctly.
func resolveStatusTarget(cfg *config.Config, target string) (statusTarget, error) {
	if cfg == nil {
		return statusTarget{}, fmt.Errorf("configuration is empty")
	}
	if err := cfg.ValidateTLS(); err != nil {
		return statusTarget{}, err
	}
	switch strings.ToLower(strings.TrimSpace(target)) {
	case statusTargetMonitor:
		port := strings.TrimSpace(cfg.Monitor.Port)
		if port == "" {
			return statusTarget{}, fmt.Errorf("monitor.port is not configured; set monitor.port or probe --target proxy")
		}
		return statusTarget{name: statusTargetMonitor, url: statusURL(cfg.MonitorScheme(), port)}, nil
	case statusTargetProxy:
		port := strings.TrimSpace(cfg.Server.Port)
		if port == "" {
			return statusTarget{}, fmt.Errorf("server.port is not configured")
		}
		return statusTarget{name: statusTargetProxy, url: statusURL(cfg.ProxyScheme(), port)}, nil
	default:
		return statusTarget{}, UsageError("--target must be one of: monitor, proxy", "target")
	}
}

func statusURL(scheme, port string) string {
	return (&url.URL{
		Scheme: strings.TrimSuffix(scheme, "://"),
		Host:   net.JoinHostPort("127.0.0.1", port),
		Path:   statusHealthPath,
	}).String()
}

func probeStatus(ctx context.Context, target statusTarget, timeout time.Duration) (statusResult, error) {
	transport := httpx.ProxyTransport(nil)
	// Local liveness probe: the endpoint is fixed and loopback-only, no
	// credentials are sent, and the default pair is a self-signed placeholder.
	// Completing the handshake is what prevents the server-side handshake EOF
	// log; verifying the certificate is not part of a liveness check.
	transport.TLSClientConfig = &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
	}
	client := httpx.NewClient(httpx.ClientOptions{
		Timeout:    timeout,
		Transport:  transport,
		MaxRetries: -1,
		UserAgent:  "Trajecta/" + Version,
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.url, nil)
	if err != nil {
		return statusResult{}, err
	}
	start := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return statusResult{}, err
	}
	defer response.Body.Close()
	latency := time.Since(start).Milliseconds()

	body, err := io.ReadAll(io.LimitReader(response.Body, statusMaxBodyBytes))
	if err != nil {
		return statusResult{}, fmt.Errorf("read %s response: %w", target.url, err)
	}
	if response.StatusCode != http.StatusOK {
		return statusResult{}, fmt.Errorf("GET %s returned HTTP %d", target.url, response.StatusCode)
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return statusResult{}, fmt.Errorf("GET %s returned an invalid health payload: %w", target.url, err)
	}
	if payload.Status != "ok" {
		return statusResult{}, fmt.Errorf("GET %s reported status %q", target.url, payload.Status)
	}
	return statusResult{
		Target:     target.name,
		URL:        target.url,
		Status:     payload.Status,
		StatusCode: response.StatusCode,
		LatencyMS:  latency,
	}, nil
}
