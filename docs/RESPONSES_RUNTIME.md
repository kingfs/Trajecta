# 本地 Responses Runtime

本文只记录当前代码事实：`/v1/responses` 落在 Trajecta 本地 Responses runtime 时的选路、请求处理、Codex 兼容、hosted tools、compact 与配置面。仓库级不变量见 `./ARCHITECTURE.md`，路由与凭据模型见 `./ROUTING_AND_CREDENTIALS.md`，审计查询面见 `./OBSERVATION_AND_AUDIT.md`，协议矩阵见 `./protocol-reference/README.md`。字段与行为以 `internal/responses/**`、`internal/proxy/**`、`internal/config/config.go`、`internal/router`（候选/选择）与 `internal/routeplan`（共享 DTO/`DecideResponses`）为准。

## 定位与开关

- `/v1/chat/completions`、`/v1/responses`、`/v1/messages` 三个下游入口被无条件受理；`/v1/responses` 在 native Responses upstream 与本地 runtime 之间的二选一由 [ARCHITECTURE.md](./ARCHITECTURE.md) 与 [ROUTING_AND_CREDENTIALS.md](./ROUTING_AND_CREDENTIALS.md) 拥有。本节只记录本地 runtime 侧的职责：本地执行时把请求编排为一次或多次内部上游 `POST /v1/chat/completions` 调用。
- 本地执行模式**没有开关**。`responses_server.enabled` 字段与 `TRAJECTA_RESPONSES_ENABLED` 环境变量已被彻底删除，`internal/config` 的 `ResponsesServerConfig` 不含 `enabled` 字段；YAML 里写该键不会生效（仅触发未知键告警）。本地 runtime 始终参与 `/v1/responses` 选路。
- 要禁用本地翻译，把应用数据库 `app_settings` 键 `routing.settings` 设为 `{"responses_strategy":"native_only"}`（`responses_strategy` 不是 `config.yaml` 键）；该键的归属与 Monitor 入口见 [ROUTING_AND_CREDENTIALS.md](./ROUTING_AND_CREDENTIALS.md) 与 [MONITOR_GUIDE.md](./MONITOR_GUIDE.md)。
- 本地 runtime 惰性构建：`tools.web_search`、function executor、model profile、tokenize counter 等可选配置出错不会阻塞服务启动，而是在首个真正需要它的本地 Responses 请求上触发构建。构建失败不被缓存，瞬时原因可在后续请求恢复。`prefer_local_server` 下，若本请求同时存在可被选中的 native Responses target，则构建失败时本请求回退 native 直通（记录 `execution_mode=proxy_pass`，正常录制），不返回 502；没有可用 native 回退（或策略为 `local_server_only`）时返回 502 `local_responses_unavailable`（若 native 存在但被熔断/健康门禁挡住，仍沿用正常的 `Retry-After` / `X-Trajecta-Health` 头）。`auto` / `prefer_native` 在 native 可用时本就不会走本地 runtime。Monitor 的路由模拟按本地 runtime 可构建推演（`LocalAvailable=true`）；构建失败是运行时异常，转发路径用同一个 `routeplan.DecideResponses` 以 `LocalAvailable=false` 重新决策后回退，不改变模拟器的输入契约。
- 非 Responses 路径不受影响，继续走既有 protocol-aware 代理、录制与 replay 热路径。`/v1/responses` 命中 native upstream 的直通同样只是普通代理，不做 semantic interposition。

职责切分（本地 runtime 只占其中一块）：

| 上下文 | 职责 | 非职责 |
| --- | --- | --- |
| Gateway Routing | provider/model 选择、endpoint capability 判断、URL 构造、fallback、route decision | 维护 Responses conversation 状态或 tool loop |
| Proxy Recording | 外部 HTTP exchange 拦截、`.http` V3 写入、V2/V3 读取兼容、usage/timeline 派生 | 维护 `previous_response_id` 语义 |
| Responses Runtime | `/v1/responses` semantic server、conversation item、tool orchestration、stream event 归一化、compact | 充当所有协议的通用转换器 |
| Persistence & Audit | semantic state、execution events、request audit、route/upstream correlation、查询索引 | 替代 raw cassette 的 replay 事实源 |

## 路由决策

代码位置：候选约束、健康与选择在 `internal/router`（Inspector 用 `Router.Explain` dry-run 复用同一实现），native/local 的策略函数是 `internal/routeplan.DecideResponses`，请求侧调用在 `internal/proxy/handler.go` 的 `responsesRoutingDecision` / `responsesStrategy`，本地 runtime 在 `internal/responses/runtime`，HTTP 面在 `internal/responses/httpapi`，上游调用与录制在 `internal/proxy/responses_server.go`。候选过滤顺序与 native/local 的按模型解析由 [ROUTING_AND_CREDENTIALS.md](./ROUTING_AND_CREDENTIALS.md) 拥有，本节只记录本地 runtime 侧的策略语义。

`responses_strategy` 由 `internal/routeplan` 定义、由 `DecideResponses` 统一执行并校验，合法值五档：

