# 02 全量功能清单（页面视角 + API 视角）

> 状态判定：
> - `正常活跃`：有 UI/CLI 入口，后端 handler 与前端调用者均存在且路径可达。
> - `疑似半成品`：入口存在但能力不完整，或仅有 API/配置而无实际效果。
> - `功能高度重叠`：与另一条功能对同一问题给出两套实现/两套入口。
> - `无入口死代码`：代码/表/组件存在，但无任何 UI/CLI/MCP 调用者。
>
> 表内 `前端` 列给到页面/组件文件，`后端` 列给到文件与函数。
> **路径约定**：前端路径省略 `web/monitor-ui/src/` 前缀；`routes/…` = `web/monitor-ui/src/routes/…`，`lib/…` = `web/monitor-ui/src/lib/…`；后端路径相对仓库根。

---

## 1. 数据面：LLM 协议入口与转发

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 数据面 | OpenAI Chat Completions 透传 | `POST /v1/chat/completions` | 无（SDK 直连） | `internal/proxy/handler.go -> ServeHTTP()`、`sendUpstreamRequestWithPath()` | 正常活跃 | 自动注入 `stream_options.include_usage`（`internal/gateway/stream_options.go -> InjectStreamOptions()`） |
| 数据面 | 流式响应逐次 flush | 任意 `stream:true` | 无 | `handler.go -> writeUpstreamResponse()` | 正常活跃 | `isStream \|\| ContentLength<0` 时用 `flushAfterWrite` |
| 数据面 | Responses 原生直通 | `POST /v1/responses` | 无 | `handler.go -> serveLocalResponsesWhenChosen()` + `responsesRoutingDecision()` | 正常活跃 | 仅当目标声明 `supports_responses` 或 `api_type=responses*` |
| 数据面 | Responses 本地运行时 | `POST /v1/responses`（无原生目标） | 无 | `internal/proxy/responses_server.go -> serveLocalResponsesWithBody()` → `internal/responses/httpapi/handler.go` | 正常活跃 | 编排为内部 `/v1/chat/completions`；`routeplan.DecideResponses()` 决策 |
| 数据面 | Anthropic Messages 透传 | `POST /v1/messages`、`/anthropic/messages` | 无 | `handler.go -> sendUpstreamRequestWithPath()` | 正常活跃 | 别名归一见 `entrypoints.go -> canonicalClientPath()` |
| 数据面 | `count_tokens` 合成兜底 | `POST /v1/messages/count_tokens` | 无 | `handler.go -> writeSyntheticAnthropicCountTokens()`、`estimateAnthropicCountTokensInput()` | 正常活跃 | 无上游支持时本地估算（有 parity 测试） |
| 数据面 | Gemini / Vertex 路径协议 | `POST /v1/models/{m}:generateContent`、`/v1beta/*`、`/v1/publishers/*` | 无 | `handler.go -> ServeHTTP()`（路径重写）、`pkg/llm/trace.go -> NormalizeEndpoint()` | 正常活跃 | 模型在路径中，需重写 |
| 数据面 | 聚合模型目录 | `GET /v1/models` | 无 | `handler.go -> serveAggregatedModelList()` | 正常活跃 | 合成响应也落 cassette |
| 数据面 | 单模型详情 | `GET /v1/models/{id}` | 无 | `serveOpenAIModelDetail()` | 正常活跃 | 未知模型 404 `model_not_found` |
| 数据面 | Ollama `show` 兼容 | `POST /api/show` | 无 | `serveOllamaShow()` | 正常活跃 | 同 OpenAI 规则 |
| 数据面 | tokenize / detokenize | `POST /tokenize`、`/v1/tokenize` | 无 | `handler.go` 别名 + `responses_tokenize_counter.go` | 正常活跃 | — |
| 数据面 | 协议转换（兜底） | 非流式 chat/messages/gemini 且无原生候选 | 无 | `internal/proxy/protocol_conversion.go`、`protocol_conversion_xir.go` | 正常活跃 | 默认 `engine=xir`，`legacy` 回退；流式不支持 |
| 数据面 | 重试与故障转移 | 上游 404/402/429/5xx | 无 | `ServeHTTP()` 重试循环、`retryDelay()`、`retryBackoffWithJitter()` | 正常活跃 | 30s 预算；每轮必须试完全部候选 |
| 数据面 | 上游健康与熔断 | 自动 | 无 | `internal/router/router.go -> Target.canSelect()`、`expectedCost()` | 正常活跃 | channel + model 两级 probation |
| 数据面 | 请求限流 | `limits` 配置 | 无 | `internal/limit`、`acquirePreSelectionLimit()`、`postSelectionLimitDecision()` | 正常活跃 | **5 种 scope**：`global`/`header`/`channel`/`route_target`/`credential`（`config.go -> validLimitScopes`） |
| 数据面 | Session 亲和 | 自动 | 无 | `internal/router/sticky.go`、`pkg/session` | 正常活跃 | 指纹 sha256；spill/hold/rebalance |
| 数据面 | 凭据/PII 遮蔽与还原 | 自动（默认开） | 无 | `internal/gateway/transform.go -> RequestTransform.Apply()`、`pkg/secretmask/vault.go` | 正常活跃 | cassette 存原值、上游收假值 |
| 数据面 | 故障注入 | `chaos.enabled` | 无 | `internal/chaos`、`syntheticChaosResponse()` | 正常活跃（默认关） | delay/error，注入也落 cassette |
| 数据面 | 健康探针 | `GET /healthz` | 无 | `writeProxyHealth()` | 正常活跃 | 唯一免鉴权路径 |

