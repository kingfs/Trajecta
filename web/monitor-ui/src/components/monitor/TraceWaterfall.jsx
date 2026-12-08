import React, { useMemo } from "react";
import { EmptyState } from "../common/EmptyState";
import { useI18n } from "../../lib/i18n";

/*
 * The 延迟 waterfall: one horizontal axis (0 -> duration_ms) with every
 * recorded event pinned to the millisecond it happened at.
 *
 * It is an *additional* view on the request tab, not a replacement for the
 * event list: the list answers "what was recorded", this answers "when did it
 * happen relative to the request". That is why the axis is sized from the
 * header's own `duration_ms` rather than from the events - a cassette that
 * recorded no events still has a duration, and a reader who wants to know
 * whether the time went to the upstream or to the queue needs the whole window
 * even when only two events are in it.
 *
 * The event time is read from `at`, then `timestamp`, then `time`, because all
 * three spellings exist: the recorder writes an RFC3339 `time`, while the
 * derived views and the MCP surface hand out `at`/`timestamp` as epoch
 * milliseconds. A bare number small enough to be a relative offset is used
 * as-is. An event with no readable time is skipped rather than pinned at 0,
 * which would invent a request-start marker that never happened.
 *
 * No new dependency: the axis is a div with absolutely positioned ticks, and
 * the only dynamic style is a `left` percentage.
 */

const AXIS_TICKS = [0, 0.25, 0.5, 0.75, 1];

// Event types that mark each milestone. The first type present wins; the
// generic `routing.selection` is last in the routing list because it also
// covers a request that never left the process.
const REQUEST_TYPES = ["request", "request.envelope", "trace.http"];
const ROUTING_TYPES = ["routing.selected", "routing.selection", "routing.route_plan"];
const UPSTREAM_TYPES = ["upstream.request", "llm.request", "routing.selection", "response.request"];
const RESPONSE_TYPES = ["response", "response.completed", "response.done"];

function firstTimeValue(event) {
  if (!event || typeof event !== "object") {
    return null;
  }
  for (const key of ["at", "timestamp", "time"]) {
    const value = event[key];
    if (value !== null && value !== undefined && value !== "") {
      return value;
    }
  }
  return null;
}

/*
 * Returns `{ absolute, relative }` with exactly one of them set. A number (or a
 * numeric string) is an epoch-millisecond stamp when it is large enough to be
 * one (1e11 ms is 1973) and a relative millisecond offset otherwise; anything
 * else has to parse as a date.
 */
function readTime(value) {
  if (typeof value === "number") {
    if (!Number.isFinite(value)) {
      return { absolute: null, relative: null };
    }
    return Math.abs(value) >= 1e11
      ? { absolute: value, relative: null }
      : { absolute: null, relative: value };
  }
  if (typeof value === "string") {
    const trimmed = value.trim();
    if (!trimmed) {
      return { absolute: null, relative: null };
    }
    if (/^-?\d+(\.\d+)?$/.test(trimmed)) {
      return readTime(Number(trimmed));
    }
    const parsed = Date.parse(trimmed);
    return Number.isFinite(parsed) ? { absolute: parsed, relative: null } : { absolute: null, relative: null };
  }
  return { absolute: null, relative: null };
}

function clampPercent(value) {
  if (!Number.isFinite(value)) {
    return 0;
  }
  return Math.min(100, Math.max(0, value));
}

function formatMs(ms) {
  const rounded = Math.round(ms);
  if (Math.abs(rounded) >= 1000) {
    return `${(rounded / 1000).toFixed(2)}s`;
  }
  return `${rounded}ms`;
}

function eventTone(type) {
  const text = String(type || "");
  if (text === "error" || text.endsWith(".error") || text.endsWith(".failed")) {
    return "var(--danger)";
  }
  if (text.startsWith("routing.")) {
    return "var(--accent)";
  }
  if (text.startsWith("llm.") || text.startsWith("response.") || text === "response" || text === "secret.masked") {
    return "var(--success)";
  }
  return "var(--muted)";
}

