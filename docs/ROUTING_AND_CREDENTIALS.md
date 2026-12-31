# 路由、渠道与凭据

本文描述当前代码事实下的渠道（provider）配置、模型与别名管理、路由选择、凭据路由与 limit scope。
渠道配置只属于应用数据库；YAML 不再接受 `upstream` / `upstreams`，加载到这两个键会直接报错并提示去 Monitor 配置。
相关主题见 [ARCHITECTURE.md](./ARCHITECTURE.md)、[PROTOCOLS_AND_PROVIDERS.md](./PROTOCOLS_AND_PROVIDERS.md)、[RESPONSES_RUNTIME.md](./RESPONSES_RUNTIME.md)、[MONITOR_GUIDE.md](./MONITOR_GUIDE.md)、[MCP_GUIDE.md](./MCP_GUIDE.md) 与 [STORAGE_AND_DEPLOYMENT.md](./STORAGE_AND_DEPLOYMENT.md)。

## 配置来源与所有权

- 启动只为数据库中的渠道构建 `RuntimeTargets`；没有任何 YAML 导入步骤。
  所有渠道、渠道模型与别名都由 Monitor 的渠道管理 API 写入 `channel_configs` / `channel_models` / `model_aliases`；`channel.Service.RuntimeTargets` 是唯一的运行时投影。
- 渠道 ID 由 Monitor 创建时给定；同一数据库内唯一。
- 第一次管理写会在应用库 `app_settings` 写入 `channels.initialized`。
  此后数据库拥有路由配置，即使所有渠道都被禁用或删除。
- `GET /api/settings/channels` 返回 `{"initialized": <bool>}`；`DELETE /api/settings/channels` 在 `ConfigurationTransaction` 内清除该标记。
  该标记只用于 `GET /api/settings/channels` 报告“是否已有配置”；启动时不再导入 YAML，清掉标记也不会重新生成渠道。
- 不存在 YAML 只读模式：channel service 没有 `ReadOnly` 状态，Monitor 的渠道/模型/别名写路径始终走数据库事务。
- 环境变量只用于启动与本地部署覆盖，不是长期的渠道/模型管理面。

## 入口鉴权与内部调用

- `auth.VerifyRequest` 在 verifier 为 nil 时拒绝请求；`auth.Middleware` 在此情况下返回 503。代理沿用协议错误封装，缺失 verifier 时返回 401；`/healthz` 仍公开。
- Monitor 受保护 API 未配置 verifier 且没有进程内 principal 时返回 503；`/api/auth/status` 同样返回 503 和 `auth_required: true`，不再把缺失配置报告为匿名模式。登录页所需的状态、登录入口和无敏感信息的 `/healthz` 无需预先登录。
- 外部 Monitor 请求必须通过配置的 verifier，即使 context 已有 principal，也不能跳过校验。MCP 的内部 Monitor mux 没有 verifier，只复用外层 MCP middleware 已认证的 context principal，管理员接口仍检查角色。外部 HTTP 客户端不能通过请求头构造该 context 值。
- 隔离测试通过 `auth.AllowAnonymousForTest()` 显式选择匿名管理员；`ScopedVerifier` 保留这一全 scope 测试身份。生产构造路径不使用此逃生口。Monitor 测试 helper 仅在两个 verifier 都未配置时注入它，不覆盖 `AuthVerifier` 的回退语义。
- API token 鉴权由 `auth.Store.VerifyToken` 每次请求回查 token 行并填入 `auth.Principal` 的 `TokenID`、`Scope`、`AllowedModels` 与 `RPMLimit`；`ScopedVerifier` 原样保留这些字段。Monitor JWT（`SessionVerifier`）与匿名测试身份没有 token 行，保持 `TokenID=0` 且无模型/RPM 策略。token 过期、撤销或所属用户禁用在下一次请求立即生效（鉴权仍以数据库为准）。
- 代理保留完整 principal 到请求 context，并在鉴权后、选路/录制前执行 token 策略：鉴权 401 → token RPM 429 → 模型白名单 403。被 token 策略拒绝的请求不访问上游、不创建 cassette 或 trace；`/v1/models` 列表按白名单过滤，模型详情与 Ollama `/api/show` 同样受白名单约束。细节见下方「API Token 模型白名单与 RPM」。

## 数据模型

- `channel_configs`（渠道主配置）：`id`、`name`、`description`、`source`、`base_url`、`provider_preset`、`plan`（preset 的套餐 ID，如 `coding`/`token`，空为按量默认）、`api_type`、`mode`、`capabilities_json`、`protocol_family`、`routing_profile`、`api_version`、`deployment`、`project`、`location`、`model_resource`、`api_key_ciphertext`、`api_key_hint`、`headers_json`、`enabled`、`priority`、`weight`、`capacity_hint`、`model_discovery`、`created_at`、`updated_at`、`last_probe_at`、`last_probe_status`、`last_probe_error`。
- `channel_models`（渠道与模型的供应/启用关系）：唯一键 `(channel_id, model)`；字段包括 `display_name`、`source`（`static` / `discovered` / `manual` / `trace`）、`enabled`、`supports_responses` / `supports_chat_completions` / `supports_embeddings`（三态 `INTEGER NULL`，`NULL` 表示继承渠道级能力）与 `supports_image`（三态 `INTEGER NULL`，`NULL` 表示未声明/auto；仅展示元数据，不参与路由或协议能力推导）、`context_window`、`max_output_tokens`、`compact_history_item_threshold`、`upstream_model`、`profile_source`、`profile_adoption_status`、输入/输出模态 JSON、`raw_model_json` 与 `first_seen_at` / `last_seen_at` / `last_probe_at`。
- `model_aliases`：`id`、`alias`、`target_model`、`channel_id`（空表示全局别名）、`enabled`、`description`、`source`、时间戳。
  `channel_id` 非空时表示该别名只允许在该渠道展开；别名只支持一跳：写入时拒绝会形成链的别名（目标本身已是别名，或该别名已是其他别名的目标），只比较可在同一渠道生效的启用行，禁用别名不参与；同一 `alias + channel` 重复激活目标返回 `model alias conflict`。旧库或导入中已存在的链保持原样：不迁移、不重写、不删除；读取仍按存入时的映射进行，每个请求只做一次别名展开，不跟随第二跳；服务启动或配置重载发现链时记录告警，管理员在 Monitor 中主动编辑别名时才受单跳写入校验约束。
