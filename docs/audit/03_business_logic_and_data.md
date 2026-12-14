# 03 核心业务逻辑、数据模型与不变量

> 事实来源：`internal/store/sqlite_schema.go`（31 表 DDL）、`ent/schema/*.go`（23 实体）、`internal/store/secret_mapping_store.go`（bbolt）、`internal/router/router.go`（评分/健康）、`pkg/secretmask/*`、`internal/transfer/*`、`web/monitor-ui/src/lib/{auth.tsx,queryClient.ts,realtime.ts,monitor.ts}`、`web/monitor-ui/src/components/patterns/url-state.ts`。
>
> 本章的「不变量」是**重构时不允许改变的行为契约**，逐条给出行号/符号级证据。
> **路径约定**：前端路径省略 `web/monitor-ui/src/` 前缀；`routes/…` = `web/monitor-ui/src/routes/…`；后端路径相对仓库根。

---

## 0. 存储分层

| 层 | 介质 | 内容 | 事实源地位 |
|---|---|---|---|
| 原始证据 | 文件系统 `.http` cassette | 完整 HTTP 交换（含凭据，按设计不脱敏） | 回放与详情页的事实源 |
| 应用库 | Postgres（默认）/ SQLite | 索引、派生、配置、审计（31 表） | 列表/聚合/路由配置 |
| ORM 子集 | ent（同库） | **23 schema，生产引用 13 实体**（见 §2）：user/api_token/response/response_item/execution_event/request_audit/tool_call_audit/upstream_exchange/channel_config/channel_model/channel_probe_run/model_catalog/trace_log | 与 raw SQL 双轨 |
| 本地键值 | bbolt `secret_mask_mappings.db` | 遮蔽映射 + 抑制名单 | 单进程独占锁 |
| 前端缓存 | 浏览器 | QueryClient 缓存 + 4 Context + URL 参数 | 非持久 |

---

## 1. 应用数据库表结构（31 张）

### 1.1 索引与流量

| 表 | 主键 | 关键列 | 说明 |
|---|---|---|---|
| `logs` | `path`（**cassette 路径**） | **DDL 55 列 + 运行时 2 列 = 57**（`request_audit_id`/`response_id` 由 `ensureColumn("logs",…)` 补）：`trace_id`、`recorded_at`、`model`、`endpoint`、`status_code`、`duration_ms`、`ttft_ms`、四类 token、`session_id/session_source/window_id`、`exchange_id/kind/role/parent_exchange_id/sequence_index`、`selected_upstream_id/base_url/provider_preset`、`routing_policy/score/candidate_count/failure_reason`、`route_target_id`、`channel_id`、`credential_id`、`sticky_status/previous_upstream_id`、`client_harness*`(6) | 一条 cassette 一行；路径作主键 ⇒ 重排仓库必须同步改本表 |
| `upstream_exchanges` | `id` | `response_id`、`request_audit_id`、`trace_id`、`exchange_id`、`cassette_path`、`upstream_id`、`route_target`、`status_code`、`started/completed_at` | 本地 Responses 子调用；`cassette_path` 是重排第二处 |
| `resources` | `id` 自增 | `kind`、`value`、`value_hash`、`last_trace_id`、`first/last_seen_at`；唯一 `(kind, value_hash)` | 全局去重，不存文件内容 |
| `trace_resources` | `(trace_id, resource_id)` | `access_count`、`first_position` | 关系表 |

### 1.2 派生分析

| 表 | 主键 | 关键列 | 说明 |
|---|---|---|---|
| `trace_observations` | `trace_id` | `parser`、`parser_version`、`status`、`provider/operation/model`、`exchange_*`、`summary_json`、`warnings_json` | 只存摘要，节点树不落库 |
| `trace_findings` | `id` 自增 | 唯一 `(trace_id, finding_id)`、`category`、`severity`、`confidence`、`detector`、`detector_version`、`match_hash`、`node_id`、`evidence_*` | 重复由 `regroup-findings` 折叠 |
| `analysis_runs` | `id` 自增 | `trace_id`/`session_id`、`kind`、`analyzer`、`output_json`、`status` | 历史记录 |
| `analysis_jobs` | `id` 自增 | `job_type`、`target_type/id`、`status`、`steps_json`、`request_json`、`result_json`、`attempts`、`started/finished_at` | 索引 `(status, updated_at ASC)` |
| `parse_jobs` | `id` 自增 | `trace_id`（唯一）、`status`、`priority`(`fresh`/`backfill`)、`attempts`、`last_error` | DDL 先按 trace_id 去重再建唯一索引 |
| `parser_versions` | `(parser, version)` | `description` | 版本登记 |

### 1.3 会话与项目

