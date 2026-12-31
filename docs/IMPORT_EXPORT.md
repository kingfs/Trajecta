# 导入与导出（多部署数据合并）

本文说明 `trajecta export` / `trajecta import` 的当前行为：把一个部署的录制数据与不可重建的状态导出成一个 bundle，再合并进另一个部署。

适用场景是把家里和公司的两套 Trajecta 合并到一台机器上集中分析，以及把历史数据迁移到新机器后继续增量导入。两条命令都只在 CLI 提供，Monitor 没有对应入口；两者都假定执行时 `serve` 已停止。

## 命令

```bash
# 导出（时间窗必填，或显式 --all）
# --out 是输出目录，文件名按写入时刻自动生成
trajecta export --since 2026-09-01 --until 2026-10-01 \
  --out /app/data/backups --source-name office
#   -> /app/data/backups/trajecta-export-20261111T143255Z-20260901-20261001.tar.gz

# 省略 --out 时默认写入 <trace.output_dir>/backups
trajecta export --all --source-name office
#   -> ./data/traces/backups/trajecta-export-20261111T143255Z-all.tar.gz

# 想自己指定文件名：--name（不加后缀会自动补 .tar.gz / .tar）
trajecta export --all --out /app/data/backups --name office-before-upgrade

# 未指定 --password 时自动生成随机密码，并在命令结束时打印一次
# （也可以 --password 指定，或用环境变量 TRAJECTA_EXPORT_PASSWORD）

# 先干跑，看清将发生什么
trajecta import office-2026-09.tar.gz --password '<pw>'

# 确认后写入
trajecta import office-2026-09.tar.gz --password '<pw>' --apply
# 密码也可放环境变量 TRAJECTA_IMPORT_PASSWORD
```

常用开关：

| 开关 | 作用 |
| --- | --- |
| `export --since/--until` | `logs.recorded_at` 的闭区间窗口；`--since` 只给下界，`--until` 只给上界 |
| `export --all` | 不设窗口，导出全部录制，并额外归档未被 `logs` 索引的孤儿 `.http` |
| `export --out` | **输出目录**（不存在会创建）；缺省为 `{{output_dir}}/backups`。若值本身以 `.tar` / `.tar.gz` / `.tgz` 结尾，则按精确文件路径处理（兼容脚本） |
| `export --name` | 在 `--out` 目录内使用指定文件名；不含归档后缀时自动补 `.tar.gz` / `.tar`，不允许含路径分隔符 |
| `export --password` | 指定 bundle 密码；缺省则生成随机密码并只打印一次 |
| `export --allow-plaintext` | 不加密（bundle 内含解密后的渠道凭据，慎用）；与 `--password` 互斥 |
| `export --compression` | `gzip`（默认）或 `none`；300 GB 级数据可关压缩以换 CPU |
| `export --force` | 覆盖已存在的 bundle 文件（仅对显式文件路径/`--name` 有意义；自动生成的名称不会覆盖已有备份，冲突时追加 `-2`、`-3`…） |
| `export --log-file` | 把逐条明细日志同时写入文件 |
| `import --apply` | 真正写库、落盘；不带时只做完整检查并输出报告 |
| `import --channel-map <src-id>=<dst-id>` | 强制把源渠道合并到指定目标渠道（可重复） |
| `import --channel-strategy create` | 不按 base_url+key 合并，一律新建渠道 |
| `import --keep-existing-files` | 目标已有同名但内容不同的 cassette 时保留目标文件并记冲突，不做覆盖 |

两个命令都支持全局 `--format json`，报告走与其他命令相同的 JSON envelope。

## 路径与错误边界

导入仅导入普通 `.http` cassette 文件，其他 tar 文件类型仍被忽略；tar 条目和数据库行中的 cassette 相对路径都会校验，拒绝绝对路径、盘符前缀、NUL 和 `..` 穿越，反斜杠按路径分隔符处理；旧版本 `host:port` 目录里的 `:` 会与写入端一致地改成 `_`（盘符前缀仍拒绝）。文件检查、写入、覆盖备份和回滚通过 `os.Root` 限制在目标输出目录内，拒绝符号链接逃逸。新建 cassette 为 `0600`，目录为 `0700`；不会改写 cassette 内容。导出 manifest 编码失败返回错误，不创建残包，也不会因 `--force` 损坏已有文件。

## 导出内容