- `model_catalog`：按模型保存展示元信息（`display_name`、`family`、`vendor`、`description`、标签、首末出现时间），它不是路由事实来源；可路由性由 `channel_models.enabled` 与 router 内存快照决定。
- `channel_probe_runs`：探测历史（状态、耗时、发现/启用数量、endpoint、`status_code`、错误文本、`request_meta_json`、`response_sample_json`）。
- `upstream_targets` / `upstream_models`：旧的运行时快照与兼容投影，已退役：配置事务与后台 refresh 不写入，router 只维护内存快照，Postgres 迁移 `20261231235900_drop_retired_schema` 会无条件 DROP 这两张表，新 SQLite 库也不再创建；旧 SQLite 里残留的投影行只在归档的 `*.sqlite3.migrated` 或尚未运行该迁移的旧目标库中存在，新代码不再以它们作为路由或授权输入。
- `channel_credentials`（渠道的额外 API Key）：主 API key 仍保存在 `channel_configs.api_key_ciphertext`；额外 key 保存于 `channel_credentials`，字段为 `id`（API 创建时使用 UUID；导入可保留合法源 ID）、`channel_id`、`name`、`api_key_ciphertext`、`api_key_hint`、`enabled`、`position`、`created_at`、`updated_at`，主键 `(channel_id, id)`，索引 `(channel_id, position)`；SQLite 启动 schema 与 Postgres 迁移 `20261230090000_add_channel_credentials` 同步建表。`id` 必须通过 `ValidateChannelCredentialID`：非空、无空白/控制字符、不含 `/`、`\`、`:`，不能是保留值 `default` / `order`，也不能是 `.`/`..`；API 创建时为空则生成 UUID，导入时非法/冲突 ID 改配 UUID。`position` 决定池内配置顺序（排序键为 `(position, created_at, id)`）；创建时 `-1` 表示追加到当前最大值 +1，小于 `-1` 校验失败；删除后剩余行压缩为 `0..N-1`。Store 另提供不解密的 `ListChannelCredentialMetadata` / `GetChannelCredentialMetadata`；列表/展示、PATCH、DELETE 与 order 不依赖解密旧 key（`UpdateChannelCredentialProfile` 返回的 record 不含旧明文）。Monitor/API 把主 key 呈现为 `id=default`、`primary=true`、`position=0` 的第一项，额外 key 按排序后的连续展示序号从 `1` 递增（数据库位置缺口不影响展示）；没有额外 key 的渠道不写该表，保持单 key 行为。没有 YAML credentials 列表：`RuntimeTargets` 从渠道主 key 与 `channel_credentials` 行构造 `config.UpstreamTargetConfig.Credentials`。API key 明文只在内存中使用，Monitor 只显示 hint。

SQLite 走启动期 schema 初始化，Postgres 走 `ent/postgres-migrations/` 中的版本化迁移（例如 `20260629192000_add_model_aliases.up.sql` 与配对的 `.down.sql`；`model_aliases` 没有 ent schema，只存在于 SQL 迁移里）。

## 管理写路径的一致性

所有管理写（渠道、渠道凭据、渠道模型、模型别名、渠道探测写回、provider probe apply）都经过 `store.ConfigurationTransaction`：

- 它在整个回调期间持有进程级配置锁 `configMu` 与 upstream 写锁 `upstreamMu`，并开启一个 SQL 事务；原始 SQL 与 ent 操作共享该事务。
- 回调拿到 `tx *store.Store` 与 `commit func() error`，必须先准备好运行时快照再显式 `commit`；其它退出路径回滚。回调结束仍未 commit 则报 `configuration transaction was not committed`。
- Monitor 侧多数管理写由 `configurationAPIHandler` 包装：GET/HEAD 与 `/validate` 直接执行；其它方法在事务内以 `txService` 执行原 handler，把响应缓冲到 `configurationResponse`。`/api/channels/{id}/probe` 与 `/api/provider-probe/report/apply` 不走该 wrapper：它们先在配置事务外完成网络探测，再用各自的短 `ConfigurationTransaction` 写回并发布路由快照（`channelProbeAPIHandler` / `providerProbeReportApplyAPIHandler`）。
- 被 wrapper 包裹的 handler 返回错误状态时事务回滚；wrapper 内没有失败探测提交特例。`/probe` 的失败诊断由 `channelProbeAPIHandler` 在单独的短事务里写入 `channel_probe_runs` 与渠道 `last_probe_*`，不写模型/目录行，也不 reload 路由。
- wrapper 内写成功后依次执行 `MarkConfigurationInitialized`、`txService.RuntimeTargets()`，再以 `rtr.ReloadWithCommit(targets, tx, commit)` 在提交前构建新快照；提交成功后才对外发布路由，失败则保留旧快照。`/probe` 成功写回与有字段应用的 provider probe apply 复用同一 `ReloadWithCommit` 约定；无字段可补的 apply 只提交 `channels.initialized` 标记，不 reload。`RuntimeTargetsTolerant` 在某个额外 key 无法解密时回退为容错 store：跳过不可读的额外 key 重建快照并记录 warning；健康配置仍走一次批量读取，主 key/header 解密错误或 metadata 查询错误仍失败。启动、provider-model-detect 写回，以及渠道删除与配置写回的 reload 都使用该容错读取。被跳过的坏 key 不出现在运行时池，但保留在 DB/metadata 中，可在 Monitor 修复或删除；`/api/channels/{id}` 详情/凭据列表、PATCH/DELETE 与换 key 在存在坏额外 key 时仍可工作。
- `RuntimeTargets` 只包含 `enabled = true` 的渠道：`StaticModels` = 该渠道已启用模型加上可在该渠道展开的启用别名，`DisabledModels` 记录被禁用的模型，`ConfiguredModelsOnly` 为 `true`；headers、capabilities、`model_capabilities`、API key、多 key 渠道的 `credentials`（主 key `default` + 额外 key）与渠道级 proxy 策略只在内存中交给 router/proxy。渠道代理来自 `channel_configs.proxy_json`，在 `upstream.Resolve` 时编译为 `ResolvedUpstream.Proxy`；关闭时该渠道跟随系统策略。
- reload 按 target ID 继承既有运行时状态（EWMA/health），多 key 渠道的凭据队列与额度冷却按 credential 继承（规则见「路由池策略」），锁顺序固定为 `configMu → upstreamMu → reloadMu → r.mu`。
- 后台 upstream refresh 以 best-effort 方式持久化：`LockUpstreamWrites` 阻塞等待，`TryLockUpstreamWrites` 在配置变更持锁时直接跳过写库。

## 模型与渠道管理 API

以下路径由 `internal/monitor/server.go` 真实注册，全部经过 `monitorAuthRequired`。

渠道与渠道模型：

- `GET /api/channels`、`POST /api/channels`
- `GET /api/channels/{id}`、`PATCH /api/channels/{id}`、`DELETE /api/channels/{id}`
- `GET /api/channels/{id}/credentials`、`POST /api/channels/{id}/credentials`
- `PATCH /api/channels/{id}/credentials/{credential_id}`、`DELETE /api/channels/{id}/credentials/{credential_id}`
- `PUT /api/channels/{id}/credentials/order`
- `POST /api/channels/{id}/probe`
- `GET /api/channels/{id}/models`、`POST /api/channels/{id}/models`
- `PATCH /api/channels/{id}/models/batch`
- `PATCH /api/channels/{id}/models/{model}`、`DELETE /api/channels/{id}/models/{model}`

`GET /api/channels/{id}` 返回配置摘要、模型数量、用量摘要、趋势、模型用量、最近失败、最近探测记录与 `credentials` 列表。`credentials` 的每项包含 `id`、`name`、`api_key_hint`、`enabled`、`position`、`primary`、`state` 与可选的 `quota_rest_until` / `quota_rest_reason`；`position` 是排序后的连续池内展示序号（主 key 为 `0`，额外 key 按 `(position, created_at, id)` 排序后从 `1` 连续递增），不直接回显数据库 `position`，存量位置缺口不影响展示；`state` 取 `active`（当前队首）、`standby`（可用但未轮到的备选）、`quota_rested`（额度冷却中）或 `disabled`（渠道或额外 key 已停用），只反映路由状态，不包含明文 key 或剩余额度。凭据列表从 metadata 读取，单个额外 key 解密失败不会让渠道详情或凭据列表失败：可读 key 用明文重算 hint，解密失败的 key 回退清洗后的存储 hint；主 key 的 hint 优先由明文计算，无明文时清洗存储 hint。`api_key_hint` 当前策略：`≤12` 字符的 key 全部显示为等长 `*`，`>12` 字符显示 `前3...后4`；存量没有 `...` 且 `≤12` 的 raw hint 读取时清洗为等长 `*`。

`GET /api/channels/{id}/credentials` 返回同样形状的 `{items:[...]}`；`POST` 接收 `{name?, api_key, enabled?}` 并追加一个额外 key（`api_key` 必填）；`PATCH` 可改 `name`、`enabled`，或传非空 `api_key` 更换该额外 key 的 key 材料（空/不传则不换）；`DELETE` 删除额外 key；`PUT .../credentials/order` 接收 `{credential_ids:[...]}`（必须恰好列出该渠道全部额外 key 各一次）并重写 `position`，校验只读 metadata、不解密 key。主 key 不能通过凭据接口修改或删除：方法校验先于 `default` 判断——凭据项仅允许 `PATCH`/`DELETE`（其他方法包括 `GET default` 返回 405），`default` 的 `PATCH`/`DELETE` 返回 400，主 key 仍通过既有渠道 `api_key` 字段编辑；`order` 仅 `PUT`，集合仅 `GET`/`POST`。写入校验：`POST`/`PATCH` 的 key 已存在于该渠道（主 key 或可解密的额外 key；`PATCH` 排除自身）返回 409 `api key already exists in this channel`；`PATCH` 没有任何有效字段（空对象或空 `api_key` 且无其他字段）返回 400 `no credential fields to update`；`ValidatePlanCredential` 前缀不符返回 400；缺失渠道或额外凭据（非 `default`）返回 404；Store 输入校验错误（含非法 credential ID、position、order）返回 400；SQL、加密或 metadata 读取失败返回 500 固定文案并 `slog` 记录原始错误；请求体仍受 `httpx` 上限约束。额外 key 写入继承渠道的 `provider_preset`/`plan` 并做 `ValidatePlanCredential` 校验；渠道编辑 preset/plan 时也会复核已有额外 key。各写操作走 `ConfigurationTransaction` 并在同一事务写管理操作审计（action 为 `channel.credential.create` / `update` / `delete` / `reorder`；create/update/delete 的 target 为 `channel_credential` + `<channelID>/<credentialID>`、label 取名称（空则 ID），reorder 的 target 为 `channel` + channelID；摘要只含 credential id/name/enabled/key_replaced/position/credentials_updated/deleted 等安全字段，其中 `credential_order` 保留请求顺序，其他列表仍排序且截断最多 50 项，不含 key 材料）。

`DELETE /api/channels/{id}` 在一个 SQL 事务（或调用方已开的 `ConfigurationTransaction`）内依次删除该渠道的 `channel_models`、`channel_configs` 行与 `channel_credentials`；缺失渠道返回 `sql.ErrNoRows`（自身事务包装会回滚全部删除，外层事务中由调用方回滚），任一步失败不留下部分删除。
渠道启停通过 `PATCH /api/channels/{id}` 的 `enabled` 字段完成；`PATCH /api/channels/{id}/models/{model}` 支持 `display_name`、`enabled`、三态能力覆盖（`supports_responses` / `supports_chat_completions` / `supports_embeddings` 的显式 `null` 表示清除回继承，`supports_image` 的显式 `null` 表示回到未声明/auto）、`context_window`、`max_output_tokens`、`upstream_model` 等。

渠道（Channel）与探测：

- `GET /api/provider-presets`
- `POST /api/provider-probe`
- `POST /api/provider-probe/report`
- `POST /api/provider-probe/report/apply`

模型与别名：

- `GET /api/models`、`GET /api/models/{model}`
- `GET /api/models/{model}/spec-lookup`、`POST /api/models/{model}/spec-lookup`
- `GET /api/model-aliases`、`POST /api/model-aliases`
- `POST /api/model-aliases/validate`
- `GET /api/model-aliases/{id}`、`PATCH /api/model-aliases/{id}`、`DELETE /api/model-aliases/{id}`

`GET /api/models` 只返回当前窗口内 `request_count > 0` 的模型；模型详情的渠道覆盖来自 `channel_models`。

设置与路由解释：

- `GET /api/settings/routing`、`PATCH /api/settings/routing`
- `GET /api/settings/channels`、`DELETE /api/settings/channels`
- `POST /api/routing/inspect`
- `POST /api/provider-model-test`（按模型、按协议的最小请求连通性测试，只读，不写库、不录制）
- `POST /api/provider-model-detect`（按模型自动识别接口：chat/responses/messages/generateContent，写入该模型的 `supports_*`；不带 model 时识别所有已启用模型）
- 旧运行时诊断：`GET /api/upstreams`、`GET /api/upstreams/{id}`

`PATCH /api/settings/routing` 的字段、校验与持久化位置（应用库 `app_settings` 键 `routing.settings`）见 [MONITOR_GUIDE.md](./MONITOR_GUIDE.md) 与 [RESPONSES_RUNTIME.md](./RESPONSES_RUNTIME.md)。
`POST /api/routing/inspect` 接受 `endpoint`、`model`、`stream`、`tools`，返回 route plan 与候选排除原因。

## 渠道探测与模型写回

探测入口是 `channel.Service.ProbeWithOptions(ctx, channelID, options)`；HTTP 入口 `POST /api/channels/{id}/probe` 走两段式 `StartProbe` / `PersistProbe`：先在配置事务外读快照并做带请求 ctx 与 30s deadline 的网络探测，再用一个短 `ConfigurationTransaction` 写回并在提交前发布路由快照。`options` 对应 `enable_discovered` 与 `detect_provider`：

1. 从数据库读取渠道快照并解密 secret，记下 `channel_configs.updated_at`。
2. 可选执行 provider 自动识别（`providerprobe.Probe`）。
3. 用 `internal/upstream.Resolve` 解析出 `ResolvedUpstream`，并执行 startup diagnostics 得到连通性 endpoint。
4. 按 provider family 选择模型发现策略，得到模型 ID 列表。
5. 成功时在一个短配置事务里 upsert `channel_models`、`model_catalog`，更新渠道 `last_probe_*`，写一条 `channel_probe_runs`，并同事务 `ReloadWithCommit` 发布路由；失败时在单独的短事务里只写渠道 `last_probe_*` 与 `channel_probe_runs`，不写模型/目录行，也不触发路由发布，502 不再提交半套配置。

行为要点：

- 新发现模型的默认启用状态由 `enable_discovered` 决定，缺省为 `false`；重复探测只刷新 `last_seen_at` / `last_probe_at`，不会覆盖操作者的启用状态或已采纳的模型 profile。
- 探测期间网络 I/O 不持有配置事务锁；写回前复核渠道 `updated_at` 与快照一致，若期间渠道被修改则返回 409、被删除则返回 404，均不写回（跨进程没有分布式 fence，只有进程内按 channel 串行化 + `updated_at` 比较）。
- `upstream_models` 已退役并由迁移 `20261231235900_drop_retired_schema` 移除；当前探测配置以 `channel_models` 与 `model_catalog` 为准。
- 探测结果会返回 `added_count` / `removed_count`：新增是本次首次出现的模型，移除是非操作者声明（`manual` 或 `static`）且本次未再返回的 `discovered` 行；失败探测不改变快照。
- 探测失败不会自动禁用渠道；失败会写入 `channel_probe_runs`，并在 `request_meta_json` 中记录分类与重试建议：`auth_error`、`not_found`、`invalid_json`、`network_error`、`rate_limited`、`upstream_error`、`configuration_error`、`probe_error`。
- `POST /api/provider-probe/report/apply` 先在配置事务外完成 route probe，再用一个短 `ConfigurationTransaction` 写入；只对 `detected` 的结果生效，且只填补缺失字段（`no missing fields to apply`）。报告携带每个探测渠道的 `channel_configs.updated_at` 快照，事务内发现渠道已变化时跳过该渠道（`skipped_reason` 为 `channel changed while the probe was running`），不把旧建议写到已编辑的渠道上，其余渠道继续应用；应用了字段才在提交前发布路由快照。
- provider probe 只判断「路由是否存在」：它给 `/v1/responses` 发的是空 body，很多 provider 会回 `400 missing model`，这个 400 被算作 endpoint 存在，却**不能证明某个模型在该 endpoint 上可用**。因此 route-only probe 不再自动把 `capabilities.responses` 写给 Chat Completions 渠道：只有渠道 `api_type` 为 `responses` / `responses_native`，或 probe 根本没有发现 `chat_completions` surface（此时 responses 只能表示原生 API）时才应用该 capability；其余情况由模型级 `supports_responses` 覆盖或按模型连通性测试实测决定。
- `POST /api/provider-model-test` 是无写入的按模型连通性测试。请求为 `{"channel_id","model","protocol"}`（`protocol` 省略或 `auto` 时按声明探测）；它用渠道已解密的 key 和该模型的线上名，按 `BuildURL` + `ApplyAuthHeaders` 与转发热路径相同的规则发送最小请求（chat 16 token / responses 16 output token / messages / generateContent），返回每个协议的 `status`（`ok`、`auth_failed`、`model_not_found`、`endpoint_not_supported`、`unknown`、`invalid_request`、`rate_limited`、`timeout`、`network_error`、`upstream_5xx` …）、报告级 `status`、HTTP 状态、延迟与可执行建议。报告级 `status` 为 `ok`（全部已尝试协议成功）、`partial`（至少一个成功、其余未成功）、`failed`（无成功且存在 `unknown` 以外的失败结果）、`inconclusive`（所有已尝试协议均为 `unknown`）或 `unsupported`（没有可尝试的协议）。逻辑失败也是 HTTP 200，只有「测试没有跑起来」才是 4xx/5xx。它不写 `channel_models.last_probe_at`、不写 `channel_probe_runs`、不产生 cassette/logs，也不经过 router。当 chat 成功而 `/v1/responses` 返回结构化 `endpoint_not_supported`/`model_not_found` 404 时，建议为模型级 `supports_responses=false`，使 `/v1/responses` 入口改走本地 Responses runtime；纯文本、HTML、空 body 或未知 JSON 404 归为 `unknown`，不给出决定性建议；所有已尝试协议均为 `unknown` 的报告归为 `inconclusive`（Monitor 按中性「未判定」展示，不误报失败）。
- `POST /api/provider-model-detect` 是接口自动识别的写入入口。请求为 `{"channel_id","model":"可选","overwrite":false}`：带 model 时只识别该模型，不带 model 时识别该渠道所有已启用模型（上限 100）。它在**配置锁外**先并行探测（每协议 8s、最多 4 个模型并发、不重试），探测集合以渠道已声明的协议为准（`capabilities.chat_completions`/`responses`/`messages`/`gemini_generate_content` 为 true 的协议；跨协议族声明也会探测，例如 OpenAI-compatible 自定义渠道勾选了 Messages 会探测 `/v1/messages`）；渠道未声明任何协议能力时回退为按协议族选择（OpenAI-compatible → Chat Completions + Responses，Anthropic → Messages，Gemini/Vertex → generateContent）。探测之后在**一个** `ConfigurationTransaction` 里写入该模型的三态 `supports_chat_completions` / `supports_responses`（`overwrite=false` 只填 NULL，`overwrite=true` 覆盖已有值），提交成功后才 reload 路由。结论规则：`ok` → 支持；结构化 404 的 `endpoint_not_supported` / `model_not_found` → 不支持；`unknown`（无 provider 错误 envelope 的 404）、鉴权、超时、网络错误等不确定结果不写。Anthropic 的 messages 和 Gemini 的 generateContent 是协议族级接口，只报告、不写列。它不写 `last_probe_at`/`channel_probe_runs`，不产生 cassette/logs。Monitor 的模型卡「识别接口」、启用模型后的自动补全、渠道工具栏「识别已启用模型的接口」都调用它。
- `POST /api/provider-probe` 是无渠道的临时探测（`provider_id`、`base_url`、`api_key`、`headers`、`api_type`、`protocol_family`），不需要已有渠道。

## 路由选择与 responses_strategy

入口与执行模式定义在 `internal/routeplan`：客户端入口有 `chat_completions`（`/v1/chat/completions`）、`responses`（`/v1/responses`）、`anthropic_messages`（`/v1/messages`）；执行模式有 `proxy_pass` 与 `responses_server`。`internal/routeplan` 现在只保留路由词汇/DTO 与唯一的 `DecideResponses` 决策函数，**不再有第二套 planner**；候选过滤、健康与选择全部由 `internal/router` 提供，代理热路径（`SelectWithBody`）和 Monitor Inspector（`POST /api/routing/inspect` → `router.Explain` dry-run）调用同一套逻辑。dry-run 不读写 sticky、不增加 inflight，也不录制；它只回答“如果现在发这个请求会怎么选”。

- Chat Completions 与 Anthropic Messages 只生成 `proxy_pass` 计划；候选过滤顺序为渠道启用 → 模型匹配 → endpoint 能力（`requires_chat_completions` / `requires_anthropic_messages`）→ `HasTools` 时的 tool calling 能力。
- 模型匹配基于渠道的启用模型集合与别名；`UpstreamCandidate.ModelCapabilities` 支持按模型覆盖能力，键大小写不敏感。
- `/v1/responses` 由 `responses_strategy` 决定 native 直通与本地 runtime 的选择顺序：`auto`（默认）与 `prefer_native` 优先 native、native 不可用时才用本地 runtime；`prefer_local_server` 优先本地 runtime、本地不可用（含惰性构建失败）时回退可选中 native，没有可选中 native 时返回 502 `local_responses_unavailable`；`native_only` 只保留 native；`local_server_only` 只保留本地 runtime；空值或未知取值按 `auto` 处理（`routeplan` 的 `strategy_disallows_*` / `unsupported_responses_strategy` 等常量已删除，inspect 的 `plan.strategy` 会归一为 `auto`）。候选上的 `rank` 不再表示策略排位：它是候选在本次 dry-run 的**候选考察顺序**（`Selection.RankedIDs`）中的 1-based 位置——渠道队首候选按成本顺序在前，同渠道的备用 key 与低优先级 tier 紧随其后；被过滤/冷却的候选为 0；`first_available` 下选中的队首候选就是 rank 1，`p2c` 下选中项可能不是 rank 1。`resolved_model_candidates` 由真实路由的别名展开得到：请求名一条（`source=request`），加上每个 target 把该名解析出的 wire model（`source=alias`，带 `alias` 与 `channel_id`）。 本地 Responses 的 local/native 可用性判断与真实选择共用额度冷却过滤：本地 Chat Completions 池全部处于额度冷却时，`prefer_local_server` 会回退到可选中 native；`auto`/`prefer_native`/`native_only` 拒绝时只对造成拒绝的 surface 做全冷却探测，避免用无关池的冷却时间掩盖健康窗口。
- 各档策略的完整语义与本地 runtime 执行细节见 [RESPONSES_RUNTIME.md](./RESPONSES_RUNTIME.md)；本节只记录路由决策侧的事实。
- `/v1/responses` 的 native/local 判定由 `routeplan.DecideResponses` 统一实现，代理与 Inspector 都调用它：native 可选中则直通；native 存在但本请求不可选时直接拒绝并说明原因；否则在有本地 runtime 且存在 Chat Completions backend 时走 `responses_server`。Inspector 的候选来自同一次 dry-run selection，因此不会再出现「routeplan 列出本地 fallback、热路径却拒绝」的候选序列差异。
- `POST /api/routing/inspect` 的每个 candidate 都带过滤原因（`selected`、`model_not_matched`、`requires_chat_completions`、`requires_responses`、`requires_anthropic_messages`、`requires_tool_calling`、`no_route_candidate` 等），由 router 的真实 candidate 决策映射而来；候选的可服务性由 `upstream.ResolvedUpstream.SupportsRawPath` 判定（协议族、API surface 与 adapter 三者同时满足），与转发热路径共用同一个实现，因此 `api_type` 留空、由 provider preset 决定协议族的渠道不会被误判成 Chat Completions 渠道。V3 cassette 的 `routing.route_plan` 事件由 router 生成，其 `candidate_summary[].filter_reason` 取值为 `unsupported_path`、`unsupported_model`、`unsupported_tools`、`native_responses_required`（标记为 pass-through 的 `/v1/responses` 只接受原生 Responses target：该 target 能通过本地 runtime 服务同一路径，但无法不改写地接收请求）、`target_open`、`target_probation_full`、`model_open`、`model_probation_full`、`credential_quota_rested`、`credential_standby`、`excluded`（选中项为空；空字符串表示未被过滤），失败原因写在 `failure_reason`。被额度冷却的候选为不可选（`selectable=false`、`filter_reason=credential_quota_rested`，并带 `credential_quota_rest_until`）；同渠道当前未轮到的备用 key 仍 `selectable=true`（可被同轮重试）但 `filter_reason=credential_standby`，不参与首轮选择；`available_at` 同时考虑熔断窗口与额度冷却结束时间；全部候选都处于额度冷却时 plan 的 `reason` 为 `all_credentials_quota_exhausted`，候选均带冷却结束时间。
- `POST /api/routing/inspect` 的候选始终带 `weight`、`priority`（由同一次 dry-run 的 `CandidateDecision` 映射，包含合法的 `priority: 0`；旧响应可能缺这两个字段并解码为 0，旧消费方会忽略新字段）。计划带 `priority_mode` 与 `selected_tier`：选中目标时输出其 tier（`strict` 下 tier 0 也输出 `0`），未选中（拒绝/失败）时省略而不是输出 0。`result.plan.fallbacks_considered` 与 `result.candidates` 是同一个 slice，不是第二份备选列表；Monitor 检查器据此按「已选中 / 备选顺序（按 `rank`）/ 已过滤」单列表分组，并在「已解析模型」中展示别名 → 目标模型链。dry-run 不读写 sticky、不增加 inflight，也不改变选择与健康语义。
- 检查器边界（Non-Goal）：只支持 `/v1/chat/completions`、`/v1/responses`、`/v1/messages`（选择器 `chat_completions`、`responses`、`anthropic_messages`），不提供 Gemini 入口；不预览 sticky/session 绑定；不接受客户端 Header 输入（当前路由规则不读 Header）。已禁用渠道在候选构建前已被过滤，检查器不承诺列出它们或给出「被禁用」原因。渠道/模型健康面板与手动重置（#17b）不在检查器范围内。
- native-vs-local 按模型解析：`channel_models.supports_responses` / `supports_chat_completions` 的显式值覆盖渠道级 `api_type` / `capabilities`，未声明则回退渠道级；数据库对应表为 `channel_models.supports_*`。**native 直通需要显式声明**：模型的 `supports_responses` 显式为 true，或渠道 `api_type` 为 `responses` / `responses_native`；渠道级 `capabilities.responses=true` 本身只表示 `/v1/responses` 可由本地 runtime 翻译，不再被当成原生 Responses 的证据（只有渠道显式 `chat_completions: false`、没有本地 runtime backend 时才把 responses capability 解释为原生）。
- 负载均衡策略取自 router 配置 `router.selection.policy`：`p2c`（默认）或 `first_available`；缺失模型没有回退开关（见下一节的严格授权）；上游模型发现由每个 target 的 `model_discovery` 控制：`list_models`（默认）、`static_only`、`disabled`。`router.selection.policy` 在 `config.Load` 时校验，无法识别的取值会直接失败并列出可选值（与 `limits.scope` 相同）；数值字段同样在加载时校验有限性——YAML 的 `.nan`/`.inf`/`-.inf` 会被 `validateFiniteNumbers` 直接拒绝并报出字段路径（如 `router.selection.epsilon`）。数据库渠道的 `weight`/`capacity_hint` 由 router 的 `defaultFloat` 把非有限值按默认值处理，防止存储行进入热路径。空值仍然合法，表示使用默认。候选在打分前先按健康/退避过滤（`router.selection.open_window` 默认 15s、`selection.failure_threshold` 默认 3，以及 EWMA 驱动的 degraded/probation/open 状态；对应 `filter_reason` 为 `target_open`、`target_probation_full`、`model_open`、`model_probation_full`），再按 EWMA 成本与 priority/weight/capacity 打分。probation 的并发门禁按作用域分开：渠道级 probation 看渠道总 in-flight，模型级 probation 只看该模型自己的 in-flight（`Target.modelInflight`），否则同渠道上繁忙的另一个模型会把正在恢复的模型永久饿死；模型 probation 窗口满时 `EarliestAvailabilityFor` 会返回一个约 1s 的短暂重试提示，而不是把它误报成配置/能力问题。`router.selection.priority_mode` 控制 `priority` 的解释：`compat`（默认，保持现有行为：成本/健康优先，`priority` 只在同分时 tiebreak）或 `strict`（`priority` 是 tier：先选最高可用 tier，低 tier 只在故障转移时使用；同 tier 内再按成本/权重/健康选择）。`strict` 下原生候选仍优先于协议转换候选，软亲和也只在最高可用 tier 内生效；硬亲和（`previous_response_id` / `conversation`）始终覆盖 tier。未知取值在 `config.Load` 时拒绝。成本打分读取的请求特征是：`EstPromptTokens`（按请求体字节数估算）、输出上限 `MaxTokens`（依次取 `max_output_tokens`、`max_completion_tokens`、`max_tokens`，Google generateContent 族取 `generationConfig.maxOutputTokens`，都缺省时用 512）、以及流式标志 `Stream`（OpenAI/Anthropic 取请求体的 `stream`，Google 取请求行里的 `:streamGenerateContent`——与 `upstream.BuildURL` 添加 `alt=sse` 用的是同一个信号）。
- 上游失败的重试与健康判定按状态码分类：`404`（该渠道没有这个模型）、`402`（渠道余额/额度不足）、`429` 与 `5xx` 会在本轮剩余候选上继续尝试（`invalid_encrypted_content` 这类由 relay 以 502 形式返回的确定性请求/会话拒绝通过 `router.Outcome.RequestError` 标记，不计入模型/渠道健康，否则一次坏历史会打开熔断，修复后的重试也选不中同一渠道）。单 key 渠道沿用旧语义：`429`/`5xx` 在 30s 重试预算内退避重试，`404`/`402` 只尝试本轮候选就结束（模型是否存在、账户是否有余额都不会在退避窗口内恢复）。`402` 同时计入模型级健康失败（`router.countsAsUpstreamHealthFailure`），所以「渠道 × 模型」会按 `selection.failure_threshold` / `selection.open_window` 熔断，sticky 绑定在该目标不可选后记录 `break` 并改绑到仍可用的渠道；否则一个已欠费的渠道会一直显示 healthy，每次请求都先打它一次。全部候选都以可重试状态失败、且并非所有候选都处于额度冷却时，客户端收到 `502 upstream_error`，错误文本里保留最后一次上游状态、渠道与 provider 的原文片段。
- 多 key 渠道的 402/403/429 先由供应商插件判定额度（透传与本地 Responses 内部 Chat Completions 调用一致）：命中额度/余额耗尽时该 key 进入冷却、移到队尾（清除 sticky 绑定），本轮继续尝试同渠道下一把 key；未命中的 403 仍按原样透传，未判定为耗尽的 429 与 5xx 按普通瞬时失败处理。重试循环用 `candidateRound` 固定本轮候选预算（轮首的 `CandidateCount` 包含池内全部就绪 key，不只队首），因此同一轮会依次尝试所有就绪 key；本地 Responses 的 3 把及以上 key 也在同一轮尝试，不会在第二个失败后提前 sleep。一轮内会记录瞬时失败（5xx、未判定额度耗尽的普通 429、传输/协议错误，以及插件判定为 `Transient` 的瞬态预算）；轮末若全部候选都已额度冷却，立即返回 `429 all_credentials_quota_exhausted` 与 `Retry-After`（最早冷却结束的秒数，向上取整且至少 1 秒），不再等待退避或耗尽预算；否则若本轮还有瞬时失败，则在 30s 预算内按退避重试健康候选，且已额度冷却 key 的 `Retry-After` 不会用于延迟重试其他候选。额度冷却独立于健康状态，但 402/429 等仍按既有规则计入健康失败。单 key 渠道不进入该判定。
- `400`/`401`/`403` 不重试、也不计健康失败：它们按原样透传给客户端。`401`/`403` 通常是该渠道的凭据、权限或请求级拒绝（后者与渠道无关），把它们改写成 502 会掩盖真正的错误；这类问题需要操作者修复渠道配置。多 key 渠道上被供应商插件判定为额度耗尽的 403（如 OpenRouter `403 + openrouter_credits`）是例外：它按上述额度接力处理（标记该 key 冷却并在本轮换 key），不直接透传。
- 模型授权是严格的：路由只使用 `channel_models` 中**已启用**且**当前可路由**的行，加上该行的 `upstream_model` 线上名。没有任何「允许未知模型」开关；旧的 `channel_configs.allow_unknown_models` 列已由迁移 `20261231235900_drop_retired_schema` 移除，旧导入包中的同名字段只做容忍忽略。
  - 模型状态（`internal/channel/service.go` 的 `ModelAvailability`）：`enabled`（已启用且最近一次成功同步仍返回它）、`disabled`（操作者关闭）、`removed`（最近一次成功同步不再返回它，操作者的开关保留但不参与路由）、`unverified`（操作者声明的模型——手动添加的 `static` 行——或渠道从未成功同步过；可路由但标记未验证）。`channel.last_probe_at` 只在成功探测时推进，失败的同步不会把任何模型标成 `removed`，也不会把已判定的模型翻成 `unverified`，上一次成功快照继续生效。升级注意：旧版本把失败探测的时间也写进 `channel_configs.last_probe_at`，这类库里的 `discovered` 模型可能暂时被判成 `removed`，直到一次成功同步重新锚定（重启不会修复，Monitor 的 探测/同步模型 可以）；`manual`/`static` 模型不受影响。
  - 未开启或未声明的模型由代理直接回答 **404**：`model_not_enabled`（在某个渠道声明过但不可路由，提示去供应商页开启/重新同步）或 `model_unknown`（没有渠道声明过，提示同步模型）；不会发往任何上游，也不会被包装成 502 `upstream_error`。
  - `/v1/models` 聚合列表只包含 `enabled` 与 `unverified` 的模型；`upstream_model` 线上名可路由但不出现在列表里。
  - 数据库渠道一律严格：只服务 `channel_models` 中启用的模型及其 `upstream_model` wire name。仅 `internal/router` 的内存单 upstream 投影（`Config.Upstream`，不再来自 YAML）保留未声明模型透传，供本地测试与旧调用方使用；生产启动始终由 `RuntimeTargets` 生成带 `ConfiguredModelsOnly` 的数据库目标。
- 别名在 proxy 侧改写上游请求体 `model`：`Target.ResolveModelAlias` 命中时把下游模型名替换为 `target_model`，route plan event 同时记录 `requested_model` 与 `upstream_model`。

## Sticky Route Target

- route target 身份是 `<channel_id>:<credential_id>`，没有显式凭据时为 `<channel_id>:default`。
- sticky key 依次从请求头 `Session_id`、`X-Session-Id`、`Session-Id`、`X-Conversation-Id`、`X-Claude-Code-Session-Id`、`X-Codex-Window-Id`（取 `:` 前前缀）、`X-Codex-Turn-Metadata` 的 `session_id` 提取；都没有时回退到请求体的 `previous_response_id`、`prompt_cache_key`、`metadata.session_id`、`conversation_id`、`session_id`。body 只解析一次；格式错误的 body 视为没有会话键。
- binding key 是 **`session + 模型名`** 的组合（模型名小写）：粘住的不是“这个会话”，而是“这个会话里的这个模型”。这样同一会话切到另一个模型时不会覆盖前一个模型的绑定，两个模型各自的供应商 prompt cache 都能继续命中。没有模型名时保持历史上的 session-only key；没有 session key 时不绑定。
- binding 记录在进程内的 `StickyBindingStore`，TTL 由 `router.selection.sticky_ttl` 控制（默认 1h，`0` 也按默认值处理）；`router.selection.sticky: false` 关闭整个绑定：不读、不写，也不产生任何 `routing.sticky.*` 事件，进程重启会清空全部绑定。
- 命中且 target 仍可用时复用同一 route target（因此也复用了上游的 prompt cache）；命中但 target 不可用（熔断打开、被删除）时记录一次 `sticky break` 并重新绑定；未命中则正常选择后绑定。
- 额度耗尽会把对应 key 移出可用集合并清除该 route target 的 sticky 绑定（`ForgetTarget`）：这些会话的下一次请求会重新选择并绑定到新选中的 key，而不是继续尝试已冷却的 key。单 key 渠道不触发这条额度路径。
- 命中时如果绑定目标正在执行请求（inflight > 0）且还有其他可用目标，本次请求交给正常的成本选择（记录 `sticky spill`），不排队等待绑定目标、也不改写绑定；绑定目标空闲后，后续顺序请求仍回到它。这正是“快机器空闲、慢机器仍在执行”时避免把新请求继续压到慢机器的机制。
- 命中后还会做一次延迟复核：当绑定目标的已测延迟成本（TTFT + 总耗时的 EWMA，按 capacity 缩放；不含 inflight 与熔断惩罚）超过最便宜候选的 `router.selection.sticky_max_cost_ratio` 倍（默认 `2.0`，`0` 关闭该检查）时，改绑到延迟最低的候选并记录 `sticky rebalance`。这是避免会话被钉在明显更慢的硬件上的机制；代价是失去原目标的 prompt cache，因此阈值刻意取 2 倍而不是“只要更便宜就换”，等速双机不会来回抖动。瞬时排队不算“更慢”，不会仅因为绑定目标正忙就换绑。
- 重试时的排除（`SelectWithExclusion` 的 `excludeIDs`）只对当前请求生效。被排除的恰好是当前绑定时，记录 `sticky hold` 但**保留**绑定，本次请求走备用目标，下一次请求仍先试原目标；只有原目标真的不可用（健康/模型熔断、被移除）才走 `break` + rebind。这样一次瞬时 500 不会把整个会话改绑到备用目标并钉住一个 TTL。
- Monitor、MCP 与 cassette event 只暴露 `sticky_key_fingerprint`（sha256 前缀），不暴露原始 session 值。`sticky_status` 的取值为 `hit`、`miss`、`bind`、`break`、`hold`、`spill`、`rebalance`。

## 凭据、route target 与 Key pool

### 单 key 渠道与多 key 渠道的投影

- 渠道负责 base URL、provider preset、plan、routing profile、priority/weight/capacity 与模型覆盖；API key 与自定义 headers 加密保存在渠道行内，router/proxy 只在内存中使用明文。
- 主 key 由 Monitor 的渠道表单写入 `channel_configs.api_key_ciphertext`，不来自 YAML；额外 key 由渠道凭据 API 写入 `channel_credentials`。额外 key 继承渠道的 `provider_preset` 与 `plan`，创建/更换 key 时按该套餐的 `ValidatePlanCredential` 校验 key 前缀；编辑渠道 preset/plan 时会同时复核已有额外 key，不匹配则拒绝整个写入。
- **单 key 渠道**（`channel_credentials` 无行）：`RuntimeTargets` 不写 `credentials`，router 仍只生成一个 target，`target.ID` 为渠道 ID（`selected_upstream_id` 仍记录渠道 ID），`route_target_id` 为 `<channel_id>:default`，`credential_id` 为 `default`。其选择、重试、健康与失败语义与历史版本完全一致，额度判定不作用于它。
- **多 key 渠道**（至少有一行额外 key，无论该额外 key 是否启用）：`RuntimeTargets` 写入 `credentials`，第一项恒为主 key（`id=default`、`enabled=true`），其余按 `position` 来自 `channel_credentials`；router 为每个**启用**的 credential 生成一个 target，`target.ID` 与 `route_target_id` 都为 `<channel_id>:<credential_id>`（主 key 为 `<channel_id>:default`），`credential_id` 即该项 ID。禁用某个额外 key 会把它从候选集移除；主 key 没有独立的停用开关，只有渠道整体停用才会让整个渠道退出路由。
- route target 身份仍是 `<channel_id>:<credential_id>`，没有显式凭据时为 `<channel_id>:default`。`router.selection.policy` 的 p2c/first_available 只在**渠道之间**竞争；同一渠道的多个 credential 不参与 p2c 互相竞争（见下节）。
- 渠道和额外 API Key 都没有独立的并发上限字段；并发限制由下方 limit scope 统一处理（`credential` scope 的键为 channel + credential，天然按 key 分桶）。

### 路由池策略（Key pool）

- 队列与冷却只存在于进程内 `credentialPools`（`internal/router/credential_pool.go`）：每个渠道维护配置顺序 `configuredOrder`、运行时轮转顺序 `order` 与每个 credential 的额度冷却 `rests`。初始 `order` 等于配置顺序。
- **渠道仍是路由单位**：候选过滤、健康与排除之后，同一渠道的可用 credential 先被折叠为一个渠道候选，再参与 p2c/first_available 与成本打分；渠道内部不参与 p2c。选中渠道后，池内按运行时队列 `order` 取第一把未处于额度冷却中的 key。`CredentialRuntimeStatuses` 暴露队首（`active`）与各 key 的冷却状态，供 Monitor 展示。
- **额度失败接力**：供应商插件判定为额度/余额耗尽后（见「供应商额度判定」），调用 `MarkCredentialQuotaExhausted` 给该 credential 设置冷却、把它移到队列尾部，并清除所有绑定在该 route target 上的 sticky 会话绑定（`ForgetTarget`），这些会话下一次请求重新选择。
- **冷却时长**：优先用供应商返回的 `ResetsAt`，其次是 `RetryAfter`（`Retry-After` 或解析出的重置延迟），否则默认 15 分钟；上限 8 天，已过期或非法值按 15 分钟处理；同一 key 重复失败时保留较晚的冷却结束时间。
- **额度恢复不抢回**：冷却到期只是该 key 重新可选，队列位置仍留在队尾；只有队首 key 也被标记冷却或再次不可选时才会轮转到它。冷却到期按需惰性判断，不需要后台任务。
- **普通瞬时错误不推进队列**：未判定为额度耗尽的 429、5xx 等仍按既有重试/健康语义处理，队列顺序不变。
- **状态边界**：队列与冷却是纯进程内状态，热重载保留、进程重启重置。重载时按配置顺序的相对顺序是否变化决定——新增/删除 key 不重置旧 key 的轮转顺序（新 key 追加在运行时队尾），操作者通过 `PUT .../credentials/order` 重排则重置为新配置顺序；冷却按 credential ID 继承，但更换该 credential 的 key 材料后旧 key 的冷却不再继承（`buildCredentialPools` 比较 `Upstream.APIKey`）。
- **全部 key 都在冷却时快速失败**：选择阶段统一由 `credentialQuotaSelectionErrorLocked` 构造 `SelectionError{Reason: "all_credentials_quota_exhausted", RetryAfter: ...}`；`Router.CredentialQuotaExhaustedError(req, body)` 供重试循环和预检在轮末/进入 runtime 前探测是否所有候选都已额度冷却。代理以 HTTP 429 与 `Retry-After`（到最早冷却结束的秒数，向上取整且至少 1 秒）响应；使最后一把 key 进入冷却的那次请求在轮内尝试完所有候选后也按此返回，之后的请求在选择阶段直接失败、不再访问上游。错误码表见 [代理使用示例](./PROXY_USAGE_EXAMPLES.md)。只有当本次请求的候选集里每一把 key 都处于额度冷却时才返回该错误（即使其中某把同时健康熔断）；只要还有候选未被额度冷却——例如因健康熔断/准入失败不可选，或本轮已因其他失败被排除——就沿用 `all_targets_open` / `all_targets_excluded` 等原语义。该语义覆盖透传、native 直通与本地 Responses：本地 Responses 在进入 runtime 前先由 `responsesRouteQuotaError` 探测相关 surface 是否全部额度冷却（早于 health-wait，因此 health-open 时不会先等 15s 窗口）；内部 model call 轮末全冷却时通过 `chatclient.HTTPError` 的 Code/Message/RetryAfter 立即 429，不再返回 500。
- 一轮重试的候选计数包含池内所有就绪的 key，因此同一轮里可以先用尽当前 key 再换同渠道下一把 key；额度冷却中的 key 不会被重试。
- 单 key 渠道不进入该池策略，继续沿用旧的失败语义（例如 402 只在本轮尝试其他渠道并计入健康失败）。

### 供应商额度判定

`pkg/upstream/quota.go` 定义统一钩子：`QuotaErrorInput`（`PresetID`、`PlanID`、`StatusCode`、`Header`、`Body`）、`QuotaErrorVerdict`（`Exhausted`、`Transient`、`Kind` 为 `quota` / `credit`、`Reason`、`RetryAfter`、`ResetsAt`）、`QuotaErrorFunc` 与 `ClassifyQuotaError(presetID, planID, input)`。`Transient=true` 表示插件确认不是 per-key 耗尽但可重试的瞬态预算：`Exhausted` 保持 false，不冷却 key，调用方按 `RetryAfter` / `ResetsAt` 作为瞬态重试提示（例如 OpenRouter in-flight budget，402 in-flight 不再一轮后直接 502）。`Preset.QuotaError` 由供应商插件提供；`ClassifyQuotaError` 先把显式 plan 与隐藏 legacy preset 的 `Replacement.Plan` 都按运行时一致规则归一（小写、空白/`-` → `_`），再解析别名与隐藏 legacy preset 到规范 preset+plan 后调用钩子；没有钩子时走保守默认规则。具体规则（含 OpenRouter 403 credits、OpenCode Go 仅按结构化 `error.type`/顶层 `type` 识别 `GoUsageLimitError`）见 [协议族与上游 Provider](./PROTOCOLS_AND_PROVIDERS.md) 的「供应商插件与额度错误判定」。

- 代理只在**多 key 渠道**上、对 **402/403/429** 响应调用分类器：402 与 429 在重试判定前分类；403 先读取有界错误前缀并原样补回响应体，再交给插件判断，插件不判定为额度耗尽时仍按原语义透传。401、5xx 与普通成功响应不参与额度判定。
- 错误体分类读取上限为 64 KiB（`upstreamErrorClassifyBytes`；403 前缀与 402/429 的 raw body 均用该上限），展示 snippet 仍为 400 runes / 8 KiB，避免长 message 把 metadata/quota code 推到 8 KiB 之后造成误判；本地 runtime 与透传都使用 provider 插件分类。
- 透传路径的 `routing.retry_candidate` 事件在额度生效时附带 `credential_quota_exhausted`、`credential_quota_until`、`credential_quota_kind`、`credential_quota_reason` 与 `credential_id`；本地 Responses runtime 的内部 Chat Completions 调用同样执行分类与换 key，并记录 `routing.credential_quota` 事件。
- 判定只在转发热路径进行；修改 key 配置不会主动探测额度，也不会查询余额。UI 只展示由失败触发的冷却状态，不展示剩余额度。

## Limit 与 scope

`limit` 由 `LimitConfig`（`enabled`、`scope`、`max_concurrent`、`max_queued`、`channel_key_header`）控制，作用在代理热路径上。

- scope 取值只有 `global`、`header`、`channel`、`route_target`、`credential`。
- 生效值由 `ScopeOrDefault` 决定：显式 `scope` 优先；未写 `scope` 但写了 `channel_key_header` 时按 `header`；否则按 `global`。
- 当 `limits.enabled = true` 时，未知 scope 在配置加载期直接报错 `limits.scope %q is not supported; use one of global, header, channel, route_target, credential`；`header` scope 缺少 `limits.channel_key_header` 也会报错。因此不会出现“限流被静默忽略”。
- pre-selection 判定 `global` 与 `header`（按 `channel_key_header` 取值分桶，取不到时归入 `missing`）。
- post-selection 判定 `channel`（键为 channel ID）、`route_target`（键为 route target ID）、`credential`（键为 channel + credential）——三者都依赖 router 选择结果中的凭据身份。
- 拒绝语义：并发拒绝返回 `429` 与 `limit.concurrency_rejected`，并带 `Retry-After: 1`（该 limiter 没有具体解锁时刻，只给固定 1 秒提示）；队列饱和返回 `503` 与 `limit.queue_saturated`。该并发 limiter 本身仍没有时间窗口；按 token 的 RPM 是另一层，见下一节。
- 拒绝会写入带 `limit_key_fingerprint` 的事件，不写原始 limit key。
- tracked 的 `config/config.yaml` 目前没有 `limits` 示例块，实际字段以 `internal/config` 结构体为准。

## API Token 模型白名单与 RPM

`api_tokens` 增加两列（Postgres 迁移 `20261223121000_add_api_token_policy` 与同名 SQLite auth 迁移，ent schema/DAO 同步）：

- `allowed_models`：JSON 字符串数组（Postgres `jsonb NULL`、SQLite `json NULL`）。`NULL`/空数组表示不限制。创建时去首尾空白、忽略空项、按大小写不敏感去重并保留首次拼写；匹配同样按大小写不敏感的完整名称，不支持通配符。旧 token 该列为空，行为不变。
- `rpm_limit`：整数（Postgres `bigint`），默认 `0` 表示不限制；负数在创建时被拒绝。单位为每分钟请求数。

执行语义：

- 模型白名单：与路由器共用同一个「有效请求模型」解析（`router.ResolveRequestModel`），不另建 JSON 解析链：先取路径模型（`/v1beta/models/{model}:generateContent|streamGenerateContent`、Vertex express `/v1/models/{model}:...`、Publisher `/v1/publishers/.../models/{model}:...`、Project `/v1/projects/.../locations/.../publishers/.../models/{model}:...`，以及 `:countTokens` 等 `:action`），再取请求体顶层精确键 `model`，`/v1/models` 列表视为 `list_models`，最后才对此前无适配器的入口回退 `llm.ModelFromBody`。请求被允许当且仅当「有效请求模型」或「该请求在配置里解析出的任一名称」命中白名单：`model_aliases.target_model`、alias 目标的 protocol wire alias、渠道 `channel_models.upstream_model` / protocol wire alias、`responses_server.model_profiles[].upstream_model`。这是**请求名或解析后目标名任一匹配**；反向不成立——白名单里只写别名 `fast` 时，直接请求其目标 `gpt-4o-mini` 仍需 `gpt-4o-mini` 本身命中。路径模型与 body `model` 同时存在且不同时，按实际会被路由的路径模型授权（不会因 body 写了别的模型而放行或误拒）；协议转换（如 Gemini/Vertex 路径模型转到 chat/messages 目标）同样以路径模型经 alias/protocol wire 解析后的 wire model 发往上游，忽略 body `model`；只有无路径模型的入口（chat/messages 以及不带路径模型的 Gemini 形态，如 `/v1beta/models:generateContent`）才从 alias 改写后的 body 取模型。不匹配返回协议族 403 `model_not_allowed`：OpenAI/Responses 为 `{"error":{"code":"model_not_allowed","type":"invalid_request_error",...}}`，Anthropic 为 `{"type":"error","error":{"type":"permission_error",...}}`。
- 受限 token 的模型调用 fail-closed：请求无法解析出唯一模型时，缺模型返回 403 `model_not_allowed`（不依赖上游默认模型）；请求体顶层 `model` 键重复或出现大小写变体（如 `model` 与 `MODEL` 并存）时返回 400 `invalid_request_body`，不进入路由/录制。非模型表面例外有两类：`/v1/models` 聚合列表（含 Gemini 模型列表）不要求模型，但仍按同一白名单过滤，只保留 token 可调用的模型名（`RuntimeTargets` 同时列出别名时，别名与可解析到的目标按规则各自出现）；本地 Responses 的只读 `GET <responses_server.path>/{id}/input_items`（默认 `/v1/responses/{id}/input_items`，前缀与 `localResponsesPath` 同源）直接到达 runtime，不要求模型（同一 base 下的 `POST` 创建与 `POST .../compact` 仍是模型调用；非 GET 的 `input_items` 不豁免）。
- 解析范围是部署级的：候选名称会扫描所有 target 的 `model_aliases`、wire model 与 protocol wire alias。若同一名称在 A 渠道是别名、在 B 渠道又是独立可路由模型，允许 A 的别名会顺带允许 B 的同名模型；需要更严格隔离时应在配置中避免这种同名。
- 覆盖入口：`/v1/chat/completions`、`/v1/responses`（原生直通与本地 runtime 入口）、`/v1/messages`、`/v1/messages/count_tokens`、embeddings、`/tokenize`、`/detokenize`，以及带模型的其他代理路径（含 Gemini/Vertex path 模型、`/v1/models/{model}`、Ollama `/api/show`）。`/v1/models/{model}` 与 Ollama `/api/show` 在合成模型详情前同样校验白名单（`/api/show` 读取 `model`，兼容旧 `name` 字段）。
- 本地 Responses runtime：入口请求先按白名单校验；随后 runtime 通过请求 context 把入口 token 身份与入口模型带入每一次内部 Chat Completions/model call。内部调用在入口模型或内部模型任一命中白名单时允许（因此 `model_profiles[].upstream_model` 改写与别名解析都能工作），否则在发往上游前以 403 拒绝；内部调用不额外消耗 RPM，RPM 只统计客户端入口请求。
- RPM：`internal/limit/rpm.go` 的进程内 60 秒滑动窗口，按 `TokenID` 分桶。窗口内达到 `rpm_limit` 后返回 429 `rate_limited`，`Retry-After` 为最早一条记录离开窗口所需秒数（向上取整，至少 1 秒）；被拒绝的请求不记入窗口。仅本进程有效：重启归零、不跨实例、不持久化。
- 顺序与记录：鉴权后立即执行 RPM，因此所有已鉴权的代理请求（含 `/v1/models`、`/api/show` 与随后会被模型白名单拒绝的请求）都先占用 RPM 窗口；RPM 超限优先返回 429。随后处理入口 shortcuts，再读取请求体并执行模型白名单，最后才检查「无上游 target」、选路、并发限流与录制。因此无上游 target 时：小体请求仍是 502 `no_supporting_target`，超大请求体因先读 body 返回 413，受限 token 不匹配或缺失模型返回 403/400；入口的模型白名单 400/403 与 RPM 429 都不访问上游、不写 cassette、不产生 trace（与鉴权 401 一致；并发 limit 的 429 仍按原行为记录 trace）。本地 Responses runtime 的内部调用若在入口已通过后仍被兜底拒绝，同样不会发往上游，但入口 trace 已由 entry 录制创建。
- 作用范围：白名单与 RPM 只约束代理数据面；MCP 管理面按 token `scope` 鉴权，不因这两个字段改变权限。
- 明确未做（留待后续与 #121/#14 一起设计）：`tpm_limit`、`monthly_budget_usd`、`project_id`/Workspace 隔离、`logs.token_id` 归因列与按 token 的用量/成本统计；RPM 也不跨进程或跨实例共享。

## 安全 metadata 与脱敏

V3 cassette routing event 实际会写入的安全字段包括：`route_target_id`、`channel_id`、`credential_id`、`credential_hint`、`sticky_key_fingerprint`、`candidate` 列表中的 `base_url`（经过 `redaction.DisplayURL`）、`excluded` 与 `filter_reason`。

- `credential_selectable`、`credential_health_state` 与 `credential_filter_reason` 在 `router.CandidateDecision` 结构与 `candidateEventAttributes` 读取路径中存在，但生产代码没有任何赋值点（只有测试会赋值），因此事件中不会出现；它们当前是只读字段。
- 禁止写入 cassette、日志、Monitor JSON 或 MCP 输出：API key、bearer token、OAuth access/refresh token、service-account JSON、自定义 auth header 值、完整 raw sticky key。
- `redaction.DisplayURL` 会把 URL userinfo 中的密码替换为 `REDACTED`，名字本身像密钥的 userinfo（`https://<key>@host`，或形如 `apikey123` 的用户名）也替换为 `REDACTED`，并把名字含 `key`、`token`、`secret`、`password`、`passwd`、`credential`、`signature`、`sig`、`access_token`、`api_key`、`authorization`、`auth`、`dsn` 的 query 参数值替换为 `REDACTED`。
- `redaction.IsSensitiveURLParam` 是上面这份 marker 列表的唯一所有者：recorder/proxy、CLI `config inspect` 与 `legacymigrate.MaskSecret` 都走它。`MaskSecret` 对含 `://` 的值直接返回 `redaction.DisplayURL` 的结果，所以 CLI 诊断输出里的 DSN 掩码与运行期脱敏同为 `REDACTED`（旧实现自己判断 URL 并且只改密码段，会把 `?api_key=...` 原样打印出来）。
- `redaction.SafeCredentialHint` 先做 metadata 脱敏再截断到 32 字符，值等于 `REDACTED` 时按空处理。
- 渠道 API 返回值中的 `headers` 会对敏感 header 名（如 `Authorization`、`api-key`、`token` 类）掩码为 `***`；写路径接受 `{ "keep": true }` 表示保留原值，避免 UI 回传掩码覆盖真实密钥。
- 渠道 API 始终不返回明文 API key，只返回 `api_key_hint` 与 `secret_storage_mode`；列表（`GET /api/channels`）与详情/凭据接口统一使用同一 hint 清洗与重算策略；`base_url` 按配置原样返回，路由事件里的候选 base URL 才会做 URL 脱敏。
- 渠道详情/凭据接口只返回每把 key 的 `api_key_hint`（`≤12` 字符的 key 全部为等长 `*`，`>12` 字符为 `前3...后4`），不返回明文 key，也不返回剩余额度；`credential_id`/`credential_hint` 是 key 的逻辑标识，不是 key 材料。
- 本地 secret：API key 与敏感 header 以 `tlsec:v2:<key-id>:` envelope 保存，主密钥文件是 `{{output_dir}}/trace_index.secret`（权限 `0600`，本地 AES-GCM），完整 keyring 在 `{{output_dir}}/trace_index.keys.json`。历史 `tlsec:v1:` 与旧 key-id 的密文仍可读；历史明文保持可读，下次写入时转为加密 envelope。
- 运维入口：`trajecta db secret status`（检查 key 文件、可读性与 fingerprint）、`db secret export --out backup.key`、`db secret rotate --yes`（备份旧 key、生成新 key、全量重加密，包含 `channel_credentials` 的额外 API key；结果的 `credential_key_count` 与 CLI 的 `credential_keys` 报告重加密的额外 key 数）。CLI 直读 store，不经 HTTP；原管理 API `/api/secrets/local-key` 已退役（P3 API-only 死端点处置）。
- 没有加密能力时 `secret_storage_mode` 为 `plaintext-local`，UI 据此提示本地风险。

