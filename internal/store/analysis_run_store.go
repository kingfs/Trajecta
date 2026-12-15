// Analysis run persistence and reads, moved verbatim from store.go.

package store

import (
	"errors"
	"strings"
	"time"
)

type AnalysisRunRecord struct {
	ID              int64
	TraceID         string
	SessionID       string
	Kind            string
	Analyzer        string
	AnalyzerVersion string
	Model           string
	InputRef        string
	OutputJSON      string
	Status          string
	CreatedAt       time.Time
}

func (s *Store) SaveAnalysisRun(run AnalysisRunRecord) (int64, error) {
	s.notifyChange(ChangeTraffic)
	if strings.TrimSpace(run.Kind) == "" {
		return 0, errors.New("save analysis run: kind is required")
	}
	if strings.TrimSpace(run.Analyzer) == "" {
		return 0, errors.New("save analysis run: analyzer is required")
	}
	if strings.TrimSpace(run.Status) == "" {
		run.Status = "completed"
	}
	if run.CreatedAt.IsZero() {
		run.CreatedAt = time.Now().UTC()
	}
	if s.driver == "postgres" {
		var id int64
		err := s.db.QueryRow(`
			INSERT INTO analysis_runs (
				trace_id, session_id, kind, analyzer, analyzer_version, model, input_ref, output_json, status, created_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			RETURNING id
		`, run.TraceID, run.SessionID, run.Kind, run.Analyzer, run.AnalyzerVersion, run.Model, run.InputRef, run.OutputJSON, run.Status, run.CreatedAt).Scan(&id)
		if err != nil {
			return 0, err
		}
		run.ID = id
		if isAnalysisRunFailure(run.Status) {
			if _, err := s.UpsertSystemEvent(systemEventForAnalysisFailure(run)); err != nil {
				return 0, err
			}
		}
		return id, nil
	}
	result, err := s.db.Exec(`
		INSERT INTO analysis_runs (
			trace_id, session_id, kind, analyzer, analyzer_version, model, input_ref, output_json, status, created_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, run.TraceID, run.SessionID, run.Kind, run.Analyzer, run.AnalyzerVersion, run.Model, run.InputRef, run.OutputJSON, run.Status, run.CreatedAt)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	run.ID = id
	if isAnalysisRunFailure(run.Status) {
		if _, err := s.UpsertSystemEvent(systemEventForAnalysisFailure(run)); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (s *Store) ListAnalysisRuns(sessionID string, traceID string, kind string, limit int) ([]AnalysisRunRecord, error) {
	if limit <= 0 {
		limit = 20
	}
	query := `
		SELECT id, trace_id, session_id, kind, analyzer, analyzer_version, model, input_ref, output_json, status, created_at
		FROM analysis_runs
		WHERE 1 = 1
	`
	var args []any
	if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
		query += ` AND session_id = ?`
		args = append(args, sessionID)
	}
	if traceID = strings.TrimSpace(traceID); traceID != "" {
		query += ` AND trace_id = ?`
		args = append(args, traceID)
	}
	if kind = strings.TrimSpace(kind); kind != "" {
		query += ` AND kind = ?`
		args = append(args, kind)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AnalysisRunRecord
	for rows.Next() {
		var run AnalysisRunRecord
		var createdAt any
		if err := rows.Scan(&run.ID, &run.TraceID, &run.SessionID, &run.Kind, &run.Analyzer, &run.AnalyzerVersion,
			&run.Model, &run.InputRef, &run.OutputJSON, &run.Status, &createdAt); err != nil {
			return nil, err
		}
		if run.CreatedAt, err = timeParseValue(createdAt); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

func isAnalysisRunFailure(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "completed", "success":
		return false
	default:
		return true
	}
}
