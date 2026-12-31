# 语义解析、Observation IR 与审计

## 目标与边界

Trajecta 的观测层把记录下来的原始 HTTP 交换解析成语义结构，用于协议展示、审计和长期行为分析。它围绕三类事实工作：

- `.http` cassette 中保存的原始 HTTP request/response bytes 是唯一原始证据。
- Observation IR（`pkg/observe`）是解析后的中间表示，可由 cassette 重算。
- Findings 由确定性检测器基于 Observation IR 产生，检测器不直接读写 cassette。

边界：解析在录制后异步进行，不在转发热路径上。默认解析后自动运行已启用的 observation 检测器（`analysis.auto_scan_findings: true`）；显式 scan/reanalyze 可重算。请求协议转换是独立的转发功能，见 [协议转换](./PROTOCOL_CONVERSION.md)。

## 解析管道

`.http cassette → XIR 解析/Observation 投影 → SaveObservationAndDerived（observation + 资源 + 项目，单事务） → observation 检测器 → SaveFindings`。`analysis.parser_engine` 仅支持 `xir`（默认）；无 XIR codec 的客户端入口交换在内部回退 observe。旧 `observe` 可选回退值已移除（不再支持），旧配置加载时直接报错。

- recorder/finalize、历史回填 planner、资源/项目 backfill、导入与 `trajecta analyze scan-cassettes` 通过写 `parse_jobs` 账本入队；解析经持久事件流 `cassette.recorded.fresh`（新流量）与 `cassette.recorded.backfill`（历史）投递给 `observeworker.Parser.HandleTrace`（消费组 `parse-workers`），不再是 work-queue topic。`app_settings.analysis.queue` 只保留解析最大尝试数与历史回填节奏/范围，热应用不需重启；配置与消息流程见 [异步消息与任务队列](./NATS_QUEUE.md)。
- worker 从账本读取行并用 `StartParseJob` 原子开始一次投递（`attempts+1`）；完成/失败/释放都按 `attempts` 令牌校验，避免陈旧投递覆盖新状态。没有数据库租约或 reclaim：未 ack 的事件由 JetStream 在 `AckWait` 后重投，执行期间由 `InProgress` 心跳保活；解析失败按 `parse_max_attempts` 重试，达到上限后记为 `failed`。`memory` 后端不持久、`AckWait` 不生效且不重放订阅前的事件，仅用于单进程/测试或明确接受尽力投递的部署。
- 历史回填按终结水位遍历：只越过本代起点之后已达终态的 trace，失败按最大尝试数重试或显式 `failed`；默认只覆盖会声明项目目录的 harness，不因缺少项目行反复扫描无声明流量；scope 变更或旧格式游标升级会重置游标并重扫。
- `SaveObservationAndDerived` 把 observation 摘要、资源、项目两个派生索引与 `parse_jobs` 终态放在同一个事务里提交（reanalysis 经 `PersistObservationAndDerived` 复用同一原子写；rescan 不写 observation/`parse_jobs`），不存 semantic_nodes 树；详情从 cassette 重解析。findings 不在这笔事务里：自动检测或 `SaveFindings` 失败时 observation 仍保留，任务标为 `parse_jobs.status=degraded` 并写一条 `system_events`（`source=parse_worker`、`category=analysis`、fingerprint `parse:findings_failed:<trace_id>`），不重新排队；之后任何成功的 `SaveFindings`（例如人工重分析）会在同一事务内把该 trace 的 degraded 恢复为 parsed，但不推进 `parse_jobs.updated_at`（避免把旧代 degraded 当作本代已归因的终态）。
- 实现入口：`internal/observeworker/worker.go`、`internal/observeworker/backfill.go`、`internal/store/analysis_queue.go`、`internal/jobqueue`、`internal/queue`、`internal/queue/nats`、`internal/queue/memory`、`internal/queue/factory`、`internal/detector`、`internal/reanalysis`。

## Observation IR 顶层结构

以 `pkg/observe/ir.go` 为准（字段名与 JSON tag 原样）：

