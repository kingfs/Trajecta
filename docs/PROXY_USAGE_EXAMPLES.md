# 代理使用示例

本文给出把 OpenAI SDK、OpenAI Responses / Codex、Claude Code 等客户端接到本地 Trajecta 代理的最小可用示例。所有示例指向同一台代理：proxy 监听 `8080`，Monitor 监听 `8081`（见 `config/config.yaml`）。

代理 API 需要个人 token，认证方式是 `Authorization: Bearer <token>`；代理入口只校验这个 header，不校验 `x-api-key`。token 可在 Monitor 的 `Tokens` 页面创建，也可用 CLI 创建，完整 token 只在创建时输出一次。

## 前置条件：本地启动

`config/config.yaml` 是 Postgres-first 配置，`database.dsn` 为空，直接 `task run` 无法启动。二选一：

```bash
# 方式一：导出 Postgres DSN，继续使用 config/config.yaml
export TRAJECTA_DATABASE_DSN='postgres://user:pass@host:5432/trajecta?sslmode=disable'
task run

# 方式二：改用本地 SQLite 配置（CONFIG 是 Taskfile 变量；直接运行二进制时用 -c 指定配置）
CONFIG=config/examples/local-sqlite.yaml task run
```

首次使用需要先有用户，再签发 token（`auth create-token` 只会为已存在的启用用户签发）：

```bash
go run ./cmd/trajecta -c config/examples/local-sqlite.yaml auth init-user --username admin --password 'change-me'
go run ./cmd/trajecta -c config/examples/local-sqlite.yaml auth create-token --username admin --name local-dev
# 需要最小权限/限速时：只允许指定模型，并限制每分钟请求数
go run ./cmd/trajecta -c config/examples/local-sqlite.yaml auth create-token --username admin --name limited --allowed-models gpt-4o-mini,claude-sonnet-4-5 --rpm-limit 60
```

后续示例统一使用这两个 shell 变量；如果 `server.port` 不是 `8080`，请同步修改它们以及 SDK 的 `base_url`：

```bash
export TRAJECTA_URL=http://localhost:8080
export TRAJECTA_TOKEN=sk-xxx
```

## 入口与端口

代理先归一化客户端请求路径，再决定路由、录制与转发：

| 客户端入口 | 归一化 endpoint | 用途 |
| --- | --- | --- |
| `/v1/chat/completions` | `/v1/chat/completions` | OpenAI-compatible Chat Completions |
| `/v1/responses`、`/responses` | `/v1/responses` | OpenAI Responses / Codex |
| `/v1/messages`、`/anthropic/messages`、`/anthropic/v1/messages` | `/v1/messages` | Anthropic Messages / Claude Code |
| `/anthropic/messages/count_tokens`、`/anthropic/v1/messages/count_tokens` | `/v1/messages/count_tokens` | Anthropic token 计数 |
| `/v1/tokenize` | `/tokenize` | vLLM 分词 |
| `/v1/detokenize` | `/detokenize` | vLLM 反分词 |
| `/v1/models` | `/v1/models` | 聚合的 OpenAI-compatible 模型列表 |
| `/v1/models/{id}` | `/v1/models/{id}` | 单模型详情（从聚合列表与模型 registry 合成，不转发上游）；id 大小写不敏感，两者都不命中时返回 404 `model_not_found` |
| `/api/show`（Ollama） | `/api/show` | Ollama 模型详情（从聚合列表与模型 registry 合成，不转发上游）；请求体按 Ollama 现行文档读 `model` 字段，同时兼容旧的 `name` 字段，两者都为空时 400 `missing_model`，模型不可路由且 registry 未命中时 404 `model_not_found`（错误体是 Ollama 的 `{"error":"<message>"}` 形状） |
| `/v1/embeddings` | `/v1/embeddings` | 只被分类，不可路由：`pkg/llm.AdapterFor` 没有 embeddings adapter，路由判定的 `supportsPath` 因此永远返回 false |

`/v1/models` 与 `/v1/models/{id}` 返回的是 OpenAI 模型对象，字段集会带上 `id`、`object: "model"`、`created` 与 `owned_by`：`created` 由 OpenAI 的模型 schema 要求（类型化客户端会校验它），而代理并不跟踪每个模型的发布时间，因此所有条目统一取固定值 `1735689600`（2025-01-01T00:00:00Z，`aggregatedModelCreatedAt`），让同一份配置的响应保持稳定。