| 表 | 主键 | 关键列 |
|---|---|---|
| `session_summaries` | `session_id` | `request_count`、`first/last_seen`、`last_model`、`providers`、`success/failed_request`、`success_rate`、`total_tokens`、`avg_ttft`、`total_duration`、`stream_count` |
| `trace_projects` | `trace_id` | `session_id`、`status`(`declared`/`rejected`)、`root`、`root_key`、`source`、`reason`、`evidence`、`multiple_roots` |
| `session_projects` | `session_id` | `root/root_key`（首个声明）、`latest_root*`、`switch_count`、`first_trace_id`、`first/last_declared_at` |
| `project_aliases` | `alias_key` | `canonical_key`、`canonical_root`、`note` |

### 1.4 渠道与模型

| 表 | 主键 | 关键列 | 说明 |
|---|---|---|---|
| `channel_configs` | `id` | `base_url`、`provider_preset`、`plan`、`api_type`、`capabilities_json`、`api_key_ciphertext`、`api_key_hint`、`headers_json`、`proxy_json`、`enabled`、`priority`、`weight`、`capacity_hint`、`model_discovery`、`allow_unknown_models`(**deprecated**)、`last_probe_*` | 渠道唯一配置源 |
| `channel_models` | `id`，唯一 `(channel_id, model)` | `enabled`、`supports_responses/chat_completions/embeddings`（**三态 NULL**）、`context_window`、`max_output_tokens`、`compact_history_item_threshold`、`upstream_model`、`profile_source/adoption_status`、`protocols_json`、`last_probe_at` | 路由授权唯一来源 |
| `channel_probe_runs` | `id` | `status`、`duration_ms`、`discovered/enabled_count`、`request_meta_json`、`response_sample_json` | probe 诊断 |
| `model_aliases` | `id` | `alias`、`target_model`、`channel_id`、`enabled`、`source` | `channel_id=''` 为全局 |
| `model_catalog` | `model` | `display_name`、`family`、`vendor`、`tags_json`、`last_used_at` | 见过的模型 |
| `upstream_targets` / `upstream_models` | `id` | 旧投影 | **死表**：无功能性读写；`schema_bootstrap.go` 仅在旧库升级时搬运，`legacymigrate` 仍把两张表列入迁移清单 |

### 1.5 Responses 运行时（ent）

| 表 | 关键列 |
|---|---|
| `responses` | `conversation_id`、`previous_response_id`、`status`（默认 `queued`）、`model`、`history_item_ids`、`output_item_ids`、`effective_tools`、`metadata`、`usage`、`error` |
| `response_items` | `kind`、`response_id`、`conversation_id`、`payload` |
| `request_audits` | `response_id`、`method`、`path`、`client_request_id`、`header_json`、`body_preview`（**预览非全文**）、`body_sha256`、`redaction_json`、`status` |
| `execution_events` | `response_id`、`request_audit_id`、`event_type`、`phase`、`status`、`details_json`、`occurred_at` |
| `tool_call_audits` | `call_id`、`tool_type/name`、`executor`、`status`、`phase`、`input/output_json` |

### 1.6 审计与安全

| 表 | 关键列 | 说明 |
|---|---|---|
| `system_events` | 唯一 `fingerprint`、`source`、`category`、`severity`（默认 `error`）、`status`、`title`、`message`、`details_json`、`trace/session/job/upstream/model`、`occurrence_count`、`first/last_seen_at`、`read_at/resolved_at` | 列 **无 DEFAULT**；`error` 是 Go 侧 `UpsertSystemEvent()` 的默认值 | 同 fingerprint 折叠计数 |
| `credential_mask_audits` | 唯一 `(trace_id, event_index)`、`rule`、`vendor`、`kind`、`confidence`、`score`、`reasons`、`start/end_offset`、`value_length`、`original_value`、`stand_in_value`、`storage_mode`、`detected_at` | **唯一存明文真值对** |
| `credential_mask_event_states` | `(trace_id, rule)`、`status`、`read_at`、`resolved_at` | 复用 `SystemEventStatus*` 常量 |

### 1.7 元数据

`app_settings`（`setting_key` 主键）、`app_schema_status`（`namespace` 主键，`version/mode/source/updated_at`）。

---

## 2. ent 实体（23 schema，生产代码引用 **13 个**）

| 实体 | 使用方 |
|---|---|
| `User`（`username` 唯一、`password_hash` Sensitive、`role` 默认 `admin`、`enabled`） | `internal/auth/store.go` |
| `APIToken`（User 的边 `tokens`） | 同上 |
| `Response` / `ResponseItem` | `responses/runtime/ent_store.go` |
| `ExecutionEvent` | `responses/audit/query.go` |
| `RequestAudit` / `ToolCallAudit` / `UpstreamExchange` | `responses/audit/query.go`、`responses/audit/ent.go`（**活跃**，不是仅生成） |
| `ChannelConfig` / `ChannelModel` / `ChannelProbeRun` / `ModelCatalog` | `internal/store/channel_store.go`（整文件 ent） |
| `TraceLog` | `internal/store/store.go -> listPage()`（分页用 ent，`Stats()` 用 raw） |
| 其余 **10** 个（`trace_finding`、`trace_observation`、`parse_job`、`analysis_job`、`analysis_run`、`system_event`、`credential_mask_audit`、`upstream_target`、`upstream_model`、`parser_version`） | 仅参与生成与 `migrate.Tables`，**无生产引用** |

