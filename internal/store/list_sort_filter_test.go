package store

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// listSortFixture is one seeded trace. Every column the list can sort by is
// distinct across the fixture, so the expected order is fully determined by the
// primary column and a page boundary cannot hide a wrong order behind a tie.
type listSortFixture struct {
	name       string
	recordedAt time.Time
	model      string
	endpoint   string
	sessionID  string
	statusCode int
	durationMs int64
	totalToken int
	isStream   bool
}

// seedListSortFixture writes the fixture and returns the store plus the rows in
// recorded_at ascending order (the reverse of the default page order).
func seedListSortFixture(t *testing.T) (*Store, []listSortFixture) {
	t.Helper()
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	rows := []listSortFixture{
		{name: "alpha", recordedAt: base, model: "gpt-alpha", endpoint: "/v1/chat/completions", sessionID: "sess-a", statusCode: 200, durationMs: 900, totalToken: 40, isStream: true},
		{name: "bravo", recordedAt: base.Add(1 * time.Minute), model: "claude-bravo", endpoint: "/v1/messages", sessionID: "sess-b", statusCode: 201, durationMs: 120, totalToken: 900, isStream: false},
		{name: "charlie", recordedAt: base.Add(2 * time.Minute), model: "gpt-charlie", endpoint: "/v1/responses", sessionID: "sess-c", statusCode: 400, durationMs: 2500, totalToken: 10, isStream: true},
		{name: "delta", recordedAt: base.Add(3 * time.Minute), model: "gemini-delta", endpoint: "/v1beta/models", sessionID: "sess-d", statusCode: 429, durationMs: 40, totalToken: 500, isStream: false},
		{name: "echo", recordedAt: base.Add(4 * time.Minute), model: "gpt-echo", endpoint: "/v1/embeddings", sessionID: "sess-e", statusCode: 500, durationMs: 700, totalToken: 70, isStream: true},
		{name: "foxtrot", recordedAt: base.Add(5 * time.Minute), model: "claude-foxtrot", endpoint: "/v1/completions", sessionID: "sess-f", statusCode: 503, durationMs: 1300, totalToken: 250, isStream: false},
		{name: "golf", recordedAt: base.Add(6 * time.Minute), model: "gpt-golf", endpoint: "/v1/audio/speech", sessionID: "sess-g", statusCode: 502, durationMs: 60, totalToken: 5, isStream: true},
	}
	dir := t.TempDir()
	for _, row := range rows {
		path := filepath.Join(dir, row.name+".http")
		if err := os.WriteFile(path, []byte("# trajecta/v3\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", row.name, err)
		}
		header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
		header.Meta.RequestID = "req-" + row.name
		header.Meta.Time = row.recordedAt
		header.Meta.Model = row.model
		header.Meta.Provider = "openai_compatible"
		header.Meta.Operation = "chat_completions"
		header.Meta.Endpoint = row.endpoint
		header.Meta.URL = "https://api.openai.com" + row.endpoint
		header.Meta.Method = http.MethodPost
		header.Meta.StatusCode = row.statusCode
		header.Meta.DurationMs = row.durationMs
		header.Meta.ExchangeKind = "entry"
		header.Layout.IsStream = row.isStream
		header.Usage.TotalTokens = row.totalToken
		if err := st.UpsertLogWithGrouping(path, header, GroupingInfo{SessionID: row.sessionID, SessionSource: "header"}); err != nil {
			t.Fatalf("UpsertLogWithGrouping(%s) error = %v", row.name, err)
		}
	}
	return st, rows
}

func listPageNames(t *testing.T, st *Store, page int, pageSize int, filter ListFilter) []string {
	t.Helper()
	result, err := st.ListPage(page, pageSize, filter)
	if err != nil {
		t.Fatalf("ListPage(%d, %d, %+v) error = %v", page, pageSize, filter, err)
	}
	names := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		names = append(names, item.Header.Meta.RequestID)
	}
	return names
}

