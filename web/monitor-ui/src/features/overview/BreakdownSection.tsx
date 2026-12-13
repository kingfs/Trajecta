import { useState } from "react";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { OverviewBreakdown } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";

/*
 * "Main breakdown" with five dimensions instead of six (Task 3.20): routing
 * failure reasons folded into the review queue, the other five stay. On mobile
 * the list shows five rows and "show all" expands it; the dimension control is
 * a row of buttons rather than a six-cell segmented control.
 */
const DIMENSIONS = ["models", "providers", "endpoints", "upstreams", "finding_categories"] as const;
type Dimension = (typeof DIMENSIONS)[number];

export function BreakdownSection({ breakdown }: { breakdown: OverviewBreakdown | undefined }) {
  const { t } = useI18n();
  const [dimension, setDimension] = useState<Dimension>("models");
  const [showAll, setShowAll] = useState(false);
  const items = breakdown?.[dimension] ?? [];
  const visible = showAll ? items : items.slice(0, 5);
  return (
    <Panel
      title={t("overview.breakdown")}
      actions={
        <div className="flex flex-wrap gap-1">
          {DIMENSIONS.map((item) => (
            <Button key={item} variant={dimension === item ? "primary" : "ghost"} size="sm" onClick={() => setDimension(item)}>
              {t(`overview.dimension.${item}`)}
            </Button>
          ))}
        </div>
      }
    >
      {visible.length === 0 ? (
        <p className="m-0 text-sm text-muted-foreground">{t("overview.breakdownEmpty")}</p>
      ) : (
        <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
          {visible.map((item) => (
            <li key={item.label} className="flex min-w-0 items-center justify-between gap-3 text-sm">
              <span className="truncate text-foreground">{item.label || "—"}</span>
              <span className="tabular-nums text-muted-foreground">{item.count}</span>
            </li>
          ))}
        </ul>
      )}
      {items.length > 5 ? (
        <Button variant="ghost" size="sm" className="mt-2 justify-start" onClick={() => setShowAll((value) => !value)}>
          {showAll ? t("overview.showLess") : t("overview.showAll")}
        </Button>
      ) : null}
    </Panel>
  );
}
