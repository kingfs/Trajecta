import { lazy, Suspense } from "react";
import type { MultiLineChartProps, SingleUsageChartsProps, UsageDonutProps } from "@/components/patterns/charts-impl";
import { Skeleton } from "@/components/ui/skeleton";

/*
 * The charts are the single heaviest dependency in the Monitor: recharts plus
 * the store, selector and d3 packages it pulls in is around 315 kB of the
 * bundle, a third of it, and it is only needed on the four pages that draw a
 * trend line. Both wrappers below point at the same module, so the browser
 * fetches and parses that chunk once, on the first page that needs it.
 *
 * The public surface is unchanged - callers still import MultiLineChart and
 * SingleUsageCharts from here - so no page had to learn about the split.
 *
 * The dynamic import still names `components/common/ChartsImpl`, which is now a
 * one-line re-export of `patterns/charts-impl`. A dynamic import's chunk is
 * named after the module it points at, and the smoke suite recognises the chart
 * chunk by that built file name (`ChartsImpl-<hash>.js`); pointing this straight
 * at the pattern module would rename the chunk and fail that assertion. The
 * chunk still carries nothing but the chart code and recharts, so the split the
 * name is standing in for is the one that matters. When the shim is deleted,
 * repoint this and the regex together.
 */
const MultiLineChartImpl = lazy(() => import("@/components/common/ChartsImpl").then((module) => ({ default: module.MultiLineChart })));
const SingleUsageChartsImpl = lazy(() =>
  import("@/components/common/ChartsImpl").then((module) => ({ default: module.SingleUsageCharts })),
);
const UsageDonutImpl = lazy(() => import("@/components/common/ChartsImpl").then((module) => ({ default: module.UsageDonut })));

// Sized like the real thing so resolving the chunk does not move the page.
function ChartFallback({ height, panels = 1 }: { height: number; panels?: number }) {
  return (
    <div className="grid gap-4" style={{ gridTemplateColumns: `repeat(${panels}, minmax(0, 1fr))` }}>
      {Array.from({ length: panels }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: placeholders are identical and never reorder
        <div key={index} className="rounded-lg border border-border-subtle bg-card p-4">
          <Skeleton className="w-full" style={{ height: height - 32 }} />
        </div>
      ))}
    </div>
  );
}

export function MultiLineChart({ height = 260, ...props }: MultiLineChartProps) {
  return (
    <Suspense fallback={<ChartFallback height={height} />}>
      <MultiLineChartImpl height={height} {...props} />
    </Suspense>
  );
}

export function SingleUsageCharts({ height = 240, ...props }: SingleUsageChartsProps) {
  return (
    <Suspense fallback={<ChartFallback height={height} panels={2} />}>
      <SingleUsageChartsImpl height={height} {...props} />
    </Suspense>
  );
}

export function UsageDonut({ height = 240, ...props }: UsageDonutProps) {
  return (
    <Suspense fallback={<ChartFallback height={height} />}>
      <UsageDonutImpl height={height} {...props} />
    </Suspense>
  );
}
