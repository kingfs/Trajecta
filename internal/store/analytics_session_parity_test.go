package store

import (
	"net/http"
	"reflect"
	"testing"
	"time"
)

// TestAnalyticsParity pins the session list parity contract for the filters the
// summary table can answer (model and free-text), independent of
// database.use_session_summary_read.
func TestAnalyticsParity(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 4, 16, 8, 0, 0, 0, time.UTC)
	writeSessionFilterLog(t, st, dir, "p-1.http", "sess-a", "gpt-alpha", base, http.StatusOK)
	writeSessionFilterLog(t, st, dir, "p-2.http", "sess-a", "claude-beta", base.Add(time.Minute), http.StatusOK)
	writeSessionFilterLog(t, st, dir, "p-3.http", "sess-b", "gpt-alpha", base.Add(2*time.Minute), http.StatusOK)
	writeSessionFilterLog(t, st, dir, "p-4.http", "sess-c", "gpt-alpha", base.Add(3*time.Minute), http.StatusInternalServerError)
	if err := st.RebuildSessionSummaries(); err != nil {
		t.Fatalf("RebuildSessionSummaries() error = %v", err)
	}

	for _, filter := range []ListFilter{
		{Model: "gpt-alpha"},
		{Query: "gpt-alpha"},
		{Query: "claude-beta"},
	} {
		st.useSessionSummaryRead = false
		fromLogs := sessionIDsOf(t, st, filter)
		st.useSessionSummaryRead = true
		fromSummaries := sessionIDsOf(t, st, filter)
		if !reflect.DeepEqual(fromLogs, fromSummaries) {
			t.Fatalf("filter %+v: logs=%v summaries=%v", filter, fromLogs, fromSummaries)
		}
	}
}
