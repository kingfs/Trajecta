// The two task ledgers behind those results: the parse jobs that turn a cassette
// into Observation IR rows, and the analysis jobs that run the detectors over
// them. The database records what happened and who may finish a delivery; the
// queue transports only carry the small wake-up messages.

package store

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"
)

// TaskDispatcher is the queue-facing half of a task write. The store keeps the
// task ledger (status, attempts, results, errors) in the application database;
// the dispatcher publishes a small message so a NATS subscriber can process the
// task. Both operations are separate on purpose: publishing is best-effort and
// a failure leaves the ledger row recoverable by the server's outbox relay.
//
// A nil dispatcher is valid. Tests and CLI commands that do not start a queue
// still create ledger rows; when a server later starts it publishes the rows.
type TaskDispatcher interface {
	DispatchParse(ctx context.Context, job ParseJobRecord) error
	DispatchAnalysis(ctx context.Context, job AnalysisJobRecord) error
}

type AnalysisJobRecord struct {
	ID          int64
	JobType     string
	TargetType  string
	TargetID    string
	Status      string
	StepsJSON   string
	RequestJSON string
	ResultJSON  string
	LastError   string
	Attempts    int
	CreatedAt   time.Time
	UpdatedAt   time.Time
	StartedAt   time.Time
	FinishedAt  time.Time
}