**不变量**：`store.txView()` 必须让 ent 与 raw SQL 共用同一个 `*sql.Tx`（`ent/dao` 的 driver 绑定 `entsql.Conn{ExecQuerier: tx}`）；任何绕过它直连 `s.db` 的写都会脱离 `ConfigurationTransaction`。

---

## 3. bbolt `secret_mask_mappings.db`

| bucket | key | value | 语义 |
|---|---|---|---|
| `meta` | `version`/`mapping_seq`/`suppression_seq` | 版本号与自增序列 | 存储版本与计数器 |
| `mappings` | 8 字节 seq | 加密后的 `secretmask.Mapping` | **主记录**，按 seq 递增 |
| `by_real` | `HMAC(真值)` | 8 字节 seq | 反查索引；真值不以明文作键 |
| `suppressed` | `(rule, real)` 派生键 | `{reason, created_at}` | 抑制名单；空 rule = 所有规则 |
| `suppressed_by_pair` | 同上 | 同上 | 按对查询辅助索引 |

- 加密：本地 keyring（`{{output_dir}}/trace_index.keys.json`，`trace_index.secret` 活动密钥）。
- 生命周期：`serve` 独占打开；CLI `db secret-mapping` 必须停服。
- `mapping_store.load_limit=0`（默认）= 启动加载全部。

---

## 4. 表间关系

```mermaid
erDiagram
    channel_configs ||--o{ channel_models : "channel_id"
    channel_configs ||--o{ channel_probe_runs : "channel_id"
    channel_configs ||--o{ model_aliases : "channel_id(空=全局)"
    channel_models }o--|| model_catalog : "model(松关联)"

    logs ||--o| trace_observations : "trace_id"
    logs ||--o{ trace_findings : "trace_id"
    logs ||--o{ trace_resources : "trace_id"
    logs ||--o| trace_projects : "trace_id"
    logs ||--o{ credential_mask_audits : "trace_id"
    logs ||--o| parse_jobs : "trace_id(唯一)"
    resources ||--o{ trace_resources : "resource_id"

    session_summaries ||--o{ session_projects : "session_id(弱)"
    project_aliases }o--|| session_projects : "alias_key→root_key(读时)"

    responses ||--o{ response_items : "response_id"
    responses ||--o{ request_audits : "response_id"
    responses ||--o{ execution_events : "response_id"
    responses ||--o{ upstream_exchanges : "response_id"
    request_audits ||--o{ tool_call_audits : "request_audit_id"
    upstream_exchanges }o--|| logs : "trace_id(可选)"

    system_events ||--o{ credential_mask_event_states : "trace_id+rule(弱)"
```

**事实约束**：全库**无外键约束**；删除依赖 `internal/store/cleanup.go -> requestCleanupDerivedTables` 的显式列表。

---

## 5. 前端核心状态

无 Redux/Zustand/Jotai（`package.json` 与 `src` 均无）。状态分五层：

| 层 | 载体 | 内容 | 文件 |
|---|---|---|---|
| 认证 | `AuthContext` | `loading/required/authorized/error/user` + `login/logout/refresh/changePassword`；401 事件 `trajecta:unauthorized`（`requestJSON` 排除 login/status/check 三条握手路径） | `web/monitor-ui/src/lib/auth.tsx` |
| 服务端缓存 | `QueryClient` | `retry:false`、`refetchOnWindowFocus:false`、`staleTime:5s`、`gcTime:5min` | `web/monitor-ui/src/lib/queryClient.ts` |
| 实时 | `RealtimeProvider` + WS | topic 前缀表驱动；集合查询失效，**详情 URL 被 `REALTIME_SNAPSHOT_ROOTS` 显式排除**（trace/session/model/channel/upstream 的 `/{id}` 视为快照，不随新流量重取） | `web/monitor-ui/src/components/RealtimeProvider.tsx`、`web/monitor-ui/src/lib/realtime.ts` |
| URL | 2 种机制 + 1 个写辅助 | 裸 `useSearchParams`(20 文件) / nuqs `url-state.ts`(1 直接 import + 1 adapter)；`setOrDeleteParam`(19 文件) 是前者的写辅助，不是独立机制 | `web/monitor-ui/src/lib/monitor.ts`、`web/monitor-ui/src/components/patterns/url-state.ts` |
| 国际化 | `I18nContext` | 14 命名空间 × 2 语言（5,141 行） | `web/monitor-ui/src/lib/i18n.tsx`、`web/monitor-ui/src/locales/*` |

