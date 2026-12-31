# 架构与代码地图

## 项目定位

Trajecta 是本地优先（local-first）的 LLM API record/replay 代理，覆盖 OpenAI-compatible 及 Anthropic Messages、Google Gemini、Vertex native 等主流协议族。典型用法：

1. 开发期让 SDK 流量经过本地代理；
2. 把原始 HTTP 交换持久化为 `.http` cassette；
3. 在单元测试中用 `pkg/replay` 回放 cassette，不访问上游模型。

目标是可靠测试、降低 API 成本、快速排障。生产形态同时是 Postgres-first 网关：承载渠道/模型路由、本地 Responses 运行时、审计与 Monitor 查询。

架构原则：

- 转发路径保持简单可靠，不在热路径做深度协议解析。
- raw cassette 是 replay 与详情页的事实源。
- 派生结果（usage、timeline、Observation IR、findings）可失败、可重试、可从 cassette 重算。
- 测试回放不依赖网络。

文档入口见 [文档总入口](./README.md)，当前能力清单见 [实现状态](./IMPLEMENTATION_STATUS.md)。

## 代码地图

顶层目录与包职责：

- `cmd/server`：服务端二进制入口与 `serve` 装配。`main.go` 只通过 `run` 退出，`root.go` 只接线 `serve`、`version`、`completion` 与 `--config`/`--format`——除 `serve` 外不再承载运维子命令。`management.go` 提供 serve 与测试共用的管理 HTTP/MCP 装配。
- `cmd/trajecta`：运维 CLI 入口。除既有的 `upgrade`、`layout`、`version` 外，还通过 `internal/cli` 暴露全部不需要代理进程的运维命令组：`analyze`、`audit`、`auth`、`config`、`db`、`doctor`、`export`、`import`、`migrate`、`models`、`provider`、`schema`、`stats`、`tools`，以及本地健康探测 `status`（读取运行中 `serve` 的同一份配置与 `TRAJECTA_*` 覆盖，按配置的 scheme/端口 GET 回环地址的 `/healthz`，默认 Monitor、`--target proxy` 探测代理；Compose healthcheck 使用它，因此不启动代理进程也归 `trajecta`）。`root.go` 用 viper 绑定 `--config`/`--format` 后交给 `internal/cli.Register`。
- `internal/cli`：两个二进制共用的 CLI 契约与运维命令实现。契约是退出码表、JSON envelope、`Runtime`（`--config`/`--format`）、`Execute` 顶层错误路径与 ERROR 日志 recorder；命令文件是 `analyze.go`、`analyze_recover_stuck.go`、`analyze_scan_cassettes.go`、`audit.go`、`auth.go`、`config.go`、`db.go`、`db_cleanup.go`、`db_secret_mapping.go`、`doctor.go`、`export.go`、`import.go`、`migrate.go`、`models.go`、`provider.go`、`schema.go`、`stats.go`、`status.go`、`tools.go`。`status.go` 的 `status` 是只读本机探针：校验 `/healthz` 的 HTTP 200 与 `{"status":"ok"}`、支持 `--target monitor|proxy` 与 `--timeout`，经 `internal/platform/httpx` 发出请求；HTTPS 只完成握手不校验证书（回环存活检查，默认是自签名占位对），不发认证信息、不读库。`analyze.go` 下的 `analyze scan-cassettes` 是一次性恢复/回填命令：默认 dry-run，`--apply` 才索引未记录 cassette 并按 `backfill` 车道写 `parse_jobs`；仅当 `queue.mode: external` 且后端为 NATS 时直接发布 queued 行，嵌入式 NATS/`memory` 只写账本等 `serve` 的 relay（细节见 [异步消息与任务队列](./NATS_QUEUE.md)）。`analyze recover-stuck` 是显式的手动卡死任务恢复出口：默认 dry-run，`--apply` 才把超过 `--older-than` 仍 `running` 的 `parse_jobs`/`analysis_jobs` 重新入队或标记失败（写账本、等 `serve` relay 发布，并记 `analysis.recover_stuck` 操作审计）；不做自动抢占/租约。`stats.go` 的 `stats body-sizes` 是只读报表：在 `internal/cli` 解析窗口/过滤/分组参数并调用 `internal/store` 的 `QueryBodySizeDistribution` 查询现有 `logs` 长度列，不新增表/列/迁移、不采样、不改变任何限额；只覆盖已索引的数据面 exchange，不含 Monitor 管理面请求大小与未索引的 `.http` 备份。`cmd/server` 只引用契约，不注册其中任何命令。
- `internal/appdb`：按配置打开 application database 的共用入口——驱动规范化、迁移模式判定、`MigrateUp`/`OptimizeIndexes`、`Open`/`Initialize` 与 auth store 打开；serve 启动与 trajecta 的 `db`/`auth`/`audit`/`analyze`/`stats` 都走这里。
- `internal/proxy`：反向代理与 `/v1/responses` 入口，负责鉴权、转发、响应截获与协议感知透传调整。重试以 `candidateRound` 固定轮首候选数并在轮内记录瞬时失败（`retry_round.go`）；多 key 渠道的 402/403/429 由 provider 插件判定额度与 `Transient` 瞬态预算（`credential_quota.go`），透传与本地 runtime 共用；403 前缀读取后原样补回，错误体分类读取上限 64 KiB（展示 snippet 仍 400 runes / 8 KiB）。
- `internal/gateway`：转发 core 的协议无关类型；`Body{Client,Wire}` 保证 cassette/record 字节与上游 wire 字节不混用，`RequestTransform` 固定 alias → conversion → masking 顺序并返回 record/wire 两套字节；`ResponseBody{Upstream,Client}` 对应响应侧原始流/客户端流；`UsageSniffer` 负责响应流 tee、计数、usage pipeline 与 cassette 写入；`ResponsePipeline` 固定 upstream → Restorer → UsageSniffer → client 的顺序；`ResponseTransform` 负责响应缓冲/转换/header 重写。
- `internal/recorder`：cassette 写入与 metadata finalization；在写 prelude 前调用 `pkg/harness` 对客户端做一次只读分类。凭据遮蔽审计的待办行与 trace 索引在同一事务写入 `credential_mask_audit_pending`；随后配置了事件总线时发布 `mask.audit` 事件（`mask_audit_events.go`），由 `serve` 启动的 `mask-audit-writers` 消费组结算，发布失败或无总线时回退进程内遮蔽审计旁路队列；`serve` 另起 `RunMaskAuditPendingWorker` 每 2 秒批量补写事件丢失/过期/达 `MaxDeliver` 的待办行（每批 64 行，失败按 2 秒到 5 分钟指数退避，见 `mask_audit_pending.go`）。
- `pkg/harness`：只从请求头与 URL 识别发请求的客户端 harness（不读 body）（Claude Code、Codex CLI、Cline、Cursor 等），产出 trace 标签；只读旁路，不改变请求、响应或发往上游的字节。规则、置信度与已知误判见 [客户端 Harness 识别](./HARNESS_DETECTION.md)。
- `internal/store`：application DB（Postgres/SQLite）schema 初始化、索引、查询与派生状态，并拥有 `ConfigurationTransaction`；`output_dir.go` 的 `Store.OutputDir()` 暴露配置的 `trace.output_dir`，供读路径缓存（会话轨迹缓存）与 cassette 放在同一目录而不新增配置项。额外渠道凭据提供解密读取与不解密的 metadata 读取；`channel_credentials` 的写操作与 `DeleteChannelConfig`（models → channel_config → credentials）使用单个 SQL 事务；`logs` 的渠道用量走 `channelUsageKeySQL` 与表达式索引 `tracelog_channel_usage_key_recorded_at`（Postgres 迁移 `20261230100000_add_log_channel_usage_index`，SQLite post-column 升级）。
- `internal/upstream`：上游解析、协议族、能力/路由 profile 与鉴权/URL 规则；把渠道 `plan` 带入 `ResolvedUpstream.Plan`，供供应商插件按套餐判定额度。
- `internal/channel`：渠道（provider）配置与 probe 用例、runtime targets；渠道只来自应用数据库，没有 YAML bootstrap。`RuntimeTargets` 把主 API key 与 `channel_credentials` 的额外 key 投影为 `config.UpstreamTargetConfig.Credentials`（无额外 key 的渠道不写 `credentials`，保持单 target 的旧投影）。
- `internal/responses`：本地 Responses 运行时及其子系统——`runtime`（编排与 state store）、`httpapi`（HTTP handler）、`chatclient`（内部 Chat Completions client）、`audit`（审计查询与写入；`BatchRecorder` 为同一 HTTP 请求的 `execution_events`/`tool_call_audits` 提供上下文缓冲与单事务批量写入）、`functionexec`（本地函数执行器）、`tools`（hosted tools：`hosted`、`mcp`、`websearch`）、`protocol`（类型定义）、`codexfixtures`（Codex 兼容 fixture）。
- `internal/router`：多上游选择、健康、重试、sticky、决策记录与路由快照发布。`credential_pool.go` 维护多 key 渠道的进程内 key 队列、额度冷却、按渠道折叠候选（同渠道的 key 不参与 p2c 互相竞争）与 `all_credentials_quota_exhausted` 快速失败；`reload` 继承相对顺序与冷却，重启重置。
- `internal/routeplan`：Inspector 与转发路径共享的路由 DTO/词汇、`responses_strategy` 常量，以及唯一的 `DecideResponses` 执行模式决策；它**不再包含 planner**，候选过滤/健康/选择由 `internal/router` 的 `Explain` dry-run 与热路径共用。
- `internal/appdbmigrate`：应用 Postgres checked-in migration 的加载与应用。
- `internal/monitor`：Monitor API 与内嵌 React UI（`go:embed ui/dist/*`）。配置写回的 router reload 走 `runtimeTargetsTolerant`：某个额外 key 无法解密时跳过坏 key 重建快照并记录 warning，主 key/header 解密错误与 metadata 读取失败仍失败；渠道详情/凭据 API 基于 metadata 渲染，坏 key 在 UI 中可修复或删除。`realtime.go` 的 WebSocket hub 可注入 `queue.Notifier`：注入时只在有标签页连接期间订阅共享通知总线的 `traffic`/`events`，`system` 仍在 hub 本地每 5 秒采样；未注入时保持 store 进程内订阅。`realtime_bridge.go` 是 `serve` 运行的 store→notifier 桥接，只转发 `traffic`/`events`。
- `internal/opaudit`：管理操作审计写入层（#120 一期与 120b）：safe `Entry`/`Meta` 与请求状态、白名单 `change_summary_json`、稳定错误码映射、`Recorder`、auth store 适配 sink、CLI 记录辅助（`CLIMeta`/`RecordCLISuccess`/`RecordCLIFailure`）、MCP 请求元数据传递（`WithRequestMeta`/`RequestMetaFromContext`）、跨入口共享 action 常量与 `ConfigurationTransaction` 内的成功行写入；不包含查询面（查询由 `internal/store` 的 `ListOperationAudits` 与 Monitor 的 admin-only `GET /api/operation-audits` 提供，CLI `audit operation-audits`、MCP `query_operation_audits` 与 Monitor 系统页「操作审计」标签复用同一查询语义）。
- `internal/platform/apierr`：客户端可见错误码注册表（HTTP 状态与默认文案）。路由选择失败经 `router.SelectionFailureReason` 进入该表：`all_credentials_quota_exhausted` 映射 429，`all_targets_open`/`all_targets_excluded` 等映射 502；本地 Responses 的 `chatclient.HTTPError` 携带 `Code`/`Message`/`RetryAfter`，由 `internal/responses/httpapi` 输出对应状态、错误码与 `Retry-After`。`docs/PROXY_USAGE_EXAMPLES.md` 的错误码表由 `internal/proxy` 测试按代码逐项比对。
- `internal/transport/httpmonitor` / `internal/app/query`：Monitor 读路径分层——transport 只做路由认领、参数解析、状态码与 JSON 输出，读模型在 `internal/app/query`，transport 不直接查 store 或 cassette。列表 GET 路由始终走 transport/读模型；`?legacy=1` 读回退与旧的 trace/session/model 读 handler 已删除，非 GET 方法（渠道 POST 等写路径）仍回退到 `internal/monitor` 的旧 handler。
- `internal/netproxy`：出站代理策略。系统级策略存于 `app_settings` 键 `network.proxy`，渠道级策略存于 `channel_configs.proxy_json`；两者都按 Linux `http_proxy`/`https_proxy`/`no_proxy` 语义编译成不可变 resolver，`Manager` 原子替换系统策略。进程启动时读库并安装 `http.DefaultTransport`；渠道策略随 `upstream.Resolve` 编译进 `ResolvedUpstream.Proxy`，转发路径通过请求 context 覆盖共享 transport 的代理决策，probe/发现/本地 Responses/tokenize 则用渠道 resolver 包装各自的 client，因此保存设置无需重启。详见 [Monitor 使用指南](MONITOR_GUIDE.md) 的系统页与渠道页一节。
- `internal/mcpserver`：受限 MCP 工具层。
- `internal/analyzer`：确定性 detector，产出 Observation findings；`points.go` 把 observation 节点映射到 `pkg/xir/hook.Point`，内容安全 detector 按插件声明的点做节点级过滤；`contentguard.go` 适配 `pkg/contentguard`，`locate.go` 按规则名重算内容安全 finding 的字节跨度。
- `internal/detector`：检测算法插件层，复用渠道插件范式（编译期目录 + `app_settings` 键 `plugins.detectors` 启用名单 + admin API + Monitor tab）。一个插件是一个算法族；两种执行契约——`scanner`（`pkg/detect.Scanner`，喂审计投影与热车道遮蔽）与 `observation`（`internal/analyzer.Detector`，喂重分析 runner）。八个内容安全插件（`content.hidden_text` 等，见 [内容安全 DFA](./CONTENT_SECURITY_DFA.md)）为 `observation` 契约、仅报告、不声明热车道；只依赖 `Points` 的字段级作用域由 `internal/analyzer/points.go` 在 observation 节点上执行。`Runtime` 持原子快照，启动构建、Monitor PATCH 后 `Republish`。热车道 `Masker` 收集启用插件命中交 `secretmask.Vault.MaskCandidates` 集中渲染——替换不可插拔，保形/ opaque/幂等/抑制/还原仍由 Vault 强制。规则级开关走插件 `Settings`。详见 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md) 的检测插件化一节。
- `internal/resources`：从 Observation IR 的模型工具调用中提取本地路径与 URL（不含文件内容），由解析 worker 写入 `resources` / `trace_resources` 资源索引；工具结果、消息正文与代码内容不参与。
- `internal/projectid`：从请求 prompt 里提取客户端**声明**的项目目录（DeepSeek Harness 运行时上下文的 `Current working directory:`、Claude Code 的 `<env>` 块、Codex 的 `<environment_context>`），不读工具调用路径、不做推断。被拒收的候选会带原因返回（占位符/相对路径/系统目录/`~/`/声明块无可读值），用于「识别健康」的格式漂移告警。解析 worker 与重分析路径把它写入 `trace_projects`（每 trace 一条，含 `declared`/`rejected` 状态与拒收原因）与 `session_projects`（会话回滚：首个声明为主项目，另记最新声明与切换次数）；操作员可用 `project_aliases` 把多个路径合并成一个项目，合并只影响读取。详见 [Monitor 使用指南](MONITOR_GUIDE.md) 的流量 → 项目一节。
- `internal/observeworker`：从 cassette 解析 Observation IR 并落库的解析 handler（`Parser.HandleTrace`）与历史回填 planner（`BackfillPlanner`）。解析由 `cassette.recorded.fresh`/`backfill` 事件驱动，handler 负责读取 `parse_jobs`、执行解析、提交观测与派生索引；planner 只按水位向 `parse_jobs` 写入 `backfill` 候选，不领取或执行任务。
- `internal/queue`：后端无关的三类消息契约——任务 work queue（`Topic`、`Message`、`Broker`、`ConsumeOptions`，仅 `analysis`）、持久事件流（`EventTopic`、`Event`、`EventBus`、`EventConsumeOptions`，`cassette.recorded.fresh`/`cassette.recorded.backfill`/`mask.audit`，按消费组 fan-out）、临时通知（`NotificationTopic`、`Notification`、`Notifier`，`traffic`/`events`/`system`，无订阅即丢弃），以及合并三者的 `Backend` 与可选的 `StatsProvider`；`RetryAfter`/`Terminal` 错误语义统一。
- `internal/queue/nats`：基于 NATS 的实现。任务 topic 各一个 `WorkQueuePolicy` + `FileStorage` stream（durable explicit-ack pull consumer）；事件 topic 各一个 `LimitsPolicy` + `FileStorage` stream（`MaxAge=7d`，每个 group 一个 durable consumer）；通知走 Core NATS subject、不建 stream。默认在 `serve` 内启动不监听 TCP 的嵌入式 nats-server（`DontListen` + `InProcessServer`），也支持连接外部 NATS；两种模式共用命名、创建与消费逻辑。`Stats` 同时列出任务与事件 stream。
- `internal/queue/memory`：进程内 `Backend`（`memory` 后端），不持久、不监听端口；任务队列有 `MaxPending` 上限，事件在无消费组时丢弃、按组保留有界积压，通知按订阅者缓冲尽力投递；`AckWait` 不生效，不按 ID 去重，`Stats` 列出内置任务与事件 topic（以及已见 topic，空时为零值）。
- `internal/queue/factory`：`serve` 与 `analyze scan-cassettes` 共用的后端选择入口，按 `queue.backend`（`nats`/`memory`）与 NATS 的 `queue.mode`（`embedded`/`external`）打开 `queue.Backend`。
- `internal/jobqueue`：账本与消息层之间的适配层。`Dispatcher` 在 store 提交账本后发布：解析写 `cassette.recorded.fresh`/`backfill` 事件（按 `priority` 车道），重分析写 `analysis` 任务消息；带进程内 seen/TTL 供 `PublishPending`/`RunRelay` 补发 `queued` 行（不领取、不执行任务）。`Runner` 运行 `cassette.recorded.fresh`、`cassette.recorded.backfill` 两个事件订阅组（`parse-workers`）与 `analysis` 任务消费（`analysis-workers`）以及回填 planner。详见 [异步消息与任务队列](./NATS_QUEUE.md)。
- `internal/tlsutil`：两个监听器的原生 TLS 支撑。`Reloader` 在每次握手前比较证书/私钥的 mtime，文件替换后自动重载；`EnsureSelfSigned` 只在证书目录已存在且 cert/key 都缺失时生成一份自签名占位。Monitor 与代理分别读 `monitor.tls_*` 与 `server.tls_*`，没有反向代理。
- `internal/reanalysis`：trace/session/batch 重分析任务；`Service` 提供同步/异步入队 API，`Worker.HandleJob` 消费 analysis 队列消息并执行对应账本任务。
- `internal/audit`：按需从 cassette 构造 XIR 并调用 `pkg/xir/audit` 生成审计投影，供 `GET /api/traces/<id>/xir` 使用；节点文本再经 `pkg/detect` 输出不含明文值的 `detections`，检测引擎由 `internal/detector` 快照提供（`Inspector.Detectors`，缺省回退内置 secretmask 扫描器）。不写 DB、不替代 `pkg/observe` 的详情视图。
- `internal/sessionanalysis`：session 级聚合分析。
- `internal/trajectory`：从客户端可见的 Responses cassette 重建 ATIF-v1.8 会话轨迹（不调用模型、不修改 cassette）；`scripts/validate_atif.py` 与 `scripts/atif_tests` 用固定版本官方模型做离线格式校验。
- `internal/sessionsteps`：trace 详情页时间线（Timeline）下「轨迹」「统计」两个子视图（会话详情复用）的按需读模型。默认 `section=numbers` 只读 `logs` 索引（耗时、TTFT、token 四桶、状态码、模型、是否流式），不读 cassette，也不读写派生缓存；`section=content` 才从 cassette 解析轮次/步骤分组与工具配对，**不新增表或列**；内容段的派生结果只写进可删除的 `{{output_dir}}/session-steps-cache/`（复用会话轨迹缓存的有界实现，`BuilderVersion` 参与缓存键）。Monitor 的轨迹/统计子视图首屏走 numbers 显示汇总数字，点击「加载内容」后才用 content 渲染轮次与内容，失败时保留数字段并提供局部重试。轮次边界是推断（上一次响应无工具调用则下一请求开新轮，带工具结果的请求延续本轮），工具用时是「响应结束到下次请求开始」的间隙，首 token 是首字节（非流式不适用），吞吐在推导出的生成跨度过短时不出值。解析受 4 秒预算与 4 并发约束，超预算的步骤只保留数字。
- `internal/infra/probe`：探测传输核心——按协议构造最小请求、发送一次、统一超时/客户端策略与 `success`/`auth`/`not_found`/`rate_limited`/`timeout`/`network`/`upstream_error`/`invalid_response` 闭集分类；不写数据库、不录 cassette、不读配置。`internal/modelprobe`、`internal/providerprobe` 与 `internal/upstream.DiscoverModelsResolved` 通过它发送，适配器保留各自的 wire 形状与业务分类。
- `internal/providerprobe`：provider 能力探测。
- `internal/modelprobe`：按模型、按协议的最小请求连通性测试（chat/responses/messages/generateContent），把结果分类成 `ok`/`auth_failed`/`model_not_found`/`endpoint_not_supported`/`unknown` 等并给出可执行建议；404 只有响应体是 provider 结构化错误 envelope 时才判定为 `model_not_found` 或 `endpoint_not_supported`，纯文本/HTML/空 body/未知 404 保持 `unknown`。只读，不写 store、不写 cassette、不经过 router。Monitor 的 `POST /api/provider-model-test` 与模型卡按钮使用它。
- `internal/modelinfo`：模型清单（Inventory）与模型详情页的静态模型元数据，来自编译进二进制的 [Argus](https://github.com/kingfs/Argus) 注册表（供应商、系列、中英文描述、上下文/最大输出、能力位、标签、官网/模型卡链接）；`Lookup` 先按 ID/别名精确匹配，再依次尝试去掉路由前缀、点分厂商命名空间、日期/修订后缀与数字间连字符改写，未命中就返回空而不做模糊猜测。查询是内存 map 读取，不访问网络；`GET /api/model-square` 与 `GET /api/models/{model}` 的 `facts` 字段使用它；模型清单条目另有 `protocols`（可用渠道 interfaces 的并集）用于协议 badge。
- `internal/migrate`：把旧 V2 cassette 转换为 V3，并可选重建索引行。
- `internal/auth`：认证 user/token 与 JWT；`VerifyToken` 把 token 行的 `ID`（`Principal.TokenID`）、`allowed_models`、`rpm_limit` 填入 principal，`ScopedVerifier` 保留，Monitor JWT 为 0。Monitor 登录会话的 JWT 滚动续签/绝对上限与每请求启用/密码指纹回查在 `jwt.go`/`session.go`，`internal/monitor/server_auth.go` 负责按外部 `Host` 作用域派生的 Cookie 与 WebSocket `4001` 重连。
- `internal/config`：YAML/env 配置装载；`upstream` / `upstreams` 不是 YAML 键，加载时会被明确拒绝。
- `internal/limit`：请求限流（并发/队列 limiter 与按 token 的进程内 60 秒 RPM 滑动窗口 `rpm.go`）；`internal/redaction`：URL 与敏感参数脱敏；`internal/chaos`：配置驱动的故障注入（`action` 取 `delay`/`error`，大小写不敏感；`rate` 必须在 0.0~1.0，`status_code` 必须是 0 或 100~999，否则 `Load` 报错而不让规则静默失效或让 `WriteHeader` panic；`delay` 按请求 context 可取消且每个客户端请求至多等待一次，重试不重复；透传与本地 Responses 入口都执行规则，本地入口按请求体模型匹配、透传按 alias 解析后的 wire model 匹配（规则 `*` 或未配置别名时一致），`error` 以统一协议错误 envelope 返回且不调用上游）。
- `pkg/recordfile`：V2/V3 cassette 解析与写入。
- `pkg/replay`：测试回放 transport。
- `pkg/llm`：协议识别、adapter、usage 归一化与 stream `ResponsePipeline`；其 marshal 方法也供 `pkg/protocolconvert` 做请求/响应编码。
- `pkg/protocolconvert`：直通优先的协议转换库（`Plan` 决策、请求/响应转换、finish reason 与 role 映射、结构化内容校验）；热路径仅在 `router.selection.protocol_conversion: true` 且没有可用原生候选时使用。
- `pkg/observe`：Observation IR 定义与各协议 parser。
- `pkg/xir`：Trajecta 2.0 的 Exchange IR（wire/semantic/audit 三视图）；`pkg/xir/wire` 是无损 span JSON 与 patch，`pkg/xir/codec/{chat,responses,messages,gemini}` 是四协议 codec，`pkg/xir/hook` 是 Hook 契约，`pkg/xir/convert` 是转换 hub，`pkg/xir/stream` 是 SSE 帧/装配原语，`pkg/xir/audit` 是审计投影。当前 `internal/router` 已通过 `pkg/xir.ParseEnvelope` 读取路由特征；其余转发/录制路径仍是 `pkg/llm`/`pkg/protocolconvert` 的事实源，尚未整体替换。
- `pkg/usage`：协议中立的 usage 模型与非零合并规则；供 XIR 与后续 Hook 使用。
- `pkg/detect`：通用 span 扫描框架（Scanner/Match/Engine），不包含具体凭据规则；`pkg/detect/secretmask` 把 `pkg/secretmask` 适配成 Scanner。
- `pkg/upstream`：可复用的 provider preset/endpoint/auth/模型发现包，并提供 `QuotaError` 供应商额度错误判定钩子（`ClassifyQuotaError`；`opencode_go` 与 `openrouter` 有专属实现，其余走保守默认规则）；当前 `internal/upstream` 仍是运行时事实源。
- `pkg/route`：纯路由决策包（native/local/convert、compat/strict priority、亲和、失败分类）；当前 `internal/router` 仍是热路径事实源。
- `pkg/session`：会话信号解析与 fingerprint，已用于 `internal/router` 的 sticky key。
- `pkg/secretmask`：凭据与个人数据（中国居民身份证号、手机号与有上下文的银行卡候选；Slack token 等厂商前缀；`entropy.go` 提供香农熵候选钩子）形状识别与保形假值遮蔽——Ragel 编译的 DFA（`rules.rl` 是唯一模式来源）、规则元数据表、离线校验器、上下文评分与可逆假值 vault；生成的 `rules_ragel.go` 已提交且不手工编辑。数字类形状共用一条粗规则 `digit_run`，由 `scan.go` 的 `digitClasses` 细分类；PEM 私钥块由 `pem.go` 从 DFA 命中的头行原生扩展到配对 footer（标签必须一致，反向引用无法用 DFA 表达），不新增 DFA 状态。vault 的 `real -> fake` 映射由 `internal/store` 的 bbolt 文件持久化（默认开启），启动默认加载全部、首次遇到未知真值时回查，因此假值跨重启与上下文压缩保持稳定；正数 `load_limit` 可限制启动内存并形成识别窗口。
- `pkg/contentguard`：仅报告的内容安全 DFA 族（`hidden.rl`/`markers.rl`/`links.rl`/`candidates.rl`/`base64.rl` → `*_ragel.go`，生成命令 `task generate:contentguard`），覆盖隐形/控制字符与 ASCII 走私、ANSI CSI/OSC、模型角色分隔符、部署 Canary（原生字面量）、危险 URL scheme/Markdown 图片、IPv4 内网/元数据分类与邮箱候选、Base64 解码复扫（深度 1 + 香农熵钩子）与无前缀高熵候选；规则全部 `ReportOnly`，提供 `detect.Scanner` 适配器与 `Rules/RulesForFamily` 目录，不写 Vault、不改写字节。
- `ent/schema` 与 `ent/postgres-migrations`：ent 表结构定义与 checked-in Postgres migration。
- `web/monitor-ui`：Monitor 前端源码（React + Vite 8，Tailwind v4 + Radix primitives，TanStack Query 管服务端状态，Playwright 与 `node --test` 测试）。样式令牌由 `src/styles/tokens.css`（生成的 OKLCH 调色板）提供，`vite build` 的产物写入 `internal/monitor/ui/dist`。

协议族与 provider 细节见 [协议与 Provider](./PROTOCOLS_AND_PROVIDERS.md)，路由与凭据规则见 [路由与凭据](./ROUTING_AND_CREDENTIALS.md)。

## 数据流

请求转发 → 录制 → 解析 → 索引 → 展示：

1. SDK、CLI 或应用把 LLM API 请求发到本地代理（如 `/v1/chat/completions`、`/v1/responses`、`/v1/messages`）。
2. proxy 归一化入口 endpoint，并按请求路径与上游配置识别协议族。
3. router 依据入口、模型、能力与 `responses_strategy` 选择 route target，并记录决策与候选；同一请求体的 `xir.ParseEnvelope` 结果按请求作用域缓存并复用：`/v1/responses` 的可用性探测、token 校验、路由选择、路由计划与录制模型的取值共享一次解析，`stream_options` 注入与别名改写产生的新请求体按新版本重新解析；`POST /api/routing/inspect` 通过 `router.Explain` 的 dry-run 复用同一套候选/健康/选择逻辑（不读写 sticky、不增加 inflight），因此 Inspector 与热路径不会给出不同答案。多 key 渠道在渠道内按进程内队列取第一把未额度冷却的 key；额度失败由供应商插件判定后把该 key 移到队尾并冷却，全部 key 冷却时直接返回 429 与 `Retry-After`。重试循环用固定的轮首候选预算，一轮内尝试池内全部就绪 key；轮末全冷却立即 429，否则有瞬时失败时按退避重试健康候选；`Transient` 瞬态预算按 `RetryAfter`/`ResetsAt` 重试而不冷却 key。本地 Responses 入口在进入 runtime/health-wait 前先做全冷却预检，内部 model call 同样在轮末全冷却时 429。
4. proxy 做少量透传型调整，例如为 OpenAI-compatible chat stream 注入 `stream_options.include_usage=true`。**凭据与个人数据遮蔽也在这一步、真正发包之前发生，且默认开启**：通过规则与置信度门限的值（API key、SSH/PEM 私钥块、身份证号、手机号等）被替换为等长保形假值后才发给上游，cassette 记录的仍是原始请求体，响应在写回 client 之前把假值换回真值（流式响应按跨 delta 重组）；两个方向各写 `secret.masked` / `secret.restored` 事件且不携带凭据字节。细节与边界见 [敏感凭据遮蔽](./SECRET_MASKING.md)。
5. 请求转发到上游，响应以流式或非流式返回 client。若某次 `/v1/responses` 请求被判定为原生直通，则该请求只会在「自己实现 Responses API」的目标里选择：只能靠本地 runtime 翻译的 Chat Completions 目标在这一请求上不可选（重试重新选择时同样不可选），否则原样转发会把 Responses 请求发给不实现该协议的上游。转发路径自己写响应体（不经 `httputil.ReverseProxy` 的拷贝），所以「流式响应逐次 flush」这条契约由它承担：流式（或长度未知）的响应每写一次就 flush 一次，否则小于服务端输出缓冲的写入会被攒着，client 在 handler 返回前收不到任何东西——连响应头都收不到，`stream: true` 就退化成「最后一个 token 之后一次性收到完整回答」，首字节时间等于总时长。
6. recorder 把原始 HTTP 请求/响应写入 `.http` cassette，并在 prelude 追加 meta 与 event；写 prelude 前，它只从请求头与 URL 识别客户端 harness（不读 body），把结论写入 meta 的 `client_harness*` 字段与一条 `harness.detected` 事件，再由索引列镜像到 `logs`。
7. `pkg/llm.ResponsePipeline` 从响应流中抽取 usage 与 `llm.*` timeline 事件；每条 SSE `data:` 帧只做一次 JSON 解码同时得到 usage 与事件，`minimal_cassette` 模式只抽 usage、不构建事件。
8. application DB 写入 trace、路由、usage、session、upstream 等索引字段；生产部署使用 Postgres。响应体由每次录制的有界 `recorder.AsyncBodyWriter`（64 块 / 1 MiB，满时对写入背压，不静默丢）在专用 goroutine 中顺序写入 cassette；请求头/响应头/请求体及合成小响应仍同步写以保持 fail-closed 与头先于体的顺序。请求路径把完成的录制投入有界后台 finalize 队列（`internal/recorder/finalize_queue.go`：2 个 worker、深度 256），worker 在补 prelude/写 `logs`/写 `parse_jobs` 前先等待 body writer 排空；队列满时回退到请求内联完成，进程正常关闭时排空队列。body 写失败会按容量/普通写失败清理半成品，不索引截断 cassette。账本提交后由 `jobqueue.Dispatcher` 发布 `cassette.recorded.fresh`/`backfill` 事件；发布失败或由 CLI/import 写入的 `queued` 行由 `RunRelay` 补发。同一收尾步骤若发生了凭据遮蔽，`logs` 行与 `credential_mask_audit_pending` 待办行在同一事务提交；配置了事件总线时发布 `mask.audit` 事件，消费组 `mask-audit-writers` 在一个事务里结算 `credential_mask_audits` 与 `credential_masked` 系统事件并删除待办行（发布失败或无总线时回退录制进程内的遮蔽审计旁路队列）；事件链路未送达时由 `serve` 的待办 worker 扫描待办表补写。本地 Responses 的 `execution_events`/`tool_call_audits` 在请求内缓冲、按小批量或请求结束用单事务批量写入（`internal/responses/audit/batch.go`），错误/取消路径与正常路径同样冲刷。
9. `jobqueue.Runner` 的三个消费车道：`cassette.recorded.fresh`、`cassette.recorded.backfill` 两个事件订阅组（group `parse-workers`）均唤起 `observeworker.Parser.HandleTrace`，`analysis` 任务消息唤起 `reanalysis.Worker.HandleJob`（同步执行的重分析在请求内联运行）；它们从 raw cassette 解析 Observation IR、findings、资源索引或分析结果，并把状态写回各自账本。`BackfillPlanner` 按 30 秒常量间隔向 `parse_jobs` 写入历史回填候选（业务调度，不消费消息）。
10. Monitor 与 MCP 从 application DB 查询列表/聚合，从 cassette 读取详情。
11. Monitor 的会话轨迹导出用 `internal/trajectory` 从该会话的客户端可见 cassette 重建 ATIF-v1.8 JSONL（不调用模型、不修改 cassette）。
12. 单元测试通过 `pkg/replay.Transport` 从 cassette 回放响应。

Timeline 事件（如 `llm.output_text.delta`、`llm.reasoning.delta`、`llm.tool_call`、`llm.usage`、`routing.selection`、`routing.filtered`、`routing.retry_candidate`、`routing.failure`）写入 cassette prelude，并被 Monitor/MCP 用于 trace 详情、路由排障和失败聚类。同一份 OpenAI 兼容字节有三个读取端（记录端 `pkg/llm` 的 pipeline、replay/解析端 `pkg/llm` 的 stream 解析、Monitor trace 视图 `internal/monitor`），它们与观测解析端 `pkg/observe` 一样都把 reasoning 字段的两种拼写 `delta.reasoning_content`（DeepSeek/vLLM）与 `delta.reasoning`（OpenRouter）折叠为「先 reasoning_content，后 reasoning」；只认其中一种会让 cassette 事件、解析结果与观测 IR 对同一份字节给出不同答案。Gemini/Vertex 的 `Part` 同理：`thought: true` 是 reasoning，`functionCall` 是一次完整工具调用（参数是对象），其余 `text` 才是输出文本；三端都按这个规则分类。

## 协议边界

协议转换默认开启（`router.selection.protocol_conversion: true`），默认引擎为 XIR，原生候选始终优先；仅当没有可选原生候选时，对非流式 chat/messages/gemini 请求兜底转换。`/v1/responses` 不走转发转换，可原生直通或由本地运行时处理；流式转换不支持。具体能力与限制见 [协议转换](./PROTOCOL_CONVERSION.md)。

- `pkg/llm`/`pkg/observe` 用于归一化摘要与观测；协议转换使用 `pkg/xir/convert`，`pkg/protocolconvert` 保留共享的协议词汇、`PlanForRequest` 与转换告警类型（路由、解释与网关共用），旧的 legacy 转换引擎不再可选。

- proxy 无条件接受 `/v1/chat/completions`、`/v1/responses`、`/v1/messages`。

`/v1/responses` 是唯一例外，按请求在 native 与本地 runtime 之间二选一：

- native：匹配到支持 Responses 的上游时直接透传。
- 本地 runtime：把请求编排为一次内部上游 `/v1/chat/completions` 调用（`responses_server` 执行模式）。该模式始终可用且没有配置开关；旧的 `responses_server.enabled` 与 `TRAJECTA_RESPONSES_ENABLED` 已移除。本地 runtime 延迟构建，构建失败只影响触发该次构建的请求，不阻塞启动。
- 策略存于 application DB 的 `app_settings` 键 `routing.settings`，经 `GET`/`PATCH /api/settings/routing` 读写，不是 YAML 键；取值为 `auto`、`prefer_native`、`prefer_local_server`、`native_only`、`local_server_only`。代理启动时读取一次并安装进程内原子快照（读取失败、缺失或非法值回落 `auto`），热路径只读快照；`PATCH` 事务提交成功后刷新快照，单实例不需要分布式缓存。
- native 与 local 的选择按模型解析而非按渠道：`channel_models.supports_responses` / `supports_chat_completions`（Monitor UI 可编辑）覆盖渠道级 `api_type`/`capabilities`，未声明值的模型回落到渠道级行为；数据库侧对应 `channel_models.supports_*`。

本地 Responses 运行时的编排、审计与 hosted tools 细节见 [Responses 运行时](./RESPONSES_RUNTIME.md)。

## 录制格式

新录制只写 `LLM_PROXY_V3`：

1. 以 `# trajecta/v3` 开头的短 prelude；
2. 一行 `# meta: {...}` JSON；
3. 零或多行 `# event: {...}` JSON；
4. 一个空行；
5. 原始 HTTP 请求字节；
6. 一个分隔换行；
7. 原始 HTTP 响应字节。

单行 SSE 帧的上限由 `recordfile.MaxStreamLineBytes`（4 MiB）统一：录制端一直按这个界限接收，读取端（`pkg/llm` 的 stream 解析、`pkg/observe`、Monitor 的三个 stream parser、runtime 的 `chatclient`）都不得低于它，凡是手里已有完整 body 的读取端按 body 长度放宽。录制端接受的帧必须能被读取端完整读出——上限偏小的一侧会静默丢帧（`bufio.Scanner` 返回 `ErrTooLong`，而这些解析不检查 `scanner.Err()`），表现为 cassette 完整、但 Monitor 与派生元数据里的内容和 usage 缺失。

读取端继续支持 legacy `LLM_PROXY_V2`（固定 2KB JSON header block），并把改名前的 prelude magic `# llm-tracelab/v3` 同样识别为 V3；写入端只产出 `# trajecta/v3`。`LLM_PROXY_V3` 这个 meta header `version` 值是稳定的格式标识，刻意不随项目改名。cassette 保持人类可读；修改格式时先改 `pkg/recordfile`，再同步 recorder、monitor、replay。

容量与保留是显式运维配置，不是隐式截断：`trace.response_body_limit_bytes`（0 = 不限）超限时**拒绝该次录制并写 `system_events`**，删除半成品文件，不写半截 cassette；`trace.min_free_bytes`（0 = 不检查）由 recorder 按 `Recorder` 缓存 statfs 结果（5s），维护 `normal`/`near`/`hard`/`recovering` 状态，只在状态跳变或 5 分钟告警窗口到期时写 `category=capacity` 的 `system_events`；余量低于硬底线或读不到余量时 fail-closed 停止录制，读不到余量仍告警并返回 `free_space_unknown`。预检查通过后的写入失败（prepare、finalize 重写，以及本地 Responses entry 的 `writeHeader`/`writeBody`、透传响应 separator/header/body、synthetic `count_tokens`/model-info、selection-failure/limit-rejection 辅助直写和内部 model call 响应写入）用 `errors.Is` 识别 `syscall.ENOSPC`/`EDQUOT`（Windows 等价 `ERROR_DISK_FULL`/`ERROR_HANDLE_DISK_FULL`），归类为 `write_no_space` 容量事件（带可得的 trace、路径与原因，不含录制正文；trace 索引前失败通常没有 trace，按指纹合并），关闭并删除半成品文件，**绝不留下截断/半截 cassette**；prepare/finalize 的错误向上返回。各响应写失败路径（no-space 或 EIO/EROFS 等非容量错误）都会清空录制句柄、不再提交/索引半截 cassette；no-space 只写 `capacity` 事件，非容量写失败或删除失败另记日志并写 `recording_write_failed` 系统事件，事件路径/原因按 `redaction.MetadataText` 脱敏。客户端已收到或正在接收的响应保持原样（透传、entry `writeBody` 与辅助失败行；entry `writeBody` 继续置内存 `Meta.Error` 并清空句柄）；内部 model call 响应写失败是 fail-closed 例外：使该 model call 失败，经 `runtime.RecordingWriteError` 向客户端返回稳定 500 `internal_error`/通用文案（流式已写出事件后以同码/同文案 `response.failed` 收尾），不暴露路径或 errno，脱敏明细只留在 `Meta.Error`、审计与系统事件。容量事件是容量类失败的单一 owner：录制准备/完成失败生命周期事件（`recording_*_failed`）对 `errors.As` 判定为容量类的错误过滤、不重复写；同一状态在节流窗口内不新增 capacity 事件，但 `hard`/`unknown` 仍让每次录制检查 fail-closed。客户端断开或上游读错误不删除合法前缀 cassette，按既有 `Meta.Error` 语义保留索引。`trace.retention_days`（0 = 永久保留）只作为手动命令 `trajecta db cleanup retention` 的默认窗口，不会触发自动删除；容量压力事件也提示运维在确认后手动执行该命令。该命令默认 dry-run，`--apply` 才按 `logs.recorded_at` 分批复用 request-cleanup 级联删除 `logs`、派生表、`upstream_exchanges` 与会话 summary，并只删除 `output_dir` 下扩展名为 `.http` 的 cassette（每批先删除该批 cassette，再提交该批数据库行；文件删除失败或中断时保留该批数据库行，重跑可收尾）。重要数据资产（cassette、`logs` 及其派生行）不得由定时任务、启动钩子或容量检查自动删除；容量压力只告警并拒绝录制，不删除任何已有 cassette。三个键的默认值都保持历史行为（无限制）。

`trace.minimal_cassette` 是最小 prelude 模式；仓库跟踪的 `config/config.yaml` 默认开启，未写该键的旧配置保持完整 prelude：meta 只保留 `version`/`layout`/identity/endpoint/model/time/status 等解析所需字段，不写 event；routing/harness/usage 仍由 recorder 的完整 `LogInfo.Header` 写入 DB。minimal 模式下代理把 `route_target_id`/`channel_id`/`credential_id`/`sticky_*` 等索引字段直接写入 `LogInfo.Header`（与完整 prelude 从事件回填的结果一致），并跳过会被丢弃的 routing/遮蔽/转换/harness/outcome 事件构造；SSE 只抽 usage。默认 false，保留现有完整 prelude。

## 存储边界

raw `.http` cassette 是事实源：

- replay 事实源；
- raw protocol 详情源；
- Observation IR / findings / 资源索引 / usage repair 的重建来源。

Monitor 的 trace 读路径统一通过 `internal/infra/cassette.Source`：打开时只读 prelude，按 layout 分段流式读取请求/响应区段，不再有按文件大小拒绝或切换响应形状的分支。`detail`、`raw`、`xir`、`observation` 以分块 JSON 写出，`download` 直接流式返回文件；`observation` 还支持 `view=flat|nodes|trees` 与 `compact=1`，供前端按标签只取扁平节点或两棵树，并在扁平视图中去掉重复的父节点文本和大文本节点的 raw（完整性由请求/响应树保留）。`serve` 启动时以 `trace.output_dir` 调用 `cassette.Configure`，Source 拒绝目录外路径。

application DB 是结构化查询源：

- trace/session/upstream/model/channel 的列表、聚合、过滤与分页；trace 的客户端 harness 分类（`logs.client_harness*`）是 cassette `harness.detected` 事件的索引投影，用于列表标签与 `?harness=` 过滤，不回填历史 cassette；
- auth user/token、channel/model 配置（主 API key 在 `channel_configs`，额外 API key 在 `channel_credentials`）、system events、analysis jobs、Observation 摘要（`trace_observations`，节点树不落库）、findings、资源索引（`resources` / `trace_resources`）、项目归属索引（`trace_projects` / `session_projects`，同样由 cassette 重解析重建）、整会话读模型的持久待刷新记录（`derived_refresh_pending`，与业务写入同事务提交，可安全重放）、eval；
- Responses semantic state（`responses`、`response_items`）与 Responses audit（`request_audits`、`execution_events`、`upstream_exchanges`、`tool_call_audits`）；
- 凭据与个人数据遮蔽审计（`credential_mask_audits` + `credential_mask_audit_pending`）：每个被替换的值一行，存真值与保形假值（按 `SecretStorageMode()` 加密并逐行记 `storage_mode`），`(trace_id, event_index)` 唯一。**只有真正执行改写的那次请求能写它**——假值由进程内 vault 生成，cassette 只记录原始请求体，回填路径不读映射文件，所以后台重建索引仍然会跳过；cassette prelude 的 `secret.masked` 事件因此仍然只带规则与偏移，凭据字节不进入 prelude、trace 索引与导出（见 [凭据遮蔽](./SECRET_MASKING.md)）。录制收尾把 `logs` trace 索引与 `credential_mask_audit_pending` 待办行（真/假值同样按 `SecretStorageMode()` 密封，元数据明文，`attempts`/`next_attempt_at`/`last_error` 记录重试）写入同一数据库事务；终表 `credential_mask_audits` 与 `credential_masked` 系统事件由事件消费者或待办 worker 通过 `ApplyCredentialMaskAuditRecords` 在单事务里批量 upsert 并删除已结算待办行。配置了消息后端时录制收尾发布 `mask.audit` 持久事件，`serve` 的 `mask-audit-writers` 消费组是低延迟路径；事件丢失、超过 7 天保留期或达到 `MaxDeliver` 时，`serve` 启动的 `RunMaskAuditPendingWorker`（2 秒间隔、每批 64 行、每轮最多 8 批）补写；发布失败或无事件总线时回退录制收尾的独立旁路队列。重复结算（待办行已删除且终表行已存在）整条跳过，不重复累加 `occurrence_count`；失败批次保留待办行并按 2 秒到 5 分钟指数退避重试。`serve` 启动时只运行一次 `ReconcileCredentialMaskEvents`（不再每 5 分钟重扫），只为已有审计行补缺失的事件；待办行恢复由待办 worker 负责。系统事件仍按规则一行，`trace_id` 只保留最近一次；按 trace 读取时由 `credential_mask_audits` 的 `trace_id` 索引派生 occurrence，不按 trace 复制事件行。`credential_masked` 的读/解决/忽略按 `(trace_id, rule)` 存在 `credential_mask_event_states`（只写非默认状态，没有行即 `unread`），因此一条 trace 的操作不影响其他 trace；事件行的 `status`/时间只是最近一次 occurrence 的缓存，写路径在 upsert 和最近一次操作后同步。API 的 trace 范围用 query：`/api/events?trace_id=`、`/api/events/<id>?trace_id=`、`/api/events/<id>/read|resolve|ignore?trace_id=`；`trace_id` 必须是完整 UUID。`serve` 启动时用两个 `app_settings` 标记一次性修复旧版本留下的永久忽略，并把旧规则级状态迁到最近一次 occurrence；更早的 occurrence 按未读处理，其他事件来源的 `ignored` 语义不变。
- 管理操作审计（`operation_audit_logs`，#120）：append-only 的管理操作证据表，记录 `occurred_at`、`source`（`monitor`/`cli`/`mcp`/`system`）、`actor_user_id`/`actor_username`/`actor_role`、`actor_token_id`/`actor_token_prefix`、`action`、`target_type`/`target_id`/`target_label`、`outcome`（`success`/`failure`/`denied`）、`error_code`、`http_method`、归一化 `route_pattern`、`request_id`、`client_ip`、`user_agent`、白名单 `change_summary_json` 与 `created_at`；索引覆盖时间、操作者、动作、目标、结果与来源。它**不复用** `system_events`（按 fingerprint upsert、可读/忽略/解决的通知中心），也不是 LLM 流量审计（`request_audits`/`execution_events`/`credential_mask_audits`/`trace_findings`）。行内绝不保存密码、密码哈希、完整 token、API key、凭据、请求/响应体、原始 request path/query 或任意错误文本；只保存归一化路由模板 `route_pattern` 与从匹配路径解码并截断的 `target_id`/`target_label`，query 仅用于过滤且不写回。`change_summary_json` 只接受 `internal/opaudit` 的白名单字段（网络代理只存是否配置的布尔值，渠道只存白名单字段与是否轮换了凭据，个人 Token 只记 id/名称/scope/12 字符展示 prefix，其余操作只存安全计数/布尔/标识）。普通管理 API 没有修改或删除审计行的入口；**append-only 是应用层约定**：store 暴露 `InsertOperationAudit`/`ListOperationAudits` 与仅用于显式清理的 `CountOperationAuditsBefore`/`DeleteOperationAuditsBefore`，ent 生成器仍会生成 `OperationAuditLog.Update/Delete` builder，数据库没有 trigger/约束，由 `internal/store` 的 `TestOperationAuditRemainsAppendOnlyInProductionCode` 守卫（扫描 `internal/store` 中触及审计表/类型的文件，除上述方法与只建表的 SQLite schema 升级 hook 外不允许新增 `*Store` 方法；`DeleteOperationAuditsBefore` 只允许在 `internal/cli/db_cleanup.go` 的 `db cleanup operation-audits --apply` 调用）。`operation_audit_logs` 随 `trajecta export`/`import` 整表迁移（不受 `--since`/`--until` 时间窗影响；导入按 `id` 只追加缺失行，已有行不更新、不删除），`change_summary_json` 原样传递、不做密钥解密或重加密。显式清理只由 `trajecta db cleanup operation-audits --before|--days [--apply]` 触发（默认 dry-run，`serve` 不调度、配置本身不删除），清理本身追加一条 `db.cleanup.operation_audits` 行。
  - **写入路径**：Monitor 的路由挂在内层 `http.ServeMux` 外的一层审计中间件上——中间件在建立审计状态前先对审计前缀拒绝**结构性**非规范写路径，然后生成 `X-Request-Id`/`request_id`、按注册路由把具体路径归一化、从 `monitorAuthRequired` 写入的共享请求状态取已验证 actor，并对未显式记录的同范围写请求在响应后补写行；仅 2xx 记为 `success`，400/404/409/5xx 为 `failure`、401/403 为 `denied`（稳定 `error_code` 由状态码映射），3xx 不记成功，handler panic 也由中间件记 `internal_error` 后继续向上抛出；GET/HEAD/OPTIONS 不产生审计行。一期配置写入（渠道/模型/模型别名/插件开关/分析队列/路由/网络代理/速率告警/`function-executors` 持久化/渠道探测与初始标记/渠道额外 API Key 增删改与排序）与 120b 的 `provider-probe/report/apply`、`provider-model-detect` 在各自 `ConfigurationTransaction` 内**提交前**插入成功行（回滚一起丢弃，提交后才 `MarkHandled`）；其余 Monitor 写入（secret mapping/suppression、project aliases、backfill、reparse/repair-usage/reanalyze、batch reanalyze）由中间件在响应后按 2xx/错误补写（非事务，成功/失败与业务结果之间的短窗口）。`POST /api/responses/function-executors` 的 `validate_only=true` dry-run 不写审计行；读请求与只读探测/沙箱路由不写行。auth store 的用户/Token 写入通过 `auth.Store.SetAuditSink` 的 hook 记录（Monitor 请求沿用同一请求状态，CLI 使用 `source=cli` 与 OS 用户 `actor_user_id=0`、`actor_username` 取操作系统用户）；登录签发的 `monitor-login` 会话 token 不记为 `auth.token.create`。auth store 使用独立连接，审计行在 auth 写返回后由 recorder 的短写落库（`AuthSink`），不能与 auth 写入同事务；CLI 的 auth 命令另开应用库写入，同样是写后短写（非原子窗口：auth 写成功而审计短写失败时业务变更保留并只记 warning）。MCP 写工具（`reanalyze_trace`/`reanalyze_session`）在工具内直接追加 `source=mcp` 行（非事务、失败只记 warning），`actor_*` 取已验证 API-token 主体（含 `actor_token_id` 与展示 prefix，查不到时 prefix 留空），`RequestMetaMiddleware` 传 `request_id`/方法/配置的 MCP 路由模板/客户端 IP/user agent；MCP 查询工具 `query_operation_audits` 与 Monitor 的 `GET /api/operation-audits` 共用同一 admin 查询语义。CLI 运维/分析/布局写命令在操作完成后用独立连接追加 `source=cli` 行（非原子窗口，失败只记 warning、不改变退出码/结果）。**结构性非规范写路径**：Monitor 的部分前缀路由（`/api/channels/`、`/api/model-aliases/`、`/api/plugins/`、`/api/detector-plugins/`、`/api/auth/tokens/`、`/api/traces/`、`/api/sessions/`、`/api/analysis/`、`/api/provider-probe/` 等）由 handler 对 `pathClean(r.URL.Path)` 再分发；中间件同时按 escaped path 和 decoded `pathClean(r.URL.Path)` 分类路由。仅在请求落在审计前缀上时，写方法遇到**会改变段结构**的路径——编码 `/`、解码后 `.`/`..` 或空段、尾斜杠、控制字符/反斜杠——即 404 拒绝，不进入路由/鉴权、不写回、不建审计状态也不记行；同一判定也装在会 `pathClean` 再分发的审计前缀 handler 与 probe 判定中兜底。字面 `//`、`.`、`..` 由外层 `http.ServeMux` 提前 307 归一，未跟随重定向的请求无写回、无审计行。无害百分号编码（`%3A`、`%20`、静态路由词编码等）不改变段结构，分类器与 handler 同样只解码一次，照常写回并记正确 action/target；`/api/channels/{id}/models/{model}` 的 `{model}` 单段允许编码 `/`（如 `vip%2Fdeepseek-v4-pro`），但拒绝点/空段、反斜杠/控制字符和尾斜杠。`POST /api/sessions/{id}/reanalyze` 现已纳入审计：编码 session ID 照常解码执行并审计，尾斜杠按结构性非规范路径 404 且不产生 job/审计行；非审计路由 `POST /api/models/{model}/spec-lookup`（模型名含编码 `/`/`:`）保持既有行为。
  - **覆盖与未覆盖（#120 当前）**：一期覆盖用户与个人 Token、渠道/渠道模型/模型别名、渠道与检测插件开关、路由/网络代理/分析队列/速率告警设置、渠道探测/初始标记、渠道额外 API Key 增删改与排序，以及 `POST /api/responses/function-executors`（`validate_only=false`）；120b 补齐 Monitor 的 secret mapping 删除、secret suppression 增删、project aliases 增删、resources/projects backfill、batch 与单条 trace/session reparse/repair-usage/reanalyze、`provider-probe/report/apply`、`provider-model-detect`；CLI 的 `export`（始终）、`import --apply`、`db cleanup requests|retention --apply`、`db cleanup operation-audits --apply`（清理本身也记审计行）、`db migrate up|optimize-indexes`（实际应用时）、`db secret rotate`、`db secret-mapping delete|prune|compact --apply`、全部 `analyze` 写命令、`layout apply`/`layout sanitize-paths`（实际应用时）与 `provider probe-apply`；MCP 的 `reanalyze_trace`/`reanalyze_session` 写工具记 `source=mcp`。同范围 Monitor 写请求的未授权（401）、越权（403）、校验失败、冲突/不存在、服务端失败与 panic 尝试仍由外层中间件记录 `denied`/`failure`；仅 2xx 记 `success`，3xx 不记成功，GET/HEAD 等读请求不产生审计行。**明确未覆盖、不产生审计行**：`POST /api/analysis/jobs/{id}/cancel`、`POST /api/events/read-all`、`POST /api/events/{id}/read|resolve|ignore`、登录签发的会话 token、`function-executors` 的 `validate_only=true` dry-run、只读探测/测试/沙箱路由（`provider-probe`、`provider-probe/report`、`provider-model-test`、`detector-plugins/secretmask/test`）、只读 CLI 命令与 dry-run、`db summary rebuild sessions`，以及历史一次性迁移工具 `upgrade`/`cassettes reconcile|rewrite|archive`（不属于 #120 列明管理操作；仍按 `--apply` dry-run 语义运行）。
  - **查询**：`GET /api/operation-audits` 仅 admin，支持 `since`/`until`（RFC3339 或 UTC 日期，`until` 按日期给到时日终）、`actor`（用户名或数字 user id）、`action`、`target_type`、`target_id`、`outcome`、`source`、`q`（只搜索动作、操作者、目标、route pattern、错误码、request id、client ip 等安全列，不搜索摘要）与 `limit`（默认 50、上限 200）、`cursor` keyset 翻页；除 GET/HEAD 外的请求返回 405。按 `occurred_at DESC, id DESC` 返回 `items`/`total`/`limit`/`next_cursor`/`has_more`，响应中的 `change_summary` 是解析后的对象。查询参数只用于过滤，不写回审计行。CLI 通过 `trajecta audit operation-audits`（别名 `operations` / `op-audits`）离线读取同一过滤/分页字段并以标准 envelope 输出；MCP 通过 admin-only `query_operation_audits` 工具复用同一 Monitor 路由；Monitor 系统页新增「操作审计」标签（`/system?tab=operation-audits`）只读渲染安全字段并支持游标「加载更多」。查询本身只读、不写审计行。`q` 对多个安全列做前后通配 `LIKE` 并每页执行 `COUNT(*)`，仍是全表扫描，应优先用 `since`/`until`/`action`/`outcome` 过滤；显式清理使用 `trajecta db cleanup operation-audits --before|--days [--apply]`（默认 dry-run，不自动运行）。
- 凭据遮蔽映射（`{{output_dir}}/secret_mask_mappings.db`）：bbolt 文件，按真值去重只保存 `real -> fake`，启动时默认加载全部且不淘汰（`secret_masking.mapping_store.load_limit: 0`；正数只加载最新 N 条，超过余量后淘汰最旧），新映射异步批量写入。它是 Vault 的恢复索引而不是审计表：没有 trace、偏移与命中次数，删掉只影响后续重启能否复用旧假值。同一 `output_dir` 只能被一个进程打开（bbolt 排他锁），并且用 `trace_index.secret` 加密、用同一把密钥做去重索引的 HMAC。

异步消息：`parse_jobs`/`analysis_jobs` 仍在应用数据库，消息层只承载唤醒 worker 的任务与表示事实的事件，另有不持久的前端刷新通知。默认 `queue.backend: nats`、`queue.mode: embedded` 在 `serve` 进程内启动 nats-server（不监听 TCP，JetStream 文件存储默认 `{{trace.output_dir}}/queue`）；`external` 连接配置的 NATS；`queue.backend: memory` 全部在进程内、不持久。解析走 `cassette.recorded.fresh`/`backfill` 事件流（`Limits` 策略、7 天保留、按消费组 fan-out），重分析走 `analysis` 任务队列（`WorkQueue`），`mask.audit` 事件是遮蔽审计的低延迟触发、其正确性由与 trace 索引同事务的 `credential_mask_audit_pending` 与待办 worker 兜底，`traffic`/`events` 通知经 Core NATS/内存与 Monitor WebSocket hub 桥接。当前仅支持单实例，无 DB claim/lease/reclaim/heartbeat，无 HA；配置、消息流程与恢复边界见 [异步消息与任务队列](./NATS_QUEUE.md)，状态迁移见 [隐式状态机清单](./STATE_MACHINES.md)。

生产必须使用 Postgres，checked-in migrations 位于 `ent/postgres-migrations`（`db migrate up`）。未配置 `database.driver` 时驱动为 Postgres（缺 DSN 直接报错，不会新建本地文件）；SQLite 必须显式选择，用于本地/开发/测试，默认文件为 `{{output_dir}}/trajecta.sqlite3`，其 schema 在启动时应用而非版本化迁移。列表页不得依赖扫描文件系统；replay 不得依赖 SQLite 或网络。`logs` 渠道用量读取的渠道键是 `channelUsageKeySQL = (COALESCE(NULLIF(channel_id, ''), selected_upstream_id))`，Postgres 迁移 `20261230100000_add_log_channel_usage_index` 与 SQLite post-column 升级创建匹配表达式索引 `tracelog_channel_usage_key_recorded_at`；默认迁移后 `logs` 索引基线为 Postgres 9 条、SQLite 11 条（`docs/POSTGRES_OPERATIONS.md` 为准）。Postgres 必需表检查包含 `session_summaries`、`channel_credentials`、`derived_refresh_pending` 与 `credential_mask_audit_pending`；`initSchema` 的 Postgres 分支以 `ensureChannelCredentialsSchema`、`ensureDerivedRefreshSchema`、`ensureCredentialMaskAuditPendingSchema` 建表与索引，SQLite 启动 schema 同样创建后两张表。

会话汇总（`session_summaries`）与会话项目归属（`session_projects`）是仍由写入路径增量维护的两个整会话派生读模型。业务写入（`logs` 索引、用量更新、观测/项目事实）在**同一数据库事务**里向 `derived_refresh_pending` upsert `(kind, session_id)` 待刷新记录（含 `revision`/`attempts`/`next_attempt_at`/`last_error`），自己不整会话聚合；标记随事务提交，崩溃/重启不会丢失。`serve` 通过 `Store.StartDerivedRefresh()` 让后台 worker 批量消费：同一批按 session 合并，同一 session 一次批处理中每种 kind 只重建一次，失败保留标记并退避重试（更新按捕获的 `revision` 条件执行，避免旧重建覆盖新写入或丢掉新标记），单实例用进程内锁与待刷新行锁串行化，不引入分布式 claim/lease。未启动 worker 的调用方（测试、无服务器 CLI）保持同步语义：读取 `session_summaries`/`session_projects` 的入口先 drain 待刷新表，读后一致；`serve` 启用 worker 后读路径不等待重建，读取端最多观察到亚秒级滞后。`Store.Close()` 先停 worker 再同步 drain；失败标记留在表里供下一次启动/读取重试。`derived_refresh_pending` 由 Postgres 迁移 `20261230120000_add_derived_refresh_pending` 与 SQLite 启动 schema 创建。

派生数据的当前边界：语义节点树（原 `semantic_nodes`）不再落库，trace 详情按需从 cassette 重解析；Overview 直接聚合 `logs`，不再维护 `overview_metric_buckets` / `overview_metric_bucket_members`；per-request 路由事实（`route_target_id`、`channel_id`、`credential_id`、`sticky_status`、`sticky_previous_upstream_id`）是 `logs` 上的列，Overview/路由分析直接 `GROUP BY` 这些列。这三张旧表里，`overview_metric_buckets` / `overview_metric_bucket_members` 已由 Postgres 迁移 `20261009120000_drop_overview_metric_tables` 正式 DROP（SQLite 启动 schema 同样不再创建）；`semantic_nodes` 已由 Postgres 迁移 `20261111000000_drop_semantic_nodes` 正式 DROP（SQLite 启动 schema 同样不再创建）：新库不会建表，旧库升级时数据随表删除，down 迁移只重建空表、不恢复数据（见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)）。

