package sessionsteps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func openSessionStepsTestStore(t *testing.T, dir string) *store.Store {
	t.Helper()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("NewWithDatabase() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func insertSessionStepsEntries(t *testing.T, st *store.Store, sessionID string, entries []store.LogEntry) {
	t.Helper()
	for _, entry := range entries {
		if err := st.UpsertLogWithGrouping(entry.LogPath, entry.Header, store.GroupingInfo{
			SessionID: sessionID, SessionSource: "test",
		}); err != nil {
			t.Fatalf("UpsertLogWithGrouping(%s) error = %v", entry.ID, err)
		}
	}
}

// TestBuildFromStoreMatchesBuildAcrossWindows is the parity oracle for the
// store-backed step read: every window shape, cursor and page direction must
// produce exactly the view the in-memory build over the whole session produces,
// while the store only reads the window rows plus a predecessor and SQL totals.
func TestBuildFromStoreMatchesBuildAcrossWindows(t *testing.T) {
	dir := t.TempDir()
	st := openSessionStepsTestStore(t, dir)
	sessionID := "sess-window-parity"
	base := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)

	const total = 25
	specs := make([]cassetteSpec, 0, total)
	for index := 0; index < total; index++ {
		spec := cassetteSpec{
			id:       fmt.Sprintf("t%02d", index+1),
			time:     base.Add(time.Duration(index) * time.Minute),
			duration: time.Second,
			ttft:     100 * time.Millisecond,
			stream:   index%2 == 0,
			prompt:   100 + index, completion: 10 + index%5, cached: index % 7,
		}
		switch index % 4 {
		case 0:
			spec.reqBody = chatRequest(userHello)
			spec.resBody = toolCallResponse(100, 10, 0)
		case 1:
			spec.reqBody = chatRequest(systemMsg + "," + userHello + "," + assistantToolCall + "," + toolResult)
			spec.resBody = finalResponse("done", 120, 20, 0)
		case 2:
			spec.reqBody = chatRequest(systemMsg + "," + userHello + "," + assistantToolCall + "," + toolResult + `,{"role":"assistant","content":"done"},{"role":"user","content":"next"}`)
			spec.resBody = finalResponse("second", 130, 5, 0)
		case 3:
			spec.reqBody = chatRequest(`{"role":"user","content":"other"}`)
			spec.resBody = finalJSON("ok")
		}
		specs = append(specs, spec)
	}
	entries := make([]store.LogEntry, 0, total)
	for _, spec := range specs {
		entries = append(entries, writeCassette(t, dir, spec))
	}
	insertSessionStepsEntries(t, st, sessionID, entries)

	all, err := st.ListTracesBySession(sessionID)
	if err != nil {
		t.Fatalf("ListTracesBySession() error = %v", err)
	}
	if len(all) != total {
		t.Fatalf("session entries = %d, want %d", len(all), total)
	}
	traceByRequest := map[string]string{}
	for _, entry := range all {
		traceByRequest[entry.Header.Meta.RequestID] = entry.ID
	}
	id := func(requestID string) string {
		t.Helper()
		traceID, ok := traceByRequest[requestID]
		if !ok {
			t.Fatalf("missing trace for %s in %v", requestID, traceByRequest)
		}
		return traceID
	}
	// The second trace is a tool continuation of the first: a window starting
	// at it must see the predecessor's request signatures to report its added
	// tool result.
	if len(entries) < 2 {
		t.Fatal("fixture is too small")
	}

	cases := []struct {
		name string
		opts Options
	}{
		{name: "whole session", opts: Options{Limit: 100}},
		{name: "default tail", opts: Options{Limit: 6}},
		{name: "limit one", opts: Options{Limit: 1}},
		{name: "focus middle", opts: Options{Limit: 6, FocusTraceID: id("t12")}},
		{name: "focus first", opts: Options{Limit: 6, FocusTraceID: id("t01")}},
		{name: "focus last", opts: Options{Limit: 6, FocusTraceID: id("t25")}},
		{name: "focus continuation of predecessor", opts: Options{Limit: 1, FocusTraceID: id("t10")}},
		{name: "focus missing falls back to tail", opts: Options{Limit: 4, FocusTraceID: "missing"}},
		{name: "before middle", opts: Options{Limit: 4, BeforeTraceID: id("t12")}},
		{name: "before first is empty", opts: Options{Limit: 4, BeforeTraceID: id("t01")}},
		{name: "before last", opts: Options{Limit: 4, BeforeTraceID: id("t25")}},
		{name: "before missing falls back to tail", opts: Options{Limit: 4, BeforeTraceID: "missing"}},
		{name: "after middle", opts: Options{Limit: 4, AfterTraceID: id("t12")}},
		{name: "after first", opts: Options{Limit: 4, AfterTraceID: id("t01")}},
		{name: "after last is empty", opts: Options{Limit: 4, AfterTraceID: id("t25")}},
		{name: "after missing starts at first", opts: Options{Limit: 4, AfterTraceID: "missing"}},
		{name: "before wins over after", opts: Options{Limit: 3, BeforeTraceID: id("t12"), AfterTraceID: id("t03")}},
		{name: "before wins over focus", opts: Options{Limit: 3, BeforeTraceID: id("t12"), FocusTraceID: id("t01")}},
		{name: "after wins over focus", opts: Options{Limit: 3, AfterTraceID: id("t12"), FocusTraceID: id("t01")}},
		{name: "numbers only whole", opts: Options{Limit: 100, SkipContent: true}},
		{name: "numbers only partial", opts: Options{Limit: 3, BeforeTraceID: id("t12"), SkipContent: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Now = fixedClock(base)
			want, err := Build(context.Background(), sessionID, all, opts)
			if err != nil {
				t.Fatalf("Build() error = %v", err)
			}
			got, err := BuildFromStore(context.Background(), st, sessionID, opts)
			if err != nil {
				t.Fatalf("BuildFromStore() error = %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("BuildFromStore() = %+v\nwant Build() = %+v", got, want)
			}
		})
	}

	// The predecessor really is carried into the first step of a partial
	// window: t10 continues t09's tool call, so its newly added tool result is
	// visible even though t09 is outside the returned window.
	partial, err := BuildFromStore(context.Background(), st, sessionID, Options{
		Limit: 1, FocusTraceID: id("t10"), Now: fixedClock(base),
	})
	if err != nil {
		t.Fatalf("BuildFromStore(continuation) error = %v", err)
	}
	if partial.Window.Returned != 1 || !partial.Window.HasBefore || partial.Window.FirstStep != 10 || partial.Window.LastStep != 10 {
		t.Fatalf("partial window = %+v, want step 10 only", partial.Window)
	}
	first := partial.Turns[0].Steps[0]
	if first.Content == nil || len(first.Content.ToolResults) != 1 || first.Content.ToolResults[0].CallID != "call_1" {
		t.Fatalf("first step content = %+v, want the tool result from predecessor t09", first.Content)
	}
	if got := first.Estimated; !containsString(got, EstimatedWindowPartial) {
		t.Fatalf("estimated = %v, want window_partial", got)
	}
}

func TestBuildFromStoreMarksWindowStartDuplicateFromPredecessor(t *testing.T) {
	dir := t.TempDir()
	st := openSessionStepsTestStore(t, dir)
	sessionID := "sess-duplicate-window"
	base := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	body := chatRequest(userHello)
	entries := []store.LogEntry{
		writeCassette(t, dir, cassetteSpec{id: "dup-1", time: base, duration: time.Second, prompt: 10, completion: 1, reqBody: body, resBody: finalJSON("a")}),
		writeCassette(t, dir, cassetteSpec{id: "dup-2", time: base.Add(time.Second), duration: time.Second, prompt: 10, completion: 1, reqBody: body, resBody: finalJSON("a")}),
	}
	insertSessionStepsEntries(t, st, sessionID, entries)
	all, err := st.ListTracesBySession(sessionID)
	if err != nil {
		t.Fatalf("ListTracesBySession() error = %v", err)
	}

	opts := Options{Limit: 1, Now: fixedClock(base)}
	want, err := Build(context.Background(), sessionID, all, opts)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	got, err := BuildFromStore(context.Background(), st, sessionID, opts)
	if err != nil {
		t.Fatalf("BuildFromStore() error = %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildFromStore() = %+v, want Build() = %+v", got, want)
	}
	if got.Window.Returned != 1 || got.Window.FirstStep != 2 || !got.Window.HasBefore {
		t.Fatalf("window = %+v, want step 2 with older history", got.Window)
	}
	first := got.Turns[0].Steps[0]
	if !containsString(first.Estimated, EstimatedDuplicate) {
		t.Fatalf("estimated = %v, want duplicate_request from predecessor", first.Estimated)
	}
}

func TestBuildFromStoreCacheAndAppendInvalidation(t *testing.T) {
	dir := t.TempDir()
	st := openSessionStepsTestStore(t, dir)
	sessionID := "sess-store-cache"
	base := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	entries := []store.LogEntry{
		writeCassette(t, dir, cassetteSpec{id: "cache-1", time: base, duration: time.Second, prompt: 10, completion: 1, reqBody: chatRequest(userHello), resBody: finalResponse("ok", 10, 1, 0)}),
		writeCassette(t, dir, cassetteSpec{id: "cache-2", time: base.Add(time.Minute), duration: time.Second, prompt: 11, completion: 2, reqBody: chatRequest(userHello), resBody: finalResponse("ok", 11, 2, 0)}),
	}
	insertSessionStepsEntries(t, st, sessionID, entries)
	all, err := st.ListTracesBySession(sessionID)
	if err != nil {
		t.Fatalf("ListTracesBySession() error = %v", err)
	}

	cache := &countingCache{entries: map[string][]byte{}}
	opts := Options{Limit: 2, Cache: cache, Now: fixedClock(base)}
	first, err := BuildFromStore(context.Background(), st, sessionID, opts)
	if err != nil {
		t.Fatalf("BuildFromStore(first) error = %v", err)
	}
	if cache.stores != 1 {
		t.Fatalf("cache stores = %d, want 1", cache.stores)
	}
	if first.Totals.Steps != 2 || len(first.Turns) == 0 {
		t.Fatalf("first view = %+v", first)
	}

	// Removing both cassettes proves the next build came from the cache: a
	// rebuild would lose every preview and mark content pending.
	for _, entry := range all {
		if err := os.Remove(entry.LogPath); err != nil {
			t.Fatalf("Remove(%s) error = %v", entry.LogPath, err)
		}
	}
	second, err := BuildFromStore(context.Background(), st, sessionID, opts)
	if err != nil {
		t.Fatalf("BuildFromStore(second) error = %v", err)
	}
	if second.Window.ContentPending != 0 || len(second.Warnings) != 0 {
		t.Fatalf("second view = %+v, want the cached complete view", second)
	}
	if second.Turns[0].Steps[0].Content == nil || second.Turns[0].Steps[0].Content.Answer != "ok" {
		t.Fatalf("second view lost cached content: %+v", second.Turns[0].Steps[0])
	}

	// Appending a step changes the whole-session count and last trace id, so
	// the next build must miss the cache and reflect the new session total.
	appended := writeCassette(t, dir, cassetteSpec{id: "cache-3", time: base.Add(2 * time.Minute), duration: time.Second, prompt: 12, completion: 3, reqBody: chatRequest(userHello), resBody: finalResponse("ok", 12, 3, 0)})
	insertSessionStepsEntries(t, st, sessionID, []store.LogEntry{appended})
	third, err := BuildFromStore(context.Background(), st, sessionID, opts)
	if err != nil {
		t.Fatalf("BuildFromStore(third) error = %v", err)
	}
	if third.Totals.Steps != 3 || third.Window.Returned != 2 || third.Window.FirstStep != 2 || third.Window.LastStep != 3 {
		t.Fatalf("third view totals/window = %+v / %+v, want appended step 3 in the tail window", third.Totals, third.Window)
	}
	if cache.stores != 2 {
		t.Fatalf("cache stores = %d, want 2 after the append invalidated the key", cache.stores)
	}
}

func TestBuildFromStoreEmptySession(t *testing.T) {
	dir := t.TempDir()
	st := openSessionStepsTestStore(t, dir)
	view, err := BuildFromStore(context.Background(), st, "sess-empty-store", Options{Now: fixedClock(time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC))})
	if err != nil {
		t.Fatalf("BuildFromStore() error = %v", err)
	}
	if len(view.Turns) != 0 || len(view.Warnings) == 0 || view.Warnings[0].Code != WarningNoSession {
		t.Fatalf("empty view = %+v, want the no-session warning", view)
	}
	if view.Totals.Turns == nil || *view.Totals.Turns != 0 {
		t.Fatalf("totals.turns = %v, want 0", view.Totals.Turns)
	}
}
