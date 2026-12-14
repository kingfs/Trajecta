# 11 资产登记册（细粒度清单）

> **用途**：把"项目里到底有哪些东西"登记到可核对的粒度——路由、命令、工具、实体字段、协议包文件、传输表、辅助资产。
> **口径**：数量均为当前代码实测；路径相对仓库根；前端路径省略 `web/monitor-ui/src/`。
> **与其它文档的关系**：这里只登记"存在什么"；行为与规则见 01/03/04/10。

---

## 1. 数据资产

### 1.1 应用库表（31 张）

表名、列、索引与关系已在 `03 §1` 与 `03 §4` 逐项列出；此处只做索引：

| 域 | 表 |
|---|---|
| 流量索引 | `logs`(57 列)、`upstream_exchanges`、`resources`、`trace_resources` |
| 派生分析 | `trace_observations`、`trace_findings`、`analysis_runs`、`analysis_jobs`、`parse_jobs`、`parser_versions` |
| 会话/项目 | `session_summaries`、`trace_projects`、`session_projects`、`project_aliases` |
| 渠道/模型 | `channel_configs`、`channel_models`、`channel_probe_runs`、`model_aliases`、`model_catalog`、`upstream_targets`、`upstream_models` |
| Responses | `responses`、`response_items`、`request_audits`、`execution_events`、`tool_call_audits` |
| 审计/安全 | `system_events`、`credential_mask_audits`、`credential_mask_event_states` |
| 元数据 | `app_settings`、`app_schema_status` |

本地非 DB 存储：bbolt `secret_mask_mappings.db`（`meta`/`mappings`/`by_real`/`suppressed`/`suppressed_by_pair` 5 桶）、cassette 文件树、`trace_index.keys.json` 密钥环。

### 1.2 ent schema（23 个，345 字段）

> 生产代码实际引用 **13 个**（`03 §2`）；下表全量登记，便于评估 ent 收编/退役成本。

