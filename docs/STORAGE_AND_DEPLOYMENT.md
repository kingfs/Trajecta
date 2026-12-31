# 存储与部署

本文说明 Trajecta 当前的存储层次与生产部署事实：raw `.http` cassette 是事实源，应用数据库是派生索引；生产使用 Postgres + 版本化迁移；SQLite 不再被隐式选择，必须显式配置，只用于本地/dev/test 与旧库导入。Postgres 的运维 SQL 与备份选项见 [Postgres 运维](./POSTGRES_OPERATIONS.md)；本文只说明 Trajecta 各资产之间的备份与恢复顺序，不重复 SQL 细节。

## 入站 TLS 与宿主机端口

TLS 由 Trajecta 进程自己终止，compose 里没有反向代理。默认发布两个宿主端口：

- Monitor：`TRAJECTA_HOST_MONITOR_PORT`（默认 `8443`）→ 容器 `8081`，始终 HTTPS；
- LLM 代理：`TRAJECTA_HOST_SERVER_PORT`（默认 `8080`）→ 容器 `8080`，默认明文 HTTP，配置证书对后为 HTTPS。

两个监听器各自读取一对 PEM 文件：

- `monitor.tls_cert` / `monitor.tls_key`（`TRAJECTA_MONITOR_TLS_CERT` / `TRAJECTA_MONITOR_TLS_KEY`）控制 Monitor；
- `server.tls_cert` / `server.tls_key`（`TRAJECTA_SERVER_TLS_CERT` / `TRAJECTA_SERVER_TLS_KEY`）控制 LLM 代理；
- 每个 pair 必须同时设置或同时留空；Monitor 的 pair 留空时继承 `server` 的 pair，因此只设置 `server.tls_*` 的旧部署仍然保持两个监听器都使用 HTTPS。

compose 把宿主机 `./config/certs` 挂到容器 `/certs`，并默认把 Monitor 指向 `/certs/active.crt` 与 `/certs/active.key`。首次启动时若这对文件不存在，进程会生成一份自签名占位证书（SAN 含 `trajecta.local`、`localhost`、主机名与 `127.0.0.1`，私钥 0600），并打一条 warning；已存在的 pair 永远不会被覆盖。放入正式证书后无需重启：监听器在每次 TLS 握手前比较文件 mtime，变化后重新加载；重新加载失败时保留旧证书并记录 warning。证书不会自动续期，SAN 必须覆盖客户端实际访问的地址。

从旧版本升级时注意：原来的证书放在 compose 的 `caddy-certs` 卷里，换成 `./config/certs` bind mount 后不会自动出现。早期版本可通过「系统 → TLS 证书」页导入证书（该页已移除，当前版本只读取上述 PEM 文件）；如果之前导入过，先把旧卷里的 `active.crt` / `active.key` 复制到 `./config/certs` 再启动，否则进程会生成新的自签名占位（旧卷随后可以删除）。

Monitor 的会话 Cookie 默认带 `Secure`（`auth.cookie_secure: true`），所以 Monitor 只能用 HTTPS 访问；从局域网 IP 用明文 HTTP 登录时浏览器会丢弃会话 Cookie。会话 Cookie 名按外部 `Host` 的主机名与端口生成作用域，能避免同主机多个 Monitor 端口共用 Cookie 槽位；浏览器本身不按端口隔离 Cookie，同主机其他端口仍会收到请求头中的 Cookie，所以不同信任域仍须使用不同主机名或网络隔离。反向代理必须原样保留外部 `Host`（含端口），否则作用域会随内部地址变化。

宿主端口默认只绑定 `127.0.0.1`，远程客户端无法直接连接。确需外部访问时显式设置 `TRAJECTA_HOST_BIND_ADDRESS`（通常 `0.0.0.0`），并配置防火墙。此变量不控制 Postgres 与可选 searxng：Postgres 在生产文件里完全不发布宿主端口；searxng 使用单独的 `SEARXNG_BIND_ADDRESS`（默认 `127.0.0.1`）。

TLS 环境变量的值是**容器内路径**，不会自动挂载宿主机文件。证书放在别处时，在 `.env` 中把变量指向容器内路径，并用一个叠加文件挂载它：

```yaml
# docker-compose.tls.yml
services:
  trajecta:
    volumes:
      - ./tls:/app/tls:ro
    environment:
      TRAJECTA_MONITOR_TLS_CERT: /app/tls/fullchain.pem
      TRAJECTA_MONITOR_TLS_KEY: /certs/active.key
```

`docker compose -f docker-compose.yml -f docker-compose.tls.yml up -d`。

非回环明文告警反映进程的监听地址，不识别宿主机端口映射；即使 Compose 只发布回环端口，容器内全接口监听仍会告警。Monitor 与代理分别按各自的 scheme 判断。

## 存储分层（raw .http cassette 是事实源；应用数据库是派生的索引）

```text
Raw cassette (.http, LLM_PROXY_V3)
  -> trace index (logs)
  -> trace_observations（仅紧凑摘要）
  -> trace_findings
  -> resources / trace_resources（每次解析后的资源目录与 trace 关系）
  -> trace_projects / session_projects（每次解析后声明的项目目录与会话归属）
  -> derived_refresh_pending（logs / 观测 / 项目事实写入时同事务登记的 session_summaries / session_projects 待刷新标记）
  -> analysis_runs
```

> 语义节点树（原 `semantic_nodes` 表）不再持久化：Protocol/详情视图在打开单条 trace 时用 `observeworker.ReparseTrace` 从 cassette 实时重解析（`internal/monitor/server_traces.go` 的 `handleTraceObservation`）。`Store.SaveObservation` 只写 `trace_observations` 的紧凑摘要（`internal/store/observation_store.go`）。

- Raw cassette 保存 raw request、raw response、`# meta:` prelude 和基础 `# event:` timeline，是 replay 与 trace detail 视图的事实源。
- 应用数据库保存结构化状态与索引，只服务于列表、过滤与聚合。数据库不是 replay 依赖：`pkg/replay` 在没有任何数据库的情况下也能回放 cassette。
- 需要扩展时优先扩展 `# event:` 与 `# meta:`，不要破坏已有 parser；reader 必须继续支持 legacy `LLM_PROXY_V2`（固定 2KB JSON header），writer 只写 V3。
- 所有 schema 变更保持 additive。派生表可以清空重建；不会自动重写 cassette。

### cassette 目录布局

写入端（`internal/recorder/recorder.go`）只按下面的路径写文件：

```text
{{trace.output_dir}}/<upstream site host>/<model>/<YYYY>/<MM>/<DD>/<YYYYMMDD_HHMMSS>_<纳秒>.http
```

- 第一段是该次请求命中的 upstream base URL 的 host（例如 `ai-api-gateway.app.baizhi.cloud`、`10.2.69.245:32080`），不是客户端访问的 host，也不是协议族。
- `<model>` 直接来自请求/响应里的 model 名，**可以含 `/`**（例如 `feature/gpt-5.6-sol`、`dev/gpt-5.5`），此时目录会多一层；不要把中间那层当成固定的“环境/分组”维度。
- `<model>` 与 site host 都先经 `tracePathSegment` 规范化再拼路径（`internal/recorder/recorder.go`）：`/` 保留（模型 slug 需要分层），空段、`.` 与 `..` 段被丢弃，控制字符被删除，`\` 改为 `_`，`:` 改为 `_`（site host 通常是 `host:port`，带冒号的目录无法从 transfer bundle 还原，也不是跨平台文件名），每段长度有上限。model 名来自请求体，是客户端可控输入；不做这一步时含 `..` 的 model 会经 `filepath.Join` 的清理逃出 `trace.output_dir`，含 NUL 的 model 会让 `os.MkdirAll` 以 `invalid argument` 失败并整条丢失 trace（只在日志里留一行 ERROR）。规范化只作用于路径，cassette 元数据与索引里的 model 名保持客户端原值。旧版本写入的含 `:` 目录用 `trajecta layout sanitize-paths` 一次性修复（先 dry run，确认后 `--apply`）；新录制已经不会再产生冒号。
- 解析不到 upstream 时（配置缺失、`all upstream targets failed`、模型探测这类请求）没有 site 段，历史库里因此存在 `<model>/<YYYY>/<MM>/<DD>/...` 形态，且文件内的 `# meta: meta.url` 是相对路径（`/v1/responses`），site 无法从文件本身恢复。
- 文件名用录制进程的时刻（容器镜像通过 `TZ=UTC` 固定为 UTC）与纳秒，不保证与同目录内其它文件单调可比。
- 目录只用于组织、浏览与备份；读取端不依赖它（`pkg/recordfile` 只按文件内容解析），数据库索引不从中解析 model/provider，而是读 cassette 的 `# meta:`。当前仍被读取/维护地写路径的列只有 `logs.path`（主键）与 `upstream_exchanges.cassette_path`（旧库的历史 `overview_metric_bucket_members.path` 已随该表 drop 迁移一同消失）：移动文件后必须同步这两列（`trajecta layout apply` 就是这样做的：每个文件的重命名与索引改写在同一个事务里完成，失败会把文件移回），`logs.trace_id` 必须原样保留（`parse_jobs`、`trace_observations`、`trace_findings`、`analysis_runs`、`system_events` 等按 trace_id 关联；`analysis_jobs` 用 `target_type`/`target_id`、`session_summaries` 用 `session_id` 关联）。不要用 `migrate --rebuild-index` 来“修复路径”：`store.Rebuild()` 会先清空 `logs` 再重新索引，`lookupOrCreateTraceID` 会为每个路径重新生成 trace_id，派生分析数据会全部失联。
- `upstream_exchanges.trace_id` **不属于** `logs.trace_id` 的命名空间。它是**上游调用自己的 id**（`meta.request_id`，形如 `1789090160442478635` 的 UnixNano 时间戳；cassette 文件名里的数字是同一时刻的纳秒部分，即该时间戳的后 9 位，文件 prelude 里声明的也是同一个完整值），而同一份 cassette 在 `logs` 里是按客户端 trace id（UUID）索引的：两者靠 `upstream_exchanges.cassette_path` 与 `logs.path` 指向同一个文件来关联，没有外键。所以用「客户端 trace id」口径做孤儿检查时，`upstream_exchanges` 整表都不匹配是**正常的**，不能据此判断索引断裂；必须为 0 的是 `parse_jobs`、`trace_observations`、`trace_findings`、`system_events` 这些真正按客户端 trace id 关联的表。
- 一次 HTTP exchange 一个文件；同一 session 后续产生的内容会写成**新文件**，不会追加进已有文件。
- `trajecta layout plan` 只读地报告哪些 cassette 不在当前布局里、以及它们的目标路径（判定依据是每个文件 prelude 里的 `meta.model`）。搬迁本身不在 `serve` 里做，也不会由任何命令自动触发。
- `trajecta layout sanitize-paths` 是旧录制的 `:` → `_` 一次性修复：同时扫描 vault 与索引，重命名文件并在每个 move 的事务里改写 `logs.path` 与 `upstream_exchanges.cassette_path`；`--apply` 才执行，冲突不覆盖，可重入；运行前先停 `serve`。

