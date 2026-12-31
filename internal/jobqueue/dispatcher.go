// Package jobqueue connects the application's task ledger to the queue
// transport. The ledger stays authoritative; this package only builds the
// small messages that wake a worker and owns the fallback relay that retries a
// publish which did not happen on the write path.
package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

const (
	defaultRelayLimit = 500
	defaultSeenTTL    = 30 * time.Minute

	// eventKindCassetteRecorded is the Event.Kind of the cassette.recorded
	// event published when a parse job is enqueued.
	eventKindCassetteRecorded = "cassette.recorded"
)

// Dispatcher implements store.TaskDispatcher. The store calls it immediately
// after a task row is committed, so the normal path publishes without a second
// database read. It also remembers which ledger rows it has already announced;
// the relay uses that memory to avoid publishing the same queued row on every
// tick while still picking up rows written by a CLI command, an import, or a
// failed publish.
//
// The memory is deliberately not a second source of truth. After a restart the
// map is empty and the relay re-announces every queued row; subscribers are
// idempotent and a duplicate message is harmless.
type Dispatcher struct {
	backend queue.Backend

	mu   sync.Mutex
	seen map[string]time.Time
	// parseSeen is keyed by trace id and also records the ledger's updated_at
	// generation. A trace can be re-enqueued (a backfill or a manual reparse)
	// while this process is running; re-enqueueing resets attempts to zero and
	// advances updated_at, so that is the difference between a new generation
	// and a retry of the same delivery (whose attempts are non-zero).
	parseSeen map[string]parseSeenEntry
	ttl       time.Duration
	now       func() time.Time
}

type parseSeenEntry struct {
	at      time.Time
	updated time.Time
}

// NewDispatcher wraps one started queue backend. A nil backend is accepted so
// callers can construct a dispatcher before the backend exists; dispatching
// then fails until a backend is wired, and the relay is a no-op.
func NewDispatcher(backend queue.Backend) *Dispatcher {
	return &Dispatcher{
		backend:   backend,
		seen:      make(map[string]time.Time),
		parseSeen: make(map[string]parseSeenEntry),
		ttl:       defaultSeenTTL,
		now:       time.Now,
	}
}

// DispatchParse announces one queued parse row. A direct call always publishes,
// even if the trace was announced before: a trace can be re-enqueued after a
// previous parse finished (the project backfill does exactly that), and the new
// generation needs its own message.
func (d *Dispatcher) DispatchParse(ctx context.Context, job store.ParseJobRecord) error {
	if d == nil || d.backend == nil {
		return errors.New("queue dispatcher is not configured")
	}
	if strings.TrimSpace(job.TraceID) == "" {
		return errors.New("parse job has no trace id")
	}
	key := parseSeenKey(job.TraceID)
	d.forgetParse(key)
	if err := d.publishParse(ctx, job); err != nil {
		return err
	}
	d.rememberParse(key, job)
	return nil
}

// DispatchAnalysis announces one queued analysis row.
func (d *Dispatcher) DispatchAnalysis(ctx context.Context, job store.AnalysisJobRecord) error {
	if d == nil || d.backend == nil {
		return errors.New("queue dispatcher is not configured")
	}
	if job.ID <= 0 {
		return errors.New("analysis job has no id")
	}
	key := analysisSeenKey(job.ID)
	d.forget(key)
	if err := d.publishAnalysis(ctx, job); err != nil {
		return err
	}
	d.remember(key)
	return nil
}

func (d *Dispatcher) publishParse(ctx context.Context, job store.ParseJobRecord) error {
	lane := store.ParseJobLane(job.Priority)
	payload, err := json.Marshal(queue.CassetteRecorded{TraceID: job.TraceID, Lane: lane})
	if err != nil {
		return fmt.Errorf("marshal cassette.recorded event for trace %s: %w", job.TraceID, err)
	}
	event := queue.Event{
		ID:      parseMessageID(job),
		Kind:    eventKindCassetteRecorded,
		Payload: payload,
	}
	return d.backend.PublishEvent(ctx, queue.EventTopicForCassetteLane(lane), event)
}

func (d *Dispatcher) publishAnalysis(ctx context.Context, job store.AnalysisJobRecord) error {
	message := queue.Message{
		ID:            fmt.Sprintf("analysis:%d", job.ID),
		Kind:          "analysis",
		AnalysisJobID: job.ID,
	}
	return d.backend.Publish(ctx, queue.TopicAnalysis, message)
}

func parseMessageID(job store.ParseJobRecord) string {
	updated := job.UpdatedAt
	if updated.IsZero() {
		return "parse:" + job.TraceID
	}
	return fmt.Sprintf("parse:%s:%d", job.TraceID, updated.UnixNano())
}

