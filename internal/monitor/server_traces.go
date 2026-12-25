// server_traces.go holds the trace list, the non-streaming trace subresource
// handlers and the delegation of the streaming detail reads to the transport.

package monitor

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/detector"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/reanalysis"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/transport/httpmonitor"
)

type listResponse struct {
	Items      []traceListItem `json:"items"`
	Stats      LogStats        `json:"stats"`
	Page       int             `json:"page"`
	PageSize   int             `json:"page_size"`
	Total      int             `json:"total"`
	TotalPages int             `json:"total_pages"`
	// NextCursor is the keyset position after the last item when another page
	// exists.
	// It is additive: the page/page_size contract above is unchanged.
	NextCursor  string    `json:"next_cursor,omitempty"`
	RefreshedAt time.Time `json:"refreshed_at"`
}

type LogStats struct {
	TotalRequest   int       `json:"total_request"`
	AvgTTFT        int       `json:"avg_ttft"`
	TotalTokens    int       `json:"total_tokens"`
	SuccessRequest int       `json:"success_request"`
	FailedRequest  int       `json:"failed_request"`
	SuccessRate    float64   `json:"success_rate"`
	CurrentRPM     int       `json:"current_rpm"`
	CurrentTPM     int       `json:"current_tpm"`
	AvgRPM         float64   `json:"avg_rpm"`
	AvgTPM         float64   `json:"avg_tpm"`
	RatesSampledAt time.Time `json:"rates_sampled_at,omitempty"`
}

func listAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}

		page := parseInt(r.URL.Query().Get("page"), 1)
		pageSize := parsePageSize(r.URL.Query().Get("page_size"))
		cursor, err := store.DecodeCursor(r.URL.Query().Get("cursor"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if !cursor.RecordedAt.IsZero() && page > 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cursor and page>1 are mutually exclusive"})
			return
		}
		filter := parseListFilter(r)
		var result store.ListPageResult
		if !cursor.RecordedAt.IsZero() {
			result, err = st.ListPageAfter(pageSize, filter, cursor)
		} else {
			result, err = st.ListPage(page, pageSize, filter)
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query error: " + err.Error()})
			return
		}
		stats, err := st.Stats(filter)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "stats error: " + err.Error()})
			return
		}

		resp := listResponse{
			Page:       result.Page,
			PageSize:   result.PageSize,
			Total:      result.Total,
			TotalPages: result.TotalPages,
			Stats: LogStats{
				TotalRequest:   stats.TotalRequest,
				AvgTTFT:        stats.AvgTTFT,
				TotalTokens:    stats.TotalTokens,
				SuccessRequest: stats.SuccessRequest,
				FailedRequest:  stats.FailedRequest,
				SuccessRate:    stats.SuccessRate,
				CurrentRPM:     stats.CurrentRPM,
				CurrentTPM:     stats.CurrentTPM,
				AvgRPM:         stats.AvgRPM,
				AvgTPM:         stats.AvgTPM,
				RatesSampledAt: stats.RatesSampledAt,
			},
			RefreshedAt: time.Now().UTC(),
		}
		childrenByTrace, err := st.ListChildExchangesForEntries(result.Items)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query child exchanges: " + err.Error()})
			return
		}
		for _, entry := range result.Items {
			item := traceListItemFromEntry(entry)
			item.UpstreamCallCount = len(childrenByTrace[entry.ID])
			resp.Items = append(resp.Items, item)
		}
		if err := attachTraceAudit(st, resp.Items); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query trace audit: " + err.Error()})
			return
		}
		attachTracePreviews(resp.Items)
		if result.HasMore && len(result.Items) > 0 {
			last := result.Items[len(result.Items)-1]
			resp.NextCursor = store.EncodeCursor(store.TraceCursor{
				RecordedAt: last.Header.Meta.Time,
				TraceID:    last.ID,
			})
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func traceAPIHandlerWithSuppression(st *store.Store, rtr *router.Router, suppressed func(rule string, value []byte) bool, detectors ...*detector.Runtime) http.HandlerFunc {
	var det *detector.Runtime
	if len(detectors) > 0 {
		det = detectors[0]
	}
	reads := query.NewTraceReadService(query.TraceReadOptions{
		Store:        st,
		Router:       rtr,
		Suppressed:   suppressed,
		Detectors:    det,
		ParserEngine: currentObservationParserEngine,
	})
	return httpmonitor.NewTraceAPIHandler(reads, legacyTraceAPIHandler(st, suppressed, det))
}

// legacyTraceAPIHandler serves the trace-scoped endpoints outside the streaming
// detail read path (trajectory, session-steps, findings, resources, download and
// the reparse actions). The four read routes are claimed by the transport first.
func legacyTraceAPIHandler(st *store.Store, suppressed func(rule string, value []byte) bool, det *detector.Runtime) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		path := strings.TrimPrefix(pathClean(r.URL.Path), "/api/traces/")
		path = strings.Trim(path, "/")
		if path == "" {
			http.NotFound(w, r)
			return
		}

		parts := strings.Split(path, "/")
		traceID := parts[0]
		entry, absPath, err := loadTrace(st, traceID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "trace not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		switch {
		case len(parts) == 2 && parts[1] == "trajectory" && r.Method == http.MethodGet:
			handleTraceTrajectory(w, r, entry)
		case len(parts) == 2 && parts[1] == "session-steps" && r.Method == http.MethodGet:
			handleTraceSessionSteps(w, r, st, entry)
		case len(parts) == 2 && parts[1] == "findings" && r.Method == http.MethodGet:
			handleTraceFindings(w, r, st, entry, det, suppressed)
		case len(parts) >= 4 && parts[1] == "findings" && parts[len(parts)-1] == "locate" && r.Method == http.MethodGet:
			// The id is everything between "findings/" and "/locate": a
			// synthetic XIR id carries a JSON path, and a decoded `/` inside it
			// must not turn the route into a 404.
			handleTraceFindingLocate(w, r, st, entry, strings.Join(parts[2:len(parts)-1], "/"))
		case len(parts) == 4 && parts[1] == "secret-masks" && parts[3] == "locate" && r.Method == http.MethodGet:
			handleTraceMaskLocate(w, r, st, entry, parts[2])
		case len(parts) == 2 && parts[1] == "resources" && r.Method == http.MethodGet:
			handleTraceResources(w, r, st, entry)
		case len(parts) == 3 && parts[1] == "resources" && parts[2] == "locate" && r.Method == http.MethodGet:
			handleTraceResourceLocate(w, r, st, entry)
		case len(parts) == 2 && parts[1] == "performance" && r.Method == http.MethodGet:
			handleTracePerformance(w, entry)
		case len(parts) == 2 && parts[1] == "download" && r.Method == http.MethodGet:
			serveTraceDownload(w, r, absPath)
		case len(parts) == 2 && parts[1] == "reparse" && r.Method == http.MethodPost:
			handleTraceReparse(w, r, st, entry)
		// The "scan" action was retired (P3): CLI `analyze scan` and the MCP
		// reanalyze tool call the reanalysis service directly.
		case len(parts) == 2 && parts[1] == "repair-usage" && r.Method == http.MethodPost:
			handleTraceRepairUsage(w, r, st, entry)
		case len(parts) == 2 && parts[1] == "reanalyze" && r.Method == http.MethodPost:
			handleTraceReanalyze(w, r, st, entry)
		default:
			http.NotFound(w, r)
		}
	}
}

func handleTraceReparse(w http.ResponseWriter, r *http.Request, st *store.Store, entry store.LogEntry) {
	req, ok := decodeReanalysisRequest(w, r)
	if !ok {
		return
	}
	opaudit.SetTarget(r.Context(), "trace", entry.ID, "")
	mode := requestMode(req.Mode, "sync")
	runTraceReanalysis(w, r, st, mode, map[string]any{
		"mode": mode,
		"scan": req.Scan,
	}, func(svc *reanalysis.Service) (store.AnalysisJobRecord, error) {
		return svc.EnqueueTraceReparse(entry.ID, reanalysis.TraceOptions{Scan: req.Scan})
	}, func(svc *reanalysis.Service) (reanalysis.Result, error) {
		return svc.ReparseTrace(r.Context(), entry.ID, reanalysis.TraceOptions{Scan: req.Scan})
	})
}

