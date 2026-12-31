# 异步消息与任务队列

Trajecta 的异步机制按语义分成三类彼此隔离的消息：**任务**（work queue）、**持久事件**（durable event stream）与**临时通知**（ephemeral notification）。解析与重分析的状态仍由应用数据库账本决定；NATS 或内存后端只负责投递。

- **任务账本仍在应用数据库**：`parse_jobs` 记录每条 trace 的解析状态，`analysis_jobs` 记录每个重分析任务的状态、尝试次数与结果。账本决定任务是什么、是否完成、失败原因与重试次数；它不依赖消息是否仍在。
- **事件表达已发生的事实**：`cassette.recorded.fresh` / `cassette.recorded.backfill` 表示某条 cassette 已完成录制并等待解析，`mask.audit` 表示某次录制产生了待落库的遮蔽审计。事件可被多个独立消费组各读一份；解析的写入由对应消费组完成，遮蔽审计的待办账本则在 trace 索引事务里提交，事件消费组与待办 worker 都只是排空该账本的路径。
- **通知只唤醒读取端**：`traffic` / `events` / `system` 是浏览器刷新提示，不是事实源。没有订阅者时通知直接丢弃；浏览器重连后从 HTTP API 重新拉取当前状态。
- **两种后端**：`queue.backend: nats`（默认）用 NATS JetStream 承载任务与持久事件、用 Core NATS 承载通知，支持进程内嵌入式或外部 NATS；`queue.backend: memory` 全部在 `serve` 进程内运行，不持久、不监听端口。
- **当前只支持单实例**：`serve` 进程内启动消费组、补发器与通知桥接；同一 trace/任务在单进程内由 `keyedMutex`/`jobLocks` 串行化。跨 `serve` 实例的严格单飞与高可用未实现，见「已知边界」。

本文只描述当前代码事实。部署与存储总览见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)，状态机与不变量见 [隐式状态机清单](./STATE_MACHINES.md)，语义解析与重分析见 [语义解析、Observation IR 与审计](./OBSERVATION_AND_AUDIT.md)，Monitor 操作见 [Monitor 使用指南](./MONITOR_GUIDE.md)。

## 职责与边界

### 账本是唯一事实源

- `parse_jobs`：一条 trace 一行（`trace_id` 唯一）。字段包括 `status`、`priority`（`fresh`/`backfill`）、`attempts`、`last_error` 与时间戳。状态取值见 [STATE_MACHINES.md](./STATE_MACHINES.md) 第 6 节。
- `analysis_jobs`：每行是一个 `trace_reparse`、`trace_rescan`、`trace_repair_usage`、`trace_reanalyze`、`session_reanalyze` 或 `batch_reanalyze` 任务；字段包括 `job_type`、`target_type`/`target_id`、`status`、`attempts`、`steps_json`、`request_json`、`result_json`、`last_error` 与时间戳。状态取值见第 7 节。
- 发布一条任务消息或事件只表示“账本里已有这条待处理工作”或“这条事实已发生”；worker 收到后按 trace id 或 analysis job id 读取账本，所有状态迁移仍落在数据库。消息丢失、重复投递或发布失败不会改变账本内容本身。
- 发布失败时账本行仍然保留为 `queued`，补发器会重新发布；消费侧通过 `attempts` 令牌避免陈旧执行者覆盖新状态。
- `credential_mask_audit_pending` 是遮蔽审计的持久待办账本（迁移 `20261231134500_add_credential_mask_audit_pending`）：`logs` trace 索引与“本 trace 有遮蔽审计待写”的待办行在同一数据库事务提交（`UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits`）。终表 `credential_mask_audits` 仍由 `ApplyCredentialMaskAuditRecords` 在单事务里批量 upsert 并写 `credential_masked` 系统事件，同时删除已结算的待办行；`mask.audit` 事件只是低延迟触发，事件丢失、过期或达到 `MaxDeliver` 时 `serve` 的待办 worker 会继续扫描并补写（间隔 2 秒、每批 64 行，失败按 2 秒到 5 分钟指数退避重试，详见下文「遮蔽审计事件消费者与待办 worker」）。事件发布失败仍回退录制进程内的遮蔽审计旁路队列；两条路径共用同一个待办感知写入方法，重复结算会跳过已存在的终表行。

### 三类消息契约（`internal/queue`）

| 类别 | 接口 | 内置 topic | 语义 | 失败/保留 |
|---|---|---|---|---|
| 任务 | `Broker`（`Publish` / `Consume`） | `analysis` | work queue：一条消息交给一个消费者，handler 成功后 ack，未 ack 的消息重投 | JetStream `WorkQueuePolicy`；ack 后从 stream 移除；`MaxDeliver` 为投递上限 |
| 持久事件 | `EventBus`（`PublishEvent` / `SubscribeEvent`） | `cassette.recorded.fresh`、`cassette.recorded.backfill`、`mask.audit` | 事实广播：每个消费组（group）有独立游标，各自收到一份事件；同组内 worker 竞争 | JetStream `LimitsPolicy` + `MaxAge=7d`；每个 group 一个 durable consumer；`MaxDeliver` 为投递上限 |
| 临时通知 | `Notifier`（`Notify` / `SubscribeNotify`） | `traffic`、`events`、`system` | 扇出到当前在线的每个订阅者；at-most-once，无 ack、无历史 | Core NATS（不建 stream）；无订阅者即丢弃；订阅者缓冲满时丢弃 |

`internal/queue.Backend` 组合三者；`factory.Open` 按配置返回完整后端。任务 topic（`queue.Topic`）与事件 topic（`queue.EventTopic`）是不同类型，调用方不能把命令发到事件流，也不能把事件当 work queue 消费。

启动时预建的内置 topic 是固定的：任务只有 `analysis`，持久事件只有 `cassette.recorded.fresh`、`cassette.recorded.backfill`、`mask.audit`；其他合法 topic 可在首次使用时惰性创建（`Stats` 列出内置任务/事件 topic，内存后端还会补列已见的任务与事件 topic）。

### 进程内串行化与恢复

- `observeworker.Parser` 持有 `keyedMutex`，按 trace id 对同一进程内并发投递的解析事件做 try-lock；拿不到锁的重复投递直接 ack（丢弃），由持有者结算账本。
- `reanalysis.Worker` 持有 `jobLocks`，按 analysis job id 对同一进程内并发投递做 try-lock；重复投递直接 ack。
- 这两把锁只覆盖单个 `serve` 进程；它们不构成跨实例的分布式锁。消费与结算的正确性仍由账本的 `UPDATE ... WHERE status = ... AND attempts = ...` 守卫保证，但跨实例的严格单飞不是当前支持的部署形态。

### 不是消息消费轮询

以下后台循环仍然存在，但都不领取数据库任务、也不按轮询消费消息：

- `jobqueue.Runner.RunRelay` 只按 `(updated_at, id)` keyset 轮转扫描账本里 `queued` 的行并重新发布事件/消息（发布兜底），不执行任务、不改状态。
- `Recorder.RunMaskAuditPendingWorker` 每 2 秒扫描 `credential_mask_audit_pending` 中已到期的待办行，每批最多 64 行、每轮最多连续处理 8 批；它是遮蔽审计事件丢失/过期时的补写兜底，不消费 broker 消息。失败批次保留待办行并在账本里记录 `attempts`/`next_attempt_at`（2 秒起、封顶 5 分钟）；若数据库本身不可达，worker 以最长 30 秒的内存退避暂停后续轮次。
- `observeworker.BackfillPlanner` 是历史回填的业务调度：每 30 秒按水位向 `parse_jobs` 写入 `backfill` 候选项，由消息投递后解析。
- `store.StartDerivedRefresh` 批量消费数据库里的持久待刷新表 `derived_refresh_pending`（`session_summaries` / `session_projects` 按 `(kind, session_id)` 去重，同一 session 每批每种 kind 只重建一次），失败保留标记并按 `next_attempt_at` 退避重试；写入与待刷新标记同事务提交，2 秒 `DerivedRefreshInterval` 只是漏唤醒与重试兜底，直接写库、不经消息总线。
- `router.StartBackgroundRefresh` 周期性重新发现模型清单并重建目录；与任务队列无关。
- Monitor 的 `system` 采样由 WebSocket hub 在至少一个标签页订阅时每 5 秒产生，仅用于浏览器实时曲线；不是消息消费。

## 配置

消息后端与连接参数是部署配置，位于 `config/config.yaml` 的 `queue:` 段，不走 `app_settings`。broker 地址、嵌入式存储目录必须在打开数据库与 worker 之前确定，切换属于重启级决策。`internal/config` 在 `Load` 与 `ValidateServe` 两处调用 `ValidateQueue`。

