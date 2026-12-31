package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type sessionStepSeed struct {
	name         string
	at           time.Time
	durationMs   int64
	ttftMs       int64
	stream       bool
	prompt       int
	completion   int
	cached       int
	sessionID    string
	exchangeKind string
	traceID      string
}

func writeSessionStepSeed(t *testing.T, st *Store, dir string, seed sessionStepSeed) {
	t.Helper()
	if seed.sessionID == "" {
		seed.sessionID = "sess-window"
	}
	path := filepath.Join(dir, seed.name+".http")
	if err := os.WriteFile(path, []byte("POST /v1/responses HTTP/1.1\r\nHost: example.com\r\n\r\n{}\nHTTP/1.1 200 OK\r\n\r\n{}"), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", seed.name, err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:    seed.name,
			Time:         seed.at.UTC(),
			Model:        "gpt-test",
			Provider:     "openai_compatible",
			Operation:    "responses",
			Endpoint:     "/v1/responses",
			URL:          "/v1/responses",
			Method:       "POST",
			StatusCode:   200,
			DurationMs:   seed.durationMs,
			TTFTMs:       seed.ttftMs,
			ExchangeKind: seed.exchangeKind,
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: 54,
			ReqBodyLen:   2,
			ResHeaderLen: 28,
			ResBodyLen:   2,
			IsStream:     seed.stream,
		},
		Usage: recordfile.UsageInfo{
			PromptTokens:     seed.prompt,
			CompletionTokens: seed.completion,
			TotalTokens:      seed.prompt + seed.completion,
		},
	}
	if seed.cached != 0 {
		header.Usage.PromptTokenDetails = &recordfile.PromptTokenDetails{CachedTokens: seed.cached}
	}
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, GroupingInfo{SessionID: seed.sessionID, SessionSource: "test"})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", seed.name, err)
	}
	if seed.traceID != "" && seed.traceID != traceID {
		if _, err := st.db.Exec(`UPDATE logs SET trace_id = ? WHERE path = ?`, seed.traceID, path); err != nil {
			t.Fatalf("set trace id for %s error = %v", seed.name, err)
		}
	}
}

// sessionStepsOracleOrder mirrors sessionsteps.orderEntries: oldest first, then
// trace id, over the client-visible rows the step model would have received.
func sessionStepsOracleOrder(t *testing.T, st *Store, sessionID string) []LogEntry {
	t.Helper()
	entries, err := st.ListTracesBySession(sessionID)
	if err != nil {
		t.Fatalf("ListTracesBySession() error = %v", err)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		left, right := entries[i].Header.Meta.Time, entries[j].Header.Meta.Time
		if left.Equal(right) {
			return entries[i].ID < entries[j].ID
		}
		return left.Before(right)
	})
	return entries
}

func sessionStepsOracleTotals(entries []LogEntry) SessionStepsTotals {
	totals := SessionStepsTotals{Steps: len(entries)}
	for _, entry := range entries {
		usage := entry.Header.Usage
		cached := 0
		if usage.PromptTokenDetails != nil {
			cached = usage.PromptTokenDetails.CachedTokens
		}
		read := cached
		if read < 0 {
			read = 0
		}
		prompt := usage.PromptTokens
		if prompt < 0 {
			prompt = 0
		}
		input := prompt - read
		if input < 0 {
			input = 0
		}
		output := usage.CompletionTokens
		if output < 0 {
			output = 0
		}
		totals.Input += input
		totals.CacheRead += read
		totals.Context += input + read
		totals.Output += output
		totals.ModelMs += entry.Header.Meta.DurationMs
		if entry.Header.Layout.IsStream && entry.Header.Meta.TTFTMs > 0 && entry.Header.Meta.TTFTMs <= entry.Header.Meta.DurationMs {
			totals.TTFTMs += entry.Header.Meta.TTFTMs
		}
	}
	if len(entries) > 0 {
		first := entries[0]
		last := entries[len(entries)-1]
		end := last.Header.Meta.Time.Add(time.Duration(last.Header.Meta.DurationMs) * time.Millisecond)
		totals.WallMs = end.Sub(first.Header.Meta.Time).Milliseconds()
		if totals.WallMs < 0 {
			totals.WallMs = 0
		}
		totals.LastTraceID = last.ID
	}
	return totals
}

