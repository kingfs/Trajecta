# 当前实现状态

本文档回答“现在到底实现了什么”，是 Trajecta 现状的事实源。文中每一条都能在当前 HEAD 的代码中核对；`AGENTS.md` 是项目地图与不变量，代码与来源文档冲突时以代码为准。本文只描述当前代码事实，不承载任何计划性内容。

## 产品定位与边界

Trajecta 是本地优先的 LLM API 录制/回放代理，同时用生产可用的 Postgres 应用库存放结构化状态与观测数据。当前核心闭环已实现：

1. SDK 或 CLI 流量经 gateway 转发。
2. 代理按协议族选择上游并透传请求；`router.selection.protocol_conversion` 默认开启（可显式关闭），只在没有可用原生候选时对非流式 chat/messages/gemini 请求做协议转换（原生候选始终优先）。
3. 原始 HTTP 请求/响应写入 `.http` cassette。
4. 生产部署用 Postgres 索引请求元数据、路由、会话、渠道/模型配置、Responses state、audit 与派生分析结果。
5. Monitor Web 展示请求、会话、模型、渠道、路由、事件、发现和分析任务。
6. MCP 工具向 AI agent 暴露只读排障、trace 查询、失败聚类、系统事件与受控重分析。
7. `pkg/replay` 在测试中基于 cassette 回放响应，不访问上游网络。

下游入口按协议族受理：OpenAI-compatible 的 `/v1/chat/completions`、`/v1/responses`、`/v1/embeddings`、`/v1/models`，以及 Anthropic 的 `/v1/messages` 与 `/v1/messages/count_tokens`。其中 `/v1/embeddings` 只被分类与追踪，不参与路由：`pkg/llm.AdapterFor` 没有 embeddings 分支，选路因此得到零个候选并报选路失败，`capabilities.embeddings` 也不会被查询；`/v1/messages/count_tokens` 在无匹配上游或上游返回 404 时由代理返回合成计数响应并照常录制。转发热路径默认开启协议转换（`router.selection.protocol_conversion: true`，可显式关闭），只在没有可用原生候选时对非流式 chat/messages/gemini 请求做转换，`/v1/responses` 始终交给本地 runtime（详见 [协议转换](./PROTOCOL_CONVERSION.md)）。原始 cassette 始终是回放与详情页的事实源，应用数据库只是列表、过滤和聚合的派生索引。

详见 [./README.md](./README.md)、[./ARCHITECTURE.md](./ARCHITECTURE.md)、[./PROTOCOLS_AND_PROVIDERS.md](./PROTOCOLS_AND_PROVIDERS.md)、[./PROXY_USAGE_EXAMPLES.md](./PROXY_USAGE_EXAMPLES.md)。

## 协议覆盖

已实现的协议族（`internal/upstream/resolved.go`）：

- `openai_compatible`：Chat Completions、Responses、Embeddings（只被分类与追踪，不可路由）、Models，以及 `/tokenize`、`/detokenize`。
- `anthropic_messages`：Claude `/v1/messages`。
- `google_genai`：Gemini `generateContent`、`streamGenerateContent`、模型列表。
- `vertex_native`：Vertex Gemini 的 `generateContent`、`streamGenerateContent` 与模型发现路径。

代理可以识别、记录并把这些协议解析为统一观测结构；默认在无原生候选时做跨协议转换（`router.selection.protocol_conversion` 默认开启，可显式关闭）。非流式的 chat/messages/gemini 入口可以在没有可用原生候选时转换（工具调用、system、tool_choice 与 stop reason 均有映射），`/v1/responses` 不转换，流式请求与 IR 无法承载的内容会被拒绝。

能力声明与路由约束：upstream/channel 用 `api_type`、`mode`、`protocol_family` 和 `capabilities`（`responses`、`chat_completions`、`tool_calling`、`embeddings`、`models`、`tokenize`）描述 API surface。`api_type` 默认按协议族推断（OpenAI-compatible → `chat_completions`，Anthropic → `messages`，Google GenAI / Vertex → `gemini_generate_content`）。显式 `api_type: responses` / `responses_native` 且 `capabilities.chat_completions: false` 的 target 不会被本地 Responses runtime 的内部 Chat Completions 调用选中；`capabilities.tool_calling: false` 的 target 在请求体包含非空 `tools` 或非空 `functions`（OpenAI 已废弃的同义字段）时不被选中，routing decision trace 标记 `unsupported_tools`。

provider detection 属于部分实现：手动 `provider probe`、只读 `provider probe-report`、`provider probe-apply`、`doctor --probe-providers`，以及 Monitor 的 `POST /api/provider-probe`、`POST /api/provider-probe/report`、`POST /api/provider-probe/report/apply` 已接入（旧的 `provider-setup/validate|apply` 端点已退役，创建/编辑直接走渠道 CRUD），建议只填补缺失字段，不覆盖显式 `api_type`、`protocol_family` 或 capability false；模型级接口现在由 `POST /api/provider-model-detect` 自动识别并写回三态能力。更完整的批量 onboarding 与自动修复策略尚未实现。

协议矩阵与差异见 [./protocol-reference/README.md](./protocol-reference/README.md)。

## 录制与回放

录制写入已实现 V3（`pkg/recordfile`，前导 `# trajecta/v3`）：读取端必须继续兼容旧 `LLM_PROXY_V2` 的固定 2KB JSON header block，并把改名前的 prelude magic `# llm-tracelab/v3` 同样识别为 V3；写入端只产出 `# trajecta/v3`，`LLM_PROXY_V3` 是稳定的格式标识，刻意不随项目改名。

七步逐字节布局见 [架构与代码地图](./ARCHITECTURE.md)。`.http` cassette 是 replay 和详情页的事实源，保持人类可读，并优先做增量演进而不是破坏性迁移。

本地 Responses runtime 调用内部上游 `/v1/chat/completions` 时，该上游 HTTP exchange 也按同一 recorder 写入 `.http` cassette；Responses semantic state 不替代 raw cassette。回放由 `pkg/replay` 提供硬性保证，测试回放不访问上游网络。相关背景见 [./ARCHITECTURE.md](./ARCHITECTURE.md)。

## 客户端 Harness 识别

`pkg/harness` 在录制路径对每个客户端可见的请求做一次只读分类：**只读请求头与 URL，不读 body**——依据 User-Agent 产品 token、产品私有 header（如 Codex 的 `originator` 与 `x-codex-*`、Copilot 的 `Copilot-Integration-Id`、Cline/Roo 的 `HTTP-Referer`、Kimi 的 `X-Msh-*`）与 URL path，识别 Claude Code、Codex CLI（含非交互 `codex exec`）/VS Code/App、Gemini CLI、Qwen Code、OpenCode、DeepSeek Harness（dsh）、Factory Droid、Kimi Code、Pi、Cursor、Windsurf、GitHub Copilot Chat、Continue、Cline、Roo Code、Kilo Code、Crush、LiteLLM 等客户端；普通 SDK 不冒充实测 harness，只保留 `sdk:*` 与头/路径推出的 `capability:*` 标签（streaming、responses-api）。无产品头的 harness（如默认构建的 Kilo/Goose）不可识别，空结果是正常答案。结论写入 cassette meta 的 `client_harness` / `client_harness_name` / `client_harness_version` / `client_harness_kind` / `client_harness_confidence` / `client_harness_tags`，并写一条 `harness.detected` prelude 事件；`logs` 表有对应的六个索引列（Postgres migration `20261105120000_add_log_client_harness`，SQLite 启动 schema），`GET /api/traces` 返回这些字段并支持 `?harness=`（可重复参数或逗号分隔的多值 OR，`/api/traces/filter-options` 提供当前窗口内实际出现过的 harness 选项），MCP `list_traces` 暴露同一过滤，Monitor 请求列表显示可点击标签与 API 驱动的多选筛选、详情页显示能力/SDK 标签。本地 Responses runtime 的内部 model child exchange 不参与识别；本次改动之前的 cassette 没有分类，也不回填。证据只保存信号名，不保存 header 值；识别是流量标注，不是鉴权事实。细节与误判边界见 [客户端 Harness 识别](./HARNESS_DETECTION.md)。

## 存储与派生数据

生产环境的结构化状态主路径是 Postgres：checked-in SQL 位于 `ent/postgres-migrations/`，由 `internal/appdbmigrate` 和 `golang-migrate` 应用，入口是 `db migrate up`。命令与 server 打开应用库时已拆分 migrate 与 open：`database.auto_migrate=true` 先执行应用迁移再以 no-auto-migrate 模式打开 store，`false` 只打开已存在的 schema。

驱动默认是 Postgres，SQLite 必须显式选择，仅作为本地开发、离线测试和既有本地 DB 兼容的库（`{{output_dir}}/trajecta.sqlite3`），其 schema 由启动时的 raw DDL 应用，不走 versioned migration；它是 `startup_schema_fallback`，不是生产边界。

当前应用库中的主要表：

