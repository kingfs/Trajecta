import React from "react";
import { cn } from "../../lib/utils";
import { useI18n } from "../../lib/i18n";
import { formatTimelineBucketLabel } from "../../lib/monitor";
import { failureBarHeight, failureTimelineMax } from "../../lib/sessionDetail";

/*
 * The time-bucketed failure histogram on the upstream page.
 *
 * A bar is a rectangle, so this is CSS rather than another chart wrapper: one
 * column per bucket, the count above it and the bucket's clock time below. The
 * series is `data-1` because it is a chart series, not a verdict - the failure
 * count is already the number, and painting the bars red would make the whole
 * chart read as an alarm instead of as a shape.
 *
 * The tracks are decorative and `aria-hidden`; the count and the label are real
 * text, so the information survives a screen reader and a bucket with no
 * failures still occupies its slot on the axis.
 */
export function RoutingFailureTimeline({ items = [] }) {
  const { t } = useI18n();
  const maxCount = failureTimelineMax(items);

  return (
    <div
      role="img"
      aria-label={t("upstreamDetail.failureTimelineLabel", { count: items.length })}
      className="flex min-w-0 items-end gap-1 overflow-x-auto"
    >
      {items.map((item, index) => {
        const count = Number(item.count || 0);
        const height = failureBarHeight(count, maxCount);
        return (
          <div key={`${item.time || index}`} className="flex min-w-0 flex-1 flex-col items-center gap-1">
            <span className={cn("text-[10px] leading-none tabular-nums", count > 0 ? "text-foreground" : "text-faint")}>{count}</span>
            <div aria-hidden="true" className="flex h-16 w-full items-end">
              <span
                className={cn("block w-full rounded-t-xs", count > 0 ? "bg-data-1" : "bg-secondary")}
                style={{ height: `${height}%` }}
              />
            </div>
            <span className="w-full truncate text-center text-[10px] text-faint tabular-nums">{formatTimelineBucketLabel(item.time)}</span>
          </div>
        );
      })}
    </div>
  );
}
