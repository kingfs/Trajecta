# 任务队列与 NATS 投递

Trajecta 的解析与重分析任务采用“数据库账本 + 消息队列投递”的形态：

- **任务账本仍在应用数据库**：`parse_jobs` 记录每条 trace 的解析状态，`analysis_jobs` 记录每个重分析任务的状态、尝试次数与结果。账本决定任务是什么、是否完成、失败原因与重试次数；它不依赖消息队列中的消息是否仍在。
- **NATS JetStream 负责投递**：`internal/queue` 定义与后端无关的 work-queue 契约，`internal/queue/nats` 提供基于 NATS JetStream 的实现，`internal/jobqueue` 把账本写入连接到队列发布，并运行消费者与补发器。业务 worker 只消费消息，不轮询数据库领取任务。
- **当前只有单实例支持**：`serve` 进程内启动调用器、消费者与补发器；同一 trace/任务在单进程内由 `keyedMutex`/`jobLocks` 串行化。跨 `serve` 实例的严格单飞、高可用与多实例共享队列均未实现，见「已知边界」。

本文只描述当前代码事实。部署与存储总览见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)，状态机与不变量见 [隐式状态机清单](./STATE_MACHINES.md)，语义解析与重分析见 [语义解析、Observation IR 与审计](./OBSERVATION_AND_AUDIT.md)，Monitor 操作见 [Monitor 使用指南](./MONITOR_GUIDE.md)。

## 职责与边界

### 账本是唯一事实源

- `parse_jobs`：一条 trace 一行（`trace_id` 唯一）。字段包括 `status`、`priority`（`fresh`/`backfill`）、`attempts`、`last_error` 与时间戳。状态取值见 [STATE_MACHINES.md](./STATE_MACHINES.md) 第 6 节。
- `analysis_jobs`：每行是一个 `trace_reparse`、`trace_rescan`、`trace_repair_usage`、`trace_reanalyze`、`session_reanalyze` 或 `batch_reanalyze` 任务；字段包括 `job_type`、`target_type`/`target_id`、`status`、`attempts`、`steps_json`、`request_json`、`result_json`、`last_error` 与时间戳。状态取值见第 7 节。
- 发布一条消息只表示“账本里已有这条待处理任务，请 worker 去处理”；worker 收到消息后按 trace id 或 analysis job id 读取账本，所有状态迁移仍落在数据库。消息丢失、重复投递或发布失败不会改变账本内容本身。
- 发布失败时账本行仍然保留为 `queued`，补发器会重新发布；消费侧通过 `attempts` 令牌避免陈旧执行者覆盖新状态。

### 队列只承诺 work-queue 语义

`internal/queue.Broker` 当前只提供两个操作：`Publish(ctx, topic, msg)` 与 `Consume(ctx, topic, options, handler)`。每个 topic 是一个 work queue：一条消息由一个消费者处理，处理成功后 ack；未 ack 的消息会被重新投递。该契约**不是**广播/事件总线：没有事件总线意义上的 fan-in/fan-out（多订阅者分发或跨 topic 汇聚）实现，也不向多个订阅者各投一份。多个生产者可向同一 topic 发布，多个 worker 可竞争同一 durable consumer，但一条消息仍只交给一个消费者处理。`internal/queue` 的注释明确说明，若需要广播，需要单独的 stream 类型、`Limits`/`Interest` 策略与接口，目前不在契约内。

当前固定三个 topic：

| Topic | 用途 |
|---|---|
| `parse.fresh` | 代理刚录制的新 trace 的解析 |
| `parse.backfill` | 历史回填扫描出来的解析 |
| `analysis` | 重分析任务（trace / session / batch，含 batch 拆出的子任务） |

### 进程内串行化与恢复

- `observeworker.Parser` 持有 `keyedMutex`，按 trace id 对同一进程内并发投递的解析消息做 try-lock；拿不到锁的重复消息直接 ack（丢弃），由持有者结算账本。
- `reanalysis.Worker` 持有 `jobLocks`，按 analysis job id 对同一进程内并发投递做 try-lock；重复投递直接 ack。
- 这两把锁只覆盖单个 `serve` 进程；它们不构成跨实例的分布式锁。消费与结算的正确性仍由账本的 `UPDATE ... WHERE status = ... AND attempts = ...` 守卫保证，但跨实例的严格单飞不是当前支持的部署形态。

## 配置

队列传输是部署配置，位于 `config/config.yaml` 的 `queue:` 段，不走 `app_settings`。broker 地址、嵌入式存储目录必须在打开数据库与 worker 之前确定，切换属于重启级决策。`internal/config` 在 `Load` 与 `ValidateServe` 两处调用 `ValidateQueue`。

