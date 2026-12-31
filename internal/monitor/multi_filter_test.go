package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"testing"

	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestParseListFilterDelegatesToQueryParser(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/traces?window=all&q=hello&upstream=up-1"+
		"&channel=Chan-A,chan-b&channels=chan-c"+
		"&model=gpt-4o&models=GPT-4O-MINI"+
		"&provider=OpenAI_Compatible,anthropic&providers=google_genai"+
		"&harness=claude-code&harnesses=codex-cli"+
		"&observation=PARSED,not-a-status&observations=failed&observation_status=queued", nil)

	got := parseListFilter(req)
	want := query.ParseListFilter(req.URL.Query(), DisplayLocation())
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseListFilter() = %#v, want query.ParseListFilter() = %#v", got, want)
	}
	if !reflect.DeepEqual(got.Channels, []string{"Chan-A", "chan-b", "chan-c"}) {
		t.Errorf("Channels = %v, want the repeated and comma-separated union", got.Channels)
	}
	if !reflect.DeepEqual(got.Models, []string{"gpt-4o", "GPT-4O-MINI"}) {
		t.Errorf("Models = %v, want the repeated and comma-separated union", got.Models)
	}
	if !reflect.DeepEqual(got.Providers, []string{"OpenAI_Compatible", "anthropic", "google_genai"}) {
		t.Errorf("Providers = %v, want the repeated and comma-separated union", got.Providers)
	}
	if !reflect.DeepEqual(got.Harnesses, []string{"claude-code", "codex-cli"}) {
		t.Errorf("Harnesses = %v, want the repeated and comma-separated union", got.Harnesses)
	}
	if !reflect.DeepEqual(got.ObservationStatuses, []string{"parsed", "failed", "queued"}) {
		t.Errorf("ObservationStatuses = %v, want the valid normalized values", got.ObservationStatuses)
	}
	if got.Model != "" || got.Provider != "" || got.Harness != "" || got.ObservationStatus != "" {
		t.Errorf("legacy single fields = %q/%q/%q/%q, want empty so HTTP parameters are not applied twice",
			got.Model, got.Provider, got.Harness, got.ObservationStatus)
	}
}

