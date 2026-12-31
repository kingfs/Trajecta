# Monitor 使用指南

Monitor 是 Trajecta 的本地 Web 工作台，由 `internal/monitor` 提供 API 与前端静态资源，和代理运行在同一个进程里（`monitor.port`）。它面向三个场景：

- 查看真实 LLM HTTP 请求与原始协议。
- 分析 session、模型、渠道、路由和失败。
- 管理渠道、模型、路由设置、分析任务与个人 API token。

## 启动与登录

配置 `monitor.port` 后，`serve` 启动时会同时挂载管理端口。生产环境用 `monitor.tls_cert`/`monitor.tls_key` 让 Monitor 监听器原生 HTTPS（compose 默认指向挂载在 `/certs` 的 `active.crt`/`active.key`，缺失时生成自签名占位）；LLM 代理默认明文，需要 HTTPS 时另配 `server.tls_cert`/`server.tls_key`。未配置 TLS 时服务端监听 HTTP。本机纯 HTTP 开发需显式设置 `auth.cookie_secure: false` 或 `TRAJECTA_AUTH_COOKIE_SECURE=false`，再打开 `http://localhost:<monitor.port>`。默认 `Secure` cookie 不支持普通 HTTP 的局域网域名/IP；会话加固不替代 TLS 部署。

首次部署需要创建用户。tracked 默认配置 `config/config.yaml` 使用 Postgres 且 `database.dsn` 为空，运行前需导出 `TRAJECTA_DATABASE_DSN`；纯本地运行可改用 `config/examples/local-sqlite.yaml`：

```bash
export TRAJECTA_DATABASE_DSN='postgres://user:pass@host:5432/trajecta?sslmode=disable'
go run ./cmd/trajecta auth init-user -c config/config.yaml --username admin --password 'change-me-123'
```

Monitor 使用用户名密码登录（`POST /api/auth/login`），成功后签发仅用于 Monitor 的 JWT：issuer 为 `trajecta-monitor`，audience 为 `trajecta-monitor-ui`。`auth.session_ttl`（默认 24 小时，也可用 `TRAJECTA_AUTH_SESSION_TTL`）是滚动空闲有效期：普通已认证 HTTP 请求在到期前会换发同一登录会话的新 JWT 并重置 Cookie，最长每 5 分钟续签一次（更短的 TTL 按其四分之一）；连续活跃不会无限续期，`auth.session_max_lifetime`（默认 168 小时，也可用 `TRAJECTA_AUTH_SESSION_MAX_LIFETIME`）是自首次密码登录起的绝对上限，续签后的 `exp` 不会越过它。WebSocket 只在握手时验证 Cookie，因此服务端在当前 token 的续签点用关闭码 `4001` 结束连接；浏览器随即用普通 HTTP 认证检查换签并重连。这样实时推送确实会保持活跃会话，但连接本身不会被当作永久授权，绝对上限到达后仍必须重新登录。

JWT 只通过 `trajecta_monitor_session_<scope>` cookie 发送（`Path=/api`、无 `Domain`、`HttpOnly`、`SameSite=Lax`，默认 `Secure`，可用 `auth.cookie_secure` 仅在本机 HTTP 开发时关闭）。`scope` 由外部 `Host`（主机名与端口，默认端口规范化）的确定性摘要生成，所以同一主机不同端口的 Monitor 各有自己的 Cookie 名，不会互相覆盖、互相续期或退出时互相清除；同一 Monitor 的不同主机名别名也会各自登录。Cookie 仍按浏览器规则属于整个主机、不按端口隔离；各监听器只读取自己作用域的 Cookie，但同主机其他端口仍会在原始请求头里收到该 Cookie，互不信任的服务应使用不同主机名或网络边界，不能把端口隔离当安全边界。JWT 不返回给 JavaScript，也不写入 localStorage、请求 URL 或浏览器历史；该 JWT 不用于 SDK、proxy 或 MCP。

JWT 是 HMAC 签名但无状态的，所以服务端每次请求还会用 token 里的密码指纹回查 auth store：`auth reset-password` 会立刻让旧会话失效，`auth disable-user` / `auth enable-user` 或 `auth set-role` 也在下一次请求生效（角色与启用状态以数据库为准，不看 token 里的旧值）。登录、退出、cookie 鉴权的非安全方法（GET/HEAD/OPTIONS 之外）及 cookie WebSocket 握手都要求合法的 HTTP(S) `Origin` 与请求 `Host`（含端口）一致；缺失或不匹配返回 403。`Sec-Fetch-Site` 存在时必须为 `same-origin`，直连 TLS 时拒绝 HTTP Origin。反向代理必须保留外部 `Host`，不信任客户端传入的 `X-Forwarded-Host`/`X-Forwarded-Proto`；HTTPS 终止后的内部 HTTP 跳仍可接受同 Host 的 HTTPS Origin。在没有 Fetch Metadata 的旧客户端上，内部 HTTP 跳无法判定外部 scheme，生产代理需仅暴露 HTTPS。显式 Bearer API 调用不要求 Origin；WebSocket 如携带 Origin 仍需通过校验。登录接口按 (客户端 IP, 用户名) 限流：15 分钟内 10 次失败后返回 429 和 `Retry-After`，请求体上限 64 KiB，超限返回 413；失败会写一条 `Monitor login failed` 日志（只记用户名与来源 IP，不记密码）。Monitor 其余 JSON 写/管理接口的请求体上限为 1 MiB；超限统一返回 413，非法 JSON 或缺少必填请求体返回 400。`GET /healthz` 不需要认证，只返回 `{"status":"ok"}`，供容器与负载均衡探针使用；代理端口同样提供该路径。容器内使用 `trajecta status` 发真实 HTTP/HTTPS 探测（默认 Monitor，`--target proxy` 可探测代理），避免只建 TCP 连接的探针在 TLS 监听器上留下握手 EOF 日志。

升级到按作用域命名的 Cookie 后需在本主机重新登录一次：新服务不再读取旧的全局 `trajecta_monitor_session`，登录与退出会清理它（含旧 `/` 路径）；同时页面启动仍会删除旧 `trajecta.monitor.token` localStorage 项，不读取或迁移 JWT。登录响应仅为 `{"ok":true}`，不返回 `token`/`prefix`；脚本客户端需使用 cookie jar 并发送匹配的 Origin。`POST /api/auth/logout` 只清除当前宿主作用域的 Cookie 和旧全局名称，不触碰同主机其他端口的同类 scoped Cookie。登录、续签和退出响应均为 `Cache-Control: no-store`。首次进入无 Cookie 时 `/api/auth/check` 的 401 是正常未登录状态，登录页不显示错误；已认证请求或续签检查收到 401 才表示会话结束。认证存储暂时出错时接口返回 503 `auth_unavailable`，不会清 Cookie，前端也不会把它当成退出。退出失败时页面保留登录态并提示错误，不宣称已经退出。JWT 仍为无状态令牌，退出只清浏览器 cookie，并不撤销已被复制的 JWT；需要撤销所有现有会话时重置密码。`Path=/api` 避免发送到同主机的 `/v1` 代理和 `/mcp`，但不是隔离同主机不可信服务的安全边界；生产应使用专用 Monitor hostname。

左侧导航底部的账号入口（`aria-label` 为「账户」）打开一个**向上弹出**的浮层面板（Radix Popover，封装在 `web/monitor-ui/src/components/ui/popover.tsx`），而不是居中对话框。面板提供主题（深色、浅色、跟随系统）、语言（`dark`/`light`/`system` 与 `zh-CN`/`en`，都保存在当前浏览器）、修改密码（`POST /api/auth/password`）和退出登录。主题与语言各自是一个 Radix RadioGroup（`role="radiogroup"` + `role="radio"`，方向键在组内移动并选中，整组只有一个 Tab 停靠点），选中后面板不关闭，两项可以在一次打开里都改完；改动语言会动态拉取另一个语言 chunk。Radix 把面板 portal 到 body 并按触发按钮定位，`side="top"` 让它开在按钮上方，`align="start"` 让它与按钮左边缘对齐，因此面板按视口而非按 264px 的侧边栏测量——它会横向盖出侧边栏，这正是之前被截断的原因；空间不足时 popper 会自动翻到下方而不是移出屏幕，`collisionPadding` 保证它不贴边。Esc 关闭、点击外部关闭、`role="dialog"` 与关闭后把焦点还给触发按钮都由 primitive 提供；焦点还原要求触发按钮与面板处在同一个 Popover root 内，所以 `PrimaryNav` 用一层 `Popover` 同时包住两者。

对话框仍用于真正需要打断的表单：修改密码（从面板进入，`DialogContent` 的 `onCloseAutoFocus` 显式把焦点还给账号按钮，因为这个表单没有自己的触发按钮）、渠道列表页的新建弹窗、渠道详情页的编辑弹窗（`ChannelDetailPage` 里的 `EditProviderDialog`，触发按钮与对话框同处一个 Dialog root）以及 trace 详情页的工具弹窗，都走 `web/monitor-ui/src/components/ui/dialog.tsx`（`@radix-ui/react-dialog`）。焦点陷阱、Esc 关闭、遮罩点击关闭、`role="dialog"` 与 `aria-modal` 语义、背景滚动锁定都由这个 primitive 提供，`src/` 里已没有自建的 portal。`serve` 总是挂载 auth store，所以 `/api/auth/status` 返回 `auth_required: true`；没有配置 verifier 时返回 503 且仍报告需要认证，测试若要匿名访问必须显式注入测试 verifier。

## 个人 API token

「令牌」页面（`/api/auth/tokens`）管理当前用户的个人 API token：创建、撤销、删除。列表列为 name、prefix、status、policy、created、expires、last_used；policy 列显示 token 的允许模型与每分钟请求数（未限制时显示「全部模型」与「不限制 RPM」）。

创建不是一个常驻卡片，而是列表页头部的按钮：点击后弹出对话框（`TokensPanel` 的 `CreateTokenDialog`）。表单有四项——名称、**到期时间**（`datetime-local` 选择器）、**允许的模型**（逗号分隔的精确模型名）与**每分钟请求数**（非负整数）。到期时间默认为空，代表永不过期；填了就必须晚于当前时间，对话框把它换算成 API 接受的 `ttl` 时长（`<秒数>s`）再提交，`ttl` 本身不出现在表单和列表里。允许的模型留空表示不限制模型；模型名按大小写不敏感精确匹配，配置的别名解析后的目标名、渠道线上模型名与 Responses model profile 的 `upstream_model` 也视为匹配（详见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md) 的「API Token 模型白名单与 RPM」）。每分钟请求数留空或 `0` 表示不限制；该限制是进程内 60 秒滑动窗口，重启归零、不跨实例，只在代理数据面生效（MCP 管理面不因这两个字段改变权限）；被 RPM 或白名单拒绝的请求带 `Retry-After`（RPM）或 403 `model_not_allowed`（模型），不访问上游、不落 trace。受限 token 的模型调用必须能唯一解析模型：Gemini/Vertex 路径模型与 body `model` 同时存在时以路径模型为准（协议转换发往上游的也是路径模型），缺模型返回 403，顶层 `model` 键重复或大小写变体返回 400；`/v1/models` 聚合列表与只读 `GET /v1/responses/{id}/input_items` 是非模型例外（前者按白名单过滤）。对话框不提供 scope 选择，创建时固定写历史值 `api` 存入记录；服务端把 `api` 视为全量访问（与 `all` 相同）。需要最小权限 token 时用 CLI：`trajecta auth create-token --scope proxy|mcp`；同一命令还支持 `--allowed-models gpt-4o-mini,claude-sonnet-4-5` 与 `--rpm-limit 60`。`proxy` 只被代理端口接受、`/mcp` 会拒绝；`mcp` 相反；`all` 是默认的全量值。列表仍不显示 scope，因为 Monitor 自己创建的每个 token 都是 `api`。创建成功后表单原位换成 token 明文：令牌只显示这一次，对话框保持打开，明文右侧是复制按钮。取消、关闭或点「完成」后原文不可再取，只保留 prefix。

本页与 `POST/GET /api/auth/tokens` 会接收并返回 `allowed_models`（JSON 字符串数组）与 `rpm_limit`（整数）；列表响应不包含 token 明文。明确未做：`tpm_limit`、月预算（`monthly_budget_usd`）、`project_id`/Workspace 隔离与 `logs.token_id` 用量归因，这些留待后续与 #121/#14 一起设计；旧 token 两列为空/0，行为不变。

复制按钮先用异步 Clipboard API，失败或该 API 不存在（例如 Monitor 通过纯 HTTP 的局域网地址访问时就不是安全上下文）时退回 `document.execCommand("copy")`；两条路都失败会提示手动复制，明文本身用 `user-select: all`，单击即整段选中，因此手工 Ctrl+C 始终可行（`web/monitor-ui/src/lib/clipboard.ts`）。

新签发的 token 形如 `sk-<base64url>`，与 OpenAI 的凭据形状一致；校验只看数据库里的 SHA-256 哈希，不看前缀，因此重命名之前签发的 `llmtl_` token 继续可用。个人 token 的用途：

- 代理 API：`Authorization: Bearer <token>`，proxy 的每个请求都要通过该 token 鉴权；`scope` 为 `mcp` 的 token 在这里返回 401。
- MCP：`Authorization: Bearer <token>`；`scope` 为 `proxy` 的 token 在这里返回 401。

Monitor API 本身只接受登录 JWT，不使用个人 token。

## 数据来源

Monitor 同时使用两类数据：

- application database（生产环境为 Postgres，本地 fallback 为 SQLite，默认文件 `{{output_dir}}/trajecta.sqlite3`）：trace 索引、session、列表/过滤/分页/聚合、渠道与模型配置、模型别名、路由设置、事件、analysis run/job、Responses 状态和 audit 表。
- raw `.http` cassette：trace 详情、raw protocol 与 replay-safe 检查的事实来源。路由事实在数据库里是 `logs` 上的派生列，原始 `routing.*` 事件仍记录在 cassette prelude 中。

因此列表页只读数据库索引、响应很快，详情页仍能回到原始 HTTP 证据。路由统计（Overview/分析视图）也完全走数据库：对 `logs` 上的路由列做一次 `GROUP BY`，不再打开任何 cassette（旧的 `/api/routing/summary` 端点已退役）。计数是**按 trace** 而不是按路由事件：每条 trace 只保留每个事实的最后一个非空值（`internal/recorder/recorder.go` 的 `setLastNonEmpty`），所以同一条 trace 里的多次 sticky 事件折叠成最后一次。只要 `selected_upstream_id`、`route_target_id`、`channel_id`、`credential_id`、`sticky_status`、`routing_failure_reason` 任一非空，这条 trace 就算「有事件」；`legacy_or_missing_events = total_traces - eventful_traces`。迁移前的行不一定算 legacy：`selected_upstream_id` 是迁移前就有的列，这类 trace 仍算有事件，只是 `route_target_id` / `channel_id` / `credential_id` 与 sticky 拆分为空，直到一次重索引从 prelude 重新推导这五列。

## 页面

左侧主导航分五组共 13 项：**总览**（概览、实时、调试台）、**流量**（流量）、**质量**（质量、事件）、**配置**（渠道、模型、路由、插件、接入）、**系统**（系统、关于）。路由设置、速率告警与路由检查器在独立的路由页；系统与插件管理受管理员权限控制。

品牌下方的「快速导航」按钮（或任意页面按 `Ctrl K` / `⌘ K`）打开命令面板：输入即过滤各目的页，也可以执行「刷新数据」「切换明暗主题」「切换语言」三个动作。面板是 Radix Dialog（portal、焦点陷阱、Esc、焦点归还都由 primitive 提供），输入框保持焦点，`↑` / `↓` / `Home` / `End` 移动高亮行、`Enter` 打开；搜索框用 `aria-activedescendant` 指向当前行，读屏器能读出高亮项。目的页列表来自 `navGroups()`，动作只有刷新与两个偏好切换，因此面板不会成为第二套导航。面板与新增的「刷新数据」都不引入新的轮询：刷新只是让 TanStack Query 失效当前读请求，实时主题仍然负责后台更新。

下面按导航顺序说明路由与用途。

侧边栏可以折叠成只有图标的窄栏，折叠状态保存在浏览器 localStorage（`trajecta.monitor.sidebar.collapsed`）。折叠后品牌区块整体让位给展开按钮，因此折叠始终可逆；宽度不足 1180px 时布局固定为窄栏，与折叠状态无关，此时展开按钮不显示。窄栏里每个导航项只剩图标：文字标签被移出布局但仍留在无障碍树中（因此链接的可访问名称不变），并作为 `title` 在悬停时显示——此前标签留在文档流里被 `overflow: hidden` 从中间截断，既像渲染故障，又让图标没有可读的名字。

每个页面顶部只有一个页头（`web/monitor-ui/src/components/patterns/page-header.tsx`）：一行标题，右侧放作用于整页的控件（如概览/流量的时间窗口、详情页的返回与操作）。标题上方不再有任何一行：原先由 CSS `::before` 画出的英文 "CONTROL PLANE" 已经去掉，一度替换它的导航分组名（监控 / 配置 / 系统）也已去掉——侧边栏已经标出读者在哪一组、在哪一项，再在每页标题上重复一次只是读正文前多读一行。页头用 `position: sticky` 贴在内容区顶部，滚动时留下一条半透明（`backdrop-filter`）的横条，而不是把页面切成两段。粘性页头会盖住浏览器自己滚动到的位置，而这正是焦点向上移动时控件落脚的地方（WCAG 2.2「焦点不被遮挡」），因此 `AppShell` 用 `ResizeObserver` 量出当前页头的真实高度写进 `--sticky-chrome-h`，`html` 的 `scroll-padding-top` 据此留出边距——列表页 71px、trace 详情页 155px、390px 手机上页头换行后 121px，都按实测值而不是猜一个常数。标题同时写入 `document.title`（`概览 · Trajecta`），这是多个标签页同时打开时能分辨它们的原因。键盘读者按 Tab 的第一站是「跳到主要内容」链接，它指向页头之外的内容元素；路由切换后焦点也落在同一个元素上，用来告诉屏幕阅读器换页了。

trace 列表、trace 详情、会话详情与上游详情上的指标统一渲染为「图标 + 数值」的紧凑标签：可见部分只有图标和格式化后的数值，人类标签与未格式化的原始值放在 `title` 悬停提示里（以 ` · ` 连接）。数值按可读宽度自动换算——耗时超过 60 秒改用分钟/小时（`125000` ms → `2m 5s`，`3725000` ms → `1h 2m`），token 速率超过 1000 后按 `k`/`M` 缩写且百位以上取整（`112055` tok/s → `112k tok/s`），token 数量沿用 `k`/`M`/`B` 缩写（`112055` → `112.1K`）。

### 概览、实时、流量三页定位

- **概览 `/overview` — 仪表盘**：跨可选窗口（今日 / 近 7 天 / 近 30 天 / 全部）的汇总读数、趋势与峰值标注、主要拆分、需要复查队列和端点质量，回答“这段时间整体怎么样、哪里需要处理”。概览是分析与复盘入口，保留窗口控件、趋势图、拆分和复查队列。
- **实时 `/live` — 推送运行态**：固定最近 24 小时，展示与概览共用的四格汇总读数（RPM/TPM 附迷你趋势）、最近 20 条后端推送请求流、在途与渠道健康、分析队列深度、事件分布和当前请求流的延迟分布，回答“现在正在发生什么、是否堵塞或降级”。实时页不提供时间窗口、历史趋势图和主要拆分面板；这些留在概览。
- **流量 `/traces` — 流量明细**：以自然日 `今天` 起算的 今天 / 近 7 天 / 近 30 天 / 全部 窗口，按请求 / 会话 / 项目检索、过滤、分页，并进入详情或下载 cassette，回答“是哪一条请求或会话、它的上下文和证据是什么”。流量页是调查与回放入口，不承担实时推送流或整页仪表盘。

三页共享同一套指标口径（成功、Token、TTFT、延迟、RPM/TPM 等），差异在入口与粒度：概览聚合、实时推送、流量检索。

### 监控

#### 概览 `/overview`

页面顶部只在接入未完成时渲染「接入引导」三步清单（配置渠道 → 创建令牌 → 录制首条 Trace）；三步全部完成后面板自动隐藏，不再占用首屏。它由独立的 `GET /api/onboarding`（需登录，不并入 `/api/overview` 载荷）提供，不阻塞下方的 KPI、趋势与复查队列。三步完成状态由现有事实实时计算，不建表、不写 `app_settings`：渠道步要求至少一个 enabled 渠道且存在可路由的 enabled `channel_models`（按 `channel.ModelRoutable`，未被最近一次成功同步移除；`last_probe_status=success` 不是硬条件；渠道配置走不解密的元数据读取，单个渠道密钥损坏不会让清单失败）；令牌步要求当前登录用户存在 enabled 且未过期的 API token（与 `/api/auth/tokens` 同源，他人的 token 不计；仅测试/隔离夹具未配置 auth store 时令牌步保持未完成，其余步骤照常返回而非 503）；Trace 步要求 `logs` 中存在任一条 client-visible 行（`exchange_kind` 为空、`entry` 或 `proxy`），并返回录制时间最早的那条 `first_trace_id`。三步分别链接 `/channels`、`/connect?tab=tokens`、`/traces`（Trace 步完成且有 `first_trace_id` 时链接 `/traces/<id>`）。清单未完成时可在面板内手动收起/展开，偏好按当前用户名存入浏览器 `localStorage`（键 `trajecta.monitor.onboarding.collapsed.<username>`，用户名小写归一并进行 URL 编码，缺省为 `local`）；一旦观察到 `completed=true`（或三步均为 done），组件还会写入单向完成标记 `trajecta.monitor.onboarding.completed.<username>`，后续即使渠道/令牌状态回退或刷新页面也不会再次显示。加载失败只在该面板内给出错误与重试，不阻塞概览主体。首个管理员仍由 CLI 创建（见「启动与登录」）；本清单不提供匿名入口，在线发包由内置的「调试台」页面完成。