模型名在编译进二进制的 `go-llm-specs` registry（主 ID 或别名）中命中时，条目还会带上模型元数据：容量以 `context_length`、`max_model_len`、`max_output` 以及扁平的 `context_window`、`max_output_tokens` 输出，`top_provider` 另提供 `context_length` 与 `max_completion_tokens`；模态以 `architecture.modality`、`architecture.input_modalities`、`architecture.output_modalities` 以及扁平的 `input_modalities`、`output_modalities` 输出，扁平列表与 `architecture` 下的列表同源。未知模型的条目只保留 `id`、`object`、`created`、`owned_by`，不猜测上下文、输出上限或模态。这些字段是发现工具的候选元数据，不参与路由或准入。

入口归一化、各协议族的 endpoint 覆盖与 provider 能力要求的完整矩阵见 [协议族与上游 Provider](./PROTOCOLS_AND_PROVIDERS.md) 与 [协议参考](./protocol-reference/implemented-protocols.md)。

原生 Messages 上游优先；非流式请求在没有可选原生候选时可兜底转换。严格透传可设置 `router.selection.protocol_conversion: false`，见 [协议转换](./PROTOCOL_CONVERSION.md)。

请求里的 `model` 必须由至少一个已启用渠道提供，否则请求被拒绝；缺失模型回退策略见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md)。

## 查询模型

```bash
curl -H "Authorization: Bearer ${TRAJECTA_TOKEN}" \
  "${TRAJECTA_URL}/v1/models" | jq
```

## OpenAI-Compatible Chat Completions

非流式（`gpt-4o-mini` 取自 `config/examples/local-sqlite.yaml`，请替换成你的上游实际提供的模型）：

```bash
curl "${TRAJECTA_URL}/v1/chat/completions" \
  -H "Authorization: Bearer ${TRAJECTA_TOKEN}" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"1+1=? Just answer with a number."}],"max_completion_tokens":64}'
```

流式：

```bash
curl -N "${TRAJECTA_URL}/v1/chat/completions" \
  -H "Authorization: Bearer ${TRAJECTA_TOKEN}" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"讲一个20字笑话"}],"max_completion_tokens":128,"stream":true,"stream_options":{"include_usage":true}}'
```

对 `/v1/chat/completions` 的流式请求，代理会在缺失或未开启时补上 `stream_options.include_usage=true`，使流式 trace 也能记录 usage。

## OpenAI SDK

SDK 通常把 `api_key` 放到 `Authorization: Bearer <api_key>`，因此把个人 token 填进 `api_key`，并把 `base_url` 指向代理的 `/v1`：

```python
import os
from openai import OpenAI

client = OpenAI(
    base_url=os.getenv("TRAJECTA_BASE_URL", "http://localhost:8080/v1"),
    api_key=os.environ["TRAJECTA_TOKEN"],
)

resp = client.chat.completions.create(
    model="gpt-4o-mini",
    messages=[{"role": "user", "content": "ping"}],
)
print(resp.choices[0].message.content)
```

## OpenAI Responses / Codex

`/v1/responses` 和别名 `/responses` 都被无条件接受。Codex 的 `base_url` 指向 `http://localhost:8080/v1`（请求 `/v1/responses`）或根地址 `http://localhost:8080`（请求 `/responses`）都命中同一入口：

```bash
curl "${TRAJECTA_URL}/v1/responses" \
  -H "Authorization: Bearer ${TRAJECTA_TOKEN}" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o-mini","input":"ping"}'
```

同一个 endpoint 按**模型**在两个执行方式之间二选一，没有 YAML 开关：

1. 原生 Responses 上游：模型声明了 Responses 能力时，请求透传给该上游的 `/v1/responses`。
2. 本地 Responses runtime：模型只声明 chat completions 能力时，由本地 runtime 把请求编排成对上游 `/v1/chat/completions` 的调用；该执行方式始终可用。

要整体关闭本地翻译，在 Monitor 的 Routing 设置里把 `responses_strategy` 设为 `native_only`。按模型的能力判定、`responses_strategy` 的完整取值与配置来源见 [本地 Responses Runtime](./RESPONSES_RUNTIME.md) 与 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md)。

## Claude Code / Anthropic Messages