type ParseJobRecord struct {
	ID        int64
	TraceID   string
	Status    string
	Priority  string
	Attempts  int
	LastError string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Analysis job lifecycle values. The SQL below still spells them inline (the
// statements are static text); these constants are the Go-side definition used
// by service callers and the migration tests.
const (
	AnalysisJobStatusQueued    = "queued"
	AnalysisJobStatusRunning   = "running"
	AnalysisJobStatusCompleted = "completed"
	AnalysisJobStatusFailed    = "failed"
	AnalysisJobStatusCanceled  = "canceled"
)

// SetTaskDispatcher installs the queue publisher used by task writes. It is
// called once by the server after the queue backend has started. Passing nil
// disables direct publication, which is the CLI/test mode.
func (s *Store) SetTaskDispatcher(dispatcher TaskDispatcher) {
	if s == nil || s.shared == nil {
		return
	}
	s.shared.taskDispatcherMu.Lock()
	s.shared.taskDispatcher = dispatcher
	s.shared.taskDispatcherMu.Unlock()
}

func (s *Store) taskDispatcher() TaskDispatcher {
	if s == nil || s.shared == nil {
		return nil
	}
	s.shared.taskDispatcherMu.RLock()
	defer s.shared.taskDispatcherMu.RUnlock()
	return s.shared.taskDispatcher
}

// dispatchParseJobs announces queued parse rows after their ledger write.
//
// The row is already durable, so a publish failure must not turn the enqueue
// into a lost task. The warning is enough: the queue relay scans queued rows
// and republishes any row whose publish did not succeed.
func (s *Store) dispatchParseJobs(jobs []ParseJobRecord) {
	if len(jobs) == 0 {
		return
	}
	dispatcher := s.taskDispatcher()
	if dispatcher == nil || s.TransactionScoped() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, job := range jobs {
		if job.Status != "queued" {
			continue
		}
		if err := dispatcher.DispatchParse(ctx, job); err != nil {
			slog.Warn("Publish parse task failed; queue relay will retry",
				"trace_id", job.TraceID, "lane", job.Priority, "error", err)
			return
		}
	}
}

func (s *Store) dispatchAnalysisJob(job AnalysisJobRecord) {
	if job.Status != AnalysisJobStatusQueued {
		return
	}
	dispatcher := s.taskDispatcher()
	if dispatcher == nil || s.TransactionScoped() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := dispatcher.DispatchAnalysis(ctx, job); err != nil {
		slog.Warn("Publish analysis task failed; queue relay will retry",
			"job_id", job.ID, "job_type", job.JobType, "error", err)
	}
}

func (s *Store) EnqueueParseJob(traceID string) error {
	return s.EnqueueParseJobInLane(traceID, ParsePriorityFresh)
}

// EnqueueParseJobInLane queues one trace in the given lane.
func (s *Store) EnqueueParseJobInLane(traceID string, lane string) error {
	if strings.TrimSpace(traceID) == "" {
		return errors.New("enqueue parse job: trace id is required")
	}
	_, err := s.EnqueueParseJobsInLane([]string{traceID}, lane)
	return err
}

// enqueueParseJobBatchSize bounds one multi-row INSERT. Four bind parameters per
// row keeps a batch well under both drivers' limits (SQLite 32766, Postgres
// 65535), and a historical chunk of 1000 traces becomes two statements instead
// of a thousand.
const enqueueParseJobBatchSize = 500

// EnqueueParseJobsInLane queues many traces in one statement per batch.
//
// A trace that already has a job is moved to the requested lane: a fresh trace
// promoted over a pending backfill job must not wait behind the historical
// queue, and a trace that is already fresh must not be demoted by a historical
// sweep that happens to see it before the parser does. `(trace_id)` is unique,
// so re-enqueueing resets the existing row instead of adding a second one.
func (s *Store) EnqueueParseJobsInLane(traceIDs []string, lane string) (int, error) {
	lane = ParseJobLane(lane)
	now := time.Now().UTC()
	queued := 0
	var toDispatch []ParseJobRecord
	for start := 0; start < len(traceIDs); start += enqueueParseJobBatchSize {
		end := start + enqueueParseJobBatchSize
		if end > len(traceIDs) {
			end = len(traceIDs)
		}
		values := make([]string, 0, end-start)
		args := make([]any, 0, (end-start)*4)
		for _, traceID := range traceIDs[start:end] {
			traceID = strings.TrimSpace(traceID)
			if traceID == "" {
				continue
			}
			values = append(values, "(?, 'queued', ?, 0, ?, ?)")
			args = append(args, traceID, lane, now, now)
		}
		if len(values) == 0 {
			continue
		}
		rows, err := s.db.Query(`
			INSERT INTO parse_jobs (trace_id, status, priority, attempts, created_at, updated_at)
			VALUES `+strings.Join(values, ",")+`
			ON CONFLICT (trace_id) DO UPDATE
			SET status = CASE
			        WHEN parse_jobs.status = 'running' THEN parse_jobs.status
			        ELSE 'queued'
			    END,
			    attempts = CASE
			        WHEN parse_jobs.status = 'running' THEN parse_jobs.attempts
			        ELSE 0
			    END,
			    last_error = CASE
			        WHEN parse_jobs.status = 'running' THEN parse_jobs.last_error
			        ELSE ''
			    END,
			    -- A running row keeps its updated_at too: a duplicate enqueue
			    -- must not rewrite the timestamp of the delivery already in flight.
			    -- Only a queued row is re-laned.
			    updated_at = CASE
			        WHEN parse_jobs.status = 'running' THEN parse_jobs.updated_at
			        ELSE excluded.updated_at
			    END,
			    -- A trace that is already waiting (or running) in the fresh lane keeps
			    -- its place: the historical sweep must not demote work the proxy just
			    -- queued. Any other prior lane is replaced, which is what lets the
			    -- sweep pick up a trace whose earlier parse finished before project
			    -- attribution existed.
			    priority = CASE
			        WHEN parse_jobs.status = 'running' THEN parse_jobs.priority
			        WHEN parse_jobs.priority = 'fresh' AND parse_jobs.status = 'queued' THEN 'fresh'
			        ELSE excluded.priority
			    END
			RETURNING id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		`, args...)
		if err != nil {
			return queued, err
		}
		jobs, err := scanParseJobs(rows)
		rows.Close()
		if err != nil {
			return queued, err
		}
		queued += len(jobs)
		for _, job := range jobs {
			if job.Status == "queued" {
				toDispatch = append(toDispatch, job)
			}
		}
	}
	// Publishing after every row is committed keeps the message from racing a
	// transaction rollback. A publish failure is not fatal: the relay scans
	// queued ledger rows and re-announces anything that did not reach the
	// broker.
	s.dispatchParseJobs(toDispatch)
	return queued, nil
}

// ListParseJobs is a read-only query for the outbox relay and tests. It returns
// ledger rows in one state; it never claims or mutates them.
func (s *Store) ListParseJobs(status string, limit int) ([]ParseJobRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`
		SELECT id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		FROM parse_jobs
		WHERE status = ?
		ORDER BY updated_at ASC, id ASC
		LIMIT ?
	`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanParseJobs(rows)
}

// ListRecentParseJobs returns the newest rows in one state. The outbox relay
// uses it so a row written by another process (a CLI enqueue or an import) is
// announced promptly even when the ledger holds a large historical queue; the
// oldest-first ListParseJobs remains the natural order for tests and scans.
func (s *Store) ListRecentParseJobs(status string, limit int) ([]ParseJobRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`
		SELECT id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		FROM parse_jobs
		WHERE status = ?
		ORDER BY updated_at DESC, id DESC
		LIMIT ?
	`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanParseJobs(rows)
}

func (s *Store) getParseJob(id int64) (ParseJobRecord, error) {
	row := s.db.QueryRow(`
		SELECT id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		FROM parse_jobs
		WHERE id = ?
	`, id)
	var job ParseJobRecord
	var createdAt, updatedAt any
	if err := row.Scan(&job.ID, &job.TraceID, &job.Status, &job.Priority, &job.Attempts, &job.LastError, &createdAt, &updatedAt); err != nil {
		return ParseJobRecord{}, err
	}
	var err error
	if job.CreatedAt, err = timeParseValue(createdAt); err != nil {
		return ParseJobRecord{}, err
	}
	if job.UpdatedAt, err = timeParseValue(updatedAt); err != nil {
		return ParseJobRecord{}, err
	}
	return job, nil
}

// ErrParseJobNotFound reports that a trace has no parse ledger row.
var ErrParseJobNotFound = errors.New("parse job not found")

// ErrParseJobNotRunnable reports that a delivery arrived for a parse row that
// is already terminal.
var ErrParseJobNotRunnable = errors.New("parse job is not queued or running")

// GetParseJobByTraceID reads the per-trace parse ledger row. The queue message
// only carries the trace id; the subscriber resolves the row here before doing
// the work.
func (s *Store) GetParseJobByTraceID(traceID string) (ParseJobRecord, error) {
	row := s.db.QueryRow(`
		SELECT id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		FROM parse_jobs
		WHERE trace_id = ?
	`, strings.TrimSpace(traceID))
	var job ParseJobRecord
	var createdAt, updatedAt any
	if err := row.Scan(&job.ID, &job.TraceID, &job.Status, &job.Priority, &job.Attempts, &job.LastError, &createdAt, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ParseJobRecord{}, ErrParseJobNotFound
		}
		return ParseJobRecord{}, err
	}
	var err error
	if job.CreatedAt, err = timeParseValue(createdAt); err != nil {
		return ParseJobRecord{}, err
	}
	if job.UpdatedAt, err = timeParseValue(updatedAt); err != nil {
		return ParseJobRecord{}, err
	}
	return job, nil
}

// StartParseJob marks one delivery as an attempt. A message can arrive after a
// worker died, so a row left in running is runnable again; a terminal row is
// not. The returned attempts value is the token the handler passes to
// RequeueOrFailParseJob and MarkParseJobDegraded.
func (s *Store) StartParseJob(id int64) (ParseJobRecord, error) {
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = 'running', attempts = attempts + 1, updated_at = ?
		WHERE id = ? AND status IN ('queued', 'running')
	`, now, id)
	if err != nil {
		return ParseJobRecord{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return ParseJobRecord{}, err
	}
	if affected == 0 {
		return ParseJobRecord{}, ErrParseJobNotRunnable
	}
	return s.getParseJob(id)
}

// CountParseJobs reports how many jobs sit in one state (optionally one lane).
// The Monitor's queue panel and the backfill planner both need this without
// pulling rows.
func (s *Store) CountParseJobs(status string, lane string) (int, error) {
	query := `SELECT COUNT(*) FROM parse_jobs WHERE status = ?`
	args := []any{strings.TrimSpace(status)}
	if strings.TrimSpace(lane) != "" {
		query += ` AND priority = ?`
		args = append(args, ParseJobLane(lane))
	}
	var count int
	if err := s.db.QueryRow(query, args...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// ReleaseParseJob returns an in-flight row to queued without counting the
// attempt.
//
// Starting a delivery increments attempts, and that is right for a parse that
// failed on its own. A parse interrupted by shutdown is not the trace's fault,
// though: three redeploys during active parses must not bury a healthy trace as
// failed. The queue message is left unacknowledged, so NATS redelivers it; this
// method only keeps the ledger honest in the meantime.
func (s *Store) ReleaseParseJob(id int64, attempts int) error {
	_, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = 'queued',
		    attempts = CASE WHEN attempts > 0 THEN attempts - 1 ELSE 0 END,
		    updated_at = ?
		WHERE id = ? AND status = 'running' AND attempts = ?
	`, time.Now().UTC(), id, attempts)
	if err != nil {
		return err
	}
	s.notifyChange(ChangeTraffic)
	return nil
}

