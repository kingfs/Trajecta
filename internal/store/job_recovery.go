package store

import (
	"strings"
	"time"
)

// DefaultStuckRunningThreshold is the age after which a parse or analysis job
// still in `running` is counted as stuck on the queue status page and selected
// by `trajecta analyze recover-stuck` when --older-than is not given.
//
// It is a visibility and manual-recovery hint, never a lease: no background
// worker reclaims a row automatically and a legitimately long parse or
// reanalysis may exceed it. Operators with a different expected runtime pass a
// matching --older-than to the recovery command.
const DefaultStuckRunningThreshold = 30 * time.Minute

// ListQueuedParseJobsAfter is the outbox relay's keyset scan over queued parse
// rows. Rows are ordered by (updated_at, id) and only rows strictly after the
// cursor are returned, so each call advances the relay through the ledger by
// at most limit rows. A zero cursor starts at the oldest queued row; the relay
// resets its cursor to zero after a call that reached the tail (fewer than
// limit rows returned).
func (s *Store) ListQueuedParseJobsAfter(afterUpdatedAt time.Time, afterID int64, limit int) ([]ParseJobRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `
		SELECT id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		FROM parse_jobs
		WHERE status = ?
	`
	args := []any{"queued"}
	if !afterUpdatedAt.IsZero() || afterID > 0 {
		query += ` AND (updated_at > ? OR (updated_at = ? AND id > ?))`
		args = append(args, afterUpdatedAt, afterUpdatedAt, afterID)
	}
	query += ` ORDER BY updated_at ASC, id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanParseJobs(rows)
}

// ListQueuedAnalysisJobsAfter is the analysis-job counterpart of
// ListQueuedParseJobsAfter. It orders by (updated_at, id) rather than the
// newest-first order the read-only list uses, so the relay cannot be starved
// by a growing backlog.
func (s *Store) ListQueuedAnalysisJobsAfter(afterUpdatedAt time.Time, afterID int64, limit int) ([]AnalysisJobRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `
		SELECT id, job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error,
			attempts, created_at, updated_at, started_at, finished_at
		FROM analysis_jobs
		WHERE status = ?
	`
	args := []any{AnalysisJobStatusQueued}
	if !afterUpdatedAt.IsZero() || afterID > 0 {
		query += ` AND (updated_at > ? OR (updated_at = ? AND id > ?))`
		args = append(args, afterUpdatedAt, afterUpdatedAt, afterID)
	}
	query += ` ORDER BY updated_at ASC, id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAnalysisJobs(rows)
}

// OldestQueuedParseJob returns the queued parse row that has waited longest
// (smallest updated_at, then smallest id). The boolean is false when the queue
// is empty. It is read-only.
func (s *Store) OldestQueuedParseJob() (ParseJobRecord, bool, error) {
	rows, err := s.db.Query(`
		SELECT id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		FROM parse_jobs
		WHERE status = 'queued'
		ORDER BY updated_at ASC, id ASC
		LIMIT 1
	`)
	if err != nil {
		return ParseJobRecord{}, false, err
	}
	defer rows.Close()
	jobs, err := scanParseJobs(rows)
	if err != nil {
		return ParseJobRecord{}, false, err
	}
	if len(jobs) == 0 {
		return ParseJobRecord{}, false, nil
	}
	return jobs[0], true, nil
}

// OldestQueuedAnalysisJob returns the queued analysis row that has waited
// longest, or false when none is queued. It is read-only.
func (s *Store) OldestQueuedAnalysisJob() (AnalysisJobRecord, bool, error) {
	rows, err := s.db.Query(`
		SELECT id, job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error,
			attempts, created_at, updated_at, started_at, finished_at
		FROM analysis_jobs
		WHERE status = ?
		ORDER BY updated_at ASC, id ASC
		LIMIT 1
	`, AnalysisJobStatusQueued)
	if err != nil {
		return AnalysisJobRecord{}, false, err
	}
	defer rows.Close()
	jobs, err := scanAnalysisJobs(rows)
	if err != nil {
		return AnalysisJobRecord{}, false, err
	}
	if len(jobs) == 0 {
		return AnalysisJobRecord{}, false, nil
	}
	return jobs[0], true, nil
}

