# PostgreSQL 运维手册

本文档面向 Trajecta application database 的 PostgreSQL 生产/准生产运维：只读基线采集、pg_stat_statements 基线、并发索引变更、查询调优、派生 summary 维护、回填与灰度读、分区归档和锁排查。

storage model、driver 选择和部署拓扑见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)；稳定 CLI 入口见 [开发指南](./DEVELOPMENT.md)；Monitor 读路径和页面语义见 [Monitor 指南](./MONITOR_GUIDE.md)；audit/observation 表语义见 [观测与审计](./OBSERVATION_AND_AUDIT.md)。

硬性边界：

- raw `.http` cassette 始终是 replay 与详情视图的事实源；数据库只是列表、过滤和聚合的派生索引。
- 本文优化目标是 PostgreSQL application DB；SQLite 仅为 local/dev/test fallback，不是优化对象。
- 不支持用 `db migrate down` 作为生产回滚路径。生产回滚依赖备份恢复、流量回退或审阅过的手工计划。

## 适用范围与前置权限

适用对象：

- PostgreSQL production application DB，检查点 SQL 迁移位于 `ent/postgres-migrations/`。
- Monitor / MCP / CLI 依赖的结构化查询：`logs` trace index、session summary、Responses audit、analysis jobs、system events、routing/channel/model 数据。
- 只读诊断、索引与查询优化、派生 summary、回填、灰度读、分区/归档。

建议把只读诊断连接与受控 DDL 连接分离，并显式设置 DSN：

```bash
export TRAJECTA_DATABASE_DSN='postgres://...'
psql "$TRAJECTA_DATABASE_DSN" -v ON_ERROR_STOP=1
```

改动前先确认迁移状态（Postgres 下两个命令都读取共享的 application `schema_migrations` namespace）：

```bash
trajecta -c config/config.yaml db migrate status --check-db
trajecta -c config/config.yaml auth migrate status --check-db
```

两者应报告 schema 健康且 non-dirty。若处于 dirty 状态，先处理迁移一致性，不进入优化流程。

## 基线采集（表大小、dead tuples、索引使用、invalid index、数据分布）

完整查询以 [`scripts/postgres-baseline.sh`](../scripts/postgres-baseline.sh) 为唯一执行源：

```bash
TRAJECTA_DATABASE_DSN='postgres://user:pass@host/db?sslmode=require' \
  BASELINE_WINDOW='7 days' \
  scripts/postgres-baseline.sh /tmp/trajecta-postgres-baseline.txt
```

脚本读取 `TRAJECTA_DATABASE_DSN`，回退 `DATABASE_URL` 或 libpq `PG*`；`BASELINE_WINDOW` 默认 `7 days`。基线用于比较表/索引体积、dead tuples、索引扫描、invalid index 与近期数据分布。采样时记录实例版本、统计重置时间、窗口与流量规模，不把旧实例测量值当作目标阈值。

扩展检查时按当前 schema 选择表：`logs`、`trace_observations`、`trace_findings`、`parse_jobs`、`analysis_jobs`、audit 表及渠道配置。不要复制已退役 `semantic_nodes`、eval 表或旧投影表的调优操作到新库。

## Monitor 系统页（内置基线视图）

Monitor 的 `/system` 页面（管理员可见）提供了本节基线的在线版本，`GET /api/system/db` 一次请求即读取：`pg_database_size` 与 `pg_stat_database` 的命中率/temp/deadlock/事务计数、`pg_stat_activity` 的连接分布与最久运行语句、`public` 下最大的关系、`pg_stat_user_indexes` 的未使用索引（`idx_scan = 0`，按大小）与读放大最严重的索引、`pg_stat_user_tables` 的热表、检查点计数与 `pg_settings` 的关键参数。

采集纪律（改动这一页时必须保持）：

- 只读：全部语句在一条 `BEGIN ... READ ONLY` 事务内执行，最后回滚；页面与测试都不得执行 `EXPLAIN`、`EXPLAIN ANALYZE`、`VACUUM`、`ANALYZE` 或任何写语句。
- 有界：事务内 `SET LOCAL statement_timeout = 2000`，外层 `context.WithTimeout(5s)`，每个列表 `LIMIT 20`，`pg_stat_activity.query` 先 `left(query, 4000)` 再由 Go 侧脱敏并截断到 500 字符。
- 分节失败不整体失败：单节错误进入响应的 `warnings`，其余分节照常返回。
- 非 Postgres 驱动返回 HTTP 200 且 `supported=false`、`unsupported=true`，不返回 5xx。

检查点计数在 Postgres 17 上来自 `pg_stat_checkpointer`（`num_timed`/`num_requested`）；`pg_stat_bgwriter.checkpoints_timed`/`checkpoints_req` 在这些版本已不存在，响应里的 `source` 字段标明实际来源。

应用侧的慢语句采集默认关闭，由 `debug.slow_query_threshold`（`TRAJECTA_DEBUG_SLOW_QUERY_THRESHOLD`，默认 `0`）控制：为 0 时不包装、不记录，热路径没有额外开销；设为正数（例如 `"200ms"`）后记录超过阈值的语句，保存在容量 50 的进程内环形缓冲区中，语句先脱敏再截断到 500 字符。它记录的是应用发出的语句文本，不依赖 `pg_stat_statements` 扩展。

profiling 由 `debug.pprof_enabled`（`TRAJECTA_DEBUG_PPROF_ENABLED`，默认 false）控制；为 true 时 `net/http/pprof` 挂载在 Monitor 的 `/debug/pprof/`，为 false 时该前缀返回 404。

## pg_stat_statements 基线与热点查询

启用要求：实例需加载扩展；托管数据库若要求在参数组配置 `shared_preload_libraries = 'pg_stat_statements'`，需按平台流程滚动重启，不要在没有变更窗口时临时重启生产库。

```sql
CREATE EXTENSION IF NOT EXISTS pg_stat_statements;
```

建议参数：

```text
pg_stat_statements.track = all
pg_stat_statements.max = 10000
track_io_timing = on
```

基线至少覆盖一个完整业务峰谷周期：低流量环境建议 24 小时，高流量环境至少 2 小时峰值窗口。采样开始记录时间戳并重置（reset 有副作用，仅在明确开始窗口时执行）：

```sql
SELECT now() AS baseline_started_at;
SELECT pg_stat_statements_reset();
```

总耗时最高的 SQL：

