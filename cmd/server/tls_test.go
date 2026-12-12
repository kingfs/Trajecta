package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
)

func TestIsNonLoopbackListenAddress(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{":8080", true},
		{"0.0.0.0:8080", true},
		{"[::]:8080", true},
		{"127.0.0.1:8080", false},
		{"[::1]:8080", false},
		{"monitor.internal.test:8080", true},
	}
	for _, tc := range cases {
		if got := isNonLoopbackListenAddress(tc.addr); got != tc.want {
			t.Fatalf("isNonLoopbackListenAddress(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestServeHTTPRejectsPartialTLS(t *testing.T) {
	for _, tc := range []struct{ cert, key string }{{"cert.pem", ""}, {"", "key.pem"}} {
		server := &http.Server{Addr: "invalid address"}
		if err := serveHTTP(server, tc.cert, tc.key); err == nil || !strings.Contains(err.Error(), "both a certificate and a private key are required") {
			t.Fatalf("cert=%q key=%q: error = %v", tc.cert, tc.key, err)
		}
	}
}

func TestServeHTTPInvalidCertificateDoesNotFallback(t *testing.T) {
	dir := t.TempDir()
	server := &http.Server{Addr: "127.0.0.1:0"}
	defer server.Close()
	if err := serveHTTP(server, filepath.Join(dir, "missing.crt"), filepath.Join(dir, "missing.key")); err == nil {
		t.Fatal("invalid certificate was accepted")
	}
}

func TestServeHTTPTransport(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	certificate := fixture.TLS.Certificates[0]
	client := fixture.Client()
	client.Timeout = 3 * time.Second
	fixture.Close()
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for path, data := range map[string][]byte{
		certPath: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}),
		keyPath:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		cert   string
		key    string
		useTLS bool
		scheme string
	}{
		{name: "http", scheme: "http://"},
		{name: "https", cert: " " + certPath + " ", key: " " + keyPath + " ", useTLS: true, scheme: "https://"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addresses := make(chan string, 1)
			done := make(chan error, 1)
			server := &http.Server{
				Addr: "127.0.0.1:0",
				Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
					if (request.TLS != nil) != tc.useTLS {
						t.Error("unexpected request transport")
					}
					_, _ = io.WriteString(writer, "ok")
				}),
				BaseContext: func(listener net.Listener) context.Context {
					addresses <- listener.Addr().String()
					return context.Background()
				},
			}
			go func() { done <- serveHTTP(server, tc.cert, tc.key) }()
			t.Cleanup(func() {
				_ = server.Close()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Error("server did not stop")
				}
			})
			var address string
			select {
			case address = <-addresses:
			case <-time.After(3 * time.Second):
				t.Fatal("server did not start")
			}
			response, err := client.Get(tc.scheme + address)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil || string(body) != "ok" {
				t.Fatalf("body=%q, error=%v", body, err)
			}
		})
	}
}

func TestWarnInsecureListenersTLS(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	cfg := &config.Config{}
	cfg.Server.Port, cfg.Monitor.Port = "8080", "8081"
	warnInsecureListeners(cfg)
	if strings.Count(output.String(), "level=WARN") != 2 {
		t.Fatalf("warnings = %s", output.String())
	}

	// A Monitor pair alone silences the Monitor warning but leaves the proxy one.
	output.Reset()
	cfg.Monitor.TLSCert, cfg.Monitor.TLSKey = "monitor.crt", "monitor.key"
	warnInsecureListeners(cfg)
	if got := strings.Count(output.String(), "level=WARN"); got != 1 || !strings.Contains(output.String(), "Proxy listener") {
		t.Fatalf("warnings = %s", output.String())
	}

	// A server pair makes both listeners HTTPS: the Monitor inherits it.
	output.Reset()
	cfg.Monitor.TLSCert, cfg.Monitor.TLSKey = "", ""
	cfg.Server.TLSCert, cfg.Server.TLSKey = "server.crt", "server.key"
	warnInsecureListeners(cfg)
	if output.Len() != 0 {
		t.Fatalf("TLS warnings = %s", output.String())
	}
}