| YAML 键 | 环境变量 | 默认值 | 说明 |
|---|---|---|---|
| `queue.backend` | `TRAJECTA_QUEUE_BACKEND` | `nats` | `nats` 或 `memory`；别名 `nats-jetstream`、`inmemory`/`in-memory` 分别归一为两者；其他值校验失败 |
| `queue.mode` | `TRAJECTA_QUEUE_MODE` | `embedded` | NATS 后端的部署方式：`embedded` 或 `external`；值亦接受 `embed`/`nats`。`mode: memory` 是 `backend: memory` 的兼容简写：`Config.QueueBackend()` 先识别 `mode: memory`，因此它优先于 `queue.backend` 的取值 |
| `queue.embedded.store_dir` | `TRAJECTA_QUEUE_EMBEDDED_STORE_DIR` | `{{trace.output_dir}}/queue` | 仅 NATS 嵌入式模式的 JetStream 文件存储目录；空值按 `trace.output_dir` 推导；目录不存在时以 `0700` 创建 |
| `queue.nats.url` | `TRAJECTA_QUEUE_NATS_URL` | 空 | NATS `external` 模式必填；`ValidateQueue` 要求带 scheme 与主机，接受 `nats`、`tls`、`ws`、`wss` |
| `queue.nats.creds_file` | `TRAJECTA_QUEUE_NATS_CREDS_FILE` | 空 | 外部 NATS 可选 `.creds` 凭据文件 |
| `queue.nats.tls_ca` | `TRAJECTA_QUEUE_NATS_TLS_CA` | 空 | 外部 NATS 可选 CA bundle；缺失或不可读会使连接失败 |
| `queue.nats.stream_prefix` | `TRAJECTA_QUEUE_NATS_STREAM_PREFIX` | `trajecta` | stream 与 durable consumer 的名称前缀；配置层允许字母、数字、`_`、`-`，最多 64 字符 |

校验失败会使 `config.Load`/`serve` 启动失败：

- `queue.backend` 只接受 `nats` 或 `memory`（含上述别名）。
- NATS 后端：未知 `queue.mode` 直接报错；`external` 缺少或非法的 `queue.nats.url` 报错；`queue.embedded.store_dir` 可不配置，入口自动推导，但 `internal/queue/nats.Open` 嵌入式模式仍会拒绝空目录。external 模式首次连接失败不会无限重试，`serve` 启动失败退出。
- 内存后端：`queue.mode` 为空的默认值或 `memory` 均接受；显式 `queue.mode: external` 会报错（内存后端没有外部部署）。`queue.embedded`、`queue.nats.*` 不参与校验，也不会被使用。

### 两种后端

**NATS（`nats`）**：`internal/queue/nats` 在 JetStream 上实现任务队列与事件流，在 Core NATS 上实现通知。`embedded`（默认）在 `serve` 进程内用 `nats-server` 启动 server，设置 `DontListen: true`、`JetStream: true`、`StoreDir` 指向解析后的目录，再通过 `nats.InProcessServer` 建立进程内连接；不监听任何 TCP 端口。`external` 连接 `queue.nats.url` 指定的 NATS 部署，可选 `creds_file` 与 `tls_ca`。两种模式共用同一套命名、创建、发布与消费逻辑。JetStream 使用 `FileStorage`，队列存储位于 `{{trace.output_dir}}/queue`（或显式目录），需要保留待投递消息时该目录必须位于持久文件系统上。

**内存（`memory`）**：`internal/queue/memory` 在单进程内实现三类契约，不打开 socket、不写磁盘；关闭或重启 `serve` 即丢弃所有排队任务、事件积压与通知。它面向测试、单进程开发，或明确接受非持久投递的部署。业务语义（handler 错误分类、批量暂停、`MaxDeliver`）与 NATS 后端一致，但投递持久性、事件订阅顺序与 `AckWait` 行为不同，见「内存后端」。

`internal/queue/factory.FromConfig` 按 `Config.QueueBackend()` 选择后端；`serve` 与 `trajecta analyze scan-cassettes` 共用同一个工厂。监控页通过 `QueueTransport.Backend` 与 `Mode` 区分 `nats`（embedded/external）与 `memory`。

### Docker Compose 部署

`docker-compose.yml` 内置可选的 `nats` 服务，使用 Compose profile `nats`：

- **默认（嵌入式 NATS）**：`.env` 不启用该 profile，且 `queue.backend` 默认 `nats`、`queue.mode` 默认 `embedded`。`docker compose -f docker-compose.yml up -d` 只启动 `trajecta` 与 `postgres`，不创建 `nats` 容器或 `nats-data` 卷；NATS 在 `trajecta` 进程内运行。
- **Compose 托管独立 NATS**：在 `.env` 中启用 profile 并切到外部模式：

  ```dotenv
  COMPOSE_PROFILES=nats
  TRAJECTA_QUEUE_BACKEND=nats
  TRAJECTA_QUEUE_MODE=external
  TRAJECTA_QUEUE_NATS_URL=nats://nats:4222
  ```

  不需要额外传入 `--profile` 或 `-f` 文件：Compose 自动读取 `.env` 中的 `COMPOSE_PROFILES`，`docker compose -f docker-compose.yml up -d` 会启动 `nats` 服务。该服务使用 `${NATS_IMAGE:-nats:2.15-alpine}`，以 `-js -sd /data -m 8222` 启动，JetStream 数据写入独立的 `nats-data` 卷，健康检查访问容器内 `http://127.0.0.1:8222/healthz`；`trajecta` 的 `depends_on.nats` 带 `required: false`，profile 未启用时不要求该服务存在，启用时等它 healthy 后再启动。生产 base 文件不向宿主发布 NATS 端口，只有容器网络内的 4222 供 `trajecta` 使用。
- **Compose 内存后端**：设置 `TRAJECTA_QUEUE_BACKEND=memory` 即可，不启用 `nats` profile；不需要 NATS 地址或存储目录。进程重启后 `queued` 账本行由 `serve` 的补发器重新投递，但已投递事件与通知不保留。
- **Compose 环境变量透传**：`docker-compose.yml` 会把 `TRAJECTA_QUEUE_BACKEND`、`TRAJECTA_QUEUE_MODE`、`TRAJECTA_QUEUE_NATS_URL`、`TRAJECTA_QUEUE_NATS_STREAM_PREFIX`、`TRAJECTA_QUEUE_NATS_CREDS_FILE`、`TRAJECTA_QUEUE_NATS_TLS_CA` 与 `TRAJECTA_QUEUE_EMBEDDED_STORE_DIR` 传入 `trajecta`；空值不会覆盖挂载的 `config/config.yaml`。因此只编辑 `.env` 就能完成后端切换、NATS 接入与 stream 前缀/凭据/TLS 路径的覆盖，凭据或 CA 文件本身还需通过 Compose override 挂载到容器内对应路径。
- **栈外独立 NATS**：设置 `TRAJECTA_QUEUE_BACKEND=nats`、`TRAJECTA_QUEUE_MODE=external` 与 `TRAJECTA_QUEUE_NATS_URL` 指向已有 broker，*不要*把 `nats` 加入 `COMPOSE_PROFILES`。需要 `creds_file`/`tls_ca` 时可在挂载的 `config/config.yaml` 中配置，或设置 `TRAJECTA_QUEUE_NATS_CREDS_FILE`/`TRAJECTA_QUEUE_NATS_TLS_CA`（由 `docker-compose.yml` 透传），并把文件 bind mount 进容器。
- 本地开发叠加 `docker-compose.override.yml` 时，启用 `nats` profile 会把 4222 发布到 `127.0.0.1:${TRAJECTA_NATS_PORT:-4222}`，方便宿主上的客户端；生产 base 文件不含该映射。

内置 `nats` 服务未启用鉴权或 TLS，只应留在 Compose 内部网络：生产 base 文件不发布 4222，override 的回环映射只用于本地开发，不要把它暴露到不可信网络。需要认证/TLS 时使用栈外 NATS，并在 `queue.nats.url`（含凭据或 `creds_file`）与 `tls_ca` 中配置。

profile 只控制是否启动 Compose 中的 `nats` 容器，应用侧仍由 `queue.backend` 与 `queue.mode` 决定用内存、嵌入式还是外部 NATS；切换后端或模式需要同时修改 `.env` 并重启 `serve`。

## NATS 实现（`internal/queue/nats`）

### 命名、stream 与 consumer

两种模式（嵌入式与外部）使用同一套命名。以下示例取默认 `stream_prefix: trajecta`；实现会把名称中 `[A-Za-z0-9_]` 之外的字符替换为 `_` 并裁剪首尾 `_`，空前缀回退 `trajecta`，超长名称截断并附 FNV 哈希后缀，避免不同长名称折叠到同一 stream/consumer。

| 类别 | topic | subject | JetStream stream | durable consumer（group/durable） |
|---|---|---|---|---|
| 任务 | `analysis` | `trajecta.analysis` | `trajecta_analysis`（WorkQueue） | `trajecta_analysis_analysis_workers`（`analysis-workers`） |
| 事件 | `cassette.recorded.fresh` | `trajecta.event.cassette.recorded.fresh` | `trajecta_event_cassette_recorded_fresh`（Limits，7d） | `trajecta_event_cassette_recorded_fresh_parse_workers`（`parse-workers`） |
| 事件 | `cassette.recorded.backfill` | `trajecta.event.cassette.recorded.backfill` | `trajecta_event_cassette_recorded_backfill`（Limits，7d） | `trajecta_event_cassette_recorded_backfill_parse_workers`（`parse-workers`） |
| 事件 | `mask.audit` | `trajecta.event.mask.audit` | `trajecta_event_mask_audit`（Limits，7d） | `trajecta_event_mask_audit_mask_audit_writers`（`mask-audit-writers`） |
| 通知 | `traffic` / `events` / `system` | `trajecta.notify.<topic>` | 无（Core NATS） | 无 |