导出的是「原始录制 + 不可重建的状态」；能由 cassette 重新解析出来的派生数据不导出。

| 类别 | 表 | 处理 |
| --- | --- | --- |
| 渠道配置 | `channel_configs`、`channel_credentials`、`channel_models`、`model_aliases`、`model_catalog`、`channel_probe_runs` | 导出；主 API key、额外 API key 与 `headers_json` 中的密钥在导出时解密 |
| 项目合并 | `project_aliases` | 导出；操作员维护的路径等价关系（把容器路径/挂载路径并到同一项目），属于配置而非派生数据 |
| 应用设置（白名单） | `app_settings` 的 `routing.settings`、`rates.alerts`、`responses.function_executors.config_snapshot`、`plugins.channels`、`plugins.detectors` | 导出；导入时只在目标缺失该键时写入 |
| 原始录制索引 | `logs` | 导出，保留原 `trace_id`、`mod_time_ns`、`file_size` |
| 上游 exchange 索引 | `upstream_exchanges` | 导出；`cassette_path` 在导入时重写 |
| 遮蔽审计 | `credential_mask_audits`、`credential_mask_event_states` | 导出；真值/假值在导出时解密、导入时用目标密钥重加密。`credential_mask_audit_pending` 是待办账本，不随包导出：`trajecta export` 在生成 bundle 前先以最多 8 批（每批 64 行）结算源库里遗留的待办行，失败只告警、不改导出退出码；正常启动过的部署待办通常为空 |
| LLM 分析结果 | `analysis_runs` | 导出；数字自增主键在导入时重新分配 |
| Responses 运行时状态 | `responses`、`response_items` | 导出 |
| 审计轨迹 | `request_audits`、`execution_events`、`tool_call_audits` | 导出 |
| 管理操作审计 | `operation_audit_logs` | 导出；整表导出（不受 `--since/--until` 时间窗影响），导入按 `id` 只追加缺失行，已有审计行不更新、不删除；`change_summary_json` 原样传递，不做密钥解密/重加密 |
| 运维事件 | `system_events` | 导出；按 `fingerprint` 合并，保留目标的已读/已解决状态 |
| 原始字节 | `<output_dir>/**/*.http` | 按被导出 `logs` 行引用的路径复制，保留文件 mtime |

不导出：

- `trace_observations`、`trace_findings`、`parse_jobs`、`analysis_jobs`、`session_summaries`、`resources`、`trace_resources`、`trace_projects`、`session_projects`：都能由 cassette 重建（项目归属由解析时的 prompt 声明推导），目标侧由解析事件/任务与 `analyze refresh` 重新生成；导入结束后会自动为最近 5000 条 trace 写入一次项目回填的 `parse_jobs` 账本行，`serve` 启动后由 relay 发布 `cassette.recorded.backfill` 事件、解析消费组消费（`trajecta import` 本身不启动消息后端）；`serve` 不再在启动时跑 `Sync`，索引缺失时另用 `trajecta analyze scan-cassettes --apply` 或 `trajecta cassettes reconcile --apply` 补齐；
- `semantic_nodes`：已由迁移 `20261111000000_drop_semantic_nodes` 废弃，运行时代码不再读写；旧版本导出的 bundle 若仍携带该表，导入时**容忍跳过**（见下文「冲突与跳过」），不报错也不写库；
- `datasets`、`dataset_examples`、`eval_runs`、`scores`、`experiment_runs`：eval 功能已整体退役，导出不再产出这五张表；旧版本导出的 bundle 若仍携带它们，导入时**容忍跳过**（见下文「冲突与跳过」），不报错也不写库；
- `users`、`api_tokens`：每套部署独立鉴权，不做合并；
- `parser_versions`、`upstream_targets`、`upstream_models`：已退役（`parser_versions` 只写不读，后两张是遗留投影），不属于 bundle 搬运表，导出不会产出；它们由迁移 `20261231235900_drop_retired_schema` 清理（`parser_versions` 仅在为空时 DROP）；
- `app_settings` 中的 `telemetry.install_id`、`network.proxy` 与两条 `system_events.credential_mask_*_repaired_v1` 修复标记：属于单机身份或环境状态，导入无意义；
- `{{output_dir}}/secret_mask_mappings.db`（bbolt 遮蔽映射）：与本机主密钥绑定，不跨机迁移。

## Bundle 格式

一个流式写入的 tar（默认再套 gzip，可选再套密码信封），布局固定：

