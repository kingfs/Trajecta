import { z } from "./zod.ts";

/*
 * Typed API contracts for the Monitor reads.
 *
 * Every schema here mirrors one Go response struct in `internal/monitor`, field
 * for field, from the `json` tags - not from what a page happens to read today.
 * That is the point: a page migrated to TypeScript gets a compile error when it
 * reads a field the backend does not send, instead of rendering `undefined`.
 *
 * Conventions, applied uniformly:
 *
 * - `omitempty` / a Go pointer / `sql.Null*`  -> `.optional()`. Go omits those
 *   keys entirely, so a payload without them is valid.
 * - A Go slice with NO `omitempty`            -> `.nullable()`. `encoding/json`
 *   marshals a nil slice as `null`, and several handlers build their list with
 *   `append`, so an empty result really does arrive as `null`.
 * - Free-form JSON (`any`, `json.RawMessage`, `map[string]any`) -> `z.unknown()`.
 * - Timestamps are `z.string()`: `time.Time` marshals as RFC 3339 and the UI
 *   parses it with `new Date(...)`, so only the wire shape is checked.
 * - Nothing is `.strict()`. Unknown keys are stripped by default, which is what
 *   a reader of an evolving backend wants.
 *
 * Where a Go field is documented as possibly absent on older rows, or where the
 * handler can leave it zero, it is optional and the reason is noted inline.
 *
 * The shared row shapes come first because several responses embed them: a
 * trace row is also a session's trace and an overview attention entry, and a
 * project view hangs off both a trace and a session.
 */

/* ------------------------------------------------------- shared row shapes */

/** One `{ label, count }` row, shared by every breakdown in the Monitor. */
export const countItemSchema = z.object({
  label: z.string(),
  count: z.number(),
});
export type CountItem = z.infer<typeof countItemSchema>;

/** `traceAuditView`: the tally the list renders as one tag. */
export const traceAuditSchema = z.object({
  total: z.number(),
  sensitive: z.number(),
  pii: z.number(),
  credential: z.number(),
  other: z.number(),
  masked: z.number(),
  findings: z.number(),
});
export type TraceAudit = z.infer<typeof traceAuditSchema>;

/** `observationListView`: the parse state of one indexed row. */
export const traceObservationStatusSchema = z.object({
  status: z.string(),
  parser: z.string().optional(),
  parser_version: z.string().optional(),
  updated_at: z.string().optional(),
});
export type TraceObservationStatus = z.infer<typeof traceObservationStatusSchema>;

/**
 * `traceListItem`: one row of `GET /api/traces`, of the session detail's
 * `traces`, of the overview's attention lists and of `upstream_calls`.
 *
 * The harness fields are `omitempty` on purpose: a cassette recorded before the
 * classifier existed has no classification and renders exactly as before.
 * `request_preview` and `audit` are derived per response, so a trace whose
 * cassette could not be read within the budget carries neither.
 */
export const traceListItemSchema = z.object({
  id: z.string(),
  session_id: z.string().optional(),
  session_source: z.string().optional(),
  recorded_at: z.string(),
  model: z.string(),
  provider: z.string(),
  selected_upstream_id: z.string().optional(),
  selected_upstream_provider_preset: z.string().optional(),
  client_harness: z.string().optional(),
  client_harness_name: z.string().optional(),
  client_harness_version: z.string().optional(),
  client_harness_kind: z.string().optional(),
  client_harness_confidence: z.string().optional(),
  client_harness_tags: z.array(z.string()).optional(),
  operation: z.string(),
  endpoint: z.string(),
  method: z.string(),
  url: z.string(),
  status_code: z.number(),
  duration_ms: z.number(),
  ttft_ms: z.number(),
  total_tokens: z.number(),
  prompt_tokens: z.number(),
  completion_tokens: z.number(),
  cached_tokens: z.number(),
  is_stream: z.boolean(),
  error: z.string().optional(),
  request_audit_id: z.string().optional(),
  response_id: z.string().optional(),
  exchange_id: z.string().optional(),
  exchange_kind: z.string().optional(),
  exchange_role: z.string().optional(),
  parent_exchange_id: z.string().optional(),
  sequence_index: z.number().optional(),
  upstream_call_count: z.number().optional(),
  // Recursive: a child exchange is the same shape. A getter is the zod 4 way to
  // write a self-referencing object without a circular type annotation.
  get upstream_calls() {
    return z.array(traceListItemSchema).optional();
  },
  observation: traceObservationStatusSchema,
  request_preview: z.string().optional(),
  audit: traceAuditSchema.optional(),
});
export type TraceListItem = z.infer<typeof traceListItemSchema>;

/** `findingLocationView`: one place a grouped finding was proven. */
export const findingLocationSchema = z.object({
  finding_id: z.string(),
  node_id: z.string().optional(),
  node_path: z.string().optional(),
  source: z.string().optional(),
});
export type FindingLocation = z.infer<typeof findingLocationSchema>;

/**
 * `findingView`. `source` tells a persisted analyzer finding ("analyzer") from
 * an advisory XIR/detect item surfaced on the same read path, and
 * `occurrence_count`/`locations` are only set once a finding has been grouped.
 */
export const findingSchema = z.object({
  id: z.string(),
  trace_id: z.string(),
  category: z.string(),
  severity: z.string(),
  confidence: z.number(),
  title: z.string(),
  description: z.string().optional(),
  title_zh: z.string().optional(),
  description_zh: z.string().optional(),
  evidence_path: z.string(),
  evidence_excerpt: z.string().optional(),
  node_id: z.string().optional(),
  detector: z.string(),
  detector_version: z.string(),
  source: z.string().optional(),
  created_at: z.string(),
  match_hash: z.string().optional(),
  occurrence_count: z.number().optional(),
  locations: z.array(findingLocationSchema).optional(),
});
export type Finding = z.infer<typeof findingSchema>;

/**
 * `projectView`: the directory a harness declared about itself.
 *
 * `status`/`reason`/`evidence` are only set for a rejected declaration, and
 * `latest_root`/`switch_count` only when a session changed directory.
 */
export const projectSchema = z.object({
  root: z.string(),
  root_key: z.string(),
  source: z.string().optional(),
  latest_root: z.string().optional(),
  switch_count: z.number().optional(),
  multiple_roots: z.boolean().optional(),
  status: z.string().optional(),
  reason: z.string().optional(),
  evidence: z.string().optional(),
});
export type Project = z.infer<typeof projectSchema>;

/** `perfCountItem`: one row of a performance breakdown. */
export const perfCountItemSchema = z.object({
  label: z.string(),
  count: z.number(),
  total_tokens: z.number(),
  avg_duration_ms: z.number(),
  avg_ttft_ms: z.number(),
  success_rate: z.number(),
  tokens_per_sec: z.number(),
});
export type PerfCountItem = z.infer<typeof perfCountItemSchema>;

