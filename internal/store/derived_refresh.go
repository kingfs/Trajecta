package store

import "time"

// DerivedRefreshInterval bounds how long a due durable derived-table refresh can
// sit unapplied when no signal reaches the background worker. The signal covers
// the normal case within microseconds; the timer/ticker is the safety net for a
// signal that was never delivered, and for a retry whose backoff expires.
const DerivedRefreshInterval = 2 * time.Second

// StartDerivedRefresh moves the deferred derived-table refresh off the read path.
//
// The write path commits the pending mark (derived_refresh_pending) in the same
// transaction as the log index or observation/project fact that dirtied the
// session; it does not rebuild the session read model itself. What remains is to
// consume those durable marks. With a worker running, a background goroutine is
// the only consumer: it batches due marks, merges all marks of one session into
// one rebuild of session_summaries and session_projects, and deletes a mark only
// after that rebuild commits. A reader answers from whatever the read model
// already holds, so a page render does not pay for a whole-session rebuild.
//
// The window a reader can observe is bounded by DerivedRefreshInterval in the
// worst case and is normally the time it takes the worker to wake up, because a
// writer signals it directly. The session list and session detail are read models
// over an append-only index, so a sub-second lag shows as a request that is
// briefly absent from a session's totals, never as a wrong or inconsistent row.
//
// A caller that never starts this keeps the synchronous behaviour: a reader
// drains the pending table before it answers. That is what every test and the
// server-less CLI commands want, because it makes a read immediately consistent
// with the write that preceded it.
//
// Pending marks are durable: a crash or restart loses none, because they were
// committed in the same transaction as the business rows. The next worker start
// or synchronous read finds and applies them. A rebuild failure leaves the mark
// in place with attempts/next_attempt_at/last_error recorded, so it retries with
// backoff instead of being dropped.
//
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
	// A closed store cannot run a worker again: Close already stopped the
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
	// nobody consuming the table. Stays latched across Stop, so a stopped store
	// keeps the same read path until it is restarted or closed.
	shared.derivedAsync.Store(true)
}

// StopDerivedRefresh ends the background worker and waits for its goroutine to
// exit, so a drain already in flight cannot commit after Stop returns. It is
// idempotent, and it does not drain: the caller flushes (Close does) so the last
// writes are applied while the store is still open. Pending marks that a failed
// drain could not clear remain in the table for the next process. A later
// StartDerivedRefresh restarts the worker with a fresh goroutine and channels.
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

// signalDerivedRefresh wakes the background worker. It never blocks: the channel
// holds one pending wake-up, and a worker that is already running will observe
// the pending table the caller just added to because the drain reads the table
// rather than receiving its contents through the channel.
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

// flushDerivedBeforeRead applies the pending derived refreshes before a read
// answers, unless a background worker owns them. It replaces a bare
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

// runDerivedRefresh is one worker generation. stop and done are passed in rather
// than read from shared: a Stop followed by a Start replaces them, and the old
// goroutine must close the done channel its own Stop is waiting on, not the one
// belonging to the new generation.
func (shared *storeShared) runDerivedRefresh(s *Store, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	for {
		// Apply everything that is due (including marks left by a crash before
		// this process started), then sleep until the earliest retry deadline or
		// the ticker bound, whichever is sooner.
		s.flushDueDerivedPending()
		timer := time.NewTimer(s.derivedPendingWakeDelay())
		select {
		case <-stop:
			timer.Stop()
			return
		case <-shared.derivedSignal:
			timer.Stop()
		case <-timer.C:
		}
	}
}
