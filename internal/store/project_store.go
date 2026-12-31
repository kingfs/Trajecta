// Project attribution: the project directory a client harness declared about
// itself, indexed per trace and rolled up per session.
//
// This is a derived index over the cassettes, exactly like trace_resources: the
// raw .http file stays the source of truth for what the client said, and the
// rows here only answer "which project was this request/session working in".
// Nothing is inferred from paths a model touched - a project is a root the
// harness named, not a file the model read - so the values are one labelled
// declaration each (see internal/projectid).
//
// Two tables, for the same reason resources has two: trace_projects is the
// per-request fact, and session_projects is the session-level rollup the pages
// aggregate. The rollup is stored rather than computed per page because the
// session list is read on every page load and a per-session "first declaration"
// query is the expensive half of it; it is recomputed from trace_projects
// whenever a trace is (re)parsed, so it cannot drift from the facts it derives.

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ProjectStatus is whether a trace declared a project or only carried a
// declaration-shaped value that was rejected.
type ProjectStatus string

const (
	// ProjectDeclared means a usable project root was extracted.
	ProjectDeclared ProjectStatus = "declared"
	// ProjectRejected means a declaration block was found but produced no
	// usable root. The reason is kept so a harness that changed its prompt
	// format is visible instead of looking like traffic with no declaration.
	ProjectRejected ProjectStatus = "rejected"
)

// ProjectRejectionReasons is the closed vocabulary for
// trace_projects.reason. "unknown" is the migration's landing spot for a
// historical value that matches none of the parser's reasons.
var ProjectRejectionReasons = []string{
	"empty", "placeholder", "relative", "home_relative", "system_root", "unreadable", "unknown",
}

// ProjectRecord is what one trace says about its project, as the extractor
// found it: at most one effective root, or the reason a candidate was rejected.
type ProjectRecord struct {
	Root string
	// RootKey is the comparison form of Root (case-folded Windows paths, POSIX
	// kept verbatim). Two declarations with the same key are one project.
	RootKey string
	Source  string
	// MultipleRoots reports that the request declared more than one distinct
	// root; Root holds the effective (last) one.
	MultipleRoots bool
	// Rejected marks a record with no usable root (Root and RootKey empty).
	Rejected bool
	// Reason is the closed rejection vocabulary (placeholder, relative, ...).
	Reason string
	// Evidence is the rejected value or the block that carried no value.
	Evidence string
}

// Status reports how the record should be stored.
func (r ProjectRecord) Status() ProjectStatus {
	if r.Rejected {
		return ProjectRejected
	}
	return ProjectDeclared
}

// TraceProject is the project index row of one trace.
type TraceProject struct {
	TraceID   string
	SessionID string
	Status    ProjectStatus
	Root      string
	RootKey   string
	Source    string
	Reason    string
	Evidence  string
	// MultipleRoots reports that the request declared more than one root.
	MultipleRoots bool
}

// SessionProject is the project rollup of one session.
type SessionProject struct {
	SessionID string
	// Root/RootKey/Source are the session's first declaration: the project the
	// session started in, which is what "this session belongs to project X"
	// means even if the agent later changed directory.
	Root    string
	RootKey string
	Source  string
	// LatestRoot is the last declaration seen, when it differs from Root.
	LatestRoot    string
	LatestRootKey string
	// SwitchCount is how many times the declaration changed across the
	// session's traces in time order. It is a property of the session, not an
	// error: an agent that cd's into a worktree is a real event.
	SwitchCount    int
	FirstTraceID   string
	FirstSeen      time.Time
	LastDeclaredAt time.Time
	// CanonicalRoot/CanonicalKey are Root/RootKey after operator aliases: when
	// several paths were merged, this is the project the session is counted in.
	CanonicalRoot string
	CanonicalKey  string
}

// ProjectFilter selects the project list page.
type ProjectFilter struct {
	Query    string
	Since    time.Time
	Page     int
	PageSize int
}

// ProjectSummary is one project row: a root plus the session traffic attributed
// to it.
type ProjectSummary struct {
	Root         string
	RootKey      string
	SessionCount int
	RequestCount int
	TotalTokens  int
	FirstSeen    time.Time
	LastSeen     time.Time
	Sources      []string
	// PathCount is how many raw project paths the row merges: more than one
	// means operator aliases folded several directories into this project.
	PathCount int
}

// ProjectPage is one page of the project list, plus the coverage numbers the
// page reports instead of hiding: a session with no declaration belongs to no
// project, and "0" must not be mistaken for "no traffic".
type ProjectPage struct {
	Items              []ProjectSummary
	Total              int
	Page               int
	PageSize           int
	TotalPages         int
	IdentifiedSessions int
	TotalSessions      int
}