/** `upstreamPerf`: one upstream's share of an aggregate performance view. */
export const upstreamPerfSchema = z.object({
  id: z.string(),
  base_url: z.string().optional(),
  provider_preset: z.string().optional(),
  request_count: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  total_tokens: z.number(),
  avg_ttft: z.number(),
  health_state: z.string().optional(),
  error_rate: z.number().optional(),
  timeout_rate: z.number().optional(),
});
export type UpstreamPerf = z.infer<typeof upstreamPerfSchema>;

/**
 * `performanceView`: the 统计 tab of a trace, a session or an upstream.
 *
 * The single-trace fields (`status_code`, `provider_error`, ...) are `omitempty`
 * because an aggregate has no one status to report.
 */
export const performanceSchema = z.object({
  request_count: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  duration_ms: z.number(),
  ttft_ms: z.number(),
  tokens_per_sec: z.number(),
  total_tokens: z.number(),
  prompt_tokens: z.number(),
  completion_tokens: z.number(),
  cached_tokens: z.number(),
  cache_ratio: z.number(),
  status_code: z.number().optional(),
  provider_error: z.string().optional(),
  is_stream: z.boolean().optional(),
  selected_upstream_id: z.string().optional(),
  routing_policy: z.string().optional(),
  routing_fallback: z.boolean().optional(),
  upstreams: z.array(upstreamPerfSchema).optional(),
  by_model: z.array(perfCountItemSchema).optional(),
  by_endpoint: z.array(perfCountItemSchema).optional(),
});
export type Performance = z.infer<typeof performanceSchema>;

/* ------------------------------------------------------------------ overview */

/** `GET /api/overview` -> `overviewSummaryView`. */
export const overviewSummarySchema = z.object({
  request_count: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  total_tokens: z.number(),
  avg_ttft_ms: z.number(),
  avg_duration_ms: z.number(),
  p95_ttft_ms: z.number(),
  p95_duration_ms: z.number(),
  stream_count: z.number(),
  session_count: z.number(),
  // Rolling-60s rate, window average and the busiest single minute.
  current_rpm: z.number(),
  current_tpm: z.number(),
  avg_rpm: z.number(),
  avg_tpm: z.number(),
  peak_rpm: z.number(),
  peak_tpm: z.number(),
  // `time.Time` + `omitempty`: Go never omits a struct, but the key is kept
  // optional so a hand-written fixture without it still parses.
  rates_sampled_at: z.string().optional(),
});
export type OverviewSummary = z.infer<typeof overviewSummarySchema>;

/** One bucket of `overviewResponse.timeline` -> `overviewTimelineItem`. */
export const overviewTimelineItemSchema = z.object({
  time: z.string(),
  request_count: z.number(),
  failed_request: z.number(),
  total_tokens: z.number(),
  avg_ttft_ms: z.number(),
  avg_duration_ms: z.number(),
  rpm: z.number(),
  tpm: z.number(),
});
export type OverviewTimelineItem = z.infer<typeof overviewTimelineItemSchema>;

/** `overviewBreakdownView`. Built with `make(...)`, so never `null`. */
export const overviewBreakdownSchema = z.object({
  models: z.array(countItemSchema),
  providers: z.array(countItemSchema),
  endpoints: z.array(countItemSchema),
  upstreams: z.array(countItemSchema),
  routing_failure_reasons: z.array(countItemSchema),
  finding_categories: z.array(countItemSchema),
});
export type OverviewBreakdown = z.infer<typeof overviewBreakdownSchema>;

/** `routingFailureItem`, one row of the overview's routing-failure queue. */
export const routingFailureSchema = z.object({
  trace_id: z.string(),
  model: z.string(),
  endpoint: z.string(),
  recorded_at: z.string(),
  reason: z.string(),
  error_text: z.string().optional(),
  status_code: z.number(),
});
export type RoutingFailure = z.infer<typeof routingFailureSchema>;

/** `overviewAttentionView`: the four lists a human is meant to look at. */
export const overviewAttentionSchema = z.object({
  recent_failures: z.array(traceListItemSchema),
  high_risk_findings: z.array(findingSchema),
  routing_failures: z.array(routingFailureSchema),
  slow_traces: z.array(traceListItemSchema),
});
export type OverviewAttention = z.infer<typeof overviewAttentionSchema>;

/** One failed parse job behind the overview's pipeline health. */
export const overviewParseJobSchema = z.object({
  id: z.number(),
  trace_id: z.string(),
  status: z.string(),
  attempts: z.number(),
  last_error: z.string().optional(),
  created_at: z.string(),
  updated_at: z.string(),
});
export type OverviewParseJob = z.infer<typeof overviewParseJobSchema>;

/** `overviewObservationView`. */
export const overviewObservationSchema = z.object({
  total_observations: z.number(),
  parsed: z.number(),
  failed: z.number(),
  queued: z.number(),
  running: z.number(),
  unparsed: z.number(),
  recent_failures: z.array(overviewParseJobSchema),
});
export type OverviewObservation = z.infer<typeof overviewObservationSchema>;

/**
 * `GET /api/overview` -> `overviewResponse`.
 *
 * The page only asks for `sections=traffic`, but the handler always marshals
 * the whole struct, so `analysis` and `observation` are present with zero
 * values. They are optional here so a caller that narrowed the sections - or a
 * fixture that only carries the traffic half - still parses.
 */
export const overviewSchema = z.object({
  window: z.string(),
  refreshed_at: z.string(),
  summary: overviewSummarySchema,
  timeline: z.array(overviewTimelineItemSchema),
  breakdown: overviewBreakdownSchema,
  attention: overviewAttentionSchema,
  analysis: z.object({ total: z.number(), failed: z.number() }).optional(),
  observation: overviewObservationSchema.optional(),
});
export type Overview = z.infer<typeof overviewSchema>;

/* ------------------------------------------------------------ usage quality */

/** The three grouping dimensions of `GET /api/usage/{endpoints,models,providers}`. */
export const usageDimensionSchema = z.enum(["endpoint", "model", "provider"]);
export type UsageDimension = z.infer<typeof usageDimensionSchema>;

/** The echoed, trimmed query filters on every usage-quality response. */
export const usageFiltersSchema = z.object({
  model: z.string(),
  provider: z.string(),
  endpoint: z.string(),
});
export type UsageFilters = z.infer<typeof usageFiltersSchema>;

/** `usageQualitySummary`: totals and rates over the filtered window. */
export const usageQualitySummarySchema = z.object({
  request_count: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  total_tokens: z.number(),
  avg_ttft_ms: z.number(),
  avg_duration_ms: z.number(),
  p95_ttft_ms: z.number(),
  p95_duration_ms: z.number(),
  current_rpm: z.number(),
  current_tpm: z.number(),
  avg_rpm: z.number(),
  avg_tpm: z.number(),
  peak_rpm: z.number(),
  peak_tpm: z.number(),
  // `omitempty` on the Go side: absent when no request was sampled.
  rates_sampled_at: z.string().optional(),
});
export type UsageQualitySummary = z.infer<typeof usageQualitySummarySchema>;

