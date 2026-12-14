import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { SkeletonText } from "@/components/patterns/skeleton";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";

/*
 * Masked events (Task 3.34). The list endpoint never returns a real value; the
 * masked stand-in is the only thing rendered here. A reveal endpoint does not
 * exist in this release, so there is nothing to expand (D69).
 */
type MaskEvent = { rule?: string; masked?: string; count?: number };

export function MaskEvents() {
  const { t } = useI18n();
  const events = useJSON<{ items?: MaskEvent[] }>(apiPaths.secretMasks, []);
  const items = events.data?.items ?? [];
  return (
    <Panel title={t("quality.masks")}>
      {events.error ? <EmptyState title={t("audit.loadFindingsError")} detail={events.error} tone="danger" /> : null}
      {events.loading && !events.data ? <SkeletonText lines={4} /> : null}
      {events.data && items.length === 0 ? <EmptyState title={t("quality.noMasks")} /> : null}
      {items.length ? (
        <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
          {items.map((event) => (
            <li key={`${event.rule}-${event.masked}`} className="flex items-center justify-between gap-3">
              <span className="font-mono text-xs text-foreground">{event.masked ?? "—"}</span>
              <span className="text-xs text-muted-foreground">{event.rule ?? "—"}</span>
              <span className="text-xs tabular-nums text-faint">{event.count ?? 0}</span>
            </li>
          ))}
        </ul>
      ) : null}
    </Panel>
  );
}
