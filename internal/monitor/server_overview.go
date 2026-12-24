// server_overview.go holds the overview dashboard handler and its response types.

package monitor

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

type overviewResponse struct {
	Window      string                  `json:"window"`
	RefreshedAt time.Time               `json:"refreshed_at"`
	Summary     overviewSummaryView     `json:"summary"`
	Timeline    []overviewTimelineItem  `json:"timeline"`
	Breakdown   overviewBreakdownView   `json:"breakdown"`
	Attention   overviewAttentionView   `json:"attention"`
	Analysis    overviewAnalysisSummary `json:"analysis"`
	Observation overviewObservationView `json:"observation"`
}

type overviewSummaryView struct {
	RequestCount   int     `json:"request_count"`
	SuccessRequest int     `json:"success_request"`
	FailedRequest  int     `json:"failed_request"`
	SuccessRate    float64 `json:"success_rate"`
	TotalTokens    int     `json:"total_tokens"`
	AvgTTFTMs      int     `json:"avg_ttft_ms"`
	AvgDurationMs  int64   `json:"avg_duration_ms"`
	P95TTFTMs      int     `json:"p95_ttft_ms"`
	P95DurationMs  int64   `json:"p95_duration_ms"`
	StreamCount    int     `json:"stream_count"`
	SessionCount   int     `json:"session_count"`
	// Rate metrics: rolling-60s current rate, window average, and busiest
	// single minute (peak). See store.OverviewSummary.
	CurrentRPM     int       `json:"current_rpm"`
	CurrentTPM     int       `json:"current_tpm"`
	AvgRPM         float64   `json:"avg_rpm"`
	AvgTPM         float64   `json:"avg_tpm"`
	PeakRPM        int       `json:"peak_rpm"`
	PeakTPM        int       `json:"peak_tpm"`
	RatesSampledAt time.Time `json:"rates_sampled_at,omitempty"`
}

type overviewBreakdownView struct {
	Models                []sessionCountItem `json:"models"`
	Providers             []sessionCountItem `json:"providers"`
	Endpoints             []sessionCountItem `json:"endpoints"`
	Upstreams             []sessionCountItem `json:"upstreams"`
	RoutingFailureReasons []sessionCountItem `json:"routing_failure_reasons"`
	FindingCategories     []sessionCountItem `json:"finding_categories"`
}

type overviewAttentionView struct {
	RecentFailures   []traceListItem      `json:"recent_failures"`
	HighRiskFindings []findingView        `json:"high_risk_findings"`
	RoutingFailures  []routingFailureItem `json:"routing_failures"`
	SlowTraces       []traceListItem      `json:"slow_traces"`
}

type overviewAnalysisSummary struct {
	Total  int `json:"total"`
	Failed int `json:"failed"`
}

type overviewObservationView struct {
	TotalObservations int                `json:"total_observations"`
	Parsed            int                `json:"parsed"`
	Failed            int                `json:"failed"`
	Queued            int                `json:"queued"`
	Running           int                `json:"running"`
	Unparsed          int                `json:"unparsed"`
	RecentFailures    []overviewParseJob `json:"recent_failures"`
}