**组件内状态**：普遍 `useState` + 受控输入；`useEffect` 只用于"URL → 本地草稿"同步（如 `RequestsPanel.tsx:84-86`）与订阅。

**不变量（前端）**：
- URL 是过滤/分页/tab/窗口的**唯一持久状态**；刷新页面必须还原同样的查询。
- `QueryClient` 默认 `retry:false`：首个失败即渲染错误态，**不允许**改成默认重试（会破坏错误态测试与本地 down 场景的体验）。
- WS 失效由 `REALTIME_TOPIC_PREFIXES`（traffic 11 条 + events + system）按**最长前缀**匹配；`REALTIME_SNAPSHOT_ROOTS` 的 5 条是**排除表**，用于让 `/{id}` 详情不随新流量重取。新增端点若前缀未登记，页面不会自动刷新。
- `staleTime:5s` 是"同屏多组件同 URL 去重"的唯一机制，改动会影响事件页/侧栏的双读。

---

## 6. 硬核业务规则与不变量

### 6.1 状态机

#### (1) `parse_jobs`

```mermaid
stateDiagram-v2
    [*] --> queued: EnqueueParseJob / ReleaseParseJob
    queued --> running: ClaimParseJobs / ClaimBackfillParseJobs
    running --> queued: RequeueOrFailParseJob(attempts<max) / ReleaseParseJob
    running --> failed: RequeueOrFailParseJob(attempts>=parse_max_attempts)
    running --> queued: ReclaimStaleParseJobs(running>5min)
```

- 双车道（`fresh`/`backfill`）分别 claim；历史积压不可能延迟新 trace。
- 失败回队保留 `last_error`（截断 2000 字节）；到上限转 `failed` **并写 `system_events`**（`systemEventForParseFailure`）。
- `ReleaseParseJob` 是乐观锁：仅 `status='running' AND attempts=?` 生效。
- 不变量：**任何时刻一个 `trace_id` 只有一行**（唯一索引 + DDL 内先去重）。

#### (2) `analysis_jobs`

`queued → running → completed`；失败写 `last_error` 并保留 `attempts`。`mode=sync` 不建 job、直接返回结果。

#### (3) `responses.status`（ent 枚举，干净）

`queued → in_progress → completed`，另有终态 `failed` / `incomplete` / `cancelled`（`ent/schema/response.go:27` 六态枚举）。

- **注意区分**：`model_call_started`、`started`、`auto_triggered` 写在 **`execution_events.status`**（`runtime.go:1151/1350/1599`），不在 `responses.status`。事件表的 `status` 混用了生命周期与动作名（见 §8-1）。

#### (4) `system_events` / `credential_mask_event_states`

```
unread → read → resolved
   ↘ ignored
```
- 常量：`SystemEventStatusUnread/Read/Resolved/Ignored`（`store/overview.go:117-120`）。
- 折叠：唯一 `fingerprint`，重复只 `occurrence_count++` + `last_seen_at`。
- 遮蔽事件状态维度是 `(trace_id, rule)`，**复用同一组常量**。

#### (5) 上游健康

```mermaid
stateDiagram-v2
    [*] --> healthy
    healthy --> degraded: 刷新失败且 consecutiveFailures < threshold
    degraded --> open: consecutiveFailures >= failure_threshold(3)
    open --> probation: open_window(15s) 到期 / 刷新成功
    degraded --> probation: 刷新成功
    probation --> healthy: Complete() 成功退出试用
    probation --> open: 试用期再失败
```

- `open` 在 `expectedCost` 中 **+10**（近似硬隔离）。
- 两级熔断：channel 级 + model 级；model probation 只按该模型 `modelInflight`。
- `inheritRuntimeState()` 复制健康/EWMA，**不复制 inflight**（属于旧对象，永不释放）。

#### (6) 探测状态

- `providerprobe`：`detected/unknown/error`；端点级 `exists/missing/error`。
- `modelprobe`：`ok/invalid_response/auth_failed/model_not_found/endpoint_not_supported/invalid_request/rate_limited/timeout/network_error/upstream_5xx/skipped/unsupported_protocol`，聚合为 `ok/partial/failed/unsupported`。
- 只有非 `skipped`/`unsupported_protocol` 才表示真的发过 HTTP。

### 6.2 路由候选过滤与评分（**重构不可改的公式**）

**过滤顺序**（`candidatesForRequestWithConversion`）：

