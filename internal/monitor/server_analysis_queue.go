package monitor

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/redaction"
	"github.com/kingfs/Trajecta/internal/store"
)

// analysisQueueDepth is what the queue panel shows next to the controls.
//
// Only counts that are cheap are taken: the two queued lanes, the running
// claims and the failed rows. A "total remaining" figure would have to scan the
// log index, and the projects page already answers "how much is attributed".
type analysisQueueDepth struct {
	FreshQueued     int `json:"fresh_queued"`
	FreshRunning    int `json:"fresh_running"`
	BackfillQueued  int `json:"backfill_queued"`
	BackfillRunning int `json:"backfill_running"`
	Running         int `json:"running"`
	Failed          int `json:"failed"`
	Attributed      int `json:"attributed"`

	// AnalysisQueued and AnalysisRunning are the reanalysis task ledger's
	// queued/running counts; Fresh/Backfill/Running above cover parse_jobs.
	AnalysisQueued  int `json:"analysis_queued"`
	AnalysisRunning int `json:"analysis_running"`
	// OldestQueuedAgeSeconds is the age of the oldest queued row across both
	// ledgers (0 when nothing is queued or the wait is under one second). The
	// per-ledger fields break the wait down so an operator can see which queue
	// is backing up.
	OldestQueuedAgeSeconds         int64 `json:"oldest_queued_age_seconds"`
	OldestParseQueuedAgeSeconds    int64 `json:"oldest_parse_queued_age_seconds"`
	OldestAnalysisQueuedAgeSeconds int64 `json:"oldest_analysis_queued_age_seconds"`
	// StuckRunningThresholdSeconds is the fixed visibility threshold
	// (store.DefaultStuckRunningThreshold). Stuck counts are running rows older
	// than that threshold; they are a manual-recovery hint, not a lease.
	StuckRunningThresholdSeconds int64 `json:"stuck_running_threshold_seconds"`
	StuckRunning                 int   `json:"stuck_running"`
	StuckParseRunning            int   `json:"stuck_parse_running"`
	StuckAnalysisRunning         int   `json:"stuck_analysis_running"`
}

// analysisQueueView is the settings row plus the live depth and whether this
// process has a worker attached to apply a change.
type analysisQueueView struct {
	store.AnalysisQueueSettings
	Queue           analysisQueueDepth   `json:"queue"`
	Backfill        store.BackfillCursor `json:"backfill"`
	RuntimeAttached bool                 `json:"runtime_attached"`
	// Stats is present only when the caller asks for it with
	// ?include_stats=1: it carries deployment transport facts and live JetStream
	// topic state. Other readers of this endpoint (the Live page, the service
	// status panel) keep the light payload.
	Stats *analysisQueueStats `json:"stats,omitempty"`
}

// QueueTransport is the deployment-level queue transport shown read-only in
// the Monitor. The external URL is redacted before it leaves the API.
type QueueTransport struct {
	// Backend is the configured messaging backend ("nats" or "memory"). It is
	// additive: older NATS deployments only populate Mode, so readers that do
	// not know the field keep working.
	Backend          string `json:"backend,omitempty"`
	Mode             string `json:"mode,omitempty"`
	StreamPrefix     string `json:"stream_prefix,omitempty"`
	Connected        *bool  `json:"connected,omitempty"`
	EmbeddedStoreDir string `json:"embedded_store_dir,omitempty"`
	ExternalURL      string `json:"external_url,omitempty"`
}

type analysisQueueStats struct {
	Transport QueueTransport       `json:"transport"`
	Topics    []analysisQueueTopic `json:"topics"`
	Error     string               `json:"error,omitempty"`
}

type analysisQueueTopic struct {
	Topic       string `json:"topic"`
	Stream      string `json:"stream"`
	Subject     string `json:"subject"`
	Messages    uint64 `json:"messages"`
	Bytes       uint64 `json:"bytes"`
	Consumers   int    `json:"consumers"`
	Consumer    string `json:"consumer,omitempty"`
	Pending     uint64 `json:"pending"`
	AckPending  int    `json:"ack_pending"`
	Redelivered int    `json:"redelivered"`
	Error       string `json:"error,omitempty"`
}

type analysisQueueOptions struct {
	transport QueueTransport
	stats     queue.StatsProvider
}

type analysisQueuePatch struct {
	ParseMaxAttempts     *int    `json:"parse_max_attempts,omitempty"`
	BackfillEnabled      *bool   `json:"backfill_enabled,omitempty"`
	BackfillBatchSize    *int    `json:"backfill_batch_size,omitempty"`
	BackfillIntervalMs   *int    `json:"backfill_interval_ms,omitempty"`
	BackfillChunkSize    *int    `json:"backfill_chunk_size,omitempty"`
	BackfillLowWatermark *int    `json:"backfill_low_watermark,omitempty"`
	BackfillScope        *string `json:"backfill_scope,omitempty"`
}