Claude Code 走 Anthropic Messages 协议，base URL 指向代理根地址 `http://localhost:8080` 即可，它会自行请求 `/v1/messages`；`/anthropic/messages` 与 `/anthropic/v1/messages` 也都归一化到 `/v1/messages`。认证仍使用 Trajecta 的个人 token：代理入口只接受 `Authorization: Bearer <token>`。

手工 curl 示例（模型名取自 `config/examples/anthropic.yaml`）：

```bash
curl "${TRAJECTA_URL}/v1/messages" \
  -H "Authorization: Bearer ${TRAJECTA_TOKEN}" \
  -H "Content-Type: application/json" \
  -H "anthropic-version: 2023-06-01" \
  -d '{"model":"claude-3-5-sonnet-latest","max_tokens":64,"messages":[{"role":"user","content":"ping"}]}'
```

原生 Messages 上游优先；没有可选原生候选时，默认开启的非流式兜底转换可能选择其他协议。若需严格透传，设置 `router.selection.protocol_conversion: false`，见 [协议转换](./PROTOCOL_CONVERSION.md)。

## 常见排查

不同上游即使标称 OpenAI-compatible，也可能只支持部分 endpoint 或有更严格的消息规则。常见排查顺序：

1. 确认 client base URL 是否重复了 `/v1`：SDK 的 `base_url` 到 `/v1` 为止，Claude Code 用根地址。
2. 确认请求的 endpoint 是否被目标上游支持，以及 `model` 是否由已启用渠道提供。
3. 在 Monitor 的 `Routing` / `Events` / trace detail 查看选中路由与 provider 错误，见 [Monitor 使用指南](./MONITOR_GUIDE.md)。
4. 用 [协议参考](./protocol-reference/README.md) 判断是否协议族不匹配。

相关文档：接入与凭据管理见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md)，协议族与 provider preset 见 [协议族与上游 Provider](./PROTOCOLS_AND_PROVIDERS.md)。

## 客户端可见的错误码

代理的失败响应是 JSON envelope（`internal/proxy/errors.go` 的 `proxyErrorEnvelope`，一般经 `writeProxyError` 写出），其中 `code` 字段是客户端要分支处理的稳定标识。下表是**完整**集合：每个 `writeProxyError` 调用点的字面量、每个手工构造 envelope 的 `proxyErrorEnvelope` 调用点字面量（目前只有 chaos 注入），以及 `router.SelectionFailureReason` 可能透传的每个选择失败原因（`internal/router/router.go` 的 `SelectionFailure*` 常量）。`TestClientVisibleErrorCodesAreDocumented` 与 `TestClientVisibleErrorCodeStatusesAreDocumented` 逐行比对代码与下表（码与 HTTP 状态两列都比），因此新增或删除错误码、或改变某个码的状态而不更新文档，都会让测试失败。

