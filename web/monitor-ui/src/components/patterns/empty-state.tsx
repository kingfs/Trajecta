import { CircleAlert, Inbox } from "lucide-react";
import type React from "react";
import { cn } from "@/lib/utils";

/*
 * The one "there is nothing here" surface. It replaces
 * the retired components/common/EmptyState.jsx with the same props and the same two
 * shapes, written against the primitives instead of the legacy sheet.
 *
 * The full variant is a page-level state (a panel with nothing in it) and
 * carries a glyph; the compact one sits inside a card whose heading already
 * says what is empty, where a glyph would be one more thing between the reader
 * and the next panel. `tone` picks the glyph as well as the colour, because
 * colour never carries meaning on its own in this console.
 *
 * `action` is the way out: an empty state that says "no results" should be able
 * to offer the filter reset that would produce some.
 */
export type EmptyStateProps = {
  title: React.ReactNode;
  detail?: React.ReactNode;
  tone?: "default" | "danger";
  compact?: boolean;
  /** `undefined` picks the tone's glyph; `null` draws none. */
  icon?: React.ReactNode;
  action?: React.ReactNode;
  className?: string;
};

export function EmptyState({ title, detail, tone = "default", compact = false, icon, action, className }: EmptyStateProps) {
  const glyph =
    icon === undefined ? (
      tone === "danger" ? (
        <CircleAlert className="size-4" aria-hidden="true" />
      ) : (
        <Inbox className="size-4" aria-hidden="true" />
      )
    ) : (
      icon
    );
  return (
    <div
      data-slot="empty-state"
      className={cn(
        "flex gap-3 rounded-lg border border-dashed border-border",
        compact ? "items-center px-3 py-2.5" : "flex-col items-center justify-center px-4 py-8 text-center",
        tone === "danger" && "border-danger-border bg-danger-soft/40",
        className,
      )}
    >
      {compact || !glyph ? null : <span className={tone === "danger" ? "text-danger" : "text-faint"}>{glyph}</span>}
      <div className={cn("grid gap-1", compact && "min-w-0")}>
        <strong className={cn("font-sans text-sm font-medium", tone === "danger" ? "text-danger-strong" : "text-foreground")}>
          {title}
        </strong>
        {detail ? <div className="text-xs leading-relaxed text-muted-foreground">{detail}</div> : null}
        {action ? <div className="mt-1">{action}</div> : null}
      </div>
    </div>
  );
}
