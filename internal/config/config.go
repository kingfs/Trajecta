package config

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/redaction"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server struct {
		Port string `yaml:"port"`
		// ReadTimeout bounds reading one request, including its body.
		ReadTimeout time.Duration `yaml:"read_timeout"`
		// WriteTimeout bounds writing one response. Zero means no server-side
		// write deadline; see Config.ServerWriteTimeout.
		WriteTimeout time.Duration `yaml:"write_timeout"`
		// UpstreamResponseHeaderTimeout bounds the wait for the response
		// headers of a forwarded request. Zero means no bound; see
		// Config.UpstreamResponseHeaderTimeout.
		UpstreamResponseHeaderTimeout time.Duration `yaml:"upstream_response_header_timeout"`
		// TLSCert and TLSKey make the proxy listener serve HTTPS. Both must be
		// set; leaving them empty keeps the proxy on plain HTTP. The Monitor
		// has its own pair under monitor.tls_cert/tls_key.
		TLSCert string `yaml:"tls_cert"`
		TLSKey  string `yaml:"tls_key"`
	} `yaml:"server"`

	// Analysis controls the observation-detector lane that runs beside the
	// parser.
	Analysis struct {
		// AutoScanFindings runs the enabled observation detectors on every
		// freshly parsed cassette and persists their findings, so the findings
		// pages and session analysis cover normal traffic without a manual
		// reanalysis. It defaults to true; an explicit `false` keeps the old
		// on-demand behaviour.
		AutoScanFindings bool `yaml:"auto_scan_findings"`
		// ParserEngine selects the observation parser: "xir" (default, the
		// XIR codecs projected onto the same observation IR) or "observe"
		// (the per-protocol parsers, kept as the rollback path for one release
		// cycle). The XIR engine falls back to observe for client entry
		// exchanges, which have no XIR codec.
		ParserEngine string `yaml:"parser_engine"`
	} `yaml:"analysis"`

	Monitor struct {
		Port string `yaml:"port"`
		// TLSCert and TLSKey make the Monitor listener serve HTTPS; both must
		// be set together. When both are empty the Monitor inherits the server
		// pair, so a deployment that only set server.tls_cert/tls_key keeps
		// serving both listeners over HTTPS.
		TLSCert string `yaml:"tls_cert"`
		TLSKey  string `yaml:"tls_key"`
		// Timezone names the IANA zone the Monitor's day-based windows
		// ("today") and bucket boundaries are computed in. Recorded timestamps
		// stay UTC; this only moves the window edges and the bucket edges, so a
		// "today" window matches the operator's calendar day. An empty value
		// means Asia/Shanghai (see Config.MonitorLocation), which is the
		// deployment's operating zone rather than the container's UTC.
		Timezone string `yaml:"timezone"`
	} `yaml:"monitor"`

	// UpdateCheck configures the About page's "check for a newer release"
	// button. The lookup only ever runs when an operator presses that button;
	// nothing here polls, and the process makes no outbound request on its own.
	// The repository and its release feed are project facts, not deployment
	// configuration, so there is deliberately no endpoint setting.
	UpdateCheck struct {
		// Enabled defaults to true. The zero value is false, so Load seeds it
		// before decoding; an explicit `enabled: false` still wins. The switch
		// exists for air-gapped deployments rather than for privacy, because
		// the request is user-initiated either way.
		Enabled bool `yaml:"enabled"`
	} `yaml:"update_check"`

	// Telemetry is the anonymous install ping the Monitor UI sends. It is off
	// unless it is switched on here: with no endpoint configured the browser
	// never contacts anything, which is the default a local-first proxy has to
	// keep. When it is on, the page reports the version, the commit, the
	// platform and a random install id that is generated in and never leaves
	// the browser. It never reports what was proxied, which models were used,
	// which URLs were recorded or who is signed in - see docs/MONITOR_GUIDE.md.
	Telemetry struct {
		Enabled bool `yaml:"enabled"`
		// Provider selects the request shape and defaults to "custom":
		//   custom - POST the Ping payload as JSON (navigator.sendBeacon)
		//   ga4    - POST a Google Analytics 4 Measurement Protocol body, for
		//            an endpoint that already carries measurement_id and
		//            api_secret in its query string
		//   pixel  - GET an image whose path carries the version, which is what
		//            a GoatCounter-style counter needs
		Provider string `yaml:"provider"`
		// Endpoint is where the ping is sent. Empty keeps the feature off even
		// when enabled is true, so a half-filled section cannot phone home.
		Endpoint string `yaml:"endpoint"`
		// PathPrefix is the path the pixel provider reports under. The version
		// is appended to it, so one counter reports a per-version breakdown:
		// "/trajecta/install" becomes "/trajecta/install/v3.3.1".
		PathPrefix string `yaml:"path_prefix"`
		// Interval is the shortest gap between two pings from one browser. It
		// defaults to 24h, which is what keeps a reload from being counted as
		// another installation.
		Interval time.Duration `yaml:"interval"`
	} `yaml:"telemetry"`

	MCP struct {
		Enabled bool   `yaml:"enabled"`
		Path    string `yaml:"path"`
	} `yaml:"mcp"`

	Auth struct {
		DatabasePath string        `yaml:"database_path"`
		SessionTTL   time.Duration `yaml:"session_ttl"`
		// CookieSecure defaults to true. Disable only for local development over
		// plain HTTP; a production Monitor must be served over HTTPS.
		CookieSecure *bool `yaml:"cookie_secure"`
	} `yaml:"auth"`

	Database struct {
		Driver                string `yaml:"driver"`
		DSN                   string `yaml:"dsn"`
		MaxOpenConns          int    `yaml:"max_open_conns"`
		MaxIdleConns          int    `yaml:"max_idle_conns"`
		AutoMigrate           *bool  `yaml:"auto_migrate"`
		UseSessionSummaryRead *bool  `yaml:"use_session_summary_read"`
		// ReadMaxOpenConns bounds the separate read-only pool the Monitor and
		// the MCP surface use. Recording (the proxy finaliser, the parse worker
		// and reanalysis) keeps MaxOpenConns. A dedicated read pool stops a slow
		// dashboard query from occupying the connections the write path needs;
		// zero means no separate pool, so every caller shares MaxOpenConns.
		ReadMaxOpenConns int `yaml:"read_max_open_conns"`
		// ReadMaxIdleConns sizes the idle half of that pool. Zero means "as many
		// as ReadMaxOpenConns".
		ReadMaxIdleConns int `yaml:"read_max_idle_conns"`
		// ReadStatementTimeout bounds one Monitor/MCP query. A read that exceeds
		// it is cancelled instead of holding a connection and a disk queue slot.
		// Zero disables the bound.
		ReadStatementTimeout time.Duration `yaml:"read_statement_timeout"`
	} `yaml:"database"`

	Trace struct {
		OutputDir string `yaml:"output_dir"`
		// MinimalCassette writes only the raw HTTP exchange plus the layout and
		// minimal identity/route metadata needed to parse it. Routing details,
		// harness labels, usage and timeline events stay in the application
		// database; the cassette remains the byte-level evidence.
		MinimalCassette bool `yaml:"minimal_cassette"`
		// SyncInterval is how often the trace index is reconciled against the
		// cassette tree. The startup sweep is what recovers recordings whose
		// finalisation was lost, so this only bounds how long an out-of-band
		// cassette change stays invisible. Zero means DefaultSyncInterval.
		SyncInterval time.Duration `yaml:"sync_interval"`
		// RetentionDays is the operator's retention window in days. Zero keeps
		// recordings forever (the historical behaviour). A positive value makes
		// serve run the retention sweep at startup and hourly; the manual entry
		// point is `trajecta db cleanup retention` (dry run unless --apply).
		RetentionDays int `yaml:"retention_days"`
		// ResponseBodyLimitBytes refuses to record a response body larger than
		// this. Zero records everything. An over-limit exchange is not written
		// truncated: recording stops and a system event explains why.
		ResponseBodyLimitBytes int64 `yaml:"response_body_limit_bytes"`
		// MinFreeBytes stops recording when the output filesystem has less free
		// space than this. Zero disables the check.
		MinFreeBytes int64 `yaml:"min_free_bytes"`
	} `yaml:"trace"`

	// Upstream/Upstreams are the in-memory routing projection built from the
	// application database by cmd/server. They are deliberately not YAML keys:
	// channels are configured and stored only in the application database.
	Upstream  UpstreamConfig         `yaml:"-"`
	Upstreams []UpstreamTargetConfig `yaml:"-"`

	ProviderProbe ProviderProbeConfig `yaml:"provider_probe"`

	Router RouterConfig `yaml:"router"`

	Limits LimitConfig `yaml:"limits"`

	ResponsesServer ResponsesServerConfig `yaml:"responses_server"`

	Tools ToolsConfig `yaml:"tools"`

	SecretMasking SecretMaskingConfig `yaml:"secret_masking"`

	Debug struct {
		OutputDir string `yaml:"output_dir"`
		// MaskKey replaces the credential-carrying request headers with placeholders
		// before the exchange is written to disk. It defaults to true (see Load); set
		// it to false to record the original values, which puts live credentials in
		// the cassette.
		MaskKey bool `yaml:"mask_key"`
		// PprofEnabled mounts net/http/pprof on the management mux. It is off by
		// default because a profile endpoint is an unauthenticated-cost CPU sink
		// and exposes process internals; turn it on while diagnosing.
		PprofEnabled bool `yaml:"pprof_enabled"`
		// SlowQueryThreshold records every application query slower than this
		// into a bounded in-memory ring the system page reads. Zero disables the
		// recording entirely, which is the default.
		SlowQueryThreshold time.Duration `yaml:"slow_query_threshold"`
	} `yaml:"debug"`

	// 新增 Chaos 配置
	Chaos struct {
		Enabled bool        `yaml:"enabled"`
		Rules   []ChaosRule `yaml:"rules"`
	} `yaml:"chaos"`
}

type UpstreamConfig struct {
	BaseURL        string                     `yaml:"base_url"`
	ApiKey         string                     `yaml:"api_key"`
	ProviderPreset string                     `yaml:"provider_preset"`
	APIType        string                     `yaml:"api_type"`
	Mode           string                     `yaml:"mode"`
	Capabilities   UpstreamCapabilitiesConfig `yaml:"capabilities"`
	// ModelCapabilities holds per-model capability overrides keyed by the
	// client-facing model name (or one of its aliases). A non-nil field on an
	// entry overrides the target-level api_type/capabilities for that model
	// only; models without an entry keep the target-level behaviour. This is
	// what lets one channel serve some models natively and others through a
	// different protocol surface.
	ModelCapabilities map[string]UpstreamCapabilitiesConfig `yaml:"model_capabilities"`
	ProtocolFamily    string                                `yaml:"protocol_family"`
	RoutingProfile    string                                `yaml:"routing_profile"`
	APIVersion        string                                `yaml:"api_version"`
	Deployment        string                                `yaml:"deployment"`
	Project           string                                `yaml:"project"`
	Location          string                                `yaml:"location"`
	ModelResource     string                                `yaml:"model_resource"`
	Headers           map[string]string                     `yaml:"headers"`
	// Proxy overrides the system-level outbound proxy policy for this upstream
	// only. The fields follow the same http_proxy / https_proxy / no_proxy
	// semantics as the Monitor's System page; leaving it disabled means the
	// process-wide policy applies. A channel configured from the Monitor stores
	// the same value in channel_configs.proxy_json.
	Proxy netproxy.Settings `yaml:"proxy"`
}