| 实体 | 字段 |
|---|---|
| `user` | username, password_hash, role, enabled, created_at, updated_at, last_login_at |
| `api_token` | name, token_hash, prefix, scope, enabled, created_at, expires_at, last_used_at |
| `channel_config` | id, name, description, source, base_url, provider_preset, plan, api_type, mode, capabilities_json, protocol_family, routing_profile, api_version, deployment, project, location, model_resource, api_key_ciphertext, api_key_hint, headers_json, proxy_json, enabled, priority, weight, capacity_hint, model_discovery, allow_unknown_models, created_at, updated_at, last_probe_at, last_probe_status, last_probe_error |
| `channel_model` | channel_id, model, display_name, source, enabled, supports_responses, supports_chat_completions, supports_embeddings, context_window, max_output_tokens, compact_history_item_threshold, upstream_model, profile_source, profile_adoption_status, input_modalities_json, output_modalities_json, raw_model_json, protocols_json, first_seen_at, last_seen_at, last_probe_at |
| `channel_probe_run` | id, channel_id, status, started_at, completed_at, discovered_count, enabled_count, endpoint, status_code, error_text, request_meta_json, response_sample_json |
| `model_catalog` | id, display_name, family, vendor, description, tags_json, first_seen_at, last_seen_at, last_used_at |
| `trace_log` | id, trace_id, version, request_id, recorded_at, model, provider, operation, endpoint, url, method, status_code, client_ip, error_text, prompt_tokens, completion_tokens, total_tokens, cached_tokens, is_stream, session_id, session_source, window_id, client_request_id, request_audit_id, response_id, selected_upstream_id, selected_upstream_base_url, selected_upstream_provider_preset, exchange_id, exchange_kind, exchange_role, parent_exchange_id, sequence_index, routing_policy, routing_score, routing_candidate_count, routing_failure_reason, route_target_id, channel_id, credential_id, sticky_status, sticky_previous_upstream_id, client_harness, client_harness_name, client_harness_version, client_harness_kind, client_harness_confidence, client_harness_tags_json |
| `trace_observation` | id, parser, parser_version, status, provider, operation, model, exchange_kind, exchange_role, parent_exchange_id, sequence_index, request_audit_id, response_id, summary_json, warnings_json, created_at, updated_at |
| `trace_finding` | trace_id, finding_id, category, severity, confidence, title, description, evidence_path, evidence_excerpt, node_id, match_hash, detector, detector_version, created_at |
| `analysis_job` | job_type, target_type, target_id, status, steps_json, request_json, result_json, last_error, attempts, created_at, updated_at, started_at, finished_at |
| `analysis_run` | trace_id, session_id, kind, analyzer, analyzer_version, model, input_ref, output_json, status, created_at |
| `parse_job` | trace_id, status, priority, attempts, last_error, created_at, updated_at |
| `parser_version` | parser, version, description, created_at |
| `system_event` | id, fingerprint, source, category, severity, status, title, message, details_json, trace_id, session_id, job_id, upstream_id, model, occurrence_count, first_seen_at, last_seen_at, created_at, updated_at, read_at, resolved_at |
| `credential_mask_audit` | id, trace_id, event_index, rule, vendor, kind, confidence, score, reasons, start_offset, end_offset, value_length, original_value, stand_in_value, storage_mode, detected_at, created_at |
| `response` | id, conversation_id, previous_response_id, status(6 态枚举), model, created_at, updated_at |
| `response_item` | id, kind, response_id, conversation_id, created_at, updated_at |
| `request_audit` | id, response_id, conversation_id, method, path, client_request_id, body_preview, status, error_text, created_at |
| `execution_event` | id, response_id, request_audit_id, conversation_id, event_type, phase, status, message, occurred_at |
| `tool_call_audit` | id, response_id, request_audit_id, conversation_id, call_id, tool_type, tool_name, executor, status, phase, error_text, started_at, completed_at, created_at |
| `upstream_exchange` | id, response_id, request_audit_id, request_id, trace_id, exchange_id, exchange_kind, exchange_role, parent_exchange_id, sequence_index, cassette_path, upstream_id, route_target, model, endpoint, status_code, started_at, completed_at, error_text |
| `upstream_model` | upstream_id, model, source, seen_at |
| `upstream_target` | id, base_url, provider_preset, protocol_family, routing_profile, enabled, priority, weight, capacity_hint, last_refresh_at, last_refresh_status, last_refresh_error |

> 注：`response` 的 `history_item_ids`/`output_item_ids`/`effective_tools`/`metadata`/`usage` 为 JSON 字段，上面的字段提取正则只覆盖 `field.*("<name>")`，JSON 字段名在代码中以 `field.JSON("...")` 出现，未全列；完整定义见 `ent/schema/response.go`。

---

## 2. HTTP 资产

### 2.1 Proxy（数据面）路径

见 `01 §4.3`（12 类 + 7 条别名）。注册点在 `internal/proxy/handler.go -> ServeHTTP()` 的分派逻辑，不在 mux 表里。

### 2.2 Monitor（管理面）79 条路由 → handler → 鉴权级别

> `A` = 任意登录角色；`AD` = admin；`public` = 免鉴权。提取自 `internal/monitor/server.go -> RegisterRoutes()`。

