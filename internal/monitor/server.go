package monitor

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	appquery "github.com/kingfs/Trajecta/internal/app/query"
	auditpkg "github.com/kingfs/Trajecta/internal/audit"
	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/channel"
	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/detector"
	cassette "github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/observeworker"
	"github.com/kingfs/Trajecta/internal/platform/apierr"
	"github.com/kingfs/Trajecta/internal/reanalysis"
	responsesaudit "github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/tlscert"
	"github.com/kingfs/Trajecta/internal/usagecounter"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/recordfile"
	"github.com/kingfs/Trajecta/pkg/secretmask"
	llmspecs "github.com/kingfs/go-llm-specs"
)

//go:embed ui/dist/*
var uiFS embed.FS

type listResponse struct {
	Items       []traceListItem `json:"items"`
	Stats       LogStats        `json:"stats"`
	Page        int             `json:"page"`
	PageSize    int             `json:"page_size"`
	Total       int             `json:"total"`
	TotalPages  int             `json:"total_pages"`
	RefreshedAt time.Time       `json:"refreshed_at"`
}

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

type detailResponse struct {
	ID                     string                   `json:"id"`
	ResponseID             string                   `json:"response_id,omitempty"`
	RequestAuditID         string                   `json:"request_audit_id,omitempty"`
	ResponsesAudit         *traceResponsesAuditRef  `json:"responses_audit,omitempty"`
	Session                *traceSessionView        `json:"session,omitempty"`
	Header                 recordHeaderView         `json:"header"`
	Events                 []recordEventView        `json:"events"`
	Messages               []appquery.ChatMessage   `json:"messages"`
	Tools                  []appquery.RequestTool   `json:"tools"`
	AIContent              string                   `json:"ai_content"`
	AIReasoning            string                   `json:"ai_reasoning"`
	AIBlocks               []appquery.ContentBlock  `json:"ai_blocks"`
	ToolCalls              []appquery.ToolCall      `json:"tool_calls"`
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

type findingListResponse struct {
	ID       string        `json:"id"`
	Items    []findingView `json:"items"`
	Total    int           `json:"total"`
	Page     int           `json:"page,omitempty"`
	PageSize int           `json:"page_size,omitempty"`
	Severity string        `json:"severity,omitempty"`
	Category string        `json:"category,omitempty"`
}

type findingView struct {
	ID              string  `json:"id"`
	TraceID         string  `json:"trace_id"`
	Category        string  `json:"category"`
	Severity        string  `json:"severity"`
	Confidence      float64 `json:"confidence"`
	Title           string  `json:"title"`
	Description     string  `json:"description,omitempty"`
	EvidencePath    string  `json:"evidence_path"`
	EvidenceExcerpt string  `json:"evidence_excerpt,omitempty"`
	NodeID          string  `json:"node_id,omitempty"`
	Detector        string  `json:"detector"`
	DetectorVersion string  `json:"detector_version"`
	// Source distinguishes the persisted analyzer finding from an advisory
	// XIR/detect item surfaced on the same read path.
	Source    string    `json:"source,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// MatchHash is the store's keyed fingerprint of the exact matched bytes. It
	// is the grouping key across nodes and across the analyzer/XIR planes; the
	// value itself is never part of this view.
	MatchHash string `json:"match_hash,omitempty"`
	// OccurrenceCount and Locations present one issue with every place it was
	// proven. Locations always carries the full list, with one entry for a
	// single-occurrence finding.
	OccurrenceCount int                   `json:"occurrence_count,omitempty"`
	Locations       []findingLocationView `json:"locations,omitempty"`
}

// findingLocationView is one place a grouped finding was proven. The
// finding_id is enough for the existing locate read; node_path is the
// human-readable fallback when the node id is not in the current parse.
type findingLocationView struct {
	FindingID string `json:"finding_id"`
	NodeID    string `json:"node_id,omitempty"`
	NodePath  string `json:"node_path,omitempty"`
	Source    string `json:"source,omitempty"`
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

type RouteOptions struct {
	Router *router.Router
	// ParserEngine selects the observation parser used by the on-demand
	// reparse/locate paths ("xir" default, "observe" rollback). It mirrors
	// analysis.parser_engine; empty means xir.
	ParserEngine        string
	ChannelService      *channel.Service
	AuthVerifier        auth.TokenVerifier
	MonitorAuthVerifier auth.TokenVerifier
	MonitorJWT          *auth.JWTManager
	AuthStore           *auth.Store
	SessionTTL          time.Duration
	// SecureMonitorCookie sets the Secure flag on the session cookie. It is
	// true in production; tests may leave it false.
	SecureMonitorCookie              bool
	ResponsesFunctionExecutors       config.ResponsesFunctionExecutorConfig
	ResponsesFunctionExecutorState   *ResponsesFunctionExecutorState
	ResponsesFunctionExecutorStore   *store.Store
	ResponsesFunctionExecutorManager *functionexec.Manager
	// SecretMappings is the proxy process's live vault. It is nil when secret
	// masking or the durable mapping store is off, and the mapping page reports
	// that instead of pretending the store is empty.
	SecretMappings SecretMappingAdmin
	// SecretSuppressions is the same vault's false-positive list. It is nil for
	// the same configurations, and the suppression page reports that state.
	SecretSuppressions SecretSuppressionAdmin
	// Detectors is the detection-plugin runtime. It backs the detector-plugins
	// admin API (enable/disable + republish) and supplies the audit projection's
	// detection engine. A nil value falls back to the builtin detectors.
	Detectors *detector.Runtime
	// AnalysisQueue is the live parse-queue policy the worker reads. The admin
	// API writes it here so a change paces the running worker without a restart;
	// nil means no worker is attached in this process (tests, CLI) and the panel
	// reports that.
	AnalysisQueue *observeworker.RuntimeSettings
	// Location anchors the day-based windows and the calendar buckets. A nil
	// value keeps whatever SetDisplayLocation was last given, which defaults to
	// Asia/Shanghai.
	Location *time.Location
	// DebugPprofEnabled mounts net/http/pprof on this mux under /debug/pprof/.
	// It is off by default (debug.pprof_enabled); when it is off the /debug/
	// prefix answers 404 instead of falling through to the SPA index, so the
	// switch has an observable off state.
	DebugPprofEnabled bool
	// TLSCertificates is the Monitor certificate service. It owns the imported
	// pair (stored in the database, materialised for Caddy) and the reload that
	// makes a replacement visible. Nil disables the certificate page's actions.
	TLSCertificates *tlscert.Service
	// About is the About page's slice of configuration: the build identity
	// injected at link time into package main, plus the two switches the page
	// renders. A zero value is a valid, quiet answer - a version-less dev build
	// with the release check and the install ping off.
	About AboutOptions
}

// observationParserEngine is the process-wide parser engine for on-demand
// reparse/locate paths. It is set once by RegisterRoutes from
// analysis.parser_engine; a zero value means xir.
var observationParserEngine atomic.Value

func setObservationParserEngine(engine string) {
	if strings.EqualFold(strings.TrimSpace(engine), "observe") {
		observationParserEngine.Store("observe")
		return
	}
	observationParserEngine.Store("xir")
}

func currentObservationParserEngine() string {
	if value, ok := observationParserEngine.Load().(string); ok && value != "" {
		return value
	}
	return "xir"
}

// reparseTraceWithConfiguredEngine is the shared on-demand reparse used by the
// trace detail, locate and resource handlers, so they agree with the stored
// observation instead of always re-parsing with observe.
func reparseTraceWithConfiguredEngine(ctx context.Context, st *store.Store, traceID string) (observe.TraceObservation, error) {
	return observeworker.ReparseTraceWithEngine(ctx, st, nil, currentObservationParserEngine(), traceID)
}

// SecretMappingAdmin is the live administrative surface of the proxy's secret
// mapping store. The concrete implementation is *secretmask.Vault; the interface
// keeps the Monitor from depending on the proxy package and makes a nil value a
// clear "masking or the durable store is off" signal.
type SecretMappingAdmin interface {
	ListMappings(newestFirst bool, fn func(secretmask.MappingRow) error) error
	DeleteMappingBySeq(seq uint64) (secretmask.MappingRow, bool, error)
	MappingStats() (secretmask.MappingAdminStats, error)
	FlushMappings() error
}

// SecretSuppressionAdmin is the live false-positive list. The concrete
// implementation is also *secretmask.Vault; keeping it separate from
// SecretMappingAdmin lets a caller supply one without the other in tests.
type SecretSuppressionAdmin interface {
	ListSuppressions(newestFirst bool, fn func(secretmask.Suppression) error) error
	AddSuppression(rule, real, reason string) (secretmask.Suppression, error)
	DeleteSuppression(id uint64) (secretmask.Suppression, bool, error)
}

// AboutOptions is what the About page and the release check read.
type AboutOptions struct {
	Build BuildInfo
	// UpdateCheckEnabled turns the release lookup off for a deployment that
	// cannot reach GitHub. The check only ever runs when a person presses the
	// button, so this default is about air gaps, not about privacy. The
	// release feed URL itself is a project constant.
	UpdateCheckEnabled bool
}

// displayLocation anchors every day-based window ("today") and every calendar
// bucket boundary in the Monitor.
//
// Those windows used to be computed in UTC, which is only correct for an
// operator at UTC+0: for the deployment this serves, "today" started at 08:00
// local and the first eight hours of the operator's day were reported under
// yesterday. The default is therefore a real timezone rather than UTC, and the
// config layer falls back to the default rather than to UTC when the setting is
// unset or unparseable.
var displayLocation = time.UTC

// SetDisplayLocation sets the zone used for day-based windows. Passing nil
// leaves the current value in place, so callers that have no configuration can
// keep the default instead of silently reverting to UTC.
func SetDisplayLocation(loc *time.Location) {
	if loc != nil {
		displayLocation = loc
	}
}

// DisplayLocation reports the zone the day-based windows are computed in.
func DisplayLocation() *time.Location { return displayLocation }

func WithResponsesFunctionExecutorPersistence(st *store.Store) ResponsesFunctionExecutorStateOption {
	return func(s *ResponsesFunctionExecutorState) {
		s.store = st
	}
}

func WithResponsesFunctionExecutorManager(manager *functionexec.Manager) ResponsesFunctionExecutorStateOption {
	return func(s *ResponsesFunctionExecutorState) {
		s.manager = manager
	}
}

func NewResponsesFunctionExecutorState(cfg config.ResponsesFunctionExecutorConfig, opts ...ResponsesFunctionExecutorStateOption) *ResponsesFunctionExecutorState {
	state := &ResponsesFunctionExecutorState{cfg: cloneResponsesFunctionExecutorConfig(cfg)}
	for _, opt := range opts {
		if opt != nil {
			opt(state)
		}
	}
	return state
}

func (s *ResponsesFunctionExecutorState) summary() responsesFunctionExecutorsSummary {
	if s == nil {
		return responsesFunctionExecutorsSummaryFromConfig(config.ResponsesFunctionExecutorConfig{})
	}
	s.mu.RLock()
	cfg := cloneResponsesFunctionExecutorConfig(s.cfg)
	s.mu.RUnlock()
	return responsesFunctionExecutorsSummaryFromConfig(cfg)
}

func (s *ResponsesFunctionExecutorState) validate(req responsesFunctionExecutorUpdateRequest) (responsesFunctionExecutorsSummary, error) {
	if s == nil {
		s = NewResponsesFunctionExecutorState(config.ResponsesFunctionExecutorConfig{})
	}
	s.mu.RLock()
	cfg := cloneResponsesFunctionExecutorConfig(s.cfg)
	s.mu.RUnlock()
	updated, err := applyResponsesFunctionExecutorUpdate(cfg, req)
	if err != nil {
		return responsesFunctionExecutorsSummary{}, err
	}
	return responsesFunctionExecutorsSummaryFromConfig(updated), nil
}

func (s *ResponsesFunctionExecutorState) apply(ctx context.Context, req responsesFunctionExecutorUpdateRequest) (responsesFunctionExecutorsSummary, error) {
	if s == nil {
		s = NewResponsesFunctionExecutorState(config.ResponsesFunctionExecutorConfig{})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	updated, err := applyResponsesFunctionExecutorUpdate(cloneResponsesFunctionExecutorConfig(s.cfg), req)
	if err != nil {
		return responsesFunctionExecutorsSummary{}, err
	}
	if _, err := functionexec.Registrations(updated); err != nil {
		return responsesFunctionExecutorsSummary{}, err
	}
	if s.store != nil {
		if err := s.store.SaveResponsesFunctionExecutorConfigSnapshot(ctx, updated); err != nil {
			return responsesFunctionExecutorsSummary{}, err
		}
	}
	if s.manager != nil {
		if err := s.manager.Apply(updated); err != nil {
			return responsesFunctionExecutorsSummary{}, err
		}
	}
	s.cfg = cloneResponsesFunctionExecutorConfig(updated)
	return responsesFunctionExecutorsSummaryFromConfig(updated), nil
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type meResponse struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Scope    string `json:"scope"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type createTokenRequest struct {
	Name  string `json:"name"`
	Scope string `json:"scope"`
	TTL   string `json:"ttl"`
}

type createTokenResponse struct {
	Token  string `json:"token"`
	Prefix string `json:"prefix"`
}

type tokenListResponse struct {
	Items []tokenItem `json:"items"`
	Total int         `json:"total"`
}

type tokenItem struct {
	ID         int        `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scope      string     `json:"scope"`
	Enabled    bool       `json:"enabled"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

type healthThresholdView struct {
	TTFTDegradedRatio   float64 `json:"ttft_degraded_ratio"`
	ErrorRateDegraded   float64 `json:"error_rate_degraded"`
	TimeoutRateDegraded float64 `json:"timeout_rate_degraded"`
	ErrorRateOpen       float64 `json:"error_rate_open"`
	TimeoutRateOpen     float64 `json:"timeout_rate_open"`
	FailureThreshold    int64   `json:"failure_threshold"`
	OpenWindow          string  `json:"open_window"`
}

func (u *channelHeaderUpdate) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err == nil {
		u.Value = value
		return nil
	}
	var object struct {
		Value  string `json:"value"`
		Keep   bool   `json:"keep"`
		Delete bool   `json:"delete"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	u.Value = object.Value
	u.Keep = object.Keep
	u.Delete = object.Delete
	return nil
}

type usageSummaryView struct {
	RequestCount     int       `json:"request_count"`
	SuccessRequest   int       `json:"success_request"`
	FailedRequest    int       `json:"failed_request"`
	SuccessRate      float64   `json:"success_rate"`
	MissingUsage     int       `json:"missing_usage_request"`
	TotalTokens      int       `json:"total_tokens"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	CachedTokens     int       `json:"cached_tokens"`
	AvgTTFT          int       `json:"avg_ttft"`
	AvgDurationMs    int64     `json:"avg_duration_ms"`
	LastSeen         time.Time `json:"last_seen,omitempty"`
	CurrentRPM       int       `json:"current_rpm"`
	CurrentTPM       int       `json:"current_tpm"`
	AvgRPM           float64   `json:"avg_rpm"`
	AvgTPM           float64   `json:"avg_tpm"`
	RatesSampledAt   time.Time `json:"rates_sampled_at,omitempty"`
}

type usageTrendView struct {
	Time          time.Time `json:"time"`
	RequestCount  int       `json:"request_count"`
	FailedRequest int       `json:"failed_request"`
	MissingUsage  int       `json:"missing_usage_request"`
	TotalTokens   int       `json:"total_tokens"`
	ModelCount    int       `json:"model_count"`
	RPM           float64   `json:"rpm"`
	TPM           float64   `json:"tpm"`
}

func RegisterRoutes(mux *http.ServeMux, st *store.Store, opts ...RouteOptions) {
	if st != nil {
		cassette.Configure(st.OutputDir())
	}
	var opt RouteOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	SetDisplayLocation(opt.Location)
	setObservationParserEngine(opt.ParserEngine)
	monitorVerifier := opt.MonitorAuthVerifier
	if monitorVerifier == nil {
		monitorVerifier = opt.AuthVerifier
	}
	functionExecutorState := opt.ResponsesFunctionExecutorState
	if functionExecutorState == nil {
		stateOptions := []ResponsesFunctionExecutorStateOption{}
		functionExecutorStore := opt.ResponsesFunctionExecutorStore
		if functionExecutorStore == nil {
			functionExecutorStore = st
		}
		if functionExecutorStore != nil {
			stateOptions = append(stateOptions, WithResponsesFunctionExecutorPersistence(functionExecutorStore))
		}
		if opt.ResponsesFunctionExecutorManager != nil {
			stateOptions = append(stateOptions, WithResponsesFunctionExecutorManager(opt.ResponsesFunctionExecutorManager))
		}
		functionExecutorState = NewResponsesFunctionExecutorState(opt.ResponsesFunctionExecutors, stateOptions...)
	}
	mux.HandleFunc("/api/auth/status", authStatusAPIHandler(monitorVerifier))
	mux.HandleFunc("/api/auth/login", authLoginAPIHandler(opt.AuthStore, opt.MonitorJWT, opt.SessionTTL, opt.SecureMonitorCookie))
	mux.HandleFunc("/api/auth/logout", authLogoutAPIHandler(opt.SecureMonitorCookie))
	// A liveness probe must not require an operator token (a container runtime
	// cannot hold one) and must not report anything about the deployment: one
	// fixed JSON object, no store reads.
	mux.HandleFunc("/healthz", healthAPIHandler())
	mux.HandleFunc("/api/auth/check", monitorAuthRequired(authCheckAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/auth/me", monitorAuthRequired(authMeAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/auth/password", monitorAuthRequired(authChangePasswordAPIHandler(opt.AuthStore), monitorVerifier))
	mux.HandleFunc("/api/auth/tokens", monitorAuthRequired(authTokensAPIHandler(opt.AuthStore), monitorVerifier))
	mux.HandleFunc("/api/auth/tokens/", monitorAuthRequired(authTokenDetailAPIHandler(opt.AuthStore), monitorVerifier))
	mux.HandleFunc("/api/overview", monitorAuthRequired(overviewAPIHandler(st), monitorVerifier))
	// The About page is the one page every signed-in role may open: it reports
	// which build is running and where the project lives, and nothing about the
	// deployment. The release lookup behind it is user-initiated and cached; see
	// server_about_release.go.
	mux.HandleFunc("/api/about", monitorAuthRequired(aboutAPIHandler(opt.About, &installIdentity{store: st}), monitorVerifier))
	mux.HandleFunc("/api/version/latest", monitorAuthRequired(versionCheckAPIHandler(opt.About, newReleaseChecker(releaseFeedURL, opt.About.Build)), monitorVerifier))
	mux.HandleFunc("/api/events/summary", monitorAuthRequired(systemEventSummaryAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/events/read-all", monitorAuthRequired(systemEventReadAllAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/events/stream", monitorAuthRequired(systemEventStreamAPIHandler(st), monitorVerifier))
	// The console reads the realtime socket; /api/events/stream stays for
	// integrations that already speak SSE.
	realtime := newRealtimeHub(st)
	mux.HandleFunc("/api/events/ws", monitorAuthRequired(realtimeSocketAPIHandler(realtime), monitorVerifier))
	mux.HandleFunc("/api/events", monitorAuthRequired(systemEventListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/events/", monitorAuthRequired(systemEventDetailAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/responses/function-executors", monitorAdminRequired(responsesFunctionExecutorsAPIHandler(functionExecutorState), monitorVerifier))
	mux.HandleFunc("/api/responses/audit/trace", monitorAuthRequired(responsesAuditTraceAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/responses/audit/tool-calls", monitorAuthRequired(responsesToolCallAuditsAPIHandler(st), monitorVerifier))
	// /api/routing/exchanges and /api/routing/summary were retired (P3 API-only
	// dead-endpoint audit): no UI, MCP or CLI caller remained. Unregistered
	// /api/* paths fall through to appHandler and answer 404.
	mux.HandleFunc("/api/routing/inspect", monitorAuthRequired(routingInspectAPIHandler(st, opt.Router), monitorVerifier))
	mux.HandleFunc("/api/settings/routing", monitorAdminRequired(routingSettingsAPIHandler(st, opt.Router), monitorVerifier))
	mux.HandleFunc("/api/settings/analysis-queue", monitorAdminRequired(analysisQueueAPIHandler(st, opt.AnalysisQueue), monitorVerifier))
	mux.HandleFunc("/api/settings/analysis-queue/reset-backfill", monitorAdminRequired(analysisQueueAPIHandler(st, opt.AnalysisQueue), monitorVerifier))
	mux.HandleFunc("/api/settings/channels", monitorAuthRequired(channelBootstrapSettingsAPIHandler(st, opt.ChannelService), monitorVerifier))
	// The proxy URL may carry credentials and changing it moves every outbound
	// request, so this is admin-only like the rest of the system surface.
	mux.HandleFunc("/api/settings/network-proxy", monitorAdminRequired(networkProxySettingsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/settings/rates-alerts", monitorAdminRequired(ratesAlertsSettingsAPIHandler(st), monitorVerifier))
	// The certificate decides what every browser is served, so reading it is
	// open to any signed-in operator (it is a status page) and replacing it is
	// admin-only.
	mux.HandleFunc("/api/tls/certificate", monitorAuthRequired(tlsCertificateAPIHandler(opt.TLSCertificates), monitorVerifier))
	mux.HandleFunc("/api/model-aliases/validate", monitorAuthRequired(modelAliasValidateAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/model-aliases", monitorAdminRequired(configurationAPIHandler(st, opt.Router, opt.ChannelService, func(st *store.Store, _ *router.Router, _ *channel.Service) http.HandlerFunc {
		return modelAliasListCreateAPIHandler(st)
	}), monitorVerifier))
	mux.HandleFunc("/api/model-aliases/", monitorAdminRequired(configurationAPIHandler(st, opt.Router, opt.ChannelService, func(st *store.Store, _ *router.Router, _ *channel.Service) http.HandlerFunc {
		return modelAliasDetailAPIHandler(st)
	}), monitorVerifier))
	mux.HandleFunc("/api/traces", monitorAuthRequired(listAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/traces/", monitorAuthRequired(traceAPIHandlerWithSuppression(st, opt.Router, suppressionCheckerFrom(opt.SecretSuppressions), opt.Detectors), monitorVerifier))
	mux.HandleFunc("/api/resources", monitorAuthRequired(usagecounter.Wrap("api.resources", goneWithSunset("api/resources was removed; use /api/traces/{id}/resources", "docs/MONITOR_GUIDE.md")), monitorVerifier))
	mux.HandleFunc("/api/resources/backfill", monitorAdminRequired(usagecounter.Wrap("api.resources.backfill", goneWithSunset("api/resources/backfill was removed", "docs/MONITOR_GUIDE.md")), monitorVerifier))
	// Project attribution: the directory a harness declared in its prompt, per
	// session (the list this page reads) and per trace (the detail field).
	mux.HandleFunc("/api/projects", monitorAuthRequired(projectsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/projects/detection", monitorAuthRequired(projectDetectionAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/project-aliases", monitorAdminRequired(projectAliasesAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/projects/backfill", monitorAdminRequired(projectBackfillAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/sessions", monitorAuthRequired(sessionListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/sessions/", monitorAuthRequired(sessionDetailAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/findings", monitorAuthRequired(findingListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis/batch/reanalyze", monitorAdminRequired(analysisBatchReanalyzeAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis/jobs", monitorAuthRequired(analysisJobListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis/jobs/", monitorAuthRequired(analysisJobDetailAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/analysis", monitorAuthRequired(analysisListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/models", monitorAuthRequired(modelListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/models/", monitorAuthRequired(modelDetailAPIHandler(st), monitorVerifier))
	// The model square is the configuration-facing list: every model an enabled
	// channel exposes, with its catalogue card. /api/models above stays the
	// traffic-facing list and is unchanged.
	mux.HandleFunc("/api/model-square", monitorAuthRequired(modelSquareAPIHandler(st), monitorVerifier))
	// /api/secrets/local-key was retired (P3): the CLI `db secret` reads the
	// store directly and was the only operator entry point.
	mux.HandleFunc("/api/secret-masks", monitorAdminRequired(credentialMaskAuditListAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/secret-masks/", monitorAdminRequired(credentialMaskAuditDetailAPIHandler(st), monitorVerifier))
	// The global real-to-stand-in mapping file behind 质量 → 遮蔽映射. Unlike the
	// audit rows above, these pairs are not tied to one trace; they are what the
	// vault consults before rendering a new fake.
	mux.HandleFunc("/api/secret-mappings", monitorAdminRequired(secretMappingListAPIHandler(opt.SecretMappings), monitorVerifier))
	mux.HandleFunc("/api/secret-mappings/", monitorAdminRequired(secretMappingDeleteAPIHandler(opt.SecretMappings), monitorVerifier))
	// The false-positive list consulted before a replacement is rendered. It is
	// policy, not an audit: an entry stops masking, and removing it re-enables
	// the rule the next time the value appears.
	mux.HandleFunc("/api/secret-suppressions", monitorAdminRequired(secretSuppressionAPIHandler(opt.SecretSuppressions), monitorVerifier))
	mux.HandleFunc("/api/secret-suppressions/", monitorAdminRequired(secretSuppressionDeleteAPIHandler(opt.SecretSuppressions), monitorVerifier))
	// /api/provider-setup/ (validate/apply) was retired (P3): the create dialog
	// now uses /api/provider-probe plus /api/channels; no live caller remained.
	mux.HandleFunc("/api/provider-probe/report/apply", monitorAdminRequired(providerProbeReportApplyAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-probe/report", monitorAdminRequired(providerProbeReportAPIHandler(st, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-probe", monitorAdminRequired(providerProbeAPIHandler(), monitorVerifier))
	mux.HandleFunc("/api/provider-model-test", monitorAdminRequired(providerModelTestAPIHandler(st, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-model-detect", monitorAdminRequired(providerModelDetectAPIHandler(st, opt.ChannelService, opt.Router), monitorVerifier))
	mux.HandleFunc("/api/channels", monitorAdminRequired(channelListCreateAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/channels/", monitorAdminRequired(channelDetailAPIHandler(st, opt.Router, opt.ChannelService), monitorVerifier))
	mux.HandleFunc("/api/provider-presets", monitorAuthRequired(usagecounter.Wrap("api.provider_presets", providerPresetAPIHandler(st)), monitorVerifier))
	mux.HandleFunc("/api/catalog/providers", monitorAuthRequired(usagecounter.Wrap("api.catalog.providers", deprecatedCatalogHandler(st)), monitorVerifier))
	// Channel plugins gate the official catalog only; routing never depends on
	// them. The management surface is admin-only like the other settings.
	mux.HandleFunc("/api/plugins", monitorAdminRequired(pluginsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/plugins/", monitorAdminRequired(pluginDetailAPIHandler(st), monitorVerifier))
	// Detection plugins gate which detectors run (masking, audit, reanalysis);
	// the forwarding core never depends on a plugin identity. Admin-only.
	mux.HandleFunc("/api/detector-plugins", monitorAdminRequired(detectorPluginsAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/detector-plugins/stats", monitorAdminRequired(detectorPluginStatsAPIHandler(st, opt.Detectors, opt.SecretMappings, opt.SecretSuppressions), monitorVerifier))
	mux.HandleFunc("/api/detector-plugins/secretmask/test", monitorAdminRequired(detectorSandboxAPIHandler(opt.SecretSuppressions), monitorVerifier))
	mux.HandleFunc("/api/detector-plugins/", monitorAdminRequired(detectorPluginDetailAPIHandler(st, opt.Detectors, opt.SecretMappings), monitorVerifier))
	// The static XIR structure map (质量 → XIR 结构): metadata only, no traffic
	// and no store reads, so any signed-in role can render it. The plugin
	// overlay comes from the admin-only detector-plugins catalog above.
	mux.HandleFunc("/api/xir/structure", monitorAuthRequired(usagecounter.Wrap("api.xir.structure", goneWithSunset("api/xir/structure was removed; see docs/XIR_STRUCTURE.md", "docs/XIR_STRUCTURE.md")), monitorVerifier))
	mux.HandleFunc("/api/upstreams", monitorAuthRequired(usagecounter.Wrap("api.upstreams", upstreamListAPIHandler(st, opt.Router)), monitorVerifier))
	mux.HandleFunc("/api/upstreams/", monitorAuthRequired(usagecounter.Wrap("api.upstreams.detail", upstreamDetailAPIHandler(st, opt.Router)), monitorVerifier))
	// The system page is admin-only: it exposes process internals, the database
	// statistics and (when armed) statement text.
	mux.HandleFunc("/api/system/runtime", monitorAdminRequired(systemRuntimeAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/system/db", monitorAdminRequired(systemDatabaseAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/system/slow-queries", monitorAdminRequired(systemSlowQueriesAPIHandler(st), monitorVerifier))
	mux.HandleFunc("/api/system/host", monitorAdminRequired(systemHostAPIHandler(), monitorVerifier))
	// pprof is mounted on the Monitor mux; see registerPprofHandlers.
	if opt.DebugPprofEnabled {
		registerPprofHandlers(mux, monitorVerifier)
	} else {
		mux.HandleFunc("/debug/", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	mux.Handle("/", appHandler())
}

func (r *responsesFunctionExecutorUpdateRequest) UnmarshalJSON(data []byte) error {
	type alias responsesFunctionExecutorUpdateRequest
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if err := validateJSONKeys(raw, map[string]struct{}{
		"validate_only":    {},
		"enabled":          {},
		"timeout":          {},
		"max_result_bytes": {},
		"redaction":        {},
		"executors":        {},
	}); err != nil {
		return err
	}
	if redactionRaw, ok := raw["redaction"]; ok {
		var redaction map[string]json.RawMessage
		if err := json.Unmarshal(redactionRaw, &redaction); err != nil {
			return err
		}
		if err := validateJSONKeys(redaction, map[string]struct{}{"arguments": {}, "output": {}}); err != nil {
			return err
		}
	}
	if executorsRaw, ok := raw["executors"]; ok {
		var executors []map[string]json.RawMessage
		if err := json.Unmarshal(executorsRaw, &executors); err != nil {
			return err
		}
		for _, executor := range executors {
			if err := validateJSONKeys(executor, map[string]struct{}{
				"name":    {},
				"type":    {},
				"enabled": {},
				"process": {},
			}); err != nil {
				return err
			}
			if processRaw, ok := executor["process"]; ok {
				var process map[string]json.RawMessage
				if err := json.Unmarshal(processRaw, &process); err != nil {
					return err
				}
				if err := validateJSONKeys(process, map[string]struct{}{
					"working_dir":              {},
					"require_absolute_command": {},
					"allowed_command_dirs":     {},
					"reject_root":              {},
				}); err != nil {
					return err
				}
			}
		}
	}
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = responsesFunctionExecutorUpdateRequest(decoded)
	_, r.ExecutorsSet = raw["executors"]
	return nil
}

func validateJSONKeys(raw map[string]json.RawMessage, allowed map[string]struct{}) error {
	for key := range raw {
		if _, ok := allowed[key]; !ok {
			return fmt.Errorf("unknown field %q", key)
		}
	}
	return nil
}

func applyResponsesFunctionExecutorUpdate(cfg config.ResponsesFunctionExecutorConfig, req responsesFunctionExecutorUpdateRequest) (config.ResponsesFunctionExecutorConfig, error) {
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if strings.TrimSpace(req.Timeout) != "" {
		timeout, err := time.ParseDuration(strings.TrimSpace(req.Timeout))
		if err != nil {
			return config.ResponsesFunctionExecutorConfig{}, errors.New("timeout must be a Go duration such as 5s")
		}
		cfg.Timeout = timeout
	}
	if req.MaxResultBytes != nil {
		cfg.MaxResultBytes = *req.MaxResultBytes
	}
	if req.Redaction != nil {
		if req.Redaction.Arguments != nil {
			cfg.Redaction.Arguments = *req.Redaction.Arguments
		}
		if req.Redaction.Output != nil {
			cfg.Redaction.Output = *req.Redaction.Output
		}
	}
	if req.ExecutorsSet {
		cfg.Executors = mergeResponsesFunctionExecutorBindings(cfg.Executors, req.Executors)
	}
	return cfg, nil
}

func mergeResponsesFunctionExecutorBindings(current []config.ResponsesFunctionExecutorBinding, patches []responsesFunctionExecutorBindingPatch) []config.ResponsesFunctionExecutorBinding {
	byName := make(map[string]config.ResponsesFunctionExecutorBinding, len(current))
	for _, binding := range current {
		byName[strings.TrimSpace(binding.Name)] = binding
	}
	out := make([]config.ResponsesFunctionExecutorBinding, 0, len(patches))
	for _, patch := range patches {
		name := strings.TrimSpace(patch.Name)
		binding := byName[name]
		binding.Name = name
		if strings.TrimSpace(patch.Type) != "" {
			binding.Type = patch.Type
		}
		if patch.Enabled != nil {
			binding.Enabled = cloneBoolPtr(patch.Enabled)
		}
		if patch.Process != nil {
			binding.Process.WorkingDir = patch.Process.WorkingDir
			if patch.Process.RequireAbsoluteCommand != nil {
				binding.Process.RequireAbsoluteCommand = *patch.Process.RequireAbsoluteCommand
			}
			if patch.Process.AllowedCommandDirs != nil {
				binding.Process.AllowedCommandDirs = append([]string{}, patch.Process.AllowedCommandDirs...)
			}
			if patch.Process.RejectRoot != nil {
				binding.Process.RejectRoot = *patch.Process.RejectRoot
			}
		}
		out = append(out, binding)
	}
	return out
}

func cloneResponsesFunctionExecutorConfig(cfg config.ResponsesFunctionExecutorConfig) config.ResponsesFunctionExecutorConfig {
	cfg.Warnings = append([]string{}, cfg.Warnings...)
	cfg.Executors = append([]config.ResponsesFunctionExecutorBinding(nil), cfg.Executors...)
	for i := range cfg.Executors {
		cfg.Executors[i].Enabled = cloneBoolPtr(cfg.Executors[i].Enabled)
		cfg.Executors[i].Args = append([]string{}, cfg.Executors[i].Args...)
		cfg.Executors[i].EnvAllowlist = append([]string{}, cfg.Executors[i].EnvAllowlist...)
		cfg.Executors[i].Process.AllowedCommandDirs = append([]string{}, cfg.Executors[i].Process.AllowedCommandDirs...)
		cfg.Executors[i].Warnings = append([]string{}, cfg.Executors[i].Warnings...)
		if cfg.Executors[i].Env != nil {
			env := make(map[string]string, len(cfg.Executors[i].Env))
			for key, value := range cfg.Executors[i].Env {
				env[key] = value
			}
			cfg.Executors[i].Env = env
		}
	}
	return cfg
}

func cloneBoolPtr(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func inputModalitiesFromCapabilities(features llmspecs.Capability) []string {
	out := make([]string, 0, 4)
	if features.Has(llmspecs.ModalityTextIn) {
		out = append(out, "text")
	}
	if features.Has(llmspecs.ModalityImageIn) {
		out = append(out, "image")
	}
	if features.Has(llmspecs.ModalityAudioIn) {
		out = append(out, "audio")
	}
	if features.Has(llmspecs.ModalityVideoIn) {
		out = append(out, "video")
	}
	if features.Has(llmspecs.ModalityFileIn) {
		out = append(out, "file")
	}
	return out
}

func outputModalitiesFromCapabilities(features llmspecs.Capability) []string {
	out := make([]string, 0, 3)
	if features.Has(llmspecs.ModalityTextOut) {
		out = append(out, "text")
	}
	if features.Has(llmspecs.ModalityImageOut) {
		out = append(out, "image")
	}
	if features.Has(llmspecs.ModalityAudioOut) {
		out = append(out, "audio")
	}
	if features.Has(llmspecs.ModalityVideoOut) {
		out = append(out, "video")
	}
	if features.Has(llmspecs.ModalityFileOut) {
		out = append(out, "file")
	}
	return out
}

func appliedProviderProbeSuggestions(items []channel.ProviderProbeApplyItem) bool {
	for _, item := range items {
		if item.Applied {
			return true
		}
	}
	return false
}

func appHandler() http.Handler {
	distFS, err := fs.Sub(uiFS, "ui/dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "embedded ui not available", http.StatusInternalServerError)
		})
	}

	fileServer := http.FileServer(http.FS(distFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}

		clean := strings.TrimPrefix(pathClean(r.URL.EscapedPath()), "/")
		if clean == "" {
			serveEmbeddedIndex(distFS, w, r)
			return
		}
		if _, err := fs.Stat(distFS, clean); err == nil {
			if strings.HasPrefix(clean, "assets/") {
				// Content-hashed build output: a new build changes the name,
				// so the bytes under one name never change.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// A missing build asset must 404, not fall back to index.html: a
		// browser holding a cached pre-rebuild index asks for the old hashed
		// names, and answering a module-script request with HTML makes the
		// browser reject it on MIME type and white-screen the console.
		if strings.HasPrefix(clean, "assets/") {
			http.NotFound(w, r)
			return
		}
		serveEmbeddedIndex(distFS, w, r)
	})
}

func capabilityIntPtr(value *bool) *int {
	if value == nil {
		return nil
	}
	out := 0
	if *value {
		out = 1
	}
	return &out
}

func positiveIntPtr(value *int) *int {
	if value == nil || *value <= 0 {
		return nil
	}
	return value
}

func normalizeModelList(models []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.ToLower(strings.TrimSpace(model))
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		out = append(out, model)
	}
	sort.Strings(out)
	return out
}

func normalizeModelAliasPreview(record store.ModelAliasRecord) store.ModelAliasRecord {
	record.ID = strings.TrimSpace(record.ID)
	record.Alias = strings.ToLower(strings.TrimSpace(record.Alias))
	record.TargetModel = strings.ToLower(strings.TrimSpace(record.TargetModel))
	record.ChannelID = strings.TrimSpace(record.ChannelID)
	record.Description = strings.TrimSpace(record.Description)
	record.Source = strings.TrimSpace(record.Source)
	return record
}

func writeAliasError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "model alias not found"})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func writeAliasValidationError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrModelAliasConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

func parseBoolQuery(value string, fallback bool) bool {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func capabilityBool(value *int) *bool {
	if value == nil {
		return nil
	}
	out := *value != 0
	return &out
}

func decodeStringList(raw string) []string {
	var out []string
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "[]"
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func probeRunMeta(raw string) (string, string) {
	var meta struct {
		FailureReason string `json:"failure_reason"`
		RetryHint     string `json:"retry_hint"`
	}
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return "", ""
	}
	return meta.FailureReason, meta.RetryHint
}

func usageSummaryViewFromRecord(record store.UsageSummaryRecord) usageSummaryView {
	return usageSummaryView{
		RequestCount:     record.RequestCount,
		SuccessRequest:   record.SuccessRequest,
		FailedRequest:    record.FailedRequest,
		SuccessRate:      record.SuccessRate,
		MissingUsage:     record.MissingUsage,
		TotalTokens:      record.TotalTokens,
		PromptTokens:     record.PromptTokens,
		CompletionTokens: record.CompletionTokens,
		CachedTokens:     record.CachedTokens,
		AvgTTFT:          record.AvgTTFT,
		AvgDurationMs:    record.AvgDurationMs,
		LastSeen:         record.LastSeen,
		CurrentRPM:       record.CurrentRPM,
		CurrentTPM:       record.CurrentTPM,
		AvgRPM:           record.AvgRPM,
		AvgTPM:           record.AvgTPM,
		RatesSampledAt:   record.RatesSampledAt,
	}
}

func usageTrendViews(records []store.UsageTrendRecord) []usageTrendView {
	out := make([]usageTrendView, 0, len(records))
	for _, record := range records {
		out = append(out, usageTrendView{
			Time:          record.Time,
			RequestCount:  record.RequestCount,
			FailedRequest: record.FailedRequest,
			MissingUsage:  record.MissingUsage,
			TotalTokens:   record.TotalTokens,
			ModelCount:    record.ModelCount,
			RPM:           record.RPM,
			TPM:           record.TPM,
		})
	}
	return out
}

func redactHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		if isSecretHeader(key) && strings.TrimSpace(value) != "" {
			out[key] = "***"
			continue
		}
		out[key] = value
	}
	return out
}

func applyHeaderUpdates(existingJSON string, updates map[string]channelHeaderUpdate) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(existingJSON) != "" {
		_ = json.Unmarshal([]byte(existingJSON), &out)
	}
	next := map[string]string{}
	for key, update := range updates {
		name := strings.TrimSpace(key)
		if name == "" || update.Delete {
			continue
		}
		if update.Keep {
			if value, ok := out[name]; ok {
				next[name] = value
			}
			continue
		}
		next[name] = update.Value
	}
	return next
}

func isSecretHeader(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	return key == "authorization" || strings.Contains(key, "api-key") || strings.Contains(key, "apikey") || strings.Contains(key, "token")
}

func valueOrExisting(value string, existing string) string {
	if strings.TrimSpace(value) == "" {
		return existing
	}
	return strings.TrimSpace(value)
}

func secretHint(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if len(secret) <= 8 {
		return secret
	}
	return secret[:3] + "..." + secret[len(secret)-4:]
}

func buildUpstreamItems(st *store.Store, rtr *router.Router, since time.Time, modelFilter string) ([]upstreamItem, error) {
	// Always a non-nil slice so the API answers [] rather than null when no
	// router is configured.
	items := make([]upstreamItem, 0)
	analyticsByID := map[string]store.UpstreamAnalyticsRecord{}
	if st != nil {
		analytics, err := st.ListUpstreamAnalytics(5, 3, since, modelFilter)
		if err != nil {
			return nil, fmt.Errorf("query upstream analytics: %w", err)
		}
		for _, item := range analytics {
			analyticsByID[item.UpstreamID] = item
		}
	}

	// Routing state lives in the router's published snapshots only. The legacy
	// projection fallback was retired with the projection writes: without a
	// router there are no upstreams to list, and legacy rows are never served.
	if rtr != nil {
		for _, snapshot := range rtr.Snapshots() {
			items = append(items, newUpstreamItemFromSnapshot(snapshot, analyticsByID[snapshot.ID]))
		}
	}
	return items, nil
}

func newUpstreamItemFromSnapshot(snapshot router.Snapshot, analytics store.UpstreamAnalyticsRecord) upstreamItem {
	return upstreamItem{
		ID:                snapshot.ID,
		Name:              snapshot.Name,
		Enabled:           snapshot.Enabled,
		Priority:          snapshot.Priority,
		Weight:            snapshot.Weight,
		CapacityHint:      snapshot.CapacityHint,
		ModelDiscovery:    snapshot.ModelDiscovery,
		BaseURL:           snapshot.BaseURL,
		ProviderPreset:    snapshot.ProviderPreset,
		APIType:           snapshot.APIType,
		Mode:              snapshot.Mode,
		ProtocolFamily:    snapshot.ProtocolFamily,
		RoutingProfile:    snapshot.RoutingProfile,
		HealthState:       snapshot.HealthState,
		Inflight:          snapshot.Inflight,
		TTFTFastMs:        snapshot.TTFTFastMs,
		TTFTSlowMs:        snapshot.TTFTSlowMs,
		LatencyFastMs:     snapshot.LatencyFastMs,
		ErrorRate:         snapshot.ErrorRate,
		TimeoutRate:       snapshot.TimeoutRate,
		LastRefreshAt:     snapshot.LastRefreshAt,
		LastRefreshStatus: snapshot.LastRefreshStatus,
		LastRefreshError:  snapshot.LastRefreshError,
		OpenUntil:         snapshot.OpenUntil,
		Models:            snapshot.Models,
		RequestCount:      analytics.RequestCount,
		SuccessRequest:    analytics.SuccessRequest,
		FailedRequest:     analytics.FailedRequest,
		SuccessRate:       analytics.SuccessRate,
		TotalTokens:       analytics.TotalTokens,
		AvgTTFT:           analytics.AvgTTFT,
		LastSeen:          analytics.LastSeen,
		CurrentRPM:        analytics.CurrentRPM,
		CurrentTPM:        analytics.CurrentTPM,
		RatesSampledAt:    analytics.RatesSampledAt,
		RecentModels:      analytics.Models,
		LastModel:         analytics.LastModel,
		RecentErrors:      analytics.RecentErrors,
		RecentFailures:    toUpstreamFailureItems(analytics.RecentFailures),
	}
}

func toHealthThresholdView(thresholds router.HealthThresholds) healthThresholdView {
	return healthThresholdView{
		TTFTDegradedRatio:   thresholds.TTFTDegradedRatio,
		ErrorRateDegraded:   thresholds.ErrorRateDegraded,
		TimeoutRateDegraded: thresholds.TimeoutRateDegraded,
		ErrorRateOpen:       thresholds.ErrorRateOpen,
		TimeoutRateOpen:     thresholds.TimeoutRateOpen,
		FailureThreshold:    thresholds.FailureThreshold,
		OpenWindow:          thresholds.OpenWindow.String(),
	}
}

func selectedUpstreamHealthView(rtr *router.Router, upstreamID string) *traceUpstreamHealthView {
	if rtr == nil || strings.TrimSpace(upstreamID) == "" {
		return nil
	}
	thresholds := toHealthThresholdView(rtr.HealthThresholds())
	for _, snapshot := range rtr.Snapshots() {
		if snapshot.ID != upstreamID {
			continue
		}
		return &traceUpstreamHealthView{
			ID:                snapshot.ID,
			HealthState:       snapshot.HealthState,
			TTFTFastMs:        snapshot.TTFTFastMs,
			TTFTSlowMs:        snapshot.TTFTSlowMs,
			LatencyFastMs:     snapshot.LatencyFastMs,
			ErrorRate:         snapshot.ErrorRate,
			TimeoutRate:       snapshot.TimeoutRate,
			Inflight:          snapshot.Inflight,
			LastRefreshAt:     snapshot.LastRefreshAt,
			LastRefreshStatus: snapshot.LastRefreshStatus,
			HealthThresholds:  thresholds,
		}
	}
	return nil
}

func toUpstreamFailureItems(records []store.UpstreamFailureRecord) []upstreamFailureItem {
	out := make([]upstreamFailureItem, 0, len(records))
	for _, record := range records {
		out = append(out, upstreamFailureItem{
			TraceID:    record.TraceID,
			Model:      record.Model,
			Endpoint:   record.Endpoint,
			Reason:     record.Reason,
			StatusCode: record.StatusCode,
			RecordedAt: record.RecordedAt,
			ErrorText:  record.ErrorText,
		})
	}
	return out
}

func analyticsBucketSpec(window string) (time.Duration, int) {
	switch window {
	case "today":
		return time.Hour, 24
	case "30d":
		return 24 * time.Hour, 30
	case "7d":
		return 24 * time.Hour, 7
	case "all":
		return 24 * time.Hour, 30
	default:
		return time.Hour, 24
	}
}

func parseUpstreamWindow(value string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", startOfDisplayDay(now)
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	case "all":
		return "all", time.Time{}
	default:
		return "today", startOfDisplayDay(now)
	}
}

func parseOverviewWindow(value string) (string, time.Time, time.Duration, int) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", startOfDisplayDay(now), time.Hour, 24
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour), 12 * time.Hour, 14
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour), 24 * time.Hour, 30
	case "all":
		return "all", time.Time{}, 24 * time.Hour, 14
	default:
		return "today", startOfDisplayDay(now), time.Hour, 24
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

func parseAnalyticsWindow(value string) (string, time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "today", "", "24h":
		return "today", startOfDisplayDay(now)
	case "7d":
		return "7d", now.Add(-7 * 24 * time.Hour)
	case "30d":
		return "30d", now.Add(-30 * 24 * time.Hour)
	case "all":
		return "all", time.Time{}
	default:
		return "today", startOfDisplayDay(now)
	}
}

// startOfDisplayDay is midnight of now's calendar day in the display timezone.
func startOfDisplayDay(now time.Time) time.Time {
	year, month, day := now.In(displayLocation).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, displayLocation)
}

func serveEmbeddedIndex(distFS fs.FS, w http.ResponseWriter, r *http.Request) {
	content, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		http.Error(w, "embedded ui not available", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The entry point names the current hashed assets; a cached copy from a
	// previous build would request names this binary no longer carries.
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(content)
}

func listAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "store not configured"})
			return
		}

		page := parseInt(r.URL.Query().Get("page"), 1)
		pageSize := parsePageSize(r.URL.Query().Get("page_size"))
		filter := parseListFilter(r)
		result, err := st.ListPage(page, pageSize, filter)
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
		writeJSON(w, http.StatusOK, resp)
	}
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
				usagecounter.Observe("api.session.reanalyze")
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

func findingListAPIHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		filter := store.FindingFilter{
			Category: strings.TrimSpace(r.URL.Query().Get("category")),
			Severity: strings.TrimSpace(r.URL.Query().Get("severity")),
		}
		limit := parseInt(r.URL.Query().Get("limit"), 50)
		if limit <= 0 {
			limit = 50
		}
		if limit > 200 {
			limit = 200
		}
		page := parseInt(r.URL.Query().Get("page"), 1)
		if page < 1 {
			page = 1
		}
		findings, total, err := st.ListAllFindingsPage(filter, limit, (page-1)*limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		items := make([]findingView, 0, len(findings))
		for _, finding := range findings {
			items = append(items, findingViewFromObservation(finding))
		}
		writeJSON(w, http.StatusOK, findingListResponse{
			Items:    items,
			Total:    total,
			Page:     page,
			PageSize: limit,
			Severity: filter.Severity,
			Category: filter.Category,
		})
	}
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

		windowLabel, since, bucketSize, bucketCount := parseOverviewWindow(r.URL.Query().Get("window"))
		sections, err := parseOverviewSections(r.URL.Query().Get("sections"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		dashboard, err := st.Overview(store.OverviewOptions{
			Since:       since,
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

// suppressionCheckerFrom adapts the vault's suppression list to the audit
// lane. The interface is optional so a test or a deployment without a vault
// simply reports every match.
func suppressionCheckerFrom(admin SecretSuppressionAdmin) func(rule string, value []byte) bool {
	checker, ok := admin.(interface {
		Suppressed(rule string, real []byte) bool
	})
	if !ok {
		return nil
	}
	return checker.Suppressed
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
			usagecounter.Observe("api.trace.trajectory")
			goneWithSunset("the single-trace trajectory API was removed; export the session instead", "docs/MONITOR_GUIDE.md")(w, r)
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
			usagecounter.Observe("api.trace.reparse")
			goneWithSunset("the HTTP reparse entry was removed; use `trajecta analyze reparse`", "docs/MONITOR_GUIDE.md")(w, r)
		// The "scan" action was retired (P3): CLI `analyze scan` and the MCP
		// reanalyze tool call the reanalysis service directly.
		case len(parts) == 2 && parts[1] == "repair-usage" && r.Method == http.MethodPost:
			usagecounter.Observe("api.trace.repair_usage")
			goneWithSunset("the HTTP repair-usage entry was removed; use `trajecta analyze repair-usage`", "docs/MONITOR_GUIDE.md")(w, r)
		case len(parts) == 2 && parts[1] == "reanalyze" && r.Method == http.MethodPost:
			usagecounter.Observe("api.trace.reanalyze")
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

func requestMode(mode string, fallback string) string {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		return fallback
	}
	return mode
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
	writeJSON(w, http.StatusOK, payload)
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
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          entry.ID,
		"protocol":    result.Protocol,
		"operation":   result.Operation,
		"streaming":   result.Streaming,
		"warnings":    result.Warnings,
		"detections":  result.Detections,
		"observation": result.Observation,
	})
}

func handleTraceFindings(w http.ResponseWriter, r *http.Request, st *store.Store, entry store.LogEntry, det *detector.Runtime, suppressed func(rule string, value []byte) bool) {
	filter := store.FindingFilter{
		Category: strings.TrimSpace(r.URL.Query().Get("category")),
		Severity: strings.TrimSpace(r.URL.Query().Get("severity")),
	}
	// Read the whole trace, then merge and group, then filter. Filtering first
	// would hide the analyzer row from the cross-plane duplicate check, so a
	// category view would show the advisory XIR copy of a value the default
	// view already attributes to the analyzer.
	findings, err := st.ListFindings(entry.ID, store.FindingFilter{})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	items := make([]findingView, 0, len(findings))
	for _, finding := range findings {
		items = append(items, findingViewFromObservation(finding))
	}
	items = append(items, xirFindings(st, entry, items, det, suppressed)...)
	items = filterFindingViews(groupFindingViews(items), filter)
	writeJSON(w, http.StatusOK, findingListResponse{
		ID:       entry.ID,
		Items:    items,
		Total:    len(items),
		Severity: filter.Severity,
		Category: filter.Category,
	})
}

// filterFindingViews applies the list's category/severity filter to grouped
// cards. Every location in a group shares the representative's category, so the
// filter never splits a card.
func filterFindingViews(items []findingView, filter store.FindingFilter) []findingView {
	if filter.Category == "" && filter.Severity == "" {
		return items
	}
	out := make([]findingView, 0, len(items))
	for _, item := range items {
		if filter.Category != "" && item.Category != filter.Category {
			continue
		}
		if filter.Severity != "" && item.Severity != filter.Severity {
			continue
		}
		out = append(out, item)
	}
	return out
}

func handleTracePerformance(w http.ResponseWriter, entry store.LogEntry) {
	writeJSON(w, http.StatusOK, performanceResponse{
		ID:          entry.ID,
		Scope:       "trace",
		Performance: buildTracePerformance(entry),
	})
}

// maxCassetteBytes is the bounded-read budget. It is a variable so the
// contract test can exercise the over-limit path with a small fixture.
var maxCassetteBytes int64 = cassette.DefaultMaxBytes

// writeCassetteTooLarge answers with a summary plus a download link instead of
// a 5xx: the client asked for a trace that exists, and only its size is over
// the read budget.
func writeCassetteTooLarge(w http.ResponseWriter, entry store.LogEntry, absPath string) {
	size := int64(0)
	if info, err := os.Stat(absPath); err == nil {
		size = info.Size()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":           entry.ID,
		"truncated":    true,
		"limit_bytes":  maxCassetteBytes,
		"size_bytes":   size,
		"download_url": "/api/traces/" + entry.ID + "/download",
		"message":      "cassette exceeds the read limit; download the raw file instead",
	})
}

func handleTraceDetail(w http.ResponseWriter, r *http.Request, st *store.Store, absPath string, entry store.LogEntry, rtr *router.Router) {
	content, err := cassette.Shared().ReadBoundedLimit(r.Context(), absPath, maxCassetteBytes)
	if err != nil {
		if errors.Is(err, cassette.ErrTooLarge) {
			writeCassetteTooLarge(w, entry, absPath)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "file not found"})
		return
	}
	parsed, err := appquery.LoadDetailDocument(content)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse error: " + err.Error()})
		return
	}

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
	resp.Events = buildTimelineEventViews(buildTimelineDocument(content))
	writeJSON(w, http.StatusOK, resp)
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
	content, err := cassette.Shared().ReadBoundedLimit(r.Context(), absPath, maxCassetteBytes)
	if err != nil {
		if errors.Is(err, cassette.ErrTooLarge) {
			writeCassetteTooLarge(w, entry, absPath)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "file not found"})
		return
	}
	parsed, err := appquery.LoadDetailDocument(content)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse error: " + err.Error()})
		return
	}

	payload := rawDetailResponse{
		ID:               entry.ID,
		RequestProtocol:  parsed.ReqFull,
		ResponseProtocol: parsed.ResFull,
		Header: recordHeaderView{
			Version: parsed.Header.Version,
			Meta:    parsed.Header.Meta,
			Layout:  parsed.Header.Layout,
			Usage:   parsed.Header.Usage,
		},
		Events: toEventViewsFromRecord(timelineEvents(buildTimelineDocument(content))),
	}
	writeJSON(w, http.StatusOK, payload)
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

func findingViewFromObservation(finding observe.Finding) findingView {
	return findingView{
		ID:              finding.ID,
		TraceID:         finding.TraceID,
		Category:        finding.Category,
		Severity:        string(finding.Severity),
		Confidence:      finding.Confidence,
		Title:           finding.Title,
		Description:     finding.Description,
		EvidencePath:    finding.EvidencePath,
		EvidenceExcerpt: finding.EvidenceExcerpt,
		NodeID:          finding.NodeID,
		MatchHash:       finding.MatchHash,
		Detector:        finding.Detector,
		DetectorVersion: finding.DetectorVersion,
		Source:          "analyzer",
		CreatedAt:       finding.CreatedAt,
	}
}

// xirFindings surfaces the on-demand XIR/detect detections that the persisted
// analyzer pass did not already record. They are advisory and never carry the
// matched value; the source field keeps the two planes distinguishable.
func xirFindings(st *store.Store, entry store.LogEntry, existing []findingView, detectors *detector.Runtime, suppressed func(rule string, value []byte) bool) []findingView {
	if strings.TrimSpace(entry.LogPath) == "" {
		return nil
	}
	inspector := auditpkg.New()
	inspector.Detectors = detectors
	inspector.Suppressed = suppressed
	result, err := inspector.InspectFile(context.Background(), entry.LogPath)
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		seen[item.EvidencePath+"\x00"+item.Title] = struct{}{}
	}
	out := make([]findingView, 0, len(result.Detections))
	for _, detection := range result.Detections {
		item := xirDetectionFinding(entry.ID, entry.Header.Meta.Time, detection, st.MatchFingerprint(detection.Matched))
		key := item.EvidencePath + "\x00" + item.Title
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		// The exact-path check above can never fire across the two planes: the
		// analyzer titles a credential finding "Credential: <rule>" while the
		// XIR plane titles it "Sensitive data: <rule>", and the two projections
		// name the same node with different paths. Compare the rule and the
		// value instead, so a trace that the analyzer already covered does not
		// show every matched value twice.
		if coveredByAnalyzer(item, existing) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// coveredByAnalyzer reports whether a persisted analyzer finding already proves
// the same rule at the same value. A new row carries the match hash, so the
// hash decides; a row written before match_hash existed carries only its place,
// which is the coarsest common key. A different value of the same rule at the
// same place is still a second finding and is kept.
func coveredByAnalyzer(item findingView, existing []findingView) bool {
	rule := findingRule(item.Title)
	if rule == "" {
		return false
	}
	category := findingGroupCategory(item)
	hash := strings.TrimSpace(item.MatchHash)
	place := findingPathPlace(item.EvidencePath)
	for _, have := range existing {
		if findingGroupCategory(have) != category || findingRule(have.Title) != rule {
			continue
		}
		haveHash := strings.TrimSpace(have.MatchHash)
		switch {
		case haveHash != "" && hash != "":
			if haveHash == hash {
				return true
			}
		case findingPathPlace(have.EvidencePath) == place:
			return true
		}
	}
	return false
}

func xirDetectionFinding(traceID string, when time.Time, detection auditpkg.Detection, matchHash string) findingView {
	severity := "low"
	switch {
	case detection.Confidence >= 0.9:
		severity = "high"
	case detection.Confidence >= 0.7:
		severity = "medium"
	}
	if when.IsZero() {
		when = time.Now().UTC()
	}
	return findingView{
		// Path last: a JSON path can itself contain a colon (a member name
		// such as "X-Trace: id"), so the rule and start must come first.
		ID:              "xir:" + detection.Rule + ":" + strconv.Itoa(detection.Start) + ":" + detection.Path,
		TraceID:         traceID,
		Category:        "secret_leak",
		Severity:        severity,
		Confidence:      detection.Confidence,
		Title:           "Sensitive data: " + detection.Rule,
		Description:     "Advisory XIR detection; the matched value is not included.",
		EvidencePath:    detection.Path,
		NodeID:          detection.Path,
		MatchHash:       matchHash,
		Detector:        "pkg/detect/secretmask",
		DetectorVersion: "xir",
		Source:          "xir",
		CreatedAt:       when,
	}
}

// findingRule strips the detector-specific title prefix so the analyzer and
// XIR planes, which name the same rule differently, share a grouping key.
func findingRule(title string) string {
	if strings.HasPrefix(title, "Personal data: ") {
		rule := strings.TrimSpace(strings.TrimPrefix(title, "Personal data: "))
		// The analyzer names the kind (`chinese_id`, `mobile`); the XIR
		// rule is the full `pii.*` name. Normalize so the two planes share
		// a key.
		if rule == "mobile" {
			return "pii.cn_mobile"
		}
		if !strings.HasPrefix(rule, "pii.") {
			return "pii." + rule
		}
		return rule
	}
	for _, prefix := range []string{"Credential: ", "Sensitive data: "} {
		if strings.HasPrefix(title, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(title, prefix))
		}
	}
	return strings.TrimSpace(title)
}

// findingGroupCategory lets an advisory XIR secret_leak share a group with the
// analyzer finding that names the same rule. The category stays a display
// detail on the representative; only the key needs to agree.
func findingGroupCategory(item findingView) string {
	if item.Category != "secret_leak" {
		return item.Category
	}
	if strings.HasPrefix(findingRule(item.Title), "pii.") {
		return "pii_leak"
	}
	return "credential_leak"
}

// findingPathPlace names the container a finding path belongs to, unifying the
// two path vocabularies: the analyzer names a Responses input item `$.input[N]`
// while the XIR audit projection names the same item `$.messages[N].parts[K]`.
// A finding on a message's content part and one on the message itself therefore
// share a place, which is what the legacy grouping key and the cross-plane
// duplicate check need.
func findingPathPlace(path string) string {
	value := strings.TrimSpace(path)
	if i := strings.Index(value, "#path#"); i >= 0 {
		value = strings.TrimSpace(value[i+len("#path#"):])
	}
	for _, prefix := range []string{"$.messages[", "$.input["} {
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		end := strings.Index(value[len(prefix):], "]")
		if end < 0 {
			continue
		}
		index, err := strconv.Atoi(value[len(prefix) : len(prefix)+end])
		if err != nil || index < 0 {
			continue
		}
		// Canonical form: `[01]` and `[1]` name the same item.
		return "$.message[" + strconv.Itoa(index) + "]"
	}
	return value
}

func findingGroupKey(item findingView) string {
	rule := findingRule(item.Title)
	if hash := strings.TrimSpace(item.MatchHash); hash != "" {
		return findingGroupCategory(item) + "\x00" + rule + "\x00" + hash
	}
	// Rows written before match_hash existed. The place, not the full path:
	// the projection copies a message's text onto the message node, so the
	// same bytes were recorded once for the message and once for its content
	// part. The redacted excerpt keeps two different values of one rule in one
	// message apart. XIR rows carry no excerpt, so for them the place alone is
	// the key.
	return findingGroupCategory(item) + "\x00" + rule + "\x00" + findingPathPlace(item.EvidencePath) + "\x00" + item.EvidenceExcerpt
}

// groupFindingViews folds one issue with N occurrences into one view. The
// representative is the analyzer item when one exists (it carries a stable
// database id and a redacted excerpt); every item keeps its own location so the
// reader can still jump to each proof.
func groupFindingViews(items []findingView) []findingView {
	order := make([]string, 0, len(items))
	groups := make(map[string]*findingView, len(items))
	locations := make(map[string][]findingLocationView, len(items))
	for _, item := range items {
		key := findingGroupKey(item)
		group, ok := groups[key]
		if !ok {
			representative := item
			representative.OccurrenceCount = 0
			representative.Locations = nil
			groups[key] = &representative
			group = &representative
			order = append(order, key)
		} else if group.Source != "analyzer" && item.Source == "analyzer" {
			representative := item
			representative.OccurrenceCount = 0
			representative.Locations = nil
			*group = representative
		}
		if group.MatchHash == "" && item.MatchHash != "" {
			group.MatchHash = item.MatchHash
		}
		locations[key] = append(locations[key], findingLocationView{
			FindingID: item.ID,
			NodeID:    item.NodeID,
			NodePath:  item.EvidencePath,
			Source:    item.Source,
		})
	}
	out := make([]findingView, 0, len(order))
	for _, key := range order {
		group := groups[key]
		group.Locations = locations[key]
		group.OccurrenceCount = len(group.Locations)
		out = append(out, *group)
	}
	return out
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

func traceListItemsFromEntries(entries []store.LogEntry) []traceListItem {
	out := make([]traceListItem, 0, len(entries))
	for _, entry := range entries {
		out = append(out, traceListItemFromEntry(entry))
	}
	return out
}

func findingViewsFromObservations(findings []observe.Finding) []findingView {
	out := make([]findingView, 0, len(findings))
	for _, finding := range findings {
		out = append(out, findingViewFromObservation(finding))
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

func tokenItemFromRecord(record auth.TokenRecord) tokenItem {
	return tokenItem{
		ID:         record.ID,
		Name:       record.Name,
		Prefix:     record.Prefix,
		Scope:      record.Scope,
		Enabled:    record.Enabled,
		Status:     tokenStatus(record),
		CreatedAt:  record.CreatedAt,
		ExpiresAt:  record.ExpiresAt,
		LastUsedAt: record.LastUsedAt,
	}
}

func tokenStatus(record auth.TokenRecord) string {
	if !record.Enabled {
		return "revoked"
	}
	if record.ExpiresAt != nil && time.Now().UTC().After(*record.ExpiresAt) {
		return "expired"
	}
	return "active"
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

func firstNonZero(values ...int) int {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}

func optionalTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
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

func parseListFilter(r *http.Request) store.ListFilter {
	if r == nil {
		return store.ListFilter{}
	}
	query := r.URL.Query()
	// The window is opt-in rather than defaulted: `GET /api/traces` without the
	// parameter means "every recorded request" and always has, and the console
	// sends the parameter explicitly. Defaulting it here would silently
	// reinterpret every existing caller's request as "today".
	var since time.Time
	if raw := strings.TrimSpace(query.Get("window")); raw != "" {
		_, since = parseAnalyticsWindow(raw)
	}
	return store.ListFilter{
		Since:             since,
		Query:             strings.TrimSpace(query.Get("q")),
		Provider:          strings.TrimSpace(query.Get("provider")),
		Model:             strings.TrimSpace(query.Get("model")),
		Endpoint:          strings.TrimSpace(query.Get("endpoint")),
		SelectedUpstream:  strings.TrimSpace(query.Get("upstream")),
		Harness:           strings.TrimSpace(query.Get("harness")),
		Status:            strings.TrimSpace(query.Get("status")),
		ObservationStatus: strings.TrimSpace(firstNonEmpty(query.Get("observation"), query.Get("observation_status"))),
		MissingUsage:      parseBool(query.Get("missing_usage")),
		MinDurationMs:     int64(parseInt(query.Get("min_duration_ms"), 0)),
		MaxDurationMs:     int64(parseInt(query.Get("max_duration_ms"), 0)),
		MinTTFTMs:         int64(parseInt(query.Get("min_ttft_ms"), 0)),
		MaxTTFTMs:         int64(parseInt(query.Get("max_ttft_ms"), 0)),
		MinTokens:         parseInt(query.Get("min_tokens"), 0),
		MaxTokens:         parseInt(query.Get("max_tokens"), 0),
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

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status >= 400 {
		payload = withErrorCode(status, payload)
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// withErrorCode adds the stable `code` field to a map-shaped error body. The
// existing `error` string stays exactly as it was (screens and external scripts
// read it); `code` is the machine-readable addition. Non-map payloads are left
// alone: a typed response is not an error envelope.
func withErrorCode(status int, payload interface{}) interface{} {
	code := errorCodeForStatus(status)
	switch typed := payload.(type) {
	case map[string]string:
		out := make(map[string]any, len(typed)+1)
		for key, value := range typed {
			out[key] = value
		}
		if _, ok := out["code"]; !ok {
			out["code"] = code
		}
		return out
	case map[string]any:
		if _, ok := typed["code"]; ok {
			return typed
		}
		out := make(map[string]any, len(typed)+1)
		for key, value := range typed {
			out[key] = value
		}
		out["code"] = code
		return out
	default:
		return payload
	}
}

// errorCodeForStatus is the status-to-code table for handlers that still write
// a plain `{"error": "..."}` body. New code uses apierr and keeps the same
// values, so a client can branch on `code` regardless of which writer answered.
func errorCodeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return string(apierr.CodeInvalidRequest)
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return string(apierr.CodeForbidden)
	case http.StatusNotFound:
		return string(apierr.CodeNotFound)
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return string(apierr.CodeConflict)
	case http.StatusRequestEntityTooLarge:
		return string(apierr.CodeRequestTooLarge)
	case http.StatusTooManyRequests:
		return string(apierr.CodeRateLimited)
	case http.StatusBadGateway:
		return "bad_gateway"
	case http.StatusServiceUnavailable:
		return string(apierr.CodeUnavailable)
	case http.StatusGatewayTimeout:
		return "gateway_timeout"
	default:
		return string(apierr.CodeInternal)
	}
}

// Page-size bounds for every list endpoint. They are exported because the MCP
// tool surface advertises the same contract over this API.
const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

// parsePageSize reads a `page_size` query parameter, clamped to
// [1, MaxPageSize].
//
// The value reaches a SQL LIMIT, so an unbounded one is a robustness problem
// rather than a formatting detail: `page_size=100000000` made the server read
// that many rows into memory, and a non-positive value relied on each store
// method happening to substitute its own default. The clamp keeps the HTTP API
// and the MCP tools on one contract.
func parsePageSize(v string) int {
	size := parseInt(v, DefaultPageSize)
	if size < 1 {
		return DefaultPageSize
	}
	if size > MaxPageSize {
		return MaxPageSize
	}
	return size
}

func parseInt(v string, fallback int) int {
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func pathClean(v string) string {
	if v == "" {
		return "/"
	}
	clean := filepath.ToSlash(filepath.Clean(v))
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	return clean
}