type UpstreamCapabilitiesConfig struct {
	Responses       *bool `yaml:"responses" json:"responses,omitempty"`
	ChatCompletions *bool `yaml:"chat_completions" json:"chat_completions,omitempty"`
	ToolCalling     *bool `yaml:"tool_calling" json:"tool_calling,omitempty"`
	Embeddings      *bool `yaml:"embeddings" json:"embeddings,omitempty"`
	Models          *bool `yaml:"models" json:"models,omitempty"`
	Tokenize        *bool `yaml:"tokenize" json:"tokenize,omitempty"`
	Messages        *bool `yaml:"messages" json:"messages,omitempty"`
	GenerateContent *bool `yaml:"gemini_generate_content" json:"gemini_generate_content,omitempty"`
	// Endpoints optionally overrides the channel base URL per wire protocol
	// (chat_completions, responses, messages, gemini). A channel that serves
	// more than one protocol at different paths/domains sets only the entries
	// it needs; every other protocol keeps BaseURL.
	Endpoints map[string]string `yaml:"endpoints,omitempty" json:"endpoints,omitempty"`
}

type UpstreamTargetConfig struct {
	ID string `yaml:"id"`
	// Name is the human display name of the channel this target was projected
	// from (empty for YAML targets). It is never read from YAML.
	Name           string            `yaml:"-"`
	Enabled        *bool             `yaml:"enabled"`
	Priority       int               `yaml:"priority"`
	Weight         float64           `yaml:"weight"`
	CapacityHint   float64           `yaml:"capacity_hint"`
	ModelDiscovery string            `yaml:"model_discovery"`
	StaticModels   []string          `yaml:"static_models"`
	ModelAliases   map[string]string `yaml:"-"`
	// ProtocolModelAliases maps a wire protocol to its client-model -> wire-model
	// aliases. It is populated from channel_models.protocols_json; ModelAliases
	// remains the protocol-agnostic fallback.
	ProtocolModelAliases map[string]map[string]string `yaml:"-"`
	// ModelWireNames maps a client-facing model to its channel_models
	// upstream_model wire name. It is the protocol-agnostic fallback used when
	// a protocol entry has no wire_model of its own.
	ModelWireNames       map[string]string `yaml:"-"`
	ConfiguredModelsOnly bool              `yaml:"-"`
	DisabledModels       []string          `yaml:"-"`
	// UpstreamModelNames are the wire names a channel model maps to
	// (`channel_models.upstream_model`). They are routable in addition to the
	// client-facing names, because the local Responses runtime rewrites the
	// request to this name before it selects a target.
	UpstreamModelNames []string           `yaml:"-"`
	Upstream           UpstreamConfig     `yaml:"upstream"`
	Credentials        []CredentialConfig `yaml:"credentials"`
}

type ProviderProbeConfig struct {
	Timeout time.Duration `yaml:"timeout"`
}

type CredentialConfig struct {
	ID               string            `yaml:"id"`
	Name             string            `yaml:"name"`
	Enabled          *bool             `yaml:"enabled"`
	ApiKey           string            `yaml:"api_key"`
	Headers          map[string]string `yaml:"headers"`
	ConcurrencyLimit int               `yaml:"concurrency_limit"`
}

type RouterConfig struct {
	ModelDiscovery struct {
		Enabled         *bool         `yaml:"enabled"`
		RefreshInterval time.Duration `yaml:"refresh_interval"`
	} `yaml:"model_discovery"`
	Selection struct {
		Policy           string        `yaml:"policy"`
		Epsilon          *float64      `yaml:"epsilon"`
		OpenWindow       time.Duration `yaml:"open_window"`
		FailureThreshold int64         `yaml:"failure_threshold"`
		// Sticky keeps one (session, model) on one route target so the upstream
		// prompt cache keeps hitting. A missing value means enabled; false turns
		// the binding off entirely, which trades cache locality for spreading a
		// concurrent burst across every target.
		Sticky *bool `yaml:"sticky"`
		// StickyTTL bounds a binding's life. Zero or a negative value keeps the
		// one-hour default; set Sticky to false to disable affinity instead.
		StickyTTL time.Duration `yaml:"sticky_ttl"`
		// StickyMaxCostRatio breaks a binding when the bound target's measured
		// latency cost (TTFT and duration EWMA, up to capacity) exceeds the
		// fastest alternative by this factor. A missing value means 2.0; zero
		// or a negative value disables the rebalancing check.
		StickyMaxCostRatio *float64 `yaml:"sticky_max_cost_ratio"`
		// ProtocolConversion allows the router to select an upstream that
		// cannot serve the client's protocol natively, in which case the
		// proxy converts the request/response between protocols
		// (pkg/xir/convert by default). Enabled by default; native candidates
		// always take precedence. Streaming requests
		// never convert; they require a native passthrough upstream.
		ProtocolConversion bool `yaml:"protocol_conversion"`
		// ProtocolConversionEngine selects the conversion implementation.
		// "xir" (default) uses the Exchange IR hub (pkg/xir/convert);
		// "legacy" keeps pkg/protocolconvert's pkg/llm adapters as the
		// rollback path for one release cycle. An omitted key means "xir".
		// Streaming conversion remains unsupported by both.
		ProtocolConversionEngine string `yaml:"protocol_conversion_engine"`
		// PriorityMode controls how Target.Priority is interpreted.
		//
		// "compat" (the default, and the only behaviour existing installations
		// have ever had) compares every candidate by measured cost/health and
		// uses Priority only as a tie-breaker. "strict" treats Priority as a
		// tier: the highest tier with a selectable candidate wins and lower
		// tiers are reached only through failover. Strict is a deliberate
		// behaviour change; keep compat unless the operator asks for it.
		PriorityMode string `yaml:"priority_mode"`
		// PlanEngine selects the candidate ranking implementation.
		//
		// "legacy" (default) uses the router's cost/xor of health and priority.
		// "route" ranks the already-filtered candidates with pkg/route.Plan;
		// it is opt-in while the pure planner is compared with the live path.
		PlanEngine string `yaml:"plan_engine"`
	} `yaml:"selection"`
}

type LimitConfig struct {
	Enabled          bool   `yaml:"enabled"`
	Scope            string `yaml:"scope"`
	MaxConcurrent    int    `yaml:"max_concurrent"`
	MaxQueued        int    `yaml:"max_queued"`
	ChannelKeyHeader string `yaml:"channel_key_header"`
}

// SecretMaskingConfig controls replacing credentials and personal data found in
// a request body with format-preserving stand-ins before the request leaves the
// machine. The personal-data rules are currently the Chinese resident identity
// number and the mainland mobile number; they share the same switch because
// there is no useful policy in masking an API key but forwarding the identity
// number beside it.
//
// The stand-ins keep the real value's length and, where the shape allows, its
// prefix and punctuation, so a Content-Length stays valid and a tool that
// validates on shape still accepts the value. An identity number and a mobile
// number are re-rendered instead of byte-substituted, and they are reversible
// only through the mapping held in this process's memory. The cassette still records the original bytes, so replay
// and a human reading a trace see the real values.
//
// It is on by default, and Load seeds the field before decoding the YAML so an
// omitted key means the documented default while an explicit `enabled: false`
// remains authoritative. Turning it off is a one-line change for an operator who
// would rather see the real values reach the provider, or who is validating the
// stand-ins over a longer period before trusting them.
// The stand-in is persisted as a real-to-fake pair when mapping_store is on, so
// a fake that the model still holds after a restart stays the same fake and a
// value the model echoes back is not masked a second time.
type SecretMaskingConfig struct {
	Enabled      bool                         `yaml:"enabled"`
	MappingStore SecretMaskMappingStoreConfig `yaml:"mapping_store"`
	// IRMaxBodyBytes bounds the request body the hot path may project through
	// an XIR codec when secret_masking.hot_path_scope is ir. Zero keeps the
	// 256 KiB built-in bound; a negative value disables the bound. Bodies over
	// the bound keep the byte fast path, which is still fully covered.
	IRMaxBodyBytes int `yaml:"ir_max_body_bytes"`
	// HotPathScope selects how the forwarding hot path scopes detection. "byte"
	// (the default, also empty) scans the whole body with the compiled DFA and
	// the opaque.go guard - the zero-parse fast path. "ir" projects the request
	// to the XIR once and uses the result two ways: sealed (must-round-trip)
	// content is excluded from replacement, and a plugin that declares hook
	// Points scans only those fields. The builtin scanner keeps whole-body
	// coverage; protocols whose codec cannot produce a sealed part (chat
	// completions) stay on the byte path.
	HotPathScope string `yaml:"hot_path_scope"`
}

// SecretMaskMappingStoreConfig controls the durable mapping beside the vault.
//
// The mapping is a local bbolt file, not an application-database table: it pairs
// a real value with a fake that only the proxy process can render, so it belongs
// beside the cassettes in the output directory, and it must be writable even
// when the application database is a remote Postgres. Disable it to keep every
// fake process-local, which is the pre-persistence behaviour: a restart renders
// new fakes and a fake from an earlier session is masked again.
type SecretMaskMappingStoreConfig struct {
	Enabled bool `yaml:"enabled"`
	// Path is the bbolt file. Empty means
	// {{output_dir}}/secret_mask_mappings.db.
	Path string `yaml:"path"`
	// LoadLimit bounds the pairs loaded into memory at startup; a positive value
	// keeps the newest ones (with DefaultVaultCapacity of headroom) and zero
	// (the default) loads and keeps every pair. A value whose pair is older than
	// a positive window is looked up in the file before it is rendered, so it
	// still keeps its recorded fake.
	LoadLimit int `yaml:"load_limit"`
}

// DefaultSecretMappingLoadLimit mirrors secretmask.DefaultMappingLoadLimit. The
// configuration package does not import the rule engine, so the number is
// repeated here; TestSecretMaskingMappingDefaults pins the two together. Zero
// means load every recorded pair.
const DefaultSecretMappingLoadLimit = 0

type ResponsesServerConfig struct {
	DefaultModel                string                          `yaml:"default_model"`
	ForceStore                  bool                            `yaml:"force_store"`
	MaxRequestBodyBytes         int64                           `yaml:"max_request_body_bytes"`
	Path                        string                          `yaml:"path"`
	AutoCompact                 bool                            `yaml:"auto_compact"`
	CompactHistoryItemThreshold int                             `yaml:"compact_history_item_threshold"`
	ModelProfiles               []ResponsesModelProfileConfig   `yaml:"model_profiles"`
	AdoptChannelModelProfiles   bool                            `yaml:"adopt_channel_model_profiles"`
	FunctionExecutors           ResponsesFunctionExecutorConfig `yaml:"function_executors"`
	CodexCompat                 ResponsesCodexCompatConfig      `yaml:"codex_compat"`
}

type ResponsesCodexCompatConfig struct {
	Enabled               bool     `yaml:"enabled"`
	AutoInjectHostedTools []string `yaml:"auto_inject_hosted_tools"`
	InjectWhenToolsAbsent *bool    `yaml:"inject_when_tools_absent"`
	PreserveClientTools   *bool    `yaml:"preserve_client_tools"`
	DefaultToolChoice     any      `yaml:"default_tool_choice"`
}