| 路径 | handler | 级别 |
|---|---|---|
| `/api/auth/status` | `authStatusAPIHandler` | public |
| `/api/auth/login` | `authLoginAPIHandler` | public |
| `/api/auth/logout` | `authLogoutAPIHandler` | public |
| `/healthz` | `healthAPIHandler` | public |
| `/debug/` | 匿名 404 或 pprof（`debug.pprof_enabled`） | public |
| `/api/auth/check` | `authCheckAPIHandler` | A |
| `/api/auth/me` | `authMeAPIHandler` | A |
| `/api/auth/password` | `authChangePasswordAPIHandler` | A |
| `/api/auth/tokens` | `authTokensAPIHandler` | A |
| `/api/auth/tokens/` | `authTokenDetailAPIHandler` | A |
| `/api/overview` | `overviewAPIHandler` | A |
| `/api/about` | `aboutAPIHandler` | A |
| `/api/version/latest` | `versionCheckAPIHandler` | A |
| `/api/events/summary` | `systemEventSummaryAPIHandler` | A |
| `/api/events/read-all` | `systemEventReadAllAPIHandler` | A |
| `/api/events/stream` | `systemEventStreamAPIHandler` | A |
| `/api/events/ws` | `realtimeSocketAPIHandler` | A |
| `/api/events` | `systemEventListAPIHandler` | A |
| `/api/events/` | `systemEventDetailAPIHandler` | A |
| `/api/responses/function-executors` | `responsesFunctionExecutorsAPIHandler` | AD |
| `/api/responses/audit/trace` | `responsesAuditTraceAPIHandler` | A |
| `/api/responses/audit/tool-calls` | `responsesToolCallAuditsAPIHandler` | A |
| `/api/routing/inspect` | `routingInspectAPIHandler` | A |
| `/api/settings/routing` | `routingSettingsAPIHandler` | AD |
| `/api/settings/analysis-queue` | `analysisQueueAPIHandler` | AD |
| `/api/settings/analysis-queue/reset-backfill` | `analysisQueueAPIHandler` | AD |
| `/api/settings/channels` | `channelBootstrapSettingsAPIHandler` | A |
| `/api/settings/network-proxy` | `networkProxySettingsAPIHandler` | AD |
| `/api/settings/rates-alerts` | `ratesAlertsSettingsAPIHandler` | AD |
| `/api/tls/certificate` | `tlsCertificateAPIHandler` | A |
| `/api/model-aliases/validate` | `modelAliasValidateAPIHandler` | A |
| `/api/model-aliases` | `configurationAPIHandler` | AD |
| `/api/model-aliases/` | `configurationAPIHandler` | AD |
| `/api/traces` | `listAPIHandler` | A |
| `/api/traces/` | `traceAPIHandlerWithSuppression` | A |
| `/api/resources` | `resourcesAPIHandler` | A |
| `/api/resources/backfill` | `resourceBackfillAPIHandler` | AD |
| `/api/projects` | `projectsAPIHandler` | A |
| `/api/projects/detection` | `projectDetectionAPIHandler` | A |
| `/api/project-aliases` | `projectAliasesAPIHandler` | AD |
| `/api/projects/backfill` | `projectBackfillAPIHandler` | AD |
| `/api/sessions` | `sessionListAPIHandler` | A |
| `/api/sessions/` | `sessionDetailAPIHandler` | A |
| `/api/findings` | `findingListAPIHandler` | A |
| `/api/analysis/batch/reanalyze` | `analysisBatchReanalyzeAPIHandler` | AD |
| `/api/analysis/jobs` | `analysisJobListAPIHandler` | A |
| `/api/analysis/jobs/` | `analysisJobDetailAPIHandler` | A |
| `/api/analysis` | `analysisListAPIHandler` | A |
| `/api/models` | `modelListAPIHandler` | A |
| `/api/models/` | `modelDetailAPIHandler` | A |
| `/api/model-square` | `modelSquareAPIHandler` | A |
| `/api/secret-masks` | `credentialMaskAuditListAPIHandler` | AD |
| `/api/secret-masks/` | `credentialMaskAuditDetailAPIHandler` | AD |
| `/api/secret-mappings` | `secretMappingListAPIHandler` | AD |
| `/api/secret-mappings/` | `secretMappingDeleteAPIHandler` | AD |
| `/api/secret-suppressions` | `secretSuppressionAPIHandler` | AD |
| `/api/secret-suppressions/` | `secretSuppressionDeleteAPIHandler` | AD |
| `/api/provider-probe/report/apply` | `providerProbeReportApplyAPIHandler` | AD |
| `/api/provider-probe/report` | `providerProbeReportAPIHandler` | AD |
| `/api/provider-probe` | `providerProbeAPIHandler` | AD |
| `/api/provider-model-test` | `providerModelTestAPIHandler` | AD |
| `/api/provider-model-detect` | `providerModelDetectAPIHandler` | AD |
| `/api/channels` | `channelListCreateAPIHandler` | AD |
| `/api/channels/` | `channelDetailAPIHandler` | AD |
| `/api/provider-presets` | `providerPresetAPIHandler` | A |
| `/api/catalog/providers` | `providerCatalogAPIHandler` | A |
| `/api/plugins` | `pluginsAPIHandler` | AD |
| `/api/plugins/` | `pluginDetailAPIHandler` | AD |
| `/api/detector-plugins` | `detectorPluginsAPIHandler` | AD |
| `/api/detector-plugins/stats` | `detectorPluginStatsAPIHandler` | AD |
| `/api/detector-plugins/secretmask/test` | `detectorSandboxAPIHandler` | AD |
| `/api/detector-plugins/` | `detectorPluginDetailAPIHandler` | AD |
| `/api/xir/structure` | `xirStructureAPIHandler` | A |
| `/api/upstreams` | `upstreamListAPIHandler` | A |
| `/api/upstreams/` | `upstreamDetailAPIHandler` | A |
| `/api/system/runtime` | `systemRuntimeAPIHandler` | AD |
| `/api/system/db` | `systemDatabaseAPIHandler` | AD |
| `/api/system/slow-queries` | `systemSlowQueriesAPIHandler` | AD |
| `/api/system/host` | `systemHostAPIHandler` | AD |