| YAML 键 | 环境变量 | 默认值 | 说明 |
|---|---|---|---|
| `queue.mode` | `TRAJECTA_QUEUE_MODE` | `embedded` | `embedded` 或 `external`；值亦接受 `embed`/`nats`，最终归一为前两者 |
| `queue.embedded.store_dir` | `TRAJECTA_QUEUE_EMBEDDED_STORE_DIR` | `{{trace.output_dir}}/queue` | 仅嵌入式模式的 JetStream 文件存储目录；空值按 `trace.output_dir` 推导；目录不存在时以 `0700` 创建 |
| `queue.nats.url` | `TRAJECTA_QUEUE_NATS_URL` | 空 | `external` 模式必填；`ValidateQueue` 要求带 scheme 与主机，接受 `nats`、`tls`、`ws`、`wss` |
| `queue.nats.creds_file` | `TRAJECTA_QUEUE_NATS_CREDS_FILE` | 空 | 外部模式可选 NATS `.creds` 凭据文件 |
| `queue.nats.tls_ca` | `TRAJECTA_QUEUE_NATS_TLS_CA` | 空 | 外部模式可选 CA bundle；缺失或不可读会使连接失败 |
| `queue.nats.stream_prefix` | `TRAJECTA_QUEUE_NATS_STREAM_PREFIX` | `trajecta` | stream 与 durable consumer 的名称前缀；配置层允许字母、数字、`_`、`-`，最多 64 字符 |

校验失败会使 `config.Load`/`serve` 启动失败：

- 未知 `queue.mode` 直接报错；`external` 缺少或非法的 `queue.nats.url` 报错。
- `queue.embedded.store_dir` 不要求配置，入口解析时自动推导默认目录；在 `internal/queue/nats.Open` 中嵌入式模式仍会拒绝空目录。
- external 模式首次连接失败不会无限重试，`serve` 启动失败退出；这避免 NATS 地址不可达时进程卡在启动重试循环里。

### 两种模式

**嵌入式（默认）**：`internal/queue/nats.Open` 在 `serve` 进程内用 `nats-server` 启动一个 NATS server，设置 `DontListen: true`、`JetStream: true`、`StoreDir` 指向解析后的目录，然后通过 `nats.InProcessServer` 建立进程内连接。服务器不监听任何 TCP 端口；`server.Addr()` 为空。JetStream 使用 `FileStorage`，队列存储位于 `{{trace.output_dir}}/queue`（或显式目录），需要保留待投递消息时该目录必须位于持久文件系统上。

**外部**：连接 `queue.nats.url` 指定的 NATS 部署；可选 `creds_file`（`nats.UserCredentials`）与 `tls_ca`（`nats.RootCAs`）。除连接方式外，stream/consumer 的命名、创建与消费逻辑与嵌入式完全共用；业务 worker 与 store 不感知当前模式。

两种模式使用同一套 stream 与 subject 命名：

- subject：`<prefix>.<topic>`，例如默认前缀下为 `trajecta.parse.fresh`、`trajecta.parse.backfill`、`trajecta.analysis`。
- stream：`<prefix>_<topic>`，topic 中的 `.` 替换为 `_`，例如 `trajecta_parse_fresh`、`trajecta_parse_backfill`、`trajecta_analysis`。
- durable consumer：`<stream>_<durable>`，例如默认前缀下 `parse-workers` 对应 `trajecta_parse_fresh_parse_workers` 与 `trajecta_parse_backfill_parse_workers`，`analysis-workers` 对应 `trajecta_analysis_analysis_workers`。
- 名称归一化：运行时把前缀与 durable 中 `[A-Za-z0-9_]` 之外的字符替换为 `_` 并裁剪首尾 `_`；空前缀回退 `trajecta`；超长名称截断并附 FNV 哈希后缀，避免不同长名称折叠到同一 stream/consumer。

`stream_prefix` 让多个部署共享同一个 NATS 账号时不会发生 stream/consumer 名称冲突；它不是安全隔离边界（NATS 账号与凭据仍由部署负责）。

### Docker Compose 部署

`docker-compose.yml` 内置可选的 `nats` 服务，使用 Compose profile `nats`：

- **默认（嵌入式）**：`.env` 不启用该 profile，且 `queue.mode` 保持默认 `embedded`。`docker compose -f docker-compose.yml up -d` 只启动 `trajecta` 与 `postgres`，不创建 `nats` 容器或 `nats-data` 卷；NATS 在 `trajecta` 进程内运行。
- **Compose 托管独立 NATS**：在 `.env` 中启用 profile 并切到外部模式：

  ```dotenv
  COMPOSE_PROFILES=nats
  TRAJECTA_QUEUE_MODE=external
  TRAJECTA_QUEUE_NATS_URL=nats://nats:4222
  ```

  不需要额外传入 `--profile` 或 `-f` 文件：Compose 自动读取 `.env` 中的 `COMPOSE_PROFILES`，`docker compose -f docker-compose.yml up -d` 会启动 `nats` 服务。该服务使用 `${NATS_IMAGE:-nats:2.15-alpine}`，以 `-js -sd /data -m 8222` 启动，JetStream 数据写入独立的 `nats-data` 卷，健康检查访问容器内 `http://127.0.0.1:8222/healthz`；`trajecta` 的 `depends_on.nats` 带 `required: false`，profile 未启用时不要求该服务存在，启用时等它 healthy 后再启动。生产 base 文件不向宿主发布 NATS 端口，只有容器网络内的 4222 供 `trajecta` 使用。