| 策略 | 行为 |
| --- | --- |
| `auto` | 有可被选中的 native Responses upstream 时直通；存在**服务该模型**的 native Responses target 但本次请求不可选中（例如熔断/并发过滤）时以 502 拒绝；两者都不成立时才回退本地 runtime。未声明该模型的 responses 渠道不算该模型的 native target，不会阻止本地 runtime。 |
| `prefer_native` | 当前实现与 `auto` 行为相同。 |
| `prefer_local_server` | 有可用 Chat Completions backend 时用本地 runtime；本地 runtime 惰性构建失败且存在可选中 native Responses upstream 时本请求回退 native 直通（否则保留 502 `local_responses_unavailable`）；没有可用 Chat Completions backend 时回退 native 直通。 |
| `native_only` | 只用 native Responses upstream；没有匹配目标时拒绝本地翻译。 |
| `local_server_only` | 只用本地 runtime；没有 Chat Completions backend 时拒绝 native 直通。 |

- 策略来源是应用库 `routing.settings`；代理启动时读取一次并保存为 router 持有的进程内原子快照，热路径不再每请求读库；Monitor 的 `PATCH /api/settings/routing` 在事务提交成功后刷新该快照。启动读取失败、缺失或值不在合法集合内时回落为 `auto`，Monitor 的 PATCH 会直接拒绝非法值（`unsupported responses_strategy %q`）。
- native-vs-local **按模型**解析，不按渠道：显式 `channel_models.supports_responses` / `supports_chat_completions`（数据库对应 `channel_models.supports_*`）优先于渠道级 `api_type` / `capabilities`；未声明的模型回退到渠道级行为。该覆盖的完整规则见 [ROUTING_AND_CREDENTIALS.md](./ROUTING_AND_CREDENTIALS.md)。**native 直通必须显式声明**：模型的 `supports_responses` 为 true，或渠道 `api_type` 为 `responses` / `responses_native`；渠道级 `capabilities.responses=true` 本身不构成原生证据，chat 渠道默认按本地 runtime 处理（只有渠道没有 Chat Completions backend 时才把该 capability 解释为原生）。
- 渠道 `mode`（`proxy` / `record_only` / `server` / `responses_server`）只被解析、校验和记录日志，**不参与路由**。
- 会话亲和直接影响 prompt cache 复用：同一 session + 模型的请求会粘在同一个 route target（`<channel_id>:<credential_id>`）上，从而让上游的 prompt cache 持续命中、减少重复 prefill 的 token。sticky key 的来源、`session + 模型` 组合与默认 1h TTL（`router.selection.sticky_ttl`）见 [ROUTING_AND_CREDENTIALS.md](./ROUTING_AND_CREDENTIALS.md)。切换模型不会覆盖另一个模型的绑定；绑定的 target 不可用时会 rebind，成本显著更差时会 `rebalance`，而重试的临时排除只产生 `hold`、不改写绑定。
- 本地 runtime 通过内部 `/v1/chat/completions` 调用上游，因此 route target 必须是 OpenAI-compatible Chat Completions backend。显式 `api_type: responses` / `responses_native` 且 `capabilities.chat_completions: false` 的 target 可以服务 native 直通，但不会被本地 runtime 选中。
- 多 key 渠道的额度接力同样覆盖本地 runtime 的内部 Chat Completions 调用：内部调用遇到 402/403/429 时经供应商插件判定，命中额度/余额耗尽就把当前 key 标记冷却并移到队尾，在重试预算内换同渠道下一把 key，并把 `routing.credential_quota` 事件写入该 model call 的 cassette；判定规则与透传路径完全一致（见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md) 的「凭据、route target 与 Key pool」与 [协议族与上游 Provider](./PROTOCOLS_AND_PROVIDERS.md) 的「供应商插件与额度错误判定」）。内部调用与透传共用候选轮次预算：一轮会尝试池内所有就绪 key，3 把及以上 key 不会在第二个 key 失败后提前 sleep；轮末若全部候选额度冷却，立即以 429 `all_credentials_quota_exhausted` + `Retry-After` 返回（经 `chatclient.HTTPError` 的 `Code`/`Message`/`RetryAfter` 由 `httpapi` 输出，不再变成 500），否则按瞬时失败的退避重试健康候选；插件判定为 `Transient` 的瞬态预算（如 OpenRouter in-flight budget）不冷却 key，按其 `RetryAfter`/`ResetsAt` 重试。
- 本地 runtime 之前的 Responses 入口路由决策（`responsesRoutingDecision`）在当前策略不允许 native 直通时，会先对相关 surface（native 或本地 Chat Completions backend）探测是否全部候选额度冷却；若是则直接返回 429 + `Retry-After`，早于 health-wait，因此 health-open 的候选池不会先等 15s 窗口再返回。进入 runtime 后内部调用仍按上面的轮次规则换 key，并在全冷却时立即 429。
- 请求体带 `tools` 时，显式 `capabilities.tool_calling: false` 的 target 不会被选中，候选会标记 `requires_tool_calling`；该过滤属于通用路由规则，详见 [ROUTING_AND_CREDENTIALS.md](./ROUTING_AND_CREDENTIALS.md)。

## 请求处理流程

HTTP 面（`internal/responses/httpapi/handler.go`）：

- `POST /v1/responses`：create；非 POST 返回 405。
- `POST /v1/responses/compact`：显式 compact。
- `GET /v1/responses/{id}/input_items`：读取已存 response 的 input items。
- 请求体上限由 `responses_server.max_request_body_bytes` 控制，先做 JSON 单对象校验再进入 runtime。