type ResponsesModelProfileConfig struct {
	Name                        string                         `yaml:"name"`
	Pattern                     string                         `yaml:"pattern"`
	ContextWindowTokens         int                            `yaml:"context_window_tokens"`
	MaxOutputTokens             int                            `yaml:"max_output_tokens"`
	ToolOutputTokenLimit        int                            `yaml:"tool_output_token_limit"`
	ModelReasoningEffort        string                         `yaml:"model_reasoning_effort"`
	CompactHistoryItemThreshold int                            `yaml:"compact_history_item_threshold"`
	UpstreamModel               string                         `yaml:"upstream_model"`
	TokenizeCounter             ResponsesTokenizeCounterConfig `yaml:"tokenize_counter"`
}

type ResponsesModelProfileMatch struct {
	Matched bool
	Index   int
	Kind    string
	Source  string
	Profile ResponsesModelProfileConfig
}

type ResponsesTokenizeCounterConfig struct {
	Enabled    *bool         `yaml:"enabled"`
	UpstreamID string        `yaml:"upstream_id"`
	Timeout    time.Duration `yaml:"timeout"`
}

type ResponsesFunctionExecutorConfig struct {
	Enabled        bool                               `yaml:"enabled"`
	Timeout        time.Duration                      `yaml:"timeout"`
	MaxResultBytes int                                `yaml:"max_result_bytes"`
	Redaction      ResponsesFunctionRedactionConfig   `yaml:"redaction"`
	Executors      []ResponsesFunctionExecutorBinding `yaml:"executors"`
	Warnings       []string                           `yaml:"-" json:"-"`
}

type ResponsesFunctionRedactionConfig struct {
	Arguments bool `yaml:"arguments"`
	Output    bool `yaml:"output"`
}

type ResponsesFunctionExecutorBinding struct {
	Name         string                                 `yaml:"name"`
	Type         string                                 `yaml:"type"`
	Enabled      *bool                                  `yaml:"enabled"`
	Output       any                                    `yaml:"output"`
	Command      string                                 `yaml:"command"`
	Args         []string                               `yaml:"args"`
	Timeout      time.Duration                          `yaml:"timeout"`
	Env          map[string]string                      `yaml:"env"`
	EnvAllowlist []string                               `yaml:"env_allowlist"`
	Process      ResponsesFunctionExecutorProcessConfig `yaml:"process"`
	Available    bool                                   `yaml:"-" json:"-"`
	Warnings     []string                               `yaml:"-" json:"-"`
}

type ResponsesFunctionExecutorProcessConfig struct {
	WorkingDir             string   `yaml:"working_dir"`
	RequireAbsoluteCommand bool     `yaml:"require_absolute_command"`
	AllowedCommandDirs     []string `yaml:"allowed_command_dirs"`
	RejectRoot             bool     `yaml:"reject_root"`
}

const (
	ResponsesFunctionExecutorTypeStaticResponse  = "static_response"
	ResponsesFunctionExecutorTypeExternalCommand = "external_command"
)

func SupportedResponsesFunctionExecutorTypes() []string {
	return []string{
		ResponsesFunctionExecutorTypeStaticResponse,
		ResponsesFunctionExecutorTypeExternalCommand,
	}
}

type ToolsConfig struct {
	WebSearch WebSearchToolConfig `yaml:"web_search"`
	MCP       MCPToolConfig       `yaml:"mcp"`
}

type WebSearchToolConfig struct {
	Enabled    bool   `yaml:"enabled"`
	Provider   string `yaml:"provider"`
	MaxResults int    `yaml:"max_results"`
	BaseURL    string `yaml:"base_url"`
	TimeoutMS  int    `yaml:"timeout_ms"`
	UserAgent  string `yaml:"user_agent"`
}

type MCPToolConfig struct {
	Enabled          bool                  `yaml:"enabled"`
	DefaultTimeoutMS int                   `yaml:"default_timeout_ms"`
	MaxResultBytes   int                   `yaml:"max_result_bytes"`
	Servers          []MCPToolServerConfig `yaml:"servers"`
}

type MCPToolServerConfig struct {
	ID             string   `yaml:"id"`
	Label          string   `yaml:"label"`
	URL            string   `yaml:"url"`
	BearerTokenEnv string   `yaml:"bearer_token_env"`
	EnabledTools   []string `yaml:"enabled_tools"`
	DisabledTools  []string `yaml:"disabled_tools"`
	Enabled        *bool    `yaml:"enabled"`
}

func (s MCPToolServerConfig) EnabledOrDefault() bool {
	return s.Enabled == nil || *s.Enabled
}

func (c LimitConfig) LocalConcurrencyEnabled() bool {
	return c.Enabled && c.MaxConcurrent > 0
}

func (c LimitConfig) ScopeOrDefault() string {
	scope := strings.ToLower(strings.TrimSpace(c.Scope))
	if scope != "" {
		return scope
	}
	if strings.TrimSpace(c.ChannelKeyHeader) != "" {
		return "header"
	}
	return "global"
}

type ChaosRule struct {
	Model      string        `yaml:"model"`       // 针对的模型，"*" 代表所有
	Rate       float64       `yaml:"rate"`        // 概率 0.0 ~ 1.0
	Action     string        `yaml:"action"`      // "delay" 或 "error"
	Delay      time.Duration `yaml:"delay"`       // 延迟时间
	StatusCode int           `yaml:"status_code"` // 错误码
	Message    string        `yaml:"message"`     // 错误内容
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Masking is on unless the configuration says otherwise. SECURITY.md, README.md and
	// README_EN.md all document `debug.mask_key` as defaulting to true, but the zero value of
	// the field is false, so a configuration that simply omitted the key recorded the
	// client's Authorization, api-key, x-api-key and x-goog-api-key headers verbatim - in a
	// file that is written to disk, kept next to the database and routinely committed as test
	// data. Seeding the field before the YAML is decoded keeps an explicit
	// `mask_key: false` (or TRAJECTA_MASK_KEY=false) authoritative while an omitted key now
	// means the documented default.
	cfg := Config{}
	cfg.Debug.MaskKey = true
	// The release check is on by default for the same reason: the zero value is
	// false, so a configuration that omitted the key would take the button away
	// while the About page still drew it. Seeding before the decode keeps an
	// explicit `update_check.enabled: false` authoritative.
	cfg.UpdateCheck.Enabled = true
	// Credential masking is on by default for the same reason: the zero value of the field is
	// false, so a configuration that simply omitted the key would run with the protection off
	// while the documents said it was on. An explicit `enabled: false` (or
	// TRAJECTA_SECRET_MASKING_ENABLED=false) still wins, because the seed happens before the
	// YAML is decoded and the environment override happens after.
	cfg.SecretMasking.Enabled = true
	// The durable mapping is part of the default protection: it is what keeps a
	// fake stable across a restart, so leaving it off by default would put the
	// protection back in the state where the model's context and a fresh process
	// disagree about the stand-in for the same value.
	cfg.SecretMasking.MappingStore.Enabled = true
	cfg.SecretMasking.MappingStore.LoadLimit = DefaultSecretMappingLoadLimit
	// Observation detectors are on by default, and they only do something if
	// the parser runs them; seed the auto-scan so an omitted key keeps the
	// "default on" promise instead of silently idling five plugins.
	cfg.Analysis.AutoScanFindings = true
	// The XIR observation engine is the default. The per-protocol observe
	// parsers stay selectable as the rollback path for one release cycle, and
	// the XIR engine still falls back to them for client entry exchanges (no
	// XIR codec). normalizeAnalysisEngine validates the value after the YAML
	// and environment overrides.
	cfg.Analysis.ParserEngine = "xir"
	// Protocol conversion is on by default: the router prefers a native
	// candidate whenever one is selectable, so this only changes the fallback
	// for a model that no native target serves (previously a 502/404). Seed the
	// field before the decode so an explicit `protocol_conversion: false` keeps
	// its historical passthrough-only behaviour. The engine defaults to xir
	// (see the normalization after validation).
	cfg.Router.Selection.ProtocolConversion = true
	if err := rejectLegacyChannelConfig(data); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	warnUnknownConfigKeys(data)
	applyEnvOverrides(&cfg)
	if err := normalizeAnalysisEngine(&cfg); err != nil {
		return nil, err
	}
	warnLegacyChannelEnv()
	if err := expandEnvRefs(&cfg); err != nil {
		return nil, err
	}
	if err := validateLimits(&cfg); err != nil {
		return nil, err
	}
	// The XIR engine is the default. An omitted key (or an empty value) used to
	// mean "legacy"; the legacy engine stays selectable as the rollback path
	// for one release cycle. Defaulting here rather than in the proxy keeps the
	// effective setting visible in the loaded configuration and in the Monitor.
	if strings.TrimSpace(cfg.Router.Selection.ProtocolConversionEngine) == "" {
		cfg.Router.Selection.ProtocolConversionEngine = "xir"
	}
	if err := validateRouterEnums(&cfg); err != nil {
		return nil, err
	}
	if err := validateRouterSelection(&cfg); err != nil {
		return nil, err
	}
	if err := validateTelemetry(&cfg); err != nil {
		return nil, err
	}
	if err := validateTraceRetention(&cfg); err != nil {
		return nil, err
	}
	if err := validateChaosRules(&cfg); err != nil {
		return nil, err
	}
	if err := validateFiniteNumbers(&cfg); err != nil {
		return nil, err
	}
	// Neither trace.output_dir nor debug.output_dir names a directory. That is allowed (the
	// SQLite default path is built from it, so an empty value means "next to the process"), but
	// it decides where every cassette is written, and the only trace of it used to be the
	// startup log line. Say it at load time instead.
	if strings.TrimSpace(cfg.TraceOutputDir()) == "" {
		slog.Warn("neither trace.output_dir nor debug.output_dir is set; recordings and the default SQLite database are written relative to the process working directory")
	}
	return &cfg, nil
}

// legacyChannelEnv lists the environment variables that used to configure YAML
// channels. They are no longer read; naming them at startup is better than
// silently starting with no routes because an old deployment still exports one.
var legacyChannelEnv = []string{
	"TRAJECTA_UPSTREAM_BASE_URL",
	"TRAJECTA_UPSTREAM_API_KEY",
	"TRAJECTA_UPSTREAM_PROVIDER_PRESET",
	"TRAJECTA_UPSTREAM_API_TYPE",
	"TRAJECTA_UPSTREAM_MODE",
	"TRAJECTA_UPSTREAM_PROTOCOL_FAMILY",
	"TRAJECTA_UPSTREAM_ROUTING_PROFILE",
	"TRAJECTA_UPSTREAM_API_VERSION",
	"TRAJECTA_UPSTREAM_DEPLOYMENT",
	"TRAJECTA_UPSTREAM_PROJECT",
	"TRAJECTA_UPSTREAM_LOCATION",
	"TRAJECTA_UPSTREAM_MODEL_RESOURCE",
	"TRAJECTA_BOOTSTRAP_UPSTREAM_BASE_URL",
	"TRAJECTA_BOOTSTRAP_UPSTREAM_API_KEY",
	"TRAJECTA_PROVIDER_PROBE_STARTUP_FILL",
}