/** One grouped row of the dimension table. */
export const usageQualityItemSchema = z.object({
  label: z.string(),
  request_count: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  total_tokens: z.number(),
  avg_ttft_ms: z.number(),
  avg_duration_ms: z.number(),
  p95_ttft_ms: z.number(),
  p95_duration_ms: z.number(),
  request_share: z.number(),
  token_share: z.number(),
});
export type UsageQualityItem = z.infer<typeof usageQualityItemSchema>;

/** One zero-filled bucket of the usage-quality timeline. */
export const usageQualityTimelineItemSchema = z.object({
  time: z.string(),
  request_count: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  total_tokens: z.number(),
  avg_ttft_ms: z.number(),
  avg_duration_ms: z.number(),
});
export type UsageQualityTimelineItem = z.infer<typeof usageQualityTimelineItemSchema>;

/** Top-5 hotspots: each list carries only its own metric and is sorted by it. */
export const usageHotspotRequestsSchema = z.object({
  label: z.string(),
  request_count: z.number(),
});
export type UsageHotspotRequests = z.infer<typeof usageHotspotRequestsSchema>;

export const usageHotspotTokensSchema = z.object({
  label: z.string(),
  total_tokens: z.number(),
});
export type UsageHotspotTokens = z.infer<typeof usageHotspotTokensSchema>;

export const usageHotspotFailuresSchema = z.object({
  label: z.string(),
  failed_request: z.number(),
});
export type UsageHotspotFailures = z.infer<typeof usageHotspotFailuresSchema>;

export const usageHotspotLatencySchema = z.object({
  label: z.string(),
  p95_duration_ms: z.number(),
});
export type UsageHotspotLatency = z.infer<typeof usageHotspotLatencySchema>;

export const usageHotspotsSchema = z.object({
  requests: z.array(usageHotspotRequestsSchema),
  tokens: z.array(usageHotspotTokensSchema),
  failures: z.array(usageHotspotFailuresSchema),
  latency: z.array(usageHotspotLatencySchema),
});
export type UsageHotspots = z.infer<typeof usageHotspotsSchema>;

/**
 * `GET /api/usage/{endpoints,models,providers}` -> one usage-quality page.
 *
 * `since` is `omitempty` and absent for `window=all`; `items` is always an
 * array (never `null`), and `timeline` is zero-filled across the analytics
 * bucket grid. `hotspots` lists are always arrays as well.
 */
export const usageQualitySchema = z.object({
  dimension: usageDimensionSchema,
  window: z.string(),
  since: z.string().optional(),
  until: z.string(),
  refreshed_at: z.string(),
  filters: usageFiltersSchema,
  summary: usageQualitySummarySchema,
  items: z.array(usageQualityItemSchema),
  page: z.number(),
  page_size: z.number(),
  total: z.number(),
  total_pages: z.number(),
  has_more: z.boolean(),
  timeline: z.array(usageQualityTimelineItemSchema),
  hotspots: usageHotspotsSchema,
});
export type UsageQuality = z.infer<typeof usageQualitySchema>;

/* --------------------------------------------------------------- onboarding */

/** One step of `GET /api/onboarding`. */
export const onboardingStepSchema = z.object({
  key: z.string(),
  done: z.boolean(),
  first_trace_id: z.string().optional(),
});
export type OnboardingStep = z.infer<typeof onboardingStepSchema>;

/**
 * `GET /api/onboarding` -> `onboardingResponse`.
 *
 * `completed` is true only when all three steps are done; `completed_count`
 * and `total` are optional so a minimal caller/fixture can omit the counters
 * (the page derives progress from the steps themselves).
 */
export const onboardingSchema = z.object({
  steps: z.array(onboardingStepSchema),
  completed: z.boolean(),
  completed_count: z.number().optional(),
  total: z.number().optional(),
});
export type Onboarding = z.infer<typeof onboardingSchema>;

/* -------------------------------------------------------------------- traces */

/** `LogStats`: the totals above the trace list. */
export const traceStatsSchema = z.object({
  total_request: z.number(),
  avg_ttft: z.number(),
  total_tokens: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  current_rpm: z.number(),
  current_tpm: z.number(),
  avg_rpm: z.number(),
  avg_tpm: z.number(),
  rates_sampled_at: z.string().optional(),
});
export type TraceStats = z.infer<typeof traceStatsSchema>;

/**
 * `GET /api/traces` -> `listResponse`.
 *
 * `items` is built with `append` on a nil slice, so an empty page arrives as
 * `null` rather than `[]`.
 */
export const traceListSchema = z.object({
  items: z.array(traceListItemSchema).nullable(),
  stats: traceStatsSchema,
  page: z.number(),
  page_size: z.number(),
  total: z.number(),
  total_pages: z.number(),
  refreshed_at: z.string(),
});
export type TraceList = z.infer<typeof traceListSchema>;

/** One selectable value of a traffic filter facet. */
export const filterOptionSchema = z.object({
  value: z.string(),
  label: z.string(),
  count: z.number().optional(),
});
export type FilterOption = z.infer<typeof filterOptionSchema>;

/**
 * `GET /api/traces/filter-options?window=...` -> the values that appeared in
 * the selected window. Every array is a real Go slice initialized before
 * encoding (so it is never null), and `count` is optional.
 */
export const traceFilterOptionsSchema = z.object({
  window: z.string(),
  channels: z.array(filterOptionSchema),
  models: z.array(filterOptionSchema),
  providers: z.array(filterOptionSchema),
  harnesses: z.array(filterOptionSchema),
  observations: z.array(filterOptionSchema),
});
export type TraceFilterOptions = z.infer<typeof traceFilterOptionsSchema>;

