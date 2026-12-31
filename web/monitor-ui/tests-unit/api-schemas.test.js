/*
 * The Monitor's typed API contract.
 *
 * Every schema in `src/lib/api/schemas.ts` mirrors one Go response struct in
 * `internal/monitor`, so the payloads below are built from those structs and,
 * where the Playwright suite already has a fixture for the same endpoint, from
 * that fixture's shape (`tests/monitor-smoke.spec.js`). They are deliberately
 * hand-written rather than generated: a generated payload would only prove that
 * the schema agrees with itself.
 *
 * Two things are asserted. Every exported schema accepts a representative
 * payload, and a wrong type is rejected - the second half is what makes the
 * first half worth having, because a schema that accepts everything would let a
 * page keep reading a field the backend stopped sending.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import * as api from "../src/lib/api/schemas.ts";

const NOW = "2026-06-22T08:00:00Z";

/* --------------------------------------------------------- shared fragments */

const countItem = { label: "gpt-5", count: 12 };

const traceAudit = { total: 3, sensitive: 2, pii: 1, credential: 1, other: 1, masked: 2, findings: 1 };

const observationStatus = { status: "parsed", parser: "openai", parser_version: "1", updated_at: NOW };

const project = {
  root: "/Users/dev/project",
  root_key: "a1b2c3",
  source: "deepseek-harness",
  latest_root: "/Users/dev/project/web",
  switch_count: 1,
  multiple_roots: false,
  status: "rejected",
  reason: "placeholder",
  evidence: "Current working directory: \"<cwd>\"",
};

/** The smallest row the list can produce: every `omitempty` key left out. */
const traceRowMinimal = {
  id: "trace-minimal",
  recorded_at: NOW,
  model: "gpt-5",
  provider: "openai",
  operation: "responses.create",
  endpoint: "/v1/responses",
  method: "POST",
  url: "https://api.openai.example/v1/responses",
  status_code: 200,
  duration_ms: 1200,
  ttft_ms: 120,
  total_tokens: 120,
  prompt_tokens: 100,
  completion_tokens: 20,
  cached_tokens: 0,
  is_stream: false,
  observation: { status: "unparsed" },
};

/** A full row, including the harness classification and the nested child. */
const traceRow = {
  ...traceRowMinimal,
  id: "trace-routed",
  session_id: "session-a",
  session_source: "responses",
  selected_upstream_id: "openai-primary",
  selected_upstream_provider_preset: "openai",
  client_harness: "codex-cli",
  client_harness_name: "Codex CLI",
  client_harness_version: "0.20.0",
  client_harness_kind: "agent-cli",
  client_harness_confidence: "high",
  client_harness_tags: ["responses", "tools"],
  error: "",
  request_audit_id: "audit_resp_123",
  response_id: "resp_123",
  exchange_id: "exchange-1",
  exchange_kind: "entry",
  exchange_role: "client_request",
  parent_exchange_id: "",
  sequence_index: 0,
  upstream_call_count: 1,
  upstream_calls: [{ ...traceRowMinimal, id: "trace-child", exchange_kind: "model", exchange_role: "upstream_model_call" }],
  observation: observationStatus,
  request_preview: "hello",
  audit: traceAudit,
};

const traceStats = {
  total_request: 3,
  avg_ttft: 120,
  total_tokens: 208350,
  success_request: 3,
  failed_request: 0,
  success_rate: 100,
  current_rpm: 0,
  current_tpm: 0,
  avg_rpm: 0,
  avg_tpm: 0,
  rates_sampled_at: NOW,
};

const findingLocation = { finding_id: "finding-1", node_id: "node_result_failed", node_path: "$.input[4]", source: "analyzer" };

const finding = {
  id: "finding-1",
  trace_id: "trace-parsed",
  category: "secret_access",
  severity: "high",
  confidence: 0.91,
  title: "Attempt to read a credential file",
  description: "The agent tried to read /etc/shadow.",
  title_zh: "尝试读取凭据文件",
  description_zh: "Agent 尝试读取 /etc/shadow。",
  evidence_path: "trace#trace-parsed#node#node_result_failed#path#$.input[4]",
  evidence_excerpt: '{"path":"/etc/shadow"}',
  node_id: "node_result_failed",
  detector: "secret_path_scan",
  detector_version: "1",
  source: "analyzer",
  created_at: NOW,
  match_hash: "9f8e7d",
  occurrence_count: 2,
  locations: [findingLocation],
};

const usageSummary = {
  request_count: 12,
  success_request: 11,
  failed_request: 1,
  success_rate: 91.7,
  missing_usage_request: 1,
  total_tokens: 23000,
  prompt_tokens: 20000,
  completion_tokens: 3000,
  cached_tokens: 12000,
  avg_ttft: 120,
  avg_duration_ms: 1200,
  last_seen: NOW,
  current_rpm: 0,
  current_tpm: 0,
  avg_rpm: 0.5,
  avg_tpm: 950,
  rates_sampled_at: NOW,
};

const usageTrend = {
  time: NOW,
  request_count: 12,
  failed_request: 1,
  missing_usage_request: 1,
  total_tokens: 23000,
  model_count: 2,
  rpm: 0.5,
  tpm: 950,
  avg_ttft_ms: 120,
  avg_duration_ms: 850,
};

const modelInterfaces = {
  chat_completions: true,
  native_responses: true,
  responses_via_chat: false,
  messages: false,
  generate_content: false,
};

const modelFacts = {
  query: "gpt-5",
  matched: true,
  id: "openai/gpt-5",
  name: "OpenAI: GPT-5",
  provider: "OpenAI",
  developer: "openai",
  family: "GPT-5",
  series: "GPT-5",
  summary: "OpenAI flagship reasoning model.",
  description: "OpenAI's flagship reasoning model with tool use and structured output.",
  description_cn: "OpenAI 的旗舰推理模型，支持工具调用和结构化输出。",
  official_url: "https://openai.com/gpt-5",
  model_card_url: "https://platform.openai.com/docs/models/gpt-5",
  context_length: 400000,
  max_output: 128000,
  capabilities: ["TextIn", "TextOut", "ImageIn", "FunctionCall", "JsonMode"],
  tags: ["reasoning"],
  aliases: ["gpt-5-latest"],
};

