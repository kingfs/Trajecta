package router

import (
	"testing"

	"github.com/kingfs/Trajecta/internal/routeplan"
)

func TestRouterResponsesStrategySnapshot(t *testing.T) {
	r := &Router{}
	if got := r.ResponsesStrategy(); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("default strategy = %q, want auto", got)
	}
	if err := r.SetResponsesStrategy(routeplan.ResponsesStrategyPreferLocalServer); err != nil {
		t.Fatalf("SetResponsesStrategy(prefer_local_server) error = %v", err)
	}
	if got := r.ResponsesStrategy(); got != routeplan.ResponsesStrategyPreferLocalServer {
		t.Fatalf("strategy after set = %q", got)
	}
	// An invalid value must not replace the live snapshot.
	if err := r.SetResponsesStrategy("bogus"); err == nil {
		t.Fatal("SetResponsesStrategy(bogus) returned nil error")
	}
	if got := r.ResponsesStrategy(); got != routeplan.ResponsesStrategyPreferLocalServer {
		t.Fatalf("strategy changed by invalid set: %q", got)
	}
	if err := r.SetResponsesStrategy(""); err != nil {
		t.Fatalf("SetResponsesStrategy(empty) error = %v", err)
	}
	if got := r.ResponsesStrategy(); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("empty strategy normalized to %q, want auto", got)
	}

	var nilRouter *Router
	if got := nilRouter.ResponsesStrategy(); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("nil router strategy = %q, want auto", got)
	}
	if err := nilRouter.SetResponsesStrategy(routeplan.ResponsesStrategyAuto); err == nil {
		t.Fatal("nil router setter returned nil error")
	}
}

func TestRouterResponsesStrategyConcurrentReads(t *testing.T) {
	r := &Router{}
	if err := r.SetResponsesStrategy(routeplan.ResponsesStrategyPreferNative); err != nil {
		t.Fatal(err)
	}
	strategies := []routeplan.ResponsesStrategy{
		routeplan.ResponsesStrategyAuto,
		routeplan.ResponsesStrategyPreferNative,
		routeplan.ResponsesStrategyPreferLocalServer,
		routeplan.ResponsesStrategyNativeOnly,
		routeplan.ResponsesStrategyLocalServerOnly,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 1000; i++ {
			if err := r.SetResponsesStrategy(strategies[i%len(strategies)]); err != nil {
				t.Errorf("SetResponsesStrategy error = %v", err)
				return
			}
		}
	}()
	valid := map[routeplan.ResponsesStrategy]bool{
		routeplan.ResponsesStrategyAuto:              true,
		routeplan.ResponsesStrategyPreferNative:      true,
		routeplan.ResponsesStrategyPreferLocalServer: true,
		routeplan.ResponsesStrategyNativeOnly:        true,
		routeplan.ResponsesStrategyLocalServerOnly:   true,
	}
	for i := 0; i < 1000; i++ {
		if got := r.ResponsesStrategy(); !valid[got] {
			t.Fatalf("concurrent read observed invalid strategy %q", got)
		}
	}
	<-done
}