type overviewParseJob struct {
	ID        int64     `json:"id"`
	TraceID   string    `json:"trace_id"`
	Status    string    `json:"status"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func parseOverviewWindow(value string) (string, time.Time, time.Time, time.Duration, int) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", now.Add(-24 * time.Hour), now, time.Hour, 24
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour), now, 12 * time.Hour, 14
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour), now, 24 * time.Hour, 30
	case "all":
		return "all", time.Time{}, time.Time{}, 24 * time.Hour, 14
	default:
		return "today", now.Add(-24 * time.Hour), now, time.Hour, 24
	}
}

// parseOverviewSections reads the Overview's `sections` query parameter.
//
// The Overview page renders only the windowed traffic half; the data-health tab
// renders only the pipeline state, whose statements intentionally cover every
// trace and finding and therefore do not shrink with the window. Computing both
// on every page load was the reason a cold `/api/overview` took seconds: the
// traffic half reads the window's rows, while the health half scanned `logs` and
// `trace_findings` in full. An absent parameter keeps the complete response for
// callers that predate the split.
func parseOverviewSections(value string) (store.OverviewSections, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return store.OverviewSections{Traffic: true, Health: true}, nil
	}
	var sections store.OverviewSections
	for _, raw := range strings.Split(value, ",") {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "traffic":
			sections.Traffic = true
		case "health":
			sections.Health = true
		case "all":
			sections.Traffic = true
			sections.Health = true
		default:
			return store.OverviewSections{}, fmt.Errorf("unknown overview section %q: use traffic, health or all", strings.TrimSpace(raw))
		}
	}
	if !sections.Traffic && !sections.Health {
		return store.OverviewSections{}, errors.New("overview sections must name traffic, health or all")
	}
	return sections, nil
}

func overviewAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}

		windowLabel, since, anchor, bucketSize, bucketCount := parseOverviewWindow(r.URL.Query().Get("window"))
		sections, err := parseOverviewSections(r.URL.Query().Get("sections"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		dashboard, err := st.Overview(store.OverviewOptions{
			Since:       since,
			Anchor:      anchor,
			Location:    DisplayLocation(),
			BucketSize:  bucketSize,
			BucketCount: bucketCount,
			Limit:       5,
			Sections:    sections,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview error: " + err.Error()})
			return
		}
		resp := overviewResponseFromStore(windowLabel, dashboard)
		if sections.Traffic {
			if err := attachTraceAudit(st, resp.Attention.RecentFailures, resp.Attention.SlowTraces); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query trace audit: " + err.Error()})
				return
			}
			attachTracePreviews(resp.Attention.RecentFailures)
			attachTracePreviews(resp.Attention.SlowTraces)
			// Rate quota alerts are opportunistic: the Overview already polls
			// roughly once a minute per open tab, so the check runs here
			// (throttled) without a background ticker.
			maybeEvaluateRatesAlerts(st, r)
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func overviewResponseFromStore(window string, dashboard store.OverviewDashboard) overviewResponse {
	return overviewResponse{
		Window:      window,
		RefreshedAt: time.Now().UTC(),
		Summary: overviewSummaryView{
			RequestCount:   dashboard.Summary.RequestCount,
			SuccessRequest: dashboard.Summary.SuccessRequest,
			FailedRequest:  dashboard.Summary.FailedRequest,
			SuccessRate:    dashboard.Summary.SuccessRate,
			TotalTokens:    dashboard.Summary.TotalTokens,
			AvgTTFTMs:      dashboard.Summary.AvgTTFTMs,
			AvgDurationMs:  dashboard.Summary.AvgDurationMs,
			P95TTFTMs:      dashboard.Summary.P95TTFTMs,
			P95DurationMs:  dashboard.Summary.P95DurationMs,
			StreamCount:    dashboard.Summary.StreamCount,
			SessionCount:   dashboard.Summary.SessionCount,
			CurrentRPM:     dashboard.Summary.CurrentRPM,
			CurrentTPM:     dashboard.Summary.CurrentTPM,
			AvgRPM:         dashboard.Summary.AvgRPM,
			AvgTPM:         dashboard.Summary.AvgTPM,
			PeakRPM:        dashboard.Summary.PeakRPM,
			PeakTPM:        dashboard.Summary.PeakTPM,
			RatesSampledAt: dashboard.Summary.RatesSampledAt,
		},
		Timeline: overviewTimelineViews(dashboard.Timeline),
		Breakdown: overviewBreakdownView{
			Models:                countItemViews(dashboard.Breakdown.Models),
			Providers:             countItemViews(dashboard.Breakdown.Providers),
			Endpoints:             countItemViews(dashboard.Breakdown.Endpoints),
			Upstreams:             countItemViews(dashboard.Breakdown.Upstreams),
			RoutingFailureReasons: countItemViews(dashboard.Breakdown.RoutingFailureReasons),
			FindingCategories:     countItemViews(dashboard.Breakdown.FindingCategories),
		},
		Attention: overviewAttentionView{
			RecentFailures:   traceListItemsFromEntries(dashboard.Attention.RecentFailures),
			HighRiskFindings: findingViewsFromObservations(dashboard.Attention.HighRiskFindings),
			RoutingFailures:  toRoutingFailureItems(dashboard.Attention.RoutingFailures),
			SlowTraces:       traceListItemsFromEntries(dashboard.Attention.SlowTraces),
		},
		Analysis: overviewAnalysisSummary{
			Total:  dashboard.Analysis.Total,
			Failed: dashboard.Analysis.Failed,
		},
		Observation: overviewObservationView{
			TotalObservations: dashboard.Observation.TotalObservations,
			Parsed:            dashboard.Observation.Parsed,
			Failed:            dashboard.Observation.Failed,
			Queued:            dashboard.Observation.Queued,
			Running:           dashboard.Observation.Running,
			Unparsed:          dashboard.Observation.Unparsed,
			RecentFailures:    parseJobViews(dashboard.Observation.RecentFailures),
		},
	}
}

func countItemViews(items []store.CountItem) []sessionCountItem {
	out := make([]sessionCountItem, 0, len(items))
	for _, item := range items {
		out = append(out, sessionCountItem{
			Label: item.Label,
			Count: item.Count,
		})
	}
	return out
}

func parseJobViews(jobs []store.ParseJobRecord) []overviewParseJob {
	out := make([]overviewParseJob, 0, len(jobs))
	for _, job := range jobs {
		out = append(out, overviewParseJob{
			ID:        job.ID,
			TraceID:   job.TraceID,
			Status:    job.Status,
			Attempts:  job.Attempts,
			LastError: job.LastError,
			CreatedAt: job.CreatedAt,
			UpdatedAt: job.UpdatedAt,
		})
	}
	return out
}