```text
manifest.json                       # format=trajecta-export/v1、时间窗、各表行数、cassette 统计
db/channel_configs.jsonl            # 按导出顺序，每行一条记录
db/channel_credentials.jsonl
db/channel_models.jsonl
...                                 # 共 20 张表
db/logs.jsonl
db/credential_mask_event_states.jsonl
db/operation_audit_logs.jsonl
cassettes/<相对路径>.http           # 位于最后，流式复制
```

- `manifest.json` 是完整性契约：导入时逐表核对行数，不符即判定 bundle 被截断并整体中止。
- 表记录一律是 JSON Lines，时间统一为 RFC3339Nano；`NULL` 为 JSON `null`。
- 加密信封：`TRAJECTA-EXPORT-1` 魔数 + 一行 JSON 头（scrypt 参数、salt、nonce seed）+ 64 KiB 分块 AES-256-GCM，末块为带认证标签的哨兵，因此截断和篡改都会被检测出来。密码由 scrypt（N=32768, r=8, p=1）派生。
- `logs.path` 与 `upstream_exchanges.cassette_path` 在 bundle 里保留源侧的完整路径，导入时按「源 `output_dir` 前缀 + 相对路径」重写为目标 `output_dir` 下的同构路径。两套部署都挂载 `/app/data` 时结果为原样。

## 导入语义

导入是**可重复执行的增量合并**，不是恢复快照：

- 行已存在且未变化 → 跳过；变化 → 更新；永远不会删除目标侧已有数据。`operation_audit_logs` 是 append-only 证据表：`id` 已存在时一律跳过，即使内容不同也不更新已有审计行。
- 同一个 bundle 导入第二次不产生任何写入；较新的 bundle 只应用差异。
- 整个数据库写入在**一个 `ConfigurationTransaction`** 内完成，失败整体回滚。
- cassette 文件在事务提交前写入；若事务回滚，本次新建的文件会被删除，避免库里没有索引的孤儿文件。
- 提交后重新计算 `session_summaries`，因此导入的会话立刻能在 Monitor 的会话/历史视图里查到；重算失败只记 warning 并提示 `trajecta db summary rebuild sessions`。

### 渠道合并：base_url + API key

渠道身份是「归一化后的 `base_url` + 解密后的主 API key」，与渠道名、优先级无关：

1. `--channel-map` 显式映射优先；
2. 源渠道 id 在目标已存在且 `base_url`+key 都相同 → 复用该 id；
3. 否则按 `base_url`+key 查找目标渠道，命中 → 复用目标渠道 id，并把源侧独有的模型并进去（已存在的 `(channel, model)` 保留目标的启用状态与 profile，只补 `NULL` 的三态能力列与缺失字段）；
4. 都未命中 → 用源 id 新建渠道（id 冲突时改用新 UUID）。

`base_url` 归一化会去掉首尾空白、路径尾斜杠、大小写差异与 fragment，保留 query。因此同一网关的两种写法仍能识别为同一渠道；同一 `base_url` 换了主 key 则是不同渠道。

**额外 API Key 的合并**：渠道身份只看主 key，额外 key 不参与渠道识别。`channel_credentials` 在 `channel_configs` 解析出目标渠道之后导入，目标侧已有数据优先：