时间窗口内的请求量、成功率、总请求时间/TTFT/p95、RPM/TPM、Token、发现项和系统事件概览。全站时间窗口除流量页的请求、会话、项目三个标签页外统一使用滚动跨度：`今日` 是最近 24 小时（以当前时刻为终点，不是本地自然日 0 点），`近 7 天` / `近 30 天` 同理为最近 7/30 天，`全部` 无下界；流量页三个标签页的 `今日` 例外，从显示时区当天 0 点起算到当前时刻。因此有限窗口的趋势图按当前时间收尾、`全部` 以共享的最新记录为锚点，不会再出现“昨天下午有数据但左侧 24 小时桶显示 0”的错位。RPM/TPM 分别是每分钟客户端查询数与每分钟 Token 数（一条 client-visible trace 记录 = 一次查询，所以厂商口径的 QPM 与这里的 RPM 是同一个量）：KPI 主数值是最近 60 秒的滚动速率（与厂商配额的检查口径一致；数据不足 60 秒也按 60 秒计，不做归一化），副信息给出窗口平均（实时页与概览共用同一套四格汇总读数，实时页另附 RPM/TPM 迷你趋势）；窗口平均是「窗口总量 ÷（窗口起点 → 当前时刻）的跨度」，有限窗口（今日/24h/近 7 天/近 30 天；流量页今日也从显示时区 0 点起算到当前时刻）统一以当前时刻为终点，`全部` 无有限跨度所以平均显示 0；`peak_rpm`/`peak_tpm` 只统计趋势图扫描的展示桶范围（概览的今日为 24 个 1 小时桶并含当前小时，近 7 天扫描 14 个 12 小时桶，近 30 天 30 个 24 小时桶，`全部` 扫描 14 个 24 小时桶并以最新数据为锚点），不是整个范围的真实峰值，由 API 提供给速率告警与概览的 RPM/TPM 趋势图（图标题保留“最忙一分钟”峰值）；概览趋势图上的曲线峰值标注取各序列在展示桶内的最大值。模型与渠道的列表/详情页展示当前速率与窗口平均；上游的列表/详情只展示当前速率与平均 TTFT（`avg_ttft`），不提供窗口平均。上游详情的失败时间线与路由失败时间线在有限窗口以当前时刻为锚点（含尾部空桶），`全部` 以最新记录为锚点（没有记录时以当前时刻）。Token 口径有两套且刻意不同：概览与用量页的 TPM 汇总所有行的 `total_tokens`，统计（Stats）与上游页只累加 2xx 响应。全局速率统计 client-visible 行（`exchange_kind` 为空、`entry`、`proxy`），而上游与模型维度按各自聚合的口径统计全部 `logs` 行，包含本地 Responses runtime 的内部 `exchange_kind=model` 子调用，所以走本地 runtime 的流量其模型/上游 RPM 可能约为全局 RPM 的两倍，模型阈值也可能先于全局阈值触发——三档用同一组阈值数字，但统计口径不同。模型维度按小写模型 id 聚合（`LOWER(model)`），`GPT-5` 与 `gpt-5` 是同一个模型。速率告警在「路由 → 限流」配置（`GET`/`PATCH /api/settings/rates-alerts`，仅 admin）：当前一分钟速率超过 `max_rpm`/`max_tpm` 时在系统事件中产生一条 `rate_breach`（`source=rates`、`category=rate_breach`），全局、上游与模型维度用同一套阈值；告警只观测，从不拦截或改写流量。评估是机会式的：最多每进程每分钟一次，且只由一次成功的概览加载触发——没有打开 Monitor 就不评估。某个阈值改成 0 表示关闭该维度；关闭告警、或 scope 不再超限/不再有流量时，之前未读的 `rate_breach` 会被自动标记为已解决（同样要等一次成功的概览加载；`read`/`ignored` 不会被覆盖）；持续超限只更新同一条事件并累加 occurrence，不新增行。概览页在存在未读超限事件时直接给出入口。概览采用左侧趋势与分布、右侧需要复查队列的两栏布局（窄屏上下排列）：趋势面板用分段控件切换请求/失败、Token、RPM/TPM（RPM 与 TPM 各一张图，避免两种量级共用纵轴，并保留摘要返回的最忙一分钟峰值），TTFT 与延迟图保留在下方；每条曲线标注本序列在展示桶内的最大峰值；主要拆分收敛为一个面板，用分段控件在模型、渠道、端点、上游、路由失败、发现类别之间切换，而不是六列并排。概览的数据由实时 socket 推送（见「实时推送」一节），并给出两条去向链接：质量页的发现项与事件收件箱。已配置渠道的列表与派生数据健康度不再放在这里——前者的完整版本在「渠道」页，后者是解析管道的属性而不是最近一小时流量的属性，现已移到「质量 → 分析」里的数据健康面板。概览页只向 `GET /api/overview` 请求 `sections=traffic` 这一半，解析管道的 `sections=health` 由数据健康面板单独请求：健康段按设计覆盖全部 trace，两页都不再为对方不需要的聚合扫描整张 `logs` / `trace_findings`。右侧系统事件角标与导航栏共用同一个 `GET /api/events/summary?window=all`，因此一次页面加载只有一次摘要请求，两处数字也必然一致。四格 KPI 读数条在 1440px 一排，只保留汇总数值（与实时页共用同一套四格定义，实时页另在 RPM/TPM 附迷你趋势）：请求（总数、成功率、成功数与活跃会话）、平均总请求时间（平均总耗时、平均 TTFT 与 p95 总耗时）、RPM (r/m)（当前速率与窗口平均）、TPM (t/m)（当前速率、总 Token 与窗口平均）；失败数不再单独成格，「需要复查」队列承接近期失败，峰值标注移到趋势图；所有统计条在 900px 以下折成两列，720px 以下单元格内边距与数值再缩小一档；「需要复查」队列改为紧凑跳转列表：近期失败、慢追踪与路由失败只显示时间、trace id（有会话时附 session id），高风险发现只显示时间、风险等级与 trace id，整行点击进入对应 trace 或发现节点，不再渲染完整请求卡片或模型/状态/预览等次要字段。

所有统计组共用同一条读数条（`components/patterns/stat-strip.tsx` 的 `StatStrip`）：4/5/6 个数值等分一排、1px 分隔线、12px 外圆角，每个单元格不再有自己的边框和阴影；独立于 Card 的组（概览、事件、流量、渠道、模型）带外框，Card 内的组（路由、质量→分析、系统、详情页、用量）只保留分隔线，由所在 Card 提供外框，避免卡片套卡片。单元格内边距 12px/16px（Card 内 10px/16px），数值 1.5rem，弱化文字 11px、详情 12px，整条高度约 58–89px；渠道与模型的汇总从原 Card 提到页头下方，和概览/事件同处一个位置。

##### API 使用质量（Endpoint quality）

概览页在现有 KPI、趋势与复查队列之外新增「API 使用质量 / 端点质量」面板，不新增导航页。面板只读展示**数据面**（客户端可见的代理请求）按端点、模型与提供方三个维度的用量与质量，用于定位失败、慢响应与 Token 集中的端点；它从不拦截、改写、路由或限制流量，不写库、不触发保留期或删除，也不是任何清理动作的门禁（观察式只读统计）。

- **只读 API 与权限**：`GET /api/usage/endpoints`、`GET /api/usage/models`、`GET /api/usage/providers` 均要求 Monitor 登录会话，**任意已登录角色可读**（与 `/api/overview`、`/api/traces` 相同）；已认证的非 GET 请求返回 405 `{"error":"method not allowed"}`，未配置应用数据库存储时返回 500 `{"error":"store not configured"}`。没有新增表、迁移或缓存，聚合直接读现有 `logs` 索引；`/api/overview`、`/api/traces` 与 CLI 契约均未改动。
- **维度、过滤与排序**：`dimension` 由路径决定：`endpoint` 按原始 `logs.endpoint` 分组（允许空标签，空标签组也计入并与汇总求和一致），`provider` 按原始 `logs.provider` 分组，`model` 按 `LOWER(logs.model)` 分组（`GPT-5` 与 `gpt-5` 是同一模型）。可选过滤 `model`（大小写不敏感子串）、`provider`（大小写不敏感整值）、`endpoint`（大小写不敏感子串），语义与 `GET /api/traces` 的过滤一致；响应 `filters` 回显去掉首尾空白后的过滤值。`sort` 取 `requests`（默认，按 `request_count` 降序）、`tokens`（`total_tokens` 降序）、`failures`（`failed_request` 降序）或 `latency`（`p95_duration_ms` 降序、再按 `avg_duration_ms` 降序），未识别值回退 `requests`，并列均按标签升序。
- **窗口与时间网格**：`window` 默认 `today`，取值 `today`（空值与 `24h` 为别名）| `7d` | `30d` | `all`，未知值回退 `today`；全部为滚动窗口（`today` 是最近 24 小时，不是自然日 0 点），与概览/分析视图同一套 `parseAnalyticsWindow`。`since` 仅对有限窗口返回；`until` 是趋势与速率锚点，有限窗口为当前 UTC 时刻，`all` 为最新匹配记录的 `recorded_at`（没有记录时为当前时刻）。`timeline` 复用分析视图的桶网格（`analyticsBucketSpec`），桶边界按显示时区：`today` 为 24 个 1 小时桶并以当前小时收尾，`7d` 为 7 个 24 小时桶，`30d` 为 30 个 24 小时桶，`all` 为 30 个 24 小时桶并以最新匹配记录为锚点；空桶补零，空时间窗同样返回完整桶序列。
- **指标口径**：只统计 **client-visible 行**（`COALESCE(exchange_kind, '') IN ('', 'entry', 'proxy')`，与概览、`/api/traces` 一致）；本地 Responses runtime 的内部 `exchange_kind=model` 子调用不计入，因此一次客户端调用只在入口端点（如 `/v1/responses`）计一次。成功为 `status_code BETWEEN 200 AND 299 AND error_text = ''`（2xx 但带 `error_text` 的流中断等记为失败），失败为 `request_count - success_request`，成功率为 `100 * success_request / request_count`（无请求时为 0）。Token 为全部匹配行的 `SUM(total_tokens)`（失败请求的 Token 也计入，与概览/用量汇总一致）。`avg_ttft_ms` 与 `avg_duration_ms` 分别只对正样本（`ttft_ms > 0` / `duration_ms > 0`）四舍五入取均值；`p95_ttft_ms` / `p95_duration_ms` 用最近秩法（对正样本取 `offset = ceil(count * 0.95) - 1`，与概览 `overviewPercentile` 相同）；趋势桶内的平均 TTFT/耗时同样只取正样本。速率沿用概览实现：`current_rpm`/`current_tpm` 是最近 60 秒滚动速率（对同一过滤条件统计全部匹配行），`avg_rpm`/`avg_tpm` 为窗口总量除以（窗口起点 → 当前 UTC 时刻）的分钟数（`all` 为 0），`peak_rpm`/`peak_tpm` 是趋势扫描范围内最忙一分钟而非整个范围的精确峰值；没有请求时省略 `rates_sampled_at`。
- **分页、占比与热点**：`page` 从 1 开始（小于 1 按 1），`page_size` 默认 50、钳制在 [1, 200]（`limit` 仅在未给 `page_size` 时作为别名）。`total` 是过滤窗口内的分组总数，`total_pages = ceil(total / page_size)`（`total = 0` 时为 0），`has_more = page * page_size < total`；`items` 为空时返回 `[]` 而不是 `null`。每个分项带 `request_share` / `token_share`（占窗口 summary 总量的百分比，分母为 0 时为 0）。`hotspots` 始终返回 `requests` / `tokens` / `failures` / `latency` 四个数组：每项跨**全部匹配分组**（不只是当前页）按对应指标降序（再按标签升序）取前 5，并排除指标为 0 的分组，供面板顶部的热点 chip 使用。
- **与 `/api/traces` 统计的区别**：`/api/traces` 的遗留 `stats` 只用 2xx 状态码判定成功（忽略 `error_text`）、Token 只累加 2xx，且平均 TTFT 是对 2xx 行的 `ttft_ms` 求均值（含 0）；端点使用质量统一采用概览口径（成功要求 2xx 且 `error_text` 为空，Token 汇总全部匹配行，平均值与 p95 只取正样本）。因此同一窗口下两者在「2xx 但 `error_text` 非空」「失败请求仍消耗 Token」「存在零 TTFT/零耗时行」时会有意不同，属于已知的遗留口径差异。没有过滤条件时，端点使用质量 `summary` 的请求/成功/失败/Token 与 `/api/overview`（traffic）同源一致。
- **界面行为**：面板提供维度切换（端点 / 模型 / 提供方）、排序切换（请求 / Token / 失败 / 延迟）、`total_pages > 1` 时的分页、热点 chip、分项列表（请求数、成功率、平均与 p95 TTFT、平均与 p95 耗时、Token 与占比）、基于 `timeline` 的紧凑趋势图，以及加载、空列表与错误状态；窄屏下不产生横向溢出。点击分项或热点 chip 会以该维度值作为过滤条件下钻（设置 `endpoint` / `model` / `provider` 过滤并展示该切片的趋势），并提供清除过滤的入口；面板同时给出跳到对应过滤后流量列表的链接。面板订阅 `traffic` 实时主题（`/api/usage` 前缀），录制或解析后自动刷新。
- **明确不在范围内（延后）**：**管理面访问统计**（Monitor HTTP、MCP 与 CLI 各路由的调用计数、成功率或延迟）未实现，留待后续设计；按 Token 归因（`logs.token_id`）、请求体大小分布（#106）与成本统计（#14）同样不在端点使用质量中。本面板只覆盖数据面 `/v1/*` 的客户端可见调用，不代表管理接口的访问审计。

#### 实时 `/live`

实时页是推送运行态，固定展示**最近 24 小时**：与概览共用的四格汇总读数（请求总数 / 成功率 / 成功数 / 活跃会话、平均总请求时间 / 平均 TTFT / p95 总耗时、RPM (r/m) 当前速率与窗口平均、TPM (t/m) 当前速率与总 Token / 窗口平均，RPM/TPM 附迷你趋势）、最近 20 条已录制请求流、渠道健康与在途请求数、fresh/backfill 解析队列深度、全局事件分布，以及基于当前请求流的延迟分布。时间窗口选择只在概览、流量、渠道、模型、上游、事件等报告/配置页保留，`/live` 没有窗口控件；旧链接携带的 `?window=` 会被移除并按最近 24 小时读取（请求流经 `/api/traces` 显式传 `window=24h&page=1&page_size=20`，不跟随流量报表页的今日自然日口径）。事件分布仍是全局事件收件箱摘要（`window=all`，与侧边栏角标同源），不是流量时间窗口。请求列表和队列通过 WebSocket 的 `traffic` 主题更新；渠道状态与队列还在页面可见时每 5 秒采样一次，因此长请求尚未完成录制、或解析任务刚进入运行状态时也能更新读数。离开实时页后停止采样。实时页不再重复概览的 24 小时趋势图与 Top 拆分面板，避免两页维护同一份报表；需要趋势、拆分或复查队列时前往概览。

「暂停」冻结整页实时更新：暂停后本页的读取退订实时主题、停止 5 秒采样，并保留暂停时刻的 KPI、渠道健康、队列、事件分布与请求列表读数；点「继续」会重新订阅并加载最新数据。「清空列表」只隐藏当前列表里已经显示的请求，之后新到的请求照常出现；它不删除数据、不暂停接收，也不影响指标和队列。从请求行进入详情，返回按钮回到实时页。

#### 调试台 `/playground`

浏览器内直接通过代理发送一条真实请求并查看录制结果，无需打开终端。表单支持选择协议族（OpenAI Chat Completions `/v1/chat/completions`、OpenAI Responses `/v1/responses`、Anthropic Messages `/v1/messages`）、模型（与站内其他表单一致的下拉选择组件，单选当前平台启用的全部模型，数据来自 `GET /api/model-square?scope=enabled`；默认选中首个可用模型，刷新后保留仍可用的选择，加载中或没有启用模型时给出提示）、可选 System Prompt 与 User Prompt、可选 `max_tokens`（Anthropic 缺省 1024）以及 `stream` 开关；`POST /api/playground/run` 复用现有 Monitor 登录会话鉴权（未登录 401，所有请求受 `internal/auth` 保护；任意已登录角色均可使用，会以当前登录会话真实访问上游并写入 trace/cassette），表单校验失败返回 400（协议、模型、User Prompt 必填，模型 ≤256 字符、Prompt ≤200000 字符、`max_tokens` 0–32768，请求体上限 1 MiB）。后端不新增转发代码：`internal/monitor/playground.go` 按协议族合成请求体后，通过 `proxy.Handler.ServeTrusted` 在进程内走与数据面完全相同的路由、密钥脱敏、录制与解析管线（`ServeTrusted` 仅跳过 Bearer 校验，principal 来自已登录的 Monitor 会话），因此每次调用都会落盘为普通 `.http` cassette 并产生一条 client-visible trace。响应返回 `trace_id`、`selected_upstream_id`、`duration_ms`、`ttft_ms`、`usage` 与 Secret Masking 摘要（按规则/厂商/类型聚合计数，不回显原文；本地 Responses 重试仅统计最终成功或最终失败的模型调用）；`stream=true` 时透传 SSE，并在末尾追加一帧 `event: playground.meta` 携带同一组元数据（前端从流式增量拼接文本后读取该帧，流内 `error`/`response.failed` 会显示为错误）。页面展示模型输出（非流式 Responses 只取 `message` 项，不展示 `reasoning`）、Trace 元数据、耗时/TTFT/用量与脱敏徽标，并提供「在 Trace 详情中查看」按钮跳转 `/traces/<trace_id>` 以及流量列表入口。录制失败或上游失败时错误信息在结果面板内展示，不跳转；没有生成 trace 时不显示跳转按钮。接口的 trace id 由录制 finalize 阶段生成，调试台通过 `internal/recorder/finalize_observer.go` 的上下文观察者在索引完成后取得（不额外扫描索引、不改变录制语义）。

#### 流量 `/traces`

页面标题右侧是统一的 今天 / 近 7 天 / 近 30 天 / 全部 选择：`今天` 从显示时区当天 0 点起算到当前时刻（全站唯一按自然日 0 点计算的今日窗口；其他报告页的今日仍是最近 24 小时滚动窗口，实时页请求流使用 `window=24h`），`近 7 天` / `近 30 天` 为最近 7/30 天，`全部` 无下界；请求、会话与项目三个标签页共用同一个窗口，默认与全站一致为 今天，切换窗口会回到第 1 页。窗口在服务端是可选参数，`GET /api/traces` 不带 `window` 时仍然表示全部记录（该默认值面向早于窗口控件的调用方，控制台自己总是显式传参）。会话页顶部的 token 汇总与请求页一样按 K/M/B 压缩显示。

请求、会话与项目三个标签页。

