import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button } from "../ui/button";
import { useI18n } from "../../lib/i18n";
import { formatMillis } from "../../lib/sessionSteps";
import {
  TIMELINE_LANES,
  buildTimelineSpans,
  formatClock,
  layoutTimeline,
  panViewport,
  projectSelection,
  selectionFromDrag,
  timelineMode,
  traceIDsInSelection,
  zoomViewport,
} from "../../lib/timeline";

/*
 * The 轨迹 timeline: three lanes over the same window the ledger renders.
 *
 * The proxy only sees exchanges, so a step is drawn as what it produced: a
 * marker where the request started (输入), the upstream exchange with the
 * first-byte boundary inside it (模型), and the gap until the next request
 * (工具, which is where the client ran the tools).
 *
 * Interaction follows the DSH trajectory: the 时长 switch picks between equal
 * widths and real durations, 实际时间 keeps or removes the idle gaps, the wheel
 * zooms around the cursor, dragging on empty space selects a range (which
 * filters the ledger), a right-drag pans, and Escape or a double click clears.
 * Every span is a preview; the ledger is the accessible list.
 */

const LANE_LABELS = {
  input: "steps.laneInput",
  model: "steps.laneModel",
  tools: "steps.laneTools",
};

const DURATION_KEY = "trajecta.timeline.duration";
const ACTUAL_TIME_KEY = "trajecta.timeline.actualTime";
const HOVER_DELAY_MS = 300;

const LANE_HEIGHT = {
  input: "h-2.5",
  model: "h-3.5",
  tools: "h-2",
};

const LANE_TONE = {
  input: "bg-faint",
  model: "bg-brand-soft ring-1 ring-brand-border ring-inset",
  tools: "bg-warning-solid opacity-85",
};

const SWATCH_TONE = {
  input: "bg-faint",
  model: "bg-brand-soft ring-1 ring-brand-border ring-inset",
  tools: "bg-warning-solid",
};