- **任务 stream**：每 topic 一个 `WorkQueuePolicy` + `FileStorage` stream，subject 为 `<prefix>.<topic>`。`Open` 预建内置任务 stream；其他合法 topic 在首次使用时惰性创建；创建通过 `CreateOrUpdateStream` 幂等执行。`Consume` 创建或更新 durable pull consumer：`AckPolicy: AckExplicit`、`DeliverPolicy: DeliverAll`、`FilterSubject` 指向对应 subject，`AckWait`、`MaxDeliver` 与 durable 名由 `ConsumeOptions` 决定。work-queue topic 只应有一个 durable consumer，同一 topic 的竞争 worker 必须使用相同 durable 名。
- **事件 stream**：每 topic 一个 `LimitsPolicy` + `FileStorage` stream，`MaxAge` 固定为 7 天（`eventStreamMaxAge`），subject 为 `<prefix>.event.<topic>`。`Open` 预建三个内置事件 stream。`SubscribeEvent` 为每个 `Group` 创建独立的 durable pull consumer；`Group` 必填，不同 group 各自收到完整事件副本，同一 group 内的 worker 竞争。`AckPolicy: AckExplicit`、`DeliverPolicy: DeliverAll`。新加入的 group 从 stream 当前保留的最早事件开始消费；超过 7 天或已被 stream 限制淘汰的事件不可恢复。
- **通知**：直接用 Core NATS 发布到 `<prefix>.notify.<topic>`，不创建 stream；`Notify` 发布后 flush，使已订阅的接收方在调用返回前收到信号。
- 名称中的前缀与 topic 位置保留了 `event`/`notify` 段，使任务、事件、通知在 subject 与 stream 命名空间上互不重叠。

### 拉取、批量与节奏

- 消费循环（任务与事件共用）按 `BatchPolicy()` 读取建议的批量与批间隔；默认为 batch=10、interval=0。
- `batch <= 0` 表示暂停该车道：不拉取、不 ack，等待返回的间隔；间隔为 0 时回退 250ms。`cassette.recorded.backfill` 通过该机制读取 `analysis.queue` 的 `backfill_enabled`、`backfill_batch_size`、`backfill_interval_ms`：暂停时返回 `(0, 500ms)`，启用时返回当前批量与间隔；`cassette.recorded.fresh` 与 `analysis` 使用默认批量。
- 每批用 `consumer.Fetch(batch, FetchMaxWait(FetchTimeout))` 拉取；批内事件/消息按顺序串行处理。`interval > 0` 时在每批完成后等待，用于历史回填限速。
- `FetchTimeout` 默认 1s；Fetch 失败或批次错误时记录 warn，等待 250ms 后重试；上下文取消、broker 关闭或连接关闭属于正常退出。

### ack / nak、心跳与错误语义

任务与事件共用同一套 handler 错误契约（`queue.Handler` / `queue.EventHandler`）：

- 线上 envelope 不是合法 JSON：记录 error 并 ack，丢弃一次，避免坏消息无限重投。
- handler 执行期间每隔 `AckWait/3`（最小 10ms）调用 `Msg.InProgress()`，即 JetStream 在途心跳，避免长任务在 `AckWait` 到期时被当作丢失而重投。该心跳只刷新 JetStream 投递状态，**不**写数据库、不更新 `parse_jobs.updated_at`。
- handler 返回 `nil`：ack。
- handler 返回 `RetryAfter(err, delay)`：`NakWithDelay(delay)`；负延迟按 0 处理。
- handler 返回 `Terminal(err)`：记录 error 后 ack，丢弃该消息/事件（例如解析事件缺少 trace id、analysis 消息缺少 job id、无法解码的 payload）。
- handler 返回其他 error：记录 warn 后 `NakWithDelay(200ms)`（`defaultRetryDelay`）。
- handler 返回错误且消费上下文已取消：不 ack，调用 `Nak()` 将消息/事件交回队列；handler 返回 `nil` 时仍按成功 ack。
- handler panic：recover 后记录 error 与堆栈，并按可重试错误 `NakWithDelay(200ms)`。
- 上下文取消/关闭后已交给 handler 的消息保持未 ack；尚未取出的消息也不受影响。
- `MaxDeliver` 是 broker 侧的投递次数上限：NATS 在达到该次数后不再投递；它不修改账本行。解析账本另有应用层的 `parse_max_attempts` 上限，分析任务没有业务重试上限（见下文）。

`Close` 幂等：设置关闭标志、关闭连接与嵌入式 server，并通过关闭通道唤醒正在等待的消费循环；`Open`/`Close` 都不会删除持久化的 stream 内容。

### Envelope 与去重

任务消息 envelope 是 `queue.Message`（JSON）：

```json
{
  "id": "analysis:42",
  "kind": "analysis",
  "analysis_job_id": 42
}
```

事件 envelope 是 `queue.Event`（JSON）：

```json
{
  "id": "parse:<trace_id>:<updated_at-unix-nano>",
  "kind": "cassette.recorded",
  "payload": {"trace_id": "<trace_id>", "lane": "fresh"}
}
```

`mask.audit` 事件 `kind` 为 `"mask.audit"`，`payload` 为 `MaskAuditEvent{TraceID, Records}`，`id` 为 `mask.audit:<trace_id>`。

`id` 非空时分别作为 `Nats-Msg-Id` header；JetStream 在其去重窗口（服务端默认 2 分钟）内对相同 ID 去重：

- 解析事件 ID 由 trace id 与该行 `updated_at` 组成（`updated_at` 为零时退化为 `parse:<trace_id>`）；重新入队会推进 `updated_at`，因此产生新的事件 ID。
- analysis 消息 ID 为 `analysis:<job_id>`。
- 遮蔽审计事件 ID 为 `mask.audit:<trace_id>`。

解析事件只携带 trace id 与车道标记，重分析消息只携带 job id；worker 总是回读账本。账本与消息/事件不是同一事务：账本提交后由 store 调用 dispatcher 发布；发布失败仅告警，留给补发器。

### 通知投递

- `SubscribeNotify` 为每个订阅者注册 Core NATS 订阅并把订阅刷新到服务器后才进入等待循环；每个订阅者有一个 64 条的缓冲通道。
- 收到消息后先解码 `queue.Notification`，解码失败记录 error 丢弃；缓冲满时记录 debug 并丢弃，不阻塞 `Notify` 或其它订阅者；handler panic 被 recover 并记录 error，不影响订阅循环。
- 订阅随上下文取消或 broker 关闭退出，并取消 NATS 订阅。
- 当前 `serve` 只桥接 `traffic` 与 `events`；`system` 常量保留在契约中但 Monitor hub 只在本机采样，不经通知总线（见「通知桥接与 Monitor WS」）。

### 统计（`Stats`）

`natsqueue.Broker.Stats(ctx)` 同时列出**任务与持久事件**的 stream：1 个内置任务 stream（`analysis`）与 3 个内置事件 stream（`cassette.recorded.fresh`、`cassette.recorded.backfill`、`mask.audit`），共 4 行。每行给出 `topic`、`stream`、`subject`、`messages`、`bytes`、`consumers`、`consumer`、`pending`、`ack_pending`、`redelivered` 与可选的单 topic `error`。

- 整次快照有 2 秒超时；单个 topic 读取失败写入该 topic 的 `error`，其余 topic 仍报告。
- broker 关闭或连接断开时 `Connected=false`，所有内置 topic 带 `queue broker is not connected`，并返回错误。
- `Stats` 只读，不改变 stream/consumer 状态。

## 内存后端（`internal/queue/memory`）

`memory.Open` 在进程内维护任务、事件与通知状态；`Close` 或进程退出后全部丢弃。它遵循与 NATS 后端相同的 handler 错误契约与 `BatchPolicy` 暂停语义，差异如下：

- **任务**：`Publish` 在 topic 已达 `Options.MaxPending`（默认 1024，含 pending、delayed 与 in-flight）时返回 `ErrQueueFull`；任务 topic 只接受一个 durable 名（不一致时报错）；`AckWait` 被接受但不生效（handler 在消费 goroutine 内同步执行，不会因 `AckWait` 到期重投）；`MaxDeliver`（默认 10）达到后丢弃并记录 error。`FetchTimeout` 用于空闲时重新读取 `BatchPolicy`。
- **事件**：订阅组在第一次 `SubscribeEvent` 时注册。**在某个 topic 尚无注册消费组时发布的事件会被直接丢弃**，不会为后加入的组重放。组注册后，即使当前没有活跃消费者也会保留事件（受 `MaxPending` 限制），重启消费者可继续排空；组积压达到上限时丢弃最旧的**就绪**事件（若全部在途/延迟中则丢弃新事件）并记录 warn。
- **通知**：只发给当前连接的订阅者；每个订阅者缓冲默认 64，慢订阅者丢通知；无订阅者时直接丢弃；不重放、不持久。
- **去重**：不按消息 ID 去重；重复发布的相同 ID 会被分别投递（幂等仍由 handler 与账本保证）。
- **`Stats`**：列出内置任务与事件 topic（`analysis`、三个事件 topic）以及本进程已见/发布过的其他任务/事件 topic；任务 topic 的 `stream`/`subject` 为合成标签 `memory_<topic>` / `memory.<topic>`，事件 topic 为 `memory_event_<topic>` / `memory.event.<topic>`；`Connected=false` 时每个 topic 带 `queue broker is closed`。

内存后端的投递是进程内尽力而为：`serve` 在开始提供服务前启动消费 goroutine，但“消费组注册完成”与最早的录制/写入之间没有硬性握手；加上事件不重放，启动瞬间或背压满时可能丢事件。解析事件对应的 `queued` 账本行仍由 `RunRelay` 在 seen TTL 到期或重启后重新发布；`mask.audit` 事件丢失后由应用数据库里的 `credential_mask_audit_pending` 待办账本与待办 worker 补写，不依赖内存事件重放。需要可靠任务投递时应使用 NATS 后端。

