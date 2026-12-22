package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// AnalysisQueueSettings is the runtime policy of the two parse lanes.
//
// The queue has two lanes with deliberately different priorities:
//
//   - fresh: the traces the proxy just recorded. They are what a reader opens
//     in the Monitor, so they are claimed first and at the historical rate's
//     expense.
//   - backfill: derived data that is re-read from old cassettes (project
//     attribution today, any re-derivation later). It is large and not urgent,
//     so it runs continuously at a lower, operator-controlled rate and never
//     blocks a fresh trace.
//
// Both lanes are settings in `app_settings` rather than YAML, because the right
// rate depends on the deployment's disk and database headroom at the moment,
// not on how it was installed. The defaults are the values that were hardcoded
// before this existed, so an untouched deployment behaves exactly as before.
type AnalysisQueueSettings struct {
	// ParseBatchSize and ParseIntervalMs pace the fresh lane.
	ParseBatchSize  int `json:"parse_batch_size"`
	ParseIntervalMs int `json:"parse_interval_ms"`
	// ParseMaxAttempts is how many claims a trace gets before it is recorded as
	// failed. A parse error is usually permanent (a corrupt cassette), but a
	// database hiccup is not, and a single failure must not bury a trace.
	ParseMaxAttempts int `json:"parse_max_attempts"`

	// BackfillEnabled pauses the historical lane without touching the fresh one.
	BackfillEnabled bool `json:"backfill_enabled"`
	// BackfillBatchSize and BackfillIntervalMs pace the historical lane.
	BackfillBatchSize  int `json:"backfill_batch_size"`
	BackfillIntervalMs int `json:"backfill_interval_ms"`
	// BackfillChunkSize is how many traces one planner pass queues, and
	// BackfillLowWatermark is the queue depth below which the planner tops it up
	// (one means "only when the lane is empty"). Together they make historical
	// attribution a continuous background job rather than a one-shot request.
	BackfillChunkSize    int `json:"backfill_chunk_size"`
	BackfillLowWatermark int `json:"backfill_low_watermark"`
	// BackfillScope limits which traces the sweep re-parses: "declarers" (the
	// harnesses that can declare a working directory) or "all". Re-parsing every
	// plain SDK call to find that it declares nothing is the sweep's dominant
	// cost, so declarers is the default; all covers a client the harness
	// classifier does not know yet.
	BackfillScope string `json:"backfill_scope"`

	// AnalysisBatchSize and AnalysisIntervalMs pace the reanalysis queue, which
	// had its own hardcoded 5 / 5000 ms. It is much lower volume than parsing,
	// but leaving one queue untunable while the other is tunable is the kind of
	// asymmetry that surprises an operator mid-incident.
	AnalysisBatchSize  int `json:"analysis_batch_size"`
	AnalysisIntervalMs int `json:"analysis_interval_ms"`

	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// AnalysisQueueSettingsKey is the application-database key holding the policy.
const AnalysisQueueSettingsKey = "analysis.queue"

// Backfill scopes.
const (
	// BackfillScopeDeclarers sweeps only the harnesses whose prompts can declare
	// a working directory.
	BackfillScopeDeclarers = "declarers"
	// BackfillScopeAll sweeps every un-attributed client-visible trace.
	BackfillScopeAll = "all"
)

// Parse job lanes.
const (
	ParsePriorityFresh    = "fresh"
	ParsePriorityBackfill = "backfill"
)

// Bounds. The intervals have a floor because a zero interval would spin the
// worker, and the batch sizes have a ceiling because one claim holds a database
// transaction's worth of rows and the whole batch is processed serially.
const (
	minParseIntervalMs      = 200
	maxParseIntervalMs      = 3_600_000
	minParseBatchSize       = 1
	maxParseBatchSize       = 500
	minParseMaxAttempts     = 1
	maxParseMaxAttempts     = 20
	minBackfillBatchSize    = 1
	maxBackfillBatchSize    = 200
	minBackfillChunkSize    = 1
	maxBackfillChunkSize    = 5000
	minBackfillLowWatermark = 1
	maxBackfillLowWatermark = 10000
)

// DefaultAnalysisQueueSettings returns the pre-existing hardcoded behaviour plus
// a historical lane that is on but slow.
func DefaultAnalysisQueueSettings() AnalysisQueueSettings {
	return AnalysisQueueSettings{
		ParseBatchSize:       10,
		ParseIntervalMs:      5000,
		ParseMaxAttempts:     3,
		BackfillEnabled:      true,
		BackfillBatchSize:    2,
		BackfillIntervalMs:   5000,
		BackfillChunkSize:    1000,
		BackfillLowWatermark: 200,
		BackfillScope:        BackfillScopeDeclarers,
		AnalysisBatchSize:    5,
		AnalysisIntervalMs:   5000,
	}
}

// NormalizeAnalysisQueueSettings fills zero fields from the defaults and clamps
// the rest into the allowed range. A stored row written by an older build (or
// hand-edited) must never be able to stall or spin a worker.
func NormalizeAnalysisQueueSettings(settings AnalysisQueueSettings) AnalysisQueueSettings {
	defaults := DefaultAnalysisQueueSettings()
	if settings.ParseBatchSize == 0 {
		settings.ParseBatchSize = defaults.ParseBatchSize
	}
	if settings.ParseIntervalMs == 0 {
		settings.ParseIntervalMs = defaults.ParseIntervalMs
	}
	if settings.ParseMaxAttempts == 0 {
		settings.ParseMaxAttempts = defaults.ParseMaxAttempts
	}
	if settings.BackfillBatchSize == 0 {
		settings.BackfillBatchSize = defaults.BackfillBatchSize
	}
	if settings.BackfillIntervalMs == 0 {
		settings.BackfillIntervalMs = defaults.BackfillIntervalMs
	}
	if settings.BackfillChunkSize == 0 {
		settings.BackfillChunkSize = defaults.BackfillChunkSize
	}
	if settings.BackfillLowWatermark == 0 {
		settings.BackfillLowWatermark = defaults.BackfillLowWatermark
	}
	if settings.AnalysisBatchSize == 0 {
		settings.AnalysisBatchSize = defaults.AnalysisBatchSize
	}
	if settings.AnalysisIntervalMs == 0 {
		settings.AnalysisIntervalMs = defaults.AnalysisIntervalMs
	}
	if settings.BackfillScope == "" {
		settings.BackfillScope = defaults.BackfillScope
	}
	settings.ParseBatchSize = clampInt(settings.ParseBatchSize, minParseBatchSize, maxParseBatchSize)
	settings.ParseIntervalMs = clampInt(settings.ParseIntervalMs, minParseIntervalMs, maxParseIntervalMs)
	settings.ParseMaxAttempts = clampInt(settings.ParseMaxAttempts, minParseMaxAttempts, maxParseMaxAttempts)
	settings.BackfillBatchSize = clampInt(settings.BackfillBatchSize, minBackfillBatchSize, maxBackfillBatchSize)
	settings.BackfillIntervalMs = clampInt(settings.BackfillIntervalMs, minParseIntervalMs, maxParseIntervalMs)
	settings.BackfillChunkSize = clampInt(settings.BackfillChunkSize, minBackfillChunkSize, maxBackfillChunkSize)
	settings.BackfillLowWatermark = clampInt(settings.BackfillLowWatermark, minBackfillLowWatermark, maxBackfillLowWatermark)
	settings.AnalysisBatchSize = clampInt(settings.AnalysisBatchSize, minParseBatchSize, maxParseBatchSize)
	settings.AnalysisIntervalMs = clampInt(settings.AnalysisIntervalMs, minParseIntervalMs, maxParseIntervalMs)
	if settings.BackfillScope != BackfillScopeAll {
		settings.BackfillScope = BackfillScopeDeclarers
	}
	return settings
}

// ValidateAnalysisQueueSettings rejects a payload a caller should fix instead of
// silently clamping, so an operator who typed 0 for an interval is told why.
func ValidateAnalysisQueueSettings(settings AnalysisQueueSettings) string {
	if settings.ParseBatchSize < minParseBatchSize || settings.ParseBatchSize > maxParseBatchSize {
		return "parse_batch_size must be between 1 and 500"
	}
	if settings.ParseIntervalMs < minParseIntervalMs || settings.ParseIntervalMs > maxParseIntervalMs {
		return "parse_interval_ms must be between 200 and 3600000"
	}
	if settings.ParseMaxAttempts < minParseMaxAttempts || settings.ParseMaxAttempts > maxParseMaxAttempts {
		return "parse_max_attempts must be between 1 and 20"
	}
	if settings.BackfillBatchSize < minBackfillBatchSize || settings.BackfillBatchSize > maxBackfillBatchSize {
		return "backfill_batch_size must be between 1 and 200"
	}
	if settings.BackfillIntervalMs < minParseIntervalMs || settings.BackfillIntervalMs > maxParseIntervalMs {
		return "backfill_interval_ms must be between 200 and 3600000"
	}
	if settings.BackfillChunkSize < minBackfillChunkSize || settings.BackfillChunkSize > maxBackfillChunkSize {
		return "backfill_chunk_size must be between 1 and 5000"
	}
	if settings.BackfillLowWatermark < minBackfillLowWatermark || settings.BackfillLowWatermark > maxBackfillLowWatermark {
		return "backfill_low_watermark must be between 1 and 10000"
	}
	if settings.BackfillScope != BackfillScopeDeclarers && settings.BackfillScope != BackfillScopeAll {
		return `backfill_scope must be "declarers" or "all"`
	}
	if settings.AnalysisBatchSize < minParseBatchSize || settings.AnalysisBatchSize > maxParseBatchSize {
		return "analysis_batch_size must be between 1 and 500"
	}
	if settings.AnalysisIntervalMs < minParseIntervalMs || settings.AnalysisIntervalMs > maxParseIntervalMs {
		return "analysis_interval_ms must be between 200 and 3600000"
	}
	return ""
}

// LoadAnalysisQueueSettings reads the stored policy, falling back to the
// defaults when the row is missing or unreadable. A broken row must not stop the
// queue from draining.
func (s *Store) LoadAnalysisQueueSettings(ctx context.Context) AnalysisQueueSettings {
	var settings AnalysisQueueSettings
	found, err := s.LoadAppSettingJSON(ctx, AnalysisQueueSettingsKey, &settings)
	if err != nil || !found {
		return DefaultAnalysisQueueSettings()
	}
	return NormalizeAnalysisQueueSettings(settings)
}

// SaveAnalysisQueueSettings stores a validated policy.
func (s *Store) SaveAnalysisQueueSettings(ctx context.Context, settings AnalysisQueueSettings) error {
	settings = NormalizeAnalysisQueueSettings(settings)
	settings.UpdatedAt = time.Now().UTC()
	return s.SaveAppSettingJSON(ctx, AnalysisQueueSettingsKey, settings)
}

func clampInt(value, min, max int) int {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

// ParseJobLane normalises a lane name, mapping anything unknown to fresh so a
// bad value can never hide work from the historical lane.
func ParseJobLane(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), ParsePriorityBackfill) {
		return ParsePriorityBackfill
	}
	return ParsePriorityFresh
}