## 2. 录制、回放与 cassette 运维

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 录制 | V3 cassette 落盘 | 每个代理请求 | 无 | `internal/recorder/recorder.go -> PrepareLogFileWithOptionsAndBody()` | 正常活跃 | record-first，完成后重写前置 prelude |
| 录制 | minimal cassette | `trace.minimal_cassette` | 无 | `recorder.go -> minimalCassetteHeader()` | 正常活跃 | 只留原始 HTTP + 布局 |
| 录制 | prelude 写入 | 请求完成 | 无 | `recorder.go -> UpdateLogFile()`、`recordfile.MarshalPrelude()` | 正常活跃 | 同目录临时文件 + rename |
| 录制 | 客户端 harness 识别 | 录制前 | 无 | `detectClientHarness()`、`pkg/harness` | 正常活跃 | 只读请求头/URL |
| 录制 | finalize 后台队列 | 内部 | 无 | `internal/recorder/finalize_queue.go` | 正常活跃 | 2/256；满则内联 |
| 录制 | 遮蔽审计异步写 | 有遮蔽时 | 无 | `internal/recorder/audit_queue.go` | 正常活跃 | 1/1024，best-effort |
| 回放 | 测试回放 transport | Go 测试 | 无 | `pkg/replay` | 正常活跃 | `unittest/go-openai_replay_test.go` 用官方 SDK 验证 |
| 迁移 | V2→V3 cassette 改写 | `trajecta migrate` | 无 | `internal/migrate`、`internal/cli/migrate.go` | 正常活跃（低频） | `--rewrite-v2`/`--rebuild-index`/`--dry-run` |
| 迁移 | 旧部署整体升级 | `trajecta upgrade [env\|db\|cassettes\|sqlite]` | 无 | `cmd/trajecta/run.go -> execRun()` | 正常活跃 | 4 步；默认 dry-run |
| 运维 | cassette 普查/改写/校验 | `trajecta cassettes {census,rewrite,check}` | 无 | `cmd/trajecta/cassettes.go` | 正常活跃 | `census` 有 `Short`（`cassettes.go:63`），只读只扫前导字节 |
| 运维 | 仓库重排 | `trajecta layout plan\|apply` | 无 | `cmd/trajecta/layout*.go`、`internal/legacymigrate` | 正常活跃 | 每文件一事务重指路径列 |
| 运维 | SQLite 归档 | `trajecta sqlite {list,archive}` | 无 | `cmd/trajecta/sqlite.go` | 正常活跃 | 行已验证才改名 |
| 运维 | 目录对账 Sync | 后台/启动 | 无 | `internal/store/store.go -> Sync()` | 正常活跃 | `trace.sync_interval` 30m |

## 3. 监控：总览与实时

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 监控 | 总览 | `/overview` | `routes/OverviewPage.tsx`（3 个区块：活动量 / Top 分布 / 需复核；需复核内含 4 个 AttentionPanel） | `monitor/server.go -> overviewAPIHandler()` → `GET /api/overview` | 正常活跃 | 需复核含失败/慢请求/高风险 finding/路由失败四面板 |
| 监控 | 实时大盘 | `/live` | `routes/LivePage.tsx`（实时指标 + 队列 + 渠道健康） | `GET /api/overview?sections=traffic`、`/api/events/summary`、`/api/traces`、`/api/upstreams`、`/api/settings/analysis-queue` + WS | 正常活跃 | 5s 采样（`LIVE_SAMPLE_MS`）；Overview 两端点是其子集 |
| 监控 | 实时推送 | 全站 | `components/RealtimeProvider.tsx`、`lib/realtime.ts` | `monitor/realtime.go`、`GET /api/events/ws` | 正常活跃 | 失效由 `REALTIME_TOPIC_PREFIXES` 驱动（traffic 11 条前缀）；`REALTIME_SNAPSHOT_ROOTS` 的 5 条仅用于排除 `/{id}` 详情 |
| 监控 | 事件流（SSE） | `GET /api/events/stream` | 无（前端用 WS） | `systemEventStreamAPIHandler()` | 正常活跃（**仅 API**） | 供外部集成 |
| 监控 | 事件收件箱 | `/events` | `routes/EventsPage.tsx`（unread/all + 严重度过滤 + 运行期异常） | `GET /api/events`、`/summary`、`/read-all` | 正常活跃 | 过滤标签硬编码中文（见 05） |
| 监控 | 事件读/解决/忽略 | 事件详情 | `EventsPage.tsx` | `POST /api/events/{id}/{read\|resolve\|ignore}`（`server_timeline.go`） | 正常活跃 | 遮蔽事件走 `SetCredentialMaskEventStatus` |
| 监控 | 关于与版本检查 | `/about` | `routes/AboutPage.tsx`、`about/UpdateCheckDialog.tsx` | `GET /api/about`、`/api/version/latest` | 正常活跃 | 仅按钮触发，不轮询 |
| 监控 | 匿名装机上报 | 配置 `telemetry.*` | 无 | `config.Load()` 校验 + `/api/about` 回显 | **疑似半成品** | 发送端已移除，仅保留兼容键（全文统一此判定） |

