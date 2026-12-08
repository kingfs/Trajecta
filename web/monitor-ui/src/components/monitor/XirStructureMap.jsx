import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity, AlertTriangle, Brain, ClipboardList, Cpu, Expand, FileText, Filter,
  Globe, Hash, Image as ImageIcon, Info, Link2, ListTree, Lock, Mail, Maximize2,
  MessageSquare, Network, Quote, Radio, Send, ShieldAlert, Shrink,
  SlidersHorizontal, Tag, Waves, Wrench, ZoomIn, ZoomOut,
} from "lucide-react";
import { Button } from "../ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "../ui/popover";
import { useI18n } from "../../lib/i18n";
import {
  XIR_CARD_H, XIR_CARD_W,
  defaultCollapsedIds, expandAncestors, hookedNodeIds, hooksOnlyHidden, layoutXirTree,
  localizedName, pluginColor, pluginsForNode, sectionOf,
} from "../../lib/xirStructure";

/*
 * XirStructureMap is the graphical half of 质量 → XIR 结构: the static logical
 * structure of the Exchange IR drawn as a horizontal node-link tidy tree, with
 * the detection-plugin catalog overlaid on the hook points.
 *
 * The form is the classic node-link diagram rather than a space-filling
 * treemap/icicle: the IR has no meaningful size dimension, and the reader's
 * question is structural ("what hangs off what, and which plugin observes this
 * node"), which node-link answers directly and leaves room for per-node
 * badges. Edges are cubic Béziers; a node an enabled plugin hooks carries the
 * plugin's colour on its incoming edge.
 *
 * Rendering is a hybrid: one transformed "world" holds an SVG edge layer and
 * HTML node cards, so text, tooltips and keyboard focus stay native while
 * pan/zoom is a single CSS transform. No chart library is needed for a static
 * tree of ~40 nodes.
 *
 * Everything is styled with utilities and the semantic tokens; the map used to
 * carry a dedicated stylesheet, and the console's motion rules (three motions,
 * no ambient looping) mean the old draw-in and flow animations are gone: the
 * colour on the edge says a plugin observes the path, the movement does not.
 */

const SECTION_TONE = {
  exchange: { color: "var(--accent)", border: "var(--accent-border)", soft: "var(--accent-soft)" },
  request: { color: "var(--accent)", border: "var(--accent-border)", soft: "var(--accent-soft)" },
  response: { color: "var(--info)", border: "var(--info-border)", soft: "var(--info-soft)" },
  stream: { color: "var(--violet)", border: "var(--violet-border)", soft: "var(--violet-soft)" },
};

// One icon per structural position; the fallback follows the node kind.
function nodeIcon(node) {
  const id = node.id;
  if (node.flags?.includes("sealed")) return Lock;
  if (node.flags?.includes("media")) return ImageIcon;
  if (id.endsWith(".tool_call") || id === "response.tool_call") return Wrench;
  if (id.includes("tool_result")) return ClipboardList;
  if (id.includes("reasoning")) return Brain;
  if (id.endsWith(".refusal")) return ShieldAlert;
  if (id.endsWith(".citation")) return Quote;
  if (id.endsWith(".search")) return Globe;
  if (id === "exchange") return Network;
  if (id === "request") return Send;
  if (id === "response") return MessageSquare;
  if (id === "stream") return Waves;
  if (id === "request.envelope") return Mail;
  if (id === "request.model") return Cpu;
  if (id === "request.stream") return Radio;
  if (id === "request.params") return SlidersHorizontal;
  if (id === "request.metadata") return Tag;
  if (id === "request.state") return Link2;
  if (id === "response.usage") return Hash;
  if (id === "response.stop") return Activity;
  if (id === "response.error") return AlertTriangle;
  if (id === "stream.lifecycle") return Activity;
  if (node.kind === "group") return ListTree;
  if (node.kind === "field") return Hash;
  return FileText;
}

const clamp = (value, lo, hi) => Math.min(hi, Math.max(lo, value));

function edgePath(from, to) {
  const fx = from.x + XIR_CARD_W;
  const fy = from.y;
  const tx = to.x;
  const ty = to.y;
  const dx = Math.max((tx - fx) * 0.5, 42);
  return `M ${fx} ${fy} C ${fx + dx} ${fy}, ${tx - dx} ${ty}, ${tx} ${ty}`;
}