/** `recordfile.MetaData`: the cassette prelude's request facts. */
export const recordMetaSchema = z.object({
  request_id: z.string().optional(),
  request_audit_id: z.string().optional(),
  response_id: z.string().optional(),
  conversation_id: z.string().optional(),
  client_request_id: z.string().optional(),
  exchange_id: z.string().optional(),
  exchange_kind: z.string().optional(),
  exchange_role: z.string().optional(),
  parent_exchange_id: z.string().optional(),
  sequence_index: z.number().optional(),
  trace_id: z.string().optional(),
  time: z.string().optional(),
  model: z.string().optional(),
  provider: z.string().optional(),
  operation: z.string().optional(),
  endpoint: z.string().optional(),
  url: z.string().optional(),
  method: z.string().optional(),
  status_code: z.number().optional(),
  duration_ms: z.number().optional(),
  ttft_ms: z.number().optional(),
  client_ip: z.string().optional(),
  content_length: z.number().optional(),
  error: z.string().optional(),
  selected_upstream_id: z.string().optional(),
  selected_upstream_base_url: z.string().optional(),
  selected_upstream_provider_preset: z.string().optional(),
  routing_policy: z.string().optional(),
  routing_score: z.number().optional(),
  routing_candidate_count: z.number().optional(),
  routing_failure_reason: z.string().optional(),
  // The five columns a pre-migration row leaves empty until a re-index
  // re-derives them from the prelude (docs/MONITOR_GUIDE.md).
  route_target_id: z.string().optional(),
  channel_id: z.string().optional(),
  credential_id: z.string().optional(),
  sticky_status: z.string().optional(),
  sticky_previous_upstream_id: z.string().optional(),
  client_harness: z.string().optional(),
  client_harness_name: z.string().optional(),
  client_harness_version: z.string().optional(),
  client_harness_kind: z.string().optional(),
  client_harness_confidence: z.string().optional(),
  client_harness_tags: z.array(z.string()).optional(),
});
export type RecordMeta = z.infer<typeof recordMetaSchema>;

/** `recordfile.LayoutInfo`. */
export const recordLayoutSchema = z.object({
  req_header_len: z.number().optional(),
  req_body_len: z.number().optional(),
  res_header_len: z.number().optional(),
  res_body_len: z.number().optional(),
  is_stream: z.boolean().optional(),
});
export type RecordLayout = z.infer<typeof recordLayoutSchema>;

/** `recordfile.UsageInfo`. */
export const recordUsageSchema = z.object({
  prompt_tokens: z.number().optional(),
  completion_tokens: z.number().optional(),
  total_tokens: z.number().optional(),
  prompt_tokens_details: z.object({ cached_tokens: z.number() }).optional(),
});
export type RecordUsage = z.infer<typeof recordUsageSchema>;

/**
 * `recordHeaderView`.
 *
 * The three payload fields are declared `interface{}` in Go, so they are typed
 * here from the concrete `recordfile` structs the handler actually puts in
 * them - every field optional, because `fillHeaderFromIndex` fills a minimal
 * cassette's prelude from the index row and an old cassette may carry less.
 */
export const recordHeaderSchema = z.object({
  version: z.string(),
  meta: recordMetaSchema,
  layout: recordLayoutSchema,
  usage: recordUsageSchema.optional(),
});
export type RecordHeader = z.infer<typeof recordHeaderSchema>;

/** `timelineItemView`: the request/response tree the conversation tab draws. */
export const timelineItemSchema = z.object({
  kind: z.string(),
  label: z.string().optional(),
  summary: z.string().optional(),
  body: z.string().optional(),
  role: z.string().optional(),
  name: z.string().optional(),
  id: z.string().optional(),
  status: z.string().optional(),
  get children() {
    return z.array(timelineItemSchema).optional();
  },
});
export type TimelineItem = z.infer<typeof timelineItemSchema>;

/**
 * `recordEventView` is a `map[string]interface{}` the handler fills key by
 * key, so every key is optional. `timeline_items` is added afterwards by
 * `buildTimelineEventViews`, and `attributes` carries the routing events the
 * trace page reads (`routing.selected`, `routing.route_plan`, ...).
 */
export const recordEventSchema = z.object({
  type: z.string().optional(),
  time: z.string().optional(),
  method: z.string().optional(),
  url: z.string().optional(),
  status_code: z.number().optional(),
  is_stream: z.boolean().optional(),
  header_bytes: z.number().optional(),
  body_bytes: z.number().optional(),
  message: z.string().optional(),
  // Zod 4 requires the key to be present for `z.unknown()`; the handler only
  // adds `attributes` to the event views that actually carry routing facts.
  attributes: z.unknown().optional(),
  timeline_items: z.array(timelineItemSchema).optional(),
});
export type RecordEvent = z.infer<typeof recordEventSchema>;

/** `ContentBlock`: one non-text part of a message. */
export const contentBlockSchema = z.object({
  kind: z.string(),
  title: z.string().optional(),
  text: z.string().optional(),
  format: z.string().optional(),
  meta: z.string().optional(),
  url: z.string().optional(),
  file_id: z.string().optional(),
});
export type ContentBlock = z.infer<typeof contentBlockSchema>;

/** `ToolCall`: an OpenAI-shaped call, with `arguments` still a JSON string. */
export const toolCallSchema = z.object({
  id: z.string(),
  type: z.string(),
  function: z.object({
    name: z.string(),
    arguments: z.string(),
  }),
});
export type ToolCall = z.infer<typeof toolCallSchema>;

/** `ChatMessage`: one entry of the recorded conversation. */
export const chatMessageSchema = z.object({
  role: z.string(),
  message_type: z.string().optional(),
  content: z.string(),
  content_format: z.string().optional(),
  blocks: z.array(contentBlockSchema).optional(),
  tool_calls: z.array(toolCallSchema).optional(),
  tool_call_id: z.string().optional(),
  name: z.string().optional(),
  is_error: z.boolean().optional(),
});
export type ChatMessage = z.infer<typeof chatMessageSchema>;

/** `RequestTool`: one tool the request declared. */
export const requestToolSchema = z.object({
  source: z.string().optional(),
  type: z.string(),
  // The recorder emits the flat RequestTool shape; a raw OpenAI request (and
  // older cassettes) carries the same facts under `function`. The UI's
  // normalizeDeclaredTool accepts both, so the contract does too.
  name: z.string().optional(),
  description: z.string().optional(),
  parameters: z.union([z.string(), z.record(z.string(), z.unknown())]).optional(),
  function: z
    .object({
      name: z.string().optional(),
      description: z.string().optional(),
      parameters: z.unknown().optional(),
    })
    .optional(),
});
export type RequestTool = z.infer<typeof requestToolSchema>;

/** `healthThresholdView`: why a target is degraded or open. */
export const healthThresholdsSchema = z.object({
  ttft_degraded_ratio: z.number(),
  error_rate_degraded: z.number(),
  timeout_rate_degraded: z.number(),
  error_rate_open: z.number(),
  timeout_rate_open: z.number(),
  failure_threshold: z.number(),
  open_window: z.string(),
});
export type HealthThresholds = z.infer<typeof healthThresholdsSchema>;

/** `traceUpstreamHealthView`: the selected target's live health. */
export const upstreamHealthSchema = z.object({
  id: z.string(),
  health_state: z.string(),
  ttft_fast_ms: z.number(),
  ttft_slow_ms: z.number(),
  latency_fast_ms: z.number(),
  error_rate: z.number(),
  timeout_rate: z.number(),
  inflight: z.number(),
  last_refresh_at: z.string(),
  last_refresh_status: z.string(),
  health_thresholds: healthThresholdsSchema,
});
export type UpstreamHealth = z.infer<typeof upstreamHealthSchema>;

