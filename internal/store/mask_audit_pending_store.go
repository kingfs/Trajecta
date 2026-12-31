package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// DefaultMaskAuditPendingBatchSize is how many pending rows one worker pass
	// claims. It bounds the transaction and the memory of the retry path; the
	// pending table itself is the durable ledger and keeps growing only with
	// unmasked traffic.
	DefaultMaskAuditPendingBatchSize = 64

	// maskAuditPendingRetryBase and maskAuditPendingRetryMax bound the retry
	// pace of a failed batch: exponential from 2s up to one attempt per five
	// minutes. Rows are never dropped by the worker, so a database that is down
	// for longer than the first backoff still receives the audit once it is
	// reachable again; the cap keeps a permanently bad row from being hammered.
	maskAuditPendingRetryBase = 2 * time.Second
	maskAuditPendingRetryMax  = 5 * time.Minute
	maskAuditPendingErrorMax  = 512
)

// CredentialMaskAuditApplyResult reports what one batch write did. It is
// returned by ApplyCredentialMaskAuditRecords and by the pending-row pass so
// the recorder can expose batch counts and duplicates as metrics.
type CredentialMaskAuditApplyResult struct {
	Written        int `json:"written"`
	Duplicates     int `json:"duplicates"`
	PendingCleared int `json:"pending_cleared"`
}

// MaskAuditPendingResult reports one ProcessMaskAuditPending pass.
type MaskAuditPendingResult struct {
	Selected   int `json:"selected"`
	Records    int `json:"records"`
	Traces     int `json:"traces"`
	Written    int `json:"written"`
	Duplicates int `json:"duplicates"`
	Cleared    int `json:"cleared"`
	Failed     int `json:"failed"`
}

// prepareCredentialMaskAuditRecords filters and fills the fields a write path
// needs. Empty originals are skipped: only the request that actually rendered a
// stand-in can write an audit row, and a re-index of a cassette carries no
// value pair. traceID, when non-empty, wins over the record's own trace id so a
// freshly indexed cassette is always keyed by the id it just received.
func prepareCredentialMaskAuditRecords(records []CredentialMaskAuditRecord, traceID string, defaultDetectedAt time.Time) []CredentialMaskAuditRecord {
	prepared := make([]CredentialMaskAuditRecord, 0, len(records))
	for _, record := range records {
		record.TraceID = strings.TrimSpace(record.TraceID)
		if traceID != "" {
			record.TraceID = traceID
		}
		if record.Original == "" || record.TraceID == "" {
			continue
		}
		if record.DetectedAt.IsZero() {
			if !defaultDetectedAt.IsZero() {
				record.DetectedAt = defaultDetectedAt.UTC()
			} else {
				record.DetectedAt = time.Now().UTC()
			}
		}
		prepared = append(prepared, record)
	}
	return prepared
}

type credentialMaskAuditNotification struct {
	traceID string
	rule    string
	record  CredentialMaskAuditRecord
}