// RequeueOrFailParseJob records a failed attempt.
//
// A parse error is usually permanent (a corrupt cassette) but a database hiccup
// is not, so a trace gets ParseMaxAttempts deliveries before it is buried. A
// requeued row stays queued while the subscriber returns RetryAfter to NATS;
// the broker redelivers the same message. Reaching the cap is terminal.
func (s *Store) RequeueOrFailParseJob(id int64, attempts int, maxAttempts int, lastError string) (string, error) {
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	now := time.Now().UTC()
	nextStatus := "queued"
	if attempts >= maxAttempts {
		nextStatus = "failed"
	}
	result, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND status = 'running' AND attempts = ?
	`, nextStatus, textPreview(lastError, 2000), now, id, attempts)
	if err != nil {
		return "", err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		// This worker no longer owns the row: a re-enqueue or a newer delivery
		// changed it. Do not rewrite it.
		return "stale", nil
	}
	s.notifyChange(ChangeTraffic)
	if nextStatus == "failed" {
		job, err := s.getParseJob(id)
		if err != nil {
			return "failed", err
		}
		if _, err := s.UpsertSystemEvent(systemEventForParseFailure(job)); err != nil {
			return "failed", err
		}
	}
	return nextStatus, nil
}

func (s *Store) MarkParseJobDone(id int64, attempts int) error {
	s.notifyChange(ChangeTraffic)
	_, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = 'parsed', last_error = '', updated_at = ?
		WHERE id = ? AND status = 'running' AND attempts = ?
	`, time.Now().UTC(), id, attempts)
	return err
}