func warnLegacyChannelEnv() {
	for _, name := range legacyChannelEnv {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			slog.Warn("legacy channel environment variable is ignored; configure channels in the Monitor (application database)", "name", name)
		}
	}
}

// validChaosActions lists the actions internal/proxy implements. The proxy matches the action
// after internal/chaos normalizes it, and an action outside this set marks the rule as hit and
// then falls through both branches: the request is forwarded to the upstream as if chaos were
// disabled, which is the opposite of what the operator configured.
var validChaosActions = map[string]struct{}{
	"delay": {},
	"error": {},
}

// validateTraceRetention rejects a negative capacity/retention setting. Zero is
// meaningful (unbounded), so only negatives are invalid.
func validateTraceRetention(cfg *Config) error {
	if cfg.Trace.RetentionDays < 0 {
		return fmt.Errorf("trace.retention_days must be >= 0, got %d", cfg.Trace.RetentionDays)
	}
	if cfg.Trace.ResponseBodyLimitBytes < 0 {
		return fmt.Errorf("trace.response_body_limit_bytes must be >= 0, got %d", cfg.Trace.ResponseBodyLimitBytes)
	}
	if cfg.Trace.MinFreeBytes < 0 {
		return fmt.Errorf("trace.min_free_bytes must be >= 0, got %d", cfg.Trace.MinFreeBytes)
	}
	return nil
}

// validateChaosRules rejects fault-injection rules that cannot do what they say, the same way
// Load rejects an unknown limit scope.
//
// `status_code` is checked against the range net/http accepts because the injected response is
// written through the normal upstream path: `WriteHeader` panics outside 100..999, so the rule
// that was meant to simulate a failing provider took the handler down and handed the client a
// torn connection instead of an error. `rate` is documented as 0.0 to 1.0, and a value above 1
// silently turned "inject on 2% of requests" into "inject on all of them".
func validateChaosRules(cfg *Config) error {
	for i, rule := range cfg.Chaos.Rules {
		where := fmt.Sprintf("chaos.rules[%d]", i)
		if model := strings.TrimSpace(rule.Model); model != "" && model != "*" {
			where = fmt.Sprintf("chaos.rules[%d] (%s)", i, model)
		}
		action := strings.TrimSpace(rule.Action)
		if action == "" {
			return fmt.Errorf("%s has no action; use one of delay, error", where)
		}
		if _, ok := validChaosActions[strings.ToLower(action)]; !ok {
			return fmt.Errorf("%s action %q is not supported; use one of delay, error", where, action)
		}
		if rule.Rate < 0 || rule.Rate > 1 {
			return fmt.Errorf("%s rate %v is outside the documented range 0.0 to 1.0", where, rule.Rate)
		}
		if status := rule.StatusCode; status != 0 && (status < 100 || status > 999) {
			return fmt.Errorf("%s status_code %d cannot be written by net/http; use 0 for the default (500) or a value between 100 and 999", where, status)
		}
	}
	return nil
}

// validateFiniteNumbers rejects non-finite numbers for every float knob in the configuration.
//
// YAML spells them as `.nan`, `.inf` and `-.inf`, and a non-finite value slips through every rule
// that is written as a comparison: `rate < 0 || rate > 1` is false for NaN, and the router's
// non-positive-means-default rule (`v <= 0`) is false for NaN too. The value then reaches the hot
// path, where it does not fail loudly but changes routing silently: weight and capacity_hint
// divide a target's expected cost, so a NaN cost makes the cost comparison a non-total order and
// the affected target wins against every other candidate, and the router snapshot can no longer
// be marshalled for the Monitor (`json: unsupported value: NaN`). Load refuses the value instead.
//
// The walk is reflective so a new float field cannot be added without being covered; the reported
// path uses the same yaml names the operator writes.
func validateFiniteNumbers(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	return validateFiniteValue(reflect.ValueOf(cfg), "")
}

func validateFiniteValue(value reflect.Value, path string) error {
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if value.IsNil() {
			return nil
		}
		return validateFiniteValue(value.Elem(), path)
	case reflect.Struct:
		typ := value.Type()
		for i := 0; i < value.NumField(); i++ {
			field := typ.Field(i)
			if field.PkgPath != "" { // unexported
				continue
			}
			name := field.Name
			if tag := strings.Split(field.Tag.Get("yaml"), ",")[0]; tag != "" && tag != "-" {
				name = tag
			}
			child := path
			if child == "" {
				child = name
			} else {
				child = child + "." + name
			}
			if err := validateFiniteValue(value.Field(i), child); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < value.Len(); i++ {
			if err := validateFiniteValue(value.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		iter := value.MapRange()
		for iter.Next() {
			if err := validateFiniteValue(iter.Value(), fmt.Sprintf("%s[%v]", path, iter.Key().Interface())); err != nil {
				return err
			}
		}
	case reflect.Float32, reflect.Float64:
		number := value.Float()
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return fmt.Errorf("%s must be a finite number, got %v; YAML spells non-finite values as .nan, .inf or -.inf", path, number)
		}
	}
	return nil
}

// validLimitScopes lists the scopes internal/proxy actually honours. An unknown
// scope would silently disable limiting, so Load rejects it instead of ignoring it.
var validLimitScopes = map[string]struct{}{
	"global":       {},
	"header":       {},
	"channel":      {},
	"route_target": {},
	"credential":   {},
}

// warnUnknownConfigKeys reports YAML keys that no Config field reads.
//
// Loading deliberately stays non-strict so an existing deployment is not broken
// by an extra key, but silently ignoring unknown keys is what let removed
// options (for example responses_server.enabled or
// router.model_discovery.startup_policy) survive in config files and docs
// without any effect. Re-decoding with KnownFields(true) turns that drift into a
// visible startup warning instead of silence.
// rejectLegacyChannelConfig turns a stale YAML channel block into an actionable
// startup error. Channels are read from the application database now; silently
// ignoring the block would start a server with no routes and make the operator
// hunt for the reason in logs.
func rejectLegacyChannelConfig(data []byte) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	doc := root.Content[0]
	for i := 0; i+1 < len(doc.Content); i += 2 {
		key := strings.TrimSpace(doc.Content[i].Value)
		if key == "upstream" || key == "upstreams" {
			return fmt.Errorf("YAML channel configuration is no longer supported: remove %q and configure channels in the Monitor; channels are read from the application database", key)
		}
	}
	return nil
}

func warnUnknownConfigKeys(data []byte) {
	for _, detail := range unknownConfigKeys(data) {
		slog.Warn("configuration key is not read by this build and was ignored", "detail", detail)
	}
}

// unknownConfigKeys returns one message per YAML key that no Config field reads.
func unknownConfigKeys(data []byte) []string {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var probe Config
	err := decoder.Decode(&probe)
	if err == nil {
		return nil
	}
	var typeErr *yaml.TypeError
	if !errors.As(err, &typeErr) {
		return nil
	}
	return typeErr.Errors
}

func validateLimits(cfg *Config) error {
	if !cfg.Limits.Enabled {
		return nil
	}
	scope := cfg.Limits.ScopeOrDefault()
	if _, ok := validLimitScopes[scope]; !ok {
		return fmt.Errorf("limits.scope %q is not supported; use one of global, header, channel, route_target, credential", scope)
	}
	if scope == "header" && strings.TrimSpace(cfg.Limits.ChannelKeyHeader) == "" {
		return fmt.Errorf("limits.scope %q requires limits.channel_key_header", scope)
	}
	return nil
}

// validSelectionPolicies lists the values internal/router honours for
// router.selection.policy. The router normalizes an unknown value to p2c instead of
// failing, so a misspelling silently picks a different selection algorithm; Load rejects it
// the way it rejects an unknown limits.scope.
var validSelectionPolicies = map[string]struct{}{
	"p2c":             {},
	"first_available": {},
}

// validateRouterSelection rejects sticky settings the router cannot honour in the way the
// operator wrote them. A negative TTL or ratio would otherwise be silently read as "use the
// default", and an operator who typed a negative number meant to change something.
func validateRouterSelection(cfg *Config) error {
	if cfg.Router.Selection.StickyTTL < 0 {
		return fmt.Errorf("router.selection.sticky_ttl must not be negative; set router.selection.sticky: false to disable affinity")
	}
	if ratio := cfg.Router.Selection.StickyMaxCostRatio; ratio != nil && *ratio < 0 {
		return fmt.Errorf("router.selection.sticky_max_cost_ratio must not be negative; use 0 to disable cost-aware rebalancing")
	}
	return nil
}

// normalizeAnalysisEngine lowercases and validates analysis.parser_engine.
// An empty value after the environment overrides still means the observe
// default.
func normalizeAnalysisEngine(cfg *Config) error {
	value := strings.ToLower(strings.TrimSpace(cfg.Analysis.ParserEngine))
	if value == "" {
		value = "xir"
	}
	if value != "observe" && value != "xir" {
		return fmt.Errorf("analysis.parser_engine %q is not supported; use observe or xir", cfg.Analysis.ParserEngine)
	}
	cfg.Analysis.ParserEngine = value
	return nil
}

// validateRouterEnums rejects routing values that no consumer recognises.
//
// The router reads these through normalizing helpers (normalizePolicy,
// normalizeDiscoveryMode) that answer an unrecognised value with a default rather than an
// error, because a request-time normalization has no way to report a configuration mistake.
// At load time the mistake is still visible, and all three defaults differ from what the
// operator wrote, so ignoring it would change behaviour without a word. An empty value stays
// valid: it means "use the default".
func validateRouterEnums(cfg *Config) error {
	if value := strings.TrimSpace(cfg.Router.Selection.Policy); value != "" {
		if _, ok := validSelectionPolicies[strings.ToLower(value)]; !ok {
			return fmt.Errorf("router.selection.policy %q is not supported; use one of p2c, first_available", value)
		}
	}
	if value := strings.TrimSpace(cfg.Router.Selection.PriorityMode); value != "" {
		switch strings.ToLower(value) {
		case "compat", "strict":
		default:
			return fmt.Errorf("router.selection.priority_mode %q is not supported; use compat or strict", value)
		}
	}
	if epsilon := cfg.Router.Selection.Epsilon; epsilon != nil && (*epsilon < 0 || *epsilon > 1) {
		return fmt.Errorf("router.selection.epsilon %v must be between 0 and 1", *epsilon)
	}
	if value := strings.TrimSpace(cfg.Router.Selection.PlanEngine); value != "" {
		switch strings.ToLower(value) {
		case "legacy", "route":
		default:
			return fmt.Errorf("router.selection.plan_engine %q is not supported; use legacy or route", value)
		}
	}
	if value := strings.TrimSpace(cfg.Router.Selection.ProtocolConversionEngine); value != "" {
		switch strings.ToLower(value) {
		case "legacy", "xir":
		default:
			return fmt.Errorf("router.selection.protocol_conversion_engine %q is not supported; use legacy or xir", value)
		}
	}
	return nil
}