- **Compose 环境变量透传**：`docker-compose.yml` 会把 `TRAJECTA_QUEUE_MODE`、`TRAJECTA_QUEUE_NATS_URL`、`TRAJECTA_QUEUE_NATS_STREAM_PREFIX`、`TRAJECTA_QUEUE_NATS_CREDS_FILE`、`TRAJECTA_QUEUE_NATS_TLS_CA` 与 `TRAJECTA_QUEUE_EMBEDDED_STORE_DIR` 传入 `trajecta`；空值不会覆盖挂载的 `config/config.yaml`。因此只编辑 `.env` 就能完成 NATS 接入与 stream 前缀/凭据/TLS 路径的覆盖，凭据或 CA 文件本身还需通过 Compose override 挂载到容器内对应路径。
- **栈外独立 NATS**：设置 `TRAJECTA_QUEUE_MODE=external` 与 `TRAJECTA_QUEUE_NATS_URL` 指向已有 broker，*不要*把 `nats` 加入 `COMPOSE_PROFILES`。需要 `creds_file`/`tls_ca` 时可在挂载的 `config/config.yaml` 中配置，或设置 `TRAJECTA_QUEUE_NATS_CREDS_FILE`/`TRAJECTA_QUEUE_NATS_TLS_CA`（由 `docker-compose.yml` 透传），并把文件 bind mount 进容器。
- 本地开发叠加 `docker-compose.override.yml` 时，启用 `nats` profile 会把 4222 发布到 `127.0.0.1:${TRAJECTA_NATS_PORT:-4222}`，方便宿主上的客户端；生产 base 文件不含该映射。

内置 `nats` 服务未启用鉴权或 TLS，只应留在 Compose 内部网络：生产 base 文件不发布 4222，override 的回环映射只用于本地开发，不要把它暴露到不可信网络。需要认证/TLS 时使用栈外 NATS，并在 `queue.nats.url`（含凭据或 `creds_file`）与 `tls_ca` 中配置。

profile 只控制是否启动 Compose 中的 `nats` 容器，应用侧仍由 `queue.mode` 决定用嵌入式还是外部 NATS；切换模式需要同时修改 `.env` 并重启 `serve`。

## 队列实现（`internal/queue/nats`）

### Stream 与 consumer

- 每个 topic 创建一个 `WorkQueuePolicy` + `FileStorage` 的 JetStream stream，subject 为对应的 `<prefix>.<topic>`。`Open` 预建三个内置 topic 的 stream；其他合法 topic 在首次使用时就地创建，stream 创建通过 `CreateOrUpdateStream` 幂等执行。
- `Consume` 时创建或更新 durable pull consumer：`AckPolicy: AckExplicit`、`DeliverPolicy: DeliverAll`、`FilterSubject` 指向对应 subject，`AckWait`、`MaxDeliver` 与 durable 名由 `ConsumeOptions` 决定。consumer 名称按 `ConsumeOptions.Durable` 派生；同一 topic 的竞争 worker 必须使用相同 durable 名。
- `Runner` 当前使用：
  - `parse.fresh` 与 `parse.backfill`：durable `parse-workers`，`AckWait=2m`，`MaxDeliver=100`，`FetchTimeout=1s`。
  - `analysis`：durable `analysis-workers`，`AckWait=2m`，`MaxDeliver=10`，`FetchTimeout=1s`。

### 拉取、批量与节奏

- 消费循环按 `BatchPolicy()` 读取建议的批量与批间隔；默认为 batch=10、interval=0（`parse.fresh` 与 `analysis` 使用默认）。
- `batch <= 0` 表示暂停该车道：不拉取、不 ack，等待返回的间隔；间隔为 0 时回退 250ms。`parse.backfill` 通过该机制读取 `analysis.queue` 的 `backfill_enabled`、`backfill_batch_size`、`backfill_interval_ms`：暂停时返回 `(0, 500ms)`，启用时返回当前批量与间隔。
- 每批用 `consumer.Fetch(batch, FetchMaxWait(FetchTimeout))` 拉取；批内消息按顺序串行处理。`interval > 0` 时在每批完成后等待，用于历史回填限速。
- Fetch 失败或批次错误时记录 warn，等待 250ms 后重试；上下文取消、broker 关闭或连接关闭属于正常退出。

