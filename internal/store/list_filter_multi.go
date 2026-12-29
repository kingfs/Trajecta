package store

import (
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/kingfs/Trajecta/ent/dao/predicate"
	"github.com/kingfs/Trajecta/ent/dao/tracelog"
)

// validObservationFilterStatuses is the closed vocabulary the list filter
// accepts for observation statuses. An unknown value is ignored, matching the
// historical single-value behaviour.
var validObservationFilterStatuses = map[string]struct{}{
	"unparsed":    {},
	"parsed":      {},
	"failed":      {},
	"queued":      {},
	"running":     {},
	"unsupported": {},
}

// normalizedFilterValues trims, drops empty entries and deduplicates a
// multi-value list filter case-insensitively. The first spelling is kept; the
// predicates compare case-insensitively regardless.
func normalizedFilterValues(values []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
	}
	return out
}

// normalizedObservationFilterStatuses merges the legacy single observation
// status with the multi-value list, keeping only the closed vocabulary and
// deduplicating case-insensitively.
func normalizedObservationFilterStatuses(filter ListFilter) []string {
	raw := make([]string, 0, len(filter.ObservationStatuses)+1)
	raw = append(raw, filter.ObservationStatuses...)
	if status := strings.TrimSpace(filter.ObservationStatus); status != "" {
		raw = append(raw, status)
	}
	var out []string
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		status := strings.ToLower(strings.TrimSpace(value))
		if _, ok := validObservationFilterStatuses[status]; !ok {
			continue
		}
		if _, ok := seen[status]; ok {
			continue
		}
		seen[status] = struct{}{}
		out = append(out, status)
	}
	return out
}

// lowerEqualsAnyPredicate matches one column against any of values with a
// case-insensitive exact comparison. values must be non-empty.
func lowerEqualsAnyPredicate(column string, values []string) predicate.TraceLog {
	return predicate.TraceLog(func(s *sql.Selector) {
		qualified := s.C(column)
		preds := make([]*sql.Predicate, 0, len(values))
		for _, value := range values {
			v := value
			preds = append(preds, sql.P(func(b *sql.Builder) {
				b.WriteString("LOWER(").WriteString(qualified).WriteString(") = LOWER(").Arg(v).WriteString(")")
			}))
		}
		s.Where(sql.Or(preds...))
	})
}

// channelFilterPredicate matches a channel id against channel_id or the
// legacy selected_upstream_id value / "<channel>:" prefix. values must be
// non-empty and normalized.
func channelFilterPredicate(values []string) predicate.TraceLog {
	return predicate.TraceLog(func(s *sql.Selector) {
		channelColumn := s.C(tracelog.FieldChannelID)
		upstreamColumn := s.C(tracelog.FieldSelectedUpstreamID)
		preds := make([]*sql.Predicate, 0, len(values))
		for _, value := range values {
			v := value
			pattern := escapeLike(v) + ":%"
			preds = append(preds, sql.P(func(b *sql.Builder) {
				b.WriteString("(LOWER(").WriteString(channelColumn).WriteString(") = LOWER(").Arg(v).
					WriteString(") OR LOWER(").WriteString(upstreamColumn).WriteString(") = LOWER(").Arg(v).
					WriteString(") OR LOWER(").WriteString(upstreamColumn).WriteString(") LIKE LOWER(").Arg(pattern).
					WriteString(") ESCAPE '\\')")
			}))
		}
		s.Where(sql.Or(preds...))
	})
}

// observationStatusPredicate matches traces carrying any of statuses. Each
// status keeps the same definition the single-value filter had: "unparsed"
// means no trace_observations row, while the others match a trace_observations
// or parse_jobs row with that status.
func observationStatusPredicate(statuses []string) predicate.TraceLog {
	return predicate.TraceLog(func(s *sql.Selector) {
		traceColumn := s.C(tracelog.FieldTraceID)
		preds := make([]*sql.Predicate, 0, len(statuses)*2)
		for _, status := range statuses {
			if status == "unparsed" {
				obs := sql.Table("trace_observations")
				sub := sql.Select(obs.C("trace_id")).From(obs).Where(sql.ColumnsEQ(obs.C("trace_id"), traceColumn))
				preds = append(preds, sql.NotExists(sub))
				continue
			}
			obs := sql.Table("trace_observations")
			obsSub := sql.Select(obs.C("trace_id")).From(obs).Where(sql.And(
				sql.ColumnsEQ(obs.C("trace_id"), traceColumn),
				sql.EQ(obs.C("status"), status),
			))
			job := sql.Table("parse_jobs")
			jobSub := sql.Select(job.C("trace_id")).From(job).Where(sql.And(
				sql.ColumnsEQ(job.C("trace_id"), traceColumn),
				sql.EQ(job.C("status"), status),
			))
			preds = append(preds, sql.Exists(obsSub), sql.Exists(jobSub))
		}
		s.Where(sql.Or(preds...))
	})
}

// lowerEqualsAnyClause is the raw-SQL counterpart of lowerEqualsAnyPredicate.
// values must be non-empty and normalized.
func lowerEqualsAnyClause(column string, values []string) (string, []any) {
	parts := make([]string, 0, len(values))
	args := make([]any, 0, len(values))
	for _, value := range values {
		parts = append(parts, `LOWER(`+column+`) = LOWER(?)`)
		args = append(args, value)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// channelFilterClause is the raw-SQL counterpart of channelFilterPredicate.
func channelFilterClause(column func(string) string, values []string) (string, []any) {
	channelColumn := column("channel_id")
	upstreamColumn := column("selected_upstream_id")
	parts := make([]string, 0, len(values))
	args := make([]any, 0, len(values)*3)
	for _, value := range values {
		parts = append(parts, `(LOWER(`+channelColumn+`) = LOWER(?) OR LOWER(`+upstreamColumn+`) = LOWER(?) OR LOWER(`+upstreamColumn+`) LIKE LOWER(?) ESCAPE '\')`)
		args = append(args, value, value, escapeLike(value)+":%")
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// observationFilterClause is the raw-SQL counterpart of
// observationStatusPredicate.
func observationFilterClause(statuses []string, traceColumn string) (string, []any) {
	parts := make([]string, 0, len(statuses))
	args := make([]any, 0, len(statuses)*2)
	for _, status := range statuses {
		if status == "unparsed" {
			parts = append(parts, `NOT EXISTS (SELECT 1 FROM trace_observations o WHERE o.trace_id = `+traceColumn+`)`)
			continue
		}
		parts = append(parts, `(EXISTS (SELECT 1 FROM trace_observations o WHERE o.trace_id = `+traceColumn+` AND o.status = ?) OR EXISTS (SELECT 1 FROM parse_jobs p WHERE p.trace_id = `+traceColumn+` AND p.status = ?))`)
		args = append(args, status, status)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}
