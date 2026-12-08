import React, { useMemo } from "react";
import { Panel } from "../ui/surface";
import { Badge } from "../ui/badge";
import { Tooltip } from "../ui/tooltip";
import { WaterfallBar } from "../ui/waterfall-bar";
import { DATA_TONE_BG } from "../ui/chart-tone";
import { EmptyState } from "../common/EmptyState";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { buildEventTicks, buildWaterfallModel, formatPhaseMs } from "../../lib/traceViz";

/*
 * The 延迟 waterfall: where the request spent its time, drawn from the phase
 * timings the proxy actually measured.
 *
 * The prelude is the only input. `phase_timings` is additive evidence recorded
 * on newer cassettes; an older one has no breakdown, and then the view draws
 * exactly the two facts that do exist (`ttft_ms`, `duration_ms`) and says so.
 * It never synthesises queue/route figures out of the event stream: an event
 * timestamp tells you a thing was recorded, not that a phase started there.
 *
 * The bar stacks the measured spans against `duration_ms`; the kit's
 * `WaterfallBar` leaves the uncovered remainder of the track empty, and the note
 * below says why in words instead of colouring a gap as if it were a phase. The
 * first-byte milestone and (when a cassette still records event timestamps)
 * event ticks sit on a secondary rail below the bar, so the measured spans stay
 * the primary reading.
 */

const SEGMENT_META = {
  queue: { label: "traceviz.waterfall.phase.queue", tone: "data-1" },
  route: { label: "traceviz.waterfall.phase.route", tone: "data-2" },
  upstream: { label: "traceviz.waterfall.phase.upstream", tone: "data-3" },
  stream: { label: "traceviz.waterfall.phase.stream", tone: "data-4" },
  waitFirstByte: { label: "traceviz.waterfall.phase.waitFirstByte", tone: "data-1" },
  afterFirstByte: { label: "traceviz.waterfall.phase.afterFirstByte", tone: "data-4" },
};

// Segments that come after the first byte. The milestone row is placed before
// the first of them, so the reading order matches the timeline: queue, route,
// upstream, first byte, stream.
const AFTER_FIRST_BYTE = new Set(["stream", "afterFirstByte"]);

function clampPercent(value) {
  if (!Number.isFinite(value)) {
    return 0;
  }
  return Math.min(100, Math.max(0, value));
}

function shareText(t, share, durationMs) {
  if (share === 0 && durationMs > 0) {
    return t("traceviz.waterfall.underOne");
  }
  return `${share}%`;
}

