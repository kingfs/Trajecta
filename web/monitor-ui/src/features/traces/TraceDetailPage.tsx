import { useQueryClient } from "@tanstack/react-query";
import { type ComponentType, type LazyExoticComponent, lazy, Suspense } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { useUiVariant } from "@/app/featureFlags";
import { EmptyState } from "@/components/patterns/empty-state";
import { ErrorState } from "@/components/patterns/error-state";
import { PageHeader } from "@/components/patterns/page-header";
import { SkeletonText } from "@/components/patterns/skeleton";
import { TabStrip, Tabs, TabsContent } from "@/components/patterns/tabbed-page";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, downloadBlob, type JSONPayload, postJSON } from "@/lib/api";
import { type TraceDetail, traceDetailSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { TraceActions } from "./TraceActions";
import { TraceSummary } from "./TraceSummary";

// The old page stays available as its own chunk until Task 3.8 deletes it, so
// a `?ui=next` reader never downloads 3,000 lines of legacy view code.
const LegacyTraceDetail = lazy(() => import("../legacy/TraceDetailLegacy").then((module) => ({ default: module.LegacyTraceDetail })));

/*
 * The trace detail page, four tabs instead of nine (Task 3.1).
 *
 * The old page is not deleted yet: `?ui=next` renders this shell, every other
 * value keeps the legacy page, so a rollout can be rolled back by one URL
 * parameter until Task 3.8 flips the default. The shell itself owns the
 * `GET /api/traces/{id}` read, which is what makes a tab switch a view change
 * rather than a reload: the header and the summary never remount, and each tab
 * owns only the sub-resource it draws.
 *
 * The four panels are separate lazy chunks on purpose. The conversation pulls
 * in markdown, the raw tab pulls in the code viewer, and the usage tab pulls in
 * the stat primitives; bundling them together would make the first paint pay
 * for panels the reader has not asked for.
 */

/*
 * What every tab is handed.
 *
 * The trace detail is read once by the shell and passed down instead of being
 * read again per tab. The type lives here because the shell is the only module
 * that can name every panel; a tab imports it as a type, so this module keeps
 * no runtime dependency on a panel it also lazy-loads.
 */
export type TraceTabProps = {
  traceID: string;
  detail: TraceDetail | null;
  /** Shown as the empty-state recovery when a tab has no parse yet. */
  onReanalyze?: () => void;
};

type TraceTabValue = "conversation" | "timeline" | "usage" | "raw";

type TraceTabDefinition = {
  value: TraceTabValue;
  labelKey: string;
  Component: LazyExoticComponent<ComponentType<TraceTabProps>>;
};

/*
 * The tab definitions, exactly four. Conversation is the landing view: the
 * reader came to see what the model saw. Timeline, Usage and Raw are readings
 * of the same exchange, so none of them is a separate destination.
 *
 * `value` is the URL token as well as the Radix value, which is why an old
 * `?tab=protocol` link is normalized below rather than 404ing into the
 * conversation.
 */
const conversationTab: TraceTabDefinition = {
  value: "conversation",
  labelKey: "traceDetail.tabConversation",
  Component: lazy(() => import("./tabs/Conversation")),
};

const timelineTab: TraceTabDefinition = {
  value: "timeline",
  labelKey: "requests.timeline",
  Component: lazy(() => import("./tabs/Timeline")),
};

const usageTab: TraceTabDefinition = {
  value: "usage",
  labelKey: "traceDetail.inspectorUsage",
  Component: lazy(() => import("./tabs/Usage")),
};

const rawTab: TraceTabDefinition = {
  value: "raw",
  labelKey: "traceDetail.tabRaw",
  Component: lazy(() => import("./tabs/Raw")),
};

const traceTabs: readonly TraceTabDefinition[] = [conversationTab, timelineTab, usageTab, rawTab];

/*
 * Old links keep working.
 *
 * The legacy page had nine tabs; a bookmarked `?tab=stats`, a notification
 * link to `?tab=request` or an audit link to `?tab=audit` must land on the
 * panel that now carries that reading, not on a blank page.
 */
const LEGACY_TAB_ALIASES: Record<string, TraceTabValue> = {
  conversation: "conversation",
  tools: "conversation",
  resources: "conversation",
  audit: "conversation",
  timeline: "timeline",
  trajectory: "timeline",
  usage: "usage",
  stats: "usage",
  request: "conversation",
  raw: "raw",
  protocol: "raw",
};

function normalizeTab(value: string | null): TraceTabValue {
  if (!value) {
    return conversationTab.value;
  }
  return LEGACY_TAB_ALIASES[value] ?? conversationTab.value;
}

/** The route module, kept as the one entry point App imports. */
export function TraceDetailPage() {
  // The same hook App uses, read again here because the page, not the route
  // table, owns the choice: App can keep one lazy route and one element.
  const variant = useUiVariant();
  return variant === "next" ? <TraceDetailNext /> : <LegacyTraceDetail />;
}

/** The rewritten page. Only mounted for `?ui=next`. */
function TraceDetailNext() {
  const { traceID = "" } = useParams();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();

  // One read of `GET /api/traces/{id}` for the whole page. The tab is not part
  // of the key and is not read by any tab, so switching panels leaves this
  // response and its header on screen.
  const detail = useJSON<TraceDetail>(apiPaths.trace(traceID), [traceID], { schema: traceDetailSchema });
  const queryClient = useQueryClient();

  const activeTab = normalizeTab(searchParams.get("tab"));
  const activeDefinition = traceTabs.find((tab) => tab.value === activeTab) ?? conversationTab;
  const ActiveTab = activeDefinition.Component;

  const header = detail.data?.header.meta;
  const usage = detail.data?.header.usage;
  const sessionID = detail.data?.session?.session_id || "";
  const project = detail.data?.project;
  const statusCode = header?.status_code ?? 0;
  const routeLabel = header?.selected_upstream_provider_preset || header?.selected_upstream_id || header?.routing_policy || "";

  // A trace opened from the session list or the live view keeps its way back;
  // a direct link lands on the trace list.
  const fromSessionID = searchParams.get("from_session") || "";
  const fromView = searchParams.get("view");
  const backLink = fromSessionID
    ? `/sessions/${encodeURIComponent(fromSessionID)}`
    : fromView === "sessions"
      ? "/traces?tab=sessions"
      : "/traces";

  const reanalyze = useWriteMutation<JSONPayload, void>({
    mutationFn: () => postJSON(apiPaths.traceReanalyze(traceID), { mode: "sync" }),
    // A re-analysis can change every derived reading of this trace, so the whole
    // trace prefix is refetched; the cached response stays on screen meanwhile.
    invalidate: [["GET", apiPaths.trace(traceID)]],
    success: "traceDetail.analysisRefresh",
  });

  const downloadTrace = async () => {
    let blob: Blob;
    try {
      blob = await downloadBlob(apiPaths.traceDownload(traceID));
    } catch {
      return;
    }
    const url = window.URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${traceID}.http`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.URL.revokeObjectURL(url);
  };

  const selectTab = (nextValue: string) => {
    const next = new URLSearchParams(searchParams);
    if (nextValue === conversationTab.value) {
      next.delete("tab");
    } else {
      next.set("tab", nextValue);
    }
    setSearchParams(next, { replace: true });
  };

  const actions = (
    <TraceActions
      backLink={backLink}
      disabled={!detail.data}
      pending={reanalyze.isPending}
      onReanalyze={() => reanalyze.mutate()}
      onDownload={downloadTrace}
    />
  );

  return (
    <div className="shell shell-detail flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader title={header?.model || t("traceDetail.traceFallback")} actions={actions} />

      {detail.error ? (
        <ErrorState
          title={t("traceDetail.loadError")}
          message={detail.error}
          onRetry={() => {
            void queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.trace(traceID)] });
          }}
        />
      ) : null}
      {detail.loading && !detail.data ? (
        <div className="rounded-lg border border-border-subtle bg-card p-4">
          <SkeletonText lines={6} />
        </div>
      ) : null}

      {detail.data ? (
        <>
          <TraceSummary detail={detail.data} />

          <Tabs value={activeTab} onValueChange={selectTab}>
            <div
              className="sticky top-[var(--sticky-offset,0px)] z-(--z-sticky) -mx-6 border-b border-border-subtle bg-background px-6 pt-1 pb-2 supports-[backdrop-filter]:bg-background/80 supports-[backdrop-filter]:backdrop-blur-[14px] trace-tabs [&_[role=tablist]]:mb-0 max-md:[&_[role=tablist]]:grid max-md:[&_[role=tablist]]:grid-cols-4 max-md:[&_[role=tablist]]:overflow-visible max-md:[&_[role=tab]]:min-w-0 max-md:[&_[role=tab]]:justify-center max-md:[&_[role=tab]]:px-1 [&_[role=tab]]:min-h-11"
              data-sticky-chrome
            >
              <TabStrip
                tabs={traceTabs.map((tab) => ({ id: tab.value, label: t(tab.labelKey) }))}
                activeId={activeTab}
                onSelect={selectTab}
                label={t("common.pageSections")}
              />
            </div>
            <TabsContent value={activeTab} className="pt-4">
              <Suspense
                fallback={
                  <div className="rounded-lg border border-border-subtle bg-card p-4">
                    <SkeletonText lines={3} />
                  </div>
                }
              >
                <ActiveTab traceID={traceID} detail={detail.data} onReanalyze={() => reanalyze.mutate()} />
              </Suspense>
            </TabsContent>
          </Tabs>
        </>
      ) : null}
    </div>
  );
}
