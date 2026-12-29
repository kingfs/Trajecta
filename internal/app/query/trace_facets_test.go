package query

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func openTraceFacetTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, dir
}

func seedTraceFacetLog(t *testing.T, st *store.Store, dir, name string, meta recordfile.MetaData) string {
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
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, recordfile.RecordHeader{Version: "LLM_PROXY_V3", Meta: meta}, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", name, err)
	}
	return traceID
}

func saveTraceFacetParsedObservation(t *testing.T, st *store.Store, traceID string) {
	t.Helper()
	if err := st.SaveObservation(observe.TraceObservation{
		TraceID:       traceID,
		Parser:        "test",
		ParserVersion: "1",
		Status:        observe.ParseStatusParsed,
	}); err != nil {
		t.Fatalf("SaveObservation(%s) error = %v", traceID, err)
	}
}

func assertTraceFilterOptions(t *testing.T, name string, got []TraceFilterOption, want ...TraceFilterOption) {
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

func TestLoadTraceFilterOptionsWindowsLabelsAndVisibility(t *testing.T) {
	st, dir := openTraceFacetTestStore(t)
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:          "ch-known",
		Name:        "Known Channel",
		BaseURL:     "https://known.invalid/v1",
		HeadersJSON: "{}",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}

	now := time.Now().UTC()
	seedTraceFacetLog(t, st, dir, "a", recordfile.MetaData{
		Time:              now.Add(-1 * time.Hour),
		Model:             "GPT-4o",
		Provider:          "openai",
		ChannelID:         "ch-known",
		ClientHarness:     "claude-code",
		ClientHarnessName: "Claude Code",
	})
	b := seedTraceFacetLog(t, st, dir, "b", recordfile.MetaData{
		Time:          now.Add(-1 * time.Hour),
		Model:         "gpt-4o",
		Provider:      "openai",
		ChannelID:     "ch-missing",
		ClientHarness: "plain-harness",
	})
	seedTraceFacetLog(t, st, dir, "sentinel", recordfile.MetaData{
		Time:         now.Add(-30 * time.Minute),
		Model:        "list_models",
		Provider:     "openai",
		URL:          "https://api.openai.com/v1/models",
		ExchangeKind: "entry",
	})
	c := seedTraceFacetLog(t, st, dir, "c", recordfile.MetaData{
		Time:              now.Add(-8 * 24 * time.Hour),
		Model:             "old-model",
		Provider:          "old-provider",
		ChannelID:         "ch-known",
		ClientHarness:     "old-harness",
		ClientHarnessName: "Old Harness",
	})
	d := seedTraceFacetLog(t, st, dir, "d", recordfile.MetaData{
		Time:              now.Add(-31 * 24 * time.Hour),
		Model:             "older-model",
		Provider:          "older-provider",
		ChannelID:         "ch-known",
		ClientHarness:     "older-harness",
		ClientHarnessName: "Older Harness",
	})
	// A local Responses model child call is not client-visible even when its
	// own observation exists.
	e := seedTraceFacetLog(t, st, dir, "e", recordfile.MetaData{
		Time:              now.Add(-1 * time.Hour),
		Model:             "child-model",
		Provider:          "child-provider",
		ChannelID:         "ch-hidden",
		ClientHarness:     "hidden-harness",
		ClientHarnessName: "Hidden",
		ExchangeKind:      "model",
	})
	saveTraceFacetParsedObservation(t, st, b)
	saveTraceFacetParsedObservation(t, st, c)
	saveTraceFacetParsedObservation(t, st, d)
	saveTraceFacetParsedObservation(t, st, e)

	seven, err := LoadTraceFilterOptions(context.Background(), st, "7d", time.UTC)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(7d) error = %v", err)
	}
	if seven.Window != "7d" {
		t.Fatalf("window(7d) = %q, want 7d", seven.Window)
	}
	assertTraceFilterOptions(t, "7d channels", seven.Channels,
		TraceFilterOption{Value: "ch-known", Label: "Known Channel", Count: 1},
		TraceFilterOption{Value: "ch-missing", Label: "ch-missing", Count: 1},
	)
	assertTraceFilterOptions(t, "7d models", seven.Models,
		TraceFilterOption{Value: "gpt-4o", Label: "gpt-4o", Count: 2},
	)
	assertTraceFilterOptions(t, "7d providers", seven.Providers,
		TraceFilterOption{Value: "openai", Label: "openai", Count: 3},
	)
	assertTraceFilterOptions(t, "7d harnesses", seven.Harnesses,
		TraceFilterOption{Value: "claude-code", Label: "Claude Code", Count: 1},
		TraceFilterOption{Value: "plain-harness", Label: "plain-harness", Count: 1},
	)
	assertTraceFilterOptions(t, "7d observations", seven.Observations,
		TraceFilterOption{Value: "unparsed", Label: "unparsed", Count: 2},
		TraceFilterOption{Value: "parsed", Label: "parsed", Count: 1},
	)

	thirty, err := LoadTraceFilterOptions(context.Background(), st, "30d", time.UTC)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(30d) error = %v", err)
	}
	if thirty.Window != "30d" {
		t.Fatalf("window(30d) = %q, want 30d", thirty.Window)
	}
	assertTraceFilterOptions(t, "30d channels", thirty.Channels,
		TraceFilterOption{Value: "ch-known", Label: "Known Channel", Count: 2},
		TraceFilterOption{Value: "ch-missing", Label: "ch-missing", Count: 1},
	)
	assertTraceFilterOptions(t, "30d models", thirty.Models,
		TraceFilterOption{Value: "gpt-4o", Label: "gpt-4o", Count: 2},
		TraceFilterOption{Value: "old-model", Label: "old-model", Count: 1},
	)
	assertTraceFilterOptions(t, "30d providers", thirty.Providers,
		TraceFilterOption{Value: "openai", Label: "openai", Count: 3},
		TraceFilterOption{Value: "old-provider", Label: "old-provider", Count: 1},
	)
	assertTraceFilterOptions(t, "30d harnesses", thirty.Harnesses,
		TraceFilterOption{Value: "claude-code", Label: "Claude Code", Count: 1},
		TraceFilterOption{Value: "old-harness", Label: "Old Harness", Count: 1},
		TraceFilterOption{Value: "plain-harness", Label: "plain-harness", Count: 1},
	)
	assertTraceFilterOptions(t, "30d observations", thirty.Observations,
		TraceFilterOption{Value: "unparsed", Label: "unparsed", Count: 2},
		TraceFilterOption{Value: "parsed", Label: "parsed", Count: 2},
	)

	all, err := LoadTraceFilterOptions(context.Background(), st, "all", time.UTC)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(all) error = %v", err)
	}
	if all.Window != "all" {
		t.Fatalf("window(all) = %q, want all", all.Window)
	}
	assertTraceFilterOptions(t, "all channels", all.Channels,
		TraceFilterOption{Value: "ch-known", Label: "Known Channel", Count: 3},
		TraceFilterOption{Value: "ch-missing", Label: "ch-missing", Count: 1},
	)
	assertTraceFilterOptions(t, "all models", all.Models,
		TraceFilterOption{Value: "gpt-4o", Label: "gpt-4o", Count: 2},
		TraceFilterOption{Value: "old-model", Label: "old-model", Count: 1},
		TraceFilterOption{Value: "older-model", Label: "older-model", Count: 1},
	)
	assertTraceFilterOptions(t, "all providers", all.Providers,
		TraceFilterOption{Value: "openai", Label: "openai", Count: 3},
		TraceFilterOption{Value: "old-provider", Label: "old-provider", Count: 1},
		TraceFilterOption{Value: "older-provider", Label: "older-provider", Count: 1},
	)
	assertTraceFilterOptions(t, "all harnesses", all.Harnesses,
		TraceFilterOption{Value: "claude-code", Label: "Claude Code", Count: 1},
		TraceFilterOption{Value: "old-harness", Label: "Old Harness", Count: 1},
		TraceFilterOption{Value: "older-harness", Label: "Older Harness", Count: 1},
		TraceFilterOption{Value: "plain-harness", Label: "plain-harness", Count: 1},
	)
	// Fixed vocabulary order, not count order: unparsed (2) stays ahead of
	// parsed (3).
	assertTraceFilterOptions(t, "all observations", all.Observations,
		TraceFilterOption{Value: "unparsed", Label: "unparsed", Count: 2},
		TraceFilterOption{Value: "parsed", Label: "parsed", Count: 3},
	)

	// An omitted window means all time, exactly like GET /api/traces.
	omitted, err := LoadTraceFilterOptions(context.Background(), st, "", time.UTC)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(omitted) error = %v", err)
	}
	if omitted.Window != "all" {
		t.Fatalf("window(omitted) = %q, want all", omitted.Window)
	}
	if !reflect.DeepEqual(omitted, all) {
		t.Fatalf("omitted window options = %+v, want the all-time options", omitted)
	}
}

