import {
  CartesianGrid,
  Cell,
  Legend,
  Line,
  LineChart,
  Pie,
  PieChart,
  ReferenceDot,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatTimelineBucketLabel } from "@/lib/monitor";

/*
 * The chart bodies. Nothing here is imported statically: `charts.tsx` reaches
 * this module through a dynamic import, which is what keeps recharts - around
 * a third of the bundle, and needed by four pages out of twenty - out of the
 * entry chunk.
 *
 * This replaces the retired components/common/ChartsImpl.jsx. Every
 * export name, every prop and every class name is unchanged: the smoke suite
 * queries `line-chart-card`, `usage-donut` and `usage-donut-center`, and
 * `usage-chart-grid`, `usage-chart-panel` and `breakdown-title` are the names
 * the pages that are still `.jsx` write in their own markup around these
 * charts. The legacy rules those names still carry live in the `legacy` cascade
 * layer for those pages; the utilities below restate the geometry for the
 * elements this module renders rather than lean on it, because a utility
 * outranks a legacy rule whatever its specificity - once a class is on the
 * element, the sheet is no longer what decides how the chart looks, and these
 * components have to survive the sheet being deleted.
 *
 * The colours handed to recharts stay `var(--...)` strings instead of utility
 * classes: recharts writes them into SVG presentation attributes and inline
 * styles on nodes this module never renders, where a class cannot reach.
 */

// Series palette. The eight hues are the `--chart-*` tokens, which each theme
// declares for itself: a stroke that reads on near-black is too pale on paper,
// so the light theme re-states the set. The accent leads, so a one-series chart
// belongs to the same console as the buttons and the active rail entry; the
// rest are chosen for separation, not for matching a state - a chart series is
// a category, not a status.
const COLORS = Array.from({ length: 8 }, (_, index) => `var(--chart-${index + 1})`);

/**
 * A stroke has to be a string recharts can put in an attribute, so the palette
 * is read by index. The fallback is what `noUncheckedIndexedAccess` asks for on
 * a lookup that cannot actually miss.
 */
function seriesColor(index: number): string {
  return COLORS[index % COLORS.length] ?? "var(--chart-1)";
}

/** One line: the key to read out of a bucket, and the name to show for it. */
export type ChartSeries = {
  key: string;
  name?: string;
};

/**
 * One bucket of a trend, in either of the two shapes the pages already build:
 * a flat row carrying the metric itself (`{ time, total_tokens }`) or a
 * per-series map (`{ time, series: { requests: { value } } }`). The index
 * signature is what lets `metric` name a column this module has never heard of,
 * so a page can ask for `request_count`, `total_tokens` or `value` without
 * reshaping its data first.
 */
export type ChartPoint = {
  time?: unknown;
  value?: unknown;
  series?: Record<string, Record<string, unknown> | undefined>;
  [metric: string]: unknown;
};

/** How a number is spelled on the axis, in the tooltip and in the legend. */
export type ChartValueFormatter = (value: number) => string;

/** How a bucket's time is spelled on the category axis. */
export type ChartLabelFormatter = (value: unknown) => string;

export type MultiLineChartProps = {
  items?: readonly ChartPoint[];
  series?: readonly ChartSeries[];
  metric?: string;
  height?: number;
  /**
   * How the axis, the tooltip and the legend spell a value. The default is a
   * plain count; a percentage or a byte total passes its own, because a chart
   * that formats everything as an integer is only right for one of them.
   */
  valueFormatter?: ChartValueFormatter;
  labelFormatter?: ChartLabelFormatter;
  yTickFormatter?: ChartValueFormatter;
  /**
   * Mark each series' highest non-zero bucket on the curve. The overview uses
   * this to keep the peak reading on the larger chart instead of crowding the
   * KPI strip with a separate peak value.
   */
  annotatePeaks?: boolean;
};