## 发布、补发与消费（`internal/jobqueue`）

### Dispatcher：写入路径直发

`jobqueue.Dispatcher` 实现 `store.TaskDispatcher`，`serve` 启动后通过 `Store.SetTaskDispatcher` 挂到账本写入路径：

- `EnqueueParseJobsInLane` 提交批处理后，把其中 `status == "queued"` 的行交给 `DispatchParse`；解析按 `priority` 发布为 `cassette.recorded.fresh` 或 `cassette.recorded.backfill` 事件（`EventTopicForCassetteLane`，未知车道回退 fresh）。
- `CreateAnalysisJob` 仅在新建行为 `queued` 时调用 `DispatchAnalysis`，发布到 `analysis` 任务 topic；内联执行（`create*JobRunning`）直接以 `running` 创建，不发送任务消息。
- `TransactionScoped()` 为真时不直接发布，等事务提交后由后续写入或补发器处理；store 用 5 秒超时上下文调用 dispatcher，发布失败只记 warn，不让账本写入失败。
- 没有 dispatcher（CLI、离线测试）是合法状态：账本行照常写入，等待 `serve` 的补发器发布。

`Dispatcher` 在进程内保存已经发布过的键（解析按 trace id，analysis 按 job id），两者都记录账本行的 `updated_at` 代次，默认 TTL 30 分钟。直接 `DispatchParse`/`DispatchAnalysis` 每次都会主动发布并刷新记录；同一 trace 重新入队（attempts 归零且 `updated_at` 前进）会被视为新代次。analysis 行被释放或手动恢复重新入队时 `updated_at` 也会前进，relay 把它识别为新代次并再次发布；普通 `queued` 行的 `updated_at` 不变，仍在 TTL 内去重。

### Relay：只补发 `queued` 行

`Dispatcher.PublishPending(ctx, st, limit)`（`RunRelay` 在 `serve` 中默认每秒运行一次，limit 默认 500）：

- **keyset 轮转，不是固定窗口**：解析账本用 `ListQueuedParseJobsAfter(afterUpdatedAt, afterID, limit)`、分析账本用 `ListQueuedAnalysisJobsAfter(...)`，都按 `(updated_at ASC, id ASC)` 顺序从游标之后取至多 `limit` 行；首次（或游标归零后）从最老的 `queued` 行开始。游标跨 tick 保留，每轮推进到本轮最后访问的行；一轮返回少于 `limit` 行说明已到队尾，下一轮从最老行重新开始。因此 `limit` 只是每轮批量，不是永久窗口：超过 500 行的积压会在后续轮次全部被访问，新写入的 `queued` 行具有更新的 `updated_at`，会在当前或下一轮进入扫描。
- 游标对每一行访问都推进（包括 seen 跳过和发布失败的行）。发布失败不记入 seen，因此不会阻塞游标，并会在下一轮（绕回队尾后）重试；broker 长时间不可用时 relay 会持续轮转并返回首个发布错误，恢复后积压行仍能被全部补发。发布成功后记入 seen。
- 跳过 seen 的 TTL 为 30 分钟；进程重启后 seen 为空，补发器从最老的 `queued` 行开始重新扫。TTL 过期的行会再次发布（这是消息可能丢失时的兜底重投）。同一代次在 TTL 内最多发布一次，行进入运行/终态后不再出现在 `queued` 扫描中，因此不会因为轮转引入重复发布风暴。
- 补发器**不**领取、不执行、不修改任务状态；它只扫描 `queued` 行并发布事件/消息。worker 更新账本状态。
- 因此，CLI 命令写入的 `parse_jobs`/`analysis_jobs`、bundle import 排队的任务、服务启动前已存在但尚未投递的行，以及发布时 broker 不可用的行，会在 `serve` 启动或恢复后由 relay 补发。已处于 `running` 的行不在补发扫描范围内（见「已知边界」）。
- 手动把卡住的 `running` 行重新入队会推进 `updated_at`（解析行还归零 `attempts`），relay 将其识别为新代次并在 TTL 内重新发布；见下文「手动恢复」。
- relay 的失败日志每 30 秒最多告警一次，不中断循环。

重入队（`EnqueueParseJobsInLane` 对非 `running` 行）会把行重置为 `queued` 并把 `attempts` 归零，下一轮发布产生新的解析事件；直接发布路径在提交后立即发布，relay 的 seen 记录配合 `attempts == 0` 且 `updated_at` 前进识别为新代次。对 `running` 行的重入队保持该行不变，不发布新事件。

### Runner：三个消费车道与回填 planner

`jobqueue.Runner` 在 `serve` 的后台 goroutine 中运行：

- `cassette.recorded.fresh` 事件订阅：group `parse-workers`，路由到 `Parser.HandleTrace`，无额外节流（使用默认批量）。
- `cassette.recorded.backfill` 事件订阅：group `parse-workers`，同样路由到 `Parser.HandleTrace`，但使用 `analysis.queue` 的 `backfill_enabled`/`backfill_batch_size`/`backfill_interval_ms` 作为批量与节奏。
- `analysis` 任务消费：durable `analysis-workers`，路由到 `reanalysis.Worker.HandleJob`。
- `observeworker.BackfillPlanner`：按 30 秒常量间隔规划历史回填（启动时立即执行一次），不消费任务、不领取行；只按水位向 `parse_jobs` 写入 `backfill` 车道的候选项，由 dispatcher/relay 投递。
- 三个消费车道与 planner 各自独立 goroutine；任一车道的 setup 错误会取消本次 `Run` 并等待其余车道退出，`Run` 返回该错误。取消上下文时以 `nil` 正常退出。

`Runner` 不读写任务账本来决定是否有活可干：事件/消息到达即调用 handler；handler 自己重新读取账本并结算。`observeworker.Parser` 与 `reanalysis.Worker` 均不提供轮询循环，旧 `Worker.Run`/`ClaimParseJobs`/`reclaim`/`heartbeat` 入口已删除。

### 遮蔽审计事件消费者与待办 worker（`internal/recorder`、`internal/store`）

- 录制收尾、cassette 索引时，`Recorder.UpdateLogFile` 调用 `store.UpsertLogWithGroupingAndTraceIDAndPendingMaskAudits`：`logs` 行与 `credential_mask_audit_pending` 行在同一事务提交。待办行的 `original_value`/`stand_in_value` 与终表一样按 `store.SecretStorageMode()` 加密（`encrypted-local` 用本地密钥信封），规则、偏移、时间等元数据保持明文；`attempts=0`、`next_attempt_at=NULL`。
- 索引事务提交后，`Recorder.writeCredentialMaskAudit` 在配置了事件总线时发布 `mask.audit` 事件（`Recorder.SetEventBus`，由 `proxy.Handler.SetEventBus` 注入）；记录中的 `original`/`stand_in` 在 `store.SecretStorageMode() == "encrypted-local"` 时用本地密钥加密并标记 `sealed`。发布有 10 秒超时；发布失败时记录 warn 并回退到进程内遮蔽审计旁路队列（`SubmitMaskAudit`）。没有事件总线时直接走该旁路队列。
- `serve` 启动 `Handler.ConsumeMaskAuditEvents`，以消费组 `mask-audit-writers` 订阅 `mask.audit`（`AckWait=2m`、`MaxDeliver=10`、`FetchTimeout=1s`）。`HandleMaskAuditEvent` 解码 payload、按 `sealed` 解密，再调用 `store.ApplyCredentialMaskAuditRecords`：在一个事务里删除对应待办行、upsert `credential_mask_audits` 并写 `credential_masked` 系统事件。
- `serve` 同时启动 `Handler.RunMaskAuditPendingWorker`（`Recorder.RunMaskAuditPendingWorker`）：立即执行一轮，随后每 2 秒扫描已到期的待办行，每批最多 64 行、每轮最多 8 批；`ProcessMaskAuditPending` 对可读行调用 `ApplyCredentialMaskAuditRecords`（多 trace 同一事务），某行解密失败不阻塞同批其他行。成功时待办行随终表写入一起删除；失败时整批回滚、待办保留，并在账本记 `attempts+1` 与 `next_attempt_at`（2 秒起、封顶 5 分钟；同一行连续失败不会在退避到期前被再次选中）。数据库本身不可达时 worker 以最长 30 秒的内存退避暂停后续轮次；不丢弃待办行。
- 指标：`Recorder.FinalizeStats` 同时给出待办 worker 的 `mask_audit_batches`、`mask_audit_records`、`mask_audit_traces`（平均批量 = records / batches）、`mask_audit_failures`、`mask_audit_retries`、`mask_audit_pending`（最近一次观察到的待办行数）与 `mask_audit_last_batch`；`serve` 退出时在日志中输出这些计数。
- 幂等：审计行按 `(trace_id, event_index)` upsert，待办行在终表写入事务中删除。`mask.audit` 重投时若待办行已不在、终表行已存在，则整条记录跳过（不重复写行、不重复累加 `occurrence_count`）；没有待办行的历史事件（升级前遗留）若终表缺行仍会写入。空记录事件直接 ack。事件 `kind` 不符、payload 为空、JSON 损坏、缺少 trace id 等返回 `Terminal`（记录后 ack 丢弃）；解密或数据库写入失败返回普通错误，由后端重投。
- `serve` 启动时运行一次 `ReconcileCredentialMaskEvents`（通过 `startCredentialMaskEventReconciliation(..., 0, ...)`），为已有审计行补缺失的 `credential_masked` 事件，并执行一次性的旧可见性修复；不再有周期性对账。待办行的恢复由待办 worker 负责，不依赖该对账。

