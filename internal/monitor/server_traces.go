// server_traces.go holds the trace list, detail, raw, XIR and performance handlers and their view types.

package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	auditpkg "github.com/kingfs/Trajecta/internal/audit"
	"github.com/kingfs/Trajecta/internal/detector"
	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/reanalysis"
	responsesaudit "github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type listResponse struct {
	Items      []traceListItem `json:"items"`
	Stats      LogStats        `json:"stats"`
	Page       int             `json:"page"`
	PageSize   int             `json:"page_size"`
	Total      int             `json:"total"`
	TotalPages int             `json:"total_pages"`
	// NextCursor is the keyset position after the last item of a full page.
	// It is additive: the page/page_size contract above is unchanged.
	NextCursor  string    `json:"next_cursor,omitempty"`
	RefreshedAt time.Time `json:"refreshed_at"`
}

type traceListItem struct {
	ID               string    `json:"id"`
	SessionID        string    `json:"session_id,omitempty"`
	SessionSource    string    `json:"session_source,omitempty"`
	RecordedAt       time.Time `json:"recorded_at"`
	Model            string    `json:"model"`
	Provider         string    `json:"provider"`
	SelectedUpstream string    `json:"selected_upstream_id,omitempty"`
	SelectedPreset   string    `json:"selected_upstream_provider_preset,omitempty"`
	// The client harness that produced the request, derived by pkg/harness
	// at record time. The canonical id is what the list filters on; the rest is
	// display detail. They are omitted when empty so a legacy trace without a
	// classification renders exactly as before.
	ClientHarness           string              `json:"client_harness,omitempty"`
	ClientHarnessName       string              `json:"client_harness_name,omitempty"`
	ClientHarnessVersion    string              `json:"client_harness_version,omitempty"`
	ClientHarnessKind       string              `json:"client_harness_kind,omitempty"`
	ClientHarnessConfidence string              `json:"client_harness_confidence,omitempty"`
	ClientHarnessTags       []string            `json:"client_harness_tags,omitempty"`
	Operation               string              `json:"operation"`
	Endpoint                string              `json:"endpoint"`
	Method                  string              `json:"method"`
	URL                     string              `json:"url"`
	StatusCode              int                 `json:"status_code"`
	DurationMs              int64               `json:"duration_ms"`
	TTFTMs                  int64               `json:"ttft_ms"`
	TotalTokens             int                 `json:"total_tokens"`
	PromptTokens            int                 `json:"prompt_tokens"`
	CompletionTokens        int                 `json:"completion_tokens"`
	CachedTokens            int                 `json:"cached_tokens"`
	IsStream                bool                `json:"is_stream"`
	Error                   string              `json:"error,omitempty"`
	RequestAuditID          string              `json:"request_audit_id,omitempty"`
	ResponseID              string              `json:"response_id,omitempty"`
	ExchangeID              string              `json:"exchange_id,omitempty"`
	ExchangeKind            string              `json:"exchange_kind,omitempty"`
	ExchangeRole            string              `json:"exchange_role,omitempty"`
	ParentExchangeID        string              `json:"parent_exchange_id,omitempty"`
	SequenceIndex           int                 `json:"sequence_index,omitempty"`
	UpstreamCallCount       int                 `json:"upstream_call_count,omitempty"`
	UpstreamCalls           []traceListItem     `json:"upstream_calls,omitempty"`
	Observation             observationListView `json:"observation"`
	// The user's opening message, trimmed to tracePreviewRunes. It is derived
	// from the cassette by the list handlers rather than stored, so traces
	// recorded before this field existed get it too.
	RequestPreview string `json:"request_preview,omitempty"`
	// Audit counts the persisted audit events of this trace: credential-mask
	// replacements and analysis findings. It is nil when the trace has none, so
	// a row without audit events carries no tag at all.
	Audit *traceAuditView `json:"audit,omitempty"`
	// logPath is the cassette the row was indexed from, kept out of JSON so the
	// list enrichment helpers can read a preview without a second query.
	logPath string
}

// traceAuditView is the per-trace audit tally the list renders as one tag.
//
// Total counts recorded audit events, not distinct values: one masking row is
// one event, and one finding row is one event. Masked and Findings say which
// table the number came from, because the two are read differently - a mask row
// proves a value was rewritten before it left the machine, while a finding is a
// detector's reading of the recorded content.
type traceAuditView struct {
	Total      int `json:"total"`
	Sensitive  int `json:"sensitive"`
	PII        int `json:"pii"`
	Credential int `json:"credential"`
	Other      int `json:"other"`
	Masked     int `json:"masked"`
	Findings   int `json:"findings"`
}