// BackfillCursor is how far the continuous historical sweep has walked back.
//
// The sweep is not a one-shot request: the planner keeps a queue of recent
// un-attributed traces topped up and walks backwards through recorded_at until
// there is nothing older left. The cursor is a terminal watermark: all in-scope
// traces newer than it have reached a terminal parse state in this generation
// (parsed, degraded, or failed after parse_max_attempts), or are attributed. It
// only advances over traces in that state, so an in-flight trace blocks it and a
// failed trace is retried while attempts remain or recorded as failed at the
// cap - it is never skipped silently.
//
// The generation start makes the watermark unambiguous across restarts and
// scope changes: a parse job that finished before the generation began may
// predate project attribution, so it is re-run rather than mistaken for "this
// trace declares nothing". The scope is stored with the cursor because a cursor
// built under one scope says nothing about another; switching scope resets both
// the cursor and the completion marker.
//
// A completed sweep stays completed. Re-deriving history after the extractor
// changes is an explicit decision, so the panel offers a reset that clears the
// cursor and starts the walk again from the newest trace.
type BackfillCursor struct {
	// ProjectThrough is the recorded_at of the oldest trace the sweep has
	// settled. Only traces strictly older are selected next.
	ProjectThrough time.Time `json:"project_through,omitempty"`
	// ProjectThroughTrace breaks the tie when several traces share that
	// timestamp. Without it, a chunk that ended in the middle of a burst - many
	// requests recorded in the same microsecond - would move the cursor past the
	// traces that did not fit in the chunk, and they would never be swept.
	ProjectThroughTrace string `json:"project_through_trace,omitempty"`
	// GenerationStartedAt is when this sweep generation began. It is also the
	// upper bound while ProjectThrough is zero: history recorded after the
	// generation began is fresh traffic, handled by the fresh lane.
	GenerationStartedAt time.Time `json:"generation_started_at,omitempty"`
	// Scope is the backfill scope this cursor belongs to. A cursor from another
	// scope is stale and must be reset instead of resumed.
	Scope string `json:"scope,omitempty"`
	// CompletedAt is set when a pass found nothing left to queue.
	CompletedAt time.Time `json:"completed_at,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

// IsLegacy reports whether this cursor was written before the generation and
// scope markers existed, i.e. by the earlier "advance on enqueue" sweep.
//
// Such a cursor cannot prove that its watermark did not skip a failed or
// in-flight trace, nor that a completed sweep belongs to the current scope. The
// planner therefore invalidates a legacy cursor once on upgrade and starts one
// fresh generation instead of trusting it.
func (c BackfillCursor) IsLegacy() bool {
	if c.Scope != "" || !c.GenerationStartedAt.IsZero() {
		return false
	}
	return !c.ProjectThrough.IsZero() || c.ProjectThroughTrace != "" ||
		!c.CompletedAt.IsZero() || !c.UpdatedAt.IsZero()
}

// MarshalJSON omits the timestamps the sweep has not reached.
//
// `omitempty` does nothing for a time.Time (a struct is never "empty"), so a
// zero cursor used to serialize as `{"project_through":"0001-01-01T00:00:00Z"}`
// and the Monitor read a zero as a real timestamp - the panel said the sweep was
// complete before it had started. The wire form is what the page believes.
func (c BackfillCursor) MarshalJSON() ([]byte, error) {
	type wire struct {
		ProjectThrough      *time.Time `json:"project_through,omitempty"`
		ProjectThroughTrace string     `json:"project_through_trace,omitempty"`
		GenerationStartedAt *time.Time `json:"generation_started_at,omitempty"`
		Scope               string     `json:"scope,omitempty"`
		CompletedAt         *time.Time `json:"completed_at,omitempty"`
		UpdatedAt           *time.Time `json:"updated_at,omitempty"`
	}
	payload := wire{ProjectThroughTrace: c.ProjectThroughTrace, Scope: c.Scope}
	if !c.ProjectThrough.IsZero() {
		payload.ProjectThrough = &c.ProjectThrough
	}
	if !c.GenerationStartedAt.IsZero() {
		payload.GenerationStartedAt = &c.GenerationStartedAt
	}
	if !c.CompletedAt.IsZero() {
		payload.CompletedAt = &c.CompletedAt
	}
	if !c.UpdatedAt.IsZero() {
		payload.UpdatedAt = &c.UpdatedAt
	}
	return json.Marshal(payload)
}

// AnalysisBackfillStateKey stores the cursor.
const AnalysisBackfillStateKey = "analysis.backfill"

// LoadBackfillState reads the cursor, returning the zero value when the sweep
// has never run or was reset.
func (s *Store) LoadBackfillState(ctx context.Context) BackfillCursor {
	var state BackfillCursor
	found, err := s.LoadAppSettingJSON(ctx, AnalysisBackfillStateKey, &state)
	if err != nil || !found {
		return BackfillCursor{}
	}
	return state
}

// SaveBackfillState stores the cursor.
func (s *Store) SaveBackfillState(ctx context.Context, state BackfillCursor) error {
	state.UpdatedAt = time.Now().UTC()
	return s.SaveAppSettingJSON(ctx, AnalysisBackfillStateKey, state)
}

// LockBackfillState acquires the in-process lock that serializes the planner's
// load -> sweep -> save transition with ResetBackfillState. The returned
// function releases it.
//
// The lock is process-local like ConfigurationTransaction's configMu: a
// second serve process sharing the database is not fenced. Callers must not
// acquire another lock that the planner needs while holding it.
func (s *Store) LockBackfillState() func() {
	if s == nil || s.shared == nil {
		return func() {}
	}
	s.shared.backfillMu.Lock()
	return s.shared.backfillMu.Unlock
}

// ResetBackfillState clears the cursor so the next planner pass starts a new
// generation from the newest trace. It does not delete any derived row: the
// sweep only queues work. It waits for an in-flight planner transition so a
// planner pass that loaded the old cursor cannot save it back after the reset.
func (s *Store) ResetBackfillState(ctx context.Context) error {
	unlock := s.LockBackfillState()
	defer unlock()
	return s.ResetBackfillStateLocked(ctx)
}

// ResetBackfillStateLocked is ResetBackfillState for a caller that already
// holds LockBackfillState. The scope-change PATCH path takes the lock before its
// transaction reads settings: on SQLite a transaction that reads first and then
// waits for the planner would still hold the old snapshot when it later writes,
// and the write fails with a busy-snapshot error. Callers must hold the lock
// across both the reset and the surrounding settings commit.
func (s *Store) ResetBackfillStateLocked(ctx context.Context) error {
	_, err := s.DeleteAppSetting(ctx, AnalysisBackfillStateKey)
	return err
}
