package config

import (
	"strings"
	"testing"
)

func TestValidateRouterPriorityMode(t *testing.T) {
	for _, mode := range []string{"", "compat", "strict", "COMPAT", " Strict "} {
		cfg := &Config{}
		cfg.Router.Selection.PriorityMode = mode
		if err := validateRouterEnums(cfg); err != nil {
			t.Fatalf("priority_mode %q rejected: %v", mode, err)
		}
	}
	cfg := &Config{}
	cfg.Router.Selection.PriorityMode = "tiered"
	if err := validateRouterEnums(cfg); err == nil {
		t.Fatal("unknown priority_mode accepted")
	}
}

func TestValidateRouterProtocolConversionEngine(t *testing.T) {
	for _, engine := range []string{"", "xir", "XIR", " xir "} {
		cfg := &Config{}
		cfg.Router.Selection.ProtocolConversionEngine = engine
		if err := validateRouterEnums(cfg); err != nil {
			t.Fatalf("engine %q rejected: %v", engine, err)
		}
	}
	for _, engine := range []string{"legacy", " Legacy "} {
		cfg := &Config{}
		cfg.Router.Selection.ProtocolConversionEngine = engine
		err := validateRouterEnums(cfg)
		if err == nil {
			t.Fatalf("removed engine %q accepted", engine)
		}
		if !strings.Contains(err.Error(), "removed in v3.8.0") || !strings.Contains(err.Error(), "xir") {
			t.Fatalf("removed engine %q error = %v, want an actionable removal message", engine, err)
		}
	}
	cfg := &Config{}
	cfg.Router.Selection.ProtocolConversionEngine = "native"
	if err := validateRouterEnums(cfg); err == nil {
		t.Fatal("unknown engine accepted")
	}
}