> 总计 79 条 `HandleFunc`；未注册的 `/api/*` 落到 `appHandler()` 返回 404。

---

## 3. CLI 资产（66 个节点，按组登记）

### 3.1 `trajecta`（运维 CLI，`internal/cli` 注册）

| 命令 | 说明 |
|---|---|
| `analyze` | Analyze recorded traces and rebuild derived observations |
| `analyze reparse` | Rebuild Observation IR for a recorded trace |
| `analyze scan` | Run deterministic audit detectors for a parsed trace |
| `analyze repair-usage` | Re-extract usage and repair derived token metrics |
| `analyze backfill-exchanges` | Backfill exchange metadata without rewriting cassettes |
| `analyze reanalyze` | Composed reanalysis for a trace or session |
| `analyze batch` | Repair/reparse/scan/reanalyze for many traces |
| `analyze refresh` | Refresh derived analysis for traces/sessions/filters |
| `analyze session` | Deterministic session analysis |
| `analyze regroup-findings` | Fold duplicate finding rows by value fingerprint |
| `audit` | Query stored audit traces |
| `audit query` | Query a stored Responses audit trace |
| `audit tool-calls` | Query stored tool-call audit records |
| `auth` | Manage users, tokens, and auth migrations |
| `auth migrate` / `status` | Auth 库迁移与应用/查看状态 |
| `auth init-user` / `set-role` / `disable-user` / `enable-user` / `reset-password` | 用户管理 |
| `auth create-token` | 创建 API token（`--scope`） |
| `config inspect` | 打印脱敏后的生效配置 |
| `db` | 应用库迁移与维护 |
| `db migrate {up,down,status,optimize-indexes}` | 迁移应用/回滚/状态/索引优化 |
| `db summary rebuild sessions` | 从 `logs` 重建 `session_summaries` |
| `db secret {status,export,rotate}` | 渠道密钥环查看/导出/轮换 |
| `db secret-mapping {stats,list,delete,prune,compact}` | bbolt 映射文件维护 |
| `db cleanup requests` | 按状态码删请求 + 派生数据（默认删 cassette，`--keep-cassettes` 保留） |
| `doctor` | 离线启动诊断 |
| `export` | 导出可移植 bundle |
| `import <bundle>` | 合并 bundle |
| `migrate` | 旧 V2 cassette → V3 + 重建索引 |
| `models codex-config <model>` | 生成 Codex profile TOML 建议 |
| `provider {probe,probe-apply,probe-report}` | 供应商探测/应用/批量报告 |
| `schema [command...]` | 输出机器可读 CLI schema |
| `tools status` | hosted 工具就绪检查 |
| `upgrade` | 旧 llm-tracelab 部署整体升级（dry-run 默认） |
| `upgrade {env,db,cassettes,sqlite}` | 分步执行 |
| `layout {plan,apply}` | cassette 目录重排（plan 只读） |
| `version` | 构建信息 |

