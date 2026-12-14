import type { ReactNode } from "react";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";

// Shared formatting and layout for the system page. These helpers used to be
// private to the single SystemPage module; every panel on the page needs them,
// and three copies of formatBytes would drift.

/*
 * One panel on the system page.
 *
 * Every tab is the same surface: a card with a hairline under its header and a
 * body that stacks its sections four units apart. The header is the only place
 * the panel title lives, so the body never restates it. The legacy `panel-head`
 * and `panel-head-actions` tokens stay on the two header elements because the
 * smoke suite and the pages that are still `.jsx` address them by class; the
 * utilities beside them are what actually draws the box once the legacy sheet
 * is gone.
 *
 * The card is padded zero and the header/body own their own padding, because
 * the header's hairline has to run the full width of the surface.
 */
export type SystemPanelProps = {
  title: ReactNode;
  /** A muted second line under the title; omit for a title-only header. */
  description?: ReactNode;
  /** Controls on the right of the header, aligned to its first line. */
  actions?: ReactNode;
  children: ReactNode;
  className?: string;
};

export function SystemPanel({ title, description, actions, children, className }: SystemPanelProps) {
  return (
    <Card as="section" className={cn("rounded-xl p-0 shadow-[var(--shadow-xs)]", className)}>
      <div className="panel-head mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4">
        <div className="min-w-0">
          <h2 className="text-base font-semibold text-foreground">{title}</h2>
          {description ? <p className="mt-1 text-xs leading-relaxed text-muted-foreground">{description}</p> : null}
        </div>
        {actions ? <div className="panel-head-actions flex flex-wrap items-center gap-2">{actions}</div> : null}
      </div>
      <div className="flex flex-col gap-4 p-5">{children}</div>
    </Card>
  );
}

/*
 * A section heading inside a panel body.
 *
 * The note is the right-hand side of the same baseline, so a count or a unit
 * sits beside the heading rather than under it. The body's `gap-4` is what
 * separates the section from the block above it, which is why the legacy
 * top/bottom margins are zeroed here instead of being reproduced.
 */
export type SystemSubheadProps = {
  title: ReactNode;
  note?: ReactNode;
  className?: string;
};

export function SystemSubhead({ title, note, className }: SystemSubheadProps) {
  return (
    <div className={cn("system-subhead my-0 flex flex-wrap items-baseline justify-between gap-3", className)}>
      <h3 className="text-sm font-semibold text-foreground">{title}</h3>
      {note ? <span className="system-note text-xs leading-relaxed text-muted-foreground">{note}</span> : null}
    </div>
  );
}

/*
 * The definition grid the system facts live in.
 *
 * `auto-fit` with a 13rem floor is what keeps the grid responsive: a wide
 * panel gets four or five columns, a phone gets one, and the floor is clamped to
 * the container so it can never push the page wider than the viewport.
 * `tight` is the single-column variant used inside a gauge, where the facts are
 * a footnote to the ring rather than a grid of their own.
 */
export type SystemFactsProps = {
  children: ReactNode;
  tight?: boolean;
  className?: string;
};

export function SystemFacts({ children, tight = false, className }: SystemFactsProps) {
  return (
    <div
      className={cn(
        "system-kv grid gap-x-4 gap-y-2",
        tight ? "grid-cols-1" : "grid-cols-[repeat(auto-fit,minmax(13rem,1fr))]",
        tight && "system-kv-tight",
        className,
      )}
    >
      {children}
    </div>
  );
}

export type SystemFactProps = {
  label: ReactNode;
  value: ReactNode;
  /** A legacy tone class such as `system-fact-warn`. */
  accent?: string;
};

export function SystemFact({ label, value, accent = "" }: SystemFactProps) {
  return (
    <div className={cn("system-fact flex min-w-0 items-baseline justify-between gap-3 border-b border-border-subtle py-[7px]", accent)}>
      <span className="text-sm text-faint">{label}</span>
      <strong
        className={cn(
          "mono min-w-0 text-right text-sm font-semibold [overflow-wrap:anywhere]",
          accent ? "text-warning" : "text-foreground",
        )}
      >
        {value === undefined || value === null || value === "" ? "—" : value}
      </strong>
    </div>
  );
}

/** A Postgres byte setting: `raw`/`value` plus the unit it is expressed in. */
export type SettingBytes = {
  raw?: number | string;
  value?: number | string;
  unit?: string;
};

// Postgres reports byte settings with unit "8kB" (shared_buffers) or "B"
// (work_mem); the raw value is only meaningful converted.
export function formatSettingBytes(setting: SettingBytes): string {
  const raw = Number(setting.raw ?? setting.value);
  if (!Number.isFinite(raw)) {
    return "";
  }
  const multiplier = setting.unit === "8kB" ? 8192 : 1;
  return formatBytes(raw * multiplier);
}

export function formatBytes(value: unknown): string {
  const bytes = Number(value);
  if (!Number.isFinite(bytes)) {
    return "—";
  }
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let scaled = Math.abs(bytes);
  let unit = 0;
  while (scaled >= 1024 && unit < units.length - 1) {
    scaled /= 1024;
    unit += 1;
  }
  const rendered = unit === 0 ? scaled.toFixed(0) : scaled.toFixed(scaled >= 100 ? 0 : scaled >= 10 ? 1 : 2);
  return `${bytes < 0 ? "-" : ""}${rendered} ${units[unit]}`;
}

export function formatRate(bytesPerSecond: unknown): string {
  const rate = Number(bytesPerSecond);
  if (!Number.isFinite(rate)) {
    return "—";
  }
  return `${formatBytes(rate)}/s`;
}

export function formatCount(value: unknown): string {
  const number = Number(value);
  if (!Number.isFinite(number)) {
    return "—";
  }
  return number.toLocaleString("en-US");
}

export function formatNumber(value: unknown, digits = 2): string {
  const number = Number(value);
  if (!Number.isFinite(number)) {
    return "—";
  }
  return number.toFixed(digits);
}

// Ratio in [0,1] rendered as a percentage.
export function formatPercent(value: unknown): string {
  const number = Number(value);
  if (!Number.isFinite(number)) {
    return "—";
  }
  return `${(number * 100).toFixed(2)} %`;
}

// Value that is already expressed in percentage points, which is how the host
// metrics endpoint reports CPU and memory usage.
export function formatPercentPoints(value: unknown, digits = 1): string {
  const number = Number(value);
  if (!Number.isFinite(number)) {
    return "—";
  }
  return `${number.toFixed(digits)} %`;
}

export function formatMs(value: unknown): string {
  const ms = Number(value);
  if (!Number.isFinite(ms)) {
    return "—";
  }
  if (ms >= 1000) {
    return `${(ms / 1000).toFixed(2)} s`;
  }
  if (ms >= 1) {
    return `${ms.toFixed(ms >= 100 ? 0 : 1)} ms`;
  }
  return `${(ms * 1000).toFixed(0)} µs`;
}

export function formatUptime(seconds: unknown): string {
  const total = Number(seconds);
  if (!Number.isFinite(total) || total < 0) {
    return "—";
  }
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  if (days > 0) {
    return `${days}d ${hours}h`;
  }
  if (hours > 0) {
    return `${hours}h ${minutes}m`;
  }
  return `${minutes}m ${Math.floor(total % 60)}s`;
}