1. 精确模型表 `modelToTargets[lower(model)]` 命中优先；
2. 排除 `disabledModels`；
3. 协议面：`supportsPathWithConversion()`；
4. 请求特征：`supportsRequestFeatures()`（tools/结构化/流式/视觉）；
5. native-Responses 硬要求：`blockedByNativeResponsesRequirement()`；
6. 无精确命中才降级 fallback，但 `configuredModelsOnly` 与 `allowUndeclaredModels=false` 的目标**不得借用**；
7. `canSelect(now, model)`（健康/probation）；
8. 排除本次已试 `excludeIDs`；
9. `preferNativeCandidates()`：**只要有一个健康原生候选，转换候选全退出**（硬偏好）。

**优先级**：`compat`（默认，priority 只破平）vs `strict`（`highestPriorityTier()` 先分层）。

**评分**（`internal/router/router.go:2709 -> expectedCost()`，逐项核对）：

```
prefillCost = 0.70*norm(prompt_tokens,512) + 0.30*norm(request_bytes,4096) + (tools?0.2:0)
decodeCost  = 0.70*norm(max_tokens,512) + 0.20*(stream?1:0) + 0.10*(structured?0.2:0)

queuePressure  = 0.35*norm(inflight,8) + 0.35*norm(ttft_fast,1200)
               + 0.20*max(0, norm(ttft_fast,1200)-norm(ttft_slow,1200))
decodePressure = 0.40*norm(inflight_streaming,6) + 0.35*norm(req_latency_fast,4000)
               + 0.25*max(0, norm(latency_fast,4000)-norm(latency_slow,4000))

healthPenalty  = 0.45*errorRate + 0.35*timeoutRate + 0.10*norm(consecutiveFailures,4)
               + (degraded?0.25:0) + (probation?0.15:0) + (open?10:0)

occupancy = 0.45*norm(inflight,8) + 0.55*norm(inflight_streaming,6)

cost = (queuePressure*prefillCost + decodePressure*decodeCost + occupancy + healthPenalty)
       / max(1, weight*capacity_hint)     # 下限 MinCostFloor
```

- `norm(x,cap)=min(x/cap,1)`。
- 选点：`p2c`（默认，`epsilon=0.02` 纯随机，否则随机 2 个比 cost）；`first_available` 线性取最小。
- `compareScore`：分数 → priority（大者优）→ `ID` 字典序（保证确定性）。

**不变量**：
- 候选计数 `CandidateCount` 是**跨所有层**的可选数，proxy 用它判断"本轮是否耗尽"；不能收窄到胜出层。
- `Explain` dry-run 与热路径必须共用同一函数（`selectTargetsWith(opts.DryRun)`），否则 Inspector 会说谎。

### 6.3 Sticky

| 规则 | 实现 | 不变量 |
|---|---|---|
| 键 | `session.Compose(signal, model)` + `Fingerprint()` | 原始 session 不出函数，trace 只存 sha256 |
| TTL | 1h | 过期重绑 |
| spill | 绑定目标忙且池 >1 | 选别人但**不重绑** |
| hold | 绑定目标在 `excludeIDs` | 保留绑定，记录 `sticky hold` |
| rebalance | `sticky_max_cost_ratio`(2.0) | 超过最快替代 2 倍才迁 |
| strict 模式 | 绑定目标不在最高层 → `break` | 恢复的主层胜出 |
| 上限 | `maxStickyBindings=100_000` + 分批淘汰 | 内存有界 |

### 6.4 重试与预算

- `upstreamRetryBudget = 30s`（`proxy/handler.go:103`）。
- 每轮必须尝试**轮初**的全部候选（`roundCandidateCount` 快照），不可用动态 `CandidateCount`。
- 可重试：**404、402、429、500、502、503、504、≥500**。
- 仅瞬态（429/408/5xx）在轮末退避重选；404/402 一轮结束。
- 退避：指数 + jitter，受 `Retry-After` 与 `retryDeadline` 约束；全局等待槽限并发，饱和 → 503 `retry_queue_saturated`。
- 每客户端请求 **1 个 lease**（不是每尝试 1 个）。
- 转换失败不烧预算、不记健康。
- `invalid_encrypted_content`：不重试、不降健康、原状态/原 body 返回。

### 6.5 限流

`limits.{enabled,scope,max_concurrent,max_queued,channel_key_header}`；`limit.Limiter` 按 key 维护 `inflight/queued`；`MaxQueued=0` → 直接 `concurrency_rejected`；队列满 → `queue_saturated`；拒绝映射 429/503。两段校验：选择前（global/header）+ 选择后（channel/route_target/credential）。

### 6.6 遮蔽不变量