func parseSeenKey(traceID string) string {
	return "parse:" + strings.TrimSpace(traceID)
}

func analysisSeenKey(id int64) string {
	return fmt.Sprintf("analysis:%d", id)
}

func (d *Dispatcher) remember(key string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.seen == nil {
		d.seen = make(map[string]time.Time)
	}
	d.seen[key] = d.now()
	d.mu.Unlock()
}

func (d *Dispatcher) forget(key string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	delete(d.seen, key)
	d.mu.Unlock()
}

func (d *Dispatcher) rememberParse(key string, job store.ParseJobRecord) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.parseSeen == nil {
		d.parseSeen = make(map[string]parseSeenEntry)
	}
	d.parseSeen[key] = parseSeenEntry{at: d.now(), updated: job.UpdatedAt}
	d.mu.Unlock()
}

func (d *Dispatcher) forgetParse(key string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	delete(d.parseSeen, key)
	d.mu.Unlock()
}

// recentlySeenParse reports whether this generation of the trace has already
// been announced. A newer updated_at with attempts still at zero is a fresh
// enqueue (the SQL resets attempts on enqueue), while a newer updated_at with
// attempts > 0 is a retry that the broker's own redelivery owns.
func (d *Dispatcher) recentlySeenParse(key string, job store.ParseJobRecord) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.parseSeen[key]
	if !ok {
		return false
	}
	if d.ttl > 0 && d.now().Sub(entry.at) > d.ttl {
		delete(d.parseSeen, key)
		return false
	}
	if job.Attempts == 0 && job.UpdatedAt.After(entry.updated) {
		return false
	}
	return true
}

func (d *Dispatcher) recentlySeen(key string) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.seen[key]
	if !ok {
		return false
	}
	if d.ttl > 0 && d.now().Sub(at) > d.ttl {
		delete(d.seen, key)
		return false
	}
	return true
}

func (d *Dispatcher) pruneSeen() {
	if d == nil || d.ttl <= 0 {
		return
	}
	cutoff := d.now().Add(-d.ttl)
	d.mu.Lock()
	for key, at := range d.seen {
		if at.Before(cutoff) {
			delete(d.seen, key)
		}
	}
	for key, entry := range d.parseSeen {
		if entry.at.Before(cutoff) {
			delete(d.parseSeen, key)
		}
	}
	d.mu.Unlock()
}

// PublishPending is the outbox relay step. It scans queued ledger rows for
// announcements that did not happen on the write path (CLI commands, import,
// a failed publish, or a restart that cleared the in-memory seen set). It never
// executes a task and it never changes task status; workers consume the message
// and update the ledger themselves.
func (d *Dispatcher) PublishPending(ctx context.Context, st *store.Store, limit int) (int, error) {
	if d == nil || d.backend == nil || st == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = defaultRelayLimit
	}
	published := 0
	var firstErr error
	rememberErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	parseJobs, err := st.ListRecentParseJobs("queued", limit)
	if err != nil {
		return 0, err
	}
	for _, job := range parseJobs {
		if ctx.Err() != nil {
			break
		}
		if d.recentlySeenParse(parseSeenKey(job.TraceID), job) {
			continue
		}
		if err := d.publishParse(ctx, job); err != nil {
			rememberErr(err)
			continue
		}
		d.rememberParse(parseSeenKey(job.TraceID), job)
		published++
	}

	analysisJobs, err := st.ListAnalysisJobs(store.AnalysisJobStatusQueued, "", "", limit)
	if err != nil {
		return published, err
	}
	for _, job := range analysisJobs {
		if ctx.Err() != nil {
			break
		}
		if d.recentlySeen(analysisSeenKey(job.ID)) {
			continue
		}
		if err := d.publishAnalysis(ctx, job); err != nil {
			rememberErr(err)
			continue
		}
		d.remember(analysisSeenKey(job.ID))
		published++
	}
	d.pruneSeen()
	return published, firstErr
}

// RunRelay runs the outbox relay until ctx is cancelled. The interval is a
// recovery latency bound, not a task-claim loop: normal writes are announced
// synchronously by the store, and workers only ever consume broker messages.
func (d *Dispatcher) RunRelay(ctx context.Context, st *store.Store, interval time.Duration) {
	if d == nil || st == nil {
		return
	}
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastWarn time.Time
	for {
		if _, err := d.PublishPending(ctx, st, defaultRelayLimit); err != nil && ctx.Err() == nil {
			if time.Since(lastWarn) >= 30*time.Second {
				slog.Warn("Task queue relay publish failed", "error", err)
				lastWarn = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
