package store

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TestBackgroundDerivedRefreshDrainsTheQueue is the contract the served process
// depends on: once StartDerivedRefresh is running, a write that defers a
// derived-table refresh is applied without any reader arriving.
func TestBackgroundDerivedRefreshDrainsTheQueue(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	st.markSessionSummariesOnly(t, "session-bg")
	if got := st.derivedQueueDepth(); got == 0 {
		t.Fatal("the deferred queue is empty, so the test cannot observe the flusher")
	}

	st.StartDerivedRefresh()
	deadline := time.Now().Add(10 * time.Second)
	for st.derivedQueueDepth() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the background flusher did not drain the queue; depth = %d", st.derivedQueueDepth())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestBackgroundDerivedRefreshDrainsOnTheWriteSignal is the freshness guarantee a
// reader now relies on instead of flushing the queue itself: a write wakes the
// flusher directly, so the window a page can observe is milliseconds rather than
// the interval the ticker would impose. The bound is deliberately well below
// DerivedRefreshInterval so a regression to ticker-only draining fails here.
func TestBackgroundDerivedRefreshDrainsOnTheWriteSignal(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	st.StartDerivedRefresh()

	st.markSessionSummariesOnly(t, "session-signal")
	deadline := time.Now().Add(DerivedRefreshInterval / 4)
	for {
		if st.derivedQueueDepth() == 0 {
			var summaries int
			if err := st.db.QueryRow(`SELECT COUNT(*) FROM session_summaries WHERE session_id = ?`, "session-signal").Scan(&summaries); err != nil {
				t.Fatalf("count session summaries: %v", err)
			}
			if summaries > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the write did not wake the flusher within %s; depth = %d",
				DerivedRefreshInterval/4, st.derivedQueueDepth())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestBackgroundDerivedRefreshRestartsAfterStop covers the restartable
// lifecycle: Stop ends one flusher generation, and a later Start creates a new
// one that drains both the work deferred while stopped and subsequent writes.
func TestBackgroundDerivedRefreshRestartsAfterStop(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	st.StartDerivedRefresh()
	st.StopDerivedRefresh()

	// With the flusher stopped, async mode stays latched: a read must not drain
	// the queue, so the deferred work waits for the restarted flusher.
	st.markSessionSummariesOnly(t, "session-restart")
	if depth := st.derivedQueueDepth(); depth == 0 {
		t.Fatal("the deferred queue is empty, so the test cannot observe the restarted flusher")
	}
	if _, err := st.GetSession("session-restart"); err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	if depth := st.derivedQueueDepth(); depth == 0 {
		t.Fatal("a read drained the deferred queue after StopDerivedRefresh")
	}

	waitForSessionSummary := func(sessionID string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			if st.derivedQueueDepth() == 0 {
				var summaries int
				err := st.db.QueryRow(`SELECT COUNT(*) FROM session_summaries WHERE session_id = ?`, sessionID).Scan(&summaries)
				if err == nil && summaries > 0 {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("the restarted flusher did not apply %s; depth = %d", sessionID, st.derivedQueueDepth())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	st.StartDerivedRefresh()
	waitForSessionSummary("session-restart")

	// A write after the restart is picked up directly, without a reader.
	st.markSessionSummariesOnly(t, "session-restart-second")
	waitForSessionSummary("session-restart-second")
}

// TestStartDerivedRefreshAfterCloseIsNoOp guards the restart path against a
// store whose database is already closed: Close stopped and drained, and a
// later Start must not launch a flusher against the closed handle.
func TestStartDerivedRefreshAfterCloseIsNoOp(t *testing.T) {
	t.Run("never started", func(t *testing.T) {
		dir := t.TempDir()
		st, err := newSQLiteTestStore(dir)
		if err != nil {
			t.Fatalf("newSQLiteTestStore() error = %v", err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		st.StartDerivedRefresh()
		if state := st.derivedLifecycleState(); state != derivedIdle {
			t.Fatalf("derived state = %d, want idle after Start on a closed store", state)
		}
		if st.shared.derivedAsync.Load() {
			t.Fatal("derivedAsync was set by Start on a closed store")
		}
	})

	t.Run("after stop", func(t *testing.T) {
		dir := t.TempDir()
		st, err := newSQLiteTestStore(dir)
		if err != nil {
			t.Fatalf("newSQLiteTestStore() error = %v", err)
		}
		st.StartDerivedRefresh()
		if err := st.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		st.StartDerivedRefresh()
		if state := st.derivedLifecycleState(); state != derivedStopped {
			t.Fatalf("derived state = %d, want stopped after Start on a closed store", state)
		}
	})
}

// TestDerivedRefreshConcurrentStartStopRestarts checks that Start/Stop cycling
// from several goroutines neither races, deadlocks, nor loses the final
// restart: after the cycle a Start must leave a flusher that drains the queue.
func TestDerivedRefreshConcurrentStartStopRestarts(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	var wg sync.WaitGroup
	for worker := 0; worker < 6; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				if (worker+i)%2 == 0 {
					st.StartDerivedRefresh()
				} else {
					st.StopDerivedRefresh()
				}
			}
		}(worker)
	}
	wg.Wait()

	st.StartDerivedRefresh()
	st.markSessionSummariesOnly(t, "session-concurrent-restart")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if st.derivedQueueDepth() == 0 {
			var summaries int
			err := st.db.QueryRow(`SELECT COUNT(*) FROM session_summaries WHERE session_id = ?`, "session-concurrent-restart").Scan(&summaries)
			if err == nil && summaries > 0 {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the flusher did not drain after concurrent Start/Stop; depth = %d", st.derivedQueueDepth())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestReaderDoesNotFlushWhenTheBackgroundFlusherOwnsTheQueue pins the point of
// StartDerivedRefresh: in a served process a read must not be the thing that pays
// for the deferred rebuild. The queue is left untouched by the read, and the
// background flusher - not the reader - is what empties it.
func TestReaderDoesNotFlushWhenTheBackgroundFlusherOwnsTheQueue(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	st.StartDerivedRefresh()

	st.markSessionSummariesOnly(t, "session-read-barrier")

	// A session read is the read path that used to apply the queue itself.
	if _, err := st.GetSession("session-read-barrier"); err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	if _, err := st.ListSessionPage(1, 10, ListFilter{}); err != nil {
		t.Fatalf("ListSessionPage() error = %v", err)
	}

	// The flusher may legitimately have drained the queue between the mark and the
	// reads. What must not happen is the queue being drained *by* the reads while
	// the flusher is stopped - so stop the flusher first, then read again, and
	// require the queue to survive.
	st.StopDerivedRefresh()
	st.markSessionSummariesOnly(t, "session-after-stop")
	if _, err := st.GetSession("session-after-stop"); err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	// Async mode is still latched after StopDerivedRefresh, so the read above did
	// not consume the queue either. The depth can only be non-zero if the reader
	// respected the barrier.
	if depth := st.derivedQueueDepth(); depth == 0 {
		t.Fatal("a read drained the deferred queue while the background flusher owned it")
	}
}

// TestReaderFlushesWhenNoBackgroundFlusherIsRunning keeps the synchronous
// guarantee that every test and CLI command relies on: a read observes the writes
// that preceded it, because the reader applies the queue itself.
func TestReaderFlushesWhenNoBackgroundFlusherIsRunning(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	st.markSessionSummariesOnly(t, "session-sync")
	if got := st.derivedQueueDepth(); got == 0 {
		t.Fatal("the deferred queue is empty, so the test cannot observe the reader")
	}
	if _, err := st.GetSession("session-sync"); err != nil {
		t.Fatalf("GetSession() error = %v", err)
	}
	if got := st.derivedQueueDepth(); got != 0 {
		t.Fatalf("a synchronous read left %d deferred refreshes unapplied, want 0", got)
	}
}

// TestStartDerivedRefreshIsIdempotentAndStopIsSafe covers the lifecycle calls a
// caller is allowed to make in any order, including on a store that was never
// started.
func TestStartDerivedRefreshIsIdempotentAndStopIsSafe(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	st.StopDerivedRefresh()
	st.StopDerivedRefresh()
	st.StartDerivedRefresh()
	st.StartDerivedRefresh()
	st.StopDerivedRefresh()
	st.StopDerivedRefresh()

	// Async stays latched, and a read still must not throw work away.
	if !st.shared.derivedAsync.Load() {
		t.Fatal("async mode was cleared by StopDerivedRefresh")
	}
	st.markSessionSummariesOnly(t, "session-lifecycle")
	// Close drains regardless of who owns the queue, so the deferred work is not
	// lost on the way out.
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

// markSessionSummariesOnly defers a session refresh with one deterministic write,
// so a test can drive the derived queue without a full recording. It goes through
// the same marker the recording path uses rather than reimplementing it: indexing
// one row that belongs to a session defers that session's summary rewrite unless
// the queue is already at its bound.
func (s *Store) markSessionSummariesOnly(t *testing.T, sessionID string) {
	t.Helper()
	path := filepath.Join(s.outputDir, sessionID+".http")
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:  sessionID,
			Time:       time.Now().UTC(),
			Provider:   "openai_compatible",
			Operation:  "chat_completions",
			Endpoint:   "/v1/chat/completions",
			URL:        "https://api.openai.com/v1/chat/completions",
			Method:     http.MethodPost,
			StatusCode: http.StatusOK,
			DurationMs: 500,
			TTFTMs:     100,
		},
		Usage: recordfile.UsageInfo{TotalTokens: 10},
	}
	if err := s.UpsertLogWithGrouping(path, header, GroupingInfo{SessionID: sessionID, SessionSource: "header.session_id"}); err != nil {
		t.Fatalf("UpsertLogWithGrouping(%s) error = %v", path, err)
	}
}

// derivedQueueDepth reports how many refreshes are waiting. Tests use it to
// assert that the background flusher drains the queue; nothing on a request path
// reads it.
func (s *Store) derivedQueueDepth() int {
	if s == nil || s.shared == nil {
		return 0
	}
	shared := s.shared
	shared.derivedMu.Lock()
	defer shared.derivedMu.Unlock()
	return shared.derivedQueueSizeLocked()
}

// derivedLifecycleState reads the flusher lifecycle under its lock; tests use
// it to assert that Start on a closed store did not create a generation.
func (s *Store) derivedLifecycleState() int {
	if s == nil || s.shared == nil {
		return derivedIdle
	}
	shared := s.shared
	shared.derivedLifeMu.Lock()
	defer shared.derivedLifeMu.Unlock()
	return shared.derivedState
}