| 规则 | 实现 | 不变量 |
|---|---|---|
| 等长保形 | `pkg/secretmask/vault.go` | 长度/前缀/标点/分段字母表一致（代理原样复制 `Content-Length`） |
| 幂等 | `byFake` | 已生成假值不再遮蔽 |
| opaque 排除 | `pkg/secretmask/opaque.go` | `encrypted_content`、thinking、`thoughtSignature`、`inlineData`、base64 媒体永不遮蔽 |
| 结构化封存 | `MaskCandidatesExcluding()` | 与 sealed span 重叠 1 字节即丢弃 |
| 抑制 | `Suppressed(rule, real)` | 命中则不生成/不记账/不发事件 |
| 数字类 | `scan.go -> digitClasses` | 身份证重算校验位；手机号保留真实三段头 |
| 赋值/DSN | `assignment.go`/`dsn.go` | `env.secret_assignment` 仅大写 `_KEY`/`_PASSWORD`；`dsn.password` 只遮 userinfo |
| 重叠合并 | `mergeFindings` | 按 start 排序、互不重叠；名字锚定 span 严格包含时替换 |
| 双字节视图 | `handler.go` 的 `recordBody` vs `Body.WireBytes()` | cassette 记录原值、上游收假值，**两变量不可合并** |
| 响应还原 | `ResponsePipeline`（Restorer 在 `UsageSniffer` **之下**） | 否则 cassette 会记到假值 |
| 流式还原 | Vault 整段或整段不还原 | 半截假值必须先扣留，链断了原样放行 |

### 6.7 渠道/模型授权

- 模型可用性 = `channel_models` 声明；未启用 → 404 `model_not_enabled`；不存在 → 404 `model_unknown`；均不触达上游。
- 无 `allow_unknown_models` 开关（列保留 deprecated）。
- 三态能力：`NULL` 回落渠道级 `api_type`/`capabilities`。
- native Responses 必须显式声明（模型 `supports_responses:true` 或渠道 `api_type∈{responses,responses_native}`）。
- `capabilities.responses:true` + chat = "可由本地 runtime 服务"，**不是**原生。
- `capabilities.endpoints` 可按协议覆盖 base URL（`BuildURLForProtocol()`）。

### 6.8 模型别名

`ValidateModelAlias()`：必填 → 不自指 → 拒绝**一跳**反向边 → 启用时 `(alias,target,channel)` 唯一 → `stableModelAliasID()`。
改写点：`gateway.RewriteModelAlias()`（body）、`RewriteModelPath()`（Gemini 路径）。
**已知边界**：只检测一跳环，A→B→C→A 可通过（见 §8-4）。

### 6.9 权限与隔离

| 维度 | 规则 | 实现 |
|---|---|---|
| Monitor 认证 | cookie→Bearer；无 verifier→**503 fail-closed** | `monitorAuthRequired()` |
| Monitor 角色 | `admin` 才能访问 30+ 管理端点；`local` 伪用户视同 admin | `monitorAdminRequired()`、`canOpenSystemPage()` |
| 同源 | 非 GET 的 cookie 请求必须同源（含 WS） | `monitorRequestSameOrigin()` |
| 代理认证 | Bearer API token，失败协议化 401 | `auth.RequestAuthorized()` |
| 作用域 | `all`/`proxy`/`mcp`；未知值视为 `all`（历史兼容） | `ScopeAllows()`、`ScopedVerifier()` |
| JWT | 自研 HS256、secret≥32B、iss/aud 固定、TTL 24h | `auth/jwt.go` |
| 会话绑定 | `pwd` claim = 口令哈希指纹；改密即失效 | `SessionVerifier` |
| 角色来源 | 取 DB 当前角色，不取 token 内角色 | `SessionVerifier.VerifyToken()` |
| 多租户 | **无**；仅 session 亲和与 channel 级限流 | — |

### 6.10 导入/导出合并

- 表顺序固定 18 张（`manifest.go -> tableExportOrder`），idMap 依赖前置。
- 渠道身份 = `normalizeBaseURL(base_url) + "\x00" + plaintext_api_key`；同名不同 key = 不同渠道。
- 幂等：未变跳过、变化更新、**从不删除**、保留已有 `trace_id`、cassette mtime 还原。
- 全程一个 `ConfigurationTransaction`，不能与 Monitor 渠道写交错。
- 密钥：源端解密 → 目标端重新加密；解密失败即报错。
- 老 bundle 的 eval 表计为 legacy-skipped。

### 6.11 项目归属

接受条件（全部满足）：绝对路径、非占位符、非 `~/`、非系统根、声明块可读、**只读声明块**（不读工具调用/工具结果/正文/回复）。
`trace_projects.status` ∈ {`declared`,`rejected`}；`reason` 为封闭枚举（empty/placeholder/relative/home_relative/system_root/unreadable）；`evidence` 有字节上限。
会话回滚：首个声明为主项目，另记最新声明与 `switch_count`；别名只在读取时应用。

### 6.12 资源提取

