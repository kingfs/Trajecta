package store

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// seedMultiFilterStore seeds five traces that exercise every multi-value facet:
// exact model matches (including two differently-cased spellings), channel_id
// and the legacy selected_upstream_id exact/prefix shapes, provider, client
// harness, and observation statuses spread across trace_observations,
// parse_jobs and rows with no observation at all.
func seedMultiFilterStore(t *testing.T) (*Store, map[string]string) {
	t.Helper()
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	write := func(name string, offset time.Duration, mutate func(*recordfile.MetaData), sessionID string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name+".http")
		if err := os.WriteFile(path, []byte("# trajecta/v3\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", name, err)
		}
		header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
		header.Meta.RequestID = "req-" + name
		header.Meta.Time = base.Add(offset)
		header.Meta.URL = "https://example.invalid/v1/chat/completions"
		header.Meta.Method = "POST"
		header.Meta.Endpoint = "/v1/chat/completions"
		header.Meta.StatusCode = 200
		header.Meta.ExchangeKind = "entry"
		if mutate != nil {
			mutate(&header.Meta)
		}
		traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, GroupingInfo{SessionID: sessionID, SessionSource: "header.session_id"})
		if err != nil {
			t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", name, err)
		}
		return traceID
	}

	ids := map[string]string{
		"a": write("a", time.Minute, func(meta *recordfile.MetaData) {
			meta.ChannelID = "chan-alpha"
			meta.SelectedUpstreamID = "chan-alpha"
			meta.Provider = "openai_compatible"
			meta.Model = "gpt-4o"
			meta.ClientHarness = "claude-code"
		}, "sess-a"),
		"b": write("b", 2*time.Minute, func(meta *recordfile.MetaData) {
			meta.ChannelID = ""
			meta.SelectedUpstreamID = "legacy-channel:gpt-4o"
			meta.Provider = "anthropic"
			meta.Model = "claude-3-5-sonnet"
			meta.ClientHarness = "codex-cli"
		}, "sess-b"),
		"c": write("c", 3*time.Minute, func(meta *recordfile.MetaData) {
			meta.ChannelID = "chan-c"
			meta.SelectedUpstreamID = "chan-beta:gpt-4o"
			meta.Provider = "openai_compatible"
			meta.Model = "gpt-4o-mini"
			meta.ClientHarness = "claude-code"
		}, "sess-b"),
		"d": write("d", 4*time.Minute, func(meta *recordfile.MetaData) {
			meta.ChannelID = "Chan-Gamma"
			meta.SelectedUpstreamID = "something-else"
			meta.Provider = "Google_GenAI"
			meta.Model = "GPT-4O-MINI"
			meta.ClientHarness = "Claude-Code"
		}, "sess-c"),
		"e": write("e", 5*time.Minute, func(meta *recordfile.MetaData) {
			meta.ChannelID = ""
			meta.SelectedUpstreamID = "legacy-exact"
			meta.Provider = "openai_compatible"
			meta.Model = "other-model"
			meta.ClientHarness = "codex-cli"
		}, "sess-d"),
	}

	now := time.Now().UTC()
	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := st.db.Exec(query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}
	// a, c and d carry observation rows; b is queued through parse_jobs only;
	// e has neither and is therefore unparsed.
	for _, tc := range []struct {
		name   string
		status string
	}{
		{"a", "parsed"},
		{"c", "failed"},
		{"d", "unsupported"},
	} {
		mustExec(`INSERT INTO trace_observations (trace_id, parser, parser_version, status, created_at, updated_at) VALUES (?, 'p', 'v', ?, ?, ?)`, ids[tc.name], tc.status, now, now)
	}
	mustExec(`INSERT INTO parse_jobs (trace_id, status, attempts, created_at, updated_at) VALUES (?, 'queued', 0, ?, ?)`, ids["b"], now, now)
	if err := st.RebuildSessionSummaries(); err != nil {
		t.Fatalf("RebuildSessionSummaries() error = %v", err)
	}
	return st, ids
}

func sortedNamesForIDs(ids map[string]string, names ...string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, ids[name])
	}
	sort.Strings(out)
	return out
}

