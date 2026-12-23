package store

import "time"

// DerivedRefreshInterval bounds how long a deferred derived-table refresh can sit
// unapplied when no signal reaches the background flusher. The signal covers the
// normal case within microseconds; the ticker is the safety net for a signal that
// was never delivered, and for the retry after a flush that failed.
const DerivedRefreshInterval = 2 * time.Second

// StartDerivedRefresh moves the deferred derived-table queue off the read path.
//
// The write path already defers the session-summary rewrite instead of doing it
// inside the recording (see markSessionSummariesRefresh). What it deferred was
// applied by whoever read the derived tables next, which meant a read request
// could be the one that paid for rebuilding a whole session - the same cost the
// write path had just refused, just moved to a different request.
//
// With this running, a background goroutine is the only consumer, and a reader
// answers from whatever the read model already holds. The window a reader can
// observe is bounded by DerivedRefreshInterval in the worst case and is normally
// the time it takes the flusher to wake up, because a writer signals it directly.
// The session list and the session detail are read models over an append-only
// index, so a sub-second lag shows as a request that is briefly absent from a
// session's totals, never as a wrong or inconsistent row.
//
// A caller that never starts this keeps the synchronous behaviour, where a reader
// applies the queue before it answers. That is what every test and the
// server-less CLI commands want, because it makes a read immediately consistent
// with the write that preceded it.
// Lifecycle states under derivedLifeMu. `derivedIdle` is the initial state, and
// `derivedStopped` is restartable: Start creates a fresh stop/done pair and a
// new goroutine for either of them. Stop before Start is a no-op that must not
// consume the stop path: a caller may stop a store that was never started and
// still start and stop it afterwards.
const (
	derivedIdle = iota
	derivedRunning
	derivedStopped
)

func (s *Store) StartDerivedRefresh() {
	// A closed store cannot run a flusher again: Close already stopped the
	// previous generation and drained, and a new goroutine would only revisit a
	// closed database.
	if s == nil || s.shared == nil || s.closed.Load() {
		return
	}
	shared := s.shared
	shared.derivedLifeMu.Lock()
	defer shared.derivedLifeMu.Unlock()
	if shared.derivedState == derivedIdle || shared.derivedState == derivedStopped {
		stop := make(chan struct{})
		done := make(chan struct{})
		shared.derivedStop = stop
		shared.derivedDone = done
		shared.derivedState = derivedRunning
		go shared.runDerivedRefresh(s, stop, done)
	}
	// Set after the goroutine exists, so a reader can never see async mode with
	// nobody consuming the queue. Stays latched across Stop, so a stopped store
	// keeps the same read path until it is restarted or closed.
	shared.derivedAsync.Store(true)
}

// StopDerivedRefresh ends the background flusher and waits for its goroutine
// to exit, so a flush already in flight cannot drain the queue after Stop
// returns. It is idempotent, and it does not drain: the caller flushes (Close
// does) so the last writes are not lost. A later StartDerivedRefresh restarts
// the flusher with a fresh goroutine and channels.
func (s *Store) StopDerivedRefresh() {
	if s == nil || s.shared == nil {
		return
	}
	shared := s.shared
	shared.derivedLifeMu.Lock()
	var done chan struct{}
	if shared.derivedState == derivedRunning {
		close(shared.derivedStop)
		shared.derivedState = derivedStopped
		done = shared.derivedDone
	}
	shared.derivedLifeMu.Unlock()
	if done != nil {
		<-done
	}
}

// signalDerivedRefresh wakes the background flusher. It never blocks: the channel
// holds one pending wake-up, and a flusher that is already running will observe
// the queue the caller just added to because the flush reads the queue under the
// lock rather than receiving its contents through the channel.
func (s *Store) signalDerivedRefresh() {
	if s == nil || s.shared == nil || !s.shared.derivedAsync.Load() {
		return
	}
	signal := s.shared.derivedSignal
	if signal == nil {
		return
	}
	select {
	case signal <- struct{}{}:
	default:
	}
}

// flushDerivedBeforeRead applies the deferred derived refreshes before a read
// answers, unless a background flusher owns the queue. It replaces a bare
// flushDerivedRefresh on the read path so that the same reader code keeps the
// synchronous guarantee in tests and stops paying for the rebuild in a served
// process.
func (s *Store) flushDerivedBeforeRead() {
	if s == nil || s.shared == nil {
		return
	}
	if s.shared.derivedAsync.Load() {
		return
	}
	s.flushDerivedRefresh()
}

// runDerivedRefresh is one flusher generation. stop and done are passed in
// rather than read from shared: a Stop followed by a Start replaces them, and
// the old goroutine must close the done channel its own Stop is waiting on,
// not the one belonging to the new generation.
func (shared *storeShared) runDerivedRefresh(s *Store, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(DerivedRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-shared.derivedSignal:
		case <-ticker.C:
		}
		s.flushDerivedRefresh()
	}
}