// sessionStepsOracleWindow mirrors sessionsteps.selectWindow over the ordered
// session, for the test's expected window bounds.
func sessionStepsOracleWindow(all []LogEntry, opts SessionStepsWindowOptions) (start, end int) {
	total := len(all)
	limit := opts.Limit
	clamp := func(start, end int) (int, int) {
		if start < 0 {
			start = 0
		}
		if start > total {
			start = total
		}
		if end < start {
			end = start
		}
		if end > total {
			end = total
		}
		return start, end
	}
	indexOf := func(traceID string) int {
		for index := range all {
			if all[index].ID == traceID {
				return index
			}
		}
		return -1
	}
	if before := opts.BeforeTraceID; before != "" {
		endAt := total
		if at := indexOf(before); at >= 0 {
			endAt = at
		}
		return clamp(endAt-limit, endAt)
	}
	if after := opts.AfterTraceID; after != "" {
		startAt := 0
		if at := indexOf(after); at >= 0 {
			startAt = at + 1
		}
		return clamp(startAt, startAt+limit)
	}
	endAt := total
	if focus := opts.FocusTraceID; focus != "" {
		if at := indexOf(focus); at >= 0 {
			endAt = at + 1
		}
	}
	return clamp(endAt-limit, endAt)
}

func sessionStepEntryIDs(entries []LogEntry) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.ID)
	}
	return out
}