// SaveTraceProject replaces the project record of one trace. record == nil
// removes any previous row, which is what a reparse that no longer finds a
// declaration must do. The session-project pending mark is written in the same
// transaction, so a crash before the rollup rebuild still leaves the dirty
// session recorded.
func (s *Store) SaveTraceProject(traceID string, sessionID string, record *ProjectRecord) error {
	if s == nil || s.db == nil {
		return errors.New("save trace project: database is not configured")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	marked, err := s.saveTraceProjectTx(tx, traceID, sessionID, record)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.afterDerivedPendingCommitted(marked)
	return nil
}

// saveTraceProjectTx is the body of SaveTraceProject without its own
// transaction, so it can join the observation transaction. It also marks the
// old and new session's project rollup pending in that same transaction and
// returns how many marks were written.
func (s *Store) saveTraceProjectTx(tx *sql.Tx, traceID string, sessionID string, record *ProjectRecord) (int, error) {
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return 0, errors.New("save trace project: trace id is required")
	}
	if s == nil || s.db == nil {
		return 0, errors.New("save trace project: database is not configured")
	}

	var previousSessionID string
	if err := s.queryRowTx(tx, `SELECT session_id FROM trace_projects WHERE trace_id = ?`, traceID).Scan(&previousSessionID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if _, err := s.execTx(tx, `DELETE FROM trace_projects WHERE trace_id = ?`, traceID); err != nil {
		return 0, err
	}
	if record != nil {
		root := strings.TrimSpace(record.Root)
		rootKey := strings.TrimSpace(record.RootKey)
		reason := strings.TrimSpace(record.Reason)
		status := record.Status()
		if status == ProjectDeclared && (root == "" || rootKey == "") {
			return 0, errors.New("save trace project: root and root key are required")
		}
		if status == ProjectRejected && reason == "" {
			return 0, errors.New("save trace project: a rejected record requires a reason")
		}
		if _, err := s.execTx(tx, `
			INSERT INTO trace_projects (
				trace_id, session_id, status, root, root_key, source, reason, evidence, multiple_roots, created_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, traceID, strings.TrimSpace(sessionID), string(status), root, rootKey,
			strings.TrimSpace(record.Source), reason, strings.TrimSpace(record.Evidence),
			record.MultipleRoots, time.Now().UTC()); err != nil {
			return 0, err
		}
	}

	return s.markDerivedPendingTx(tx, derivedKindSessionProjects, []string{previousSessionID, sessionID})
}

// GetTraceProject returns the project declaration of one trace, if any.
func (s *Store) GetTraceProject(traceID string) (TraceProject, bool, error) {
	var (
		item   TraceProject
		status string
	)
	err := s.db.QueryRow(`
		SELECT trace_id, session_id, status, root, root_key, source, reason, evidence, multiple_roots
		FROM trace_projects
		WHERE trace_id = ?
	`, strings.TrimSpace(traceID)).Scan(
		&item.TraceID, &item.SessionID, &status, &item.Root, &item.RootKey, &item.Source,
		&item.Reason, &item.Evidence, &item.MultipleRoots,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return TraceProject{}, false, nil
	}
	if err != nil {
		return TraceProject{}, false, err
	}
	item.Status = ProjectStatus(status)
	return item, true, nil
}

// RebuildSessionProject recomputes one session's rollup from trace_projects in
// trace time order. It is idempotent, and it is what keeps the rollup correct
// when parse jobs finish out of order: the ordering comes from logs.recorded_at,
// never from the order the rows were written.
func (s *Store) RebuildSessionProject(sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.rebuildSessionProjectTx(tx, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// rebuildSessionProjectTx is RebuildSessionProject inside a caller's
// transaction, so a trace cleanup can drop the rows and repair the rollups
// atomically.
func (s *Store) rebuildSessionProjectTx(tx *sql.Tx, sessionID string) error {
	// Claim this session's rollup row before reading the facts.
	//
	// Two rebuilders of the same session can run at once - the parse worker and
	// the reanalysis service are separate workers, and a backfill adds more
	// parses of the same session. Without a claim both read the same facts and
	// write their results in whatever order the scheduler picks, so the write
	// holding the *older* snapshot can land last and put a stale attribution
	// back. The insert creates the row when it is missing; the no-op update
	// takes its write lock in both drivers, so the second rebuilder blocks here
	// until the first commits and then reads the facts it committed.
	now := time.Now().UTC()
	if _, err := s.execTx(tx, `
		INSERT INTO session_projects (
			session_id, root, root_key, source, latest_root, latest_root_key,
			switch_count, first_trace_id, first_seen, last_declared_at, updated_at
		)
		VALUES (?, '', '', '', '', '', 0, '', ?, ?, ?)
		ON CONFLICT (session_id) DO NOTHING
	`, sessionID, now, now, now); err != nil {
		return err
	}
	if _, err := s.execTx(tx, `UPDATE session_projects SET updated_at = updated_at WHERE session_id = ?`, sessionID); err != nil {
		return err
	}

	facts, err := s.sessionProjectFactsTx(tx, sessionID)
	if err != nil {
		return err
	}
	if len(facts) == 0 {
		_, err := s.execTx(tx, `DELETE FROM session_projects WHERE session_id = ?`, sessionID)
		return err
	}
	return s.upsertSessionProjectTx(tx, sessionID, facts)
}

// projectFact is one declaration in session-time order.
type projectFact struct {
	traceID  string
	root     string
	rootKey  string
	source   string
	recorded time.Time
}

func (s *Store) sessionProjectFactsTx(tx *sql.Tx, sessionID string) ([]projectFact, error) {
	rows, err := s.queryTx(tx, `
		SELECT tp.trace_id, tp.root, tp.root_key, tp.source, l.recorded_at
		FROM trace_projects tp
		JOIN logs l ON l.trace_id = tp.trace_id
		WHERE l.session_id = ? AND tp.status = 'declared' AND `+clientVisibleLogClause("l")+`
		ORDER BY l.recorded_at ASC, tp.trace_id ASC
	`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var facts []projectFact
	for rows.Next() {
		var (
			fact     projectFact
			recorded any
		)
		if err := rows.Scan(&fact.traceID, &fact.root, &fact.rootKey, &fact.source, &recorded); err != nil {
			return nil, err
		}
		if fact.recorded, err = timeParseValue(recorded); err != nil {
			return nil, err
		}
		facts = append(facts, fact)
	}
	return facts, rows.Err()
}

// upsertSessionProjectTx writes one session rollup from facts in time order.
func (s *Store) upsertSessionProjectTx(tx *sql.Tx, sessionID string, facts []projectFact) error {
	first := facts[0]
	latest := facts[len(facts)-1]
	switches := 0
	for index := 1; index < len(facts); index++ {
		if facts[index].rootKey != facts[index-1].rootKey {
			switches++
		}
	}
	_, err := s.execTx(tx, `
		INSERT INTO session_projects (
			session_id, root, root_key, source, latest_root, latest_root_key,
			switch_count, first_trace_id, first_seen, last_declared_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (session_id) DO UPDATE SET
			root = excluded.root,
			root_key = excluded.root_key,
			source = excluded.source,
			latest_root = excluded.latest_root,
			latest_root_key = excluded.latest_root_key,
			switch_count = excluded.switch_count,
			first_trace_id = excluded.first_trace_id,
			first_seen = excluded.first_seen,
			last_declared_at = excluded.last_declared_at,
			updated_at = excluded.updated_at
	`, sessionID, first.root, first.rootKey, first.source, latest.root, latest.rootKey,
		switches, first.traceID, first.recorded, latest.recorded, time.Now().UTC())
	return err
}

// GetSessionProject returns the project rollup of one session, if any.
func (s *Store) GetSessionProject(sessionID string) (SessionProject, bool, error) {
	// session_projects is a derived read model: when no background worker owns
	// the pending marks, apply them first so the read matches preceding writes.
	s.flushDerivedBeforeRead()
	var (
		item           SessionProject
		firstSeen      any
		lastDeclaredAt any
	)
	err := s.db.QueryRow(`
		SELECT session_id, root, root_key, source, latest_root, latest_root_key,
			switch_count, first_trace_id, first_seen, last_declared_at
		FROM session_projects
		WHERE session_id = ?
	`, strings.TrimSpace(sessionID)).Scan(
		&item.SessionID, &item.Root, &item.RootKey, &item.Source, &item.LatestRoot, &item.LatestRootKey,
		&item.SwitchCount, &item.FirstTraceID, &firstSeen, &lastDeclaredAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionProject{}, false, nil
	}
	if err != nil {
		return SessionProject{}, false, err
	}
	if item.FirstSeen, err = timeParseValue(firstSeen); err != nil {
		return SessionProject{}, false, err
	}
	if item.LastDeclaredAt, err = timeParseValue(lastDeclaredAt); err != nil {
		return SessionProject{}, false, err
	}
	aliases, err := s.ProjectAliasMap()
	if err != nil {
		return SessionProject{}, false, err
	}
	item.CanonicalKey, item.CanonicalRoot = resolveProjectAlias(aliases, item.RootKey, item.Root)
	return item, true, nil
}

// ListSessionProjects returns the rollups of the given sessions, keyed by
// session id. Sessions without a declaration are absent from the map.
func (s *Store) ListSessionProjects(sessionIDs []string) (map[string]SessionProject, error) {
	s.flushDerivedBeforeRead()
	out := make(map[string]SessionProject, len(sessionIDs))
	cleaned := make([]string, 0, len(sessionIDs))
	seen := make(map[string]struct{}, len(sessionIDs))
	for _, sessionID := range sessionIDs {
		sessionID = strings.TrimSpace(sessionID)
		if sessionID == "" {
			continue
		}
		if _, duplicate := seen[sessionID]; duplicate {
			continue
		}
		seen[sessionID] = struct{}{}
		cleaned = append(cleaned, sessionID)
	}
	// Chunked so a large page cannot exceed the driver's placeholder limit.
	const chunk = 400
	for start := 0; start < len(cleaned); start += chunk {
		end := start + chunk
		if end > len(cleaned) {
			end = len(cleaned)
		}
		args := make([]any, 0, end-start)
		for _, sessionID := range cleaned[start:end] {
			args = append(args, sessionID)
		}
		rows, err := s.db.Query(`
			SELECT session_id, root, root_key, source, latest_root, latest_root_key,
				switch_count, first_trace_id, first_seen, last_declared_at
			FROM session_projects
			WHERE session_id IN (`+placeholders(len(args))+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				item           SessionProject
				firstSeen      any
				lastDeclaredAt any
			)
			if err := rows.Scan(
				&item.SessionID, &item.Root, &item.RootKey, &item.Source, &item.LatestRoot, &item.LatestRootKey,
				&item.SwitchCount, &item.FirstTraceID, &firstSeen, &lastDeclaredAt,
			); err != nil {
				rows.Close()
				return nil, err
			}
			if item.FirstSeen, err = timeParseValue(firstSeen); err != nil {
				rows.Close()
				return nil, err
			}
			if item.LastDeclaredAt, err = timeParseValue(lastDeclaredAt); err != nil {
				rows.Close()
				return nil, err
			}
			out[item.SessionID] = item
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	aliases, err := s.ProjectAliasMap()
	if err != nil {
		return nil, err
	}
	for sessionID, item := range out {
		item.CanonicalKey, item.CanonicalRoot = resolveProjectAlias(aliases, item.RootKey, item.Root)
		out[sessionID] = item
	}
	return out, nil
}

// ListProjects returns one page of the project list.
//
// With database.use_session_summary_read enabled, the page is served from the
// session_summaries read model, the same opt-in contract as the session list. A
// deployment that never backfilled summaries still sees its traffic: an empty
// summary table (or a summary read error) falls back to aggregating logs rather
// than answering "no projects", which would read as "no traffic". The window
// test is the sessions tab's: a session is in the window when it has a
// client-visible request at or after `since`, and a session's counts cover its
// whole history, so a project row and the session row it opens agree.
//
// The number of distinct project roots is bounded by what operators actually
// run, so the grouped rows are read in one query and the page is sliced here
// rather than re-evaluating the session set for a separate count.
func (s *Store) ListProjects(filter ProjectFilter) (ProjectPage, error) {
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	// Both read paths below consult session_projects, which is a derived read
	// model refreshed through derived_refresh_pending. Apply pending marks before
	// either path answers unless a background worker owns them.
	s.flushDerivedBeforeRead()
	if s.useSessionSummaryRead {
		// The summary read model is derived: apply deferred refreshes before
		// reading it, mirroring ListSessionPage. The logs fallback below is
		// independent of session_summaries.
		result, ok, err := s.listProjectsFromSummaries(page, pageSize, filter)
		if err == nil && ok {
			return result, nil
		}
	}
	return s.listProjectsFromLogs(page, pageSize, filter)
}

// listProjectsFromSummaries serves the project page from the session_summaries
// read model. It reports ok=false when the table is empty so the caller falls
// back to logs; a query error is returned and the caller falls back as well.
func (s *Store) listProjectsFromSummaries(page int, pageSize int, filter ProjectFilter) (ProjectPage, bool, error) {
	var hasSummaries bool
	if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM session_summaries)`).Scan(&hasSummaries); err != nil {
		return ProjectPage{}, false, err
	}
	if !hasSummaries {
		return ProjectPage{}, false, nil
	}

	pageResult := ProjectPage{Page: page, PageSize: pageSize}
	activeWhere := ""
	activeArgs := []any{}
	if !filter.Since.IsZero() {
		activeWhere = ` WHERE ss.last_seen >= ?`
		activeArgs = append(activeArgs, filter.Since.UTC().Format(timeLayout))
	}
	// Coverage over the same window: how many sessions are active, and how many
	// of those declared a project.
	if err := s.db.QueryRow(`
		SELECT COUNT(*), COUNT(sp.session_id)
		FROM session_summaries ss
		LEFT JOIN session_projects sp ON sp.session_id = ss.session_id`+activeWhere,
		activeArgs...).Scan(&pageResult.TotalSessions, &pageResult.IdentifiedSessions); err != nil {
		return ProjectPage{}, false, err
	}

	where := []string{}
	args := append([]any{}, activeArgs...)
	if !filter.Since.IsZero() {
		where = append(where, `ss.last_seen >= ?`)
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		where = append(where, `LOWER(sp.root) LIKE ?`)
		args = append(args, "%"+escapeLike(strings.ToLower(query))+"%")
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = ` WHERE ` + strings.Join(where, " AND ")
	}
	rows, err := s.db.Query(`
		SELECT
			sp.root_key,
			MIN(sp.root) AS root,
			COUNT(*) AS session_count,
			COALESCE(SUM(ss.request_count), 0) AS request_count,
			COALESCE(SUM(ss.total_tokens), 0) AS total_tokens,
			MIN(ss.first_seen) AS first_seen,
			MAX(ss.last_seen) AS last_seen,
			`+s.distinctAggregateSQL("sp.source")+` AS sources
		FROM session_summaries ss
		JOIN session_projects sp ON sp.session_id = ss.session_id`+whereSQL+`
		GROUP BY sp.root_key
		ORDER BY COUNT(*) DESC, MAX(ss.last_seen) DESC, sp.root_key ASC
	`, args...)
	if err != nil {
		return ProjectPage{}, false, err
	}
	all, err := scanProjectSummaries(rows)
	if err != nil {
		return ProjectPage{}, false, err
	}
	result, err := s.finishProjectPage(pageResult, all)
	if err != nil {
		return ProjectPage{}, false, err
	}
	return result, true, nil
}

// listProjectsFromLogs aggregates the page from logs when summaries are not
// opted in or have no rows. It pre-aggregates per session and then groups by
// root_key, so session_count is a plain COUNT(*) instead of a COUNT(DISTINCT)
// over the joined rows; for an unbounded window session_projects drives the
// scan, and for a finite window the active set is materialised once as a CTE.
// A session's counts still cover its whole history while membership is decided
// by the window, so project rows and the sessions they open agree.
func (s *Store) listProjectsFromLogs(page int, pageSize int, filter ProjectFilter) (ProjectPage, error) {
	activeSQL, activeArgs := s.projectActiveSessionsSQL(filter.Since)

	pageResult := ProjectPage{Page: page, PageSize: pageSize}
	// Coverage over the same window: how many sessions are active, and how many
	// of those declared a project.
	if err := s.db.QueryRow(`
		SELECT COUNT(*), COUNT(sp.session_id)
		FROM (`+activeSQL+`) active
		LEFT JOIN session_projects sp ON sp.session_id = active.session_id
	`, activeArgs...).Scan(&pageResult.TotalSessions, &pageResult.IdentifiedSessions); err != nil {
		return ProjectPage{}, err
	}

	where := []string{"sp.session_id <> ''", clientVisibleLogClause("l")}
	args := append([]any{}, activeArgs...)
	if query := strings.TrimSpace(filter.Query); query != "" {
		where = append(where, `LOWER(sp.root) LIKE ?`)
		args = append(args, "%"+escapeLike(strings.ToLower(query))+"%")
	}
	whereSQL := strings.Join(where, " AND ")
	const selectPerSession = `
		SELECT
			sp.session_id,
			sp.root_key,
			sp.root,
			sp.source,
			COUNT(l.trace_id) AS request_count,
			COALESCE(SUM(CASE WHEN l.status_code BETWEEN 200 AND 299 THEN l.total_tokens ELSE 0 END), 0) AS total_tokens,
			MIN(l.recorded_at) AS first_seen,
			MAX(l.recorded_at) AS last_seen
		`
	selectProjectRows := `
		SELECT
			per.root_key,
			MIN(per.root) AS root,
			COUNT(*) AS session_count,
			COALESCE(SUM(per.request_count), 0) AS request_count,
			COALESCE(SUM(per.total_tokens), 0) AS total_tokens,
			MIN(per.first_seen) AS first_seen,
			MAX(per.last_seen) AS last_seen,
			` + s.distinctAggregateSQL("per.source") + ` AS sources
		FROM (
			` + selectPerSession
	// For an unbounded window session_projects already names every session that
	// can have a client-visible log, so it drives the scan directly. A finite
	// window materialises the active sessions once, then reads each of those
	// sessions' whole history.
	var query string
	if filter.Since.IsZero() {
		query = selectProjectRows + `
			FROM session_projects sp
			JOIN logs l ON l.session_id = sp.session_id
			WHERE ` + whereSQL + `
			GROUP BY sp.session_id, sp.root_key, sp.root, sp.source
		) per
		GROUP BY per.root_key
		ORDER BY COUNT(*) DESC, MAX(per.last_seen) DESC, per.root_key ASC
	`
	} else {
		query = `
			WITH active AS (
				` + activeSQL + `
			)
			` + selectProjectRows + `
			FROM active
			JOIN session_projects sp ON sp.session_id = active.session_id
			JOIN logs l ON l.session_id = active.session_id
			WHERE ` + whereSQL + `
			GROUP BY sp.session_id, sp.root_key, sp.root, sp.source
		) per
		GROUP BY per.root_key
		ORDER BY COUNT(*) DESC, MAX(per.last_seen) DESC, per.root_key ASC
	`
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return ProjectPage{}, err
	}
	all, err := scanProjectSummaries(rows)
	if err != nil {
		return ProjectPage{}, err
	}
	return s.finishProjectPage(pageResult, all)
}

// scanProjectSummaries reads the grouped project rows produced by either read
// path.
func scanProjectSummaries(rows *sql.Rows) ([]ProjectSummary, error) {
	defer rows.Close()
	all := make([]ProjectSummary, 0, 32)
	for rows.Next() {
		var (
			item      ProjectSummary
			firstSeen any
			lastSeen  any
			sources   string
		)
		if err := rows.Scan(&item.RootKey, &item.Root, &item.SessionCount, &item.RequestCount,
			&item.TotalTokens, &firstSeen, &lastSeen, &sources); err != nil {
			return nil, err
		}
		var err error
		if item.FirstSeen, err = timeParseValue(firstSeen); err != nil {
			return nil, err
		}
		if item.LastSeen, err = timeParseValue(lastSeen); err != nil {
			return nil, err
		}
		item.Sources = splitCommaList(sources)
		all = append(all, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return all, nil
}

// finishProjectPage applies the operator aliases and slices the requested page,
// sharing the merge ordering and paging rules between both read paths.
func (s *Store) finishProjectPage(pageResult ProjectPage, rows []ProjectSummary) (ProjectPage, error) {
	// Fold operator aliases into one row per project. The SQL groups by raw
	// path; the merge happens here so the same alias table shapes the page, the
	// session filter and the session views without a join in every query.
	aliases, err := s.ProjectAliasMap()
	if err != nil {
		return ProjectPage{}, err
	}
	all := mergeProjectSummaries(rows, aliases)

	pageResult.Total = len(all)
	if pageResult.Total == 0 {
		return pageResult, nil
	}
	pageResult.TotalPages = totalPages(pageResult.Total, pageResult.PageSize)
	offset := (pageResult.Page - 1) * pageResult.PageSize
	if offset >= len(all) {
		return pageResult, nil
	}
	end := offset + pageResult.PageSize
	if end > len(all) {
		end = len(all)
	}
	pageResult.Items = all[offset:end]
	return pageResult, nil
}

// projectActiveSessionsSQL returns the subquery naming every session active in
// the window: those with at least one client-visible request at or after
// `since`. A zero `since` means every session with a client-visible request.
func (s *Store) projectActiveSessionsSQL(since time.Time) (string, []any) {
	where := []string{"l.session_id <> ''", clientVisibleLogClause("l")}
	args := []any{}
	if !since.IsZero() {
		// Formatted the way recorded_at is stored, matching
		// buildLogFilterClause and buildSessionSummaryFilterClause.
		where = append(where, "l.recorded_at >= ?")
		args = append(args, since.UTC().Format(timeLayout))
	}
	return `SELECT l.session_id AS session_id
		FROM logs l
		WHERE ` + strings.Join(where, " AND ") + `
		GROUP BY l.session_id`, args
}

// distinctAggregateSQL renders a GROUP_CONCAT/string_agg over distinct
// non-empty values for the active driver.
func (s *Store) distinctAggregateSQL(expr string) string {
	if s != nil && s.driver == "postgres" {
		return `COALESCE(string_agg(DISTINCT CASE WHEN ` + expr + ` <> '' THEN ` + expr + ` END, ','), '')`
	}
	return `COALESCE(GROUP_CONCAT(DISTINCT CASE WHEN ` + expr + ` <> '' THEN ` + expr + ` END), '')`
}

func splitCommaList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// EnqueueProjectBackfill queues a parse job for the most recent traces that have
// no project row yet. Parsing is where the declaration is extracted, so this is
// the one-shot way to fill the index for traffic recorded before it existed;
// running it again is safe because enqueueing a trace resets its existing job
// instead of adding a second one.
func (s *Store) EnqueueProjectBackfill(since time.Time, limit int) (int, error) {
	_, queued, err := s.enqueueProjectBackfill(since, time.Time{}, "", nil, limit, ParsePriorityBackfill)
	return queued, err
}

// ProjectBackfillSweep is one terminal-watermark step of the historical sweep.
//
// Through/ThroughTrace is the watermark after advancing over the leading run of
// settled candidates: every in-scope, unattributed trace newer than it is either
// attributed or terminal in this generation. Candidates is how many candidate
// rows were inspected, Settled how many the watermark moved over, and Queued how
// many were queued for parsing in the backfill lane. Exhausted reports that no
// candidate exists older than the watermark, which is the only condition under
// which the caller marks the sweep complete.
type ProjectBackfillSweep struct {
	Through      time.Time
	ThroughTrace string
	Candidates   int
	Settled      int
	Queued       int
	Exhausted    bool
}

// Per-pass bounds while walking over traces that are already settled. They only
// matter when a previous window fully settled and the planner is catching up
// across it; the watermark is saved after the pass, so the next pass resumes
// there. The window cap also bounds round trips when the chunk size is tiny.
const (
	backfillSweepMaxScanRows = 20000
	backfillSweepMaxWindows  = 64
)

// SweepProjectBackfill advances the terminal watermark and tops up the backfill
// lane.
//
// A candidate counts as settled only when its parse job reached a terminal
// state (parsed, degraded, or failed after parse_max_attempts) at or after
// generationStart. A trace with no job, or whose last terminal job predates the
// generation and therefore may have been parsed before project attribution
// existed, is queued again. A queued or running trace blocks the watermark
// until it settles; its retries are bounded by the worker's
// RequeueOrFailParseJob budget, so a trace that keeps failing becomes explicitly
// failed instead of looping forever or being skipped.
//
// through/throughTrace is the previous watermark (a zero through starts at
// generationStart). harnesses is the sweep scope; empty means every trace.
// Callers must persist generationStart before invoking this method: a job
// enqueued here gets updated_at at or after that instant.
func (s *Store) SweepProjectBackfill(through time.Time, throughTraceID string, harnesses []string, generationStart time.Time, limit int) (ProjectBackfillSweep, error) {
	if limit <= 0 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	bound := through
	boundTrace := throughTraceID
	if bound.IsZero() {
		bound = generationStart
		boundTrace = ""
		if bound.IsZero() {
			bound = time.Now().UTC()
		}
	}
	result := ProjectBackfillSweep{Through: through, ThroughTrace: throughTraceID}
	scanned := 0
	for windows := 0; scanned < backfillSweepMaxScanRows && windows < backfillSweepMaxWindows; windows++ {
		batch, err := s.projectBackfillSweepCandidates(bound, boundTrace, harnesses, generationStart, limit)
		if err != nil {
			return result, err
		}
		if len(batch) == 0 {
			result.Exhausted = true
			return result, nil
		}
		scanned += len(batch)
		result.Candidates += len(batch)
		settledPrefix := 0
		for settledPrefix < len(batch) && batch[settledPrefix].settled {
			settledPrefix++
		}
		if settledPrefix > 0 {
			last := batch[settledPrefix-1]
			result.Through = last.recorded
			result.ThroughTrace = last.traceID
			result.Settled += settledPrefix
			bound = last.recorded
			boundTrace = last.traceID
		}
		toQueue := make([]string, 0, len(batch)-settledPrefix)
		for _, item := range batch[settledPrefix:] {
			if item.unswept {
				toQueue = append(toQueue, item.traceID)
			}
		}
		if len(toQueue) > 0 {
			queued, err := s.EnqueueParseJobsInLane(toQueue, ParsePriorityBackfill)
			if err != nil {
				return result, err
			}
			result.Queued += queued
			return result, nil
		}
		if settledPrefix == len(batch) {
			// The whole window settled, so the watermark moved to the window's
			// oldest trace. Keep walking from there in this pass.
			continue
		}
		// Candidates remain but none can be queued: the window is blocked on an
		// in-flight trace. The watermark stays in front of it and the next pass
		// retries; nothing older is skipped.
		return result, nil
	}
	return result, nil
}

type backfillCandidate struct {
	traceID  string
	recorded time.Time
	settled  bool
	unswept  bool
}

// projectBackfillSweepCandidates reads the next window of candidate traces for
// the terminal-watermark sweep. Unlike the one-shot selector it includes traces
// whose parse job is queued, running or terminal, so the caller can distinguish
// in-flight and settled traces from work this generation has not done yet.
func (s *Store) projectBackfillSweepCandidates(through time.Time, throughTraceID string, harnesses []string, generationStart time.Time, limit int) ([]backfillCandidate, error) {
	where, args := projectBackfillFilter(time.Time{}, through, throughTraceID, harnesses)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT l.trace_id, l.recorded_at, p.status, p.updated_at
		FROM logs l
		LEFT JOIN parse_jobs p ON p.trace_id = l.trace_id
		WHERE `+where+`
			AND NOT EXISTS (SELECT 1 FROM trace_projects tp WHERE tp.trace_id = l.trace_id)
			AND `+clientVisibleLogClause("l")+`
		ORDER BY l.recorded_at DESC, l.trace_id DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]backfillCandidate, 0, limit)
	for rows.Next() {
		var (
			traceID  string
			recorded any
			status   sql.NullString
			updated  any
		)
		if err := rows.Scan(&traceID, &recorded, &status, &updated); err != nil {
			return nil, err
		}
		at, err := timeParseValue(recorded)
		if err != nil {
			continue
		}
		item := backfillCandidate{traceID: traceID, recorded: at}
		switch strings.TrimSpace(status.String) {
		case "":
			item.unswept = true
		case "queued", "running":
			// In flight: neither settled nor queued again.
		default:
			finishedAt, err := timeParseValue(updated)
			if err == nil && (generationStart.IsZero() || !finishedAt.Before(generationStart)) {
				item.settled = true
			} else {
				// A terminal job from before this generation may predate
				// project attribution; re-run it instead of assuming the trace
				// declares nothing.
				item.unswept = true
			}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// projectBackfillFilter builds the shared predicate for the historical backfill
// selectors. It returns a condition over `logs l` plus its bind arguments.
func projectBackfillFilter(since, through time.Time, throughTraceID string, harnesses []string) (string, []any) {
	where := "l.trace_id <> ''"
	args := []any{}
	if !since.IsZero() {
		where += " AND l.recorded_at >= ?"
		args = append(args, since.UTC().Format(timeLayout))
	}
	if !through.IsZero() {
		// Strictly before the cursor. The bound is formatted exactly like the
		// column is written: recorded_at is a timeLayout string, so passing a
		// time.Time would be compared as text in a different layout by SQLite and
		// silently match nothing.
		bound := through.UTC().Format(timeLayout)
		if throughTraceID != "" {
			// Same timestamp, smaller trace id: the tie-break keeps a burst that
			// straddles a chunk boundary from being skipped.
			where += " AND (l.recorded_at < ? OR (l.recorded_at = ? AND l.trace_id < ?))"
			args = append(args, bound, bound, throughTraceID)
		} else {
			where += " AND l.recorded_at < ?"
			args = append(args, bound)
		}
	}
	if len(harnesses) > 0 {
		placeholders := make([]string, len(harnesses))
		for i, id := range harnesses {
			placeholders[i] = "?"
			args = append(args, id)
		}
		where += " AND l.client_harness IN (" + strings.Join(placeholders, ",") + ")"
	}
	return where, args
}

func (s *Store) enqueueProjectBackfill(since, through time.Time, throughTraceID string, harnesses []string, limit int, lane string) (int, int, error) {
	if limit <= 0 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	where, args := projectBackfillFilter(since, through, throughTraceID, harnesses)
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT l.trace_id, l.recorded_at
		FROM logs l
		WHERE `+where+`
			AND NOT EXISTS (SELECT 1 FROM trace_projects tp WHERE tp.trace_id = l.trace_id)
			AND NOT EXISTS (
				SELECT 1 FROM parse_jobs p
				WHERE p.trace_id = l.trace_id AND p.status IN ('queued', 'running')
			)
			AND `+clientVisibleLogClause("l")+`
		ORDER BY l.recorded_at DESC, l.trace_id DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return 0, 0, err
	}
	type candidate struct {
		traceID  string
		recorded time.Time
	}
	candidates := make([]candidate, 0, limit)
	for rows.Next() {
		var traceID string
		var recorded any
		if err := rows.Scan(&traceID, &recorded); err != nil {
			rows.Close()
			return 0, 0, err
		}
		at, err := timeParseValue(recorded)
		if err != nil {
			continue
		}
		candidates = append(candidates, candidate{traceID: traceID, recorded: at})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, 0, err
	}
	traceIDs := make([]string, 0, len(candidates))
	for _, item := range candidates {
		traceIDs = append(traceIDs, item.traceID)
	}
	// Historical work goes to its own lane: a backfill of a hundred thousand
	// traces must never delay the trace the proxy recorded a second ago.
	queued, err := s.EnqueueParseJobsInLane(traceIDs, lane)
	if err != nil {
		return len(candidates), 0, err
	}
	return len(candidates), queued, nil
}

// ensureProjectSchema creates the project tables on Postgres. SQLite gets the
// same shapes from sqliteSchemaStatements; the two are kept in step by
// TestSQLiteAndPostgresSchemasAgree.
func (s *Store) ensureProjectSchema() error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS "trace_projects" (
			"trace_id" character varying NOT NULL,
			"session_id" character varying NOT NULL DEFAULT '',
			"status" character varying NOT NULL DEFAULT 'declared',
			"root" text NOT NULL DEFAULT '',
			"root_key" text NOT NULL DEFAULT '',
			"source" character varying NOT NULL DEFAULT '',
			"reason" character varying NOT NULL DEFAULT '',
			"evidence" text NOT NULL DEFAULT '',
			"multiple_roots" boolean NOT NULL DEFAULT false,
			"created_at" timestamptz NOT NULL,
			PRIMARY KEY ("trace_id")
		);`,
		`CREATE INDEX IF NOT EXISTS traceproject_session_id ON trace_projects(session_id)`,
		`CREATE INDEX IF NOT EXISTS traceproject_root_key ON trace_projects(root_key)`,
		`CREATE INDEX IF NOT EXISTS traceproject_status_trace ON trace_projects(status, trace_id)`,
		`CREATE TABLE IF NOT EXISTS "session_projects" (
			"session_id" character varying NOT NULL,
			"root" text NOT NULL DEFAULT '',
			"root_key" text NOT NULL DEFAULT '',
			"source" character varying NOT NULL DEFAULT '',
			"latest_root" text NOT NULL DEFAULT '',
			"latest_root_key" text NOT NULL DEFAULT '',
			"switch_count" bigint NOT NULL DEFAULT 0,
			"first_trace_id" character varying NOT NULL DEFAULT '',
			"first_seen" timestamptz NOT NULL,
			"last_declared_at" timestamptz NOT NULL,
			"updated_at" timestamptz NOT NULL,
			PRIMARY KEY ("session_id")
		);`,
		`CREATE INDEX IF NOT EXISTS sessionproject_root_key ON session_projects(root_key, last_declared_at DESC)`,
		`CREATE TABLE IF NOT EXISTS "project_aliases" (
			"alias_key" character varying NOT NULL,
			"canonical_key" character varying NOT NULL DEFAULT '',
			"canonical_root" text NOT NULL DEFAULT '',
			"note" text NOT NULL DEFAULT '',
			"created_at" timestamptz NOT NULL,
			"updated_at" timestamptz NOT NULL,
			PRIMARY KEY ("alias_key")
		);`,
		`CREATE INDEX IF NOT EXISTS projectalias_canonical_key ON project_aliases(canonical_key)`,
	} {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("ensure project schema: %w", err)
		}
	}
	return nil
}

// SessionIDForTrace returns the session a trace was recorded under, or "" when
// the request carried no session signal.
func (s *Store) SessionIDForTrace(traceID string) (string, error) {
	var sessionID string
	err := s.db.QueryRow(`SELECT session_id FROM logs WHERE trace_id = ? LIMIT 1`, strings.TrimSpace(traceID)).Scan(&sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(sessionID), nil
}

// rebuildSessionProjectsTx repairs several rollups in a caller's transaction.
func (s *Store) rebuildSessionProjectsTx(tx *sql.Tx, sessionIDs []string) error {
	seen := make(map[string]struct{}, len(sessionIDs))
	for _, sessionID := range sessionIDs {
		sessionID = strings.TrimSpace(sessionID)
		if sessionID == "" {
			continue
		}
		if _, duplicate := seen[sessionID]; duplicate {
			continue
		}
		seen[sessionID] = struct{}{}
		if err := s.rebuildSessionProjectTx(tx, sessionID); err != nil {
			return err
		}
	}
	return nil
}

// ProjectDetectionCount is one labelled count in the detection-health report.
type ProjectDetectionCount struct {
	Label string
	Count int
}

// ProjectDetectionHarness splits the detection counts per client harness, which
// is how a harness that changed its prompt format becomes visible: one harness'
// rejected count rises while the others stay flat.
type ProjectDetectionHarness struct {
	Harness  string
	Declared int
	Rejected int
}

// ProjectRejection is one recent trace whose declaration was rejected.
type ProjectRejection struct {
	TraceID    string
	SessionID  string
	Source     string
	Reason     string
	Evidence   string
	Harness    string
	RecordedAt time.Time
}

// ProjectDetection is the detection-health report of one window.
type ProjectDetection struct {
	Declared  int
	Rejected  int
	ByReason  []ProjectDetectionCount
	ByHarness []ProjectDetectionHarness
	Recent    []ProjectRejection
}

// ProjectDetectionReport aggregates how declaration extraction went over a
// window: how many traces declared a project, how many carried a
// declaration-shaped value that was rejected and why, and which harnesses those
// rejections belong to.
//
// A rejected trace is the only evidence that a harness changed its prompt
// format: without this report the extraction simply stops producing projects
// for that client, which is indistinguishable from traffic that never declared
// one.
func (s *Store) ProjectDetectionReport(filter ProjectDetectionFilter) (ProjectDetection, error) {
	window := []string{clientVisibleLogClause("l")}
	args := []any{}
	if !filter.Since.IsZero() {
		window = append(window, "l.recorded_at >= ?")
		// recorded_at is written as the canonical timeLayout string; SQLite
		// compares text, and binding a time.Time directly formats it as a
		// different shape. Format the UTC instant exactly like the write path.
		args = append(args, filter.Since.UTC().Format(timeLayout))
	}
	windowSQL := strings.Join(window, " AND ")
	report := ProjectDetection{}

	rows, err := s.db.Query(`
		SELECT COALESCE(l.client_harness, '') AS harness,
			COALESCE(SUM(CASE WHEN tp.status = 'declared' THEN 1 ELSE 0 END), 0) AS declared,
			COALESCE(SUM(CASE WHEN tp.status = 'rejected' THEN 1 ELSE 0 END), 0) AS rejected
		FROM trace_projects tp
		JOIN logs l ON l.trace_id = tp.trace_id
		WHERE `+windowSQL+`
		GROUP BY COALESCE(l.client_harness, '')
		ORDER BY rejected DESC, declared DESC, harness ASC
	`, args...)
	if err != nil {
		return ProjectDetection{}, err
	}
	for rows.Next() {
		var item ProjectDetectionHarness
		if err := rows.Scan(&item.Harness, &item.Declared, &item.Rejected); err != nil {
			rows.Close()
			return ProjectDetection{}, err
		}
		report.Declared += item.Declared
		report.Rejected += item.Rejected
		report.ByHarness = append(report.ByHarness, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return ProjectDetection{}, err
	}

	rows, err = s.db.Query(`
		SELECT tp.reason, COUNT(*) AS count
		FROM trace_projects tp
		JOIN logs l ON l.trace_id = tp.trace_id
		WHERE tp.status = 'rejected' AND `+windowSQL+`
		GROUP BY tp.reason
		ORDER BY count DESC, tp.reason ASC
	`, args...)
	if err != nil {
		return ProjectDetection{}, err
	}
	for rows.Next() {
		var item ProjectDetectionCount
		if err := rows.Scan(&item.Label, &item.Count); err != nil {
			rows.Close()
			return ProjectDetection{}, err
		}
		report.ByReason = append(report.ByReason, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return ProjectDetection{}, err
	}

	rows, err = s.db.Query(`
		SELECT tp.trace_id, tp.session_id, tp.source, tp.reason, tp.evidence,
			COALESCE(l.client_harness, ''), l.recorded_at
		FROM trace_projects tp
		JOIN logs l ON l.trace_id = tp.trace_id
		WHERE tp.status = 'rejected' AND `+windowSQL+`
		ORDER BY l.recorded_at DESC, tp.trace_id DESC
		LIMIT 20
	`, args...)
	if err != nil {
		return ProjectDetection{}, err
	}
	for rows.Next() {
		var (
			item     ProjectRejection
			recorded any
		)
		if err := rows.Scan(&item.TraceID, &item.SessionID, &item.Source, &item.Reason,
			&item.Evidence, &item.Harness, &recorded); err != nil {
			rows.Close()
			return ProjectDetection{}, err
		}
		if item.RecordedAt, err = timeParseValue(recorded); err != nil {
			rows.Close()
			return ProjectDetection{}, err
		}
		report.Recent = append(report.Recent, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return ProjectDetection{}, err
	}
	return report, nil
}

// ProjectDetectionFilter bounds the detection-health window.
type ProjectDetectionFilter struct {
	Since time.Time
}

// ErrProjectAliasRequired / ErrProjectAliasSelf / ErrProjectAliasChain are the
// operator errors a merge can produce. They are sentinels so the HTTP layer can
// answer a precise 400 instead of a generic database failure.
var (
	ErrProjectAliasRequired = errors.New("project alias: alias key and canonical key are required")
	ErrProjectAliasSelf     = errors.New("project alias: a project cannot be merged into itself")
	ErrProjectAliasChain    = errors.New("project alias: aliases cannot chain; point the alias at the final project")
)

// ProjectAlias maps one raw project root key onto the project it belongs to.
//
// Aliases are applied when reading, never by rewriting session_projects: a
// merge is a view decision (the same repository seen through a container path,
// a worktree or a different mount), so it must be reversible and must not
// touch derived rows a reparse would rebuild anyway.
type ProjectAlias struct {
	AliasKey      string
	CanonicalKey  string
	CanonicalRoot string
	Note          string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// ListProjectAliases returns every alias, oldest first.
func (s *Store) ListProjectAliases() ([]ProjectAlias, error) {
	rows, err := s.db.Query(`
		SELECT alias_key, canonical_key, canonical_root, note, created_at, updated_at
		FROM project_aliases
		ORDER BY created_at ASC, alias_key ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ProjectAlias, 0, 8)
	for rows.Next() {
		var (
			item                 ProjectAlias
			createdAt, updatedAt any
		)
		if err := rows.Scan(&item.AliasKey, &item.CanonicalKey, &item.CanonicalRoot, &item.Note, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		if item.CreatedAt, err = timeParseValue(createdAt); err != nil {
			return nil, err
		}
		if item.UpdatedAt, err = timeParseValue(updatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ProjectAliasMap returns the aliases keyed by alias key for read-time
// resolution.
func (s *Store) ProjectAliasMap() (map[string]ProjectAlias, error) {
	items, err := s.ListProjectAliases()
	if err != nil {
		return nil, err
	}
	out := make(map[string]ProjectAlias, len(items))
	for _, item := range items {
		out[item.AliasKey] = item
	}
	return out, nil
}

// SaveProjectAlias creates or updates one alias after checking that it cannot
// form a chain: the target must not itself be an alias, and the source must not
// be a merge target of another alias. One hop is all the reader applies, so a
// chain would silently drop part of a merge.
func (s *Store) SaveProjectAlias(alias ProjectAlias) error {
	alias.AliasKey = strings.TrimSpace(alias.AliasKey)
	alias.CanonicalKey = strings.TrimSpace(alias.CanonicalKey)
	alias.CanonicalRoot = strings.TrimSpace(alias.CanonicalRoot)
	alias.Note = strings.TrimSpace(alias.Note)
	if alias.AliasKey == "" || alias.CanonicalKey == "" {
		return ErrProjectAliasRequired
	}
	if alias.AliasKey == alias.CanonicalKey {
		return ErrProjectAliasSelf
	}
	if alias.CanonicalRoot == "" {
		alias.CanonicalRoot = alias.CanonicalKey
	}
	var chains int
	if err := s.db.QueryRow(`
		SELECT COUNT(*) FROM project_aliases
		WHERE alias_key = ? OR canonical_key = ?
	`, alias.CanonicalKey, alias.AliasKey).Scan(&chains); err != nil {
		return err
	}
	if chains > 0 {
		return ErrProjectAliasChain
	}
	now := time.Now().UTC()
	_, err := s.db.Exec(`
		INSERT INTO project_aliases (alias_key, canonical_key, canonical_root, note, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (alias_key) DO UPDATE SET
			canonical_key = excluded.canonical_key,
			canonical_root = excluded.canonical_root,
			note = excluded.note,
			updated_at = excluded.updated_at
	`, alias.AliasKey, alias.CanonicalKey, alias.CanonicalRoot, alias.Note, now, now)
	return err
}

// DeleteProjectAlias removes one alias, undoing its merge.
func (s *Store) DeleteProjectAlias(aliasKey string) error {
	_, err := s.db.Exec(`DELETE FROM project_aliases WHERE alias_key = ?`, strings.TrimSpace(aliasKey))
	return err
}

// resolveProjectAlias applies one alias hop to a raw root key.
func resolveProjectAlias(aliases map[string]ProjectAlias, rootKey string, root string) (canonicalKey string, canonicalRoot string) {
	canonicalKey, canonicalRoot = rootKey, root
	if alias, ok := aliases[rootKey]; ok {
		if alias.CanonicalKey != "" {
			canonicalKey = alias.CanonicalKey
		}
		if alias.CanonicalRoot != "" {
			canonicalRoot = alias.CanonicalRoot
		}
	}
	return canonicalKey, canonicalRoot
}

// projectFilterKeys expands one requested project key into every raw root key
// of its merged group: the key itself, its canonical key, and each alias
// pointing at that canonical key. Filtering by either the canonical path or one
// of the merged paths therefore lists the whole project.
func (s *Store) projectFilterKeys(key string) ([]string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, nil
	}
	aliases, err := s.ProjectAliasMap()
	if err != nil {
		return nil, err
	}
	canonical := key
	if alias, ok := aliases[key]; ok && alias.CanonicalKey != "" {
		canonical = alias.CanonicalKey
	}
	keys := []string{canonical}
	seen := map[string]struct{}{canonical: {}}
	add := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return
		}
		if _, duplicate := seen[candidate]; duplicate {
			return
		}
		seen[candidate] = struct{}{}
		keys = append(keys, candidate)
	}
	add(key)
	for aliasKey, alias := range aliases {
		if alias.CanonicalKey == canonical {
			add(aliasKey)
		}
	}
	return keys, nil
}

// mergeProjectSummaries folds alias-resolved rows into one row per project.
func mergeProjectSummaries(rows []ProjectSummary, aliases map[string]ProjectAlias) []ProjectSummary {
	type merged struct {
		summary ProjectSummary
		paths   map[string]struct{}
		sources map[string]struct{}
	}
	byKey := make(map[string]*merged, len(rows))
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		key, root := resolveProjectAlias(aliases, row.RootKey, row.Root)
		entry, ok := byKey[key]
		if !ok {
			entry = &merged{
				summary: ProjectSummary{RootKey: key, Root: root, FirstSeen: row.FirstSeen, LastSeen: row.LastSeen},
				paths:   map[string]struct{}{},
				sources: map[string]struct{}{},
			}
			byKey[key] = entry
			order = append(order, key)
		}
		if row.Root < entry.summary.Root {
			entry.summary.Root = row.Root
		}
		entry.summary.SessionCount += row.SessionCount
		entry.summary.RequestCount += row.RequestCount
		entry.summary.TotalTokens += row.TotalTokens
		if row.FirstSeen.Before(entry.summary.FirstSeen) {
			entry.summary.FirstSeen = row.FirstSeen
		}
		if row.LastSeen.After(entry.summary.LastSeen) {
			entry.summary.LastSeen = row.LastSeen
		}
		entry.paths[row.RootKey] = struct{}{}
		for _, source := range row.Sources {
			entry.sources[source] = struct{}{}
		}
	}
	out := make([]ProjectSummary, 0, len(order))
	for _, key := range order {
		entry := byKey[key]
		entry.summary.PathCount = len(entry.paths)
		entry.summary.Sources = sortedStringSet(entry.sources)
		out = append(out, entry.summary)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SessionCount != out[j].SessionCount {
			return out[i].SessionCount > out[j].SessionCount
		}
		if !out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].LastSeen.After(out[j].LastSeen)
		}
		return out[i].RootKey < out[j].RootKey
	})
	return out
}

func sortedStringSet(values map[string]struct{}) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// projectFilterKeys returns the resolved project keys of a filter, falling back
// to the unexpanded key for a caller that never went through ListSessionPage.
func projectFilterKeys(filter ListFilter) []string {
	if len(filter.ProjectKeys) > 0 {
		return filter.ProjectKeys
	}
	if key := strings.TrimSpace(filter.Project); key != "" {
		return []string{key}
	}
	return nil
}

// sessionProjectClause builds the session-level project predicate over a set of
// raw root keys.
func sessionProjectClause(keys []string, alias string) (string, []any) {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	args := make([]any, 0, len(keys))
	for _, key := range keys {
		args = append(args, key)
	}
	return `EXISTS (SELECT 1 FROM session_projects spj WHERE spj.session_id = ` + prefix +
		`session_id AND spj.root_key IN (` + placeholders(len(keys)) + `))`, args
}

// CountDeclaredTraceProjects reports how many traces are attributed to a
// declared project. It is the cheap progress figure the queue panel shows: the
// total number of traces is a log-index scan the projects page already pays for.
func (s *Store) CountDeclaredTraceProjects() (int, error) {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM trace_projects WHERE status = 'declared'`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}