- trace 与观测：`logs`、`trace_observations`、`trace_findings`、`resources` / `trace_resources`（路径与 URL 的资源索引）、`trace_projects` / `session_projects`（prompt 声明的项目目录与会话归属，含拒收原因）、`project_aliases`（操作员路径合并，读时生效）、`analysis_jobs`、`analysis_runs`、`parse_jobs`、`system_events`。`parser_versions` 已退役（只写不读）：观察写入不再维护它，新库不建，旧库有历史行时保留表但不再写。
- 凭据遮蔽：`credential_mask_audits`（每个被替换的值一行，含真值、假值与落盘形态；见 [凭据遮蔽](./SECRET_MASKING.md)）与 `credential_mask_audit_pending`（与 trace 索引同事务写入的持久待办账本，事件丢失/过期后由 `serve` 的待办 worker 补写并删除待办行；见 [异步消息与任务队列](./NATS_QUEUE.md)）。
- Responses 与审计：`responses`、`response_items`、`request_audits`、`execution_events`、`upstream_exchanges`、`tool_call_audits`。
- 管理操作审计：`operation_audit_logs`（append-only；谁在何时从 monitor/cli/mcp/system 对哪个目标做了什么、成功/失败/拒绝；只存安全标识与白名单摘要）。#120 一期覆盖用户/个人 Token（含 12 字符展示 prefix，空名称规范为 `api-token`；登录会话 token 不记 `auth.token.create`）、渠道/渠道模型/模型别名、渠道与检测插件开关、路由/网络代理/分析队列/速率告警设置、`POST /api/responses/function-executors` 的 `validate_only=false` 持久化与渠道探测/初始标记；120b 补齐 Monitor 的 secret mapping/suppression 写入、project aliases、resources/projects backfill、batch 与单条 trace/session reparse/repair-usage/reanalyze、`provider-probe/report/apply`、`provider-model-detect`，CLI 的 auth/export/import --apply/db cleanup requests|retention|operation-audits --apply/db migrate up|optimize-indexes/db secret rotate/db secret-mapping delete|prune|compact/全部 analyze 写命令/layout apply|sanitize-paths/provider probe-apply，以及 MCP 写工具 `reanalyze_trace`/`reanalyze_session`（source=mcp，含 actor_token_id 与展示 prefix、request id/方法/路由/客户端 IP/user agent）。同范围 Monitor 写请求的 401/403/校验失败/冲突/不存在/服务端失败/panic 尝试均记 `denied`/`failure`（仅 2xx 记 success，3xx 不记成功）；`validate_only=true`、dry-run、只读 CLI/探测/沙箱与 GET/HEAD 不产生行。配置类成功写入（含 provider probe apply/model detect）与审计行在同一个 `ConfigurationTransaction` 提交；非事务写入、auth store、CLI 与 MCP 写入为独立连接写后短写（非原子窗口，审计写失败只记 warning、不改变业务结果/退出码）。查询面：admin-only `GET /api/operation-audits`（过滤 + keyset pagination；除 GET/HEAD 外的请求 405）、CLI `audit operation-audits`、MCP admin-only `query_operation_audits` 与 Monitor 系统页「操作审计」标签（`/system?tab=operation-audits`）。`trajecta export`/`import` 携带 `operation_audit_logs`（整表迁移、按 id 只追加缺失行、已有行不更新/不删除）；显式清理仅 `trajecta db cleanup operation-audits --before|--days [--apply]`（默认 dry-run，serve 不调度、配置本身不删除），清理本身追加一条 `db.cleanup.operation_audits` 行。仅在审计前缀上的结构性非规范写路径（编码 `/`、编码点段、空段、尾斜杠、控制字符/反斜杠等）在路由/鉴权前 404 拒绝、不写回也不记审计行；字面 `//`、`.`、`..` 由外层 ServeMux 先行 307 归一（未跟随重定向无写回/无审计行）；无害百分号编码（标识符 `%3A`、`%20`、静态词编码等）按单次解码段识别并正常审计；`POST /api/sessions/{id}/reanalyze` 现纳入审计（编码 session ID 正常执行并审计，尾斜杠 404 无 job/行）；非审计路由（`POST /api/models/{model}/spec-lookup`）保持既有编码路径行为。`/api/channels/{id}/models/{model}` 的合法模型名可携带编码斜杠（拒绝点段/空段/反斜杠/控制字符/尾斜杠）。append-only 为应用层约定（store 仅 Insert/List 与显式清理用 Count/Delete Before，无 DB 约束/trigger，由 `internal/store` 守卫测试扫描防回归；`DeleteOperationAuditsBefore` 仅允许在 `internal/cli/db_cleanup.go` 调用）。明确未覆盖：`POST /api/analysis/jobs/{id}/cancel`、events read-all/read/resolve/ignore、登录会话 token、`function-executors` `validate_only=true`、只读探测/测试/沙箱、只读 CLI 与 dry-run、`db summary rebuild sessions`、历史一次性迁移工具 `upgrade`/`cassettes reconcile|rewrite|archive`。渠道额外 API key 的增删改与排序记 `channel.credential.create`/`update`/`delete`/`reorder`（摘要只含 credential id/name/启用状态/排序与 key 是否更换，不含 key 材料）。
- 渠道与模型：`channel_configs`、`channel_credentials`（额外 API key；主 key 仍在 `channel_configs.api_key_ciphertext`）、`channel_models`、`channel_probe_runs`、`model_catalog`、`model_aliases`。`upstream_targets` / `upstream_models` 已退役，不是当前配置事实源：新 SQLite 库不建，Postgres 迁移 `20261231235900_drop_retired_schema` 无条件 DROP。`channel_configs.allow_unknown_models` 列已由同一迁移移除，旧导入包中的同名字段只做容忍忽略。
- eval 与实验（已退役）：`internal/evals` 包、store 的 eval 方法簇与 `datasets`、`dataset_examples`、`eval_runs`、`scores`、`experiment_runs` 五张表的运行时代码已整体删除，UI/CLI/MCP 均无入口。新 SQLite 库不再建这五张表；Postgres 历史迁移仍会建表（迁移历史不重写），但迁移 `20261231235900_drop_retired_schema` 只在五张表全部为空或不存在时一起 DROP，任一表有行则五表全部保留、迁移成功（由运维导出并自行处置）。`trajecta export` 不再导出 eval 表，`trajecta import` 对旧 bundle 携带的 eval 表容忍跳过（按表记 `skipped_legacy`，不报错）；`db cleanup requests --purge-references` 保留对旧库 eval 引用行的清理能力，表不存在时自动跳过。
- 其他：`app_settings`、`session_summaries`、`session_projects` 的持久待刷新表 `derived_refresh_pending`、`users`、`api_tokens`（含 `allowed_models` 与 `rpm_limit`，见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md)）。

异步消息由应用数据库账本（`parse_jobs`/`analysis_jobs`）与三类消息组成：任务 work queue（`analysis`）、持久事件流（`cassette.recorded.fresh`/`cassette.recorded.backfill`/`mask.audit`）与临时通知（`traffic`/`events`/`system`）。`queue.backend` 默认 `nats`：`serve` 默认在进程内启动不监听 TCP 的嵌入式 NATS（JetStream 文件存储默认 `{{trace.output_dir}}/queue`），`queue.mode: external` 可连接外部 NATS；`queue.backend: memory` 全部在进程内、不持久（任务/事件/通知语义与边界见 [异步消息与任务队列](./NATS_QUEUE.md)）。Compose 部署在 `.env` 启用 `COMPOSE_PROFILES=nats` 时自动启动可选的独立 `nats` 服务，默认不启用仍使用嵌入式。任务账本仍是事实源，`internal/jobqueue.Dispatcher` 在写入后发布，`RunRelay` 按 `(updated_at, id)` keyset 轮转补发全部 `queued` 行（`limit` 只是每轮批量，不再是固定窗口），`Runner` 用两个解析事件消费 + 一个 `analysis` 任务消费驱动解析与重分析 worker；遮蔽审计的待办行与 trace 索引同事务写入，`mask.audit` 事件消费者与待办 worker 都把它结算进终表与系统事件，事件丢失/过期不再丢审计，Monitor 的实时推送经通知总线桥接。当前只支持单实例，没有数据库 claim/lease/reclaim/heartbeat，也没有跨实例单飞/HA；卡住的 `running` 任务通过显式 `trajecta analyze recover-stuck`（默认 dry-run，`--apply` 才重新入队或标记失败）人工恢复。`serve` 不再周期性或启动时遍历 cassette 目录（`trace.sync_interval` 已删除），遗留录制用 `trajecta analyze scan-cassettes` 恢复；启动只运行一次凭据事件对账。Monitor 系统页「分析队列」通过 `GET /api/settings/analysis-queue?include_stats=1` 展示后端/模式/连接、各 topic 统计（NATS 与内存后端都列出任务与事件 topic，内存为空时为零值）、最老 `queued` 等待时长与超过 30 分钟仍 `running` 的解析/分析任务数（只读提示，不自动回收），运行时策略在配置对话框编辑，部署级接入保持只读；`docker-compose.yml` 透传全部 `TRAJECTA_QUEUE_*` 变量。配置、消息流程与恢复边界见 [异步消息与任务队列](./NATS_QUEUE.md)。

`semantic_nodes` 与 `overview_metric_buckets` / `overview_metric_bucket_members` 已不再被写入或读取：SQLite 启动 schema 不再建这三张表，必需表检查（`internal/appdbmigrate`、`internal/store`）也不再要求它们；语义节点树改由 Protocol/详情视图按需从 cassette 重解析（`Store.SaveObservation` 只写 `trace_observations` 的紧凑摘要），Overview 直接聚合 `logs`，路由事实则落到 `logs` 新增的 `route_target_id` / `channel_id` / `credential_id` / `sticky_status` / `sticky_previous_upstream_id` 五列上。这三张表都已由 Postgres 迁移正式 DROP：`overview_metric_buckets` / `overview_metric_bucket_members` 由 `20261009120000_drop_overview_metric_tables`，`semantic_nodes` 由 `20261111000000_drop_semantic_nodes`；新库不会建表，旧库升级时数据随表删除，down 迁移只重建空表、不恢复数据（详见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)）。派生汇总命令当前只有 `trajecta db summary rebuild sessions`，`trajecta db summary rebuild overview` 已随派生表一起移除。

其余死结构由迁移 `20261231235900_drop_retired_schema` 收口：`upstream_targets` / `upstream_models` 与 `channel_configs.allow_unknown_models` 无条件删除；`parser_versions` 只在为空时删除，有历史行则保留表但不再写；eval 五表只在全部为空（或不存在）时一起删除，任一表非空则全部保留。SQLite 新库不创建这些结构，旧 SQLite 库在启动时由 `internal/store.pruneRetiredSchema` 按同一安全规则清理（详见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)）。

