package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/httpsecurity"
	"github.com/kingfs/Trajecta/internal/monitor"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	outputDir, err := os.MkdirTemp("", "trajecta-monitor-e2e-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(outputDir)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{"id": "gpt-5", "object": "model"},
				{"id": "gpt-4.1", "object": "model"},
				{"id": "gpt-new-real", "object": "model"},
			},
		})
	}))
	defer upstream.Close()

	st, err := newTestStore(outputDir)
	if err != nil {
		return err
	}
	defer st.Close()
	// The Monitor's Overview renders the onboarding checklist from
	// GET /api/onboarding, whose token step reads the auth store. Production
	// always mounts that store; this fixture gives it an isolated one too while
	// keeping the anonymous verifier for the rest of the browser suite.
	authDBPath := filepath.Join(outputDir, "control.sqlite3")
	if err := auth.MigrateDatabaseUp("sqlite", authDBPath, 0); err != nil {
		return fmt.Errorf("migrate fixture auth database: %w", err)
	}
	authStore, err := auth.OpenDatabase("sqlite", authDBPath, 4, 4)
	if err != nil {
		return fmt.Errorf("open fixture auth store: %w", err)
	}
	defer authStore.Close()
	if err := seedStore(outputDir, st, upstream.URL); err != nil {
		return err
	}
	routedTrace, err := st.GetByRequestID("trace-routed")
	if err != nil {
		return err
	}
	toolTrace, err := st.GetByRequestID("trace-tools")
	if err != nil {
		return err
	}
	shorthandTrace, err := st.GetByRequestID("trace-shorthand")
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/__fixture/state", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"routed_trace_id":    routedTrace.ID,
			"tools_trace_id":     toolTrace.ID,
			"shorthand_trace_id": shorthandTrace.ID,
		})
	})
	// This isolated fixture opts into the test-only anonymous verifier so the
	// browser suite can focus on Monitor pages; production routes still fail closed.
	monitor.RegisterRoutes(mux, st, monitor.RouteOptions{
		ChannelService:      channel.NewService(st),
		AuthStore:           authStore,
		MonitorAuthVerifier: auth.AllowAnonymousForTest(),
	})

	addr := strings.TrimSpace(os.Getenv("MONITOR_REAL_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:4183"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: httpsecurity.Monitor(mux)}
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(listener)
	}()

	fmt.Printf("MONITOR_REAL_SERVER_URL=http://%s\n", listener.Addr().String())
	fmt.Println("MONITOR_REAL_SERVER_READY")

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-context.Background().Done():
		return server.Shutdown(context.Background())
	}
}