// applyEnvOverrides applies the TRAJECTA_* environment overrides on top of the
// loaded configuration.
//
// Every variable is applied only when it is set and its value parses, so a
// malformed value leaves the loaded or default value in place instead of failing
// startup. Order is load-bearing where two variables write the same field, so the
// calls are in the order the blocks were written: TRAJECTA_OUTPUT_DIR seeds both
// output directories and TRAJECTA_TRACE_OUTPUT_DIR then overrides the trace one,
// and the bootstrap-upstream variables extend one entry in turn. The surface is 60
// variables, so each is one call rather than a near-identical block; the typed
// helpers that follow hold the parsing rules.
func applyEnvOverrides(cfg *Config) {
	envString(&cfg.Server.Port, "TRAJECTA_SERVER_PORT")
	envString(&cfg.Server.TLSCert, "TRAJECTA_SERVER_TLS_CERT")
	envString(&cfg.Server.TLSKey, "TRAJECTA_SERVER_TLS_KEY")
	envDuration(&cfg.Server.ReadTimeout, "TRAJECTA_SERVER_READ_TIMEOUT")
	envDuration(&cfg.Server.WriteTimeout, "TRAJECTA_SERVER_WRITE_TIMEOUT")
	envDuration(&cfg.Server.UpstreamResponseHeaderTimeout, "TRAJECTA_SERVER_UPSTREAM_RESPONSE_HEADER_TIMEOUT")
	envString(&cfg.Monitor.Port, "TRAJECTA_MONITOR_PORT")
	envString(&cfg.Monitor.TLSCert, "TRAJECTA_MONITOR_TLS_CERT")
	envString(&cfg.Monitor.TLSKey, "TRAJECTA_MONITOR_TLS_KEY")
	envBool(&cfg.MCP.Enabled, "TRAJECTA_MCP_ENABLED")
	envString(&cfg.MCP.Path, "TRAJECTA_MCP_PATH")
	envString(&cfg.Auth.DatabasePath, "TRAJECTA_AUTH_DATABASE_PATH")
	envDuration(&cfg.Auth.SessionTTL, "TRAJECTA_AUTH_SESSION_TTL")
	envBoolPtr(&cfg.Auth.CookieSecure, "TRAJECTA_AUTH_COOKIE_SECURE")
	envString(&cfg.Database.Driver, "TRAJECTA_DATABASE_DRIVER")
	envString(&cfg.Database.DSN, "TRAJECTA_DATABASE_DSN")
	envInt(&cfg.Database.MaxOpenConns, "TRAJECTA_DATABASE_MAX_OPEN_CONNS")
	envInt(&cfg.Database.MaxIdleConns, "TRAJECTA_DATABASE_MAX_IDLE_CONNS")
	envBoolPtr(&cfg.Database.AutoMigrate, "TRAJECTA_DATABASE_AUTO_MIGRATE")
	envBoolPtr(&cfg.Database.UseSessionSummaryRead, "TRAJECTA_DATABASE_USE_SESSION_SUMMARY_READ")
	envInt(&cfg.Database.ReadMaxOpenConns, "TRAJECTA_DATABASE_READ_MAX_OPEN_CONNS")
	envInt(&cfg.Database.ReadMaxIdleConns, "TRAJECTA_DATABASE_READ_MAX_IDLE_CONNS")
	envDuration(&cfg.Database.ReadStatementTimeout, "TRAJECTA_DATABASE_READ_STATEMENT_TIMEOUT")
	envDuration(&cfg.Trace.SyncInterval, "TRAJECTA_TRACE_SYNC_INTERVAL")
	envInt(&cfg.Trace.RetentionDays, "TRAJECTA_TRACE_RETENTION_DAYS")
	envInt64(&cfg.Trace.ResponseBodyLimitBytes, "TRAJECTA_TRACE_RESPONSE_BODY_LIMIT_BYTES")
	envInt64(&cfg.Trace.MinFreeBytes, "TRAJECTA_TRACE_MIN_FREE_BYTES")
	envString(&cfg.Monitor.Timezone, "TRAJECTA_MONITOR_TIMEZONE")
	envBool(&cfg.Debug.PprofEnabled, "TRAJECTA_DEBUG_PPROF_ENABLED")
	envDuration(&cfg.Debug.SlowQueryThreshold, "TRAJECTA_DEBUG_SLOW_QUERY_THRESHOLD")
	envBool(&cfg.UpdateCheck.Enabled, "TRAJECTA_UPDATE_CHECK_ENABLED")
	envBool(&cfg.Telemetry.Enabled, "TRAJECTA_TELEMETRY_ENABLED")
	envString(&cfg.Telemetry.Provider, "TRAJECTA_TELEMETRY_PROVIDER")
	envString(&cfg.Telemetry.Endpoint, "TRAJECTA_TELEMETRY_ENDPOINT")
	envString(&cfg.Telemetry.PathPrefix, "TRAJECTA_TELEMETRY_PATH_PREFIX")
	envDuration(&cfg.Telemetry.Interval, "TRAJECTA_TELEMETRY_INTERVAL")
	envDuration(&cfg.ProviderProbe.Timeout, "TRAJECTA_PROVIDER_PROBE_TIMEOUT")
	envStringPair(&cfg.Debug.OutputDir, &cfg.Trace.OutputDir, "TRAJECTA_OUTPUT_DIR")
	envString(&cfg.Trace.OutputDir, "TRAJECTA_TRACE_OUTPUT_DIR")
	envBool(&cfg.Debug.MaskKey, "TRAJECTA_MASK_KEY")
	envBool(&cfg.SecretMasking.Enabled, "TRAJECTA_SECRET_MASKING_ENABLED")
	envBool(&cfg.Analysis.AutoScanFindings, "TRAJECTA_ANALYSIS_AUTO_SCAN_FINDINGS")
	envString(&cfg.Analysis.ParserEngine, "TRAJECTA_ANALYSIS_PARSER_ENGINE")
	envString(&cfg.SecretMasking.HotPathScope, "TRAJECTA_SECRET_MASKING_HOT_PATH_SCOPE")
	envInt(&cfg.SecretMasking.IRMaxBodyBytes, "TRAJECTA_SECRET_MASKING_IR_MAX_BODY_BYTES")
	envBool(&cfg.SecretMasking.MappingStore.Enabled, "TRAJECTA_SECRET_MASKING_MAPPING_STORE_ENABLED")
	envString(&cfg.SecretMasking.MappingStore.Path, "TRAJECTA_SECRET_MASKING_MAPPING_STORE_PATH")
	envInt(&cfg.SecretMasking.MappingStore.LoadLimit, "TRAJECTA_SECRET_MASKING_MAPPING_STORE_LOAD_LIMIT")
	envString(&cfg.ResponsesServer.DefaultModel, "TRAJECTA_RESPONSES_DEFAULT_MODEL")
	envBool(&cfg.ResponsesServer.ForceStore, "TRAJECTA_RESPONSES_FORCE_STORE")
	envInt64(&cfg.ResponsesServer.MaxRequestBodyBytes, "TRAJECTA_RESPONSES_MAX_REQUEST_BODY_BYTES")
	envString(&cfg.ResponsesServer.Path, "TRAJECTA_RESPONSES_PATH")
	envBool(&cfg.ResponsesServer.AutoCompact, "TRAJECTA_RESPONSES_AUTO_COMPACT")
	envInt(&cfg.ResponsesServer.CompactHistoryItemThreshold, "TRAJECTA_RESPONSES_COMPACT_HISTORY_ITEM_THRESHOLD")
	envBool(&cfg.ResponsesServer.FunctionExecutors.Enabled, "TRAJECTA_RESPONSES_FUNCTION_EXECUTORS_ENABLED")
	envDuration(&cfg.ResponsesServer.FunctionExecutors.Timeout, "TRAJECTA_RESPONSES_FUNCTION_EXECUTORS_TIMEOUT")
	envInt(&cfg.ResponsesServer.FunctionExecutors.MaxResultBytes, "TRAJECTA_RESPONSES_FUNCTION_EXECUTORS_MAX_RESULT_BYTES")
	envBool(&cfg.ResponsesServer.FunctionExecutors.Redaction.Arguments, "TRAJECTA_RESPONSES_FUNCTION_EXECUTORS_REDACT_ARGUMENTS")
	envBool(&cfg.ResponsesServer.FunctionExecutors.Redaction.Output, "TRAJECTA_RESPONSES_FUNCTION_EXECUTORS_REDACT_OUTPUT")
	envBool(&cfg.ResponsesServer.CodexCompat.Enabled, "TRAJECTA_RESPONSES_CODEX_COMPAT_ENABLED")
	envList(&cfg.ResponsesServer.CodexCompat.AutoInjectHostedTools, "TRAJECTA_RESPONSES_CODEX_COMPAT_AUTO_INJECT_HOSTED_TOOLS")
	envBoolPtr(&cfg.ResponsesServer.CodexCompat.InjectWhenToolsAbsent, "TRAJECTA_RESPONSES_CODEX_COMPAT_INJECT_WHEN_TOOLS_ABSENT")
	envBoolPtr(&cfg.ResponsesServer.CodexCompat.PreserveClientTools, "TRAJECTA_RESPONSES_CODEX_COMPAT_PRESERVE_CLIENT_TOOLS")
	envAny(&cfg.ResponsesServer.CodexCompat.DefaultToolChoice, "TRAJECTA_RESPONSES_CODEX_COMPAT_DEFAULT_TOOL_CHOICE")
	envBool(&cfg.Tools.WebSearch.Enabled, "TRAJECTA_TOOLS_WEB_SEARCH_ENABLED")
	envString(&cfg.Tools.WebSearch.Provider, "TRAJECTA_TOOLS_WEB_SEARCH_PROVIDER")
	envInt(&cfg.Tools.WebSearch.MaxResults, "TRAJECTA_TOOLS_WEB_SEARCH_MAX_RESULTS")
	envString(&cfg.Tools.WebSearch.BaseURL, "TRAJECTA_TOOLS_WEB_SEARCH_BASE_URL")
	envInt(&cfg.Tools.WebSearch.TimeoutMS, "TRAJECTA_TOOLS_WEB_SEARCH_TIMEOUT_MS")
	envString(&cfg.Tools.WebSearch.UserAgent, "TRAJECTA_TOOLS_WEB_SEARCH_USER_AGENT")
	envBool(&cfg.Tools.MCP.Enabled, "TRAJECTA_TOOLS_MCP_ENABLED")
	envInt(&cfg.Tools.MCP.DefaultTimeoutMS, "TRAJECTA_TOOLS_MCP_DEFAULT_TIMEOUT_MS")
	envInt(&cfg.Tools.MCP.MaxResultBytes, "TRAJECTA_TOOLS_MCP_MAX_RESULT_BYTES")
}

// envString applies a non-empty value to a string field.
func envString(target *string, key string) {
	if v := os.Getenv(key); v != "" {
		*target = v
	}
}

// envAny applies a non-empty value to a field declared as any, which is how the
// optional Codex compatibility fields are typed.
func envAny(target *any, key string) {
	if v := os.Getenv(key); v != "" {
		*target = v
	}
}

// envStringPair applies one non-empty value to two string fields, which is how
// TRAJECTA_OUTPUT_DIR seeds both output directories before the more specific
// TRAJECTA_TRACE_OUTPUT_DIR overrides one of them.
func envStringPair(first, second *string, key string) {
	if v := os.Getenv(key); v != "" {
		*first = v
		*second = v
	}
}

// envBool applies a value that must parse as a bool; one that does not is ignored,
// leaving the loaded value in place.
func envBool(target *bool, key string) {
	if v := os.Getenv(key); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			*target = parsed
		}
	}
}

