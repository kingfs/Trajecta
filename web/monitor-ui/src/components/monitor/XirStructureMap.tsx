import {
  Activity,
  AlertTriangle,
  Brain,
  ClipboardList,
  Cpu,
  Expand,
  FileText,
  Filter,
  Globe,
  Hash,
  Image as ImageIcon,
  Info,
  Link2,
  ListTree,
  Lock,
  type LucideIcon,
  Mail,
  Maximize2,
  MessageSquare,
  Network,
  Quote,
  Radio,
  Send,
  ShieldAlert,
  Shrink,
  SlidersHorizontal,
  Tag,
  Waves,
  Wrench,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import type React from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import {
  defaultCollapsedIds,
  expandAncestors,
  hookedNodeIds,
  hooksOnlyHidden,
  layoutXirTree,
  localizedName,
  pluginColor,
  pluginsForNode,
  sectionOf,
  XIR_CARD_H,
  XIR_CARD_W,
} from "../../lib/xirStructure";
import { Button } from "../ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "../ui/popover";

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
 * plugin's colour and an animated flow along its incoming edge.
 *
 * Rendering is a hybrid: one transformed "world" holds an SVG edge layer and
 * HTML node cards, so text, tooltips and keyboard focus stay native while
 * pan/zoom is a single CSS transform. No chart library is needed for a static
 * tree of ~40 nodes.
 */

/*
 * The shapes this component reads, mirroring the helpers in lib/xirStructure.ts.
 * The structure document is the static `GET /api/xir/structure` payload and the
 * plugin index is the detection catalog (`GET /api/detector-plugins`) grouped by
 * hook point, so both are described here rather than imported from the server
 * side.
 */
export type XirStructureNode = {
  id: string;
  type?: string;
  kind?: string;
  point?: string;
  flags?: string[];
  children?: string[];
  name?: string;
  name_zh?: string;
  description?: string;
  description_zh?: string;
};

export type XirStructurePoint = {
  point?: string;
  reserved?: boolean;
  description?: string;
  description_zh?: string;
};

export type XirStructureRepresentation = {
  id: string;
  name?: string;
  name_zh?: string;
  description?: string;
  description_zh?: string;
};

export type XirStructureIndex = {
  nodes: XirStructureNode[];
  byId: Map<string, XirStructureNode>;
  parentOf: Map<string, string>;
  depthOf: Map<string, number>;
  root: string;
  points: XirStructurePoint[];
  representations: XirStructureRepresentation[];
};

export type XirPlugin = {
  id: string;
  name?: string;
  name_zh?: string;
  description?: string;
  description_zh?: string;
  enabled?: boolean;
  points?: string[];
};

export type XirPluginIndex = {
  map: Map<string, XirPlugin[]>;
  wildcards: XirPlugin[];
};

export type XirCard = {
  id: string;
  node: XirStructureNode;
  depth: number;
  x: number;
  y: number;
  childCount: number;
  collapsed: boolean;
};

export type XirLink = {
  from: XirCard;
  to: XirCard;
};

export type XirLayout = {
  cards: XirCard[];
  links: XirLink[];
  width: number;
  height: number;
};

export type XirStructureMapProps = {
  index: XirStructureIndex;
  pluginIndex: XirPluginIndex;
  focusPlugin?: XirPlugin | null;
  selectedId?: string;
  onSelect?: (id: string) => void;
};

type XirSection = keyof typeof SECTION_CLASS;

type XirCardFacts = {
  section: XirSection;
  acting: XirPlugin[];
  enabledActing: XirPlugin[];
  focusMatch: boolean;
  dimmed: boolean;
};

type XirPoint = { x: number; y: number };

type XirPinch = { dist: number; k: number };

/*
 * The new visual system, written as utilities so the map keeps its shape once
 * the legacy sheet is gone. Every legacy class token stays on its element: the
 * Playwright suite queries `xir-canvas`, `xir-card` (with its `is-selected`,
 * `is-focus-match`, `is-dimmed` and `is-hooked` states), `xir-point`,
 * `xir-collapse` and `xir-plugin`. `--sec-color` is the section hue the card
 * chrome, the edges and the legend swatches all read, so it is set here rather
 * than in a stylesheet rule that is about to be deleted.
 */
/*
 * Type floor: 12px is the smallest size tokens.css allows (`--text-label`).
 * Node types, points and legend rows therefore all use `text-label`; card
 * names step up to `text-sm` and the root name to `text-md`.
 */
const SECTION_CLASS = {
  exchange: "xir-sec-exchange [--sec-color:var(--text-secondary)]",
  request: "xir-sec-request [--sec-color:var(--agent-user)]",
  response: "xir-sec-response [--sec-color:var(--info)]",
  stream: "xir-sec-stream [--sec-color:var(--live)]",
} as const;

const CANVAS =
  "relative touch-none overflow-hidden bg-[radial-gradient(circle,color-mix(in_srgb,var(--border-subtle)_62%,transparent)_1px,transparent_1.3px)] bg-[length:22px_22px] select-none [&::backdrop]:bg-background [&:fullscreen]:h-screen [&:fullscreen]:w-screen [&:fullscreen]:rounded-none [&:fullscreen]:bg-background";
const CANVAS_VIEWPORT = "h-[clamp(480px,calc(100vh_-_340px),780px)] rounded-lg bg-secondary max-[1100px]:h-[520px] max-[720px]:h-[460px]";
const CANVAS_FALLBACK = "fixed inset-0 z-[1200] h-screen w-screen rounded-none bg-background";
const VIGNETTE = "pointer-events-none absolute inset-0 z-[1] shadow-[inset_0_0_72px_color-mix(in_srgb,var(--bg-canvas)_46%,transparent)]";
const WORLD = "absolute top-0 left-0 origin-top-left will-change-transform";
const EDGES = "absolute top-0 left-0 overflow-visible";
const EDGE_BASE = "fill-none [stroke:color-mix(in_srgb,var(--sec-color)_40%,transparent)] [stroke-width:1.5] [stroke-linecap:round]";
const EDGE_FLOW = "fill-none [stroke-width:2] [stroke-linecap:round] [stroke-dasharray:5_9] opacity-95";
const EDGE_DIMMED = "opacity-[0.16]";
const CARD =
  "absolute flex cursor-pointer flex-col justify-between rounded-[10px] border border-border-subtle px-3.5 py-2 shadow-sm transition-[transform,box-shadow,border-color,opacity] hover:z-[3] hover:border-border-strong hover:shadow-md focus-visible:z-[3] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand";
const CARD_GRADIENT = "bg-linear-to-b from-secondary to-card";
const CARD_SEALED =
  "border-dashed border-border bg-[repeating-linear-gradient(135deg,transparent_0_5px,color-mix(in_srgb,var(--text-tertiary)_7%,transparent)_5px_6px)]";
/*
 * A section is a category, so its hue may not be the accent (which means
 * "selected") or a warning (which means "something is wrong"): the stream
 * section used to be amber, and a page of amber nodes read as a page of
 * warnings. The root is neutral, the request is the user role's blue, the
 * response is informational and the stream is the live teal, which is what
 * streaming already means everywhere else in the console. The root card is
 * neutral for the same reason - a violet root looked selected.
 */
const CARD_ROOT = "border-border-strong from-secondary to-card shadow-[var(--shadow-sm)]";
const CARD_SELECTED = "z-[4] border-brand bg-brand-soft/40 shadow-[0_0_0_2px_var(--accent-border),var(--shadow-md)]";
const CARD_FOCUS =
  "z-[4] border-[color-mix(in_srgb,var(--ring-color)_55%,transparent)] shadow-[0_0_0_2px_color-mix(in_srgb,var(--ring-color)_45%,transparent),0_0_20px_color-mix(in_srgb,var(--ring-color)_24%,transparent)]";
const CARD_DIMMED = "opacity-30 saturate-[0.45]";
const CARD_MAIN = "xir-card-main flex min-w-0 items-center gap-2";
const CARD_ICON = "xir-card-icon grid size-[26px] flex-none place-items-center rounded-lg";
const CARD_ICON_TINT = "bg-[color-mix(in_srgb,var(--sec-color)_13%,transparent)] text-[var(--sec-color)]";
const CARD_ICON_SEALED = "bg-[color-mix(in_srgb,var(--text-tertiary)_12%,transparent)] text-faint";
const CARD_TITLES = "xir-card-titles flex min-w-0 flex-col gap-px";
const CARD_NAME = "xir-card-name truncate text-sm leading-[1.25] font-semibold";
const CARD_TYPE = "xir-card-type truncate font-mono text-label leading-[1.3] text-faint";
const CARD_LOCK = "xir-card-lock ml-auto flex-none text-faint";
const CARD_FOOT = "xir-card-foot flex min-w-0 items-center justify-between gap-2";
const CARD_POINT =
  "xir-point max-w-[178px] truncate rounded-pill border border-[color-mix(in_srgb,var(--sec-color)_36%,transparent)] bg-[color-mix(in_srgb,var(--sec-color)_8%,transparent)] px-[7px] py-px font-mono text-label leading-[1.4] text-[var(--sec-color)]";
const CARD_NOPOINT = "xir-nopoint text-label whitespace-nowrap text-faint";
const CARD_DOTS = "xir-dots inline-flex flex-none items-center gap-[3px]";
const CARD_DOT = "size-[7px] rounded-full shadow-[0_0_0_2px_color-mix(in_srgb,var(--surface-1)_90%,transparent)]";
const CARD_DOT_MORE = "text-label not-italic text-faint";
const COLLAPSE =
  "xir-collapse absolute top-1/2 right-[-14px] z-[2] grid size-7 -translate-y-1/2 place-items-center rounded-full border border-border bg-accent text-muted-foreground transition-[border-color,color,transform] hover:scale-110 hover:border-[var(--sec-color)] hover:text-[var(--sec-color)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand";
const COLLAPSE_COUNT = "xir-collapse-count font-mono text-label leading-none";
const COLLAPSE_MINUS = "xir-collapse-minus text-xs leading-none";
const TOOLBAR =
  "xir-toolbar absolute top-3 left-3 z-[6] flex items-center gap-1 rounded-lg border border-border-subtle bg-card/85 p-1.5 shadow-sm backdrop-blur-[10px] backdrop-saturate-[1.2] max-[720px]:max-w-[calc(100%_-_24px)] max-[720px]:flex-wrap";
const TOOLBAR_SEP = "xir-toolbar-sep mx-0.5 h-4 w-px bg-border-subtle";
const ZOOM = "xir-zoom min-w-[38px] text-center font-mono text-label text-muted-foreground";
const FILTER_NOTE =
  "xir-filter-note absolute top-[58px] left-3 z-[6] rounded-md border border-warning-border bg-warning-soft px-2.5 py-1.5 text-label text-warning";
const BRAND =
  "xir-brand pointer-events-none absolute top-3.5 right-4 z-[5] flex items-center gap-1.5 text-label font-medium tracking-[0.08em] text-faint uppercase";
const HINT = "xir-hint absolute bottom-3 left-3 z-[5] flex flex-wrap items-center gap-2";
const REP_CHIP =
  "xir-rep-chip cursor-help rounded-pill border border-border-subtle bg-card/80 px-2.5 py-[3px] text-label text-muted-foreground backdrop-blur-[8px]";
const STATIC_NOTE = "xir-static-note text-label text-faint max-[720px]:hidden";
const LEGEND_POP = "xir-legend-pop w-72";
const LEGEND_TITLE = "mt-0 mb-2 text-xs font-semibold text-foreground";
const LEGEND_GRID = "xir-legend-grid mb-2.5 grid grid-cols-[14px_1fr] items-center gap-x-2 gap-y-1.5 text-label text-muted-foreground";
const LEGEND_SWATCH = "xir-legend-swatch size-3 rounded-[4px] bg-[var(--sec-color)]";
const LEGEND_LIST = "xir-legend-list m-0 flex list-none flex-col gap-[7px] p-0";
const LEGEND_ITEM = "flex items-center gap-2 text-label leading-[1.4] text-muted-foreground";
const LEGEND_ICON = "shrink-0 text-faint";
const LEGEND_DOT =
  "xir-legend-dot size-2 shrink-0 rounded-full bg-brand shadow-[0_0_0_3px_color-mix(in_srgb,var(--accent)_18%,transparent)]";
const LEGEND_FLOW = "xir-legend-flow w-[18px] shrink-0 border-t-2 border-dashed border-info";
const LEGEND_BRANCH =
  "xir-legend-branch grid size-5 shrink-0 place-items-center rounded-full border border-border font-mono text-label text-muted-foreground";

// One icon per structural position; the fallback follows the node kind.
function nodeIcon(node: XirStructureNode): LucideIcon {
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

const clamp = (value: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, value));

function edgePath(from: XirCard, to: XirCard): string {
  const fx = from.x + XIR_CARD_W;
  const fy = from.y;
  const tx = to.x;
  const ty = to.y;
  const dx = Math.max((tx - fx) * 0.5, 42);
  return `M ${fx} ${fy} C ${fx + dx} ${fy}, ${tx - dx} ${ty}, ${tx} ${ty}`;
}

export function XirStructureMap({ index, pluginIndex, focusPlugin = null, selectedId = "", onSelect }: XirStructureMapProps) {
  const { t, language } = useI18n();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [size, setSize] = useState({ w: 960, h: 600 });
  const [view, setView] = useState({ x: 40, y: 40, k: 0.8 });
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());
  const [hooksOnly, setHooksOnly] = useState(false);
  const [panning, setPanning] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [fsFallback, setFsFallback] = useState(false);
  const fitRequested = useRef(true);
  const pointers = useRef<Map<number, XirPoint>>(new Map());
  const pinch = useRef<XirPinch | null>(null);

  // The initial branch state opens the first three levels; a new structure
  // document (there is only one, static) resets it.
  useEffect(() => {
    setCollapsed(defaultCollapsedIds(index));
    fitRequested.current = true;
  }, [index]);

  const hooked = useMemo<Set<string>>(() => hookedNodeIds(index.nodes, pluginIndex, { enabledOnly: true }), [index, pluginIndex]);
  const hooksFilterActive = hooksOnly && hooked.size > 0;
  const hidden = useMemo<Set<string>>(
    () => (hooksFilterActive ? hooksOnlyHidden(index.nodes, index, hooked) : new Set<string>()),
    [hooksFilterActive, index, hooked],
  );
  const layout = useMemo<XirLayout>(() => layoutXirTree(index, { collapsed, hidden }), [index, collapsed, hidden]);

  // A focused plugin's points and the hooks-only set both live below the
  // default-collapsed groups. Expand their ancestors so the highlight is
  // actually visible instead of dimming a tree that contains nothing.
  const expandTargets = useMemo<string[]>(() => {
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
  const cardFacts = useMemo<Map<string, XirCardFacts>>(() => {
    const facts = new Map<string, XirCardFacts>();
    for (const card of layout.cards) {
      const acting: XirPlugin[] = pluginsForNode(card.node, pluginIndex);
      const enabledActing = acting.filter((plugin) => plugin.enabled);
      const focusMatch = focusPlugin !== null && acting.some((plugin) => plugin.id === focusPlugin.id);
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
    const k = clamp(Math.min((size.w - pad) / layout.width, (size.h - pad) / layout.height, 1.1), 0.2, 2.5);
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
      const entry = entries[0];
      if (!entry) return;
      const rect = entry.contentRect;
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
  }, [anchorTop]);

  const zoomAt = useCallback((px: number, py: number, factor: number) => {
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
    const onWheel = (event: WheelEvent) => {
      event.preventDefault();
      const rect = el.getBoundingClientRect();
      zoomAt(event.clientX - rect.left, event.clientY - rect.top, Math.exp(-event.deltaY * 0.0014));
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [zoomAt]);

  const isInteractive = (target: EventTarget | null): boolean =>
    Boolean(
      (target as Element | null)?.closest?.(".xir-card, .xir-toolbar, .xir-hint, button, a, input, [role='switch'], [role='dialog']"),
    );

  const onPointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (isInteractive(event.target)) return;
    const el = containerRef.current;
    el?.setPointerCapture?.(event.pointerId);
    pointers.current.set(event.pointerId, { x: event.clientX, y: event.clientY });
    if (pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()];
      if (a && b) {
        pinch.current = { dist: Math.hypot(a.x - b.x, a.y - b.y), k: view.k };
      }
    }
    setPanning(true);
  };

  const onPointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    if (!pointers.current.has(event.pointerId)) return;
    const prev = pointers.current.get(event.pointerId);
    if (!prev) return;
    pointers.current.set(event.pointerId, { x: event.clientX, y: event.clientY });
    if (pointers.current.size === 2 && pinch.current) {
      const [a, b] = [...pointers.current.values()];
      if (!a || !b) return;
      const dist = Math.hypot(a.x - b.x, a.y - b.y);
      const rect = containerRef.current?.getBoundingClientRect();
      if (!rect) return;
      const mx = (a.x + b.x) / 2 - rect.left;
      const my = (a.y + b.y) / 2 - rect.top;
      const target = clamp(pinch.current.k * (dist / (pinch.current.dist || 1)), 0.2, 2.5);
      zoomAt(mx, my, target / view.k);
      return;
    }
    setView((v) => ({ ...v, x: v.x + event.clientX - prev.x, y: v.y + event.clientY - prev.y }));
  };

  const onPointerUp = (event: React.PointerEvent<HTMLDivElement>) => {
    pointers.current.delete(event.pointerId);
    if (pointers.current.size < 2) pinch.current = null;
    if (pointers.current.size === 0) setPanning(false);
  };

  const toggleCollapse = (id: string) => {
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

  const zoomButton = (factor: number) => {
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
    const onKey = (event: KeyboardEvent) => {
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
    // biome-ignore lint/a11y/useSemanticElements: the canvas is a pan/zoom surface with pointer handlers, not a form grouping; a fieldset would change the layout.
    <div
      ref={containerRef}
      className={cn(
        CANVAS,
        panning ? "cursor-grabbing" : "cursor-grab",
        fsFallback ? CANVAS_FALLBACK : CANVAS_VIEWPORT,
        "xir-canvas",
        panning && "is-panning",
        fsFallback && "is-fullscreen-fallback",
      )}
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
      <p className="xir-sr-only sr-only">{t("xir.mapDescription")}</p>
      <div
        className={WORLD}
        style={{
          width: layout.width,
          height: layout.height,
          transform: `translate(${view.x}px, ${view.y}px) scale(${view.k})`,
        }}
      >
        <svg className={EDGES} width={layout.width} height={layout.height} aria-hidden="true">
          {layout.links.map((link) => {
            const facts = cardFacts.get(link.to.id);
            const section = facts?.section || "exchange";
            const flowPlugin = focusPlugin ? (facts?.focusMatch && focusPlugin.enabled ? focusPlugin : null) : facts?.enabledActing[0];
            const dimmed = Boolean(focusPlugin) && !facts?.focusMatch;
            const d = edgePath(link.from, link.to);
            return (
              <g
                key={`${link.from.id}->${link.to.id}`}
                data-from={link.from.id}
                data-to={link.to.id}
                className={cn("xir-edge", SECTION_CLASS[section], dimmed && EDGE_DIMMED, dimmed && "is-dimmed")}
              >
                <path className={cn(EDGE_BASE, "xir-edge-base")} d={d} pathLength={1} />
                {flowPlugin ? (
                  <path className={cn(EDGE_FLOW, "xir-edge-flow")} d={d} style={{ stroke: pluginColor(flowPlugin.id) }} />
                ) : null}
              </g>
            );
          })}
        </svg>

        {layout.cards.map((card, i) => {
          const facts = cardFacts.get(card.id);
          const node = card.node;
          const Icon = nodeIcon(node);
          const sealed = node.flags?.includes("sealed");
          const selected = selectedId === node.id;
          const dots = facts?.enabledActing ?? [];
          const ringColor = facts?.focusMatch ? focusColor : "";
          return (
            // biome-ignore lint/a11y/useSemanticElements: the card contains a nested collapse button, so it cannot itself be a button element.
            <div
              key={card.id}
              className={cn(
                CARD,
                sealed ? CARD_SEALED : CARD_GRADIENT,
                node.kind === "root" && CARD_ROOT,
                selected && CARD_SELECTED,
                facts?.focusMatch && CARD_FOCUS,
                facts?.dimmed && CARD_DIMMED,
                "xir-card",
                SECTION_CLASS[facts?.section ?? "exchange"],
                node.kind === "root" && "xir-root",
                sealed && "is-sealed",
                selected && "is-selected",
                facts?.focusMatch && "is-focus-match",
                facts?.dimmed && "is-dimmed",
                dots.length && "is-hooked",
              )}
              style={
                {
                  left: card.x,
                  top: card.y - XIR_CARD_H / 2,
                  width: XIR_CARD_W,
                  height: XIR_CARD_H,
                  "--enter-delay": `${Math.min(i * 16, 360)}ms`,
                  ...(ringColor ? { "--ring-color": ringColor } : {}),
                } as React.CSSProperties
              }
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
              <span
                className={cn(
                  "xir-card-spine absolute top-2 bottom-2 left-0 w-[3px] rounded-r-[3px] bg-[var(--sec-color)] transition-opacity",
                  sealed ? "opacity-25" : dots.length ? "opacity-100" : "opacity-55",
                )}
                aria-hidden="true"
              />
              <div className={CARD_MAIN}>
                <span className={cn(CARD_ICON, sealed ? CARD_ICON_SEALED : CARD_ICON_TINT)} aria-hidden="true">
                  <Icon size={14} strokeWidth={1.8} />
                </span>
                <span className={CARD_TITLES}>
                  <span className={cn(CARD_NAME, sealed ? "text-muted-foreground" : "text-foreground", node.kind === "root" && "text-md")}>
                    {localizedName(node, language)}
                  </span>
                  <span className={CARD_TYPE} title={node.type}>
                    {node.type}
                  </span>
                </span>
                {sealed ? <Lock className={CARD_LOCK} size={12} aria-hidden="true" /> : null}
              </div>
              <div className={CARD_FOOT}>
                {node.point ? (
                  <code className={CARD_POINT} title={node.point}>
                    {node.point}
                  </code>
                ) : (
                  <span className={CARD_NOPOINT}>{sealed ? t("xir.sealedTag") : t("xir.noPoint")}</span>
                )}
                {dots.length ? (
                  <span className={CARD_DOTS} aria-hidden="true">
                    {dots.slice(0, 4).map((plugin) => (
                      <i
                        key={plugin.id}
                        className={CARD_DOT}
                        title={localizedName(plugin, language)}
                        style={{ background: pluginColor(plugin.id) }}
                      />
                    ))}
                    {dots.length > 4 ? <em className={CARD_DOT_MORE}>+{dots.length - 4}</em> : null}
                  </span>
                ) : null}
              </div>
              {card.childCount ? (
                <button
                  type="button"
                  className={COLLAPSE}
                  aria-expanded={!card.collapsed}
                  aria-label={t("xir.toggleBranch", { name: localizedName(node, language) })}
                  title={t("xir.toggleBranch", { name: localizedName(node, language) })}
                  onClick={(event) => {
                    event.stopPropagation();
                    toggleCollapse(card.id);
                  }}
                  onKeyDown={(event) => event.stopPropagation()}
                >
                  {card.collapsed ? (
                    <span className={COLLAPSE_COUNT}>{card.childCount}</span>
                  ) : (
                    <span className={COLLAPSE_MINUS} aria-hidden="true">
                      −
                    </span>
                  )}
                </button>
              ) : null}
            </div>
          );
        })}
      </div>

      <span aria-hidden="true" className={VIGNETTE} />

      <div className={TOOLBAR} role="toolbar" aria-label={t("xir.toolbarAria")}>
        <Button variant="subtle" size="icon-sm" onClick={expandAll} title={t("xir.expandAll")} aria-label={t("xir.expandAll")}>
          <ListTree size={14} aria-hidden="true" />
        </Button>
        <Button
          variant="subtle"
          size="icon-sm"
          onClick={collapseDefault}
          title={t("xir.collapseDefault")}
          aria-label={t("xir.collapseDefault")}
        >
          <Network size={14} aria-hidden="true" />
        </Button>
        <Button variant="subtle" size="icon-sm" onClick={requestFit} title={t("xir.fit")} aria-label={t("xir.fit")}>
          <Maximize2 size={14} aria-hidden="true" />
        </Button>
        <Button
          variant="subtle"
          size="icon-sm"
          className="xir-fs-toggle"
          onClick={toggleFullscreen}
          aria-pressed={isFull}
          title={isFull ? t("xir.fullscreenExit") : t("xir.fullscreenEnter")}
          aria-label={isFull ? t("xir.fullscreenExit") : t("xir.fullscreenEnter")}
        >
          {isFull ? <Shrink size={14} aria-hidden="true" /> : <Expand size={14} aria-hidden="true" />}
        </Button>
        <span className={TOOLBAR_SEP} aria-hidden="true" />
        <Button variant="subtle" size="icon-sm" onClick={() => zoomButton(1 / 1.25)} title={t("xir.zoomOut")} aria-label={t("xir.zoomOut")}>
          <ZoomOut size={14} aria-hidden="true" />
        </Button>
        <span className={ZOOM} aria-live="off">
          {Math.round(view.k * 100)}%
        </span>
        <Button variant="subtle" size="icon-sm" onClick={() => zoomButton(1.25)} title={t("xir.zoomIn")} aria-label={t("xir.zoomIn")}>
          <ZoomIn size={14} aria-hidden="true" />
        </Button>
        <span className={TOOLBAR_SEP} aria-hidden="true" />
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
          <PopoverContent className={LEGEND_POP} side="bottom" align="start">
            <h4 className={LEGEND_TITLE}>{t("xir.legend")}</h4>
            <div className={LEGEND_GRID}>
              <span className={cn(LEGEND_SWATCH, "xir-sec-request")} aria-hidden="true" />
              <span>{t("xir.section.request")}</span>
              <span className={cn(LEGEND_SWATCH, "xir-sec-response")} aria-hidden="true" />
              <span>{t("xir.section.response")}</span>
              <span className={cn(LEGEND_SWATCH, "xir-sec-stream")} aria-hidden="true" />
              <span>{t("xir.section.stream")}</span>
            </div>
            <ul className={LEGEND_LIST}>
              <li className={LEGEND_ITEM}>
                <Lock className={LEGEND_ICON} size={12} aria-hidden="true" /> {t("xir.legendSealed")}
              </li>
              <li className={LEGEND_ITEM}>
                <span className={LEGEND_DOT} aria-hidden="true" /> {t("xir.legendDots")}
              </li>
              <li className={LEGEND_ITEM}>
                <span className={LEGEND_FLOW} aria-hidden="true" /> {t("xir.legendFlow")}
              </li>
              <li className={LEGEND_ITEM}>
                <span className={LEGEND_BRANCH} aria-hidden="true">
                  3
                </span>{" "}
                {t("xir.legendBranch")}
              </li>
            </ul>
          </PopoverContent>
        </Popover>
      </div>

      <div className={BRAND} aria-hidden="true">
        <Network size={12} strokeWidth={1.8} />
        <span>{t("xir.brand")}</span>
      </div>

      {hooksOnly && !hooked.size ? (
        <div className={FILTER_NOTE} role="status">
          {t("xir.hooksOnlyEmpty")}
        </div>
      ) : null}

      <div className={HINT} aria-hidden={false}>
        {index.representations.map((rep) => (
          <span key={rep.id} className={REP_CHIP} title={language === "en" ? rep.description : rep.description_zh || rep.description}>
            {language === "en" ? rep.name : rep.name_zh || rep.name}
          </span>
        ))}
        <span className={STATIC_NOTE}>{t("xir.staticHint")}</span>
      </div>
    </div>
  );
}