func seedStore(outputDir string, st *store.Store, upstreamURL string) error {
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "openai-primary",
		Name:             "OpenAI Primary",
		BaseURL:          upstreamURL + "/v1",
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-e2e-secret"),
		APIKeyHint:       "sk-...cret",
		HeadersJSON:      `{"Authorization":"Bearer hidden","X-Test":"visible"}`,
		Enabled:          true,
		Priority:         100,
		Weight:           1,
		CapacityHint:     1,
		ModelDiscovery:   "list_models",
	}); err != nil {
		return err
	}
	if err := st.ReplaceChannelModels("openai-primary", []store.ChannelModelRecord{
		{Model: "gpt-5", DisplayName: "gpt-5", Source: "manual", Enabled: true},
		{Model: "gpt-4.1", DisplayName: "gpt-4.1", Source: "manual", Enabled: true},
	}); err != nil {
		return err
	}
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:             "broken-auth",
		Name:           "Broken Auth",
		BaseURL:        upstreamURL + "/v1/missing",
		ProviderPreset: "openai",
		Enabled:        true,
		ModelDiscovery: "list_models",
	}); err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := writeTrace(outputDir, st, recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:                      "trace-routed",
			Time:                           now.Add(-1 * time.Hour),
			Model:                          "gpt-5",
			Provider:                       "openai",
			Operation:                      "responses.create",
			Endpoint:                       "/v1/responses",
			URL:                            "/v1/responses",
			Method:                         "POST",
			StatusCode:                     200,
			DurationMs:                     1200,
			TTFTMs:                         120,
			SelectedUpstreamID:             "openai-primary",
			SelectedUpstreamBaseURL:        upstreamURL + "/v1",
			SelectedUpstreamProviderPreset: "openai",
			RoutingPolicy:                  "p2c",
			RoutingScore:                   0.82,
			RoutingCandidateCount:          2,
		},
		Usage:  recordfile.UsageInfo{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120},
		Layout: traceLayout(`/v1/responses`, `{"model":"gpt-5","input":"hello"}`, `{"output_text":"done"}`, false),
	}, `{"model":"gpt-5","input":"hello"}`, `{"output_text":"done"}`, false); err != nil {
		return err
	}
	// A chat-completions exchange with a tool call and its result. The Monitor
	// does not store the node tree - the cassette is the source of truth for
	// detail - so this body is what the real parser turns into the two nodes the
	// conversation merges into one card.
	toolRequest := `{"model":"gpt-4.1","messages":[` +
		`{"role":"system","content":"You are a careful agent."},` +
		`{"role":"user","content":"list the files"},` +
		`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"exec_command","arguments":"{\"cmd\":\"ls -la\"}"}}]},` +
		`{"role":"tool","tool_call_id":"call_1","content":"permission denied"}]}`
	toolResponse := `{"id":"chatcmpl-e2e","object":"chat.completion","model":"gpt-4.1","choices":[{"index":0,"message":{"role":"assistant","content":"I could not list the files."},"finish_reason":"stop"}],"usage":{"prompt_tokens":60,"completion_tokens":12,"total_tokens":72}}`
	// The header has to classify the way the proxy classifies it, or the parser
	// registry sees a provider it does not own: a plain OpenAI-compatible
	// endpoint is recorded as `openai_compatible`, not `openai`.
	semantics := llm.ClassifyPath("/v1/chat/completions", upstreamURL+"/v1")
	if err := writeTrace(outputDir, st, recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:                      "trace-tools",
			Time:                           now.Add(-45 * time.Minute),
			Model:                          "gpt-4.1",
			Provider:                       semantics.Provider,
			Operation:                      semantics.Operation,
			Endpoint:                       semantics.Endpoint,
			URL:                            "/v1/chat/completions",
			Method:                         "POST",
			StatusCode:                     200,
			DurationMs:                     900,
			TTFTMs:                         90,
			SelectedUpstreamID:             "openai-primary",
			SelectedUpstreamBaseURL:        upstreamURL + "/v1",
			SelectedUpstreamProviderPreset: "openai",
			RoutingPolicy:                  "p2c",
			RoutingScore:                   0.71,
			RoutingCandidateCount:          2,
		},
		Usage:  recordfile.UsageInfo{PromptTokens: 60, CompletionTokens: 12, TotalTokens: 72},
		Layout: traceLayout("/v1/chat/completions", toolRequest, toolResponse, false),
	}, toolRequest, toolResponse, false); err != nil {
		return err
	}
	// A Responses request written the shorthand way: no `type` on the messages
	// and a plain string as the content. The Responses API accepts it, so the
	// parser has to read a message out of it - a request that opens with a system
	// prompt used to parse as an anonymous unknown node with no text at all.
	// It is the oldest seeded trace on purpose: the README's trace-detail
	// screenshot is the newest one, and a fixture should not move it.
	shorthandRequest := `{"model":"gpt-5","input":[` +
		`{"role":"system","content":"You are a careful agent."},` +
		`{"role":"user","content":"list the files"}]}`
	shorthandResponse := `{"id":"resp_shorthand","object":"response","status":"completed","model":"gpt-5","output":[{"role":"assistant","content":[{"type":"output_text","text":"I would list the files."}]}],"usage":{"input_tokens":40,"output_tokens":9,"total_tokens":49}}`
	shorthandSemantics := llm.ClassifyPath("/v1/responses", upstreamURL+"/v1")
	if err := writeTrace(outputDir, st, recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:                      "trace-shorthand",
			Time:                           now.Add(-2 * time.Hour),
			Model:                          "gpt-5",
			Provider:                       shorthandSemantics.Provider,
			Operation:                      shorthandSemantics.Operation,
			Endpoint:                       shorthandSemantics.Endpoint,
			URL:                            "/v1/responses",
			Method:                         "POST",
			StatusCode:                     200,
			DurationMs:                     700,
			TTFTMs:                         70,
			SelectedUpstreamID:             "openai-primary",
			SelectedUpstreamBaseURL:        upstreamURL + "/v1",
			SelectedUpstreamProviderPreset: "openai",
			RoutingPolicy:                  "p2c",
			RoutingScore:                   0.66,
			RoutingCandidateCount:          2,
		},
		Usage:  recordfile.UsageInfo{PromptTokens: 40, CompletionTokens: 9, TotalTokens: 49},
		Layout: traceLayout("/v1/responses", shorthandRequest, shorthandResponse, false),
	}, shorthandRequest, shorthandResponse, false); err != nil {
		return err
	}
	return writeTrace(outputDir, st, recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:                      "trace-failed",
			Time:                           now.Add(-30 * time.Minute),
			Model:                          "gpt-5",
			Provider:                       "openai",
			Operation:                      "responses.create",
			Endpoint:                       "/v1/responses",
			URL:                            "/v1/responses",
			Method:                         "POST",
			StatusCode:                     429,
			DurationMs:                     300,
			TTFTMs:                         0,
			Error:                          "rate limited",
			SelectedUpstreamID:             "openai-primary",
			SelectedUpstreamBaseURL:        upstreamURL + "/v1",
			SelectedUpstreamProviderPreset: "openai",
			RoutingPolicy:                  "p2c",
			RoutingScore:                   0.5,
			RoutingCandidateCount:          2,
		},
		Usage:  recordfile.UsageInfo{PromptTokens: 80, CompletionTokens: 0, TotalTokens: 80},
		Layout: traceLayout(`/v1/responses`, `{"model":"gpt-5","input":"again"}`, `{"error":{"message":"rate limited"}}`, false),
	}, `{"model":"gpt-5","input":"again"}`, `{"error":{"message":"rate limited"}}`, false)
}

