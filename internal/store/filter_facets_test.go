package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// seedFacetTrace indexes one cassette-shaped row with explicit metadata. The
// cassette file only needs to exist; the facet queries read the logs index.
func seedFacetTrace(t *testing.T, st *Store, dir, name string, meta recordfile.MetaData) string {
	t.Helper()
	if meta.RequestID == "" {
		meta.RequestID = "req_" + name
	}
	if meta.Method == "" {
		meta.Method = "POST"
	}
	if meta.URL == "" {
		meta.URL = "https://api.openai.com/v1/chat/completions"
	}
	if meta.StatusCode == 0 {
		meta.StatusCode = 200
	}
	path := filepath.Join(dir, name+".http")
	if err := os.WriteFile(path, []byte("# trajecta/v3\n"), 0o600); err != nil {
		t.Fatalf("write cassette %s: %v", name, err)
	}
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3", Meta: meta}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", name, err)
	}
	return traceID
}

func insertFacetObservation(t *testing.T, st *Store, traceID, status string) {
	t.Helper()
	now := time.Now().UTC().Format(timeLayout)
	if _, err := st.db.Exec(`
		INSERT INTO trace_observations (trace_id, parser, parser_version, status, created_at, updated_at)
		VALUES (?, 'test', '1', ?, ?, ?)
	`, traceID, status, now, now); err != nil {
		t.Fatalf("insert trace_observations(%s, %s) error = %v", traceID, status, err)
	}
}

func insertFacetParseJob(t *testing.T, st *Store, traceID, status string) {
	t.Helper()
	now := time.Now().UTC().Format(timeLayout)
	if _, err := st.db.Exec(`
		INSERT INTO parse_jobs (trace_id, status, priority, attempts, created_at, updated_at)
		VALUES (?, ?, 'fresh', 0, ?, ?)
	`, traceID, status, now, now); err != nil {
		t.Fatalf("insert parse_jobs(%s, %s) error = %v", traceID, status, err)
	}
}