```go
type TraceObservation struct {
	TraceID          string         `json:"trace_id"`
	Provider         string         `json:"provider"`
	Operation        string         `json:"operation"`
	Endpoint         string         `json:"endpoint"`
	Model            string         `json:"model"`
	ExchangeKind     string         `json:"exchange_kind,omitempty"`
	ExchangeRole     string         `json:"exchange_role,omitempty"`
	ParentExchangeID string         `json:"parent_exchange_id,omitempty"`
	SequenceIndex    int            `json:"sequence_index,omitempty"`
	RequestAuditID   string         `json:"request_audit_id,omitempty"`
	ResponseID       string         `json:"response_id,omitempty"`
	Parser           string         `json:"parser"`
	ParserVersion    string         `json:"parser_version"`
	Status           ParseStatus    `json:"status"`
	Warnings         []ParseWarning `json:"warnings,omitempty"`

	Request  ObservationRequest  `json:"request"`
	Response ObservationResponse `json:"response"`
	Stream   ObservationStream   `json:"stream,omitempty"`
	Tools    ObservationTools    `json:"tools,omitempty"`
	Usage    ObservationUsage    `json:"usage,omitempty"`
	Timings  ObservationTimings  `json:"timings,omitempty"`
	Safety   ObservationSafety   `json:"safety,omitempty"`
	Findings []Finding           `json:"findings,omitempty"`
	RawRefs  RawReferences       `json:"raw_refs,omitempty"`
}

type ObservationSafety struct {
	Blocked bool `json:"blocked,omitempty"`
	Refused bool `json:"refused,omitempty"`
}

type ObservationUsage struct {
	InputTokens         int `json:"input_tokens,omitempty"`
	OutputTokens        int `json:"output_tokens,omitempty"`
	TotalTokens         int `json:"total_tokens,omitempty"`
	ReasoningTokens     int `json:"reasoning_tokens,omitempty"`
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
	CacheReadTokens     int `json:"cache_read_tokens,omitempty"`
}

type ObservationTimings struct {
	StartedAt    time.Time `json:"started_at,omitempty"`
	CompletedAt  time.Time `json:"completed_at,omitempty"`
	DurationMs   int64     `json:"duration_ms,omitempty"`
	TTFTMs       int64     `json:"ttft_ms,omitempty"`
	TokensPerSec float64   `json:"tokens_per_sec,omitempty"`
}

type RawReferences struct {
	CassettePath  string `json:"cassette_path,omitempty"`
	RequestStart  int64  `json:"request_start,omitempty"`
	RequestEnd    int64  `json:"request_end,omitempty"`
	ResponseStart int64  `json:"response_start,omitempty"`
	ResponseEnd   int64  `json:"response_end,omitempty"`
}

type ObservationRequest struct {
	Instructions []SemanticNode `json:"instructions,omitempty"`
	Messages     []SemanticNode `json:"messages,omitempty"`
	Inputs       []SemanticNode `json:"inputs,omitempty"`
	Tools        []SemanticNode `json:"tools,omitempty"`
	Config       map[string]any `json:"config,omitempty"`
	Nodes        []SemanticNode `json:"nodes,omitempty"`
}

type ObservationResponse struct {
	Outputs     []SemanticNode `json:"outputs,omitempty"`
	Candidates  []SemanticNode `json:"candidates,omitempty"`
	ToolCalls   []SemanticNode `json:"tool_calls,omitempty"`
	ToolResults []SemanticNode `json:"tool_results,omitempty"`
	Reasoning   []SemanticNode `json:"reasoning,omitempty"`
	Refusals    []SemanticNode `json:"refusals,omitempty"`
	Safety      []SemanticNode `json:"safety,omitempty"`
	Errors      []SemanticNode `json:"errors,omitempty"`
	Nodes       []SemanticNode `json:"nodes,omitempty"`
}

type ObservationStream struct {
	Events               []StreamEvent  `json:"events,omitempty"`
	AccumulatedText      string         `json:"accumulated_text,omitempty"`
	AccumulatedReasoning string         `json:"accumulated_reasoning,omitempty"`
	AccumulatedToolCalls []SemanticNode `json:"accumulated_tool_calls,omitempty"`
	Errors               []SemanticNode `json:"errors,omitempty"`
}
```

## SemanticNode 与 NormalizedType

```go
type SemanticNode struct {
	ID             string          `json:"id"`
	ProviderType   string          `json:"provider_type"`
	NormalizedType NormalizedType  `json:"normalized_type"`
	Role           string          `json:"role,omitempty"`
	Path           string          `json:"path"`
	Index          int             `json:"index,omitempty"`
	Text           string          `json:"text,omitempty"`
	JSON           json.RawMessage `json:"json,omitempty"`
	Raw            json.RawMessage `json:"raw,omitempty"`
	Metadata       map[string]any  `json:"metadata,omitempty"`
	ParentID       string          `json:"parent_id,omitempty"`
	Children       []SemanticNode  `json:"children,omitempty"`
}
```

- `ProviderType` 保留 provider 原生类型（`function_call`、`tool_use`、`functionCall` 等）。
- `Path` 是原始 JSON path（如 `$.output[2].arguments`）；`Raw` 是原始 JSON 节点，`JSON` 是规范化节点。
- `ID` 由 `StableNodeID(section, path, providerType, index)` 生成（sha1 前 16 位 hex，前缀 `node_`），同一 cassette 可稳定重算。
- `EvidencePath(traceID, node)` 生成 `trace#<traceID>#node#<id>#path#<path>` 形式的证据路径。

`NormalizedType` 常量集合（`ir.go`）：

```text
instruction  message  text  reasoning  refusal
tool_declaration  tool_call  tool_call_delta  tool_result
server_tool_call  server_tool_result
code  code_result  file  image  citation  safety  usage  error  unknown
```

工具声明、调用与结果汇总在 `ObservationTools`；`ToolOwner` 取值为 `model_requested`、`client_executed`、`provider_executed`、`unknown`。

节点树与扁平表可互转：`FlattenNodes` 生成 `FlatSemanticNode{Node, ParentID, Depth}`，`RebuildNodeTree` 按 `Index`（同 index 按 ID）排序还原。

## 各协议族解析要点

Registry 默认顺序是 entry → openai → anthropic → gemini，取第一个 `CanParse` 为真的 parser；四个 parser 版本都是 `0.1.0`。

没有任何 parser 命中时，`observe.Registry.Parse` 返回 `observe.NoParserError`（满足 `errors.Is(err, observe.ErrNoParser)`），`observeworker.ReparseTrace` 不把它当成解析失败，而是落库一条 `Status = unsupported` 的 observation 并附带 `no_parser` warning：这类 exchange（例如没有 parser 的 `/v1/embeddings`）本身是合法流量，记成 `failed` 会让 parse job 永久失败、后续每次对该 trace 的重分析都重复失败。Monitor 的 observation 状态过滤在 `parsed`/`failed`/`queued`/`running` 之外也接受 `unsupported`。

### Entry / 客户端可见交换

`NewEntryParser` 在 `input.ExchangeKind == "entry"` 或 prelude `input.Header.Meta.ExchangeKind == "entry"` 时命中。它记录入口侧原始节点（`client_request`、`client_response`、`client_response_stream`，`NormalizedType=unknown`）；Responses SSE 走 Responses 流式解析。模型、operation、status、usage 与 exchange 元数据来自 cassette prelude 和请求体。

### OpenAI Chat Completions / Responses / Models

`openAIParser` 命中条件：operation 为 `chat.completions`、`responses` 或 `models`，且 provider 为 OpenAI 兼容（`openai_compatible`、`azure_openai`、`vllm`）或 `unknown`/空。