### ack / nak 与心跳

处理单个消息时：

- 消息体不是合法 JSON envelope：记录 error 并 ack，丢弃一次，避免坏消息无限重投。
- handler 执行期间每隔 `AckWait/3`（最小 10ms）调用 `Msg.InProgress()`，即 NATS 侧的在途心跳，避免长任务在 `AckWait` 到期时被当作丢失而重投。该心跳只刷新 JetStream 投递状态，**不**写数据库、不更新 `parse_jobs.updated_at`。
- handler 返回 `nil`：ack。
- handler 返回 `RetryAfter(err, delay)`：`NakWithDelay(delay)`；负延迟按 0 处理。
- handler 返回 `Terminal(err)`：记录 error 后 ack，丢弃该消息（例如解析消息缺少 trace id、analysis 消息缺少 job id）。
- handler 返回其他 error：记录 warn 后 `NakWithDelay(200ms)`（`defaultRetryDelay`）。
- handler 返回错误且消费上下文已取消：不 ack，调用 `Nak()` 将消息交回队列；handler 返回 `nil` 时仍按成功 ack。
- handler panic：recover 后记录 error 与堆栈，并按可重试错误 `NakWithDelay(200ms)`。
- 上下文取消/关闭后已交给 handler 的消息保持未 ack；尚未取出的消息也不受影响。
- `MaxDeliver` 是 broker 侧的投递次数上限：NATS 在达到该次数后不再投递；它不修改账本行。解析账本另有应用层的 `parse_max_attempts` 上限，分析任务没有业务重试上限（见下文）。

`Close` 幂等：设置关闭标志、关闭连接与嵌入式 server，并唤醒正在等待的消费循环；`Open`/`Close` 都不会删除持久化的 stream 内容。

### 消息 envelope 与去重

`queue.Message` 是 JSON envelope：

```json
{
  "id": "parse:<trace_id>:<updated_at-unix-nano>",
  "kind": "parse",
  "lane": "fresh",
  "trace_id": "<trace_id>"
}
```

analysis 消息携带 `kind: "analysis"` 与 `analysis_job_id`。`id` 非空时作为 `Nats-Msg-Id` header，JetStream 在其去重窗口内对相同 ID 去重：

- 解析消息 ID 由 trace id 与该行 `updated_at` 组成（`updated_at` 为零时退化为 `parse:<trace_id>`）；重新入队会推进 `updated_at`，因此产生新的消息 ID。
- analysis 消息 ID 为 `analysis:<job_id>`。

消息只携带标识，不携带账本快照；worker 总是回读账本行。账本与消息不是同一事务：账本提交后由 store 调用 dispatcher 发布；发布失败仅告警，留给补发器。

## 发布、补发与消费（`internal/jobqueue`）

### Dispatcher：写入路径直发

`jobqueue.Dispatcher` 实现 `store.TaskDispatcher`，`serve` 启动后通过 `Store.SetTaskDispatcher` 挂到账本写入路径：

- `EnqueueParseJobsInLane` 提交批处理后，把其中 `status == "queued"` 的行交给 `DispatchParse`；解析消息按 `priority` 路由到 `parse.fresh` 或 `parse.backfill`。
- `CreateAnalysisJob` 仅在新建行为 `queued` 时调用 `DispatchAnalysis`；内联执行（`create*JobRunning`）直接以 `running` 创建，不发送队列消息。
- `TransactionScoped()` 为真时不直接发布，等事务提交后由后续写入或补发器处理；store 用 5 秒超时上下文调用 dispatcher，发布失败只记 warn，不让账本写入失败。
- 没有 dispatcher（CLI、离线测试）是合法状态：账本行照常写入，等待 `serve` 的补发器发布。

`Dispatcher` 在进程内保存已经发布过的键（解析按 trace id 并记录 `updated_at` 代次；analysis 按 job id），默认 TTL 30 分钟。直接 `DispatchParse`/`DispatchAnalysis` 每次都会主动发布并刷新记录；同一 trace 重新入队（attempts 归零且 `updated_at` 前进）会被视为新代次。

### Relay：只补发 `queued` 行

`Dispatcher.PublishPending(ctx, st, limit)`（`RunRelay` 在 `serve` 中默认每秒运行一次，limit 默认 500）：

- 读取最近更新的 `queued` 解析行（`ListRecentParseJobs("queued", limit)`，按 `updated_at DESC, id DESC`）与 `queued` 的分析任务（`ListAnalysisJobs(queued, "", "", limit)`，按创建时间倒序），跳过进程内 seen 集合已记录、且仍在 TTL 内的行后重新发布；发布成功后记入 seen。
- 跳过 seen 的 TTL 为 30 分钟；进程重启后 seen 为空，补发器从最新的 `queued` 行开始重新发布（每次每类至多 limit 条，默认 500）。随着已发布的行进入运行/终态或被消费，更早的 `queued` 行进入后续扫描范围。TTL 过期或发布失败的行也会再次发布。
- 补发器**不**领取、不执行、不修改任务状态；它只扫描 `queued` 行并发布消息。worker 更新账本状态。
- 因此，CLI 命令写入的 `parse_jobs`/`analysis_jobs`、bundle import 排队的任务、服务启动前已存在但尚未投递的行，以及发布时 broker 不可用的行，会在 `serve` 启动或恢复后由 relay 补发。已处于 `running` 的行不在补发扫描范围内（见「已知边界」）。

