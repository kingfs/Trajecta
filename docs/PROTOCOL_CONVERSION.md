# 协议转换

Trajecta 默认优先**模型直通**：客户端协议与上游原生协议一致时，请求字节原样转发，不做任何转换。协议转换默认开启（`router.selection.protocol_conversion: true`），但只在没有可被选中的原生候选时兜底：把请求/响应在四种协议之间翻译。需要恢复“仅直通”的历史行为时显式设置 `protocol_conversion: false`。

转换引擎固定为 `xir`（`pkg/xir/convert` 的 Exchange IR hub）。`router.selection.protocol_conversion_engine` 仅接受 `xir`（省略等价于 `xir`）；`legacy` 引擎与 `pkg/protocolconvert` 已在本版本删除，传 `legacy` 会在 `config.Load` 时被拒绝。转换只处理非流式请求；loss 会映射到现有的 `protocol_conversion`/`protocol_conversion_response` cassette 事件。

回退操作：`legacy` 引擎已删除，回退只能回滚到上一个 release；cassette 格式与录制语义不受转换实现影响。

`xir` 引擎的语义策略（1.0 默认切换时确定）：

- 未知/未建模的协议成员（例如 Responses envelope 的 `created_at`）不再 fatal：丢弃并以 loss 台账记录，避免真实 Responses 响应整条 502。
- 响应侧的 sealed/encrypted reasoning（thinking、`redacted_thinking`、`encrypted_content`、`thoughtSignature`）降级为**丢弃 + 台账**；请求侧保持 fatal，协议私有字节仍不外传、不重签。
- 转 Messages 时总是补必填 `max_tokens`（缺省 4096，`max_completion_tokens` 优先）。
- `n`、`logit_bias`、未知 `tool_choice`、`stream` 的字符串/数字拼写不再静默丢弃：能携带的携带（Chat `n`/`logit_bias`，Gemini `candidateCount`），不能携带的 fatal 拒绝，`stream` 的任意拼写都按流式拒绝转换。
- Gemini 源的工具调用合成确定性 id（`call_1`…），工具结果与调用 id 配对；多个 candidate 转为多个 Chat choice。

| 协议 | 客户端入口 | 上游路径 |
| --- | --- | --- |
| `chat_completions` | `/v1/chat/completions` | `/v1/chat/completions` |
| `responses` | `/v1/responses`（**不参与热路径转换**） | `/v1/responses` |
| `messages` | `/v1/messages` | `/v1/messages` |
| `gemini` | `/v1beta/models/{model}:generateContent` | 同左；Vertex 由上游解析器展开为 publishers/projects 资源路径 |

## 热路径支持矩阵

转换在**非流式**请求上生效，且只发生在客户端入口是 chat / messages / gemini 时：

| 客户端入口 | 可转换到的目标 |
| --- | --- |
| `/v1/chat/completions` | responses、messages、gemini |
| `/v1/messages` | chat_completions、responses、gemini |
| Gemini `generateContent` | chat_completions、responses、messages |
| `/v1/responses` | **不转换**：交给本地 Responses runtime（native 直通或其自身的 Chat Completions 编排），转发路径不会把 Responses 原始请求发给不承接它的上游 |

`gemini` 覆盖 Google AI Studio 与 Vertex（`publishers/google/models` 等资源前缀由 `internal/upstream` 的 `BuildURL` 展开；转换只产出紧凑的 surface path，不自己拼 project/location/publisher）。

## 决策：Plan 与直通优先

`protocolconvert.Plan(client, caps, mode)` 给出三种结果：

- `passthrough`：上游原生支持客户端协议，字节直通。两种模式下都优先于转换。
- `convert`：上游不支持客户端协议，但支持某个可转换协议，按 `chat_completions > responses > messages > gemini` 选第一个。
- `reject`：上游一个可转换协议都不支持，或 `mode=passthrough_only`。

`PlanForRequest` 额外把**流式请求**变成 `reject`：流式转换必须逐帧翻译，聚合式重编码会破坏增量交付，属于明确的非目标（见下）。

热路径的选择规则是**硬优先**，不是成本启发式：`internal/router` 先按入口/模型/能力/健康/排除过滤出候选，只要其中还有一个**原生**候选，转换候选就完全退出本轮比较；只有原生候选全部不可用（熔断、并发、排除、协议不支持）时，才用转换候选兜底。因此原生通道健康时请求字节始终不变，同一请求不会因为延迟波动在“直通”和“转换”之间摆动。sticky binding 也遵守同一规则：绑定的转换目标在存在可用原生候选时会被移出候选集并重新绑定。