仅来自**模型自己的工具调用**（响应侧 + 请求侧 assistant 历史 + entry parser 请求/响应）；排除工具结果、消息正文、reasoning、代码体。
形状校验用 report-only 的 `pkg/secretmask/indicator.rl`（永不遮蔽）；相对路径在"路径位"可无扩展名；设备 sink 不入库；只存值与计数。

### 6.13 清理与保留

- `trajecta db cleanup requests --status 404`：删 `logs`、`upstream_exchanges`、8 张按 trace 派生表（`trace_observations`/`trace_findings`/`trace_resources`/`trace_projects`/`credential_mask_audits`/`credential_mask_event_states`/`analysis_runs`/`parse_jobs`），**默认同时删除对应 cassette**（`--keep-cassettes` 可只清库），最后重建 `session_summaries`。
- **store 包本身**不删文件，只报告从索引移除的路径；删除 `.http` 的是 CLI 层（`cleanupCassetteFiles`），且受 `--keep-cassettes` 与 `--dry-run` 控制。
- **不变量缺口**：`AGENTS.md` 承诺的 `trace.response_body_limit_bytes`/`retention_days`/`min_free_bytes` 在代码与 `config.yaml` 中**不存在**；`warnRawCassetteStorage()` 只检查目录权限。容量保护目前没有任何实现（见 §8-10）。

### 6.13b 补充不变量（此前遗漏，重构必须保留）

| # | 不变量 | 证据 |
|---|---|---|
| 1 | **probation 准入按对象计**：channel 级看该渠道总 inflight，model 级只看该模型自己的 `modelInflight`；忙的兄弟模型不能饿死恢复中的模型 | `router.Target.tryStart()`、`modelInflight` |
| 2 | **默认「先提交后发布」**：`ReloadWithCommit(targets, commit)` 先 `tx.Commit()`，成功后原子替换运行时快照；禁止先发布后提交 | `store/config_transaction.go`、`router.ReloadWithCommit()` |
| 3 | **回填必须能终止**：`analysis.backfill.ProjectThrough/ProjectThroughTrace` 是游标，`CompletedAt` 非零即停止；"没声明工作目录"的 trace 不会产生 project 行，所以不能按"缺什么补什么"无限排队 | `store.analysis_queue.go`、`observeworker.planBackfill()` |
| 4 | **密钥轮换顺序**：先把含新旧两把钥的 keyring 落盘，再重加密行；中途崩溃仍可读（旧钥在环上） | `store.RotateLocalSecretKey()`（注释明确该顺序就是修复点） |
| 5 | **TLS 证书**：私钥用本地密钥加密后存 `app_settings`，同时写 `/certs/active.{crt,key}` 并 POST Caddy `/load`；重载失败不回滚已落盘的字节 | `internal/tlscert`、`monitor/tls_api.go` |
| 6 | **回放兼容**：V2（`LLM_PROXY_V2` 2KB 头）必须可读；pre-rename 的 `# llm-tracelab/v3` 也按 V3 处理；writer 只写 `# trajecta/v3` | `pkg/recordfile`、AGENTS 录制格式约束 |
| 7 | **生成物禁令**：`pkg/secretmask/rules_ragel.go`、`indicator_ragel.go` 由 `task generate:secretmask` 生成，禁止手改；改 `rules.rl`/`rule.go` 后同提交重新生成 | AGENTS.md 工程约束 |
| 8 | **假值的"故意错位"语义**：身份证假值用真实省份码 + 非真实生日 + 重算校验位；手机号保留真实三段头、重写后 8 位。下游若跨字段核对生日/后四位会不一致——这是设计选择，不是 bug | `pkg/secretmask/vault.go`、AGENTS.md |
| 9 | **映射文件是安装级单例**：`secret_mask_mappings.db` 按真值全局去重，不按 session/trace 分区；每 trace 的配对另存 `credential_mask_audits` | `store/secret_mapping_store.go`、`credential_mask_audits` |
| 10 | **限流 lease 每请求一个**：不是每次上游尝试一个；重试复用同一 lease，否则自缚并发槽 | `proxy/handler.go -> releaseAttemptLease` |

### 6.14 错误映射

`writeProxyError(status, code, message)` 统一信封，定义在 `proxy/errors.go`。
关键码：`invalid_api_key`(401)、`model_not_enabled`/`model_unknown`(404)、`retry_queue_saturated`(503)、`rate_limited`(429/503)、`protocol_conversion_unsupported`(400)、`request_body_too_large`、`invalid_encrypted_content`（透传上游状态）。
`selectionFailureStatus()` 把 `SelectionError.Reason` 映射为状态码；每个 reason 有且仅有一个发射点（`reason_vocabulary_test.go` 守护）。

### 6.15 前端格式与空值语义（重构必须保留的显示契约）