Monitor 的会话轨迹导出在 `{{output_dir}}/trajectory-cache/` 维护一个有界磁盘缓存：键为 `(session_id, last_trace_id, trace_count, limit)`，条目以临时文件加 rename 原子写入，最多保留 512 条 / 512 MiB。它是纯派生数据，任何时候都可以删除并按下述 cassette 重建；`?full=1` 与 `?stream=1` 不读写该缓存。

部署与迁移细节见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)，Postgres 长期运行优化见 [Postgres 运维](./POSTGRES_OPERATIONS.md)。

## 并发与一致性

所有管理写入（渠道、模型、别名、provider setup 与 probe apply）共用一个 `store.ConfigurationTransaction`；渠道探测与 provider probe apply 的网络 I/O 在事务外执行，只有结果写回进入短事务。渠道探测写回前以快照的 `updated_at` 做 fence（探测期间被修改返回 409、被删除返回 404，不写回），provider probe apply 携带探测时的渠道版本并跳过期间被修改的渠道（`skipped_reason`）：

- 持进程级配置锁，按 `configMu` -> `upstreamMu` -> `reloadMu` -> `router.mu` 的顺序取锁，并使用单个 SQL 事务。
- 回调必须显式 commit，其它退出路径回滚。
- 只有 commit 成功后才发布新路由快照，运行中的快照绝不描述数据库拒绝的配置。
- 事务内不得再开事务（会返回 `store.ErrNestedTransaction`），也不得新增 `reloadMu` -> `upstreamMu` 的反向获取。