func sortedItemIDs(items []LogEntry) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	sort.Strings(out)
	return out
}

func sortedCopyStrings(values []string) []string {
	out := append([]string{}, values...)
	sort.Strings(out)
	return out
}

func TestMultiValueTraceFiltersAgreeAcrossReadPaths(t *testing.T) {
	st, ids := seedMultiFilterStore(t)

	all := []string{"a", "b", "c", "d", "e"}
	cases := []struct {
		name   string
		filter ListFilter
		want   []string
	}{
		{
			name:   "models exact OR case-insensitive",
			filter: ListFilter{Models: []string{"gpt-4o", "GPT-4O-MINI"}},
			want:   []string{"a", "c", "d"},
		},
		{
			name:   "models exact does not substring match",
			filter: ListFilter{Models: []string{"gpt-4o"}},
			want:   []string{"a"},
		},
		{
			name:   "legacy single model keeps substring semantics",
			filter: ListFilter{Model: "gpt-4o"},
			want:   []string{"a", "c", "d"},
		},
		{
			name:   "providers OR case-insensitive",
			filter: ListFilter{Providers: []string{"OPENAI_COMPATIBLE", "google_genai"}},
			want:   []string{"a", "c", "d", "e"},
		},
		{
			name:   "providers exact does not substring match",
			filter: ListFilter{Providers: []string{"openai"}},
			want:   nil,
		},
		{
			name:   "harnesses OR case-insensitive",
			filter: ListFilter{Harnesses: []string{"codex-cli", "CLAUDE-CODE"}},
			want:   all,
		},
		{
			name:   "harnesses exact does not substring match",
			filter: ListFilter{Harnesses: []string{"claude"}},
			want:   nil,
		},
		{
			name:   "channel by channel_id",
			filter: ListFilter{Channels: []string{"chan-alpha"}},
			want:   []string{"a"},
		},
		{
			name:   "channel by channel_id case-insensitive",
			filter: ListFilter{Channels: []string{"chan-gamma"}},
			want:   []string{"d"},
		},
		{
			name:   "channel by legacy selected_upstream_id exact",
			filter: ListFilter{Channels: []string{"legacy-exact"}},
			want:   []string{"e"},
		},
		{
			name:   "channel by legacy selected_upstream_id prefix",
			filter: ListFilter{Channels: []string{"legacy-channel"}},
			want:   []string{"b"},
		},
		{
			name:   "channel prefix requires the colon boundary",
			filter: ListFilter{Channels: []string{"legacy"}},
			want:   nil,
		},
		{
			name:   "channels OR multiple values",
			filter: ListFilter{Channels: []string{"chan-alpha", "legacy-exact"}},
			want:   []string{"a", "e"},
		},
		{
			name:   "observations OR across observation rows",
			filter: ListFilter{ObservationStatuses: []string{"failed", "unsupported"}},
			want:   []string{"c", "d"},
		},
		{
			name:   "observations parsed",
			filter: ListFilter{ObservationStatuses: []string{"parsed"}},
			want:   []string{"a"},
		},
		{
			name:   "observations queued from parse_jobs",
			filter: ListFilter{ObservationStatuses: []string{"queued"}},
			want:   []string{"b"},
		},
		{
			name:   "observations unparsed",
			filter: ListFilter{ObservationStatuses: []string{"unparsed"}},
			// b has no trace_observations row either; it only has a queued
			// parse job, and the unparsed definition has always been the
			// absence of that row.
			want: []string{"b", "e"},
		},
		{
			name:   "observations unparsed OR parsed",
			filter: ListFilter{ObservationStatuses: []string{"parsed", "unparsed"}},
			want:   []string{"a", "b", "e"},
		},
		{
			name:   "observations ignore unknown values",
			filter: ListFilter{ObservationStatuses: []string{"not-a-status", "PARSED"}},
			want:   []string{"a"},
		},
		{
			name:   "legacy single observation keeps its case-insensitive match",
			filter: ListFilter{ObservationStatus: "Queued"},
			want:   []string{"b"},
		},
		{
			name: "facets AND together",
			filter: ListFilter{
				Channels:            []string{"chan-alpha", "chan-beta"},
				Models:              []string{"gpt-4o", "gpt-4o-mini"},
				Providers:           []string{"openai_compatible"},
				Harnesses:           []string{"claude-code"},
				ObservationStatuses: []string{"parsed", "failed"},
			},
			want: []string{"a", "c"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := sortedNamesForIDs(ids, tc.want...)
			if len(tc.want) == 0 {
				want = []string{}
			}

			page, err := st.ListPage(1, 50, tc.filter)
			if err != nil {
				t.Fatalf("ListPage(%+v) error = %v", tc.filter, err)
			}
			if page.Total != len(tc.want) {
				t.Errorf("ListPage total = %d, want %d", page.Total, len(tc.want))
			}
			if got := sortedItemIDs(page.Items); !reflect.DeepEqual(got, want) {
				t.Errorf("ListPage items = %v, want %v", got, want)
			}

			after, err := st.ListPageAfter(50, tc.filter, TraceCursor{})
			if err != nil {
				t.Fatalf("ListPageAfter(%+v) error = %v", tc.filter, err)
			}
			if after.Total != len(tc.want) {
				t.Errorf("ListPageAfter total = %d, want %d", after.Total, len(tc.want))
			}
			if got := sortedItemIDs(after.Items); !reflect.DeepEqual(got, want) {
				t.Errorf("ListPageAfter items = %v, want %v", got, want)
			}

			traceIDs, err := st.ListTraceIDs(tc.filter, 0)
			if err != nil {
				t.Fatalf("ListTraceIDs(%+v) error = %v", tc.filter, err)
			}
			if got := sortedCopyStrings(traceIDs); !reflect.DeepEqual(got, want) {
				t.Errorf("ListTraceIDs = %v, want %v", got, want)
			}

			stats, err := st.Stats(tc.filter)
			if err != nil {
				t.Fatalf("Stats(%+v) error = %v", tc.filter, err)
			}
			if stats.TotalRequest != len(tc.want) {
				t.Errorf("Stats.TotalRequest = %d, want %d", stats.TotalRequest, len(tc.want))
			}
		})
	}
}

