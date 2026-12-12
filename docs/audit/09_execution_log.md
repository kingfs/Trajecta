# 09 执行记录（Execution Log）

> 记录 `09_task_checklist.md` 的**执行事实**：每个任务的状态、提交、可复跑的验收命令与结果、偏差与阻塞。
> 清单回答"要做什么"，本文件回答"做到哪、凭什么说做到了"。
> 状态：✅ 完成（已提交）/ 🚧 进行中 / ⛔ 阻塞 / ⏭️ 跳过（条件项）。

## 更新协议

1. **每完成一个批次**：在 `09_task_checklist.md` 勾选对应任务，然后在本文件对应批次表里逐行补 `提交` 与 `验收证据`，最后单独提交一次本文件（或随批次最后一次提交）。
2. **证据必须可复跑**：写命令与结果摘要，不写"已验证/应该通过"。命令失败仍要如实记录并置为 🚧/⛔。
3. **偏差同日登记**：与清单原文不同（范围调整、验收方式变化、工具不可用）写进 §偏差登记，并回改清单原文，禁止只在聊天里说明。
4. **批次完成时**：更新 §总览的已完成计数与"最近提交"，并写一句批次结论（可进入下一批次 / 有条件进入）。
5. **执行者不改清单勾选**；勾选与本节由集成负责人（本会话）统一维护，避免并行冲突。

## 总览

| 批次 | 任务范围 | 数量 | 状态 | 最近提交 | 结论 |
|---|---|---:|---|---|---|
| B0.1 安全网 | `0.1`–`0.10` | 10 | ✅ | `768f844d` | 契约套件 7 组进 CI，可继续 |
| B0.2 基线 | `0.11`–`0.15` | 5 | ✅ | `328ea0f4` | 数据/性能/UI 度量基线入库，可继续 |
| B0.3 减法 | `0.16`–`0.20` | 5 | ✅ | `b0706022` | 死组件/死依赖/telemetry/死表引用清零 |
| B0.4 弃用与计数 | `0.21`–`0.27` | 7 | 🚧 | `a3ac7a5e` | 5/7；余 0.26、0.27 |
| B0.5 解码收敛 | `0.28`–`0.33` | 6 | ⏳ | — | 待 B0.4 |

**累计**：25 / 183 完成（Phase 0：25 / 52）。

## B0.1 安全网（`0.1`–`0.10`）✅

| Task | 状态 | 提交 | 验收证据 | 备注 |
|---|---|---|---|---|
| 0.1 | ✅ | `36eafce4` | `go test ./internal/testgolden -count=1` 8/8；`-race` 通过；`go build ./...` 退出 0 | 新增测试期包 |
| 0.2 | ✅ | `ef431cef` | `go test ./pkg/replay -run TestGolden -count=1`；V3/V2 各 5 个夹具；Transport 路径单独断言 | V2 为 2 KiB header |
| 0.3 | ✅ | `19f08889` | `go test ./internal/recorder -run TestCassetteBytesGolden -count=1` 与 `-count=20`；`-race` | full + minimal 两种 prelude |
| 0.4 | ✅ | `446aae75` | `go test ./internal/proxy -run TestSSEOrderGolden -count=1`；`-race`；`-short` 整包 | chat 帧序 + Responses 加密内容原样 |
| 0.5 | ✅ | `7d3edae8` | `go test ./internal/monitor -run TestAPIGolden -count=1`；10 个 golden；两次 `-update` 产物一致 | trace id 为随机 UUID，快照里置 `<volatile>` |
| 0.6 | ✅ | `e0f9e93b` | `go test ./internal/mcpserver -run TestToolSchemaSnapshot -count=1`；`jq '.tools\|length'` = 22 | — |
| 0.7 | ✅ | `06a76dc2` | `go test ./internal/cli -run TestCLIContractSnapshot -count=1`；5 组 help + 5 组 JSON 错误 + 退出码表（3） | — |
| 0.8 | ✅ | `9c7d4fef` | `go test ./internal/proxy -run TestErrorCodeSnapshot -count=1`；8 个快照（OpenAI/Anthropic/Gemini/Ollama） | — |
| 0.9 | ✅ | `5314b783` | `bunx playwright test tests-real/route-smoke.spec.js --config playwright.real.config.js` 8/8；快照 `sessionSeeded:false` | 偏差 D1 |
| 0.10 | ✅ | `768f844d` | `task test:contract` 7 组 OK；改坏一条 golden 后退出码 1，恢复后绿 | — |

## B0.2 基线（`0.11`–`0.15`）✅

| Task | 状态 | 提交 | 验收证据 | 备注 |
|---|---|---|---|---|
| 0.11 | ✅ | `ec65931d` | `go test ./internal/benchmonitor -count=1`；全量 18,000 trace / 180 会话实测 5.1s | 固定 seed；内容哈希排除随机 trace id |
| 0.12 | ✅ | `48bd3afb` | `task bench:monitor` → `out/latest.json`（4 端点、scale=100）；`-benchtime 1x` 可运行 | `out/` 已 gitignore |
| 0.13 | ✅ | `c690c0e0` | `TestBaselineShape`/`TestBaselineBudget` 绿；p95 +30% 时失败、恢复后绿；无报告 skip | 阈值 20% |
| 0.14 | ✅ | `52b5f1a6` | `TestDistribution` 绿；全量产物：18,000 cassette、p50 1280B、180×100 step | `distribution.json` 入库 |
| 0.15 | ✅ | `328ea0f4` | `task ui:measure`；desktop 1925 / mobile 4275、LCP 360ms、入口 JS 19 KB gzip；两次高度差 0% | 偏差 D3（bun install 不进任务） |

