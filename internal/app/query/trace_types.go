// Package query assembles the Monitor's read models. It may depend on the store,
// the cassette source and the domain packages, never on the HTTP transport or
// the monitor package: the direction is transport -> app -> domain/infra.
//
// The trace views are streamed by the transport, so their JSON tags and field
// order are part of the Monitor contract. The read model only assembles values;
// the transport decides how they reach the wire.
package query

import (
	"encoding/json"
	"time"
)

// TraceListItem is one row of the trace list and one upstream call nested in a
// trace detail. Its JSON shape is shared with the list endpoints and the detail
// view, so the fields and tags must not drift.
type TraceListItem struct {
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
	UpstreamCalls           []TraceListItem     `json:"upstream_calls,omitempty"`
	Observation             ObservationListView `json:"observation"`
	// The user's opening message, trimmed to TracePreviewRunes. It is derived
	// from the cassette by the list handlers rather than stored, so traces
	// recorded before this field existed get it too.
	RequestPreview string `json:"request_preview,omitempty"`
	// Audit counts the persisted audit events of this trace: credential-mask
	// replacements and analysis findings. It is nil when the trace has none, so
	// a row without audit events carries no tag at all.
	Audit *TraceAuditView `json:"audit,omitempty"`
	// LogPath is the cassette the row was indexed from, kept out of JSON so the
	// list enrichment helpers can read a preview without a second query.
	LogPath string `json:"-"`
}

// TraceAuditView is the per-trace audit tally the list renders as one tag.
//
// Total counts recorded audit events, not distinct values: one masking row is
// one event, and one finding row is one event. Masked and Findings say which
// table the number came from, because the two are read differently - a mask row
// proves a value was rewritten before it left the machine, while a finding is a
// detector's reading of the recorded content.
type TraceAuditView struct {
	Total      int `json:"total"`
	Sensitive  int `json:"sensitive"`
	PII        int `json:"pii"`
	Credential int `json:"credential"`
	Other      int `json:"other"`
	Masked     int `json:"masked"`
	Findings   int `json:"findings"`
}