`ConfigurationTransaction` 串行化管理配置写入：全程持有进程级配置锁、upstream 写锁与单个 SQL 事务，提交成功后才发布路由快照。router 不再写 `upstream_targets` / `upstream_models`（旧运行时快照与兼容投影，已由迁移 `20261231235900_drop_retired_schema` 移除），刷新结果只更新内存快照，因此一次配置提交之后不会再被后台刷新用旧数据覆盖。

管理操作审计与配置写入的事务边界：一期配置写入（渠道/模型/别名/插件/分析队列/路由/网络代理/速率告警/`function-executors` 持久化/渠道探测与初始标记/渠道额外 API Key 增删改与排序）与 120b 的 `provider-probe/report/apply`、`provider-model-detect` 在各自的 `ConfigurationTransaction` 提交前插入成功审计行，因此业务提交必然带着审计行、业务回滚必然丢弃该行；只有事务成功返回后请求才被标记为已审计，失败/拒绝由外层中间件的短写补记录失败/拒绝行。`function-executors` 的运行时 registry 更新与路由/网络代理的运行期发布在提交后、`MarkHandled` 之后（成功审计记录的是已提交的配置事实）。120b 的非事务写入——Monitor 的 secret mapping/suppression（bbolt）、project aliases、backfill、reparse/repair-usage/reanalyze、batch reanalyze——由外层中间件在响应后按 2xx/错误补写成功/失败行；MCP 写工具在工具内追加 `source=mcp` 行；CLI 运维/迁移/分析/布局写命令在操作完成后用独立连接追加 `source=cli` 行。这些路径与业务变更之间存在“业务成功、审计短写失败”的非原子窗口：业务结果保留并记录 warning（不返回成功假象），CLI 也不因审计写失败改变结果/退出码；auth store 的独立连接同样如此；统一事务属于后续工作。`change_summary_json` 白名单含 `credential_id`/`credential_name`/`credential_order`/`key_replaced`/`position`；`credential_order` 保留请求顺序，其他列表排序并截断最多 50 项。