错误形状：非法 JSON → 400 `invalid_json`；`ResponseNotFoundError` → 404；`UnsupportedHostedToolError` → 400，`code` 为 `unsupported_tool`；`context.Canceled` → 499，`code` 为 `cancelled`；上游 4xx/5xx 透传，上游超时 → 504 `upstream_timeout`，传输失败 → 502 `bad_gateway`；多 key 池全部额度冷却 → 429 `all_credentials_quota_exhausted` 并带 `Retry-After`（`chatclient.HTTPError` 携带结构化 `Code`/`Message`/`RetryAfter`）；本地 runtime 内部 model call 的录制准备失败 → 500 `internal_error`（通用文案，原始 cause 只进日志与系统事件）；内部 model call 的响应录制写入失败同样 → 500 `internal_error`（通用文案 `Failed to record response for this request`，流式在已写出事件后以同样 `internal_error` 的 `response.failed` 收尾；脱敏明细只进日志、审计与系统事件）；只有未识别的内部错误才 → 500 `server_error`。

create 流程：

1. 鉴权与 body limit 之后，写最小 `request_audits` 入站记录。
2. 选路（见上一节）。命中本地时由 runtime 读取 `previous_response_id`、历史 items 与本次 `input`，构造当前 turn 的上下文。
3. 把 `instructions` 映射为内部 Chat Completions system message，把 `input` 映射为 user message / input item，把 `tools`、`tool_choice`、`max_output_tokens`、`temperature`、`top_p` 映射到内部 Chat Completions 请求；`metadata` 只用于 response object / 审计 / compact provenance，不转发上游；`reasoning` 参数未实现。
4. 调用内部上游 `POST /v1/chat/completions`；该 external exchange 经现有 recorder 写为一条 `.http` V3 cassette（`exchange_kind=model`，`exchange_role` 为 `primary_model_call` / `tool_followup_model_call` / `compact_model_call` 之一，`parent_exchange_id=entry:<response_id>`），并在有 ent audit store 时写一条 `upstream_exchanges` 关联（response id、request audit id、recorder request id、cassette path、route target、model、endpoint、status、时间戳）。本地 `/v1/responses` 入站请求本身同样录制为一条独立的 `.http` V3 cassette：`exchange_kind=entry`、`exchange_role=client_request`，在请求结束时经 `UpdateLogFile` 落盘，能从响应中解析出 response id 时其 `exchange_id` 记为 `entry:<response_id>`。因此一次本地执行产生「入站 entry cassette + 内部上游 model cassette」两条 cassette，后者以 `parent_exchange_id=entry:<response_id>` 指向前者。
5. 返回 OpenAI Responses 风格 response object，并写入 `responses` / `response_items` semantic state、`execution_events` 和 tool call 相关审计。

continuation 与 input items：

- `previous_response_id` 从 runtime store 加载历史 items 后继续对话，多轮只发增量 `input` 即可；store 复用同一实例时该 continuation 可跨 handler 重启。
- 未配置 server-side executor 的普通 `function` tool 默认 client-owned：function schema 转给内部 Chat Completions，模型返回的 Chat `tool_calls[]` 保存为 Responses `function_call` output item，客户端后续通过 `previous_response_id` + `input[]` 里的 `function_call_output` 继续。
- server-owned 执行（`responses_server.function_executors` 注册了同名 executor，或 provider 就绪的 hosted `web_search` / `mcp`）把模型请求的 `function_call` item 与其执行结果 `function_call_output` item **成对**写入 response output，`function_call` 在前；流式路径按同样顺序发出该 pair 的 `response.output_item.added` / `response.output_item.done`，因此流式 item 下标与最终 response 的 output 下标一致，每个被执行的 tool call 占两个 item。这与 `ledgerToChatMessages` 的重放规则一致（`function_call` → 带 `tool_calls` 的 assistant message，`function_call_output` → 与其配对的 `tool` message），所以含 server-side 工具调用的会话可以继续用 `previous_response_id` 续跑；只记录 `function_call_output` 会重放出没有前置 assistant 请求的孤立 `tool` message。
- `store` 语义：`force_store=true` 时始终落库；否则 `store:false` 的请求不落库，未传 `store` 视为落库。

流式：