type observationListView struct {
	Status        string    `json:"status"`
	Parser        string    `json:"parser,omitempty"`
	ParserVersion string    `json:"parser_version,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
}

type detailResponse struct {
	ID                     string                   `json:"id"`
	ResponseID             string                   `json:"response_id,omitempty"`
	RequestAuditID         string                   `json:"request_audit_id,omitempty"`
	ResponsesAudit         *traceResponsesAuditRef  `json:"responses_audit,omitempty"`
	Session                *traceSessionView        `json:"session,omitempty"`
	Header                 recordHeaderView         `json:"header"`
	Events                 []recordEventView        `json:"events"`
	Messages               []ChatMessage            `json:"messages"`
	Tools                  []RequestTool            `json:"tools"`
	AIContent              string                   `json:"ai_content"`
	AIReasoning            string                   `json:"ai_reasoning"`
	AIBlocks               []ContentBlock           `json:"ai_blocks"`
	ToolCalls              []ToolCall               `json:"tool_calls"`
	UpstreamCalls          []traceListItem          `json:"upstream_calls,omitempty"`
	SelectedUpstreamHealth *traceUpstreamHealthView `json:"selected_upstream_health,omitempty"`
	Performance            performanceView          `json:"performance"`
	// Audit is the same tally the list tag shows. The audit tab contains both
	// the credential-mask replacements and the findings, so its count must not
	// be the findings count alone: a trace with a rewritten key and no finding
	// would otherwise lose the number between the list and the detail page.
	Audit *traceAuditView `json:"audit,omitempty"`
	// Resources is the number of distinct paths and URLs indexed for this trace.
	Resources int `json:"resources"`
	// Project is the project directory this request declared, which is the
	// trace-level fact behind the session attribution.
	Project *projectView `json:"project,omitempty"`
}

type traceResponsesAuditRef struct {
	ResponseID     string `json:"response_id,omitempty"`
	RequestAuditID string `json:"request_audit_id,omitempty"`
}

type performanceResponse struct {
	ID          string          `json:"id"`
	Scope       string          `json:"scope"`
	Performance performanceView `json:"performance"`
}

type performanceView struct {
	RequestCount       int             `json:"request_count"`
	SuccessRequest     int             `json:"success_request"`
	FailedRequest      int             `json:"failed_request"`
	SuccessRate        float64         `json:"success_rate"`
	DurationMs         int64           `json:"duration_ms"`
	TTFTMs             int64           `json:"ttft_ms"`
	TokensPerSec       float64         `json:"tokens_per_sec"`
	TotalTokens        int             `json:"total_tokens"`
	PromptTokens       int             `json:"prompt_tokens"`
	CompletionTokens   int             `json:"completion_tokens"`
	CachedTokens       int             `json:"cached_tokens"`
	CacheRatio         float64         `json:"cache_ratio"`
	StatusCode         int             `json:"status_code,omitempty"`
	ProviderError      string          `json:"provider_error,omitempty"`
	IsStream           bool            `json:"is_stream,omitempty"`
	SelectedUpstreamID string          `json:"selected_upstream_id,omitempty"`
	RoutingPolicy      string          `json:"routing_policy,omitempty"`
	RoutingFallback    bool            `json:"routing_fallback,omitempty"`
	Upstreams          []upstreamPerf  `json:"upstreams,omitempty"`
	ByModel            []perfCountItem `json:"by_model,omitempty"`
	ByEndpoint         []perfCountItem `json:"by_endpoint,omitempty"`
}

type perfCountItem struct {
	Label        string  `json:"label"`
	Count        int     `json:"count"`
	TotalTokens  int     `json:"total_tokens"`
	AvgDuration  int64   `json:"avg_duration_ms"`
	AvgTTFT      int64   `json:"avg_ttft_ms"`
	SuccessRate  float64 `json:"success_rate"`
	TokensPerSec float64 `json:"tokens_per_sec"`
}

type traceUpstreamHealthView struct {
	ID                string              `json:"id"`
	HealthState       string              `json:"health_state"`
	TTFTFastMs        float64             `json:"ttft_fast_ms"`
	TTFTSlowMs        float64             `json:"ttft_slow_ms"`
	LatencyFastMs     float64             `json:"latency_fast_ms"`
	ErrorRate         float64             `json:"error_rate"`
	TimeoutRate       float64             `json:"timeout_rate"`
	Inflight          int64               `json:"inflight"`
	LastRefreshAt     time.Time           `json:"last_refresh_at"`
	LastRefreshStatus string              `json:"last_refresh_status"`
	HealthThresholds  healthThresholdView `json:"health_thresholds"`
}

type rawDetailResponse struct {
	ID               string            `json:"id"`
	RequestProtocol  string            `json:"request_protocol"`
	ResponseProtocol string            `json:"response_protocol"`
	Header           recordHeaderView  `json:"header"`
	Events           []recordEventView `json:"events"`
}

type observationDetailResponse struct {
	ID      string                 `json:"id"`
	Summary observationSummaryView `json:"summary"`
	Nodes   []observationNodeView  `json:"nodes"`
	// The protocol tab reads the parsed exchange the way the parser shaped it:
	// the request nodes (every message of the conversation plus the declared
	// tools) and the response nodes as two trees. It used to carry only the
	// response tree under `tree`, which made a whole conversation look like it
	// had parsed nothing but the last turn.
	RequestTree  []observationNodeView `json:"request_tree"`
	ResponseTree []observationNodeView `json:"response_tree"`
	// Usage and Timings are the same facts the 统计 tab shows for one step, so
	// the protocol view can answer "what did this exchange cost" without
	// switching tabs. They come from the parsed body, with the indexed row
	// filling in what a minimal cassette does not carry.
	Usage   *observationUsageView   `json:"usage,omitempty"`
	Timings *observationTimingsView `json:"timings,omitempty"`
}

// observationUsageView keeps the provider's own counters apart: OpenAI's input
// count already includes the cache read while Anthropic's does not, and only
// the client can label them correctly once it knows the protocol.
type observationUsageView struct {
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	TotalTokens         int `json:"total_tokens,omitempty"`
	ReasoningTokens     int `json:"reasoning_tokens,omitempty"`
	CacheReadTokens     int `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
}