// MarkParseJobDegraded records that the observation is committed but the
// findings pass failed. The job is not requeued: a reanalysis recomputes
// findings without re-reading the cassette, and the status tells the Monitor
// why a parsed trace has no findings.
//
// The observation write already promoted the row from running to parsed (it
// upserts parse_jobs inside its own transaction), so this also accepts a parsed
// row: matching only 'running' here would silently drop the degraded marker on
// every real parse. The attempts check keeps a stale worker from rewriting a
// row that a newer delivery owns.
func (s *Store) MarkParseJobDegraded(id int64, attempts int, lastError string) error {
	s.notifyChange(ChangeTraffic)
	_, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = 'degraded', last_error = ?, updated_at = ?
		WHERE id = ? AND status IN ('running', 'parsed') AND attempts = ?
	`, lastError, time.Now().UTC(), id, attempts)
	return err
}

func (s *Store) MarkParseJobFailed(id int64, lastError string) error {
	s.notifyChange(ChangeTraffic)
	_, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = 'failed', last_error = ?, updated_at = ?
		WHERE id = ?
	`, textPreview(lastError, 2000), time.Now().UTC(), id)
	if err != nil {
		return err
	}
	job, err := s.getParseJob(id)
	if err != nil {
		return err
	}
	_, err = s.UpsertSystemEvent(systemEventForParseFailure(job))
	return err
}