跨部署合并已实现：`trajecta export` / `trajecta import` 在 `serve` 停止时把另一套部署的录制索引、cassette、渠道/模型配置、分析结果与审计数据合并进来。导入是可重复执行的增量合并（同一 bundle 第二次导入零写入），渠道按 `base_url` + 解密后的主 API key 识别，额外 API key 按解密后的 key 去重合并（目标行优先、ID 冲突改用新 UUID 并重映射日志/exchange 引用），`session_summaries` 在合并后重建，因此导入的会话在 Monitor 历史里可查。详见 [导入与导出](./IMPORT_EXPORT.md)。

`config inspect`、`db migrate status` 和 `doctor` 会输出 `production_storage_driver=postgres`、`production_ready`、`storage_role`、`storage_contract`。`db migrate status` 与 `db migrate up/down --dry-run` 报告迁移来源：Postgres 为 checked-in SQL，SQLite 为 `internal/store` 启动 DDL fallback；`db migrate status --check-db` 对 SQLite 只读解释 `app_schema_status` marker 与 required table 状态，不创建缺失文件、不做 destructive repair。Postgres 真实检查与代表 runtime SQL 路径由 `TRAJECTA_TEST_POSTGRES_DSN` 门控，默认测试离线。该 DSN 必须指向专用的测试库（例如 `trajecta_scratch`）而不是生产库：`TestMergeSQLiteIntoPostgresIntegration` 这类用例会向 `logs` 写入真实行，指向生产库时会在生产库留下指向不存在 cassette 的索引行。

Postgres 的 auth 表由 application migration set 拥有：`auth migrate up` 复用同一套 checked-in SQL，`auth migrate down` 已被阻止，status/dry-run 报告 `effective_database_namespace=application`、`schema_authority=application_postgres_migration_set`、`storage_contract=postgres_application_schema_owns_auth_tables`、`postgres_auth_namespace_strategy=shared_application_schema_migrations`、`independent_auth_namespace_status=not_implemented`。

存储与部署细节见 [./STORAGE_AND_DEPLOYMENT.md](./STORAGE_AND_DEPLOYMENT.md)、[./POSTGRES_OPERATIONS.md](./POSTGRES_OPERATIONS.md)。

只读请求体大小分布报告：`trajecta stats body-sizes` 读取现有 `logs` 的 `req_body_len`/`res_body_len`/`req_header_len`/`res_header_len` 与 `exchange_kind`/`endpoint`/`model`/`is_stream`/`recorded_at`，按 `--window`（默认 `30d`；`today`/`24h` 均为滚动 24 小时，不是流量页按本地零点起算的「今日」）、`--since`/`--until`（覆盖为 `custom`，仅日期按 UTC，含两端；年份须为 2 年或之后）和 `--exchange-kind`/`--endpoint`/`--model`/`--stream` 过滤，输出精确分位 `p50`/`p90`/`p95`/`p99`/`p99.9`/`max`（最近秩，0 长度也是有效样本）与 `>1/8/16/32/64 MiB` 的严格超限计数/占比（恰好等于限额可接受，与 `MaxBytesReader` 一致）；`--column` 默认 `req_body,res_body`（`all` 加请求/响应头），`--group-by` 默认单组（`all` 为 `exchange_kind,endpoint,model,is_stream`），`--format text|json`，空结果退出 0 且 `groups: []`。它只读、不新增表/列/迁移、不采样、不改变任何限额，只覆盖已索引的数据面录制 exchange：不含 Monitor 管理面请求大小（管理面请求未写入 `logs`，需另行轻量观测才能校准其默认上限）与未索引的 `.http` 备份 cassette；大体积合法请求（多模态、base64、长上下文）意味着不能只凭该分布收紧数据面限额。

`trajecta status` 是运行中服务的只读健康探测：读取配置与 `TRAJECTA_*` 覆盖，向对应监听器的回环 `/healthz` 发真实 HTTP/HTTPS 请求（默认 Monitor，`--target proxy` 可探测代理），要求 HTTP 200 且 `{"status":"ok"}`，`--timeout` 默认 `3s`；HTTPS 只校验握手完成不校验证书（默认证书对是自签占位，且探测仅限回环）。它用于 Compose healthcheck，替代只建 TCP 连接导致 TLS 监听器记录 handshake EOF 的 `nc` 探针；不发认证信息、不读库。

## 本地 Responses runtime

本地 Responses execution mode 已实现且始终可用，没有配置开关：`responses_server.enabled` 字段与 `TRAJECTA_RESPONSES_ENABLED` 环境变量已被删除，`ResponsesServerConfig` 中不存在 `enabled` 字段；本地 runtime 采用惰性构建，`tools.web_search`、function executor、model profile 等可选配置出错不会阻塞服务启动，而是在首个真正需要它的本地 Responses 请求上触发构建。构建失败在 `prefer_local_server` 下若存在可选中 native Responses 目标则本请求回退 native 直通，否则返回 502 `local_responses_unavailable`。

`/v1/responses` 已实现按模型的 native／本地 runtime 二选一，`responses_strategy` 取值为 `auto`、`prefer_native`、`prefer_local_server`、`native_only`、`local_server_only`。执行模式、策略来源（应用库 `app_settings` 键 `routing.settings`）与按模型 capability 覆盖的完整机制见 [本地 Responses Runtime](./RESPONSES_RUNTIME.md)。

已实现的下游与 runtime 能力：

- 入站 `request_audits`、内部 Chat Completions 的 `upstream_exchanges` correlation，以及 request、model_call、tool_call、compact、stream、cancel 等最小 `execution_events`。
- Responses semantic state 存入 runtime store（优先 ent-backed store，表为 `responses` 和 `response_items`）。
- `POST /v1/responses/compact`：读取目标 response 的 continuation history，生成 `summary` output 并存入 runtime store；后续 `previous_response_id` 指向 compact response 时 history 停在 compact boundary，`summary` 作为 system message 注入下一轮。
- `responses_server.auto_compact=true` 时，continuation 在 history item 数超过阈值或估算 prompt + reserved output 超过 `context_window_tokens` 时先自动 compact。
- compact provenance 写入 compact response 的 `metadata._gateway.compact`（只含 id/type/status 等安全字段与计数、budget/trigger、auto/manual 标记），`ListCompactProvenance` 可从 execution events 派生安全 read model。
- hosted `web_search` / `web_search_preview`：`tools.web_search.enabled=true` 时可选 `mock` 或 `searxng` provider；未配置时该能力默认关闭（provider 默认 `disabled`），仓库跟踪的 `config/config.yaml` 启用了 SearXNG。未启用或未实现的 `file_search`、`code_interpreter`、`computer_use_preview` 在强制 `tool_choice` 下返回稳定 `unsupported_tool`，并写 `tool_call_audits` rejected 记录（不含 raw descriptor/payload）。
- server-side function executor registry 默认为空；`responses_server.function_executors.enabled=true` 且声明 `static_response` 或 `external_command` 后才自动执行同名 function tool。`external_command` 默认不继承环境变量、不使用 shell，通过 stdin JSON 接收 call，stdout 作为输出，stderr 只进入截断后的失败摘要。
- MCP hosted tool executor 已实现：`tools.mcp.enabled=true` 且配置 server 后，runtime 可执行 hosted MCP 工具。
- 普通 `function` 默认 client-owned：未注册同名 executor 的 function call 只返回给客户端，由客户端通过 `function_call_output` + `previous_response_id` 继续。

本地 Responses 增量 streaming 属于部分实现：简单文本、普通 function arguments、已注册 server-side executor、以及 provider 就绪且 `tool_choice` 为 nil/空/`none`/`auto` 的 hosted `web_search` 路径支持真实增量输出（`response.output_text.delta`、`response.function_call_arguments.delta/done`、started/completed/failed 的 `response.output_item.added/done`）。未知或未实现的 hosted 工具、非平凡 `tool_choice` 以及不支持的混合工具组合在写出 SSE 或调用上游前返回 `ErrIncrementalStreamUnsupported`，HTTP handler 记录 fallback event 后转入 deferred envelope。

runtime 安全与策略：executor 支持工具级 timeout、最大结果字节数和 audit arguments/output redaction；`external_command` 有 opt-in 的轻量进程隔离（`process.working_dir`、`process.require_absolute_command`、`process.allowed_command_dirs`、`process.reject_root`）。Monitor 提供 `/api/responses/function-executors` 配置摘要、validate-only、安全 overlay apply 持久化到 `app_settings`，并热更新当前进程的 executor registry；API 不返回 `static_response` output 或 `external_command` command 内容。

Codex 兼容性：`tests/fixtures/codex/` 存放离线 fixture，`task test:codex-fixtures` 运行 `internal/responses/httpapi` 与 `internal/responses/runtime` 的离线 gate，不依赖真实 Codex、真实模型、网络或 Postgres。`models codex-config <model>` 离线输出 Codex TOML 建议和 JSON diagnostics，可读取 `responses_server.model_profiles`，或在 `responses_server.adopt_channel_model_profiles=true` 时采用 `profile_adoption_status=adopted` 的 channel model profile；显式 profile 仍最高优先，冲突时保守跳过。

详见 [./RESPONSES_RUNTIME.md](./RESPONSES_RUNTIME.md)。

## 渠道与模型管理

渠道只从应用数据库读取；YAML 的 `upstream` / `upstreams` 已移除，`config.Load` 遇到这两个键会直接报错。第一次管理写会写入应用库 `app_settings` 键 `channels.initialized`；`GET /api/settings/channels` 返回 `{"initialized": bool}`，其值是 `channel.Service.HasConfiguration()`——`channels.initialized` 标记为真时为 true，标记被 `DELETE /api/settings/channels` 清除后只要数据库中仍存有任意渠道行也仍为 true。