## 4. 监控：流量（列表 / 详情 / 会话 / 项目）

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 流量 | 请求列表 | `/traces?tab=requests` | `traffic/RequestsPanel.tsx` | `GET /api/traces`（`listAPIHandler()`） | 正常活跃 | 表单提交式过滤（非逐键请求）；URL 承载状态 |
| 流量 | 列表预览 | 列表行 | `RequestsPanel.tsx`（首条消息预览） | `monitor/trace_preview.go -> attachTracePreviewsWith()` | 正常活跃 | 每页最多 200 次随机读盘，8 worker/2s 预算 |
| 流量 | 请求详情（9 tab） | `/traces/:traceID` | `routes/TraceDetailPage.tsx`（2,992 行） | `GET /api/traces/{id}` + 子路由 | 正常活跃 | tab: conversation/protocol/trajectory/stats/tools/audit/resources/request/raw |
| 流量 | 详情-对话视图 | 详情 tab=conversation | `components/monitor/TraceConversation.tsx`（1,464 行） | `GET /api/traces/{id}/observation` | 正常活跃 | 节点树按需重解析 |
| 流量 | 详情-协议视图 | tab=protocol | `TraceDetailPage.tsx` | 同上（observation） | 正常活跃 | — |
| 流量 | 详情-原始 HTTP | tab=raw | `TraceDetailPage.tsx`、`monitor/RequestList.tsx` | `GET /api/traces/{id}/raw`、`/download` | 正常活跃 | 下载走 `serveTraceDownload()` |
| 流量 | 详情-统计 | tab=stats | `components/monitor/SessionStepsPanel.tsx` → `StepsStatsTable` | `GET /api/traces/{id}/session-steps` | 正常活跃 | `internal/sessionsteps.Build()`，4s/4 并发 |
| 流量 | 详情-工具 | tab=tools | `SessionStepsPanel.tsx` / `ToolSchemaForm` | observation 派生 | 正常活跃 | — |
| 流量 | 详情-审计投影 | tab=audit | `TraceDetailPage.tsx` | `GET /api/traces/{id}/xir` | 正常活跃 | `internal/audit.Inspector`，不落库 |
| 流量 | 详情-资源 | tab=resources | `components/monitor/TraceResources.tsx` → `ResourceTree` | `GET /api/traces/{id}/resources`、`/locate` | 正常活跃 | 只存路径/URL |
| 流量 | 详情-轨迹 | tab=trajectory | `SessionStepsPanel` → `TrajectoryTimeline`/`TrajectoryLedger` | 同 session-steps | 正常活跃 | ATIF 会话级在会话页 |
| 流量 | 详情-重分析/重解析/修 usage | 详情操作 | `TraceDetailPage.tsx` | `POST /api/traces/{id}/{reanalyze\|reparse\|repair-usage}` | 正常活跃 | 走 `reanalysis.Service` |
| 流量 | 单 trace 轨迹 API | `GET /api/traces/{id}/trajectory` | 无 | `internal/trajectory` | **无入口死代码（API 保留）** | 前端只用会话级 |
| 流量 | 会话列表 | `/traces?tab=sessions` | `traffic/SessionsPanel.tsx` | `GET /api/sessions`（`sessionListAPIHandler()`） | 正常活跃 | 可走 `session_summaries` 派生表 |
| 流量 | 会话详情（7 tab） | `/sessions/:sessionID` | `routes/SessionDetailPage.tsx`、`monitor/SessionList.tsx` | `GET /api/sessions/{id}` | 正常活跃 | timeline/trajectory/stats/traces/audit/performance/analysis |
| 流量 | 会话轨迹导出（ATIF） | 会话详情 | `SessionDetailPage.tsx`、`monitor/SessionTrajectory.tsx` | `GET /api/sessions/{id}/trajectory` | 正常活跃 | 流式/全量；`scripts/validate_atif.py` 校验 |
| 流量 | 会话重分析 | 会话详情 | `SessionDetailPage.tsx` | `POST /api/sessions/{id}/reanalyze` | 正常活跃 | sync/async |
| 流量 | 项目归属 | `/traces?tab=projects` | `traffic/ProjectsPanel.tsx` | `GET /api/projects` | 正常活跃 | `internal/projectid` 只读 prompt 声明块 |
| 流量 | 项目识别健康 | 同 tab | `ProjectsPanel.tsx` | `GET /api/projects/detection` | 正常活跃 | declared vs rejected 告警 |
| 流量 | 项目别名合并 | 同 tab | `ProjectsPanel.tsx` | `GET\|POST /api/project-aliases`、`DELETE ?alias_key=` | 正常活跃 | 只影响读取 |
| 流量 | 历史项目回填 | 同 tab / 导入后 | `ProjectsPanel.tsx` | UI 实际调 `POST /api/settings/analysis-queue/reset-backfill`（`ProjectsPanel.tsx:230`）；后端 `POST /api/projects/backfill` **无 UI 调用** | 正常活跃（UI 走另一端点） | 也由 `observeworker.planBackfill()` 持续补 |
| 流量 | 全局资源目录 | `GET /api/resources` | 无 | `monitor/server_resources.go` | **无入口死代码（API 保留）** | 前端只调 trace 级 |