func TestLoadTraceFilterOptionsTodayUsesDisplayDayStart(t *testing.T) {
	st, dir := openTraceFacetTestStore(t)
	now := time.Now().UTC()
	// Put the display zone around local noon so the local day boundary is hours
	// away and cannot be crossed between seeding and reading.
	offsetHours := 12 - now.Hour()
	loc := time.FixedZone("facet-test", offsetHours*3600)
	windowLabel, since := trafficListWindowFor("today", loc)
	if windowLabel != "today" || since.IsZero() {
		t.Fatalf("trafficListWindowFor(today) = (%q, %v)", windowLabel, since)
	}
	localSince := since.In(loc)
	if localSince.Hour() != 0 || localSince.Minute() != 0 || localSince.Second() != 0 || localSince.Nanosecond() != 0 {
		t.Fatalf("today window starts at %v, want local midnight in %v", since, loc)
	}

	seedTraceFacetLog(t, st, dir, "inside-today", recordfile.MetaData{
		Time:      since.Add(time.Hour),
		Model:     "inside-model",
		Provider:  "inside-provider",
		ChannelID: "ch-inside",
	})
	seedTraceFacetLog(t, st, dir, "before-today", recordfile.MetaData{
		Time:      since.Add(-time.Second),
		Model:     "before-model",
		Provider:  "before-provider",
		ChannelID: "ch-before",
	})

	options, err := LoadTraceFilterOptions(context.Background(), st, "today", loc)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(today) error = %v", err)
	}
	if options.Window != "today" {
		t.Fatalf("window(today) = %q, want today", options.Window)
	}
	assertTraceFilterOptions(t, "today channels", options.Channels,
		TraceFilterOption{Value: "ch-inside", Label: "ch-inside", Count: 1},
	)
	assertTraceFilterOptions(t, "today models", options.Models,
		TraceFilterOption{Value: "inside-model", Label: "inside-model", Count: 1},
	)
	assertTraceFilterOptions(t, "today observations", options.Observations,
		TraceFilterOption{Value: "unparsed", Label: "unparsed", Count: 1},
	)
}