上游能力由 `internal/upstream.ResolvedUpstream.ProtocolCapabilitiesForModel` 派生：Anthropic 渠道为 `messages`，Google/Vertex 渠道为 `gemini`，OpenAI 兼容渠道按 `SupportsChatCompletionsAPIForModel` / `SupportsResponsesAPIForModel` 声明（每模型 `supports_*` 覆盖优先）。通过本地 Responses runtime 服务 `/v1/responses` **不计入**原生 `responses` 能力——那本身就是一次转换。

## 引擎与能力边界

生产调用使用 `pkg/xir/convert` 的 Strict 策略，拒绝流式转换；转发入口只开放 chat/messages/gemini，不能由库支持 Responses 推断 `/v1/responses` 参与转发转换。

XIR 的多模态、语义字段和工具支持取决于协议对；`image_url`、`input_audio`、`reasoning_effort`、`n>1` 等按 XIR 的实际能力处理，不沿用已删除引擎的拒绝清单。Strict 策略拒绝无法保留的内容，不猜测 provider 私有语义。密封/签名内容必须保持协议要求的字节，不承诺跨协议完整等价。

以 `internal/proxy/protocol_conversion_xir.go` 的生产调用与 `pkg/xir/convert` 的转换测试为依据。

配置、代理接入和拒绝策略在本篇维护，其他文档只保留摘要与链接。

## 热路径接入

- 请求：按 `Plan` 判定后转换 body 与上游路径，并按目标协议修正头（Anthropic `anthropic-version` 默认与 `anthropic-beta` 隔离、Gemini `?key=` 转 `x-goog-api-key`、`Content-Type: application/json`）。客户端 query 不带到上游（协议作用域的 query 由客户端协议拥有）。
- 失败分类：请求侧转换失败是**客户端可确定的**失败，代理返回 `400 protocol_conversion_unsupported`；它只尝试本轮剩余候选（可能有原生直通），不消耗退避重试预算，不更新目标健康/熔断（只释放并发名额）。响应侧转换失败发生在一次成功的上游调用之后，按上游成功计健康，但客户端收到错误 envelope（502）。
- 错误响应（非 2xx）与空 body 的成功响应不转换，原样透传：错误 body 是 provider 特有的诊断，经 IR 会变成空壳；空 body 没有可翻译的内容。
- 响应转换全量缓冲，上限与请求体上限一致（默认 64MiB），超限按转换失败处理；读失败会关闭上游 body。
- 录制：cassette 记录**客户端可见的请求**与**转换后的响应**（即客户端实际看到的字节），V3 格式不变；转换在 cassette 中以 `protocol_conversion` 事件记录（协议对、wire model、请求侧 warning 字段），响应侧 warning 以 `protocol_conversion_response` 事件记录。因此 cassette 记录的是“客户端视角的合成交换”，不是实际发往上游的字节；排障时上游路径由 `protocol_conversion` 的协议对推导。
- 顺序：请求先转换、再做 secret masking（掩码作用于实际上游字节）；响应先转换、再做 stand-in 还原。
- `/v1/responses` 入口不进入转换（见矩阵）；本地 Responses runtime 的 chat 后端检查保持 native-only。
- Monitor 的 `POST /api/routing/inspect` dry run 与热路径共用同一套候选过滤：转换候选的 `upstream_endpoint` 报告实际 wire 协议，`RoutePlan.protocol_conversion` 给出 `client_protocol` / `upstream_protocol`；流式请求不会报告转换。

## 验证

`pkg/protocolconvert` 的测试覆盖：四种协议请求/响应全矩阵（文本、模型、finish reason）、工具调用与工具结果的双向映射、Anthropic system block 数组、Chat→Responses 的 item 形状、tool_choice 四种拼写、Chat→Gemini / Gemini→Chat 工具流、结构化多模态拒绝、语义字段 fatal、流式拒绝、模型名校验；`internal/proxy` 覆盖端到端 Messages→Chat 文本与工具循环、400 且不污染健康、Responses 入口不转换；`internal/upstream` 覆盖 Vertex express/project 的转换短路径展开。

**跨引擎 parity**：`legacy` 引擎与 `pkg/protocolconvert` 已删除，相关 parity 测试同步移除；xir 的转换测试是唯一契约。

`legacy` 引擎删除后，`xir` 的接受/拒绝决策即生产行为；此前的“xir 放行而 legacy 拒绝”的能力扩张成为唯一行为。
