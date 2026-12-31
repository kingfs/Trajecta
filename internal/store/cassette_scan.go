package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CassetteParseScanOptions selects one manual scan of the cassette vault for
// recordings that are not indexed, or whose parse ledger is missing/stale.
//
// The scan is the one-off alternative to a periodic vault walk. Apply is
// opt-in: without it the method only reports what it found and writes nothing.
type CassetteParseScanOptions struct {
	// Apply indexes unrecorded cassettes and queues backfill parse jobs. A
	// false value is a pure dry run.
	Apply bool
	// Limit caps how many candidate cassettes one run indexes/queues. Zero
	// means no cap. Processed candidates leave the candidate set, so rerunning
	// with the same limit continues where the previous run stopped.
	Limit int
	// Since, when non-zero, limits the scan to cassettes whose modification
	// time is at or after the cutoff. This matches how the vault reconcile
	// walk selects files.
	Since time.Time
}

// CassetteParseScanResult is the report of one scan. The category counters
// describe every scanned file; Planned* describe the candidates selected for
// this run, and Indexed/Enqueued count the writes an applied run made.
type CassetteParseScanResult struct {
	DryRun     bool   `json:"dry_run"`
	Since      string `json:"since,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Scanned    int    `json:"scanned"`
	Candidates int    `json:"candidates"`
	Selected   int    `json:"selected"`

	// Candidate categories.
	Unindexed       int `json:"unindexed"`
	MissingTraceID  int `json:"missing_trace_id"`
	MissingParseJob int `json:"missing_parse_job"`
	UnknownParseJob int `json:"unknown_parse_job"`

	// Skipped categories; none of these is modified or deleted.
	AlreadyQueued int `json:"already_queued"`
	Running       int `json:"running"`
	Parsed        int `json:"parsed"`
	Degraded      int `json:"degraded"`
	Failed        int `json:"failed"`
	Fragments     int `json:"fragments"`
	Invalid       int `json:"invalid"`

	// Selected work and the writes an applied run performed.
	PlannedIndex   int `json:"planned_index"`
	PlannedEnqueue int `json:"planned_enqueue"`
	Indexed        int `json:"indexed"`
	Enqueued       int `json:"enqueued"`

	Warnings          []string `json:"warnings,omitempty"`
	WarningsTruncated int      `json:"warnings_truncated,omitempty"`
}

const (
	cassetteScanMaxWarnings  = 50
	cassetteScanWarningLimit = 300
)

// StillSkipped reports files the scan skipped because they are fragments or
// otherwise unreadable. They are reported, never touched.
func (r CassetteParseScanResult) StillSkipped() int {
	return r.Fragments + r.Invalid
}

func (r *CassetteParseScanResult) addWarning(message string) {
	if r == nil {
		return
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}
	if len(r.Warnings) >= cassetteScanMaxWarnings {
		r.WarningsTruncated++
		return
	}
	if len(message) > cassetteScanWarningLimit {
		message = message[:cassetteScanWarningLimit] + "..."
	}
	r.Warnings = append(r.Warnings, message)
}

// cassetteScanIndexRecord is what the scan needs to know about one indexed
// cassette: its trace id and its parse ledger state. An empty parseStatus means
// there is no parse_jobs row for the trace.
type cassetteScanIndexRecord struct {
	logPath     string
	traceID     string
	parseStatus string
}

type cassetteScanCandidate struct {
	path      string
	indexPath string
	traceID   string
	action    string // "index" or "enqueue"
}

// ScanCassettesForParse walks the cassette vault once. It indexes recordings
// the logs table has never seen and queues backfill parse jobs for cassettes
// that are unindexed, missing a trace id, or indexed without a usable parse
// ledger row.
//
// Terminal parse jobs (parsed, degraded, failed) are left alone, as are rows
// that are already queued or running. A queued row is not rewritten: the
// server's outbox relay (or the CLI's external-NATS publish step) announces it
// without a new generation. Fragments and unreadable files are reported and
// skipped; the scan never deletes a file and never rewrites a cassette.
//
// The operation is idempotent. An applied run moves every selected candidate
// out of the candidate set (to indexed + queued or to terminal), so a second
// run reports it as skipped and bounded runs make progress with --limit.
func (s *Store) ScanCassettesForParse(opts CassetteParseScanOptions) (CassetteParseScanResult, error) {
	result := CassetteParseScanResult{
		DryRun: !opts.Apply,
		Limit:  opts.Limit,
	}
	if !opts.Since.IsZero() {
		result.Since = opts.Since.UTC().Format(time.RFC3339)
	}
	if s == nil || s.db == nil {
		return result, errors.New("store is not open")
	}
	if opts.Limit < 0 {
		return result, errors.New("cassette scan limit must not be negative")
	}

	index, err := s.loadCassetteScanIndex()
	if err != nil {
		return result, err
	}

	var candidates []cassetteScanCandidate
	walkErr := filepath.Walk(s.outputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if reconcileSkipDir(s.outputDir, path, info) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(info.Name(), ".http") {
			return nil
		}
		if path == s.dbPath || strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			return nil
		}
		if !opts.Since.IsZero() && info.ModTime().Before(opts.Since) {
			return nil
		}
		result.Scanned++

		record, indexed := index[path]
		if !indexed {
			// Validate the prelude before calling a file a candidate: a file
			// still being written or corrupted is a fragment/bad file that the
			// operator should see, not work for the parser.
			if _, err := readCassetteIndexInputs(path); err != nil {
				s.recordUnreadableCassette(&result, path, err)
				return nil
			}
			result.Unindexed++
			candidates = append(candidates, cassetteScanCandidate{
				path:      path,
				indexPath: path,
				action:    "index",
			})
			return nil
		}

		// An indexed row with no trace id cannot have a parse job; reindexing
		// the same row is what assigns one (lookupOrCreateTraceID).
		if strings.TrimSpace(record.traceID) == "" {
			if _, err := readCassetteIndexInputs(path); err != nil {
				s.recordUnreadableCassette(&result, path, err)
				return nil
			}
			result.MissingTraceID++
			candidates = append(candidates, cassetteScanCandidate{
				path:      path,
				indexPath: record.logPath,
				action:    "index",
			})
			return nil
		}

		switch record.parseStatus {
		case "":
			result.MissingParseJob++
			candidates = append(candidates, cassetteScanCandidate{
				path:    path,
				traceID: record.traceID,
				action:  "enqueue",
			})
		case "queued":
			result.AlreadyQueued++
		case "running":
			result.Running++
		case "parsed":
			result.Parsed++
		case "degraded":
			result.Degraded++
		case "failed":
			result.Failed++
		default:
			// The parse ledger's status vocabulary is closed; an unrecognized
			// value must not be mistaken for a terminal state, so it is queued
			// again in the backfill lane.
			result.UnknownParseJob++
			candidates = append(candidates, cassetteScanCandidate{
				path:    path,
				traceID: record.traceID,
				action:  "enqueue",
			})
		}
		return nil
	})
	if walkErr != nil {
		return result, walkErr
	}

	// A stable order makes --limit deterministic and lets bounded runs make
	// progress: every selected candidate leaves the candidate set when applied.
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].path < candidates[j].path })
	result.Candidates = len(candidates)
	selected := candidates
	if opts.Limit > 0 && len(selected) > opts.Limit {
		selected = selected[:opts.Limit]
	}
	result.Selected = len(selected)
	for _, candidate := range selected {
		switch candidate.action {
		case "index":
			result.PlannedIndex++
			result.PlannedEnqueue++
		case "enqueue":
			result.PlannedEnqueue++
		}
	}
	if !opts.Apply || len(selected) == 0 {
		return result, nil
	}

	// Apply. Each index write is its own committed statement, so a failure
	// later in the run leaves the completed rows recoverable by rerunning.
	defer s.flushDerivedRefresh()

	var traceIDs []string
	for _, candidate := range selected {
		switch candidate.action {
		case "index":
			inputs, err := readCassetteIndexInputs(candidate.path)
			if err != nil {
				s.recordUnreadableCassette(&result, candidate.path, err)
				continue
			}
			traceID, err := s.upsertLogFromFile(candidate.path, candidate.indexPath, inputs.Parsed.Header, inputs.Grouping, nil)
			if err != nil {
				return result, fmt.Errorf("index cassette %s: %w", candidate.path, err)
			}
			result.Indexed++
			traceIDs = append(traceIDs, traceID)
		case "enqueue":
			if strings.TrimSpace(candidate.traceID) == "" {
				result.addWarning(fmt.Sprintf("cassette %s skipped: indexed trace has no trace id", candidate.path))
				continue
			}
			traceIDs = append(traceIDs, candidate.traceID)
		}
	}
	if len(traceIDs) == 0 {
		return result, nil
	}
	queued, err := s.EnqueueParseJobsInLane(traceIDs, ParsePriorityBackfill)
	result.Enqueued = queued
	if err != nil {
		return result, fmt.Errorf("enqueue backfill parse jobs: %w", err)
	}
	return result, nil
}

// recordUnreadableCassette classifies a file that could not be read for
// indexing and records a bounded warning. It never fails the walk: one broken
// file must not stop the rest of a recovery scan.
func (s *Store) recordUnreadableCassette(result *CassetteParseScanResult, path string, cause error) {
	if cassetteIsFragment(path, cause) {
		result.Fragments++
		result.addWarning(fmt.Sprintf("cassette %s skipped: incomplete recording (fragment without a readable prelude)", path))
		return
	}
	result.Invalid++
	result.addWarning(fmt.Sprintf("cassette %s skipped: %v", path, cause))
}

// loadCassetteScanIndex reads every indexed cassette once, joined with its
// parse ledger row. Relative legacy/imported paths are aliased to the absolute
// path the walk sees, with exact path matches taking precedence, matching the
// freshness table Sync uses.
func (s *Store) loadCassetteScanIndex() (map[string]cassetteScanIndexRecord, error) {
	rows, err := s.db.Query(`
		SELECT l.path, COALESCE(l.trace_id, ''), COALESCE(p.status, '')
		FROM logs l
		LEFT JOIN parse_jobs p ON p.trace_id = l.trace_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	index := map[string]cassetteScanIndexRecord{}
	var records []cassetteScanIndexRecord
	for rows.Next() {
		var record cassetteScanIndexRecord
		if err := rows.Scan(&record.logPath, &record.traceID, &record.parseStatus); err != nil {
			return nil, err
		}
		index[record.logPath] = record
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, record := range records {
		resolved := s.resolveCassettePath(record.logPath)
		if resolved == record.logPath {
			continue
		}
		if _, exists := index[resolved]; exists {
			continue
		}
		index[resolved] = record
	}
	return index, nil
}