```sql
SELECT
  queryid,
  calls,
  ROUND(total_exec_time::numeric, 2) AS total_exec_ms,
  ROUND(mean_exec_time::numeric, 2) AS mean_exec_ms,
  ROUND(max_exec_time::numeric, 2) AS max_exec_ms,
  rows,
  shared_blks_hit,
  shared_blks_read,
  shared_blks_dirtied,
  temp_blks_read,
  temp_blks_written,
  LEFT(query, 500) AS query_sample
FROM pg_stat_statements
WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
ORDER BY total_exec_time DESC
LIMIT 30;
```

平均耗时最高的 SQL（过滤低频噪声）：

```sql
SELECT
  queryid,
  calls,
  ROUND(mean_exec_time::numeric, 2) AS mean_exec_ms,
  ROUND(max_exec_time::numeric, 2) AS max_exec_ms,
  ROUND(total_exec_time::numeric, 2) AS total_exec_ms,
  rows,
  LEFT(query, 500) AS query_sample
FROM pg_stat_statements
WHERE calls >= 10
  AND dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
ORDER BY mean_exec_time DESC
LIMIT 30;
```

读指标：

- `total_exec_time` 高：整体成本高，常见于列表、overview、sessions 聚合。
- `mean_exec_time` / `max_exec_time` 高：用户可感知慢查询或偶发执行计划问题。
- `shared_blks_read` 高：缓存命中不足或索引不匹配。
- `temp_blks_written` 高：排序/聚合/hash 溢出，检查 `work_mem`、索引顺序或 summary 设计。
- `rows/calls` 远高于页面大小：过滤条件或分页策略有问题。

`shared_buffers` 属实例侧参数，应用不会设置它（仓库里没有 `shared_buffers` / `effective_cache_size` 配置项）。参考实例的 117 GB 数据库仍沿用默认 `shared_buffers = 128 MB`，缓存命中率约 **87.83%**，`pg_stat_statements` 里高成本的列表/overview 查询因此反复读盘（`shared_blks_read` 高）。这是运维侧最值得优先调整的一项：专用主机上的常见起点是把 `shared_buffers` 提到内存的约 25%，并同时把 `effective_cache_size` 设为内存的约 50–75%，比逐条查询调 `work_mem` 更根本；改后需重启（托管实例走参数组），并重新采样基线确认命中率与 top SQL 的变化。

Trajecta 热表优先级：

- `logs`：trace list、session list、overview、model/provider/time filters。
- `request_audits`、`execution_events`、`upstream_exchanges`、`tool_call_audits`：Responses audit 与 exchange correlation。
- `credential_mask_audit_pending`：遮蔽审计待办账本（与 trace 索引同事务写入，待办 worker 每 2 秒按 `next_attempt_at`/`created_at` 扫描并随终表结算删除；索引 `credentialmaskauditpending_created_at`）。
- `analysis_jobs`、`analysis_runs`、`trace_observations`、`trace_findings`、`system_events`：重分析、findings、Monitor summary。
- `channel_configs`、`channel_credentials`、`channel_models`、`model_catalog`、`model_aliases`：routing/model 管理读路径（`channel_credentials` 在运行时投影与渠道详情读取）。

## 大表聚合与索引诊断

- `work_mem` 按执行节点和并行 worker 分配，不是单条查询总预算。先用 `EXPLAIN (ANALYZE, BUFFERS)` 检查 sort/hash 是否落盘，再调整并行度、内存及容器 `/dev/shm`；不要按历史事故数字直接配置生产。
- 统计信息与真实基数偏离时先 `ANALYZE`，必要时调整列统计目标，比较估计行数与实际行数。数据倾斜需要单独分析。
- `IS NOT DISTINCT FROM` 的执行计划不能直接等同于普通 btree 等值条件；按语义区分 `IS NULL` 与 `=`，在目标 Postgres 版本实测计划。
- 查索引同时看首列、复合顺序、谓词和查询形状，不能只比索引数量。`parse_jobs(trace_id)` 已有迁移，不再作为缺失索引建议；核对实例 migration 状态与实际索引。
- `logs.parent_exchange_id` 用于清理路径的 `IN (...)` 查询（`internal/store/cleanup.go`、`internal/store/trace_query_store.go`），不能以没有 `= ?` 查询推断索引无用。删除任何索引前，覆盖完整业务周期检查统计重置时间、执行计划和写入成本。
- semantic_nodes 已被迁移删除，旧表调优不属于当前运行前提。迁移恢复见 [旧部署迁移](./LEGACY_MIGRATION.md)。
- Compose 的 `postgres` 服务设置 `shm_size: "1gb"`；调整后用 `docker compose -f docker-compose.yml up -d --force-recreate postgres` 重建容器，避免自动叠加本地开发 override。

## 并发索引变更

加索引前必须同时满足：pg_stat_statements 有明确慢 SQL 或高成本 SQL；`EXPLAIN (ANALYZE, BUFFERS)` 证明现有索引未覆盖过滤、排序或 join；候选索引匹配稳定产品查询而非一次性排障；已评估写入放大、索引体积和 vacuum 成本。

内置的安全入口是 `db migrate optimize-indexes`（`--dry-run` 只预览不执行），命令归属与通用行为见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)。该命令要求非空 Postgres DSN，逐条执行非事务的 `CREATE INDEX CONCURRENTLY IF NOT EXISTS`；SQLite 上该命令直接报告 `index_optimization_status: not_applicable` 并以 0 退出（`internal/appdbmigrate` 的 `OptimizeIndexes` 对 SQLite 才会返回 `ErrSQLiteUsesStoreInit`，CLI 在调用前已按迁移模式短路）。当前它只覆盖 `logs` 热点查询，创建以下 5 个索引：

```text
tracelog_recent_client_visible_idx              最新 logs 与分页 trace list（recorded_at DESC, trace_id DESC）
tracelog_session_recent_client_visible_idx      session 详情页与每 session 最新 trace
tracelog_failure_recent_client_visible_idx      最近失败 trace list 与 overview attention failure
tracelog_routing_failure_recent_client_visible_idx  routing failure 分析与列表
tracelog_duration_slow_client_visible_idx       duration DESC 慢请求列表
```

未建这 5 个索引时的实测基线（`logs` 248,164 行 / 388 MB，`shared_buffers` 已预热，`max_parallel_workers_per_gather=0`）：