<!-- trajecta:client-error-codes:start -->
| 错误码 | HTTP 状态 | 含义 |
| --- | --- | --- |
| `request_body_too_large` | 413 | 请求体超过 `responses_server.max_request_body_bytes` |
| `invalid_request_body` | 400 | 读取请求体失败、请求体不是合法 JSON，或受限 API token 的模型调用请求体顶层 `model` 键重复/大小写变体导致模型不唯一 |
| `missing_model` | 400 | 请求没有给出模型名 |
| `model_not_found` | 404 | `GET /v1/models/{id}` 的 id 既不可路由、也不在模型 registry 里（详情视图不再为任意 id 合成模型对象） |
| `model_not_enabled` | 404 | 模型已在某个供应商同步到，但在所有供应商上都未开启；启用后即可路由（不会发往上游） |
| `model_unknown` | 404 | 没有任何供应商声明该模型；先在供应商页同步模型并开启，或检查模型名 |
| `model_not_allowed` | 403 | 当前 API token 的 `allowed_models` 白名单不允许该模型（也不允许任何解析后的目标模型），或受限 token 的模型调用无法解析出模型（fail-closed）；按路由器同一有效请求模型解析（路径模型优先），在鉴权后、选路与录制前本地拒绝，不访问上游 |
| `invalid_api_key` | 401 | 代理入口的 `Authorization: Bearer <token>` 缺失或不匹配 |
| `rate_limited` | 429 / 503 | 本地并发 limit 拒绝（429 事件 `limit.concurrency_rejected`，带 `Retry-After`；等待队列饱和时 503 事件 `limit.queue_saturated`）或 API token 的 `rpm_limit` 超限（429，带按窗口计算的 `Retry-After`，不落 trace） |
| `retry_queue_saturated` | 503 | 上游重试等待队列饱和，放弃本次请求 |
| `no_supporting_target` | 502 | 没有任何 target 能为该模型与 endpoint 提供服务 |
| `all_targets_open` | 502 | 全部候选 target 都处于熔断打开窗口 |
| `all_targets_excluded` | 502 | 路由决策排除了所有候选 |
| `all_credentials_quota_exhausted` | 429 | 多 key 渠道的全部凭据都处于供应商插件判定的额度/余额冷却中；透传、native 与本地 Responses 都返回该码，响应带 `Retry-After`（最早冷却结束时间），不发往上游 |
| `nil_request` | 502 | 选择器收到空请求（内部调用路径） |
| `unknown` | 502 | 选择失败但没有更具体的归因 |
| `upstream_error` | 502 | 上游返回错误（报文里是最后一次失败的错误文本） |
| `protocol_conversion_unsupported` | 400 | 已启用协议转换，但请求含有 IR 无法承载的内容（多模态、思考块、`response_format`、`reasoning_effort` 等）；请求在本地被拒绝，未发往上游 |
| `local_responses_unavailable` | 502 | `/v1/responses` 需要本地 runtime 但它不可用 |
| `internal_error` | 500 | 代理内部错误（记录 cassette 失败、序列化失败等） |
| `proxy_not_configured` | 503 | 代理 handler 未初始化时，进程内信任调用（Monitor 调试台的 `POST /api/playground/run`）返回；不会出现在普通 HTTP 转发路径 |
| `chaos_injected` | 动态（chaos 规则的 `status_code`，未设置时 500；`chaosStatusCode` 只把 <100 或 >999 归一为 500） | chaos 故障注入按规则返回的合成上游错误（响应带 `X-Trajecta-Chaos: injected`） |
<!-- trajecta:client-error-codes:end -->

录制准备阶段失败（普通转发、本地 `/v1/responses` 入口与内部 model call）会 fail-closed 返回 500 `internal_error` 与通用文案，并写 `recording_prepare_failed` 系统事件；响应已经产生后的 finalize 失败与 parse job 入队失败保持原响应，写 `recording_finalize_failed` / `recording_parse_enqueue_failed` 系统事件（finalize 失败发生在 trace 建立前，通常无 trace id，带 request id 与 cassette 路径；parse 入队失败带 trace id）。容量类失败只写 `capacity` 事件、不再重复写 `recording_*`：除 `trace.min_free_bytes` 低磁盘/余量不可读与 `trace.response_body_limit_bytes` 响应超限外，录制写入过程中的 `ENOSPC`/`EDQUOT`（Windows 等价 `ERROR_DISK_FULL`/`ERROR_HANDLE_DISK_FULL`）归类为 `write_no_space`——prepare/finalize 写失败关闭并删除半成品 `.http`；透传响应 separator/header/body、本地 Responses entry 的 separator/header/body、synthetic `count_tokens`/model-info、selection-failure/limit-rejection 辅助直写与内部 model call 响应写入失败同样关闭并删除半成品 cassette、清空录制句柄且不提交/不索引（no-space 只写 `capacity`，EIO/EROFS 等非容量写失败或删除失败另写 `recording_write_failed` 系统事件，事件路径/原因按 `redaction.MetadataText` 脱敏）；客户端已收到或继续接收的响应保持原样（本地 entry `writeBody` 继续置内存 `meta.error` 并记日志；synthetic `count_tokens` 维持原有 500 错误响应）；内部 model call 响应写失败是 fail-closed 例外：使该 model call 失败，并通过 `runtime.RecordingWriteError` 只向客户端返回稳定 500 `internal_error`/通用文案（流式已写出事件后以同码/同文案 `response.failed` 收尾），不暴露 cassette 路径或 errno，脱敏明细只进 `Meta.Error`、审计与系统事件；客户端断开或上游读错误保留合法前缀 cassette。完整语义见 [RESPONSES_RUNTIME.md](./RESPONSES_RUNTIME.md#录制失败语义) 与 [STATE_MACHINES.md](./STATE_MACHINES.md)。

转发失败同时会在 cassette 的 routing 事件里记录对应的 `reason` / 事件类型，因此同一个失败既能按上面的 `code` 处理，也能在 Monitor 的 Routing / Events 视图里追因。