## 5. 质量、分析与安全审计

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 质量 | Findings 列表 | `/audit?tab=findings` | `quality/FindingsPanel.tsx`、`lib/findingGroups.ts` | `GET /api/findings` | 正常活跃 | 分组/指纹/严重度 |
| 质量 | Finding 定位 | 点击 finding | `lib/findingLocate.ts` | `GET /api/traces/{id}/findings/{fid}/locate` | 正常活跃 | `server_finding_locate.go` |
| 质量 | 遮蔽审计表 | 质量页/详情 | `monitor/CredentialMasks.tsx`、`lib/credentialMasks.ts` | `GET /api/secret-masks`、`/{id}` | 正常活跃 | 返回真值/假值（按 trace 分组）；全局映射表也会返回真值/假值 |
| 质量 | 遮蔽定位 | 详情 | `lib/maskLocate.ts` | `GET /api/traces/{id}/secret-masks/{mid}/locate` | 正常活跃 | — |
| 质量 | 遮蔽映射（全局） | `/audit?tab=mappings` | `quality/SecretMappingsPanel.tsx` | `GET /api/secret-mappings`、`DELETE /{seq}` | 正常活跃 | bbolt；删除同步忘掉内存 Vault |
| 质量 | 抑制名单 | `/audit?tab=suppressions` | `quality/SecretSuppressionsPanel.tsx` | `GET\|POST /api/secret-suppressions`、`DELETE /{id}` | 正常活跃 | `(rule, real)` 维度 |
| 质量 | 重分析任务 | `/audit?tab=analysis` | `quality/AnalysisPanel.tsx` | `GET /api/analysis/jobs`、`/batch/reanalyze` | 正常活跃 | 异步 job |
| 质量 | 数据健康 | `/audit?tab=health` | `quality/DataHealthPanel.tsx` | 派生状态聚合 | 正常活跃 | 队列积压/失败可视化 |
| 质量 | Responses 血缘 | `/audit?tab=lineage` | `quality/LineagePanel.tsx` | `GET /api/responses/audit/trace`、`/tool-calls` | 正常活跃 | `internal/responses/audit/query.go`（ent） |
| 质量 | XIR 结构图 | `/audit?tab=xir` | `quality/XirStructurePanel.tsx`、`monitor/XirStructureMap.tsx`（849 行） | `GET /api/xir/structure` | 正常活跃 | 静态结构 + 插件 points 叠加 |
| 质量 | 审计查询（CLI/MCP） | `trajecta audit query\|tool-calls`、MCP | 无 | `internal/cli/audit.go` | 正常活跃 | 与 API 同源 |