func TestTraceFilterFacetCountsWindowVisibilityAndFacets(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	seedFacetTrace(t, st, dir, "a", recordfile.MetaData{
		Time:              base.Add(-90 * time.Minute),
		Model:             "GPT-4o",
		Provider:          "openai",
		ChannelID:         "ch-a",
		ClientHarness:     "claude-code",
		ClientHarnessName: "Claude Code",
	})
	seedFacetTrace(t, st, dir, "b", recordfile.MetaData{
		Time:              base.Add(-60 * time.Minute),
		Model:             "gpt-4o",
		Provider:          "openai",
		ChannelID:         "ch-a",
		ClientHarness:     "claude-code",
		ClientHarnessName: "Claude Code",
		ExchangeKind:      "proxy",
	})
	seedFacetTrace(t, st, dir, "c", recordfile.MetaData{
		Time:              base.Add(-30 * time.Minute),
		Model:             "claude-3",
		Provider:          "anthropic",
		ChannelID:         "ch-missing",
		ClientHarness:     "codex-cli",
		ClientHarnessName: "Codex CLI",
		ExchangeKind:      "entry",
	})
	// A local Responses model child call is not client-visible and must not
	// contribute to any facet.
	seedFacetTrace(t, st, dir, "invisible-child", recordfile.MetaData{
		Time:              base.Add(-10 * time.Minute),
		Model:             "gpt-4o",
		Provider:          "openai",
		ChannelID:         "ch-a",
		ClientHarness:     "claude-code",
		ClientHarnessName: "Claude Code",
		ExchangeKind:      "model",
	})
	// Outside the window.
	seedFacetTrace(t, st, dir, "old", recordfile.MetaData{
		Time:              base.Add(-3 * time.Hour),
		Model:             "gpt-4o",
		Provider:          "openai",
		ChannelID:         "ch-old",
		ClientHarness:     "claude-code",
		ClientHarnessName: "Claude Code",
	})
	// Empty channel/harness and the list-models sentinel must not become filter
	// options, while the row still counts for provider and unparsed.
	seedFacetTrace(t, st, dir, "sentinel", recordfile.MetaData{
		Time:         base.Add(-20 * time.Minute),
		Model:        "list_models",
		Provider:     "openai",
		URL:          "https://api.openai.com/v1/models",
		ExchangeKind: "entry",
	})

	counts, err := st.TraceFilterFacetCounts(base.Add(-2 * time.Hour))
	if err != nil {
		t.Fatalf("TraceFilterFacetCounts() error = %v", err)
	}

	assertFacetValues(t, "channels", counts.Channels, []TraceFilterFacetValue{
		{Value: "ch-a", Count: 2},
		{Value: "ch-missing", Count: 1},
	})
	assertFacetValues(t, "models", counts.Models, []TraceFilterFacetValue{
		{Value: "gpt-4o", Label: "gpt-4o", Count: 2},
		{Value: "claude-3", Label: "claude-3", Count: 1},
	})
	assertFacetValues(t, "providers", counts.Providers, []TraceFilterFacetValue{
		{Value: "openai", Label: "openai", Count: 3},
		{Value: "anthropic", Label: "anthropic", Count: 1},
	})
	assertFacetValues(t, "harnesses", counts.Harnesses, []TraceFilterFacetValue{
		{Value: "claude-code", Label: "Claude Code", Count: 2},
		{Value: "codex-cli", Label: "Codex CLI", Count: 1},
	})
	assertFacetValues(t, "observations", counts.Observations, []TraceFilterFacetValue{
		{Value: "unparsed", Label: "unparsed", Count: 4},
	})

	// Zero since is unbounded: the out-of-window row joins the counts, the
	// invisible child call still does not.
	all, err := st.TraceFilterFacetCounts(time.Time{})
	if err != nil {
		t.Fatalf("TraceFilterFacetCounts(all) error = %v", err)
	}
	assertFacetValues(t, "channels(all)", all.Channels, []TraceFilterFacetValue{
		{Value: "ch-a", Count: 2},
		{Value: "ch-missing", Count: 1},
		{Value: "ch-old", Count: 1},
	})
	assertFacetValues(t, "models(all)", all.Models, []TraceFilterFacetValue{
		{Value: "gpt-4o", Label: "gpt-4o", Count: 3},
		{Value: "claude-3", Label: "claude-3", Count: 1},
	})
	assertFacetValues(t, "providers(all)", all.Providers, []TraceFilterFacetValue{
		{Value: "openai", Label: "openai", Count: 4},
		{Value: "anthropic", Label: "anthropic", Count: 1},
	})
	assertFacetValues(t, "harnesses(all)", all.Harnesses, []TraceFilterFacetValue{
		{Value: "claude-code", Label: "Claude Code", Count: 3},
		{Value: "codex-cli", Label: "Codex CLI", Count: 1},
	})
	assertFacetValues(t, "observations(all)", all.Observations, []TraceFilterFacetValue{
		{Value: "unparsed", Label: "unparsed", Count: 5},
	})
}

func TestTraceFilterFacetHarnessLabelsPreferLatestNonEmptyName(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	seedFacetTrace(t, st, dir, "old-name", recordfile.MetaData{
		Time:              base.Add(-3 * time.Hour),
		ClientHarness:     "claude-code",
		ClientHarnessName: "Old Name",
	})
	seedFacetTrace(t, st, dir, "new-name", recordfile.MetaData{
		Time:              base.Add(-2 * time.Hour),
		ClientHarness:     "claude-code",
		ClientHarnessName: "Claude Code",
	})
	// The newest row has no display name; the latest non-empty name still wins.
	seedFacetTrace(t, st, dir, "newest-empty", recordfile.MetaData{
		Time:          base.Add(-1 * time.Hour),
		ClientHarness: "claude-code",
	})
	seedFacetTrace(t, st, dir, "plain", recordfile.MetaData{
		Time:          base.Add(-30 * time.Minute),
		ClientHarness: "plain-cli",
	})

	counts, err := st.TraceFilterFacetCounts(base.Add(-4 * time.Hour))
	if err != nil {
		t.Fatalf("TraceFilterFacetCounts() error = %v", err)
	}
	assertFacetValues(t, "harnesses", counts.Harnesses, []TraceFilterFacetValue{
		{Value: "claude-code", Label: "Claude Code", Count: 3},
		{Value: "plain-cli", Label: "", Count: 1},
	})
}