// loadTrace resolves one indexed trace for the route dispatcher. The not-found
// sentinel is translated back to os.ErrNotExist so the existing 404 branch and
// any caller that tests the historical error keep working.
func loadTrace(st *store.Store, traceID string) (store.LogEntry, string, error) {
	entry, absPath, err := query.LoadTrace(st, traceID)
	if errors.Is(err, query.ErrTraceNotFound) {
		return store.LogEntry{}, "", os.ErrNotExist
	}
	return entry, absPath, err
}

func handleTraceRepairUsage(w http.ResponseWriter, r *http.Request, st *store.Store, entry store.LogEntry) {
	req, ok := decodeReanalysisRequest(w, r)
	if !ok {
		return
	}
	mode := requestMode(req.Mode, "sync")
	if req.RewriteCassette && mode == "async" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rewrite_cassette is only supported in sync mode"})
		return
	}
	opaudit.SetTarget(r.Context(), "trace", entry.ID, "")
	runTraceReanalysis(w, r, st, mode, map[string]any{
		"mode":             mode,
		"rewrite_cassette": req.RewriteCassette,
	}, func(svc *reanalysis.Service) (store.AnalysisJobRecord, error) {
		return svc.EnqueueTraceRepairUsage(entry.ID)
	}, func(svc *reanalysis.Service) (reanalysis.Result, error) {
		return svc.RepairTraceUsage(r.Context(), entry.ID, reanalysis.RepairUsageOptions{RewriteCassette: req.RewriteCassette})
	})
}

// handleTraceObservation answers the protocol view of one trace.
//
// The node tree is parsed from the cassette on demand rather than read from the
// database. Storing it cost ~240 rows and ~1.4 MB per trace - 98% of the
// database's bytes - to serve this one view, and every re-analysis rewrote it.
// The cassette is already the source of truth for detail, so this reads it, which
// costs one sequential read of a file the operator is explicitly asking about.
//
// The stored summary is still used when it exists, so the view keeps reporting
// the parse that the worker recorded; a trace that was never parsed falls back to
// a live parse instead of the old "run analyze reparse first" dead end.
func handleTracePerformance(w http.ResponseWriter, entry store.LogEntry) {
	writeJSON(w, http.StatusOK, performanceResponse{
		ID:          entry.ID,
		Scope:       "trace",
		Performance: buildTracePerformance(entry),
	})
}

func buildUpstreamPerformance(item upstreamItem) performanceView {
	perf := performanceView{
		RequestCount:   item.RequestCount,
		SuccessRequest: item.SuccessRequest,
		FailedRequest:  item.FailedRequest,
		SuccessRate:    item.SuccessRate,
		TotalTokens:    item.TotalTokens,
		TTFTMs:         int64(item.AvgTTFT),
	}
	perf.Upstreams = []upstreamPerf{{
		ID:             item.ID,
		BaseURL:        item.BaseURL,
		ProviderPreset: item.ProviderPreset,
		RequestCount:   item.RequestCount,
		SuccessRequest: item.SuccessRequest,
		FailedRequest:  item.FailedRequest,
		SuccessRate:    item.SuccessRate,
		TotalTokens:    item.TotalTokens,
		AvgTTFT:        item.AvgTTFT,
		HealthState:    item.HealthState,
		ErrorRate:      item.ErrorRate,
		TimeoutRate:    item.TimeoutRate,
	}}
	return perf
}

func serveTraceDownload(w http.ResponseWriter, r *http.Request, absPath string) {
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(absPath)))
	http.ServeFile(w, r, absPath)
}