- Chat：请求 `messages[]`、`tools[]` 等；响应 `choices[].message`、`tool_calls`、`finish_reason`；流式处理 `delta.content`、`delta.reasoning_content`/`delta.reasoning`、`delta.tool_calls` 与最终 usage chunk。
- Responses：请求 `input`/`instructions`；响应与流式事件覆盖 `message`、`reasoning`、`function_call`、`custom_tool_call`、`local_shell_call`、`apply_patch`、`web_search_call`、`file_search_call`、`computer_call`、`code_interpreter_call`、`mcp_call`，以及 `function_call_output`、`custom_tool_call_output`、`mcp_call_output`、`web_search_call_output`、`file_search_call_output`、`computer_call_output`、`code_interpreter_call_output`；`refusal` 与 `error` 也单独归一。`local_shell_call` 与 `apply_patch` 目前没有对应的 `*_output` 映射，未知 item 保留为 `unknown`。
- 归一映射见 `normalizedResponsesType` 与 `normalizedContentType`：`input_text`/`output_text`/`text`→`text`，`input_image`/`image_url`→`image`，`input_file`/`file`→`file`，`reasoning`/`summary_text`/`reasoning_text`→`reasoning`，`refusal`→`refusal`。
- Chat `finish_reason` 只在取值 `content_filter` 时才额外生成一个 `ProviderType=finish_reason`、`NormalizedType=safety` 的节点并置 `Safety.Blocked`（流式与非流式各一处分支，见 `pkg/observe/openai.go`）；其它取值不生成 safety 节点：非流式写进 choice 节点的 `Metadata["finish_reason"]`，流式只用于判定流终止。

### Anthropic Messages

`anthropicParser` 命中 provider `anthropic`、operation `messages`，或 endpoint `/v1/messages`、`/v1/messages/count_tokens`。

- 顶层 `system` 映射为 `instruction`；`messages[].content` 同时支持 string 与 content block array。
- Content block 归一（`normalizedAnthropicType`）：`text`→`text`，`thinking`/`redacted_thinking`→`reasoning`，`tool_use`→`tool_call`，`tool_result`→`tool_result`，`server_tool_use`→`server_tool_call`，`web_search_tool_result`/`web_fetch_tool_result`/`code_execution_tool_result`/`bash_code_execution_tool_result`/`text_editor_code_execution_tool_result`/`tool_search_tool_result`→`server_tool_result`，`image`→`image`，`document`→`file`，`web_search_result`/`citation`→`citation`，`*_error`/`error`→`error`。
- 流式事件：只有 `content_block_start`、`content_block_delta`、`message_delta`、`error` 有处理分支；`message_start`、`content_block_stop`、`message_stop` 等其它事件仍会作为 `StreamEvent` 追加，但归一类型为 `unknown`。`content_block_delta` 识别 `text_delta`→`text`、`thinking_delta`→`reasoning`、`input_json_delta`→`tool_call_delta`，其它 delta 类型落入 `unknown`。

### Google Gemini / Vertex

`geminiParser` 命中 provider `google_genai`/`vertex_native`、operation `generate_content`，或 endpoint 含 `generateContent`；Vertex 复用同一 parser。

- `Part` 类型识别顺序为 `text`、`inlineData`、`fileData`、`functionCall`、`functionResponse`、`executableCode`、`codeExecutionResult`、`toolCall`、`toolResponse`，以及布尔 `thought`；无可识别键时为 `part`/`unknown`。
- 归一：`thought`→`reasoning`，`inlineData`→`image`，`fileData`→`file`，`functionCall`→`tool_call`，`functionResponse`→`tool_result`，`executableCode`→`code`，`codeExecutionResult`→`code_result`，`toolCall`→`server_tool_call`，`toolResponse`→`server_tool_result`。
- `safetyRatings`、`promptFeedback` 收成 `safety` 节点；`candidates[].finishReason` 被记录并参与 safety 汇总。
- 同一份字节的另外两个读取端（解析/记录用的 `pkg/llm`，以及 Monitor 的装饰视图）按同一规则区分 `Part` 种类：`thought: true` 进 reasoning（解析结果里是 `thinking` 内容、cassette 里是 `llm.reasoning.delta`），`functionCall` 进 tool call（解析结果是带紧凑 JSON 参数文本的 `LLMToolCall`、cassette 里是 `llm.tool_call.delta`），其余 `text` 才是 `llm.output_text.delta`；只读 `text` 会把思维链当成答案并丢掉工具调用。

### OpenAI-compatible

OpenAI-compatible 不等同于 OpenAI，但复用 `openAIParser`：未知字段不会导致失败，常见扩展（`reasoning_content`、`reasoning`、vendor-specific usage details、额外 finish reason）保留在节点 `Metadata`/`Raw` 中。

解析器遇到损坏的流式 JSON 或缺失 section 时追加 `ParseWarning{Code, Message, Path}`，而不是返回错误。

## Exchange 记录模型

两类 HTTP exchange 是一等观测对象：

- entry exchange：客户端到 Trajecta 的 HTTP 交换。本地 Responses server-mode 的入口在 `internal/proxy.(*Handler).serveLocalResponsesWithBody` 外层由 `responsesEntryRecorder` 以 write-through tee 录制（`SiteURL=http://trajecta.local`，`ExchangeKind=entry`、`ExchangeRole=client_request`），并追加 `responses.entry.target` 事件记录目标 path。普通 reverse proxy 请求由同一 recorder pipeline 记录，未写 `exchange_kind` 时按 `model` 索引。
- model exchange：Trajecta 到上游模型 provider 的 HTTP 交换，由 recorder 正常记录，承载 replay 所需的原始响应。

taxonomy 由两个独立字段表达（`recordfile.MetaData`，全部可选、additive）：

```go
ExchangeID       string `json:"exchange_id,omitempty"`
ExchangeKind     string `json:"exchange_kind,omitempty"`
ExchangeRole     string `json:"exchange_role,omitempty"`
ParentExchangeID string `json:"parent_exchange_id,omitempty"`
SequenceIndex    int    `json:"sequence_index,omitempty"`
TraceID          string `json:"trace_id,omitempty"`
```