## 应用数据库（生产 Postgres + 版本化迁移；SQLite 需显式选择，仅本地/dev/test 与旧库导入）

生产存储是 Postgres（compose 使用 `postgres:17-alpine`）。`database.driver` 接受 `postgres` / `postgresql`，并且必须提供显式 `database.dsn`：对非 SQLite driver，DSN 为空时 `DatabaseDSN()` 返回空串，迁移会直接报 `postgres application database dsn is required`。

- 版本化迁移 SQL 签入在 `ent/postgres-migrations/`，由 `internal/appdbmigrate` 通过 `golang-migrate` 应用，版本与 dirty 状态记录在 `schema_migrations`。该目录覆盖 trace index、routing/channel/model、渠道额外 API key（`channel_credentials`，迁移 `20261230090000_add_channel_credentials`）、`logs` 渠道用量表达式索引（`tracelog_channel_usage_key_recorded_at`，迁移 `20261230100000_add_log_channel_usage_index`）、`derived_refresh_pending`（整会话派生读模型的持久待刷新标记，迁移 `20261230120000_add_derived_refresh_pending`）、Responses 状态、audit/correlation、observation/finding、analysis、system events、凭据遮蔽审计终表与待办账本（`credential_mask_audits`、`credential_mask_audit_pending`，待办迁移 `20261231134500_add_credential_mask_audit_pending`）、管理操作审计（`operation_audit_logs`，迁移 `20261223120000_add_operation_audit_logs`）、资源目录（`resources` / `trace_resources`）与项目归属（`trace_projects` / `session_projects` / 操作员合并表 `project_aliases`，迁移 `20261123120000_add_project_attribution`）等表。
- 渠道凭据分两处保存：主 API key 在 `channel_configs.api_key_ciphertext`，额外 API key 在 `channel_credentials`（字段与约束见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md) 的「数据模型」；主键 `(channel_id, id)`，`id` 为 UUID，`position` 决定池内配置顺序）。该表没有外键；`DeleteChannelConfig` 在一个 SQL 事务内依次删除 `channel_models`、`channel_configs` 与 `channel_credentials`（缺失渠道返回 `sql.ErrNoRows`，失败路径由自身事务包装或外层调用方回滚，不留下部分删除；在已有 `ConfigurationTransaction` 中调用时直接加入该事务），`db cleanup requests`、保留期清理与 `db cleanup retention` 都不会触碰它。删除渠道前如需保留/备份额外 key，请按普通数据库行处理：它们和主 key 一样由本地密钥环加密，只能从数据库备份恢复。
- `logs` 的渠道用量读取使用 `channelUsageKeySQL = (COALESCE(NULLIF(channel_id, ''), selected_upstream_id))`；Postgres 迁移 `20261230100000_add_log_channel_usage_index` 与 SQLite 启动 schema 的 post-column 升级步骤建立匹配该表达式的索引 `tracelog_channel_usage_key_recorded_at`（SQLite 把它放在 `logs.channel_id`/`selected_upstream_id` 已存在之后创建，而不是初始建表列表）。新库默认迁移后 `logs` 索引基线为 Postgres 9 条、SQLite 11 条（见 [Postgres 运维](./POSTGRES_OPERATIONS.md)）。Postgres 的必需表检查（`requirePostgresApplicationMigrations`）现在包含 `session_summaries`、`channel_credentials`、`derived_refresh_pending` 与遮蔽审计待办账本 `credential_mask_audit_pending`；`initSchema` 的 Postgres 分支通过 `ensureChannelCredentialsSchema`、`ensureDerivedRefreshSchema`、`ensureCredentialMaskAuditPendingSchema` 建表与索引（与迁移同形）；SQLite 启动 schema 与 `sqliteApplicationRequiredTables` 同样包含 `derived_refresh_pending` 与 `credential_mask_audit_pending`。
- 额外 key 的 `api_key_hint` 使用统一策略：`≤12` 字符全 `*`，`>12` 字符 `前3...后4`；历史无 `...` 且 `≤12` 的 raw hint 在读取时清洗为等长 `*`，导入时按明文重算。渠道列表、详情与凭据渲染使用同一 hint 策略：可解密时按明文重算，无法解密时回退清洗后的 metadata hint；`RuntimeTargetsTolerant` 在一个额外 key 无法解密时跳过坏 key 重建路由快照并记 warning（健康配置仍走一次批量读取；主 key/header 解密错误或 metadata 读取失败仍失败），启动、provider-model-detect 与配置写回/删除的 reload 都使用该容错读取，坏 key 留在 DB/metadata 中供 Monitor 修复或删除。
- Postgres 生成新迁移使用 ent 生成器（需要临时开发库，禁止生产 DSN）：

  ```bash
  go run -mod=mod ent/migrate/main.go \
    --dialect postgres \
    --dir ent/postgres-migrations \
    --dev-url 'postgres://user:pass@localhost:5432/trajecta_migrate_dev?sslmode=disable' \
    <migration_name>
  go run -mod=mod ent/migrate/update_hash.go ent/postgres-migrations
  ```

  生成后必须复核 SQL，并同时提交迁移文件与 `atlas.sum`；已提交或在共享环境应用过的迁移文件不要手改。`task migrate:ent:postgres NAME=... DEV_URL=...` 是同一流程的封装。
- 未配置 `database.driver` 时驱动为 Postgres：缺 DSN 会直接报错，不会新建本地文件（`config.DatabaseDriver` 与 store/auth 的 `normalize*Driver` 都以 postgres 为默认）。只有显式写 `database.driver: "sqlite"` 才会打开 SQLite，它用于本地、dev、test 与旧库导入，默认文件为 `{{output_dir}}/trajecta.sqlite3`。若新默认文件不存在但改名前的 `llm_tracelab.sqlite3` 存在，则原地沿用旧文件，不会新建空库（`config.ResolveDefaultSQLitePath`）；旧库文件按旧名原地沿用，无需批量改名；迁移到 Postgres 用 `trajecta upgrade db`（详见“从 `llm-tracelab` 升级已有部署”）。SQLite schema 在启动时用 raw DDL 建立，不是版本化迁移；`db migrate status` 会报告 `sqlite_schema_strategy: startup_schema_fallback` 与 `sqlite_versioned_migration_status: not_implemented`。
- SQLite 启动建表会写 `app_schema_status`（namespace `application`）标记；缺少该标记但必需表齐全的旧库仍被视作兼容的 legacy startup-schema 库（`db migrate status --check-db` 的只读报告语义见[实现状态](./IMPLEMENTATION_STATUS.md)）。
- `internal/store.NewWithDatabase` 是兼容构造器，默认 `AutoMigrate: true`。Postgres 下 `serve` 与命令路径改用 `NewWithDatabaseOptions(..., AutoMigrate:false)`，在显式迁移之后才打开 store；SQLite 没有版本化迁移，`db migrate up` 走 `appdb.MigrateUp` → `Initialize`（即 `store.NewWithDatabase`，`AutoMigrate: true`）来触发启动建表。
- 读写连接池分离（仅 Postgres；SQLite 始终单池）：`database.read_max_open_conns`（`TRAJECTA_DATABASE_READ_MAX_OPEN_CONNS`，默认 `0`）打开第二个只读池供 Monitor 与 MCP 使用，`0` 表示不分离、全部走写入池；`database.read_max_idle_conns`（`TRAJECTA_DATABASE_READ_MAX_IDLE_CONNS`，默认等于 `read_max_open_conns`）设置该池的空闲连接数；`database.read_statement_timeout`（`TRAJECTA_DATABASE_READ_STATEMENT_TIMEOUT`，默认 `0s`）给只读池的每条语句加 `statement_timeout`，`0` 表示不设上界。录制路径（proxy finalizer、parse worker、reanalysis）始终使用 `database.max_open_conns`。

## 命令归属（哪个命令负责迁移、哪个负责 serve、auto_migrate 语义）

