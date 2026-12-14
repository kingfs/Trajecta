package config

import (
	"strings"
	"testing"
)

func TestTraceRetentionDefaults(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "trace:\n  output_dir: /tmp/trajecta-retention\n"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Trace.RetentionDays != 0 || cfg.Trace.ResponseBodyLimitBytes != 0 || cfg.Trace.MinFreeBytes != 0 {
		t.Fatalf("defaults = %d/%d/%d, want all zero (unbounded)",
			cfg.Trace.RetentionDays, cfg.Trace.ResponseBodyLimitBytes, cfg.Trace.MinFreeBytes)
	}
}

func TestTraceRetentionRejectsNegativeValues(t *testing.T) {
	for _, body := range []string{
		"trace:\n  output_dir: /tmp/x\n  retention_days: -1\n",
		"trace:\n  output_dir: /tmp/x\n  response_body_limit_bytes: -1\n",
		"trace:\n  output_dir: /tmp/x\n  min_free_bytes: -1\n",
	} {
		if _, err := Load(writeTempConfig(t, body)); err == nil || !strings.Contains(err.Error(), "must be >= 0") {
			t.Fatalf("Load(%q) error = %v, want a non-negative validation error", body, err)
		}
	}
}