export function TraceWaterfall({ header = null, events = [], className = "" }) {
  const { t } = useI18n();
  // The fixed prop is the prelude meta; accepting the whole header object as
  // well keeps the view working for a caller that has not unwrapped it yet.
  const meta = useMemo(() => header?.meta ?? header, [header]);
  const eventList = useMemo(
    () => (Array.isArray(events) ? events : Array.isArray(events?.items) ? events.items : []),
    [events],
  );
  const model = useMemo(() => buildWaterfallModel(meta), [meta]);
  const eventTicks = useMemo(
    () => buildEventTicks(eventList, meta, model.totalMs),
    [eventList, meta, model.totalMs],
  );

  if (model.state === "empty") {
    return (
      <Panel
        className={className}
        header={t("traceviz.waterfall.title")}
        actions={
          model.totalMs === null ? null : (
            <Badge>
              {t("traceviz.waterfall.total")}
              <span className="font-mono tabular-nums">{formatPhaseMs(model.totalMs)}</span>
            </Badge>
          )
        }
      >
        <EmptyState
          title={t("traceviz.waterfall.empty")}
          detail={t("traceviz.waterfall.emptyDetail")}
          compact
        />
      </Panel>
    );
  }

  const totalLabel = formatPhaseMs(model.totalMs);
  const firstBytePct = model.firstByteMs === null ? null : clampPercent((model.firstByteMs / model.totalMs) * 100);
  const firstByteShare =
    model.firstByteMs === null ? null : Math.round((model.firstByteMs / model.totalMs) * 100);
  const hasRail = model.firstByteMs !== null || eventTicks.ticks.length > 0;
  const hasEventTicks = eventTicks.ticks.length > 0;
  const milestoneRow = model.firstByteMs === null ? null : (
    <li
      key="first-byte"
      className="grid grid-cols-[0.75rem_minmax(0,1fr)_auto_auto] items-center gap-x-2 text-xs"
    >
      <span aria-hidden="true" className="size-2 rotate-45 rounded-xs bg-foreground/80" />
      <span className="truncate text-muted-foreground">{t("traceviz.waterfall.ttft")}</span>
      <span className="font-mono tabular-nums text-foreground">{formatPhaseMs(model.firstByteMs)}</span>
      <span className="text-right tabular-nums text-faint">
        {t("traceviz.waterfall.cumulative")} {shareText(t, firstByteShare, model.firstByteMs)}
      </span>
    </li>
  );

  const legend = [];
  let milestonePlaced = false;
  for (const segment of model.segments) {
    if (!milestonePlaced && AFTER_FIRST_BYTE.has(segment.id) && milestoneRow) {
      legend.push(milestoneRow);
      milestonePlaced = true;
    }
    const segmentMeta = SEGMENT_META[segment.id] ?? SEGMENT_META.queue;
    legend.push(
      <li
        key={segment.id}
        className="grid grid-cols-[0.75rem_minmax(0,1fr)_auto_auto] items-center gap-x-2 text-xs"
      >
        <span aria-hidden="true" className={cn("size-2 rounded-xs", DATA_TONE_BG[segmentMeta.tone])} />
        <span className="truncate text-muted-foreground">{t(segmentMeta.label)}</span>
        <span className="font-mono tabular-nums text-foreground">{formatPhaseMs(segment.durationMs)}</span>
        <span className="text-right tabular-nums text-faint">{shareText(t, segment.share, segment.durationMs)}</span>
      </li>,
    );
  }
  if (!milestonePlaced && milestoneRow) {
    legend.push(milestoneRow);
  }

  const barSegments = model.segments.map((segment) => ({
    id: segment.id,
    label: t(SEGMENT_META[segment.id]?.label ?? "traceviz.waterfall.phase.upstream"),
    value: segment.durationMs,
    tone: SEGMENT_META[segment.id]?.tone ?? "data-3",
  }));

  return (
    <Panel
      className={className}
      header={t("traceviz.waterfall.title")}
      actions={
        <div className="flex items-center gap-2">
          <Badge>
            {t("traceviz.waterfall.total")}
            <span className="font-mono tabular-nums">{totalLabel}</span>
          </Badge>
          {model.firstByteMs === null ? null : (
            <Badge>
              {t("traceviz.waterfall.ttft")}
              <span className="font-mono tabular-nums">{formatPhaseMs(model.firstByteMs)}</span>
            </Badge>
          )}
        </div>
      }
    >
      <div className="flex min-w-0 flex-col gap-4">
        <WaterfallBar
          segments={barSegments}
          total={model.totalMs}
          legend={false}
          ariaLabel={t("traceviz.waterfall.aria", { duration: totalLabel })}
        />

        {hasRail ? (
          <div className="flex min-w-0 flex-col gap-1.5">
            <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
              {t("traceviz.waterfall.eventsTitle")}
            </span>
            <div className="relative h-4">
              <span className="absolute inset-x-0 top-1.5 h-px bg-border-subtle" />
              {eventTicks.ticks.map((tick) => (
                <Tooltip
                  key={tick.offsetMs}
                  content={`${tick.types.join(" · ")} · ${formatPhaseMs(tick.offsetMs)}`}
                >
                  <span
                    tabIndex={-1}
                    className="absolute top-0.5 -ml-px h-3 w-px bg-border-strong"
                    style={{ left: `${clampPercent(tick.pct)}%` }}
                  />
                </Tooltip>
              ))}
              {firstBytePct === null ? null : (
                <Tooltip
                  content={`${t("traceviz.waterfall.ttft")} · ${formatPhaseMs(model.firstByteMs)}`}
                >
                  <span
                    tabIndex={-1}
                    className="absolute top-0 -ml-px h-4 w-0.5 rounded-pill bg-foreground"
                    style={{ left: `${firstBytePct}%` }}
                  />
                </Tooltip>
              )}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-faint">
              {hasEventTicks ? <span>{t("traceviz.waterfall.eventsNote")}</span> : null}
              {eventTicks.hidden > 0 ? (
                <span>{t("traceviz.waterfall.eventsHidden", { count: eventTicks.hidden })}</span>
              ) : null}
            </div>
            {hasEventTicks ? null : eventList.length ? (
              <p className="text-xs text-faint">{t("traceviz.waterfall.eventsUnpositioned")}</p>
            ) : null}
          </div>
        ) : null}

        <ul className="grid gap-1.5">{legend}</ul>

        {model.state === "legacy" ? (
          <p className="rounded-md border border-warning-border bg-warning-soft px-3 py-2 text-xs text-warning-strong">
            {t("traceviz.waterfall.legacyNote")}
          </p>
        ) : null}
        {model.uncoveredMs > 0 ? (
          <p className="text-xs text-faint">
            {t("traceviz.waterfall.uncovered", { duration: formatPhaseMs(model.uncoveredMs) })}
          </p>
        ) : null}
        {model.state === "measured" && eventList.length === 0 ? (
          <p className="text-xs text-faint">{t("traceviz.waterfall.noEventsNote")}</p>
        ) : null}
      </div>
    </Panel>
  );
}