| 命令 | 负责范围 | 关键行为 |
| --- | --- | --- |
| `serve` | 启动 proxy、Monitor、MCP、recorder 与本地 Responses runtime | 先按 `auto_migrate` 跑应用迁移，再以 `AutoMigrate:false` 打开 store；随后按 `queue.backend` 打开消息后端（默认 NATS 嵌入式）、安装 dispatcher 并启动 relay、解析事件/重分析任务消费车道、遮蔽审计事件消费者与遮蔽审计待办 worker、通知桥接、回填 planner 与启动一次性的凭据事件对账 |
| `status` | 运行中服务的本地健康探测（Compose healthcheck） | 读取配置与 `TRAJECTA_*` 覆盖，GET 回环监听器的 `/healthz`（默认 Monitor，`--target proxy` 可探测代理），HTTP 200 且 `{"status":"ok"}` 才退出 0；`--timeout` 默认 `3s`；HTTPS 仅完成握手、不校验证书；不打开应用库 |
| `db migrate up` | 应用数据库 schema | Postgres 应用 `ent/postgres-migrations` 里的签入 SQL 并记录 `schema_migrations`；SQLite 走启动建表路径。支持 `--step N`、`--dry-run` |
| `db migrate down` | 应用数据库回滚 | 非 `--dry-run` 时明确不支持，以 usage 错误码退出（CLI 退出码 `3`；内部 helper 返回 `2`，由 CLI 统一映射为 `3`）；生产约定是前向迁移 + 备份或经过评审的手工回滚方案 |
| `db migrate status` | 迁移可见性 | 默认只读配置（不连库）；加 `--check-db` 才读库：Postgres 读 `schema_migrations` 的 version/dirty，SQLite 以只读方式报告 `app_schema_status` 与必需表是否齐全 |
| `db migrate optimize-indexes` | Postgres 索引优化 | 仅 Postgres 生效，应用非事务性 `CREATE INDEX CONCURRENTLY`；支持 `--dry-run`，SQLite 报 not applicable |
| `db summary rebuild sessions` | 派生汇总重建 | 从 logs 重建 `session_summaries`；支持 `--session-id`、`--dry-run` |
| `db cleanup requests` | 按 HTTP 状态删录制与派生数据 | 默认 dry-run，`--apply` 才写库；`--status` / `--failed` / `--trace-id` 至少给一个；删除匹配的 `logs` 行（含其 `exchange_kind='model'` 子 exchange）、`upstream_exchanges`、按 trace 的派生行与对应 cassette，并按 session 重建 `session_summaries`；`--keep-cassettes` 只清库，`--purge-references` 才会动 `system_events` 与旧库遗留的 `dataset_examples` / `scores` 引用行（eval 已退役，这两张表不存在时自动跳过） |
| `db secret status` / `export` / `rotate` | 本地 secret keyring（`trace_index.keys.json` + 活动 `trace_index.secret`） | `rotate` 必须显式 `--yes`，只在运维手动执行时发生；先把新旧 key 写入 keyring 再重加密（含 `channel_credentials` 的额外 API key；结果 JSON 含 `credential_key_count`，文本输出含 `credential_keys`），旧 key 保留；`export` 支持 `--out` |
| `db secret-mapping stats` / `list` / `delete` / `prune` / `compact` | 本地 bbolt 遮蔽映射文件（不是 application DB 表） | 必须在 serve 停止后运行（bbolt 排他锁）；写命令默认 dry-run，`--apply` 才落盘；`stats`/`list`/`delete`/`prune` 经 `appdb.Open` 打开 application DB（受 `auto_migrate` 影响），`compact` 只做原始字节复制、不连库；`--purge-audits` 会删 `credential_mask_audits` 行但不动 `system_events` |
| `auth migrate up` / `down` / `status` | 认证表 | 见下一节 |
| `migrate`（顶层） | cassette 重写与索引重建 | 默认 `--rewrite-v2 --rebuild-index`，支持 `--dry-run`；打开应用库时同样受 `auto_migrate` 影响，不会运行 auth migrator |
| `analyze ...` | 派生数据重算 | 见“派生数据与重算” |
| `stats body-sizes` | 只读请求体大小分布 | 读取现有 `logs` 长度列与维度列，统计窗口内精确分位与 `>1/8/16/32/64 MiB` 超限计数/占比；只读、不新增表/列/迁移、不采样、不修改任何限额；只覆盖已索引数据面 exchange，不含 Monitor 管理面请求大小与未索引 `.http` 备份 |

`auto_migrate` 语义（配置项 `database.auto_migrate`，环境变量 `TRAJECTA_DATABASE_AUTO_MIGRATE`；未设置时默认 `true`）：

- `true`：`serve` 与打开应用库的命令在打开 store 之前先跑应用迁移（Postgres 为签入 SQL，SQLite 为启动建表）。Postgres 的 auth 表由同一迁移集拥有，因此 startup 不再单独运行 auth migrator；SQLite 的 auth startup 仍走内嵌 SQLite auth 迁移。
- `false`：schema 必须已经存在。Postgres 下以 `AutoMigrate:false` 打开 store 时会校验应用迁移是否已应用，否则启动失败；`auth init-user` 等命令也要求 auth 表已存在。
- 生产发布建议显式执行一次 `db migrate up`，记录当时的 build 与迁移版本，再启动服务，而不是只依赖进程内自动迁移。

## 认证命名空间

- Postgres 的 auth 表（`users`、`api_tokens`）属于应用数据库的 `schema_migrations` 命名空间，状态字段为 `postgres_auth_namespace_strategy: shared_application_schema_migrations`、`independent_auth_namespace_status: not_implemented`。
- `auth migrate up` 对 Postgres 委托给同一份 `ent/postgres-migrations`，因此与 `db migrate up` 幂等；CLI 不会暗示存在独立的 auth 命名空间。
- `auth migrate down` 在 Postgres 下被阻止（`ErrPostgresAuthRollbackUnsupported`），以 usage 错误码退出（CLI 退出码 `3`）：auth 命令不能回滚应用表。生产回滚同样依赖备份或经过评审的应用迁移方案。
- `auth migrate status --check-db` 是只读检查：Postgres 读共享 `schema_migrations` 并检查 `users`、`api_tokens` 是否存在；SQLite 读配置的 auth 迁移表并检查同样两张表。不带 `--check-db` 时只报告配置。
- 用户与令牌运维命令：`auth init-user --username <u> --password <p> --role admin|viewer`（默认 `admin`）、`auth set-role --username <u> --role admin|viewer`、`auth disable-user --username <u>` / `auth enable-user --username <u>`、`auth reset-password`、`auth create-token --username --name --scope --ttl [--allowed-models <csv>] [--rpm-limit <n>]`（`--scope` 取 `all`（默认）、`proxy`、`mcp`；历史自定义值仍按全量访问处理，`--ttl 0` 表示不过期；`--allowed-models` 为空表示所有模型，`--rpm-limit 0` 表示不限制）。`proxy` token 只被代理端口接受，`mcp` token 只被 `/mcp` 接受。`auth reset-password` 只更新密码，不改变账号的启用状态（对已禁用账号仍需显式执行 `auth enable-user` 才能登录），并会让该用户已签发的 Monitor 会话立即失效（JWT 里带密码指纹，服务端每请求回查）。新签发的 token 形如 `sk-<base64url>`；校验按 `api_tokens.token_hash` 查表，不看前缀，因此更早签发的 `llmtl_` token 无需迁移即可继续使用。`api_tokens.allowed_models`（JSON 数组，`NULL`/空=不限制）与 `api_tokens.rpm_limit`（整数，`0`=不限制）由迁移 `20261223121000_add_api_token_policy` 同时加入 Postgres 与 SQLite auth schema（旧的 `api_tokens` 行升级后为 `NULL`/`0`，行为不变）；语义与热路径执行见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md) 的「API Token 模型白名单与 RPM」。`auth create-token` 的 JSON 输出（含 `--dry-run --format json`）包含 `allowed_models` 与 `rpm_limit`；默认文本输出仍只打印 token（`--dry-run` 文本只提示不写库）。`logs` 仍没有 `token_id` 归因列（留待后续）。
- 预览类 flag：`auth migrate up` / `auth migrate down` 支持 `--step N` 与 `--dry-run`，其中 `--all` 只属于 `auth migrate down`（回滚全部迁移）；`auth init-user`、`auth set-role`、`auth disable-user`、`auth enable-user`、`auth reset-password`、`auth create-token` 都支持 `--dry-run`，只报告将要执行的操作而不写库。

## 生产部署（默认拓扑、必需环境变量、迁移与首个用户创建）

默认拓扑（`docker-compose.yml`）：

- `trajecta`：gateway、Monitor、MCP、recorder、本地 Responses runtime。
- `postgres`：应用/认证数据库，保存用户、令牌、trace index、channel/model 状态、Responses 状态与 audit 表；`trajecta` 通过 `depends_on` 等待其 healthcheck 通过。
- `nats`：可选的独立 NATS JetStream broker，位于 Compose profile `nats`；默认不启动，只有 `.env` 启用 `COMPOSE_PROFILES=nats` 且应用以 NATS 后端切到 `external` 模式（`TRAJECTA_QUEUE_BACKEND=nats`、`TRAJECTA_QUEUE_MODE=external`）时才作为独立容器运行。JetStream 数据存放在 `nats-data` 卷；生产文件不发布它的宿主端口。
- `searxng`：可选 hosted `web_search` provider 容器，不在基础文件里；叠加 `docker-compose.tools.yml` 时才启动（见“可选组件”）。
- 卷：`trajecta-data` 挂到 `/app/data`（cassette 与显式选择的 SQLite 库都在这里），宿主机 `./config/certs` 以 bind mount 挂到 `/certs`（监听器证书对），另有 `postgres-data`；`nats-data` 只在启用 `nats` profile 时创建；`searxng-data` 只在叠加 tools 文件时创建。
- 镜像自身声明 `VOLUME ["/app/data"]` 与 `EXPOSE 8080 8081`（gateway 与 Monitor）；`/app/config` 刻意不做 volume（匿名卷曾长期遮蔽镜像内配置，见 `Dockerfile` 注释），配置由 compose 以只读 bind mount 挂入；宿主端口由 compose 的 `TRAJECTA_HOST_SERVER_PORT` / `TRAJECTA_HOST_MONITOR_PORT` 映射。
- `docker-compose.yml` 只引用已发布镜像（`TRAJECTA_IMAGE`），**没有 `build:`**。本地开发用同目录的 `docker-compose.override.yml`：Compose 在未显式传 `-f` 时自动叠加它，从当前 checkout 构建 `trajecta:local`，并在回环地址上发布 Postgres 端口。生产必须显式 `-f docker-compose.yml`，避免 checkout 里的 override 把发布镜像换成一次本地构建。

`trajecta` 的启动命令来自镜像 `CMD`，只有 `serve -c /app/config/config.yaml`，compose 不再重复声明，也**没有** `db migrate up` 步骤；迁移由进程内 `auto_migrate: true` 完成（签入的 `config/config.yaml` 即为该配置）。

部署步骤：

