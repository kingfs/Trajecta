# 格式化函数迁移表（Task 2.9）

新入口：`src/lib/format.ts`（≤8 个导出）。空值语义必须逐页确认，不做全局替换。

| 旧文件 | 旧函数 | 新函数 | 空值语义 | 迁移批次 |
|---|---|---|---|---|
| lib/monitor.ts | formatNumber(tokens) | formatNumber | 0 -> "0"；null -> "—" | 2.21 概览/流量 |
| lib/monitor.ts | formatCount | formatNumber | 0 -> "0"；null -> "—" | 2.21 流量列表 |
| lib/monitor.ts | formatPercent | formatPercent | 0 -> "0.0%"；null -> "—" | 2.21 概览 |
| lib/monitor.ts | formatPercentPoints | formatPercent | 点值需 /100 后传入 | 2.21 概览 |
| lib/monitor.ts | formatRawNumber | formatNumber | tooltip 精确值 | 2.21 列表 |
| lib/monitor.ts | formatBytes | formatBytes | 0 -> "0 B"；null -> "—" | 2.22 资源/系统 |
| lib/monitor.ts | formatSettingBytes | formatBytes | 设置页同上 | 2.22 系统设置 |
| lib/monitor.ts | formatMs | formatDuration | 0 -> "0ms" | 2.21 列表 |
| lib/monitor.ts | formatMillis | formatDuration | 0 -> "0ms" | 2.21 列表 |
| lib/monitor.ts | formatUptime | formatDuration | null -> "—" | 2.22 系统 |
| lib/monitor.ts | formatDuration | formatDuration | 0 -> "0ms" | 2.21 轨迹 |
| lib/monitor.ts | formatRawDuration | formatDuration | tooltip 精确值 | 2.21 轨迹 |
| lib/monitor.ts | formatTokenCount | formatTokens | 0 -> "0" | 2.21 列表 |
| lib/monitor.ts | formatTokenizerSpeed | formatNumber | 保留一位小数 | 2.21 详情 |
| lib/monitor.ts | formatRate | formatNumber | 0 -> "0" | 2.21 模型 |
| lib/monitor.ts | formatRawRate | formatNumber | tooltip | 2.21 模型 |
| lib/monitor.ts | formatTokenRate | formatNumber | 0 -> "0" | 2.21 模型 |
| lib/monitor.ts | formatCacheRate | formatPercent | 0 -> "0.0%" | 2.21 详情 |
| lib/monitor.ts | formatRawCacheRate | formatPercent | tooltip | 2.21 详情 |
| lib/monitor.ts | formatRateAvg | formatNumber | null -> "—" | 2.21 模型 |
| lib/monitor.ts | formatSignedMetric | formatNumber | 保留符号 | 2.21 概览 |
| lib/monitor.ts | formatDateTime | formatDateTime | invalid -> "—" | 2.21 列表 |
| lib/monitor.ts | formatTime | formatDateTime | 仅时间部分由页面裁 | 2.21 列表 |
| lib/monitor.ts | formatTimelineBucketLabel | formatDateTime | 桶标签 | 2.21 概览 |
| lib/monitor.ts | formatHealthLabel | （文案键） | 不属于数值格式化 | 2.21 概览 |
| lib/monitor.ts | formatFailureReason | （文案键） | 不属于数值格式化 | 2.21 路由 |
| lib/monitor.ts | formatEndpointTag | （文案键） | 不属于数值格式化 | 2.21 列表 |
| lib/monitor.ts | formatProviderTag | （文案键） | 不属于数值格式化 | 2.21 列表 |
| lib/monitor.ts | formatRatio | formatPercent | 0 -> "0.0%" | 2.21 概览 |
| lib/monitor.ts | formatThroughput | formatNumber | 0 -> "0" | 2.21 模型 |
| lib/monitor.ts | formatCapacity | formatNumber | 0 -> "0" | 2.21 模型 |
| lib/monitor.ts | formatRoutingScore | formatNumber | 0 -> "0" | 2.21 路由 |
| lib/monitor.ts | formatMultiplier | formatNumber | 保留 x 后缀 | 2.21 路由 |
| lib/monitor.ts | formatRatioPercent | formatPercent | 0 -> "0.0%" | 2.21 概览 |
| lib/monitor.ts | formatCompactNumber | formatTokens | 0 -> "0" | 2.21 列表 |
| lib/monitor.ts | formatTimestamp | formatDateTime | invalid -> "—" | 2.21 列表 |
| lib/monitor.ts | formatClock | formatDateTime | 时间部分 | 2.21 列表 |
| lib/sessionSteps.ts | formatDuration(session) | formatDuration | 0 -> "0ms" | 2.21 轨迹 |
| lib/sessionSteps.ts | formatGap | formatDuration | null -> "—" | 2.21 轨迹 |
| routes/system/format.tsx | formatBytes | formatBytes | 0 -> "0 B" | 2.22 系统 |
| routes/system/format.tsx | formatCount | formatNumber | 0 -> "0" | 2.22 系统 |