重入队（`EnqueueParseJobsInLane` 对非 `running` 行）会把行重置为 `queued` 并把 `attempts` 归零，下一轮发布产生新的解析消息；直接发布路径在提交后立即发布，relay 的 seen 记录配合 `attempts == 0` 且 `updated_at` 前进识别为新代次。对 `running` 行的重入队保持该行不变，不发布新消息。

### Runner：三个消费者与回填 planner

`jobqueue.Runner` 在 `serve` 的后台 goroutine 中运行：

- `parse.fresh` 消费者：路由到 `Parser.HandleTrace`，无额外节流（使用默认批量）。
- `parse.backfill` 消费者：同样路由到 `Parser.HandleTrace`，但使用 `analysis.queue` 的 `backfill_enabled`/`backfill_batch_size`/`backfill_interval_ms` 作为批量与节奏。
- `analysis` 消费者：路由到 `reanalysis.Worker.HandleJob`。
- `observeworker.BackfillPlanner`：按 30 秒常量间隔规划历史回填（启动时立即执行一次），不消费任务、不领取行；只按水位向 `parse_jobs` 写入 `backfill` 车道的候选项，由 dispatcher/relay 投递。
- 三个消费者与 planner 各自独立 goroutine；任一 lane 的 setup 错误会取消本次 `Run` 并等待其余 lane 退出，`Run` 返回该错误。取消上下文时以 `nil` 正常退出。

`Runner` 不读写任务账本来决定是否有活可干：消息到达即调用 handler；handler 自己重新读取账本并结算。`observeworker.Parser` 与 `reanalysis.Worker` 均不再提供轮询循环，旧 `Worker.Run`/`ClaimParseJobs`/`reclaim`/`heartbeat` 入口已删除。

## 解析账本与投递

### 入队与重入队

- `Store.EnqueueParseJob(traceID)` 使用 `fresh` 车道；`EnqueueParseJobInLane`/`EnqueueParseJobsInLane` 支持指定车道并批量写行。
- 对不存在的 trace 插入 `status='queued'`、`attempts=0`、`priority=<lane>`。对已存在的行执行 upsert：
  - `status='running'` 时保留 `status`、`attempts`、`last_error`、`updated_at` 与 `priority`（不降级、不清零）。
  - 其他状态改为 `queued`、`attempts=0`、`last_error=''`，并更新 `updated_at`。
  - 车道：运行中的行保留；已是 `fresh` 且 `queued` 的行保留 `fresh`（历史扫描不得把新流量降级）；其余使用本次请求的车道。
- 入队/重入队只为 `queued` 行发布消息；已运行行不会因重入队产生新消息。

### 一条消息的处理流程（`Parser.HandleTrace`）

1. `ctx` 已取消：直接返回 `ctx.Err()`，消息保持未 ack，不触碰账本。
2. trace id 为空：返回 `nil`（ack；malformed 消息由消费者兜底）。
3. 进程内 `keyedMutex` 拿不到：返回 `nil`（ack，重复投递；由当前持有者结算）。
4. 按 trace id 读取账本：不存在（trace 被清理或消息过期）→ `nil`（ack）；状态为终态（`parsed`/`degraded`/`failed`）→ `nil`（ack）。
5. 若 `attempts >= parse_max_attempts`：调用 `MarkParseJobFailed`（写失败 `system_events`）后返回 `nil`（ack）。这处理“上一次投递已递增 attempts，但在结算前崩溃/被终止”的情况。
6. `StartParseJob`：仅当行仍是 `queued` 或 `running` 时改为 `running` 并 `attempts+1`；不是可运行状态时重新读取行，终态则 ack，否则返回错误让消息重投。
7. 解析 cassette、读取 session、调用 `SaveObservationAndDerived`：observation、资源和项目派生索引与 `parse_jobs.status='parsed'` 在同一事务提交；随后重建 session 项目 rollup（失败仅告警）。
8. 自动 findings 扫描（`analysis.auto_scan_findings` 开启时）：失败不重试解析主体，任务标记 `degraded` 并写 `system_events`，返回 `nil`（ack）；成功则保持 `parsed`。
9. 调用 `MarkParseJobDone`（在 observation 事务已提升为 `parsed` 后为幂等的兜底写）；返回 `nil`（ack）。

