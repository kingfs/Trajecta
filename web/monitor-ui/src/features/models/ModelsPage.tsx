import { Suspense } from "react";
import { useSearchParams } from "react-router-dom";
import { SkeletonText } from "@/components/patterns/skeleton";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { type ModelSquare, modelSquareSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { normalizeAnalyticsWindow } from "@/lib/monitor";
import { setUrlParam } from "@/lib/url/param";
import { ModelsUsagePanel } from "@/routes/models/ModelsUsagePanel";
import { ModelAliasesPanel } from "./ModelAliasesPanel";
import { ModelInventoryTable } from "./ModelInventoryTable";
/*
 * One Models page, three tabs (Task 3.27): Inventory (the aggregate square read
 * rendered as a table), Usage (the traffic list) and Aliases. The separate live
 * statistics entry is gone; both reads share the same aggregate DTO.
 */
export function ModelsPage() {
  const { t } = useI18n();
  const square = useJSON<ModelSquare>(apiPaths.modelSquare, [], { schema: modelSquareSchema });
  return (
    <TabbedPage
      title={t("nav.models")}
      defaultTab="inventory"
      tabs={[
        {
          id: "inventory",
          label: t("models.tabInventory"),
          element: (
            <Suspense fallback={<SkeletonText lines={4} />}>
              {square.loading && !square.data ? <SkeletonText lines={4} /> : <ModelInventoryTable items={square.data?.items ?? []} />}
            </Suspense>
          ),
        },
        { id: "usage", label: t("models.tabUsage"), element: <ModelsUsagePanel />, actions: <UsageWindowControl /> },
        { id: "aliases", label: t("routing.modelAliases"), element: <ModelAliasesPanel /> },
      ]}
    />
  );
}

function UsageWindowControl() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setUrlParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    next.delete("page");
    setSearchParams(next);
  };
  return <WindowToggle value={windowValue} onChange={setWindow} label={t("models.window")} />;
}