func TestLoadSessionStepsWindowMatchesInMemorySelection(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	seeds := []sessionStepSeed{
		{name: "step-00", at: base, durationMs: 1000, ttftMs: 100, stream: true, prompt: 10, completion: 2, cached: 5},
		// Deliberately mix whole-second and fractional timestamps: SQLite stores
		// the canonical timeLayout text, and ordering must stay chronological
		// (not raw text order where "Z" sorts after ".").
		{name: "step-01", at: base.Add(time.Minute + 500*time.Millisecond), durationMs: 2000, ttftMs: 300, stream: false, prompt: 20, completion: 3, cached: 0},
		{name: "step-02", at: base.Add(2 * time.Minute), durationMs: 1500, ttftMs: 400, stream: true, prompt: 30, completion: 4, cached: 10, traceID: "trace-a"},
		{name: "step-03", at: base.Add(2 * time.Minute), durationMs: 500, ttftMs: 0, stream: false, prompt: 40, completion: 5, cached: 0, traceID: "trace-b"},
		{name: "step-04", at: base.Add(4*time.Minute + 250*time.Millisecond), durationMs: 600, ttftMs: 700, stream: true, prompt: 50, completion: -5, cached: 20},
		{name: "step-05", at: base.Add(5 * time.Minute), durationMs: 700, ttftMs: 50, stream: true, prompt: -3, completion: 7, cached: 10},
		{name: "step-06", at: base.Add(6*time.Minute + 123456789*time.Nanosecond), durationMs: 800, ttftMs: 100, stream: true, prompt: 15, completion: 8, cached: 0},
		{name: "step-07", at: base.Add(7 * time.Minute), durationMs: 900, ttftMs: 100, stream: true, prompt: 25, completion: 9, cached: 0},
		{name: "step-08", at: base.Add(8 * time.Minute), durationMs: 1000, ttftMs: 100, stream: true, prompt: 35, completion: 10, cached: 0},
		{name: "step-09", at: base.Add(9 * time.Minute), durationMs: 1100, ttftMs: 100, stream: true, prompt: 45, completion: 11, cached: 0},
		{name: "step-10", at: base.Add(10 * time.Minute), durationMs: 1200, ttftMs: 100, stream: true, prompt: 55, completion: 12, cached: 0},
		{name: "step-11", at: base.Add(11 * time.Minute), durationMs: 1300, ttftMs: 100, stream: true, prompt: 65, completion: 13, cached: 0},
		// A local-Responses model child is not client visible and must never be a
		// step or count toward totals.
		{name: "step-model-child", at: base.Add(3 * time.Minute), durationMs: 99999, ttftMs: 1, stream: true, prompt: 999, completion: 999, exchangeKind: "model"},
		// Another session's traffic must not leak into this session's window.
		{name: "other-session", at: base.Add(4 * time.Minute), durationMs: 500, ttftMs: 50, stream: false, prompt: 100, completion: 100, sessionID: "sess-other"},
	}
	for _, seed := range seeds {
		writeSessionStepSeed(t, st, dir, seed)
	}

	all := sessionStepsOracleOrder(t, st, "sess-window")
	if len(all) != 12 {
		t.Fatalf("ordered session steps = %d, want 12 (model child and other session excluded)", len(all))
	}
	// The two equal-timestamp rows must sort by trace id, not by insertion order.
	for index, entry := range all {
		if entry.Header.Meta.RequestID == "step-02" && entry.ID != "trace-a" {
			t.Fatalf("step-02 trace id = %q, want trace-a", entry.ID)
		}
		if entry.Header.Meta.RequestID == "step-03" && entry.ID != "trace-b" {
			t.Fatalf("step-03 trace id = %q, want trace-b", entry.ID)
		}
		if entry.Header.Meta.RequestID == "step-02" && index+1 < len(all) && all[index+1].Header.Meta.RequestID != "step-03" {
			t.Fatalf("equal-timestamp order = %v", sessionStepEntryIDs(all))
		}
	}
	wantTotals := sessionStepsOracleTotals(all)
	if wantTotals.Steps != 12 || wantTotals.Input != 355 || wantTotals.CacheRead != 45 ||
		wantTotals.Context != 400 || wantTotals.Output != 84 || wantTotals.TTFTMs != 1150 ||
		wantTotals.ModelMs != 12600 || wantTotals.WallMs != 661300 {
		t.Fatalf("oracle totals = %+v", wantTotals)
	}

	byName := map[string]string{}
	for _, entry := range all {
		byName[entry.Header.Meta.RequestID] = entry.ID
	}
	cases := []struct {
		name string
		opts SessionStepsWindowOptions
	}{
		{name: "default tail", opts: SessionStepsWindowOptions{Limit: 5, IncludePredecessor: true}},
		{name: "default whole", opts: SessionStepsWindowOptions{Limit: 50, IncludePredecessor: true}},
		{name: "limit one", opts: SessionStepsWindowOptions{Limit: 1, IncludePredecessor: true}},
		{name: "no predecessor", opts: SessionStepsWindowOptions{Limit: 5, IncludePredecessor: false}},
		{name: "focus middle", opts: SessionStepsWindowOptions{Limit: 4, FocusTraceID: byName["step-06"], IncludePredecessor: true}},
		{name: "focus first", opts: SessionStepsWindowOptions{Limit: 4, FocusTraceID: byName["step-00"], IncludePredecessor: true}},
		{name: "focus last", opts: SessionStepsWindowOptions{Limit: 4, FocusTraceID: byName["step-11"], IncludePredecessor: true}},
		{name: "focus whole", opts: SessionStepsWindowOptions{Limit: 50, FocusTraceID: byName["step-03"], IncludePredecessor: true}},
		{name: "focus missing falls back to tail", opts: SessionStepsWindowOptions{Limit: 3, FocusTraceID: "missing", IncludePredecessor: true}},
		{name: "before middle", opts: SessionStepsWindowOptions{Limit: 3, BeforeTraceID: byName["step-06"], IncludePredecessor: true}},
		{name: "before first gives empty", opts: SessionStepsWindowOptions{Limit: 3, BeforeTraceID: byName["step-00"], IncludePredecessor: true}},
		{name: "before last", opts: SessionStepsWindowOptions{Limit: 3, BeforeTraceID: byName["step-11"], IncludePredecessor: true}},
		{name: "before larger than history", opts: SessionStepsWindowOptions{Limit: 50, BeforeTraceID: byName["step-03"], IncludePredecessor: true}},
		{name: "before missing falls back to tail", opts: SessionStepsWindowOptions{Limit: 3, BeforeTraceID: "missing", IncludePredecessor: true}},
		{name: "after middle", opts: SessionStepsWindowOptions{Limit: 3, AfterTraceID: byName["step-03"], IncludePredecessor: true}},
		{name: "after first", opts: SessionStepsWindowOptions{Limit: 3, AfterTraceID: byName["step-00"], IncludePredecessor: true}},
		{name: "after last gives empty", opts: SessionStepsWindowOptions{Limit: 3, AfterTraceID: byName["step-11"], IncludePredecessor: true}},
		{name: "after larger than remainder", opts: SessionStepsWindowOptions{Limit: 50, AfterTraceID: byName["step-08"], IncludePredecessor: true}},
		{name: "after missing starts at first", opts: SessionStepsWindowOptions{Limit: 3, AfterTraceID: "missing", IncludePredecessor: true}},
		{name: "before wins over after", opts: SessionStepsWindowOptions{Limit: 2, BeforeTraceID: byName["step-08"], AfterTraceID: byName["step-02"], IncludePredecessor: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			window, err := st.LoadSessionStepsWindow("sess-window", tc.opts)
			if err != nil {
				t.Fatalf("LoadSessionStepsWindow() error = %v", err)
			}
			start, end := sessionStepsOracleWindow(all, tc.opts)
			if window.Total != len(all) || window.Start != start || window.End != end {
				t.Fatalf("window bounds = total:%d start:%d end:%d, want total:%d start:%d end:%d", window.Total, window.Start, window.End, len(all), start, end)
			}
			gotIDs := sessionStepEntryIDs(window.Entries)
			wantIDs := sessionStepEntryIDs(all[start:end])
			if fmt.Sprint(gotIDs) != fmt.Sprint(wantIDs) {
				t.Fatalf("window entries = %v, want %v", gotIDs, wantIDs)
			}
			wantPredecessor := ""
			if tc.opts.IncludePredecessor && start > 0 && end > start {
				wantPredecessor = all[start-1].ID
			}
			gotPredecessor := ""
			if window.Predecessor != nil {
				gotPredecessor = window.Predecessor.ID
			}
			if gotPredecessor != wantPredecessor {
				t.Fatalf("predecessor = %q, want %q", gotPredecessor, wantPredecessor)
			}
			if window.Totals != wantTotals {
				t.Fatalf("totals = %+v, want %+v", window.Totals, wantTotals)
			}
		})
	}

	// Empty and unknown sessions stay empty without errors.
	for _, sessionID := range []string{"sess-empty", "   "} {
		window, err := st.LoadSessionStepsWindow(sessionID, SessionStepsWindowOptions{Limit: 5})
		if err != nil {
			t.Fatalf("LoadSessionStepsWindow(%q) error = %v", sessionID, err)
		}
		if window.Total != 0 || len(window.Entries) != 0 || window.Predecessor != nil || window.Totals != (SessionStepsTotals{}) {
			t.Fatalf("empty window for %q = %+v", sessionID, window)
		}
	}
}