| 产品查询 | 计划 | 执行时间 |
| --- | --- | --- |
| 最近失败列表（`status_code >= 400` 按 `recorded_at DESC` 取 50） | `Index Scan Backward using tracelog_recorded_at`，`Rows Removed by Filter: 8790`，读 836 页 | 934 ms |
| 慢请求列表（`duration_ms DESC` 取 50） | `Seq Scan on logs`（246,336 行）+ top-N heapsort，读 24,682 页 | 250 ms |
| 最新 trace 列表（`recorded_at DESC` 取 50） | `Index Scan Backward using tracelog_recorded_at` | 0.16 ms |

第三行是反例：同一个 `COALESCE(exchange_kind, '') IN (...)` 过滤，只要排序键是 `recorded_at` 而结果集又是最新的 50 条，现有的 `tracelog_recorded_at` 就已足够——所以这 5 个索引是按查询形态逐个判定后加的，不是「给 `logs` 多加几个索引总没坏处」。

这 5 个索引的收益与代价用一张同形合成表量过（250,000 行 / 202 MB，`ANALYZE logs` 后取三轮 `EXPLAIN (ANALYZE, BUFFERS)` 的最小值）：

| 产品查询 | 只有默认迁移索引 | 加上 5 个 partial index |
| --- | --- | --- |
| 最新 trace 列表（`recorded_at DESC, trace_id DESC` 取 50） | 0.64 ms | 0.45 ms |
| session 详情（`session_id = ?` 取 50） | 2.45 ms | 0.44 ms |
| 最近失败列表（`recorded_at >= ? AND 失败谓词` 取 50） | 71.5 ms | 0.50 ms |
| routing failure 列表（`routing_failure_reason <> ''` 取 50） | 61.2 ms（`Seq Scan`） | 0.48 ms |
| 慢请求列表（`duration_ms DESC` 取 50） | 81.0 ms | 0.49 ms |

前两行说明「已有索引够用」的那一档基本没有变化，后三行才是这 5 个索引存在的理由：默认索引下它们要么靠 `tracelog_recorded_at` 扫掉整个窗口再过滤，要么直接全表扫，加上之后都走 `Index Only Scan`，只读 50 行对应的索引页。

代价同样量了：在 250,000 行 / 202 MB 的表上逐条执行普通 `CREATE INDEX`（版本化迁移与 `db migrate up` 用的形态）合计 **1.98 s 的写入阻塞**，5 个索引合计约 28 MB。因此这 5 个索引留在 opt-in 的 `db migrate optimize-indexes`（`CREATE INDEX CONCURRENTLY`，不阻塞写入）里，而不是进默认迁移路径；生产 `logs` 388 MB，阻塞时间按同比例放大。

overview 的两个百分位查询（`overviewPercentile`：`WHERE <窗口谓词> AND col > 0 ORDER BY col ASC LIMIT 1 OFFSET n`）也顺带量过，结论是**不要**为它们加 `logs(ttft_ms)` / `logs(duration_ms)`：24 小时窗口下这个形状只取 7,007 行、耗时 20.4 ms，单独建 `(ttft_ms)`（239 ms 建索引）与 `(duration_ms)`（250 ms）之后 `EXPLAIN` 的计划与耗时都不变（仍是 partial index 位图扫描 + top-N heapsort，20.2 ms），原因是排序键与窗口谓词没有可用的组合索引时规划器仍偏好小索引加排序。窗口放宽到 30 天时该形状会退化为 83 ms（加 partial index 后 133 ms，因为位图扫描要取回 212,486 行再排序），这属于窗口大小问题而不是索引缺口。

相应的谓词形态：

```sql
CREATE INDEX CONCURRENTLY IF NOT EXISTS tracelog_recent_client_visible_idx
ON logs (recorded_at DESC, trace_id DESC)
WHERE COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy');

CREATE INDEX CONCURRENTLY IF NOT EXISTS tracelog_session_recent_client_visible_idx
ON logs (session_id, recorded_at DESC, trace_id DESC)
WHERE session_id <> '' AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy');
```

设计规则：

- 时间列表通常需要 `(filter_columns..., recorded_at DESC)` 或 `(filter_columns..., created_at DESC)`。
- 只查询非空 session/response/request id 时优先用 partial index；不为低选择性布尔字段单独建索引。
- JSON/JSONB 只有在产品查询稳定后才加表达式或 GIN 索引。
- 新索引名与现有风格一致：`tracelog_*`、`requestaudit_*`、`executionevent_*`、`upstreamexchange_*`、`toolcallaudit_*`。

注意：

- `CREATE INDEX CONCURRENTLY` 不能在事务中执行。
- 失败会留下 invalid index；确认没有查询依赖后再清理，例如 `DROP INDEX CONCURRENTLY IF EXISTS ...`。
- 创建后执行 `ANALYZE logs;`。

上线后确认索引被使用：

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT trace_id, recorded_at, model, provider, status_code
FROM logs
WHERE provider = 'openai' AND recorded_at >= now() - interval '24 hours'
ORDER BY recorded_at DESC
LIMIT 50;
```

导出现有索引清单：

```sql
SELECT
  schemaname,
  tablename,
  indexname