- `stream:true` 返回 `text/event-stream`，最小事件序列为 `response.created`、`response.in_progress`、`response.output_item.added`、`response.content_part.added`、`response.output_text.delta*`、`response.output_text.done`、`response.content_part.done`、`response.output_item.done`、`response.completed`。本地 SSE writer 不写 `data: [DONE]` 哨兵；只有内部上游 Chat Completions SSE 的 `[DONE]` 会被读取端消费。
- 内部 chat 请求与转发路径的 usage 语义一致：流式（下游 `stream: true`）时 runtime 会带上 `stream_options: {"include_usage": true}`，因为 OpenAI-compatible 上游只在被要求时才在流里补 usage chunk（转发热路径的 `injectStreamOptions` 做的是同一件事）；非流式请求不带该字段。`response.completed` 里的 `usage` 直接取上游 chat 响应的 usage，不做本地估算，所以请求上游 usage 是拿到真实数字的前提。
- 上游单行 SSE 帧的读取上限是共享常量 `recordfile.MaxStreamLineBytes`（4 MiB，与录制端一致）：更大的单行帧（大工具参数增量、base64 内容增量）会让内部 chat 流直接以 `bufio.Scanner: token too long` 失败，而同一上游走原生透传路径不会失败，所以这个上限刻意不低于录制端。
- 简单文本输出是真实增量转发：边读内部 Chat Completions SSE，边输出 `response.output_text.delta`，完成后存储完整 response。`internal/responses/chatclient` 会把上游 SSE 聚合为内部 `ChatCompletionResponse`（文本 delta、function tool call delta、usage trailer）。普通 function tool 参数分片输出 `response.function_call_arguments.delta/done`；已注册 function executor、provider 就绪的 hosted `web_search` / `web_search_preview` 和 hosted `mcp` 的 stream tool loop 会输出 started 态 `response.output_item.added` 与完成/失败态 `response.output_item.done`，把 tool output 注入下一轮内部 Chat Completions，再继续最终文本 delta；tool_call events 会标记 `stream=true`。
- 未知 hosted 工具、非平凡 `tool_choice`、不支持的组合以及部分 auto compact 组合在写出 SSE 和调用上游之前返回包装的 `ErrIncrementalStreamUnsupported`，HTTP 层记录 `response.stream` fallback event 后转入 deferred SSE envelope。
- 已写出 SSE 之后的 runtime 错误会尽量追加最小 `response.failed` SSE，并保留 `response.stream` failed audit。
- 客户端取消/断连会传播到内部 Chat Completions 调用，并以 `cancelled` 状态写入 request/model_call audit、execution event 和 upstream exchange；对应 HTTP 状态为 499。

### 录制失败语义

- 本地 `/v1/responses` 的入站 entry cassette 是回放与审计的事实源。准备 cassette 失败时请求 **fail-closed**：在调用本地 runtime / 上游之前返回 500 `internal_error`（保持协议族错误封装），并写 `recording_prepare_failed` 系统事件（stage、request id、请求路径、脱敏原因；同一指纹合并 occurrence）。客户端不会收到 200 却没有任何 trace。
- 普通转发的录制准备失败使用同一语义：不联系上游，返回 500 `internal_error` 与通用文案并写 `recording_prepare_failed`。本地 runtime 内部 model call 的录制准备失败同样对客户端返回稳定 500 `internal_error` 与通用文案（不输出路径/底层错误），原始 cause 写日志与 `recording_prepare_failed` 事件。辅助失败行（selection failure、limit rejection、synthetic count_tokens、model-info）本身已经向客户端返回各自错误，它们的录制准备失败同样写该事件，不静默跳过。
- 录制准备成功之后的 finalize 失败（prelude 重写、trace 索引写入）与 parse job 入队失败发生在响应已经产生之后，不改变已经发回的响应语义；分别写 `recording_finalize_failed` / `recording_parse_enqueue_failed` 系统事件（fingerprint 去重，带 request id、cassette 路径与原因）。`recording_parse_enqueue_failed` 发生在 trace 索引建立之后，带真实 trace id；`recording_finalize_failed` 发生在 trace 行建立之前，生产路径通常没有 trace id，仅当调用方已预先知道 trace id 才携带（消息不渲染空的 `trace_id=`）。本地 entry finalize、内部 model call finalize 与透传 finalize 共用同一个 `internal/recorder` 事件出口，异步 finalize worker 失败也被覆盖。
- 容量类失败由 `capacity` 系统事件单一拥有：低磁盘/状态告警按状态跳变或 5 分钟窗口节流（`hard`/`unknown` 仍每次 fail-closed），写满/超限/低磁盘拒绝另写 `capacity`（`write_no_space` / `response_body_too_large` 等）；`recording_prepare_failed` / `recording_finalize_failed` 对 `errors.As(*capacityError)`（`recorder.IsCapacityError`）匹配的错误过滤、不重复写。`trace.min_free_bytes` 低磁盘/余量不可读与 `trace.response_body_limit_bytes` 响应超限是容量守卫分类的错误；ENOSPC/EDQUOT 等写盘错误在 prepare/finalize、本地 entry `writeHeader`/`writeBody`、透传响应写入、synthetic/辅助直写与内部 model call 响应写入中归类为 `write_no_space`。
- 响应已经开始写出之后的写盘失败无法撤回客户端响应：保持原响应（直接响应路径）。本地 Responses entry 的 separator/header/body 写入失败（ENOSPC/EDQUOT 或 EIO/EROFS 等非容量错误）会关闭并删除半成品 entry cassette、置内存中的 `meta.error` 并清空录制句柄，不再提交该 cassette；no-space 只写 `capacity` 事件，非容量写失败或删除失败另记日志并写 `recording_write_failed` 系统事件。透传 handler 的响应 separator/header/body 写入失败同样删除半成品、清空句柄且不索引，客户端已收到或继续接收的响应保持原样；synthetic `count_tokens`、model-info、selection-failure 与 limit-rejection 辅助直写失败也删除半成品，失败行仍向客户端返回各自原有错误或保留已写出的响应（`count_tokens` 维持原有 500 错误响应）。
- **例外：本地 runtime 内部 model call 的响应写入失败是 fail-closed**。其 separator/header/body 写入失败同样删除半成品、清空句柄且不索引截断的 exchange，并使该 model call 失败；客户端得到稳定的 500 `internal_error` + 通用文案 `Failed to record response for this request`（已写出 SSE 事件后以同码/同文案的 `response.failed` 收尾），**不包含 cassette 路径或 errno**。详细但已按 `redaction.MetadataText` 脱敏的 stage/路径/errno 只保留在 `Meta.Error`、`response.model_call` 审计消息、`upstream_exchanges.error_text` 与 `capacity`/`recording_write_failed` 系统事件中。所有系统事件的路径/原因按 `redaction.MetadataText` 脱敏；客户端断开或上游读错误不删除合法前缀 cassette，按既有 `meta.error` 语义保留索引。