**请求**（默认）：逐请求 trace 列表，支持过滤与分页（`page_size` 上限 200，超出按 200 处理，非正数按默认 50），列表数据来自应用库索引。列表采用与其他页面一致的表格式行布局：宽容器（行容器 ≥ 860px）下七列为时间（完整时间戳与 HTTP 方法）、模型（模型名链接到模型详情、状态码与标签）、会话、速度、令牌、路由、操作；容器变窄时每行折成紧凑的堆叠阅读（首行时间与会话，随后模型与状态、标签、延迟与令牌指标、路由与操作）。有选中上游的行在路由列给出上游详情、按 provider 搜索渠道与路由页三个入口；本地 Responses entry 等没有选中上游的行只显示按 provider 搜索渠道的入口。会话列把 session id 链接到会话详情。列表与行容器都不被长预览或长会话 ID 的 min-content 撑宽（否则右侧指标与操作会被卡片裁掉）。列表超过 200 行时启用窗口化渲染（滚动容器最高 70vh、表头吸顶），默认 50 条一页仍按原分页规则展示。失败行保留淡红底色与红色状态码；失败分组与上游 child exchange 展开为其后的缩进子行。分页器带页码输入与总数（314k traces / 50 条一页时可直接跳到第 6,000 页），不再是只能前后翻。
- 识别到客户端 harness 的行在标签组里（endpoint / stream 等标签之前）显示一枚可点击的 harness 标签（显示名 + 版本，如 `Claude Code 2.0.14`；上游 child exchange 不显示）。点击标签把当前流量页按该 harness 过滤（写入 `harness` 查询参数并回到第 1 页）；悬停给出 canonical id、类型、置信度与能力/SDK 标签。列表字段与过滤语义见 [客户端 Harness 识别](./HARNESS_DETECTION.md)。
- 每行的标签组里（endpoint / stream 等标签之后）还有一枚审计标签：数值是该 trace 已落库的审计事件总数（`credential_mask_audits` 的替换事件加 `trace_findings` 的发现项）。含身份证、手机号或敏感 Key 时标签为红色，只有拒答、工具错误等其它发现项时为黄色，没有任何审计事件时整枚标签不显示；悬停给出身份证/手机号、敏感 Key、其它发现、脱敏事件与发现项的分项。计数来自 `GET /api/traces` 的 `audit` 字段，每个来源对整个列表页各做一次分组查询，不逐条读 cassette。
- 整行下面（表格的第二行）显示该 trace 的第一条 user 消息（前 80 个字符，超出以 `…` 截断；system 提示不参与），由服务端从 cassette 的请求段读出后随列表的 `request_preview` 返回。请求体超过 4 MiB、读不到用户消息或 cassette 不可读时，该行不显示预览。预览读取有硬预算：每次响应最多 8 个并发 reader、进程级同时最多 8 个预览缓冲区（每个上限 4 MiB）；2 秒预算到点后不再等待，尚未返回的行直接留空预览，正在读的请求随 context 取消，因此一条慢 cassette 不会拖住整个列表响应。
- 速度列是总耗时、TTFT、prefill 速率与生成速率的四枚指标 chip；令牌列是输入、输出、总量、缓存 token 与缓存命中率的五枚 chip。chip 可见部分只有图标与按宽度换算后的数值，人类标签与未格式化原值放在 `title` 悬停提示里（如 `total duration · 1,200 ms`、`prefill speed · 112,055 tok/s`、`cache hit rate · 46.16% (96,055 / 208,110)`）。失败分组行改为显示合并/平均耗时与成员求和的 token。
- 每行操作为：进入会话（会话列链接与图标按钮）、从会话列表进入时直达 `timeline` / `raw`、打开 trace（失败行透传 `focus=failure`，会话列表还带 `from_session` 回链）以及下载 cassette。
- 会话详情 → Traces 的请求列表把同一会话、同一状态码的两条及以上失败请求折叠成一枚可展开的分组行（显示失败数、时间范围、合并/平均耗时与求和 token；展开后成员按原顺序缩进显示并保留各自的 timeline / raw / 打开 trace 操作）；`fromView=routing` 的路由视图不展开上游 child exchange 行。
- 过滤表单由搜索框 `q`（Apply / Enter 提交）与五个 API 驱动的多选下拉组成：**渠道** `channel`、**模型** `model`、**提供方** `provider`、**Harness** `harness`、**解析状态** `observation`。下拉选项来自 `GET /api/traces/filter-options?window=...`，只包含当前时间窗口内 client-visible 流量中出现过的值并带计数，支持在弹层内搜索、多选与逐值清除；渠道显示渠道配置名（缺失配置回退渠道 ID），harness 显示窗口内最近的捕获显示名（缺失回退 canonical id），解析状态按出现次数列出。多选即时写入 URL 为重复参数（`?model=a&model=b`；后端也接受逗号分隔），任一筛选变更即回到第 1 页。已应用的过滤条件在表格上方显示为可逐个移除的 chip（移除某个值只去掉该值，保留同筛选的其余值；移除后回到第 1 页），清除全部过滤保留时间窗口。所有过滤、分页与窗口都写入 URL，可收藏、改写或深链。
- harness 过滤项 `harness` 按 canonical id 精确匹配且大小写不敏感（例如 `claude-code`、`codex-cli`），支持多值 OR；候选来自当前窗口的 `filter-options` 下拉，不再是硬编码 `KNOWN_HARNESS_IDS` 的自由文本输入。
- 过滤语义：`channel` 匹配 `logs.channel_id`（兼容旧行时同时匹配 `selected_upstream_id` 等于该值或 `<channel>:` 前缀），`model`、`provider`、`harness` 均为大小写不敏感**精确匹配**、多值 OR（`model` 不再是子串匹配，自由文本检索统一用 `q`）；`observation` 接受 `unparsed` / `parsed` / `failed` / `queued` / `running` / `unsupported`，多值 OR；`endpoint` 与 `upstream` 仍为单值子串匹配，过滤值里的 `%`、`_` 与反斜杠按字面量处理；`q` 保持跨 session/trace/model/provider/upstream/endpoint/url 的子串搜索。同一 facet 内多值 OR、不同 facet 之间 AND；统计、trace id 导出与会话列表共用同一套过滤器，计数必须与列表一致。
- 筛选选项接口 `GET /api/traces/filter-options?window=...`（任意已登录角色可读，GET only）返回 `{window, channels, models, providers, harnesses, observations}`，每项为 `{value,label,count}`，数组非 null。它只统计当前窗口内的 client-visible 行（排除本地 Responses 内部 `exchange_kind=model` 子调用）；`window` 省略时与 `GET /api/traces` 一样表示全部（响应 `window` 为 `all`）；渠道 label 取 `channel_configs.name`（缺失回退 ID），harness label 取窗口内最近的非空 `client_harness_name`（缺失回退 canonical id），解析状态按 `unparsed` → `parsed` → `failed` → `queued` → `running` → `unsupported` 固定顺序仅返回计数 > 0 的状态。解析状态 facet 在有限窗口按 `trace_observations`/`parse_jobs` 的 `(status, updated_at)` 索引先取窗口内更新过的记录再与窗口日志相交，并把 `unparsed` 合并到同一查询；`全部` 窗口用精确反连接去重，避免对每条窗口日志随机回查两张大表。该读属于 `traffic` 实时主题：切换窗口会重新读取，录制新请求时随笔刷新。分页器已改成无外框的导航条（首/上一页、页码输入与总数、下一页/末页），不再使用带浏览器默认边框的 `fieldset`。
- `status` 过滤只识别 `success`、`error` 与 `failed`（`failed` 是 `error` 的同义值，大小写不敏感；session 列表用的是同一套取值），其它取值不参与过滤、也不报错。trace 级别的 `error`/`failed` 还包含「HTTP 已返回 2xx、但记录里带 `error_text`」的 trace（例如流式响应中途断掉），而 session 列表的 `failed` 按状态码统计（与页面展示的 `success_request`/`failed_request` 同源），两者口径不同是刻意的。

**会话**：按 session 聚合最近 50 个会话，与请求列表共用同一套表格式行布局：宽容器下五列（会话、请求、健康度、令牌、操作）。会话列以最近模型为主标题、session id 为可点击进入会话详情的副行，并保留来源、项目与渠道标签及最后活跃时间；请求列给出请求数与流式请求数；健康度列给出成功率（有失败请求时为红色）与平均 TTFT；令牌列给出总 token（K/M/B 压缩、悬停原值）与总耗时；操作列提供进入会话详情的按钮。窄容器下每行折成三行网格（身份占满一行，请求/健康度、令牌/操作各占一行）。顶部统计与「本页范围」提示仍只覆盖当前这一页的 50 条会话（分页器带页码输入与总数，23,960 个会话 / 480 页可直接跳页），不是全库聚合；项目过滤 chip 保留在面板标题下方。超过 200 行的页同样启用窗口化渲染。

- 过滤表单与请求页统一：搜索框 `q` 加渠道 / 模型 / 提供方 / Harness / 解析状态五个 API 驱动的多选下拉，选项与请求页共用当前窗口的 `filter-options`；多选写 URL 重复参数并即时生效、回到第 1 页，已应用条件显示为可逐个移除的 chip（`q` 与各多选值分别成 chip），项目过滤 chip 单独保留并可在恢复后继续按项目筛选；过滤仍写入 URL。
- 过滤语义：`channel`、`model`、`provider`、`harness`、`observation` 与请求页同义（大小写不敏感精确匹配、多值 OR）；`model` 与搜索框 `q` 匹配会话中**任一**请求（因此一个「先 `gpt-alpha`、后 `claude-beta`」的会话按 `gpt-alpha` 也能查到）；`status` 是**会话级**判断——`success` 表示该会话没有任何失败请求（非 2xx），`failed` / `error` 表示至少有一个，与列表展示的 `success_request` / `failed_request` 计数同源。
- `database.use_session_summary_read`（`TRAJECTA_DATABASE_USE_SESSION_SUMMARY_READ`）打开后，会话列表与项目列表的聚合改由派生读模型 `session_summaries` 提供（项目列表在关闭开关或 summary 为空时仍回退 `logs` 聚合）；该模型只保存会话的最后一个模型、provider 列表与请求计数，因此无法表达「任一请求命中」的 `model` / `q` 以及任何多值 facet（`channel` / `model` / `provider` / `harness` / `observation`）与单值 `model` / `harness` / `observation` 过滤，这些会话过滤始终走日志路径。两个读路径对同一过滤条件必须给出相同结果，门禁 `TestSessionFiltersAgreeAcrossReadPaths` 与 `TestListProjectsReadPathsAgree` 会同时跑两条路径并逐项比对。 代码默认关闭，仓库自带 `config/config.yaml` 已显式打开（参考部署已核对两条读路径一致）；未完成 `session_summaries` 回填的部署应先核对再打开，方法见 [PostgreSQL 运维](./POSTGRES_OPERATIONS.md)。

session ID 的抽取顺序为：

1. `Session-Id` / `Session_id`
2. `X-Claude-Code-Session-Id`
3. `X-Codex-Turn-Metadata` 中的 `session_id`
4. `X-Codex-Window-Id` 的前缀

适合分析 Codex、Claude Code 等 agent 在一轮任务中多次模型调用的整体行为。

**项目**：按客户端**声明**的工作目录聚合会话，回答「某个项目下有多少会话」。项目不是从工具调用路径推断出来的，只认请求 prompt 里的固定声明：DeepSeek Harness 运行时上下文的 `<system-reminder>` 块（`Current working directory: "…"`）、Claude Code 的 `<env>` 块（`Primary working directory:` / 旧版 `Working directory:`）、Codex 的 `<environment_context>`（`<cwd>`，多根工作区回退到 `<workspace_roots><root>`）。同一请求里出现多条声明时取最后一条（这些 harness 的语义是后者覆盖前者），历史里既没有容器标签也没有绝对路径的一律不计。

- 归属规则：会话的项目取该会话**最早一条带声明**的 trace（按 `recorded_at`，与解析完成顺序无关），因此中途 `cd` 或 compaction 把早期声明摘掉都不会改变主项目；`latest_root` 与 `switch_count` 记录之后的变更。没有声明的会话（纯 SDK 流量、未识别的 harness 格式）不属于任何项目。
- 页面顶部给出归属覆盖率（窗口内已归属会话 / 窗口内会话总数），没有声明的会话不会被算成 0。窗口判定与会话页一致（会话在窗口内至少有一条请求即计入；项目页的 `today` 同样从显示时区当天 0 点起算），每行的请求数与 token 覆盖该会话的整段历史，因此与点进去看到的会话行同源；聚合在 `database.use_session_summary_read` 开启且 `session_summaries` 有数据时走该派生读模型（与日志路径同口径），关闭或尚未回填时回退 `logs`，页面不依赖 summary 是否回填才能渲染。行内显示声明来源，点击一行跳到会话标签页并按该项目过滤（`?tab=sessions&project=<root_key>`），会话行的标签组里也会显示所属项目。
- **合并**：同一仓库在容器、宿主机、worktree 里是不同字符串，会显示成多个项目。管理员可以对一行点「合并」并选择目标项目，服务端写入一条 `project_aliases`（读时生效）：该路径下的会话从此计入目标项目，历史事实与派生行都不改写，随时可「解除合并」。目标项目下拉只在打开合并对话框时请求未过滤的项目列表并在加载时禁用选择，不会在页面加载时预取全部历史。过滤目标项目时，用规范路径或用被合并的任一路径都会列出整组会话。合并会在项目列表里以「N 条路径」标注。
- **识别健康**：项目页底部单独统计「明确声明并识别」与「看到了声明块却没解析出可用路径」的请求数，并按拒收原因（占位符、相对路径、系统目录、`~/`、声明块无可读值）与客户端 harness 分组，附最近 20 条未识别请求的入口。后者突然变多通常意味着某个 harness 改了提示词格式——这是格式漂移的早期告警。
- 端点：`GET /api/projects?window=&page=&page_size=&q=`（默认窗口为「全部」）、`GET /api/projects/detection?window=`、`GET|POST /api/project-aliases`、`DELETE /api/project-aliases?alias_key=`（管理员）；会话列表 `GET /api/sessions?project=<root_key>` 在两条读路径上语义一致；trace 详情与会话详情分别返回 trace 级声明与会话回滚（会话侧返回合并后的规范路径）。历史数据由后台的**连续回填**补齐（见下文「分析队列」）：页头的「回填历史」按钮只做一件事——清空游标，让后台从最新的 trace 重新走一遍；进度、限速与暂停都在 系统 → 分析队列。`POST /api/projects/backfill`（管理员，`{window,limit}`）仍保留给脚本使用，它是一次性排队，不受游标约束。没有声明的 trace 不会留下行，因此任何形式的重复调用都会重新解析它们。

##### trace 详情：轨迹与统计

trace 详情页有四个主标签：会话（Conversation）/ 时间线（Timeline）/ 用量（Usage）/ 原始数据（Raw data）。旧地址继续可用：`?tab=tools`、`?tab=resources`、`?tab=audit` 打开会话页里对应的折叠区；`?tab=timeline`、`?tab=trajectory`、`?tab=stats` 落到时间线的记录事件 / 轨迹 / 统计子视图；`?tab=request`、`?tab=performance` 落到用量；`?tab=protocol` 与 `?tab=raw` 分别是原始数据的协议树与请求/响应正文子视图；`?tab=request&focus=timeline*`（旧会话失败上下文的链接）落到时间线的记录事件。轨迹与统计都以 **trace 所属会话** 为范围，窗口以当前 trace 为终点（打开第 400 步看到的是通向第 400 步的那一段），每页 100 步（单次窗口上限 500 步，翻页不受此限）；没有 `session_id` 的孤立 trace 退化为它自己的单步视图。

详情页的子资源按需懒加载：会话（以及它里面的审计折叠区）读 Observation 的扁平节点，协议子视图读 `request_tree` / `response_tree`，原始数据的正文子视图（以及没有解析结果的会话回退）才读 `/raw`；用量读详情响应里自带的 `performance`，不再单独请求 `/performance`。`GET /api/traces/{id}/observation` 支持 `view=flat|nodes|trees` 与 `compact=1`；`view` 只返回该标签需要的一半，`compact` 去掉扁平节点上与子节点重复的父文本和大文本节点的 `raw`（完整内容仍保留在子节点及树视图中），默认调用仍返回完整形状。trace 读取路径没有按文件大小拒绝或切换摘要的分支，超过任意大小的 cassette 使用与普通 trace 相同的响应形状，服务端按区段读取并分块写出。

窗口可以 **双向翻页**：顶部「加载更早的步骤 / 加载更新的步骤」按 trace id 作游标（不是偏移量），所以翻页期间新录进来的会话不会让行重复或跳过。翻页是把相邻窗口拼接到同一张表/账本上并重新编号：轮次序号会随历史加载而变化，因此界面上每轮同时标出它的绝对步号区间（如 `#114–#212`），而「展开/折叠」与搜索匹配按轮次的稳定身份（该轮第一步的 trace id）保存，不会因为重新编号而丢失。两端都加载完时，合计行才给出整段会话的轮数。

轨迹页顶部是一条 **时间线**，三条泳道对应一步的三段事实：**输入**（请求开始的时刻，代理只看到这一点，因此是没有时长的标记）、**模型**（上游交换，内部有一条首字节分界线）、**工具**（本次响应结束到下一次请求开始的客户端间隙，可能包含工具执行与下一轮请求组装，**不是工具内部耗时**）。轮次起点画成竖线，当前 trace 的步有描边。

三条泳道下方是与时间线共用横轴的 **Context Token 曲线**：每个点落在该步输入标记的时刻，纵轴是该步的提示词大小（`usage.context`）；没有上报 context 的步骤不画点（累计值仍按表格口径把缺失当 0）；`started_at` 不可解析的步骤不落点，但仍按表格口径计入其后可解析点的本轮累计。「上下文口径」切换与统计表一致——**最新**是每步自己的提示词大小；**累计**是同一轮内截至当前步的各步 `usage.context` 之和、下一轮重新开始。只要该轮最后一个有 context 的步骤时间可解析，曲线最后一点就分别等于表格该轮的最新/累计值，各轮累计相加等于统计表的窗口合计；若本轮最后（或唯一）一个有 context 的步骤时间不可解析，该步不落点，曲线最后点会低于表格本轮值，整轮可能没有点。曲线右上角是选中口径下所有点的峰值（累计口径下为单轮累计最大值，不是窗口合计；窗口合计见统计表）。曲线与时间线共享刻度、缩放、平移和选区：悬停任一步的泳道段会在提示框里同时给出该步的最新/截至该步累计上下文，点曲线上的圆点与点时间线 span 一样选中该步。

时间线有四种刻度，由「时长」与「实际时间」两个开关组合而成：

| 时长 | 实际时间 | 模式 | 横轴 | 块宽 |
|---|---|---|---|---|
| 关 | 关 | 序列（默认） | 步骤序号，忽略时间 | 等宽 |
| 关 | 开 | 时间·等宽 | 真实时间 | 一个点 |
| 开 | 关 | 真实时长 | 真实时间，去掉轮次之间的空闲 | 真实时长 |
| 开 | 开 | 实际时间线 | 真实时间（保留空闲） | 真实时长 |

交互：**单击**一个 span 或曲线圆点会选中落点的那一步（不是拖动的单击），下方的轨迹立刻筛选为仅保留选中的步骤，并高亮该步的步骤/助手/工具行、滚动到第一条选中行；**拖动**选出一段区间，下方的轨迹只保留选中的步骤，选中的每一行都高亮并滚动到第一条，标题旁出现「时间选区 · N 步」可一键清除；**滚轮**以光标为中心缩放（最小到整段的 2%）；**右键拖动**平移；**双击**或 **Esc** 清除选区，双击空白处同时复位缩放；悬停 300 毫秒显示该段的名称、起止时刻与总时长（模型泳道另有首 token，所有泳道另给出该步上下文，工具泳道并注明它是客户端间隙而非工具执行耗时）。轨迹搜索与时间线联动：命中的步骤在时间线上高亮、其余淡出，因此「某个工具在哪段时间被调用」可以直接看出来。两个开关的状态记在本地存储里，跨页面保持。时间线是这张图的「预览」，正文仍是下面的轨迹列表，因此屏幕阅读器读到的是列表而不是图的几何。

同一套读模型也用在该 **会话详情页**：页头下是 时间线 / 用量 / 追踪 三个主标签（默认 时间线），子视图由 `?view=` 记录：旧 轨迹 / 统计 收进时间线，旧 性能 / 分析 收进用量，旧 审计 收进追踪；旧书签里的 `?tab=stats` 等值仍按原样落到对应的主标签与子视图。ATIF 导出预览收进时间线 → 轨迹 子视图底部的「ATIF 会话轨迹」折叠块（读取失败时自动展开），导出按钮仍在页头。这个预览会重新解析整个会话的 cassette（生产上 514 请求的会话约 24 秒、2.4 MB），因此**只在展开时读取**，不随页面打开而付这笔开销。

**项目归属**在会话详情页与 trace 详情页上显示为一枚可点击的标签（项目目录的最后一段，悬停给出完整路径、来源与「已切换目录」），点击跳到该项目筛选后的会话列表。归属来自客户端在提示词里声明的目录；没有声明的会话没有标签。

- **统计**：轮次行是合计，点开是每一步；列为 轮次/步骤 · 触发 · 执行内容 · 上下文 · 输出 · 缓存命中 · 首 token · 模型用时 · 输出速度 · 工具用时 · 总用时。总用时是四段条（浅色首 token、主色生成、橙色工具等待、灰色其余），条长按平方根刻度，步只在同一轮内比较、轮只在窗口内比较。「上下文口径」在最新（该轮最后一步的提示词大小）与累计（该轮各步之和）之间切换；「显示合计行」给出窗口合计。轨迹时间线的 Context Token 曲线与此同一口径。
- **轨迹**：同一份数据按事实顺序铺开——轮次、步骤、助手回答、工具调用与其结果，支持搜索（命中项连同所属轮次/步骤一起保留）、按轮次折叠与当前 trace 高亮。时间线单击/选区选中的步骤会筛选并高亮账本中对应的步骤/助手/工具行，并滚动到第一条选中行；被折叠的轮次仍会露出选中的行。点任一步骤跳到那条 trace 的同一标签页。

数据边界（这是本页最关键的一条）：**不新增任何表或列，也不缓存到数据库**。轨迹/统计页首屏只请求 `section=numbers`，用 `logs` 索引的汇总数字和窗口范围先渲染页面；点击「加载内容」后才会请求 `section=content`，从 cassette 解析轮次、步骤与工具内容，内容段的派生结果才写进可随时删除的 `{{output_dir}}/session-steps-cache/`（复用会话轨迹缓存的有界磁盘缓存，512 条 / 512 MiB）。内容段每次构建有 4 秒 cassette 预算与 4 个并发读取，超预算的步骤只显示数字并标「N 步未解析」，不会拖住页面。

口径与推断：