FROM pg_indexes
WHERE schemaname = 'public'
ORDER BY tablename, indexname;
```

## Overview 查询与刷新

Overview 直接从当前索引数据聚合，不依赖已退役 bucket 表。前端默认查询没有固定 60s 轮询，由实时主题通知触发缓存失效。测量时分别检查数据库聚合耗时、API 延迟、实时连接和前端渲染，不把旧部署压测数字作为当前性能承诺。

## 运维脚本（`scripts/postgres/`）

`scripts/postgres/` 把上面这些操作封装成可重复执行的入口。每个脚本都只是薄薄一层 `docker compose` 加项目自带命令：它不自己拼 DSN、不复制凭据，而是复用 compose 已经注入服务的 `TRAJECTA_DATABASE_DRIVER` / `TRAJECTA_DATABASE_DSN` / `TRAJECTA_CONFIG`，并用 `docker compose exec` 在数据库容器内跑 `psql`（走容器内本地认证）。所以同一套脚本既能驱动本仓库的 `docker-compose.yml`，也能驱动一份自建部署目录（本次就是用 `TRAJECTA_OPS_DEPLOY_DIR=/data/gateway` 逐条验证的）。

| 脚本 | 作用 | 何时跑 |
| --- | --- | --- |
| `common.sh` | 共享库：配置解析、`psql`/CLI/API 包装、通过/失败计数器。只被 source，单独执行会报错退出 | — |
| `evidence.sh` | **只读**证据报告：驱动与配置、迁移版本、SQLite 归档、索引健康、路径前缀与文件存在性、派生表孤儿、Monitor API、cassette magic 抽样。永不判定失败，适合贴进迁移记录或事故说明 | 迁移后、例行巡检 |
| `acceptance.sh` | 不变量验收：派生表无孤儿、`logs.path` 不越出已知根、无活动 SQLite、迁移不 dirty、无 invalid/not-ready 索引、`parse_jobs` 探测走索引、`parse_jobs` 去重语句仍计划为反连接（写成 `NOT IN (子查询)` 时 PostgreSQL 会保留 `SubPlan`，分组 id 超出 hash 预算后逐行重扫）、仅当 `semantic_nodes` 仍存在时其反连接仍为 `Merge Anti Join`（表已 `DROP` 的库打印一行 skipped，不计失败）、reconcile 干跑无 superseded 与待清理、Monitor API 可用。**任一项失败退出码为 1** | 迁移或修复后的门禁 |
| `reconcile-apply.sh` | 跑 `upgrade db --reconcile-derived-trace-ids`（默认干跑，`--apply` 才写；可加 `--prune-superseded-index-rows`），完整日志落到 `backups/` | 派生 trace id 需要修复时 |
| `vacuum-after-repair.sh` | 修复后的统计刷新与死元组回收：中小编制表 `VACUUM (ANALYZE)`，大表默认只 `ANALYZE` 并报出 dead tuples | 修复结束后紧接着 |
| `optimize-indexes.sh` | 建热查询部分索引（`trajecta db migrate optimize-indexes`，`CONCURRENTLY` 且幂等）并用 `EXPLAIN (ANALYZE)` 复测失败列表与慢请求列表 | 首次建索引、索引变更后 |
| `verify-after-rewrite.sh` | cassette 普查 → 结构校验（`--fail-on-legacy`，旧 magic 记为错误）→ 起服务 → 无活动 SQLite → API 探针 | magic 重写之后 |
| `wait-for-rewrite.sh` | 等一个长时间重写容器退出，并校验其末行计数自洽：`scanned == rewritten + current + other` | 重写跑在一次性容器里时 |
| `rebuild-image.sh` | 从工作树重建 `server`/`trajecta` 并烤进镜像；替换前把旧镜像打成 `<image>-prev-<utc>` 以便回滚 | 本地迭代后端改动 |
| `restart-and-verify.sh` | 用镜像重建容器、确认容器**确实**运行在该镜像上、等 Monitor 就绪、显式应用迁移、再交给 `acceptance.sh` | 部署新镜像之后 |

每个脚本的 `--help` 就是打印它自己的头部注释（例如 `scripts/postgres/acceptance.sh --help`），参数含义以那里为准。

### 配置：先自动探测，再环境变量

默认值面向本仓库的 `docker-compose.yml`（服务名 `trajecta`、数据目录 `data/traces`），自建部署只需覆盖少数几项：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `TRAJECTA_OPS_DEPLOY_DIR` | `$PWD` | 放 `docker-compose.yml` 的目录 |
| `TRAJECTA_OPS_COMPOSE_FILE` | `$DEPLOY_DIR/docker-compose.yml` | compose 文件 |
| `TRAJECTA_OPS_SERVICE` | 自动探测 `trajecta` 或 `llm-tracelab` | 应用服务名 |
| `TRAJECTA_OPS_POSTGRES_SERVICE` | 自动探测 `postgres` | 数据库服务名 |
| `TRAJECTA_OPS_PG_USER` / `TRAJECTA_OPS_PG_DB` | `.env` 的 `POSTGRES_USER`/`POSTGRES_DB`，缺失时回读 postgres 容器自身环境，再退回 `trajecta` | 数据库角色与库名 |
| `TRAJECTA_OPS_DATA_ROOT` / `TRAJECTA_OPS_DATA_ROOT_HOST` | `/app/data/traces` / `$DEPLOY_DIR/data/traces` | 容器内与宿主机的 cassette 根，用于互相映射路径 |
| `TRAJECTA_OPS_LEGACY_ROOT` | `/opt/llm_proxy/logs` | 改名前记录在库里的旧前缀，验收要求它只剩 0 行 |
| `TRAJECTA_OPS_MONITOR_PORT` | `.env` 的 `TRAJECTA_HOST_MONITOR_PORT`，否则 `8081` | Monitor 端口；`TRAJECTA_OPS_BASE_URL` 可整体覆盖 |
| `AUTH_USER` / `AUTH_PASSWORD` | 部署 `.env` 同名键 | API 探针凭据；缺失时只跳过探针 |
| `DOCKER_CONFIG` | 系统默认 | 默认 docker 配置目录不可写时（沙箱、CI）需要显式设置 |

各脚本还有自己的开关，同样可用环境变量给定：`reconcile-apply.sh` 的 `TRAJECTA_OPS_LOG_DIR`、`evidence.sh` 的 `TRAJECTA_OPS_MAGIC_SAMPLE` 与 `TRAJECTA_OPS_LEGACY_TRACE_LIST`（`trace_id|旧路径` 列表，用来抽样复验曾经 404 的 legacy trace）、`vacuum-after-repair.sh` 的 `TRAJECTA_OPS_SMALL_TABLES`/`TRAJECTA_OPS_BIG_TABLES`/`TRAJECTA_OPS_BIG_TABLES_VACUUM`、`rebuild-image.sh` 的 `TRAJECTA_OPS_IMAGE`/`TRAJECTA_OPS_BASE_IMAGE`。

### 典型序列

```bash
export TRAJECTA_OPS_DEPLOY_DIR=/data/gateway    # 自建部署目录；本仓库里留空即 $PWD