### 通知桥接与 Monitor WS

- `serve` 启动 `monitor.RunStoreNotificationBridge(syncCtx, traceStore, queueBroker)`：它是 `store.SubscribeChanges` 的唯一订阅者，把 store 的 `traffic`/`events` 变更映射为同名 `Notification` 并发布到共享通知总线（发布超时 2 秒，失败只告警，不影响写库）。store 侧的变更通知本身非阻塞且缓冲 64，桥接阻塞不会拖慢数据库写入。
- Monitor 的 WebSocket hub（`newRealtimeHub`）在注入 `queue.Notifier`（`RouteOptions.RealtimeNotifications`）时，只在至少一个标签页连接期间向 `traffic` 与 `events` 订阅通知；收到通知后向浏览器发布只带主题名的消息，浏览器据此重新拉取对应数据。没有标签页时订阅退出，通知由总线直接丢弃。
- `system` 不由通知总线驱动：它是 WebSocket hub 在至少一个标签页订阅 `system` 时每 5 秒在本机采样并推送的快照，不经 `store`/`notifier`。
- 没有注入 notifier 的调用方（单实例测试、旧构造路径）仍让 hub 直接订阅 store 的进程内变更通道；此时 `serve` 的 store→notifier 桥接不参与，避免同一次变更被推送两次。
- 录制、解析、重分析、事件收据等写路径仍通过 store 的 `notifyChange` 等触发变更；涉及 `session_summaries` / `session_projects` 的写入把待刷新标记与业务行放在同一数据库事务，后台 worker 由提交后的 signal 唤醒。变更通知只是刷新提示，读路径以 HTTP API 为准。

## 解析账本与投递

### 入队与重入队

- `Store.EnqueueParseJob(traceID)` 使用 `fresh` 车道；`EnqueueParseJobInLane`/`EnqueueParseJobsInLane` 支持指定车道并批量写行。
- 对不存在的 trace 插入 `status='queued'`、`attempts=0`、`priority=<lane>`。对已存在的行执行 upsert：
  - `status='running'` 时保留 `status`、`attempts`、`last_error`、`updated_at` 与 `priority`（不降级、不清零）。
  - 其他状态改为 `queued`、`attempts=0`、`last_error=''`，并更新 `updated_at`。
  - 车道：运行中的行保留；已是 `fresh` 且 `queued` 的行保留 `fresh`（历史扫描不得把新流量降级）；其余使用本次请求的车道。
- 入队/重入队只为 `queued` 行发布事件；已运行行不会因重入队产生新事件。
- 录制 finalize 完成后写入 `parse_jobs` 并发布；历史回填 planner、项目/资源 backfill、import 与 `analyze scan-cassettes` 写入的车道与发布路径见各自说明。

### 一条事件的处理流程（`Parser.HandleTrace`）

1. `ctx` 已取消：直接返回 `ctx.Err()`，事件保持未 ack，不触碰账本。
2. trace id 为空：事件 handler 返回 `Terminal`（ack 丢弃）。
3. 进程内 `keyedMutex` 拿不到：返回 `nil`（ack，重复投递；由当前持有者结算）。
4. 按 trace id 读取账本：不存在（trace 被清理或事件过期）→ `nil`（ack）；状态为终态（`parsed`/`degraded`/`failed`）→ `nil`（ack）。
5. 若 `attempts >= parse_max_attempts`：调用 `MarkParseJobFailed`（写失败 `system_events`）后返回 `nil`（ack）。这处理“上一次投递已递增 attempts，但在结算前崩溃/被终止”的情况。
6. `StartParseJob`：仅当行仍是 `queued` 或 `running` 时改为 `running` 并 `attempts+1`；不是可运行状态时重新读取行，终态则 ack，否则返回错误让事件重投。
7. 解析 cassette、读取 session、调用 `SaveObservationAndDerived`：observation、资源和项目派生索引与 `parse_jobs.status='parsed'` 在同一事务提交；同一事务还 upsert `session_projects` 的持久待刷新标记。session 项目 rollup 由派生刷新 worker 批量重建（或在无 worker 的调用方由读取前同步 flush），失败保留标记并按退避重试，不再只告警丢弃。
8. 自动 findings 扫描（`analysis.auto_scan_findings` 开启时）：失败不重试解析主体，任务标记 `degraded` 并写 `system_events`，返回 `nil`（ack）；成功则保持 `parsed`。
9. 调用 `MarkParseJobDone`（在 observation 事务已提升为 `parsed` 后为幂等的兜底写）；返回 `nil`（ack）。

失败路径 `failJob`：

- `ctx` 取消：调用 `ReleaseParseJob(id, attempts)`，把行退回 `queued` 并**回退本次 attempt**（`attempts-1`，不小于 0），返回 ctx 错误，事件不 ack。这样关停/中断不会消耗 `parse_max_attempts` 预算。
- 非 ctx 错误：调用 `RequeueOrFailParseJob(id, attempts, max, err)`：
  - `attempts >= max` → 行改为 `failed`，写失败 `system_events`，返回 `nil`（ack）。
  - 否则 → 行改为 `queued`，返回 `RetryAfter(err, 1s)`；NATS 延迟 1 秒重投同一事件（不立即发布新事件）。
  - 若尝试写状态时发现行已被重入队或新投递接管（`WHERE status='running' AND attempts=令牌` 不匹配），返回 `stale`，worker ack 当前事件，不覆盖新状态。
- 关停后重投的事件若发现账本仍是 `running`，`StartParseJob` 允许从 `running` 启动下一次 attempt；若此前 attempts 已达上限，则走第 5 步的 `MarkParseJobFailed`。
- `MarkParseJobDegraded` 接受 `running` 或 `parsed` 且要求 `attempts` 匹配，避免陈旧投递改写新状态；`SaveFindings` 成功可在同一事务把 `degraded` 恢复为 `parsed`，且不推进 `parse_jobs.updated_at`。

### 重试预算与时限

- `parse_max_attempts` 是应用层重试上限（范围 1–20，默认 3）。每次实际开始的投递消耗一次；故意中断（`ctx` 取消）退还本次；崩溃/重投消耗次数；达到上限后行进入 `failed` 并写系统事件。
- `AckWait=2m` 是 NATS 判定事件丢失并重投的超时；正常执行中的事件由 `InProgress` 心跳续期，所以长解析不会仅因耗时超过 2 分钟而被重投。内存后端不接受 `AckWait` 语义（无超时重投）。
- `MaxDeliver=100` 是 NATS 投递次数上限；正常失败路径下 `parse_max_attempts`（≤20）会先让任务进入 `failed` 并被 ack；但反复关停/重投也会消耗投递次数，可能先于 attempts 上限耗尽，此时行若仍为 `running`/`queued` 不会自动修复（见「已知边界」）。

### 历史回填 planner

`observeworker.BackfillPlanner`（`Run`/`PlanOnce`）仍从数据库选择历史 trace 并写入 `parse_jobs`（`backfill` 车道），**不**领取或执行任务：

- 每 30 秒运行一次（`plannerInterval` 常量，不能通过 `analysis.queue` 配置），启动后立即先执行一次；`ctx` 取消即停。
- 读取 `analysis.queue`：`backfill_enabled` 关闭或 `backfill_chunk_size <= 0` 时直接跳过；`backfill_low_watermark` 按 `queued + running` 的 backfill 行数判断水位；候选选择受 `backfill_scope`（`declarers`/`all`）与 `analysis.backfill` 游标约束。
- 终结水位规则保持不变：只有本代起点之后达到终态（`parsed`/`degraded`/`failed`）的候选才越过；`queued`/`running` 阻塞水位；成功解析但无项目声明的 trace 仍会成为 `parsed`，因此回填能终止。
- 一次 planner 可能通过 store 入队一批 trace；`serve` 中 dispatcher 在 store 提交后发布对应 backfill 事件。没有 dispatcher 时只需等待 relay 发布。
- 回填任务失败时不会立即越过水位：未到 `parse_max_attempts` 的失败由 NATS 延迟重投，`running`/`queued` 挡住游标；达到上限后显式 `failed` 才被水位越过。
- 切换 `backfill_scope` 会同时清空游标与完成标记；`reset-backfill` 亦然；旧格式游标（没有 `scope`/`generation_started_at`）首次运行时一次性失效。

### 一次性扫描：`trajecta analyze scan-cassettes`

`serve` 不再周期性（或启动时）遍历 cassette 目录。历史/遗留录制若从未索引或从未入队解析，由一次性命令补账：

```text
trajecta analyze scan-cassettes [--apply] [--limit N] [--window today|24h|7d|30d|all | --since RFC3339|YYYY-MM-DD]
```