- 上下文 = 未缓存输入 + 缓存读 + 缓存写，三者不重叠。OpenAI 族的 `prompt_tokens` 已包含命中缓存的部分，读取时会减去；Anthropic 的 `input_tokens` 本就不含缓存桶，直接相加。缓存命中率是 token 加权，不是各步比例的平均。
- 首 token 是「请求发出到响应首字节」；非流式请求没有独立首字节（实测 TTFT 约等于总耗时），此时该列显示 `—`，输出速度改用总耗时计算。
- trace 详情页头部读的是 cassette prelude；`trace.minimal_cassette` 会把 prelude 里的耗时与 usage 清零，所以缺失的字段由 `logs` 索引补齐（cassette 自带的非零值不会被覆盖）。这样头部与「统计」页对同一次交换给出相同的耗时。
- 工具用时（也是时间线的工具泳道）是「本次响应结束到下一次请求开始」的客户端间隙。代理看不到工具本身的执行，这段间隙包含客户端工具执行、并行调度与下一轮请求组装，界面上按这个口径说明，不应当读作工具内部耗时。
- 轮次与步骤由客户端请求序列推断：上一次响应没有工具调用则下一请求开启新一轮；有工具调用时，请求里带回工具结果则仍在同一轮，改用新的用户消息则是插话（新轮）。推断结果在标题处标「推断」；字节完全相同的重复请求标「重试」。缓存压缩、审批、上下文注入来源属 agent 内部事件，代理不可见，因此不展示。

端点：`GET /api/traces/{id}/session-steps`（窗口以该 trace 为终点，会话由此 trace 解析）与 `GET /api/sessions/{id}/steps`（窗口以会话最新一步为终点）。可选参数 `section`（`numbers` 或缺省：只读 `logs` 索引，不读 cassette、也不读写派生缓存；`content`：读 cassette 返回轮次、预览和工具明细，行为与两段式之前相同）、`limit`（默认 100，上限 500）、`before` / `after`（两个方向的翻页游标，取相邻步骤的 trace id）、`budget_ms`（cassette 预算，默认 4000，上限 10000）。`section=numbers` 的响应 `window.content_deferred=true`、`window.content_pending=window.returned`、`turns` 为空、`totals.turns=null`，并带 `content_pending` warning；`section=content` 才返回轮次与内容。Monitor 的轨迹/统计页首屏先请求 `section=numbers`，显示索引汇总数字和步骤范围；用户点击「加载内容」后才请求 `section=content` 渲染轮次、步骤和工具内容，加载失败时保留数字段并提供局部重试，加载成功后的翻页继续使用 content。非法 `section` 返回 400。游标优先于焦点：带 `before` 时窗口结束在该 trace 之前，带 `after` 时从该 trace 之后开始。响应里的 `totals` 覆盖整段会话，`turns` 只覆盖窗口，`window.has_before` / `has_after` 说明两侧是否还有步骤。

协议子视图也复用同一份交换事实：页头下方多了一条读数带（上下文 / 输出 / 缓存命中 / 推理 token / 首 token / 模型用时 / 输出速度），数值来自解析出的响应体（含缓存写入与推理 token，索引行没有这两项）并用索引行补齐 minimal cassette 丢掉的耗时；缓存命中按同一套 provider 口径归一化（OpenAI 族的输入已含缓存读，会先减去），所以协议子视图与统计页对同一次交换给出相同结论。

##### 手动导出会话轨迹

会话详情页页头只保留一个主操作 `导出轨迹 (ATIF)`（默认，带上限）；`完整导出 (NDJSON 流)`（完整会话，流式）、`刷新分析` 与 `返回会话` 收进旁边的「操作」更多菜单。两种导出都从该会话的客户端可见 cassette 重建轨迹并下载文件，不会调用模型、修改 cassette 或自动提交分析任务。

- 格式固定为 **ATIF-v1.8**；默认响应是单个 trajectory 对象的 JSONL（一行，以换行结束），可拼接成多会话数据集。
- 默认只重建最早的 500 条 trace（`trajectoryTraceCap`），以便默认视图在慢盘上仍有界；响应 `extra` 增加 `trace_count`（会话总 trace 数）、`included_traces`（本次导出条数）、`truncated`（是否被截断）与 `trace_cap`。被截断时页面提示"默认只导出最早的 N / M 条 trace"，并引导使用完整导出。
- `?full=1` 取消上限，导出完整会话（仍是单对象 JSON）。
- `?stream=1` 使用 NDJSON 流式导出，每行一个 JSON 对象并逐条 flush，不在服务端累积整个会话：第一行 `type=header`（`schema_version`、`session_id`、`agent`、`trace_count`、`included_traces`、`truncated`、`trace_cap`）；随后每个 trace 一行 `type=trace`（`trace_id`、`steps`、`results`、`warnings`、可选的 `error`），其中 `results` 是晚到、需要回挂到更早步骤的工具结果，带 `step_id`；从未收到结果的工具调用最后以 `type=missing_tool_result` 行报告；最后一行 `type=final`（`final_metrics` 与会话级 `extra`）。`?stream=1&full=1` 流式导出完整会话。服务端每读完一条 cassette 就 flush，请求 context 取消（客户端断开）时立即停止后续读取。
- 默认（带上限）导出的结果缓存到 `<trace.output_dir>/trajectory-cache/`，键为 `(session_id, last_trace_id, trace_count, limit)`，因此重看同一会话无需重建。会话只会追加 trace，且已写入的索引行不可变，所以只要轨迹会变，键就必然变化：命中即证明是同一条 trace 序列，无需失效逻辑。条目以临时文件加 rename 原子写入，最多保留 512 个条目 / 512 MiB，超出按写入时间淘汰；`?full=1` 与 `?stream=1` 不读写该缓存。容量上限只影响命中率，未命中一律回落到重建。
- 当前语义重建支持 Codex 使用的 OpenAI Responses generation（`/responses`、`/v1/responses`）及 SSE。其他 endpoint（包括 compact）保留源 trace 引用，并报告 `unsupported_endpoint`；不伪装成已解析的对话。
- 请求按 `recorded_at` 与 trace ID 排序，输出按 Responses `output_index` 排序。会话归组依据保存在 `extra.session_source`，无法从 HTTP 证明全部事件的因果关系或任务已完成。
- 相邻请求的历史上下文按有序重叠合并，不全局删除相同文本。`previous_response_id` 请求按增量输入处理。工具结果按调用 ID 回挂到发起调用的步骤。
- 每个录制响应合并为一个 agent 步骤，而不是每个 SSE 事件一个步骤。多模态内容保留文本与占位引用，不生成外部附件；未知内容报告警告。reasoning summary 放在 `extra.reasoning_summary`，加密内容仅标记为已省略，不当作完整可读思维链。
- 每步携带 `trace_id`、origin 与归一化 item 路径（流式输出先重建）。标准 `metrics` 每个响应记录一次 token 计数，`final_metrics` 汇总；不重复导出逐项 usage attribution、原生 item 或请求配置。内部 model child exchanges 不重复计入这份客户端视角导出；仅历史恢复的内容不推测 usage。
- `extra.warnings` 报告文件缺失、无法解析、上下文不连续、缺失或孤立工具结果、流式中断等问题，下载完成后页面显示警告数量。`completion=unknown` 不将 HTTP 成功解释为任务成功。
- 导出以一次查询得到的请求集合为快照，生成期间新增请求不进入本次文件。默认与 `?full=1` 仍在服务端组装完整响应；极大会话应使用 `?stream=1`。

接口为 `GET /api/sessions/:sessionID/trajectory`，可选参数 `full` 与 `stream`（`1`/`true`/`yes`/`on` 视为真），使用现有 Monitor JWT 登录鉴权，返回 `application/x-ndjson` 和附件下载头；默认文件名 `session-<id>.atif.jsonl`，流式为 `session-<id>.atif.ndjson`。无请求的会话返回 404。导出不依赖异步 Observation 是否已生成，而是从 V2/V3 cassette 重建。

#### 事件 `/events`

Trajecta 自身的事件收件箱：

- 来源：代码当前发出 `parser`、`analyzer`、`router`、`upstream`、`secretmask`、`rates`；UI 的来源过滤下拉额外提供 `proxy`、`recorder`、`monitor`、`store`、`auth`、`mcp`，即过滤项比实际发出的来源更宽（`rates` 已发出但下拉里暂无选项）。
- 类别：`parse_failure`、`analysis_failure`、`analysis_job_failure`、`routing_failure`、`transport_error`、`credential_masked`、`rate_breach`。
- 状态：`unread`、`read`、`resolved`、`ignored`。
- 级别过滤提供 `critical`、`error`、`warning`、`info`。

支持按状态、级别、来源过滤和搜索 fingerprint / trace / model / 消息；状态过滤里的「全部」是独立取值（`status=all`）而不是「未指定」，因为事件页默认落在未读，只有选择「全部」才能看到此前标为已读、已解决或已忽略的事件。支持单条标记已读、解决、忽略，以及「全部标为已读」——后者只把未读事件转为已读，`status=all` 不会把已解决事件改回已读。重复事件按 fingerprint 合并。导航上的未读角标由 `GET /api/events/summary` 与 SSE `GET /api/events/stream` 驱动。页面顶部四张汇总卡中「未读」只统计 `status='unread'`，「严重 / 错误 / 警告」按当前窗口内全部事件统计（已读、已解决、已忽略的事件同样计入），与总数和来源/类别分布的口径一致。

`credential_masked`（`source: secretmask`）是代理把请求里的凭据、身份证号或手机号换成保形假值后发出的通知，每条规则一条，重复命中累加次数。**事件本身不含凭据字节**，只带 `rule`、`vendor`、`kind`、长度、偏移和 `trace_id`；真值与上游实际收到的假值从 `GET /api/secret-masks` 取（见 [凭据遮蔽](./SECRET_MASKING.md)），事件详情面板会就地列出该规则的替换对（原始值与替换值各一行、完整打印，并带偏移、长度、置信度与落盘形态），因此不必离开事件页去确认；详情里的「追踪」链接指向该 trace 会话页的审计折叠区（`?tab=audit`）而不是默认的协议子视图，因为替换对属于审计面。其他事件保持默认落点。

`credential_masked` 的读/解决/忽略按 **occurrence** 生效：状态以 `(trace_id, rule)` 存在 `credential_mask_event_states`，没有行就是未读。事件行仍按规则一行，只缓存最近一次 occurrence 的状态，供全局列表和未读角标使用；对某条 trace 的操作只写该 trace 的状态，不会影响其他会话/trace 中同一规则的事件。全局列表上的操作默认作用于最近一次 occurrence；从 trace 搜索进入时作用于命中的那条 trace。trace 侧「全部标为已读」也只清该 trace 的未读 occurrence。

事件 API 的 trace 范围统一用 **query 参数**，与 `GET /api/secret-masks?trace_id=` 保持一致；事件 id 仍是路径资源：

- `GET /api/events?trace_id=<trace>`：该 trace 的事件（credential 事件会被投影成该 trace 的 occurrence，状态/时间/详情来自该 occurrence）。
- `GET /api/events/<eventID>?trace_id=<trace>`：该事件在该 trace 上的详情。
- `POST /api/events/<eventID>/read|resolve|ignore?trace_id=<trace>`：只改该 occurrence 的状态。

`trace_id` 必须是完整 UUID；`q` 仍支持 UUID 前缀用于发现，前缀命中多条 trace 时按规则取最近一条。`credential_masked` 的「忽略」在 UI 中显示为「忽略本次」，只作用于当前 `(trace, rule)` occurrence；同一规则在另一条 trace 的 occurrence 默认仍是未读，同一 trace 内新增的值仍属于同一 occurrence，保持已处理状态。其他来源的忽略仍是规则级永久静音。升级到本版本时，服务启动会先一次性把历史上被忽略的 `credential_masked` 事件改回未读，再把旧的规则级 `read`/`resolved`/`ignored` 状态迁到该规则**最近一次** occurrence（`app_settings` 记录两次修复已执行；更早的 occurrence 没有旧状态可继承，按未读处理；重启不会重复撤销之后的人工忽略）。

这条通知与审计行在同一事务里写入：录制收尾在 cassette 索引事务里同时写入 `logs` 行与 `credential_mask_audit_pending` 待办行，随后配置了消息后端时发布 `mask.audit` 事件，`serve` 的 `mask-audit-writers` 消费组解密并调用 `ApplyCredentialMaskAuditRecords` 一次写入待办删除、审计行与通知；发布失败或没有事件总线时回退录制进程内的遮蔽审计旁路队列，不会占用 LLM 转发或 cassette finalize。提交后立即通过 `events` 主题推送。`serve` 另起待办 worker（2 秒间隔、每批 64 行）扫描待办账本：即使 `mask.audit` 事件在队列层丢失、过期或达到 `MaxDeliver`，审计行与通知也会被补写，失败按 2 秒到 5 分钟指数退避重试且不丢待办行；重复结算会跳过已存在的终表行，不重复累加 `occurrence_count`。`serve` 启动时只运行一次凭据事件对账，为已有审计行补缺失的事件（只插入、不累加、不覆盖状态），不再每 5 分钟重扫；升级或异常退出留下的历史缺口会在启动后（或打开事件页/页面保持连接时）出现。细节见 [异步消息与任务队列](./NATS_QUEUE.md) 与 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md)。

#### 质量 `/audit`

五个标签页：问题、安全、请求链路、分析、XIR 结构。安全标签页内用分段控件切换遮蔽映射与抑制名单，切换会把地址栏更新为对应的 `?tab=mappings` / `?tab=suppressions`，刷新或分享链接仍停在当前半边；分析标签页同时显示分析任务与数据健康。旧的 `?tab=findings`、`?tab=mappings`、`?tab=suppressions`、`?tab=health` 仍分别映射到问题、安全中的对应半边和分析。带 `?response_id=` 或 `?request_audit_id=` 的深链直接打开「请求链路」，否则默认「问题」。

**发现项**（`GET /api/findings`）：按类别和级别（`critical`、`high`、`medium`、`low`）过滤，25 条/页；服务端返回过滤后的 `total` 并用 `page`/`limit` 分页，页码输入可直接跳转；每条发现项给出可读的定位（`$.input[4] · #5`）并直接跳到对应 trace 会话中的那一步（`?node=`），另有入口进入该 trace 的审计折叠区与协议子视图（`?tab=audit` / `?tab=protocol`）。`severity` 与 `category` 都是大小写不敏感的整值匹配，`all` 表示不过滤（与事件列表 `GET /api/events` 的 `severity`/`category`/`status` 同一套规则）；未识别的取值按字面量匹配、返回空列表，不会退化成"不过滤"。列表的「发现项」列只渲染标题，不再展开描述段落；描述通过该单元格的 `title` 悬浮提示展示。`GET /api/findings`、trace findings 与概览高风险列表的 finding 视图在英文 `title`/`description` 之外附带可选的 `title_zh`/`description_zh`：内置检测器（凭据、个人数据、危险命令、提供方安全、工具错误与全部 contentguard 规则）按当前页面语言切换中英文标题/描述，contentguard 的动态后缀（解码规则、地址类别、香农熵、命中次数、建议动作）一并翻译；旧数据在读取时按标题/描述模式翻译，未知的自定义 finding 没有翻译时回退英文。trace 详情审计卡片同样按当前语言显示标题与描述。

**遮蔽映射**（`GET /api/secret-mappings`）：列出全局 bbolt 映射文件 `secret_mask_mappings.db` 里的真值与假值对。它不是某条 trace 的审计记录：所有请求、所有会话共用一张表，因此即使产生误报的 trace 已被清理，映射仍然可见。页面按 `q` 过滤真值或假值、25 条/页、新值在前，顶部显示文件路径、大小、总行数、加密/明文/不可读行数；每行打印完整真值与假值、长度、插入序号与加密状态。`DELETE /api/secret-mappings/{seq}` 会同时删除 bbolt 行和运行中 Vault 的内存映射，因此不需要重启（命令行 `trajecta db secret-mapping delete` 仍要求先停 serve）。删除不是抑制规则：同一条规则再次命中同一个真值时，代理仍会重新渲染并记录一条新映射；要阻止再次替换，请用行内的「抑制」把该值加入抑制名单（全部规则）。映射文件未启用（`secret_masking.enabled` 或 `secret_masking.mapping_store.enabled` 为 false）时页面给出配置提示。

**抑制名单**（`GET` / `POST /api/secret-suppressions`，`DELETE /api/secret-suppressions/{id}`）：记录被判定为误报的 `(规则, 真值)` 对。规则留空表示全部规则；匹配是对完整真值的精确匹配，不做子串或模糊匹配。命中抑制项的 finding 不会生成假值、映射、`secret.masked` 事件或 `credential_mask_audits` 行；移除抑制后，下一次命中恢复替换。页面顶部可新增（规则输入带全部可屏蔽规则的下拉建议，排除只上报的 `access.*`）、搜索规则/真值/备注、分页与移除；每行保留规则、真值、备注、创建时间与序号，便于后续据此调整识别算法。已存在的映射与历史审计行不受新增抑制影响：抑制只作用于后续请求。

**请求链路**：输入 `response_id` 或 `request_audit_id` 加载本地 Responses runtime 的 request audit、execution events 与 upstream exchanges（`GET /api/responses/audit/trace`）。

**分析任务**：展示已持久化的 analysis run 与 analysis job 队列，并提供两个批量操作，都以异步 job 提交（`POST /api/analysis/batch/reanalyze`），不调用上游模型：

- 「修复分析数据」：对失败或未解析的 observation 重新解析。
- 「修复 Token 统计」：对缺失 usage 的记录重新抽取 token 统计。

**数据健康**：派生数据管道的健康度——已解析/未解析 trace、解析队列深度与失败的分析任务数，未解析项可跳到按 `observation=unparsed` 过滤的流量列表。数据由实时 socket 推送。这一项原先挤在概览页，但它是解析管道的属性，与「最近一小时的流量」无关，所以它没有时间窗口控件，统计覆盖全部已索引 trace，并只向 `GET /api/overview` 请求 `sections=health`。

**XIR 结构**（`GET /api/xir/structure` + `GET /api/detector-plugins`）：协议中立交换 IR 的静态逻辑结构图谱，不关联任何实时流量。结构文档来自 `pkg/xir/schema`：根为交换（Exchange），下分请求、响应、流式事件三个分支，共 43 个节点；每个节点标注 Go 类型与 `pkg/xir/hook` 挂点（18 个挂点词汇），密封块（签名/加密推理等 MustRoundTrip 内容）不承载挂点，结构上不进入任何检测。图形为可平移缩放的节点链接树：节点卡片按分支着色（请求紫色、响应青色、流式琥珀色），已启用检测插件以彩色圆点标注在其声明的挂点上，入边以流动虚线表示观测关系；点击插件行聚焦其挂点（其余节点弱化），点击节点打开详情（描述、挂点释义、作用插件及启用状态）。右侧插件栏与插件页共用同一套开关逻辑（同一 `PATCH /api/detector-plugins/{id}`，热车道插件停用仍有映射时同样触发 409 强制确认）；内置常开的 `secretmask` 显示徽章而非开关，`access.indicators` 等可开关插件仍可操作。点击插件行聚焦时会自动展开其挂点所在的折叠分支，「仅挂点」筛选同样展开保留路径；当前审计投影还没有节点产出的挂点会标注为「预留挂点」。工具栏提供展开全部、收起深层、适配视图、全屏展示（原生 Fullscreen API，不支持时以固定全屏覆盖层兜底，Esc 或同一按钮退出，画布连同工具栏占满整个屏幕）、缩放与「仅挂点」筛选，图例解释分支色、密封块、圆点与流动虚线。挂点表示插件声明的字段级作用面：审计车道按挂点执行，热车道默认整 body 扫描（`secretmask` 可设 `hot_scan: fields` 收窄），插件栏底部给出该口径说明。非 admin 读者仍可见结构与挂点词汇；插件目录（admin-only）不可读时降级为提示而非错误页。

整个页面调用的接口只有 `GET /api/findings`、`GET /api/secret-mappings`、`DELETE /api/secret-mappings/{seq}`、`GET`/`POST /api/secret-suppressions`、`DELETE /api/secret-suppressions/{id}`、`GET /api/responses/audit/trace`、`GET /api/analysis/*`、`GET /api/xir/structure`、`GET`/`PATCH /api/detector-plugins*` 和概览/事件摘要接口；`GET /api/responses/audit/tool-calls`（工具调用审计）虽已在 management server 注册，但 Monitor UI 从不调用它，属于 API-only 接口。server-side function executor 状态面板已移到「系统 → 服务端工具」。

### 配置

#### 模型 `/models`

模型页按三个问题拆成同一路由下的三个标签页，默认落在**模型清单**（Inventory，`?tab=inventory`；旧的 `?tab=square` 链接回落到默认标签），`?tab=usage` 是**实时统计**，`?tab=aliases` 是**模型别名**。

**创建渠道**弹窗分为两个标签页：