## 6. 渠道、路由与模型配置

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 渠道 | 渠道列表 + 用量图 | `/channels` | `routes/ChannelsPage.tsx`（2,007 行；StatStrip + MultiLineChart + 卡片） | `GET /api/channels` | 正常活跃 | 列表页内嵌路由设置面板 |
| 渠道 | 渠道创建 | 列表页弹窗 | `ChannelsPage.tsx`（Dialog） | `POST /api/channels` | 正常活跃 | 走 `ConfigurationTransaction` |
| 渠道 | 渠道详情/编辑 | `/channels/:channelID` | `routes/ChannelDetailPage.tsx`（1,892 行） | `GET/PATCH /api/channels/{id}` | 正常活跃 | 配置/预设 plan/key/接口/高级项 |
| 渠道 | 渠道删除 | 详情页 | `ChannelDetailPage.tsx`（`useConfirm`） | `DELETE /api/channels/{id}` | 正常活跃 | — |
| 渠道 | 渠道模型清单/批量 | 详情页 | `ChannelDetailPage.tsx` | `GET\|PATCH /api/channels/{id}/models`、`/models/batch` | 正常活跃 | 模型是路由唯一授权来源 |
| 渠道 | 渠道 probe | 列表/详情 | `ChannelsPage.tsx`（建议卡） | `POST /api/channels/{id}/probe` → `providerprobe.Probe()` | 正常活跃 | 建议需"应用"才写库 |
| 渠道 | 模型连通性测试 | 详情页模型行 | `ChannelDetailPage.tsx`、`lib/modelTest.ts` | `POST /api/provider-model-test` → `modelprobe.Run()` | 正常活跃 | 只读：不写 store/cassette |
| 渠道 | 接口自动识别 | 详情页"识别全部" | `ChannelDetailPage.tsx` | `POST /api/provider-model-detect` | 正常活跃 | 写三态 `supports_*` |
| 渠道 | 预设目录 | 创建弹窗 | `ChannelsPage.tsx`、`lib/interfaces.ts` | `GET /api/provider-presets` | 正常活跃 | 23 可见 + 11 legacy |
| 渠道 | 插件过滤目录 | 创建弹窗 | `plugins/ChannelPluginsPanel.tsx` | `GET /api/catalog/providers` | 正常活跃 | 只返回已启用插件 |
| 路由 | 路由设置 | `/channels`（路由卡） | `monitor/ChannelRoutingPanels.tsx` → `routes/RoutingPage.tsx -> RoutingSettingsPanel` | `GET\|PATCH /api/settings/routing` | 正常活跃 | `app_settings.routing.settings` |
| 路由 | 路由 Inspector dry-run | 同卡 | `RoutingPage.tsx -> RouteInspectorPanel` | `POST /api/routing/inspect` → `router.Explain()` | 正常活跃 | 与热路径共用逻辑；不写 sticky |
| 路由 | 限流/告警设置 | 同卡 | `RoutingPage.tsx -> RatesAlertsPanel` | `GET\|PATCH /api/settings/rates-alerts` | 正常活跃 | — |
| 路由 | 模型别名 | `/models`（别名卡） | `models/ModelSquarePanel.tsx` → `RoutingPage.tsx -> ModelAliasesPanel` | `GET\|POST /api/model-aliases`、`/validate` | 正常活跃 | 防自指/一跳环/重复 |
| 路由 | 上游健康快照 | `/live`、事件页 | `LivePage.tsx`、`lib/realtime.ts` | `GET /api/upstreams` | 正常活跃 | 运行时快照（与渠道配置不同源） |
| 路由 | 上游详情页 | `/upstreams/:id` | `routes/UpstreamDetailPage.tsx` | `GET /api/upstreams/{id}` | 正常活跃（**入口隐蔽**） | 仅 `EventsPage.tsx:355` 链接可达 |
| 模型 | 模型广场 | `/models`（默认 tab） | `models/ModelSquarePanel.tsx` | `GET /api/model-square` | 正常活跃 | 渠道数/可用数/协议 badge/Argus 卡片 |
| 模型 | 模型使用统计 | `/models?tab=usage` | `models/ModelsUsagePanel.tsx` | `GET /api/models` | 正常活跃 | 流量视角 |
| 模型 | 模型详情 | `/models/:model` | `routes/ModelDetailPage.tsx`、`lib/modelFacts.ts` | `GET /api/models/{model}`、`/spec-lookup` | 正常活跃 | facts 来自 `internal/modelinfo` |

## 7. 系统（admin）

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 系统 | 主机资源 | `/system`（tab=runtime） | `system/HostPanel.tsx`、`system/format.tsx` | `GET /api/system/host` | 正常活跃 | `hostmetrics_linux.go`/`_other.go` |
| 系统 | 服务端进程 | tab=server | `system/ServerPanel.tsx` | `GET /api/system/runtime` | 正常活跃 | — |
| 系统 | 出站代理设置 | tab=network | `system/NetworkProxyPanel.tsx` | `GET\|PATCH /api/settings/network-proxy` | 正常活跃 | 写 `app_settings.network.proxy` |
| 系统 | 数据库统计 | tab=database | `system/DatabasePanel.tsx` | `GET /api/system/db` | 正常活跃 | — |
| 系统 | 慢查询 | tab=slow | `system/SlowQueryPanel.tsx` | `GET /api/system/slow-queries` | 正常活跃 | 需 `debug.slow_query_threshold` |
| 系统 | 分析队列 | tab=queue | `system/AnalysisQueuePanel.tsx` | `GET\|PATCH /api/settings/analysis-queue`、`/reset-backfill` | 正常活跃 | 双车道节奏热生效 |
| 系统 | 服务端工具（函数执行器） | tab=tools | `system/ToolsPanel.tsx`、`monitor/ToolSchemaForm.tsx` | `GET\|PATCH /api/responses/function-executors` | 正常活跃 | 默认 `enabled:false` |
| 系统 | TLS 证书 | tab=tls | `system/TLSPanel.tsx` | `GET\|PUT /api/tls/certificate` | 正常活跃 | 写 `/certs` + Caddy `/load` |
| 系统 | pprof | `/debug/pprof/*` | 无 | `monitor.registerPprofHandlers()` | 正常活跃（默认关） | `debug.pprof_enabled` 门控 |