// TestTraceListStatusCodeAndStreamFiltersAgreeAcrossReadPaths pins the two new
// exact filters on every read path at once.
//
// The ent page, the raw counters (Stats) and ListTraceIDs are three statements
// over the same filter, and a filter only one of them honours would show a list
// whose own total disagrees with it. The status filter is also deliberately
// distinct from the success/error vocabulary: `status=429` is not a spelling
// the list knows, but the 429 chip sends the number.
func TestTraceListStatusCodeAndStreamFiltersAgreeAcrossReadPaths(t *testing.T) {
	st, rows := seedListSortFixture(t)

	streamed := true
	notStreamed := false
	assertAgree := func(label string, filter ListFilter, want []string) {
		t.Helper()
		got := listPageNames(t, st, 1, 50, filter)
		if len(got) != len(want) {
			t.Fatalf("%s: ListPage returned %v, want %v", label, got, want)
		}
		stats, err := st.Stats(filter)
		if err != nil {
			t.Fatalf("%s: Stats error = %v", label, err)
		}
		if stats.TotalRequest != len(want) {
			t.Fatalf("%s: Stats.TotalRequest = %d, want %d (the counters must agree with the list)", label, stats.TotalRequest, len(want))
		}
		ids, err := st.ListTraceIDs(filter, 50)
		if err != nil {
			t.Fatalf("%s: ListTraceIDs error = %v", label, err)
		}
		if len(ids) != len(want) {
			t.Fatalf("%s: ListTraceIDs returned %d ids, want %d", label, len(ids), len(want))
		}
	}

	assertAgree("status 429", ListFilter{StatusCode: 429}, []string{"req-delta"})
	assertAgree("status 200", ListFilter{StatusCode: 200}, []string{"req-alpha"})
	assertAgree("status 500", ListFilter{StatusCode: 500}, []string{"req-echo"})
	assertAgree("status 599 has no rows", ListFilter{StatusCode: 599}, nil)
	assertAgree("streamed", ListFilter{IsStream: &streamed}, []string{"req-alpha", "req-charlie", "req-echo", "req-golf"})
	assertAgree("not streamed", ListFilter{IsStream: &notStreamed}, []string{"req-bravo", "req-delta", "req-foxtrot"})
	// Absent is the zero value and must keep every row, including the ones the
	// two concrete values split between them.
	assertAgree("stream either", ListFilter{}, requestIDsOf(rows))
	// The two filters combine with each other and with the existing ones.
	assertAgree("streamed 429", ListFilter{StatusCode: 429, IsStream: &streamed}, nil)
	assertAgree("streamed success", ListFilter{StatusCode: 200, IsStream: &streamed}, []string{"req-alpha"})
}

func requestIDsOf(rows []listSortFixture) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, "req-"+row.name)
	}
	return out
}