不存在 YAML 只读模式；Monitor 的渠道、模型和 alias 写操作始终写数据库。

所有管理写操作（渠道、渠道额外 API key、模型、alias、provider setup、渠道探测写回与 provider probe apply）都在一个 `store.ConfigurationTransaction` 内执行，runtime 路由只在提交成功后才发布；渠道探测与 provider probe 的网络 I/O 在配置事务外完成（带请求 ctx/deadline），失败探测只写诊断行。

配置来源与所有权（数据库唯一来源、`channels.initialized` 标记）见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md)，`ConfigurationTransaction` 的锁顺序、事务范围与后台 refresh 的 best-effort 语义见 [架构与代码地图](./ARCHITECTURE.md)。

已实现的配置能力：

- 渠道的创建/更新、启停，模型的探测、启停，本地加密存储 API key 和敏感 header。
- 多 API Key 渠道（Key pool）：主 key 之外的额外 key 保存在 `channel_credentials`，通过 `GET/POST /api/channels/{id}/credentials`、`PATCH/DELETE /api/channels/{id}/credentials/{credential_id}` 与 `PUT /api/channels/{id}/credentials/order` 管理（`default` 只读、主 key 仍走渠道 `api_key` 字段；重复 key 返回 409，`PATCH` 无有效字段返回 400，`order` 仅按 metadata 校验），写操作走配置事务与管理操作审计（create/update/delete 的 target 为 `channel_credential` + `<channelID>/<credentialID>`，reorder 为 `channel` + channelID）。渠道详情/凭据列表基于 metadata 渲染，单个坏额外 key 不阻塞展示，可在 Monitor 改名/停用/删除或换 key 修复；`DeleteChannelConfig` 单 SQL 事务删除 models → channel_config → credentials；容错 reload 跳过不可解密额外 key 并告警。有额外 key 的渠道按 key pool 路由：渠道仍是路由单位，池内按运行时队列取第一把可用 key；供应商插件判定额度/余额耗尽后该 key 冷却、移到队尾并清除 sticky 绑定，普通错误不推进队列，额度恢复不抢回；同一轮会尝试池内全部就绪 key，全部 key 冷却时快速失败返回 HTTP 429 `all_credentials_quota_exhausted` 与 `Retry-After`（透传、native 与本地 Responses 均如此；本地 Responses 在进入 runtime/health-wait 前先预检）。单 key 渠道保持原有单 target 投影与失败语义。队列/冷却为进程内状态，重载保留、重启重置；更换 key 材料清旧冷却，旧请求的额度结果不会冷却新 key。`api_key_hint` 对 `≤12` 字符 key 全 `*`，`>12` 字符 `前3...后4`，存量 raw 短 hint 读取时清洗。Monitor 渠道详情有「API Key 池」面板，只显示 hint 与 `active`/`standby`/`quota_rested`/`disabled` 状态，不显示明文或剩余额度。
- 供应商额度判定：`pkg/upstream/quota.go` 的 `QuotaErrorInput`/`QuotaErrorVerdict`（含 `Transient`）/`QuotaErrorFunc`/`ClassifyQuotaError` 与 `Preset.QuotaError` 构成插件钩子，显式与 `Replacement.Plan` 都按运行时规则归一；默认规则只认 402 与 429 的显式 quota code，`opencode_go`（JSON 仅按结构化 `error.type`/顶层 `type` 识别 `GoUsageLimitError`，非 JSON 保留子串回退；解析 `Retry-After` / `Resets in ...`）与 `openrouter`（402/403 `limit_source`：`in_flight_budget` 为 `Transient` 瞬态预算、不冷却 key，`credits` 在 402/403 都算余额耗尽，`key_limit` 算额度耗尽，共享预算既不耗尽也不瞬态；429 不算）有专属实现。代理只对多 key 渠道的 402/403/429 分类，透传与本地 Responses 内部 Chat Completions 调用都生效；分类读取上限 64 KiB（展示 snippet 仍 400 runes / 8 KiB），长错误体不会把 metadata 推过读取窗口。
- 统计口径：渠道与模型详情的用量按 `logs.channel_id` 聚合（旧行回退 `selected_upstream_id`，表达式 `(COALESCE(NULLIF(channel_id, ''), selected_upstream_id))`），并由 Postgres 迁移 `20261230100000_add_log_channel_usage_index` 与 SQLite 启动升级建立表达式索引 `tracelog_channel_usage_key_recorded_at`；上游分析仍按 `selected_upstream_id`（route target）聚合，多 key 渠道在上游页按 key 拆分。`logs` 默认索引基线为 Postgres 9 条、SQLite 11 条。
- 渠道创建/编辑直接走渠道 CRUD（`POST /api/channels` 等）：表单归一化后的字段一次写入应用数据库，不回显 API key，只返回 `api_key_hint`、secret storage mode 与脱敏 header 状态；创建前可先用只读 `POST /api/provider-probe` 预览建议。旧的 `provider-setup/validate|apply` 两步端点已退役（无 UI/CLI/MCP 调用方）。
- `POST /api/provider-probe/report` 与 `POST /api/provider-probe/report/apply` 提供只读批量 report 与显式批量写入；不接收或返回 API key，只填补缺失的 `api_type`、`protocol_family` 和未声明 capability。Monitor 写入成功后会 reload router。route-only probe 只判断路由是否存在，因此 Chat Completions 渠道不会再由它自动获得 `capabilities.responses`；该 capability 只适用于 `api_type` 为 `responses`/`responses_native` 或没有 Chat Completions backend 的渠道。
- `POST /api/provider-model-test` 按渠道 + 模型做只读连通性测试：用解密后的 key 和模型线上名，按声明协议发最小 chat/responses/messages/generateContent 请求，返回每协议状态、报告级状态（`ok`/`partial`/`failed`/`inconclusive`/`unsupported`）、HTTP 状态、延迟与建议；所有已尝试协议均为 `unknown` 的报告为 `inconclusive`（Monitor 以中性「未判定」显示，不误报失败）；不写 probe 记录或 `last_probe_at`、不录制、不经过 router，逻辑失败也是 HTTP 200。Monitor 模型卡上的「连通性测试」按钮使用它。
- `POST /api/provider-model-detect` 按模型自动识别接口并写回 `channel_models.supports_*`：探测集合以渠道已声明的协议为准（声明了哪些就探测哪些，包括跨协议族声明；未声明任何协议能力时回退为按协议族选择：OpenAI-compatible → chat/responses，Anthropic → messages，Google/Vertex → generateContent），并行、强制忽略现有声明；`ok` 写支持、结构化 404 的 `endpoint_not_supported`/`model_not_found` 写不支持、`unknown`（纯文本/HTML/空 body/未知 JSON 404）与鉴权/超时/网络错误等不确定结果不写；`overwrite=false` 只补 NULL。网络探测在配置锁外完成，之后一个 `ConfigurationTransaction` 写能力并 reload 路由；不写 `last_probe_at`/`channel_probe_runs`/cassette/logs。渠道/模型 API 返回计算后的 `interfaces`，Monitor 在启用模型时自动补全未声明接口，模型卡与渠道工具栏提供识别动作。
- `provider probe-apply` 复用同一 channel service 用例。
- `config inspect` 输出脱敏 effective config，并用 `sources` 摘要标注字段来自 config file、default、effective、empty、derived 或 not_configured。
- 渠道 probe 与接口识别由 Monitor/CLI 主动触发；serve 启动不再对 YAML 渠道做 provider probe。

路由与凭据细节见 [./ROUTING_AND_CREDENTIALS.md](./ROUTING_AND_CREDENTIALS.md)。

## Monitor

Monitor 是 Go embed 的 React/Vite 前端。左侧导航分 总览（Overview、Live、Playground）、流量（Traffic）、质量（Quality、Events）、配置（Channels、Models、Routing、Plugins〔仅 admin〕、Connect）、系统（System 仅 admin、About 所有已登录角色）五组，导航底部显示当前版本并链到 About、同时给出仓库链接；流量用 tab 区分 Requests/Sessions/Projects，质量用 tab 区分 问题/安全/请求链路/分析/XIR 结构（安全内分段切换遮蔽映射与抑制名单，分析内合并分析任务与数据健康），Connect 用 tab 区分 Client setup/API tokens，System 用 tab 区分 Runtime/Service status/Network proxy/Database/Queue/Server-side tools/Operation Audit（Runtime 合并 Host 与 Server，Database 合并 PostgreSQL 统计与慢查询，Service status 集中展示进程/数据库/队列状态并保留原有未知/不适用/仅保存语义）。合并掉的旧入口保留重定向并保留查询参数：`/requests` → `/traces`、`/sessions` → `/traces?tab=sessions`、`/analysis` → `/audit?tab=analysis`、`/tokens` → `/connect?tab=tokens`、`/providers*` → `/channels`。另有一级入口「渠道」（canonical `/channels`）、独立的路由页 `/routing`（策略/限流/检查器）与 trace／session／channel／model／upstream 详情页；模型别名是模型页的独立 tab。模型页用 tab 区分模型清单（Inventory，默认，列出所有渠道配置的模型及 Argus 元数据）、实时统计（仅窗口内有流量的模型）与模型别名；模型详情用 tab 区分概览（模型信息、渠道覆盖、Codex 配置）与实时统计（用量、趋势、渠道用量）。Trace detail 的 Reading guide 在 payload 或 `upstream_exchanges.trace_id` 能关联到 `response_id` / `request_audit_id` 时，提供 Responses audit 跳转入口。trace 详情有会话/时间线/用量/原始数据四个主标签，旧「轨迹」「统计」收进时间线的子视图（`?tab=trajectory|stats` 仍可用）：按会话聚合、窗口以当前 trace 为终点（每页 100 步，单次窗口上限 500 步；`before` / `after` 两个 trace-id 游标可双向翻页，因此整段会话都能走到），数据按需由 `logs` 索引与 cassette 派生，不新增表或列，派生结果只落在可删除的 `session-steps-cache/`；轨迹子视图另有输入/模型/工具三泳道的时间线（四种刻度、拖动选区过滤轨迹、滚轮缩放、右键平移、悬停读数），其下叠加共用横轴的 Context Token 曲线（latest 每步 `usage.context` / cumulative 每轮截至当前步的各步之和，与统计表同口径，随刻度/缩放/选区联动），单击 span 或圆点、或拖动选区会筛选并高亮账本里对应的步骤/助手/工具行并滚动到第一条选中行，工具泳道注明是响应结束到下一请求的客户端间隙；会话详情页复用同一读模型，原始数据的 Protocol 子视图复用同一份交换事实显示用量与耗时。渠道页拆为「渠道配置」（默认 `/channels`）与「实时统计」（`?tab=usage`）两个标签：配置页读取 `GET /api/channels?include_usage=0`（跳过用量摘要/趋势聚合、不订阅 `traffic` 实时主题），`enabled=false` 的渠道收进底部默认折叠的「已停用渠道」区；`plugin_enabled=false` 或没有可路由模型不算停用。模型与渠道的实时统计共用一套趋势图组件（请求与失败 / Token / 速率 / TTFT 与延迟），`/api/models` 的模型项带 `trends`，渠道/模型趋势桶带 `avg_ttft_ms` / `avg_duration_ms`，只展示窗口内真正有流量的对象。