## 8. 接入与认证

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 认证 | 登录/登出 | `/api/auth/login`、`/logout` | `App.tsx -> AuthScreen`、`lib/auth.tsx` | `monitor/server_auth.go -> authLoginAPIHandler()` | 正常活跃 | bcrypt → 自研 JWT → HttpOnly cookie + 限流 |
| 认证 | 会话状态 | `/api/auth/status`、`/check`、`/me` | `lib/auth.tsx` | `authStatusAPIHandler()`、`authCheckAPIHandler()` | 正常活跃 | 后端只返回 `auth_required`（未配置 verifier 时 503）；`local` 伪用户是**前端**分支（`auth.tsx`），不是后端返回 |
| 认证 | 修改密码 | `/api/auth/password` | `PrimaryNav.tsx` 密码弹窗 | `authChangePasswordAPIHandler()` | 正常活跃 | 改密后旧 JWT 失效 |
| 认证 | API 令牌管理 | `/connect?tab=tokens` | `access/TokensPanel.tsx` | `GET\|POST /api/auth/tokens`、`DELETE /{id}` | 正常活跃 | `sk-` 前缀；SHA-256 哈希；作用域 |
| 接入 | 客户端接入速查 | `/connect?tab=clients` | `access/ConnectPanel.tsx` | 无（纯前端） | 正常活跃 | 各协议 base URL 示例 |
| 认证 | 用户/角色管理 | 仅 CLI | 无 | `internal/cli/auth.go -> init-user/set-role` | 正常活跃（**无 UI**） | UI 只支持自我改密 |

## 9. 插件与导入导出

| 所属模块 | 功能名称 | 触发入口 | 核心前端 | 核心后端 | 状态 | 简要说明 |
|---|---|---|---|---|---|---|
| 插件 | 渠道插件 | `/plugins?tab=channels` | `plugins/ChannelPluginsPanel.tsx`、`monitor/PluginDetailDrawer.tsx` | `GET /api/plugins`、`PATCH /{id}` | 正常活跃 | 禁用只影响官方目录，不影响路由 |
| 插件 | 检测插件 | `/plugins?tab=detection` | `plugins/DetectorPluginsPanel.tsx`、`DetectorPluginSwitch/Drawer` | `GET /api/detector-plugins`、`PATCH /{id}`、`/stats` | 正常活跃 | `AlwaysOn` 不可禁；409 `plugin_in_use` |
| 插件 | 检测规则沙箱 | 质量页 | `monitor/DetectorSandboxDialog.tsx` | `POST /api/detector-plugins/secretmask/test` | 正常活跃 | 无副作用 |
| 导入导出 | bundle 导出/导入 | `trajecta export`、`import` | 无 | `internal/transfer/{export,import}.go` | 正常活跃 | 帮助文本要求先停 `serve`，**代码不强制校验**；scrypt+AES-GCM |

## 10. CLI（55 节点）与 MCP（22 工具）

| 域 | 命令/工具 | 后端文件 | 状态 |
|---|---|---|---|
| CLI-分析 | `analyze {reparse,scan,repair-usage,backfill-exchanges,reanalyze,batch,refresh,session,regroup-findings}` | `internal/cli/analyze.go`(1,242) | 正常活跃 |
| CLI-审计 | `audit {query,tool-calls}` | `cli/audit.go` | 正常活跃 |
| CLI-认证 | `auth {migrate,init-user,set-role,disable-user,enable-user,reset-password,create-token}`（6 个直接子命令 + migrate 子组，共 7 次 AddCommand） | `cli/auth.go:74-80` | 正常活跃 |
| CLI-配置 | `config inspect` | `cli/config.go` | 正常活跃 |
| CLI-数据库 | `db {migrate{up,down,status,optimize-indexes},summary{rebuild{sessions}},secret{status,export,rotate},secret-mapping{stats,list,delete,prune,compact},cleanup{requests}}` | `cli/db.go`、`db_cleanup.go`、`db_secret_mapping.go` | 正常活跃 |
| CLI-诊断 | `doctor` | `cli/doctor.go`(1,202) | 正常活跃 |
| CLI-导入导出 | `export`、`import <bundle>` | `cli/export.go`、`import.go` | 正常活跃 |
| CLI-迁移 | `migrate` | `cli/migrate.go` | 正常活跃 |
| CLI-模型 | `models codex-config` | `cli/models.go` | 正常活跃 |
| CLI-供应商 | `provider {probe,probe-apply,probe-report}` | `cli/provider.go` | 正常活跃 |
| CLI-模式 | `schema [command...]` | `cli/schema.go` | 正常活跃 |
| CLI-工具 | `tools status` | `cli/tools.go` | 正常活跃 |
| CLI-部署 | `upgrade {env,db,cassettes,sqlite}`、`layout {plan,apply}`、`version` | `cmd/trajecta/*` | 正常活跃 |
| CLI-服务 | `serve`、`version`、`completion` | `cmd/server/*` | 正常活跃 |
| MCP | 22 个工具（traces/sessions/routing/findings/events/responses-audit/reanalysis/masks） | `internal/mcpserver/server.go` | 正常活跃 |