func TestSessionMultiValueFiltersAgreeAcrossReadPaths(t *testing.T) {
	st, ids := seedMultiFilterStore(t)
	// ids are only needed to make the fixture relationship explicit; sessions
	// are asserted by their stable ids below.
	_ = ids

	cases := []struct {
		name   string
		filter ListFilter
		want   []string
	}{
		{
			name:   "channels OR",
			filter: ListFilter{Channels: []string{"chan-alpha", "chan-gamma"}},
			want:   []string{"sess-a", "sess-c"},
		},
		{
			name:   "channel legacy prefix",
			filter: ListFilter{Channels: []string{"legacy-channel"}},
			want:   []string{"sess-b"},
		},
		{
			name:   "models OR exact",
			filter: ListFilter{Models: []string{"gpt-4o-mini", "other-model"}},
			want:   []string{"sess-b", "sess-c", "sess-d"},
		},
		{
			name:   "providers OR",
			filter: ListFilter{Providers: []string{"anthropic", "google_genai"}},
			want:   []string{"sess-b", "sess-c"},
		},
		{
			name:   "harnesses OR",
			filter: ListFilter{Harnesses: []string{"codex-cli"}},
			want:   []string{"sess-b", "sess-d"},
		},
		{
			name:   "observations OR",
			filter: ListFilter{ObservationStatuses: []string{"parsed", "unparsed"}},
			want:   []string{"sess-a", "sess-b", "sess-d"},
		},
		{
			name:   "observations queued and failed",
			filter: ListFilter{ObservationStatuses: []string{"queued", "failed"}},
			want:   []string{"sess-b"},
		},
		{
			name:   "legacy provider stays assertable",
			filter: ListFilter{Provider: "anthropic"},
			want:   []string{"sess-b"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st.useSessionSummaryRead = false
			fromLogs := sessionIDsOf(t, st, tc.filter)
			st.useSessionSummaryRead = true
			fromSummaries := sessionIDsOf(t, st, tc.filter)
			if !reflect.DeepEqual(fromLogs, fromSummaries) {
				t.Fatalf("filter %+v: log path returned %v, summary path returned %v; the same filter must not depend on database.use_session_summary_read", tc.filter, fromLogs, fromSummaries)
			}
			if want := sortedCopyStrings(tc.want); !reflect.DeepEqual(fromLogs, want) {
				t.Fatalf("filter %+v returned %v, want %v", tc.filter, fromLogs, want)
			}
		})
	}
}