## B0.3 减法（`0.16`–`0.20`）✅

| Task | 状态 | 提交 | 验收证据 | 备注 |
|---|---|---|---|---|
| 0.16 | ✅ | `55a756b2` | 5 个组件删除后 `bun run typecheck/lint/test:unit` 全绿；`vite build` 到 `/tmp` 成功 | 保留 markdown-block / ChartsImpl |
| 0.17 | ✅ | `66129480` | `package.json` 0 命中；安装后四项前端检查全绿；`@tanstack/react-virtual` 保留 | 偏差 D2（lock 去重） |
| 0.18 | ✅ | `c63c6ae7` | `go test ./internal/config ./internal/monitor` 绿；含 `telemetry:` 的旧配置 `config inspect` 退出 0；`go build ./...` 绿 | `config.yaml` 同批移除（偏差 D4） |
| 0.19 | ✅ | `fe2d545e` | 前端 typecheck/lint/unit/build 全绿；docs 仅剩"已移除"事实描述 | — |
| 0.20 | ✅ | `b0706022` | `go test ./internal/store ./internal/legacymigrate ./internal/transfer ./internal/cli` 绿；parity 白名单登记两表；非 legacymigrate 引用 0 | Postgres 历史迁移保留 |

## B0.4 弃用与计数（`0.21`–`0.27`）🚧

| Task | 状态 | 提交 | 验收证据 | 备注 |
|---|---|---|---|---|
| 0.21 | ✅ | `a47d1552` | `go test ./pkg/xir/schema -run TestStructureDoc -count=1`；生成 43 节点/18 挂点/4 张表的 `docs/XIR_STRUCTURE.md` | 文档与代码同测，手改会红 |
| 0.22 | ✅ | `d7ae0f3c` | 前端 typecheck/lint/unit/build 全绿；route-smoke 8/8，`/audit` tabs 7→6 | 同步删除 `lib/xirStructure.ts` 与它的单测 |
| 0.23 | ✅ | `9bc6756f` | `go test ./internal/monitor -run TestXIRStructure -count=1`；断言 Deprecation/Sunset/Link 与原 JSON 形状 | 窗口 `2027-06-30` |
| 0.24 | ✅ | `9d40a7bd` | 占位 dist 下 `go build ./...` 通过、monitor 包测试通过（embed 测试 skip）；`bun run build` 后同批测试 PASS；`git ls-files dist` 仅 index.html | CI 移除 bundle 校验，构建前置已存在 |
| 0.25 | ✅ | `a3ac7a5e` | `go test ./internal/usagecounter -count=1` 与 `-race`；flush 幂等、pattern 求和、并发 50 正确 | 偏差 D5 |
| 0.26 | ⏳ | — | — | 6 个弃用端点接入计数 |
| 0.27 | ⏳ | — | — | EventsPage 6 条中文补 i18n |

## 偏差登记

| # | 任务 | 偏差 | 原因 | 处置 |
|---|---|---|---|---|
| D1 | 0.9 | smoke 改为真实 fixture server 套件（`tests-real/`），会话路由暂以 `/events` 顶替 | fixture server 不 seed 会话；真实服务比 mock 强 | 已回改清单 0.9 验收；Session 批次补 fixture 后自动切回 |
| D2 | 0.17 | `bun.lock` 除移除三项外，同范围 `@radix-ui/*` 补丁版本重新去重 | bun 重新解析 | 清单改为"禁止无关版本范围变更"，PR 说明逐条列出 |
| D3 | 0.15 | `ui:measure` 任务内不跑 `bun install` | 受限环境下 bun 写临时目录被拒 | 文档写明先 `bun install`；CI 已单独安装 |
| D4 | 0.18 | `config/config.yaml` 的 telemetry 段并入 0.18 | `TestShippedConfigsHaveNoUnknownKeys` 要求同批移除，否则批次不可绿 | 清单 0.19 范围改为仅前端 schema + 文档 |
| D5 | 0.25 | 计数器落在新包 `internal/usagecounter/`，不是 `internal/monitor/` | `internal/proxy` 也要计数，而 proxy 不能 import monitor（依赖方向） | 已回改清单 0.25 路径与验收命令；monitor/proxy/cli 共用 |

## 环境与阻塞（持续更新）

| 项 | 状态 | 影响 | 处置 |
|---|---|---|---|
| `golangci-lint` / `staticcheck` 本地二进制 | 不可用 | 由 Go 1.26 构建，模块目标 1.27 | 以 `go vet` 为替代证据，CI v2.15.0 补跑；不记为通过 |
| `TRAJECTA_TEST_POSTGRES_DSN` | 未设置 | Postgres 集成/迁移测试 skip | 涉及任务需 CI 或操作者提供 DSN |
| 外网 / 私有 goproxy | 不可达 | 不能新增依赖 | 一律使用现有依赖 |
| Playwright 浏览器 | 可用 | — | `~/Library/Caches/ms-playwright` |
| 前端依赖 | 已安装 | 此前 `node_modules` 不完整导致假红 | `BUN_INSTALL_CACHE_DIR=$PWD/.bun-cache bun install`，缓存目录已删 |

## 下一步

- **B0.4 收尾**：`0.26` 把 6 个弃用端点接到 `internal/usagecounter`（proxy 的 Ollama show/tokenize、monitor 的 resources 与 xir、CLI export/import），`0.27` 补 EventsPage i18n。
- **B0.5（`0.28`–`0.33`）**：全量解码点收敛（X-02），随后进入 X-01 两段式事务（`0.34`–`0.38`）。