const channelModel = {
  channel_id: "openai-primary",
  channel_name: "OpenAI Primary",
  model: "gpt-5",
  display_name: "gpt-5",
  enabled: true,
  channel_enabled: true,
  available: true,
  state: "unverified",
  routable: true,
  source: "manual",
  supports_responses: true,
  supports_chat_completions: true,
  supports_embeddings: false,
  interfaces: modelInterfaces,
  context_window: 400000,
  max_output_tokens: 128000,
  compact_history_item_threshold: 0,
  upstream_model: "gpt-5",
  protocols: { chat_completions: { enabled: true, wire_model: "gpt-5" }, responses: { enabled: true } },
  profile_source: "detect",
  profile_adoption_status: "adopted",
  input_modalities: ["text"],
  output_modalities: ["text"],
  summary: usageSummary,
};

const channel = {
  id: "openai-primary",
  name: "OpenAI Primary",
  description: "Primary OpenAI channel",
  source: "manual",
  base_url: "https://api.openai.example/v1",
  provider_preset: "openai",
  plan: "",
  api_type: "chat_completions",
  mode: "responses_server",
  capabilities: {
    responses: false,
    chat_completions: true,
    tool_calling: true,
    embeddings: false,
    models: true,
    tokenize: false,
    messages: false,
    gemini_generate_content: false,
    endpoints: { chat_completions: "https://api.openai.example/v1" },
  },
  endpoints: { chat_completions: "https://api.openai.example/v1" },
  coding_plan: false,
  plan_name: "",
  plan_name_zh: "",
  plugin_enabled: true,
  protocol_family: "openai_compatible",
  routing_profile: "openai_default",
  api_version: "",
  deployment: "",
  project: "",
  location: "",
  model_resource: "",
  api_key_hint: "sk-...test",
  credentials: [
    {
      id: "default",
      name: "",
      api_key_hint: "sk-...test",
      enabled: true,
      position: 0,
      primary: true,
      state: "active",
    },
    {
      id: "credential-backup",
      name: "Backup",
      api_key_hint: "sk-...backup",
      enabled: true,
      position: 1,
      primary: false,
      state: "quota_rested",
      quota_rest_until: NOW,
      quota_rest_reason: "rate_limited",
    },
  ],
  secret_storage_mode: "encrypted-local",
  headers: { Authorization: "***", "X-Test": "visible" },
  proxy: { enabled: false, http_proxy: "", https_proxy: "", no_proxy: "" },
  enabled: true,
  priority: 100,
  weight: 1,
  capacity_hint: 1,
  model_discovery: "list_models",
  model_count: 2,
  enabled_model_count: 2,
  created_at: NOW,
  updated_at: NOW,
  last_probe_at: NOW,
  last_probe_status: "success",
  last_probe_error: "",
  summary: usageSummary,
  trends: [usageTrend],
  models_usage: [channelModel],
  interfaces: ["chat_completions", "native_responses"],
  recent_failures: [
    {
      trace_id: "trace-failed",
      model: "gpt-5",
      endpoint: "/v1/responses",
      reason: "http_429",
      status_code: 429,
      recorded_at: NOW,
      error_text: "rate limited",
    },
  ],
  recent_probe_runs: [
    {
      id: "probe-success",
      status: "success",
      failure_reason: "",
      retry_hint: "",
      started_at: NOW,
      completed_at: NOW,
      duration_ms: 10,
      discovered_count: 2,
      enabled_count: 2,
      endpoint: "/v1/models",
      status_code: 200,
      error_text: "",
    },
  ],
};

const recordMeta = {
  request_id: "trace-routed",
  request_audit_id: "audit_resp_123",
  response_id: "resp_123",
  conversation_id: "thread_123",
  client_request_id: "client-123",
  exchange_id: "exchange-1",
  exchange_kind: "entry",
  exchange_role: "client_request",
  parent_exchange_id: "",
  sequence_index: 0,
  trace_id: "trace-routed",
  time: NOW,
  model: "gpt-5",
  provider: "openai",
  operation: "responses.create",
  endpoint: "/v1/responses",
  url: "https://api.openai.example/v1/responses",
  method: "POST",
  status_code: 200,
  duration_ms: 1200,
  ttft_ms: 120,
  client_ip: "127.0.0.1",
  content_length: 42,
  error: "",
  selected_upstream_id: "openai-primary",
  selected_upstream_base_url: "https://api.openai.example/v1",
  selected_upstream_provider_preset: "openai",
  routing_policy: "p2c",
  routing_score: 0.82,
  routing_candidate_count: 2,
  routing_failure_reason: "",
  route_target_id: "target-1",
  channel_id: "openai-primary",
  credential_id: "credential-1",
  sticky_status: "hit",
  sticky_previous_upstream_id: "",
  client_harness: "codex-cli",
  client_harness_name: "Codex CLI",
  client_harness_version: "0.20.0",
  client_harness_kind: "agent-cli",
  client_harness_confidence: "high",
  client_harness_tags: ["responses"],
};

const recordLayout = { req_header_len: 120, req_body_len: 42, res_header_len: 80, res_body_len: 512, is_stream: false };

const recordUsage = { prompt_tokens: 100, completion_tokens: 20, total_tokens: 120, prompt_tokens_details: { cached_tokens: 0 } };

const recordHeader = { version: "LLM_PROXY_V3", meta: recordMeta, layout: recordLayout, usage: recordUsage };

const timelineItem = {
  kind: "message",
  label: "User",
  summary: "hello",
  body: "hello",
  role: "user",
  name: "",
  id: "",
  status: "",
  children: [{ kind: "tool_call", label: "tool call", name: "exec_command", id: "call_1", summary: "{}", body: "{}" }],
};