- **官方渠道**列出 `GET /api/catalog/providers` 的内置 provider 卡片（卡片达到 9 个时才显示搜索框）。目录按**渠道插件**过滤：只有已在「插件」页启用的插件才会出现卡片，默认全部禁用时目录为空并给出「去插件页启用」的引导链接。每张卡片是一个厂商站点（双语短名，如「阿里百炼-中国」/ "Alibaba Bailian-China"），点击即选中并填入该 provider 的 endpoint、`api_type`、`protocol_family`、`routing_profile` 与每协议 `endpoints`；内置 endpoint 不需要手填，Base URL 只在「高级选项」里作为可覆盖项出现。带套餐的插件（如阿里百炼的 Coding Plan / Token Plan）选中后出现**套餐选择器**，默认按量付费；切换套餐会重算端点与 key 占位提示（`sk-sp-…`），创建请求携带 `plan` 字段，一个渠道共用一个 key 服务全部协议端点。填写 API key 和可选模型列表即可创建（模型输入提示在 placeholder 中，不占表单行）；套餐的 `sk-sp-` key 校验在创建时由服务端执行。弹窗只保留卡片与表单，不再展示 endpoint/描述摘要与冗余引导文案；选中后显示一行紧凑的已选渠道名，旁边的 link 图标打开与插件页相同的右侧详情抽屉（接口、API base、套餐端点、`no_list` 提示），不打断表单填写。协议/路由默认值沿用 `GET /api/provider-presets`。
- **自定义渠道**面向不在内置目录里的上游：手填名称、Base URL、API key（可选）、支持的协议（Chat Completions / Responses / Anthropic Messages / Gemini generateContent）和模型列表；协议勾选会写入渠道级 `capabilities`，并决定存储的 `api_type` 与（内部的）`protocol_family` / `routing_profile`（Chat Completions/Responses → `openai_compatible` / `openai_default`，仅 Messages → `anthropic_messages` / `anthropic_default`，仅 generateContent → `google_genai` / `google_ai_studio`），因此没有单独的「协议族」选项，分析和配置以勾选的支持协议为准；路由配置、每协议 `endpoints`、代理等仍在「高级选项」中。创建请求走 `POST /api/channels`，`models` 数组会在同一事务内写成启用的 `channel_models` 行。

**渠道高级选项**可逐协议填写 `endpoints`（chat_completions / responses / messages / gemini），留空使用 Base URL；官方渠道由目录预填（创建时服务端也按 preset+plan 自动补齐），自定义渠道可自由填写。渠道卡片会显示具体套餐名称徽标（如 Coding Plan），它们使用各自的专用 coding endpoint 和 API key；渠道所属插件被停用时卡片显示「插件已停用」徽标（仅提示，不影响路由）。

**模型清单**回答“当前平台能配置/调用哪些模型”。数据来自 `GET /api/model-square`：按小写模型名聚合 `channel_models`，每个模型一行，列出模型（显示名与模型 ID）、提供方（渠道的 provider preset 去重）、渠道支持（可调用渠道数 / 声明渠道总数）、上下文、最大输出、协议（归一化的 chat_completions / responses / messages / gemini；可用渠道优先，没有可用渠道时回落到所有声明渠道）与状态（可调用 / 不可调用）；行下方保留声明该模型的所有渠道芯片（渠道名 + 可用/停用圆点，芯片的 tooltip 给出渠道 ID、上游模型名与状态）、官网/模型卡外链、未收录标记和详情入口。可调用 = 渠道本身启用、且该 channel-model 对路由可用（`channel.ModelRoutable`，即模型启用且未被最近一次成功同步判定为 removed）；默认只显示至少有一个可调用渠道的模型，分段控件切到“全部已配置”后连未启用、仅挂在停用渠道上或上游已移除的模型也会出现，便于对照配置。搜索覆盖模型名、显示名、渠道名、渠道 ID，以及 Argus 元数据中的模型名、供应商和描述；清单使用 `square_q` / `square_page`，与实时统计的 `q` / `page` 分开保存，切换标签页不会把一种列表的过滤条件带到另一种列表。模型按可调用优先、可调用渠道数、渠道数、模型名排序，24 个/页；头部四张读数卡分别是模型数、可调用模型数、可用渠道数和已匹配元数据数。聚合结果在服务端进程内缓存 30 秒（按 scope 与搜索词区分，最多 256 项，只缓存成功响应），因此渠道/模型修改后最多 30 秒反映到清单。

模型的目录信息来自编译进二进制的 [Argus](https://github.com/kingfs/Argus) 静态模型库（`internal/modelinfo`），不访问网络：供应商、系列、中英文描述、上下文/最大输出、能力位、标签、官网与模型卡链接。清单只保留可扫描的数值列；描述与能力芯片集中在详情页的“事实与描述”卡中（描述默认折叠三行，可展开）。匹配是保守的“可用则用”策略：精确 ID/别名优先，其次才是去掉路由前缀（`azure/gpt-4o`）、点分厂商命名空间（`us.anthropic.claude-…`）、日期/修订后缀（`-20240620-v1:0`）、`-latest` 与 `:free` 之类标签，最后把数字间的连字符改写为点（`claude-3-5-sonnet` → `claude-3.5-sonnet`）。没有匹配就不显示元数据，绝不猜一个别的模型；清单与事实卡仍会展示渠道自己声明的上下文窗口与最大输出。未匹配的清单行带“未收录”标记，详情页也会说明原因。

**模型协议 wire name**：渠道详情里的模型卡可展开「协议」，按 `chat_completions` / `responses` / `messages` / `gemini` 设置 wire model 与启用状态；启用状态会覆盖模型原有 supports 声明，留空/无条目则回退到旧行为。

**实时统计**以模型为汇总单元：上半部分是共享的用量趋势图，用分段控件切换「请求与失败」（请求数/失败请求两张图）、「Token」（Token 总量）、「速率」（RPM/TPM 两张图）与「TTFT 与延迟」（平均 TTFT/平均延迟两张图）；每个模型一条曲线，图例为模型显示名，所有曲线共享同一时间网格。趋势桶规则与渠道页一致：今日为 24 个 1 小时桶并按当前小时收尾，近 7 天为 7 个 24 小时桶，近 30 天为 30 个 24 小时桶，`全部` 为共享最新记录锚点的 30 个 24 小时桶；滚动窗口以当前时间为锚点。趋势下方保留汇总读数条（模型数/请求/失败/Token），再下方在无模型流量时显示空状态。它只显示窗口内真正有请求的模型——没有流量的模型属于模型清单，不再因为“有配置但没调用”而混进统计；原来的「模型用量」卡片网格、搜索与分页已移除，配置浏览由模型清单承担。窗口选择器只在这个标签页的页头出现，模型清单没有时间维度。

详情路由为 `/models/:model`，同样分**概览**与**实时统计**两页。概览依次是“事实与描述”卡（Argus 描述、能力、标签、官网/模型卡链接、可用渠道数；未匹配时给出说明）、渠道覆盖列表、协议面板与每个渠道的 Codex 配置卡；实时统计是汇总读数条、请求/Token 趋势和渠道用量。页头与渠道行按路由口径显示“可调用渠道数 / 渠道总数”，行状态同时考虑渠道启用、模型启用与 removed 判定（渠道已停用、已停用、上游已移除，其余按是否可调用显示），不再只显示模型级 `enabled`；完整的同步状态（含“未验证”）仍在渠道页的模型卡上；从实时统计或概览页的模型分布点进详情时默认落在实时统计，从模型清单点进时落在概览。详情页可编辑该模型的 `display_name`、`enabled`、`upstream_model`、`context_window`、`max_output_tokens`、`compact_history_item_threshold` 与 `profile_adoption_status`，以及三态的 `supports_responses` / `supports_chat_completions` / `supports_embeddings` / `supports_image` 能力覆盖（前三项模型级声明优先于 provider 级配置；`supports_image` 是图片输入的展示元数据，`NULL`/auto 与 `false` 都不显示徽标）。模型别名表是模型页的独立标签页（`?tab=aliases`）。

模型详情按渠道配置与全量历史解析模型身份：所选时间窗口内没有记录、但模型在配置或历史中出现过时，接口返回 200 与空的窗口统计；只有全局未知的模型才返回 404。

#### 插件 `/plugins`

插件的管理页，仅 admin 可见，有两个标签页：「渠道插件」（`?tab=channels`）与「检测算法」（`?tab=detection`）。页面顶部有搜索框，按中英文名称或插件 ID 快速过滤。每个插件一张卡：双语短名 + 区域徽标（中国/国际）、基于官方文档撰写的描述、文档与 API Key 管理链接，以及启用开关；卡片不展示关联渠道统计——插件页关注厂商提供什么，而不是已经配置了什么。点击卡片打开右侧详情抽屉：支持的接口与默认（按量付费）API base（可复制）、各套餐的说明、专用 key 前缀与逐协议端点；抽屉内也可直接启停插件。数据来自 `GET /api/plugins`，开关走 `PATCH /api/plugins/{id}`。

**默认全部禁用**：插件未启用时，创建渠道弹窗的官方目录为空。启用插件后对应官方渠道卡片才出现。**停用只隐藏目录卡片，从不中断已有渠道的流量**；停用仍有启用渠道的插件时，服务端返回 409 与受影响渠道列表，页面弹出确认框列出这些渠道及其启用模型数，建议「先去关闭渠道」（跳转渠道页）真正停掉流量后再停用，也可「仍要停用」显式确认（请求携带 `force:true`）。启用状态保存在 `app_settings` 键 `plugins.channels`，随导入导出白名单迁移（只插不覆盖）。

**检测算法插件**（`?tab=detection`）管理检测算法族：凭据与个人数据遮蔽（`secretmask`）、访问指示符（`access.indicators`，仅报告）、原有五个观测检测器（危险 Shell、凭据泄漏（DFA）、个人数据、提供方安全拦截、工具错误）以及八个仅报告的内容安全观测插件（隐形字符/控制符、终端转义、模型角色分隔符、Canary、危险链接/Markdown 图片、内网/元数据端点、PII 候选、Base64 编码载荷，见 [内容安全 DFA](./CONTENT_SECURITY_DFA.md)）。页面顶部展示内置**检测能力清单**（凭据/个人数据/访问指示符/内容与输出安全四族及其规则数，与扫描算法同源 `pkg/identify`）。`secretmask` 是编译期凭据/PII 联合 DFA，标记**内置常开**、不可禁用（以徽章替代启用开关，禁用请求返回 400 `plugin_builtin`）；`access.indicators` 是独立的仅报告指示符机器，仍可开关（默认关）；其余观测插件也可开关。每张卡显示类别、执行契约（scanner/observation）与车道（hot/audit）徽标；详情抽屉列出该插件的规则清单，`secretmask` 另有「遮蔽个人数据(PII)」开关（写入插件 `settings.disable_pii`）。数据来自 `GET /api/detector-plugins`，开关与设置走 `PATCH /api/detector-plugins/{id}`（`{enabled?,settings?,force?}`），保存后运行时快照即时重建，无需重启。**与渠道插件相反，缺省启用**：未写过设置时内置遮蔽与观测检测器默认开（保持插件化之前的行为）；停用 hot 车道遮蔽插件且仍有遮蔽映射时返回 409 `plugin_in_use`（附 `mapping_count`），需 `force:true` 确认。启用状态保存在 `app_settings` 键 `plugins.detectors`，同样随导入导出白名单迁移（只插不覆盖）。检测插件只决定「检测什么」，保形替换与还原仍由 Vault 集中执行，详见 [敏感凭据与个人数据遮蔽](./SECRET_MASKING.md)。原有五个观测检测器与新增八个内容安全检测器都**随解析自动运行**（`analysis.auto_scan_findings`，默认开），命中写入 `trace_findings`，因此「发现项」与会话分析无需手动重分析就能覆盖新流量；显式关闭后回到手动重分析。内容安全插件默认除 `pii.candidates` 外全部启用；`prompt.canary` 需要在插件 Settings 里配置 `canary_tokens` 才会命中，Base64 默认只在解码后命中其他规则时上报。`GET /api/detector-plugins/stats` 给出热路径计数（投影/跳过原因、候选与替换数）、近 30 天按规则的替换次数以及抑制/映射规模；`POST /api/detector-plugins/secretmask/test` 是只读规则沙盒（临时内存 Vault 渲染假值，不写映射表），可贴一段 body 看命中、置信度、是否被抑制与保形假值。两者均已接入 UI：检测算法 tab 的「检测统计」折叠区展示热路径计数、抑制/映射规模与近 30 天按规则替换表（展开才发起读取）；工具栏「规则沙箱」按钮打开只读沙箱对话框，贴一段 body 运行后逐条展示命中规则、span、置信度、抑制状态与保形假值（临时内存 Vault，不写映射表、不产生审计记录）。`secretmask` 的 `settings.hot_scan` 可选 `body`（默认，整 body）或 `fields`（只扫 XIR 内容字段，JSON 外壳/键名/未投影字段不扫）；抑制名单同时作用于审计车道的检出。设置 PATCH 会先编译校验再落库，失败不保存；插件状态编译失败时启动回退到内置默认，而不是关闭检测运行时。

#### 渠道 `/channels`

渠道页按用途拆成两个标签页，默认落在**渠道配置**（`/channels`，不带 `?tab=` 时）：

- **渠道配置**只展示配置，不提供时间窗口、用量卡或趋势图。列表读取 `GET /api/channels?include_usage=0`：后端跳过 `GetChannelUsageSummaries` / `GetChannelUsageTrendsBatch` 及逐渠道回退，只返回渠道配置、模型计数与插件状态；该读取不订阅 `traffic` 实时主题，因此代理录制流量不会反复刷新配置列表。页面按搜索 `q` 过滤，启用渠道列在上方；`enabled=false` 的渠道放在底部默认折叠的「已停用渠道 (N)」区域，展开后可逐行打开开关，`PATCH {enabled:true}` 成功后渠道移回上方正常列表；搜索命中停用渠道时折叠区自动展开。`plugin_enabled=false`（插件未启用）与 `enabled_model_count=0` 都不是渠道停用，仍留在正常列表并保留提示。创建渠道弹窗打开时才读取 `provider-presets` 与 `catalog/providers`。
- **实时统计**（`/channels?tab=usage`）读取完整 `GET /api/channels?window=...`，页头提供时间窗口切换。页面顶部先渲染与模型页共用的用量趋势图：分段切换「请求与失败」「Token」「速率」「TTFT 与延迟」，每个渠道一条曲线，图例为渠道名，所有曲线共享同一时间网格（今日 24 个 1 小时桶按当前小时收尾；近 7 天为 7 个、近 30 天为 30 个 24 小时桶，均以当前时间为锚点；`全部` 为共享最新记录锚点的 30 个 24 小时桶）；按渠道和按模型的趋势响应都带 `avg_ttft_ms` / `avg_duration_ms` 桶均值。趋势图下方是汇总读数条（活跃渠道/启用数/请求/失败/Token）与每渠道用量卡（请求、失败、Token、RPM、TPM、模型覆盖，卡片进入渠道详情）。只统计并展示所选窗口内真正产生流量的渠道：零流量的配置渠道不会出现在趋势、汇总或卡片里（点击配置页查看它们）；所有渠道都无流量时显示紧凑空状态，不渲染空图表。渠道与模型的用量按**渠道**聚合：多 key 渠道的多把 key 合计为同一个渠道（以 `logs.channel_id` 为准，旧行回退 `selected_upstream_id`）；上游页仍按 route target（`selected_upstream_id`）聚合，因此多 key 渠道在上游页会按 key 拆分。

管理上游渠道（一个渠道 = 一个 `base_url` + 一个主 API key（可再加额外 key 组成密钥池）+ 一种协议族；`provider preset` 只用来描述上游公司/默认协议）。页面字段已经收敛：主表单只有 name、base URL、API key、preset、enabled；高级里保留 `api_type`、`protocol_family`、`routing_profile`（默认 `chat_completions`）、Azure/Vertex 参数、headers、priority/weight/capacity。**不再手工勾选 Responses/Chat/Tool/Models/Embeddings/Tokenize 能力，也不再暴露 `mode` 与 `model_discovery`**：模型接口由按模型自动探测得到。其中「API 类型」「协议族」两个下拉只在官方渠道（填了 preset）的高级选项里出现；自定义渠道改为勾选「支持的协议」，存储的 `api_type`/`protocol_family`/`routing_profile` 随之推导，高级选项里不再出现协议族选择。

**API Key 池（渠道详情页）**：渠道详情页有「API Key 池」面板，副标题说明主密钥领队、额度耗尽后按队列接力；切换渠道时重置未提交的草稿。面板固定展示主 key（第一项、标记「主密钥」、只读展示，仍在编辑渠道弹窗的 API key 字段修改）与全部额外 key，右上角显示额外 key 数量（英文单数显示 `1 extra key`）。额外 key 可新增（名称可选、key 必填）、改名或更换 key、启用/停用、上下移动调整顺序与删除；主 key 不能通过该面板删除或替换。每行只显示 `api_key_hint`（`≤12` 字符的 key 显示为等长 `*`，`>12` 字符显示 `前3...后4`）与状态，不显示明文 key、余额或剩余额度；可读 key 用明文重算 hint，解密失败回退清洗后的存储 hint。每行带路由状态：**使用中**（当前队首）、**待命**（可用但未轮到）、**额度冷却中**（显示冷却至的时间与原因）、**已停用**；状态来自路由器的进程内队列与冷却，重启后重置；列表中的 `position` 是排序后的连续展示序号（主 key 为 `0`，额外 key 从 `1` 连续递增），数据库位置缺口不影响展示。写入中的行带 `aria-busy`，保存/删除/移动按钮与启用开关显示 spinner 并禁用重复操作。面板写操作调用 `POST /api/channels/{id}/credentials`、`PATCH`/`DELETE /api/channels/{id}/credentials/{credential_id}`、`PUT /api/channels/{id}/credentials/order`，成功后重新加载渠道详情；额外 key 继承渠道的 preset 与 plan，创建/更换 key 时校验套餐要求的 key 前缀。重复 key 返回 409 `api key already exists in this channel`；`PATCH` 空对象或空 `api_key` 且无其他字段返回 400 `no credential fields to update`；`default` 的 `PATCH`/`DELETE` 返回 400，未支持的方法返回 405。渠道存在无法解密的坏额外 key 时，详情与凭据列表仍可打开（该行只显示清洗后的 hint），可改名、停用、删除或更换 key 修复，不需要先解密旧 key；坏 key 不出现在运行时池中。只要渠道有额外 key（即使额外 key 被停用），该渠道就按 key pool 策略路由：同渠道的多把 key 不互相竞争，按队列顺序使用；遇到供应商插件判定的额度/余额耗尽时，该 key 进入冷却、移到队尾并自动改用下一把；全部可用 key 都在冷却时客户端收到 HTTP 429 `all_credentials_quota_exhausted` 与 `Retry-After`。只有主 key 的渠道行为不变（仍用旧的失败语义）。完整规则见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md) 的「凭据、route target 与 Key pool」。

创建前可以先做探测：

- `POST /api/provider-probe` 返回只读的 Detect provider 建议，不落库。
- 创建/编辑直接走渠道 CRUD（`POST /api/channels` 等），表单归一化后的字段一次写入应用数据库；API key 不回显，只返回 `api_key_hint`、secret storage mode 和脱敏 header 状态。额外 key 的增删改与排序走上面的凭据 API，同样不回显明文；`api_key_hint` 对 `≤12` 字符的 key 返回等长 `*`，`>12` 字符返回 `前3...后4`。旧的 `provider-setup/validate|apply` 两步端点已退役。
- 列表页的 Batch probe and apply 先跑 `POST /api/provider-probe/report` 预览，再用 `POST /api/provider-probe/report/apply` 对 detected 且存在可补字段的 provider 批量应用；批量应用只补缺失的 `api_type`、`protocol_family` 和未设置的 capability，不覆盖显式配置，也不覆盖显式 `false`；探测期间渠道被修改的条目会以 `skipped_reason` 跳过，不写入基于旧配置的建议。
- provider probe 只检查路由是否存在：它给 `/v1/responses` 发空 body，`400 missing model` 也会被算作 endpoint 存在，所以不能证明某个模型在该协议上可用。因此 Chat Completions 渠道的 `capabilities.responses` 不再由 route-only probe 自动写入；模型级支持用按模型自动识别/连通性测试实测确认。

**模型接口自动识别（推荐路径）。** 每个模型卡带一组接口标签：`Chat Completions`、`Native Responses`、`Responses via local`（`/v1/responses` 由本地 runtime 用 chat 翻译）、`Messages`（Anthropic 协议族）、`GenerateContent`（Gemini/Vertex）。在模型卡点「识别接口」会调用 `POST /api/provider-model-detect`，用该渠道已解密的 key 和模型线上名，对渠道**已声明支持**的协议并行发一次最小请求（8s/协议；例如自定义渠道勾选了 Messages，即使渠道解析为 OpenAI-compatible 协议族也会探测 `/v1/messages`；渠道未声明任何协议能力时回退为按协议族选择：OpenAI-compatible → Chat Completions + Responses，Anthropic → Messages，Gemini/Vertex → generateContent），把结论写入该模型的三态 `supports_*`（`overwrite=true` 会覆盖已有值）；启停开关打开某个模型时，前端会自动以 `overwrite=false` 补全尚未声明的接口；渠道工具栏的「识别已启用模型的接口」会批量处理该渠道所有已启用模型。识别只写模型能力，不写 `channel_probe_runs`/`last_probe_at`、不生成 cassette/logs、不经过 router，因此不会污染流量与用量。识别结果会决定 `/v1/responses` 是原生直通还是走本地翻译，接口由此不再需要猜。

