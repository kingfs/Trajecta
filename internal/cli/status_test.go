package cli

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/tlsutil"
)

type statusTestConfig struct {
	serverPort  string
	serverCert  string
	serverKey   string
	monitorPort string
	monitorCert string
	monitorKey  string
}

func writeStatusTestConfig(t *testing.T, dir string, cfg statusTestConfig) string {
	t.Helper()
	body := fmt.Sprintf(`server:
  port: %q
  tls_cert: %q
  tls_key: %q
monitor:
  port: %q
  tls_cert: %q
  tls_key: %q
database:
  driver: sqlite
trace:
  output_dir: %q
`, cfg.serverPort, cfg.serverCert, cfg.serverKey,
		cfg.monitorPort, cfg.monitorCert, cfg.monitorKey, dir)
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return path
}

func writeStatusTestCertPair(t *testing.T, dir string) (string, string) {
	t.Helper()
	certPEM, keyPEM, err := tlsutil.SelfSignedPEM()
	if err != nil {
		t.Fatalf("SelfSignedPEM() error = %v", err)
	}
	certPath := filepath.Join(dir, "active.crt")
	keyPath := filepath.Join(dir, "active.key")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("WriteFile(cert) error = %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("WriteFile(key) error = %v", err)
	}
	return certPath, keyPath
}

func newStatusTestTLSServer(t *testing.T, handler http.Handler, certPath, keyPath string, errorLog io.Writer) *httptest.Server {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatalf("LoadX509KeyPair() error = %v", err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	if errorLog != nil {
		server.Config.ErrorLog = log.New(errorLog, "", 0)
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func statusHealthHandler(requests *int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if requests != nil {
			atomic.AddInt32(requests, 1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
}

func statusTestServerPort(t *testing.T, rawURL string) string {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("url.Parse(%q) error = %v", rawURL, err)
	}
	if parsed.Port() == "" {
		t.Fatalf("url %q has no port", rawURL)
	}
	return parsed.Port()
}

func TestStatusCommandProbesHTTPSMonitorWithoutHandshakeErrors(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := writeStatusTestCertPair(t, dir)
	var handshakeLog bytes.Buffer
	var requests int32
	server := newStatusTestTLSServer(t, statusHealthHandler(&requests), certPath, keyPath, &handshakeLog)
	port := statusTestServerPort(t, server.URL)
	configPath := writeStatusTestConfig(t, dir, statusTestConfig{
		serverPort:  "8080",
		monitorPort: port,
		monitorCert: certPath,
		monitorKey:  keyPath,
	})

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "status", "--format", "json"})
	if code != 0 {
		t.Fatalf("run(status) = %d, want 0; stdout=%q stderr=%q", code, stdout, stderr)
	}
	var envelope struct {
		OK      bool         `json:"ok"`
		Command string       `json:"command"`
		Result  statusResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(%q) error = %v", stdout, err)
	}
	if !envelope.OK || envelope.Command != "status" {
		t.Fatalf("envelope = %+v, want ok status", envelope)
	}
	wantURL := "https://127.0.0.1:" + port + "/healthz"
	result := envelope.Result
	if result.Target != statusTargetMonitor || result.URL != wantURL || result.Status != "ok" || result.StatusCode != http.StatusOK || result.LatencyMS < 0 {
		t.Fatalf("result = %+v, want monitor %s ok 200", result, wantURL)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("health endpoint requests = %d, want 1", got)
	}
	// The whole point of the command: a complete TLS handshake plus HTTP
	// exchange, not a bare TCP connect that net/http records as a handshake EOF.
	if logs := handshakeLog.String(); strings.Contains(logs, "TLS handshake error") {
		t.Fatalf("TLS listener logged a handshake error: %s", logs)
	}
}

func TestStatusCommandProbesPlainHTTPProxy(t *testing.T) {
	dir := t.TempDir()
	server := httptest.NewServer(statusHealthHandler(nil))
	t.Cleanup(server.Close)
	port := statusTestServerPort(t, server.URL)
	configPath := writeStatusTestConfig(t, dir, statusTestConfig{
		serverPort: port,
	})

	code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "status", "--target", "proxy", "--format", "json"})
	if code != 0 {
		t.Fatalf("run(status --target proxy) = %d, want 0; stdout=%q stderr=%q", code, stdout, stderr)
	}
	var envelope struct {
		OK     bool         `json:"ok"`
		Result statusResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(%q) error = %v", stdout, err)
	}
	wantURL := "http://127.0.0.1:" + port + "/healthz"
	if !envelope.OK || envelope.Result.Target != statusTargetProxy || envelope.Result.URL != wantURL || envelope.Result.Status != "ok" {
		t.Fatalf("envelope = %+v, want proxy %s ok", envelope, wantURL)
	}
}

func TestStatusCommandFailsOnUnhealthyEndpoint(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{
			name: "non-200",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
			},
			want: "HTTP 503",
		},
		{
			name: "degraded payload",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, `{"status":"degraded"}`)
			},
			want: `reported status "degraded"`,
		},
		{
			name: "invalid payload",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, "not-json")
			},
			want: "invalid health payload",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			server := httptest.NewServer(tc.handler)
			t.Cleanup(server.Close)
			configPath := writeStatusTestConfig(t, dir, statusTestConfig{
				serverPort: statusTestServerPort(t, server.URL),
			})
			code, stdout, stderr := captureRunOutput(t, []string{"-c", configPath, "status", "--target", "proxy", "--format", "json"})
			if code != ExitCodeAPI {
				t.Fatalf("run(status) = %d, want %d; stdout=%q stderr=%q", code, ExitCodeAPI, stdout, stderr)
			}
			if strings.TrimSpace(stdout) != "" {
				t.Fatalf("stdout = %q, want empty on failure", stdout)
			}
			envelope := decodeCLIEnvelope(t, stderr)
			if envelope.OK || envelope.Error == nil || envelope.Error.Code != "COMMAND_FAILED" {
				t.Fatalf("envelope = %+v, want ok=false COMMAND_FAILED", envelope)
			}
			if !strings.Contains(envelope.Error.Message, tc.want) {
				t.Fatalf("error message = %q, want it to contain %q", envelope.Error.Message, tc.want)
			}
		})
	}
}