- **默认 dry-run**：只扫描并报告，不写索引与账本；`--apply` 才索引未记录 cassette 并按 `backfill` 车道入队解析。`--apply` 与 `--dry-run` 互斥；`--window` 与 `--since` 互斥；`--limit` 负数、非法窗口/时间均为用法错误（退出码 3）。
- **候选判定**：cassette 没有 `logs` 行（未索引）、索引行没有 `trace_id`、或 trace 没有 `parse_jobs` 行（或解析状态不在已知取值内）。解析任务已是终态（`parsed`/`degraded`/`failed`）的文件不处理；`queued`/`running` 行不会被改写；不完整录制（fragment）与不可读文件只报告并跳过；命令**不删除、不重写**任何文件，也不删除孤立索引行。
- **时间过滤**：按 cassette 文件的修改时间（`--since` 为包含边界）。`--window today` 与 `24h` 都表示最近 24 小时；`7d`/`30d` 为最近 N 天；`all` 不设下界。`--since` 只接受 RFC3339 或 `YYYY-MM-DD`（日期按 UTC 当日 00:00）。
- **限额与续跑**：`--limit N` 按路径排序后只处理前 N 个候选；处理过的候选会离开候选集合，重复执行同一命令会继续向后推进。
- **写入与发布**：索引沿用与恢复 `Sync` 相同的 prelude/分组路径；索引或已有 trace id 通过 `EnqueueParseJobsInLane(..., "backfill")` 写入账本。若配置为 `queue.mode: external` 且 `queue.backend: nats`，`--apply` 在账本提交后再打开外部 NATS，通过同一个 `Dispatcher.PublishPending` 发布 queued 行（`publish_status=published`；`--limit N` 同时作为本次发布上限，0 表示按当前 queued 总量发布）；若不满足该条件，命令不启动任何队列后端：嵌入式 NATS 与 `memory` 只写账本，等待 `serve` 启动或其 relay 补发（`publish_status=deferred`，无待发布行时为 `nothing_pending`）。外部 NATS 连接/发布失败时账本已写入，命令返回非零并在结果中标记 `publish_status=failed`，queued 行留给 `serve` relay。
- **输出**：JSON/text 结果包含 `scanned`、`candidates`（`unindexed`/`missing_trace_id`/`missing_parse_job`/`unknown_parse_job`）、`selected`、`planned_index`、`planned_enqueue`、`indexed`、`enqueued`、跳过分类（`already_queued`/`running`/`parsed`/`degraded`/`failed`/`fragments`/`invalid`）、`since`、`publish_backend`、`publish_status`、`published` 与有界 `warnings`。
- **审计**：`--apply` 的成功记 `analysis.scan_cassettes` 操作审计行（`source=cli`）；发布失败记 failure；dry-run 不记。该命令与 `trajecta cassettes reconcile`（见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)）互补：后者对比 vault 与索引并报告 missing/orphan，`--apply` 走 `Sync` 恢复路径并以 `fresh` 车道入队新索引的解析；`scan-cassettes` 专注把未索引/未解析的 cassette 补齐到 `backfill` 车道。
- 相关测试：`internal/cli/analyze_scan_cassettes_test.go`、`internal/store/cassette_reconcile_test.go`。

### 手动恢复卡死任务：`trajecta analyze recover-stuck`

`running` 行没有租约、心跳或后台回收；消息丢失、进程被强杀、broker 达到 `MaxDeliver` 或队列存储丢失后，行会停留在 `running`。显式的人工恢复出口是 `trajecta analyze recover-stuck`（同时覆盖 `parse_jobs` 与 `analysis_jobs`），它不会自动运行，也不会抢占正常的长任务：

```text
trajecta analyze recover-stuck [--older-than 30m] [--action requeue|fail] [--kind all|parse|analysis] [--limit 100] [--apply]
```

- **默认 dry-run**：不带 `--apply` 时只打印队列快照、候选行与将要执行的动作，不写库、不写审计；`--apply` 与 `--dry-run` 互斥。`--older-than` 必须为正数，默认 `30m`（与可见性阈值一致）；`--limit` 是每个账本选择的上限（默认 100，`0` 表示全部）。`--action` 默认为 `requeue`，可选 `fail`；`--kind` 默认为 `all`。
- **选择条件与并发守卫**：候选为 `status='running' AND updated_at < now - --older-than`（按 `updated_at ASC, id ASC`）。`updated_at` 是当前 running 状态的开始/最后状态迁移时间；执行更新时再次检查同一条件，因此列出候选后已经完成、取消或被重启的行不会被改写，只计入 `skipped`。
- **`--action requeue`**：
  - `parse_jobs`：置为 `queued`、`attempts=0`、清空 `last_error`、推进 `updated_at`（与重新入队相同的新代次，恢复重试预算）；`priority` 车道保持不变。
  - `analysis_jobs`：置为 `queued`、清空 `finished_at`、推进 `updated_at`；**不重置 `attempts`**，因为它是完成/失败/释放迁移校验的所有权令牌，下一轮 `StartAnalysisJob` 会递增它，旧投递的令牌随之失效。
- **`--action fail`**：对应行置为 `failed`，写入 `last_error` 操作员原因并推进 `updated_at`（analysis 同时写 `finished_at`），同时点写与 worker 失败路径相同的系统事件（解析 `parse_failure` / 分析 `analysis_job_failure`）；迟到的旧投递不能覆盖终态。
- **发布**：命令只改账本，不启动任何队列后端、不删除数据。`requeue` 后的 `queued` 行由运行中的 `serve` relay 在下一轮扫描时发布（新 `updated_at` 代次可在 seen TTL 内重新发布）；若 `serve` 未运行，则行留在账本中，等下次 `serve` 启动后由 relay 发布。`--action fail` 无需发布。
- **审计**：`--apply` 成功记 `analysis.recover_stuck`（`source=cli`）操作审计行，摘要只含白名单字段 `mode=apply`、`action_note`、`scope`、`older_than_seconds`、`limit`、`count`、`queued`、`failed`、`skipped`；dry-run 与用法错误不记。任一行更新失败时命令返回非零、在警告中列出失败行（不含任意错误文本），并记 failure（`recover_stuck_failed`）。
- **输出**：JSON/text 结果包含 `mode`、`action`、`kind`、`older_than`、`cutoff`、`limit`、队列快照（`parse_queued`/`parse_running`、`analysis_queued`/`analysis_running`、`oldest_queued_age_seconds` 及按账本的等待秒数、`stuck_running` 及按账本的超时 running 数量）、`selected`/按账本计数、`requeued`/`marked_failed`/`skipped`、候选列表（安全标识、running 秒数、attempts 与 outcome）。
- **可见性**：`--older-than` 决定恢复候选；结果里的队列快照与 `GET /api/settings/analysis-queue`、Monitor 队列页一样，使用固定 30 分钟可见性阈值（`store.DefaultStuckRunningThreshold`）统计 `stuck_*`。因此可以把 `--older-than` 设得比 30 分钟更短或更长来只恢复一部分行，而页面的“超时运行中”仍按 30 分钟显示。
- **与其他入口的关系**：`analyze reparse --trace-id` 等同步重分析入口仍可用于单条 trace 的观察重建，但它们不提供按阈值批量处理两类 `running` 账本行的统一出口；卡住的 `running` 行请用本命令重新入队或标记失败。命令只改账本，不自动抢占仍存活的 worker；对可能仍在运行的长任务，应由操作员先确认再执行。
- 相关测试：`internal/store/job_recovery_test.go`、`internal/cli/analyze_recover_stuck_test.go`、`internal/jobqueue/dispatcher_test.go`。

## 重分析账本与投递

### 同步服务 API 与入队

`reanalysis.Service` 对外的同步/异步入队 API 保持原样：

- 同步方法（如 `ReparseTrace`、`ReanalyzeTrace`、`ReanalyzeSession`、`ReanalyzeBatch`）创建任务时直接写入 `running`、`attempts=1`、`started_at`，并立即在当前调用内执行；这类内联任务不会发布 `analysis` 消息（`CreateAnalysisJob` 仅在状态为 `queued` 时通知 dispatcher）。`started_at` 与 `attempts` 由创建时的 `markInlineJobRunning` 填入。
- `Enqueue*` 方法创建 `queued` 行；在 `serve` 中 store 直接发布到 `analysis` 任务 topic，否则等待 relay。
- 批量重分析的子任务通过 `EnqueueTraceReparse`/`EnqueueTraceReanalyze`/`EnqueueTraceRescan`/`EnqueueTraceRepairUsage` 创建为独立的 `queued` 任务，因此由任务队列投递；batch 父任务本身完成时只记录 `job_ids`，不等待子任务。
- session 重分析在任务内逐 trace 调用同步路径（内联子任务），受 session 任务的取消上下文约束。
- 解析固定使用 XIR 引擎（`internal/xirobserve`，entry exchange 内部回退 `pkg/observe`）；`analysis.parser_engine` 仅接受 `xir`，与队列后端无关。

### 一条任务消息的处理流程（`Worker.HandleJob`）