/** `traceSessionView`: the session a trace belongs to. */
export const traceSessionSchema = z.object({
  session_id: z.string(),
  session_source: z.string(),
});
export type TraceSession = z.infer<typeof traceSessionSchema>;

/**
 * `GET /api/traces/{id}` -> `detailResponse`.
 *
 * `messages`, `tools`, `ai_blocks` and `tool_calls` come straight from the
 * parsed cassette and are nil slices when it carried none, so they arrive as
 * `null`. `resources` is always sent (0 when nothing was indexed).
 */
export const traceDetailSchema = z.object({
  id: z.string(),
  response_id: z.string().optional(),
  request_audit_id: z.string().optional(),
  responses_audit: z
    .object({
      response_id: z.string().optional(),
      request_audit_id: z.string().optional(),
    })
    .optional(),
  session: traceSessionSchema.optional(),
  header: recordHeaderSchema,
  events: z.array(recordEventSchema),
  messages: z.array(chatMessageSchema).nullable(),
  tools: z.array(requestToolSchema).nullable(),
  ai_content: z.string(),
  ai_reasoning: z.string(),
  ai_blocks: z.array(contentBlockSchema).nullable(),
  tool_calls: z.array(toolCallSchema).nullable(),
  upstream_calls: z.array(traceListItemSchema).optional(),
  selected_upstream_health: upstreamHealthSchema.optional(),
  performance: performanceSchema,
  audit: traceAuditSchema.optional(),
  resources: z.number(),
  project: projectSchema.optional(),
});
export type TraceDetail = z.infer<typeof traceDetailSchema>;

/* ------------------------------------------------------------------ sessions */