每个模型卡还有「连通性测试」按钮：它按当前声明协议发最小请求并给出逐协议结论，当 chat 可用而 `/v1/responses` 返回结构化 provider 错误（`endpoint_not_supported`/`model_not_found`）时给出「关闭该模型的 Responses 支持」的一键操作（只写模型级 `supports_responses=false`，立即 reload 路由，不需要重启）；纯文本、HTML、空 body 或未知 JSON 404 归为 `unknown`，不改变已声明的 `supports_*`，界面把该协议结果以中性的「未判定 / inconclusive」芯片展示，不使用失败叉号。所有已尝试协议都是 `unknown` 时，报告级状态为 `inconclusive`，结果块头同样以中性的「未判定 / inconclusive」显示（不是失败）；混合场景（如 chat 可用、`/v1/responses` 为 `unknown`）仍为 `partial`。若旧版后端把全 `unknown` 报告为 `failed`，界面在没有任何失败协议时也按中性未判定展示。测试与识别都不写 probe 记录、不产生 cassette/logs、不进入用量统计。

**模型清单是唯一授权来源。** 详情页的「同步模型」按钮执行一次探测，返回新增/移除数量，并保持每个模型原有的开启状态；新模型默认关闭。每行带一个状态：`enabled`（已开启且最近一次成功同步仍返回它）、`disabled`（已关闭）、`removed`（最近一次成功同步不再返回它，开关保留但不参与路由，重新同步后恢复）、`unverified`（操作者手动添加，或渠道从未成功同步过，可路由但标记未验证；失败的同步不会让状态变化）。`upstream_model`（发往上游的模型名）在行内显示；需要别名改写时在模型详情页设置。开启/关闭立即发布到路由，不需要重启；不支持「允许未知模型」——未开启的模型由代理直接返回 404 `model_not_enabled`（声明过但不可路由）或 `model_unknown`（没有渠道声明过），不会发往任何上游。

配置归属：渠道、模型与别名只保存在 application store；YAML 不再接受渠道配置。配置来源与状态机见 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md) 与 [架构与代码地图](./ARCHITECTURE.md)。

#### 接入 `/connect`

两个标签页：客户端接入、API 令牌。

**客户端接入**展示当前部署的 base URL 与三种协议入口，并给出可复制的 curl 示例：

- `/v1/chat/completions`（OpenAI-compatible）
- `/responses`（OpenAI Responses / Codex；`/v1/responses` 仍然支持）
- `/anthropic/messages`（Anthropic Messages / Claude Code）

**API 令牌**管理当前用户的个人 API token，见上文「个人 API token」。

#### 路由 `/routing`

独立的 `/routing` 页由三个标签页组成：`策略`、`限流`、`检查器`。这个页面把路由设置、速率告警与 dry-run 路由检查器分成三个标签页；模型别名仍留在模型页。

- 路由设置（`GET`/`PATCH /api/settings/routing`：`responses_strategy`、`priority_mode`、`plan_engine`）在「策略」标签页；缺失模型没有回退开关：未开启的模型统一由代理回答 404。旧版本持久化的 `selection_policy`、`route_plan_log_level` 读取时仍被忽略，但不再出现在界面、PATCH 响应或保存的新设置中。
- 速率告警阈值（`GET`/`PATCH /api/settings/rates-alerts`，仅 admin）在「限流」标签页，只产生系统事件，不拦截或改写流量。
- 模型别名（`/api/model-aliases`、`/api/model-aliases/validate`）在模型页的「模型别名」标签页。
- 路由检查器（`POST /api/routing/inspect`）在「检查器」标签页。它不再使用独立的 planner：handler 构造 prospective request 后调用 `router.Explain` 的 dry-run，候选过滤、健康/熔断、执行模式与选择都与转发路径同一实现（dry-run 不读写 sticky、不增加 inflight，因此可重复且不影响线上）。候选的能力判定与转发热路径共用同一个谓词（`upstream.ResolvedUpstream.SupportsRawPath`：协议族 → API surface → adapter），因此「只写 provider preset、不写 `api_type`」的渠道（如 `config/examples/anthropic.yaml`、`google_genai.yaml`、`vertex.yaml`）会按解析后的协议族回答，而不是按空的 `api_type` 被当成 Chat Completions 渠道：Anthropic 渠道对 `/v1/messages` 报可服务、对 `/v1/chat/completions` 报 `requires_chat_completions`，Google/Vertex 渠道对这三个可预演 endpoint 都报不可服务。模型级能力覆盖同样按转发路径的投影读取（`channel.ChannelModelCapabilities`：别名键携带其目标模型行的覆盖），因此「别名名恰好也是该渠道已声明模型名」时，Inspector 与代理都会用别名目标行的覆盖，而不会用被遮蔽模型行自己的声明。未开启模型的可路由性也按同一条规则判断：候选会以 `model_not_enabled`（渠道声明过但已关闭/已被上游移除）或 `model_not_matched`（没有任何渠道声明）被排除——与转发热路径一致，不会因为该渠道的模型集合暂时为空就放行。
- 检查器结果按「已选中 / 备选顺序 / 已过滤」分组为一份候选列表：`plan.fallbacks_considered` 与 `result.candidates` 是同一 slice，页面只渲染一次，备选组按 `rank` 排序；`rank` 按候选考察顺序（渠道队首优先、备用 key 与低优先级 tier 在后），多 key 渠道的队首候选可 `selected`，同渠道备用 key 为 `credential_standby`（仍可选但不在首轮），额度冷却中的 key 为 `credential_quota_rested` 且不可选并带 `available_at`（取熔断窗口与额度冷却结束时间中最近的未来时间）；全部 key 冷却时计划 `reason` 为 `all_credentials_quota_exhausted`。每张候选卡展示 `reason`、`rank`、`weight`、`priority`（含合法的 `0`）、`health_state`、`model_health_state`、`available_at` 与通道，计划摘要展示 `priority_mode` / `selected_tier`（仅选中目标时展示，包含 tier 0），别名解析在「已解析模型」中显示别名 → 目标模型链。页面同时注明：已停用渠道在候选构建前已被过滤、不会出现（Non-Goal：Gemini 入口、sticky/session 预览、Header 输入；渠道/模型健康面板与手动重置属 #17b，后续单独处理）。
- 最近选中的路由记录不再单独成页：它们作为每条 trace 自身的事实留在流量页与 trace 详情；旧的 `GET /api/routing/exchanges`、`GET /api/routing/summary` 端点已退役（无 UI/CLI/MCP 调用方）。

### 系统

#### 实时推送

Monitor 不再有前端定时刷新。整个控制台开一条 WebSocket（`GET /api/events/ws`），页面告诉服务端自己正在显示哪些主题，服务端在某主题的数据变化时推一条只带主题名的消息，浏览器据此只重新获取自己注册在这个主题下的请求。`serve` 中 store 的变更通过通知桥接（`RunStoreNotificationBridge`）发布到共享通知总线（NATS 后端为 Core NATS，内存后端为进程内通知），WebSocket hub 只在至少一个标签页连接期间订阅 `traffic`/`events`；没有标签页时通知直接丢弃，重连后由 HTTP 拉取当前状态：

- `traffic`：有请求被索引、解析或重分析——trace / 会话列表、概览聚合、端点使用质量聚合（`/api/usage/*`）、发现项、凭据替换对（`GET /api/secret-masks` 与 trace 索引在同一收尾步骤写入）、分析队列、路由与上游视图都归它；
- `events`：运行时事件收据变化（侧边栏未读角标与事件页）；
- `system`：主机、进程与数据库采样到期，这是唯一真正周期性的读数，由服务端定时器产生，且只在有标签页读取这些快照时采样（`运行时`、`服务状态`、`数据库`），多个标签页共用一份。

单条记录的详情读不注册主题：启用 `trace.minimal_cassette` 后 cassette prelude 不写 event；trace 详情仍从 raw 请求/响应生成 request/response 两段时间线，但没有其他 event。routing/usage 仍来自数据库索引，raw 字节完整。

`/api/traces/<id>` 及其 `raw`、`observation`、`xir`、`trajectory`、`findings`、`resources`、`performance` 子资源（`xir` 另含 `detections`：节点文本的规则/偏移/置信度，不含明文值），以及 `/api/sessions/<id>`、`/api/models/<id>`、`/api/channels/<id>`、`/api/upstreams/<id>`，都是已录制内容的快照。cassette 是详情的事实源，页面打开后不会因为别的请求被录制而变化；把它们挂在 `traffic` 前缀下会让每次录制都重新读取详情和五个子资源（其中 observation 还要现场重解析 cassette），读者看到的就是一个反复出现的「加载中」。这些页面只由它们自己的写操作（重解析、重分析、修复统计）显式失效并重取。列表和聚合读仍然按主题实时更新。

侧边栏底部那一行里用一个图标显示这条连接的状态（连接中 / 已连接 / 断开重连中），与版本号和仓库图标同行，鼠标悬停给出文字说明；连接失败时浏览器控制台会打印一次端点与重试间隔。断线后前端按指数退避自动重连，最长 5 分钟一次，不需要手动刷新页面。

发布主题的写路径包括：录制请求落库、观测与发现项写入、重分析更新 token 用量、分析任务与解析任务的状态迁移、运行时事件收据变化。也就是说，服务端后台自己跑的解析与重分析也会让页面自己刷新，不需要读者做任何操作。

主题与请求的对应关系写在 `web/monitor-ui/src/lib/realtime.ts`：每条读请求经 `useJSON` 按其 URL 前缀自动注册主题，因此页面不需要知道 socket 存在；集合根路径（如 `/api/traces`）按前缀注册，根路径下的单条记录（如 `/api/traces/<id>`）按快照处理，不注册主题。`GET /api/events/stream` 这个 SSE 端点仍然提供，供已经在用 SSE 的外部集成使用，控制台本身不再使用它。浏览器无法在 `new WebSocket()` 上带 `Authorization` 头，因此 WebSocket 与 SSE 都依赖同源的 `HttpOnly` 会话 cookie；访问令牌不再出现在查询串里。

#### 系统 `/system`

管理员专属页面：导航项只对 `role=admin` 的登录用户显示；生产运行始终启用认证；后端对未认证请求返回 401、对已认证的非管理员返回 403。`auth init-user --role viewer` 创建只读用户，`auth set-role` 修改现有用户角色；角色变化在下一个请求生效。开启 `debug.pprof_enabled` 时 `/debug/pprof/*` 也走同一 admin gate（未认证 401、非管理员 403）。页面分七个标签页，各标签页只读取自己需要的接口；`运行时` 仍为默认标签页，同时显示主机指标和服务端进程两个独立面板——主机指标来自 `/proc`，在没有 `/proc` 的平台上会失败，Go 运行时与连接池来自进程本身、不会失败，两者各保留自己的请求与失败提示；主机与进程的旧 `host` / `server`、数据库与慢查询的旧 `database` / `slow` 深链继续映射到合并后的标签页。进程/数据库/队列状态摘要不再挂在每个标签页下方，而是集中在独立的 `服务状态` 标签页（`/system?tab=services`）：它汇总 Trajecta 主进程、应用数据库与分析队列的状态与关键读数，并给出跳转到 `运行时`、`数据库`、`分析队列` 详情页的入口；状态判定保持原语义——只有响应确实证明服务正常才显示「运行中」，缺少关键字段或读取失败显示「未知」，非 PostgreSQL 数据库显示「不适用」，本进程没有队列 worker 时显示「仅保存（本进程无 worker）」。这一页是唯一由服务端定时的数据：只要有一个打开的标签页正在读取主机、进程或数据库快照（`运行时`、`服务状态`、`数据库`），服务端就每 5 秒推送一次 `system` 主题（见「实时推送」一节），主机、进程、数据库与慢查询共用这一份采样：

- **运行时**：`GET /api/system/host` 与 `GET /api/system/runtime`；主机和进程仍是两个独立面板。
- **服务状态**：`GET /api/system/host`、`GET /api/system/runtime`、`GET /api/system/db` 与 `GET /api/settings/analysis-queue`；进程、数据库、队列三个独立状态面板，分别展示 PID/启动时间/运行时长/内存/CPU/Go 版本、数据库驱动/版本/大小/连接与连接池、队列待解析/进行中/失败/已归属数量及回填进度。
- **网络代理**：`GET`/`PATCH /api/settings/network-proxy`。
- **数据库**：`GET /api/system/db` 与 `GET /api/system/slow-queries`；PostgreSQL 统计与慢查询仍是两个独立面板。
- **队列**：`GET /api/settings/analysis-queue?include_stats=1`（返回队列模式/连接与各 topic 的 JetStream 统计）、`PATCH /api/settings/analysis-queue` 与 `POST /api/settings/analysis-queue/reset-backfill`；详见下文。
- **服务端工具**：`GET /api/responses/function-executors`。
- **操作审计**：`GET /api/operation-audits`，只读；支持来源、结果、操作者、动作、目标类型/ID、关键词、UTC 日期范围与 limit 过滤，Apply/Reset，keyset `cursor`「加载更多」追加分页，显示 total/`has_more`/刷新时间；安全字段包括时间、来源、操作者、动作、目标、结果+`error_code`、方法与路由、请求 ID、客户端 IP、User-Agent 与白名单变更摘要；页面没有修改、删除、导出或清理入口。列表与流量/质量页共用 `DataTable` 的圆角外框、带底色的表头和密度/列显隐工具条；可排序列的表头是样式重置后的排序按钮（未排序仅显示低透明度箭头，升/降序显示方向与品牌色，第三次点击恢复服务端顺序），排序只作用于当前已加载的行。

网络代理是出站请求的服务端策略，保存在 application database 的 `app_settings` 键 `network.proxy`，默认关闭。它按 Linux 的 `http_proxy` / `https_proxy` / `no_proxy` 语义解释三个字段：`http_proxy` 用于 HTTP 目标，`https_proxy` 用于 HTTPS 目标且留空时等于 `http_proxy`，`no_proxy` 是逗号分隔的例外列表。`no_proxy` 支持精确主机名、域名后缀（`example.com` 与 `.example.com` 都匹配自身及子域）、IP、CIDR（`10.0.0.0/8`、`fd00::/8`）、可选的 `host:port`，以及表示全部直连的 `*`；回环地址（`localhost`、`127.0.0.0/8`、`::1`）始终直连。代理地址接受裸 `host:port`，也接受 `http://`、`https://`、`socks5://`（含 `user:pass@` 认证）；写入时统一规范化为带 scheme 与端口的形式。关闭开关后所有出站请求直连，**不读取进程环境变量**，因此内网上游不会因为启动 shell 里的 `HTTP_PROXY` 而意外绕行；需要环境变量行为时把同样的值填进这一页即可。策略在每个请求上读取，保存后立即生效、无需重启。

适用范围是进程内所有没有自带 transport 的出站 HTTP client：LLM 上游转发（透传路径的反向代理 transport 直接绑定该策略）、本地 Responses 运行时的内部 Chat Completions 调用、tokenize 计数、模型发现与 provider probe、web 搜索与 GitHub 版本检查。保存成功后 `PATCH` 返回规范化后的策略与派生的 `effective_https_proxy`；服务端会在启动时把该行读入进程并按需打印脱敏后的代理地址。

系统级代理是默认策略，不是唯一策略。渠道的高级选项（新建渠道与渠道详情页的「高级选项」）里有一个**渠道网络代理**开关，默认关闭：关闭时该渠道完全跟随上面的系统策略；开启后可以单独填写 `http_proxy` / `https_proxy` / `no_proxy`，只有发往这个渠道的请求使用这组值，字段语义、校验与规范化与系统页完全一致（`https_proxy` 留空继承 `http_proxy`，回环地址始终直连，地址可以带 `user:pass@`）。渠道级策略覆盖该渠道的透传转发、本地 Responses runtime 的内部 Chat Completions 调用、tokenize 计数、模型发现、渠道 probe、provider probe 与单模型连通性/接口探测；其它渠道和系统级工具（web 搜索、GitHub 版本检查等）仍用系统策略。保存时后端先编译校验，非法地址返回 400，不会写入；渠道详情接口以 `proxy` 对象返回当前策略，其中代理密码显示为 `xxxxx`；把该占位符原样保存回去会沿用已存密码，因此编辑渠道不需要重新输入代理凭据。

`GET /api/system/host` 报告主机资源事实，全部来自 `/proc` 与 `syscall.Statfs` 等系统调用，不需要额外 agent：主机名、uptime、内核版本；CPU 核数、总使用率与 user/system/iowait/idle 分解、1/5/15 分钟负载、每核使用率；内存总量/已用/可用/页缓存与 swap；每个挂载点的文件系统、设备、总量/已用/可用/使用率；网络接口的累计收发字节数与瞬时速率；以及本进程的 PID、RSS、虚拟内存、CPU 占用、线程数与打开文件数。非 Linux 平台返回 `unsupported=true` 与 `reason`，页面显示说明而不是报错。瞬时速率在两个采样点之间计算，同一进程内两次请求间隔不足 500 ms 时复用上一次结果，间隔超过 5 分钟则重置基线（此时速率显示为 0 而不是把休眠期间的平均值当成当前速率）。页面展示时会折叠噪音：同一设备上的多个挂载点（容器 overlay 层与 bind mount）按设备折叠后再汇总成一张磁盘占用环图（环心显示已用比例与「已用 / 总容量」，悬停显示该扇形代表的具体容量），从未传输过字节的网络接口不显示。每个资源在页面上只有一个落点：CPU 与内存的历史画成一条 资源趋势 曲线（打开本页时服务端每 5 秒采样一次，样本随 `system` 主题推送到达，页面因此不需要手动刷新；历史只保留最近 5 分钟（60 个采样点），没有标签页在看时不采样），内存与磁盘的构成画成并排的两张环图（同一行、同一控件，因为它们回答的是同一个「还剩多少」）。内存环的三片是按内核三个数的实际嵌套关系切的：`used_bytes` 是 MemTotal 减 MemAvailable，因此**不含**可回收的页缓存（这也是长时间运行的机器上页缓存常常是已用的好几倍的原因：写这份代码的机器上是 24 GiB 对 5 GiB），而 `cached_bytes`（`Cached + SReclaimable`）属于可用那一侧，所以「已用 / 页缓存 / 剩余可用」三片正好等于总量；把已用、页缓存、可用三片直接对着总量画会重复计算页缓存，环图总和会超过机器内存。环心的可用值仍单列一行，因为它才是回答「新进程还能拿到多少」的那个数，CPU 的 user/system/iowait/idle 分解与主机名、内核、uptime、1/5/15 分钟负载合成一张事实网格。逐核心使用率不再展示：八条细条复述的正是趋势图第一行已经给出的总量，在核多的机器上是一片噪音。网络速率同样画成趋势：`systemHostPoint` 现在除了 CPU、内存百分比与负载，还带聚合的 `rx_bytes_per_sec` / `tx_bytes_per_sec`，接口表因此只留接口名与两个速率列，累计收发字节数落到行的 `title` 上——累计值只会单调增长，回答不了「现在多快」。进程的线程数与打开文件数属进程内部细节，页面不再展示；网络带宽不是实时采集项，按页面请求读取当时数值。

`GET /api/system/runtime` 报告 Go 进程事实：Go 版本、GOOS/GOARCH、CPU 核数、GOMAXPROCS、协程数、进程运行时长、堆的累计分配/在用/存活对象/进程总内存/栈内存、GC 次数与最近 256 次 GC 暂停的 min/p25/p50/p75/max，以及 `database/sql` 连接池计数（最大连接、已打开、使用中、空闲、等待次数、等待累计、因空闲或超时被关闭）。它不查询任何数据库行。

`GET /api/system/db` 报告 Postgres 统计视图；非 Postgres 驱动（如 SQLite）返回 HTTP 200、`supported=false`、`unsupported=true` 和 `reason`，页面显示说明而不是报错。采集全部来自 `pg_stat_*` 与系统视图，在一条只读事务内完成（`SET LOCAL statement_timeout = 2000`，外层 5 秒超时），每个列表最多 20 行，`pg_stat_activity.query` 先在 SQL 里截到 4000 字符，再在 Go 侧脱敏并截断到 500 字符。它从不执行 `EXPLAIN`、`EXPLAIN ANALYZE`、`VACUUM`、`ANALYZE` 或任何写语句；单个分节失败只进入响应的 `warnings`。页面展示：

- 数据库大小、缓存命中率（低于 95% 标黄、低于 90% 标红）、临时文件与临时写入字节、死锁、事务提交/回滚。
- 连接与活动：本库连接数、实例总连接数、按 `state` 与 `wait_event_type` 的分组计数、运行最久的非 idle 语句。
- `public` 下最大的关系（总大小/堆大小/估算行数）、未被使用的索引（`idx_scan = 0`，按大小高亮，附维护成本提示）、读放大最严重的索引（`idx_tup_read / idx_scan`）、写入最频繁的表。
- 检查点计数（Postgres 17 来自 `pg_stat_checkpointer` 的 `num_timed`/`num_requested`，响应中的 `source` 标明来源）与 `pg_settings` 的关键参数（`shared_buffers`、`work_mem`、`maintenance_work_mem`、`effective_cache_size`、`random_page_cost`、`max_wal_size`、`max_connections`、`statement_timeout`）。

`GET /api/system/slow-queries` 返回进程内慢语句环形缓冲区。采集默认关闭：`debug.slow_query_threshold`（`TRAJECTA_DEBUG_SLOW_QUERY_THRESHOLD`）为 `0` 时不记录任何语句，热路径只有一次原子读取，页面显示「collector disabled」空状态并提示设置该配置。设为正数（例如 `"200ms"`）并重启后，慢于阈值且经过数据库驱动的语句进入容量 50 的缓冲区，保存时间、耗时、操作类型（`query`/`exec`）以及脱敏并截断到 500 字符的语句。

