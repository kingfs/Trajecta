// server_sessions.go holds the session list and detail handlers and their view types.

package monitor

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

type sessionListResponse struct {
	Items       []sessionListItem `json:"items"`
	Page        int               `json:"page"`
	PageSize    int               `json:"page_size"`
	Total       int               `json:"total"`
	TotalPages  int               `json:"total_pages"`
	RefreshedAt time.Time         `json:"refreshed_at"`
}

type sessionListItem struct {
	SessionID      string    `json:"session_id"`
	SessionSource  string    `json:"session_source"`
	RequestCount   int       `json:"request_count"`
	FirstSeen      time.Time `json:"first_seen"`
	LastSeen       time.Time `json:"last_seen"`
	LastModel      string    `json:"last_model"`
	Providers      []string  `json:"providers"`
	SuccessRequest int       `json:"success_request"`
	FailedRequest  int       `json:"failed_request"`
	SuccessRate    float64   `json:"success_rate"`
	TotalTokens    int       `json:"total_tokens"`
	AvgTTFT        int       `json:"avg_ttft"`
	TotalDuration  int64     `json:"total_duration_ms"`
	StreamCount    int       `json:"stream_count"`
	// Project is the project directory the client harness declared about
	// itself; nil when the traffic carried no declaration.
	Project *projectView `json:"project,omitempty"`
}

type sessionDetailResponse struct {
	Summary     sessionListItem       `json:"summary"`
	Project     *projectView          `json:"project,omitempty"`
	Breakdown   sessionBreakdownView  `json:"breakdown"`
	Timeline    []sessionTimelineItem `json:"timeline"`
	Performance performanceView       `json:"performance"`
	Analysis    []analysisRunView     `json:"analysis"`
	Traces      []traceListItem       `json:"traces"`
}

type sessionBreakdownView struct {
	Models       []sessionCountItem `json:"models"`
	Endpoints    []sessionCountItem `json:"endpoints"`
	FailedTraces int                `json:"failed_traces"`
}

type sessionCountItem struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

func sessionListAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}

		page := parseInt(r.URL.Query().Get("page"), 1)
		pageSize := parsePageSize(r.URL.Query().Get("page_size"))
		filter := parseListFilter(r)
		// `project` is session-scoped, so it is parsed here rather than in
		// parseListFilter: the trace list has no project facet, and a parameter
		// it silently ignored would read as a filter that did not work.
		filter.Project = strings.TrimSpace(r.URL.Query().Get("project"))
		result, err := st.ListSessionPage(page, pageSize, filter)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query error: " + err.Error()})
			return
		}

		resp := sessionListResponse{
			Page:        result.Page,
			PageSize:    result.PageSize,
			Total:       result.Total,
			TotalPages:  result.TotalPages,
			RefreshedAt: time.Now().UTC(),
		}
		for _, item := range result.Items {
			resp.Items = append(resp.Items, sessionSummaryItem(item))
		}
		if err := attachSessionProjects(st, resp.Items); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query session projects: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func sessionDetailAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectStructuralNonCanonicalWritePath(w, r) {
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}

		path := strings.TrimPrefix(pathClean(r.URL.Path), "/api/sessions/")
		path = strings.Trim(path, "/")
		parts := strings.Split(path, "/")
		sessionID := parts[0]
		if sessionID == "" || len(parts) > 2 {
			http.NotFound(w, r)
			return
		}
		if len(parts) == 2 {
			if parts[1] == "trajectory" {
				if r.Method != http.MethodGet {
					w.Header().Set("Allow", http.MethodGet)
					writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
					return
				}
				handleSessionTrajectory(w, r, st, sessionID)
				return
			}
			if parts[1] == "analysis" && r.Method == http.MethodGet {
				handleSessionAnalysis(w, r, st, sessionID)
				return
			}
			if parts[1] == "steps" && r.Method == http.MethodGet {
				handleSessionSteps(w, r, st, sessionID)
				return
			}
			if parts[1] == "reanalyze" && r.Method == http.MethodPost {
				handleSessionReanalyze(w, r, st, sessionID)
				return
			}
			http.NotFound(w, r)
			return
		}

		summary, err := st.GetSession(sessionID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query error: " + err.Error()})
			return
		}
		traces, err := st.ListTracesBySession(sessionID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query error: " + err.Error()})
			return
		}
		children, err := st.ListChildExchangesForEntries(traces)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query child exchanges: " + err.Error()})
			return
		}

		resp := sessionDetailResponse{
			Summary: sessionSummaryItem(summary),
		}
		if rollup, ok, err := st.GetSessionProject(sessionID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query session project: " + err.Error()})
			return
		} else if ok {
			resp.Project = projectViewFromSession(rollup)
		}
		for _, entry := range traces {
			item := traceListItemFromEntry(entry)
			for _, child := range children[entry.ID] {
				item.UpstreamCalls = append(item.UpstreamCalls, traceListItemFromEntry(child))
			}
			item.UpstreamCallCount = len(item.UpstreamCalls)
			resp.Traces = append(resp.Traces, item)
		}
		resp.Breakdown = buildSessionBreakdown(resp.Traces)
		resp.Timeline = buildSessionTimeline(resp.Traces)
		resp.Performance = buildAggregatePerformance(resp.Traces)
		if err := attachTraceAudit(st, resp.Traces); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query trace audit: " + err.Error()})
			return
		}
		attachTracePreviews(resp.Traces)
		if runs, err := st.ListAnalysisRuns(sessionID, "", "", 10); err == nil {
			resp.Analysis = analysisRunViews(runs)
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func sessionSummaryItem(summary store.SessionSummary) sessionListItem {
	return sessionListItem{
		SessionID:      summary.SessionID,
		SessionSource:  summary.SessionSource,
		RequestCount:   summary.RequestCount,
		FirstSeen:      summary.FirstSeen,
		LastSeen:       summary.LastSeen,
		LastModel:      summary.LastModel,
		Providers:      summary.Providers,
		SuccessRequest: summary.SuccessRequest,
		FailedRequest:  summary.FailedRequest,
		SuccessRate:    summary.SuccessRate,
		TotalTokens:    summary.TotalTokens,
		AvgTTFT:        summary.AvgTTFT,
		TotalDuration:  summary.TotalDuration,
		StreamCount:    summary.StreamCount,
	}
}

func buildSessionBreakdown(traces []traceListItem) sessionBreakdownView {
	modelCounts := map[string]int{}
	endpointCounts := map[string]int{}
	failed := 0
	for _, trace := range traces {
		model := firstNonEmpty(trace.Model, "unknown-model")
		endpoint := firstNonEmpty(trace.Endpoint, trace.Operation, trace.URL, "unknown-endpoint")
		modelCounts[model]++
		endpointCounts[endpoint]++
		if trace.StatusCode < 200 || trace.StatusCode >= 300 {
			failed++
		}
	}
	return sessionBreakdownView{
		Models:       sortSessionCounts(modelCounts),
		Endpoints:    sortSessionCounts(endpointCounts),
		FailedTraces: failed,
	}
}

func sortSessionCounts(counts map[string]int) []sessionCountItem {
	items := make([]sessionCountItem, 0, len(counts))
	for label, count := range counts {
		items = append(items, sessionCountItem{Label: label, Count: count})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Count != items[j].Count {
			return items[i].Count > items[j].Count
		}
		return items[i].Label < items[j].Label
	})
	return items
}

func toSessionCountItems(items []store.CountItem) []sessionCountItem {
	out := make([]sessionCountItem, 0, len(items))
	for _, item := range items {
		out = append(out, sessionCountItem{
			Label: item.Label,
			Count: item.Count,
		})
	}
	return out
}