/** `sessionListItem`: one session row, also the detail page's `summary`. */
export const sessionListItemSchema = z.object({
  session_id: z.string(),
  session_source: z.string(),
  request_count: z.number(),
  first_seen: z.string(),
  last_seen: z.string(),
  last_model: z.string(),
  // No `omitempty`: a session whose rows recorded no provider sends `null`.
  providers: z.array(z.string()).nullable(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  total_tokens: z.number(),
  avg_ttft: z.number(),
  total_duration_ms: z.number(),
  stream_count: z.number(),
  project: projectSchema.optional(),
});
export type SessionListItem = z.infer<typeof sessionListItemSchema>;

/** `GET /api/sessions` -> `sessionListResponse`. */
export const sessionListSchema = z.object({
  items: z.array(sessionListItemSchema).nullable(),
  page: z.number(),
  page_size: z.number(),
  total: z.number(),
  total_pages: z.number(),
  refreshed_at: z.string(),
});
export type SessionList = z.infer<typeof sessionListSchema>;

/** `sessionBreakdownView`. */
export const sessionBreakdownSchema = z.object({
  models: z.array(countItemSchema),
  endpoints: z.array(countItemSchema),
  failed_traces: z.number(),
});
export type SessionBreakdown = z.infer<typeof sessionBreakdownSchema>;

/** `sessionTimelineItem`: one point of a session's request timeline. */
export const sessionTimelineItemSchema = z.object({
  trace_id: z.string(),
  time: z.string(),
  model: z.string(),
  provider: z.string(),
  endpoint: z.string(),
  status_code: z.number(),
  duration_ms: z.number(),
  ttft_ms: z.number(),
  total_tokens: z.number(),
  is_stream: z.boolean(),
  error: z.string().optional(),
});
export type SessionTimelineItem = z.infer<typeof sessionTimelineItemSchema>;

/** `analysisRunView`: one stored analyzer run. `output` is free-form JSON. */
export const analysisRunSchema = z.object({
  id: z.number(),
  trace_id: z.string().optional(),
  session_id: z.string().optional(),
  kind: z.string(),
  analyzer: z.string(),
  analyzer_version: z.string(),
  model: z.string().optional(),
  input_ref: z.string(),
  output: z.unknown(),
  status: z.string(),
  created_at: z.string(),
});
export type AnalysisRun = z.infer<typeof analysisRunSchema>;

/** `GET /api/analysis` -> `analysisListResponse`. */
export const analysisListSchema = z.object({
  session_id: z.string().optional(),
  trace_id: z.string().optional(),
  items: z.array(analysisRunSchema).nullable(),
  total: z.number(),
});
export type AnalysisList = z.infer<typeof analysisListSchema>;

/** `analysisJobView`: one batch job behind the analysis queue. */
export const analysisJobSchema = z.object({
  id: z.number(),
  job_type: z.string(),
  target_type: z.string(),
  target_id: z.string(),
  status: z.string(),
  // A nil slice marshals as null; the handler appends onto it.
  steps: z.array(z.string()).nullable(),
  request: z.unknown(),
  result: z.unknown(),
  last_error: z.string().optional(),
  attempts: z.number(),
  created_at: z.string(),
  updated_at: z.string(),
  started_at: z.string().optional(),
  finished_at: z.string().optional(),
});
export type AnalysisJob = z.infer<typeof analysisJobSchema>;

/** `GET /api/analysis/jobs` -> `analysisJobListResponse`. */
export const analysisJobListSchema = z.object({
  items: z.array(analysisJobSchema).nullable(),
  total: z.number(),
});
export type AnalysisJobList = z.infer<typeof analysisJobListSchema>;

/**
 * `GET /api/sessions/{id}` -> `sessionDetailResponse`.
 *
 * `traces` is appended onto a nil slice, so a session with no indexed trace
 * sends `null`; `timeline`, `breakdown` and `analysis` are built with `make`.
 */
export const sessionDetailSchema = z.object({
  summary: sessionListItemSchema,
  project: projectSchema.optional(),
  breakdown: sessionBreakdownSchema,
  timeline: z.array(sessionTimelineItemSchema),
  performance: performanceSchema,
  analysis: z.array(analysisRunSchema),
  traces: z.array(traceListItemSchema).nullable(),
});
export type SessionDetail = z.infer<typeof sessionDetailSchema>;

/* -------------------------------------------------------------------- events */

/** `systemEventView`: one row of the event inbox. */
export const systemEventSchema = z.object({
  id: z.string(),
  fingerprint: z.string(),
  source: z.string(),
  category: z.string(),
  severity: z.string(),
  status: z.string(),
  title: z.string(),
  message: z.string(),
  // `json.RawMessage`: an object for most sources, and always one for the
  // credential-mask occurrence projection.
  details_json: z.unknown(),
  trace_id: z.string().optional(),
  matched_trace_id: z.string().optional(),
  session_id: z.string().optional(),
  job_id: z.string().optional(),
  upstream_id: z.string().optional(),
  model: z.string().optional(),
  occurrence_count: z.number(),
  first_seen_at: z.string(),
  last_seen_at: z.string(),
  created_at: z.string(),
  updated_at: z.string(),
  read_at: z.string().optional(),
  resolved_at: z.string().optional(),
});
export type SystemEvent = z.infer<typeof systemEventSchema>;

/** `GET /api/events` -> `systemEventListResponse`. */
export const eventListSchema = z.object({
  items: z.array(systemEventSchema),
  page: z.number(),
  page_size: z.number(),
  total: z.number(),
  total_pages: z.number(),
  window: z.string(),
  refreshed_at: z.string(),
});
export type EventList = z.infer<typeof eventListSchema>;

/** `GET /api/events/summary` -> `systemEventSummaryResponse`. */
export const eventSummarySchema = z.object({
  total: z.number(),
  unread: z.number(),
  critical: z.number(),
  error: z.number(),
  warning: z.number(),
  // A `*time.Time`: absent while nothing has ever been seen in the window.
  last_seen_at: z.string().optional(),
  by_source: z.array(countItemSchema),
  by_category: z.array(countItemSchema),
  window: z.string(),
});
export type EventSummary = z.infer<typeof eventSummarySchema>;

/* ------------------------------------------------------------ about and auth */

/** `GET /api/about` -> `aboutResponse`. Readable by every signed-in role. */
export const aboutSchema = z.object({
  generated_at: z.string(),
  name: z.string(),
  version: z.string(),
  base_version: z.string(),
  commits_since_tag: z.number(),
  commit: z.string(),
  build_date: z.string(),
  branch: z.string(),
  go_version: z.string(),
  goos: z.string(),
  goarch: z.string(),
  repository: z.string(),
  issues_url: z.string(),
  releases_url: z.string(),
  docs_url: z.string(),
  license: z.string(),
  license_url: z.string(),
  update_check_enabled: z.boolean(),
  // Empty when there is no database to store the deployment id in.
  install_id: z.string().optional(),
});
export type About = z.infer<typeof aboutSchema>;

/** `GET /api/auth/me` -> `meResponse`. */
export const authMeSchema = z.object({
  username: z.string(),
  role: z.string(),
  scope: z.string(),
});
export type AuthMe = z.infer<typeof authMeSchema>;

/**
 * `GET /api/auth/status`.
 *
 * The handler answers `{"auth_required": true}` - it never reports `false`, and
 * the 503 it returns when no verifier is configured carries the same flag plus
 * an `error`, which `requestJSON` turns into a thrown error before a caller can
 * read it. `error` is therefore optional.
 */
export const authStatusSchema = z.object({
  auth_required: z.boolean(),
  error: z.string().optional(),
});
export type AuthStatus = z.infer<typeof authStatusSchema>;

/* ------------------------------------------------------------------ channels */

/** `config.UpstreamCapabilitiesConfig`: every flag is a tri-state pointer. */
export const channelCapabilitiesSchema = z.object({
  responses: z.boolean().optional(),
  chat_completions: z.boolean().optional(),
  tool_calling: z.boolean().optional(),
  embeddings: z.boolean().optional(),
  models: z.boolean().optional(),
  tokenize: z.boolean().optional(),
  messages: z.boolean().optional(),
  gemini_generate_content: z.boolean().optional(),
  endpoints: z.record(z.string(), z.string()).optional(),
});
export type ChannelCapabilities = z.infer<typeof channelCapabilitiesSchema>;

/** `netproxy.Settings`: the channel-level outbound proxy override. */
export const channelProxySchema = z.object({
  enabled: z.boolean(),
  http_proxy: z.string(),
  https_proxy: z.string(),
  no_proxy: z.string(),
});
export type ChannelProxy = z.infer<typeof channelProxySchema>;

/** `usageSummaryView`: the request/token totals of a window. */
export const usageSummarySchema = z.object({
  request_count: z.number(),
  success_request: z.number(),
  failed_request: z.number(),
  success_rate: z.number(),
  missing_usage_request: z.number(),
  total_tokens: z.number(),
  prompt_tokens: z.number(),
  completion_tokens: z.number(),
  cached_tokens: z.number(),
  avg_ttft: z.number(),
  avg_duration_ms: z.number(),
  last_seen: z.string().optional(),
  current_rpm: z.number(),
  current_tpm: z.number(),
  avg_rpm: z.number(),
  avg_tpm: z.number(),
  rates_sampled_at: z.string().optional(),
});
export type UsageSummary = z.infer<typeof usageSummarySchema>;

/** `usageTrendView`: one bucket of a usage trend series. */
export const usageTrendSchema = z.object({
  time: z.string(),
  request_count: z.number(),
  failed_request: z.number(),
  missing_usage_request: z.number(),
  total_tokens: z.number(),
  model_count: z.number(),
  rpm: z.number(),
  tpm: z.number(),
  // Optional latency buckets: older payloads and zero-traffic buckets omit
  // them, and the chart reads a missing value as 0.
  avg_ttft_ms: z.number().optional(),
  avg_duration_ms: z.number().optional(),
});
export type UsageTrend = z.infer<typeof usageTrendSchema>;

/** `channel.ModelInterfaces`: the effective API surface of one model. */
export const modelInterfacesSchema = z.object({
  chat_completions: z.boolean(),
  native_responses: z.boolean(),
  responses_via_chat: z.boolean(),
  messages: z.boolean(),
  generate_content: z.boolean(),
});
export type ModelInterfaces = z.infer<typeof modelInterfacesSchema>;

/** `channelModelProtocol`: one wire-protocol override of a channel model. */
export const channelModelProtocolSchema = z.object({
  enabled: z.boolean(),
  wire_model: z.string().optional(),
});
export type ChannelModelProtocol = z.infer<typeof channelModelProtocolSchema>;

/**
 * `modelChannelItem`: one model on one channel. Used by a channel's
 * `models_usage` and by the model detail page's `channels`.
 *
 * The `supports_*` columns are tri-state, so they are absent (not `false`) when
 * the model has no declared value and falls back to the channel.
 */
export const channelModelSchema = z.object({
  channel_id: z.string(),
  channel_name: z.string().optional(),
  model: z.string(),
  display_name: z.string().optional(),
  enabled: z.boolean(),
  channel_enabled: z.boolean(),
  available: z.boolean(),
  state: z.string(),
  routable: z.boolean(),
  source: z.string(),
  supports_responses: z.boolean().optional(),
  supports_chat_completions: z.boolean().optional(),
  supports_embeddings: z.boolean().optional(),
  supports_image: z.boolean().optional(),
  interfaces: modelInterfacesSchema,
  context_window: z.number().optional(),
  max_output_tokens: z.number().optional(),
  compact_history_item_threshold: z.number().optional(),
  upstream_model: z.string().optional(),
  protocols: z.record(z.string(), channelModelProtocolSchema).optional(),
  profile_source: z.string().optional(),
  profile_adoption_status: z.string().optional(),
  input_modalities: z.array(z.string()).optional(),
  output_modalities: z.array(z.string()).optional(),
  summary: usageSummarySchema,
});
export type ChannelModel = z.infer<typeof channelModelSchema>;

/** `upstreamFailureItem`: one recent failed request against a channel. */
export const channelFailureSchema = z.object({
  trace_id: z.string(),
  model: z.string(),
  endpoint: z.string(),
  reason: z.string(),
  status_code: z.number(),
  recorded_at: z.string(),
  error_text: z.string().optional(),
});
export type ChannelFailure = z.infer<typeof channelFailureSchema>;

/** `channelProbeRunItem`: one model-discovery run. */
export const channelProbeRunSchema = z.object({
  id: z.string(),
  status: z.string(),
  failure_reason: z.string().optional(),
  retry_hint: z.string().optional(),
  started_at: z.string(),
  completed_at: z.string().optional(),
  duration_ms: z.number(),
  discovered_count: z.number(),
  enabled_count: z.number(),
  endpoint: z.string().optional(),
  status_code: z.number().optional(),
  error_text: z.string().optional(),
});
export type ChannelProbeRun = z.infer<typeof channelProbeRunSchema>;

/**
 * `channelCredentialItem`: one API key of a channel's key pool.
 *
 * The primary key is synthesized with `id: "default"`, `primary: true` and
 * `position: 0`, so it always sorts first. The remaining rows are stored extra
 * keys ordered by `position` (1..N). `state` is the router's live view of the
 * key; `quota_rest_until`/`quota_rest_reason` only accompany `quota_rested`.
 * Only the masked `api_key_hint` is ever sent.
 */
export const channelCredentialSchema = z.object({
  id: z.string(),
  name: z.string(),
  api_key_hint: z.string(),
  enabled: z.boolean(),
  position: z.number(),
  primary: z.boolean(),
  state: z.string(),
  quota_rest_until: z.string().optional(),
  quota_rest_reason: z.string().optional(),
});
export type ChannelCredential = z.infer<typeof channelCredentialSchema>;

/**
 * `channelCredentialsResponse`: `GET /api/channels/{id}/credentials`.
 *
 * The handler always builds the list with the primary key first, so `items` is
 * an array rather than a nullable slice.
 */
export const channelCredentialsSchema = z.object({
  items: z.array(channelCredentialSchema),
});
export type ChannelCredentials = z.infer<typeof channelCredentialsSchema>;

/**
 * `channelItem`: `GET /api/channels/{id}` (bare) and one row of
 * `GET /api/channels`.
 *
 * `capabilities` and `summary` are value structs tagged `omitempty`; Go does
 * not omit a struct, but they are optional here so a payload assembled by hand
 * still parses. `proxy` has no `omitempty` at all and is always present.
 *
 * `credentials` is `omitempty` on the channel item, so older payloads and the
 * config-only list may omit it; readers fall back to the channel's
 * `api_key_hint` as the primary key.
 */
export const channelSchema = z.object({
  id: z.string(),
  name: z.string(),
  description: z.string().optional(),
  source: z.string(),
  base_url: z.string(),
  provider_preset: z.string(),
  plan: z.string().optional(),
  api_type: z.string(),
  mode: z.string(),
  capabilities: channelCapabilitiesSchema.optional(),
  endpoints: z.record(z.string(), z.string()).optional(),
  coding_plan: z.boolean().optional(),
  plan_name: z.string().optional(),
  plan_name_zh: z.string().optional(),
  plugin_enabled: z.boolean(),
  protocol_family: z.string(),
  routing_profile: z.string(),
  api_version: z.string().optional(),
  deployment: z.string().optional(),
  project: z.string().optional(),
  location: z.string().optional(),
  model_resource: z.string().optional(),
  api_key_hint: z.string().optional(),
  credentials: z.array(channelCredentialSchema).optional(),
  secret_storage_mode: z.string(),
  headers: z.record(z.string(), z.string()).optional(),
  proxy: channelProxySchema,
  enabled: z.boolean(),
  priority: z.number(),
  weight: z.number(),
  capacity_hint: z.number(),
  model_discovery: z.string(),
  model_count: z.number(),
  enabled_model_count: z.number(),
  created_at: z.string(),
  updated_at: z.string(),
  last_probe_at: z.string().optional(),
  last_probe_status: z.string().optional(),
  last_probe_error: z.string().optional(),
  summary: usageSummarySchema.optional(),
  trends: z.array(usageTrendSchema).optional(),
  models_usage: z.array(channelModelSchema).optional(),
  interfaces: z.array(z.string()).optional(),
  recent_failures: z.array(channelFailureSchema).optional(),
  recent_probe_runs: z.array(channelProbeRunSchema).optional(),
});
export type Channel = z.infer<typeof channelSchema>;

/** `GET /api/channels` -> `channelListResponse`. */
export const channelListSchema = z.object({
  items: z.array(channelSchema),
  refreshed_at: z.string(),
});
export type ChannelList = z.infer<typeof channelListSchema>;

/* -------------------------------------------------------------------- models */

/** `modelItem`: one model of the traffic-facing usage list. */
export const modelListItemSchema = z.object({
  model: z.string(),
  display_name: z.string().optional(),
  provider_count: z.number(),
  channel_count: z.number(),
  enabled_channel_count: z.number(),
  // Straight from the store: nil when no channel declares the model.
  channels: z.array(z.string()).nullable(),
  summary: usageSummarySchema,
  today: usageSummarySchema,
  trends: z.array(usageTrendSchema).optional(),
});
export type ModelListItem = z.infer<typeof modelListItemSchema>;

/**
 * `GET /api/models` -> `modelListResponse`. Only models with recorded requests
 * appear, and `items` is appended onto a nil slice.
 */
export const modelListSchema = z.object({
  items: z.array(modelListItemSchema).nullable(),
  refreshed_at: z.string(),
  window: z.string(),
});
export type ModelList = z.infer<typeof modelListSchema>;

/**
 * `modelinfo.Facts`: the Argus record behind a model card. Absent entirely when
 * the channel model name resolves to no catalogue record.
 */
export const modelFactsSchema = z.object({
  query: z.string(),
  matched: z.boolean(),
  id: z.string().optional(),
  name: z.string().optional(),
  provider: z.string().optional(),
  developer: z.string().optional(),
  family: z.string().optional(),
  series: z.string().optional(),
  summary: z.string().optional(),
  description: z.string().optional(),
  description_cn: z.string().optional(),
  official_url: z.string().optional(),
  model_card_url: z.string().optional(),
  context_length: z.number().optional(),
  max_output: z.number().optional(),
  capabilities: z.array(z.string()).optional(),
  tags: z.array(z.string()).optional(),
  aliases: z.array(z.string()).optional(),
});
export type ModelFacts = z.infer<typeof modelFactsSchema>;

/** `GET /api/models/{model}` -> `modelDetailResponse`. */
export const modelDetailSchema = z.object({
  model: modelListItemSchema,
  trends: z.array(usageTrendSchema),
  // Appended onto a nil slice: a model with no channel sends `null`.
  channels: z.array(channelModelSchema).nullable(),
  facts: modelFactsSchema.optional(),
  available_channel_count: z.number(),
  refreshed_at: z.string(),
  window: z.string(),
});
export type ModelDetail = z.infer<typeof modelDetailSchema>;

/** `modelSquareChannel`: one channel that declares a square model. */
export const modelSquareChannelSchema = z.object({
  channel_id: z.string(),
  channel_name: z.string().optional(),
  channel_enabled: z.boolean(),
  model_enabled: z.boolean(),
  available: z.boolean(),
  state: z.string().optional(),
  source: z.string().optional(),
  provider_preset: z.string().optional(),
  api_type: z.string().optional(),
  protocol_family: z.string().optional(),
  upstream_model: z.string().optional(),
  interfaces: modelInterfacesSchema,
  context_window: z.number().optional(),
  max_output_tokens: z.number().optional(),
});
export type ModelSquareChannel = z.infer<typeof modelSquareChannelSchema>;

/** `modelSquareItem`: one card of the model square. */
export const modelSquareItemSchema = z.object({
  model: z.string(),
  display_name: z.string().optional(),
  available: z.boolean(),
  channel_count: z.number(),
  available_channel_count: z.number(),
  protocols: z.array(z.string()).optional(),
  // Appended per declared channel row, so `null` only for a model with none.
  channels: z.array(modelSquareChannelSchema).nullable(),
  facts: modelFactsSchema.optional(),
});
export type ModelSquareItem = z.infer<typeof modelSquareItemSchema>;

/** `modelSquareSummary`: the headline counts above the square. */
export const modelSquareSummarySchema = z.object({
  models: z.number(),
  available: z.number(),
  matched: z.number(),
  channels: z.number(),
});
export type ModelSquareSummary = z.infer<typeof modelSquareSummarySchema>;

/** `GET /api/model-square` -> `modelSquareResponse`. */
export const modelSquareSchema = z.object({
  items: z.array(modelSquareItemSchema),
  summary: modelSquareSummarySchema,
  refreshed_at: z.string(),
  scope: z.string(),
});
export type ModelSquare = z.infer<typeof modelSquareSchema>;

/* ------------------------------------------------------------------ findings */

/**
 * `GET /api/findings` -> `findingListResponse`. `id` is the struct's own id
 * field and is always sent (empty for the cross-trace list); the paging fields
 * are `omitempty`, so a caller that does not page may not see them.
 */
export const findingListSchema = z.object({
  id: z.string(),
  items: z.array(findingSchema),
  total: z.number(),
  page: z.number().optional(),
  page_size: z.number().optional(),
  severity: z.string().optional(),
  category: z.string().optional(),
});
export type FindingList = z.infer<typeof findingListSchema>;

/* ------------------------------------------------------------------ projects */

/** `projectListItem`: one declared root with the sessions attributed to it. */
export const projectListItemSchema = z.object({
  root: z.string(),
  root_key: z.string(),
  session_count: z.number(),
  request_count: z.number(),
  total_tokens: z.number(),
  first_seen: z.string(),
  last_seen: z.string(),
  // No `omitempty`: a project whose traces named no harness source sends `null`.
  sources: z.array(z.string()).nullable(),
  path_count: z.number(),
});
export type ProjectListItem = z.infer<typeof projectListItemSchema>;

/** `GET /api/projects` -> `projectListResponse`. */
export const projectListSchema = z.object({
  items: z.array(projectListItemSchema),
  page: z.number(),
  page_size: z.number(),
  total: z.number(),
  total_pages: z.number(),
  identified_sessions: z.number(),
  total_sessions: z.number(),
  window: z.string(),
  refreshed_at: z.string(),
});
export type ProjectList = z.infer<typeof projectListSchema>;

/** `projectDetectionHarness`: declared vs rejected, per client harness. */
export const projectDetectionHarnessSchema = z.object({
  harness: z.string(),
  declared: z.number(),
  rejected: z.number(),
});
export type ProjectDetectionHarness = z.infer<typeof projectDetectionHarnessSchema>;

/** `projectRejectionView`: one declaration block that produced no usable root. */
export const projectRejectionSchema = z.object({
  trace_id: z.string(),
  session_id: z.string().optional(),
  source: z.string().optional(),
  reason: z.string(),
  evidence: z.string().optional(),
  harness: z.string().optional(),
  recorded_at: z.string(),
});
export type ProjectRejection = z.infer<typeof projectRejectionSchema>;

/** `GET /api/projects/detection` -> `projectDetectionResponse`. */
export const projectDetectionSchema = z.object({
  declared: z.number(),
  rejected: z.number(),
  by_reason: z.array(countItemSchema),
  by_harness: z.array(projectDetectionHarnessSchema),
  recent: z.array(projectRejectionSchema),
  window: z.string(),
  refreshed_at: z.string(),
});
export type ProjectDetection = z.infer<typeof projectDetectionSchema>;

/* ---------------------------------------------------------- operation audits */

/** `operationAuditItem`: one row of the append-only management-operation audit log. */
export const operationAuditItemSchema = z.object({
  id: z.string(),
  occurred_at: z.string(),
  source: z.string(),
  actor_user_id: z.number(),
  actor_username: z.string(),
  actor_role: z.string(),
  actor_token_id: z.number(),
  actor_token_prefix: z.string(),
  action: z.string(),
  target_type: z.string(),
  target_id: z.string(),
  target_label: z.string(),
  outcome: z.string(),
  error_code: z.string(),
  http_method: z.string(),
  route_pattern: z.string(),
  request_id: z.string(),
  client_ip: z.string(),
  user_agent: z.string(),
  change_summary: z.record(z.string(), z.unknown()),
  created_at: z.string(),
});
export type OperationAuditItem = z.infer<typeof operationAuditItemSchema>;

/**
 * `GET /api/operation-audits` -> `operationAuditListResponse`. `items` is built
 * with `make`, so an empty page arrives as `[]`, not `null`; `next_cursor` is
 * `omitempty` and only present when `has_more` is true.
 */
export const operationAuditListSchema = z.object({
  items: z.array(operationAuditItemSchema),
  total: z.number(),
  limit: z.number(),
  next_cursor: z.string().optional(),
  has_more: z.boolean(),
  refreshed_at: z.string(),
});
export type OperationAuditList = z.infer<typeof operationAuditListSchema>;