func (s *Store) CreateAnalysisJob(job AnalysisJobRecord) (AnalysisJobRecord, error) {
	s.notifyChange(ChangeTraffic)
	if strings.TrimSpace(job.JobType) == "" {
		return AnalysisJobRecord{}, errors.New("create analysis job: job type is required")
	}
	if strings.TrimSpace(job.TargetType) == "" {
		return AnalysisJobRecord{}, errors.New("create analysis job: target type is required")
	}
	if strings.TrimSpace(job.TargetID) == "" {
		return AnalysisJobRecord{}, errors.New("create analysis job: target id is required")
	}
	if strings.TrimSpace(job.Status) == "" {
		job.Status = AnalysisJobStatusQueued
	}
	if strings.TrimSpace(job.StepsJSON) == "" {
		job.StepsJSON = "[]"
	}
	if strings.TrimSpace(job.RequestJSON) == "" {
		job.RequestJSON = "{}"
	}
	if strings.TrimSpace(job.ResultJSON) == "" {
		job.ResultJSON = "{}"
	}
	now := time.Now().UTC()
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = job.CreatedAt
	}
	if s.driver == "postgres" {
		err := s.db.QueryRow(`
			INSERT INTO analysis_jobs (
				job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error,
				attempts, created_at, updated_at, started_at, finished_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			RETURNING id
		`, job.JobType, job.TargetType, job.TargetID, job.Status, job.StepsJSON, job.RequestJSON, job.ResultJSON, job.LastError,
			job.Attempts, job.CreatedAt, job.UpdatedAt, nullableTime(job.StartedAt), nullableTime(job.FinishedAt)).Scan(&job.ID)
		if err != nil {
			return AnalysisJobRecord{}, err
		}
		s.dispatchAnalysisJob(job)
		return job, nil
	}
	result, err := s.db.Exec(`
		INSERT INTO analysis_jobs (
			job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error,
			attempts, created_at, updated_at, started_at, finished_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, job.JobType, job.TargetType, job.TargetID, job.Status, job.StepsJSON, job.RequestJSON, job.ResultJSON, job.LastError,
		job.Attempts, job.CreatedAt, job.UpdatedAt, nullableTime(job.StartedAt), nullableTime(job.FinishedAt))
	if err != nil {
		return AnalysisJobRecord{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return AnalysisJobRecord{}, err
	}
	job.ID = id
	s.dispatchAnalysisJob(job)
	return job, nil
}

func (s *Store) GetAnalysisJob(id int64) (AnalysisJobRecord, error) {
	row := s.db.QueryRow(`
		SELECT id, job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error,
			attempts, created_at, updated_at, started_at, finished_at
		FROM analysis_jobs
		WHERE id = ?
	`, id)
	return scanAnalysisJob(row)
}

func (s *Store) ListAnalysisJobs(status string, targetType string, targetID string, limit int) ([]AnalysisJobRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `
		SELECT id, job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error,
			attempts, created_at, updated_at, started_at, finished_at
		FROM analysis_jobs
		WHERE 1 = 1
	`
	var args []any
	if status = strings.TrimSpace(status); status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	if targetType = strings.TrimSpace(targetType); targetType != "" {
		query += ` AND target_type = ?`
		args = append(args, targetType)
	}
	if targetID = strings.TrimSpace(targetID); targetID != "" {
		query += ` AND target_id = ?`
		args = append(args, targetID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAnalysisJobs(rows)
}

// ErrAnalysisJobNotQueued reports that a job is no longer queued; it may already
// be running or finished.
var ErrAnalysisJobNotQueued = errors.New("analysis job is no longer queued")

// ErrAnalysisJobNotRunnable reports that a delivery arrived for a job that was
// already terminal (completed, failed, or canceled).
var ErrAnalysisJobNotRunnable = errors.New("analysis job is not queued or running")

// StartAnalysisJob starts one NATS delivery. A redelivery after a worker crash
// sees status=running and is allowed to continue; a canceled or completed job is
// not. The incrementing attempts value is the token every completion/failure/
// release transition checks, so a late writer from an earlier delivery cannot
// overwrite a newer one.
func (s *Store) StartAnalysisJob(id int64) (AnalysisJobRecord, error) {
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'running', attempts = attempts + 1,
			started_at = COALESCE(started_at, ?), updated_at = ?
		WHERE id = ? AND status IN ('queued', 'running')
	`, now, now, id)
	if err != nil {
		return AnalysisJobRecord{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return AnalysisJobRecord{}, err
	}
	if affected == 0 {
		return AnalysisJobRecord{}, ErrAnalysisJobNotRunnable
	}
	s.notifyChange(ChangeTraffic)
	return s.GetAnalysisJob(id)
}