func TestTrafficAndSessionListsApplyMultiValueFilters(t *testing.T) {
	outputDir := t.TempDir()
	writeFixture := func(name, sessionID, channelID, upstreamID, provider, model, harness, reqBody string) []byte {
		t.Helper()
		return buildRecordFixtureWithStatusHeadersAndMutator(t, "/v1/chat/completions", false, "200 OK",
			[]string{"Session_id: " + sessionID}, reqBody,
			`{"choices":[{"message":{"content":"done"}}]}`,
			func(header *recordfile.RecordHeader) {
				header.Meta.RequestID = "req-" + name
				header.Meta.ChannelID = channelID
				header.Meta.SelectedUpstreamID = upstreamID
				header.Meta.Provider = provider
				header.Meta.Model = model
				header.Meta.Operation = "chat_completions"
				header.Meta.Endpoint = "/v1/chat/completions"
				header.Meta.ClientHarness = harness
			})
	}

	writeTraceFixture(t, outputDir, "a.http", writeFixture("multi-a", "sess-a", "chan-a", "chan-a", "openai_compatible", "gpt-4o", "claude-code",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`))
	writeTraceFixture(t, outputDir, "b.http", writeFixture("multi-b", "sess-b", "chan-b", "legacy-channel:claude", "anthropic", "claude-3-5-sonnet", "codex-cli",
		`{"model":"claude-3-5-sonnet","messages":[{"role":"user","content":"hello"}]}`))
	writeTraceFixture(t, outputDir, "c.http", writeFixture("multi-c", "sess-c", "chan-c", "chan-c", "openai_compatible", "gpt-4o-mini", "claude-code",
		`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}]}`))

	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	defer st.Close()
	syncStore(t, st)

	traceIDs := map[string]string{}
	for name, requestID := range map[string]string{"a": "req-multi-a", "b": "req-multi-b", "c": "req-multi-c"} {
		entry, err := st.GetByRequestID(requestID)
		if err != nil {
			t.Fatalf("GetByRequestID(%s) error = %v", requestID, err)
		}
		traceIDs[name] = entry.ID
	}
	// a parses, b fails and c has no trace_observations row at all, so it is
	// unparsed; the Sync walk queued a parse job for each of them.
	if err := st.SaveObservation(observe.TraceObservation{
		TraceID:       traceIDs["a"],
		Parser:        "openai",
		ParserVersion: "0.1.0",
		Status:        observe.ParseStatusParsed,
	}); err != nil {
		t.Fatalf("SaveObservation(parsed) error = %v", err)
	}
	if err := st.SaveObservation(observe.TraceObservation{
		TraceID:       traceIDs["b"],
		Parser:        "openai",
		ParserVersion: "0.1.0",
		Status:        observe.ParseStatus("failed"),
	}); err != nil {
		t.Fatalf("SaveObservation(failed) error = %v", err)
	}
	// Saving any observation upserts its parse job as parsed; requeue b so its
	// failed observation stays the facet under test rather than also matching
	// `observation=parsed` through the queue row.
	if err := st.EnqueueParseJob(traceIDs["b"]); err != nil {
		t.Fatalf("EnqueueParseJob(b) error = %v", err)
	}

	listTraces := func(query string) listResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/traces?window=all&page=1&page_size=50&"+query, nil)
		rr := httptest.NewRecorder()
		traceListReadHandler(st).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /api/traces?%s status = %d, body=%s", query, rr.Code, rr.Body.String())
		}
		var payload listResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("json.Unmarshal(/api/traces?%s) error = %v", query, err)
		}
		return payload
	}
	listSessions := func(query string) sessionListResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/sessions?window=all&page=1&page_size=50&"+query, nil)
		rr := httptest.NewRecorder()
		sessionListReadHandler(st).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /api/sessions?%s status = %d, body=%s", query, rr.Code, rr.Body.String())
		}
		var payload sessionListResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("json.Unmarshal(/api/sessions?%s) error = %v", query, err)
		}
		return payload
	}

	wantIDs := func(names ...string) []string {
		out := make([]string, 0, len(names))
		for _, name := range names {
			out = append(out, traceIDs[name])
		}
		sort.Strings(out)
		return out
	}
	sortedIDs := func(items []traceListItem) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.ID)
		}
		sort.Strings(out)
		return out
	}
	sortedSessions := func(items []sessionListItem) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.SessionID)
		}
		sort.Strings(out)
		return out
	}

	for _, tc := range []struct {
		name  string
		query string
		want  []string
	}{
		{"model exact match", "model=gpt-4o", []string{"a"}},
		{"model comma-separated OR", "model=gpt-4o,gpt-4o-mini", []string{"a", "c"}},
		{"model repeated OR", "model=gpt-4o&model=gpt-4o-mini", []string{"a", "c"}},
		{"channels OR", "channel=chan-a&channel=chan-b", []string{"a", "b"}},
		{"channel legacy selected_upstream prefix", "channel=legacy-channel", []string{"b"}},
		{"provider case-insensitive", "provider=OPENAI_COMPATIBLE", []string{"a", "c"}},
		{"providers OR", "provider=anthropic,openai_compatible", []string{"a", "b", "c"}},
		{"harnesses OR", "harness=codex-cli&harness=claude-code", []string{"a", "b", "c"}},
		{"observation parsed OR unparsed", "observation=parsed&observation=unparsed", []string{"a", "c"}},
		{"observation parsed OR failed", "observation=parsed,failed", []string{"a", "b"}},
		{"facets AND across groups", "channel=chan-a,chan-c&model=gpt-4o,gpt-4o-mini", []string{"a", "c"}},
		{"facets AND narrows to one", "channel=chan-a,chan-b&model=gpt-4o", []string{"a"}},
	} {
		t.Run("traces/"+tc.name, func(t *testing.T) {
			payload := listTraces(tc.query)
			want := wantIDs(tc.want...)
			if payload.Total != len(want) {
				t.Errorf("total = %d, want %d", payload.Total, len(want))
			}
			if got := sortedIDs(payload.Items); !reflect.DeepEqual(got, want) {
				t.Errorf("items = %v, want %v", got, want)
			}
			if payload.Stats.TotalRequest != len(want) {
				t.Errorf("stats.total_request = %d, want %d", payload.Stats.TotalRequest, len(want))
			}
		})
	}

	for _, tc := range []struct {
		name  string
		query string
		want  []string
	}{
		{"models OR", "model=gpt-4o,gpt-4o-mini", []string{"sess-a", "sess-c"}},
		{"channels OR", "channel=chan-b,chan-c", []string{"sess-b", "sess-c"}},
		{"channel legacy selected_upstream prefix", "channel=legacy-channel", []string{"sess-b"}},
		{"providers OR", "provider=anthropic,openai_compatible", []string{"sess-a", "sess-b", "sess-c"}},
		{"harnesses OR", "harness=codex-cli,claude-code", []string{"sess-a", "sess-b", "sess-c"}},
		{"observations parsed OR unparsed", "observation=parsed,unparsed", []string{"sess-a", "sess-c"}},
		{"facets AND across groups", "channel=chan-a,chan-b&provider=openai_compatible", []string{"sess-a"}},
	} {
		t.Run("sessions/"+tc.name, func(t *testing.T) {
			payload := listSessions(tc.query)
			want := append([]string{}, tc.want...)
			sort.Strings(want)
			if payload.Total != len(want) {
				t.Errorf("total = %d, want %d", payload.Total, len(want))
			}
			if got := sortedSessions(payload.Items); !reflect.DeepEqual(got, want) {
				t.Errorf("items = %v, want %v", got, want)
			}
		})
	}

	// The transport path and the legacy handler were handed the same raw query
	// by the read model; make sure repeated parameters survive URL encoding.
	values, err := url.ParseQuery("channel=chan-a&channel=chan-b&model=gpt-4o,gpt-4o-mini")
	if err != nil {
		t.Fatalf("url.ParseQuery() error = %v", err)
	}
	transportFilter := query.ParseListFilter(values, DisplayLocation())
	legacyFilter := parseListFilter(httptest.NewRequest(http.MethodGet, "/api/traces?"+values.Encode(), nil))
	if !reflect.DeepEqual(transportFilter, legacyFilter) {
		t.Fatalf("transport filter %#v != legacy filter %#v", transportFilter, legacyFilter)
	}
}