// analysisQueuePatchRejection aborts a PATCH when its merged result is invalid.
type analysisQueuePatchRejection struct {
	status int
	body   any
}

func (e *analysisQueuePatchRejection) Error() string { return "analysis queue patch rejected" }

// analysisQueueAPIHandler reads and writes the parse/backfill policy.
//
// The policy lives in `app_settings` rather than YAML because the right rate
// depends on the deployment's disk and database headroom at the moment: an
// operator who starts a large historical backfill needs to slow it down without
// a redeploy, and the next operator needs the same knob to speed it back up.
// A PATCH applies to the running worker immediately when one is attached; the
// stored row is what a restart picks up. Fresh parse and reanalysis are
// dispatched through the queue, so only backfill pacing and parse retry bounds
// remain here.
func analysisQueueAPIHandler(st *store.Store, settings *observeworker.RuntimeSettings, opts ...analysisQueueOptions) http.HandlerFunc {
	var option analysisQueueOptions
	if len(opts) > 0 {
		option = opts[0]
	}
	// The configuration transaction orders the database writes. This mutex keeps
	// the runtime publication in the same order as the commits: without it a
	// fast second PATCH could publish before a slower first one and leave the
	// worker pacing on the older policy. It also makes concurrent PATCHes merge
	// deterministically instead of one overwriting the other's change.
	var patchMu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/reset-backfill") {
			// Share the PATCH mutex so a reset cannot interleave with a scope
			// change's settings + cursor reset; the store lock additionally
			// orders it against the planner's load -> sweep -> save cycle.
			patchMu.Lock()
			defer patchMu.Unlock()
			err := st.ConfigurationTransaction(r.Context(), func(tx *store.Store, commit func() error) error {
				if err := tx.ResetBackfillState(r.Context()); err != nil {
					return err
				}
				opaudit.SetChangeSummary(r.Context(), map[string]any{"reset_backfill": true})
				if err := opaudit.RecordSuccessInTx(r.Context(), opaudit.NewRecorder(st), tx); err != nil {
					return err
				}
				return commit()
			})
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			opaudit.MarkHandled(r.Context())
			writeJSON(w, http.StatusOK, analysisQueueView{
				AnalysisQueueSettings: st.LoadAnalysisQueueSettings(r.Context()),
				Queue:                 analysisQueueDepthFor(r.Context(), st),
				Backfill:              store.BackfillCursor{},
				RuntimeAttached:       settings != nil,
			})
			return
		}
		switch r.Method {
		case http.MethodGet:
			current := st.LoadAnalysisQueueSettings(r.Context())
			if settings != nil {
				current = settings.Get()
			}
			view := analysisQueueView{
				AnalysisQueueSettings: current,
				Queue:                 analysisQueueDepthFor(r.Context(), st),
				Backfill:              st.LoadBackfillState(r.Context()),
				RuntimeAttached:       settings != nil,
			}
			if includeQueueStats(r) {
				view.Stats = analysisQueueStatsFor(r.Context(), option.transport, option.stats)
			}
			writeJSON(w, http.StatusOK, view)
		case http.MethodPatch:
			var patch analysisQueuePatch
			if err := httpx.DecodeJSON(w, r, &patch, httpx.DefaultMaxBodyBytes); err != nil {
				writeJSON(w, httpx.StatusForError(err), map[string]string{"error": "invalid analysis queue payload"})
				return
			}
			patchMu.Lock()
			defer patchMu.Unlock()
			var saved store.AnalysisQueueSettings
			var backfillUnlock func()
			defer func() {
				if backfillUnlock != nil {
					backfillUnlock()
				}
			}()
			// Read-merge-write inside the configuration transaction: two
			// concurrent PATCHes are serialized with each other and with other
			// management writes, so both changes survive instead of the later
			// writer replacing a snapshot that predates the earlier one. The
			// payload `version` in app_settings is a schema shape version, not
			// this concurrency revision.
			err := st.ConfigurationTransaction(r.Context(), func(tx *store.Store, commit func() error) error {
				// Take the planner lock before the transaction's first read: the
				// planner may be committing analysis.backfill, and a SQLite
				// transaction that reads first and then waits for this lock would
				// hold a stale snapshot and fail when it later writes.
				backfillUnlock = tx.LockBackfillState()
				current := tx.LoadAnalysisQueueSettings(r.Context())
				merged := mergeAnalysisQueuePatch(current, patch)
				if message := store.ValidateAnalysisQueueSettings(merged); message != "" {
					return &analysisQueuePatchRejection{status: http.StatusBadRequest, body: map[string]string{"error": message}}
				}
				if merged.BackfillScope != current.BackfillScope {
					// The cursor is only meaningful for the scope that built it.
					// Clearing CompletedAt alone would leave the old cursor in
					// place and the next planner pass would immediately finish
					// without scanning the newly included traces, so reset both.
					if err := tx.ResetBackfillStateLocked(r.Context()); err != nil {
						return err
					}
				}
				if err := tx.SaveAnalysisQueueSettings(r.Context(), merged); err != nil {
					return err
				}
				saved = tx.LoadAnalysisQueueSettings(r.Context())
				opaudit.SetChangeSummary(r.Context(), analysisQueueAuditSummary(current, saved))
				if err := opaudit.RecordSuccessInTx(r.Context(), opaudit.NewRecorder(st), tx); err != nil {
					return err
				}
				return commit()
			})
			// Release only after ConfigurationTransaction returns, so the lock
			// covers both the commit (or rollback) and the reset inside it.
			if backfillUnlock != nil {
				backfillUnlock()
				backfillUnlock = nil
			}
			if err != nil {
				var rejection *analysisQueuePatchRejection
				if errors.As(err, &rejection) {
					writeJSON(w, rejection.status, rejection.body)
					return
				}
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			opaudit.MarkHandled(r.Context())
			// Publish before answering: a control that claims to have taken
			// effect must already be pacing the loop when the response lands.
			if settings != nil {
				settings.Set(saved)
			}
			writeJSON(w, http.StatusOK, analysisQueueView{
				AnalysisQueueSettings: saved,
				Queue:                 analysisQueueDepthFor(r.Context(), st),
				Backfill:              st.LoadBackfillState(r.Context()),
				RuntimeAttached:       settings != nil,
			})
		default:
			http.NotFound(w, r)
		}
	}
}