Session 详情页提供默认（带上限）与完整流式两种导出（UI 标签 `导出轨迹 (ATIF)` / `完整导出 (NDJSON 流)`），从该会话的客户端可见 cassette 重建轨迹并在浏览器下载 `session-<id>.atif.jsonl`（流式为 `session-<id>.atif.ndjson`）：格式固定为 ATIF-v1.8，默认只重建最早的 500 条 trace 并在响应 `extra` 里给出 `trace_count` / `included_traces` / `truncated` / `trace_cap`，`?full=1` 取消上限，`?stream=1` 走 NDJSON 流式输出；不调用模型、不修改 cassette。接口契约见 [Monitor 指南](./MONITOR_GUIDE.md)。

概览「接入引导」由独立的 `GET /api/onboarding` 提供（需登录、不并入 `/api/overview`、不建表/不写设置）：三步全部完成后自动隐藏，并按当前用户名写入单向完成标记，后续状态回退或刷新不再显示；加载失败只影响面板本身。

「调试台」`/playground` 提供浏览器内发包：`POST /api/playground/run`（需登录，未登录 401，参数校验失败 400）接收协议族 `chat_completions`/`responses`/`anthropic_messages`、模型、可选 System/User Prompt、`max_tokens` 与 `stream`，由 `internal/monitor/playground.go` 合成请求后经 `proxy.Handler.ServeTrusted` 在进程内走现有路由/脱敏/录制管线（与数据面同一路径，落盘普通 `.http` cassette 与 client-visible trace），返回 `trace_id`、`selected_upstream_id`、`duration_ms`、`ttft_ms`、`usage` 与按规则聚合的 Secret Masking 摘要；流式请求透传 SSE 并在末尾追加 `event: playground.meta` 尾帧携带同一组元数据。trace id 通过 `internal/recorder/finalize_observer.go` 的请求上下文观察者在 finalize 索引完成后取得，不新增表/迁移、不改变录制与路由语义；页面提供「在 Trace 详情中查看」跳转 `/traces/:traceID`。

Monitor 登录会话使用无状态 HMAC JWT（issuer `trajecta-monitor`），只通过 `trajecta_monitor_session_<scope>` Cookie 传输（`Path=/api`、`HttpOnly`、`SameSite=Lax`、默认 `Secure`）；`scope` 由外部 `Host`（主机名与端口，默认端口归一化）派生，同一主机不同端口的 Monitor 各自登录、不会互相登出，但 Cookie 仍按浏览器规则属于整个主机，不是安全隔离边界。`auth.session_ttl`（默认 24h）在已认证活动时滚动续签（最多每 5 分钟一次），`auth.session_max_lifetime`（默认 168h，可用 `TRAJECTA_AUTH_SESSION_MAX_LIFETIME`）是自登录起的绝对上限；WebSocket 在续签点用关闭码 `4001` 要求重新认证。服务端每次请求回查 auth store 的启用状态与密码指纹，因此 `auth reset-password` 立即让该用户全部现有会话失效、`auth disable-user` 在下一次请求生效；退出只清当前作用域与旧全局 Cookie，不撤销已泄露的 JWT。升级后旧全局 `trajecta_monitor_session` 不再被信任（各端重新登录一次）；认证存储暂时故障返回 503 `auth_unavailable`，不作为退出。

Monitor 的统计窗口默认滚动：`today`（含空值与 `24h`）为最近 24 小时，近 7 天/30 天同理，`all` 无下界；**只有流量页的请求、会话、项目三个标签页**的 `today` 从显示时区（`monitor.timezone`，默认 `Asia/Shanghai`）当天 0 点起算到当前时刻，实时页请求流显式传 `window=24h`。趋势网格在有限窗口以当前时刻为锚点（今日 24 个 1 小时桶并覆盖当前小时），`all` 以跨对象共享的最新记录为锚点；上游详情失败时间线与路由失败时间线在有限窗口以当前时刻为锚点（含尾部空桶），`all` 以最新记录为锚点（没有记录时以当前时刻）。`GET /api/models/{model}` 对配置或历史中存在、但所选窗口无记录的模型返回 200 空窗口统计（只有全局未知模型才 404）；`GET /api/events/summary` 的 `critical`/`error`/`warning` 统计窗口内全部事件，`unread` 仍只计未读。

统计读数条展示 RPM/TPM（一条 client-visible trace 记录 = 一次查询，厂商口径的 QPM 与 RPM 同量）：当前值取最近 60 秒滚动速率（不足 60 秒不归一化）；窗口平均是「窗口总量 ÷（窗口起点 → 当前时刻）的跨度」，概览、渠道/模型用量摘要与 Stats 均以当前时刻 UTC 为终点（有限窗口统一口径），`全部` 无有限跨度为 0；峰值是趋势图扫描展示桶范围内的最忙一分钟（近 7 天为 14 个 12 小时桶，约 6.5 天历史加当前桶；`全部` 为 14 个 24 小时桶，约 13 天历史加当前桶，不是整个范围的真实峰值）。上游列表/详情只展示当前速率（`CurrentRPM`/`CurrentTPM`）与平均 TTFT（`AvgTTFT`），不提供窗口平均。Token 口径分两套：概览/用量汇总所有行，Stats/上游只累加 2xx。全局速率只统计 client-visible 行（`exchange_kind` 为空、`entry`、`proxy`），上游/模型维度统计包含本地 runtime 内部 `exchange_kind=model` 子调用的全部 `logs` 行，因此本地 runtime 流量下两者可能相差约一倍，模型阈值可能先触发；模型维度按 `LOWER(model)` 聚合。速率告警是观测式的：`GET`/`PATCH /api/settings/rates-alerts`（admin，`app_settings` 的 `rates.alerts`）按同一组 `max_rpm`/`max_tpm` 评估 global/upstream/model 三档，最多每进程每分钟一次、且只由一次成功的概览加载触发；超限写入 `system_events`（`source=rates`、`category=rate_breach`），关闭告警或 scope 清空时自动解决未读事件（同样要等一次成功的概览加载；不覆盖 read/ignored），持续超限只累加同一事件。它从不拦截或改写流量。

概览页新增「API 使用质量 / 端点质量」面板与只读接口 `GET /api/usage/endpoints`、`GET /api/usage/models`、`GET /api/usage/providers`（任意已登录角色可读，已认证的非 GET 返回 405，未配置存储返回 500）：按端点（原始 `logs.endpoint`，允许空标签）、模型（`LOWER(logs.model)`）或提供方（原始 `logs.provider`）聚合所选窗口内的数据面调用，支持 `model`（子串）/`provider`（整值）/`endpoint`（子串）过滤、`sort=requests|tokens|failures|latency`、`page`/`page_size`（默认 50、上限 200）、跨全部匹配分组的前 5 热点（`hotspots`）以及按分析视图时间网格的 `timeline` 和窗口汇总（请求、成功/失败、成功率、Token、平均与最近秩 p95 TTFT/耗时、当前/平均/峰值 RPM/TPM）。只统计 client-visible 行（`exchange_kind` 为空、`entry`、`proxy`），本地 Responses runtime 的内部 `exchange_kind=model` 子调用不重复计入；成功为 2xx 且 `error_text=''`，Token 汇总全部匹配行，平均 TTFT/耗时与 p95 只对正样本（`ttft_ms>0` / `duration_ms>0`）计算，窗口与趋势锚点与概览/分析视图同为滚动跨度（`today`/`24h` 最近 24 小时，`7d`/`30d` 滚动，`all` 无下界并以最新匹配记录为锚点）。它与 `/api/traces` 的遗留 `stats` 有已知差异：后者成功只按 2xx 状态码、Token 只累加 2xx、平均 TTFT 对 2xx 行的 `ttft_ms` 含 0 求均值，而端点使用质量采用概览口径。聚合只读现有 `logs` 索引，不新增表/迁移/缓存、不写库、不改热路径、不拦截流量、也不触发删除（观察式只读统计）；管理面访问统计（Monitor HTTP / MCP / CLI 各路由调用计数）未实现，留待后续。

About 页由 `GET /api/about`（构建信息、仓库链接与发布检查开关，不外联）与 `GET /api/version/latest`（仅在点击「检查新版本」后查询项目 releases feed，恒返回 200 并在 `status` 里给出 `update_available`/`up_to_date`/`no_release`/`unknown`/`unavailable`/`disabled`，成功结果缓存 10 分钟、失败不缓存）支撑。页面只列版本、构建时间、Go 版本与平台四项构建事实（`version` 已包含标签与 commit，不再单列 `base_version`/`commit`），发布检查结果在弹窗里给出当前版本与最新版本；匿名装机上报已整体移除（配置、环境变量与 `/api/about` 的 `telemetry` 字段都不再存在）；`install_id` 字段仍保留。详见 [Monitor 指南](./MONITOR_GUIDE.md)。