// applyCredentialMaskAuditRecordsTx is the single transaction writer behind
// every final credential_mask_audits write.
//
// With pendingAware=true the caller is settling durable pending rows (the
// mask.audit event consumer, its in-process fallback, or the pending worker).
// A record whose pending row is still present is claimed by deleting it inside
// this transaction; a record whose pending row is already gone is only written
// when its final row is missing (historical event backlog). If the final row
// already exists the record is a duplicate delivery and is skipped entirely -
// that is what keeps a redelivered mask.audit event from inflating
// system_events.occurrence_count or updating a row with stale metadata.
//
// With pendingAware=false the caller is a direct store API caller (tests,
// maintenance helpers) and the historical upsert semantics are preserved: a
// second write updates the row in place. Any matching pending row is still
// cleared so a manual write cannot be overwritten later by the worker.
//
// The caller owns the transaction and notifies returned events after commit.
func (s *Store) applyCredentialMaskAuditRecordsTx(tx *sql.Tx, prepared []CredentialMaskAuditRecord, pendingAware bool) (credentialMaskAuditApplyOutcome, error) {
	var outcome credentialMaskAuditApplyOutcome
	notified := make([]credentialMaskAuditNotification, 0, len(prepared))
	notifiedIndex := make(map[string]int, len(prepared))

	for _, record := range prepared {
		del, err := s.execTx(tx, `DELETE FROM credential_mask_audit_pending WHERE trace_id = ? AND event_index = ?`,
			record.TraceID, record.EventIndex)
		if err != nil {
			return outcome, fmt.Errorf("claim pending mask audit %s/%d: %w", record.TraceID, record.EventIndex, err)
		}
		cleared, _ := del.RowsAffected()
		if cleared > 0 {
			outcome.PendingCleared += int(cleared)
		}
		if pendingAware && cleared == 0 {
			var exists int
			err := s.queryRowTx(tx, `SELECT 1 FROM credential_mask_audits WHERE trace_id = ? AND event_index = ?`,
				record.TraceID, record.EventIndex).Scan(&exists)
			switch {
			case err == nil:
				outcome.Duplicates++
				continue
			case !errors.Is(err, sql.ErrNoRows):
				return outcome, fmt.Errorf("check credential mask audit %s/%d: %w", record.TraceID, record.EventIndex, err)
			}
		}

		original, err := s.encryptMaskAuditValue(record.Original)
		if err != nil {
			return outcome, fmt.Errorf("encrypt masked credential: %w", err)
		}
		standIn, err := s.encryptMaskAuditValue(record.StandIn)
		if err != nil {
			return outcome, fmt.Errorf("encrypt credential stand-in: %w", err)
		}
		mode := s.SecretStorageMode()
		// Through execTx rather than tx.Exec: the rebinding that turns "?" into
		// "$n" for lib/pq lives on the store, and a bare *sql.Tx from Begin does
		// not carry it, so a "?" statement run directly on the transaction reaches
		// Postgres as-is and fails to parse.
		if _, err := s.execTx(tx, `
			INSERT INTO credential_mask_audits (
				id, trace_id, event_index, rule, vendor, kind, confidence, score, reasons,
				start_offset, end_offset, value_length, original_value, stand_in_value,
				storage_mode, detected_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (trace_id, event_index) DO UPDATE SET
				rule = excluded.rule,
				vendor = excluded.vendor,
				kind = excluded.kind,
				confidence = excluded.confidence,
				score = excluded.score,
				reasons = excluded.reasons,
				start_offset = excluded.start_offset,
				end_offset = excluded.end_offset,
				value_length = excluded.value_length,
				original_value = excluded.original_value,
				stand_in_value = excluded.stand_in_value,
				storage_mode = excluded.storage_mode,
				detected_at = excluded.detected_at
		`,
			uuid.NewString(),
			record.TraceID,
			record.EventIndex,
			record.Rule,
			record.Vendor,
			record.Kind,
			record.Confidence,
			record.Score,
			record.Reasons,
			record.Start,
			record.End,
			len(record.Original),
			original,
			standIn,
			mode,
			record.DetectedAt.UTC(),
			time.Now().UTC(),
		); err != nil {
			return outcome, fmt.Errorf("store credential mask audit: %w", err)
		}
		outcome.Written++
		// One event per (trace, rule), not per value: the values are in the table
		// above, and a fingerprint that carried the trace would add a system_events
		// row for every trace that ever contained a credential.
		key := record.TraceID + "\x00" + record.Rule
		if _, ok := notifiedIndex[key]; !ok {
			notifiedIndex[key] = len(notified)
			notified = append(notified, credentialMaskAuditNotification{traceID: record.TraceID, rule: record.Rule, record: record})
		}
	}
	// The notification is written in the same transaction as the rows it
	// announces. If the event insert fails, the audit rows roll back with it and
	// the caller can retry the batch; committing the rows first is what allowed a
	// transient system_events failure to leave a trace that shows a masking in its
	// audit tab while the event feed knows nothing about it.
	for _, item := range notified {
		event, err := s.persistSystemEvent(systemEventForCredentialMasked(item.rule, item.record), tx)
		if err != nil {
			return outcome, fmt.Errorf("store credential mask event: %w", err)
		}
		// A trace that was already acknowledged (or re-indexed) keeps its
		// occurrence state even though the notification row itself is one per rule.
		if err := s.syncCredentialMaskEventRowTx(tx, item.traceID, item.rule); err != nil {
			return outcome, fmt.Errorf("sync credential mask event: %w", err)
		}
		event, err = s.getSystemEventTx(tx, `fingerprint = ?`, event.Fingerprint)
		if err != nil {
			return outcome, fmt.Errorf("read credential mask event: %w", err)
		}
		outcome.events = append(outcome.events, event)
	}
	return outcome, nil
}