func TestTraceFilterFacetObservationCountsUnionAndUnparsed(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	since := base.Add(-2 * time.Hour)
	seed := func(name string, at time.Time, exchangeKind string) string {
		return seedFacetTrace(t, st, dir, name, recordfile.MetaData{
			Time:         at,
			Model:        "gpt-4o",
			Provider:     "openai",
			ExchangeKind: exchangeKind,
		})
	}
	parsed := seed("parsed", base.Add(-90*time.Minute), "")
	failed := seed("failed", base.Add(-80*time.Minute), "")
	queued := seed("queued", base.Add(-70*time.Minute), "")
	running := seed("running", base.Add(-60*time.Minute), "")
	unsupported := seed("unsupported", base.Add(-50*time.Minute), "")
	seed("unparsed", base.Add(-40*time.Minute), "")
	invisible := seed("invisible", base.Add(-30*time.Minute), "model")
	old := seed("old", base.Add(-3*time.Hour), "")

	// Same status in both tables counts once.
	insertFacetObservation(t, st, parsed, "parsed")
	insertFacetParseJob(t, st, parsed, "parsed")
	insertFacetObservation(t, st, failed, "failed")
	insertFacetParseJob(t, st, failed, "failed")
	// Queued exists only in parse_jobs, so it is also unparsed (no
	// trace_observations row) under the list's observation predicate.
	insertFacetParseJob(t, st, queued, "queued")
	insertFacetObservation(t, st, running, "running")
	insertFacetParseJob(t, st, running, "running")
	insertFacetObservation(t, st, unsupported, "unsupported")
	// Excluded rows: an invisible model child call and an out-of-window row.
	insertFacetObservation(t, st, invisible, "parsed")
	insertFacetParseJob(t, st, invisible, "parsed")
	insertFacetObservation(t, st, old, "parsed")
	insertFacetParseJob(t, st, old, "parsed")

	counts, err := st.TraceFilterFacetCounts(since)
	if err != nil {
		t.Fatalf("TraceFilterFacetCounts() error = %v", err)
	}
	assertFacetValues(t, "observations", counts.Observations, []TraceFilterFacetValue{
		{Value: "unparsed", Label: "unparsed", Count: 2},
		{Value: "parsed", Label: "parsed", Count: 1},
		{Value: "failed", Label: "failed", Count: 1},
		{Value: "queued", Label: "queued", Count: 1},
		{Value: "running", Label: "running", Count: 1},
		{Value: "unsupported", Label: "unsupported", Count: 1},
	})
}

func TestTraceFilterFacetCountsEmptyStore(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	counts, err := st.TraceFilterFacetCounts(time.Time{})
	if err != nil {
		t.Fatalf("TraceFilterFacetCounts() error = %v", err)
	}
	if counts.Channels == nil || counts.Models == nil || counts.Providers == nil || counts.Harnesses == nil || counts.Observations == nil {
		t.Fatalf("empty facet slices must be non-nil: %+v", counts)
	}
	if len(counts.Channels)+len(counts.Models)+len(counts.Providers)+len(counts.Harnesses)+len(counts.Observations) != 0 {
		t.Fatalf("empty store facets = %+v, want no options", counts)
	}
}

func assertFacetValues(t *testing.T, name string, got, want []TraceFilterFacetValue) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %+v, want %+v", name, got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("%s[%d] = %+v, want %+v (full: %+v)", name, index, got[index], want[index], got)
		}
	}
}
