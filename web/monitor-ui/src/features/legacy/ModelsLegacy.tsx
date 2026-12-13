import { useSearchParams } from "react-router-dom";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { useI18n } from "@/lib/i18n";
import { normalizeAnalyticsWindow } from "@/lib/monitor";
import { setUrlParam } from "@/lib/url/param";
import { ModelSquarePanel } from "@/routes/models/ModelSquarePanel";
import { ModelsUsagePanel } from "@/routes/models/ModelsUsagePanel";
/**
 * The model page is two questions on one address.
 *
 * 模型广场 answers "what can this installation route right now" and is the
 * default, because that is the question an operator has when they arrive from
 * the rail. 实时统计 answers "what is being used" over a time window and is one
 * tab away; it keeps the analytics list that used to own the whole page.
 *
 * The window picker belongs to the statistics tab only. It is supplied through
 * the tab's `actions` slot so the page header never shows a range control over
 * a catalogue that has no time dimension.
 */
export function ModelsLegacy() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("nav.models")}
      defaultTab="square"
      tabs={[
        { id: "square", label: t("models.tabSquare"), element: <ModelSquarePanel /> },
        { id: "usage", label: t("models.tabUsage"), element: <ModelsUsagePanel />, actions: <UsageWindowControl /> },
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