失败路径 `failJob`：

- `ctx` 取消：调用 `ReleaseParseJob(id, attempts)`，把行退回 `queued` 并**回退本次 attempt**（`attempts-1`，不小于 0），返回 ctx 错误，消息不 ack。这样关停/中断不会消耗 `parse_max_attempts` 预算。
- 非 ctx 错误：调用 `RequeueOrFailParseJob(id, attempts, max, err)`：
  - `attempts >= max` → 行改为 `failed`，写失败 `system_events`，返回 `nil`（ack）。
  - 否则 → 行改为 `queued`，返回 `RetryAfter(err, 1s)`；NATS 延迟 1 秒重投同一消息（不立即发布新消息）。
  - 若尝试写状态时发现行已被重入队或新投递接管（`WHERE status='running' AND attempts=令牌` 不匹配），返回 `stale`，worker ack 当前消息，不覆盖新状态。
- 关停后重投的消息若发现账本仍是 `running`，`StartParseJob` 允许从 `running` 启动下一次 attempt；若此前 attempts 已达上限，则走第 5 步的 `MarkParseJobFailed`。
- `MarkParseJobDegraded` 接受 `running` 或 `parsed` 且要求 `attempts` 匹配，避免陈旧投递改写新状态；`SaveFindings` 成功可在同一事务把 `degraded` 恢复为 `parsed`，且不推进 `parse_jobs.updated_at`。

### 重试预算与时限

- `parse_max_attempts` 是应用层重试上限（范围 1–20，默认 3）。每次实际开始的投递消耗一次；故意中断（`ctx` 取消）退还本次；崩溃/重投消耗次数；达到上限后行进入 `failed` 并写系统事件。
- `AckWait=2m` 是 NATS 判定消息丢失并重投的超时；正常执行中的消息由 `InProgress` 心跳续期，所以长解析不会仅因耗时超过 2 分钟而被重投。
- `MaxDeliver=100` 是 NATS 投递次数上限；正常失败路径下 `parse_max_attempts`（≤20）会先让任务进入 `failed` 并被 ack；但反复关停/重投也会消耗投递次数，可能先于 attempts 上限耗尽，此时行若仍为 `running`/`queued` 不会自动修复（见「已知边界」）。

### 历史回填 planner

`observeworker.BackfillPlanner`（`Run`/`PlanOnce`）仍从数据库选择历史 trace 并写入 `parse_jobs`（`backfill` 车道），**不**领取或执行任务：

- 每 30 秒运行一次（`plannerInterval` 常量，不能通过 `analysis.queue` 配置），启动后立即先执行一次；`ctx` 取消即停。
- 读取 `analysis.queue`：`backfill_enabled` 关闭或 `backfill_chunk_size <= 0` 时直接跳过；`backfill_low_watermark` 按 `queued + running` 的 backfill 行数判断水位；候选选择受 `backfill_scope`（`declarers`/`all`）与 `analysis.backfill` 游标约束。
- 终结水位规则保持不变：只有本代起点之后达到终态（`parsed`/`degraded`/`failed`）的候选才越过；`queued`/`running` 阻塞水位；成功解析但无项目声明的 trace 仍会成为 `parsed`，因此回填能终止。
- 一次 planner 可能通过 store 入队一批 trace；`serve` 中 dispatcher 在 store 提交后发布对应 backfill 消息。没有 dispatcher 时只需等待 relay 发布。
- 回填任务失败时不会立即越过水位：未到 `parse_max_attempts` 的失败由 NATS 延迟重投，`running`/`queued` 挡住游标；达到上限后显式 `failed` 才被水位越过。
- 切换 `backfill_scope` 会同时清空游标与完成标记；`reset-backfill` 亦然；旧格式游标（没有 `scope`/`generation_started_at`）首次运行时一次性失效。

## 重分析账本与投递

### 同步服务 API 与入队

`reanalysis.Service` 对外的同步/异步入队 API 保持原样：

- 同步方法（如 `ReparseTrace`、`ReanalyzeTrace`、`ReanalyzeSession`、`ReanalyzeBatch`）创建任务时直接写入 `running`、`attempts=1`、`started_at`，并立即在当前调用内执行；这类内联任务不会发布队列消息（`CreateAnalysisJob` 仅在状态为 `queued` 时通知 dispatcher）。`started_at` 与 `attempts` 由创建时的 `markInlineJobRunning` 填入。
- `Enqueue*` 方法创建 `queued` 行；在 `serve` 中 store 直接发布到 `analysis`，否则等待 relay。
- 批量重分析的子任务通过 `EnqueueTraceReparse`/`EnqueueTraceReanalyze`/`EnqueueTraceRescan`/`EnqueueTraceRepairUsage` 创建为独立的 `queued` 任务，因此由队列投递；batch 父任务本身完成时只记录 `job_ids`，不等待子任务。
- session 重分析在任务内逐 trace 调用同步路径（内联子任务），受 session 任务的取消上下文约束。
- `analysis.parser_engine` 等配置仍由 `reanalysis.New`/worker 选项传入；与队列模式无关。