scripts/postgres/evidence.sh                    # 先看现状（只读）
scripts/postgres/reconcile-apply.sh             # 干跑，读它写进 backups/ 的日志
scripts/postgres/reconcile-apply.sh --apply --prune-superseded-index-rows
scripts/postgres/vacuum-after-repair.sh         # 修复留下的死元组与陈旧统计
scripts/postgres/acceptance.sh                  # 门禁：失败即非 0 退出
```

`acceptance.sh`、`evidence.sh` 和 `optimize-indexes.sh` 的探针查询都以 `PGOPTIONS='-c max_parallel_workers_per_gather=0'` 注入会话，且 `scripts/postgres/common.sh` 把该变量应用到所有脚本的 `psql` 调用（libpq 会转发连接 `options`，而应用侧的 `lib/pq` 不会——见上文 `psql` 与应用连接对比）。它们要的是**正确结果**而不是并行加速，这样即便容器的 `/dev/shm` 很小也不会让整条验收语句失败。

## 查询调优与 EXPLAIN 模板

分析步骤：

1. 从 pg_stat_statements 取 queryid、归一化 SQL、calls、mean/max latency。
2. 用真实参数重放 `EXPLAIN (ANALYZE, BUFFERS, VERBOSE)`。
3. 判断慢点是 filter、sort、join、aggregate、offset pagination、JSON 解析还是数据倾斜。
4. 先优化查询形态，再决定是否加索引或派生 summary。

Trajecta 常见优化方向：

- Trace list：避免深 `OFFSET`，优先 `(recorded_at, trace_id/path)` seek pagination。
- Session list：避免每次从 `logs` 全量 group by；session 数量大时改用 `session_summaries`。
- Project list：开启 `database.use_session_summary_read` 且 summary 已回填时从 `session_summaries` 聚合；日志回退路径按会话预聚合后按项目汇总，避免在窗口/项目聚合上做 `COUNT(DISTINCT)` 外部排序。
- Filter options：解析状态 facet 在有限窗口先按 `trace_observations`/`parse_jobs` 的 `(status, updated_at)` 索引取窗口内更新过的观测/解析任务，再与窗口日志相交；`全部` 窗口用精确反连接去重，避免对每条窗口日志随机回查两张大表。
- Overview：先分析当前 `logs` 等表的聚合计划和窗口；当前实现不维护派生 bucket 表。
- Audit trace：按 `response_id`、`request_audit_id`、`conversation_id`、`trace_id` 走窄索引，避免在 audit 表上做模糊搜索。
- Analysis jobs：任务由消息层（NATS 或内存后端）唤醒后按主键读取，worker 不再通过 `(status, updated_at)` 轮询领取，也不限制数据库批量大小；Monitor/MCP 按状态或目标查询 `analysis_jobs` 时仍应走 `(status, updated_at)` / `(target_type, target_id, created_at)` 索引。`parse_jobs` 的 `updated_at` 也不再是租约，不再存在按过期时间批量 reclaim 的查询。
- JSONB：除非界面稳定需要，不要把 raw payload JSON 查询放到热路径。

Trace list 最新页：

```sql
EXPLAIN (ANALYZE, BUFFERS, VERBOSE)
SELECT
  trace_id, path, recorded_at, model, provider, operation, endpoint, status_code,
  duration_ms, ttft_ms, total_tokens, session_id
FROM logs
WHERE COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy')
ORDER BY recorded_at DESC, trace_id DESC
LIMIT 50;
```

Session 列表第一页的 session id 阶段：

```sql
EXPLAIN (ANALYZE, BUFFERS, VERBOSE)
SELECT s.session_id
FROM logs s
WHERE s.session_id <> ''
  AND COALESCE(s.exchange_kind, '') IN ('', 'entry', 'proxy')
GROUP BY s.session_id
ORDER BY MAX(s.recorded_at) DESC
LIMIT 50 OFFSET 0;
```

Session 当前页聚合阶段（与脚本一致：用 `page_sessions` CTE 复用上一条的 session id 阶段；手工排障时可把 CTE 换成 `VALUES` 列表）：

```sql
EXPLAIN (ANALYZE, BUFFERS, VERBOSE)
WITH page_sessions AS (
  SELECT s.session_id
  FROM logs s
  WHERE s.session_id <> ''
    AND COALESCE(s.exchange_kind, '') IN ('', 'entry', 'proxy')
  GROUP BY s.session_id
  ORDER BY MAX(s.recorded_at) DESC
  LIMIT 50 OFFSET 0
)
SELECT
  s.session_id,
  COUNT(*) AS request_count,
  MIN(s.recorded_at) AS first_seen,
  MAX(s.recorded_at) AS last_seen,
  SUM(CASE WHEN s.status_code BETWEEN 200 AND 299 THEN 1 ELSE 0 END) AS success_request,
  SUM(CASE WHEN s.status_code NOT BETWEEN 200 AND 299 THEN 1 ELSE 0 END) AS failed_request,
  SUM(CASE WHEN s.status_code BETWEEN 200 AND 299 THEN s.total_tokens ELSE 0 END) AS total_tokens,
  AVG(CASE WHEN s.status_code BETWEEN 200 AND 299 THEN s.ttft_ms END) AS avg_ttft
FROM logs s
JOIN page_sessions p ON p.session_id = s.session_id
WHERE s.session_id <> ''
  AND COALESCE(s.exchange_kind, '') IN ('', 'entry', 'proxy')
GROUP BY s.session_id;
```

Overview summary：

```sql
EXPLAIN (ANALYZE, BUFFERS, VERBOSE)
SELECT
  COUNT(*) AS request_count,
  SUM(CASE WHEN status_code >= 200 AND status_code < 300 AND error_text = '' THEN 1 ELSE 0 END) AS success_request,
  SUM(total_tokens) AS total_tokens,
  AVG(CASE WHEN ttft_ms > 0 THEN ttft_ms END) AS avg_ttft,
  AVG(CASE WHEN duration_ms > 0 THEN duration_ms END) AS avg_duration,
  COUNT(DISTINCT CASE WHEN session_id <> '' THEN session_id END) AS session_count
FROM logs
WHERE recorded_at >= now() - interval '7 days'
  AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy');
```

未解析 observation 计数：

```sql
EXPLAIN (ANALYZE, BUFFERS, VERBOSE)
SELECT COUNT(*)
FROM logs l
WHERE NOT EXISTS (
  SELECT 1
  FROM trace_observations o
  WHERE o.trace_id = l.trace_id
);
```

System events 最新列表与 keyset 翻页：

```sql
EXPLAIN (ANALYZE, BUFFERS, VERBOSE)
SELECT
  id, fingerprint, source, category, severity, status, title, last_seen_at
FROM system_events
WHERE status = 'unread'
ORDER BY last_seen_at DESC, id DESC
LIMIT 50 OFFSET 0;
```

```sql
EXPLAIN (ANALYZE, BUFFERS, VERBOSE)
SELECT
  id, fingerprint, source, category, severity, status, title, last_seen_at
FROM system_events
WHERE status = 'unread'
  AND (last_seen_at < TIMESTAMPTZ 'REPLACE_WITH_CURSOR_AT'
    OR (last_seen_at = TIMESTAMPTZ 'REPLACE_WITH_CURSOR_AT' AND id < 'REPLACE_WITH_LAST_ID'))