// CountAnalysisJobs reports how many analysis jobs sit in one state. An empty
// status counts every row.
func (s *Store) CountAnalysisJobs(status string) (int, error) {
	query := `SELECT COUNT(*) FROM analysis_jobs`
	var args []any
	if status = strings.TrimSpace(status); status != "" {
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	var count int
	if err := s.db.QueryRow(query, args...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// CountStuckRunningParseJobs counts parse rows still running with an
// updated_at older than cutoff. updated_at is the start of the current
// delivery (the worker only touches it at a transition), so this is how long
// the row has been running without a ledger transition.
func (s *Store) CountStuckRunningParseJobs(cutoff time.Time) (int, error) {
	var count int
	err := s.db.QueryRow(`
		SELECT COUNT(*) FROM parse_jobs
		WHERE status = 'running' AND updated_at < ?
	`, cutoff).Scan(&count)
	return count, err
}

// CountStuckRunningAnalysisJobs counts analysis rows still running with an
// updated_at older than cutoff.
func (s *Store) CountStuckRunningAnalysisJobs(cutoff time.Time) (int, error) {
	var count int
	err := s.db.QueryRow(`
		SELECT COUNT(*) FROM analysis_jobs
		WHERE status = 'running' AND updated_at < ?
	`, cutoff).Scan(&count)
	return count, err
}

// ListStuckRunningParseJobs lists running parse rows older than cutoff, oldest
// first. limit <= 0 returns every match. It is read-only: the recovery command
// reports these candidates first and only mutates them on --apply.
func (s *Store) ListStuckRunningParseJobs(cutoff time.Time, limit int) ([]ParseJobRecord, error) {
	query := `
		SELECT id, trace_id, status, priority, attempts, last_error, created_at, updated_at
		FROM parse_jobs
		WHERE status = 'running' AND updated_at < ?
		ORDER BY updated_at ASC, id ASC
	`
	args := []any{cutoff}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanParseJobs(rows)
}

// ListStuckRunningAnalysisJobs lists running analysis rows older than cutoff,
// oldest first. limit <= 0 returns every match. It is read-only.
func (s *Store) ListStuckRunningAnalysisJobs(cutoff time.Time, limit int) ([]AnalysisJobRecord, error) {
	query := `
		SELECT id, job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error,
			attempts, created_at, updated_at, started_at, finished_at
		FROM analysis_jobs
		WHERE status = 'running' AND updated_at < ?
		ORDER BY updated_at ASC, id ASC
	`
	args := []any{cutoff}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAnalysisJobs(rows)
}

// RequeueStuckParseJob is the operator's explicit "retry" for one running
// parse row that is still older than before. The guard (status = running AND
// updated_at < before) means a row that finished or was restarted after the
// candidate list was read is left untouched.
//
// The reset is a fresh generation: status queued, attempts 0, last_error
// cleared and updated_at advanced, matching what EnqueueParseJobsInLane does
// for a non-running row. That both restores the retry budget and gives the
// relay a new generation to announce. A stale worker whose attempts token is
// no longer current cannot match its status/attempts guard; as with every
// manual recovery, the operator should only requeue a row whose previous
// delivery is gone (mark it failed instead when unsure).
//
// When a dispatcher is attached the queued row is announced directly;
// otherwise the serve relay will publish it on its next scan.
func (s *Store) RequeueStuckParseJob(id int64, before time.Time) (bool, error) {
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = 'queued', attempts = 0, last_error = '', updated_at = ?
		WHERE id = ? AND status = 'running' AND updated_at < ?
	`, now, id, before)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	s.notifyChange(ChangeTraffic)
	if job, getErr := s.getParseJob(id); getErr == nil {
		s.dispatchParseJobs([]ParseJobRecord{job})
	}
	return true, nil
}

// RequeueStuckAnalysisJob is the operator's explicit "retry" for one running
// analysis row that is still older than before.
//
// Unlike a parse requeue, attempts is NOT reset: for analysis jobs it is the
// ownership token checked by every completion/failure/release transition, and
// reusing an old token would let a stale delivery overwrite the new one. It is
// left untouched while status returns to queued and updated_at advances; the
// next StartAnalysisJob increments it, so a previously running worker's token
// can no longer match. finished_at is cleared because a queued row has not
// finished.
func (s *Store) RequeueStuckAnalysisJob(id int64, before time.Time) (bool, error) {
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'queued', finished_at = NULL, updated_at = ?
		WHERE id = ? AND status = 'running' AND updated_at < ?
	`, now, id, before)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	s.notifyChange(ChangeTraffic)
	if job, getErr := s.GetAnalysisJob(id); getErr == nil {
		s.dispatchAnalysisJob(job)
	}
	return true, nil
}

// FailStuckParseJob marks one running parse row that is still older than
// before as failed. The guarded UPDATE leaves a row that completed or was
// restarted after selection alone, and a late worker cannot overwrite the
// failed terminal state. A system event is written for the operator-visible
// failure, matching the worker's own terminal failure path.
func (s *Store) FailStuckParseJob(id int64, before time.Time, reason string) (bool, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "parse job marked failed by operator after running beyond the stuck threshold"
	}
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE parse_jobs
		SET status = 'failed', last_error = ?, updated_at = ?
		WHERE id = ? AND status = 'running' AND updated_at < ?
	`, textPreview(reason, 2000), now, id, before)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	s.notifyChange(ChangeTraffic)
	job, err := s.getParseJob(id)
	if err != nil {
		return true, err
	}
	if _, err := s.UpsertSystemEvent(systemEventForParseFailure(job)); err != nil {
		return true, err
	}
	return true, nil
}

// FailStuckAnalysisJob marks one running analysis row that is still older than
// before as failed, writes the same operator-visible failure system event as
// the worker's failure path, and leaves completed/canceled rows untouched.
func (s *Store) FailStuckAnalysisJob(id int64, before time.Time, reason string) (bool, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "analysis job marked failed by operator after running beyond the stuck threshold"
	}
	now := time.Now().UTC()
	result, err := s.db.Exec(`
		UPDATE analysis_jobs
		SET status = 'failed', last_error = ?, finished_at = ?, updated_at = ?
		WHERE id = ? AND status = 'running' AND updated_at < ?
	`, textPreview(reason, 2000), now, now, id, before)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	s.notifyChange(ChangeTraffic)
	job, err := s.GetAnalysisJob(id)
	if err != nil {
		return true, err
	}
	if _, err := s.UpsertSystemEvent(systemEventForAnalysisJobFailure(job)); err != nil {
		return true, err
	}
	return true, nil
}