type credentialMaskAuditApplyOutcome struct {
	CredentialMaskAuditApplyResult
	events []SystemEvent
}

// ApplyCredentialMaskAuditRecords settles records that may have been queued in
// the durable pending ledger (or arrived from a historical event with no pending
// row). It is idempotent for duplicate deliveries: a record whose pending row is
// gone and whose final row already exists is skipped without touching
// system_events.
func (s *Store) ApplyCredentialMaskAuditRecords(records []CredentialMaskAuditRecord) (CredentialMaskAuditApplyResult, error) {
	prepared := prepareCredentialMaskAuditRecords(records, "", time.Time{})
	if s == nil || len(prepared) == 0 {
		return CredentialMaskAuditApplyResult{}, nil
	}
	outcome, err := s.writeCredentialMaskAuditRecords(prepared, true)
	return outcome.CredentialMaskAuditApplyResult, err
}

// writeCredentialMaskAuditRecords commits one batch and announces its events
// after the commit.
func (s *Store) writeCredentialMaskAuditRecords(prepared []CredentialMaskAuditRecord, pendingAware bool) (credentialMaskAuditApplyOutcome, error) {
	outcome, err := func() (credentialMaskAuditApplyOutcome, error) {
		tx, err := s.db.Begin()
		if err != nil {
			return credentialMaskAuditApplyOutcome{}, err
		}
		defer func() { _ = tx.Rollback() }()
		applied, err := s.applyCredentialMaskAuditRecordsTx(tx, prepared, pendingAware)
		if err != nil {
			return credentialMaskAuditApplyOutcome{}, err
		}
		if err := tx.Commit(); err != nil {
			return credentialMaskAuditApplyOutcome{}, err
		}
		return applied, nil
	}()
	if err != nil {
		return credentialMaskAuditApplyOutcome{}, err
	}
	// Subscribers are told only after the commit: a refetch they trigger has to
	// see both the event and the audit row it points at.
	for _, event := range outcome.events {
		s.notifySystemEventChanged(event)
	}
	return outcome, nil
}

type pendingMaskAuditRow struct {
	traceID    string
	eventIndex int
	attempts   int
	record     CredentialMaskAuditRecord
	raw        string
	rawStandIn string
	storage    string
}