- `exchange_kind`：写入侧只产生 `entry` 与 `model`；读取侧的 client-visible 判定还会接受空值与 legacy 的 `proxy`（`clientVisibleLogClause`），所以 `proxy` 是读取兼容值而非写入值。
- `exchange_role`：写入侧产生 `client_request`、`primary_model_call`、`tool_followup_model_call`、`compact_model_call`。前两个是 `pkg/observe` 在 metadata 缺省时的推断值（`exchange_kind=entry` 推 `client_request`，否则推 `primary_model_call`）；后两个来自 `internal/responses/runtime/chat.go` 的常量。Responses runtime 在发起上游调用前决定 role，recorder 只持久化传入的 metadata。此外 analyzer 在 `scope.Role` 为空且 kind 为 `model` 时把 scope 视为 `legacy_model`（`internal/analyzer/analyzer.go`），这个值不会写回 cassette 或索引。
- 关联字段：`request_audit_id` 是 Responses 根关联 id；`response_id`、`client_request_id`、`conversation_id` 来自 meta；`trace_id` 与 `cassette_path` 把 model exchange 指回原始 cassette。

索引落点（应用数据库）：

- `logs`：cassette trace 索引，带 `exchange_id`、`exchange_kind`、`exchange_role`、`parent_exchange_id`、`sequence_index`（`ent/schema/trace_log.go`，字符串列 `NOT NULL DEFAULT ''`，`sequence_index` 为 `NOT NULL DEFAULT 0`）。
- `trace_observations`：观测 IR 索引，带 `exchange_kind`、`exchange_role`、`parent_exchange_id`、`sequence_index`；**没有** `exchange_id` 列（`ent/schema/trace_observation.go`、`ent/postgres-migrations/20260625123000_add_trace_observation_exchange_fields.up.sql`）。
- `upstream_exchanges`：Responses server-mode 的 model exchange 明细，带 `exchange_id`、`exchange_kind`、`exchange_role`、`parent_exchange_id`、`sequence_index` 这些同名 nullable 列（`ent/schema/upstream_exchange.go`）。行内 `request_id` 与 `trace_id` 同值（recorder prelude `meta.request_id` = `logs.request_id`）；`trace_id` 是历史命名，按名连接 `logs.trace_id`（UUID）会静默返回 0 行，可靠连接键是 `cassette_path = logs.path` 或 `request_id = logs.request_id`。
- `request_audits`：entry/client_request 的根；读模型用 `syntheticEntryExchange` 合成 `exchange_id="entry:"+request_audit_id`、`exchange_kind=entry`、`exchange_role=client_request`、`sequence_index=0`。
- `execution_events` 与 `tool_call_audits`：生命周期事件与工具调用审计。本地 Responses 的这两类记录在 HTTP 请求内由 `internal/responses/audit.BatchRecorder` 缓冲（同一请求的 handler、runtime 与内部 Chat Completions 适配器共享同一个 context 缓冲）：每条记录在入缓冲时补齐 `request_audit_id`（来自请求 context，handler 自身的请求级事件仍沿用详情 JSON 携带该值、列留空的历史形状）、`occurred_at`/`created_at`；达到小批量阈值（默认 16 条）或请求结束时通过 `EntAuditor.RecordExecutionEvents` 在**一个事务**里批量写入，`request_audit_id` 关联、每张表内的顺序、字段与 JSON 形状与原逐条写入一致。请求结束/错误/取消路径都通过 detached context 冲刷缓冲（客户端取消不丢审计），失败批次按 3 次、25ms 起退避重试且保持原子（不产生半批行），仍失败则保留在缓冲并由下一次冲刷重试并记录 error。`request_audits` 的入站 accepted 记录与 Completed/Rejected 状态更新、`upstream_exchanges` 的 model exchange 记录仍同步写，以保持关联 id 立即可用与 `Completed` 的回填语义。`BatchRecorder.Stats()` 提供批次数、写入的事件/工具行数、重试与失败批次计数。实现见 `internal/responses/audit/batch.go`。
- `credential_mask_audit_pending`：遮蔽审计的持久待办账本，与 `logs` 行在同一事务写入；`credential_mask_audits` 与 `credential_masked` 系统事件由事件消费者或待办 worker 在另一事务里结算并删除对应待办行。表结构、重试与幂等语义见 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md) 与 [异步消息与任务队列](./NATS_QUEUE.md)。

读取回退分布在多处，职责不同：`normalizeExchangeView`（`internal/responses/audit/query.go`）与 `observeworker.applyExchangeFallbacks`（`internal/observeworker/worker.go`）只处理 kind 与 role——缺失 kind 时按元数据与路径提示推断，且 `applyExchangeFallbacks` 只在 kind 非空时补 role（entry→`client_request`、model→`primary_model_call`），两者都无法判定时保持空值；kind 与 role 成对兜底为 `model` / `primary_model_call` 发生在 MCP 的 cassette loader（`internal/mcpserver/responses_audit.go` 的 `responsesModelExchangeFromAudit`）与索引回填（`internal/store/exchange_backfill.go`，按 kind 推断 role：entry→`client_request`、model→`primary_model_call`）里。Monitor 只补 kind：model 交换兜底为 `model`（`internal/monitor/server_responses.go` 的 `responsesModelExchangeFromUpstream`、`responsesApplyCassetteMetadata`），entry 交换兜底为 `entry`、role 兜底为 `client_request`（同文件的 `responsesEntryExchangeFromAudit`），role 为空的 model 交换保持空值，不会补成 `primary_model_call`。这些路径都不碰 `trace_id`；缺失 `trace_id` 时回退到 V3 `meta.request_id` 的行为在 Monitor 与 MCP 的 cassette loader 里（`internal/monitor/server_responses.go` 的 `responsesEntryExchangeFromAudit`、`internal/mcpserver/responses_audit.go` 的 `responsesModelExchangeFromAudit`）。

读模型 `internal/responses/audit.RequestAuditTrace` 返回 `EntryExchange`、`ModelExchanges`（`[]UpstreamExchangeView`，字段含 `exchange_id`/`exchange_kind`/`exchange_role`/`parent_exchange_id`/`sequence_index`/`trace_id`/`cassette_path`）、`UpstreamExchanges` 别名、`RawCassettes` 与 `Diagnostics`。MCP `responses_audit_trace` 输出 `entry_exchange`、`model_exchanges` 与带 kind 的 `raw_cassettes`，并保留 `upstream_exchanges` alias。详见 [MONITOR_GUIDE.md](./MONITOR_GUIDE.md) 与 [MCP_GUIDE.md](./MCP_GUIDE.md)。