// MarkAnalysisJobRunning moves a queued job to running. It remains as the
// explicit start transition for callers that drive a job outside a delivery;
// the NATS subscriber uses StartAnalysisJob, which also accepts a redelivery of
// a running row after a worker crash.
func (s *Store) MarkAnalysisJobRunning(id int64) error {
	s.notifyChange(ChangeTraffic)
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'running', attempts = attempts + 1, started_at = COALESCE(started_at, ?), updated_at = ?
		WHERE id = ? AND status = 'queued'
	`, now, now, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return ErrAnalysisJobNotQueued
	}
	return nil
}

// ErrAnalysisJobNotRunning reports that a completion, failure or release
// arrived for a job that is no longer running: it was cancelled or already
// finished.
var ErrAnalysisJobNotRunning = errors.New("analysis job is no longer running")

// ErrAnalysisJobStale reports that a transition carried an attempts token from
// an earlier delivery. The row is still running, but under a newer delivery, so
// the transition must not be applied.
var ErrAnalysisJobStale = errors.New("analysis job attempt is stale")

// analysisJobTransitionMiss classifies a transition whose UPDATE matched no
// row: a job still running under another attempt is a stale delivery, anything
// else is no longer running.
func (s *Store) analysisJobTransitionMiss(id int64) error {
	job, err := s.GetAnalysisJob(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAnalysisJobNotRunning
		}
		return err
	}
	if job.Status == AnalysisJobStatusRunning {
		return ErrAnalysisJobStale
	}
	return ErrAnalysisJobNotRunning
}

// ReleaseAnalysisJob returns an in-flight job to queued, for shutdown and other
// interruptions that are not the job's fault. The attempts token must match the
// running row so a late writer from an earlier delivery cannot release a newer
// one.
//
// Unlike parse jobs, analysis attempts have no retry cap to refund, so attempts
// is left untouched. It is the ownership token: decrementing it would let a
// released delivery's token match the next delivery (an ABA a late write from
// the old worker could use to overwrite the new one).
func (s *Store) ReleaseAnalysisJob(id int64, attempts int) error {
	result, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'queued',
		    updated_at = ?
		WHERE id = ? AND status = 'running' AND attempts = ?
	`, time.Now().UTC(), id, attempts)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return s.analysisJobTransitionMiss(id)
	}
	s.notifyChange(ChangeTraffic)
	// An inline job released before it ever reached the broker has no NATS
	// message to redeliver. Publishing the queued row here covers that case; a
	// NATS-delivered job is also redelivered by its unacknowledged message, and
	// the subscriber's per-job guard absorbs the duplicate.
	if job, getErr := s.GetAnalysisJob(id); getErr == nil {
		s.dispatchAnalysisJob(job)
	}
	return nil
}