```bash
cp .env.example .env
# 编辑 .env，至少设置 POSTGRES_PASSWORD（长随机口令，保持 URL-safe）
docker compose -f docker-compose.yml up -d
# 升级镜像时先拉取，再重建；Compose 默认不会为已存在的 latest tag 重新下载
docker compose -f docker-compose.yml pull
docker compose -f docker-compose.yml up -d
```

- `POSTGRES_PASSWORD` 没有默认值：Compose 的 `:?` 校验会在变量为空时直接拒绝启动，避免用公开的弱口令把库跑起来。默认 DSN 由 `POSTGRES_*` 与口令拼成；口令含 `@ : / ? # %` 时改用显式的 `TRAJECTA_DATABASE_DSN` 并做百分号编码。
- `TRAJECTA_DATABASE_DSN` 在 Postgres 下必填：签入的 `config/config.yaml` 设置了 `database.driver: postgres` 但 `database.dsn: ""`，值由 compose 注入；指向外部托管 Postgres 时用 `sslmode=require`（或 `verify-full`）。
- Postgres 服务本身读取 `POSTGRES_DB` / `POSTGRES_USER` / `POSTGRES_PASSWORD`。生产文件不发布它的宿主端口：运维统一用 `docker compose exec postgres psql` 或 `scripts/postgres/` 里的脚本；只有本地 override 才把它映射到 `127.0.0.1:${TRAJECTA_POSTGRES_PORT}`。
- 两个宿主端口由 `TRAJECTA_HOST_SERVER_PORT`（LLM 代理，默认 `8080`）与 `TRAJECTA_HOST_MONITOR_PORT`（Monitor，默认 `8443`）控制，统一绑定 `TRAJECTA_HOST_BIND_ADDRESS`（默认 `127.0.0.1`）。
- 生产建议把 `TRAJECTA_IMAGE` 固定到具体 release tag，而不是 `latest`。`.env.example` 只保留部署级 patch（DSN、TLS、时区、少量开关），其余 `TRAJECTA_*` 配置项都在 `config/config.yaml`；确实需要按环境覆盖时，在 `.env` 里设值并把该项加进 compose 的 `environment:` 列表。
- 异步消息后端由 `queue` 段配置：`queue.backend` 默认 `nats`（另一种是进程内、非持久的 `memory`）；NATS 的 `queue.mode` 默认 `embedded`（在 `serve` 进程内启动不监听 TCP 的 NATS JetStream，文件存储默认 `{{trace.output_dir}}/queue`），`external` 使用 `queue.nats.url`（可选 `creds_file`、`tls_ca`），`stream_prefix` 默认 `trajecta`。对应环境变量为 `TRAJECTA_QUEUE_BACKEND`、`TRAJECTA_QUEUE_MODE`、`TRAJECTA_QUEUE_EMBEDDED_STORE_DIR`、`TRAJECTA_QUEUE_NATS_URL`、`TRAJECTA_QUEUE_NATS_CREDS_FILE`、`TRAJECTA_QUEUE_NATS_TLS_CA`、`TRAJECTA_QUEUE_NATS_STREAM_PREFIX`；`docker-compose.yml` 已把这七项全部透传给 `trajecta`（空值不覆盖 `config/config.yaml`）。Compose 部署默认不启用 `nats` profile，仍用嵌入式 NATS；在 `.env` 中启用 `COMPOSE_PROFILES=nats` 并设置 `TRAJECTA_QUEUE_BACKEND=nats`、`TRAJECTA_QUEUE_MODE=external`、`TRAJECTA_QUEUE_NATS_URL=nats://nats:4222` 时，`docker compose -f docker-compose.yml up -d` 会自动启动 `nats` 服务并等其 healthy 后启动 `trajecta`。设置 `TRAJECTA_QUEUE_BACKEND=memory` 则不需要 NATS 容器、地址或存储目录。`serve` 在打开 store 后、启动代理与 worker 前打开消息后端，配置非法或外部连接失败会使启动退出；任务账本仍在应用数据库，消息层只负责投递，详见 [异步消息与任务队列](./NATS_QUEUE.md)。
- provider 只来自应用数据库：启动后登录 Monitor Web 配置渠道、凭据与模型。`TRAJECTA_BOOTSTRAP_UPSTREAM_*` 与 `TRAJECTA_UPSTREAM_*` 已移除，YAML 的 `upstream` / `upstreams` 会被明确拒绝。
- 配置文件路径由 `TRAJECTA_CONFIG` 决定（CLI 的 viper 实例使用 `TRAJECTA` 前缀并开启 `AutomaticEnv`，`internal/cli/root.go`）；镜像 `Dockerfile` 把它设为 `/app/config/config.yaml`，compose 把同一路径以只读方式挂入，未设置且未传 `-c` 时回退到 `config.yaml`。
- 容器健康检查由镜像内的 `trajecta status` 执行（compose `healthcheck.test`）：读取 `TRAJECTA_CONFIG` 与 `TRAJECTA_*` 覆盖，按配置的端口与 TLS 对向回环地址的监听器发 `GET /healthz`（默认 Monitor，`--target proxy` 可探测 LLM 代理），只有 HTTP 200 且响应为 `{"status":"ok"}` 才退出 0；默认超时 3s，小于 compose 的 5s。此前用 `nc -z` 只建立 TCP 连接，TLS 监听器会在每个探测周期记录 `http: TLS handshake error ... EOF`；镜像的 BusyBox `wget` 不支持跳过证书校验，所以由 CLI 内置 HTTP 客户端完成握手与请求。该探测是本机存活判断，**不校验证书**（默认证书对是启动时生成的自签名占位，运维证书也可能只写外部域名），且只连回环地址、不发认证信息、不读数据库。
- 输出目录：`TRAJECTA_OUTPUT_DIR` 同时覆盖 `debug.output_dir` 与 `trace.output_dir`，`TRAJECTA_TRACE_OUTPUT_DIR` 只覆盖 `trace.output_dir` 且在两者都设置时后者生效（`internal/config/config.go`）；镜像把两者都设为 `/app/data/traces`，compose 不再重复注入。解析优先级是 `trace.output_dir` → `debug.output_dir`（`Config.TraceOutputDir()`），**录制器、store、默认 SQLite 路径与启动日志共用这一个解析结果**；两者都为空不报错，但 `Load` 会打一条 warning，此时 cassette 与默认 SQLite 文件写在进程工作目录下。
- 响应写超时默认关闭：`http.Server.WriteTimeout` 覆盖整个响应写入而不是两次写入之间的间隔，而代理转发的 completion、本地 Responses 的 SSE、以及 Monitor 的 `GET /api/events/stream` 都可能是长连接，固定值会把它们在中途截断（客户端只看到连接关闭，没有可解析的协议错误）。因此 `server.write_timeout` 默认 `0`（不设写截止时间）；请求的上界改由调用方决定——转发到上游的请求携带入站请求的 context，SDK 取消即取消上游调用，再叠加 transport 的拨号/TLS 超时。同一段 transport 也没有等待上游响应头的上界（`ResponseHeaderTimeout`），因为代理无法区分"上游卡住"和"上游很慢"：非流式的推理调用可能在首字节前合法地花掉几分钟，而拨号、TLS 握手与空闲连接三个超时都看不见这段等待。代价是：上游接受连接后不再作答时，客户端的请求、它的并发槽位与连接会一直被占着，直到调用方自己放弃。愿意用快速失败换资源占用的部署可以设 `server.upstream_response_header_timeout`（或 `TRAJECTA_SERVER_UPSTREAM_RESPONSE_HEADER_TIMEOUT`），流式调用只需覆盖到首字节的时间而不是到最后一个 token 的时间。需要硬上限的部署（例如公网暴露、防慢读客户端）可设 `server.write_timeout`（如 `30m`）或 `TRAJECTA_SERVER_WRITE_TIMEOUT`；`server.read_timeout` 默认 `5m`，可用 `TRAJECTA_SERVER_READ_TIMEOUT` 覆盖（`cmd/server/serve.go`）。
- 排障开关默认关闭，只在排查问题时临时打开：`debug.pprof_enabled`（`TRAJECTA_DEBUG_PPROF_ENABLED`，默认 `false`）在 Monitor mux 上挂载 `net/http/pprof`（关闭时 `/debug/` 前缀返回 404，不会落到 SPA）；`debug.slow_query_threshold`（`TRAJECTA_DEBUG_SLOW_QUERY_THRESHOLD`，默认 `0`，即不记录）让 store 记录超过该阈值的语句供 System 页读取。两者都是排查手段，不是常态配置；页面细节见 [Monitor 指南](./MONITOR_GUIDE.md)。

迁移与首个用户（手动等价路径）：

```bash
docker compose -f docker-compose.yml run --rm --entrypoint /app/bin/trajecta trajecta -c /app/config/config.yaml db migrate up
docker compose -f docker-compose.yml up -d
docker compose -f docker-compose.yml exec trajecta /app/bin/trajecta -c /app/config/config.yaml auth init-user --username admin --password 'change-me-123'
```

从 `llm-tracelab` 升级已有部署：

完整路径见[从 llm-tracelab 迁移](./LEGACY_MIGRATION.md)。推荐用独立二进制（所有命令默认 dry-run，加 `--apply` 才写盘）：

```bash
task build:go                                  # 同时产出服务端 server 与 CLI trajecta
./trajecta upgrade env                         # 只读：.env、有效配置、发现的旧库、compose 前缀检查
./trajecta upgrade                             # dry-run：合并 SQLite → 重写 magic → 校验 → 归档
./trajecta upgrade --apply
```