func mergeAnalysisQueuePatch(current store.AnalysisQueueSettings, patch analysisQueuePatch) store.AnalysisQueueSettings {
	if patch.ParseMaxAttempts != nil {
		current.ParseMaxAttempts = *patch.ParseMaxAttempts
	}
	if patch.BackfillEnabled != nil {
		current.BackfillEnabled = *patch.BackfillEnabled
	}
	if patch.BackfillBatchSize != nil {
		current.BackfillBatchSize = *patch.BackfillBatchSize
	}
	if patch.BackfillIntervalMs != nil {
		current.BackfillIntervalMs = *patch.BackfillIntervalMs
	}
	if patch.BackfillChunkSize != nil {
		current.BackfillChunkSize = *patch.BackfillChunkSize
	}
	if patch.BackfillLowWatermark != nil {
		current.BackfillLowWatermark = *patch.BackfillLowWatermark
	}
	if patch.BackfillScope != nil {
		current.BackfillScope = *patch.BackfillScope
	}
	return current
}

// analysisQueueDepthFor collects the counters, degrading to zero rather than
// failing the whole panel when one query is unhappy.
func analysisQueueDepthFor(ctx context.Context, st *store.Store) analysisQueueDepth {
	return analysisQueueDepthAt(ctx, st, time.Now().UTC())
}

// analysisQueueDepthAt is analysisQueueDepthFor with an explicit clock so the
// aging fields can be asserted deterministically in tests.
func analysisQueueDepthAt(ctx context.Context, st *store.Store, now time.Time) analysisQueueDepth {
	var depth analysisQueueDepth
	if count, err := st.CountParseJobs("queued", store.ParsePriorityFresh); err == nil {
		depth.FreshQueued = count
	}
	if count, err := st.CountParseJobs("queued", store.ParsePriorityBackfill); err == nil {
		depth.BackfillQueued = count
	}
	if count, err := st.CountParseJobs("running", store.ParsePriorityFresh); err == nil {
		depth.FreshRunning = count
	}
	if count, err := st.CountParseJobs("running", store.ParsePriorityBackfill); err == nil {
		depth.BackfillRunning = count
	}
	depth.Running = depth.FreshRunning + depth.BackfillRunning
	if count, err := st.CountParseJobs("failed", ""); err == nil {
		depth.Failed = count
	}
	if count, err := st.CountDeclaredTraceProjects(); err == nil {
		depth.Attributed = count
	}
	if count, err := st.CountAnalysisJobs(store.AnalysisJobStatusQueued); err == nil {
		depth.AnalysisQueued = count
	}
	if count, err := st.CountAnalysisJobs(store.AnalysisJobStatusRunning); err == nil {
		depth.AnalysisRunning = count
	}
	depth.OldestQueuedAgeSeconds, depth.OldestParseQueuedAgeSeconds, depth.OldestAnalysisQueuedAgeSeconds = oldestQueuedAges(now, st)
	depth.StuckRunningThresholdSeconds = int64(store.DefaultStuckRunningThreshold / time.Second)
	cutoff := now.Add(-store.DefaultStuckRunningThreshold)
	if count, err := st.CountStuckRunningParseJobs(cutoff); err == nil {
		depth.StuckParseRunning = count
	}
	if count, err := st.CountStuckRunningAnalysisJobs(cutoff); err == nil {
		depth.StuckAnalysisRunning = count
	}
	depth.StuckRunning = depth.StuckParseRunning + depth.StuckAnalysisRunning
	return depth
}

