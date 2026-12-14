# XIR 逻辑结构（`pkg/xir/schema`）

> 本文由 `go test ./pkg/xir/schema -run TestStructureDoc -update` 从代码生成，请勿手改。
> 描述的是协议中立的 Exchange IR 静态形状；它不解析、不解码、不携带任何流量数据。

## 概览

| 项 | 值 |
|---|---|
| 结构版本 | `1` |
| 根节点 | `exchange` |
| 节点数 | 43 |
| hook.Point 数 | 18 |

## 两种表示

| id | 名称 | 说明 |
|---|---|---|
| `wire` | Wire 视图（Wire view） | 无损 JSON 树（pkg/xir/wire）。每个节点保留其在原始载荷中的字节区间，改写可以只触及一个字段而不重新编码整个 body。 |
| `semantic` | 语义视图（Semantic view） | 类型化的 Request/Response（pkg/xir）。codec 从 wire 视图解码、再为目标协议编码回去；检测与改写 hook 可以作用于任一视图。 |

## 节点树

路径以 `/` 连接；`hook.Point` 是该节点在审计投影里对应的检测点，空表示没有文本检测点（如 sealed 内容）。

| 路径 | kind | 类型 | 名称 | hook.Point | 标志 | 说明 |
|---|---|---|---|---|---|---|
| `exchange` | root | `xir.Exchange` | 交换（Exchange） | exchange.finalize | — | 一次解码后的请求/响应对，携带协议身份与转换损耗。IR 刻意不携带路由、数据库或 agent 状态。 |
| `exchange/·request` | section | `xir.Request` | 请求（Request） | — | — | 协议中立的模型请求：信封、系统指令、会话、工具声明、生成参数与服务端状态引用。 |
| `exchange/·request/··request.envelope` | group | `model · stream` | 信封（Envelope） | request.envelope | — | 代理无需解码 body 即可读取的路由字段：模型名与流式开关。 |
| `exchange/·request/··request.envelope/···request.model` | field | `string` | 模型名（Model） | — | — | 请求的模型名；代理可在此改写别名而不重新编码 body（xir.RewriteModel）。 |
| `exchange/·request/··request.envelope/···request.stream` | field | `bool` | 流式开关（Stream） | — | — | 客户端是否要求流式响应；流式请求不做协议转换。 |
| `exchange/·request/··request.system` | group | `[]xir.Part` | 系统指令（System instructions） | request.system | — | 以内容块表示的系统提示词。以 system/developer 消息承载的协议仍保留在 Messages 中，不做提取或复制。 |
| `exchange/·request/··request.system/···request.system.part` | part | `xir.Part` | 指令内容块（Instruction part） | request.system | — | 一个指令块，通常为文本；与消息内容使用同一套内容块词汇。 |
| `exchange/·request/··request.messages` | group | `[]xir.Message` | 会话消息（Messages） | — | — | 按顺序排列的会话轮次。 |
| `exchange/·request/··request.messages/···request.message` | part | `xir.Message` | 消息（Message） | request.message | — | 一个轮次，角色归一化为 system、developer、user、assistant、tool 或 model。system/developer 轮次映射到 request.system 挂点，其余映射到 request.message。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts` | group | `[]xir.Part` | 内容块（Content parts） | — | — | 一个轮次的内容块。每种类型映射到各自的 hook 挂点；密封块不映射任何挂点。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.text` | part | `xir.Part(text)` | 文本（Text） | request.message | — | 人类可读文本；文本检测器的主要扫描面。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.media` | part | `xir.Part(image|file|audio|video)` | 媒体（Media） | — | media, no-text | 归一化的图像/文件/音频/视频载荷。审计投影只保留元数据（类型、URL、媒体类型、文件名）；内联字节从不复制进节点，因此没有可扫描的文本，也不会有挂点被喂入。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.tool_call` | part | `xir.ToolCall` | 工具调用（Tool call） | request.tool_call.arguments | — | 助手历史中模型发起的调用：id、名称与 JSON 参数。参数是可扫描面。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.tool_result` | part | `xir.ToolResult` | 工具结果（Tool result） | request.tool_result | recursive | 客户端对工具调用的回答：文本、结构化 JSON 与嵌套内容块。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.tool_result/······request.message.tool_result.content` | group | `[]xir.Part` | 结果内容（Result content） | request.tool_result | recursive | 工具结果的嵌套内容块；同一套内容块词汇在此重复（文本、媒体、密封块等）。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.reasoning` | part | `xir.Reasoning` | 推理（Reasoning） | request.message | — | 请求历史中带回的可见推理。请求侧映射到 request.message；可见文本旁可能存在密封子块。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.reasoning/······request.message.reasoning.sealed` | sealed | `xir.Sealed` | 密封推理（Sealed reasoning） | — | sealed, no-text | 签名或加密的推理（encrypted_content、signature、redacted thinking）。MustRoundTrip：改写任何字节都会导致提供方拒绝请求，因此内容扫描器从不接触它。 |
| `exchange/·request/··request.messages/···request.message/····request.message.parts/·····request.message.sealed` | sealed | `xir.Sealed` | 密封块（Sealed block） | — | sealed, no-text | 按字节保留的协议原生不透明块。构造上不携带 Text，不映射任何 hook 挂点。 |
| `exchange/·request/··request.tools` | group | `[]xir.Tool` | 工具声明（Tool declarations） | — | — | 客户端声明的工具，以及 tool_choice 指令（auto/none/required/tool）。 |
| `exchange/·request/··request.tools/···request.tool` | part | `xir.Tool` | 工具（Tool） | request.tool_declaration | — | 一条声明：名称、描述与 JSON schema。描述与 schema 是携带文本的表面。 |
| `exchange/·request/··request.params` | group | `xir.Params` | 生成参数（Generation params） | — | — | temperature、top_p/top_k、输出上限、停止序列、惩罚项、seed、推理强度/思考预算、响应格式，以及语义模型未承载的额外字段。 |
| `exchange/·request/··request.metadata` | group | `user · metadata` | 元数据（Metadata） | request.metadata | — | user 标识与 metadata 映射。整 body 热扫描覆盖这些字节；request.metadata 挂点为字段级 hook 命名它们。 |
| `exchange/·request/··request.state` | group | `xir.StateRefs` | 状态引用（State references） | — | — | previous_response_id、conversation、prompt_cache_key 与 store。它们强制上游亲和性，检测从不改写它们。 |
| `exchange/·response` | section | `xir.Response` | 响应（Response） | — | — | 协议中立的模型响应：输出内容块、用量、停止原因与错误。 |
| `exchange/·response/··response.output` | group | `[]xir.Part` | 输出内容块（Output parts） | response.output | — | 按顺序排列的模型输出。文本类内容块映射到 response.output；推理、工具调用与工具结果映射到各自的挂点。 |
| `exchange/·response/··response.output/···response.text` | part | `xir.Part(text)` | 文本（Text） | response.output | — | 模型的可见回答文本。 |
| `exchange/·response/··response.output/···response.refusal` | part | `xir.Part(refusal)` | 拒答（Refusal） | response.output | — | 模型拒答块；安全检测器的主要表面。 |
| `exchange/·response/··response.output/···response.reasoning` | part | `xir.Reasoning` | 推理（Reasoning） | response.reasoning | — | 可见的模型推理（文本或摘要）。映射到 response.reasoning；其旁的密封推理不映射任何挂点。 |
| `exchange/·response/··response.output/···response.reasoning/····response.reasoning.sealed` | sealed | `xir.Sealed` | 密封推理（Sealed reasoning） | — | sealed, no-text | 加密或签名的推理状态。MustRoundTrip 块在结构上被排除在改写之外：投影不赋予它们 Text。 |
| `exchange/·response/··response.output/···response.tool_call` | part | `xir.ToolCall` | 工具调用（Tool call） | response.tool_call.arguments | — | 模型刚发起的调用：名称与 JSON 参数。行为检测器在此读取参数。 |
| `exchange/·response/··response.output/···response.tool_result` | part | `xir.ToolResult` | 工具结果（Tool result） | response.tool_result | recursive | 响应中呈现的托管工具结果，携带嵌套内容块与 is_error 标志。 |
| `exchange/·response/··response.output/···response.citation` | part | `xir.Citation` | 引用（Citation） | response.output | — | 一条模型引用：标题、URL 与被引用区间。 |
| `exchange/·response/··response.output/···response.search` | part | `xir.Search` | 联网搜索（Web search） | response.output | — | 模型执行的联网搜索：查询与命中结果。 |
| `exchange/·response/··response.output/···response.sealed` | sealed | `xir.Sealed` | 密封块（Sealed block） | — | sealed, no-text | 协议原生的不透明输出块，按字节保留，从不解码为文本。 |
| `exchange/·response/··response.usage` | field | `usage.Usage` | 用量（Usage） | response.usage | — | 提供方报告的 token 用量，归一化为 pkg/usage。 |
| `exchange/·response/··response.stop` | field | `xir.FinishReason` | 停止原因（Stop reason） | — | — | 归一化的完成原因：stop、length、tool_use、content_filter、refusal、error。 |
| `exchange/·response/··response.error` | field | `xir.Error` | 错误（Error） | response.error | — | 归一化的提供方/代理错误：status、type、code、message。 |
| `exchange/·stream` | section | `xir.StreamEvent` | 流式事件（Stream events） | — | — | 归一化的事件流（pkg/xir/stream）：SSE 帧解码为带类型的事件，并保留指回原始帧的区间。流式 hook 是预留的未来宿主；今天没有检测插件声明流式挂点。 |
| `exchange/·stream/··stream.event` | group | `xir.StreamEvent` | 事件信封（Event envelope） | stream.event | — | 每个流式事件共享的 Kind、协议、区间与时间戳。 |
| `exchange/·stream/··stream.text` | part | `text delta` | 文本增量（Text delta） | stream.delta.text | — | 回答文本的增量片段。 |
| `exchange/·stream/··stream.reasoning` | part | `reasoning delta` | 推理增量（Reasoning delta） | stream.delta.reasoning | — | 可见推理的增量片段。 |
| `exchange/·stream/··stream.tool_args` | part | `tool args delta` | 工具参数增量（Tool args delta） | stream.delta.tool_args | — | 工具调用参数的增量片段，由 tool_start/tool_end 框定。 |
| `exchange/·stream/··stream.lifecycle` | group | `start · stop · usage · error · ping` | 生命周期事件（Lifecycle events） | stream.event | — | start、stop、usage、error 与 ping 事件；密封增量保持字节不动。 |

