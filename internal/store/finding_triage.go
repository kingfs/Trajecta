// Operator triage of the findings inbox.
//
// trace_findings is derived: the parse worker and a reanalysis delete a trace's
// rows and write them again from the cassette. A status column there would be
// wiped by the next reparse, so the decision lives in finding_triage, keyed by
// the fingerprint the read path already groups findings by.
//
// The table deliberately has no foreign key. A fingerprint whose findings are
// gone - the trace was deleted, the cassette changed, the detector no longer
// fires - keeps its row, because the operator's decision is about the issue, not
// about one proof of it, and a later reparse that re-creates the same group
// picks the decision up again.
package store

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// FindingTriageStatus is the closed set of states the table stores. `open` is
// not one of them: it is the write-side command that deletes a row, so it never
// reaches a column.
type FindingTriageStatus string

const (
	// FindingTriageRead means the operator has seen the issue.
	FindingTriageRead FindingTriageStatus = "read"
	// FindingTriageIgnored means the operator decided it needs no action.
	FindingTriageIgnored FindingTriageStatus = "ignored"
	// FindingTriageSuppressed means the operator decided the detection itself
	// is a false positive for this group.
	FindingTriageSuppressed FindingTriageStatus = "suppressed"
)

// Valid reports whether the status is one this table stores.
func (s FindingTriageStatus) Valid() bool {
	switch s {
	case FindingTriageRead, FindingTriageIgnored, FindingTriageSuppressed:
		return true
	default:
		return false
	}
}

// FindingTriage is the operator state of one finding group.
type FindingTriage struct {
	Fingerprint string
	Status      FindingTriageStatus
	Note        string
	// Actor is the username that last wrote the decision, for display.
	Actor     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ErrFindingTriageStatus is returned when a status outside the stored set is
// handed to SaveFindingTriage.
var ErrFindingTriageStatus = errors.New("finding triage: unsupported status")

// FindingTriageFingerprint derives the opaque id of one finding group from the
// key the read path groups by (internal/monitor.findingGroupKey). Reusing that
// key, rather than naming the fields again here, is what keeps one definition of
// "the same issue": the fingerprint changes exactly when the grouping does.
//
// The key already carries the keyed match hash, and this hash is keyed again
// under the local secret, so the stored id can neither be reversed nor
// enumerated for a low-entropy matched value. The consequence of that keying is
// the same as for trace_findings.match_hash: a local-key rotation moves every
// fingerprint, and the rows written under the old key are kept (an operator
// decision is not ours to delete) but no longer match a re-derived group.
func (s *Store) FindingTriageFingerprint(groupKey string) string {
	if groupKey == "" {
		return ""
	}
	return hex.EncodeToString(s.keyedDigest(findingTriageFingerprintDomain, []byte(groupKey)))[:32]
}

const findingTriageFingerprintDomain = "findings/triage/v1"

// ListFindingTriage loads the state of the given fingerprints in one query per
// parameter-bounded chunk, so a page of findings costs one read, not one per
// item. Unknown fingerprints are simply absent from the map.
func (s *Store) ListFindingTriage(fingerprints []string) (map[string]FindingTriage, error) {
	items := dedupeNonEmptyStrings(fingerprints)
	out := make(map[string]FindingTriage, len(items))
	for _, chunk := range chunkStrings(items, storeSQLParamChunk) {
		rows, err := s.db.Query(`
			SELECT fingerprint, status, note, actor, created_at, updated_at
			FROM finding_triage
			WHERE fingerprint IN (`+placeholders(len(chunk))+`)`, stringArgs(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var item FindingTriage
			var status string
			var createdAt, updatedAt any
			if err := rows.Scan(&item.Fingerprint, &status, &item.Note, &item.Actor, &createdAt, &updatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			item.Status = FindingTriageStatus(status)
			if item.CreatedAt, err = timeParseValue(createdAt); err != nil {
				rows.Close()
				return nil, err
			}
			if item.UpdatedAt, err = timeParseValue(updatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			out[item.Fingerprint] = item
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SaveFindingTriage applies one status to every given fingerprint and reports
// how many fingerprints were written. A nil note leaves an existing note alone;
// a non-nil note replaces it, which is also how an operator clears one.
//
// Repeating the same call is idempotent in content: the status and note end up
// the same, and only updated_at moves to the time of the last call.
func (s *Store) SaveFindingTriage(fingerprints []string, status FindingTriageStatus, note *string, actor string) (int, error) {
	if !status.Valid() {
		return 0, fmt.Errorf("%w: %q", ErrFindingTriageStatus, status)
	}
	items := dedupeNonEmptyStrings(fingerprints)
	if len(items) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	actor = strings.TrimSpace(actor)
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	// Keep the stored note on a status-only action (mark read, ignore): it must
	// not silently erase the explanation an operator wrote earlier.
	updateClause := `status = excluded.status, actor = excluded.actor, updated_at = excluded.updated_at`
	if note != nil {
		updateClause += `, note = excluded.note`
	}
	insert := `
		INSERT INTO finding_triage (fingerprint, status, note, actor, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (fingerprint) DO UPDATE SET ` + updateClause
	for _, fingerprint := range items {
		noteValue := ""
		if note != nil {
			noteValue = *note
		}
		if _, err := s.execTx(tx, insert, fingerprint, string(status), noteValue, actor, now, now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	// Findings are part of the traffic topic the realtime socket fans out, so
	// other open tabs refetch their inbox instead of keeping stale state.
	s.notifyChange(ChangeTraffic)
	return len(items), nil
}

// DeleteFindingTriage clears the decisions for the given fingerprints and
// reports how many rows were removed. A fingerprint with no row is not an
// error; clearing twice is therefore safe.
func (s *Store) DeleteFindingTriage(fingerprints []string) (int, error) {
	items := dedupeNonEmptyStrings(fingerprints)
	if len(items) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var removed int64
	for _, chunk := range chunkStrings(items, storeSQLParamChunk) {
		res, err := s.execTx(tx, `DELETE FROM finding_triage WHERE fingerprint IN (`+placeholders(len(chunk))+`)`, stringArgs(chunk)...)
		if err != nil {
			return 0, err
		}
		if n, err := res.RowsAffected(); err == nil {
			removed += n
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if removed > 0 {
		s.notifyChange(ChangeTraffic)
	}
	return int(removed), nil
}

// ensureFindingTriageSchema creates the operator table for the Postgres startup
// path, matching the checked-in migration. SQLite gets the same table from
// sqliteSchemaStatements; both are idempotent so an existing database upgrades
// in place.
func (s *Store) ensureFindingTriageSchema() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS "finding_triage" (
		"fingerprint" character varying NOT NULL,
		"status" character varying NOT NULL DEFAULT 'read',
		"note" text NOT NULL DEFAULT '',
		"actor" character varying NOT NULL DEFAULT '',
		"created_at" timestamptz NOT NULL,
		"updated_at" timestamptz NOT NULL,
		PRIMARY KEY ("fingerprint")
	)`)
	if err != nil {
		return fmt.Errorf("ensure finding triage schema: %w", err)
	}
	return nil
}