pprof 只在 `debug.pprof_enabled`（`TRAJECTA_DEBUG_PPROF_ENABLED`，默认 false）为 true 时挂载到 Monitor 的 `/debug/pprof/`；挂载后它和系统页一样要求 admin（未认证 401、非管理员 403），因为堆快照可能包含请求体与凭据；为 false 时该前缀返回 404，不会落到前端 SPA。

#### 分析队列 `/system?tab=queue`

解析与重分析由异步消息层派发（NATS JetStream 或内存后端）；历史回填是一条独立的限速车道：

- **新流量解析**和**异步提交的按需重分析**由账本写入后发布的事件/任务直接触发，没有批量或轮询间隔配置。解析由 `cassette.recorded.fresh` 事件驱动（消费后从账本读取 trace 并解析）；重分析由 `analysis` 任务消息驱动（消费后按 analysis job id 执行）。同步执行的重分析在请求内联运行，不经过消息层。
- **历史回填车道**负责重读旧 cassette 派生项目归属等数据，量大且不紧急，按 `analysis.queue` 的批量、间隔与水位持续运行。`cassette.recorded.backfill` 是独立事件流与消费组，不占用新流量解析的消费能力；planner 只向 `parse_jobs` 写 `backfill` 候选。`serve` 不再周期性遍历 cassette 目录；遗留的未索引/未解析录制用 `trajecta analyze scan-cassettes --apply` 恢复。

页面是队列状态视图，分三块：

- **队列状态**：后端（NATS 或内存）与队列模式（内置队列 / 外部队列 / 内存队列）、连接状态（界面字段标签仍为「NATS 连接」，内存后端显示内存 broker 的连接状态）、Stream 前缀（内存后端为空）、外部 NATS 地址（userinfo 与敏感 query 参数脱敏）或嵌入式 JetStream 存储目录，以及本进程是否有 worker 附加（「正在生效」/「仅保存（本进程无 worker）」）。内存后端显示「内存队列」，不显示外部地址或存储目录。
- **排队与 Topic 统计**：账本计数（待解析新流量/历史及各自运行中数量、进行中总数、失败数 `parse_jobs.status='failed'`、已归属 trace 数）来自应用数据库；其下「积压与卡死」展示待重分析与重分析运行中数量、最老 `queued` 已等待多久（总计与按解析/分析拆分），以及超过 30 分钟仍 `running` 的解析/分析任务数量（按解析/分析拆分）。这些卡死计数只是只读提示，不会自动回收任务；提示行说明用 `trajecta analyze recover-stuck` 预览、再加 `--apply` 手动重新入队或标记失败。Topic 表来自消息后端的 `Stats`。NATS 后端同时列出任务与持久事件 stream（`analysis`、`cassette.recorded.fresh`、`cassette.recorded.backfill`、`mask.audit`），事件 topic 显示「新录制解析事件 / 历史回填解析事件 / 遮蔽审计事件」标签；内存后端同样列出内置任务与事件 topic（空时为零值）。逐 topic 展示 stream、subject、消息数、字节数、待投递（pending）、待确认（ack pending）与重投（redelivered）数量。broker 统计失败不会使设置读取失败，页面会显示「队列统计不可用」并保留其余读数。
- **历史回填**：当前启用状态、回填范围、批量/间隔/入队条数/水位、回填游标或完成标记，以及「重新回填历史」按钮。

面板右上角的「修改配置」按钮打开对话框编辑运行时策略；对话框同时只读展示部署级队列接入（后端、模式、连接、NATS 地址或存储目录）和 Docker Compose 接入片段（`COMPOSE_PROFILES=nats`、`TRAJECTA_QUEUE_BACKEND=nats`、`TRAJECTA_QUEUE_MODE=external`、`TRAJECTA_QUEUE_NATS_URL=nats://nats:4222`）。部署级 `queue.*` 不在此处写入，修改需要重启 `serve`。运行时策略存于应用数据库的 `app_settings`（键 `analysis.queue`），保存后**立即作用于运行中的解析 handler（最大尝试次数）、回填消费组与 planner**，不需要重启；字段如下：

| 字段 | 含义 | 缺省 / 范围 |
|---|---|---|
| 最大尝试次数 | 解析失败后重试几次才记为 failed；达到上限后写系统事件 | 3（1–20） |
| 启用历史回填 | 暂停历史回填车道；不影响新流量解析与按需重分析 | 开 |
| 回填每批条数 | 历史回填消费者一次拉取并处理多少条消息 | 2（1–200） |
| 回填间隔（毫秒） | 历史回填消费者批与批之间的停顿时长 | 5000（200–3600000） |
| 每批入队条数 | 水位不足时 planner 一次补充多少条历史候选 | 1000（1–5000） |
| 队列水位 | 待解析历史任务（queued + running）少于该值就补一批；1 表示只在队列为空时补 | 200（1–10000） |
| 回填范围 | `只扫可声明目录的客户端`（DSH / Claude Code / Codex）或 `全部 trace` | 只扫声明者 |

页面读取 `GET /api/settings/analysis-queue?include_stats=1`（带 `include_stats` 时才查询 broker 并返回 `stats`）；`GET /api/settings/analysis-queue` 不带参数时仍只返回设置、账本计数（含新增的 `analysis_queued`/`analysis_running`、最老 `queued` 等待秒数与 `stuck_*` 超时运行计数）、回填游标与 `runtime_attached`，供 Live 页等轻量读取使用。`PATCH` 与 `POST /api/settings/analysis-queue/reset-backfill` 的契约保持不变；可见性阈值固定为 30 分钟（响应中的 `stuck_running_threshold_seconds`），恢复命令的 `--older-than` 可单独指定候选年龄。

旧的 `parse_batch_size`、`parse_interval_ms`、`analysis_batch_size`、`analysis_interval_ms` 已从界面、API 与存储字段中移除：新流量解析和重分析没有轮询间隔可调。旧版本写入的 `analysis.queue` 行若仍带这些字段，读取时被忽略，保留字段继续生效，下一次保存只写现有字段。`analysis.queue` 的完整字段与 API 契约见 [异步消息与任务队列](./NATS_QUEUE.md)。

回填范围决定历史回填的成本：参考部署上 90% 的 cassette 是普通 SDK 调用，它们不可能声明工作目录，只扫声明者可省掉约九成 IO；`全部 trace` 用于覆盖尚未被 harness 分类器识别的客户端。

历史回填不是一个一次性任务：planner 每 30 秒检查一次（启动后立即执行一次），在水位不足时补一批，并按 `recorded_at` **从新到旧**推进，走到最旧的 trace 后自动标记完成。**游标**（`analysis.backfill` 的 `project_through`）是它能停下来的原因——没有游标的「缺项目行就回填」会让一条从不声明工作目录的 trace 每轮都被重新排队。游标是**终结水位**：只有本代开始后已经解析完成（`parsed`/`degraded`，或达到最大尝试次数后显式 `failed`）的 trace 才会被越过；仍在排队/运行或刚失败的 trace 会挡住水位并按预算重试，不会被静默跳过。切换「回填范围」会同时清空完成标记和游标，让新范围从最新的 trace 重新扫描（只清完成标记会留着旧水位而立即再次完成）；「重新回填历史」按钮同样清空游标后从最新的 trace 重新走一遍，只排队解析，不改动已归属的数据。没有 `scope`/`generation_started_at` 的旧格式游标在升级后首次运行时会被自动作废一次，并从最新 trace 重新扫描历史（已归属 trace 跳过），因此升级后的首次回填可能需要较长时间；有大量历史或使用 `全部 trace` 的部署应安排在低峰。

可靠性：任务消息与事件是 at-least-once 的，未 ack 的消息/事件在 NATS `AckWait` 到期后重投；处理期间由 JetStream 在途心跳保活，没有数据库租约、数据库 reclaim 或每 60 秒刷新 `updated_at` 的心跳。解析失败会按「最大尝试次数」重试（延迟重投），超过才记为 failed；关停时被打断的解析会归还账本队列并**回退这次尝试**，因此部署/关停不会消耗 trace 的重试次数。relay 以 `(updated_at, id)` keyset 按轮转方式扫描全部 `queued` 行（`limit` 只是每轮批量），所以历史积压不会因为超出 500 行窗口而永远漏发。进程被强杀后，未 ack 的解析/重分析消息/事件由 JetStream 重投；但若已达到消费组的最大投递次数、队列存储丢失或事件超过 7 天保留期，`running` 行可能不会自动恢复；遮蔽审计则不受事件丢失影响——待办行与 trace 索引同事务写入 `credential_mask_audit_pending`，由 `serve` 的待办 worker（2 秒间隔、每批 64 行，失败按指数退避重试）补写，`mask.audit` 事件只是低延迟触发。卡住的 `running` 行用 `trajecta analyze recover-stuck` 显式重新入队或标记失败（默认 dry-run，`--apply` 才写账本与操作审计，覆盖解析与分析两类任务）；该命令不会自动运行，系统也不会自动抢占正常长任务。其余恢复边界见 [异步消息与任务队列](./NATS_QUEUE.md)。当前只支持单实例；内存后端不持久，重启丢弃未消费状态；任务账本、消息流程与恢复边界详见该文档。

#### 关于 `/about`

关于页回答「这是哪个构建、它有没有更新」。它与 `/system` 并列在**系统**分组里，但不属于系统页：系统页报告的是机器，关于页报告的是构建本身，因此它没有管理员门槛——后端对未认证请求返回 401（与其它 Monitor 接口一致），任何已登录角色都可以打开。

页面读两个接口：

- `GET /api/about`：只读构建信息与配置摘要，**不发起任何外部请求**。字段包括 `name`、`version`（完整版本串，例如 `v3.3.1-2-g4e766d6`）、`base_version`（去掉 git-describe 后缀的标签，例如 `v3.3.1`）、`commits_since_tag`、`commit`、`build_date`、`branch`、`go_version`、`goos`、`goarch`、`repository`、`issues_url`、`releases_url`、`docs_url`、`license`、`license_url`、`update_check_enabled`，以及数据库可用时的 `install_id`。这些值在编译期由 ldflags 注入（见 `cmd/server/version.go` 与 Taskfile 的 `git describe --tags --always --dirty`），不是运行期探测出来的。页头右上角的 GitHub 按钮、页面里的仓库 / 发布记录 / 问题反馈 / 文档四个链接、以及侧边栏底部的版本号都取自同一个响应，改一处不会各说各话。
- `GET /api/version/latest`：只在读者按下「检查新版本」时请求，没有任何后台轮询，进程启动也不外联。它读取项目固定的 releases Atom feed `https://github.com/kingfs/Trajecta/releases.atom` 并比较版本。

页面本身只渲染 `name` 与标语、四项构建事实（`version`、`build_date`、`go_version`、`goos/goarch`）以及项目链接。`version` 已经包含发布标签与 commit（例如 `v3.3.1-2-g4e766d6`），因此不再把 `base_version` 与 `commit` 单独铺成两格；`branch` 和许可证也不在这一页重复。按下「检查新版本」打开一个弹窗，弹窗里只给当前版本与最新版本（以及一行状态），不再在页面上另起一个节重复构建信息。

发布检查配置：

```yaml
update_check:
  enabled: true
```

仓库地址与 release feed 是项目事实，不是部署配置，因此没有 `endpoint`，也没有对应的环境变量。旧配置里的 `update_check.endpoint` 不再读取，启动时会作为未知键警告并忽略。`enabled: false` 时 `/api/about` 的 `update_check_enabled` 为 false，页面**不画**那个按钮——不画一个按下去只会说「无法检查」的按钮。开关的环境变量是 `TRAJECTA_UPDATE_CHECK_ENABLED`。

选择 Atom feed 而不是 `api.github.com` 的 REST 接口，是因为未认证的 GitHub API 配额按出口 IP 计算（每小时 60 次），同一个代理后的多个部署会互相消耗；feed 是公开的发布列表，不带这个配额。请求带 8 秒超时、`Accept: application/atom+xml`、`User-Agent: Trajecta/<version>`，响应体读取上限 1 MiB。

`/api/version/latest` **总是返回 HTTP 200**，结果放在响应体的 `status` 里，取值与含义：

- `update_available`：远端有更新的版本，响应带 `latest_version`、`latest_name`、`published_at`、`release_url` 与截断到 6000 字符的 `notes`（feed 里的 HTML 会转成纯文本）。
- `up_to_date`：远端版本不高于当前构建。比较把 `latest <= current` 都算作最新——带 `commits_since_tag > 0` 的构建比最新发布**领先**，不是落后。
- `unknown`：某一侧的版本串解析不了（开发构建、非 semver 标签），因此无法比较。
- `no_release`：feed 正常返回，但里面没有任何 release。页面显示「项目尚未发布 GitHub Release」，这不是请求失败。
- `unavailable`：网络失败、超时、非 2xx、feed 无法解析，或最新条目没有版本标签。
- `disabled`：开关关闭。

比较只按 `vX.Y.Z` 的三段数字，忽略预发布后缀。响应里的 `cached` 说明这次结果是否来自缓存：成功结果缓存 10 分钟，**失败从不缓存**，因此上游恢复后下一次点击立刻能拿到结果。这个端点不验证任何东西、不下载任何东西、也不写入任何文件。

`unavailable` 的错误会尽量给出可操作的原因：无法连接 GitHub 时说明「could not reach GitHub」；带速率限制标记的 403/429 报告 `GitHub is limiting release checks from this network` 与重置时间（`X-RateLimit-Reset`）；feed 返回 404 时说明找不到项目的 release feed；其余 5xx 说明 GitHub 暂时不可用。GitHub 的 HTML/XML 错误正文不会回显到页面。

`install_id` 标识这套部署而不是某个浏览器，由服务端生成并存在 `app_settings.telemetry.install_id`，数据库不可用时省略。

旧配置里残留的 `telemetry:` 段会在启动时作为未知键警告并忽略，旧的 `TRAJECTA_TELEMETRY_*` 环境变量也不再读取。

## 兼容路由与详情路由

- `/` 重定向到 `/overview`。
- 合并掉的旧地址全部保留重定向，并且**保留原有查询参数**：`/requests` → `/traces`，`/sessions` → `/traces?tab=sessions`，`/analysis` → `/audit?tab=analysis`，`/tokens` → `/connect?tab=tokens`。
- `/channels`、`/channels/:channelID` 是渠道列表/详情；`/providers`、`/providers/:providerID` 重定向到对应渠道地址（保留查询参数）。
- `/routing` 是独立路由页（策略、限流、检查器），查询参数原样保留。
- `GET /api/catalog/providers` 返回编译进 `pkg/upstream` 的内置 provider preset（每协议 endpoint、auth、plan、模型发现信息，不含密钥）；创建渠道弹窗的「官方渠道」标签直接渲染该目录，点击 provider 即可选中并填入 endpoint/协议，API key 与模型仍可填写；选中项展示该 provider 的 `notes`（例如 Qwen 必须使用 `sk-sp-` key、Token Plan 与 Coding Plan 隔离）和 `no_list` 提示；「自定义渠道」标签不依赖该目录，手填 Base URL/key/协议/模型；旧的 `GET /api/provider-presets` 仍用于表单的 protocol/routing 默认值。
- 详情路由：`/traces/:traceID`、`/sessions/:sessionID`、`/models/:model`、`/channels/:channelID`、`/upstreams/:upstreamID`。
- 未匹配的路径重定向到 `/overview`。

## Trace 详情

一条 trace 有四个主标签页：会话 / 时间线 / 用量 / 原始数据；同一时刻只挂载正在读的那一个，会话里的工具调用 / 资源 / 审计是折叠区，时间线里的记录事件 / 轨迹 / 统计与原始数据里的请求/响应正文 / 协议是子视图，都只在打开时读取。标签条固定在页头下方（页头本身也是 sticky），因此在「会话」默认落到最后一轮、页面已经滚到底之后，切换标签仍然不需要先滚回顶部；页面滚动时内容从这条带子下面穿过。

- 会话：由 Observation IR 渲染出的对话。当一次 trace 的推理/工具循环很长时，连续的 reasoning / tool_call / tool_result 会折叠成一条「执行过程 · N 步」；默认只渲染消息，展开、定位或查找命中会自动打开对应的一段。超过 200 步的 trace 连很短的 work run 也折叠，因此一条 1,107 步、21k DOM 节点的真实 agent trace 默认只挂载 53 个步骤、约 2.5k DOM 节点；工具条上的「显示 X / Y 步」只计算已挂载的步骤，展开一段后 X 随之增长。顶层节点（`depth: 0`）各是一段以细线分隔的行、按 payload 顺序排列；行内的整棵子树都会被读进去——消息里的文本成为正文，工具调用成为行内的一个调用块（名称、`call_id`、参数），应答它的工具结果并进同一个调用块（按 `call_id` 配对），因此 OpenAI Chat 那种「调用写在 assistant 消息里」的记录也能正确显示，而不是显示成空行或原始 JSON。响应侧的两层嵌套（`$.choices[0]` → `.message` → `.content`）同样会被展开，行首的角色点与名称取自其中第一条带 role 的节点。失败的一步由错误标志、非零退出码或状态词判定并标红，`tool_declaration` 与 `usage` 不作为对话步骤。打开页面时默认落在最后一次「输入」上（`user` / `human` 角色的步骤或 `instruction` 节点），最新一轮输入与应答它的输出直接可见；URL 里的 `node=`、正在使用的查找与「只看失败」优先，不会被这个默认落点覆盖。右侧常驻一条窄导航轨（随页面滚动保持在视口内，≤720px 时隐藏）：顶部箭头跳到最早的消息、底部箭头跳到最末一条，中间的刻度是每一轮输入在正文里的真实位置（不是等距编号），点击跳到该轮。工具条可以查找文本（消息、参数、输出，见下条）、只看失败、全部展开/收起、切换 Markdown，并显示「已显示 / 总数」；查找不再隐藏步骤，只有「只看失败」会筛选，且筛选不改变步骤编号。≤720px 时导航轨没有位置可放，它的两个跳转（最早 / 最新）改由工具条上的按钮承担，因此手机上仍能一键回到开头或跳到最新一轮。
- 时间线：三个子视图。记录事件是原来的事件流（事件类型、时间、状态/方法、URL、header/body 字节数与 `attributes` 里的路由决策与失败原因）；轨迹与统计复用上文按需步骤模型，窗口与翻页规则相同。`?tab=request&focus=timeline*`（旧会话失败上下文的链接）落到这里的事件子视图。
- 原始数据 → 协议：解析结果分成「请求解析」与「响应解析」两棵树，默认折叠，因此长请求只占顶层几个键的高度，响应侧不用翻到页尾才看得到。每行是 payload 里的一个值，行上带解析器给它的名字（`message`、`tool_call`、`tool_result`…，角色跟在后面），有文本的节点直接在行上显示那句文本（消息正文、工具名），没有名字的节点按值本身的形态标注（`future_item`、`object`、`array`…），不会出现无意义的 `unknown`。点开一行展开它，点行本身则用弹窗（蒙版）显示该值：弹窗标题是 JSON 路径，内容仍是可继续点开的同一棵树，解析器读不出 JSON 的载荷（错误响应体、流分片）按原始文本显示。请求侧是整段已解析历史（每一轮消息、内容块与工具声明），响应侧是本次响应的推理、工具调用与最终输出；此前只渲染响应树，因此一整个会话看起来像是只解析了最后一轮。
- 会话 → 工具调用折叠区：请求声明的工具，每个工具占满一整行（名称、来源、调用次数或「未调用」、描述），右侧不留空白列。工具多于 3 个时面板顶部出现按名称/描述筛选的输入框，没有匹配项时给出空状态而不是空列表。点击行打开工具定义弹窗（960px 宽）：参数按 JSON Schema 描述的表单展示——每个参数一行，给出名称、类型、必填/选填、描述，以及枚举取值、默认值、格式、范围、`additionalProperties: false`，嵌套对象与数组元素缩进在声明它的那一行下面；原始 JSON Schema 仍保留在同一弹窗的折叠块里，供表单画不出的关键字查阅。调用次数大于 0 时该行另有「查看 N 次调用」按钮，打开更宽的弹窗（1180px）逐条列出调用输入与按 `tool_call_id` 配对到的输出。这一块原本是「请求信息」的最后一张卡片，左列选工具、右列显示概览，而右列在常见情况下（工具没被调用、或定义只有一段 schema）几乎是空的。
- 会话 → 审计折叠区：这条请求被替换的凭据（`GET /api/secret-masks?trace_id=`，真值与发往上游的假值成对列出，带偏移、长度、置信度与落盘形态），下面是确定性 findings；每一项给出可读的定位（`$.input[4] · tool result · tool`），点「定位」会在当前 trace 的会话页展开对应步骤，并把该发现实际命中的字节高亮出来（身份证号、凭据、危险命令等可判定跨度的类别；工具错误、安全拦截这类整节点判断仍只定位步骤）。匹配值按需重算、只在这次读取中返回，不写回 findings 表，URL 只带节点锚点，避免把号码或凭据放进地址栏与浏览历史。替换对排在发现项之上，因为「哪些字节离开了这台机器」是请求自身的事实，而 finding 是检测器的判断。每条替换的原始值后面有一个定位按钮：点击会在当前 trace 的会话页展开所有包含该原始值的步骤，并高亮每一处匹配；匹配值是本次读取从 cassette 现查的，不写回审计表，也不进入 URL（原始凭据不应出现在地址栏与浏览历史），服务端找不到时提示「当前解析中找不到这个原始值」。没有命中凭据规则时该卡片显示空状态，不会因此隐藏 findings。标签页上的计数是替换事件与 findings 的合计，与列表行的审计标签同源；只有替换、没有 finding 的请求也会显示数字。同一个值在多个节点重复出现时，findings 按 `match_hash` 合并为一张卡（卡内列出每个可跳转的位置，逐个可定位）：analyzer 先折叠消息节点与其文本 part 的父子重复，审计读再跳过 analyzer 已证明同值的 XIR 项，因此「N 个位置」就是 N 个能跳到的步骤；卡片数由 findings 面板自己标注，标签页计数仍是逐事件的合计。同一 original 的多条替换记录按 `value_hash` 合并为一张卡并列出全部偏移。
- 会话 → 资源折叠区：本次交换中模型工具调用访问过的本地路径与 URL（`GET /api/traces/{id}/resources`），按值去重，以目录树呈现：本地路径按根分组，URL 按域名 / IP / 主机名分类后按 authority 与路径分层，数字是该节点及其下级的出现步骤数；展开/折叠规则与目录树组件一致。悬停叶子名称右侧的定位按钮会在当前 trace 的会话页展开检出该值的对话轮次并高亮该值，用于核对识别结果。只记录访问对象，不保存文件内容；跨请求的全局「质量 → 资源」目录页已移除（后端 `GET /api/resources`、`POST /api/resources/backfill` 仅保留为 API，无 UI 入口）。历史 trace 还没有索引时显示空状态与「解析资源」按钮，按钮触发一次 reparse 写入索引。
- 用量：已选路由目标、路由决策、上游健康、请求工具与延迟/TTFT/Token 吞吐/缓存比例等本次请求自身的事实。原来的记录事件流移到时间线的「记录事件」子视图；事件的 `timeline_items` 树仍不展开，因为它复述的正是「会话」与「工具调用」折叠区已经给出的内容。
- 原始数据 → 请求 / 响应正文：只有原始 HTTP 请求/响应字节与 headers。它不再承载统一事件时间线。面板头部的搜索框按行做大小写不敏感的子串过滤，只改变显示，不修改已记录内容，也不影响完整 `.http` 下载；列头显示匹配行数。正文默认只渲染前 16000 个字符，点击「显示」后最多展开到 200000 个字符，搜索时最多展示前 2000 条匹配行；超过任一上限会在正文下方提示改用 `.http` 下载查看完整内容。