---

## 11. 高度相似或疑似重复建设的功能对照清单

### 11.1 后端

| # | 功能 A | 功能 B | 重叠性质 | 证据 | 建议 |
|---|---|---|---|---|---|
| 1 | `GET /api/models` | `GET /api/model-square` | 同一实体两套读模型 | `server.go:920` vs `:925`；`modelListAPIHandler()` vs `modelSquareAPIHandler()` | 共享聚合查询 |
| 2 | `GET /api/provider-presets` | `GET /api/catalog/providers` | 都是预设目录，后者多一层插件过滤 | `providerPresetAPIHandler()` vs `providerCatalogAPIHandler()` | 合并为 `?include_hidden=` |
| 3 | `internal/providerprobe` | `internal/modelprobe` | 都是"最小请求判活 + 建议" | 另有 `upstream/checker.go`、`channel/service` probe，共 4 份 | 抽公共核心 |
| 4 | `internal/router` | `internal/routeplan` + `pkg/route` | 三层路由决策 | `pick()` 的 `planEngine` 分支；`DecideResponses()` | 收敛为两层 |
| 5 | `pkg/llm` 流解析 | `pkg/observe` parser | 同一 SSE 两套解析 | `llm/stream.go` vs `observe/*.go` | 由 `pkg/xir` 统一 |
| 6 | `internal/sessionsteps` | `internal/trajectory` | 都从 logs+cassette 重建会话时间线 | `sessionsteps/build.go` vs `trajectory/trajectory.go` | 共享一次 parse |
| 7 | `internal/sessionanalysis` | `sessionsteps` 的 stats tab | 会话级聚合指标重叠 | `sessionanalysis.Build()` vs `sessionsteps/usage.go` | 明确分工 |
| 8 | `GET /api/upstreams` | `GET /api/channels` | 都回答"渠道状态" | `upstreamListAPIHandler()` vs `channelListCreateAPIHandler()` | 文档化：配置 vs 运行时 |
| 9 | `GET /api/secret-masks` | `GET /api/secret-mappings` | 都暴露真值，同权限 | `mask_audit_store.go` vs `secret_mapping_admin.go` | 保留，但统一审计 |
| 10 | `trajecta migrate`（V2→V3，走 `internal/migrate`） | `trajecta upgrade` 第 2 步 / `cassettes rewrite`（后两者共用 `legacymigrate.RewriteCassetteMagic()`） | 三处改写 cassette 前置头 | 调用点：`run.go:119`、`cassettes.go:123`；`cli/migrate.go` 走另一实现 | 两个实现、三个入口 |
| 11 | `trajecta upgrade db` | `trajecta db migrate` | **同名不同义** | `cmd/trajecta/db.go:newDBCommand` vs `internal/cli/db.go:newDBCommand` | 必须重命名 |
| 12 | `trajecta analyze reparse` | `POST /api/traces/{id}/reparse` | 同一 Service 两入口 | `cli/analyze.go` vs `monitor/server.go` | 可接受，参数已分叉 |

### 11.2 前端（本轮新增）

| # | 功能 A | 功能 B | 重叠性质 | 证据 | 建议 |
|---|---|---|---|---|---|
| 13 | `lib/monitor.ts` 的 23 个 `format*` | `routes/system/format.tsx` 的 9 个 `format*` | **重复实现同一语义**：同名 2 个（`formatCount`/`formatRate`），同义 3 组（`formatMs`≈`formatDuration`、`formatPercent`≈`formatRatio`、`formatBytes` 无对应） | 全仓 37 个唯一 `format*` 导出函数（分布在 6 个文件） | 新建 `lib/format.ts` 收敛（提案） |
| 14 | `lib/sessionSteps.ts` 的 4 个 `format*` | 同上 | 空值包装层（第 3 方言） | `formatTokens/formatMillis/formatRatioPercent/formatThroughput` | 统一空值语义 |
| 15 | 裸 `useSearchParams`（20 文件） | `patterns/url-state.ts`（nuqs：1 直接 import + 1 adapter） | URL 状态两套读写 | 官方注释已承认"two sources of truth" | 统一到 nuqs |
| 16 | `patterns/data-table` | 3 处手写 `<table>` + 闲置 `ui/table` | 表格三套 | `DetectorStatsSection`、`DetectorSandboxDialog`、`StepsStatsTable` | 保留 data-table，删 ui/table |
| 17 | `ui/states.tsx` | `patterns/{empty-state,error-state,async-boundary}` + 2 套 skeleton + `LoadingOverlay` | 状态/空态/骨架 5 层 | `error-state` 仅 2 调用；`empty-state` 46 调用 | 收敛为 `ui/states` 一代 |
| 18 | `patterns/notify.ts`（1 调用） | 直接 `import { toast } from "sonner"`（10 文件） | 通知双入口 | `ui/sonner.tsx` 是 Toaster | 统一走 `notify.ts` |
| 19 | `ui/dialog` | `ui/alert-dialog`/`ui/sheet`/`confirm-dialog` + 5 定制弹层 | 弹层 9 种 | 见 01 §5.2 | 定义 `<Modal>` 统一 API |
| 20 | `Sidebar 导航` | `CommandPalette`（cmdk） | 两条跳转入口 | `PrimaryNav.tsx`(673) vs `CommandPalette.tsx` | 可接受（互补） |
| 21 | `OverviewPage` | `LivePage` | 指标语义高度重合，仅刷新方式不同 | Overview 读 `GET /api/overview?sections=traffic` + `GET /api/events/summary`；Live 读 `GET /api/traces` + `/api/upstreams` + `/api/settings/analysis-queue` | 合并为同页两模式 |
| 22 | `lib/api.ts` | `lib/monitor.ts` | 两个 API 路径/封装入口 | 35 vs 32 文件引用 | 合并为一个 client |

