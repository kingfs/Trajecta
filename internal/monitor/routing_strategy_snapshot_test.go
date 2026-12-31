package monitor

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/routeplan"
	"github.com/kingfs/Trajecta/internal/router"
)

func TestRoutingSettingsPatchRefreshesResponsesStrategySnapshot(t *testing.T) {
	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	rtr, err := router.New(&config.Config{})
	if err != nil {
		t.Fatalf("router.New() error = %v", err)
	}
	if got := rtr.ResponsesStrategy(); got != routeplan.ResponsesStrategyAuto {
		t.Fatalf("initial snapshot = %q, want auto", got)
	}
	handler := routingSettingsAPIHandler(st, rtr)

	req := httptest.NewRequest(http.MethodPatch, "/api/settings/routing", strings.NewReader(`{"responses_strategy":"prefer_local_server"}`))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d body=%s", rr.Code, rr.Body.String())
	}
	if got := rtr.ResponsesStrategy(); got != routeplan.ResponsesStrategyPreferLocalServer {
		t.Fatalf("snapshot after committed PATCH = %q, want prefer_local_server", got)
	}

	// A rejected PATCH must leave the live snapshot unchanged.
	req = httptest.NewRequest(http.MethodPatch, "/api/settings/routing", strings.NewReader(`{"responses_strategy":"bogus"}`))
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid PATCH status = %d body=%s, want 400", rr.Code, rr.Body.String())
	}
	if got := rtr.ResponsesStrategy(); got != routeplan.ResponsesStrategyPreferLocalServer {
		t.Fatalf("snapshot changed by rejected PATCH: %q", got)
	}

	// GET still reads the persisted row independently of the snapshot.
	req = httptest.NewRequest(http.MethodGet, "/api/settings/routing", nil)
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"responses_strategy":"prefer_local_server"`) {
		t.Fatalf("GET after PATCH status=%d body=%s", rr.Code, rr.Body.String())
	}
}