type ObservationListView struct {
	Status        string    `json:"status"`
	Parser        string    `json:"parser,omitempty"`
	ParserVersion string    `json:"parser_version,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
}

// DetailResponse is the trace detail view. The large string fields are streamed
// by the transport; the read model carries the parsed values so the response can
// be written without assembling one giant []byte.
type DetailResponse struct {
	ID                     string                   `json:"id"`
	ResponseID             string                   `json:"response_id,omitempty"`
	RequestAuditID         string                   `json:"request_audit_id,omitempty"`
	ResponsesAudit         *TraceResponsesAuditRef  `json:"responses_audit,omitempty"`
	Session                *TraceSessionView        `json:"session,omitempty"`
	Header                 RecordHeaderView         `json:"header"`
	Events                 []RecordEventView        `json:"events"`
	Messages               []ChatMessage            `json:"messages"`
	Tools                  []RequestTool            `json:"tools"`
	AIContent              string                   `json:"ai_content"`
	AIReasoning            string                   `json:"ai_reasoning"`
	AIBlocks               []ContentBlock           `json:"ai_blocks"`
	ToolCalls              []ToolCall               `json:"tool_calls"`
	UpstreamCalls          []TraceListItem          `json:"upstream_calls,omitempty"`
	SelectedUpstreamHealth *TraceUpstreamHealthView `json:"selected_upstream_health,omitempty"`
	Performance            PerformanceView          `json:"performance"`
	// Audit is the same tally the list tag shows. The audit tab contains both
	// the credential-mask replacements and the findings, so its count must not
	// be the findings count alone: a trace with a rewritten key and no finding
	// would otherwise lose the number between the list and the detail page.
	Audit *TraceAuditView `json:"audit,omitempty"`
	// Resources is the number of distinct paths and URLs indexed for this trace.
	Resources int `json:"resources"`
	// Project is the project directory this request declared, which is the
	// trace-level fact behind the session attribution.
	Project *ProjectView `json:"project,omitempty"`
}

type TraceResponsesAuditRef struct {
	ResponseID     string `json:"response_id,omitempty"`
	RequestAuditID string `json:"request_audit_id,omitempty"`
}

type PerformanceResponse struct {
	ID          string          `json:"id"`
	Scope       string          `json:"scope"`
	Performance PerformanceView `json:"performance"`
}

type PerformanceView struct {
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
	Upstreams          []UpstreamPerf  `json:"upstreams,omitempty"`
	ByModel            []PerfCountItem `json:"by_model,omitempty"`
	ByEndpoint         []PerfCountItem `json:"by_endpoint,omitempty"`
}

type PerfCountItem struct {
	Label        string  `json:"label"`
	Count        int     `json:"count"`
	TotalTokens  int     `json:"total_tokens"`
	AvgDuration  int64   `json:"avg_duration_ms"`
	AvgTTFT      int64   `json:"avg_ttft_ms"`
	SuccessRate  float64 `json:"success_rate"`
	TokensPerSec float64 `json:"tokens_per_sec"`
}

// UpstreamPerf is one upstream row of the configuration performance view.
type UpstreamPerf struct {
	ID             string  `json:"id"`
	BaseURL        string  `json:"base_url,omitempty"`
	ProviderPreset string  `json:"provider_preset,omitempty"`
	RequestCount   int     `json:"request_count"`
	SuccessRequest int     `json:"success_request"`
	FailedRequest  int     `json:"failed_request"`
	SuccessRate    float64 `json:"success_rate"`
	TotalTokens    int     `json:"total_tokens"`
	AvgTTFT        int     `json:"avg_ttft"`
	HealthState    string  `json:"health_state,omitempty"`
	ErrorRate      float64 `json:"error_rate,omitempty"`
	TimeoutRate    float64 `json:"timeout_rate,omitempty"`
}

// ProjectView is the project attached to one session or one trace.
type ProjectView struct {
	Root    string `json:"root"`
	RootKey string `json:"root_key"`
	Source  string `json:"source,omitempty"`
	// LatestRoot is set when the session changed directory after it started;
	// Root stays the project the session belongs to.
	LatestRoot  string `json:"latest_root,omitempty"`
	SwitchCount int    `json:"switch_count,omitempty"`
	// MultipleRoots is trace-scoped: the request declared more than one root
	// and the last one was used.
	MultipleRoots bool `json:"multiple_roots,omitempty"`
	// Status is "rejected" when a declaration block carried no usable root;
	// Reason and Evidence then say why. A declared project leaves them empty.
	Status   string `json:"status,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// TraceUpstreamHealthView is the selected upstream's live health snapshot at
// detail-render time.
type TraceUpstreamHealthView struct {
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
	HealthThresholds  HealthThresholdView `json:"health_thresholds"`
}

// HealthThresholdView is the router's health thresholds as the Monitor prints
// them. The configuration API and the trace health badge share it.
type HealthThresholdView struct {
	TTFTDegradedRatio   float64 `json:"ttft_degraded_ratio"`
	ErrorRateDegraded   float64 `json:"error_rate_degraded"`
	TimeoutRateDegraded float64 `json:"timeout_rate_degraded"`
	ErrorRateOpen       float64 `json:"error_rate_open"`
	TimeoutRateOpen     float64 `json:"timeout_rate_open"`
	FailureThreshold    int64   `json:"failure_threshold"`
	OpenWindow          string  `json:"open_window"`
}

type RawDetailResponse struct {
	ID               string            `json:"id"`
	RequestProtocol  string            `json:"request_protocol"`
	ResponseProtocol string            `json:"response_protocol"`
	Header           RecordHeaderView  `json:"header"`
	Events           []RecordEventView `json:"events"`
}

type ObservationDetailResponse struct {
	ID      string                 `json:"id"`
	Summary ObservationSummaryView `json:"summary"`
	Nodes   []ObservationNodeView  `json:"nodes"`
	// The protocol tab reads the parsed exchange the way the parser shaped it:
	// the request nodes (every message of the conversation plus the declared
	// tools) and the response nodes as two trees. It used to carry only the
	// response tree under `tree`, which made a whole conversation look like it
	// had parsed nothing but the last turn.
	RequestTree  []ObservationNodeView `json:"request_tree"`
	ResponseTree []ObservationNodeView `json:"response_tree"`
	// Usage and Timings are the same facts the 统计 tab shows for one step, so
	// the protocol view can answer "what did this exchange cost" without
	// switching tabs. They come from the parsed body, with the indexed row
	// filling in what a minimal cassette does not carry.
	Usage   *ObservationUsageView   `json:"usage,omitempty"`
	Timings *ObservationTimingsView `json:"timings,omitempty"`
}

// ObservationUsageView keeps the provider's own counters apart: OpenAI's input
// count already includes the cache read while Anthropic's does not, and only
// the client can label them correctly once it knows the protocol.
type ObservationUsageView struct {
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	TotalTokens         int `json:"total_tokens,omitempty"`
	ReasoningTokens     int `json:"reasoning_tokens,omitempty"`
	CacheReadTokens     int `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
}

type ObservationTimingsView struct {
	StartedAt  time.Time `json:"started_at,omitempty"`
	DurationMs int64     `json:"duration_ms"`
	TTFTMs     int64     `json:"ttft_ms,omitempty"`
}

type ObservationSummaryView struct {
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

type ObservationNodeView struct {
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
	Children       []ObservationNodeView `json:"children,omitempty"`
}

type TraceSessionView struct {
	SessionID     string `json:"session_id"`
	SessionSource string `json:"session_source"`
}

type RecordHeaderView struct {
	Version string      `json:"version"`
	Meta    interface{} `json:"meta"`
	Layout  interface{} `json:"layout"`
	Usage   interface{} `json:"usage"`
}

type RecordEventView map[string]interface{}