## Codex 兼容

配置面 `responses_server.codex_compat`：`enabled`、`auto_inject_hosted_tools`（工具类型列表）、`inject_when_tools_absent`（默认 `true`）、`preserve_client_tools`（默认 `true`）、`default_tool_choice`（默认 `"auto"`）。启用后 handler 只在请求没有 `tools` 时注入 hosted tool，因此客户端工具始终保留；`preserve_client_tools` 目前只由 `config inspect` / `doctor` 暴露，handler 尚未消费它。注入类型只有 `web_search`（`web_search_preview` 归一为 `web_search`）：`auto_inject_hosted_tools` 里的 `mcp` 等其它取值不会注入任何工具。

最小兼容合约（原独立的 Codex 兼容性文档已并入本节）：

- Text create：接受 `model`、`instructions`、`input`、`store`、`metadata`；`model` 可由请求显式给出，省略时必须配置 `responses_server.default_model`。面向 Codex 建议显式 `store:true`，让 continuation 与审计有稳定状态。
- Streaming text：满足上文事件序列；复杂 compact/工具组合仍可能 fallback 到 deferred SSE。
- Function call and continuation：默认 client-owned，只有 `responses_server.function_executors.enabled=true` 且声明同名 executor 时才变成 server-owned opt-in 执行。
- Ordinary hosted `web_search` descriptor：`{"type":"web_search"}` / `{"type":"web_search_preview"}` 可被解析和审计；provider 未启用时普通 descriptor 不阻断 text create/stream，也不会暴露给上游；provider 就绪时映射为内部 function tool，由模型显式 tool call 后执行。
- Unsupported hosted tools：强制 `tool_choice` 为 `file_search` / `code_interpreter` / `computer_use_preview`（以及未就绪的 `mcp` / `web_search`）时返回稳定 OpenAI-style error envelope，`code` 为 `unsupported_tool`，message 含 `unsupported hosted tool "<tool>"`，并写不含 raw descriptor/payload 的 `tool_call_audits` rejected 记录。

Codex TOML 生成命令 `trajecta models codex-config <model>`：

- 离线运行，不探测上游、不运行真实 Codex、不读取真实 API key；支持全局 `--format text|json` 与可选 `--codex-config <path>`。
- JSON envelope 的 `command` 为 `models.codex_config`；`result.profile` 含 `model_provider`、`model`、`model_context_window`、`model_auto_compact_token_limit`。
- `result.provider.base_url` 由 `server.port` 与 `responses_server.path` 推导，`wire_api` 固定为 `responses`。
- profile 匹配顺序固定：先 `responses_server.model_profiles[].name` 整名匹配，再 `pattern` 通配匹配；两者都**大小写不敏感**（与路由的模型名匹配一致：声明 `gpt-4o` 的 target 也服务 `GPT-4O`），所以客户端换个大小写不会悄悄丢掉 profile 的 context window、compact 阈值与 `upstream_model` 改写。`name` 的「精确」指必须写全模型名，不是前缀/子串匹配。未匹配时命令仍成功，context window 与 compact token limit 输出 `0` 并给出 warning；`model_auto_compact_token_limit` 在有 context window 时保守回退为 `context_window_tokens` 的 80%。
- `result.diagnostics` 输出 matched profile、`runtime_profile_source` / `profile_precedence`、context/compact/output/reasoning 各 limit 的 `*_source`、`capability_source`，以及 `model_catalog` / `channel_models` drift。drift 读取应用库的策略随 driver 不同：SQLite 在库文件存在时直接读取；非 SQLite（含 Postgres）默认不连库，需要额外传 `--check-db`，否则输出 `unavailable`。
- 传入 `--codex-config <path>` 时只读解析该 TOML，检查 `[profiles.<model>]`、`[model_providers.trajecta]` 及关键字段漂移；文件缺失/不可读/解析失败只产生 diagnostics 与 warnings。

排障入口：`config inspect --format json` 看脱敏 effective config；`audit query --response-id ... --include-events --include-exchanges` 看 trace；Monitor Audit 页面与 MCP `responses_audit_trace` 复用同一事实源；`provider probe` / `provider probe-report` / `provider probe-apply` 检查与保守补全上游 API surface。离线 fixture 位于 `tests/fixtures/codex/`，`task test:codex-fixtures` 是 focused 离线 gate（校验 fixture inventory、JSON/NDJSON 结构、handler reachability 与最小 runtime/parser 对齐），不是真实 Codex e2e runner。

## Hosted tools

执行器注册表在 `internal/responses/tools/hosted/contract.go`：`Executor` 接口为 `Type()`、`Enabled(ToolContext)`、`ExecuteHostedTool(ctx, ToolContext, ToolCall)`；`Registry` 提供 `Register` / `Resolve(toolType)` / `List(ctx)`，工具类型常量为 `web_search`、`mcp`、`file_search`、`code_interpreter`、`computer_use_preview`。runtime 在 `New(...)` 时建立 registry，并通过 Option 装配 executor。