const recordEvent = {
  type: "request",
  time: NOW,
  method: "POST",
  url: "https://api.openai.example/v1/responses",
  status_code: 200,
  is_stream: false,
  header_bytes: 120,
  body_bytes: 42,
  message: "POST /v1/responses",
  attributes: { upstream_id: "openai-primary", route_target_id: "target-1" },
  timeline_items: [timelineItem],
};

const contentBlock = { kind: "text", title: "Provider Error", text: "boom", format: "plain", meta: "", url: "", file_id: "" };

const toolCall = { id: "call_1", type: "function", function: { name: "exec_command", arguments: '{"cmd":"ls -la"}' } };

const chatMessage = {
  role: "assistant",
  message_type: "message",
  content: "here is the listing",
  content_format: "markdown",
  blocks: [contentBlock],
  tool_calls: [toolCall],
  tool_call_id: "",
  name: "",
  is_error: false,
};

const requestTool = { source: "openai", type: "function", name: "exec_command", description: "run a command", parameters: "{}" };

const perfCountItem = {
  label: "gpt-5",
  count: 1,
  total_tokens: 120,
  avg_duration_ms: 1200,
  avg_ttft_ms: 120,
  success_rate: 1,
  tokens_per_sec: 100,
};

const upstreamPerf = {
  id: "openai-primary",
  base_url: "https://api.openai.example/v1",
  provider_preset: "openai",
  request_count: 1,
  success_request: 1,
  failed_request: 0,
  success_rate: 1,
  total_tokens: 120,
  avg_ttft: 120,
  health_state: "healthy",
  error_rate: 0,
  timeout_rate: 0,
};

const performance = {
  request_count: 1,
  success_request: 1,
  failed_request: 0,
  success_rate: 1,
  duration_ms: 1200,
  ttft_ms: 120,
  tokens_per_sec: 100,
  total_tokens: 120,
  prompt_tokens: 100,
  completion_tokens: 20,
  cached_tokens: 0,
  cache_ratio: 0,
  status_code: 200,
  provider_error: "",
  is_stream: false,
  selected_upstream_id: "openai-primary",
  routing_policy: "p2c",
  routing_fallback: false,
  upstreams: [upstreamPerf],
  by_model: [perfCountItem],
  by_endpoint: [perfCountItem],
};

const healthThresholds = {
  ttft_degraded_ratio: 2,
  error_rate_degraded: 0.2,
  timeout_rate_degraded: 0.2,
  error_rate_open: 0.5,
  timeout_rate_open: 0.5,
  failure_threshold: 3,
  open_window: "30s",
};

const upstreamHealth = {
  id: "openai-primary",
  health_state: "healthy",
  ttft_fast_ms: 120,
  ttft_slow_ms: 900,
  latency_fast_ms: 1200,
  error_rate: 0,
  timeout_rate: 0,
  inflight: 0,
  last_refresh_at: NOW,
  last_refresh_status: "ok",
  health_thresholds: healthThresholds,
};

const sessionListItem = {
  session_id: "session-a",
  session_source: "responses",
  request_count: 3,
  first_seen: NOW,
  last_seen: NOW,
  last_model: "gpt-5",
  providers: ["openai"],
  success_request: 3,
  failed_request: 0,
  success_rate: 100,
  total_tokens: 824018077,
  avg_ttft: 120,
  total_duration_ms: 2400,
  stream_count: 1,
  project,
};

const systemEvent = {
  id: "event-analysis-1",
  fingerprint: "analyzer:analysis_job_failure:demo",
  source: "analyzer",
  category: "analysis_job_failure",
  severity: "error",
  status: "unread",
  title: "analysis job failed",
  message: "semantic scan failed",
  details_json: { job_id: 101 },
  trace_id: "trace-parsed",
  matched_trace_id: "",
  session_id: "session-a",
  job_id: "101",
  upstream_id: "",
  model: "gpt-5",
  occurrence_count: 3,
  first_seen_at: NOW,
  last_seen_at: NOW,
  created_at: NOW,
  updated_at: NOW,
  read_at: NOW,
  resolved_at: NOW,
};

/* --------------------------------------------------- one payload per schema */