并发正确性还依赖几组没有集中声明的状态机：路由健康/熔断与 probation 名额（`Target.tryStart` 在同一次加锁内重验并占用名额）、sticky 绑定、多 key 渠道的凭据队列与额度冷却、限流器、解析/分析任务账本与事件/任务投递（账本 `attempts` 是解析重试计数和所有完成/失败/释放写入的 CAS 令牌；解析由 `cassette.recorded` 持久事件驱动、重分析由 `analysis` 任务消息驱动，`queued` 行由补发器重发；进程内 `keyedMutex`/`jobLocks` 只串行化单实例的同一 trace/任务，跨实例单飞不受支持）、历史回填游标、流式还原链、配置发布、渠道探测、TLS 与登录限流。完整的状态、事件、不变式与残余风险见 [隐式状态机清单](./STATE_MACHINES.md)；其中崩溃/重投与消息交错部分另有 TLA+ 模型（`formal/`，从仓库根执行 `./formal/run.sh`）。修改这些状态转换时应先改模型与清单，再改代码。配置写回的容错 reload 在某个额外 key 不可解密时跳过坏 key 并告警；`MarkCredentialQuotaExhaustedForTarget` 只对仍持有相同 key 材料的 target 生效，旧请求的额度结果不会冷却 reload 后的新 key。