## Hook 点

`保留` 表示该点属于词表但当前审计投影没有生产者：扫描器不得声明它，观察类检测器仍可把它当作目录元数据。

| Point | 区段 | 名称 | 说明 | 保留 | 映射节点数 |
|---|---|---|---|---|---|
| `request.envelope` | request | 请求信封（Request envelope） | 路由信封读取的模型名与流式开关。 | 是 | 1 |
| `request.system` | request | 系统指令（System instructions） | system/developer 提示词内容块，无论协议将其承载在何处。 | 否 | 2 |
| `request.message` | request | 消息内容（Message content） | 请求侧的会话文本与可见推理。 | 否 | 3 |
| `request.tool_declaration` | request | 工具声明（Tool declaration） | 已声明工具的名称、描述与 schema。 | 否 | 1 |
| `request.tool_call.arguments` | request | 工具调用参数（请求）（Tool call arguments (request)） | 助手历史中携带的模型调用参数。 | 否 | 1 |
| `request.tool_result` | request | 工具结果（请求）（Tool result (request)） | 客户端对调用的回答，包括嵌套内容块。 | 否 | 2 |
| `request.metadata` | request | 请求元数据（Request metadata） | user 标识与 metadata 映射。 | 是 | 1 |
| `response.output` | response | 响应输出（Response output） | 文本类输出内容块：文本、拒答、引用、搜索。 | 否 | 5 |
| `response.reasoning` | response | 响应推理（Response reasoning） | 响应中的可见模型推理。 | 否 | 1 |
| `response.tool_call.arguments` | response | 工具调用参数（响应）（Tool call arguments (response)） | 模型刚发起的调用的参数。 | 否 | 1 |
| `response.tool_result` | response | 工具结果（响应）（Tool result (response)） | 响应中呈现的托管工具结果。 | 否 | 1 |
| `response.usage` | response | 用量（Usage） | 响应归一化后的 token 用量。 | 是 | 1 |
| `response.error` | response | 错误（Error） | 归一化的提供方/代理错误。 | 是 | 1 |
| `stream.event` | stream | 流式事件（Stream event） | 任意流式事件的信封，包括生命周期帧。 | 是 | 2 |
| `stream.delta.text` | stream | 文本增量（Text delta） | 回答文本的增量片段。 | 是 | 1 |
| `stream.delta.reasoning` | stream | 推理增量（Reasoning delta） | 可见推理的增量片段。 | 是 | 1 |
| `stream.delta.tool_args` | stream | 工具参数增量（Tool args delta） | 工具调用参数的增量片段。 | 是 | 1 |
| `exchange.finalize` | exchange | 交换收尾（Exchange finalize） | 响应完成后的整个交换；横切 hook 的预留位置。 | 是 | 1 |

## 与检测插件的关系

检测插件在 catalog 里声明自己作用的 hook.Point 集合；审计投影把节点映射到 point 后，只在该 point 上运行对应插件。
`sealed` 节点在投影里没有 `Text`，因此结构上就不会进入文本检测，而不是靠运行时跳过。