### 一条消息的处理流程（`Worker.HandleJob`）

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
| `backfill_batch_size` | 2 | 1–200 | 历史回填消费者每批拉取的消息数 |
| `backfill_interval_ms` | 5000 | 200–3600000 | 历史回填消费者批间停顿 |
| `backfill_chunk_size` | 1000 | 1–5000 | planner 每次低于水位时最多排队的 trace 数 |
| `backfill_low_watermark` | 200 | 1–10000 | backfill 车道的 `queued + running` 深度低于该值时补队列；1 表示只在空队列时补 |
| `backfill_scope` | `declarers` | `declarers`/`all` | 回填扫描的客户端 harness 范围 |

- 新流量解析与异步入队的重分析不再有批量/轮询间隔配置：它们由队列消息直接触发（同步 inline 重分析在请求内执行，不发队列消息），`Fresh` 与 `analysis` 消费者使用默认批量策略（batch=10、无批间隔）。
- 旧版写入的 JSON 中多余字段在读取时被忽略，保留字段仍生效；下一次保存只写上述字段。
- 设置 PATCH 在 `ConfigurationTransaction` 内读改写并校验，提交后立即更新进程内 `RuntimeSettings`；解析 handler 每次投递读取 `parse_max_attempts`，回填消费者与 planner 每次读取最新的回填快照，无需重启。运行中无 worker 时（例如仅 CLI 进程）只保存设置，响应中的 `runtime_attached` 为 `false`。
- 切换 `backfill_scope` 会在同一事务内清空回填游标与完成标记；`POST /api/settings/analysis-queue/reset-backfill` 同样清空游标（只排队解析，不改动已归属数据）。
- Monitor 的「系统 → 分析队列」页是状态视图，分三块：**队列状态**（传输模式 embedded/external、NATS 连接状态、stream 前缀、外部 URL 或嵌入式存储目录、`runtime_attached`）；**排队与 Topic 统计**（来自应用数据库账本的待解析/进行中/失败/已归属计数，以及来自 JetStream 的每个 topic 的 stream、subject、messages、bytes、pending、ack_pending、redelivered 与可选 topic `error`）；**历史回填**（启用状态、范围、批量/间隔/入队条数/水位、游标或完成标记与「重新回填历史」）。
- 页面读取 `GET /api/settings/analysis-queue?include_stats=1`：不带 `include_stats` 的 GET 仍只返回设置、账本计数、回填游标与 `runtime_attached`（Live 页与其它轻量读取不触发 NATS 查询）；带 `include_stats=1` 时附加 `stats` 对象：`stats.transport`（`mode`、`stream_prefix`、`connected`、`external_url` 或 `embedded_store_dir`）、`stats.topics[]` 与 `stats.error`。`stats.transport.external_url` 的 userinfo 与敏感 query 参数在响应前脱敏。
- 统计来自 `natsqueue.Broker.Stats(ctx)`：逐个内置 topic 读取 stream 信息与 consumer 列表，整次快照有 2 秒超时；单个 topic 读取失败写入该 topic 的 `error`，broker 连接失败写入 `stats.error`。统计失败不会让设置/账本读取失败，页面仍显示配置并标注「队列统计不可用」。
- 运行时策略（上表字段）在「修改配置」对话框中编辑，保存仍走 `PATCH /api/settings/analysis-queue`；对话框同时只读展示部署级 `queue.*` 接入与 Docker Compose 的 `.env` 片段（`COMPOSE_PROFILES=nats`、`TRAJECTA_QUEUE_MODE=external`、`TRAJECTA_QUEUE_NATS_URL=nats://nats:4222`，以及可选的 stream 前缀/凭据/TLS 路径）。`queue.*` 仍需修改 `config/config.yaml` 或 `.env` 并重启 `serve`，页面不写入部署级配置。`POST /api/settings/analysis-queue/reset-backfill` 保留在「历史回填」面板。
- 实时页的解析队列深度仍按 `parse_jobs` 的 `fresh`/`backfill` 计数展示，由 `traffic` 实时主题更新，页面可见时另有 5 秒采样兜底。

## 启动、关闭与恢复