出站代理由系统页的 Network proxy 标签页维护（`GET`/`PATCH /api/settings/network-proxy`，admin-only，策略存于 `app_settings.network.proxy`）：字段为 `enabled`、`http_proxy`、`https_proxy`、`no_proxy`，按 Linux 语义解释，`https_proxy` 留空继承 `http_proxy`，`no_proxy` 支持域名后缀、IP、CIDR、`host:port` 与 `*`，回环地址始终直连。默认关闭且关闭时不读取进程环境变量；保存后立即作用于透传反向代理、本地 Responses 的内部调用、模型发现与 provider probe、web 搜索和 GitHub 版本检查，无需重启。渠道高级选项另有**渠道网络代理**开关（`channel_configs.proxy_json`，`GET/PATCH /api/channels/{id}` 的 `proxy` 字段）：关闭时跟随系统策略，开启后只有该渠道的转发、本地 Responses、tokenize、模型发现与各类 probe 使用渠道自己的 `http_proxy`/`https_proxy`/`no_proxy`，语义与系统页一致。详见 [Monitor 指南](./MONITOR_GUIDE.md) 的系统页与渠道页一节。

主要 HTTP API：`/api/overview`、`/api/onboarding`（概览三步接入引导的只读状态，不建表/不写设置）、`/api/playground/run`（调试台发包，经进程内代理转发并录制）、`/api/usage/endpoints`、`/api/usage/models`、`/api/usage/providers`（端点/模型/提供方使用质量聚合）、`/api/about`、`/api/version/latest`、`/api/traces`、`/api/sessions`、`/api/sessions/{id}/trajectory`、`/api/models`（模型项含 `trends`）、`/api/model-square`、`/api/channels`（`include_usage=0` 跳过用量摘要/趋势聚合）、`/api/routing/inspect`（复用 `router.Explain` dry-run，与转发路径同一 planner）、`/api/responses/function-executors`、`/api/responses/audit/trace`、`/api/responses/audit/tool-calls`、`/api/provider-probe/report`、`/api/provider-probe/report/apply`、`/api/provider-model-test`、`/api/provider-model-detect`、`/api/settings/routing`、`/api/settings/channels`、`/api/settings/network-proxy`、`/api/model-aliases`、`/api/events`、`/api/findings`、`/api/resources`、`/api/traces/{id}/resources`、`/api/resources/backfill`、`/api/projects`、`/api/projects/detection`、`/api/project-aliases`、`/api/projects/backfill`、`/api/analysis`、`/api/upstreams`、`/api/system/host`、`/api/system/runtime`、`/api/system/db`、`/api/system/slow-queries`、`/api/operation-audits`（admin-only 管理操作审计查询）、`/api/auth/*`。Monitor 的列表与统计来自应用数据库。

使用说明见 [./MONITOR_GUIDE.md](./MONITOR_GUIDE.md)。

## MCP

MCP 通过 management server 的 streamable HTTP 暴露，定位是以只读排障与分析查询为主（唯一写入是受控重分析，且调用留管理操作审计行；另提供 admin-only 操作审计查询），工具复用 Monitor/store 查询，不另起事实源，也不替代 replay、Monitor 或应用数据库。当前工具共 23 个：

- trace/session/upstream：`list_traces`、`get_trace`、`list_sessions`、`list_upstreams`。
- 路由与失败：`query_routing_decisions`、`query_sticky_routing`、`query_failures`、`summarize_failure_clusters`。
- findings：`list_trace_findings`、`query_dangerous_tool_calls`、`query_sensitive_data_findings`。
- 系统事件：`list_system_events`、`get_system_event`、`summarize_system_events`、`query_unread_system_events`。
- Responses 审计：`responses_audit_trace`、`responses_audit_tool_calls`。
- 重分析：`reanalyze_trace`、`reanalyze_session`（写工具，调用记 `source=mcp` 的 `trace.reanalyze`/`session.reanalyze` 审计行）、`list_analysis_jobs`、`get_analysis_job`。
- 凭据遮蔽：`list_credential_masks`。
- 管理操作审计：`query_operation_audits`（仅 admin；复用 Monitor `GET /api/operation-audits` 的过滤、分页与安全字段，非法参数报错，非 admin 被拒绝）。

工具用法见 [./MCP_GUIDE.md](./MCP_GUIDE.md)。

## 敏感凭据与个人数据遮蔽

`pkg/secretmask` 把凭据与个人数据的形状编译成 Ragel DFA，并在请求体离开本机前把命中的值替换为**保形假值**：

- 规则来源是 `pkg/secretmask/rules.rl`（模式）与 `rule.go`（元数据），生成的 `rules_ragel.go` 已提交，`task generate:secretmask` 重生成。
- 判定分四层：词法 DFA（最长匹配）→ 离线结构校验（`jwt`、`anthropic_key`、`github_pat` 的 CRC32、`jwe` 的头部、`bech32`、`chinese_id`；手机号用不提分的候选检查 `cn_mobile_prefix`，银行卡用不提分的 Luhn 候选检查 `luhn`）→ 96 字节窗口内的凭据词汇（手机号规则收窄到 24 字节）→ 置信度门限。DFA 之后还有一条原生通道（`assignment.go` + `dsn.go`，`env.secret_assignment` / `env.url_credential` / `dsn.password`）：env 赋值只接受**全大写**、以 `_KEY` 或 `_PASSWORD` 结尾的变量名（URL 类为 `_URL`/`_URI`/`_DSN`/`_CONNECTION_STRING`），掩蔽工具输出/.env 里的 `NAME=value`/`NAME: value`/JSON 成员/转义 JSON（深度 1–3）；DSN 由 scheme 证据直接识别（`postgres`/`redis`/`mysql`/`mongodb` 等封闭列表），只改 userinfo password，不要求变量名；它与 DFA findings 由 `mergeFindings` 合并为不重叠、按 start 排序的集合。数字类形状共用一条粗规则 `digit_run`，由 `scan.go` 的 `emitDigits` 按 `digitClasses` 做细分类，新增一类数字不需要改 DFA。`Strength` 分 Strong/Anchored/Generic 三档，只有 Medium 及以上允许自动改写，Low 仍然上报。
- 假值与真值等长，并保留前缀、标点、厂商水印与分段字母表；首次渲染是 `(进程种子, 规则, 真值)` 的纯函数，已记录的值优先复用假值，因此同一凭据每轮、跨重启都一致。身份证号与手机号是例外：身份证假值按 GB 11643 重新渲染（合法省份、合法生日、重算的 ISO 7064 校验位），手机号假值保留真实号段、重排后 8 位；生日与后 8 位都不保留真值。映射默认持久化到 `{{output_dir}}/secret_mask_mappings.db`（bbolt，全安装一份、按真值去重，不按 session/trace 分区，只存 `real`/`fake` 一条，`0600`，用本地密钥加密，新增异步批量写入）；启动默认加载全部且不淘汰（`load_limit: 0`；正数只加载最新 N 条），内存已命中的值不再查文件，首次遇到的真值才查一次。清理用 `trajecta db secret-mapping stats|list|delete|prune|compact`（停 `serve` 后运行；`prune --rule <规则名>` 从 `credential_mask_audits` 找真值再删映射，默认 dry-run，`--apply` 落盘；`compact` 回收 bbolt 不归还的空间）。关闭 `mapping_store` 后退回纯内存（`crypto/rand` 种子，4096 条上限，最旧优先淘汰）。
- cassette 记录**原始**请求体，上游只收到假值；响应路径在 `UsageSniffer` 之内还原，并能把被 SSE delta 切开、中间夹着 JSON 信封的假值重组回真值（整条凑齐才改写，凑不齐原样放行）。命中与还原写入 cassette prelude 事件 `secret.masked` / `secret.restored`，不携带凭据字节。
- 真值与假值落在 `credential_mask_audits` 表（`original_value` / `stand_in_value`，写时按 `SecretStorageMode()` 加密并逐行记 `storage_mode`），由 `GET /api/secret-masks` 与 MCP `list_credential_masks` 读出；改写当次请求还会往事件中心写一条 `credential_masked` 通知（`source: secretmask`，每条规则一条，不含凭据字节）。录制收尾把 `logs` 行与 `credential_mask_audit_pending` 待办行在同一事务写入；审计行与该通知由 `mask.audit` 事件消费者或 `serve` 的待办 worker（2 秒扫描、每批 64 行，失败按 2 秒–5 分钟指数退避重试）在同一事务提交，并删除对应待办行（`(trace_id, event_index)` 幂等；重复结算跳过已存在终表行且不重复累加 `occurrence_count`）；发布失败或无事件总线时回退录制收尾的独立旁路队列并支持短退避重试。`serve` 启动时只运行一次按 `rule` 的对账，为已有审计行补缺失事件（不再每 5 分钟重扫）；事件丢失、过期或达 `MaxDeliver` 由待办账本与待办 worker 补写，不再导致审计永久缺失。
- 真值与假值的全局映射可在运行中通过 Monitor 的「质量 → 安全 → 遮蔽映射」（`GET /api/secret-mappings`、`DELETE /api/secret-mappings/{seq}`）查看和删除；删除同时清理内存映射，不再要求重启。误报则写入**抑制名单**（`GET`/`POST /api/secret-suppressions`、`DELETE /api/secret-suppressions/{id}`）：键为 `(规则名, 完整真值)`，规则留空表示全部规则，只做精确匹配；命中项在 `Mask` 渲染假值之前被跳过，因此不产生假值、映射、`secret.masked` 事件或审计行，移除后下一次命中恢复替换。抑制项与映射同存于 `secret_mask_mappings.db` 的追加式 `suppressed` / `suppressed_by_pair` bucket（本地密钥加密，含备注与创建时间），启动时加载，`compact` 一并复制。
- 开关 `secret_masking.enabled` / `TRAJECTA_SECRET_MASKING_ENABLED`，**默认开启**（`Load` 在解码 YAML 前播种字段，显式 `false` 与环境变量仍然优先）。持久化映射由 `secret_masking.mapping_store.enabled` / `TRAJECTA_SECRET_MASKING_MAPPING_STORE_ENABLED` 控制，同样默认开启；`path` 与 `load_limit` 可配置（`load_limit: 0` 加载全部，正数只加载最新 N 条）。
- 规则覆盖 LLM 厂商凭据、结构化 token、Slack token、私钥、国内个人数据（身份证、手机号、上下文中的银行卡候选）及 env/DSN 密码；`pkg/secretmask/entropy.go` 提供香农熵候选钩子（不直接授权改写）；报告与替换边界、上下文要求、当前规则清单以 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md) 及检测插件能力目录为准，不在本篇复制计数和算法细节。

