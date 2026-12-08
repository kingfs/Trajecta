import React from "react";
import {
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

// The series palette is the design token set rather than a list of hexes. A
// chart series is a category, so it must not borrow the hues that mean success,
// warning or failure: those carry a verdict, and a category has none. Four
// tokens cover every chart in the console; a fifth series reuses the cycle at a
// lighter opacity instead of inventing a hue, which keeps the palette bounded.
const SERIES_TOKENS = ["var(--data-1)", "var(--data-2)", "var(--data-3)", "var(--data-4)"];
const SERIES_DIM = 0.55;

function seriesPaint(index) {
  return {
    stroke: SERIES_TOKENS[index % SERIES_TOKENS.length],
    strokeOpacity: index < SERIES_TOKENS.length ? 1 : SERIES_DIM,
  };
}

// The legend has to sit under the plot rather than be absolutely positioned over
// it, or a three-series chart draws its labels on top of the lines. Recharts
// hands the wrapper an inline style, so this is where that has to be said now
// that no stylesheet owns the chart box.
const LEGEND_STYLE = { position: "static", marginTop: 8, color: "var(--text-secondary)", fontSize: 12 };

const EMPTY_BOX = "grid min-h-[120px] place-items-center text-sm text-faint";
const TOOLTIP_BOX = "flex flex-col gap-1 rounded-md border border-border bg-card px-3 py-2 text-sm text-muted-foreground";
const TOOLTIP_TITLE = "text-xs font-semibold text-foreground";
const TOOLTIP_SERIES = "flex items-center";
const TOOLTIP_SWATCH = "mr-1.5 inline-block size-2 rounded-[2px]";
const CHART_PANEL = "min-w-0 rounded-lg border border-border-subtle bg-card p-4";
const CHART_GRID = "grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(280px,1fr))]";
const PANEL_TITLE = "mb-3 text-label font-semibold tracking-[0.08em] text-faint uppercase";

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
}) {
  const { t } = useI18n();
  const data = buildChartData(items, series, metric, labelFormatter);
  if (!data.length || !series.length) {
    return <div className={EMPTY_BOX}>{t("common.noTrend")}</div>;
  }
  return (
    <div className="w-full min-w-0" style={{ height }}>
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={data} margin={{ top: 10, right: 18, bottom: 0, left: 0 }}>
          <CartesianGrid stroke="var(--chart-grid)" strokeDasharray="3 3" vertical={false} />
          <XAxis dataKey="label" tick={{ fill: "var(--text-tertiary)", fontSize: 11 }} tickLine={false} axisLine={{ stroke: "var(--border)" }} />
          <YAxis tick={{ fill: "var(--text-tertiary)", fontSize: 11 }} tickLine={false} axisLine={false} tickFormatter={yTickFormatter} width={48} />
          <Tooltip content={<ChartTooltip format={valueFormatter} />} />
          <Legend wrapperStyle={LEGEND_STYLE} />
          {series.map((item, index) => (
            <Line
              key={item.key}
              type="monotone"
              dataKey={item.key}
              name={item.name || item.key}
              {...seriesPaint(index)}
              strokeWidth={2}
              dot={false}
              activeDot={{ r: 4 }}
              connectNulls
            />
          ))}
        </LineChart>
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
    <div className={CHART_GRID}>
      <section className={CHART_PANEL}>
        <div className={PANEL_TITLE}>{t("common.requests")}</div>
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
      <section className={CHART_PANEL}>
        <div className={PANEL_TITLE}>{t("common.tokens")}</div>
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
    return <div className={EMPTY_BOX}>{centerDetail}</div>;
  }
  return (
    <div className="relative w-full" style={{ height }}>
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
      <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-0.5">
        <strong className="text-xl leading-none font-semibold text-foreground">{centerValue}</strong>
        <span className="text-label text-faint">{centerDetail}</span>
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
    <div className={TOOLTIP_BOX}>
      <strong className={TOOLTIP_TITLE}>{slice.name}</strong>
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
    <div className={TOOLTIP_BOX}>
      <strong className={TOOLTIP_TITLE}>{label}</strong>
      {payload.map((item) => (
        <span key={item.dataKey} className={TOOLTIP_SERIES}>
          <i className={TOOLTIP_SWATCH} style={{ background: item.color }} />
          {item.name}: {format(item.value)}
        </span>
      ))}
    </div>
  );
}