## 统计口径

- **渠道与模型详情按渠道聚合**：渠道列表/详情的用量摘要、趋势、模型用量与最近失败，以及模型详情里按渠道的用量，都以 `logs.channel_id` 为渠道键；旧行没有 `channel_id` 时回退 `selected_upstream_id`（`channelUsageKeySQL` 为 `(COALESCE(NULLIF(channel_id, ''), selected_upstream_id))`）。该表达式在 Postgres 迁移 `20261230100000_add_log_channel_usage_index` 与 SQLite 启动升级中各建一个同名表达式索引 `tracelog_channel_usage_key_recorded_at`（列 `(表达式, recorded_at)`）；`logs` 默认索引基线为 Postgres 9 条、SQLite 11 条（见 [Postgres 运维](./POSTGRES_OPERATIONS.md)）。因此多 key 渠道的多把 key 流量在渠道/模型页合计为同一个渠道。
- **上游分析仍按 route target 聚合**：`/api/upstreams` 及其详情继续按 `selected_upstream_id` 分组，额度冷却、最近失败与用量统计都以该列为准。多 key 渠道的上游分析因此按 key 拆分（单 key 渠道的 `selected_upstream_id` 仍是渠道 ID），与渠道/模型页的聚合口径不同，这是刻意的。
- 流量列表的 `channel` 过滤匹配 `logs.channel_id`（旧行兼容 `selected_upstream_id` 等于该值或 `<channel>:` 前缀），与渠道聚合口径一致；`upstream` 过滤仍是 `selected_upstream_id` 的子串匹配。

