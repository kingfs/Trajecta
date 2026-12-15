package config

import (
	"strings"
	"testing"
)

func TestTraceRetentionDefaults(t *testing.T) {
	t.Setenv("TRAJECTA_TRACE_RETENTION_DAYS", "")
	t.Setenv("TRAJECTA_TRACE_RESPONSE_BODY_LIMIT_BYTES", "")
	t.Setenv("TRAJECTA_TRACE_MIN_FREE_BYTES", "")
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

func TestTraceRetentionEnvOverrides(t *testing.T) {
	t.Setenv("TRAJECTA_TRACE_RETENTION_DAYS", "14")
	t.Setenv("TRAJECTA_TRACE_RESPONSE_BODY_LIMIT_BYTES", "1048576")
	t.Setenv("TRAJECTA_TRACE_MIN_FREE_BYTES", "536870912")
	cfg, err := Load(writeTempConfig(t, "trace:\n  output_dir: /tmp/trajecta-retention\n"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Trace.RetentionDays != 14 || cfg.Trace.ResponseBodyLimitBytes != 1048576 || cfg.Trace.MinFreeBytes != 536870912 {
		t.Fatalf("env overrides = %d/%d/%d, want 14/1048576/536870912",
			cfg.Trace.RetentionDays, cfg.Trace.ResponseBodyLimitBytes, cfg.Trace.MinFreeBytes)
	}
}
