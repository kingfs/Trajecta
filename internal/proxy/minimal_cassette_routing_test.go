package proxy

import (
	"bytes"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/recorder"
	"github.com/kingfs/Trajecta/internal/router"
)

func TestDecisionRoutingDetailMatchesEventMirror(t *testing.T) {
	cases := []struct {
		name     string
		decision *router.DecisionTrace
		initial  recorder.MetaData
	}{
		{
			name: "selected identity",
			decision: &router.DecisionTrace{
				SelectedID:            "channel:default",
				SelectedRouteTargetID: "channel:default",
				SelectedChannelID:     "channel",
				SelectedCredentialID:  "default",
			},
		},
		{
			name: "proxy-owned selected upstream is kept",
			decision: &router.DecisionTrace{
				SelectedID:            "channel:default",
				SelectedRouteTargetID: "channel:default",
				SelectedChannelID:     "channel",
				SelectedCredentialID:  "default",
			},
			initial: recorder.MetaData{SelectedUpstreamID: "written-by-proxy"},
		},
		{
			name: "sticky hit and break ride with selection",
			decision: &router.DecisionTrace{
				SelectedID:            "channel:default",
				SelectedRouteTargetID: "channel:default",
				SelectedChannelID:     "channel",
				SelectedCredentialID:  "default",
				StickyStatus:          "break",
				StickyEvents: []router.StickyDecision{
					{Status: "miss", KeyFingerprint: "sha256:abc"},
					{
						Status: "break", KeyFingerprint: "sha256:abc", TargetID: "channel:backup",
						BreakID: "channel:default", RouteTargetID: "channel:backup",
						ChannelID: "channel", CredentialID: "backup",
					},
				},
			},
		},
		{
			name: "failure reason fills an empty column",
			decision: &router.DecisionTrace{
				FailureReason: router.SelectionFailureNoSupportingTarget,
			},
		},
		{
			name:     "empty decision changes nothing",
			decision: &router.DecisionTrace{},
		},
		{
			name:     "nil decision changes nothing",
			decision: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fromEvents := tc.initial
			recorder.ApplyRoutingDetailFromEvents(routingDecisionEvents(tc.decision, time.Now()), &fromEvents)

			direct := tc.initial
			applyDecisionRoutingDetail(&direct, tc.decision)

			if direct.RouteTargetID != fromEvents.RouteTargetID ||
				direct.ChannelID != fromEvents.ChannelID ||
				direct.CredentialID != fromEvents.CredentialID ||
				direct.StickyStatus != fromEvents.StickyStatus ||
				direct.StickyPreviousUpstreamID != fromEvents.StickyPreviousUpstreamID ||
				direct.SelectedUpstreamID != fromEvents.SelectedUpstreamID ||
				direct.RoutingFailureReason != fromEvents.RoutingFailureReason {
				t.Fatalf("direct = %+v, event mirror = %+v", direct, fromEvents)
			}
		})
	}
}

type minimalRoutingRow struct {
	routeTarget string
	channel     string
	credential  string
	sticky      string
	stickyPrev  string
	failure     string
}

func readLatestLogRoutingRow(t *testing.T, db *sql.DB) minimalRoutingRow {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var lastErr error
	for {
		var row minimalRoutingRow
		err := db.QueryRow(`SELECT route_target_id, channel_id, credential_id, sticky_status, sticky_previous_upstream_id, routing_failure_reason FROM logs ORDER BY recorded_at DESC, rowid DESC LIMIT 1`).
			Scan(&row.routeTarget, &row.channel, &row.credential, &row.sticky, &row.stickyPrev, &row.failure)
		if err == nil {
			return row
		}
		lastErr = err
		if time.Now().After(deadline) {
			t.Fatalf("read latest logs row: %v", lastErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func runMinimalRoutingCassetteCase(t *testing.T, minimal bool) []minimalRoutingRow {
	t.Helper()
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"shared","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	}))
	t.Cleanup(upstream.Close)

	target := openRouterCredentialTarget("route-channel", 100, upstream.URL+"/api/v1")
	cfg := &config.Config{Upstreams: []config.UpstreamTargetConfig{target}}
	cfg.Debug.OutputDir = outputDir
	cfg.Debug.MaskKey = true
	cfg.Trace.MinimalCassette = minimal
	handler, err := NewHandlerWithAuth(cfg, st, nil, auth.AllowAnonymousForTest())
	if err != nil {
		t.Fatalf("NewHandlerWithAuth() error = %v", err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	send := func(sessionID, model string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", bytes.NewBufferString(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if sessionID != "" {
			req.Header.Set("Session_id", sessionID)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	db, err := sql.Open("sqlite", filepath.Join(outputDir, "trace_index.sqlite3"))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	send("sess-minimal-routing", "shared")
	first := readLatestLogRoutingRow(t, db)
	send("sess-minimal-routing", "shared")
	second := readLatestLogRoutingRow(t, db)
	send("", "unknown-model-for-minimal-routing")
	failure := readLatestLogRoutingRow(t, db)

	return []minimalRoutingRow{first, second, failure}
}

func TestMinimalCassetteIndexesSameRoutingDetailAsFullPrelude(t *testing.T) {
	fullRows := runMinimalRoutingCassetteCase(t, false)
	minimalRows := runMinimalRoutingCassetteCase(t, true)
	if len(fullRows) != len(minimalRows) {
		t.Fatalf("row counts differ: full=%d minimal=%d", len(fullRows), len(minimalRows))
	}
	for i := range fullRows {
		if fullRows[i] != minimalRows[i] {
			t.Fatalf("row %d differs: full=%+v minimal=%+v", i, fullRows[i], minimalRows[i])
		}
	}
	if minimalRows[0].routeTarget == "" || minimalRows[0].channel != "route-channel" || minimalRows[0].credential == "" {
		t.Fatalf("minimal selection row lacks routing identity: %+v", minimalRows[0])
	}
	if minimalRows[0].sticky != "bind" {
		t.Fatalf("first sticky status = %q, want bind (%+v)", minimalRows[0].sticky, minimalRows[0])
	}
	if minimalRows[1].sticky != "hit" || minimalRows[1].routeTarget != minimalRows[0].routeTarget {
		t.Fatalf("second request did not stick to the same target: first=%+v second=%+v", minimalRows[0], minimalRows[1])
	}
	if minimalRows[2].failure == "" {
		t.Fatalf("minimal failure row lacks routing_failure_reason: %+v", minimalRows[2])
	}
}