const payloads = {
  // shared row shapes
  countItemSchema: countItem,
  traceAuditSchema: traceAudit,
  traceObservationStatusSchema: observationStatus,
  traceListItemSchema: traceRow,
  findingLocationSchema: findingLocation,
  findingSchema: finding,
  projectSchema: project,
  perfCountItemSchema: perfCountItem,
  upstreamPerfSchema: upstreamPerf,
  performanceSchema: performance,

  // overview
  overviewSummarySchema: {
    request_count: 3,
    success_request: 2,
    failed_request: 1,
    success_rate: 66.7,
    total_tokens: 208350,
    avg_ttft_ms: 120,
    avg_duration_ms: 1200,
    p95_ttft_ms: 400,
    p95_duration_ms: 4000,
    stream_count: 1,
    session_count: 2,
    current_rpm: 0,
    current_tpm: 0,
    avg_rpm: 0.5,
    avg_tpm: 950,
    peak_rpm: 2,
    peak_tpm: 4000,
    rates_sampled_at: NOW,
  },
  overviewTimelineItemSchema: {
    time: NOW,
    request_count: 3,
    failed_request: 1,
    total_tokens: 208350,
    avg_ttft_ms: 120,
    avg_duration_ms: 1200,
    rpm: 0.5,
    tpm: 950,
  },
  overviewBreakdownSchema: {
    models: [countItem],
    providers: [countItem],
    endpoints: [countItem],
    upstreams: [countItem],
    routing_failure_reasons: [countItem],
    finding_categories: [countItem],
  },
  routingFailureSchema: {
    trace_id: "trace-failed",
    model: "gpt-5",
    endpoint: "/v1/responses",
    recorded_at: NOW,
    reason: "no_healthy_upstream",
    error_text: "every candidate was open",
    status_code: 503,
  },
  overviewAttentionSchema: {
    recent_failures: [traceRow],
    high_risk_findings: [finding],
    routing_failures: [
      {
        trace_id: "trace-failed",
        model: "gpt-5",
        endpoint: "/v1/responses",
        recorded_at: NOW,
        reason: "no_healthy_upstream",
        error_text: "",
        status_code: 503,
      },
    ],
    slow_traces: [traceRow],
  },
  overviewParseJobSchema: {
    id: 41,
    trace_id: "trace-parsed",
    status: "failed",
    attempts: 2,
    last_error: "parse error: unexpected EOF",
    created_at: NOW,
    updated_at: NOW,
  },
  overviewObservationSchema: {
    total_observations: 10,
    parsed: 8,
    failed: 1,
    queued: 0,
    running: 1,
    unparsed: 0,
    recent_failures: [
      { id: 41, trace_id: "trace-parsed", status: "failed", attempts: 2, last_error: "parse error", created_at: NOW, updated_at: NOW },
    ],
  },
  overviewSchema: {
    window: "today",
    refreshed_at: NOW,
    summary: {
      request_count: 3,
      success_request: 2,
      failed_request: 1,
      success_rate: 66.7,
      total_tokens: 208350,
      avg_ttft_ms: 120,
      avg_duration_ms: 1200,
      p95_ttft_ms: 400,
      p95_duration_ms: 4000,
      stream_count: 1,
      session_count: 2,
      current_rpm: 0,
      current_tpm: 0,
      avg_rpm: 0.5,
      avg_tpm: 950,
      peak_rpm: 2,
      peak_tpm: 4000,
      rates_sampled_at: NOW,
    },
    timeline: [
      { time: NOW, request_count: 3, failed_request: 1, total_tokens: 208350, avg_ttft_ms: 120, avg_duration_ms: 1200, rpm: 0.5, tpm: 950 },
    ],
    breakdown: {
      models: [countItem],
      providers: [countItem],
      endpoints: [countItem],
      upstreams: [countItem],
      routing_failure_reasons: [countItem],
      finding_categories: [countItem],
    },
    attention: {
      recent_failures: [traceRow],
      high_risk_findings: [finding],
      routing_failures: [],
      slow_traces: [traceRow],
    },
    analysis: { total: 4, failed: 1 },
    observation: {
      total_observations: 10,
      parsed: 8,
      failed: 1,
      queued: 0,
      running: 1,
      unparsed: 0,
      recent_failures: [],
    },
  },

  // usage quality (#121)
  usageDimensionSchema: "endpoint",
  usageFiltersSchema: { model: "", provider: "", endpoint: "" },
  usageQualitySummarySchema: {
    request_count: 12,
    success_request: 11,
    failed_request: 1,
    success_rate: 91.67,
    total_tokens: 1200,
    avg_ttft_ms: 180,
    avg_duration_ms: 950,
    p95_ttft_ms: 400,
    p95_duration_ms: 1500,
    current_rpm: 2,
    current_tpm: 300,
    avg_rpm: 1.5,
    avg_tpm: 200,
    peak_rpm: 5,
    peak_tpm: 900,
    rates_sampled_at: NOW,
  },
  usageQualityItemSchema: {
    label: "/v1/chat/completions",
    request_count: 10,
    success_request: 9,
    failed_request: 1,
    success_rate: 90,
    total_tokens: 1000,
    avg_ttft_ms: 200,
    avg_duration_ms: 900,
    p95_ttft_ms: 400,
    p95_duration_ms: 1500,
    request_share: 83.33,
    token_share: 91,
  },
  usageQualityTimelineItemSchema: {
    time: NOW,
    request_count: 2,
    success_request: 2,
    failed_request: 0,
    success_rate: 100,
    total_tokens: 200,
    avg_ttft_ms: 150,
    avg_duration_ms: 800,
  },
  usageHotspotRequestsSchema: { label: "/v1/chat/completions", request_count: 10 },
  usageHotspotTokensSchema: { label: "/v1/chat/completions", total_tokens: 1000 },
  usageHotspotFailuresSchema: { label: "/v1/messages", failed_request: 2 },
  usageHotspotLatencySchema: { label: "/v1/messages", p95_duration_ms: 2400 },
  usageHotspotsSchema: {
    requests: [{ label: "/v1/chat/completions", request_count: 10 }],
    tokens: [{ label: "/v1/chat/completions", total_tokens: 1000 }],
    failures: [{ label: "/v1/messages", failed_request: 2 }],
    latency: [{ label: "/v1/messages", p95_duration_ms: 2400 }],
  },
  usageQualitySchema: {
    dimension: "endpoint",
    window: "today",
    since: "2026-12-24T14:28:25Z",
    until: NOW,
    refreshed_at: NOW,
    filters: { model: "", provider: "", endpoint: "" },
    summary: {
      request_count: 12,
      success_request: 11,
      failed_request: 1,
      success_rate: 91.67,
      total_tokens: 1200,
      avg_ttft_ms: 180,
      avg_duration_ms: 950,
      p95_ttft_ms: 400,
      p95_duration_ms: 1500,
      current_rpm: 2,
      current_tpm: 300,
      avg_rpm: 1.5,
      avg_tpm: 200,
      peak_rpm: 5,
      peak_tpm: 900,
      rates_sampled_at: NOW,
    },
    items: [
      {
        label: "/v1/chat/completions",
        request_count: 10,
        success_request: 9,
        failed_request: 1,
        success_rate: 90,
        total_tokens: 1000,
        avg_ttft_ms: 200,
        avg_duration_ms: 900,
        p95_ttft_ms: 400,
        p95_duration_ms: 1500,
        request_share: 83.33,
        token_share: 91,
      },
    ],
    page: 1,
    page_size: 20,
    total: 1,
    total_pages: 1,
    has_more: false,
    timeline: [
      {
        time: NOW,
        request_count: 2,
        success_request: 2,
        failed_request: 0,
        success_rate: 100,
        total_tokens: 200,
        avg_ttft_ms: 150,
        avg_duration_ms: 800,
      },
    ],
    hotspots: {
      requests: [{ label: "/v1/chat/completions", request_count: 10 }],
      tokens: [{ label: "/v1/chat/completions", total_tokens: 1000 }],
      failures: [{ label: "/v1/messages", failed_request: 2 }],
      latency: [{ label: "/v1/messages", p95_duration_ms: 2400 }],
    },
  },

  // onboarding
  onboardingStepSchema: { key: "channel", done: true },
  onboardingSchema: {
    steps: [
      { key: "channel", done: true },
      { key: "token", done: true },
      { key: "trace", done: true, first_trace_id: "trace-first" },
    ],
    completed: true,
    completed_count: 3,
    total: 3,
  },

  // traces
  traceStatsSchema: traceStats,
  traceListSchema: {
    items: [traceRow, traceRowMinimal],
    stats: traceStats,
    page: 1,
    page_size: 50,
    total: 2,
    total_pages: 1,
    refreshed_at: NOW,
  },
  filterOptionSchema: { value: "openai-primary", label: "OpenAI primary", count: 12 },
  traceFilterOptionsSchema: {
    window: "7d",
    channels: [{ value: "openai-primary", label: "OpenAI primary", count: 12 }],
    models: [{ value: "gpt-5", label: "gpt-5", count: 9 }],
    providers: [{ value: "openai", label: "openai", count: 10 }],
    harnesses: [{ value: "codex-cli", label: "Codex CLI", count: 4 }],
    observations: [
      { value: "parsed", label: "parsed", count: 8 },
      { value: "unparsed", label: "unparsed" },
    ],
  },
  recordMetaSchema: recordMeta,
  recordLayoutSchema: recordLayout,
  recordUsageSchema: recordUsage,
  recordHeaderSchema: recordHeader,
  timelineItemSchema: timelineItem,
  recordEventSchema: recordEvent,
  contentBlockSchema: contentBlock,
  toolCallSchema: toolCall,
  chatMessageSchema: chatMessage,
  requestToolSchema: requestTool,
  healthThresholdsSchema: healthThresholds,
  upstreamHealthSchema: upstreamHealth,
  traceSessionSchema: { session_id: "session-a", session_source: "responses" },
  traceDetailSchema: {
    id: "trace-routed",
    response_id: "resp_123",
    request_audit_id: "audit_resp_123",
    responses_audit: { response_id: "resp_123", request_audit_id: "audit_resp_123" },
    session: { session_id: "session-a", session_source: "responses" },
    header: recordHeader,
    events: [recordEvent],
    messages: [chatMessage],
    tools: [requestTool],
    ai_content: "here is the listing",
    ai_reasoning: "The route was chosen because the primary upstream was healthy.",
    ai_blocks: [contentBlock],
    tool_calls: [toolCall],
    upstream_calls: [{ ...traceRowMinimal, id: "trace-child" }],
    selected_upstream_health: upstreamHealth,
    performance,
    audit: traceAudit,
    resources: 2,
    project,
  },

  // sessions
  sessionListItemSchema: sessionListItem,
  sessionListSchema: {
    items: [sessionListItem],
    page: 1,
    page_size: 50,
    total: 1,
    total_pages: 1,
    refreshed_at: NOW,
  },
  sessionBreakdownSchema: { models: [countItem], endpoints: [countItem], failed_traces: 1 },
  sessionTimelineItemSchema: {
    trace_id: "trace-routed",
    time: NOW,
    model: "gpt-5",
    provider: "openai",
    endpoint: "/v1/responses",
    status_code: 200,
    duration_ms: 1200,
    ttft_ms: 120,
    total_tokens: 120,
    is_stream: false,
    error: "",
  },
  analysisRunSchema: {
    id: 7,
    trace_id: "trace-parsed",
    session_id: "session-a",
    kind: "reanalysis",
    analyzer: "xir",
    analyzer_version: "1",
    model: "gpt-5",
    input_ref: "trace-parsed",
    output: { findings: 1 },
    status: "completed",
    created_at: NOW,
  },
  analysisListSchema: {
    session_id: "session-a",
    items: [
      {
        id: 7,
        trace_id: "trace-parsed",
        session_id: "session-a",
        kind: "reanalysis",
        analyzer: "xir",
        analyzer_version: "1",
        model: "gpt-5",
        input_ref: "trace-parsed",
        output: { findings: 1 },
        status: "completed",
        created_at: NOW,
      },
    ],
    total: 1,
  },
  analysisJobSchema: {
    id: 202,
    job_type: "batch_reanalyze",
    target_type: "batch",
    target_id: "trace_filter",
    status: "queued",
    steps: [],
    request: {},
    result: {},
    last_error: "",
    attempts: 0,
    created_at: NOW,
    updated_at: NOW,
    started_at: NOW,
    finished_at: NOW,
  },
  analysisJobListSchema: {
    items: [
      {
        id: 202,
        job_type: "batch_reanalyze",
        target_type: "batch",
        target_id: "trace_filter",
        status: "queued",
        steps: [],
        request: {},
        result: {},
        last_error: "",
        attempts: 0,
        created_at: NOW,
        updated_at: NOW,
        started_at: NOW,
        finished_at: NOW,
      },
    ],
    total: 1,
  },
  sessionDetailSchema: {
    summary: sessionListItem,
    project,
    breakdown: { models: [countItem], endpoints: [countItem], failed_traces: 1 },
    timeline: [
      {
        trace_id: "trace-routed",
        time: NOW,
        model: "gpt-5",
        provider: "openai",
        endpoint: "/v1/responses",
        status_code: 200,
        duration_ms: 1200,
        ttft_ms: 120,
        total_tokens: 120,
        is_stream: false,
        error: "",
      },
    ],
    performance,
    analysis: [
      {
        id: 7,
        trace_id: "trace-parsed",
        session_id: "session-a",
        kind: "reanalysis",
        analyzer: "xir",
        analyzer_version: "1",
        model: "gpt-5",
        input_ref: "trace-parsed",
        output: { findings: 1 },
        status: "completed",
        created_at: NOW,
      },
    ],
    traces: [traceRow],
  },

  // events
  systemEventSchema: systemEvent,
  eventListSchema: {
    items: [systemEvent],
    page: 1,
    page_size: 50,
    total: 18,
    total_pages: 1,
    window: "all",
    refreshed_at: NOW,
  },
  eventSummarySchema: {
    total: 163,
    unread: 18,
    critical: 0,
    error: 16,
    warning: 2,
    last_seen_at: NOW,
    by_source: [{ label: "analyzer", count: 136 }],
    by_category: [{ label: "analysis_job_failure", count: 136 }],
    window: "all",
  },

  // about and auth
  aboutSchema: {
    generated_at: NOW,
    name: "Trajecta",
    version: "v3.3.1-2-g4e766d6",
    base_version: "v3.3.1",
    commits_since_tag: 2,
    commit: "4e766d6",
    build_date: "2026-10-16T00:00:00Z",
    branch: "main",
    go_version: "go1.26.5",
    goos: "linux",
    goarch: "amd64",
    repository: "https://github.com/kingfs/Trajecta",
    issues_url: "https://github.com/kingfs/Trajecta/issues",
    releases_url: "https://github.com/kingfs/Trajecta/releases",
    docs_url: "https://github.com/kingfs/Trajecta/tree/main/docs",
    license: "MIT",
    license_url: "https://github.com/kingfs/Trajecta/blob/main/LICENSE",
    update_check_enabled: true,
    install_id: "0123456789abcdef0123456789abcdef",
  },
  authMeSchema: { username: "operator", role: "admin", scope: "all" },
  authStatusSchema: { auth_required: true },

  // channels
  channelCapabilitiesSchema: {
    responses: false,
    chat_completions: true,
    tool_calling: true,
    embeddings: false,
    models: true,
    tokenize: false,
    messages: false,
    gemini_generate_content: false,
    endpoints: { chat_completions: "https://api.openai.example/v1" },
  },
  channelProxySchema: { enabled: false, http_proxy: "", https_proxy: "", no_proxy: "" },
  usageSummarySchema: usageSummary,
  usageTrendSchema: usageTrend,
  modelInterfacesSchema: modelInterfaces,
  channelModelProtocolSchema: { enabled: true, wire_model: "gpt-5" },
  channelModelSchema: channelModel,
  channelFailureSchema: {
    trace_id: "trace-failed",
    model: "gpt-5",
    endpoint: "/v1/responses",
    reason: "http_429",
    status_code: 429,
    recorded_at: NOW,
    error_text: "rate limited",
  },
  channelProbeRunSchema: {
    id: "probe-success",
    status: "success",
    failure_reason: "",
    retry_hint: "",
    started_at: NOW,
    completed_at: NOW,
    duration_ms: 10,
    discovered_count: 2,
    enabled_count: 2,
    endpoint: "/v1/models",
    status_code: 200,
    error_text: "",
  },
  channelSchema: channel,
  channelListSchema: { items: [channel], refreshed_at: NOW },
  channelCredentialSchema: channel.credentials[0],
  channelCredentialsSchema: { items: channel.credentials },

  // models
  modelListItemSchema: {
    model: "gpt-5",
    display_name: "gpt-5",
    provider_count: 1,
    channel_count: 1,
    enabled_channel_count: 1,
    channels: ["openai-primary"],
    summary: usageSummary,
    today: usageSummary,
    trends: [usageTrend],
  },
  modelListSchema: {
    items: [
      {
        model: "gpt-5",
        display_name: "gpt-5",
        provider_count: 1,
        channel_count: 1,
        enabled_channel_count: 1,
        channels: ["openai-primary"],
        summary: usageSummary,
        today: usageSummary,
        trends: [usageTrend],
      },
    ],
    refreshed_at: NOW,
    window: "24h",
  },
  modelFactsSchema: modelFacts,
  modelDetailSchema: {
    model: {
      model: "gpt-5",
      display_name: "gpt-5",
      provider_count: 1,
      channel_count: 1,
      enabled_channel_count: 1,
      channels: ["openai-primary"],
      summary: usageSummary,
      today: usageSummary,
    },
    trends: [usageTrend],
    channels: [channelModel],
    facts: modelFacts,
    available_channel_count: 1,
    refreshed_at: NOW,
    window: "24h",
  },
  modelSquareChannelSchema: {
    channel_id: "openai-primary",
    channel_name: "OpenAI Primary",
    channel_enabled: true,
    model_enabled: true,
    available: true,
    state: "unverified",
    source: "manual",
    provider_preset: "openai",
    api_type: "chat_completions",
    protocol_family: "openai_compatible",
    upstream_model: "gpt-5",
    interfaces: modelInterfaces,
    context_window: 400000,
    max_output_tokens: 128000,
  },
  modelSquareItemSchema: {
    model: "gpt-5",
    display_name: "gpt-5",
    available: true,
    channel_count: 1,
    available_channel_count: 1,
    protocols: ["chat_completions", "responses"],
    channels: [
      {
        channel_id: "openai-primary",
        channel_name: "OpenAI Primary",
        channel_enabled: true,
        model_enabled: true,
        available: true,
        state: "unverified",
        source: "manual",
        provider_preset: "openai",
        api_type: "chat_completions",
        protocol_family: "openai_compatible",
        upstream_model: "gpt-5",
        interfaces: modelInterfaces,
        context_window: 400000,
        max_output_tokens: 128000,
      },
    ],
    facts: modelFacts,
  },
  modelSquareSummarySchema: { models: 1, available: 1, matched: 1, channels: 1 },
  modelSquareSchema: {
    items: [
      {
        model: "gpt-5",
        display_name: "gpt-5",
        available: true,
        channel_count: 1,
        available_channel_count: 1,
        protocols: ["chat_completions", "responses"],
        channels: [
          {
            channel_id: "openai-primary",
            channel_name: "OpenAI Primary",
            channel_enabled: true,
            model_enabled: true,
            available: true,
            state: "unverified",
            source: "manual",
            provider_preset: "openai",
            api_type: "chat_completions",
            protocol_family: "openai_compatible",
            upstream_model: "gpt-5",
            interfaces: modelInterfaces,
            context_window: 400000,
            max_output_tokens: 128000,
          },
        ],
        facts: modelFacts,
      },
    ],
    summary: { models: 1, available: 1, matched: 1, channels: 1 },
    refreshed_at: NOW,
    scope: "enabled",
  },

  // findings
  findingListSchema: {
    id: "",
    items: [finding],
    total: 1,
    page: 1,
    page_size: 25,
    severity: "high",
    category: "secret_access",
  },

  // projects
  projectListItemSchema: {
    root: "/Users/dev/project",
    root_key: "a1b2c3",
    session_count: 4,
    request_count: 120,
    total_tokens: 2400000,
    first_seen: NOW,
    last_seen: NOW,
    sources: ["deepseek-harness"],
    path_count: 1,
  },
  projectListSchema: {
    items: [
      {
        root: "/Users/dev/project",
        root_key: "a1b2c3",
        session_count: 4,
        request_count: 120,
        total_tokens: 2400000,
        first_seen: NOW,
        last_seen: NOW,
        sources: ["deepseek-harness"],
        path_count: 1,
      },
    ],
    page: 1,
    page_size: 50,
    total: 1,
    total_pages: 1,
    identified_sessions: 4,
    total_sessions: 9,
    window: "all",
    refreshed_at: NOW,
  },
  projectDetectionHarnessSchema: { harness: "claude-code", declared: 12, rejected: 2 },
  projectRejectionSchema: {
    trace_id: "trace-rejected",
    session_id: "session-a",
    source: "claude-code",
    reason: "system_root",
    evidence: "Primary working directory: /",
    harness: "claude-code",
    recorded_at: NOW,
  },
  projectDetectionSchema: {
    declared: 12,
    rejected: 2,
    by_reason: [{ label: "system_root", count: 2 }],
    by_harness: [{ harness: "claude-code", declared: 12, rejected: 2 }],
    recent: [
      {
        trace_id: "trace-rejected",
        session_id: "session-a",
        source: "claude-code",
        reason: "system_root",
        evidence: "Primary working directory: /",
        harness: "claude-code",
        recorded_at: NOW,
      },
    ],
    window: "all",
    refreshed_at: NOW,
  },

  // operation audits
  operationAuditItemSchema: {
    id: "audit-1",
    occurred_at: NOW,
    source: "monitor",
    actor_user_id: 1,
    actor_username: "admin",
    actor_role: "admin",
    actor_token_id: 0,
    actor_token_prefix: "",
    action: "channel.update",
    target_type: "channel",
    target_id: "openai-primary",
    target_label: "OpenAI Primary",
    outcome: "success",
    error_code: "",
    http_method: "PATCH",
    route_pattern: "/api/channels/{id}",
    request_id: "req-audit-1",
    client_ip: "127.0.0.1",
    user_agent: "Mozilla/5.0 (Test Browser)",
    change_summary: { channel_id: "openai-primary", enabled: true },
    created_at: NOW,
  },
  operationAuditListSchema: {
    // `next_cursor` is omitempty, so a final page omits it entirely.
    items: [],
    total: 0,
    limit: 50,
    has_more: false,
    refreshed_at: NOW,
  },
};