func TestLoadSessionStepsWindowQueryCountIndependentOfSessionLength(t *testing.T) {
	dir := t.TempDir()
	rec := &detailQueryRecorder{}
	st := openCountingTestStore(t, dir, rec)
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	seed := func(sessionID string, count int) string {
		t.Helper()
		var middle string
		for index := 0; index < count; index++ {
			spec := sessionStepSeed{
				name: fmt.Sprintf("%s-step-%03d", sessionID, index), at: base.Add(time.Duration(index) * time.Second),
				durationMs: 1000, ttftMs: 100, stream: true, prompt: 10, completion: 2, sessionID: sessionID,
			}
			writeSessionStepSeed(t, st, dir, spec)
			if index == count/2 {
				middle = sessionID + "-step-" + fmt.Sprintf("%03d", index)
			}
		}
		return middle
	}
	smallID := "sess-small"
	largeID := "sess-large"
	seed(smallID, 12)
	seed(largeID, 160)

	fetchIDs := func(sessionID string) []string {
		all := sessionStepsOracleOrder(t, st, sessionID)
		ids := sessionStepEntryIDs(all)
		return ids
	}
	smallIDs := fetchIDs(smallID)
	largeIDs := fetchIDs(largeID)

	run := func(sessionID string, opts SessionStepsWindowOptions) ([]string, SessionStepsWindow) {
		t.Helper()
		rec.reset()
		window, err := st.LoadSessionStepsWindow(sessionID, opts)
		if err != nil {
			t.Fatalf("LoadSessionStepsWindow(%s) error = %v", sessionID, err)
		}
		return rec.snapshot(), window
	}

	// Default tail window: statement count must not grow with session length,
	// and only limit+1 rows (window plus predecessor) are materialized.
	smallStatements, smallWindow := run(smallID, SessionStepsWindowOptions{Limit: 5, IncludePredecessor: true})
	largeStatements, largeWindow := run(largeID, SessionStepsWindowOptions{Limit: 5, IncludePredecessor: true})
	if len(smallStatements) != len(largeStatements) {
		t.Fatalf("statement count grew with session length: 12 rows = %d, 160 rows = %d\nsmall:\n%v\nlarge:\n%v",
			len(smallStatements), len(largeStatements), smallStatements, largeStatements)
	}
	if len(largeStatements) != 4 {
		t.Fatalf("default window issued %d statements, want 4 (totals, first, last, window):\n%v", len(largeStatements), largeStatements)
	}
	if len(smallWindow.Entries) != 5 || len(largeWindow.Entries) != 5 {
		t.Fatalf("window entry counts = %d/%d, want 5/5", len(smallWindow.Entries), len(largeWindow.Entries))
	}
	if smallWindow.Predecessor == nil || largeWindow.Predecessor == nil {
		t.Fatalf("predecessor missing: small=%v large=%v", smallWindow.Predecessor, largeWindow.Predecessor)
	}
	if largeWindow.Total != 160 || largeWindow.Start != 155 || largeWindow.End != 160 {
		t.Fatalf("large window bounds = %d/%d/%d, want 160/155/160", largeWindow.Total, largeWindow.Start, largeWindow.End)
	}
	// The window really is the tail of the large session, in ascending order.
	if fmt.Sprint(sessionStepEntryIDs(largeWindow.Entries)) != fmt.Sprint(largeIDs[len(largeIDs)-5:]) {
		t.Fatalf("large tail window = %v, want %v", sessionStepEntryIDs(largeWindow.Entries), largeIDs[len(largeIDs)-5:])
	}

	// Cursor reads: two extra statements resolve the cursor and its position,
	// still independent of the session length.
	smallCursorStatements, _ := run(smallID, SessionStepsWindowOptions{Limit: 5, BeforeTraceID: smallIDs[len(smallIDs)-3], IncludePredecessor: true})
	largeCursorStatements, _ := run(largeID, SessionStepsWindowOptions{Limit: 5, BeforeTraceID: largeIDs[len(largeIDs)-3], IncludePredecessor: true})
	if len(smallCursorStatements) != len(largeCursorStatements) || len(largeCursorStatements) != 6 {
		t.Fatalf("cursor window statements: small=%d large=%d, want 6 for both\nsmall:\n%v\nlarge:\n%v",
			len(smallCursorStatements), len(largeCursorStatements), smallCursorStatements, largeCursorStatements)
	}
}