// MaskAuditPendingCount returns how many pending mask-audit rows the durable
// ledger currently holds (failed and not-yet-due rows included).
func (s *Store) MaskAuditPendingCount() (int, error) {
	if s == nil {
		return 0, nil
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM credential_mask_audit_pending`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// MaskAuditPendingBackoff exposes the retry pace for tests and documentation.
func MaskAuditPendingBackoff(attempts int) time.Duration {
	if attempts <= 1 {
		return maskAuditPendingRetryBase
	}
	delay := maskAuditPendingRetryBase
	for i := 1; i < attempts; i++ {
		delay *= 2
		if delay >= maskAuditPendingRetryMax {
			return maskAuditPendingRetryMax
		}
	}
	return delay
}

// ProcessMaskAuditPending moves up to limit due pending rows into the final
// credential_mask_audits table and their system events in one transaction.
//
// The pass is single-instance safe without a lock: claiming a row deletes its
// pending row inside the final write transaction, and the event consumer and
// this worker both use the same idempotent claim. A batch failure leaves every
// pending row in place (the transaction rolls back) and schedules a retry with
// capped exponential backoff. A row whose sealed value cannot be opened is
// skipped for this pass and scheduled for retry on its own without blocking the
// rest of the batch. Nothing is ever deleted from the pending ledger without a
// successful commit of the final rows.
func (s *Store) ProcessMaskAuditPending(now time.Time, limit int) (MaskAuditPendingResult, error) {
	var result MaskAuditPendingResult
	if s == nil {
		return result, nil
	}
	if limit <= 0 {
		limit = DefaultMaskAuditPendingBatchSize
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	rows, err := s.listMaskAuditPendingDue(now, limit)
	if err != nil {
		return result, err
	}
	result.Selected = len(rows)
	if len(rows) == 0 {
		return result, nil
	}

	records := make([]CredentialMaskAuditRecord, 0, len(rows))
	decoded := make([]bool, len(rows))
	failures := make([]pendingMaskAuditFailure, 0)
	for i, row := range rows {
		record, err := s.decodeMaskAuditPendingRow(row)
		if err != nil {
			failures = append(failures, pendingMaskAuditFailure{row: row, cause: err})
			result.Failed++
			continue
		}
		records = append(records, record)
		decoded[i] = true
	}

	var batchErr error
	if len(records) > 0 {
		result.Records = len(records)
		result.Traces = countMaskAuditRecordTraces(records)
		applied, err := s.ApplyCredentialMaskAuditRecords(records)
		if err != nil {
			batchErr = err
			for i, row := range rows {
				if decoded[i] {
					failures = append(failures, pendingMaskAuditFailure{row: row, cause: err})
				}
			}
			result.Failed += len(records)
		} else {
			result.Written = applied.Written
			result.Duplicates = applied.Duplicates
			result.Cleared = applied.PendingCleared
		}
	}

	if len(failures) > 0 {
		if retryErr := s.scheduleMaskAuditPendingRetries(failures, now); retryErr != nil {
			if batchErr != nil {
				return result, errors.Join(batchErr, fmt.Errorf("schedule mask audit retry: %w", retryErr))
			}
			return result, fmt.Errorf("schedule mask audit retry: %w", retryErr)
		}
	}
	if batchErr != nil {
		return result, batchErr
	}
	return result, nil
}

type pendingMaskAuditFailure struct {
	row   pendingMaskAuditRow
	cause error
}

func (s *Store) listMaskAuditPendingDue(now time.Time, limit int) ([]pendingMaskAuditRow, error) {
	rows, err := s.db.Query(`
		SELECT trace_id, event_index, rule, vendor, kind, confidence, score, reasons,
			start_offset, end_offset, original_value, stand_in_value,
			storage_mode, detected_at, created_at, attempts, next_attempt_at
		FROM credential_mask_audit_pending
		WHERE next_attempt_at IS NULL OR next_attempt_at <= ?
		ORDER BY created_at ASC, trace_id ASC, event_index ASC
		LIMIT ?
	`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]pendingMaskAuditRow, 0, limit)
	for rows.Next() {
		var (
			row         pendingMaskAuditRow
			detectedAt  any
			createdAt   any
			nextAttempt any
		)
		if err := rows.Scan(
			&row.traceID, &row.eventIndex, &row.record.Rule, &row.record.Vendor, &row.record.Kind,
			&row.record.Confidence, &row.record.Score, &row.record.Reasons,
			&row.record.Start, &row.record.End,
			&row.raw, &row.rawStandIn, &row.storage, &detectedAt, &createdAt,
			&row.attempts, &nextAttempt,
		); err != nil {
			return nil, err
		}
		if row.record.DetectedAt, err = timeParseValue(detectedAt); err != nil {
			return nil, fmt.Errorf("parse pending mask audit detected_at: %w", err)
		}
		if _, err := timeParseValue(createdAt); err != nil {
			return nil, fmt.Errorf("parse pending mask audit created_at: %w", err)
		}
		if _, err := timeParseNullableValue(nextAttempt); err != nil {
			return nil, fmt.Errorf("parse pending mask audit next_attempt_at: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) decodeMaskAuditPendingRow(row pendingMaskAuditRow) (CredentialMaskAuditRecord, error) {
	original := row.raw
	standIn := row.rawStandIn
	if row.storage == "encrypted-local" {
		var err error
		original, err = s.decryptMaskAuditValue(row.raw)
		if err != nil {
			return CredentialMaskAuditRecord{}, fmt.Errorf("unseal pending mask audit original: %w", err)
		}
		standIn, err = s.decryptMaskAuditValue(row.rawStandIn)
		if err != nil {
			return CredentialMaskAuditRecord{}, fmt.Errorf("unseal pending mask audit stand-in: %w", err)
		}
	}
	record := row.record
	record.TraceID = row.traceID
	record.EventIndex = row.eventIndex
	record.Original = original
	record.StandIn = standIn
	return record, nil
}

func (s *Store) scheduleMaskAuditPendingRetries(failures []pendingMaskAuditFailure, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, failure := range failures {
		attempts := failure.row.attempts + 1
		nextAttempt := now.Add(MaskAuditPendingBackoff(attempts))
		message := ""
		if failure.cause != nil {
			message = truncateDBText(failure.cause.Error(), maskAuditPendingErrorMax)
		}
		if _, err := s.execTx(tx, `
			UPDATE credential_mask_audit_pending
			SET attempts = ?, next_attempt_at = ?, last_error = ?
			WHERE trace_id = ? AND event_index = ?
		`, attempts, nextAttempt, message, failure.row.traceID, failure.row.eventIndex); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func countMaskAuditRecordTraces(records []CredentialMaskAuditRecord) int {
	seen := make(map[string]struct{}, len(records))
	for _, record := range records {
		seen[record.TraceID] = struct{}{}
	}
	return len(seen)
}

func truncateDBText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}

// insertMaskAuditPendingTx records the durable pending rows in the same
// transaction that writes the trace index. A duplicate (trace_id,event_index)
// keeps the first row; a re-index of an already-indexed cassette carries no
// value pair in the prelude, so it never reaches this path.
func (s *Store) insertMaskAuditPendingTx(tx *sql.Tx, traceID string, defaultDetectedAt time.Time, records []CredentialMaskAuditRecord) error {
	prepared := prepareCredentialMaskAuditRecords(records, traceID, defaultDetectedAt)
	if len(prepared) == 0 {
		return nil
	}
	mode := s.SecretStorageMode()
	now := time.Now().UTC()
	for _, record := range prepared {
		original, err := s.encryptMaskAuditValue(record.Original)
		if err != nil {
			return fmt.Errorf("encrypt pending masked credential: %w", err)
		}
		standIn, err := s.encryptMaskAuditValue(record.StandIn)
		if err != nil {
			return fmt.Errorf("encrypt pending credential stand-in: %w", err)
		}
		if _, err := s.execTx(tx, `
			INSERT INTO credential_mask_audit_pending (
				trace_id, event_index, rule, vendor, kind, confidence, score, reasons,
				start_offset, end_offset, value_length, original_value, stand_in_value,
				storage_mode, detected_at, created_at, attempts, next_attempt_at, last_error
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, NULL, '')
			ON CONFLICT (trace_id, event_index) DO NOTHING
		`,
			record.TraceID,
			record.EventIndex,
			record.Rule,
			record.Vendor,
			record.Kind,
			record.Confidence,
			record.Score,
			record.Reasons,
			record.Start,
			record.End,
			len(record.Original),
			original,
			standIn,
			mode,
			record.DetectedAt.UTC(),
			now,
		); err != nil {
			return fmt.Errorf("store pending credential mask audit: %w", err)
		}
	}
	return nil
}