### 3.2 `server`（运行时）

| 命令 | 说明 |
|---|---|
| `server` / `server serve` | 启动代理、录制、Monitor、MCP |
| `server version` | 构建信息 |
| `server completion {bash,zsh,fish,powershell}` | shell 补全 |

---

## 4. MCP 工具（22 个）

| 工具 | handler | 用途 |
|---|---|---|
| `list_traces` | `listTraces` | 分页列 trace，支持 provider/model/query/观测状态/harness 过滤 |
| `get_trace` | `getTrace` | 单 trace 详情，可选原始 HTTP |
| `query_routing_decisions` | `queryRoutingDecisions` | 路由决策事件（候选/选中/结果/失败原因） |
| `query_sticky_routing` | `queryStickyRouting` | sticky 事件检索 |
| `list_trace_findings` | `listTraceFindings` | 单 trace findings |
| `query_dangerous_tool_calls` | `queryDangerousToolCalls` | 危险命令/不安全工具调用 |
| `query_sensitive_data_findings` | `querySensitiveDataFindings` | 凭据/敏感数据 findings |
| `list_sessions` | `listSessions` | 会话列表 |
| `list_upstreams` | `listUpstreams` | 上游分析 |
| `query_failures` | `queryFailures` | 失败 trace |
| `summarize_failure_clusters` | `summarizeFailureClusters` | 失败聚类摘要 |
| `list_system_events` | `listSystemEvents` | 系统事件 |
| `get_system_event` | `getSystemEvent` | 单事件详情 |
| `summarize_system_events` | `summarizeSystemEvents` | 事件计数与最新事件 |
| `query_unread_system_events` | `queryUnreadSystemEvents` | 未读告警 |
| `responses_audit_trace` | `responsesAuditTrace` | Responses 审计链 |
| `responses_audit_tool_calls` | `responsesAuditToolCalls` | 工具调用审计 |
| `reanalyze_trace` | `reanalyzeTrace` | 单 trace 重分析（同步/异步入队） |
| `reanalyze_session` | `reanalyzeSession` | 单会话重分析 |
| `list_analysis_jobs` | `listAnalysisJobs` | 分析任务列表 |
| `get_analysis_job` | `getAnalysisJob` | 分析任务详情 |
| `list_credential_masks` | `listCredentialMasks` | 遮蔽替换记录（真值/假值） |

> 注册点：`internal/mcpserver/server.go`；入口在 Monitor mux 的 `/mcp`，作用域 `ScopeMCP`。

---

## 5. 协议与模型资产

### 5.1 `pkg/xir`（36 个源文件，Exchange IR）

| 子域 | 文件 |
|---|---|
| 顶层 | `types.go`、`envelope.go`、`rewrite.go` |
| wire | `wire/wire.go`（span-preserving JSON） |
| codec/chat | `decode.go`、`encode.go` |
| codec/responses | `decode.go`、`encode.go`、`responses.go` |
| codec/messages | `codec.go`、`content.go`、`request.go`、`response.go` |
| codec/gemini | `gemini.go`、`decode_request.go`、`decode_response.go`、`encode_request.go`、`encode_response.go`、`extensions.go`、`wirefields.go` |
| codec/registry | `registry.go` |
| convert | `convert.go`、`errors.go`、`losses.go`、`normalize.go` |
| hook | `hook.go`、`plan.go`、`points.go`、`registry.go` |
| stream | `stream.go`、`assembler.go`、`decoder.go`、`encoder.go` |
| audit | `audit/audit.go`、`audit/point.go` |
| schema | `schema/schema.go` |

### 5.2 `pkg/observe`（9 文件，Observation IR + 各协议 parser）

`ir.go`（IR 定义）、`parser.go`（分发）、`openai.go`、`anthropic.go`、`gemini.go`、`entry.go`（客户端入口交换）、`node_text.go`、`http_error.go`、`tool_result_error.go`。

### 5.3 `pkg/llm`（13 文件）