ORDER BY last_seen_at DESC, id DESC
LIMIT 51;
```

## Session Summary / Session Project 维护

`session_summaries` 与 `session_projects` 是已上线的整会话派生 read model（不是待建表），分别由 `logs` 与 `trace_projects`/`logs` 重建，可删除重建，也可按 session 局部回填。`session_summaries` 真实列（以 `ent/postgres-migrations/20260703090000_add_session_summaries.up.sql` 为准）：

```text
session_summaries
- session_id          primary key
- session_source
- request_count
- first_seen
- last_seen
- last_model
- providers
- success_request
- failed_request
- success_rate
- total_tokens
- avg_ttft
- total_duration
- stream_count
- updated_at
```

索引为 `session_summaries_last_seen (last_seen DESC, session_id DESC)` 与 `session_summaries_last_model (last_model)`。

重建入口是 `db summary rebuild sessions`（`--session-id` 局部回填、`--dry-run` 只读统计不写库、不带 `--session-id` 时全量删除并重建），命令语义见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)。这是当前唯一的派生汇总重建命令：`overview_metric_buckets` / `overview_metric_bucket_members` 已随 Overview 改为直接聚合 `logs` 一并停止维护，`Store.RebuildOverviewMetricBuckets` 与 `db summary rebuild overview` 都不存在了；这两张表不会被代码读取或写入（新建 Postgres 库经 `db migrate up` 不会建表：迁移 `20261009120000_drop_overview_metric_tables` 已 DROP；SQLite 启动 schema 不再创建）。

这条队列同时服务于 `session_summaries` 与 `session_projects`：写入路径在业务事务内把受影响的 `(kind, session_id)` 记进持久表 `derived_refresh_pending`（Postgres 迁移 `20261230120000_add_derived_refresh_pending`，主键 `(kind, target_key)`，列 `revision`/`attempts`/`next_attempt_at`/`last_error`/`updated_at`），不再使用进程内 map。重复写入合并为一行并递增 `revision`；`serve` 调 `Store.StartDerivedRefresh()` 后后台 worker 批量消费，写入直接唤醒（通常毫秒级），2 秒的 `store.DerivedRefreshInterval` 只是漏唤醒与重试兜底。同批按 session 合并，同一 session 每种 kind 只重建一次；失败保留标记，按 `attempts` 指数退避（上限 30 秒）重试；重建先锁定标记行、读事实、按捕获的 `revision` 条件删除，因此旧结果不会覆盖并发新写入，新写入的标记也不会被旧删除吞掉。**谁消费取决于是否调用了 `Store.StartDerivedRefresh()`**：`serve` 会调用，此后读取 `session_summaries`（`ListSessionPage`、`GetSession`）与 `session_projects`（`GetSessionProject`、`ListSessionProjects`、`ListProjects`）的入口**不再**自己 drain，页面渲染不会为整会话重建买单，代价是读取端最多看到亚秒级滞后。没有启动 worker 的调用方（测试与无服务器的 CLI 命令）保持同步语义：这些入口查询前先 drain 持久表，读与之前写立即一致。`db summary rebuild sessions --dry-run` 用的 `SessionSummaryRebuildStats` 在两种模式下都故意不 drain，它要报告表里现存的漂移。`Sync`/`Rebuild` 在遍历结束后 drain 一次，所以 N 个同 session 的 cassette 只汇总一次而不是 N 次；遍历中途失败时索引行已经提交，派生刷新照常执行。

待刷新记录是持久行而不是进程内状态：进程被强杀后，下次 `serve` 启动时 worker 会立即扫描并补做未完成的刷新；同步读取也会在查询前 drain。`Store.Close()` 先停 worker 再同步 drain 全部标记，正常停机不会留下可完成的刷新；drain 失败的标记仍留在表里（`attempts` 与 `next_attempt_at` 已记录），由下一次启动或读取重试，不会永久丢失。`derived_refresh_pending` 已加入 Postgres 启动必需表检查（`requirePostgresApplicationMigrations`），`initSchema` 的 Postgres 分支由 `ensureDerivedRefreshSchema` 建表与 `derivedrefreshpending_due` 索引（与迁移同形）。

语义要点（用于一致性对比）：

- `request_count` 为该 session 下 client-visible 的 `logs` 行数；`first_seen`/`last_seen` 取 `MIN/MAX(recorded_at)`。
- `success_request` 统计 `status_code BETWEEN 200 AND 299`；`failed_request` 统计其余。
- `total_tokens` 与 `avg_ttft` 只累计/平均成功请求；`total_duration` 汇总全部请求；`stream_count` 统计 `is_stream`。
- `success_rate` 为成功请求占比乘以 100；`updated_at` 为重建时刻。
- `logs` 仍是 trace index 事实源；summary 删除后可重建。

回填前先 dry-run 统计候选：

```sql
SELECT
  count(DISTINCT session_id) AS sessions,
  count(*) AS traces
FROM logs
WHERE session_id <> ''
  AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy');
```

抽样一致性（对比 `logs` 聚合与 summary 行）：

```sql
SELECT session_id
FROM logs
WHERE session_id <> ''
  AND COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy')