- `trajecta upgrade db` 把改名前的 SQLite 条目合并进 Postgres：按主键/唯一键去重（`ON CONFLICT DO NOTHING`）、只写两库交集列、时间戳兼容四种历史编码、identity 序列只前进不回退，写完后校验源主键是否都在 Postgres；`schema_migrations`、`app_schema_status` 属于源库记账，跳过。
- `trajecta upgrade cassettes rewrite` 只把首行 `# llm-tracelab/v3` 换成 `# trajecta/v3`，payload 逐字节拷贝，同目录临时文件加原子 rename；`cassettes check` 只按格式校验（magic、meta/event JSON、layout 声明长度与文件大小是否自洽），不读录制内容。
- `trajecta upgrade sqlite archive` 在主键校验全部通过后把旧库改名为 `*.migrated`（`-wal`/`-shm`/`-journal` 一起改名），文件只重命名不删除；迁移后不再有 SQLite 文件被 `serve` 使用。`upstream_targets` / `upstream_models` 是已退役的遗留投影表：迁移 `20261231235900_drop_retired_schema` 会无条件 DROP 这两张表（新库也不再建），旧 SQLite 里的对应行因此只留在归档的 `*.sqlite3.migrated` 里；合并到已升级的 Postgres 时目标表不存在，会按「目标库没有的表整张跳过」处理。只有尚未运行该迁移的旧目标库仍保留它们，此时确认缺失只落在这两张表后仍可用 `--tolerate-snapshot-drift` 精确豁免（报告会打印 `tolerated` 计数），其余表仍逐主键严格校验，比 `--force` 更可取。
- 旧轻量脚本 `scripts/migrate-to-trajecta.sh` 已移除：它的 `.env` 改写、SQLite 改名与 cassette magic 统计全部由 `trajecta upgrade`（`env` / `db` / `cassettes census`）覆盖；CLI 的 cassette 重写是同目录原子 rename 且保留 mtime，不会触发 `Sync` 全库重索引。
- 两者都不执行的部分：Postgres 库名/角色名（`ALTER DATABASE` 需连到其它库执行；保留旧库名、只更新 `TRAJECTA_DATABASE_DSN` 同样可行，schema 内不含旧品牌词）、Docker 镜像 `kingfs/trajecta` 与卷 `trajecta-data`、CI secret、Monitor `localStorage`。
- 旧前缀没有回退：二进制只读 `TRAJECTA_*`，compose 里保留 `LLM_TRACELAB_*` 会被静默忽略（`trajecta upgrade env` 会警告该组合），必须同步更新 `docker-compose.yml`。

## 可选组件（SearXNG 等）

```bash
docker compose -f docker-compose.yml -f docker-compose.tools.yml up -d
# 本地开发同时叠加构建 override：
docker compose -f docker-compose.yml -f docker-compose.override.yml -f docker-compose.tools.yml up -d
```

- `docker-compose.yml` 不启动 SearXNG，并把 `TRAJECTA_TOOLS_WEB_SEARCH_ENABLED` 默认设为 `false`，这样没有 SearXNG 的基础栈不会在 hosted `web_search` 上失败；`docker-compose.tools.yml` 负责启动容器并把该开关改回 `true`。直接运行二进制时仍以 `config/config.yaml` 的 `tools.web_search.enabled: true` 为准。
- 应用读取 `tools.web_search.provider=searxng` 与 `tools.web_search.base_url=http://searxng:8080`。`web_search` 与 `web_search_preview` 只有在 provider 已启用且就绪时才在服务端执行；不支持的 hosted tool 会被拒绝并写入审计。
- SearXNG 容器自身读取 `SEARXNG_BASE_URL`（compose 默认 `http://localhost:8088/`，注入容器的 `BASE_URL`）与 `SEARXNG_INSTANCE_NAME`（默认 `trajecta-searxng`，注入 `INSTANCE_NAME`），其宿主端口由 `SEARXNG_BIND_ADDRESS`（默认 `127.0.0.1`）与 `SEARXNG_PORT`（默认 `8088`，映射容器 `8080`）控制；这些变量都在 `.env.example` 中列出。SearXNG 只被容器网络内的代理使用，发布宿主端口只是为了打开它的调试界面。
- MCP server 通过 `tools.mcp` 配置；工具面见 [MCP 指南](./MCP_GUIDE.md)。

## 派生数据与重算（哪些从 cassette 重算，哪些是持久化状态）

管道（recording → parse → analysis）：

```text
proxy 捕获字节
  -> cassette writer
  -> trace index (logs)
  -> parse_jobs 账本（queued） -> cassette.recorded.fresh 事件（NATS 或内存）
parse_jobs -> 读取 cassette -> provider parser
  -> TraceObservation（紧凑摘要、资源、项目与 parse_jobs=parsed 单事务落库）
  -> findings -> trace_findings（analysis.auto_scan_findings 开启时）
  -> 若本次录制发生凭据遮蔽：logs 索引 + credential_mask_audit_pending 待办行（同事务） -> mask.audit 事件 -> mask-audit-writers 或待办 worker -> credential_mask_audits + credential_masked 事件（单事务，删除待办行）
analysis_jobs 账本（queued，用户/批量触发） -> analysis 任务消息（NATS 或内存）
analysis_jobs -> detectors / reparse / usage repair -> trace_findings / 结果
```

- `parse_jobs` / `analysis_jobs` 是应用数据库里的任务账本；`serve` 通过 `internal/jobqueue.Runner` 订阅 `cassette.recorded.fresh`、`cassette.recorded.backfill` 两个持久事件流（消费组 `parse-workers`）并消费 `analysis` 任务队列。新流量解析与异步入队的重分析由事件/消息直接触发，不轮询数据库；同步 inline 重分析在请求内执行，不发队列消息。backfill 车道的候选仍由 `BackfillPlanner` 每 30 秒按 `analysis.queue` 的水位与节奏补充（planner 只写账本，不消费消息）。默认嵌入式 NATS 在 `serve` 进程内运行（不监听 TCP），`queue.mode: external` 可连接外部 NATS；`queue.backend: memory` 全部在进程内、不持久。当前只支持单实例；任务、持久事件与临时通知三类消息相互隔离（事件按消费组 fan-out，通知无订阅即丢弃），没有跨实例单飞或 HA。实现细节、配置与恢复边界见 [异步消息与任务队列](./NATS_QUEUE.md)。
- `serve` 不再以任何周期（包括启动时）遍历 cassette 目录：录制在写路径完成索引，`trace.sync_interval` 与 `TRAJECTA_TRACE_SYNC_INTERVAL` 已删除。未索引或未入队解析的遗留 cassette 用显式命令恢复：`trajecta analyze scan-cassettes`（默认 dry-run；`--apply` 索引未记录 cassette 并把未解析/缺账本的 trace 按 `backfill` 车道入队；支持 `--limit`、`--window`、`--since`；`queue.mode: external` 且 `queue.backend: nats` 时还会直接发布 queued 行，嵌入式 NATS/`memory` 只写账本等 `serve` 的 relay）。索引对账仍可用 `trajecta cassettes reconcile [--since RFC3339]`（默认 dry-run，报告 `scanned` / `added` / `missing` / `orphan`；`--apply` 走 `Sync` 恢复路径索引新 cassette 并以 `fresh` 车道入队；孤儿索引行只报告不删除）。两者都不删除索引行或 cassette；删除仍只能走 `trajecta db cleanup ... --apply`。
- 保留期清理只能手动触发：`trajecta db cleanup retention [--days N | --before RFC3339] [--dry-run | --apply]`（默认 dry-run，`--days` 缺省取 `trace.retention_days`，执行前先停 `serve`）。它按 `logs.recorded_at` 早于 cutoff 分批清理：每批先按 request-cleanup 计划校验并删除 `output_dir` 内扩展名为 `.http` 的 cassette，再在同一事务里执行级联删除（`logs`、派生表、`upstream_exchanges`、analysis jobs、session summary 重建）；文件删除失败或进程中断时该批数据库行保留，重跑同一命令会重新选中并继续清理（已缺失的 cassette 视为已删除）；路径在目录之外或不是 `.http` 时跳过并告警，不阻塞该批数据库清理。`serve` 不调度任何 retention 任务，配置本身不会删除数据；cassette、`logs` 及其派生行只能由运维显式 `--apply` 删除。
- 管理操作审计表（`operation_audit_logs`）的清理是独立显式命令：`trajecta db cleanup operation-audits --before <RFC3339|YYYY-MM-DD>|--days <N> [--apply]`（默认 dry-run，按 `occurred_at < cutoff` 删除；`serve` 从不调度，配置本身不删除）。`--apply` 成功后以独立连接追加一条 `db.cleanup.operation_audits` 审计行（删除完成后写入；过去的 cutoff 不会在本次删除它，未来 cutoff 可能在下一次清理中把它一并删除，由操作员选择 cutoff），审计写失败只告警、不改变结果/退出码；`--before` 的裸日期按 UTC 当日 00:00 解释。该表随 `trajecta export`/`import` 整表迁移（不受导出时间窗影响；导入按 `id` 只追加缺失行，已有行不更新/不删除），`change_summary_json` 是白名单安全字段、不做密钥解密或重加密。
- Monitor 的按窗口聚合（channel/model/upstream 的 summary 与 timeline）都在 `internal/store` 内用 `recorded_at` 现算，不落表；`recorded_at` 按 UTC 存储，分析窗口以当前时刻为终点向前滚动，桶边界按 `monitor.timezone`（`TRAJECTA_MONITOR_TIMEZONE`，默认 `Asia/Shanghai`）对齐到运维的自然日而不是容器的 UTC 日。流量页请求/会话/项目三个标签页的 `today` 例外：起点是 `internal/monitor/server.go` 的 `startOfDisplayDay`（显示时区当天 0 点），`24h` 仍是滚动 24 小时；桶网格由 `internal/store/analytics.go` 的 `bucketSlot` 对齐。两者表示同一绝对瞬间，但并非都返回 UTC location：`startOfDisplayDay` 保留显示时区 location，`bucketSlot` 返回 UTC location，因此不能把两者当作同一个 `time.Time` map key；查询比较按 UTC 瞬间进行。时区名缺失或无法解析时回退到 `Asia/Shanghai`，不回退到 UTC。
- enqueue parse job 失败不会让请求失败（只记 warn）；cassette 写入失败会向上返回错误，是可观测的。