当前可执行：

- `web_search` / `web_search_preview`：provider 由 `internal/responses/tools/websearch` 提供，hosted executor 是 `internal/responses/runtime` 里的 `hostedWebSearchExecutor`（由 `registerWebSearchHostedExecutor` 经 `WithWebSearchProvider` 注册）。`tools.web_search.provider` 支持 `disabled`、`mock`、`searxng`；`enabled=true` 且 provider 非 disabled 时注册 hosted executor。普通 descriptor 只在模型显式 tool call 后执行；强制 `tool_choice` 但 provider 不可用时返回 `unsupported hosted tool "web_search"` 并写 rejected audit。
- `mcp`：由 `internal/responses/tools/mcp/executor.go` 提供，`tools.mcp.enabled=true` 且存在 enabled server 时经 runtime 的 `executeMCPToolCall` 执行（Streamable HTTP `tools/call`）。响应若是 `event:` / `data:` 包裹的 SSE，会取 `data:` 行作为 JSON-RPC 报文，该行的长度上限与 `max_result_bytes` 一致（不再受 `bufio.Scanner` 默认 64 KiB 影响）。支持 `bearer_token_env`、`enabled_tools` / `disabled_tools`、`default_timeout_ms`、`max_result_bytes`、安全错误与 redaction；映射给上游模型的 Chat tool 名为 `mcp_call`。执行结果与 lifecycle 写入 `tool_call_audits`。
- Server-side function executor：`internal/responses/functionexec` 的默认空 registry，YAML opt-in `responses_server.function_executors`；只对已注册的同名普通 `function` 做 server-owned 执行。类型为 `static_response` 与受限 `external_command`（不用 shell，默认不继承环境变量，stdin JSON 传入 tool call，stdout 作为 tool output，stderr 只进失败摘要并受截断上限保护）。

职责边界：Trajecta 服务端负责解析 `tools` / `tool_choice`、执行受控工具、timeout / result 上限 / redaction / safe error、写 `execution_events` 与 `tool_call_audits`，并对未启用或不支持的工具返回稳定 rejected/unsupported 错误而不是静默忽略。客户端（Codex / OpenAI SDK / Monitor）负责决定是否传 `tools`、配置 provider/base_url/wire_api/API key、展示 tool item 与引用/错误，以及任何人工确认交互。

Tool Matrix（仅当前为真的部分）：

| Tool | 当前状态 |
| --- | --- |
| `web_search` / `web_search_preview` | mock / SearXNG provider，non-stream 与 incremental stream tool loop 可执行，写 started/completed/failed audit。 |
| `mcp` | 配置化 Streamable HTTP `tools/call`，non-stream 与 incremental stream tool loop 可执行，写 lifecycle audit。 |
| `function`（server-side） | 默认 client-owned；YAML 声明同名 `static_response` / `external_command` 且启用后变 server-owned。 |
| `file_search` | 无执行器：强制调用返回 `unsupported_tool` 并写 rejected audit。 |
| `code_interpreter` | 无执行器：同上。 |
| `computer_use_preview` | 无执行器：同上。 |

所有工具的配置默认关闭；仓库自带 `config/config.yaml` 是集成测试模板，显式打开了 `codex_compat` 与 `tools.web_search`，并把 `tools.mcp.enabled` 设为 `true`，但 `servers: []`——hosted `mcp` executor 只在 `cfg.Enabled && enabledServers > 0` 时注册，因此该模板下 hosted `mcp` 实际不可用。生产部署应按需显式关闭或收紧。

## Compact 与上下文优化

- 显式 `POST /v1/responses/compact`：读取目标 response 的 continuation history，调用上游 Chat Completions 生成 `summary` output，把 compact response 存入 runtime store，并写 `response.compact` started/completed/failed events。后续 continuation 会停在 compact boundary，并把该 summary 作为 system message 注入。
- 自动 compact：`responses_server.auto_compact=true` 且带 `previous_response_id` 时，history item 数超过 `responses_server.compact_history_item_threshold` 会先生成 compact response，并写带 `auto_triggered` 的 `response.compact` event。匹配 `responses_server.model_profiles` 时，profile 的 `compact_history_item_threshold` 覆盖全局阈值。
- Token 预算：profile 的 `context_window_tokens` 与 `max_output_tokens` 参与预算；估算输入 token 加保留输出 token 超过 context window 时触发 `context_window_tokens` 原因的 auto compact。`max_output_tokens` 在客户端未显式传值时作为内部 Chat Completions `max_tokens` 默认值。
- estimator：默认是 `AdapterBackedTokenEstimator`，包装确定性保守计数器，adapter 失败会 fallback。profile 配了 `name` 或 `pattern`、`context_window_tokens`，未显式 `tokenize_counter.enabled=false`，且匹配 target 声明 `capabilities.tokenize=true` 时，HTTP provider `/tokenize` counter 会自动接入；显式 `enabled=true` 仍可强制启用。
- Profile 解析与 rewrite：先按 `name` 整名匹配，再按 `pattern` 通配匹配，两者都大小写不敏感；`internal/config.MatchResponsesModelProfile`（`config show`/`doctor`/模型列表用来报告生效 profile）与 runtime 的解析必须给出同一答案，门禁 `TestResponsesModelProfilesAgreeWithTheRuntime` 逐项比对两者。`upstream_model` 只改写内部 Chat Completions 请求的 model，外部 Responses `model` 保持客户端请求值或默认 model。
- Provenance：compact response 的 `metadata._gateway.compact` 写入 source/compact response id、source item 与 window 计数、安全 item refs（只含 id/type/status/role/call_id/name）、retained summary boundary、summary item ids、budget/trigger 与 auto/manual 标记，不含 raw prompt、summary 文本、function arguments 或 tool output。manual 与 auto compact 的 event 会引用/摘要该 metadata；`internal/responses/audit.QueryService.ListCompactProvenance` 提供 event 派生的安全 read model。
- Channel profile opt-in：显式 `responses_server.adopt_channel_model_profiles=true` 时，runtime 与 `models codex-config` 才会读取 enabled channel / enabled model / `profile_adoption_status=adopted` 且未声明 `supports_chat_completions=false` 的 channel model profile；显式 `responses_server.model_profiles` 始终最高优先，多 profile 冲突时保守跳过。