细节与已知边界见 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md)。

## 检测算法插件化

`internal/detector` 把检测算法按算法族插件化，复用渠道插件范式（编译期目录 + `app_settings` 启用名单 + admin API + Monitor tab）：

- 启用状态在 `app_settings` 键 `plugins.detectors`（`{enabled:[ids], settings:{id:{…}}}`）。**缺行回退内置默认**（遮蔽与观测检测器默认开，保持插件化前行为），已有行权威并过滤未知 id；随 `internal/transfer` 导入白名单迁移（只插不覆盖）。
- 两种执行契约共享目录：`scanner`（`pkg/detect.Scanner`，字节+span）喂审计 XIR 投影与热车道遮蔽；`observation`（`internal/analyzer.Detector`，Observation IR）喂重分析 runner。内置插件：`secretmask`（凭据/PII DFA + assignment/DSN，hot+audit，默认开）、`access.indicators`（路径/URL，仅报告，audit，默认关）、原有五个观测检测器 `behavior.dangerous_shell`/`credential.regex`/`pii.observation`/`safety.provider_refusal`/`tool.error`（audit，默认开），以及八个仅报告的内容安全观测插件 `content.hidden_text`/`terminal.ansi_escapes`/`prompt.role_delimiters`/`prompt.canary`/`output.dangerous_links`/`network.endpoints`/`pii.candidates`（默认关）/`encoding.base64_payloads`（audit，除 `pii.candidates` 外默认开；由 `pkg/contentguard` 驱动，按声明 `Points` 做 observation 节点级作用域）。
- `detector.Runtime` 持原子快照，启动构建、Monitor PATCH 后 `Republish`。管理 API：admin `GET /api/detector-plugins`、`PATCH /api/detector-plugins/{id}`（`{enabled?,settings?,force?}`），禁用 hot 插件且仍有映射时 409 `plugin_in_use`（`mapping_count`）。Monitor「插件」页有「检测算法」tab，抽屉展示规则与 IR 作用域。
- **替换不可插拔**：热车道 `detector.Masker`（`gateway.Masker`）收集启用插件命中交 `secretmask.Vault.MaskCandidates`，保形等长/opaque/幂等/抑制/还原仍由 Vault 集中强制。规则级开关走插件 `Settings`（`secretmask`：`disable_pii`、`disabled_rules`）。
- 每个插件声明 `Points`（`pkg/xir/hook.Point` 词汇）。审计车道按 Point 索引引擎（`Snapshot.AuditEngineFor`），`pkg/xir/audit.NodePoint` 把投影节点映射到 Point，只有 codec 标记 `MustRoundTrip` 的签名/加密内容因无 `Text` 结构性跳过，`Detection` 携带 `point`（`secretmask` 已声明 `request.tool_declaration`，工具描述也会被审计检出）。
- 观测检测器随解析自动运行：`analysis.auto_scan_findings`（默认开）在 `observeworker` 解析成功后用插件快照的 `Runner()` 扫描并写 `trace_findings`，无需手动重分析；关闭后回到按需。检测插件设置 PATCH 先 `ValidateConfig` 再落库，Republish 失败回滚；启动编译失败回退内置默认（不再退化为 nil runtime 而忽略 `disabled_rules`/`disable_pii`）。`GET /api/detector-plugins/stats` 暴露热路径计数与近 30 天按规则替换次数；`POST /api/detector-plugins/secretmask/test` 是只读规则沙盒；抑制名单同时过滤审计车道的 `detections`。`secretmask` 支持 `settings.hot_scan: fields`（只扫 XIR 内容字段，默认 `body`）；`pkg/secretmask` 在 DFA 前增加精确的字面量/形状预过滤（每条规则的 positive sample 都验证过），干净 53 KB body 约 3.8× 快于直接 DFA。录制器在转发层已解析出 wire model 时不再重复解析 body。
- **热路径 XIR 作用域（opt-in）**：`secret_masking.hot_path_scope: byte|ir`，默认 `byte`（零解析快路径）。`ir` 时 `Masker.MaskWithProtocol` 用 `ParseRequestScope` 一次遍历得到 sealed 集合与各 `Points` 的字段 span；**只排除 codec 标记 `MustRoundTrip` 的块**（未建模原生 part 仍可扫描），body 只扫一遍、由 `Vault.MaskCandidatesExcluding` 丢弃与 sealed 相交的候选（不切分扫描宇宙，避免 DFA 上下文被截断）。内置 `secretmask` 保持整 body 覆盖，声明了 `Points` 的第三方热插件只扫自己的字段。chat-completions 无 sealed part，body-only 模式零解析；sealed 协议按标记预过滤，`ir_max_body_bytes`（默认 256 KiB）超过上限回退字节；转换后使用目标 wire 协议。差分夹具（四协议 + opaque + sealed + 结构位置）证明 IR 与字节 wire 输出/事件逐字节一致；`internal/proxy` 有 chat 快路径与 Messages sealed 两个端到端测试。性能（arm64）：chat 1.00×，sealed 小 body 多一次投影（约 1.2–1.7×），端到端 CPU 差在噪声内（±5%）。详见 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md) 的热路径 XIR 作用域一节。

## 语义解析、审计与重分析

语义解析与派生分析层已实现：

- `pkg/observe` 的 parser registry，含 OpenAI、Anthropic、Gemini/Vertex parser；`trace_observations` 持久化紧凑摘要（parser、status、usage、warnings 等）并可在 trace detail 展示；节点树不落库，Protocol/详情视图打开单条 trace 时用 `observeworker.ReparseTrace` 从 cassette 重解析；parser 失败写入 system events。
- 解析经持久事件 `cassette.recorded.fresh`/`cassette.recorded.backfill` 驱动，异步入队的重分析任务经 `analysis` work queue 投递：`internal/jobqueue.Runner` 订阅两个解析事件流（消费组 `parse-workers`）并消费 `analysis`（`analysis-workers`）；`observeworker.Parser.HandleTrace` 与 `reanalysis.Worker.HandleJob` 从账本读取任务并结算（同步/内联重分析直接在请求内执行，不发队列消息）。`analysis.queue` 只保留 `parse_max_attempts` 与回填字段（`backfill_enabled`/`backfill_batch_size`/`backfill_interval_ms`/`backfill_chunk_size`/`backfill_low_watermark`/`backfill_scope`），旧的解析/重分析批量与轮询间隔字段已删除；历史回填 planner 仍是 30 秒常量间隔。`serve` 不再周期性/启动时跑 cassette 目录 `Sync`；显式 `trajecta analyze scan-cassettes`（dry-run 默认，`--apply`、`--limit`、`--window`、`--since`）索引未记录 cassette 并把未解析 trace 排入 `backfill` 车道，外部 NATS 直接发布，嵌入式 NATS/内存只写账本。卡住的 `running` 行用 `trajecta analyze recover-stuck`（默认 dry-run，`--older-than`/`--action requeue|fail`/`--kind`/`--limit`，`--apply` 写账本与 `analysis.recover_stuck` 操作审计）显式恢复，由 relay 补发重新入队的行。
- 资源索引：`internal/resources` 在解析 worker 每次成功解析后，从模型自己产生的工具调用（响应侧、请求侧 assistant 历史、entry 的原始请求/响应）的参数、shell 操作数与 patch 头部提取本地路径与 URL（消息正文、工具结果与代码内容不参与），路径 key 与 shell 操作数里的相对目录没有扩展名也算（`/dev/null` 等设备 sink 不计），按值去重后写入 `resources`（全局目录，`(kind, value_hash)` 唯一）与 `trace_resources`（trace 关系，含首次出现顺序与出现步骤数）；只记录访问对象，不保存文件内容，也不写 `secret_mask_mappings.db`。计数读取时从关系聚合，重解析替换该 trace 的关系；trace 详情的 资源 tab 通过 `GET /api/traces/{id}/resources` 读取，详情页「解析资源」按钮触发一次 reparse 写入索引。全局「质量 → 资源」页已移除（质量页现有 5 个 tab：问题、安全、请求链路、分析、XIR 结构（安全内含遮蔽映射与抑制名单，分析内含分析任务与数据健康））；后端 `GET /api/resources` 与 `POST /api/resources/backfill` 仍保留，但没有 UI 入口，历史 trace 也可直接用 backfill 端点排队重解析。
- deterministic audit detectors（经 `internal/detector` 以观测插件暴露，runner 由插件快照提供）：危险 shell/命令、凭据与敏感信息、provider safety signal、tool error，复用 `pkg/secretmask` 的个人数据检测（`pii`，只报可改写档的身份证号、手机号与有上下文的银行卡号，evidence 里的命中值替换为 `[redacted]`），以及 `pkg/contentguard` 的内容安全检测（隐形/控制字符与 ASCII 走私、ANSI 转义、伪造模型分隔符、Canary、危险链接/Markdown 图片、内网/元数据端点、邮箱/公网 IP 候选、Base64 解码复扫与无前缀高熵候选）；结果写入 `trace_findings`，可通过 Monitor 和 MCP 查询。审计 XIR 投影的检测引擎由插件快照按 Point 提供（`Inspector.Detectors`，缺省回退内置 secretmask 扫描器）。
- 重分析 job 类型：`trace_reparse`、`trace_rescan`、`trace_repair_usage`、`trace_reanalyze`、`session_reanalyze`、`batch_reanalyze`，状态持久化在 `analysis_jobs`。
- parser/analyzer/router/upstream 事件写入 system events。
- session 聚合已实现，提取顺序为 `Session_id`、`X-Claude-Code-Session-Id`、`X-Codex-Turn-Metadata.session_id`、`X-Codex-Window-Id` 的 `:` 前缀、空 session；Monitor 与 MCP 都可查询 session 列表和详情。