export function TraceWaterfall({ events = [], header = null, routePlan = null, t }) {
  const i18n = useI18n();
  const translate = t || i18n.t;

  const model = useMemo(() => {
    const list = Array.isArray(events) ? events : [];
    const parsed = list.map((event, index) => {
      const { absolute, relative } = readTime(firstTimeValue(event));
      return {
        index,
        type: String(event?.type || translate("traceDetail.eventFallback")),
        absolute,
        relative,
      };
    });

    const absoluteTimes = parsed.map((item) => item.absolute).filter((value) => value !== null);
    const origin = absoluteTimes.length ? Math.min(...absoluteTimes) : 0;

    const points = parsed
      .map((item) => {
        const rel = item.absolute !== null ? item.absolute - origin : item.relative;
        if (rel === null || !Number.isFinite(rel)) {
          return null;
        }
        return { ...item, rel: Math.max(0, rel) };
      })
      .filter(Boolean);

    const headerDuration = Number(header?.duration_ms);
    const longest = points.reduce((max, point) => Math.max(max, point.rel), 0);
    const duration = Number.isFinite(headerDuration) && headerDuration > 0 ? headerDuration : Math.max(longest, 1);
    const headerTTFT = Number(header?.ttft_ms);

    return {
      points,
      duration,
      ttft: Number.isFinite(headerTTFT) && headerTTFT > 0 ? headerTTFT : null,
      selectedUpstreamID: routePlan?.selectedUpstreamID || routePlan?.selectedRouteTargetID || "",
    };
  }, [events, header, routePlan, translate]);

  const milestones = useMemo(() => {
    const { points, duration, ttft, selectedUpstreamID } = model;
    const find = (types) => points.find((point) => types.includes(point.type)) || null;
    const out = [];
    const push = (key, label, point, rel, tone) => {
      if (rel === null || rel === undefined || !Number.isFinite(rel)) {
        return;
      }
      out.push({
        key,
        label,
        rel,
        pct: clampPercent((rel / duration) * 100),
        tone,
        title: point?.type || label,
      });
    };

    const request = find(REQUEST_TYPES) || points[0] || null;
    push("request", translate("traceDetail.request"), request, request?.rel ?? 0, "var(--muted)");

    const routing = find(ROUTING_TYPES);
    if (routing) {
      push("routing", translate("traceDetail.metaRouteTarget"), routing, routing.rel, "var(--accent)");
      if (selectedUpstreamID) {
        out[out.length - 1].title = `${routing.type} · ${selectedUpstreamID}`;
      }
    }

    const upstream = find(UPSTREAM_TYPES);
    if (upstream) {
      push("upstream", translate("common.upstream"), upstream, upstream.rel, "var(--accent)");
    }

    push("ttft", "ttft", null, ttft, "var(--success)");

    const response = find(RESPONSE_TYPES);
    push("response", translate("traceDetail.response"), response, response?.rel ?? duration, "var(--success)");

    return out;
  }, [model, translate]);

  if (!model.points.length) {
    return <EmptyState title={translate("common.empty")} detail={translate("traceDetail.noTimelineEventsDetail")} compact />;
  }

  const { duration } = model;
  // The axis stays readable with a long tail: the milestones are always drawn,
  // the per-event ticks are capped and the remainder is counted below.
  const visiblePoints = model.points.slice(0, 60);
  const hiddenCount = model.points.length - visiblePoints.length;

  return (
    <section className="breakdown-card">
      <div className="breakdown-title">{translate("requests.timeline")}</div>

      <div style={{ position: "relative", paddingTop: 26, paddingBottom: 34 }}>
        <div style={{ position: "relative", height: 1, background: "var(--line)" }}>
          {AXIS_TICKS.map((ratio) => (
            <div
              key={`tick-${ratio}`}
              style={{ position: "absolute", left: `${ratio * 100}%`, top: -4, width: 1, height: 9, background: "var(--line)" }}
            >
              <span
                className="mono"
                style={{
                  position: "absolute",
                  top: 12,
                  left: ratio === 0 ? 0 : ratio === 1 ? "auto" : "50%",
                  right: ratio === 1 ? 0 : "auto",
                  transform: ratio === 0 || ratio === 1 ? "none" : "translateX(-50%)",
                  fontSize: "0.68rem",
                  color: "var(--muted)",
                  whiteSpace: "nowrap",
                }}
              >
                {formatMs(duration * ratio)}
              </span>
            </div>
          ))}
        </div>

        {/* every recorded event, as a thin tick on the axis */}
        <div style={{ position: "relative", height: 20 }}>
          {visiblePoints.map((point) => (
            <div
              key={`event-${point.index}`}
              tabIndex={0}
              role="img"
              aria-label={`${point.type} ${formatMs(point.rel)}`}
              title={`${point.type} · ${formatMs(point.rel)}`}
              style={{
                position: "absolute",
                left: `${clampPercent((point.rel / duration) * 100)}%`,
                top: 0,
                width: 2,
                height: 16,
                marginLeft: -1,
                borderRadius: 2,
                background: eventTone(point.type),
                opacity: 0.55,
              }}
            />
          ))}
        </div>

        {/* the labelled milestones */}
        <div style={{ position: "relative", height: 4 }}>
          {milestones.map((milestone) => (
            <div
              key={milestone.key}
              tabIndex={0}
              role="img"
              aria-label={`${milestone.label} ${formatMs(milestone.rel)}`}
              title={`${milestone.title} · ${formatMs(milestone.rel)}`}
              style={{
                position: "absolute",
                left: `${milestone.pct}%`,
                top: 0,
                transform: `translateX(-${milestone.pct === 100 ? 100 : milestone.pct === 0 ? 0 : 50}%)`,
                display: "grid",
                justifyItems: "center",
                gap: 2,
              }}
            >
              <span
                style={{
                  width: 9,
                  height: 9,
                  borderRadius: 9,
                  background: milestone.tone,
                  boxShadow: "0 0 0 2px var(--surface-2)",
                }}
              />
              <span
                style={{
                  fontSize: "0.7rem",
                  color: "var(--text-secondary)",
                  whiteSpace: "nowrap",
                  maxWidth: 140,
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                }}
              >
                {milestone.label}
              </span>
              <span className="mono" style={{ fontSize: "0.66rem", color: "var(--muted)", whiteSpace: "nowrap" }}>
                {formatMs(milestone.rel)}
              </span>
            </div>
          ))}
        </div>
      </div>

      {/* the same points in words, so the chart is not the only way in */}
      <div className="breakdown-list">
        {visiblePoints.map((point) => (
          <div key={`legend-${point.index}`} className="breakdown-row">
            <span className="breakdown-label">{point.type}</span>
            <strong className="mono">{formatMs(point.rel)}</strong>
          </div>
        ))}
      </div>
      {hiddenCount > 0 ? <div className="trace-subline mono">+{hiddenCount}</div> : null}
    </section>
  );
}