`llm.go`、`openai.go`、`anthropic.go`、`google.go`、`responses.go`、`adapter.go`、`canonical.go`、`pipeline.go`、`stream.go`、`trace.go`、`models.go`、`helpers.go`、`errors.go`。

### 5.4 上游目录

`pkg/upstream/`：`preset.go`（类型 + `Replacement`）、`presets.go`（35 个内置预设：23 可见 + 12 hidden）、`plugins.go`（插件视图）、`credential.go`、`models.go` 等。

---

## 6. 传输资产（`trajecta export/import` 的 18 张表）

| 顺序 | 表 | 说明 |
|---:|---|---|
| 1 | `channel_configs` | 渠道（凭据重加密；按 base_url+明文 key 合并） |
| 2 | `channel_models` | 渠道模型 |
| 3 | `model_aliases` | 模型别名 |
| 4 | `model_catalog` | 模型目录 |
| 5 | `project_aliases` | 项目别名（操作员数据） |
| 6 | `app_settings` | 运行时设置 |
| 7 | `channel_probe_runs` | 探测历史 |
| 8 | `responses` | Responses 状态 |
| 9 | `response_items` | 对话条目 |
| 10 | `request_audits` | 请求审计 |
| 11 | `execution_events` | 执行事件 |
| 12 | `tool_call_audits` | 工具调用审计 |
| 13 | `system_events` | 系统事件 |
| 14 | `analysis_runs` | 分析历史 |
| 15 | `logs` | 流量索引（保留原 `trace_id`） |
| 16 | `upstream_exchanges` | 子交换 |
| 17 | `credential_mask_audits` | 遮蔽明文对 |
| 18 | `credential_mask_event_states` | 遮蔽事件状态 |

> 未传输的派生表：`trace_observations`、`trace_findings`、`parse_jobs`、`analysis_jobs`、`session_summaries`、`resources`、`trace_resources`、`trace_projects`、`session_projects`——由目标端从 cassette 重建（`03 §6.10`）。

---

## 7. 辅助资产

| 资产 | 内容 | 用途 |
|---|---|---|
| `formal/tla/` | `JobQueue.tla`、`KeyRotation.tla`、`LocalRetry.tla`、`OutputIndices.tla`、`PluginConfig.tla`、`RouterHealth.tla`（各含 buggy/fixed cfg） | 对队列、密钥轮换、重试、索引、插件、路由健康做 TLC 模型检查；`task verify:state-machines` 手动触发，**不进 CI** |
| `scripts/` | `validate_atif.py`、`atif_tests/`、`atif_vendor/`、`bench-xir-trend.sh`、`postgres-baseline.sh`、`postgres/`、`docker-build-env.sh` | ATIF 离线校验、bench 趋势、Postgres 基线采集、构建环境 |
| `docker/` | `caddy/{Dockerfile,Caddyfile,entrypoint.sh}` | TLS 前台：443 Monitor / 8443 代理，证书卷 `/certs` |
| `docker-compose*.yml` | 主栈、override（本地构建）、tools（SearXNG） | 部署编排 |
| `tests/live/` | 黑盒套件（proxy、录制、索引、Monitor 读写、MCP、分析、回放、故障转移） | 需真实上游密钥，nightly/手动 |
| `unittest/` | 跨包回放集成（`go-openai` SDK 驱动） | 验证 SDK 兼容与 replay |
| `internal/benchcorpus/` | 基准语料（684 行） | 仅供 benchmark |
| `images/` | 文档截图（README 用） | 非代码资产 |

---

## 8. 前端资产

| 资产 | 数量 | 位置/说明 |
|---|---|---|
| 页面组件 | 16 | `web/monitor-ui/src/routes/*Page.tsx`（全部 `lazy()`） |
| 路由条目 | 25 | 16 页面 + 6 legacy redirect + 1 catch-all + `/` 重定向（`App.tsx`） |
| tab | 42 | 质量 7、系统 8、会话 7、trace 9、流量 3、模型列表 2、模型详情 2、接入 2、插件 2 |
| 组件（`components/` 子树） | 80 tsx / 13,415 行 | ui 29 / patterns 21 tsx / monitor 23 / common 2 / 顶层 5 |
| 全 `src` | 128 tsx / 33,006 行 | 含 routes/lib/hooks |
| 页面 panel | 26 | `routes/*/*.tsx` |
| locale | 14 命名空间 × 2 语言 | `src/locales/{zh-CN,en}` |