type observationTimingsView struct {
	StartedAt  time.Time `json:"started_at,omitempty"`
	DurationMs int64     `json:"duration_ms"`
	TTFTMs     int64     `json:"ttft_ms,omitempty"`
}

type observationSummaryView struct {
	TraceID       string    `json:"trace_id"`
	Parser        string    `json:"parser"`
	ParserVersion string    `json:"parser_version"`
	Status        string    `json:"status"`
	Provider      string    `json:"provider"`
	Operation     string    `json:"operation"`
	Model         string    `json:"model"`
	Summary       any       `json:"summary"`
	Warnings      any       `json:"warnings"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type observationNodeView struct {
	ID             string                `json:"id"`
	ParentID       string                `json:"parent_id,omitempty"`
	ProviderType   string                `json:"provider_type"`
	NormalizedType string                `json:"normalized_type"`
	Role           string                `json:"role,omitempty"`
	Path           string                `json:"path"`
	Index          int                   `json:"index"`
	Depth          int                   `json:"depth,omitempty"`
	TextPreview    string                `json:"text_preview,omitempty"`
	Raw            json.RawMessage       `json:"raw,omitempty"`
	Children       []observationNodeView `json:"children,omitempty"`
}

type traceSessionView struct {
	SessionID     string `json:"session_id"`
	SessionSource string `json:"session_source"`
}

type recordHeaderView struct {
	Version string      `json:"version"`
	Meta    interface{} `json:"meta"`
	Layout  interface{} `json:"layout"`
	Usage   interface{} `json:"usage"`
}

type recordEventView map[string]interface{}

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
		if len(result.Items) > 0 && len(result.Items) == result.PageSize {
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
	return func(w http.ResponseWriter, r *http.Request) {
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
		case len(parts) == 1 && r.Method == http.MethodGet:
			handleTraceDetail(w, r, st, absPath, entry, rtr)
		case len(parts) == 2 && parts[1] == "raw" && r.Method == http.MethodGet:
			handleTraceRaw(w, r, absPath, entry)
		case len(parts) == 2 && parts[1] == "observation" && r.Method == http.MethodGet:
			handleTraceObservation(w, r, st, entry)
		case len(parts) == 2 && parts[1] == "xir" && r.Method == http.MethodGet:
			handleTraceXIR(w, r, absPath, entry, det, suppressed)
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
	runTraceReanalysis(w, r, st, requestMode(req.Mode, "sync"), func(svc *reanalysis.Service) (store.AnalysisJobRecord, error) {
		return svc.EnqueueTraceReparse(entry.ID, reanalysis.TraceOptions{Scan: req.Scan})
	}, func(svc *reanalysis.Service) (reanalysis.Result, error) {
		return svc.ReparseTrace(r.Context(), entry.ID, reanalysis.TraceOptions{Scan: req.Scan})
	})
}

func handleTraceRepairUsage(w http.ResponseWriter, r *http.Request, st *store.Store, entry store.LogEntry) {
	req, ok := decodeReanalysisRequest(w, r)
	if !ok {
		return
	}
	if req.RewriteCassette && requestMode(req.Mode, "sync") == "async" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rewrite_cassette is only supported in sync mode"})
		return
	}
	runTraceReanalysis(w, r, st, requestMode(req.Mode, "sync"), func(svc *reanalysis.Service) (store.AnalysisJobRecord, error) {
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
func handleTraceObservation(w http.ResponseWriter, r *http.Request, st *store.Store, entry store.LogEntry) {
	includeNodes, includeTrees := true, true
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("view"))) {
	case "flat", "nodes":
		includeTrees = false
	case "trees":
		includeNodes = false
	}
	compact := parseBoolQuery(r.URL.Query().Get("compact"), false)
	observation, err := reparseTraceWithConfiguredEngine(r.Context(), st, entry.ID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "trace cassette not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	summary := observationSummaryView{
		TraceID:       observation.TraceID,
		Parser:        observation.Parser,
		ParserVersion: observation.ParserVersion,
		Status:        string(observation.Status),
		Provider:      observation.Provider,
		Operation:     observation.Operation,
		Model:         observation.Model,
		Summary:       store.ObservationSummaryJSON(observation),
		Warnings:      observation.Warnings,
	}
	if stored, storedErr := st.GetObservationSummary(entry.ID); storedErr == nil {
		summary = observationSummaryFromStore(stored)
	}

	nodes := observe.FlattenObservationNodes(observation)
	payload := observationDetailResponse{
		ID:           entry.ID,
		Summary:      summary,
		Nodes:        observationNodeViewsFromFlat(nodes),
		RequestTree:  observationNodeViewsFromTree(observation.Request.Nodes, 0),
		ResponseTree: observationNodeViewsFromTree(observation.Response.Nodes, 0),
		Usage:        observationUsageViewFor(observation, entry),
		Timings:      observationTimingsViewFor(observation, entry),
	}
	if compact {
		if includeNodes {
			compactObservationNodeList(payload.Nodes)
		}
		if includeTrees {
			compactObservationTreeList(payload.RequestTree)
			compactObservationTreeList(payload.ResponseTree)
		}
	}
	writeObservationStream(w, payload, includeNodes, includeTrees)
}

// observationUsageViewFor prefers the parsed body's counters and falls back to
// the index row. The body is the only place cache creation and reasoning tokens
// survive, and the index row is the only place timing and usage survive when
// `trace.minimal_cassette` cleared them from the prelude.
func observationUsageViewFor(observation observe.TraceObservation, entry store.LogEntry) *observationUsageView {
	usage := observation.Usage
	reported := usage.InputTokens != 0 || usage.OutputTokens != 0 ||
		usage.CacheReadTokens != 0 || usage.CacheCreationTokens != 0 || usage.ReasoningTokens != 0
	if !reported {
		indexed := entry.Header.Usage
		if indexed.PromptTokens == 0 && indexed.CompletionTokens == 0 {
			return nil
		}
		cached := 0
		if indexed.PromptTokenDetails != nil {
			cached = indexed.PromptTokenDetails.CachedTokens
		}
		return &observationUsageView{
			InputTokens:     indexed.PromptTokens,
			OutputTokens:    indexed.CompletionTokens,
			TotalTokens:     indexed.TotalTokens,
			CacheReadTokens: cached,
		}
	}
	return &observationUsageView{
		InputTokens:         usage.InputTokens,
		OutputTokens:        usage.OutputTokens,
		TotalTokens:         usage.TotalTokens,
		ReasoningTokens:     usage.ReasoningTokens,
		CacheReadTokens:     usage.CacheReadTokens,
		CacheCreationTokens: usage.CacheCreationTokens,
	}
}

// observationTimingsViewFor fills the same gaps for the timing half.
func observationTimingsViewFor(observation observe.TraceObservation, entry store.LogEntry) *observationTimingsView {
	meta := entry.Header.Meta
	started := observation.Timings.StartedAt
	if started.IsZero() {
		started = meta.Time
	}
	duration := observation.Timings.DurationMs
	if duration == 0 {
		duration = meta.DurationMs
	}
	ttft := observation.Timings.TTFTMs
	if ttft == 0 {
		ttft = meta.TTFTMs
	}
	if duration == 0 && ttft == 0 && started.IsZero() {
		return nil
	}
	return &observationTimingsView{StartedAt: started, DurationMs: duration, TTFTMs: ttft}
}

// fillHeaderFromIndex fills the header fields a minimal cassette dropped from
// the index row, leaving anything the file did carry alone.
func fillHeaderFromIndex(header *recordHeaderView, index recordfile.RecordHeader) {
	if header == nil {
		return
	}
	if meta, ok := header.Meta.(recordfile.MetaData); ok {
		if meta.DurationMs == 0 {
			meta.DurationMs = index.Meta.DurationMs
		}
		if meta.TTFTMs == 0 {
			meta.TTFTMs = index.Meta.TTFTMs
		}
		if meta.Error == "" {
			meta.Error = index.Meta.Error
		}
		header.Meta = meta
	}
	if layout, ok := header.Layout.(recordfile.LayoutInfo); ok {
		if !layout.IsStream {
			layout.IsStream = index.Layout.IsStream
		}
		header.Layout = layout
	}
	if usage, ok := header.Usage.(recordfile.UsageInfo); ok {
		empty := usage.PromptTokens == 0 && usage.CompletionTokens == 0 && usage.TotalTokens == 0
		if empty {
			header.Usage = index.Usage
		}
	}
}

// handleTraceXIR returns the Exchange IR audit projection of one cassette.
// The projection is derived on demand from the raw exchange; it is not
// persisted and does not replace the existing Observation view.
func handleTraceXIR(w http.ResponseWriter, r *http.Request, absPath string, entry store.LogEntry, detectors *detector.Runtime, suppressed func(rule string, value []byte) bool) {
	inspector := auditpkg.New()
	inspector.Detectors = detectors
	inspector.Suppressed = suppressed
	result, err := inspector.InspectFile(r.Context(), absPath)
	if err != nil {
		if errors.Is(err, auditpkg.ErrUnsupportedProtocol) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "trace cassette is unreadable"})
		return
	}
	writeTraceXIRStream(w, entry, result)
}

func handleTracePerformance(w http.ResponseWriter, entry store.LogEntry) {
	writeJSON(w, http.StatusOK, performanceResponse{
		ID:          entry.ID,
		Scope:       "trace",
		Performance: buildTracePerformance(entry),
	})
}

func handleTraceDetail(w http.ResponseWriter, r *http.Request, st *store.Store, absPath string, entry store.LogEntry, rtr *router.Router) {
	source, ok := openTraceSource(w, absPath)
	if !ok {
		return
	}
	prelude := source.Prelude()
	reqBody, err := source.ReadSection(r.Context(), cassette.SectionRequestBody)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse error: trace cassette is unreadable"})
		return
	}
	resBody, err := source.ReadSection(r.Context(), cassette.SectionResponseBody)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse error: trace cassette is unreadable"})
		return
	}
	parsed := ParseTraceSections(prelude, reqBody, resBody)

	resp := detailResponse{
		ID:          entry.ID,
		Messages:    parsed.ChatMessages,
		Tools:       parsed.RequestTools,
		AIContent:   parsed.AIContent,
		AIReasoning: parsed.AIReasoning,
		AIBlocks:    parsed.AIBlocks,
		ToolCalls:   parsed.ResponseToolCalls,
		Performance: buildTracePerformance(entry),
		Header: recordHeaderView{
			Version: parsed.Header.Version,
			Meta:    parsed.Header.Meta,
			Layout:  parsed.Header.Layout,
			Usage:   parsed.Header.Usage,
		},
	}
	// `trace.minimal_cassette` clears timing and usage from the prelude by
	// design, so the header read from the file would report 0 ms and no tokens
	// on exactly the deployments that record the most traffic. The index row is
	// the durable copy of the same header, and the 统计 tab already reads it:
	// without this the page says "0s" above a table that says "15m 6s".
	fillHeaderFromIndex(&resp.Header, entry.Header)
	if entry.SessionID != "" {
		resp.Session = &traceSessionView{
			SessionID:     entry.SessionID,
			SessionSource: entry.SessionSource,
		}
	}
	if traceProject, ok, err := st.GetTraceProject(entry.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query trace project: " + err.Error()})
		return
	} else if ok {
		resp.Project = projectViewFromTrace(traceProject)
	}
	if health := selectedUpstreamHealthView(rtr, entry.Header.Meta.SelectedUpstreamID); health != nil {
		resp.SelectedUpstreamHealth = health
	}
	if ref, ok, err := traceResponsesAuditReference(r.Context(), st, entry); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query responses audit reference: " + err.Error()})
		return
	} else if ok {
		resp.ResponseID = ref.ResponseID
		resp.RequestAuditID = ref.RequestAuditID
		resp.ResponsesAudit = &traceResponsesAuditRef{
			ResponseID:     ref.ResponseID,
			RequestAuditID: ref.RequestAuditID,
		}
	}
	childrenByTrace, err := st.ListChildExchangesForEntries([]store.LogEntry{entry})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query child exchanges: " + err.Error()})
		return
	}
	for _, child := range childrenByTrace[entry.ID] {
		resp.UpstreamCalls = append(resp.UpstreamCalls, traceListItemFromEntry(child))
	}
	// Include the parent in the same grouped tally as its upstream calls, so the
	// detail page's audit tab and the list tag read the same numbers.
	selfAudit := []traceListItem{{ID: entry.ID}}
	if err := attachTraceAudit(st, resp.UpstreamCalls, selfAudit); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query trace audit: " + err.Error()})
		return
	}
	resp.Audit = selfAudit[0].Audit
	if resourceCount, err := st.CountTraceResources(entry.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "query trace resources: " + err.Error()})
		return
	} else {
		resp.Resources = resourceCount
	}
	attachTracePreviews(resp.UpstreamCalls)
	resp.Events = buildTimelineEventViews(parsed)
	writeTraceDetailStream(w, resp)
}

func traceResponsesAuditReference(ctx context.Context, st *store.Store, entry store.LogEntry) (responsesaudit.RequestAuditReference, bool, error) {
	if st == nil || st.EntClient() == nil {
		return responsesaudit.RequestAuditReference{}, false, nil
	}
	query := responsesaudit.NewQueryService(st.EntClient())
	seen := map[string]struct{}{}
	for _, candidate := range []string{entry.ID, entry.Header.Meta.RequestID} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if _, ok := seen[candidate]; ok {
			continue
		}
		seen[candidate] = struct{}{}
		ref, ok, err := query.FindRequestAuditReferenceByTraceID(ctx, candidate)
		if err != nil || ok {
			return ref, ok, err
		}
	}
	return responsesaudit.RequestAuditReference{}, false, nil
}

func handleTraceRaw(w http.ResponseWriter, r *http.Request, absPath string, entry store.LogEntry) {
	source, ok := openTraceSource(w, absPath)
	if !ok {
		return
	}
	requestReader, _, err := source.OpenSection(cassette.SectionRequestFull)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse error: trace cassette is unreadable"})
		return
	}
	defer requestReader.Close()
	responseReader, _, err := source.OpenSection(cassette.SectionResponseFull)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse error: trace cassette is unreadable"})
		return
	}
	defer responseReader.Close()

	prelude := source.Prelude()
	events := toEventViewsFromRecord(timelineEvents(&ParsedData{Header: prelude.Header, Events: prelude.Events}))
	writeTraceRawStream(w, entry, prelude, requestReader, responseReader, events)
}

func loadTrace(st *store.Store, traceID string) (store.LogEntry, string, error) {
	if st == nil {
		return store.LogEntry{}, "", errors.New("store not configured")
	}
	entry, err := st.GetByID(traceID)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
			return store.LogEntry{}, "", os.ErrNotExist
		}
		if strings.Contains(err.Error(), "no rows") {
			return store.LogEntry{}, "", os.ErrNotExist
		}
		return store.LogEntry{}, "", err
	}
	absPath, err := filepath.Abs(entry.LogPath)
	if err != nil {
		return store.LogEntry{}, "", err
	}
	return entry, absPath, nil
}

func toEventViewsFromRecord(events []recordfile.RecordEvent) []recordEventView {
	if len(events) == 0 {
		return []recordEventView{}
	}
	payload := make([]recordEventView, 0, len(events))
	for _, event := range events {
		row := recordEventView{
			"type": event.Type,
			"time": event.Time,
		}
		if event.Method != "" {
			row["method"] = event.Method
		}
		if event.URL != "" {
			row["url"] = event.URL
		}
		if event.StatusCode != 0 {
			row["status_code"] = event.StatusCode
		}
		if event.IsStream {
			row["is_stream"] = event.IsStream
		}
		if event.HeaderBytes != 0 {
			row["header_bytes"] = event.HeaderBytes
		}
		if event.BodyBytes != 0 {
			row["body_bytes"] = event.BodyBytes
		}
		if event.Message != "" {
			row["message"] = event.Message
		}
		if len(event.Attributes) > 0 {
			row["attributes"] = event.Attributes
		}
		payload = append(payload, row)
	}
	return payload
}

func observationSummaryFromStore(summary store.ObservationSummary) observationSummaryView {
	var summaryPayload any = map[string]any{}
	if strings.TrimSpace(summary.SummaryJSON) != "" {
		_ = json.Unmarshal([]byte(summary.SummaryJSON), &summaryPayload)
	}
	var warningsPayload any = []any{}
	if strings.TrimSpace(summary.WarningsJSON) != "" {
		_ = json.Unmarshal([]byte(summary.WarningsJSON), &warningsPayload)
	}
	return observationSummaryView{
		TraceID:       summary.TraceID,
		Parser:        summary.Parser,
		ParserVersion: summary.ParserVersion,
		Status:        summary.Status,
		Provider:      summary.Provider,
		Operation:     summary.Operation,
		Model:         summary.Model,
		Summary:       summaryPayload,
		Warnings:      warningsPayload,
		CreatedAt:     summary.CreatedAt,
		UpdatedAt:     summary.UpdatedAt,
	}
}

func observationNodeViewsFromFlat(nodes []observe.FlatSemanticNode) []observationNodeView {
	out := make([]observationNodeView, 0, len(nodes))
	for _, row := range nodes {
		out = append(out, observationNodeViewFromNode(row.Node, row.ParentID, row.Depth))
	}
	return out
}

func observationNodeViewsFromTree(nodes []observe.SemanticNode, depth int) []observationNodeView {
	out := make([]observationNodeView, 0, len(nodes))
	for _, node := range nodes {
		view := observationNodeViewFromNode(node, node.ParentID, depth)
		view.Children = observationNodeViewsFromTree(node.Children, depth+1)
		out = append(out, view)
	}
	return out
}

func observationNodeViewFromNode(node observe.SemanticNode, parentID string, depth int) observationNodeView {
	return observationNodeView{
		ID:             node.ID,
		ParentID:       parentID,
		ProviderType:   node.ProviderType,
		NormalizedType: string(node.NormalizedType),
		Role:           node.Role,
		Path:           node.Path,
		Index:          node.Index,
		Depth:          depth,
		TextPreview:    node.Text,
		Raw:            node.Raw,
	}
}

func traceListItemsFromEntries(entries []store.LogEntry) []traceListItem {
	out := make([]traceListItem, 0, len(entries))
	for _, entry := range entries {
		out = append(out, traceListItemFromEntry(entry))
	}
	return out
}

func traceListItemFromEntry(entry store.LogEntry) traceListItem {
	return traceListItem{
		ID:                      entry.ID,
		SessionID:               entry.SessionID,
		SessionSource:           entry.SessionSource,
		RecordedAt:              entry.Header.Meta.Time,
		Model:                   entry.Header.Meta.Model,
		Provider:                entry.Header.Meta.Provider,
		SelectedUpstream:        entry.Header.Meta.SelectedUpstreamID,
		SelectedPreset:          entry.Header.Meta.SelectedUpstreamProviderPreset,
		ClientHarness:           entry.Header.Meta.ClientHarness,
		ClientHarnessName:       entry.Header.Meta.ClientHarnessName,
		ClientHarnessVersion:    entry.Header.Meta.ClientHarnessVersion,
		ClientHarnessKind:       entry.Header.Meta.ClientHarnessKind,
		ClientHarnessConfidence: entry.Header.Meta.ClientHarnessConfidence,
		ClientHarnessTags:       entry.Header.Meta.ClientHarnessTags,
		Operation:               entry.Header.Meta.Operation,
		Endpoint:                entry.Header.Meta.Endpoint,
		Method:                  entry.Header.Meta.Method,
		URL:                     entry.Header.Meta.URL,
		StatusCode:              entry.Header.Meta.StatusCode,
		DurationMs:              entry.Header.Meta.DurationMs,
		TTFTMs:                  entry.Header.Meta.TTFTMs,
		TotalTokens:             entry.Header.Usage.TotalTokens,
		PromptTokens:            entry.Header.Usage.PromptTokens,
		CompletionTokens:        entry.Header.Usage.CompletionTokens,
		CachedTokens:            cachedTokens(entry),
		IsStream:                entry.Header.Layout.IsStream,
		Error:                   entry.Header.Meta.Error,
		RequestAuditID:          entry.Header.Meta.RequestAuditID,
		ResponseID:              entry.Header.Meta.ResponseID,
		ExchangeID:              entry.Header.Meta.ExchangeID,
		ExchangeKind:            entry.Header.Meta.ExchangeKind,
		ExchangeRole:            entry.Header.Meta.ExchangeRole,
		ParentExchangeID:        entry.Header.Meta.ParentExchangeID,
		SequenceIndex:           entry.Header.Meta.SequenceIndex,
		Observation:             observationListViewFromStore(entry.Observation),
		logPath:                 entry.LogPath,
	}
}

func observationListViewFromStore(meta store.ObservationMetadata) observationListView {
	status := strings.TrimSpace(meta.Status)
	if status == "" {
		status = "unparsed"
	}
	return observationListView{
		Status:        status,
		Parser:        meta.Parser,
		ParserVersion: meta.ParserVersion,
		UpdatedAt:     meta.UpdatedAt,
	}
}

func buildTracePerformance(entry store.LogEntry) performanceView {
	item := traceListItemFromEntry(entry)
	success := 0
	failed := 0
	if item.StatusCode >= 200 && item.StatusCode < 300 && strings.TrimSpace(item.Error) == "" {
		success = 1
	} else {
		failed = 1
	}
	return performanceView{
		RequestCount:       1,
		SuccessRequest:     success,
		FailedRequest:      failed,
		SuccessRate:        float64(success),
		DurationMs:         item.DurationMs,
		TTFTMs:             item.TTFTMs,
		TokensPerSec:       tokensPerSec(item.TotalTokens, item.DurationMs),
		TotalTokens:        item.TotalTokens,
		PromptTokens:       item.PromptTokens,
		CompletionTokens:   item.CompletionTokens,
		CachedTokens:       item.CachedTokens,
		CacheRatio:         cacheRatio(item.CachedTokens, item.PromptTokens),
		StatusCode:         item.StatusCode,
		ProviderError:      item.Error,
		IsStream:           item.IsStream,
		SelectedUpstreamID: entry.Header.Meta.SelectedUpstreamID,
		RoutingPolicy:      entry.Header.Meta.RoutingPolicy,
		RoutingFallback:    entry.Header.Meta.RoutingCandidateCount > 1,
	}
}

func buildAggregatePerformance(traces []traceListItem) performanceView {
	perf := performanceView{RequestCount: len(traces)}
	models := map[string]*perfAccumulator{}
	endpoints := map[string]*perfAccumulator{}
	for _, trace := range traces {
		addTraceToPerformance(&perf, trace)
		addTraceToAccumulator(models, firstNonEmpty(trace.Model, "unknown-model"), trace)
		addTraceToAccumulator(endpoints, firstNonEmpty(trace.Endpoint, trace.Operation, trace.URL, "unknown-endpoint"), trace)
	}
	finalizePerformance(&perf)
	perf.ByModel = perfCountItems(models)
	perf.ByEndpoint = perfCountItems(endpoints)
	return perf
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

type perfAccumulator struct {
	count        int
	success      int
	totalTokens  int
	totalTTFT    int64
	totalLatency int64
}

func addTraceToPerformance(perf *performanceView, trace traceListItem) {
	perf.DurationMs += trace.DurationMs
	perf.TTFTMs += trace.TTFTMs
	perf.TotalTokens += trace.TotalTokens
	perf.PromptTokens += trace.PromptTokens
	perf.CompletionTokens += trace.CompletionTokens
	perf.CachedTokens += trace.CachedTokens
	if trace.StatusCode >= 200 && trace.StatusCode < 300 && strings.TrimSpace(trace.Error) == "" {
		perf.SuccessRequest++
	} else {
		perf.FailedRequest++
	}
}

func finalizePerformance(perf *performanceView) {
	totalDuration := perf.DurationMs
	if perf.RequestCount > 0 {
		perf.SuccessRate = float64(perf.SuccessRequest) / float64(perf.RequestCount)
		perf.DurationMs = perf.DurationMs / int64(perf.RequestCount)
		perf.TTFTMs = perf.TTFTMs / int64(perf.RequestCount)
	}
	perf.TokensPerSec = tokensPerSec(perf.TotalTokens, totalDuration)
	perf.CacheRatio = cacheRatio(perf.CachedTokens, perf.PromptTokens)
}

func addTraceToAccumulator(items map[string]*perfAccumulator, key string, trace traceListItem) {
	acc := items[key]
	if acc == nil {
		acc = &perfAccumulator{}
		items[key] = acc
	}
	acc.count++
	acc.totalTokens += trace.TotalTokens
	acc.totalTTFT += trace.TTFTMs
	acc.totalLatency += trace.DurationMs
	if trace.StatusCode >= 200 && trace.StatusCode < 300 && strings.TrimSpace(trace.Error) == "" {
		acc.success++
	}
}

func perfCountItems(items map[string]*perfAccumulator) []perfCountItem {
	out := make([]perfCountItem, 0, len(items))
	for label, acc := range items {
		item := perfCountItem{Label: label, Count: acc.count, TotalTokens: acc.totalTokens}
		if acc.count > 0 {
			item.AvgDuration = acc.totalLatency / int64(acc.count)
			item.AvgTTFT = acc.totalTTFT / int64(acc.count)
			item.SuccessRate = float64(acc.success) / float64(acc.count)
			item.TokensPerSec = tokensPerSec(acc.totalTokens, acc.totalLatency)
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Label < out[j].Label
	})
	return out
}

func tokensPerSec(tokens int, durationMs int64) float64 {
	if tokens <= 0 || durationMs <= 0 {
		return 0
	}
	return float64(tokens) * 1000 / float64(durationMs)
}

func cacheRatio(cached int, prompt int) float64 {
	if cached <= 0 || prompt <= 0 {
		return 0
	}
	return float64(cached) / float64(prompt)
}

func serveTraceDownload(w http.ResponseWriter, r *http.Request, absPath string) {
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(absPath)))
	http.ServeFile(w, r, absPath)
}

func cachedTokens(entry store.LogEntry) int {
	if entry.Header.Usage.PromptTokenDetails == nil {
		return 0
	}
	return entry.Header.Usage.PromptTokenDetails.CachedTokens
}