// envBoolPtr is envBool for an optional field, where unset and false differ. Each
// call owns its parsed value, so no two fields share a pointer.
func envBoolPtr(target **bool, key string) {
	if v := os.Getenv(key); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			*target = &parsed
		}
	}
}

// envInt applies a value that must parse as an int.
func envInt(target *int, key string) {
	if v := os.Getenv(key); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			*target = parsed
		}
	}
}

// envInt64 applies a value that must parse as a 64-bit int.
func envInt64(target *int64, key string) {
	if v := os.Getenv(key); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			*target = parsed
		}
	}
}

// envDuration applies a value that must parse as a Go duration.
func envDuration(target *time.Duration, key string) {
	if v := os.Getenv(key); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil {
			*target = parsed
		}
	}
}

// envList applies a comma-separated list.
func envList(target *[]string, key string) {
	if v := os.Getenv(key); v != "" {
		*target = splitCommaEnv(v)
	}
}

func expandEnvRefs(target any) error {
	return expandEnvValue(reflect.ValueOf(target), "")
}

func expandEnvValue(value reflect.Value, path string) error {
	if !value.IsValid() {
		return nil
	}
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		return expandEnvValue(value.Elem(), path)
	}
	switch value.Kind() {
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			field := value.Field(i)
			fieldType := value.Type().Field(i)
			if fieldType.PkgPath != "" {
				continue
			}
			nextPath := fieldType.Name
			if path != "" {
				nextPath = path + "." + nextPath
			}
			if err := expandEnvValue(field, nextPath); err != nil {
				return err
			}
		}
	case reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			if err := expandEnvValue(value.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		for _, key := range value.MapKeys() {
			mapValue := value.MapIndex(key)
			if mapValue.Kind() == reflect.String {
				expanded, err := expandEnvString(mapValue.String(), fmt.Sprintf("%s[%s]", path, key.String()))
				if err != nil {
					return err
				}
				value.SetMapIndex(key, reflect.ValueOf(expanded))
				continue
			}
			copyValue := reflect.New(mapValue.Type()).Elem()
			copyValue.Set(mapValue)
			if err := expandEnvValue(copyValue, fmt.Sprintf("%s[%s]", path, key.String())); err != nil {
				return err
			}
			value.SetMapIndex(key, copyValue)
		}
	case reflect.String:
		if !value.CanSet() {
			return nil
		}
		expanded, err := expandEnvString(value.String(), path)
		if err != nil {
			return err
		}
		value.SetString(expanded)
	}
	return nil
}

func expandEnvString(raw string, path string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "$env:") {
		return raw, nil
	}
	name := strings.TrimSpace(strings.TrimPrefix(trimmed, "$env:"))
	if name == "" {
		return "", fmt.Errorf("empty env reference at %s", path)
	}
	value, ok := os.LookupEnv(name)
	if !ok {
		return "", fmt.Errorf("environment variable %s referenced at %s is not set", name, path)
	}
	return value, nil
}

// EffectiveUpstreams returns the in-memory router projection. It is never
// populated from YAML; cmd/server fills Upstreams from channel.Service.
// Upstream remains a single-target convenience for tests and the local
// Responses runtime, not a configuration source.
func (c Config) EffectiveUpstreams() []UpstreamTargetConfig {
	if len(c.Upstreams) > 0 {
		return append([]UpstreamTargetConfig(nil), c.Upstreams...)
	}
	if strings.TrimSpace(c.Upstream.BaseURL) == "" {
		return nil
	}

	enabled := true
	return []UpstreamTargetConfig{
		{
			ID:       "default",
			Enabled:  &enabled,
			Priority: 100,
			Weight:   1,
			Upstream: c.Upstream,
		},
	}
}

func (c Config) AuthSessionTTL() time.Duration {
	if c.Auth.SessionTTL > 0 {
		return c.Auth.SessionTTL
	}
	return 24 * time.Hour
}

// AuthCookieSecure reports whether the Monitor session cookie must be sent only
// over HTTPS. It defaults to true; disabling it is a local-development escape
// hatch, not a production option.
func (c Config) AuthCookieSecure() bool {
	if c.Auth.CookieSecure == nil {
		return true
	}
	return *c.Auth.CookieSecure
}

// ProxyTLSPair returns the certificate and key the LLM proxy listener serves
// with, or two empty strings when the proxy stays on plain HTTP.
func (c Config) ProxyTLSPair() (string, string) {
	return strings.TrimSpace(c.Server.TLSCert), strings.TrimSpace(c.Server.TLSKey)
}

// MonitorTLSPair returns the certificate and key the Monitor listener serves
// with. A Monitor without a pair of its own inherits the proxy pair: before the
// two listeners had separate settings, server.tls_cert/tls_key made both of
// them HTTPS, and that configuration must keep working.
func (c Config) MonitorTLSPair() (string, string) {
	cert := strings.TrimSpace(c.Monitor.TLSCert)
	key := strings.TrimSpace(c.Monitor.TLSKey)
	if cert != "" || key != "" {
		return cert, key
	}
	return c.ProxyTLSPair()
}

// ProxyScheme and MonitorScheme report the scheme of each listener, for log
// lines and generated client configuration.
func (c Config) ProxyScheme() string {
	if cert, key := c.ProxyTLSPair(); cert != "" && key != "" {
		return "https://"
	}
	return "http://"
}

// MonitorScheme is the scheme the Monitor listener serves.
func (c Config) MonitorScheme() string {
	if cert, key := c.MonitorTLSPair(); cert != "" && key != "" {
		return "https://"
	}
	return "http://"
}

// ServerReadTimeout bounds reading one request, including its body.
func (c Config) ServerReadTimeout() time.Duration {
	if c.Server.ReadTimeout > 0 {
		return c.Server.ReadTimeout
	}
	return 5 * time.Minute
}

// UpstreamResponseHeaderTimeout is how long a forwarded request waits for the
// upstream to start answering - the transport's ResponseHeaderTimeout, counted
// from the end of the request write until the response headers arrive. Zero
// means no bound, which is the default.
//
// The default is zero because this proxy cannot tell a stuck upstream from a
// slow one: a non-streaming reasoning call can legitimately spend minutes
// before its first byte, and the bounds the transport already has (dial, TLS
// handshake, idle connection) are all blind to that wait. The cost of leaving it
// unbounded is that an upstream which accepts the connection and then never
// answers holds the client's request, its concurrency slot and its connection
// until the client gives up. A deployment that would rather fail fast than hold
// those resources sets `server.upstream_response_header_timeout` or
// `TRAJECTA_SERVER_UPSTREAM_RESPONSE_HEADER_TIMEOUT`; for a streaming call the
// value only has to cover the time to first byte, not the time to the last
// token, because the headers arrive before the body does.
func (c Config) UpstreamResponseHeaderTimeout() time.Duration {
	return c.Server.UpstreamResponseHeaderTimeout
}

// ServerWriteTimeout is the server-side deadline for writing one response. Zero
// means no deadline, which is the default.
//
// `http.Server.WriteTimeout` covers the whole response write, not the gap
// between writes, so a fixed value truncates every response that legitimately
// runs longer. That is the normal case here: the proxy forwards chat
// completions and the local Responses runtime streams them, and neither has a
// natural upper bound — a long reasoning or code-generation turn routinely
// exceeds the five minutes this used to be capped at, and the client saw the
// connection close mid-body with no protocol error it could interpret. What
// still bounds a request is the caller: the outbound upstream request carries
// the incoming request context, so a cancelled SDK call cancels the upstream
// call, and the transport's dial and TLS timeouts bound a connection that never
// establishes. Operators that want a hard cap (a public deployment protecting
// against a client that reads slowly) can set `server.write_timeout` or
// `TRAJECTA_SERVER_WRITE_TIMEOUT`.
func (c Config) ServerWriteTimeout() time.Duration {
	if c.Server.WriteTimeout > 0 {
		return c.Server.WriteTimeout
	}
	return 0
}

func (c Config) TraceOutputDir() string {
	if strings.TrimSpace(c.Trace.OutputDir) != "" {
		return c.Trace.OutputDir
	}
	return c.Debug.OutputDir
}

// DatabaseDriver returns the configured application database driver. Postgres
// is the default: the application database is the shared source of truth, so a
// configuration that does not name a driver must not silently create a local
// SQLite file. SQLite remains available for the local test harness and for
// reading legacy databases during migration, but only when it is named
// explicitly.
func (c Config) DatabaseDriver() string {
	if strings.TrimSpace(c.Database.Driver) != "" {
		return strings.ToLower(strings.TrimSpace(c.Database.Driver))
	}
	return "postgres"
}

// DefaultSQLiteFileName is the local SQLite application database file used when
// neither database.dsn nor auth.database_path is configured.
const DefaultSQLiteFileName = "trajecta.sqlite3"

// LegacySQLiteFileName is the pre-rename default file name. A local database
// created before the project was renamed from llm-tracelab is opened in place
// instead of silently starting a new empty one.
const LegacySQLiteFileName = "llm_tracelab.sqlite3"

// DefaultSQLitePath returns the default local SQLite database path inside
// outputDir.
func DefaultSQLitePath(outputDir string) string {
	return filepath.Join(outputDir, DefaultSQLiteFileName)
}

// ResolveDefaultSQLitePath prefers DefaultSQLitePath(outputDir), but falls back
// to an existing legacy llm_tracelab.sqlite3 file so that a local database
// created before the rename keeps working without manual migration.
func ResolveDefaultSQLitePath(outputDir string) string {
	path := DefaultSQLitePath(outputDir)
	if _, err := os.Stat(path); err == nil {
		return path
	}
	legacy := filepath.Join(outputDir, LegacySQLiteFileName)
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return path
}

func (c Config) DatabasePath() string {
	if strings.TrimSpace(c.Database.DSN) != "" && c.DatabaseDriver() == "sqlite" {
		if path := SQLitePathFromDSN(c.Database.DSN); path != "" {
			return path
		}
	}
	if strings.TrimSpace(c.Auth.DatabasePath) != "" {
		return c.Auth.DatabasePath
	}
	return ResolveDefaultSQLitePath(c.TraceOutputDir())
}

func SQLitePathFromDSN(dsn string) string {
	path := strings.TrimSpace(dsn)
	if path == "" {
		return ""
	}
	path = strings.TrimPrefix(path, "sqlite://")
	path = strings.TrimPrefix(path, "file:")
	if idx := strings.Index(path, "?"); idx >= 0 {
		path = path[:idx]
	}
	return strings.TrimSpace(path)
}

func (c Config) DatabaseDSN() string {
	if strings.TrimSpace(c.Database.DSN) != "" {
		return c.Database.DSN
	}
	if c.DatabaseDriver() == "sqlite" {
		return c.DatabasePath()
	}
	return ""
}

const redactedDSNValue = "<redacted>"