func (s *Store) MarkAnalysisJobCompleted(id int64, attempts int, resultJSON string) error {
	s.notifyChange(ChangeTraffic)
	if strings.TrimSpace(resultJSON) == "" {
		resultJSON = "{}"
	}
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'completed', result_json = ?, last_error = '', finished_at = ?, updated_at = ?
		WHERE id = ? AND status = 'running' AND attempts = ?
	`, resultJSON, now, now, id, attempts)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return s.analysisJobTransitionMiss(id)
	}
	return nil
}

func (s *Store) MarkAnalysisJobFailed(id int64, attempts int, lastError string) error {
	s.notifyChange(ChangeTraffic)
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'failed', last_error = ?, finished_at = ?, updated_at = ?
		WHERE id = ? AND status = 'running' AND attempts = ?
	`, textPreview(lastError, 2000), now, now, id, attempts)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return s.analysisJobTransitionMiss(id)
	}
	// Only the delivery that actually won the row writes the failure event; a
	// stale worker must not add an event for a failure that was never recorded.
	job, err := s.GetAnalysisJob(id)
	if err != nil {
		return err
	}
	_, err = s.UpsertSystemEvent(systemEventForAnalysisJobFailure(job))
	return err
}

// MarkAnalysisJobCanceled is the operator's cancel path. It stops a queued or
// running job regardless of attempts; a worker that was running it can no
// longer complete, fail or release the row because a cancelled row is not
// running. A job already in a terminal state is left untouched.
func (s *Store) MarkAnalysisJobCanceled(id int64) error {
	s.notifyChange(ChangeTraffic)
	now := time.Now().UTC()
	_, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'canceled', finished_at = ?, updated_at = ?
		WHERE id = ? AND status IN ('queued', 'running')
	`, now, now, id)
	return err
}

func scanParseJobs(rows *sql.Rows) ([]ParseJobRecord, error) {
	var out []ParseJobRecord
	for rows.Next() {
		var job ParseJobRecord
		var createdAt, updatedAt any
		if err := rows.Scan(&job.ID, &job.TraceID, &job.Status, &job.Priority, &job.Attempts, &job.LastError, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		var err error
		if job.CreatedAt, err = timeParseValue(createdAt); err != nil {
			return nil, err
		}
		if job.UpdatedAt, err = timeParseValue(updatedAt); err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

type analysisJobScanner interface {
	Scan(dest ...any) error
}

func scanAnalysisJob(row analysisJobScanner) (AnalysisJobRecord, error) {
	var job AnalysisJobRecord
	var createdAt, updatedAt, startedAt, finishedAt any
	if err := row.Scan(&job.ID, &job.JobType, &job.TargetType, &job.TargetID, &job.Status, &job.StepsJSON, &job.RequestJSON, &job.ResultJSON, &job.LastError,
		&job.Attempts, &createdAt, &updatedAt, &startedAt, &finishedAt); err != nil {
		return AnalysisJobRecord{}, err
	}
	var err error
	if job.CreatedAt, err = timeParseValue(createdAt); err != nil {
		return AnalysisJobRecord{}, err
	}
	if job.UpdatedAt, err = timeParseValue(updatedAt); err != nil {
		return AnalysisJobRecord{}, err
	}
	if job.StartedAt, err = timeParseNullableValue(startedAt); err != nil {
		return AnalysisJobRecord{}, err
	}
	if job.FinishedAt, err = timeParseNullableValue(finishedAt); err != nil {
		return AnalysisJobRecord{}, err
	}
	return job, nil
}

func scanAnalysisJobs(rows *sql.Rows) ([]AnalysisJobRecord, error) {
	var out []AnalysisJobRecord
	for rows.Next() {
		job, err := scanAnalysisJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
}