func TestSessionSummaryReadUnsupportedForMultiValueFilters(t *testing.T) {
	supported := ListFilter{Provider: "openai_compatible"}
	if !sessionSummaryFilterSupported(supported) {
		t.Errorf("sessionSummaryFilterSupported(%+v) = false, want true: the legacy single provider filter keeps the summary path", supported)
	}
	for _, tc := range []struct {
		name   string
		filter ListFilter
	}{
		{"channels", ListFilter{Channels: []string{"chan-a"}}},
		{"models", ListFilter{Models: []string{"gpt-4o"}}},
		{"providers", ListFilter{Providers: []string{"openai_compatible"}}},
		{"harnesses", ListFilter{Harnesses: []string{"claude-code"}}},
		{"observation statuses", ListFilter{ObservationStatuses: []string{"parsed"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if sessionSummaryFilterSupported(tc.filter) {
				t.Errorf("sessionSummaryFilterSupported(%+v) = true, want false so the filter falls back to the log path", tc.filter)
			}
		})
	}
}

func TestListPageAfterKeysetWalkWithMultiValueFilter(t *testing.T) {
	st, ids := seedMultiFilterStore(t)
	filter := ListFilter{Providers: []string{"openai_compatible"}}

	var (
		cursor TraceCursor
		seen   []string
	)
	for step := 0; step < 5; step++ {
		page, err := st.ListPageAfter(2, filter, cursor)
		if err != nil {
			t.Fatalf("ListPageAfter(step %d) error = %v", step, err)
		}
		if page.Total != 3 || page.TotalPages != 2 {
			t.Fatalf("step %d metadata = total %d / pages %d, want 3 / 2", step, page.Total, page.TotalPages)
		}
		for _, item := range page.Items {
			seen = append(seen, item.ID)
		}
		if !page.HasMore {
			break
		}
		last := page.Items[len(page.Items)-1]
		cursor = TraceCursor{RecordedAt: last.Header.Meta.Time, TraceID: last.ID}
	}
	if got, want := sortedCopyStrings(seen), sortedNamesForIDs(ids, "a", "c", "e"); !reflect.DeepEqual(got, want) {
		t.Fatalf("keyset walk visited %v, want %v", got, want)
	}
}

// TestMultiValuePredicatesRenderPostgresPlaceholders guards the ent path for
// Postgres: every value in the multi-value facets must render dialect-aware
// "$n" placeholders, including the correlated observation subqueries, rather
// than the literal "?" that a raw SQL fragment would leave behind.
func TestMultiValuePredicatesRenderPostgresPlaceholders(t *testing.T) {
	selector := entsql.Dialect(dialect.Postgres).Select().From(entsql.Table("logs"))
	filter := ListFilter{
		Channels:            []string{"chan-a", "chan-b"},
		Models:              []string{"gpt-4o", "gpt-4o-mini"},
		Providers:           []string{"openai_compatible"},
		Harnesses:           []string{"claude-code"},
		ObservationStatuses: []string{"parsed", "unparsed"},
	}
	for _, pred := range buildTraceLogPredicates(filter) {
		pred(selector)
	}
	query, args := selector.Query()
	if strings.Contains(query, "?") {
		t.Fatalf("Postgres multi-filter SQL still contains a literal '?' placeholder: %s", query)
	}
	// channel 2*3 + model 2 + provider 1 + harness 1 + parsed 2 + unparsed 0.
	if len(args) != 12 {
		t.Fatalf("Postgres multi-filter SQL args = %d, want 12: %s", len(args), query)
	}
	for _, placeholder := range []string{"$1", "$12"} {
		if !strings.Contains(query, placeholder) {
			t.Fatalf("Postgres multi-filter SQL is missing %s: %s", placeholder, query)
		}
	}
}