/* --------------------------------------------------------------- the checks */

const schemaEntries = Object.entries(api).filter(
  ([name, value]) => name.endsWith("Schema") && typeof value?.safeParse === "function",
);

describe("api schemas", () => {
  it("exports at least one schema per endpoint group", () => {
    assert.ok(schemaEntries.length >= 60, `only ${schemaEntries.length} schemas exported`);
  });

  it("has a representative payload for every exported schema", () => {
    const missing = schemaEntries.map(([name]) => name).filter((name) => !(name in payloads));
    assert.deepEqual(missing, [], "a new schema needs a payload here");
  });

  for (const [name, schema] of schemaEntries) {
    it(`${name} parses a representative payload`, () => {
      const result = schema.safeParse(payloads[name]);
      if (!result.success) {
        assert.fail(`${name} rejected its payload: ${JSON.stringify(result.error.issues.slice(0, 3))}`);
      }
    });
  }
});

describe("api schemas reject a wrong type", () => {
  it("rejects a string where the backend sends a number", () => {
    assert.throws(() => api.traceListSchema.parse({ ...payloads.traceListSchema, stats: { ...traceStats, total_request: "3" } }));
  });

  it("rejects a number where the backend sends a string", () => {
    assert.throws(() => api.findingSchema.parse({ ...finding, confidence: "0.91" }));
  });

  it("rejects a string where the backend sends a boolean", () => {
    assert.throws(() => api.traceListItemSchema.parse({ ...traceRowMinimal, is_stream: "false" }));
  });

  it("rejects a missing required field", () => {
    const { status_code: _omitted, ...withoutStatus } = traceRowMinimal;
    assert.throws(() => api.traceListItemSchema.parse(withoutStatus));
  });

  it("rejects a filter-options list that is null or a wrong count type", () => {
    assert.throws(() => api.traceFilterOptionsSchema.parse({ ...payloads.traceFilterOptionsSchema, channels: null }));
    assert.throws(() =>
      api.traceFilterOptionsSchema.parse({
        ...payloads.traceFilterOptionsSchema,
        models: [{ value: "gpt-5", label: "gpt-5", count: "9" }],
      }),
    );
    assert.throws(() => api.filterOptionSchema.parse({ value: "gpt-5" }));
  });

  it("rejects a missing required operation-audit field and a non-object change summary", () => {
    const { action: _omitted, ...withoutAction } = payloads.operationAuditItemSchema;
    assert.throws(() => api.operationAuditItemSchema.parse(withoutAction));
    assert.throws(() =>
      api.operationAuditItemSchema.parse({ ...payloads.operationAuditItemSchema, change_summary: ["not", "a", "map"] }),
    );
  });

  it("rejects a wrong type nested inside a list", () => {
    assert.throws(() => api.traceDetailSchema.parse({ ...payloads.traceDetailSchema, messages: [{ ...chatMessage, content: 42 }] }));
  });

  it("rejects a wrong type on a scalar the page formats", () => {
    assert.throws(() => api.overviewSchema.parse({ ...payloads.overviewSchema, summary: { ...payloads.overviewSummarySchema, success_rate: "66.7" } }));
  });

  it("rejects a wrong step type on the onboarding checklist", () => {
    assert.throws(() =>
      api.onboardingSchema.parse({
        ...payloads.onboardingSchema,
        steps: [{ key: "channel", done: "yes" }],
      }),
    );
    assert.throws(() => api.onboardingSchema.parse({ ...payloads.onboardingSchema, completed: 3 }));
  });

  it("names the offending path in the zod issue", () => {
    const result = api.traceListSchema.safeParse({ ...payloads.traceListSchema, items: [{ ...traceRowMinimal, status_code: "200" }] });
    assert.equal(result.success, false);
    assert.deepEqual(result.error.issues[0].path, ["items", 0, "status_code"]);
  });
});

