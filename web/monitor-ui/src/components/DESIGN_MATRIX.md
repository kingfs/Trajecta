# 唯一原语裁决矩阵（Task 1.41）

一类原语只有一个公开入口。旧实现只标 `@deprecated` 并指向替代，**不删**；删除在 `2.21`–`2.24`，每类只有在 `grep` 证明无页面引用后才能删。

| 类别 | 唯一入口 | 旧实现 | 迁移任务 | 删除条件 |
|---|---|---|---|---|
| 区域/面板 | `patterns/panel.tsx` → `Panel`/`PanelHead` | `Surface` 与页面本地头/体常量（已删除） | 2.21 | 已完成：页面只 import `Panel` |
| 独立内容块 | `ui/card.tsx` → `Card` | — | — | 保留 |
| 指标条 | `patterns/stat-strip.tsx` → `StatStrip`（最多 6 列） | `Metric`/`MiniToken`/`TokenBadge`（`@deprecated`） | 2.23 | 页面不再 import 旧指标组件 |
| 表格 | `patterns/data-table.tsx` → `DataTable` | 各页面手写 `<table>` | 2.23 | 无手写表格 |
| 过滤栏 | `patterns/filter-bar.tsx` | 页面内联 input 组合 | 2.23 | 过滤器全部走 `FilterBar` |
| 弹窗 | `ui/dialog.tsx` / `ui/sheet.tsx` / `patterns/confirm-dialog.tsx` | 页面自建 `fixed inset-0` 遮罩 | 2.22 | 无自建遮罩 |
| 徽标 | `ui/badge.tsx` → `Badge` | `InlineTag`（`@deprecated`） | 2.23 | 无 `InlineTag` 引用 |
| 异步边界 | `patterns/async-boundary.tsx` | 页面内联 `loading`/`error` 分支 | 2.24 | 页面不再手写三态 |
| 通知 | `patterns/notify.ts` | 两套 toast 调用点 | 2.24 | `notify` 是唯一调用入口 |
| 图表 | `patterns/charts.tsx` | `charts-impl.tsx` 直引 | 2.24 | 页面只 import `charts.tsx` |
| Tabs | `patterns/tabbed-page.tsx` | 页面内联 tab 状态 | 2.24 | 无内联 tab 状态机 |