1. 读取 `analysis_jobs` 行；不存在 → ack；状态已是终态（`completed`/`failed`/`canceled`）→ ack。
2. 进程内 `jobLocks` try-lock；已有人持有 → ack 重复投递。
3. `StartAnalysisJob`：允许 `queued` 或 `running` → `running`，`attempts+1`，`started_at = COALESCE(started_at, now)`；终态行返回 `ErrAnalysisJobNotRunnable`，重新读取后若为终态则 ack，否则返回错误重投。
4. `Service.ExecuteJob(ctx, started)`：按 `job_type` 在调用内执行（不再自己启动轮询）。完成时 `MarkAnalysisJobCompleted`；非 ctx 失败 `MarkAnalysisJobFailed` 并写系统事件；`ctx` 取消在 defer 中 `ReleaseAnalysisJob` 把行退回 `queued`（不退还 `attempts`）。
5. 结果判定：
   - `ExecuteJob` 返回 `nil` → ack（状态已由 service 完成）。
   - `ctx` 取消 → 返回 `ctx.Err()`，消息不 ack；service 已把行退回 `queued`，并且 `ReleaseAnalysisJob` 在有 dispatcher 时会发布 `queued` 行，NATS 也会重投未 ack 消息（重复消息由 `jobLocks`/终态检查吸收）。
   - 非 ctx 失败：重新读取行；若已是终态（通常是 service 的 `MarkAnalysisJobFailed` 成功）→ 记录 warn 并 ack；若仍非终态（失败状态未能落库）→ 返回 `execErr`，消息重投。
6. 取消竞态：请求取消可把 `queued`/`running` 行改为 `canceled`（`MarkAnalysisJobCanceled`）。运行中的 service 之后尝试完成/失败/释放时会因 `status` 或 `attempts` 不匹配得到 `ErrAnalysisJobNotRunning`/`ErrAnalysisJobStale`；worker 重新读取到终态后 ack，不覆盖取消结果。若取消发生在执行期间，worker 记录 warn 后 ack。
7. 崩溃后的重投：NATS 因未 ack 重投消息时，行仍是 `running`；`StartAnalysisJob` 接受 `running` 并递增 `attempts` 继续执行。`attempts` 同时是完成/失败/释放的 CAS 令牌，陈旧投递的写入被忽略。

### 重试语义

- 分析任务**没有业务重试上限**：非 `ctx` 错误直接标记 `failed` 并写事件，不会自动重新排队；`ctx` 中断/进程崩溃后的重投是恢复机制，不是业务重试。
- `attempts` 对 analysis 是单调递增的所有权令牌：释放到 `queued` 时不退还 `attempts`，这样被释放投递的旧令牌不会与下一次启动重复（避免 ABA 陈旧写入）。
- `MaxDeliver=10` 是 NATS 侧投递次数上限；达到后不会再投递。`ReleaseAnalysisJob` 在退回 `queued` 时若配置了 dispatcher 会直接发布该行，但阻塞/极端情况下仍依赖 relay 补发 `queued` 行。
- 进程内重复/取消竞态由 `jobLocks` 与上述 CAS 共同处理；`MarkAnalysisJobFailed` 只在更新命中时写系统事件，陈旧执行者不会写失败事件。

## Monitor 与配置项（`analysis.queue`）

`analysis.queue` 存于应用数据库 `app_settings`，只保留以下字段；旧的 `parse_batch_size`、`parse_interval_ms`、`analysis_batch_size`、`analysis_interval_ms` 已删除：

| 字段 | 默认 | 范围 | 作用 |
|---|---|---|---|
| `parse_max_attempts` | 3 | 1–20 | 解析失败的重试上限，耗尽后记为 `failed` |
| `backfill_enabled` | `true` | 布尔 | 暂停历史回填车道；不影响新流量与按需重分析 |
| `backfill_batch_size` | 2 | 1–200 | 历史回填事件订阅每批拉取的事件数 |
| `backfill_interval_ms` | 5000 | 200–3600000 | 历史回填事件订阅批间停顿 |
| `backfill_chunk_size` | 1000 | 1–5000 | planner 每次低于水位时最多排队的 trace 数 |
| `backfill_low_watermark` | 200 | 1–10000 | backfill 车道的 `queued + running` 深度低于该值时补队列；1 表示只在空队列时补 |
| `backfill_scope` | `declarers` | `declarers`/`all` | 回填扫描的客户端 harness 范围 |

- 新流量解析与异步入队的重分析没有批量/轮询间隔配置：它们由事件/任务消息直接触发（同步 inline 重分析在请求内执行，不发消息），`cassette.recorded.fresh` 与 `analysis` 使用默认批量策略（batch=10、无批间隔）。`cassette.recorded.backfill` 使用上表的回填批量与间隔。
- 旧版写入的 JSON 中多余字段在读取时被忽略，保留字段仍生效；下一次保存只写上述字段。
- 设置 PATCH 在 `ConfigurationTransaction` 内读改写并校验，提交后立即更新进程内 `RuntimeSettings`；解析 handler 每次投递读取 `parse_max_attempts`，回填消费组与 planner 每次读取最新的回填快照，无需重启。运行中无 worker 时（例如仅 CLI 进程）只保存设置，响应中的 `runtime_attached` 为 `false`。
- 切换 `backfill_scope` 会在同一事务内清空回填游标与完成标记；`POST /api/settings/analysis-queue/reset-backfill` 同样清空游标（只排队解析，不改动已归属数据）。
- Monitor 的「系统 → 分析队列」页是状态视图，分三块：**队列状态**（后端 `nats`/`memory`、NATS 模式 embedded/external 及连接状态、stream 前缀、外部 URL 或嵌入式存储目录、`runtime_attached`；内存后端显示「内存队列」，连接状态来自内存 broker 统计，`stream_prefix` 为空）；**排队与 Topic 统计**（来自应用数据库账本的待解析/进行中/失败/已归属计数、重分析排队/运行中计数、最老 `queued` 等待时长（总计及按账本），以及超过 30 分钟仍 `running` 的解析/分析任务数量，另有每个 topic 的 stream、subject、messages、bytes、pending、ack_pending、redelivered 与可选 topic `error`）；**历史回填**（启用状态、范围、批量/间隔/入队条数/水位、游标或完成标记与「重新回填历史」）。
- Topic 表内容取决于后端：NATS 后端同时列出任务与持久事件 stream（`analysis`、`cassette.recorded.fresh`、`cassette.recorded.backfill`、`mask.audit`），页面为事件 topic 显示「新录制解析事件 / 历史回填解析事件 / 遮蔽审计事件」标签；内存后端同样列出内置任务与事件 topic（以及已见 topic，空时为零值）。表格每行展示 topic、`description · stream · subject` 副标题与消息数/字节数/待投递/待确认/重投；`Stats` 返回的 `consumers`/`consumer` 字段当前不在队列表单独渲染。NATS 后端显示 `NATS 连接` 状态；内存后端不显示外部地址或嵌入式存储目录。
- 页面读取 `GET /api/settings/analysis-queue?include_stats=1`：不带 `include_stats` 的 GET 仍只返回设置、账本计数、回填游标、`runtime_attached` 与 `queue` 可见性字段（Live 页与其它轻量读取不触发统计查询）；带 `include_stats=1` 时附加 `stats` 对象：`stats.transport`（`backend`、`mode`、`stream_prefix`、`connected`、`external_url` 或 `embedded_store_dir`）、`stats.topics[]` 与 `stats.error`。`stats.transport.external_url` 的 userinfo 与敏感 query 参数在响应前脱敏；内存后端的 `embedded_store_dir`/`external_url`/`stream_prefix` 被清空。`queue` 对象包含 `fresh_queued`/`fresh_running`/`backfill_queued`/`backfill_running`/`running`/`failed`/`attributed`（解析账本，`running` 是解析任务 running 总数）、`analysis_queued`/`analysis_running`（分析账本）、`oldest_queued_age_seconds` 与 `oldest_parse_queued_age_seconds`/`oldest_analysis_queued_age_seconds`（最老 `queued` 已等待秒数，空队列或不足 1 秒为 0）、`stuck_running_threshold_seconds`（固定 30 分钟可见性阈值）、`stuck_running`/`stuck_parse_running`/`stuck_analysis_running`（`updated_at` 早于阈值仍为 `running` 的行数）。**这些计数只是只读提示**：统计不改变任务状态，也不触发任何自动回收；手动恢复见 `trajecta analyze recover-stuck`。
- 统计来自 `queue.StatsProvider.Stats(ctx)`（NATS 与内存后端都实现）；整次快照在 NATS 上受 2 秒超时约束，单个 topic 读取失败写入该 topic 的 `error`，broker 连接失败写入 `stats.error`。统计失败不会让设置/账本读取失败，页面仍显示配置并标注「队列统计不可用」。
- 运行时策略（上表字段）在「修改配置」对话框中编辑，保存仍走 `PATCH /api/settings/analysis-queue`；对话框同时只读展示部署级 `queue.*` 接入与 Docker Compose 的 `.env` 片段（`COMPOSE_PROFILES=nats`、`TRAJECTA_QUEUE_BACKEND=nats`、`TRAJECTA_QUEUE_MODE=external`、`TRAJECTA_QUEUE_NATS_URL=nats://nats:4222`，以及可选的 stream 前缀/凭据/TLS 路径）。`queue.*` 仍需修改 `config/config.yaml` 或 `.env` 并重启 `serve`，页面不写入部署级配置。`POST /api/settings/analysis-queue/reset-backfill` 保留在「历史回填」面板。
- 实时页的解析队列深度仍按 `parse_jobs` 的 `fresh`/`backfill` 计数展示，由 `traffic` 实时主题更新，页面可见时另有 5 秒采样兜底。新增的重分析/最老等待/超时运行指标只在「系统 → 分析队列」页展示，不改变实时页字段。

## 启动、关闭与恢复