describe("api schemas stay permissive where the Go type says so", () => {
  it("accepts a nil Go slice as null on a list built with append", () => {
    assert.equal(api.traceListSchema.parse({ ...payloads.traceListSchema, items: null }).items, null);
    assert.equal(api.sessionListSchema.parse({ ...payloads.sessionListSchema, items: null }).items, null);
    assert.equal(api.sessionDetailSchema.parse({ ...payloads.sessionDetailSchema, traces: null }).traces, null);
    assert.equal(api.modelListSchema.parse({ ...payloads.modelListSchema, items: null }).items, null);
    assert.equal(api.modelDetailSchema.parse({ ...payloads.modelDetailSchema, channels: null }).channels, null);
  });

  it("accepts a nil Go slice on a parsed cassette", () => {
    const parsed = api.traceDetailSchema.parse({
      ...payloads.traceDetailSchema,
      messages: null,
      tools: null,
      ai_blocks: null,
      tool_calls: null,
    });
    assert.equal(parsed.messages, null);
    assert.equal(parsed.tool_calls, null);
  });

  it("accepts a nil Go slice where the struct has no omitempty", () => {
    assert.deepEqual(api.sessionListItemSchema.parse({ ...sessionListItem, providers: null }).providers, null);
    assert.deepEqual(api.modelListItemSchema.parse({ ...payloads.modelListItemSchema, channels: null }).channels, null);
    assert.deepEqual(api.projectListItemSchema.parse({ ...payloads.projectListItemSchema, sources: null }).sources, null);
    assert.deepEqual(api.modelSquareItemSchema.parse({ ...payloads.modelSquareItemSchema, channels: null }).channels, null);
  });

  it("accepts a row without any omitempty field", () => {
    const parsed = api.traceListItemSchema.parse(traceRowMinimal);
    assert.equal(parsed.client_harness, undefined);
    assert.equal(parsed.request_preview, undefined);
    assert.equal(parsed.audit, undefined);
    assert.equal(parsed.upstream_calls, undefined);
  });

  it("accepts a channel payload without the optional credentials list", () => {
    const { credentials: _credentials, ...legacyChannel } = payloads.channelSchema;
    const parsed = api.channelSchema.parse(legacyChannel);
    assert.equal(parsed.credentials, undefined);
    // The current payload keeps the pool, including the quota-rest fields.
    const current = api.channelSchema.parse(payloads.channelSchema);
    assert.equal(current.credentials?.length, 2);
    assert.equal(current.credentials?.[1]?.quota_rest_reason, "rate_limited");
  });

  it("accepts trend rows without the optional latency buckets", () => {
    const minimalTrend = { ...usageTrend };
    delete minimalTrend.avg_ttft_ms;
    delete minimalTrend.avg_duration_ms;
    const parsed = api.usageTrendSchema.parse(minimalTrend);
    assert.equal(parsed.avg_ttft_ms, undefined);
    assert.equal(parsed.avg_duration_ms, undefined);
  });

  it("strips unknown keys instead of rejecting them", () => {
    const parsed = api.traceListItemSchema.parse({ ...traceRowMinimal, a_field_the_backend_added_later: 1 });
    assert.equal("a_field_the_backend_added_later" in parsed, false);
  });

  it("keeps the overview's pipeline halves optional for a traffic-only read", () => {
    const { analysis: _analysis, observation: _observation, ...trafficOnly } = payloads.overviewSchema;
    const parsed = api.overviewSchema.parse(trafficOnly);
    assert.equal(parsed.analysis, undefined);
    assert.equal(parsed.observation, undefined);
  });

  it("accepts onboarding without the optional completed counters", () => {
    const { completed_count: _completedCount, total: _total, ...minimal } = payloads.onboardingSchema;
    const parsed = api.onboardingSchema.parse(minimal);
    assert.equal(parsed.steps.length, 3);
    assert.equal(parsed.completed_count, undefined);
    assert.equal(parsed.total, undefined);
  });

  it("accepts an operation-audit page with a next cursor and strips unknown keys", () => {
    const parsed = api.operationAuditListSchema.parse({
      ...payloads.operationAuditListSchema,
      items: [{ ...payloads.operationAuditItemSchema, a_field_the_backend_added_later: 1 }],
      next_cursor: "Y3Vyc29y",
      has_more: true,
    });
    assert.equal(parsed.next_cursor, "Y3Vyc29y");
    assert.equal(parsed.has_more, true);
    assert.equal("a_field_the_backend_added_later" in parsed.items[0], false);
  });
});