渠道配置只来自应用数据库：YAML 的 `upstream` / `upstreams` 已移除，`config.Load` 遇到这两个键会报错并提示在 Monitor 配置。`GET /api/settings/channels` 返回 `channel.Service.HasConfiguration()`：`channels.initialized` 标记为真，或 DB 中已存在任意渠道行，都报告 `{"initialized": true}`；`DELETE /api/settings/channels` 只清除标记，不再触发任何重新导入。不存在 YAML 只读模式，Monitor 的渠道/模型/别名写操作始终走 `ConfigurationTransaction`。

## 信任边界与威胁模型

Trajecta 是 local-first 单操作员系统，不是多租户 relay。安全目标是保护**访问面**，而不是改写事实源：cassette 必须保留原始 HTTP 交换（含凭据与用户内容），因此“落盘明文”是设计约束而非漏洞；真正的风险是谁能读到它、它如何被传输，以及哪些输入可以写入或覆盖它。

### 资产

| 资产 | 位置 | 说明 |
|---|---|---|
| cassette（原始请求/响应） | `trace.output_dir` | 事实源；trace 目录 `0700`、cassette `0600`，启动时对组/其他用户可读的输出根目录告警；备份与共享盘是最大泄露面 |
| 本地密钥环 | `{{output_dir}}/trace_index.keys.json`（权威，含退役 key）与 `trace_index.secret`（活动兼容 key） | 渠道凭据、遮蔽映射与凭据遮蔽审计行的本地加密密钥；`0600`，轮换时旧 key 保留 |
| 渠道凭据与敏感 header | 应用数据库（主 key 在 `channel_configs`，额外 key 在 `channel_credentials`） | `tlsec:v2:<key-id>:` 信封、AES-GCM 加密；API key 与额外 key 不回显，只返回脱敏 hint（短 key 为等长 `*`），剩余额度不落库 |
| TLS 证书/私钥对 | `monitor.tls_*` / `server.tls_*` 指向的文件 | 进程内终止 TLS；配置的 pair 缺失时生成的自签名占位私钥为 `0600`，已有 pair 由运维保管 |
| 遮蔽映射与抑制名单 | `{{output_dir}}/secret_mask_mappings.db` | bbolt 单进程独占（排他锁），`0600`；保存 `real -> fake` 映射与抑制名单，按本地密钥环加密（无本地密钥时为明文） |
| 管理操作审计 | `operation_audit_logs` | append-only 应用层约定（唯一例外：显式 `db cleanup operation-audits --apply` 清理）；只存安全标识与白名单摘要，不存密码、完整 token、凭据或 body；随 export/import bundle 整表迁移且导入不覆盖已有行 |
| pprof | Monitor `/debug/pprof/*`（`debug.pprof_enabled`） | 仅 admin；堆转储可能含请求体与凭据 |