| 类别 | 内容 | 说明 |
| --- | --- | --- |
| 可由 cassette 重算 | `logs` 索引、`trace_observations`、`trace_findings`、`analysis_runs`、`session_summaries`、`session_projects`、`parse_jobs` / `analysis_jobs` 账本状态 | 派生数据，可清空重建；reparse 结果幂等（节点树不落库，详情视图按需从 cassette 重解析）。已退役的 `parser_versions` 不再写入，新库不建；旧库非空时保留为历史表 |
| 由写入路径增量维护 | `session_summaries` / `session_projects` | 两者都是整会话派生读模型：业务写入（`logs` 索引/用量更新、观测与项目事实）在**同一数据库事务**里向 `derived_refresh_pending` upsert `(kind, session_id)` 待刷新标记（`revision`/`attempts`/`next_attempt_at`/`last_error`），不依赖进程内队列。`serve` 调 `Store.StartDerivedRefresh()` 后后台 worker 批量消费（按 session 合并；同一 session 每批每种 kind 只重建一次；失败保留标记并按 `attempts` 退避重试；更新按捕获的 `revision` 条件执行，避免旧重建覆盖新写入或丢标记）。写入直接唤醒 worker，2 秒 `store.DerivedRefreshInterval` 是漏唤醒与重试兜底。此时读取端（`ListSessionPage`、`GetSession`、`GetSessionProject`、`ListSessionProjects`、`ListProjects`）不再自己 drain，页面渲染不会为整会话重建买单，最多观察到亚秒级滞后（表现为某次请求暂时未计入会话合计，不会是错误或自相矛盾的行）。没有启动 worker 的调用方（测试、无服务器的 CLI 命令）保持同步语义：这些读取入口先 drain，因此读与它之前的写立即一致。`Store.Close()` 先停 worker 再同步 drain；刷新失败时标记留在表里，下一次 `serve` 启动或同步读取会重试，不会丢失。`Sync` 遍历结束后 drain 一次。与 logs 的漂移用 `trajecta db summary rebuild sessions` 修复 |
| 持久化状态（非 cassette 可推导） | channel/upstream 配置与模型目录、`app_settings`（如 `channels.initialized`、`routing.settings`）、`users` / `api_tokens`、`responses` / `response_items`、`request_audits` / `execution_events` / `tool_call_audits`、遮蔽审计待办账本 `credential_mask_audit_pending`（与 trace 索引同事务写入，未结算行在重启后由待办 worker 继续补写）、管理操作审计 `operation_audit_logs`（append-only 证据；普通写入仅 insert/list，唯一删除路径为显式 `db cleanup operation-audits --apply`；随 `trajecta export`/`import` 整表迁移且导入不覆盖已有行；应用层守卫测试防回归，数据库无 trigger/约束）、本地 channel secret 加密密钥 | 需要独立备份 |
| 可由 cassette 回填的索引字段 | `upstream_exchanges` 的 exchange metadata | `analyze backfill-exchanges` 只回填 DB 索引，不重写 cassette；`logs` 只作为推断输入被读取，不会被写入 |
| 跨部署迁移 | 上述「持久化状态（非 cassette 可推导）」与原始 cassette | `trajecta export` 打包、`trajecta import --apply` 合并；见 [导入与导出](./IMPORT_EXPORT.md) |

重算命令（均为当前可用子命令；`analyze reparse` / `scan` / `repair-usage` / `reanalyze` / `batch` 在 cobra 里是 `Hidden`，`--help` 列出 `backfill-exchanges`、`recover-stuck`、`refresh`、`regroup-findings`、`scan-cassettes` 与 `session`）：

```bash
trajecta analyze reparse --trace-id <id>
trajecta analyze scan --trace-id <id>
trajecta analyze reanalyze --trace-id <id>   # 或 --session-id <id>
trajecta analyze repair-usage --trace-id <id> [--rewrite-cassette]
trajecta analyze backfill-exchanges [--dry-run]
trajecta analyze session --session-id <id>
trajecta analyze batch --all --limit 1000    # 或 --trace-id/--request-id/--session-id/过滤器
trajecta analyze refresh --all
trajecta analyze regroup-findings [--apply] [--limit 200] [--sleep 50ms] [--trace-id <id>]
trajecta analyze recover-stuck [--older-than 30m] [--action requeue|fail] [--kind all|parse|analysis] [--limit 100] [--apply]
trajecta db summary rebuild sessions [--session-id <id>]
trajecta db cleanup requests --status 404 [--apply] [--keep-cassettes]
```

`analyze recover-stuck` 是 `running` 卡死行的显式手动恢复出口：默认 dry-run 报告队列快照（最老 `queued` 等待与超过默认 30 分钟阈值仍 `running` 的解析/分析数量）和候选行；`--apply` 才把超过 `--older-than` 的候选重新入队（`parse_jobs` 重置 attempts 与 `last_error`；`analysis_jobs` 保留 attempts 所有权令牌）或标记失败（`--action fail`），并写 `analysis.recover_stuck` 操作审计。命令只写账本，不启动消息后端，也不删除数据；重新入队的行由 `serve` 的 relay 补发。系统不会自动抢占或回收 `running` 行。详细语义见 [异步消息与任务队列](./NATS_QUEUE.md) 的「手动恢复卡死任务」。

`db summary rebuild` 当前只有 `sessions` 一个子命令（从 `logs` 重建 `session_summaries`，支持 `--session-id` 与 `--dry-run`）；`overview` 子命令已移除，`overview_metric_*` 两张表也不再被读写（Postgres 由迁移 `20261009120000_drop_overview_metric_tables` 正式 DROP，新库不会建表；SQLite 启动 schema 早已不再创建）。

`db cleanup requests` 用来清掉误报或探活产生的错误请求（例如模型未启用时的 404），并同步修掉它们的派生统计。选择器是 `--status <code>`（可重复或逗号分隔）、`--failed`（所有非 2xx，或 2xx 但记了 `error_text`）或 `--trace-id <id>`，至少给一个；`--session-id` / `--model` / `--endpoint` / `--upstream` / `--since` / `--until` / `--limit` 只做收窄。状态选择只匹配 client-visible 的 `logs` 行（`exchange_kind` 为 `''` / `entry` / `proxy`），命中的请求会连同它的 `exchange_kind='model'` 子 exchange 一起删；显式 `--trace-id` 则绕过这个限制，可直接删一条子 exchange。`--apply` 在同一个事务里删除 `upstream_exchanges`、`trace_observations`、`trace_findings`、`trace_resources`、`credential_mask_audits`、`credential_mask_event_states`、`analysis_runs`、`parse_jobs`、`target_type='trace'` 的 `analysis_jobs` 与孤立的 `resources` 目录行，随后按受影响 session 重建 `session_summaries`（最后一个可见请求被删掉的 session 汇总行会一起消失）与 `session_projects`（最后一个带声明的 trace 被删掉时该会话的项目归属一起消失）；`trace_projects` 与资源关系一样属于可重建的 trace 派生表，随删除一起清掉。cassette 文件是唯一事实源，删除它才不会被下一次手动对账/扫描（`cassettes reconcile --apply` 或 `analyze scan-cassettes --apply`）重新索引回来，所以 `--apply` 默认同时删除对应的 `.http`（带输出目录包含性与 `.http` 后缀校验）；`--keep-cassettes` 只清库。`--purge-references` 还会删除指向这些 trace 的 `system_events`，以及旧库遗留的 `dataset_examples` / `scores` 引用行（默认保留，`system_events` 与 `db secret-mapping prune --purge-audits` 的取舍一致）。eval 功能已整体退役：新 SQLite 库不再建 `datasets` / `dataset_examples` / `eval_runs` / `scores` / `experiment_runs` 五张表；Postgres 历史迁移仍会建表，但迁移 `20261231235900_drop_retired_schema` 会在五表全空或不存在时一起 DROP，任一表有行则五表全部保留（迁移成功，由运维导出并自行处置）。清理前会先查表是否存在（SQLite `sqlite_master` / Postgres `information_schema`），表不存在时按零引用处理、不报错；无论是否清理，报告里的 `reference_counts` 都会给出实际存在的引用表仍指向被删 trace 的行数，未加 `--purge-references` 时还会带一条 warning。`request_audits` / `execution_events` / `tool_call_audits` / `responses` 是 Responses runtime 的持久化审计与状态，不按 trace 派生，本命令不动它们。写库前建议先停 `serve`，SQLite 在运行中可能因文件锁失败。

`analyze batch` 支持 `--repair-usage`、`--reparse`、`--scan`、`--enqueue`、`--rewrite-cassette`、`--workers`、`--limit` 以及 `--provider` / `--model` / `--status` / `--observation` 等过滤器；`analyze refresh` 固定执行 reparse + scan（没有 `--reparse` / `--scan` 开关），另支持 `--repair-usage`、`--rewrite-cassette`、`--enqueue`、`--workers`、`--limit` 与同样的过滤器。对历史 cassette 的 usage repair 默认只修 DB 指标，只有显式传 `--rewrite-cassette` 才会重写 V3 prelude；重写先校验版本并在内存生成完整内容，再以临时文件 + rename 原子替换（保留原权限）成功后才更新 `logs`，写库失败会原子恢复原 cassette；V2 cassette 拒绝重写且不修改 `logs`。

`analyze regroup-findings` 是审计页“一个敏感值一张卡、卡内多个可跳转位置”的一次性历史回填。它挑选 `trace_findings` 里仍是空的 `credential_leak` / `pii_leak` 指纹（`match_hash`，历史行或本地密钥轮换清空后的行），逐条重解析 cassette、重跑检测器并重写该 trace 的 findings：值得到按本地密钥派生的指纹（跨消息同值合并成一张卡），父子节点的重复行折叠到更精确的那个节点。它只写 `trace_findings`——不写 observation、不刷派生索引、不产生 analysis_job；默认 dry run，`--apply` 才落库，`--limit` 限制单次处理量，`--sleep` 在 trace 之间让出数据库（默认 50ms）；Postgres 上可以跟在运行中的 `serve` 后面跑（它只写 `trace_findings`，与解析 worker 相同形状、后写者覆盖），SQLite 仍是单写者，建议先停 `serve`。处理过的 trace 会离开候选集，重复执行即从中断处继续；`--trace-id` 可点名处理（含已处理过的），`--all` 则对所有仍有 findings 的 trace 重算——包括已经带指纹、但由更早的检测器版本写入的行。`tool_error` / `provider_safety_block` 这类整节点 finding 本来就没有匹配跨度，不会被选中，也就不会让一次回填永远跑不完。

