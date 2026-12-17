// Trace list keyset pagination: the page after a TraceCursor, added next to
// the offset ListPage path so callers can choose either model without changing
// the existing page/page_size contract.

package store

import (
	"entgo.io/ent/dialect/sql"

	"github.com/kingfs/Trajecta/ent/dao/predicate"
	"github.com/kingfs/Trajecta/ent/dao/tracelog"
)

// ListPageAfter returns the trace list page that follows cursor. It is the
// keyset counterpart of ListPage: rows are ordered by recorded_at DESC,
// trace_id DESC and the position is applied as a WHERE predicate, so a deep
// page never scans the rows before it. Total and TotalPages still describe the
// whole filtered set, as they do on the offset path.
func (s *Store) ListPageAfter(pageSize int, filter ListFilter, cursor TraceCursor) (ListPageResult, error) {
	return s.listPageQuery(1, pageSize, filter, true, cursor)
}

// traceKeysetPredicate is the keyset WHERE clause for the trace ordering
// (recorded_at DESC, trace_id DESC): strictly older rows, plus the rows that
// share the cursor timestamp and sort before its trace id.
func traceKeysetPredicate(cursor TraceCursor) predicate.TraceLog {
	// recorded_at is stored as a timeLayout string on SQLite; ent's time
	// parameter is formatted differently by the driver, so compare the canonical
	// string form the column actually holds. Build the expression through the
	// predicate builder rather than sql.ExprP: ExprP writes its SQL verbatim, so
	// the "?" placeholders below would stay unresolved on Postgres (which uses
	// "$n") and the query would fail with a syntax error near OR. Builder.Arg
	// renders the dialect-correct placeholder for both drivers.
	stamp := cursor.RecordedAt.UTC().Format(timeLayout)
	traceID := cursor.TraceID
	return func(selector *sql.Selector) {
		selector.Where(sql.Or(
			sql.P(func(b *sql.Builder) {
				b.Ident(tracelog.FieldRecordedAt).WriteString(" < ").Arg(stamp)
			}),
			sql.And(
				sql.P(func(b *sql.Builder) {
					b.Ident(tracelog.FieldRecordedAt).WriteString(" = ").Arg(stamp)
				}),
				sql.P(func(b *sql.Builder) {
					b.Ident(tracelog.FieldTraceID).WriteString(" < ").Arg(traceID)
				}),
			),
		))
	}
}
