package reanalysis

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"

	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/store"
)

// Worker runs analysis jobs delivered by the queue. It owns no polling loop:
// the analysis_jobs ledger stays authoritative and the broker only hands this
// handler a job id. HandleJob starts the row, executes it through the Service
// and reports whether the delivery may be acknowledged.
type Worker struct {
	store   *store.Store
	service *Service
	locks   *jobLocks
}

type WorkerOptions struct {
	// Service, when set, is used as-is instead of building one from the
	// detector runtime and parser engine below.
	Service *Service
	// DetectorRuntime supplies the plugin-driven observation runner when no
	// explicit Service is given.
	DetectorRuntime *detector.Runtime
	// ParserEngine is forwarded to the service built from these options.
	ParserEngine string
}

func NewWorker(st *store.Store, opts WorkerOptions) *Worker {
	service := opts.Service
	if service == nil {
		service = New(st, Options{DetectorRuntime: opts.DetectorRuntime, ParserEngine: opts.ParserEngine})
	}
	return &Worker{
		store:   st,
		service: service,
		locks:   newJobLocks(),
	}
}

// HandleJob runs one delivered analysis job.
//
// It returns nil when the message must be acknowledged: the job completed, was
// already terminal, is already running in this process, or failed in a way the
// service recorded as a terminal failure. It returns a non-nil error to leave
// the message unacknowledged for redelivery: the row could not be started, a
// failure could not be recorded, or the delivery context was canceled. On
// cancellation the service has already returned the row to queued in its defer.
func (w *Worker) HandleJob(ctx context.Context, jobID int64) error {
	if w == nil || w.store == nil || w.service == nil {
		return errors.New("reanalysis worker is not configured")
	}
	job, err := w.store.GetAnalysisJob(jobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if terminalAnalysisJobStatus(job.Status) {
		return nil
	}
	// In-process per-job guard: a duplicate delivery for a job this worker is
	// already running is acknowledged without touching the row it does not own.
	if !w.locks.tryLock(jobID) {
		return nil
	}
	defer w.locks.unlock(jobID)

	started, err := w.store.StartAnalysisJob(jobID)
	if err != nil {
		if errors.Is(err, store.ErrAnalysisJobNotRunnable) {
			latest, getErr := w.store.GetAnalysisJob(jobID)
			if getErr != nil {
				if errors.Is(getErr, sql.ErrNoRows) {
					return nil
				}
				return getErr
			}
			if terminalAnalysisJobStatus(latest.Status) {
				return nil
			}
		}
		return err
	}

	_, execErr := w.service.ExecuteJob(ctx, started)
	if execErr == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		// The service defer returned the row to queued; without an ack the
		// queue redelivers the message (and the relay republishes queued rows).
		return ctxErr
	}
	latest, getErr := w.store.GetAnalysisJob(jobID)
	if getErr != nil {
		slog.Warn("Reload analysis job after failure failed", "job_id", jobID, "error", getErr)
		return execErr
	}
	if terminalAnalysisJobStatus(latest.Status) {
		slog.Warn("Analysis job failed", "job_id", jobID, "job_type", latest.JobType, "target_id", latest.TargetID, "status", latest.Status, "error", execErr)
		return nil
	}
	// The service failed but could not record a terminal state (for example,
	// marking the row failed itself failed): retry the delivery.
	return execErr
}

func terminalAnalysisJobStatus(status string) bool {
	switch status {
	case store.AnalysisJobStatusCompleted, store.AnalysisJobStatusFailed, store.AnalysisJobStatusCanceled:
		return true
	default:
		return false
	}
}

// jobLocks is a keyed mutex for jobs executing in this process. It is a set
// rather than a map of mutexes because the caller only needs try-lock
// semantics: a second delivery for an already-running job is acknowledged, not
// queued behind the first.
type jobLocks struct {
	mu   sync.Mutex
	held map[int64]struct{}
}

func newJobLocks() *jobLocks {
	return &jobLocks{held: make(map[int64]struct{})}
}

func (l *jobLocks) tryLock(id int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.held[id]; ok {
		return false
	}
	l.held[id] = struct{}{}
	return true
}

func (l *jobLocks) unlock(id int64) {
	l.mu.Lock()
	delete(l.held, id)
	l.mu.Unlock()
}
