# 10 代码考古与演进史

> **目的**：回答"它怎么变成现在这样"。本文件只收录**可以从仓库直接核对**的演进证据：迁移历史、删除记录、退役功能、格式与命名的变迁。
> **证据来源**：`ent/postgres-migrations/*.up.sql`（33 对）、`internal/store/sqlite_schema.go`、`pkg/recordfile`、`internal/legacymigrate`、`internal/config`、源码中的 `retired`/`legacy` 注释。
> **判读规则**：见 §8。涉及"当前是否还在用"的结论都给出可复现的 grep 依据。

---

## 1. 迁移时间轴（33 对，2026-06 → 2026-12）

> Postgres 是生产库，schema 由 checked-in migration 演进；SQLite 是 dev/测试路径，启动时按 `sqlite_schema.go` 建表。两者存在**刻意不对称**（见 §3）。

| # | 迁移（日期_名称） | 本步做了什么 | 考古意义 |
|---:|---|---|---|
| 1 | `20260622122251_init_postgres_schema` | 建 19 表：`users`/`api_tokens`/`logs`/`channel_configs`/`channel_models`/`channel_probe_runs`/`model_catalog`/`upstream_targets`/`upstream_models`/`upstream_exchanges`/`responses`/`response_items`/`request_audits`/`execution_events`，**以及 eval 5 表**（`datasets`/`dataset_examples`/`eval_runs`/`experiment_runs`/`scores`） | 初始形态：渠道投影表 + eval 功能都在 |
| 2 | `20260622130545_add_runtime_store_tables` | 建 8 表：`analysis_jobs`/`analysis_runs`/`parse_jobs`/`parser_versions`/`system_events`/`trace_findings`/`trace_observations`/**`semantic_nodes`** | 观测/分析管线成型；节点树当年落库 |
| 3 | `20260622163432_add_channel_api_surface` | `channel_configs.api_type` | 渠道从"仅 base_url+key"升级为有接口类型 |
| 4 | `20260623090000_add_app_settings` | 建 `app_settings` | 运行时热配置的载体出现 |
| 5 | `20260623103000_add_tool_call_audits` | 建 `tool_call_audits` | Responses 工具调用审计 |
| 6 | `20260623123000_add_channel_model_profile_adoption` | `channel_models` 增档案采纳字段（`profile_source`/`profile_adoption_status` 等） | 渠道模型档案从"发现即用"到"可采纳/拒绝" |
| 7 | `20260624093000_add_exchange_metadata_fields` | `upstream_exchanges` 增 exchange 元数据 | 一次请求多上游调用的关联 |
| 8 | `20260625120000_add_log_request_audit_fields` | `logs` 增 `request_audit_id`/`response_id` | 索引行与 Responses 审计打通 |
| 9 | `20260625123000_add_trace_observation_exchange_fields` | `trace_observations` 增 exchange 字段 | 观测按"交换"而非"trace"细分 |
| 10 | `20260625124500_add_log_exchange_fields` | `logs` 增 `exchange_id/kind/role/parent/sequence` | 子调用（本地 runtime 的 model 交换）可索引 |
| 11 | `20260629192000_add_model_aliases` | 建 `model_aliases` | 模型别名能力 |
| 12 | `20260703090000_add_session_summaries` | 建 `session_summaries` | 会话列表从聚合日志改为派生读模型 |
| 13 | `20260703110000_add_overview_metric_buckets` | 建 `overview_metric_buckets` + `overview_metric_bucket_members` | 为 Overview 预聚合；**后被删除**（#21） |
| 14 | `20260929090000_add_parse_jobs_trace_id_index` | `parse_jobs(trace_id,status)` 索引 | 解析队列按 trace 查询 |
| 15 | `20260929100000_set_semantic_nodes_trace_id_n_distinct` | 固定 `semantic_nodes.trace_id` 的 n_distinct 估计 | 查询计划调优的痕迹 |
| 16 | `20260930130000_add_analytics_indexes` | 多个分析索引（如 `tracelog_selected_upstream_id_recorded_at`） | 统计页性能 |
| 17 | `20261006000000_unique_parse_jobs_trace_id` | 去重历史行后加**唯一索引** | 见 §3：双写路径曾重复入队 |
| 18 | `20261006010000_add_upstream_exchanges_request_id` | `upstream_exchanges.request_id` | 注释直言 `trace_id` 是**历史误名**，二者同值 |
| 19 | `20261008120000_add_log_routing_detail` | `logs` 增 `route_target_id/channel_id/credential_id/sticky_*` | 路由排障从"读 cassette 聚合"落为索引列 |
| 20 | `20261009090000_add_hot_path_indexes` | 建热路径索引，并 **DROP 3 个失效索引**（`tracefinding_severity_created_at`、`tracelog_request_audit_id_recorded_at`、`tracelog_exchange_kind_recorded_at`） | 索引随查询形态演进 |
| 21 | `20261009120000_drop_overview_metric_tables` | **删** `overview_metric_buckets`/`members` | 注释称其为 dead review-aggregate tables |
| 22 | `20261015120000_add_credential_mask_audits` | 建 `credential_mask_audits` | 遮蔽从"只发事件"升级为可审计的明文/假值对 |
| 23 | `20261027120000_add_resources` | 建 `resources` + `trace_resources` | 从工具调用提取路径/URL 的资源索引 |
| 24 | `20261028190000_add_credential_mask_event_states` | 建 `credential_mask_event_states` | 遮蔽事件的 read/resolve/ignore 状态 |
| 25 | `20261105120000_add_log_client_harness` | `logs` 增 **6 列** `client_harness*` | 客户端 harness 识别落索引 |
| 26 | `20261107130000_add_channel_proxy` | `channel_configs.proxy_json` | 渠道级出站代理 |
| 27 | `20261110120000_add_channel_model_protocols` | `channel_models.protocols_json` | 按模型声明协议面 |
| 28 | `20261111000000_drop_semantic_nodes` | **删** `semantic_nodes` | 节点树改为按需从 cassette 重解析（03 §1.2 有原因） |
| 29 | `20261111121531_add_channel_plan` | `channel_configs.plan` | 预设 PlanVariant（如 Coding Plan） |
| 30 | `20261123120000_add_project_attribution` | 建 `trace_projects`/`session_projects`/`project_aliases` | 从 prompt 声明块提取项目 |
| 31 | `20261124100000_add_parse_job_priority` | `parse_jobs.priority` | fresh/backfill 双车道；此前共享 FIFO 会让历史回填堵新流量 |
| 32 | `20261202120000_add_finding_match_hash` | `trace_findings.match_hash` | findings 按匹配字节指纹跨节点分组 |
| 33 | `20261208120000_compat_noop` | **空迁移**（`SELECT 1`） | 注释揭示：曾有**并行 UI 分支**用同一版本号记录并建 `finding_triage` 表；本分支不用该表，但已升级库会因"版本已应用却无文件"启动失败。注册 no-op 让这些库可启动——这是多分支并行演进的直接化石 |

**读法**：1–2 是"功能铺开期"（eval、节点树、上游投影都在）；3–13 是"网关化"（渠道/模型/审计/别名/会话汇总）；14–20 是"性能与正确性"（索引、去重、路由列）；21–29 是"减法"（删预聚合、删节点树、退役 eval 的连带）；30–33 是"归属与收尾"（项目、车道、指纹）。

---

## 2. 删除与收缩记录（只保留证据）

| 对象 | 动作 | 证据 |
|---|---|---|
| `overview_metric_buckets` / `_members` | 建后 3 个月删除 | 迁移 #13 建、#21 删；注释："dead review-aggregate tables" |
| `semantic_nodes` | 建后 5 个月删除 | 迁移 #2 建、#28 删；节点树按需解析（`monitor/server.go` 注释：曾占 DB 98% 字节） |
| 3 个失效索引 | DROP + 重建热路径索引 | 迁移 #20 |
| eval 5 表 | **功能退役**，表保留在历史 schema | `transfer/manifest.go -> legacyEvalImportTables`；SQLite 新库不再创建（`sqlite_schema.go` 注释） |
| `finding_triage`（从未进入本分支） | 并行 UI 分支留下同名表 | `20261208120000_compat_noop.up.sql` 注释 |
| `upstream_targets` / `upstream_models` | **功能退役**，表保留 | 无功能性读写；`schema_bootstrap.go` 仅搬运，`legacymigrate` 仍列入迁移清单 |
| `logs` 的 `request_audit_id`/`response_id`（SQLite） | 运行时补列而非 DDL | `schema_bootstrap.go:411-414`；Postgres 由迁移 #8 加 |

---

## 3. 已退役功能登记（API / 配置 / 表 / 预设 / 命名）

### 3.1 HTTP 端点

| 端点 | 状态 | 证据 |
|---|---|---|
| `/api/routing/exchanges`、`/api/routing/summary` | 已删（P3 无调用者） | `server.go:880`、`server_routing.go:4` |
| `/api/secrets/local-key` | 已删（CLI `db secret` 取代） | `server.go:926` |
| `/api/provider-setup/validate`、`/apply` | 已删（创建弹窗改用 probe + channels） | `server.go:940` |
| `POST /api/traces/{id}/scan` | 已删（CLI/MCP 直接调 reanalysis） | `server.go:2028` |

### 3.2 配置

| 键/变量 | 状态 | 证据 |
|---|---|---|
| YAML `upstream` / `upstreams` | **拒绝加载**并报错指向 Monitor | `config.go -> rejectLegacyChannelConfig()` |
| `TRAJECTA_UPSTREAM_*`（13 个）、`TRAJECTA_BOOTSTRAP_UPSTREAM_*`、`TRAJECTA_PROVIDER_PROBE_STARTUP_FILL` | 不再读取，启动时逐个 warn | `config.go -> legacyChannelEnv` |
| `responses_server.enabled`、`TRAJECTA_RESPONSES_ENABLED` | 已移除（本地 runtime 常开） | `config.go` 注释、01 §4.5 |
| `telemetry.*` | 配置保留，**发送端已移除** | 02 §3/§12；`/api/about` 仅回显 |
| `TRAJECTA_*` 之外的旧前缀 `LLM_TRACELAB_*` | 由迁移工具映射，二进制不再读 | `legacymigrate/env.go:22-24` |

### 3.3 表与预设

| 对象 | 状态 |
|---|---|
| eval 5 表 | 功能退役；导入时读到底并计 `legacy-skipped`（`transfer/rows_import_more.go:179`） |
| 12 个 hidden preset（11 legacy + 退役 `github`） | 仍可解析，经 `Preset.Replacement` 映射到 canonical preset；不出现在可见目录 |
| `credentials` 旧结构 / `upstream` 内嵌块 | 由 DB 渠道模型取代 |

### 3.4 命名变迁（llm-tracelab → Trajecta）

| 载体 | 旧值 | 新值 | 兼容规则 |
|---|---|---|---|
| 环境变量前缀 | `LLM_TRACELAB_` | `TRAJECTA_` | `MapLegacyEnvKey()` 一对一映射；二进制只读新前缀 |
| cassette 魔法行 | `# llm-tracelab/v3` | `# trajecta/v3` | 读者两者都接受（`recordfile.IsV3Prelude`）；writer 只写新值 |
| SQLite 默认文件 | `llm_tracelab.sqlite3` | `trajecta.sqlite3` | 本地默认路径仍会回退到旧文件名（`config.LegacySQLiteFileName`） |
| API token 前缀 | `llmtl_` | `sk-` | 校验按哈希，旧前缀 token 继续有效（`auth/store.go:36`） |
| meta 版本标识 | `LLM_PROXY_V2` / `LLM_PROXY_V3` | 保持 `LLM_PROXY_V3` | **刻意不重命名**，是稳定的格式标识 |

---

## 4. 录制格式演进（V2 → V3）

**事实来源**：`pkg/recordfile/recordfile.go`（常量与解析）、`internal/recorder/recorder.go`（写入顺序）。

### 4.1 V3 布局（writer 只写这种）

```
# trajecta/v3\n
# meta: {RecordHeader JSON}\n
# event: {RecordEvent JSON}\n      （0..N 行；minimal_cassette 时为 0 行）
\n
<原始 HTTP 请求字节：请求行+头+空行+body>
\n
<原始 HTTP 响应字节：状态行+头+空行+body>
```

- `meta` 是 `RecordHeader{Version, Meta, Layout, Usage}`；`Layout` 记录 `ReqHeaderLen/ReqBodyLen/ResHeaderLen/ResBodyLen/IsStream`，供读取端定位原始字节。
- `minimal_cassette: true` 时只写 magic+meta（事件为空），耗时/token 由 `logs` 索引回填（`handleTraceDetail -> fillHeaderFromIndex`）。
- 写入顺序是 **record-first**：先写原始 HTTP，完成后用"临时文件 + rename"把 prelude 前置（`recorder.UpdateLogFile -> prependPrelude`），因此进程被强杀会留下"无 prelude 的片段"，且**不可修复**（元数据只在内存里）。

### 4.2 V2 布局（reader 兼容）

- 固定 **2048 字节** JSON 头（`LegacyHeaderLen`），`PayloadOffset = 2048`，其后是原始 HTTP。
- V2 头解析失败被视为"损坏录制"而非"进行中片段"（`ErrUnusablePrelude` 注释区分两者）。

### 4.3 兼容规则（不可破坏）

1. writer 只写 `# trajecta/v3`；
2. reader 必须同时接受 `# llm-tracelab/v3` 与 `LLM_PROXY_V2`；
3. `LLM_PROXY_V3` 作为 meta 的 `version` 值**永不重命名**；
4. cassette 是不可截断的证据：任何容量/保留策略必须显式配置（当前**未实现**，见 05 R-06）。

---

## 5. 三套迁移机制（容易混淆，考古必读）

| 机制 | 入口 | 作用 | 触发 |
|---|---|---|---|
| `internal/appdbmigrate` | `server` 启动 / `trajecta db migrate up` | 跑 `ent/postgres-migrations`，演进应用库 schema | 启动时 `database.auto_migrate`（默认 true） |
| `internal/migrate` | `trajecta migrate` | 旧 **V2 cassette → V3**，可选重建索引 | 手动、低频 |
| `internal/legacymigrate` | `trajecta upgrade` / `cassettes` / `layout` / `sqlite` | 部署级搬迁：env 前缀映射、SQLite→Postgres 合并、magic 重写、结构校验、目录重排、SQLite 归档 | 手动；默认 dry-run |

> 注意：`trajecta` 根下有 `db`（应用库迁移），`trajecta upgrade` 下也有 `db`（旧 SQLite 合并）——同名不同义（05 D-06）。

---

## 6. 从历史痕迹判断"活代码 vs 死代码"的规则

1. **看调用点，不看注释**：注释写着 `retired` 的不一定删干净（如 `upstream_targets` 仍在 schema/bootstrap 中）。
2. **看写入与读取两端**：只有写入没有读取 = 死投影（`upstream_targets`）；只有读取没有写入 = 兼容读路径（V2 cassette）。
3. **看是否出现在注册表**：路由/mux 注册、CLI `AddCommand`、MCP `AddTool`、配置 env 绑定表——不在注册表即无外部入口。
4. **看测试是否还在跑**：`_test.go` 引用的符号可能是测试专用（如 `testnet`/`benchcorpus` 只出现在测试导入）。
5. **看兼容层是否被替换**：`Replacement`/`legacy` 引擎/旧 magic 是**有意保留**，不是死代码；判断标准是"是否仍有旧数据能命中"。

---

## 7. 考古盲区（本文件未覆盖）

- 33 对迁移的**每一列语义**只做了主题级归纳，未逐列比对 `sqlite_schema.go`（两者刻意不对称）。
- eval 功能退役的**时间点与原因**只有代码注释（"the eval feature is retired"），没有设计记录。
- 退役 API 的**删除时间**只能从注释 "P3 API-only dead-endpoint audit" 推断，无提交级证据。
- `legacymigrate` 的字段级映射规则（`sqlite2pg` 表清单、类型转换）未展开，见 `11` §6 与源码。
- 迁移 #33 的动机来自注释（并行 UI 分支的 `finding_triage` 版本号），未找到该分支的提交级证据。