func TestStatusCommandRejectsInvalidFlags(t *testing.T) {
	code, _, stderr := captureRunOutput(t, []string{"status", "--target", "database"})
	if code != ExitCodeUsage || !strings.Contains(stderr, "--target must be one of: monitor, proxy") {
		t.Fatalf("invalid target: code=%d stderr=%q", code, stderr)
	}
	code, _, stderr = captureRunOutput(t, []string{"status", "--timeout", "0s"})
	if code != ExitCodeUsage || !strings.Contains(stderr, "--timeout must be greater than 0") {
		t.Fatalf("invalid timeout: code=%d stderr=%q", code, stderr)
	}
}

func TestStatusCommandUsesConfigFromEnvironment(t *testing.T) {
	dir := t.TempDir()
	server := httptest.NewServer(statusHealthHandler(nil))
	t.Cleanup(server.Close)
	configPath := writeStatusTestConfig(t, dir, statusTestConfig{
		serverPort:  "8080",
		monitorPort: statusTestServerPort(t, server.URL),
	})
	t.Setenv("TRAJECTA_CONFIG", configPath)

	code, stdout, stderr := captureRunOutput(t, []string{"status", "--format", "json"})
	if code != 0 {
		t.Fatalf("run(status with TRAJECTA_CONFIG) = %d, want 0; stdout=%q stderr=%q", code, stdout, stderr)
	}
	var envelope struct {
		OK     bool         `json:"ok"`
		Result statusResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("json.Unmarshal(%q) error = %v", stdout, err)
	}
	if !envelope.OK || envelope.Result.Target != statusTargetMonitor || !strings.HasSuffix(envelope.Result.URL, "/healthz") {
		t.Fatalf("envelope = %+v, want a monitor status from TRAJECTA_CONFIG", envelope)
	}
}

func TestResolveStatusTarget(t *testing.T) {
	t.Run("monitor own tls", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Monitor.Port = "8443"
		cfg.Monitor.TLSCert, cfg.Monitor.TLSKey = "monitor.crt", "monitor.key"
		target, err := resolveStatusTarget(cfg, statusTargetMonitor)
		if err != nil {
			t.Fatalf("resolveStatusTarget() error = %v", err)
		}
		if want := "https://127.0.0.1:8443/healthz"; target.name != statusTargetMonitor || target.url != want {
			t.Fatalf("target = %+v, want monitor %s", target, want)
		}
	})
	t.Run("monitor inherits server tls", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Server.Port = "8080"
		cfg.Server.TLSCert, cfg.Server.TLSKey = "server.crt", "server.key"
		cfg.Monitor.Port = "8443"
		target, err := resolveStatusTarget(cfg, statusTargetMonitor)
		if err != nil {
			t.Fatalf("resolveStatusTarget() error = %v", err)
		}
		if want := "https://127.0.0.1:8443/healthz"; target.url != want {
			t.Fatalf("target = %+v, want %s", target, want)
		}
	})
	t.Run("proxy plain http", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Server.Port = "8080"
		target, err := resolveStatusTarget(cfg, statusTargetProxy)
		if err != nil {
			t.Fatalf("resolveStatusTarget() error = %v", err)
		}
		if want := "http://127.0.0.1:8080/healthz"; target.name != statusTargetProxy || target.url != want {
			t.Fatalf("target = %+v, want proxy %s", target, want)
		}
	})
	t.Run("proxy tls", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Server.Port = "8080"
		cfg.Server.TLSCert, cfg.Server.TLSKey = "server.crt", "server.key"
		target, err := resolveStatusTarget(cfg, statusTargetProxy)
		if err != nil {
			t.Fatalf("resolveStatusTarget() error = %v", err)
		}
		if want := "https://127.0.0.1:8080/healthz"; target.url != want {
			t.Fatalf("target = %+v, want %s", target, want)
		}
	})
	t.Run("missing monitor port", func(t *testing.T) {
		cfg := &config.Config{}
		if _, err := resolveStatusTarget(cfg, statusTargetMonitor); err == nil || !strings.Contains(err.Error(), "monitor.port is not configured") {
			t.Fatalf("resolveStatusTarget() error = %v, want missing monitor.port", err)
		}
	})
	t.Run("partial tls pair", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Monitor.Port = "8443"
		cfg.Monitor.TLSCert = "monitor.crt"
		if _, err := resolveStatusTarget(cfg, statusTargetMonitor); err == nil || !strings.Contains(err.Error(), "must be configured together") {
			t.Fatalf("resolveStatusTarget() error = %v, want partial TLS rejection", err)
		}
	})
	t.Run("invalid target", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Monitor.Port = "8443"
		if _, err := resolveStatusTarget(cfg, "database"); err == nil || !strings.Contains(err.Error(), "--target must be one of") {
			t.Fatalf("resolveStatusTarget() error = %v, want invalid target", err)
		}
	})
}
