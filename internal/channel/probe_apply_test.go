package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

// TestProbeApply pins Task 1.34's apply contract: probe results still land in
// the channel configuration (api_type/protocol_family/capabilities) through the
// service wrapper, now that the probes share internal/infra/probe.
func TestProbeApply(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
		case "/v1/chat/completions", "/v1/responses":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	st, err := newTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID: "probe-apply", Name: "Probe Apply", BaseURL: server.URL + "/v1",
		APIKeyCiphertext: []byte("sk-probe"), HeadersJSON: "{}", Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}

	result, err := NewService(st).ApplyProviderProbeReport(context.Background(), ProviderProbeReportOptions{})
	if err != nil {
		t.Fatalf("ApplyProviderProbeReport() error = %v", err)
	}
	if len(result.Applied) != 1 || !result.Applied[0].Applied {
		t.Fatalf("Applied = %#v", result.Applied)
	}
	record, err := st.GetChannelConfig("probe-apply")
	if err != nil {
		t.Fatalf("GetChannelConfig() error = %v", err)
	}
	if record.APIType == "" || record.ProtocolFamily == "" {
		t.Fatalf("api_type/protocol_family not applied: %+v", record)
	}
}