export function MultiLineChart({
  items = [],
  series = [],
  metric = "request_count",
  height = 260,
  valueFormatter = formatCount,
  labelFormatter = formatTimelineBucketLabel,
  yTickFormatter = valueFormatter,
  annotatePeaks = false,
}: MultiLineChartProps) {
  const { t } = useI18n();
  const data = buildChartData(items, series, metric, labelFormatter);
  if (!data.length || !series.length) {
    return <div className="chart-empty grid min-h-[120px] place-items-center text-sm/[inherit] text-faint">{t("common.noTrend")}</div>;
  }
  const peaks = annotatePeaks ? chartPeaks(data, series) : [];
  return (
    <div className={LINE_CHART_CARD} style={{ height }}>
      {peaks.length ? (
        <span className="sr-only">
          {peaks.map((peak) => `${peak.name}: ${t("overview.peakMarker", { value: valueFormatter(peak.value) })}`).join("; ")}
        </span>
      ) : null}
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={data} margin={{ top: annotatePeaks ? 24 : 10, right: 18, bottom: 0, left: 0 }}>
          <CartesianGrid stroke="var(--chart-grid)" strokeDasharray="3 3" vertical={false} />
          <XAxis
            dataKey="label"
            tick={{ fill: "var(--text-tertiary)", fontSize: 11 }}
            tickLine={false}
            axisLine={{ stroke: "var(--border)" }}
          />
          <YAxis
            tick={{ fill: "var(--text-tertiary)", fontSize: 11 }}
            tickLine={false}
            axisLine={false}
            tickFormatter={yTickFormatter}
            width={48}
          />
          <Tooltip content={<ChartTooltip format={valueFormatter} />} />
          <Legend wrapperStyle={{ color: "var(--text-secondary)", fontSize: 12, paddingTop: 8 }} />
          {series.map((item, index) => (
            <Line
              key={item.key}
              type="monotone"
              dataKey={item.key}
              name={item.name || item.key}
              stroke={seriesColor(index)}
              strokeWidth={2}
              dot={false}
              activeDot={{ r: 4 }}
              connectNulls
            />
          ))}
          {peaks.map((peak) => (
            <ReferenceDot
              key={`peak-${peak.key}`}
              x={peak.label}
              y={peak.value}
              r={3.5}
              fill={seriesColor(peak.index)}
              stroke="var(--card)"
              strokeWidth={1.5}
              label={{
                value: t("overview.peakMarker", { value: valueFormatter(peak.value) }),
                position: "top",
                fill: seriesColor(peak.index),
                fontSize: 11,
                fontWeight: 600,
              }}
            />
          ))}
        </LineChart>
      </ResponsiveContainer>
    </div>
  );
}

/*
 * recharts positions its legend wrapper absolutely and paints the legend text
 * in its own colour, both as inline styles, so the two overrides have to be
 * `!important` to reach them at all. `overflow-visible` is what lets the plot's
 * edge markers and the active dot draw past the surface's box instead of being
 * clipped by it.
 */
const LINE_CHART_CARD =
  "line-chart-card w-full min-w-0 [&_.recharts-legend-wrapper]:static! [&_.recharts-legend-wrapper]:mt-2 [&_.recharts-legend-item-text]:text-muted-foreground! [&_.recharts-surface]:overflow-visible";

export type SingleUsageChartsProps = {
  items?: readonly ChartPoint[];
  height?: number;
};

/*
 * The pair of charts the model and channel detail pages share: requests against
 * failures on one side, tokens on the other. Both are `MultiLineChart` with a
 * series list written here rather than by the caller, because the two pages
 * answer the same two questions and only the buckets differ - a page that had
 * to spell the series out would eventually spell them differently.
 */
export function SingleUsageCharts({ items = [], height = 240 }: SingleUsageChartsProps) {
  const { t } = useI18n();
  const requestSeries = [
    { key: "requests", name: "requests" },
    { key: "errors", name: "errors" },
  ];
  const tokenSeries = [{ key: "value", name: "tokens" }];
  return (
    <div className="usage-chart-grid grid grid-cols-[repeat(auto-fit,minmax(280px,1fr))] gap-3">
      <section className="usage-chart-panel min-w-0 rounded-lg border border-border-subtle bg-card p-4">
        <div className="breakdown-title mb-3 font-sans text-label font-semibold tracking-[0.06em] uppercase text-faint">
          {t("common.requests")}
        </div>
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
      <section className="usage-chart-panel min-w-0 rounded-lg border border-border-subtle bg-card p-4">
        <div className="breakdown-title mb-3 font-sans text-label font-semibold tracking-[0.06em] uppercase text-faint">
          {t("common.tokens")}
        </div>
        <MultiLineChart
          items={items.map((item) => ({ time: item.time, value: item.total_tokens }))}
          series={tokenSeries}
          metric="value"
          height={height}
        />
      </section>
    </div>
  );
}

/** One arc of the ring: what it is called, how much of the whole, and its hue. */
export type DonutSlice = {
  label: string;
  value: number;
  color: string;
};

export type UsageDonutProps = {
  slices?: DonutSlice[];
  centerValue?: string;
  centerDetail?: string;
  height?: number;
  formatValue?: ChartValueFormatter;
};

// A proportion of a whole, as a ring: the disk panel's question is "how much of
// this is left", and a ring answers it before any number is read. The caller
// hands over the slices and the two strings in the middle, so this stays a
// presentation component - the byte formatting and the labels belong to the page
// that knows what the slices are.
export function UsageDonut({ slices = [], centerValue = "", centerDetail = "", height = 240, formatValue = formatCount }: UsageDonutProps) {
  if (!slices.length) {
    return <div className="chart-empty grid min-h-[120px] place-items-center text-sm/[inherit] text-faint">{centerDetail}</div>;
  }
  return (
    <div className="usage-donut relative w-full" style={{ height }}>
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
      {/* The reading sits over the ring rather than beside it, so it is centred
          against the hole the ring leaves and the pointer passes through to the
          arcs underneath. */}
      <div className="usage-donut-center pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-[2px]">
        <strong className="text-[1.35rem] font-semibold text-foreground">{centerValue}</strong>
        <span className="text-label text-faint">{centerDetail}</span>
      </div>
    </div>
  );
}