- `serve` 在打开 store 后、代理与 worker 之前打开队列 broker（失败则退出码 1），安装 dispatcher，并启动 relay 与 runner；`config/config.yaml` 的默认 `embedded` 模式无需外部进程。
- 关闭时先停止接收请求并排空 HTTP 在飞请求，再排空 recorder finalize 队列（其中会入队解析任务），随后取消后台上下文并等待 relay、runner 与其它后台 goroutine 退出；runner 取消时正在执行的 handler 收到取消信号，账本按各自中断路径释放/保留，消息不 ack；之后关闭 broker，最后关闭 store 并冲刷派生队列。嵌入式模式关闭时会等待进程内 NATS server 停止。
- 未 ack 的消息保留在 JetStream stream 中，下一次启动由 durable consumer 再次投递；账本状态不被队列关闭修改。
- 若队列存储在停机期间保留，未消费/未 ack 消息继续有效。若丢弃了嵌入式队列存储目录：`queued` 行会在 `serve` 启动后由 relay 重新发布（进程内 seen 初始为空）；但 `running` 行不会由 relay 扫描，可能停留在 `running`，需要通过显式重分析/重新入队处理（解析可用 `analyze reparse --trace-id` 等同步入口结算，分析任务可先取消再重新提交）。
- Compose 托管的外部 NATS 使用 `nats-data` 卷；删除该卷或执行 `docker compose down -v` 等同于丢弃队列存储，恢复语义同上。从嵌入式切换到外部 NATS（或反向）时，旧 broker 中未 ack 的消息不会迁移；账本仍在 Postgres，`queued` 行由启动后的 relay 重新发布。
- 应用数据库仍是备份与恢复的主对象；`{{output_dir}}/queue` 是运行时投递状态，不是与 `parse_jobs`/`analysis_jobs` 并列的事实源。存储与备份总览见 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)。

## 已知边界

- **单实例**：当前不支持多个 `serve` 实例共享同一应用库与队列；进程内锁只防止单进程重复执行。external NATS 模式只是把 broker 放在外部进程，不代表多实例受支持。跨实例的严格单飞未保证。
- **无 HA**：没有 leader 选举、队列镜像或主备切换；嵌入式 NATS 生命周期跟随 `serve`。
- **只有 work-queue 契约**：没有广播/事件总线的 fan-in/fan-out 实现；不存在向多个消费者各投一份的语义。
- **at-least-once**：消息可能在未 ack、超时、重投或补发时重复到达；业务 handler 依靠账本状态、attempts 令牌与进程内锁保证幂等/不覆盖。
- **没有数据库 claim/lease/reclaim/heartbeat**：`parse_jobs.updated_at` 不再是租约；`attempts` 是结算令牌和解析重试计数；`running` 行只由消息投递驱动继续，不会由后台数据库任务回收。
- **重投次数有 broker 上限**：解析消费者 `MaxDeliver=100`、分析消费者 `MaxDeliver=10`；NATS 达到上限后不再投递且不会改写账本行。队列消息在 `running` 状态被丢弃或队列存储丢失时，该行可能保持 `running`，需要显式修复/重新提交（见「启动、关闭与恢复」）。
- **内联任务无队列消息**：同步重分析（包括 HTTP 同步执行路径和 session 子任务）直接在请求内执行；若进程在运行中断，没有未 ack 消息可供重投，行可能保持 `running`，可先取消再重新提交。
- **队列配置是部署级**：`queue.*` 改动需要重启 `serve`；`analysis.queue` 中的重试上限与回填节奏是运行时可热更新的。
- **旧字段兼容**：`analysis.queue` 存储行中的旧批量/轮询字段会被忽略并在下次保存时移除；旧行的保留字段仍按当前范围校验/归一。

## 验证入口

- 契约与错误语义：`internal/queue/queue_test.go`。
- JetStream 实现：`internal/queue/nats/broker_test.go`（嵌入式不监听 TCP、存储目录 `0700`、work-queue stream 与 explicit-ack consumer 拓扑、发布/消费/ack、RetryAfter/Terminal/普通错误/panic/取消、批量暂停与间隔、重启持久化与去重、心跳与默认值、`Stats` 快照与关闭后的未连接状态）。
- 发布器与补发：`internal/jobqueue/dispatcher_test.go`（写入即发布、补发器只扫 queued、发布失败可恢复）；`internal/jobqueue/runner_test.go`（三 topic 路由、回填策略）。
- 账本与 store 守卫：`internal/store/job_ledger_test.go`、`internal/store/job_invariants_test.go`、`internal/store/observation_tx_test.go`。
- 解析与重分析 worker：`internal/observeworker/handle_trace_test.go`、`worker_test.go`、`atomic_worker_test.go`、`queue_lane_test.go`；`internal/reanalysis/worker_test.go`、`backfill_consistency_test.go`。
- 设置、API 与 UI：`internal/store/analysis_queue_test.go`、`internal/monitor/server_analysis_queue_test.go`、`web/monitor-ui/tests/system-queue.spec.js`。
- 配置校验：`internal/config/queue_test.go`。
- 状态机模型：`formal/tla/JobQueue.tla`（解析账本与投递）、`formal/tla/AnalysisQueue.tla`（重分析账本与投递）；运行方式见 [formal/README.md](../formal/README.md)。