## 数据体积与归档策略

- 语义节点树不落库：Protocol/详情视图在打开单条 trace 时用 `observeworker.ReparseTrace` 从 cassette 实时重解析（见 `internal/monitor/server_traces.go` 的 `handleTraceObservation`），数据库只保留 `trace_observations` 的紧凑摘要；没有独立的 blob 或 sidecar 存储，原始字节只保留在 cassette，多模态数据只索引 metadata。
- 应用库只存索引与聚合：`logs` 存路径、长度与指标，`request_audits` 存 `body_preview`/`body_sha256` 等摘要字段，不存完整 body。
- `semantic_nodes`（旧数据的 115 GB 量级来源）已由迁移 `20261111000000_drop_semantic_nodes` 正式 DROP：新库不再建表，已有旧库升级时数据随表一并删除（down 迁移只重建空表，不恢复数据，不可逆）。运行时代码、必需表检查与任何命令都不再读写该表；删除前请确认已有备份，因为删掉后只能靠重解析 cassette 重建，而新版代码本身已不再落这张表。
- `overview_metric_buckets` / `overview_metric_bucket_members` 已由迁移 `20261009120000_drop_overview_metric_tables` 正式 DROP，同样只重建空表。
- `upstream_targets` / `upstream_models`、`channel_configs.allow_unknown_models`、`parser_versions` 与 eval 五表由迁移 `20261231235900_drop_retired_schema` 清理：前两张遗留投影表与 `allow_unknown_models` 列无条件 DROP；`parser_versions` 只在为空时 DROP，有历史行则保留表但运行时不再写；eval 五表只在全部为空或不存在时一起 DROP，任一表有行则五表全部保留、迁移不失败（旧数据由运维备份后自行处置）。SQLite 新库根本不创建这些结构，旧 SQLite 库在启动时由 `pruneRetiredSchema` 按同一安全规则清理（遗留投影表与列无条件移除；`parser_versions`/eval 表有数据保护）。down 迁移只为这些表重建空表并恢复该列，不恢复已 DROP 的数据。
- **cassette 永不静默截断**：cassette 是事实源，记录原始 HTTP 交换（含凭据与用户内容），不得为了适配容量预算而静默截断、加密或改写。容量与保留策略必须是显式的运维配置（`trace.response_body_limit_bytes`、`trace.retention_days`、`trace.min_free_bytes`）；磁盘不足时停止记录并输出告警/事件，而不是丢弃尾部字节。预检查通过后的写满（`ENOSPC`/`EDQUOT` 及平台等价错误）归类为 `write_no_space` 容量事件并清理半成品文件，不留下截断 cassette；本地 Responses entry 的 separator/header/body、透传响应写入、synthetic/辅助直写与内部 model call 响应写入失败同样删除半成品、清空录制句柄且不提交/不索引（本地 entry `writeBody` 继续置 `Meta.Error` 并记日志；辅助失败行仍返回原有错误；内部 model call 响应写失败使该 model call 失败并经 `runtime.RecordingWriteError` 只向客户端返回稳定 500 `internal_error`/通用文案，不暴露路径/errno），非容量写失败或删除失败记日志并写 `recording_write_failed` 事件（事件路径/原因按 `redaction.MetadataText` 脱敏）；客户端断开或上游读错误保留合法前缀 cassette；容量压力只告警和拒绝录制，不删除已有 cassette，释放空间需在确认后手动执行 `trajecta db cleanup retention`（默认 dry-run，`--apply` 才删除）。保护访问面（文件权限、传输、鉴权）才是正确的缓解手段。
- cassette 是唯一事实源，归档或删除 cassette 会同时失去 replay 与 detail 能力；只要 cassette 还在，DB 索引与派生行可以重建（`migrate --rebuild-index`、`analyze refresh`）。
- `credential_mask_audits` 是这张规则的一个例外，两点都要知道：它是**按 trace** 保存真值与假值的表，假值由进程内 vault 生成、cassette 只记原始请求体，所以删掉这些行之后**无法重建**；反过来，它每天只随真正被改写的请求增长（每个被替换的值一行），量级远低于 `logs`，因此没有自动保留策略。长期保留真值是一项有意的运维取舍：需要缩短留存时按 `detected_at` 手工删除即可，删行不影响 replay 与 trace 详情。`db cleanup requests` 删除 trace 时会连同其 `credential_mask_audit_pending` 待办行一起清理，避免待办 worker 之后为已删除的 trace 重新写出审计行。终表写入完成后待办行在同一事务删除；失败/中断遗留的待办行由 `serve` 的待办 worker 继续重试（事件丢失或过期不再造成审计永久缺失）。
- `{{output_dir}}/secret_mask_mappings.db` 是遮蔽映射的 bbolt 文件，保存真值与假值、按真值去重，默认开启（`secret_masking.mapping_store`）。它和 cassette、审计表一样按凭据级别对待：用 `trace_index.secret` 加密（无本地密钥时为明文），`0600`，不能跨机器共享，同一目录只能被一个进程打开（bbolt 排他锁）。备份时与 SQLite DB、`.http` 目录一起备份，但要在进程停止时复制或用文件系统快照——运行中直接 `cp` 一个 bbolt 文件可能拿到不一致的页。删除它不影响已有 cassette 与审计行，只影响重启后能否复用旧假值。停 serve 后可用 `trajecta db secret-mapping stats|list|delete|prune|compact` 查看与清理它（默认 dry-run，`--apply` 才落盘；`prune --rule <规则名>` 从 `credential_mask_audits` 找真值再删映射，`compact` 用于回收 bbolt 不归还的空间），细节见 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md)。
- 显式选择的 SQLite DB 默认位于输出目录内，备份时应把 SQLite DB、`secret_mask_mappings.db` 与 `.http` 目录一起备份；Postgres 备份与归档策略见 [Postgres 运维](./POSTGRES_OPERATIONS.md)。
- `db migrate status --check-db` 对 SQLite 是只读的：不会创建缺失文件、不会修复 drift、不会重写用户数据。手工修复前先备份 SQLite DB 与 `.http` 目录。

## 备份、恢复与应急顺序

按恢复优先级备份，复制 bbolt 映射文件或 SQLite 文件时必须先停 `serve`，运行中的 `cp` 可能拿到不一致的页；Postgres 用 `pg_dump`/PITR/快照，cassette 目录用文件系统快照或停机后复制：

1. 应用数据库（Postgres 或显式选择的 SQLite）与本地密钥环（`trace_index.keys.json` 权威含退役 key、`trace_index.secret` 活动兼容 key，权限 `0600`）；数据库无法由 cassette 重建的用户/Token、渠道与模型配置（含 `channel_credentials` 里的额外 API key）、Responses 状态、`credential_mask_audits`、`operation_audit_logs` 都在这里。
2. `trace.output_dir` 的 cassette 目录（目录 `0700`、文件 `0600`）与 `secret_mask_mappings.db`（`0600`）；记录当时的 `db migrate status --check-db` 与 build/commit。

恢复顺序：先恢复数据库与密钥环，执行 `db migrate status --check-db`（Postgres `schema_migrations` dirty 或 SQLite 半应用时，先备份并按 [Postgres 运维](./POSTGRES_OPERATIONS.md) 的检查/恢复清单与只读检查结果人工处理，不强行修复或自动 force），再恢复 cassette 目录与 `secret_mask_mappings.db`（停机状态），最后启动 `serve`。`serve` 启动时**不会**自动扫描 cassette 目录；若恢复的索引缺失或与 cassette 不一致，停 `serve` 后运行 `trajecta analyze scan-cassettes --apply`（补齐索引与 `backfill` 解析账本）或 `trajecta cassettes reconcile --apply`（索引对账并以 `fresh` 车道入队），再启动 `serve`；`scan-cassettes` 会对不完整片段（fragment）与不可读文件给出分类计数/警告而不修改文件。随后抽查 Monitor 的 trace 详情、遮蔽映射与渠道探测；派生索引需要时可用 `trajecta analyze backfill-exchanges` 与 `trajecta db summary rebuild sessions` 补齐。

嵌入式 NATS 队列的 `{{output_dir}}/queue` 是 JetStream 投递状态（含任务与持久事件），不是任务事实源：`parse_jobs`/`analysis_jobs` 在应用数据库，`queued` 行在 `serve` 启动后可由 relay 重新发布。可以随 `trace.output_dir` 一起快照，但停机期间丢弃它不会丢失 `queued` 任务；处于 `running` 的行不会由 relay 补发，恢复队列存储后仍可能停留在 `running`，需要按 [异步消息与任务队列](./NATS_QUEUE.md) 的恢复说明显式重分析/重新入队。遮蔽审计的待办行与 trace 索引同在应用数据库的 `credential_mask_audit_pending`：`mask.audit` 事件或队列存储丢失、过期不会丢审计，重启后的待办 worker 会补写；只有待办行与终表行都已不存在（数据库回滚或人工删除）时才无法重建。`queue.backend: memory` 不使用该目录，进程退出即丢弃所有队列/事件状态（待办账本仍在应用数据库，重启后由待办 worker 继续处理）。若使用外部 NATS，其持久化与备份由该 NATS 部署负责。

磁盘满应急：