> 组件级聚类、伪公共组件、样式乱象见 `01 §6` 与 `08 §3–§4`。

---

## 9. 包依赖矩阵（仅生产文件，去重）

> 口径：`find <pkg> -name '*.go' -not -name '*_test.go'` 后提取 `internal/`/`pkg/` import 去重；**不含测试导入**。
> 读法：`internal/monitor`(30) 与 `internal/proxy`(27) 是两个扇出中心；`pkg/*` 是底座（0–2 依赖）。依赖方向基本单向：`internal → pkg`，反向仅 `pkg/secretmask` 被多处使用而无内部依赖。

**internal 层**

| 包 | 依赖数 | 依赖 |
|---|---:|---|
| internal/analyzer | 2 | pkg/observe, pkg/secretmask |
| internal/appdb | 4 | internal/appdbmigrate, internal/auth, internal/config, internal/store |
| internal/appdbmigrate | 1 | internal/config |
| internal/audit | 10 | internal/detector, pkg/detect, pkg/detect/secretmask, pkg/recordfile, pkg/usage, pkg/xir, pkg/xir/audit, pkg/xir/codec/registry, pkg/xir/hook, pkg/xir/stream |
| internal/auth | 3 | internal/appdbmigrate, internal/config, internal/store |
| internal/benchcorpus | 2 | pkg/usage, pkg/xir |
| internal/channel | 6 | internal/config, internal/modelprobe, internal/netproxy, internal/providerprobe, internal/store, internal/upstream |
| internal/chaos | 1 | internal/config |
| internal/cli | 18 | internal/appdb, internal/appdbmigrate, internal/auth, internal/channel, internal/config, internal/detector, internal/migrate, internal/providerprobe, internal/reanalysis, internal/redaction, internal/responses/audit, internal/responses/tools/hosted, internal/responses/tools/websearch, internal/sessionanalysis, internal/store, internal/transfer, pkg/observe, pkg/secretmask |
| internal/config | 2 | internal/netproxy, internal/redaction |
| internal/detector | 8 | internal/analyzer, internal/store, pkg/detect, pkg/detect/secretmask, pkg/secretmask, pkg/xir, pkg/xir/codec/registry, pkg/xir/hook |
| internal/gateway | 6 | internal/recorder, pkg/llm, pkg/protocolconvert, pkg/secretmask, pkg/usage, pkg/xir |
| internal/httpsecurity | 0 | — |
| internal/legacymigrate | 2 | internal/redaction, pkg/recordfile |
| internal/limit | 0 | — |
| internal/mcpserver | 6 | internal/monitor, internal/reanalysis, internal/responses/audit, internal/router, internal/store, pkg/recordfile |
| internal/migrate | 2 | internal/store, pkg/recordfile |
| internal/modelinfo | 0 | — |
| internal/modelprobe | 2 | internal/redaction, internal/upstream |
| internal/monitor | 30 | internal/{analyzer,audit,auth,channel,config,detector,modelinfo,modelprobe,netproxy,observeworker,providerprobe,reanalysis,resources,routeplan,router,sessionsteps,store,tlscert,trajectory,upstream}, internal/responses/{audit,functionexec}, pkg/{identify,llm,observe,recordfile,secretmask,upstream,xir}, pkg/xir/schema |
| internal/netproxy | 0 | — |
| internal/observeworker | 7 | internal/detector, internal/projectid, internal/resources, internal/store, internal/xirobserve, pkg/observe, pkg/recordfile |
| internal/projectid | 1 | pkg/observe |
| internal/providerprobe | 2 | internal/netproxy, internal/upstream |
| internal/proxy | 27 | internal/{auth,chaos,config,detector,gateway,limit,netproxy,recorder,redaction,routeplan,router,store,upstream}, internal/responses/{audit,chatclient,functionexec,httpapi,protocol,runtime}, internal/responses/tools/{mcp,websearch}, pkg/{llm,protocolconvert,secretmask,session,xir}, pkg/xir/convert |
| internal/reanalysis | 8 | internal/analyzer, internal/detector, internal/observeworker, internal/sessionanalysis, internal/store, pkg/llm, pkg/observe, pkg/recordfile |
| internal/recorder | 7 | internal/redaction, internal/responses/audit, internal/store, pkg/harness, pkg/llm, pkg/recordfile, pkg/usage |
| internal/redaction | 0 | — |
| internal/resources | 2 | pkg/observe, pkg/secretmask |
| internal/responses | 0 | —（代码在 8 个子包） |
| internal/routeplan | 0 | — |
| internal/router | 8 | internal/config, internal/routeplan, internal/upstream, pkg/llm, pkg/protocolconvert, pkg/route, pkg/session, pkg/xir |
| internal/sessionanalysis | 2 | internal/store, pkg/observe |
| internal/sessionsteps | 4 | internal/store, pkg/llm, pkg/observe, pkg/recordfile |
| internal/store | 6 | internal/config, internal/redaction, pkg/llm, pkg/observe, pkg/recordfile, pkg/secretmask |
| internal/testnet | 0 | — |
| internal/tlscert | 1 | internal/store |
| internal/trajectory | 0 | — |
| internal/transfer | 1 | internal/store |
| internal/upstream | 6 | internal/config, internal/netproxy, pkg/llm, pkg/protocolconvert, pkg/upstream, pkg/xir |
| internal/xirobserve | 7 | pkg/llm, pkg/observe, pkg/usage, pkg/xir, pkg/xir/codec/registry, pkg/xir/stream, pkg/xir/wire |