Responses audit 属于部分实现，职责边界如下：

- `request_audits`：入站 Responses request envelope、client request id、headers allowlist、body hash/preview 与完成状态；目前只在本地 Responses runtime 写入。
- `execution_events`：request、内部 model_call、hosted `web_search`、普通 function requested/submitted、registered server-side function started/completed/failed、incremental stream fallback、deferred/incremental stream started/completed、request/model_call cancellation、explicit compact 与 auto compact trigger 的最小生命周期。
- `upstream_exchanges`：关联 semantic response/request 与 `.http` cassette、trace id、route target；目前只覆盖本地 runtime 的内部 Chat Completions 调用，并在 response 完成后回填 semantic `response_id`。`request_id` 是 recorder prelude 的 `meta.request_id`（等于 `logs.request_id`）；`trace_id` 是它的历史列名、存同一个值，仅作兼容保留，新查询请用 `request_id`（列名曾导致按名连接 `logs.trace_id` 静默返回 0 行）。`exchange_id`/`exchange_kind`/`exchange_role`/`parent_exchange_id`/`sequence_index` 与同一次录制的 `logs` 行同源。
- `tool_call_audits`：承接 hosted `web_search`、configured function executor 生命周期与强制 unsupported hosted tool 的 rejected 记录。

`audit query` 默认在 JSON/text trace 中附带顶层 diagnostics，基于 request audit、execution events、upstream exchanges 和 derived tool calls 保守派生出 event/upstream/tool-call 计数、latest status、cancel/failed/stream/compact 信号、pending tool calls 与 compact candidate/summary，不输出 raw arguments/query/output/error。`audit query --list` 可按 conversation/client request/status/operation selector 返回 request audit summary 列表；`--status` 支持 `accepted`、`completed`、`failed`、`rejected`、`cancelled`，`--operation` 支持 `create`、`compact`、`input_items` 且只能与 `--list` 搭配，operation 由 `request_audits.method/path` 派生，不读取 body/header。schema 目前没有真实 thread/session/turn 字段，因此不支持这些范围查询。

详见 [./OBSERVATION_AND_AUDIT.md](./OBSERVATION_AND_AUDIT.md) 与 [./DEVELOPMENT.md](./DEVELOPMENT.md)。

## 非目标与未实现

- 协议转换默认开启（`router.selection.protocol_conversion: true`），引擎为 XIR（唯一支持值），原生候选始终优先；仅当没有可选原生候选时，对非流式 chat/messages/gemini 请求兜底转换。`/v1/responses` 不走转发转换，可原生直通或由本地运行时处理；流式转换不支持。旧 `legacy` 引擎已移除（不再支持），旧配置值加载报错。具体能力与限制见 [协议转换](./PROTOCOL_CONVERSION.md)。
- 公网多租户 API 分发平台，以及计费、充值、订阅销售。
- 对上游 Responses provider 的 native semantic interposition：native Responses 只做透传，不做语义改写。
- ATIF 会话轨迹导出的语义重建范围：只重建 `/responses`（OpenAI Responses generation 及 SSE）的 exchange，其他 endpoint（含 compact）保留源 trace 引用并在 `extra.warnings` 报告 `unsupported_endpoint`，不做因果推断；导出以一次查询得到的请求集合为快照，生成期间新增的请求不进入本次文件。默认与 `?full=1` 在服务端组装完整响应（默认只含最早的 500 条 trace），极大会话应使用 `?stream=1` 流式输出。
- 用结构化数据库替代 raw cassette 作为 replay/详情事实源；也不让 replay 依赖网络访问，更不让测试依赖真实 provider。
- 完整的 model profile / context optimization，以及复杂组合（未知或未实现 hosted 工具、非平凡 `tool_choice`）在 auto compact 后的真实增量本地 Responses streaming。
- `external_command` executor 的 root/container 级沙箱：当前只有 opt-in 的 working directory、绝对 command、allowed_command_dirs、reject_root 轻量进程隔离。
- 真实 `file_search` / `code_interpreter` / `computer_use_preview` hosted 工具的执行 lifecycle（MCP hosted tool executor 已实现，不在未实现之列）。
- 独立的 Postgres auth migration namespace：auth 表当前由 application migration set 拥有，`auth migrate down` 被阻止。
- SQLite 到 Postgres 的自动数据迁移；SQLite 只保留为 startup-schema fallback。
- 跨部署的持续/双向同步与 `users` / `api_tokens` 合并：`trajecta import` 是「冻结一段数据后合并」的单向增量，鉴权与 `secret_mask_mappings.db` 按部署独立。
- 更完整的批量 provider onboarding 与自动修复策略。
- 更深层的 analytics 查询，以及独立 auth namespace 之外的额外迁移能力。
- 管理面访问统计（Monitor HTTP、MCP 与 CLI 各路由的调用计数/成功率/延迟）未实现，留待后续设计；概览的「API 使用质量」面板与 `GET /api/usage/*` 只覆盖数据面客户端可见调用。按 Token 归因（`logs.token_id`）与成本统计同样未实现；请求体大小分布不在 `GET /api/usage/*` 中，由只读报表 `trajecta stats body-sizes` 单独提供（见上文与 `docs/STORAGE_AND_DEPLOYMENT.md`）。
- 多实例 `serve`、跨实例单飞与消息层高可用：未实现；事件按消费组 fan-out 只解决单实例内分发，没有跨实例严格单飞、leader 选举或队列镜像，`external` NATS 模式不改变这一边界；内存后端不持久，仅用于单进程/测试或明确接受尽力投递的部署。详见 [异步消息与任务队列](./NATS_QUEUE.md)。

## Trajecta 2.0 能力包与接入点

以下能力已经落地为可外部引用的 `pkg/*`，不依赖 `internal/*`：

- `pkg/xir`：协议无关 Exchange IR，含 span-preserving wire、四个协议 codec、hook、convert、SSE stream、audit projection；
- `pkg/usage`：canonical usage 与 Merge/Add/Normalize；
- `pkg/detect`：通用 span scanner 框架，`pkg/detect/secretmask` 适配凭据/PII detector；
- `pkg/upstream`：23 个可见渠道插件（厂商站点 preset，双语短名/区域/官方描述）、11 个隐藏历史 preset 与已退役的 github、每协议 endpoint、auth spec、PlanVariant 套餐（key 前缀/模型源覆盖）、OAuth 预留类型、模型发现、`QuotaError` 额度判定钩子（`ClassifyQuotaError`；默认 402 + 显式 quota code，`opencode_go`/`openrouter` 专属实现）；插件启用状态在 `app_settings` 键 `plugins.channels`，默认全禁用，仅过滤官方目录；
- `pkg/route`：纯 route planner，支持 native/local/convert、compat/strict priority、affinity 与候选解释；
- `pkg/session`：session 信号解析与 fingerprint；
- `pkg/harness`：客户端 harness 只读分类。

已接入的 core 路径：

- router：`xir.ParseEnvelope` 读取请求 envelope；`pkg/session` 解析 sticky；`pkg/route` 可通过 `router.selection.plan_engine=route` 参与最终排序（默认 `legacy`，`priority_mode=compat` 不变）；
- proxy/gateway：`Body{Client,Wire}`、`RequestTransform`、`ResponseBody`、`UsageSniffer`（canonical `pkg/usage` + recorder 投影）、`ResponsePipeline`、`ResponseTransform`；
- upstream：`capabilities.endpoints` 按协议选择 base URL，`BuildURLForProtocol` 在 conversion 后显式选择；
- audit：cassette → `pkg/xir/audit` → `GET /api/traces/<id>/xir`，Chat SSE 装配，`pkg/detect` advisory `detections`（不含明文值），单 trace ATIF；
- observation parser 引擎：现在只有 `analysis.parser_engine: xir`（默认）；旧的 `observe` 可选回退已移除（不再支持），旧配置值加载报错。xir 引擎把 Exchange IR 投影成同一份 observation IR，非流式与流式四协议均支持，entry exchange 无 XIR codec 时在内部回退 observe（`internal/xirobserve`）；
- recorder：`trace.minimal_cassette` 仓库默认开启，raw HTTP + layout/identity 入 cassette，routing/harness/usage 留 DB。

明确的边界/未完成：

- 跨协议 streaming conversion 仍是 non-goal；只有非流式 conversion；边界与原因见 [协议转换](./PROTOCOL_CONVERSION.md)；
- OAuth 只有类型/接口预留，没有网络流程与凭据表；
- per-model 多协议 wire name 尚未建模；
- `plan_engine=route` 尚未设为默认，需继续对比后再决定。

- `internal/upstream` 的鉴权头构造已委托 `pkg/upstream.ApplyAuth`；普通 OpenAI-compatible URL/path 构造委托 `pkg/upstream.Resolved.BuildURL`，Azure/Vertex 与 tokenize 特例保留。