## Monitor 与 MCP 的管理入口

Monitor 侧是渠道/模型/别名配置的主入口：导航中的「渠道」页（canonical `/channels`，API 仍为 `/api/channels`；`/providers` 只保留重定向）负责渠道创建、编辑、启停、探测、模型同步、接口自动识别与渠道详情页的「API Key 池」管理；「模型」页负责模型清单（Inventory）、模型详情、模型启停、接口覆盖与别名管理；独立的「路由」页提供策略、限流与 dry-run 检查三个标签页；「接入」页（客户端接入 tab）展示协议入口。selected route 记录仍可在流量页与 trace 详情里查，不再单独成页。渠道详情页的 API Key 池面板展示主 key 与额外 key、每把 key 的启用状态与轮转/冷却状态，支持新增、改名/换 key、启停、上下移动与删除；只显示 hint，不显示明文与剩余额度（详见 [Monitor 使用指南](./MONITOR_GUIDE.md)）。

MCP 侧提供查询工具与受控重分析动作工具，但没有渠道/模型/别名写入口：

- `list_upstreams`：上游分析列表。
- `query_routing_decisions`：单条 trace 的路由决策事件、候选、选中上游与失败原因。
- `query_sticky_routing`：按状态、上游、前一上游与 fingerprint 过滤 `routing.sticky.*` 事件。
- `query_failures`、`summarize_failure_clusters`：失败 trace 与失败聚类。
- `reanalyze_trace`、`reanalyze_session`：对单条 trace / 单个 session 运行或入队受控重分析（动作工具，不是只读查询）。