---

## 12. 无入口 / 半成品 / 遗留清单

| 项 | 类型 | 证据 | 处理建议 |
|---|---|---|---|
| `upstream_targets` / `upstream_models` 表 | **无入口死代码（Schema 保留）** | 无功能性读写；仅 `store/schema_bootstrap.go` 在旧库升级时搬运/重建，`legacymigrate` 仍把它们列入迁移表说明 | 下一次 migration 删除 |
| `/api/resources`、`/api/resources/backfill` | **无入口死代码（API 保留）** | `server.go:905-906`，前端无调用 | 删除或补 UI |
| `/api/traces/{id}/trajectory` | **无入口死代码（API 保留）** | `api.ts` 中只定义了 `sessionTrajectory`，**没有 `traceTrajectory` 键**；也无人直接拼该 URL | 删除或补 UI |
| `telemetry.*` 配置 | **疑似半成品** | 校验并回显，发送端已移除 | 删除配置或补发送端 |
| `ui/avatar.tsx`、`ui/form.tsx`、`ui/scroll-area.tsx` | **无入口死代码（组件）** | 外部引用 0（`form` 连带 `react-hook-form` 失效） | 删除 + 卸依赖 |
| `patterns/copy-button.tsx` | **无入口死代码（组件）** | 外部引用 0 | 删除 |
| `hooks/useDebouncedValue.ts` | **无入口死代码（Hook）** | 导入 0 | 删除 |
| `@tanstack/react-virtual` | **未使用依赖** | `src` 内 0 引用 | 卸载 |
| `react-hook-form` | **事实未使用依赖** | 仅被死文件 `ui/form.tsx` 引用，`useForm` 0 调用 | 卸载 |
| `src/routes/RoutingPage.tsx` | 命名/职责不符 | `/routing` 只是 `App.tsx` 的 `LegacyRedirect` 到 `/channels`，无独立页面；该文件仅导出 4 个 panel | 移入 `components/routing/` |
| `src/components/common/ChartsImpl.tsx` | 技术债（1 行垫片） | 为保住 chunk 名而保留 | 与 smoke 正则一并清理 |
| 11 个隐藏 legacy preset + `github` 预设 | 兼容层 | `pkg/upstream/preset.go -> Preset.Replacement`（`presets.go` 是数据） | 老渠道清空后删 |
| legacy eval 表 | 兼容层 | `transfer/manifest.go -> legacyEvalImportTables` | 导入跳过，勿恢复 |
| `EventsPage.tsx:398-406` 硬编码中文 | i18n 违规 | **6 条**标签未走 `t()`（全部/未读/已读/已解决/已忽略/信息） | 补 key |

---

## 13. 统计

| 维度 | 数量 |
|---|---|
| 代理数据面入口路径 | 12 类；`canonicalClientPath()` 共 **7 条**别名映射 |
| Monitor API 端点 | 79 条 `HandleFunc`（+1 SPA） |
| 前端页面 / 路由 / tab | 16 / 25 / **42**（含模型详情 2 个） |
| 前端 panel 组件 | 26（`routes/*/*.tsx`） |
| 前端通用组件 | 80 tsx（ui 29 / patterns 21 / monitor 23 / common 2 / 顶层 5） |
| CLI 命令节点 / 叶子 | 55 / ≈42（`internal/cli` 口径） |
| MCP 工具 | 22 |
| 无 UI 调用的 API | **5**（`/api/resources`、`/api/resources/backfill`、`/api/traces/{id}/trajectory`、`/api/projects/backfill`、`/api/settings/channels`） |
| 功能性死代码/未用依赖 | 9 项（表 1、API 2、配置 1、组件 2 组共 4 个、Hook 1、依赖 2） |
| 命名/兼容/规范问题 | 5 项（`RoutingPage` 命名、`ChartsImpl` 垫片、legacy preset、eval 表、i18n 硬编码） |
| 前端死组件/Hook/依赖 | 7 项（组件 4 + Hook 1 + 依赖 2） |
| 重复建设对照 | 22 组（后端 12 + 前端 10） |