**pkg 层（依赖更少，可视为底座）**

| 包 | 依赖数 | 依赖 |
|---|---:|---|
| pkg/detect | 0 | — |
| pkg/harness | 0 | — |
| pkg/identify | 1 | pkg/secretmask |
| pkg/llm | 1 | pkg/recordfile |
| pkg/observe | 2 | pkg/llm, pkg/recordfile |
| pkg/protocolconvert | 1 | pkg/llm |
| pkg/recordfile | 0 | — |
| pkg/replay | 1 | pkg/recordfile |
| pkg/route | 2 | pkg/session, pkg/xir |
| pkg/secretmask | 0 | — |
| pkg/session | 0 | — |
| pkg/upstream | 2 | pkg/session, pkg/xir |
| pkg/usage | 0 | — |
| pkg/xir | 2 | pkg/usage, pkg/xir/wire |

**结构性观察**：

1. **无 import 环**（Go 编译器保证），但存在"共享实例"式的逻辑耦合：`monitor` 与 `proxy` 都直接持有 `store`/`router`/`detector`。
2. **底座清晰**：`pkg/recordfile`、`pkg/secretmask`、`pkg/session`、`pkg/usage`、`pkg/detect`、`pkg/harness` 零内部依赖，可独立测试与复用。
3. **中转层偏重**：`internal/gateway` 依赖 `recorder`（转发 core 反向依赖录制），是少数方向不理想的边。
4. **`internal/responses` 是容器包**：自身 0 依赖，代码分布在其 8 个子包中（`runtime`/`httpapi`/`chatclient`/`audit`/`functionexec`/`tools`/`protocol`/`codexfixtures`）。

---

## 10. 登记册维护

| 变更 | 需更新 |
|---|---|
| 新增/删除 HTTP 路由 | §2.2（并核对 79 条计数） |
| 新增/删除 CLI 命令或 flag | §3 |
| 新增/删除 MCP 工具 | §4（并核对 22） |
| 新增 ent schema 或字段 | §1.2（并核对 23/345） |
| 新增迁移 | `10 §1` 时间轴 |
| 新增传输表 | §6（并核对 18） |
| 新增辅助资产 | §7 |

> 本文件是"清单"，数字必须能用 `rg`/`wc` 复现；新增项若无法复现，不得登记。