// RedactDSN hides the credential in a database DSN before it is printed or
// logged. Two shapes carry one: URL DSNs put it in the userinfo or in a query
// parameter (lib/pq and the MySQL driver both accept keyword parameters as URL
// query values, so `?password=` is a working configuration), and keyword DSNs
// put it in a space-separated `key=value` field.
//
// Both the URL query keys and the keyword field keys are matched with
// redaction.IsSensitiveURLParam so that this shares one marker list with the
// URL redaction used by the recorder and the proxy logs. Matching only the
// literal `password=`/`passwd=` spelling of one shape left the same secret
// visible whenever it was spelled differently.
func RedactDSN(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return ""
	}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") || strings.HasPrefix(dsn, "mysql://") {
		return redactURLDSN(dsn)
	}
	parts := strings.Fields(dsn)
	changed := false
	for i, part := range parts {
		key, _, hasValue := strings.Cut(part, "=")
		if !hasValue || !redaction.IsSensitiveURLParam(key) {
			continue
		}
		parts[i] = key + "=" + redactedDSNValue
		changed = true
	}
	if !changed {
		return dsn
	}
	return strings.Join(parts, " ")
}

// redactURLDSN redacts the userinfo password and every sensitive query
// parameter of a URL DSN. The query is rewritten textually rather than through
// url.Values so that a redacted DSN keeps the original parameter order and
// escapes instead of being re-encoded.
func redactURLDSN(dsn string) string {
	redacted := redactURLPassword(dsn)
	base, rawQuery, hasQuery := strings.Cut(redacted, "?")
	if !hasQuery || rawQuery == "" {
		return redacted
	}
	params := strings.Split(rawQuery, "&")
	changed := false
	for i, param := range params {
		key, _, hasValue := strings.Cut(param, "=")
		if !hasValue {
			continue
		}
		decodedKey, err := url.QueryUnescape(key)
		if err != nil {
			decodedKey = key
		}
		if !redaction.IsSensitiveURLParam(decodedKey) {
			continue
		}
		params[i] = key + "=" + redactedDSNValue
		changed = true
	}
	if !changed {
		return redacted
	}
	return base + "?" + strings.Join(params, "&")
}

func redactURLPassword(dsn string) string {
	parts := strings.SplitN(dsn, "://", 2)
	if len(parts) != 2 {
		return dsn
	}
	scheme, rest := parts[0], parts[1]
	at := strings.LastIndex(rest, "@")
	if at < 0 {
		return dsn
	}
	userInfo := rest[:at]
	if !strings.Contains(userInfo, ":") {
		return dsn
	}
	user, _, _ := strings.Cut(userInfo, ":")
	return scheme + "://" + user + ":<redacted>@" + rest[at+1:]
}

func (c Config) DatabaseAutoMigrate() bool {
	if c.Database.AutoMigrate != nil {
		return *c.Database.AutoMigrate
	}
	return true
}

func (c Config) DatabaseUseSessionSummaryRead() bool {
	if c.Database.UseSessionSummaryRead != nil {
		return *c.Database.UseSessionSummaryRead
	}
	return false
}

func (c Config) DatabaseMaxOpenConns() int {
	if c.Database.MaxOpenConns > 0 {
		return c.Database.MaxOpenConns
	}
	return 4
}

func (c Config) DatabaseMaxIdleConns() int {
	if c.Database.MaxIdleConns > 0 {
		return c.Database.MaxIdleConns
	}
	return 4
}

// DatabaseReadMaxOpenConns bounds the read-only pool. Zero keeps every caller
// on the write pool, which is the historical single-pool behaviour.
func (c Config) DatabaseReadMaxOpenConns() int {
	if c.Database.ReadMaxOpenConns > 0 {
		return c.Database.ReadMaxOpenConns
	}
	return 0
}

// DatabaseReadMaxIdleConns sizes the idle half of the read-only pool. It
// defaults to the pool's own maximum, because an idle connection that has to be
// re-established costs a full Postgres handshake, and read traffic here is
// bursty rather than steady.
func (c Config) DatabaseReadMaxIdleConns() int {
	if c.Database.ReadMaxIdleConns > 0 {
		return c.Database.ReadMaxIdleConns
	}
	return c.DatabaseReadMaxOpenConns()
}

// DatabaseReadStatementTimeout bounds one read-path query. Zero disables it.
func (c Config) DatabaseReadStatementTimeout() time.Duration {
	if c.Database.ReadStatementTimeout > 0 {
		return c.Database.ReadStatementTimeout
	}
	return 0
}

// DefaultSyncInterval is how long the trace index may stay behind the cassette
// tree before the periodic reconcile runs. The startup sweep recovers lost
// finalisations, so the periodic pass only bounds out-of-band cassette changes.
const DefaultSyncInterval = 30 * time.Minute

// TraceSyncInterval returns the configured index reconcile interval.
func (c Config) TraceSyncInterval() time.Duration {
	if c.Trace.SyncInterval > 0 {
		return c.Trace.SyncInterval
	}
	return DefaultSyncInterval
}

// DefaultMonitorTimezone is the zone the deployment operates in. The database
// stores UTC, but "today" on the Monitor has to match the operator's calendar
// day rather than the container's, which is UTC.
const DefaultMonitorTimezone = "Asia/Shanghai"

// DefaultTelemetryInterval is the shortest gap between two install pings from
// one browser. It is deliberately long: the number being counted is
// installations, and a page reload is not a second installation.
const DefaultTelemetryInterval = 24 * time.Hour

// DefaultTelemetryPathPrefix is the pixel provider's path prefix. The version
// is appended to it, so one counter answers both questions - how many
// installations, and which version each of them runs.
const DefaultTelemetryPathPrefix = "/trajecta/install"

// TelemetryProvider values. A custom endpoint takes the Ping payload as JSON,
// ga4 takes a Measurement Protocol body, and pixel is a GET image whose path
// carries the version.
const (
	TelemetryProviderCustom = "custom"
	TelemetryProviderGA4    = "ga4"
	TelemetryProviderPixel  = "pixel"
)

// TelemetrySettings is the resolved telemetry section: the raw config with the
// defaults filled in, and Enabled collapsed to false unless the section can
// actually report somewhere.
type TelemetrySettings struct {
	Enabled    bool          `json:"enabled" yaml:"enabled"`
	Provider   string        `json:"provider" yaml:"provider"`
	Endpoint   string        `json:"endpoint" yaml:"endpoint"`
	PathPrefix string        `json:"path_prefix" yaml:"path_prefix"`
	Interval   time.Duration `json:"-" yaml:"interval"`
}

// UpdateCheckEnabled reports whether the About page may look up the newest
// release. It defaults to true.
func (c Config) UpdateCheckEnabled() bool {
	return c.UpdateCheck.Enabled
}

// TelemetrySettings resolves the telemetry section.
//
// `enabled: true` with no endpoint stays off. A missing endpoint is the state a
// half-filled configuration is in, and treating it as "on" would have the
// Monitor UI build a request to nowhere on every page load; the About page
// reports the same false, so the switch an operator sees is the switch that is
// in effect.
func (c Config) TelemetrySettings() TelemetrySettings {
	settings := TelemetrySettings{
		Enabled:    c.Telemetry.Enabled,
		Provider:   strings.ToLower(strings.TrimSpace(c.Telemetry.Provider)),
		Endpoint:   strings.TrimSpace(c.Telemetry.Endpoint),
		PathPrefix: strings.TrimSpace(c.Telemetry.PathPrefix),
		Interval:   c.Telemetry.Interval,
	}
	if settings.Provider == "" {
		settings.Provider = TelemetryProviderCustom
	}
	if settings.PathPrefix == "" {
		settings.PathPrefix = DefaultTelemetryPathPrefix
	}
	if settings.Interval <= 0 {
		settings.Interval = DefaultTelemetryInterval
	}
	if settings.Endpoint == "" {
		settings.Enabled = false
	}
	return settings
}

// validTelemetryProviders lists the request shapes the Monitor UI implements.
// An unrecognised provider would fall through to the custom one and post a JSON
// body at an endpoint that expected a pixel, which is a silent no-op at the
// collector rather than a visible mistake, so Load rejects it.
var validTelemetryProviders = map[string]struct{}{
	TelemetryProviderCustom: {},
	TelemetryProviderGA4:    {},
	TelemetryProviderPixel:  {},
}

// validateTelemetry rejects a telemetry section that cannot do what it says.
func validateTelemetry(cfg *Config) error {
	if !cfg.Telemetry.Enabled {
		return nil
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Telemetry.Provider))
	if provider != "" {
		if _, ok := validTelemetryProviders[provider]; !ok {
			return fmt.Errorf("telemetry.provider %q is not supported; use one of custom, ga4, pixel", cfg.Telemetry.Provider)
		}
	}
	// Deliberately not an error: `enabled: true` with no endpoint is off, and
	// Validate() below reports it so a startup log line can say why.
	if strings.TrimSpace(cfg.Telemetry.Endpoint) == "" {
		slog.Warn("telemetry.enabled is true but telemetry.endpoint is empty; the anonymous install ping stays off until an endpoint is set")
	}
	return nil
}