// TestTraceListSortAppliesBeforeThePageWindow is the page-window proof.
//
// A sort that only reorders the rows the database happened to return is the bug
// the traffic table's header click used to be: the arrow moves, the page does
// not. Seeding more rows than one page and walking every page is what shows the
// order is global - the concatenation of the pages has to be the full sorted
// list, and the default order has to stay the newest-first order it always was.
func TestTraceListSortAppliesBeforeThePageWindow(t *testing.T) {
	st, rows := seedListSortFixture(t)

	names := func(column ListSortColumn) []string {
		sorted := make([]listSortFixture, len(rows))
		copy(sorted, rows)
		switch column {
		case ListSortTime:
			// recorded_at ascending is the seed order; the default is its reverse.
		case ListSortStatus:
			sortByFixture(sorted, func(a, b listSortFixture) bool { return a.statusCode < b.statusCode })
		case ListSortDuration:
			sortByFixture(sorted, func(a, b listSortFixture) bool { return a.durationMs < b.durationMs })
		case ListSortTokens:
			sortByFixture(sorted, func(a, b listSortFixture) bool { return a.totalToken < b.totalToken })
		case ListSortModel:
			sortByFixture(sorted, func(a, b listSortFixture) bool { return a.model < b.model })
		case ListSortEndpoint:
			sortByFixture(sorted, func(a, b listSortFixture) bool { return a.endpoint < b.endpoint })
		case ListSortSession:
			sortByFixture(sorted, func(a, b listSortFixture) bool { return a.sessionID < b.sessionID })
		}
		out := make([]string, 0, len(sorted))
		for _, row := range sorted {
			out = append(out, "req-"+row.name)
		}
		return out
	}

	const pageSize = 3
	for _, column := range ListSortColumns {
		for _, descending := range []bool{false, true} {
			ascending := names(column)
			want := ascending
			if descending {
				want = reverseStrings(ascending)
			}
			var got []string
			for page := 1; page <= 3; page++ {
				got = append(got, listPageNames(t, st, page, pageSize, ListFilter{Sort: ListSort{Column: column, Descending: descending}})...)
			}
			assertStringSliceEqual(t, "sort="+string(column), got, want)

			// The raw-SQL list path (ListTraceIDs) shares the whitelist and has
			// to apply the same order before its LIMIT, or the two readers of
			// one filter would disagree about which rows are the first page.
			rawIDs, err := st.ListTraceIDs(ListFilter{Sort: ListSort{Column: column, Descending: descending}}, 50)
			if err != nil {
				t.Fatalf("ListTraceIDs(sort=%s) error = %v", column, err)
			}
			rawNames := make([]string, 0, len(rawIDs))
			for _, id := range rawIDs {
				entry, err := st.GetByID(id)
				if err != nil {
					t.Fatalf("GetByID(%s) error = %v", id, err)
				}
				rawNames = append(rawNames, entry.Header.Meta.RequestID)
			}
			assertStringSliceEqual(t, "ListTraceIDs sort="+string(column), rawNames, want)
		}
	}

	// The default order is unchanged: newest first.
	var defaultOrder []string
	for page := 1; page <= 3; page++ {
		defaultOrder = append(defaultOrder, listPageNames(t, st, page, pageSize, ListFilter{})...)
	}
	assertStringSliceEqual(t, "default order", defaultOrder, reverseStrings(names(ListSortTime)))
}

func sortByFixture(rows []listSortFixture, less func(a, b listSortFixture) bool) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && less(rows[j], rows[j-1]); j-- {
			rows[j], rows[j-1] = rows[j-1], rows[j]
		}
	}
}

func reverseStrings(values []string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[len(values)-1-i] = value
	}
	return out
}

func assertStringSliceEqual(t *testing.T, label string, got []string, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %v, want %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v, want %v", label, got, want)
		}
	}
}

