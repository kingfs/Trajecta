package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueDefaultsToEmbeddedUnderTraceOutputDir(t *testing.T) {
	cfg := &Config{}
	if got := cfg.QueueMode(); got != QueueModeEmbedded {
		t.Fatalf("QueueMode() = %q, want embedded", got)
	}
	if got := cfg.QueueBackend(); got != QueueBackendNATS {
		t.Fatalf("QueueBackend() = %q, want %q", got, QueueBackendNATS)
	}
	if got, want := cfg.QueueStreamPrefix(), "trajecta"; got != want {
		t.Fatalf("QueueStreamPrefix() = %q, want %q", got, want)
	}
	cfg.Trace.OutputDir = "/var/lib/trajecta/traces"
	if got, want := cfg.QueueEmbeddedStoreDir(), filepath.Join(cfg.Trace.OutputDir, "queue"); got != want {
		t.Fatalf("QueueEmbeddedStoreDir() = %q, want %q", got, want)
	}
}

func TestQueueConfigLoadsExternalModeAndEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := strings.TrimSpace(`
queue:
  mode: external
  nats:
    url: "nats://127.0.0.1:4222"
    stream_prefix: "deployment-a"
trace:
  output_dir: "` + dir + `"
`)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	t.Setenv("TRAJECTA_QUEUE_NATS_URL", "nats://127.0.0.1:4223")
	t.Setenv("TRAJECTA_QUEUE_NATS_STREAM_PREFIX", "deployment-b")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.QueueMode() != QueueModeExternal {
		t.Fatalf("QueueMode() = %q, want external", cfg.QueueMode())
	}
	if got := cfg.Queue.Nats.URL; got != "nats://127.0.0.1:4223" {
		t.Fatalf("queue.nats.url = %q, want env override", got)
	}
	if got := cfg.QueueStreamPrefix(); got != "deployment-b" {
		t.Fatalf("QueueStreamPrefix() = %q, want env override", got)
	}
}

func TestValidateQueueRejectsBadModesAndMissingExternalURL(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{
			name: "unknown mode",
			cfg:  Config{Queue: QueueConfig{Mode: "redis"}},
			want: "queue.mode",
		},
		{
			name: "external without url",
			cfg:  Config{Queue: QueueConfig{Mode: "external"}},
			want: "queue.nats.url",
		},
		{
			name: "invalid stream prefix",
			cfg:  Config{Queue: QueueConfig{Mode: "embedded", Nats: NATSQueueConfig{StreamPrefix: "bad prefix"}}},
			want: "stream_prefix",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateQueue(&tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateQueue() error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestQueueBackendMemoryShorthandAndEnvironment(t *testing.T) {
	// mode: memory is the shorthand older local configs can use without
	// learning the new backend key.
	if got := (&Config{Queue: QueueConfig{Mode: "memory"}}).QueueBackend(); got != QueueBackendMemory {
		t.Fatalf("QueueBackend() with mode=memory = %q, want memory", got)
	}
	if err := ValidateQueue(&Config{Queue: QueueConfig{Backend: QueueBackendMemory, Mode: "embedded"}}); err != nil {
		t.Fatalf("ValidateQueue(memory/embedded) error = %v", err)
	}
	if err := ValidateQueue(&Config{Queue: QueueConfig{Backend: QueueBackendMemory, Mode: "external"}}); err == nil || !strings.Contains(err.Error(), "queue.mode") {
		t.Fatalf("ValidateQueue(memory/external) error = %v, want queue.mode rejection", err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := strings.TrimSpace(`
queue:
  backend: memory
trace:
  output_dir: "` + dir + `"
`)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := cfg.QueueBackend(); got != QueueBackendMemory {
		t.Fatalf("QueueBackend() = %q, want memory", got)
	}

	t.Setenv("TRAJECTA_QUEUE_BACKEND", "nats")
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("Load(env override) error = %v", err)
	}
	if got := cfg.QueueBackend(); got != QueueBackendNATS {
		t.Fatalf("QueueBackend() after env override = %q, want nats", got)
	}

	// A file that only sets mode: memory must not be masked by the seeded NATS
	// backend default.
	t.Setenv("TRAJECTA_QUEUE_BACKEND", "")
	modePath := filepath.Join(dir, "memory-mode.yaml")
	if err := os.WriteFile(modePath, []byte("queue:\n  mode: memory\ntrace:\n  output_dir: \""+dir+"\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mode) error = %v", err)
	}
	cfg, err = Load(modePath)
	if err != nil {
		t.Fatalf("Load(mode) error = %v", err)
	}
	if got := cfg.QueueBackend(); got != QueueBackendMemory {
		t.Fatalf("QueueBackend() with mode: memory = %q, want memory", got)
	}
}
