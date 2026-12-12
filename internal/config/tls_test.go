package config

import "testing"

func TestValidateServeTLSRequiresCompletePairs(t *testing.T) {
	cases := []struct {
		name                                           string
		serverCert, serverKey, monitorCert, monitorKey string
		wantError                                      bool
	}{
		{"plain", "", "", "", "", false},
		{"server pair only", "server.crt", "server.key", "", "", false},
		{"monitor pair only", "", "", "monitor.crt", "monitor.key", false},
		{"both pairs", "server.crt", "server.key", "monitor.crt", "monitor.key", false},
		{"server cert only", "server.crt", "", "", "", true},
		{"server key only", "", "server.key", "", "", true},
		{"monitor cert only", "", "", "monitor.crt", "", true},
		{"monitor key only", "", "", "", "monitor.key", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{}
			cfg.Server.TLSCert, cfg.Server.TLSKey = tc.serverCert, tc.serverKey
			cfg.Monitor.TLSCert, cfg.Monitor.TLSKey = tc.monitorCert, tc.monitorKey
			if err := ValidateServe(cfg); (err != nil) != tc.wantError {
				t.Fatalf("error = %v, wantError = %v", err, tc.wantError)
			}
		})
	}
}

func TestMonitorTLSPairInheritsProxyPair(t *testing.T) {
	cfg := &Config{}
	cfg.Server.TLSCert, cfg.Server.TLSKey = " server.crt ", "server.key"
	if cert, key := cfg.MonitorTLSPair(); cert != "server.crt" || key != "server.key" {
		t.Fatalf("MonitorTLSPair() = %q, %q; want the server pair", cert, key)
	}
	cfg.Monitor.TLSCert, cfg.Monitor.TLSKey = "monitor.crt", "monitor.key"
	if cert, key := cfg.MonitorTLSPair(); cert != "monitor.crt" || key != "monitor.key" {
		t.Fatalf("MonitorTLSPair() = %q, %q; want its own pair", cert, key)
	}
}

func TestMonitorSchemeIsIndependentOfTheProxy(t *testing.T) {
	cfg := &Config{}
	cfg.Monitor.TLSCert, cfg.Monitor.TLSKey = "monitor.crt", "monitor.key"
	if cfg.ProxyScheme() != "http://" || cfg.MonitorScheme() != "https://" {
		t.Fatalf("schemes = %q, %q; want http:// and https://", cfg.ProxyScheme(), cfg.MonitorScheme())
	}
}

func TestTLSEnvironmentOverrides(t *testing.T) {
	t.Setenv("TRAJECTA_SERVER_TLS_CERT", " server.crt ")
	t.Setenv("TRAJECTA_SERVER_TLS_KEY", " server.key ")
	t.Setenv("TRAJECTA_MONITOR_TLS_CERT", " monitor.crt ")
	t.Setenv("TRAJECTA_MONITOR_TLS_KEY", " monitor.key ")
	cfg := &Config{}
	applyEnvOverrides(cfg)
	if cert, key := cfg.ProxyTLSPair(); cert != "server.crt" || key != "server.key" {
		t.Fatalf("proxy pair = %q, %q", cert, key)
	}
	if cert, key := cfg.MonitorTLSPair(); cert != "monitor.crt" || key != "monitor.key" {
		t.Fatalf("monitor pair = %q, %q", cert, key)
	}
	if cfg.ProxyScheme() != "https://" || cfg.MonitorScheme() != "https://" || cfg.ValidateTLS() != nil {
		t.Fatalf("TLS environment not applied")
	}
}