## Findings、Severity 与 Category

```go
type Finding struct {
	ID              string         `json:"id"`
	TraceID         string         `json:"trace_id,omitempty"`
	Category        string         `json:"category"`
	Severity        Severity       `json:"severity"`
	Confidence      float64        `json:"confidence"`
	Title           string         `json:"title"`
	Description     string         `json:"description,omitempty"`
	EvidencePath    string         `json:"evidence_path"`
	EvidenceExcerpt string         `json:"evidence_excerpt,omitempty"`
	NodeID          string         `json:"node_id,omitempty"`
	Detector        string         `json:"detector"`
	DetectorVersion string         `json:"detector_version"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	CreatedAt       time.Time      `json:"created_at,omitempty"`
}
```

`Severity` 取 `info`、`low`、`medium`、`high`、`critical`。`Runner.Analyze` 按 severity 降序、ID 升序稳定排序，并补全 `TraceID`、`Detector`、`DetectorVersion`、`CreatedAt`、`ID`。

当前五个检测器实际产生的 category：

- `dangerous_shell`：`filesystem_destructive_operation`（critical）、`dangerous_command`（high）、`unsafe_code_execution`（high）、`credential_leak`（high，凭据文件访问）。
- `credential`：`credential_leak`（high）。
- `pii`：`pii_leak`（high）。
- `provider_safety`：`provider_safety_block`（medium）、`model_refusal`（low）。
- `tool_error`：`tool_result_error`（medium）。

Finding ID 由 `stableFindingID` 基于 trace、category、severity、node、evidence 与 detector 版本生成 sha1，保证重算稳定。

`GET /api/traces/{id}/findings/{findingID}/locate` 回答「这条 findings 实际命中的是哪几个字节」：它重新解析 cassette，用 `analyzer.LocateFinding` 对 finding 所在节点重跑对应类别的判定，返回匹配文本、文本视图与字节区间，以及该节点的顶级祖先 `anchor`。findings 表仍只存 `[redacted]` 摘要、不新增匹配列；匹配值只在这类已鉴权的单次读取中返回。可判定跨度的类别是 `pii_leak`（标题里的 `national_id`/`mobile` 决定取哪一类命中）、`credential_leak`（DFA 凭据命中，含 DSN userinfo 口令）、以及 dangerous_shell 的四个类别；`tool_result_error`、`provider_safety_block`、`model_refusal` 是整节点判断，没有单一跨度，接口只返回 `anchor`，前端仅定位步骤。检测按 exchange scope 过滤：entry observation 只跑 `credential` 与 `pii`，其余检测器只作用于 model observation；每个 finding 的 `Metadata` 会写入 `exchange_kind` 与 `exchange_scope`；`exchange_role` 只在 `scope.Role` 非空时才写入（`internal/analyzer/analyzer.go` 的 `attachFindingExchangeScope`）。

## 检测器

统一接口（`internal/analyzer`）：

```go
type Detector interface {
	Name() string
	Version() string
	Detect(context.Context, observe.TraceObservation) ([]observe.Finding, error)
}
```

`DefaultDetectors()` 返回 `DangerousShellDetector`、`CredentialDetector`、`PIIDetector`、`ProviderSafetyDetector`、`ToolErrorDetector`。

- dangerous_shell：扫描 `obs.Tools.Calls[].ArgsText`/`ArgsJSON`，以及类型为 `tool_call`/`server_tool_call`/`code` 的节点文本；用正则 `destructiveRMPattern` 识别 `rm -rf /`、`rm -rf ~`，并用关键字识别 `sudo rm`、`mkfs`、`diskutil erase`、`dd if=`、`chmod -R 777`、`chown -R`、`nc -e`、`bash -i`、`curl|wget ... | sh/bash`、`.ssh/id_rsa`、`.aws/credentials`、`security find-generic-password`、`env | curl`。
- credential：复用遮蔽引擎的编译期 Ragel DFA（`secretmask.Scan`）扫描所有节点文本，仅报告可遮蔽的非 PII 凭据命中（API key、token、私钥、JWT/JWE、Bearer、赋值/DSN 口令等）；无平行正则实现，与遮蔽策略保持一致（`CredentialDetector`，version 0.2.0）。检测是 observe-only，不修改请求或响应。
- pii：对每个节点的 `Text`、`Metadata["arguments"]`、`Raw` 与 `JSON` 调用 `pkg/secretmask` 的 `Scan`，只保留 `Kind.PII()` 且 `Finding.Maskable()` 的命中（当前是中国居民身份证号 `pii.chinese_id` 与手机号 `pii.cn_mobile`）。因为复用遮蔽引擎，只有可改写档的值才会被上报：身份证靠离线校验器，手机号靠上下文词表，裸 11 位数字只报 Low、不入账，因此审计与改写口径一致。evidence 用 `excerptRedacted` 把命中值换成 `[redacted]`，findings 表不会成为第二份明文。每个节点的每个 PII 类别只报一条。
- provider_safety：把 `safety` 节点映射为 `provider_safety_block`、`refusal` 节点映射为 `model_refusal`，并叠加 `ObservationSafety.Blocked`/`Refused` 汇总位。
- tool_error：只在交换本身声明工具执行失败时报告 `tool_result_error`。判定来源是协议级错误状态：`obs.Tools.Results[].IsError`（Anthropic `tool_result.is_error`、Responses 工具结果 `status: failed` 等）、节点 metadata 的 `is_error` 或失败 `status`、显式 `error`/`*_error` 类型，以及 Gemini `codeExecutionResult.outcome` 的 `OUTCOME_FAILED`/`OUTCOME_DEADLINE_EXCEEDED`。不再扫描工具结果文本中的 `"error"` 字面量，因此成功命令返回的 diff、源码、日志或 JSON 里出现 error 字样不会误报；代价是 Chat Completions 这类没有结构化失败字段、只在内容里写错误的协议不会产生该 finding。每个失败节点只报一条。

## 遮蔽审计的定位

`credential_mask_audits` 保存每条替换的原始值、假值、规则与请求体内的偏移，但不知道它出现在哪个语义节点。`GET /api/traces/{id}/secret-masks/{maskID}/locate` 用审计行的解密原始值重新解析 cassette，在该值的所有解码文本视图里做字面检索，返回每一次出现的 `node_id`、`node_path`、视图、字节区间和该节点的顶级祖先 `anchor`。响应不重复原始值：调用方已经从 `GET /api/secret-masks` 拿到它，定位结果只需要位置；前端据此展开所有命中的步骤并高亮所有出现。原始值只在一次已鉴权读取中解密用于比较，不写回任何表，也不进入 URL。

## 资源索引

路径与 URL 不是 finding：它们没有严重度，也不该在「发现项」里和拒答、工具错误混在一起。`internal/resources` 从 Observation IR 中**模型自己产生的工具调用**提取它们，`internal/observeworker` 在每次解析成功后调用，`internal/reanalysis` 在重解析/重扫时同样刷新；这是解析的派生索引，不是检测器，也不改写请求或响应。

- **只从模型产生的工具调用提取。** 资源是模型准备执行的操作，不是载荷里所有像路径的文本，所以扫描面是模型产生的工具调用：响应侧（`Response.ToolCalls` 与流式累计调用；provider 执行的 server tool call 不算）、请求侧 assistant 历史里由协议解析器还原的 tool-call 节点，以及 entry 交换的客户端请求/响应原始载荷（`input` 数组或 `messages` 数组中的结构化 call item）。请求历史里的调用同样是模型调用：它在产生它的 trace 里出现一次，在之后携带它的交换里再出现一次，所以 `trace_resources` 按交换分别记录。工具结果、消息正文、reasoning、工具声明与代码内容都不扫描；代码里的正则字面量（`/gpt-5/i`）、import 说明符（`../../lib/monitor`）和正文里的 URL 仍然不会变成资源。
- **按参数语义与命令位置取值。** JSON 参数按 key 判定角色：路径 key（`file_path`、`path`、`cwd`、`*_path`、`*_file`、`*_dir`…）、URL key（`url`、`href`、`*_url`、`*_uri`）、命令 key（`command`、`cmd`、`script`、`shell`）；`content`、`old_string`、`new_string`、`code`、`pattern`、`regex`、`query`、`prompt` 等内容 key 一律不取值。shell 命令按 POSIX 分词后只取操作数：`grep`/`sed`/`awk`/`jq` 的第一个操作数是 pattern，`python -c`/`node -e` 的内联代码、`git commit -m` 的消息、`echo`/`printf` 的参数都不是访问；`sh -c` 的脚本会递归解析，`apply_patch` 只取 `*** ... File:` 头部。git 的操作数按子命令语义区分：`log`/`show`/`diff`/`merge`/`rebase`/`checkout`/`switch`/`branch`/`tag`/`push`/`fetch`/`remote` 等子命令的 revision/ref 操作数不是路径（`origin/main`、`feat/agentbuilder-43-background-upgrade` 被跳过），`add`/`rm`/`mv`/`restore`/`clean`/`status`/`blame`/`grep` 等路径子命令以及 `--` 之后的操作数是路径；`git worktree add <path> -b <branch>` 只记录 `<path>`，`-b`/`-B`/`--branch` 的值不是路径。路径 key 和 shell 操作数都已经是「位置」证据，因此相对目录即使最后一段没有扩展名也接受（`ls web/dist/learn`、`{"path":"web/dist/learn"}`）；同一段字节出现在正文里仍按严格形状判断。`/dev/null` 等设备 sink 无论作为重定向目标还是普通操作数（`curl -o /dev/null`）都不计入。
- **候选必须整体匹配。** 提取器把每个候选 token 交给 `pkg/secretmask.Indicators`，要求 DFA 恰好命中一次且覆盖整个 token；`import ... from "../../lib/monitor"`、`print('/gpt-5/i')` 这类片段即使出现在参数里也不会被截成路径。含空格的路径（`C:\Program Files\…`）因此暂不入索引，这是为精度接受的已知边界。
- **只记录访问对象。** 每个值是一条路径或一个 URL，不保存文件内容，不写入 `secret_mask_mappings.db`（资源不需要替换，也没有真/假值对），值按提取规则保存（它就是要审计的对象；只做 Windows 转义还原与句末标点裁剪）。
- **按值去重，两层表。** `resources` 是全局目录：`(kind, value_hash)` 唯一，`kind` 为 `url` 或 `local_path`，保留完整值、`last_trace_id` 与首末出现时间；`trace_resources` 是单条 trace 的关系：`(trace_id, resource_id)` 主键，带该 trace 内的出现步骤数与首次出现顺序。同一路径被多个请求、跨 session、跨很长时间访问，只占一条目录行加每条 trace 一行关系，不随流量增长；访问请求数与出现步数在读取时从关系聚合，重解析用「先删后插」替换该 trace 的关系，不做增量计数。`access_count` 是命名该值的工具调用次数；请求历史会让同一个调用在每条携带它的交换里各计一次，这是把历史算进覆盖面的代价。
- **读取面。** trace 详情的 `GET /api/traces/{id}/resources`（「资源」标签页，`resources` 字段给出计数）按首次出现顺序列出本次交换的路径与 URL；`GET /api/resources?kind=&q=&window=&page=&page_size=`（API-only：全局「质量 → 资源」页已移除，无 UI 入口）按最近出现排序，返回 `trace_count` 与 `access_count`，`last_trace_id` 可跳到最近一次建立索引的请求。`GET /api/traces/{id}/resources/locate?kind=&value=` 回答「这个值在会话的哪个节点」：它不读索引，而是重新解析 cassette，用与索引相同的工具调用提取规则找到节点，返回 `node_id`、`node_path`、顶级祖先 `anchor`（会话页展开的轮次）和参数视图内的字节区间；索引里早已不存在于当前解析的值返回空 `anchor`，前端据此提示而不是跳到猜测的位置。
- **历史流量。** 新解析的 trace 自动入库；已有 trace 在详情页点「解析资源」触发一次 reparse，或直接调用 `POST /api/resources/backfill`（原「为最近请求建立索引」按钮已随全局资源页移除）按当前窗口为最多 500 条未索引 trace 排队 parse job；cassette 已不存在的陈旧索引行会被跳过，不会产生失败的 parse job。提取口径只对重解析后的 trace 生效：旧索引里的行不会自动消失，需要触发一次 reparse 才会按新规则重建。
- **解析口径。** 形状校验复用 `pkg/secretmask.Indicators` 的 report-only DFA（见[凭据遮蔽](./SECRET_MASKING.md)），排除项（API 路由、MIME、import 路径、域名、JSON pointer）、成对括号与 JSON 转义反斜杠的处理与遮蔽侧一致；资源侧只在工具调用的候选 token 上运行它并要求整体命中。路径 key 与 shell 操作数调用 `IndicatorsWithOptions` 的 `PathOperand` 放宽相对目录，其他位置使用默认严格检查；两者都仍排除路由前缀、MIME、域名和转义残渣。同一次工具调用里重复出现的值只计一次，不同调用分别计数；`access_count` 因此是「多少个工具调用访问过它」。

## 重解析与重分析入口

`internal/reanalysis` 提供 job 化的 reparse、rescan、repair-usage、reanalyze，覆盖 trace、session、batch 三种 target：

- 步骤常量：`reparse_observation`、`scan_findings`、`repair_usage`、`session_analysis`。
- 同步 `Service` API（trace/session/batch、同步/异步入队、inline 任务、batch 子任务经队列）保持不变；`reanalysis.Worker.HandleJob` 消费 `analysis` 任务队列的消息并按 job id 结算账本，不再轮询数据库；batch 子任务通过 `Enqueue*` 写成 `queued` 行后由任务队列投递。
- `ReparseTrace` 重建 Observation IR 并保存；`RescanTrace` 只读已存观测重跑检测器；`RepairTraceUsage` 用 `llm.ResponsePipeline` 从响应体重抽 usage 并更新索引（仅 `RewriteCassette` 时重写 V3 prelude，不改变 raw payload）。重写先在内存校验并生成完整新内容，以临时文件 + rename 原子替换（保留原权限）成功后才更新 `logs`；写库失败会原子恢复原 cassette；V2 拒绝重写时 `logs` 保持原值。
- 结果携带 `RequestNodes`、`ResponseNodes`、`StreamEvents`、`FindingCount`、`CriticalFindings`、`HighFindings`，并写入 `analysis_jobs`。

CLI 入口（`internal/cli/analyze.go`）：`analyze reparse`、`analyze scan`、`analyze repair-usage`、`analyze reanalyze`、`analyze batch` 是 `Hidden: true` 的隐藏内部子命令（`analyze refresh`、`analyze session`、`analyze regroup-findings`、`analyze backfill-exchanges`、`analyze scan-cassettes`、`analyze recover-stuck` 与 `audit query`、`audit tool-calls` 不隐藏）。完整命令清单由 [STORAGE_AND_DEPLOYMENT.md](./STORAGE_AND_DEPLOYMENT.md) 维护，这里只保留重分析相关入口。

`analyze backfill-exchanges` 调用 `store.BackfillExchangeMetadata`，只更新 DB 索引、不重写 cassette，返回 `scanned`、`updated_model`、`updated_entry`、`legacy_or_unknown`、`missing_cassette`、`conflicts`、`dry_run`，并支持 `--dry-run`。

`internal/sessionanalysis` 生成 `session_summary`（`AnalyzerName=session_summary`、`AnalyzerVersion=0.1.0`）并保存为 analysis run。

## 非目标与未实现

- 不做 provider 协议互转；唯一例外是 `/v1/responses` 本地运行时的内部编排。
- 可改写 PII 检测覆盖中国居民身份证号、手机号与有上下文的银行卡候选；15 位旧身份证号不在可改写范围内（没有校验位，仅凭形状无法与普通数字区分）。邮箱、公网 IPv4、内网/元数据 IPv4 与更广的 PII 候选由 `pkg/contentguard` 以仅报告插件输出（`pii.candidates` 默认关、`network.endpoints` 默认开），不会自动改写；IPv6、姓名/地址等非模式 PII 仍需上游/模型或专门 NER。
- 没有性能检测器；TTFT、tokens/s、cache hit、错误率等指标不产生 finding。
- 没有 LLM 语义总结层，`session_summary` 之外的模型化分析未实现。
- 敏感信息只有 observe 模式，`redact_at_rest` 与 `inline_redact` 未实现。
- 通用 `exchanges` 图表现未引入，exchange 关系仍由现有索引表的同名字段表达：`logs` 与 `trace_observations` 用 `NOT NULL DEFAULT ''`（`sequence_index` 为 `NOT NULL DEFAULT 0`），`upstream_exchanges` 用 nullable 列。
- `pkg/replay` 只回放单个 `.http`，不读取数据库，也不编排 entry 与多个 model cassette。
- 重分析链路不改写 V2 cassette；legacy V2→V3 的格式升级由 `migrate` / `trajecta upgrade cassettes` 单独完成。V3 cassette 只在 `analyze repair-usage --rewrite-cassette`（或 `analyze batch --repair-usage --rewrite-cassette`）下重写 prelude 的 usage，raw payload 不变；重写先原子落盘成功后再更新 `logs`，写库失败恢复原 cassette，V2 拒绝重写且不改库。缺失 taxonomy 只在读取与查询时推断。
- auth 失败发生在入口 handler 外层时不产生 entry cassette。


## Trace findings 与 XIR detections

`GET /api/traces/<id>/findings` 先返回持久化的 analyzer findings，再按需解析 cassette 的 XIR audit 投影，把 `pkg/detect` 的 advisory detections 合并进同一列表。XIR 项标记 `source: "xir"`、`category: "secret_leak"`，只包含规则/路径/区间/置信度，不返回匹配到的明文值；同一路径与规则，或同一规则同一匹配值（analyzer 已有该值）的 XIR 项会被跳过。

### 同一值的多个出现位置

analyzer 的 finding 是“每个节点、每个规则一条”，因为每条都要有自己的 evidence path 才能定位；同一个值在请求历史、工具调用、工具结果里重复出现时，会产生多条标题、描述、redacted 摘要都相同、只有 `node_id`/`evidence_path` 不同的 finding。归并因此分三层，且计数必须等于“读者能跳到的位置数”而不是“检测器产物数”：

- 匹配值的指纹由 store 在落库边界生成：检测器只交出匹配到的字节（`observe.Finding.Matched`、`audit.Detection.Matched`，都是 `json:"-"` 的进程内字段），`Store.MatchFingerprint` 用本地密钥（`trace_index.secret`，与遮蔽映射索引同一把 key）做域分隔 HMAC-SHA256 并截断为 16 位十六进制，写进 `trace_findings.match_hash`。因此行里不会有可离线穷举低熵值的裸摘要；没有本地密钥的 store 本身已是明文存储，此时退化为域分隔 SHA-256（与 `indexKey` 的规则一致）。
- analyzer 自己先折叠父子层级：投影会把消息的第一个文本 part 复制到消息节点上（`xiroserve` 的 `firstTextNodeText`），所以按节点扫描的检测器会把同一段字节扫描两次，一次落在 `$.messages[N]`、一次落在 `$.messages[N].content`。同规则、同一段匹配字节、且路径互为祖先时，只保留更深（更精确）的那个节点。没有匹配跨度的 finding（工具错误、安全拦截）没有匹配字节，不参与折叠。
- `GET /api/traces/<id>/findings` 先读全量 findings、合并 XIR 平面、按 `(category, rule, match_hash)` 把跨节点的同一值合成一张卡，最后才应用 `category`/`severity` 过滤（过滤的是卡片，不是去重所需的行）；否则按 `category=secret_leak` 查询时会看到默认视图已经归到 analyzer 的同值 XIR 副本。代表项优先取 analyzer（有稳定数据库 id 与 redacted excerpt），`locations[]` 列出每个出现位置的 `finding_id`、`node_id`、`node_path`、`source`，`occurrence_count` 是位置数。审计读同时跳过“analyzer 已有同规则同值”的 XIR 项，否则一个值会以 analyzer 和 XIR 两张卡各出现一次。旧数据没有 `match_hash`（历史行、或本地密钥轮换后被清空）时回退到“投影位置 + redacted excerpt”：`$.messages[N]`、`$.messages[N].content`、`$.messages[N].parts[K]`、`$.input[N]` 经过 `findingPathPlace` 归一为同一个位置（即同一会话步骤），因此历史行里的父子重复也能合并；不同节点上的同一值仍需重算 `match_hash` 才会跨节点合并，`trajecta analyze reparse` / `reanalyze` 会写入；一次性的批量回填用 `analyze regroup-findings`（默认 dry run、只写 `trace_findings`、`--limit`/`--sleep` 限速；Postgres 上可在 `serve` 运行时执行，SQLite 建议先停 `serve`），完整语义见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)。
- XIR 的合成 id（`xir:<rule>:<start>:<path>`）不落库，`/findings/{id}/locate` 对 `xir:` 前缀单独解析当前 cassette，用 `findingPathPlace` 把投影路径映射回 observation 节点后返回会话 `anchor`（XIR 项没有匹配明文，因此不返回高亮值）；映射不到时 `anchor` 为空，前端显示“当前解析中找不到这条发现的位置”。
- Web 端只做展示适配（`web/monitor-ui/src/lib/findingGroups.ts`）：`locations` 与 `occurrence_count` 由服务端给出，前端不得重新推导归并键——那会是同一套规则的第二个实现，且必然与服务端的指纹、路径词表漂移。缺少 `locations` 的单项按“一个位置”渲染。
- 遮蔽审计的 `GET /api/secret-masks` 增加 `value_hash`（original 的截断 SHA-256；同一响应本来就带 `original` 明文，所以这里的摘要不会额外暴露什么，它只是同一次读取内的归并键，未解密成功的行没有该键）；前端按 `value_hash` 把同一 original 的多条替换记录合成一张卡，偏移列表保留每个出现位置。定位仍调用原有的 mask locate，一次返回所有 anchor。


## 观测解析引擎选择

`analysis.parser_engine` 选择把 cassette 解析成持久化 observation IR 的实现：现在只有 `xir`（默认，`internal/xirobserve`：XIR codec 解码 + 投影到同一份 `observe.TraceObservation` 形状）。旧的 `observe` 用户可选项已移除（不再支持），`parser_engine: observe` 在 `config.Load` 时被拒绝并提示使用 `xir`；XIR 对无 codec 的客户端入口交换（entry exchange）仍在内部回退 `pkg/observe` 的四协议解析器 + entry parser，这条内部 fallback 不属于用户可选引擎。

- `xir` 覆盖四协议的非流式与流式响应（SSE 折叠成对应协议的完整响应体后交给 codec）；entry exchange 没有 xir codec，返回 `ErrUnsupported` 由 observe 承接。切换默认前必须先通过 findings / tools / usage / 资源对账（`internal/xirobserve/parity_test.go`）。
- 两种引擎写出的 observation 存储形状一致，Monitor/MCP/检测器不需要分支；`parser` 字段记录实际引擎（`xir` 或 `openai`/`anthropic`/`gemini`/`entry`）。
- 默认 `xir`；该开关只影响新解析/重分析，不改动已存数据，回退 `observe` 只需改配置并重启。
- 生效范围：parse worker、reanalysis worker、`trajecta analyze` 以及 Monitor/MCP 的按需 locate/reanalyze 都读取该配置。