## 存储与保留策略

- runtime store：serve 装配时若 trace store 提供 ent client，使用 `runtime.NewEntStore`（表 `responses`、`response_items`）；否则退回 memory store。语义状态包括 response checkpoint、input/output item 与 `previous_response_id` 链，是 `/v1/responses/{id}/input_items` 的数据来源。
- `force_store=true` 时所有 response 都落库；否则遵循请求的 `store` 字段（未传视为落库）。
- 审计写入语义：`request_audits`（入站 envelope，含 accepted/completed/failed/rejected/cancelled 状态）、`execution_events`（只有 `response.request`、`response.model_call`、`response.tool_call`、`response.stream`、`response.compact` 五种 event type；路由决策写在 cassette event 而不是 execution event 里）、`upstream_exchanges`（semantic response 与 `.http` cassette / trace id / route target 的关联）、`tool_call_audits`（hosted/server-side tool 的持久 read model）；`routing.settings` 存于 `app_settings`。本地执行时入站 exchange 记为 `exchange_kind=entry` / `exchange_role=client_request`，内部上游 chat exchange 的 `parent_exchange_id=entry:<response_id>`。其中同一 HTTP 请求的 `execution_events` 与 `tool_call_audits` 由 `audit.BatchRecorder` 在请求 context 内缓冲（handler、runtime 与内部 Chat Completions 适配器共享同一缓冲），达到默认 16 条阈值或请求结束时通过 `EntAuditor.RecordExecutionEvents` 在单个事务里批量写入；入缓冲时即确定 `request_audit_id`、`occurred_at`/`created_at` 与 tool call id，顺序与字段与原逐条写入一致。请求结束前先冲刷已缓冲事件再执行 `Completed`/`Rejected`（保留 `Completed` 对 `response_id` 的回填语义）；错误/取消路径同样冲刷（detached context），失败批次按 3 次、25ms 起退避重试并保留缓冲供下次重试。`request_audits` 的 Accepted/Completed/Rejected 与 `upstream_exchanges` 仍同步写。表清单、存储分层与事实源边界由 [STORAGE_AND_DEPLOYMENT.md](./STORAGE_AND_DEPLOYMENT.md) 拥有。
- 代码中没有针对 Responses semantic/audit 表的 TTL 或定期清理逻辑，保留策略由底层数据库与部署决定。运维细节见 `./STORAGE_AND_DEPLOYMENT.md` 与 `./POSTGRES_OPERATIONS.md`。

审计查询面（都复用同一个 `internal/responses/audit.QueryService`）：

- CLI：`audit query`（别名 `audit responses`）按 `--response-id` / `--request-audit-id` / `--client-request-id` / `--conversation-id` 查询 trace，`--include-events` / `--include-exchanges` / `--include-tools` 控制返回内容；`--list` 配合 `--status`、`--operation create|compact|input_items` 返回 request audit 摘要列表。`audit tool-calls` 查询 `tool_call_audits` read model。
- Monitor：`/api/responses/audit/trace` 与 `/api/responses/audit/tool-calls`。
- MCP：`responses_audit_trace` 与 `responses_audit_tool_calls` 只读工具。

## 配置项总览

`responses_server` 真实字段（`internal/config/config.go`，附代码内置默认值）：