func writeTrace(outputDir string, st *store.Store, header recordfile.RecordHeader, reqBody string, resBody string, stream bool) error {
	path := filepath.Join(outputDir, header.Meta.RequestID+".http")
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		return err
	}
	responseHeader := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	if header.Meta.StatusCode >= 400 {
		responseHeader = fmt.Sprintf("HTTP/1.1 %d Error\r\nContent-Type: application/json\r\n\r\n", header.Meta.StatusCode)
	}
	if stream {
		responseHeader = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n"
	}
	requestHeader := "POST " + header.Meta.URL + " HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/json\r\n\r\n"
	content := append(prelude, []byte(requestHeader+reqBody+"\n"+responseHeader+resBody)...)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return err
	}
	return st.UpsertLogWithGrouping(path, header, store.GroupingInfo{})
}

func traceLayout(url string, reqBody string, resBody string, stream bool) recordfile.LayoutInfo {
	reqHeader := "POST " + url + " HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/json\r\n\r\n"
	resHeader := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	if stream {
		resHeader = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n"
	}
	return recordfile.LayoutInfo{
		ReqHeaderLen: int64(len(reqHeader)),
		ReqBodyLen:   int64(len(reqBody)),
		ResHeaderLen: int64(len(resHeader)),
		ResBodyLen:   int64(len(resBody)),
		IsStream:     stream,
	}
}

func init() {
	log.SetFlags(0)
	log.SetPrefix(strings.TrimSpace(os.Args[0]) + ": ")
}

// newTestStore opens the production SQLite constructor with the historical
// fixture defaults (explicit driver, trace_index.sqlite3, 4/4 pool).
func newTestStore(dir string) (*store.Store, error) {
	return store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
}
