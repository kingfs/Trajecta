package monitor

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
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
}

// analysisQueueView is the settings row plus the live depth and whether this
// process has a worker attached to apply a change.
type analysisQueueView struct {
	store.AnalysisQueueSettings
	Queue           analysisQueueDepth   `json:"queue"`
	Backfill        store.BackfillCursor `json:"backfill"`
	RuntimeAttached bool                 `json:"runtime_attached"`
}

type analysisQueuePatch struct {
	ParseBatchSize       *int    `json:"parse_batch_size,omitempty"`
	ParseIntervalMs      *int    `json:"parse_interval_ms,omitempty"`
	ParseMaxAttempts     *int    `json:"parse_max_attempts,omitempty"`
	BackfillEnabled      *bool   `json:"backfill_enabled,omitempty"`
	BackfillBatchSize    *int    `json:"backfill_batch_size,omitempty"`
	BackfillIntervalMs   *int    `json:"backfill_interval_ms,omitempty"`
	BackfillChunkSize    *int    `json:"backfill_chunk_size,omitempty"`
	BackfillLowWatermark *int    `json:"backfill_low_watermark,omitempty"`
	BackfillScope        *string `json:"backfill_scope,omitempty"`
	AnalysisBatchSize    *int    `json:"analysis_batch_size,omitempty"`
	AnalysisIntervalMs   *int    `json:"analysis_interval_ms,omitempty"`
}

// analysisQueuePatchRejection aborts a PATCH when its merged result is invalid.
type analysisQueuePatchRejection struct {
	status int
	body   any
}

func (e *analysisQueuePatchRejection) Error() string { return "analysis queue patch rejected" }

// analysisQueueAPIHandler reads and writes the two-lane parse policy.
//
// The policy lives in `app_settings` rather than YAML because the right rate
// depends on the deployment's disk and database headroom at the moment: an
// operator who starts a large historical backfill needs to slow it down without
// a redeploy, and the next operator needs the same knob to speed it back up.
// A PATCH applies to the running worker immediately when one is attached; the
// stored row is what a restart picks up.
func analysisQueueAPIHandler(st *store.Store, settings *observeworker.RuntimeSettings) http.HandlerFunc {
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
			writeJSON(w, http.StatusOK, analysisQueueView{
				AnalysisQueueSettings: current,
				Queue:                 analysisQueueDepthFor(r.Context(), st),
				Backfill:              st.LoadBackfillState(r.Context()),
				RuntimeAttached:       settings != nil,
			})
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
	if patch.ParseBatchSize != nil {
		current.ParseBatchSize = *patch.ParseBatchSize
	}
	if patch.ParseIntervalMs != nil {
		current.ParseIntervalMs = *patch.ParseIntervalMs
	}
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
	if patch.AnalysisBatchSize != nil {
		current.AnalysisBatchSize = *patch.AnalysisBatchSize
	}
	if patch.AnalysisIntervalMs != nil {
		current.AnalysisIntervalMs = *patch.AnalysisIntervalMs
	}
	return current
}

// analysisQueueDepthFor collects the counters, degrading to zero rather than
// failing the whole panel when one query is unhappy.
func analysisQueueDepthFor(ctx context.Context, st *store.Store) analysisQueueDepth {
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
	return depth
}