/*
 * What recharts hands a custom tooltip for one hovered entry. It clones the
 * element with a far larger payload; only the fields these two tooltips read are
 * declared, and `value` is declared numeric because every row built above is -
 * the formatters coerce anyway, which is also what keeps a null gap in a series
 * from printing "NaN".
 */
type TooltipEntry = {
  dataKey?: string | number;
  name?: string | number;
  value: number;
  color?: string;
};

/*
 * The tooltip frame. It is a card on a card, so it carries its own surface.
 *
 * `/[inherit]` on the two text steps is not decoration: a Tailwind `text-*`
 * utility brings its own line-height with it, and the rules these replace set a
 * size and nothing else, so the tooltip and the empty state stayed at the
 * body's leading. Without the modifier the frame would tighten by a tenth of a
 * line, which is small enough to miss in review and large enough to move the
 * rows a reader is comparing.
 */
const TOOLTIP =
  "chart-tooltip flex flex-col gap-1 rounded-md border border-border bg-card px-3 py-2 text-sm/[inherit] text-muted-foreground shadow-[var(--shadow-md)]";

type DonutTooltipProps = {
  active?: boolean;
  payload?: readonly TooltipEntry[];
  formatValue: ChartValueFormatter;
  detail?: string;
};

function DonutTooltip({ active, payload, formatValue, detail }: DonutTooltipProps) {
  if (!active || !payload?.length) {
    return null;
  }
  // The length check above does not narrow the element for the compiler, so the
  // entry is read defensively rather than asserted.
  const slice = payload[0];
  if (!slice) {
    return null;
  }
  return (
    <div className={TOOLTIP}>
      <strong className="text-xs/[inherit] font-semibold text-foreground">{slice.name}</strong>
      <span>{formatValue(Number(slice.value) || 0)}</span>
      {detail ? <span>{detail}</span> : null}
    </div>
  );
}

type ChartRow = {
  time: unknown;
  label: string;
  [key: string]: unknown;
};

/**
 * Flattens a bucket into the row recharts plots: the axis label plus one
 * numeric column per series. Both shapes a caller can pass are handled here, and
 * both read the same `metric` - `request_count` on a flat row, `value` inside a
 * series map - which is what lets one timeline feed a requests chart, a tokens
 * chart and a latency chart without being reshaped per chart.
 */
function buildChartData(
  items: readonly ChartPoint[],
  series: readonly ChartSeries[],
  metric: string,
  labelFormatter: ChartLabelFormatter = formatTimelineBucketLabel,
): ChartRow[] {
  return items.map((item) => {
    const row: ChartRow = { time: item.time, label: labelFormatter(item.time) };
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

type ChartPeak = {
  key: string;
  index: number;
  name: string;
  label: string;
  value: number;
};

/**
 * The highest positive point of every series on the flattened chart rows.
 * A series with no positive value gets no marker: annotating an all-zero line
 * would turn an empty window into a row of "Peak 0" labels.
 */
function chartPeaks(data: readonly ChartRow[], series: readonly ChartSeries[]): ChartPeak[] {
  const peaks: ChartPeak[] = [];
  series.forEach((item, index) => {
    let peak: ChartPeak | null = null;
    for (const row of data) {
      const value = Number(row[item.key] ?? 0);
      if (!Number.isFinite(value) || value <= 0) {
        continue;
      }
      if (!peak || value > peak.value) {
        peak = { key: item.key, index, name: item.name || item.key, label: String(row.label), value };
      }
    }
    if (peak) {
      peaks.push(peak);
    }
  });
  return peaks;
}

type ChartTooltipProps = {
  active?: boolean;
  payload?: readonly TooltipEntry[];
  label?: string | number;
  format?: ChartValueFormatter;
};

function ChartTooltip({ active, payload, label, format = formatCount }: ChartTooltipProps) {
  if (!active || !payload?.length) {
    return null;
  }
  return (
    <div className={TOOLTIP}>
      <strong className="text-xs/[inherit] font-semibold text-foreground">{label}</strong>
      {payload.map((item) => (
        <span key={item.dataKey}>
          <i className="mr-[6px] inline-block size-2 rounded-[2px]" style={{ background: item.color }} />
          {item.name}: {format(item.value)}
        </span>
      ))}
    </div>
  );
}