### 边界

| 边界 | 认证 | 授权与约束 |
|---|---|---|
| 代理端口 | 个人 `Bearer` token（`proxy` 或 `all` scope） | 仅转发；`/healthz` 无认证 |
| Monitor UI/API | 登录会话 JWT（`HttpOnly` Cookie，`Path=/api`、`SameSite=Lax`、默认 `Secure`） | 不接受个人 token；admin/viewer 角色门禁；登录限流；cookie 鉴权的非安全方法与 WebSocket 握手做同源校验 |
| MCP | 个人 `Bearer` token（`mcp` 或 `all` scope） | 只读排障工具、受控 reanalyze 触发与 admin-only `query_operation_audits`；按 token scope 授权，写工具/只读查询不按角色区分，操作审计查询要求 admin；写工具产生 `source=mcp` 审计行 |
| 磁盘/备份 | 文件系统权限 | cassette 目录、密钥环与映射文件同等敏感；副本与备份是主要泄露面 |
| 导入 bundle | 可选密码信封（scrypt + AES-256-GCM） | tar 条目路径经 `fs.ValidPath` 校验且必须为 `.http`，非普通条目（符号链接/硬链接/FIFO/目录）被忽略，写入经 `os.Root` 约束在输出目录内 |

### 主要威胁与缓解