function isInteractive(target) {
  return Boolean(
    target?.closest?.("[data-xir-card], [data-xir-toolbar], [data-xir-hint], button, a, input, [role='switch'], [role='dialog']"),
  );
}

export function XirStructureMap({
  index,
  pluginIndex,
  focusPlugin = null,
  selectedId = "",
  onSelect,
}) {
  const { t, language } = useI18n();
  const containerRef = useRef(null);
  const [size, setSize] = useState({ w: 960, h: 600 });
  const [view, setView] = useState({ x: 40, y: 40, k: 0.8 });
  const [collapsed, setCollapsed] = useState(() => new Set());
  const [hooksOnly, setHooksOnly] = useState(false);
  const [panning, setPanning] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [fsFallback, setFsFallback] = useState(false);
  const fitRequested = useRef(true);
  const pointers = useRef(new Map());
  const pinch = useRef(null);

  // The initial branch state opens the first three levels; a new structure
  // document (there is only one, static) resets it.
  useEffect(() => {
    setCollapsed(defaultCollapsedIds(index));
    fitRequested.current = true;
  }, [index]);

  const hooked = useMemo(
    () => hookedNodeIds(index.nodes, pluginIndex, { enabledOnly: true }),
    [index, pluginIndex],
  );
  const hooksFilterActive = hooksOnly && hooked.size > 0;
  const hidden = useMemo(
    () => (hooksFilterActive ? hooksOnlyHidden(index.nodes, index, hooked) : new Set()),
    [hooksFilterActive, index, hooked],
  );
  const layout = useMemo(
    () => layoutXirTree(index, { collapsed, hidden }),
    [index, collapsed, hidden],
  );

  // A focused plugin's points and the hooks-only set both live below the
  // default-collapsed groups. Expand their ancestors so the highlight is
  // actually visible instead of dimming a tree that contains nothing.
  const expandTargets = useMemo(() => {
    if (focusPlugin) {
      return index.nodes
        .filter((node) => node.point && pluginsForNode(node, pluginIndex).some((plugin) => plugin.id === focusPlugin.id))
        .map((node) => node.id);
    }
    if (hooksOnly) return [...hooked];
    return [];
  }, [focusPlugin, hooksOnly, hooked, index, pluginIndex]);

  useEffect(() => {
    if (!expandTargets.length) return;
    setCollapsed((prev) => expandAncestors(index, expandTargets, prev));
    fitRequested.current = true;
  }, [expandTargets, index]);

  // Per-node overlay facts, computed once per layout.
  const cardFacts = useMemo(() => {
    const facts = new Map();
    for (const card of layout.cards) {
      const acting = pluginsForNode(card.node, pluginIndex);
      const enabledActing = acting.filter((plugin) => plugin.enabled);
      const focusMatch = Boolean(focusPlugin) && acting.some((plugin) => plugin.id === focusPlugin.id);
      facts.set(card.id, {
        section: sectionOf(index, card.id),
        acting,
        enabledActing,
        focusMatch,
        dimmed: Boolean(focusPlugin) && !focusMatch,
      });
    }
    return facts;
  }, [layout, pluginIndex, focusPlugin, index]);

  const fit = useCallback(() => {
    const pad = 56;
    const k = clamp(
      Math.min((size.w - pad) / layout.width, (size.h - pad) / layout.height, 1.1),
      0.2,
      2.5,
    );
    setView({
      k,
      x: (size.w - layout.width * k) / 2,
      y: (size.h - layout.height * k) / 2,
    });
  }, [size, layout.width, layout.height]);

  // The opening frame is readable, not a fit-to-overview: the tree is anchored
  // top-left at a scale where node labels stay legible, and the reader pans or
  // presses fit for the whole picture. Fitting a 40-node tree into one screen
  // shrinks the labels below reading size, which reads as a broken render.
  const anchorTop = useCallback(() => {
    if (!layout.cards.length) return;
    const k = clamp(size.h / 760, 0.65, 1);
    let minX = Infinity;
    let minY = Infinity;
    for (const card of layout.cards) {
      minX = Math.min(minX, card.x);
      minY = Math.min(minY, card.y - XIR_CARD_H / 2);
    }
    setView({ k, x: 48 - minX * k, y: 64 - minY * k });
  }, [size, layout]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return undefined;
    const ro = new ResizeObserver((entries) => {
      const rect = entries[0].contentRect;
      setSize({ w: rect.width, h: rect.height });
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    if (fitRequested.current) {
      fitRequested.current = false;
      anchorTop();
    }
  }, [anchorTop, layout.width, layout.height]);

  const zoomAt = useCallback((px, py, factor) => {
    setView((v) => {
      const k = clamp(v.k * factor, 0.2, 2.5);
      const f = k / v.k;
      return { k, x: px - (px - v.x) * f, y: py - (py - v.y) * f };
    });
  }, []);

  // Wheel zoom needs a non-passive listener to keep the page from scrolling.
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return undefined;
    const onWheel = (event) => {
      event.preventDefault();
      const rect = el.getBoundingClientRect();
      zoomAt(event.clientX - rect.left, event.clientY - rect.top, Math.exp(-event.deltaY * 0.0014));
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [zoomAt]);

  const onPointerDown = (event) => {
    if (isInteractive(event.target)) return;
    const el = containerRef.current;
    el.setPointerCapture?.(event.pointerId);
    pointers.current.set(event.pointerId, { x: event.clientX, y: event.clientY });
    if (pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()];
      pinch.current = { dist: Math.hypot(a.x - b.x, a.y - b.y), k: view.k };
    }
    setPanning(true);
  };

  const onPointerMove = (event) => {
    if (!pointers.current.has(event.pointerId)) return;
    const prev = pointers.current.get(event.pointerId);
    pointers.current.set(event.pointerId, { x: event.clientX, y: event.clientY });
    if (pointers.current.size === 2 && pinch.current) {
      const [a, b] = [...pointers.current.values()];
      const dist = Math.hypot(a.x - b.x, a.y - b.y);
      const rect = containerRef.current.getBoundingClientRect();
      const mx = (a.x + b.x) / 2 - rect.left;
      const my = (a.y + b.y) / 2 - rect.top;
      const target = clamp(pinch.current.k * (dist / (pinch.current.dist || 1)), 0.2, 2.5);
      zoomAt(mx, my, target / view.k);
      return;
    }
    setView((v) => ({ ...v, x: v.x + event.clientX - prev.x, y: v.y + event.clientY - prev.y }));
  };

  const onPointerUp = (event) => {
    pointers.current.delete(event.pointerId);
    if (pointers.current.size < 2) pinch.current = null;
    if (pointers.current.size === 0) setPanning(false);
  };

  const toggleCollapse = (id) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const expandAll = () => {
    setCollapsed(new Set());
    fitRequested.current = true;
  };
  const collapseDefault = () => {
    setCollapsed(defaultCollapsedIds(index));
    fitRequested.current = true;
  };
  const requestFit = () => {
    fitRequested.current = false;
    fit();
  };

  const zoomButton = (factor) => {
    zoomAt(size.w / 2, size.h / 2, factor);
  };

  // Fullscreen: the canvas — toolbar, hint and legend included — takes over
  // the whole screen through the native Fullscreen API. Where the API is
  // missing or refused (iOS Safari, some embedded webviews) a fixed-position
  // overlay is the fallback, exited with the same button or Escape.
  const isFull = fullscreen || fsFallback;
  const toggleFullscreen = useCallback(async () => {
    const el = containerRef.current;
    if (!el) return;
    if (document.fullscreenElement === el) {
      try {
        await document.exitFullscreen();
      } catch {
        // The fullscreenchange event reconciles the state either way.
      }
      return;
    }
    if (fsFallback) {
      setFsFallback(false);
      fitRequested.current = true;
      return;
    }
    if (typeof el.requestFullscreen === "function") {
      try {
        await el.requestFullscreen();
        return;
      } catch {
        // Fall through to the overlay.
      }
    }
    setFsFallback(true);
    fitRequested.current = true;
  }, [fsFallback]);

  useEffect(() => {
    const onChange = () => {
      setFullscreen(document.fullscreenElement === containerRef.current);
      // Re-anchor for the new viewport: fullscreen gains a lot of height, and
      // the ResizeObserver delivers it right after this event.
      fitRequested.current = true;
    };
    document.addEventListener("fullscreenchange", onChange);
    return () => document.removeEventListener("fullscreenchange", onChange);
  }, []);

  useEffect(() => {
    if (!fsFallback) return undefined;
    const onKey = (event) => {
      if (event.key === "Escape") {
        setFsFallback(false);
        fitRequested.current = true;
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [fsFallback]);

  const focusColor = focusPlugin ? pluginColor(focusPlugin.id) : "";

  return (
    <div
      ref={containerRef}
      className={[
        "relative overflow-hidden rounded-lg border border-border-subtle",
        "[touch-action:none] select-none",
        "[&:fullscreen]:h-screen [&:fullscreen]:w-screen [&:fullscreen]:rounded-none [&:fullscreen]:border-0",
        "[&::backdrop]:bg-[var(--bg-canvas)]",
        panning ? "cursor-grabbing" : "cursor-grab",
        fsFallback && "fixed inset-0 z-[1200] h-dvh w-screen rounded-none border-0 bg-[var(--bg-canvas)]",
      ]
        .filter(Boolean)
        .join(" ")}
      style={{
        height: "clamp(480px, calc(100vh - 340px), 780px)",
        backgroundColor: isFull ? "var(--bg-canvas)" : "var(--surface-inset)",
        backgroundImage: isFull
          ? undefined
          : "radial-gradient(circle, color-mix(in srgb, var(--border-subtle) 62%, transparent) 1px, transparent 1.3px)",
        backgroundSize: isFull ? undefined : "22px 22px",
      }}
      role="group"
      aria-label={t("xir.mapAria")}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onDoubleClick={(event) => {
        if (!isInteractive(event.target)) requestFit();
      }}
    >
      <p className="sr-only">{t("xir.mapDescription")}</p>
      <div
        className="absolute top-0 left-0 origin-top-left will-change-transform"
        style={{
          width: layout.width,
          height: layout.height,
          transform: `translate(${view.x}px, ${view.y}px) scale(${view.k})`,
        }}
      >
        <svg className="absolute top-0 left-0 overflow-visible" width={layout.width} height={layout.height} aria-hidden="true">
          {layout.links.map((link) => {
            const facts = cardFacts.get(link.to.id);
            const section = facts?.section || "exchange";
            const tone = SECTION_TONE[section] || SECTION_TONE.exchange;
            const flowPlugin = focusPlugin
              ? (facts?.focusMatch && focusPlugin.enabled ? focusPlugin : null)
              : facts?.enabledActing[0];
            const dimmed = Boolean(focusPlugin) && !facts?.focusMatch;
            const d = edgePath(link.from, link.to);
            return (
              <g
                key={`${link.from.id}->${link.to.id}`}
                data-from={link.from.id}
                data-to={link.to.id}
                opacity={dimmed ? 0.2 : 1}
              >
                <path d={d} fill="none" stroke={tone.color} strokeOpacity={0.4} strokeWidth={1.5} strokeLinecap="round" />
                {flowPlugin ? (
                  <path
                    d={d}
                    fill="none"
                    stroke={pluginColor(flowPlugin.id)}
                    strokeOpacity={0.9}
                    strokeWidth={2}
                    strokeLinecap="round"
                    strokeDasharray="5 5"
                  />
                ) : null}
              </g>
            );
          })}
        </svg>

        {layout.cards.map((card) => {
          const facts = cardFacts.get(card.id);
          const node = card.node;
          const Icon = nodeIcon(node);
          const sealed = node.flags?.includes("sealed");
          const selected = selectedId === node.id;
          const dots = facts.enabledActing;
          const tone = SECTION_TONE[facts.section] || SECTION_TONE.exchange;
          const ringColor = facts.focusMatch ? focusColor : selected ? "var(--ring)" : "";
          return (
            <div
              key={card.id}
              data-xir-card=""
              className={[
                "absolute z-10 flex flex-col justify-between overflow-hidden rounded-md border bg-card px-2 py-1.5",
                "cursor-pointer outline-none focus-visible:ring-2 focus-visible:ring-ring",
                sealed ? "border-dashed" : "",
                facts.dimmed ? "opacity-40" : "",
              ]
                .filter(Boolean)
                .join(" ")}
              style={{
                left: card.x,
                top: card.y - XIR_CARD_H / 2,
                width: XIR_CARD_W,
                height: XIR_CARD_H,
                borderColor: tone.border,
                boxShadow: ringColor ? `0 0 0 2px ${ringColor}` : undefined,
              }}
              role="button"
              tabIndex={0}
              aria-pressed={selected}
              aria-label={`${localizedName(node, language)}, ${node.type}${node.point ? `, ${t("xir.pointLabel")} ${node.point}` : ""}${dots.length ? `, ${t("xir.pluginCount", { count: dots.length })}` : ""}`}
              onClick={() => onSelect?.(node.id)}
              onKeyDown={(event) => {
                // A nested control (the collapse button) owns its own keys;
                // without this guard Enter/Space there also selects the card.
                if (event.target !== event.currentTarget) return;
                if (event.key === "Enter" || event.key === " ") {
                  event.preventDefault();
                  onSelect?.(node.id);
                }
              }}
            >
              <span aria-hidden="true" className="absolute inset-y-1 left-0 w-0.5 rounded-pill" style={{ backgroundColor: tone.color }} />
              <div className="flex min-w-0 items-center gap-1.5 pl-1">
                <span aria-hidden="true" className="shrink-0" style={{ color: tone.color }}>
                  <Icon size={14} strokeWidth={1.8} />
                </span>
                <span className="flex min-w-0 flex-col">
                  <span className="truncate text-xs leading-tight font-medium text-foreground">{localizedName(node, language)}</span>
                  <span className="truncate font-mono text-[10px] leading-tight text-faint" title={node.type}>
                    {node.type}
                  </span>
                </span>
                {sealed ? <Lock className="ml-auto shrink-0 text-faint" size={12} aria-hidden="true" /> : null}
              </div>
              <div className="flex min-w-0 items-center justify-between gap-1 pl-1">
                {node.point ? (
                  <code className="truncate font-mono text-[10px] text-muted-foreground" title={node.point}>
                    {node.point}
                  </code>
                ) : (
                  <span className="truncate text-[10px] text-faint">{sealed ? t("xir.sealedTag") : t("xir.noPoint")}</span>
                )}
                {dots.length ? (
                  <span className="flex shrink-0 items-center gap-0.5" aria-hidden="true">
                    {dots.slice(0, 4).map((plugin) => (
                      <i
                        key={plugin.id}
                        title={localizedName(plugin, language)}
                        className="size-1.5 rounded-pill"
                        style={{ backgroundColor: pluginColor(plugin.id) }}
                      />
                    ))}
                    {dots.length > 4 ? <em className="text-[9px] text-faint not-italic">+{dots.length - 4}</em> : null}
                  </span>
                ) : null}
              </div>
              {card.childCount ? (
                <button
                  type="button"
                  className="absolute top-1/2 -right-2 flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-pill border border-border bg-card text-[10px] leading-none text-muted-foreground outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
                  aria-expanded={!card.collapsed}
                  aria-label={t("xir.toggleBranch", { name: localizedName(node, language) })}
                  title={t("xir.toggleBranch", { name: localizedName(node, language) })}
                  onClick={(event) => {
                    event.stopPropagation();
                    toggleCollapse(card.id);
                  }}
                  onKeyDown={(event) => event.stopPropagation()}
                >
                  {card.collapsed ? <span className="tabular-nums">{card.childCount}</span> : <span aria-hidden="true">−</span>}
                </button>
              ) : null}
            </div>
          );
        })}
      </div>

      <div
        data-xir-toolbar=""
        role="toolbar"
        aria-label={t("xir.toolbarAria")}
        className="absolute right-3 bottom-3 z-20 flex flex-wrap items-center gap-1 rounded-md border border-border-subtle bg-card/95 p-1"
      >
        <Button variant="subtle" size="icon-sm" onClick={expandAll} title={t("xir.expandAll")} aria-label={t("xir.expandAll")}>
          <ListTree size={14} aria-hidden="true" />
        </Button>
        <Button variant="subtle" size="icon-sm" onClick={collapseDefault} title={t("xir.collapseDefault")} aria-label={t("xir.collapseDefault")}>
          <Network size={14} aria-hidden="true" />
        </Button>
        <Button variant="subtle" size="icon-sm" onClick={requestFit} title={t("xir.fit")} aria-label={t("xir.fit")}>
          <Maximize2 size={14} aria-hidden="true" />
        </Button>
        <Button
          variant="subtle"
          size="icon-sm"
          onClick={toggleFullscreen}
          aria-pressed={isFull}
          title={isFull ? t("xir.fullscreenExit") : t("xir.fullscreenEnter")}
          aria-label={isFull ? t("xir.fullscreenExit") : t("xir.fullscreenEnter")}
        >
          {isFull ? <Shrink size={14} aria-hidden="true" /> : <Expand size={14} aria-hidden="true" />}
        </Button>
        <span aria-hidden="true" className="h-4 w-px bg-border-subtle" />
        <Button variant="subtle" size="icon-sm" onClick={() => zoomButton(1 / 1.25)} title={t("xir.zoomOut")} aria-label={t("xir.zoomOut")}>
          <ZoomOut size={14} aria-hidden="true" />
        </Button>
        <span className="min-w-9 text-center text-xs text-faint tabular-nums" aria-live="off">{Math.round(view.k * 100)}%</span>
        <Button variant="subtle" size="icon-sm" onClick={() => zoomButton(1.25)} title={t("xir.zoomIn")} aria-label={t("xir.zoomIn")}>
          <ZoomIn size={14} aria-hidden="true" />
        </Button>
        <span aria-hidden="true" className="h-4 w-px bg-border-subtle" />
        <Button
          variant={hooksOnly ? "primary" : "subtle"}
          size="sm"
          onClick={() => {
            setHooksOnly((v) => !v);
            fitRequested.current = true;
          }}
          aria-pressed={hooksOnly}
          title={t("xir.hooksOnlyHint")}
        >
          <Filter size={13} aria-hidden="true" />
          {t("xir.hooksOnly")}
        </Button>
        <Popover>
          <PopoverTrigger asChild>
            <Button variant="subtle" size="icon-sm" title={t("xir.legend")} aria-label={t("xir.legend")}>
              <Info size={14} aria-hidden="true" />
            </Button>
          </PopoverTrigger>
          <PopoverContent className="w-72 p-3 text-xs" side="bottom" align="start">
            <h4 className="m-0 text-sm font-semibold text-foreground">{t("xir.legend")}</h4>
            <div className="mt-2 grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-2 gap-y-1">
              <span aria-hidden="true" className="h-1.5 w-6 rounded-pill" style={{ backgroundColor: SECTION_TONE.request.color }} />
              <span>{t("xir.section.request")}</span>
              <span aria-hidden="true" className="h-1.5 w-6 rounded-pill" style={{ backgroundColor: SECTION_TONE.response.color }} />
              <span>{t("xir.section.response")}</span>
              <span aria-hidden="true" className="h-1.5 w-6 rounded-pill" style={{ backgroundColor: SECTION_TONE.stream.color }} />
              <span>{t("xir.section.stream")}</span>
            </div>
            <ul className="mt-2 flex list-none flex-col gap-1.5 p-0 text-muted-foreground">
              <li className="flex items-center gap-2">
                <Lock size={12} aria-hidden="true" /> {t("xir.legendSealed")}
              </li>
              <li className="flex items-center gap-2">
                <span aria-hidden="true" className="size-1.5 rounded-pill bg-success" /> {t("xir.legendDots")}
              </li>
              <li className="flex items-center gap-2">
                <span aria-hidden="true" className="h-0.5 w-6 rounded-pill bg-brand" /> {t("xir.legendFlow")}
              </li>
              <li className="flex items-center gap-2">
                <span aria-hidden="true" className="inline-flex size-4 items-center justify-center rounded-pill border border-border bg-card text-[9px]">3</span>
                {t("xir.legendBranch")}
              </li>
            </ul>
          </PopoverContent>
        </Popover>
      </div>

      <div className="pointer-events-none absolute top-3 left-3 z-10 flex items-center gap-1 text-label font-semibold tracking-[0.08em] text-faint uppercase" aria-hidden="true">
        <Network size={12} strokeWidth={1.8} />
        <span>{t("xir.brand")}</span>
      </div>

      {hooksOnly && !hooked.size ? (
        <div role="status" className="absolute top-12 left-1/2 z-20 -translate-x-1/2 rounded-md border border-warning-border bg-warning-soft px-3 py-1 text-xs text-warning-strong">
          {t("xir.hooksOnlyEmpty")}
        </div>
      ) : null}

      <div data-xir-hint="" className="pointer-events-none absolute bottom-3 left-3 z-10 flex max-w-[70%] flex-wrap items-center gap-1">
        {index.representations.map((rep) => (
          <span
            key={rep.id}
            className="rounded border border-border-subtle bg-card/80 px-1.5 text-label text-faint"
            title={language === "en" ? rep.description : rep.description_zh || rep.description}
          >
            {language === "en" ? rep.name : rep.name_zh || rep.name}
          </span>
        ))}
        <span className="text-label text-faint">{t("xir.staticHint")}</span>
      </div>
    </div>
  );
}