1. 容量不足时录制 fail-closed：写满（`write_no_space`）或读不到余量会停止该次录制并清空半成品，超过 `trace.response_body_limit_bytes` 则在 finalize 删除并写 `response_body_too_large`；**不会自动删除任何已有 cassette**。
2. 停止 `serve`，分别检查 `trace.output_dir` 所在卷与数据库卷的剩余空间；不要在运行中直接删文件或改索引。
3. 只在确认并备份后显式释放空间：`trajecta db cleanup retention --apply`（按 `logs.recorded_at` 级联删除并只删目录内 `.http`）或 `trajecta db cleanup requests --apply`（定向清理）；也可以把输出目录迁到更大的卷。不要用 `migrate --rebuild-index` 去“修复路径”——它会重建 `trace_id`，让派生分析失联。
4. 重启 `serve` 后确认容量事件出现恢复或不再新增 `write_no_space`；如需检查不完整 cassette，停 `serve` 后运行 `trajecta analyze scan-cassettes`（默认 dry-run）查看 `fragments` 计数与警告（`serve` 启动不再自动扫描）。

密钥轮换与演练：命令与完整语义见 [开发指南](./DEVELOPMENT.md) 的本地密钥管理一节与 [隐式状态机](./STATE_MACHINES.md) 的本地密钥轮换；执行顺序是 `db secret status` → `db secret export --out <backup>`（`0600`）→ 备份数据库与 `secret_mask_mappings.db` → `db secret rotate --yes`。轮换先把新旧 key 写入 keyring 再重加密 `channel_configs` 的 API key/敏感 header、`channel_credentials` 的额外 API key 与 `credential_mask_audits`，并清空 `trace_findings.match_hash`；旧 key 保留，因此中途崩溃或旧密文仍可读，旧 `secret_mask_mappings.db` 值仍可解密（索引 HMAC 用活动 key，查不到时逐行解码）；Monitor JWT 由活动 key 派生，重启后现有 Monitor 登录会失效（需重新登录，属预期）。演练清单：

- [ ] 在隔离环境恢复过“数据库 + 密钥环 + cassette + 映射文件”，并打开一条历史 trace。
- [ ] 明确 `trace_index.keys.json` 丢失后已存渠道凭据不可恢复，需要重新录入；备份包含退役 key。
- [ ] 在预发环境执行过一次 `db secret rotate --yes`，确认渠道探测/代理请求正常、`credential_mask_audits` 仍可读、Monitor 重新登录后可用；多 key 渠道的额外 key 在轮换后仍能正常接力（输出里的 `credential_keys` 数量符合预期）；迁移映射或旧密文清理前不删除退役 key。
- [ ] 演练过磁盘满处理：知道先停 `serve`、只通过显式 `--apply` 清理、并核对 `capacity`/`write_no_space` 事件。

## 故障处理

- **cassette 写入失败**：recorder 向上返回错误，不会静默吞掉；此时该请求不会出现在索引中。
- **收到 SIGTERM / SIGINT**：`serve` 先停止接受新连接并排空在飞行中的请求（最长 30 秒），随后排空 recorder 的 finalize 队列（`handler.FinalizeRecordings`，最长 `recorder.FinalizeTimeout` 30 秒）。代理请求路径只把完成的录制投入有界后台队列（`internal/recorder/finalize_queue.go`：2 个 worker、深度 256，队列满时回退到请求内联完成，不丢录制），finalize 才负责补前导、写 `logs` 行（同时写 `credential_mask_audit_pending`）、入队 parse_job，并在发生遮蔽时发布 `mask.audit` 事件。HTTP 排空并完成 finalize 后，`serve` 取消后台上下文并等待 relay、三个消费车道（两个解析事件流 + `analysis` 任务）、回填 planner、遮蔽审计事件消费者、遮蔽审计待办 worker、通知桥接与一次性对账 goroutine 退出；被中断的 handler 按解析/重分析的中断路径释放账本状态且不 ack 消息/事件；之后关闭消息后端（NATS 嵌入式模式等待进程内 NATS server 停止，内存后端丢弃剩余状态），停掉派生刷新 worker 并同步排空 `derived_refresh_pending`（`Store.FlushDerivedRefresh`），最后关闭 store。正常停机时能完成的派生重建会落库；重建失败或未来得及处理的标记保留在数据库里，下一次 `serve` 启动（worker 立即扫描）或未启用 worker 的读取会重试，不会丢失。未结算的 `credential_mask_audit_pending` 行留在应用数据库，下次启动由待办 worker 继续处理。cassette 是 record-first 写的，若在补前导之前进程被直接杀掉（强杀，或在排空过程中再次收到信号立即结束），文件既不是 V3 也没有 V2 的定长头，无法修复（将要成为前导的元数据只存在于内存中），等于这笔录制（连同已经付过的上游费用）丢失；`serve` 不再自动运行 `Store.Sync`，这类不完整文件由手动 `analyze scan-cassettes` 报告（计入 `fragments` 并给出警告，不修改文件）或 `cassettes reconcile` 的 `Sync` 路径以 `Cassette files are incomplete and were skipped` 记入日志，不再静默跳过。超过 30 秒仍未结束的请求会被丢弃；再收到一个信号立即结束进程。
- **parse failed**：`parse_jobs.last_error` 记录失败；trace 仍出现在列表里，Monitor 显示 Raw 可用、Protocol 不可用、Audit 可能未运行。用 `analyze reparse --trace-id` 重试。达到 `parse_max_attempts` 后状态为 `failed` 并写系统事件；失败未到上限时由 NATS 延迟重投（内存后端按短延迟重投，不持久）。
- **analysis failed**：`analysis_jobs.last_error` 记录失败；Monitor 显示 Protocol 可用、Audit 部分可用。用 `analyze reanalyze` / `analyze scan` 重试。
- **入队/发布失败**：账本写入失败才会使入队失败或回滚；任务行已提交但队列/事件发布失败只记录 warning，不影响 trace list 与客户端请求，`serve` 的 relay 会重新发布 `queued` 行；遮蔽审计发布失败回退进程内旁路队列，且即使事件彻底丢失/过期/达 `MaxDeliver`，`serve` 的遮蔽审计待办 worker 也会从 `credential_mask_audit_pending` 补写（审计行与系统事件同事务，失败按指数退避重试）。涉及队列连通性时检查 `serve` 启动日志（`Task queue started` / `Failed to start task queue`）、`queue.backend`、NATS 模式下的 `queue.mode`/`queue.nats.url` 与嵌入式存储目录权限；NATS 队列存储丢失时 `queued` 行仍可补发，`running` 行的恢复见 [异步消息与任务队列](./NATS_QUEUE.md)。
- **数据库/迁移不可用**：`auto_migrate: true` 时迁移失败会让 `serve` 直接退出；`AutoMigrate:false` 时 Postgres store 打开会校验必需迁移，schema 不完整同样拒绝启动，而不是带病运行。

## 明确不支持的生产能力

- 公共多租户 relay、计费、订阅或配额转售平台：明确不做。
- 协议转换默认开启（`router.selection.protocol_conversion: true`），默认引擎为 XIR，原生候选始终优先；仅当没有可选原生候选时，对非流式 chat/messages/gemini 请求兜底转换。`/v1/responses` 不走转发转换，可原生直通或由本地运行时处理；流式转换不支持。具体能力与限制见 [协议转换](./PROTOCOL_CONVERSION.md)。
- 对所有 upstream 的 native Responses 语义介入：未实现；当前本地 Responses runtime 以 OpenAI 兼容 Chat Completions 为后端。
- 独立的 Postgres auth 迁移命名空间：未实现；auth 表仍共享应用迁移集，`auth migrate down` 被阻止。
- SQLite 版本化应用迁移：未实现；SQLite 只在显式选择时作本地启动建表，生产唯一版本化路径是 Postgres。
- `db migrate down` 与 `auth migrate down` 的回滚：`db migrate down` 非 dry-run 直接拒绝，生产为前向迁移。
- SQLite → Postgres 的隐式/自动数据迁移：不存在；必须由运维显式运行 `trajecta upgrade db`（dry run 默认，`--apply` 才写入），细节见 [从 llm-tracelab 迁移](./LEGACY_MIGRATION.md)。
- `file` / `code` / `computer-use` 的真实 hosted tool 执行生命周期：未实现（MCP hosted tool 执行已实现并接入）。
- `external_command` function executor 的 root/容器级沙箱：未实现；当前只有绝对命令、允许目录、工作目录与 root 拒绝等审计化首版约束。
- 多实例与高可用：未实现；当前单实例部署。没有跨 `serve` 实例的严格单飞、leader 选举或队列镜像；external NATS 模式只把 broker 移到外部进程，不改变单实例边界；事件按消费组 fan-out 仅解决单实例内的事件分发，不提供跨实例严格单飞。详见 [异步消息与任务队列](./NATS_QUEUE.md)。

## 运维检查清单

部署自检只列容器内的部署特定入口：

```bash
docker compose -f docker-compose.yml run --rm --entrypoint /app/bin/trajecta trajecta -c /app/config/config.yaml config inspect
docker compose -f docker-compose.yml run --rm --entrypoint /app/bin/trajecta trajecta -c /app/config/config.yaml doctor --check-db
```

- `doctor --probe-providers` 会显式发起网络探测；默认检查保持保守，不应静默访问 upstream provider。
- `db migrate status --check-db`、`auth migrate status --check-db`、`db migrate optimize-indexes`、`analyze backfill-exchanges` 与基线采集脚本等 Postgres 只读运维入口由 [Postgres 运维](./POSTGRES_OPERATIONS.md) 维护，本文不重复。
- 升级流程：先对目标库执行 `db migrate up`，记录 build 与迁移版本，再 `serve`；不要用 `client.Schema.Create` 作为生产发布手段（没有版本历史与回滚路径）。
- 生产运维应把 Postgres auth 命名空间视作与应用共享；只读核对入口同样见 [Postgres 运维](./POSTGRES_OPERATIONS.md)。
- 相关文档：[架构总览](./ARCHITECTURE.md)、[观测与审计](./OBSERVATION_AND_AUDIT.md)、[Responses 运行时](./RESPONSES_RUNTIME.md)、[Monitor 指南](./MONITOR_GUIDE.md)、[MCP 指南](./MCP_GUIDE.md)、[代理使用示例](./PROXY_USAGE_EXAMPLES.md)、[开发指南](./DEVELOPMENT.md)、[实现状态](./IMPLEMENTATION_STATUS.md)、[协议参考](./protocol-reference/README.md)。
