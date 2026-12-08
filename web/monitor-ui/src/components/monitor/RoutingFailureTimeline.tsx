import { formatTimelineBucketLabel } from "../../lib/monitor";

/** One time bucket of the routing-failure timeline (`routingFailureBucketItem`). */
export type RoutingFailureBucket = {
  time: string;
  count: number;
};

export type RoutingFailureTimelineProps = {
  items?: readonly RoutingFailureBucket[];
};

/*
 * The failure histogram: one column per bucket, its bar scaled to the busiest
 * bucket. The column count depends on the window, so the track template stays
 * an inline style; everything else is a utility. The legacy tokens
 * (`routing-timeline`, `routing-timeline-bar`, ...) remain the smoke hooks.
 */
const TRACK = "routing-timeline grid min-h-[190px] min-w-0 items-end gap-2";
const ITEM = "routing-timeline-item grid min-w-0 items-end gap-2";
const READING = "font-sans text-[11px] leading-[1.35] text-muted-foreground tabular-nums";
const COUNT = `routing-timeline-count text-center ${READING}`;
const LABEL = `routing-timeline-label text-center ${READING}`;
const BAR_WELL = "routing-timeline-bar-wrap flex h-[120px] items-end justify-center rounded-md bg-brand-soft p-1.5";
const BAR = "routing-timeline-bar min-h-1.5 w-full rounded-md bg-border";
const BAR_ACTIVE = "routing-timeline-bar-active bg-brand-solid";

export function RoutingFailureTimeline({ items = [] }: RoutingFailureTimelineProps) {
  const maxCount = items.reduce((max, item) => Math.max(max, Number(item.count || 0)), 0);
  const columnCount = Math.max(items.length, 1);

  return (
    <div className={TRACK} style={{ gridTemplateColumns: `repeat(${columnCount}, minmax(0, 1fr))` }}>
      {items.map((item, index) => {
        const count = Number(item.count || 0);
        const height = maxCount > 0 ? Math.max((count / maxCount) * 100, count > 0 ? 16 : 6) : 6;
        return (
          <div key={`${item.time || index}`} className={ITEM}>
            <div className={COUNT}>{count}</div>
            <div className={BAR_WELL}>
              <div className={count > 0 ? `${BAR} ${BAR_ACTIVE}` : BAR} style={{ height: `${height}%` }} />
            </div>
            <div className={LABEL}>{formatTimelineBucketLabel(item.time)}</div>
          </div>
        );
      })}
    </div>
  );
}
