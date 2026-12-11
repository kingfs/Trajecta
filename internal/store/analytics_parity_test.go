package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// The two helpers below are the retired per-upstream analytics queries, kept
// verbatim as the parity oracle for the batched reads exercised by these tests
// (upstreamModelCoverageAll / upstreamRecentErrorsAll). They live in test code
// only: production has no per-upstream caller left, and the batched form must
// keep producing exactly what one upstream-scoped query produced, including the
// top-N cut, the tie-breaks and the error-text rendering.

func upstreamModelCoverageForParity(s *Store, upstreamID string, limit int, since time.Time, modelFilter string) ([]string, string, error) {
	if limit <= 0 {
		limit = 5
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	args := append([]any{upstreamID}, whereArgs...)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT LOWER(model) AS model, COUNT(*) AS count
		FROM logs
		WHERE selected_upstream_id = ? AND model <> ''`+whereSQL+`
		GROUP BY LOWER(model)
		ORDER BY count DESC, model ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var models []string
	for rows.Next() {
		var model string
		var count int
		if err := rows.Scan(&model, &count); err != nil {
			return nil, "", err
		}
		models = append(models, model)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var lastModel string
	lastModelArgs := append([]any{upstreamID}, whereArgs...)
	if err := s.db.QueryRow(`
		SELECT LOWER(model)
		FROM logs
		WHERE selected_upstream_id = ? AND model <> ''`+whereSQL+`
		ORDER BY recorded_at DESC, trace_id DESC
		LIMIT 1
	`, lastModelArgs...).Scan(&lastModel); err != nil && err != sql.ErrNoRows {
		return nil, "", err
	}

	return models, lastModel, nil
}

func upstreamRecentErrorsForParity(s *Store, upstreamID string, limit int, since time.Time, modelFilter string) ([]string, error) {
	if limit <= 0 {
		limit = 3
	}
	whereSQL, whereArgs := buildUpstreamAnalyticsWhere(since, modelFilter)
	args := append([]any{upstreamID}, whereArgs...)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT error_text, status_code, endpoint
		FROM logs
		WHERE selected_upstream_id = ?
		  `+whereSQL+`
		  AND (status_code NOT BETWEEN 200 AND 299 OR error_text <> '')
		ORDER BY recorded_at DESC, trace_id DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var (
			errorText  string
			statusCode int
			endpoint   string
		)
		if err := rows.Scan(&errorText, &statusCode, &endpoint); err != nil {
			return nil, err
		}
		switch {
		case strings.TrimSpace(errorText) != "":
			out = append(out, errorText)
		case strings.TrimSpace(endpoint) != "":
			out = append(out, fmt.Sprintf("%s HTTP %d", endpoint, statusCode))
		default:
			out = append(out, fmt.Sprintf("HTTP %d", statusCode))
		}
	}
	return out, rows.Err()
}

// upstreamModelCoverageAll exercises model coverage across upstreams for parity tests and benchmarks.
func (s *Store) upstreamModelCoverageAll(limit int, since time.Time, modelFilter string) (map[string]upstreamModelCoverageRecord, error) {
	return s.upstreamModelCoverageScoped(`selected_upstream_id <> ''`, nil, limit, since, modelFilter)
}

// upstreamRecentErrorsAll computes the recent errors of every upstream in one
// query, ranking the last limit rows of each upstream inside the database.
func (s *Store) upstreamRecentErrorsAll(limit int, since time.Time, modelFilter string) (map[string][]string, error) {
	return s.upstreamRecentErrorsScoped(`selected_upstream_id <> ''`, nil, limit, since, modelFilter)
}

// upstreamRecentFailuresAll computes upstreamRecentFailures for every upstream
// in one query, ranking the last limit rows of each upstream inside the database.
func (s *Store) upstreamRecentFailuresAll(limit int, since time.Time, modelFilter string) (map[string][]UpstreamFailureRecord, error) {
	return s.upstreamRecentFailuresScoped(`selected_upstream_id <> ''`, nil, limit, since, modelFilter)
}