func TestParseListSort(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		sort    string
		order   string
		want    ListSort
		badSort bool
	}{
		{name: "absent", want: ListSort{}},
		{name: "ascending column", sort: "duration", want: ListSort{Column: ListSortDuration}},
		{name: "descending sign", sort: "-duration", want: ListSort{Column: ListSortDuration, Descending: true}},
		{name: "order desc", sort: "duration", order: "desc", want: ListSort{Column: ListSortDuration, Descending: true}},
		{name: "order asc overrides the sign", sort: "-duration", order: "asc", want: ListSort{Column: ListSortDuration}},
		{name: "order is case insensitive", sort: "time", order: "DESC", want: ListSort{Column: ListSortTime, Descending: true}},
		{name: "every whitelisted column", sort: "session", want: ListSort{Column: ListSortSession}},
		{name: "unknown column", sort: "provider", badSort: true},
		{name: "bare sign", sort: "-", badSort: true},
		{name: "unknown order", sort: "time", order: "sideways", badSort: true},
		// An order without a column is not a sort; it is not an unknown column
		// either, so it keeps the default order instead of failing the request.
		{name: "order without a column", order: "desc", want: ListSort{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseListSort(tc.sort, tc.order)
			if tc.badSort {
				if !errors.Is(err, ErrListSortInvalid) {
					t.Fatalf("ParseListSort(%q, %q) error = %v, want ErrListSortInvalid", tc.sort, tc.order, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseListSort(%q, %q) error = %v", tc.sort, tc.order, err)
			}
			if got != tc.want {
				t.Fatalf("ParseListSort(%q, %q) = %+v, want %+v", tc.sort, tc.order, got, tc.want)
			}
		})
	}
}

// TestFindingFilterByDetector pins the inbox's detector facet on both finding
// reads: the per-trace list and the global page share the vocabulary, so a
// filter one of them ignored would show a page whose own total disagrees with
// it.
func TestFindingFilterByDetector(t *testing.T) {
	st, rows := seedListSortFixture(t)
	first := listPageNames(t, st, 1, 1, ListFilter{})
	if len(first) != 1 {
		t.Fatalf("seeded traces = %v, want at least one", first)
	}
	traceID, err := st.GetByRequestID(first[0])
	if err != nil {
		t.Fatalf("GetByRequestID(%s) error = %v", first[0], err)
	}
	findings := []observe.Finding{
		{ID: "f-shell", Category: "dangerous_command", Severity: observe.SeverityHigh, Title: "shell", Detector: "dangerous_shell", DetectorVersion: "0.1.0"},
		{ID: "f-credential", Category: "credential_leak", Severity: observe.SeverityHigh, Title: "credential", Detector: "credential.regex", DetectorVersion: "0.1.0"},
		{ID: "f-pii", Category: "pii", Severity: observe.SeverityMedium, Title: "pii", Detector: "pii.observation", DetectorVersion: "0.1.0"},
	}
	if err := st.SaveFindings(traceID.ID, findings); err != nil {
		t.Fatalf("SaveFindings() error = %v", err)
	}

	all, total, err := st.ListAllFindingsPage(FindingFilter{Detector: "credential.regex"}, 50, 0)
	if err != nil {
		t.Fatalf("ListAllFindingsPage(detector) error = %v", err)
	}
	if total != 1 || len(all) != 1 || all[0].ID != "f-credential" {
		t.Fatalf("ListAllFindingsPage(detector) = %+v total=%d, want the credential finding only", all, total)
	}
	// The id is a controlled vocabulary, so the match is case-insensitive, like
	// the severity and category filters next to it.
	all, total, err = st.ListAllFindingsPage(FindingFilter{Detector: "CREDENTIAL.REGEX"}, 50, 0)
	if err != nil {
		t.Fatalf("ListAllFindingsPage(upper detector) error = %v", err)
	}
	if total != 1 || len(all) != 1 || all[0].ID != "f-credential" {
		t.Fatalf("ListAllFindingsPage(upper detector) = %+v total=%d, want the credential finding only", all, total)
	}
	// `all` is the vocabulary's "no filter", the same as an absent value.
	all, total, err = st.ListAllFindingsPage(FindingFilter{Detector: "all"}, 50, 0)
	if err != nil {
		t.Fatalf("ListAllFindingsPage(all) error = %v", err)
	}
	if total != 3 || len(all) != 3 {
		t.Fatalf("ListAllFindingsPage(all) total=%d, want every finding", total)
	}

	perTrace, err := st.ListFindings(traceID.ID, FindingFilter{Detector: "dangerous_shell"})
	if err != nil {
		t.Fatalf("ListFindings(detector) error = %v", err)
	}
	if len(perTrace) != 1 || perTrace[0].ID != "f-shell" {
		t.Fatalf("ListFindings(detector) = %+v, want the shell finding only", perTrace)
	}
	// The detector combines with the existing filters instead of replacing them.
	perTrace, err = st.ListFindings(traceID.ID, FindingFilter{Detector: "dangerous_shell", Severity: "medium"})
	if err != nil {
		t.Fatalf("ListFindings(detector+severity) error = %v", err)
	}
	if len(perTrace) != 0 {
		t.Fatalf("ListFindings(detector+severity) = %+v, want no rows", perTrace)
	}
	_ = rows
}