func TestLoadTraceFilterOptionsTrailing24hWindow(t *testing.T) {
	st, dir := openTraceFacetTestStore(t)
	now := time.Now().UTC()
	seedTraceFacetLog(t, st, dir, "recent", recordfile.MetaData{
		Time:      now.Add(-1 * time.Hour),
		Model:     "recent-model",
		Provider:  "recent-provider",
		ChannelID: "ch-recent",
	})
	seedTraceFacetLog(t, st, dir, "old", recordfile.MetaData{
		Time:      now.Add(-25 * time.Hour),
		Model:     "old-model",
		Provider:  "old-provider",
		ChannelID: "ch-old",
	})

	options, err := LoadTraceFilterOptions(context.Background(), st, "24h", time.UTC)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(24h) error = %v", err)
	}
	// The traffic list labels the trailing 24-hour span "today"; the option
	// window matches the rows that list returns.
	if options.Window != "today" {
		t.Fatalf("window(24h) = %q, want today", options.Window)
	}
	assertTraceFilterOptions(t, "24h channels", options.Channels,
		TraceFilterOption{Value: "ch-recent", Label: "ch-recent", Count: 1},
	)
}

func TestLoadTraceFilterOptionsEmptyStoreReturnsArrays(t *testing.T) {
	st, _ := openTraceFacetTestStore(t)
	if _, err := LoadTraceFilterOptions(context.Background(), nil, "7d", time.UTC); !errors.Is(err, ErrStoreNotConfigured) {
		t.Fatalf("nil store error = %v, want ErrStoreNotConfigured", err)
	}
	options, err := LoadTraceFilterOptions(context.Background(), st, "7d", time.UTC)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(7d) error = %v", err)
	}
	if options.Window != "7d" {
		t.Fatalf("window = %q, want 7d", options.Window)
	}
	for name, items := range map[string][]TraceFilterOption{
		"channels":     options.Channels,
		"models":       options.Models,
		"providers":    options.Providers,
		"harnesses":    options.Harnesses,
		"observations": options.Observations,
	} {
		if items == nil {
			t.Fatalf("%s slice is nil, want non-null empty array", name)
		}
		if len(items) != 0 {
			t.Fatalf("%s = %+v, want empty", name, items)
		}
	}
	payload, err := json.Marshal(options)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	text := string(payload)
	if strings.Contains(text, "null") {
		t.Fatalf("payload contains null: %s", text)
	}
	for _, key := range []string{"channels", "models", "providers", "harnesses", "observations"} {
		if !strings.Contains(text, `"`+key+`":[]`) {
			t.Fatalf("payload %s does not carry a non-null %s array", text, key)
		}
	}

	omitted, err := LoadTraceFilterOptions(context.Background(), st, "", time.UTC)
	if err != nil {
		t.Fatalf("LoadTraceFilterOptions(omitted) error = %v", err)
	}
	if omitted.Window != "all" {
		t.Fatalf("omitted window = %q, want all", omitted.Window)
	}
}

func TestTraceFilterObservationOptionsFixedOrderAndPositiveOnly(t *testing.T) {
	got := traceFilterObservationOptions([]store.TraceFilterFacetValue{
		{Value: "unsupported", Count: 3},
		{Value: "failed", Label: "failed", Count: 5},
		{Value: "queued", Label: "queued", Count: 0},
		{Value: "unparsed", Count: 1},
		{Value: "parsed", Label: "parsed", Count: 2},
		{Value: "running", Label: "running", Count: 4},
		{Value: "unknown", Label: "unknown", Count: 9},
	})
	assertTraceFilterOptions(t, "observations", got,
		TraceFilterOption{Value: "unparsed", Label: "unparsed", Count: 1},
		TraceFilterOption{Value: "parsed", Label: "parsed", Count: 2},
		TraceFilterOption{Value: "failed", Label: "failed", Count: 5},
		TraceFilterOption{Value: "running", Label: "running", Count: 4},
		TraceFilterOption{Value: "unsupported", Label: "unsupported", Count: 3},
	)
}