function readFlag(key) {
  try {
    return window.localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

function writeFlag(key, value) {
  try {
    window.localStorage.setItem(key, value ? "1" : "0");
  } catch {
    // A private window with storage disabled is not a reason to break the view.
  }
}

export function TrajectoryTimeline({ turns, activeTraceID, searchMatches, onSelectionChange, hasBefore, onLoadOlder, loadingOlder }) {
  const { t } = useI18n();
  const [actualDuration, setActualDuration] = useState(() => readFlag(DURATION_KEY));
  const [actualTime, setActualTime] = useState(() => readFlag(ACTUAL_TIME_KEY));
  const [viewport, setViewport] = useState({ start: 0, end: 1 });
  const [selection, setSelection] = useState(null);
  const [drag, setDrag] = useState(null);
  const [hover, setHover] = useState(null);
  const trackRef = useRef(null);
  const dragRef = useRef(null);
  const hoverTimer = useRef(null);

  const mode = timelineMode({ actualDuration, actualTime });
  const { spans, turns: turnMarkers } = useMemo(() => buildTimelineSpans(turns), [turns]);
  const layout = useMemo(() => layoutTimeline(spans, { mode, viewport }), [spans, mode, viewport]);

  useEffect(() => writeFlag(DURATION_KEY, actualDuration), [actualDuration]);
  useEffect(() => writeFlag(ACTUAL_TIME_KEY, actualTime), [actualTime]);

  // The selected steps are derived here because only the layout knows which
  // spans a range touches; the ledger only needs the ids.
  useEffect(() => {
    if (!onSelectionChange) return;
    onSelectionChange(selection ? traceIDsInSelection(layout, selection) : null);
  }, [layout, selection, onSelectionChange]);

  // Leaving the view must not leave the ledger filtered by an invisible range.
  useEffect(() => () => onSelectionChange?.(null), [onSelectionChange]);

  const clearHover = useCallback(() => {
    if (hoverTimer.current) {
      window.clearTimeout(hoverTimer.current);
      hoverTimer.current = null;
    }
    setHover(null);
  }, []);

  const reset = useCallback(() => {
    setViewport({ start: 0, end: 1 });
    setSelection(null);
    clearHover();
  }, [clearHover]);

  const fractionAt = useCallback((clientX) => {
    const rect = trackRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0) return 0;
    return Math.min(1, Math.max(0, (clientX - rect.left) / rect.width));
  }, []);

  const domainAt = useCallback((fraction) => viewport.start + fraction * (viewport.end - viewport.start), [viewport]);

  const handleWheel = useCallback(
    (event) => {
      if (!spans.length) return;
      event.preventDefault();
      const factor = Math.exp(-event.deltaY * 0.0015);
      setViewport((current) => zoomViewport(current, fractionAt(event.clientX), factor));
    },
    [fractionAt, spans.length],
  );

  // React attaches wheel listeners passively, so preventDefault there is
  // ignored and the page would scroll while zooming. The native listener is
  // registered explicitly as non-passive.
  useEffect(() => {
    const node = trackRef.current;
    if (!node) return undefined;
    node.addEventListener("wheel", handleWheel, { passive: false });
    return () => node.removeEventListener("wheel", handleWheel);
  }, [handleWheel]);

  const handlePointerDown = useCallback(
    (event) => {
      if (event.button === 2) {
        dragRef.current = { kind: "pan", x: event.clientX };
        event.currentTarget.setPointerCapture?.(event.pointerId);
        return;
      }
      if (event.button !== 0) return;
      const fraction = fractionAt(event.clientX);
      dragRef.current = { kind: "select", x: event.clientX, anchor: domainAt(fraction) };
      event.currentTarget.setPointerCapture?.(event.pointerId);
    },
    [domainAt, fractionAt],
  );

  const handlePointerMove = useCallback(
    (event) => {
      const active = dragRef.current;
      if (active?.kind === "pan") {
        const rect = trackRef.current?.getBoundingClientRect();
        if (rect?.width) {
          const delta = (event.clientX - active.x) / rect.width;
          active.x = event.clientX;
          setViewport((current) => panViewport(current, -delta));
        }
        return;
      }
      if (active?.kind === "select") {
        const moved = Math.abs(event.clientX - active.x);
        if (moved < 4) return;
        const current = selectionFromDrag(active.anchor, domainAt(fractionAt(event.clientX)));
        setDrag(current);
        return;
      }
      // Hovering: the tooltip is deliberately delayed so dragging across the
      // lanes does not flash a card at every span.
      const key = event.target?.dataset?.spanKey;
      if (!key) {
        clearHover();
        return;
      }
      const span = layout.spans.find((item) => item.key === key);
      if (!span) return;
      const rect = trackRef.current?.getBoundingClientRect();
      const rawX = event.clientX - (rect?.left || 0);
      const point = { x: Math.min(rawX, Math.max(0, (rect?.width || 0) - 260)), y: event.clientY - (rect?.top || 0), span };
      if (hover?.span?.key === key) {
        setHover(point);
        return;
      }
      clearHover();
      hoverTimer.current = window.setTimeout(() => setHover(point), HOVER_DELAY_MS);
    },
    [clearHover, domainAt, fractionAt, hover, layout.spans],
  );

  const handlePointerUp = useCallback(
    (event) => {
      const active = dragRef.current;
      dragRef.current = null;
      if (!active) return;
      event.currentTarget.releasePointerCapture?.(event.pointerId);
      if (active.kind === "pan") return;
      const moved = Math.abs(event.clientX - active.x) < 4;
      if (!moved) {
        const dropped = selectionFromDrag(active.anchor, domainAt(fractionAt(event.clientX)));
        setDrag(null);
        setSelection(dropped);
        return;
      }
      // A click without a drag selects the step under the cursor, which is the
      // gesture that makes the timeline useful without a precise drag.
      const traceID = event.target?.dataset?.traceId;
      setDrag(null);
      if (traceID) {
        const touched = layout.spans.filter((span) => span.traceID === traceID);
        const start = Math.min(...touched.map((span) => span.domainLeft));
        const end = Math.max(...touched.map((span) => span.domainRight));
        setSelection({ start, end });
        return;
      }
      setSelection(null);
    },
    [domainAt, fractionAt, layout.spans],
  );

  const handleKeyDown = useCallback((event) => {
    if (event.key === "Escape") {
      setSelection(null);
      event.stopPropagation();
    }
  }, []);

  if (!spans.length) return null;

  const projected = projectSelection(selection || drag, viewport);
  const laneTurns = turnMarkers
    .map((marker) => {
      const anchorSpan = layout.spans.find((span) => span.turnKey === marker.key && span.lane === "input");
      return anchorSpan ? { ...marker, left: anchorSpan.left } : null;
    })
    .filter(Boolean);

  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <p className="min-w-0 text-label leading-relaxed text-faint">{t("steps.timelineHint")}</p>
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          <Button
            variant={actualDuration ? "primary" : "ghost"}
            size="sm"
            aria-pressed={actualDuration}
            onClick={() => setActualDuration((value) => !value)}
          >
            {t("steps.timelineDuration")}
          </Button>
          <Button
            variant={actualTime ? "primary" : "ghost"}
            size="sm"
            aria-pressed={actualTime}
            onClick={() => setActualTime((value) => !value)}
          >
            {t("steps.timelineActualTime")}
          </Button>
          <Button variant="ghost" size="sm" onClick={reset}>
            {t("steps.timelineReset")}
          </Button>
        </div>
      </div>
      <div className="flex min-w-0 flex-col gap-1">
        {hasBefore ? (
          <Button variant="ghost" size="sm" onClick={onLoadOlder} disabled={loadingOlder} title={t("steps.loadOlder")}>
            …
          </Button>
        ) : null}
        <div
          className="relative flex cursor-crosshair touch-none flex-col gap-0.5 rounded-md border border-border-subtle bg-[var(--surface-inset)] px-0 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring"
          ref={trackRef}
          role="group"
          aria-label={t("steps.timelineLabel")}
          tabIndex={0}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerUp}
          onPointerLeave={clearHover}
          onDoubleClick={reset}
          onKeyDown={handleKeyDown}
          onContextMenu={(event) => event.preventDefault()}
        >
          {TIMELINE_LANES.map((lane) => (
            <div className="relative h-5" key={lane} data-lane={lane}>
              <div className="absolute inset-0">
                {laneTurns.map((marker) => (
                  <span
                    key={`${lane}-turn-${marker.key}`}
                    className="pointer-events-none absolute inset-y-0 w-px bg-border-subtle"
                    style={{ left: `${marker.left * 100}%` }}
                    aria-hidden="true"
                  />
                ))}
                {layout.spans
                  .filter((span) => span.lane === lane && span.visible && span.width > 0)
                  .map((span) => (
                    <span
                      key={span.key}
                      className={[
                        "absolute top-1/2 min-w-0.5 -translate-y-1/2 rounded-xs",
                        LANE_HEIGHT[span.lane],
                        LANE_TONE[span.lane],
                        span.failed ? "bg-danger-solid" : "",
                        span.traceID === activeTraceID ? "ring-2 ring-brand ring-offset-1" : "",
                        searchMatches && !searchMatches.has(span.traceID) ? "opacity-20" : "",
                        searchMatches && searchMatches.has(span.traceID) ? "ring-2 ring-warning" : "",
                      ]
                        .filter(Boolean)
                        .join(" ")}
                      style={{ left: `${span.left * 100}%`, width: `${Math.max(span.width, 0.0015) * 100}%` }}
                      data-span-key={span.key}
                      data-trace-id={span.traceID}
                    >
                      {span.lane === "model" && span.ttft !== null ? (
                        <span
                          className="pointer-events-none absolute inset-y-0 w-px bg-brand-strong"
                          style={{ left: `${span.ttft * 100}%` }}
                          aria-hidden="true"
                        />
                      ) : null}
                    </span>
                  ))}
              </div>
            </div>
          ))}
          {projected && projected.width > 0 ? (
            <span
              className="pointer-events-none absolute inset-y-0 z-2 border-x border-brand bg-brand-soft/40"
              style={{ left: `${projected.left * 100}%`, width: `${projected.width * 100}%` }}
              aria-hidden="true"
            />
          ) : null}
          {hover ? (
            <span
              className="pointer-events-none absolute z-5 flex max-w-88 -translate-y-[105%] translate-x-2.5 flex-col gap-0.5 rounded-sm border border-border bg-card px-2 py-1 text-label whitespace-nowrap text-muted-foreground shadow-[var(--shadow-md)]"
              style={{ left: `${hover.x}px`, top: `${hover.y}px` }}
              role="tooltip"
            >
              <strong className="text-foreground">{t(LANE_LABELS[hover.span.lane])}</strong>
              <span>
                {formatClock(hover.span.start)} → {formatClock(hover.span.end)}
              </span>
              <span>
                {t("steps.timelineTotal", { value: formatMillis(Math.max(0, hover.span.end - hover.span.start)) })}
                {hover.span.lane === "model" && hover.span.ttftMs ? ` · ${t("steps.columnTTFT")} ${formatMillis(hover.span.ttftMs)}` : ""}
              </span>
            </span>
          ) : null}
        </div>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-3 text-label text-faint">
        {TIMELINE_LANES.map((lane) => (
          <span key={lane} className="inline-flex items-center gap-1">
            <span className={`inline-block h-2 w-3.5 rounded-xs ${SWATCH_TONE[lane]}`} />
            {t(LANE_LABELS[lane])}
          </span>
        ))}
        <span className="ml-auto font-mono tabular-nums">{t(`steps.timelineMode.${mode}`)}</span>
      </div>
    </div>
  );
}