| 字段 | 类型 | 说明与默认值 |
| --- | --- | --- |
| `default_model` | string | 请求未带 `model` 时使用；配置与请求都为空则无法解析模型。 |
| `force_store` | bool | 默认 `false`；为 `true` 时忽略请求的 `store:false`；仓库模板设为 `true`。 |
| `max_request_body_bytes` | int64 | `<=0` 时用内置默认 64 MiB（`64<<20`）；仓库模板设为 67108864。 |
| `path` | string | 默认 `/v1/responses`。 |
| `auto_compact` | bool | 默认 `false`；仓库模板设为 `true`。 |
| `compact_history_item_threshold` | int | `<=0` 表示不按 item 数触发；仓库模板设为 80。 |
| `model_profiles[]` | list | 每项：`name`、`pattern`、`context_window_tokens`、`max_output_tokens`、`tool_output_token_limit`、`model_reasoning_effort`、`compact_history_item_threshold`、`upstream_model`、`tokenize_counter{enabled,upstream_id,timeout}`。 |
| `adopt_channel_model_profiles` | bool | 默认 `false`；开启后允许 channel model profile 作为 runtime profile 补充源；仓库模板设为 `true`。 |
| `function_executors` | object | `enabled`（默认 `false`）、`timeout`（默认 `5s`）、`max_result_bytes`（默认 64 KiB）、`redaction.arguments`、`redaction.output`、`executors[]`。 |
| `function_executors.executors[]` | list | 每项：`name`、`type`（`static_response` \| `external_command`）、`enabled`、`output`、`command`、`args`、`timeout`、`env`、`env_allowlist`、`process{working_dir,require_absolute_command,allowed_command_dirs,reject_root}`。 |
| `codex_compat` | object | `enabled`、`auto_inject_hosted_tools`、`inject_when_tools_absent`（默认 `true`）、`preserve_client_tools`（默认 `true`）、`default_tool_choice`（默认 `"auto"`）。 |

工具循环上限不是配置项而是代码常量：`responsesruntime` 的 `Config.MaxToolIterations` 默认 4，超过后请求以 `MaxToolIterationsError` 失败。`model_profiles[].tool_output_token_limit` 与 `model_reasoning_effort` 只被 `models codex-config` 读取，runtime 本身不使用它们。

相关但不在 `responses_server` 下的配置：`tools.web_search`（`enabled`、`provider`、`max_results`、`base_url`、`timeout_ms`、`user_agent`）、`tools.mcp`（`enabled`、`default_timeout_ms`、`max_result_bytes`、`servers[].{id,label,url,bearer_token_env,enabled_tools,disabled_tools,enabled}`）。大部分可选字段有对应 `TRAJECTA_RESPONSES_*` 环境变量覆盖（例如 `..._DEFAULT_MODEL`、`..._FORCE_STORE`、`..._MAX_REQUEST_BODY_BYTES`、`..._PATH`、`..._AUTO_COMPACT`、`..._COMPACT_HISTORY_ITEM_THRESHOLD`、`..._FUNCTION_EXECUTORS_*`、`..._CODEX_COMPAT_*`），没有 `TRAJECTA_RESPONSES_ENABLED`；`adopt_channel_model_profiles` 与 `model_profiles[]`（含 `tokenize_counter.*`）没有环境变量覆盖，只能通过配置文件设置。完整配置与部署方式见 `./README.md`、`./PROXY_USAGE_EXAMPLES.md` 与 `./DEVELOPMENT.md`。

## 非目标与未实现

- `file_search`、`code_interpreter`、`computer_use_preview` 没有真实执行器：只做稳定拒绝与 rejected audit，不伪造 citation、chunk、code output 或 computer-use 副作用。
- MCP 只有 `tools/call` 执行：`tools/list` discovery 缓存、resources/prompts、OAuth token 管理、approval、long-running calls 均未实现。
- 复杂跨轮/混合工具/cancel 的完整 stream lifecycle 未完成：auto compact 后未知工具、非平凡 `tool_choice` 和复杂组合仍 fallback 到 deferred SSE envelope。
- 完整 context optimization 未实现：目前只有 item-count 阈值、基于 context window 的 token 预算、estimator 与 `/tokenize` counter。
- 没有通用 `GET /v1/responses/{id}` HTTP 合约：只有 `/v1/responses/{id}/input_items` 子资源。
- native Responses 只做直通代理，不做 semantic interposition；本地 runtime 也不会被用作 native target 的 Chat Completions backend。
- 没有独立的 compact read model schema 与 HTTP/CLI 查询 surface：provenance 目前内嵌在 response metadata 并由 execution events 派生。
- 没有 semantic execution replay：replay 仍只针对 `.http` cassette，不依赖 execution events 或 semantic DB。
- Provider 全自动 onboarding 未完成：手动 `provider probe` / `probe-report` / `probe-apply` 与按模型接口自动识别（`POST /api/provider-model-detect`，写回三态 `supports_*`）已可用，但没有完整的批量 onboarding 与自动修复策略；channel 级 capability 仍来自显式配置或探测建议。
- `external_command` 只有轻量 process policy（`working_dir`、`require_absolute_command`、`allowed_command_dirs`、`reject_root`），没有 root/container 级沙箱。
- SQLite 应用 schema 走启动期 store init 而非版本化迁移；`auth` 在 SQLite 上使用独立的 `schema_migrations` namespace，在 Postgres 上则与 application schema 共享同一 namespace。Postgres 独立 auth namespace 未实现。
- 本地 `/v1/responses` 入站请求**会**录制为 `exchange_kind=entry` / `exchange_role=client_request` 的 V3 cassette，但它不是 external upstream exchange：`upstream_exchanges` 只关联内部上游 Chat Completions 调用（其 `parent_exchange_id=entry:<response_id>` 指回该入站 cassette）。
- 本地 Responses 编排与转发协议转换是不同路径；后者默认对非流式 chat/messages/gemini 提供原生优先的兜底，见 [协议转换](./PROTOCOL_CONVERSION.md)。
- 渠道 `mode: responses_server` 不会被当作行为开关：它只是描述性/校验元数据，native 与本地由按模型的 capability 决定。
