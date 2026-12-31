package config

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

const (
	QueueModeEmbedded = "embedded"
	QueueModeExternal = "external"

	defaultQueueStreamPrefix = "trajecta"
)

// QueueConfig selects the task queue transport. Embedded starts a NATS server
// inside the serve process and connects to it in process; external points at a
// standalone NATS deployment. Both backends expose the same work queues, so the
// worker and domain packages never know which one is active.
//
// This is deployment configuration, not app_settings: the broker address and
// the embedded store directory must be known before the database or workers are
// opened, and switching them is a restart-level decision like the database DSN.
type QueueConfig struct {
	Mode     string `yaml:"mode"`
	Embedded struct {
		// StoreDir is the JetStream file store for embedded mode. Empty means
		// {{output_dir}}/queue; the directory is created with 0700 permissions.
		StoreDir string `yaml:"store_dir"`
	} `yaml:"embedded"`
	Nats NATSQueueConfig `yaml:"nats"`
}

// NATSQueueConfig configures the external NATS connection and the stream
// namespace shared by embedded and external modes.
type NATSQueueConfig struct {
	// URL is required when mode is external. Credentials may be embedded in
	// the URL or supplied through CredsFile.
	URL       string `yaml:"url"`
	CredsFile string `yaml:"creds_file"`
	TLSCA     string `yaml:"tls_ca"`
	// StreamPrefix namespaces streams and durable consumers in a shared NATS
	// account. Empty means "trajecta".
	StreamPrefix string `yaml:"stream_prefix"`
}

// QueueMode normalises the mode and keeps an omitted value on the embedded
// default. Validation rejects anything else.
func (c *Config) QueueMode() string {
	if c == nil {
		return QueueModeEmbedded
	}
	return NormalizeQueueMode(c.Queue.Mode)
}

// NormalizeQueueMode maps empty or mixed-case values to the closed mode set.
func NormalizeQueueMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", QueueModeEmbedded, "embed":
		return QueueModeEmbedded
	case QueueModeExternal, "nats":
		return QueueModeExternal
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

// QueueEmbeddedStoreDir resolves the embedded JetStream store directory.
func (c *Config) QueueEmbeddedStoreDir() string {
	if c == nil {
		return "queue"
	}
	if value := strings.TrimSpace(c.Queue.Embedded.StoreDir); value != "" {
		return value
	}
	return filepath.Join(c.TraceOutputDir(), "queue")
}

// QueueStreamPrefix resolves the namespace used for stream and consumer names.
func (c *Config) QueueStreamPrefix() string {
	if c == nil {
		return defaultQueueStreamPrefix
	}
	if value := strings.TrimSpace(c.Queue.Nats.StreamPrefix); value != "" {
		return value
	}
	return defaultQueueStreamPrefix
}

// ValidateQueue checks the mode and its required deployment fields.
func ValidateQueue(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	mode := cfg.QueueMode()
	if mode != QueueModeEmbedded && mode != QueueModeExternal {
		return fmt.Errorf("queue.mode %q is not supported; use embedded or external", cfg.Queue.Mode)
	}
	prefix := cfg.QueueStreamPrefix()
	if !validQueuePrefix(prefix) {
		return fmt.Errorf("queue.nats.stream_prefix %q must contain only letters, digits, '_' or '-'", prefix)
	}
	if mode == QueueModeExternal {
		raw := strings.TrimSpace(cfg.Queue.Nats.URL)
		if raw == "" {
			return fmt.Errorf("queue.mode is external but queue.nats.url is empty")
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("queue.nats.url %q must be a nats:// or tls:// URL", raw)
		}
		switch strings.ToLower(parsed.Scheme) {
		case "nats", "tls", "ws", "wss":
		default:
			return fmt.Errorf("queue.nats.url scheme %q is not supported; use nats, tls, ws or wss", parsed.Scheme)
		}
	}
	return nil
}

func validQueuePrefix(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}