- `serve` 在打开 store 后、代理与 worker 之前通过 `factory.FromConfig` 打开消息后端（失败则退出码 1），安装 dispatcher，并启动 relay、runner、遮蔽审计事件消费者、遮蔽审计待办 worker、store→notifier 桥接与一次性凭据事件对账；`config/config.yaml` 的默认 NATS `embedded` 模式无需外部进程，`memory` 后端也不打开网络或磁盘队列。
- 关闭时先停止接收请求并排空 HTTP 在飞请求，再排空 recorder finalize 队列（其中会入队解析任务、发布遮蔽审计事件并写入待办行），随后取消后台上下文并等待 relay、runner（含三个消费车道与 planner）、遮蔽审计事件消费者、遮蔽审计待办 worker、通知桥接与其它后台 goroutine 退出；runner 取消时正在执行的 handler 收到取消信号，账本按各自中断路径释放/保留，消息/事件不 ack；之后关闭后端，停掉派生刷新 worker 并同步排空 `derived_refresh_pending`（失败保留标记供下次启动重试），最后关闭 store。NATS 嵌入式模式关闭时会等待进程内 NATS server 停止；内存后端关闭时丢弃队列，并唤醒等待中的消费者。未结算的 `credential_mask_audit_pending` 行留在应用数据库，重启后由待办 worker 继续处理。
- 未 ack 的任务消息与事件保留在 JetStream stream 中，下一次启动由 durable consumer 再次投递；账本状态不被后端关闭修改。事件 stream 的保留上限是 7 天。
- 若 NATS 队列存储在停机期间保留，未消费/未 ack 消息与事件继续有效。若丢弃了嵌入式队列存储目录：`queued` 账本行会在 `serve` 启动后由 relay 从最老行开始 keyset 轮转重新发布（进程内 seen 初始为空）；但 `running` 行不会由 relay 扫描，可能停留在 `running`，需要用 `trajecta analyze recover-stuck` 显式重新入队或标记失败（单条解析也可用 `analyze reparse --trace-id` 等同步入口结算，分析任务也可先取消再重新提交）。`memory` 后端重启等同丢弃全部未消费内存状态。
- Compose 托管的外部 NATS 使用 `nats-data` 卷；删除该卷或执行 `docker compose down -v` 等同于丢弃队列存储，恢复语义同上。切换后端（`nats` ↔ `memory`）、切换 NATS 模式（嵌入式 ↔ 外部）或更换 stream 前缀时，旧 broker 中未 ack 的消息/事件不会迁移；账本仍在应用数据库，`queued` 行由启动后的 relay 重新发布。
- `serve` 不再执行启动时或周期性的 cassette 目录遍历；录制在写路径完成索引，未索引或未解析的遗留文件用 `trajecta analyze scan-cassettes --apply` 补齐（或 `trajecta cassettes reconcile --apply` 做索引对账并按 fresh 车道入队），见「一次性扫描」与 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)。
- 应用数据库仍是备份与恢复的主对象；`{{output_dir}}/queue` 是运行时投递状态，不是与 `parse_jobs`/`analysis_jobs` 并列的事实源。存储与备份总览见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)。

## 已知边界

- **单实例**：当前不支持多个 `serve` 实例共享同一应用库与队列；进程内锁只防止单进程重复执行。external NATS 模式只是把 broker 放在外部进程，不代表多实例受支持。跨实例的严格单飞未保证。
- **无 HA**：没有 leader 选举、队列镜像或主备切换；嵌入式 NATS 生命周期跟随 `serve`。
- **投递语义为 at-least-once**：任务消息与事件可能在未 ack、超时、重投、补发或消费组重连时重复到达；业务 handler 依靠账本状态、attempts 令牌与进程内锁保证幂等/不覆盖。通知是 at-most-once 且丢弃不补。
- **事件不重放超过保留期**：NATS 事件 stream 的 `MaxAge` 固定 7 天；超过保留期或 stream 淘汰的事件无法恢复。解析事件丢了可由 relay 从 `queued` 账本行补发；遮蔽审计不再依赖事件不丢：trace 索引事务同时写入 `credential_mask_audit_pending`，事件过期或达到 `MaxDeliver` 被丢弃后由待办 worker 补写审计行与系统事件（启动对账只由已有审计行补系统事件，不反向补审计行）。只有待办行与终表行都已不存在（例如数据库被回滚或人工清理）时审计才无法重建。
- **内存后端不持久**：任务/事件/通知随进程退出丢失；事件在无订阅组时被丢弃、积压满时丢弃就绪事件；不按 ID 去重。解析/分析账本行仍会被 relay 补发，但启动瞬间或背压丢事件后的重新发布可能要等 seen TTL（30 分钟）到期或 `serve` 重启；`mask.audit` 事件丢失后由同一数据库里的待办账本与待办 worker 补写，不依赖内存事件重放。
- **没有数据库 claim/lease/reclaim/heartbeat**：`parse_jobs.updated_at` 不再是租约；`attempts` 是结算令牌和解析重试计数；`running` 行只由消息投递驱动继续，不会由后台数据库任务回收。卡死的 `running` 行只能通过 `trajecta analyze recover-stuck --apply` 手动重新入队或标记失败；该命令只做显式账本改写，不是租约。
- **重投次数有 broker 上限**：解析事件消费组 `MaxDeliver=100`、遮蔽审计消费组 `MaxDeliver=10`、分析消费者 `MaxDeliver=10`；达到上限后不再投递且不会改写账本行。消息/事件在 `running` 状态被丢弃或队列存储丢失时，该行可能保持 `running`，需要用 `trajecta analyze recover-stuck` 显式重新入队/标记失败（见「手动恢复卡死任务」与「启动、关闭与恢复」）。
- **内联任务无队列消息**：同步重分析（包括 HTTP 同步执行路径和 session 子任务）直接在请求内执行；若进程在运行中断，没有未 ack 消息可供重投，行可能保持 `running`，可先取消再重新提交；也可以 `recover-stuck --action requeue` 把行重新入队，由 relay 发布 `analysis` 消息交给 worker。
- **队列配置是部署级**：`queue.*` 改动需要重启 `serve`；`analysis.queue` 中的重试上限与回填节奏是运行时可热更新的。`queue.backend`/`queue.mode` 与后端连接失败会使 `serve` 退出。
- **`analysis.queue` 旧字段兼容**：存储行中的旧批量/轮询字段会被忽略并在下次保存时移除；旧行的保留字段仍按当前范围校验/归一。

## 验证入口

- 契约与错误语义：`internal/queue/queue_test.go`（任务/事件 topic 常量、envelope、RetryAfter/Terminal 分类）。
- NATS 后端：`internal/queue/nats/broker_test.go`（嵌入式不监听 TCP、存储目录 `0700`、work-queue stream 与 explicit-ack consumer、发布/消费/ack、错误/panic/取消、批量暂停与间隔、重启持久化与去重、心跳与默认值、`Stats` 含任务与事件 stream）；`events_test.go`（事件 Limits stream、多消费组 fan-out、保留期、重复投递）；`notify_test.go`（Core NATS 通知扇出、无订阅丢弃、缓冲背压）。
- 内存后端：`internal/queue/memory/broker_test.go`、`task_test.go`、`event_test.go`、`notification_test.go`、`stats_test.go`（非持久、队列上限、事件无组丢弃、AckWait 无效、通知丢弃、统计）。
- 后端选择：`internal/queue/factory/factory_test.go`。
- 发布器与补发：`internal/jobqueue/dispatcher_test.go`（写入即发布事件/消息、补发器只扫 queued、keyset 轮转覆盖超过 limit 的解析/分析积压、broker 不可用跨轮重试、seen 代次与 TTL 去重、解析/分析重新入队代次）；`internal/jobqueue/runner_test.go`（三条消费车道路由、回填策略、planner）。
- 遮蔽审计事件与待办账本：`internal/recorder/mask_audit_events_test.go`（事件发布/回退、消费与幂等、坏 payload Terminal）、`internal/recorder/mask_audit_pending_test.go`（索引与待办同事务落库、事件丢失后重启补写、待办 worker 触发与批量、重投幂等）、`internal/store/mask_audit_pending_store_test.go`（事务原子性、多 trace 批量、失败回滚与退避重试、损坏行隔离与恢复、清理与密钥轮换）。
- 通知桥接：`internal/monitor/realtime_notify_test.go`（store→notifier→WS 主题、system 本地、无 notifier 回退）。
- 解析/重分析账本：`internal/store/job_ledger_test.go`、`internal/store/job_invariants_test.go`、`internal/store/job_recovery_test.go`（keyset 查询顺序、最老 queued/卡死计数、手动 requeue/fail 的守卫与 attempts 令牌）、`internal/store/observation_tx_test.go`、`internal/reanalysis/worker_test.go`、`internal/reanalysis/backfill_consistency_test.go`。
- 解析 worker 与回填：`internal/observeworker/handle_trace_test.go`、`worker_test.go`、`atomic_worker_test.go`、`queue_lane_test.go`。
- 一次性扫描：`internal/cli/analyze_scan_cassettes_test.go`；索引对账：`internal/store/cassette_reconcile_test.go`。
- 设置、API 与 UI：`internal/store/analysis_queue_test.go`、`internal/monitor/server_analysis_queue_test.go`、`internal/cli/analyze_recover_stuck_test.go`、`web/monitor-ui/tests/system-queue.spec.js`。
- 配置校验：`internal/config/queue_test.go`。
- 状态机模型：`formal/tla/JobQueue.tla`（解析账本与事件投递）、`formal/tla/AnalysisQueue.tla`（重分析账本与任务投递）；运行方式见 [formal/README.md](../formal/README.md)。
