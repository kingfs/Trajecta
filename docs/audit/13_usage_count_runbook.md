# 30 天零调用计数运行手册

本文是 Task 0.25 的操作手册：**在删除任何已废弃的 API / CLI / 页面前，用 30 天真实调用计数证明它已经零调用**。计数由 `internal/usagecounter` 写入 `system_events`，本手册只读不写。

> 决策记录：2026-12-13 用户决定「代码层面先完成，30 天计数由用户在具备生产数据的环境执行」。因此 3.46–3.52 的**删除动作**在拿到本手册的结论前不执行。

## 1. 数据是怎么来的

- 服务端启动时 `cmd/server/management.go` 调用 `usagecounter.Start(..., time.Minute)`，**每分钟**把内存计数 flush 成 `system_events` 行：
  - `category = "usage"`，`source = "usage_counter"`
  - `details_json = {"pattern":"…","day":"YYYY-MM-DD","count":N}`
- 计数只在**打点之后**累积；新加的打点必须至少运行 30 天，结论才有效。

## 2. 已打点的废弃候选（截至本手册）

| pattern | 入口 | 对应任务 |
|---|---|---|
| `api.upstreams` | `GET /api/upstreams` | 3.46 |
| `api.upstreams.detail` | `GET /api/upstreams/{id}` | 3.46 |
| `api.resources` | `GET /api/resources`、`POST /api/resources/backfill` | 3.48 |
| `api.xir.structure` | `GET /api/xir/structure` | 3.48 |
| `api.provider_presets` | `GET /api/provider-presets` | 3.49 |
| `api.catalog.providers` | `GET /api/catalog/providers` | 3.49（合并后保留其一） |
| `api.trace.trajectory` | `GET /api/traces/{id}/trajectory` | 3.47 |
| `api.trace.reparse` | `POST /api/traces/{id}/reparse` | 3.47 |
| `api.trace.repair_usage` | `POST /api/traces/{id}/repair-usage` | 3.47 |
| `api.trace.reanalyze` | `POST /api/traces/{id}/reanalyze` | 3.47 |
| `api.session.reanalyze` | `POST /api/sessions/{id}/reanalyze` | 3.47 |
| `proxy.tokenize` | `/v1/tokenize` | 3.50 相关 |
| `ollama.show` | Ollama `show` 兼容面 | 3.50 相关 |
| `cli.export` / `cli.import` | CLI 导入导出 | 3.49 相关 |

**未打点、需另找证据的**：`cmd/trajecta sqlite` 归档命令（3.51，看部署侧是否还在执行）、旧页面 URL（3.46 `/upstreams/{id}` 书签，看访问日志/前端统计）、`pkg/protocolconvert` legacy 引擎（3.50，见下）。

## 3. 读计数：CLI（推荐）

```bash
# 最近 30 天，按 pattern 汇总（文本：pattern<TAB>count）
trajecta usage counts --days 30

# JSON：含逐日明细，便于留档
trajecta usage counts --days 30 --format json

# 指定窗口起点（RFC3339，UTC）
trajecta usage counts --since 2026-11-13T00:00:00Z --format json
```

输出示例：

```json
{"ok":true,"command":"usage.counts","result":{"days":30,"rows":[...],"totals":{"api.upstreams":0},"since":"..."}}
```

## 4. 读计数：SQL（Postgres，等价口径）

```sql
-- 每个 pattern 的总调用数（与 CLI 同口径：category/source + day 截断）
SELECT d->>'pattern' AS pattern,
       SUM((d->>'count')::int) AS calls
FROM system_events,
     jsonb_array_elements(jsonb_build_array(details_json::jsonb)) AS d
WHERE category = 'usage'
  AND source = 'usage_counter'
  AND updated_at >= now() - interval '30 days'
  AND (d->>'day') >= to_char(now() - interval '30 days', 'YYYY-MM-DD')
GROUP BY 1
ORDER BY calls DESC, pattern;
```

> 若 `details_json` 列是 `text`，用 `(details_json::jsonb)`；`updated_at` 以实际列名为准（`system_events` 的最近写入时间）。

## 5. 判定规则（Task 0.25）

一个可删除项要同时满足：

1. 对应 pattern 的 **30 天总和 = 0**；
2. 该 API/命令的**对外契约**已标记 deprecated **至少两个 release**（HTTP 响应 `Sunset` 头或等价声明）；
3. 删除后 `grep` 无前端/文档引用，且 `go test ./...`、`contract` 全绿。

任一条不满足：保留，不勾选对应 3.46–3.52，并在台账登记原因。

## 6. 已知限制

- **3.50 的 legacy 引擎**按配置 `router.selection.protocol_conversion_engine=legacy` 选择，不产生 usage 行；需要在生产配置里搜该键（或看启动日志），再决定能否删除。
- **3.51 SQLite 归档**是运维命令，不在 HTTP 打点范围；用部署脚本/CI 记录或访谈运维确认。
- 计数依赖 `system_events` 保留期；若 retention 清掉 usage 行，窗口必须重新累计。
- 时区统一 UTC，SQL 与 CLI 都用 `YYYY-MM-DD` 截断，避免跨时区误判。
