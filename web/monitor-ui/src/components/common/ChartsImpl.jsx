import React from "react";
import {
  Area,
  AreaChart,
  CartesianGrid,
  Cell,
  Legend,
  Line,
  LineChart,
  Pie,
  PieChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { formatCount, formatTimelineBucketLabel } from "../../lib/monitor";
import { useI18n } from "../../lib/i18n";

// Series palette. It has to stay legible on both themes, so the hues are the
// desaturated cousins of the semantic colours rather than the raw tokens. The
// signal copper leads so a one-series chart belongs to the same console as the
// buttons and the active rail entry; the rest are chosen for separation, not
// for matching a state - a chart series is a category, not a status.
const COLORS = ["#d9653b", "#5b8cff", "#3ecf8e", "#a78bfa", "#e3a008", "#22a7c4", "#f2555a", "#8f9b93"];

export function MultiLineChart({
  items = [],
  series = [],
  metric = "request_count",
  height = 260,
  // How the axis, the tooltip and the legend spell a value. The default is a
  // plain count; a percentage or a byte total passes its own, because a chart
  // that formats everything as an integer is only right for one of them.
  valueFormatter = formatCount,
  labelFormatter = formatTimelineBucketLabel,
  yTickFormatter = valueFormatter,
  // "area" (Overview's 2x2 bento) fills each series from a gradient of its
  // own hue; the default stays LineChart because the system-page smoke suite
  // asserts `.recharts-line` there. Callers opt in, nobody else changes.
  variant = "line",
}) {
  const { t } = useI18n();
  const data = buildChartData(items, series, metric, labelFormatter);
  if (!data.length || !series.length) {
    return <div className="chart-empty flex h-36 items-center justify-center rounded-xl border border-dashed border-border-subtle text-sm text-muted-foreground">{t("common.noTrend")}</div>;
  }
  const isArea = variant === "area";
  const ChartTag = isArea ? AreaChart : LineChart;
  const SeriesTag = isArea ? Area : Line;
  return (
    <div className="line-chart-card rounded-xl border-border-subtle bg-card/60 backdrop-blur" style={{ height }}>
      <ResponsiveContainer width="100%" height="100%">
        <ChartTag data={data} margin={{ top: 10, right: 18, bottom: 0, left: 0 }}>
          {isArea ? (
            <defs>
              {series.map((item, index) => (
                <linearGradient key={item.key} id={`chart-fill-${item.key}`} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={COLORS[index % COLORS.length]} stopOpacity={0.32} />
                  <stop offset="100%" stopColor={COLORS[index % COLORS.length]} stopOpacity={0.02} />
                </linearGradient>
              ))}
            </defs>
          ) : null}
          <CartesianGrid stroke="var(--chart-grid)" strokeDasharray="3 3" vertical={false} />
          <XAxis dataKey="label" tick={{ fill: "var(--text-tertiary)", fontSize: 11 }} tickLine={false} axisLine={{ stroke: "var(--border)" }} />
          <YAxis tick={{ fill: "var(--text-tertiary)", fontSize: 11 }} tickLine={false} axisLine={false} tickFormatter={yTickFormatter} width={48} />
          <Tooltip content={<ChartTooltip format={valueFormatter} />} />
          <Legend wrapperStyle={{ color: "var(--text-secondary)", fontSize: 12, paddingTop: 8 }} />
          {series.map((item, index) => (
            <SeriesTag
              key={item.key}
              type="monotone"
              dataKey={item.key}
              name={item.name || item.key}
              stroke={COLORS[index % COLORS.length]}
              strokeWidth={2}
              dot={false}
              activeDot={{ r: 4 }}
              connectNulls
              {...(isArea ? { fill: `url(#chart-fill-${item.key})`, fillOpacity: 1 } : {})}
            />
          ))}
        </ChartTag>
      </ResponsiveContainer>
    </div>
  );
}

export function SingleUsageCharts({ items = [], height = 240 }) {
  const { t } = useI18n();
  const requestSeries = [
    { key: "requests", name: "requests" },
    { key: "errors", name: "errors" },
  ];
  const tokenSeries = [{ key: "value", name: "tokens" }];
  return (
    <div className="usage-chart-grid">
      <section className="usage-chart-panel">
        <div className="breakdown-title">{t("common.requests")}</div>
        <MultiLineChart
          items={items.map((item) => ({
            time: item.time,
            series: {
              requests: { value: item.request_count },
              errors: { value: item.failed_request },
            },
          }))}
          series={requestSeries}
          metric="value"
          height={height}
        />
      </section>
      <section className="usage-chart-panel">
        <div className="breakdown-title">{t("common.tokens")}</div>
        <MultiLineChart items={items.map((item) => ({ time: item.time, value: item.total_tokens }))} series={tokenSeries} metric="value" height={height} />
      </section>
    </div>
  );
}

// A proportion of a whole, as a ring: the disk panel's question is "how much of
// this is left", and a ring answers it before any number is read. The caller
// hands over the slices and the two strings in the middle, so this stays a
// presentation component - the byte formatting and the labels belong to the page
// that knows what the slices are.
export function UsageDonut({
  slices = [],
  centerValue = "",
  centerDetail = "",
  height = 240,
  formatValue = formatCount,
}) {
  if (!slices.length) {
    return <div className="chart-empty flex h-36 items-center justify-center rounded-xl border border-dashed border-border-subtle text-sm text-muted-foreground">{centerDetail}</div>;
  }
  return (
    <div className="usage-donut" style={{ height }}>
      <ResponsiveContainer width="100%" height="100%">
        <PieChart>
          <Pie data={slices} dataKey="value" nameKey="label" innerRadius="64%" outerRadius="90%" stroke="none" isAnimationActive={false}>
            {slices.map((slice) => (
              <Cell key={slice.label} fill={slice.color} />
            ))}
          </Pie>
          <Tooltip content={<DonutTooltip formatValue={formatValue} detail={centerDetail} />} />
        </PieChart>
      </ResponsiveContainer>
      <div className="usage-donut-center">
        <strong>{centerValue}</strong>
        <span>{centerDetail}</span>
      </div>
    </div>
  );
}

function DonutTooltip({ active, payload, formatValue, detail }) {
  if (!active || !payload?.length) {
    return null;
  }
  const slice = payload[0];
  return (
    <div className="chart-tooltip rounded-xl border-border-subtle bg-card/80 shadow-xl backdrop-blur-md">
      <strong>{slice.name}</strong>
      <span>{formatValue(Number(slice.value) || 0)}</span>
      {detail ? <span>{detail}</span> : null}
    </div>
  );
}

function buildChartData(items, series, metric, labelFormatter = formatTimelineBucketLabel) {
  return items.map((item) => {
    const row = {
      time: item.time,
      label: labelFormatter(item.time),
    };
    if (item.series && typeof item.series === "object") {
      for (const s of series) {
        row[s.key] = Number(item.series[s.key]?.[metric] || 0);
      }
    } else {
      row.value = Number(item[metric] || item.value || 0);
    }
    return row;
  });
}

function ChartTooltip({ active, payload, label, format = formatCount }) {
  if (!active || !payload?.length) {
    return null;
  }
  return (
    <div className="chart-tooltip rounded-xl border-border-subtle bg-card/80 shadow-xl backdrop-blur-md tabular-nums">
      <strong>{label}</strong>
      {payload.map((item) => (
        <span key={item.dataKey}>
          <i style={{ background: item.color }} />
          {item.name}: {format(item.value)}
        </span>
      ))}
    </div>
  );
}