// oldestQueuedAges returns the overall oldest wait plus each ledger's oldest
// wait, in whole seconds. A query failure degrades that ledger to zero, like
// the other depth counters.
func oldestQueuedAges(now time.Time, st *store.Store) (overall, parse, analysis int64) {
	age := func(at time.Time) int64 {
		if at.IsZero() {
			return 0
		}
		elapsed := now.Sub(at)
		if elapsed <= 0 {
			return 0
		}
		return int64(elapsed / time.Second)
	}
	if job, ok, err := st.OldestQueuedParseJob(); err == nil && ok {
		parse = age(job.UpdatedAt)
	}
	if job, ok, err := st.OldestQueuedAnalysisJob(); err == nil && ok {
		analysis = age(job.UpdatedAt)
	}
	overall = parse
	if analysis > overall {
		overall = analysis
	}
	return overall, parse, analysis
}

func includeQueueStats(r *http.Request) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("include_stats"))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

// analysisQueueStatsFor merges deployment transport facts with one live broker
// snapshot. A provider failure is data on the response, never a failed page
// read: the settings and ledger counts are still useful while NATS is down.
func analysisQueueStatsFor(ctx context.Context, transport QueueTransport, provider queue.StatsProvider) *analysisQueueStats {
	rawExternalURL := transport.ExternalURL
	if transport.Backend == config.QueueBackendMemory || transport.Mode == "memory" {
		transport.EmbeddedStoreDir = ""
		transport.ExternalURL = ""
		transport.StreamPrefix = ""
	} else if transport.Mode == config.QueueModeExternal {
		transport.EmbeddedStoreDir = ""
	} else if transport.Mode == config.QueueModeEmbedded {
		transport.ExternalURL = ""
	}
	if transport.ExternalURL != "" {
		transport.ExternalURL = redactQueueURL(transport.ExternalURL)
	}
	out := &analysisQueueStats{
		Transport: transport,
		Topics:    make([]analysisQueueTopic, 0),
	}
	if provider == nil {
		out.Error = "queue statistics are unavailable"
		return out
	}
	snapshot, err := provider.Stats(ctx)
	connected := snapshot.Connected
	out.Transport.Connected = &connected
	if err != nil {
		out.Error = redactQueueError(err.Error(), rawExternalURL)
	}
	for _, topic := range snapshot.Topics {
		out.Topics = append(out.Topics, analysisQueueTopic{
			Topic:       topic.Topic,
			Stream:      topic.Stream,
			Subject:     topic.Subject,
			Messages:    topic.Messages,
			Bytes:       topic.Bytes,
			Consumers:   topic.Consumers,
			Consumer:    topic.Consumer,
			Pending:     topic.Pending,
			AckPending:  topic.AckPending,
			Redelivered: topic.Redelivered,
			Error:       redactQueueError(topic.Error, rawExternalURL),
		})
	}
	return out
}

var queueErrorURLPattern = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s"'<>]+`)

// redactQueueURL hides userinfo entirely and delegates query redaction to the
// shared display-URL helper. NATS URLs may carry a token as the username, so
// keeping the username is not safe here.
func redactQueueURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "(invalid)"
	}
	if parsed.User != nil {
		parsed.User = url.UserPassword("REDACTED", "REDACTED")
	}
	return redaction.DisplayURL(parsed.String())
}

// redactQueueError strips credentials from a broker error before it reaches the
// browser. NATS errors normally name the server address, but a dial failure can
// echo the configured URL, which may embed credentials. Each URL-shaped token
// is redacted as a whole (so a password containing '@' or a query token cannot
// slip through) and the remaining text goes through the shared metadata
// redactor.
func redactQueueError(message, rawURL string) string {
	if message == "" {
		return ""
	}
	if rawURL != "" {
		message = strings.ReplaceAll(message, rawURL, redactQueueURL(rawURL))
	}
	message = queueErrorURLPattern.ReplaceAllStringFunc(message, func(token string) string {
		core := strings.TrimRight(token, ".,;:!?)]}")
		return redactQueueURL(core) + token[len(core):]
	})
	return redaction.MetadataText(message)
}