- **磁盘/备份泄露**：cassette 明文且不截断/不加密；以目录 `0700`、文件 `0600` 保存，并对组/其他用户可读的输出根目录打启动告警；备份、共享盘与快照按凭据级别保护。
- **XSS 窃取会话**：Monitor 响应带 `Content-Security-Policy: default-src 'self'; script-src 'self'; ...`（不允许内联脚本，内联样式保留给图表），以及 `X-Frame-Options: DENY`、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer` 与 `Permissions-Policy`；JWT 不返回给 JavaScript，不写 `localStorage`、URL 或浏览器历史。代理响应只加公共安全头，不加 CSP，也不改写 provider 返回内容。
- **CSRF**：`SameSite=Lax` 之外，登录、退出、cookie 鉴权的非安全方法请求与 cookie WebSocket 握手都要求同源 `Origin`（与 `Host` 含端口一致；`Sec-Fetch-Site` 存在时须为 `same-origin`），缺失或不匹配返回 403。
- **会话跨端口/固定**：Cookie 名按外部 `Host`（主机名+端口，默认端口归一化）作用域派生，同主机不同端口不会互相登出或续期；浏览器仍会向同主机所有端口发送该 Cookie，因此端口隔离不是安全边界，不同信任域须使用不同主机名或网络隔离；升级后旧全局 cookie 不再被信任并会被清理。
- **令牌进入日志/历史**：登录响应仅 `{"ok":true}`；个人 token 只在创建时显示一次，库中只存哈希；JWT 不出现在 URL 或 `localStorage`。
- **明文网络与暴露面**：非回环地址无 TLS 监听启动告警；Compose 默认只把端口绑定到 `127.0.0.1`；Monitor Cookie 默认 `Secure`（`auth.cookie_secure: false` 只用于本机 HTTP 开发）；反向代理必须保留外部 `Host`。
- **恶意 bundle**：路径与条目类型校验见上表；导入内容（渠道凭据与 cassette）仍按凭据级别保存与处理。
- **鉴权 fail-open**：未配置 verifier 一律 503/401，不进入匿名模式；测试匿名必须显式传 `AllowAnonymousForTest`；认证存储故障返回 503 `auth_unavailable` 而不清会话。登录限流按（客户端 IP, 用户名）在 15 分钟内 10 次失败后返回 429；Monitor 的 JSON 写/管理接口请求体上限 1 MiB、登录 64 KiB，超限返回 413。
- **管理面越权**：系统诊断、渠道/插件/模型配置、网络代理/速率告警、pprof 与 `GET /api/operation-audits`（及复用该路由的 MCP `query_operation_audits`）等仅 admin，viewer 访问返回 403；同范围写请求的拒绝/失败尝试由管理操作审计记录。CLI 查询命令是离线读取应用数据库，不经过 HTTP 鉴权，受数据库凭据与文件权限约束。
- **敏感值外泄到日志/审计**：管理操作审计只存白名单摘要与安全标识；错误路径/事件中的路径与原因按脱敏处理，不写请求体、凭据或完整 token。

### 非目标

- 公共多租户、计费、配额转售或跨租户隔离。
- 对抗拥有文件系统/root 权限、可读取进程内存或可替换二进制/配置的攻击者。
- 替代操作员的备份、网络隔离、主机加固与密钥管理纪律；也不把同主机端口隔离、`Path=/api` 或 CSP 当作跨信任域的隔离边界。
- 单会话 JWT 撤销：退出只清 Cookie；需要撤销该用户全部现有会话时使用 `auth reset-password`，或禁用用户（见 [Monitor 使用指南](./MONITOR_GUIDE.md)）。

## 事实源边界

代码是最终事实源，其次是 `AGENTS.md`；本文档只描述“当前为真”的行为，不承载计划、里程碑或历史方案。

- 结构化查询以 application DB 为准；replay 与 raw 详情以 `.http` 为准。
- 不要让列表页扫描 raw 文件，也不要让 replay 依赖数据库或网络。
- 修改 record format、storage schema、Monitor API 或 MCP 工具面时，必须同步更新对应文档与测试。
- 用户面向入口尽量收敛为“刷新分析”和“修复统计”；`analysis_jobs` 的 job 类型是审计与兼容层面的实现细节。

## 兼容性要求

- 新录制只写 V3；读取端继续支持 V2，cassette 保持人类可读。
- `pkg/replay` 是硬性要求，且不能依赖网络或 Observation IR。
- 存储 schema 只做 additive 演进；新列需通过启动时迁移兼容旧 DB（Postgres 走 `internal/appdbmigrate`，SQLite 走启动 schema）。
- 旧本地 SQLite 应用库（如更早的 `trace_index.sqlite3`）与显式选择时的默认文件 `trajecta.sqlite3` 必须可原地升级；当默认文件不存在而改名前的默认 `llm_tracelab.sqlite3` 存在时，直接原地沿用该旧文件而不是新建空库。
- Observation parser 对 unknown fields 保持 tolerant；所有派生分析结果都必须能从 raw cassette 重算。

## 测试基线

测试分层：

- `pkg/recordfile`、`pkg/replay`、`pkg/llm`、`pkg/observe`：格式、回放、协议归一化与 Observation IR 的单元基线。
- `internal/proxy`、`internal/router`、`internal/store`、`internal/monitor`：转发、路由、存储与 API 的集成基线。
- `internal/queue`、`internal/queue/nats`、`internal/queue/memory`、`internal/queue/factory`、`internal/jobqueue`：三类消息契约、JetStream/Core NATS 与内存后端语义、后端选择、发布/补发与消费车道路由基线。
- `web/monitor-ui`：`node --test tests-unit/` 单元基线（含调色板对比度）与 Playwright mock 套件、真实服务套件。
- `unittest/` 与 `tests/fixtures/`：cassette 回放与跨协议矩阵 fixture。

常用入口（命令矩阵见 [开发指南](./DEVELOPMENT.md)）：

```bash
task check:quick
go test ./pkg/recordfile ./pkg/replay ./pkg/llm ./pkg/observe
go test ./internal/proxy ./internal/router ./internal/store ./internal/monitor
```

改动 streaming、router 或 store 并发时补：

```bash
task test:race
```

前端改动补：

```bash
task ui:build
task ui:test
go test ./internal/monitor
```

Monitor 与 MCP 的用户面说明见 [Monitor 指南](./MONITOR_GUIDE.md)、[MCP 指南](./MCP_GUIDE.md)，代理接入示例见 [代理使用示例](./PROXY_USAGE_EXAMPLES.md)，观测/审计模型见 [观测与审计](./OBSERVATION_AND_AUDIT.md)。
