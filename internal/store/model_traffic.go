package store

import (
	"math"
	"strings"
	"time"
)

// ModelTrafficRecord is the windowed per-model aggregate the model square shows
// next to a model's availability. It is kept apart from UsageSummaryRecord
// because the square asks a narrow question for every configured model - most of
// which have no traffic at all - while the usage summary carries tokens, TTFT
// and trailing rates that cost a second query over the same rows.
//
// AvgDurationMs averages every counted request, not only the successful ones,
// matching the model usage summary the detail page already displays.
type ModelTrafficRecord struct {
	RequestCount   int
	SuccessRequest int
	AvgDurationMs  int64
}

// ListModelTrafficSummaries aggregates the client-visible log rows since the
// given instant into one row per LOWER(model), in a single query for the whole
// window. The model square lists every configured model, so a per-model query
// would scale with the square; the caller looks up the models it renders and
// leaves every other one at the zero value.
//
// The client-visible filter is the one every other aggregate uses: the local
// Responses runtime also indexes the child model exchanges it issues, and
// counting those would report one client request as two.
func (s *Store) ListModelTrafficSummaries(since time.Time) (map[string]ModelTrafficRecord, error) {
	where := []string{
		clientVisibleLogClause(""),
		"model <> ''",
		"LOWER(model) <> 'list_models'",
	}
	var args []any
	if !since.IsZero() {
		where = append(where, "recorded_at >= ?")
		args = append(args, since.UTC().Format(timeLayout))
	}
	rows, err := s.db.Query(`
		SELECT LOWER(model),
			COUNT(*),
			COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 299 THEN 1 ELSE 0 END), 0),
			COALESCE(AVG(duration_ms), 0)
		FROM logs
		WHERE `+strings.Join(where, " AND ")+`
		GROUP BY LOWER(model)
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	summaries := map[string]ModelTrafficRecord{}
	for rows.Next() {
		var (
			model   string
			record  ModelTrafficRecord
			avgTime float64
		)
		if err := rows.Scan(&model, &record.RequestCount, &record.SuccessRequest, &avgTime); err != nil {
			return nil, err
		}
		record.AvgDurationMs = int64(math.Round(avgTime))
		if model = strings.TrimSpace(model); model != "" {
			summaries[model] = record
		}
	}
	return summaries, rows.Err()
}