GROUP BY session_id
ORDER BY max(recorded_at) DESC
LIMIT 20;
```

对每个抽样 session 比较 `request_count`、`first_seen`、`last_seen`、`total_tokens`、`last_model`、`failed_request`；一致后再让 session list 读 summary。实现侧开关为 `database.use_session_summary_read: true` 或环境变量 `TRAJECTA_DATABASE_USE_SESSION_SUMMARY_READ=true`；**代码默认仍是关闭**，因为 summary 是后台补齐的派生读模型，尚未回填完的部署打开它会把会话列表悄悄缩成已汇总的子集。仓库自带的 `config/config.yaml` 已经显式设为 `true`，它对应的是已完成回填并核对过一致性的部署；其他部署请先跑上面的抽样查询再自行打开。

参考部署实测差距：日志路径 `COUNT(DISTINCT session_id)` 506 ms + `GROUP BY` 105 ms，summary 路径 `COUNT(*)` 4.7 ms + `ORDER BY last_seen DESC LIMIT 50` 0.4 ms。

## Backfill 与灰度读

现有回填入口只有 `analyze backfill-exchanges`（`--dry-run` 只报告 scanned、冲突和分类计数，不更新 DB），命令语义与完整命令清单见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)。它只补齐 `upstream_exchanges` 的 exchange metadata 索引：实际写入的列是 `response_id`、`request_audit_id`、`trace_id`、`exchange_id`、`exchange_kind`、`exchange_role`、`parent_exchange_id`、`sequence_index`；`cassette_path`、`model`、`endpoint` 只是定位并读取对应 raw `.http` cassette 的输入，不会被回写。回填绝不重写 cassette。

运行时建议限制锁等待与语句时间：

```sql
SET lock_timeout = '2s';
SET statement_timeout = '30s';
```

按稳定键或时间窗口小步推进：

```sql
SELECT path, trace_id
FROM logs
WHERE recorded_at >= $1 AND recorded_at < $2
ORDER BY recorded_at, path
LIMIT 1000;
```

回填回滚优先字段级或 summary 级：新增字段按记录的范围置回默认值；派生 summary 可 truncate 后从事实源重建；新增索引用 `DROP INDEX CONCURRENTLY`。禁止把 `db migrate down` 当作普通 backfill 回滚。

灰度读用于把新 summary、新索引依赖查询或新查询形态逐步接入用户流量：

1. Shadow read：主路径仍读旧查询，新路径后台执行并记录差异。
2. Operator canary：只给内部 operator 或单实例启用新读路径。
3. Low percentage：小比例流量读新路径，保留旧路径 fallback。
4. Full read：默认读新路径，保留快速回退开关至少一个发布周期。

对比指标：行数、排序（尤其 `recorded_at DESC`、`created_at DESC` 及 tie-breaker）、聚合值是否一致；p95/p99 是否改善；Postgres CPU、IO、temp files、lock waits 是否稳定；应用错误率与 Monitor API 5xx 是否无回归。

回退必须是配置或发布级开关，不依赖 DDL rollback。索引和 summary 表可先保留，确认不再使用后再清理。

## 分区与归档

当前事实：`ent/postgres-migrations/*.up.sql` 里没有任何 `PARTITION` 语句，`logs`、`trace_observations`、`request_audits`、`execution_events`、`upstream_exchanges`、`tool_call_audits`、`system_events` 等都是普通表；`internal/appdbmigrate` 实现了 up/down 与并发索引优化，但 CLI 的 `db migrate down` 明确拒绝执行（包内 `MigrateDown` 目前没有 CLI 调用者），也不包含分区或归档逻辑。

代码里没有按时间搬迁或导出历史行的 archive job，也没有自动 retention：按时间的清理只能由运维手动执行 `trajecta db cleanup retention --apply`（默认 dry-run）。该命令按 `logs.recorded_at` 分批清理：每批先由 `internal/retention` 按路径校验删除 `output_dir` 内 `.http` 路径对应的 cassette，再由 `internal/store` 在同一事务里复用 request-cleanup 级联删除 `logs`、派生表与 `upstream_exchanges`；文件删除失败或中断时该批数据库行保留，重跑可继续；`system_events` 等 operator 数据默认保留。`internal/store` 本身不删除 raw `.http` cassette：retention 的 store 阶段只在每批删除数据库行之前回调调用方完成文件删除，再提交该批数据库行。`internal/store` 中其余可验证的删除路径如下：

- `RebuildSessionSummaries` / `RebuildSessionSummary`：删除并按 `logs` 重建 `session_summaries`。
- `SaveObservation` / `SaveObservationAndDerived`：按 `trace_id` upsert `trace_observations` 的紧凑摘要（并维护 `parse_jobs`；不再写已退役的 `parser_versions`）；后者把资源与项目派生索引并入同一事务。两者都不再触碰已移除的 `semantic_nodes`；`SaveFindings`：按 `trace_id` 删除并重写 `trace_findings`，并在同一事务里把该 trace 的 `parse_jobs.status='degraded'` 恢复为 `parsed`。
- `Store.Reset` + `Store.Rebuild`（顶层 `migrate --rebuild-index`）：清空并重新扫描重建 `logs` 索引。

因此表分区与归档 job 在本仓库代码中未实现。若确需分区，属于 DBA 侧手工操作（自行建分区表、迁移数据并调整查询），应用侧没有配套的分区维护或归档代码；任何此类操作都必须自行保证 `.http` cassette 仍是 replay 的事实源。

## 应用侧读写连接池与语句超时

应用只通过配置管理自己的连接池，不会替实例调 `shared_buffers`、`work_mem` 等参数。Postgres 下可以给 Monitor/MCP 的读路径单独开一个只读池，避免慢看板占满写入路径的连接（配置键在 `database` 下，实现在 `internal/config/config.go` 与 `internal/store/store_database.go`）：

| 配置键 | 环境变量 | 默认 | 作用 |
| --- | --- | --- | --- |
| `database.read_max_open_conns` | `TRAJECTA_DATABASE_READ_MAX_OPEN_CONNS` | `0` | 只读池连接数上限。`0` 表示不单独开池，所有语句共用写入池的 `database.max_open_conns` |
| `database.read_max_idle_conns` | `TRAJECTA_DATABASE_READ_MAX_IDLE_CONNS` | `0`（等同 `read_max_open_conns`） | 只读池的空闲连接数；单独设置它不会开池 |
| `database.read_statement_timeout` | `TRAJECTA_DATABASE_READ_STATEMENT_TIMEOUT` | `0s` | 只读池上每条语句的 `statement_timeout`；`0` 表示不设上界。单独设置它也会开池 |

要点：

- 只对 Postgres 生效：`openReadPool` 对 SQLite 直接返回「用写入池」，因为 SQLite 在文件级序列化写入，第二个池只会增加争用。
- 池在 `read_max_open_conns > 0` 或 `read_statement_timeout > 0` 时打开，并在启动时 `Ping`；打不开就启动失败，而不是等第一个 Monitor 请求。
- 只有不在事务内、且首个关键字是 `SELECT` / `VALUES` 的语句才走只读池（`isReadOnlyStatement` 的判定刻意窄：`WITH`、`INSERT`/`UPDATE`/`DELETE`、DDL 与无法识别的语句一律走写入池，避免把写语句静默切到只读池）；事务内语句永远跟随该事务使用的池。写路径（proxy finalizer、parse worker、reanalysis 的写入）保持 `database.max_open_conns`。
- `read_statement_timeout` 通过 lib/pq 的连接选项 `statement_timeout` 施加，作用在该连接上的每条语句；超时的读以错误返回，而不是继续占着连接和磁盘队列。
- 只读池没有单独的 `application_name`，在 `pg_stat_activity` 里与写入池的连接无法直接区分；确认池是否生效要对照配置上限与实际连接数。

## 锁与长事务排查

```sql
SELECT
  a.pid,
  a.usename,
  a.application_name,
  a.state,
  now() - a.xact_start AS xact_age,
  now() - a.query_start AS query_age,
  a.wait_event_type,
  a.wait_event,
  LEFT(a.query, 500) AS query_sample
FROM pg_stat_activity a
WHERE a.datname = current_database()
  AND (
    a.wait_event IS NOT NULL
    OR (a.xact_start IS NOT NULL AND now() - a.xact_start > interval '5 minutes')
    OR (a.query_start IS NOT NULL AND now() - a.query_start > interval '30 seconds')
  )
ORDER BY COALESCE(a.xact_start, a.query_start) ASC NULLS LAST;
```

DDL 或回填出现 `lock_timeout`、statement timeout 时暂停推进，先确认阻塞者再决定重试或改期。

## 可选重置

下面语句有副作用，只在准备开始明确采样窗口时执行：

```sql
SELECT pg_stat_statements_reset();
```

## 运维检查清单

上线前：

- [ ] 已确认目标是 Postgres production DB，而不是 SQLite fallback。
- [ ] `db migrate status --check-db` 非 dirty，migration version 符合预期。
- [ ] 已完成 pg_stat_statements 基线采样并保存 top SQL。
- [ ] 已保存相关查询的 `EXPLAIN (ANALYZE, BUFFERS)`。
- [ ] 新索引、summary 或回填方案有审阅过的 SQL/步骤。
- [ ] 大表 DDL 使用 `CONCURRENTLY`，且不在事务中执行。
- [ ] 已设置 `lock_timeout`、`statement_timeout` 和批量大小。
- [ ] 已确认备份、PITR 或快照可用，并记录恢复点。
- [ ] 已准备回退开关或旧读路径 fallback。

上线中：

- [ ] 先执行 read-only 检查和 dry-run。
- [ ] DDL 逐条执行；每条完成后检查 invalid index、锁等待和错误日志。
- [ ] 回填按小批次推进，记录 scanned、updated、conflicts、skipped、duration。
- [ ] 灰度读从 shadow/operator canary 开始，不直接全量切换。
- [ ] 持续观察 Monitor API p95/p99、Postgres CPU/IO、temp files、deadlocks、lock waits。
- [ ] 发现 statement timeout、lock timeout 或结果差异时暂停推进。

回滚：

- [ ] 读路径问题：先关闭灰度开关，回到旧查询。
- [ ] 新 summary 问题：停止写入/读取 summary，保留表用于排查；必要时 truncate 后重建。
- [ ] 新索引问题：确认未被依赖后执行 `DROP INDEX CONCURRENTLY IF EXISTS ...`。
- [ ] 回填问题：按记录的范围和幂等键撤销派生字段或重建 summary。
- [ ] schema dirty 或数据破坏：停止写入，按备份/PITR/审阅过的手工计划恢复。
- [ ] 不使用 `db migrate down` 作为生产快速回滚。


## 索引审计

用 `psql -f scripts/postgres/index-audit.sql` 采集。报告必须同时给出**统计窗口、采样日期、实例规模**（连接数、库大小、表数），否则"零使用"不构成删除依据：

- `safe_drop`：`pg_stat_user_indexes.idx_scan = 0` 且既非唯一、主键，也不是排除约束或 replica identity 索引；
- `needs_review`：零使用但唯一或主键，需人工确认。

`logs` 索引基线以数据库目录中该表的索引条目计。新库执行默认迁移（未运行 `optimize-indexes`）后：Postgres 9 条（`logs_pkey`、`logs_trace_id_key`、`tracelog_model_recorded_at`、`tracelog_recorded_at`、`tracelog_request_id`、`tracelog_session_id_recorded_at`、`tracelog_parent_exchange_id`、`tracelog_selected_upstream_id_recorded_at`、`tracelog_channel_usage_key_recorded_at`）；SQLite 启动 schema 初始化后 11 条（含 `tracelog_recent_client_visible` 与 `tracelog_channel_usage_key_recorded_at`，由 `internal/store/index_audit_test.go` 的 `TestIndexCountBaseline` 按启动后的实际 schema 校验索引名）。`tracelog_channel_usage_key_recorded_at` 是表达式索引 `((COALESCE(NULLIF(channel_id, ''), selected_upstream_id)), recorded_at)`，匹配 `internal/store/usage_analytics.go` 的 `channelUsageKeySQL`，服务渠道摘要、趋势、最近失败与渠道模型明细的渠道 scoped 查询；修改该表达式时必须与 SQLite 启动 schema 及 Postgres 迁移同步。`db migrate optimize-indexes` 的 5 个 `logs` 热点索引是 Postgres 按需项，不计入默认基线。增删索引时必须同步更新该基线和本文件。

执行过 `db migrate optimize-indexes` 的 Postgres 实例在 `logs` 上应有 14 条索引（上段 9 条默认 + 5 条热点部分索引）。项目归属相关索引中，`trace_projects(status, trace_id)`（迁移 `20261229120000_add_trace_project_status_index`，SQLite 启动 schema 对应 `idx_trace_projects_status_trace`）服务识别健康按 `status='rejected'` 的筛选与已声明项目计数；`trace_projects(root_key)` / `trace_projects(session_id)` 当前没有稳定产品查询使用，`traceproject_root_key` / `traceproject_session_id` 的删除前复核按下一段的统计窗口要求执行。

注意：统计窗口取自 `pg_stat_database.stats_reset`；实例刚重启或刚建索引时 `idx_scan=0` 不代表未使用。


## EXPLAIN 基线

用 `psql -f scripts/postgres/explain-baseline.sql` 在接近生产规模的种子库或预发库（历史基线使用约 1.8 万条 traces / 180 个 session 的合成数据）上采集 `EXPLAIN (ANALYZE, BUFFERS)`。三条查询对应：

| 查询 | 用途 | 决定 |
|---|---|---|
| 总览近 30 天聚合 | 首页总览 | 是否值得新增按日汇总表 |
| trace 列表近 7 天 keyset 页 | 流量列表 | 索引是否足够，或需覆盖索引 |
| 会话 steps 数字段 | 轨迹/统计首屏 | 是否值得新增会话模型汇总表 |

每次采集记录扫描方式、行数、buffers、执行时间。**先看计划，再加表**；没有 EXPLAIN 数据前不新增汇总表。