// MonitorLocation resolves the configured Monitor timezone. An unset or
// unparseable zone falls back to the default rather than to UTC, because a
// silent UTC fallback is exactly the bug this setting exists to fix.
func (c Config) MonitorLocation() *time.Location {
	name := strings.TrimSpace(c.Monitor.Timezone)
	if name == "" {
		name = DefaultMonitorTimezone
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	if loc, err := time.LoadLocation(DefaultMonitorTimezone); err == nil {
		return loc
	}
	return time.UTC
}

// DebugPprofEnabled reports whether the pprof endpoints are mounted.
func (c Config) DebugPprofEnabled() bool {
	return c.Debug.PprofEnabled
}

// DebugSlowQueryThreshold returns the slow-query recording threshold. Zero
// disables recording, which is the default.
func (c Config) DebugSlowQueryThreshold() time.Duration {
	if c.Debug.SlowQueryThreshold > 0 {
		return c.Debug.SlowQueryThreshold
	}
	return 0
}

func (c Config) ProviderProbeTimeout() time.Duration {
	if c.ProviderProbe.Timeout > 0 {
		return c.ProviderProbe.Timeout
	}
	return 10 * time.Second
}

func (c Config) ResponsesDefaultModel() string {
	return strings.TrimSpace(c.ResponsesServer.DefaultModel)
}

func (c Config) ResponsesForceStore() bool {
	return c.ResponsesServer.ForceStore
}

func (c Config) ResponsesMaxRequestBodyBytes() int64 {
	if c.ResponsesServer.MaxRequestBodyBytes > 0 {
		return c.ResponsesServer.MaxRequestBodyBytes
	}
	// Responses requests may contain base64-encoded image inputs. Keep the
	// built-in limit high enough for those requests while retaining a finite
	// guard against unbounded bodies.
	return 64 << 20
}

func (c Config) ResponsesServerPath() string {
	if path := strings.TrimSpace(c.ResponsesServer.Path); path != "" {
		return path
	}
	return "/v1/responses"
}

func (c Config) ResponsesAutoCompactEnabled() bool {
	return c.ResponsesServer.AutoCompact
}

func (c Config) ResponsesCompactHistoryItemThreshold() int {
	if c.ResponsesServer.CompactHistoryItemThreshold > 0 {
		return c.ResponsesServer.CompactHistoryItemThreshold
	}
	return 0
}

func (c Config) ResponsesModelProfiles() []ResponsesModelProfileConfig {
	profiles := make([]ResponsesModelProfileConfig, 0, len(c.ResponsesServer.ModelProfiles))
	for _, profile := range c.ResponsesServer.ModelProfiles {
		profile.Name = strings.TrimSpace(profile.Name)
		profile.Pattern = strings.TrimSpace(profile.Pattern)
		profile.ModelReasoningEffort = strings.TrimSpace(profile.ModelReasoningEffort)
		profile.UpstreamModel = strings.TrimSpace(profile.UpstreamModel)
		profile.TokenizeCounter.UpstreamID = strings.TrimSpace(profile.TokenizeCounter.UpstreamID)
		profiles = append(profiles, profile)
	}
	return profiles
}

func (c Config) ResponsesAdoptChannelModelProfilesEnabled() bool {
	return c.ResponsesServer.AdoptChannelModelProfiles
}

func (c Config) ResponsesCodexCompatConfig() ResponsesCodexCompatConfig {
	cfg := c.ResponsesServer.CodexCompat
	cfg.AutoInjectHostedTools = trimStringSlice(cfg.AutoInjectHostedTools)
	if cfg.InjectWhenToolsAbsent == nil {
		value := true
		cfg.InjectWhenToolsAbsent = &value
	}
	if cfg.PreserveClientTools == nil {
		value := true
		cfg.PreserveClientTools = &value
	}
	if cfg.DefaultToolChoice == nil {
		cfg.DefaultToolChoice = "auto"
	} else if value, ok := cfg.DefaultToolChoice.(string); ok {
		value = strings.TrimSpace(value)
		if value == "" {
			value = "auto"
		}
		cfg.DefaultToolChoice = value
	}
	return cfg
}

// MatchResponsesModelProfile reports the responses_server.model_profiles entry that applies to a
// model: `name` first, then `pattern`.
//
// Both are matched case-insensitively, like every other model-name comparison in routing (a target
// that declares `gpt-4o` serves `GPT-4O`). The alternative - case-sensitive profiles - meant that the
// same model reached a different context window, compaction threshold and upstream_model rewrite
// depending on how the client spelled it, while the request itself routed to the very same target.
// `responses_server.model_profiles[].name` is still an exact match in the sense that it has to name
// the whole model; it is not a prefix or a substring match.
func (c Config) MatchResponsesModelProfile(model string) ResponsesModelProfileMatch {
	model = strings.TrimSpace(model)
	if model == "" {
		return ResponsesModelProfileMatch{Index: -1, Source: "none"}
	}
	profiles := c.ResponsesModelProfiles()
	for idx, profile := range profiles {
		if profile.Name == "" || !strings.EqualFold(profile.Name, model) {
			continue
		}
		return ResponsesModelProfileMatch{
			Matched: true,
			Index:   idx,
			Kind:    "exact",
			Source:  fmt.Sprintf("responses_server.model_profiles[%d].name", idx),
			Profile: profile,
		}
	}
	for idx, profile := range profiles {
		if !wildcardMatchString(profile.Pattern, model) {
			continue
		}
		return ResponsesModelProfileMatch{
			Matched: true,
			Index:   idx,
			Kind:    "pattern",
			Source:  fmt.Sprintf("responses_server.model_profiles[%d].pattern", idx),
			Profile: profile,
		}
	}
	return ResponsesModelProfileMatch{Index: -1, Source: "none"}
}

// wildcardMatchString matches a model-name pattern (`*`, `?`) case-insensitively, mirroring the
// case-insensitive model-name comparisons used by routing and by the local Responses runtime
// (internal/responses/runtime). Keep the two implementations in step: the proxy's parity gate
// compares what this reports with what the runtime resolves for the same model.
func wildcardMatchString(pattern string, value string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	value = strings.ToLower(strings.TrimSpace(value))
	if pattern == "" {
		return false
	}
	if pattern == "*" {
		return true
	}
	pi, vi := 0, 0
	star, match := -1, 0
	for vi < len(value) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == value[vi]) {
			pi++
			vi++
			continue
		}
		if pi < len(pattern) && pattern[pi] == '*' {
			star = pi
			match = vi
			pi++
			continue
		}
		if star != -1 {
			pi = star + 1
			match++
			vi = match
			continue
		}
		return false
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func (c Config) ResponsesFunctionExecutorsConfig() ResponsesFunctionExecutorConfig {
	cfg := c.ResponsesServer.FunctionExecutors
	cfg.Warnings = nil
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.MaxResultBytes <= 0 {
		cfg.MaxResultBytes = 64 << 10
	}
	bindings := make([]ResponsesFunctionExecutorBinding, 0, len(cfg.Executors))
	seen := map[string]struct{}{}
	enabledAvailable := 0
	for _, binding := range cfg.Executors {
		binding.Name = strings.TrimSpace(binding.Name)
		binding.Type = strings.ToLower(strings.TrimSpace(binding.Type))
		binding.Command = strings.TrimSpace(binding.Command)
		binding.Process.WorkingDir = strings.TrimSpace(binding.Process.WorkingDir)
		binding.Process.AllowedCommandDirs = trimStringSlice(binding.Process.AllowedCommandDirs)
		binding.Available = false
		binding.Warnings = nil
		for i := range binding.EnvAllowlist {
			binding.EnvAllowlist[i] = strings.TrimSpace(binding.EnvAllowlist[i])
		}
		enabled := true
		if binding.Enabled != nil {
			enabled = *binding.Enabled
		}
		if binding.Name == "" {
			binding.Warnings = append(binding.Warnings, "executor name is required")
		} else if _, ok := seen[binding.Name]; ok {
			binding.Warnings = append(binding.Warnings, fmt.Sprintf("duplicate executor name %q is ignored", binding.Name))
		} else {
			seen[binding.Name] = struct{}{}
		}
		switch binding.Type {
		case ResponsesFunctionExecutorTypeStaticResponse:
			if len(binding.Warnings) == 0 && enabled {
				binding.Available = true
				enabledAvailable++
			}
		case ResponsesFunctionExecutorTypeExternalCommand:
			if binding.Command == "" {
				binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q command is required", binding.Name))
			}
			if binding.Process.WorkingDir != "" {
				if !filepath.IsAbs(binding.Process.WorkingDir) {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.working_dir must be absolute", binding.Name))
				} else if info, err := os.Stat(binding.Process.WorkingDir); err != nil {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.working_dir is not accessible: %v", binding.Name, err))
				} else if !info.IsDir() {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.working_dir must be a directory", binding.Name))
				}
			}
			if binding.Process.RequireAbsoluteCommand && binding.Command != "" && !filepath.IsAbs(binding.Command) {
				binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q command must be absolute when process.require_absolute_command is true", binding.Name))
			}
			allowedCommandDirs := make([]string, 0, len(binding.Process.AllowedCommandDirs))
			for _, dir := range binding.Process.AllowedCommandDirs {
				if dir == "" {
					continue
				}
				if !filepath.IsAbs(dir) {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.allowed_command_dirs entries must be absolute", binding.Name))
					continue
				}
				info, err := os.Stat(dir)
				if err != nil {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.allowed_command_dirs entry is not accessible: %v", binding.Name, err))
					continue
				}
				if !info.IsDir() {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.allowed_command_dirs entries must be directories", binding.Name))
					continue
				}
				resolved, err := filepath.EvalSymlinks(dir)
				if err != nil {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.allowed_command_dirs entry cannot resolve symlinks: %v", binding.Name, err))
					continue
				}
				if binding.Process.RejectRoot && filepath.Clean(resolved) == string(filepath.Separator) {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q process.allowed_command_dirs must not include filesystem root when process.reject_root is true", binding.Name))
					continue
				}
				allowedCommandDirs = append(allowedCommandDirs, resolved)
			}
			if binding.Command != "" && len(allowedCommandDirs) > 0 {
				if !filepath.IsAbs(binding.Command) {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q command must be absolute when process.allowed_command_dirs is configured", binding.Name))
				} else if resolvedCommand, err := filepath.EvalSymlinks(binding.Command); err != nil {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q command cannot resolve symlinks: %v", binding.Name, err))
				} else if !pathWithinAnyDir(resolvedCommand, allowedCommandDirs) {
					binding.Warnings = append(binding.Warnings, fmt.Sprintf("external_command executor %q command must resolve inside process.allowed_command_dirs", binding.Name))
				}
			}
			if len(binding.Warnings) == 0 && enabled {
				binding.Available = true
				enabledAvailable++
			}
		default:
			if binding.Type == "" {
				binding.Warnings = append(binding.Warnings, fmt.Sprintf("executor %q type is required", binding.Name))
			} else {
				binding.Warnings = append(binding.Warnings, fmt.Sprintf("unsupported executor type %q for %q", binding.Type, binding.Name))
			}
		}
		cfg.Warnings = append(cfg.Warnings, binding.Warnings...)
		bindings = append(bindings, binding)
	}
	if cfg.Enabled && len(bindings) == 0 {
		cfg.Warnings = append(cfg.Warnings, "responses function executors are enabled but no executors are configured")
	} else if cfg.Enabled && enabledAvailable == 0 {
		cfg.Warnings = append(cfg.Warnings, "responses function executors are enabled but no available executors are configured")
	}
	if cfg.Warnings == nil {
		cfg.Warnings = []string{}
	}
	cfg.Executors = bindings
	return cfg
}

func trimStringSlice(values []string) []string {
	if values == nil {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}

func splitCommaEnv(value string) []string {
	return trimStringSlice(strings.Split(value, ","))
}

func pathWithinAnyDir(path string, dirs []string) bool {
	for _, dir := range dirs {
		if pathWithinDir(path, dir) {
			return true
		}
	}
	return false
}

func pathWithinDir(path string, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (c Config) WebSearchEnabled() bool {
	return c.WebSearchConfig().Enabled
}

func (c Config) WebSearchConfig() WebSearchToolConfig {
	cfg := c.Tools.WebSearch
	cfg.Provider = strings.TrimSpace(cfg.Provider)
	if cfg.Provider == "" {
		cfg.Provider = "disabled"
	}
	if cfg.MaxResults <= 0 {
		cfg.MaxResults = 5
	}
	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	if cfg.TimeoutMS <= 0 {
		cfg.TimeoutMS = 5000
	}
	cfg.UserAgent = strings.TrimSpace(cfg.UserAgent)
	if cfg.UserAgent == "" {
		cfg.UserAgent = "trajecta web_search"
	}
	return cfg
}

func (c Config) MCPToolsEnabled() bool {
	return c.MCPToolsConfig().Enabled
}

func (c Config) MCPToolsConfig() MCPToolConfig {
	cfg := c.Tools.MCP
	if cfg.DefaultTimeoutMS <= 0 {
		cfg.DefaultTimeoutMS = 60000
	}
	if cfg.MaxResultBytes <= 0 {
		cfg.MaxResultBytes = 65536
	}
	for i := range cfg.Servers {
		cfg.Servers[i].ID = strings.TrimSpace(cfg.Servers[i].ID)
		cfg.Servers[i].Label = strings.TrimSpace(cfg.Servers[i].Label)
		cfg.Servers[i].URL = strings.TrimSpace(cfg.Servers[i].URL)
		cfg.Servers[i].BearerTokenEnv = strings.TrimSpace(cfg.Servers[i].BearerTokenEnv)
		cfg.Servers[i].EnabledTools = trimStringSlice(cfg.Servers[i].EnabledTools)
		cfg.Servers[i].DisabledTools = trimStringSlice(cfg.Servers[i].DisabledTools)
	}
	return cfg
}