1. 源额外 key 所属渠道必须已映射到目标渠道；找不到目标渠道的行跳过并记 warning，空 id 或空 key 的行也跳过。
2. 以**解密后的 key** 在目标渠道内去重，范围包括目标主 key 与目标已有的全部可解密额外 key：命中时不再新建行，只把源 credential id 映射到命中的目标 credential id（命中主 key 时映射为 `default`），供日志与上游 exchange 重映射引用。
3. 未命中时保留源 credential id；若源 id 不符合 `ValidateChannelCredentialID`（空、保留值 `default`/`order`、`.`/`..`、空白/控制字符、含 `/`、`\`、`:`）或已被目标渠道上一把不同的 key 占用（含保留 id），则保留目标行，给源 key 分配新 UUID，并记录源 id → 新 id 的映射。例外：源 id 为保留主 key 标识 `default` 时仍给源行分配 UUID，但不登记 `default` 的引用映射——`default` 同时是所有主 key 日志/交换记录的 credential id，映射它会改坏主 key 历史。
4. 新建渠道的额外 key 按导入处理顺序连续分配 `position = 0..N-1`（不沿用源 bundle 的位置）；合并进已有渠道时保留目标已有行的位置（含缺口），新 key 追加在目标当前最大 `position` 之后连续分配。目标已有行不更新、不删除；额外 key 的 `name`/`enabled` 随新行写入，重复导入保持幂等。
5. 导入写入的 `api_key_hint` 一律按 `redaction.APIKeyHint` 从明文重算（`≤12` 字符全 `*`，`>12` 字符 `前3...后4`），不信任源 bundle 携带的 hint。
6. 旧版本导出的 bundle 没有 `channel_credentials` 表，导入按“没有额外 key”正常完成。
7. 目标侧已有但无法解密的额外 key 仍保留其 id（导入不会覆盖该 id），只是不参与明文去重；对应源 key 若同 id 冲突会获得新 UUID。

引用重映射覆盖：`logs.channel_id`（渠道 ID 映射）、`logs.credential_id`、`logs.route_target_id`、`logs.selected_upstream_id`、`logs.sticky_previous_upstream_id`、`upstream_exchanges.upstream_id`/`route_target` 与 `system_events.upstream_id`。目标渠道最终是单 key 还是多 key 决定 target id 形态：单 key 渠道的 target id 是渠道 ID，多 key 渠道是 `<channel>:<credential>`（主 key 为 `:default`）；`logs.selected_upstream_id`、`upstream_exchanges.upstream_id` 与 `system_events.upstream_id` 按目标 target id 生成，`route_target_id`、`sticky_previous_upstream_id` 与 `upstream_exchanges.route_target` 始终是 `<channel>:<credential>`（单 key 为 `:default`）。`credential_id` 使用重映射后的 credential id。渠道 ID 本身可能含冒号（如 `team:prod`），因此引用解析先做完整渠道 ID 精确匹配，再以已知源渠道 ID 中最长的 `sourceID+":"` 前缀匹配渠道段并 remap credential 段；这修复了含冒号渠道 ID 的引用回归。

### 冲突与跳过

| 情况 | 行为 |
| --- | --- |
| `logs.path` 已存在且 `trace_id` 相同、`mod_time_ns`/`file_size` 也相同 | 跳过（已导入） |
| `logs.path` 已存在且 `trace_id` 相同但 mtime/size 变化 | 更新该索引行（保留 `trace_id`），并按新 mtime 覆盖 cassette |
| `logs.path` 已存在但 `trace_id` 不同 | 跳过该 trace 并把 trace_id 关联的派生/审计行一起跳过，报告里给 warning |
| `upstream_exchanges.id` / `request_audits.id` 等已存在 | 跳过 |
| `operation_audit_logs.id` 已存在 | 跳过（append-only：即使内容不同也不更新或删除目标已有审计行；目标证据优先） |
| 额外 key 所属渠道无目标映射、id 为空或 key 为空 | 跳过该行并记 warning；其余表正常合并 |
| 额外 key 的 key 已在目标渠道（含目标主 key 或已有额外 key） | 不新建行，按去重计；源 credential id 映射到命中的目标 credential id，日志/exchange 引用随之改写 |
| 额外 key 的 id 非法/保留（`default`/`order`、`.`/`..` 等），或与目标渠道上一把不同 key 冲突 | 保留目标行；源 key 以新 UUID 导入，并记录源 id → 新 id 映射供引用重写（源 id 为 `default` 时不登记映射，避免改坏主 key 历史） |
| `system_events.fingerprint` 已存在 | 合并时间戳；仅当源事件更新时才累加 `occurrence_count`，保留目标已读/已解决状态 |
| `model_catalog.model` 已存在 | 取更早的首次出现、更晚的最后出现/最后使用 |
| `responses` / `analysis_runs` 已存在 | 跳过（`analysis_runs` 以 `trace_id+kind+analyzer+analyzer_version+created_at` 判重） |
| 旧 bundle 携带已退役的 eval 表（`datasets` / `dataset_examples` / `eval_runs` / `scores` / `experiment_runs`） | 容忍跳过：整表读尽、按表记一条 legacy-skipped 日志，行数计入报告的 `skipped_legacy`，不写库、不报错；其余表正常合并 |
| 旧 bundle 携带已删除的 `semantic_nodes` 表 | 容忍跳过：整表读尽、按表记一条 legacy-skipped 日志，行数计入报告的 `skipped_legacy`，不写库、不报错；其余表正常合并 |
| 旧 bundle 的 `channel_configs` 行携带已退役的 `allow_unknown_models` 字段 | 字段被忽略并记一条 warning，渠道按当前默认值落库；新 bundle 不再写出该字段 |
| cassette 文件已存在且大小与 mtime 一致 | 跳过 |
| cassette 文件已存在但内容不同 | 覆盖并计为 updated；`--keep-existing-files` 改为保留目标并记冲突 |

`--dry-run`（默认）会完整读一遍 bundle，报告每条渠道的匹配结果、每张表的写入/跳过数量和 cassette 的新增/更新/跳过数量，但不写库、不建目录。

## 密钥处理

`channel_configs.api_key_ciphertext`、`channel_credentials.api_key_ciphertext`、`headers_json` 中的密钥成员、`credential_mask_audits.original_value`/`stand_in_value` 都用本机 `{{output_dir}}/trace_index.secret` 加密。导出时用源部署的密钥解密，明文只存在于 bundle 内部；bundle 默认整体加密，所以密码是这批数据的唯一保护。导入时用目标部署的密钥重新加密，目标永远不需要源的密钥文件。目标侧更换本地密钥（`trajecta db secret rotate`）时会一并重加密 `channel_credentials` 的额外 key（输出里的 `credential_key_count` / CLI `credential_keys`），导入后的额外 key 也能被后续轮换覆盖。

`operation_audit_logs.change_summary_json` 只含白名单安全字段，不是密钥/凭据信封，因此导出、导入都原样传递，不做解密或重加密。

`--allow-plaintext` 可以产出不加密的 bundle，此时渠道凭据是明文，仅应在受控介质上使用。

## 执行顺序与注意事项

1. 停止两端的 `serve`（导出端与导入端都要停）。两端录制、索引与 `secret_mask_mappings.db` 都按单进程假设设计。
2. 两端 Trajecta 版本与 Postgres 迁移版本应一致（bundle 记录 `migrations_version`，但当前只用于诊断，不做强制校验）。
3. 导出时间窗必填，除非显式 `--all`；时间窗按 `logs.recorded_at`（UTC 存储、按 `monitor.timezone` 解释输入）。
4. 导入完成后重启 `serve`：渠道配置在启动时投影成路由快照。
5. 想知道「某个会话是不是早就导过了」：同一 bundle 重复导入是零写入；报告里的 `skipped_unchanged` 即已存在条数。
6. 导入在结束时会为最近 5000 条 trace 写入项目回填的 `parse_jobs` 账本行（`trajecta import` 本身只写账本，`serve` 启动后由 relay 发布到 `cassette.recorded.backfill` 事件流，解析消费组随后重建观测、发现项、资源与项目归属）；`serve` 不再在启动时运行 `Sync` 为导入的 cassette 建索引，若目标库缺少 `logs` 行，停 `serve` 后执行 `trajecta analyze scan-cassettes --apply`（或 `trajecta cassettes reconcile --apply`）补索引入队。Cassette 文件本身不会被重写。

## 已知边界

- 不支持持续/双向同步：命令是「冻结一段数据后合并」，不处理两端同时写入的并发合并。
- 不迁移 `users` / `api_tokens`：集中分析实例自带鉴权。
- 不迁移 `secret_mask_mappings.db`：它绑定本机密钥，且 bbolt 只允许单进程打开。
- `semantic_nodes` 的历史数据不迁移：该表已废弃，迁移会直接 DROP。
- eval 表的历史数据不迁移：eval 功能已整体退役，旧 bundle 的 eval 表导入时容忍跳过。Postgres 历史迁移仍会创建五张表，但迁移 `20261231235900_drop_retired_schema` 只在五张表全部为空或不存在时一起 DROP；任一表有行则五表全部保留、迁移照常成功，旧数据由运维自行备份和处置。SQLite 新库不再建表，旧库启动时同样只在五表全空时清理（`pruneRetiredSchema`）。
- `upstream_targets` / `upstream_models` 的历史数据不迁移：迁移无条件 DROP 这两张表，旧 SQLite 行只留在归档的 `*.sqlite3.migrated`；`parser_versions` 有历史行时保留表但运行时不写，无行时 DROP。
- bundle 中 `analysis_runs`、`channel_models` 的数字自增主键会被重新分配；这些表没有外部按该 id 的引用，重分配是安全的。