| 语义 | 现状 | 不变量 |
|---|---|---|
| 缺失值 | `lib/sessionSteps.ts -> EMPTY`（`—`）；`lib/monitor.ts` 多数返回 `"0"`/`"-"` | 同一缺值在不同页面显示不同；改动必须**逐页**核对，不能全局替换 |
| 计数压缩 | `formatCount()` 1.0K/1.2M/1.1B，去尾 `.0` | 与后端统计口径无关，纯展示 |
| 时长 | `formatDuration()`：<60s 显示秒（1 位小数）、≥60s 显示 `Xm Ys`/`Xh Ym` | 「首 token」用 `formatDuration(ttft_ms)` |
| 速率 | `formatRate()` tok/s；`formatThroughput()` 另一份（`toFixed(1)`） | 两套并存，统计页与会话页可能不一致 |
| 百分比 | `formatRatio()`（monitor）vs `formatPercent/formatPercentPoints`（system） | 小数位规则不同 |
| 日期 | 缓存 `Intl.DateTimeFormat`（monitor）；`toLocaleString("en-US")`（system） | locale 来源不一致 |
| 空态 | `ui/states.tsx` 与 `patterns/empty-state` 两代 | 新代码应使用 `EmptyRegion` |

---

## 7. 派生数据的一致性契约

| 契约 | 位置 | 说明 |
|---|---|---|
| `logs` 与 cassette 一致 | `store.Sync()` | 只补未索引文件；fragment 不修复不删除 |
| `session_summaries` 与 `logs` 一致 | `store.StartDerivedRefresh()` | 有 `analytics_parity_test.go` 守护；但 `model`/`q` 过滤仍走 logs 路径 |
| 观察幂等 | `SaveObservation()` upsert by `trace_id` | 重解析不会产生重复行 |
| findings 幂等 | 唯一 `(trace_id, finding_id)` | 同键覆盖 |
| 资源去重 | 唯一 `(kind, value_hash)` | 全局复用 + `trace_resources` 计数 |
| 项目回滚 | `session_projects` | 每 trace 一次 upsert，然后刷新会话 |
| 审计唯一 | `(trace_id, event_index)` | 事件索引由录制顺序决定 |

---

## 8. 逻辑存疑 / 需人工核对

| # | 项 | 证据 | 疑点 |
|---|---|---|---|
| 1 | **`execution_events.status`** 混用生命周期与动作名（`responses.status` 本身是干净六态枚举） | `runtime.go:1151` `"model_call_started"`、`:1599` `"started"`、`:1350` `"auto_triggered"` 均赋给 `audit.ExecutionEvent{Status:…}` | 按事件状态过滤会漏/多；建议动作名归 `event_type`/`phase` |
| 2 | `upstream_targets`/`upstream_models` 死表 | `sqlite_schema.go:146-168` | 是否还有老部署在读？删除前确认 |
| 3 | `allow_unknown_models` 列保留且**仍被写入** | DDL 注释 `-- deprecated`；`internal/transfer/rows_import.go:235` 的导入 INSERT 仍带该列 | 运行时不读该列，但导入会写；删除列前需改 transfer |
| 4 | 别名环只查一跳 | `ensureNoDirectAliasCycle()` | A→B→C→A 不会被拒；运行期是否死循环待确认 |
| 5 | `analysis_jobs.status` 无集中常量 | `reanalysis/service.go` 内联 `"completed"` | 与前端枚举漂移风险（`schemas.ts` 是否校验该字段需核对） |
| 6 | `trace_projects.reason` 无 CHECK | `projectid.go:83-98` 定义 6 个 | DB 可写入历史值 |
| 7 | `logs.window_id` 生成规则 | 仅 `logs` 表出现 | 写入点在 `ExtractGroupingInfoFromRequestHeaders()`，语义需人工确认 `[逻辑存疑]` |
| 8 | `credential_mask_event_states` 复用 `SystemEventStatus*` | `mask_audit_store_test.go:537` | 改事件状态集会静默影响遮蔽状态 |
| 9 | Postgres 与 SQLite schema 不对称 | SQLite 无 eval 表 / `semantic_nodes`；Postgres 历史有 | 迁移脚本必须长期容忍 |
| 10 | 容量/保留未实现 | `config.Trace` 仅 3 字段；三键 grep 零命中 | **文档-实现缺口**，非配置默认值问题 |
| 11 | 前端格式化三套并存 | `lib/monitor.ts` / `routes/system/format.tsx` / `lib/sessionSteps.ts` | 同一数字可能在两页显示不同（如 0 与 —） |
| 12 | `React` 严格模式下 `useEffect` 双调用 | `RequestsPanel.tsx:84` 等 URL→草稿同步 | 开发态可能覆盖用户输入（需实测） |