会话工具栏的搜索框是**查找器**，不是筛选器：输入后在所有已渲染的消息、工具参数与输出里做大小写不敏感的子串匹配，`N / M` 显示当前第几处/共几处，按钮或 `Enter` 跳到下一处、`Shift+Enter` 上一处、`Esc` 清空；`Ctrl/⌘+F` 在会话标签页内聚焦查找框（弹模态框时不接管，留给浏览器原生查找）。命中所处的长步骤会自动展开；右侧竖轨在输入轮次刻度之外叠一层命中圆点，位置按命中在会话中的真实偏移计算，点击圆点直接跳到该处，当前命中用描边标出。滚动条刻度本身无法画在浏览器原生滚动条上，这条竖轨就是等价物。查找命中用 `content-find` 标出，与定位高亮的 `content-hit` 分开：定位仍是精确值 + 独立边界，查找是普通子串匹配；`hl`/定位值存在时先不显示定位高亮，清空查找后恢复。

会话的定位锚点是每个节点的地址：`trace#<traceID>#node#<nodeID>#path#<JSON 路径>`。审计行、质量页的发现项列表和概览的高风险队列都用它跳转，点击后进入 `/traces/:traceID?node=<锚点>`，页面会滚动到对应步骤、短暂标记并展开被折叠的长文本。锚点落在步骤内部（消息里的调用、并进调用块的结果）时同样定位到承载它的那段步骤。带 `hl`（资源定位）或命中值（finding 定位）时只高亮匹配的字节，不再给整个步骤描边，避免读成「整条消息都命中」；没有可高亮的值时才保留整段定位提示。`node=` 接受四种写法：裸节点 ID、`$.input[159]` 形式的 JSON 路径、`trace#<id>#node#<nodeID>` 和完整的证据路径；`node_id` 为空的「整条 trace」级 findings 也能正确落到会话顶部。

详情页头部在 endpoint / provider 标签旁显示同一枚 harness 标签，并列出该请求的能力/SDK 标签（`capability:streaming`、`capability:responses-api` 等，已本地化；冗余的 `harness:`/`kind:` 标签不重复显示）。这些字段来自 cassette prelude 的 `header.meta`。

可执行动作：

- `Refresh analysis`（`POST /api/traces/:id/reanalyze`）：从本地 cassette 重新生成 Observation 和 findings，仅在自动处理异常或结果明显不对时使用。
- `Repair stats`（`POST /api/traces/:id/repair-usage`）：从本地响应重新抽取 usage/token 统计，仅在 token/cost 统计缺失或错误时使用。

Deep link 支持 query 参数 `tab`（`conversation`、`protocol`、`trajectory`、`stats`、`tools`、`audit`、`resources`、`request`、`raw`）、`node`、`from_session`、`view`（`sessions` / `requests`）和 `focus`（`failure`、`timeline`、`timeline_error`、`observation`、`request`、`response`）。`focus=observation` 落在「协议」标签页并把解析面板滚到视口内、加一圈强调描边，这是解析失败通知里那条链接的目标。`tab=timeline` 与 `tab=performance` 是旧地址，分别按 `conversation` 与 `request` 处理。当 trace 携带 Responses audit id，或后端能通过 `upstream_exchanges.trace_id` 反查到 audit id 时，页头动作区显示 `Responses audit` 入口，跳转到 `/audit` 中同一条请求链路。

## Responses function executors

`GET /api/responses/function-executors` 返回当前进程的 server-side function executor 摘要，供「系统 → 服务端工具」标签页使用；响应不返回 `static_response` 的 output 或 `external_command` 的 command 等敏感内容。

`POST /api/responses/function-executors` 是 Monitor 的写入口：默认 `validate_only=true`，只返回归一化摘要和 warnings（dry-run，不写审计行）；`validate_only=false` 时把非敏感 overlay 持久化到应用库 `app_settings`，并热更新当前进程的 executor registry，后续新请求生效。持久化写入与成功审计行在同一个 `ConfigurationTransaction` 提交，记为 `settings.function_executors.update`（只记录 enabled/timeout/max_result_bytes/redaction 与执行器数量，不记录 command/args/env/静态输出/工作目录）。字段、redaction 与进程约束语义见 [本地 Responses Runtime](./RESPONSES_RUNTIME.md)。

## 管理操作审计（API / CLI / Monitor）

管理操作审计（#120）现在记录管理员/敏感管理写操作：谁在什么时候、从 Monitor、CLI 还是 MCP、对哪个目标、做了什么、成功/失败/被拒绝。它是 `operation_audit_logs` 表（append-only，规则与字段见 [架构](./ARCHITECTURE.md) 的存储边界一节），与 LLM 流量审计（请求/响应审计、凭据替换审计、findings）和通知型 `system_events` 相互独立。查询面包括 admin-only API、CLI 查询命令、MCP 查询工具与 Monitor 系统页的「操作审计」标签：

`GET /api/operation-audits`（admin-only；未认证 401、非管理员 403）返回最新在前的操作审计行。查询参数：`since`/`until`（RFC3339 时间或 UTC 日期；日期形式的 `until` 含当日日终）、`actor`（`actor_username` 精确匹配或数字 `actor_user_id`）、`action`、`target_type`、`target_id`、`outcome`（`success`/`failure`/`denied`）、`source`（`monitor`/`cli`/`mcp`/`system`）、`q`（只搜索安全标识列）与 `limit`（默认 50、上限 200）、`cursor`（keyset 翻页）。响应为 `items`（含 `id`、`occurred_at`、`source`、`actor_*`、`action`、`target_*`、`outcome`、`error_code`、`http_method`、`route_pattern`、`request_id`、`client_ip`、`user_agent`、`change_summary` 对象与 `created_at`）、`total`、`limit`、`next_cursor`、`has_more`、`refreshed_at`；未知 `outcome`/`source`、非法时间/游标/limit 或 `since > until` 返回 400，除 GET/HEAD 外的请求返回 405。`q` 对动作、操作者、目标、`route_pattern`、`error_code`、`request_id`、`client_ip` 等安全列做前后通配的 `LIKE` 并每页执行 `COUNT(*)`，表变大后会全表扫描；请优先用 `since`/`until`/`action`/`outcome` 等条件收窄。`trajecta audit operation-audits`（别名 `operations` / `op-audits`）是离线 CLI 镜像，支持同一组过滤、`--limit` 与 `--cursor`，输出标准 `audit.operation_audits` envelope；MCP `query_operation_audits` 复用该 admin 路由；Monitor 系统页「操作审计」标签只读展示同一响应，支持来源、结果、操作者、动作、目标、关键词、UTC 日期与 limit 过滤及游标「加载更多」。显式清理只通过 `trajecta db cleanup operation-audits --before <时间>|--days <天> [--apply]` 手动触发（默认 dry-run，`serve` 不调度、配置本身不删除）；`trajecta export`/`import` 会整表携带该表（按 `id` 只追加缺失行，已有审计行不更新/不删除）。

**覆盖的写点（#120）**：Monitor 的用户/个人 Token（登录会话 token 不记 `auth.token.create`）、渠道/渠道模型/模型别名、渠道与检测插件开关、路由/网络代理/分析队列/速率告警设置、`POST /api/responses/function-executors` 的 `validate_only=false` 持久化、渠道探测写回与初始标记重置；渠道额外 API Key 的增删改与排序记为 `channel.credential.create`/`update`/`delete`/`reorder`（create/update/delete 的 target 为 `channel_credential` + `<channelID>/<credentialID>`，label 取名称或 ID；reorder 的 target 为 `channel` + channelID；摘要只含 credential id/name/enabled/key_replaced/position/credentials_updated/deleted/credential_order 等安全字段，其中 `credential_order` 保留请求顺序，其他列表排序并截断最多 50 项，不含 key）；120b 新增 secret mapping 删除、secret suppression 增删、project aliases 增删、resources/projects backfill、batch 与单条 trace/session reparse/repair-usage/reanalyze、`provider-probe/report/apply`、`provider-model-detect`。CLI 审计：所有 `auth` 写命令、`export`、`import --apply`、`db cleanup requests|retention --apply`、`db cleanup operation-audits --apply`（清理本身追加一条审计行）、`db migrate up|optimize-indexes`（实际应用时）、`db secret rotate`、`db secret-mapping delete|prune|compact --apply`、全部 `analyze` 写命令、`layout apply`/`layout sanitize-paths`（实际应用时）与 `provider probe-apply`。MCP 审计：`reanalyze_trace`/`reanalyze_session` 每次调用追加一条 `source=mcp` 行（含 API-token actor、request id、方法、路由模板、客户端 IP/user agent）。同范围 Monitor 写请求的未授权、越权、校验失败、不存在/冲突、服务端失败（含 handler panic）也会留下 `denied`/`failure` 记录；仅 2xx 记为 `success`，3xx 不记成功；GET/HEAD 等读请求与 dry-run/`validate_only=true` 不产生审计行。成功配置写与其审计行在同一个 `ConfigurationTransaction` 提交（provider probe apply/model detect 同）；非事务写入与 CLI/MCP 写入为写后短写，审计写失败只记 warning、不改变业务结果/退出码（非原子窗口见架构）。

**明确未覆盖（不产生审计行）**：`POST /api/analysis/jobs/{id}/cancel`；`POST /api/events/read-all` 与 `POST /api/events/{id}/read|resolve|ignore`；登录签发的 `monitor-login` 会话 token；`POST /api/playground/run`（调试台走数据面录制，结果记录在 trace 与 cassette 中）；`POST /api/responses/function-executors` 的 `validate_only=true` dry-run；只读探测/测试/沙箱路由（`provider-probe`、`provider-probe/report`、`provider-model-test`、`detector-plugins/secretmask/test`）；只读 CLI 命令与 dry-run（`status`、`list`、`stats`、`layout plan`、`provider probe/report` 等）；`db summary rebuild sessions`；以及历史一次性迁移工具 `upgrade` 与 `cassettes reconcile/rewrite/archive`。

**安全口径与边界**：绝不记录密码、密码哈希、完整 Token、API key、代理 URL/凭据、请求/响应体、原始 path/query 或任意错误文本；`route_pattern` 是归一化路由模板，`target_id`/`target_label` 是从匹配路径解码并截断的资源标识，query 只用于过滤且不写回。`change_summary` 只保留白名单字段（例如 `enabled`、`role`、`models_added`、`provider_preset`、`allowed_models`、`rpm_limit`、`credential_id`、`credential_name`、`credential_order`、`credentials_updated`、`key_replaced`、`position`，代理只记是否已配置的布尔值）；`credential_order` 保留请求顺序，其他白名单列表排序并截断最多 50 项，字符串截断到 128/256 runes；个人 Token 只记 id、名称、scope 与 12 字符展示 prefix（不记明文/hash），空名称规范为 `api-token`；用户只记名称/角色/启用状态与是否重置密码；secret mapping/suppression 只记序号/规则名，不记真值/假值/备注；provider/analyze/layout/cleanup 只记安全计数/布尔/标识与有界 basename。表上没有普通管理 API 的修改或删除入口；append-only 是应用层约定：store 暴露 `InsertOperationAudit`/`ListOperationAudits` 与仅供显式清理命令使用的 `CountOperationAuditsBefore`/`DeleteOperationAuditsBefore`，ent 生成器仍会生成 `OperationAuditLog.Update/Delete` builder，数据库没有 trigger/约束，由 `internal/store` 的 `TestOperationAuditRemainsAppendOnlyInProductionCode` 守卫（除上述方法与 SQLite schema 升级 hook 外不允许新增 `*Store` 方法；`DeleteOperationAuditsBefore` 只允许在 `internal/cli/db_cleanup.go` 调用）。清理只由 `db cleanup operation-audits --before|--days [--apply]` 显式触发（默认 dry-run、不自动删除）；审计表随 export/import bundle 整表迁移且导入不覆盖已有行。

**非规范路径**：只有在落入审计前缀的写请求使用**会改变段结构**的编码路径——编码 `/`（`%2F`/`%2f`）、编码的 `.`/`..` 段、空段、尾斜杠、控制字符（`%00`/`%7F`）或反斜杠（`%5C`）——时，才会在进入路由和鉴权前直接返回 404，不写回也不产生审计行（admin、viewer、未认证结果一致，不会出现绕过的成功行或错配目标行）。字面 `//`、`.`、`..` 由外层 `http.ServeMux` 先归一并 307 重定向，未跟随重定向的请求没有写回也没有审计行；认证后的规范目标写请求照常审计。无害的百分号编码（例如标识符/静态路由词中的 `%3A`、`%20`、`%70rimary`、`%63hannels`、`%6dodels`）分类器与 handler 只解码一次、结果一致，照常执行并记录解码后的 action/target：渠道详情 `PATCH /api/channels/team%3Aprod`、模型子路由 `PATCH /api/channels/team%3Aprod/models/m1`（含 Model 段编码斜杠 `%2F`）与模型别名详情都按单次解码的 ID 寻址；双编码别名 `mal%253A1` 指向字面 ID `mal%3A1`，成功/失败审计行的 target 也一致为 `mal%3A1`。该判定同时覆盖 120b 新增的 secret mapping/suppression、project aliases、backfill、trace/session/analysis reanalyze、provider probe apply/model detect 前缀。`POST /api/sessions/{id}/reanalyze` 已纳入审计：编码 session ID 照常解码执行并审计，尾斜杠按结构性非规范路径 404 且不产生 job/审计行。非审计路由 `POST /api/models/{model}/spec-lookup`（模型名含 `/`/`:` 的编码形式）保持既有行为。合法模型名中的编码斜杠是审计前缀内的结构性例外：`/api/channels/{id}/models/{model}` 的 `{model}` 作为单个转义段可携带 `%2F`（例如 `vip%2Fdeepseek-v4-pro`），但点段、空段、反斜杠、控制字符和尾斜杠仍被拒绝，并正常记录 `channel.model.update`/`delete`。

## 排障建议

请求失败时按顺序查看：

1. trace detail 的会话、时间线与用量，以及原始数据的请求/响应正文。
2. trace 中的 routing context，或用 `/routing` 的检查器做 dry-run。
3. Events 页面是否有 parser / analyzer / router / upstream 事件。
4. 模型与渠道页面确认模型启用状态和渠道健康。
5. 只有在派生结果明显不对时才运行 `Refresh analysis`；Token 统计异常时运行 `Repair stats`。

## 前端与开发入口

Monitor 是嵌入二进制的 SPA，源码在 `web/monitor-ui`，生产部署不需要额外 Node 进程。构建、类型检查、lint、单元测试与浏览器测试入口见 [开发与测试](./DEVELOPMENT.md#前端开发与-ui-测试)。

### 主题

账号面板里的主题单选组提供深色、浅色、跟随系统三个选项。保存的是偏好本身，键为 localStorage 的 `trajecta.monitor.theme`，取值可能是 `dark`、`light` 或 `system`；`applyTheme()`（`src/lib/theme.ts`）把 `system` 用 `matchMedia("(prefers-color-scheme: dark)")` 解析成实际主题，只把解析后的 `dark` 或 `light` 写进 `<html>` 的 `data-theme`，因此 `data-theme` 从不出现 `system`。`index.html` 引用的同源 `theme-init.js` 在样式表加载前做同一件事（CSP 不允许内联脚本），这是页面加载时不再先闪出另一个主题的原因；`watchSystemTheme()` 监听 `matchMedia` 的 `change` 事件，让 `system` 偏好在页面打开期间继续跟随操作系统。

因为 `data-theme` 始终是实际主题而不是偏好，CSS 只需要两组规则——深色写在 `:root, :root[data-theme="dark"]`（属性缺失时就是深色），浅色写在 `:root[data-theme="light"]`——不需要第三份写在 `prefers-color-scheme` 媒体查询里的浅色主题；Tailwind v4 侧对应的是 `src/styles/tailwind.css` 里的 `@custom-variant dark`，所以 `dark:` 工具类也只有一个选择器。

## 非目标与未实现

- 协议转换默认开启（`router.selection.protocol_conversion: true`），默认引擎为 XIR，原生候选始终优先；仅当没有可选原生候选时，对非流式 chat/messages/gemini 请求兜底转换。`/v1/responses` 不走转发转换，可原生直通或由本地运行时处理；流式转换不支持。具体能力与限制见 [协议转换](./PROTOCOL_CONVERSION.md)。
- Monitor 没有用户管理界面：用户由 `auth init-user`、`auth reset-password`、`auth create-token` 等 CLI 命令创建和维护，界面只支持修改自己的密码。
- 管理操作审计提供 admin-only `GET /api/operation-audits` API、CLI `audit operation-audits` 查询、MCP `query_operation_audits` 与 Monitor 系统页「操作审计」标签；显式清理仅 `trajecta db cleanup operation-audits --before|--days [--apply]`，`serve` 不自动调度。未覆盖写点见上文列表（analysis job cancel、events 状态、只读探测/测试/沙箱、只读 CLI 与 dry-run、`db summary rebuild sessions` 与历史一次性迁移工具）。
- Monitor API 不接受个人 API token；个人 token 面向 proxy 与 MCP。
- 渠道、模型和别名始终由 Monitor 写入应用数据库；不存在 YAML 只读模式。
- 写接口不接受 `output`、`command`、`args`、`env` 等敏感可执行字段，Monitor overlay 不能创建新的可执行 command；字段语义见 [本地 Responses Runtime](./RESPONSES_RUNTIME.md)。
- `external_command` 只有轻量进程约束（工作目录、绝对 command、允许目录、拒绝 root），不等同于容器或 namespace 沙箱。
- Monitor 不轮询上游、也不做后台外联：版本检查只在读者按下按钮时发生；匿名装机上报已整体移除（见「关于 `/about`」）。Monitor 没有管理员界面之外的版本管理能力，也不下载或安装更新。
- 管理面访问统计（Monitor HTTP / MCP / CLI 各路由的调用计数、成功率、延迟）未实现：概览「API 使用质量」与 `GET /api/usage/*` 只统计数据面的客户端可见调用（#121）；按 Token 归因与成本统计同样未实现。请求体大小分布不在端点使用质量中，由只读命令 `trajecta stats body-sizes` 单独提供（见上文与 [存储与部署](./STORAGE_AND_DEPLOYMENT.md)）。

## 相关文档

存储与部署 `./STORAGE_AND_DEPLOYMENT.md`、Postgres 运维 `./POSTGRES_OPERATIONS.md`、路由与凭据 `./ROUTING_AND_CREDENTIALS.md`、观测与审计 `./OBSERVATION_AND_AUDIT.md`、Responses runtime `./RESPONSES_RUNTIME.md`、MCP 使用 `./MCP_GUIDE.md`。

架构 `./ARCHITECTURE.md`、实现状态 `./IMPLEMENTATION_STATUS.md`、协议与渠道 `./PROTOCOLS_AND_PROVIDERS.md`、协议参考 `./protocol-reference/README.md`、代理接入示例 `./PROXY_USAGE_EXAMPLES.md`、开发命令 `./DEVELOPMENT.md`、文档总入口 `./README.md`。