CLI 侧的管理入口包括 `trajecta provider probe` / `probe-report` / `probe-apply`、`models codex-config`、`db secret status/export/rotate`。

## Replay 兼容性

凭据路由不改变 replay 事实：

- 原始 HTTP 请求与响应字节仍然完整保留。
- V3 routing event 是附加 metadata；V2 cassette 仍可读。
- `pkg/replay` 不依赖渠道或凭据存储。
- replay 不会刷新凭据、查询账号、重新执行 sticky binding 或修改健康状态。
- 额度队列与冷却是进程内路由状态，不落库、不跨实例；换 key 接力会把额度事件（如 `routing.retry_candidate` 的 `credential_quota_*` 属性、本地 Responses 的 `routing.credential_quota`）随该次请求的 cassette 事件记录，但不写入日志索引的新列，也不参与 replay 判定。
- 旧 cassette 只有 `upstream_id` 时，Monitor 与 MCP 退回 upstream 级展示。

## 非目标与未实现

- 不做多租户计费、团队权限、集中式云管理与订阅转售。
- 协议转换默认开启（`router.selection.protocol_conversion: true`），引擎为 XIR（唯一支持值），原生候选始终优先；仅当没有可选原生候选时，对非流式 chat/messages/gemini 请求兜底转换。`/v1/responses` 不走转发转换，可原生直通或由本地运行时处理；流式转换不支持。旧 `legacy` 引擎已移除（不再支持）。具体能力与限制见 [协议转换](./PROTOCOL_CONVERSION.md)。
- 没有 `POST /api/router/reload`，也无需手动 reload：管理写成功即自动发布新快照。
- 没有 `POST /api/channels/{id}/enable`、`/disable` 与 `models:bulk-update`；启停走 `PATCH`，批量启停走 `PATCH /api/channels/{id}/models/batch`。
- 没有 `GET /api/models/{model}/channels`、`GET /api/models/{model}/trends`、`GET /api/channels/{id}/trends`；覆盖与趋势在模型详情与渠道详情响应内返回。
- `routing.settings` 只持久化 `responses_strategy`、`priority_mode` 与 `plan_engine`；`selection_policy`、`route_plan_log_level` 已从 Routing UI 与 PATCH 中移除（旧版本写入的 JSON 字段读取时仍被忽略，不再显示或返回）。`priority_mode` 默认 `compat`，YAML 提供启动值，管理 PATCH 可持久化并热应用。`missing_model_policy` 已移除。
- 额外 API Key 不提供独立的权重、优先级或并发上限字段：配置结构中的 `concurrency_limit` 已删除，无运行时消费者；池内顺序由 `position` 与运行时队列决定，并发限制统一由 limit scope 处理。
- 不做主动余额/额度查询、自动充值或定时重置探测：额度耗尽只来自上游错误响应经供应商插件判定，冷却到期后也不会把该 key 抢回队首。
- 额度队列与冷却不持久化、不跨实例共享，进程重启归零；多实例部署各自维护自己的 key 轮转与冷却状态。
- 额外 API Key 只参与转发选路；渠道探测、模型发现与按模型连通性/接口测试仍使用渠道主 key。
- UI 只展示由失败触发的冷却状态与原因，不展示每把 key 的剩余额度。
- 没有 `unsupported_entrypoint`、`unsupported_responses_strategy`、`channel_not_enabled`、`requires_local_responses_runtime`、`strategy_disallows_native_responses`、`strategy_disallows_chat_fallback` 这些候选原因：`internal/routeplan` 已删除这六个没有生产者的常量（并有包测试防止再声明死值），inspect 只输出 `router.Explain` 真实会产出的 reason；未知 `responses_strategy` 按 `auto` 处理。
- 没有独立的 `route_decisions` 表；路由决策以 V3 cassette event 与日志字段形式保存。
- 跨部署配置和 cassette 迁移使用 [导入与导出](./IMPORT_EXPORT.md)，不是渠道 API 的单独导入/导出端点。
- `model_catalog` 只由探测与人工写回填充，没有独立的目录管理页面或 API。
- `POST /api/settings/channels` 不存在；该端点只有 `GET` 与 `DELETE`。

## 选路规划引擎

`router.selection.plan_engine` 选择候选排序实现：

- `legacy`（默认）：现有 router 成本比较，保持历史行为；
- `route`：候选仍由 router 过滤（模型、协议、健康、转换、sticky），最终排序交给 `pkg/route.Plan`，并遵循 `priority_mode` 的 compat/strict 语义。

`route` 是 opt-in 的比较阶段；候选过滤、执行状态、sticky 绑定仍由 `internal/router` 拥有。`PATCH /api/settings/routing` 的 `plan_engine` 可以热切换 `legacy` / `route`，Monitor 的路由设置面板同一位置提供选择器。
