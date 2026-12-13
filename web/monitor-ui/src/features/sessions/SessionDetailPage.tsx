import { type ComponentType, type LazyExoticComponent, lazy, Suspense } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { useUiVariant } from "@/app/featureFlags";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { ErrorState } from "@/components/patterns/error-state";
import { PageHeader } from "@/components/patterns/page-header";
import { SkeletonText } from "@/components/patterns/skeleton";
import { TabStrip, Tabs, TabsContent } from "@/components/patterns/tabbed-page";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { type SessionDetail, sessionDetailSchema } from "@/lib/api/schemas";
import { formatDateTime } from "@/lib/format";
import { useI18n } from "@/lib/i18n";

const LegacySessionDetail = lazy(() =>
  import("@/features/legacy/SessionDetailLegacy").then((module) => ({ default: module.LegacySessionDetail })),
);

type TabValue = "timeline" | "usage" | "traces";
type TabProps = { detail: SessionDetail | null };
type TabDefinition = { value: TabValue; labelKey: string; Component: LazyExoticComponent<ComponentType<TabProps>> };

const SESSION_TABS: readonly TabDefinition[] = [
  { value: "timeline", labelKey: "sessionDetail.timeline", Component: lazy(() => import("./tabs/Timeline")) },
  { value: "usage", labelKey: "sessionDetail.usage", Component: lazy(() => import("./tabs/Usage")) },
  { value: "traces", labelKey: "nav.traces", Component: lazy(() => import("./tabs/Traces")) },
];

function normalizeTab(value: string | null): TabValue {
  return SESSION_TABS.some((tab) => tab.value === value) ? (value as TabValue) : "timeline";
}

export function SessionDetailPage() {
  const variant = useUiVariant();
  return variant === "next" ? <SessionDetailNext /> : <LegacySessionDetail />;
}

/** The rewritten session page: three tabs, session ID as the H1 (Task 3.9). */
function SessionDetailNext() {
  const { sessionID = "" } = useParams();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const detail = useJSON<SessionDetail>(apiPaths.session(sessionID), [sessionID], { schema: sessionDetailSchema });
  const active = normalizeTab(searchParams.get("tab"));
  const definition: TabDefinition = SESSION_TABS.find((tab) => tab.value === active) ?? (SESSION_TABS[0] as TabDefinition);
  const ActiveTab = definition.Component;
  const summary = detail.data?.summary;

  const selectTab = (nextValue: string) => {
    const next = new URLSearchParams(searchParams);
    if (nextValue === "timeline") {
      next.delete("tab");
    } else {
      next.set("tab", nextValue);
    }
    setSearchParams(next, { replace: true });
  };

  return (
    <div className="shell shell-detail flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader
        title={summary?.session_id || sessionID || t("sessionDetail.fallback")}
        actions={
          <div className="flex items-center gap-2">
            {summary?.last_model ? <InlineTag tone="accent">{summary.last_model}</InlineTag> : null}
            {summary?.providers?.length ? <InlineTag>{summary.providers.join(" · ")}</InlineTag> : null}
            <DetailMetaPill label={t("common.requests")} value={summary?.request_count ?? 0} />
            <DetailMetaPill label={t("sessionDetail.firstSeen")} value={formatDateTime(summary?.first_seen)} />
            <DetailMetaPill label={t("sessionDetail.lastSeen")} value={formatDateTime(summary?.last_seen)} />
          </div>
        }
      />
      {detail.error ? <ErrorState title={t("sessionDetail.loadError")} message={detail.error} /> : null}
      {detail.loading && !detail.data ? (
        <div className="rounded-lg border border-border-subtle bg-card p-4">
          <SkeletonText lines={3} />
        </div>
      ) : null}
      {detail.data ? (
        <Tabs value={active} onValueChange={selectTab}>
          <div className="sticky top-[var(--sticky-offset,0px)] z-(--z-sticky) -mx-6 border-b border-border-subtle bg-background px-6 pt-1 pb-2 trace-tabs [&_[role=tablist]]:mb-0 max-md:[&_[role=tablist]]:grid max-md:[&_[role=tablist]]:grid-cols-3 max-md:[&_[role=tablist]]:overflow-visible [&_[role=tab]]:min-h-11">
            <TabStrip
              tabs={SESSION_TABS.map((tab) => ({ id: tab.value, label: t(tab.labelKey) }))}
              activeId={active}
              onSelect={selectTab}
              label={t("common.pageSections")}
            />
          </div>
          <TabsContent value={active} className="pt-4">
            <Suspense fallback={<SkeletonText lines={3} />}>
              <ActiveTab detail={detail.data} />
            </Suspense>
          </TabsContent>
        </Tabs>
      ) : null}
    </div>
  );
}
