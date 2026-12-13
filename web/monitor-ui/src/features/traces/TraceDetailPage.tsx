import { Download, Home } from "lucide-react";
import { type ComponentType, type LazyExoticComponent, lazy, Suspense } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { useUiVariant } from "@/app/featureFlags";
import { DetailMetaPill, InlineTag, type InlineTagTone, TokenBadge } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { PageHeader } from "@/components/patterns/page-header";
import { SkeletonText } from "@/components/patterns/skeleton";
import { TabStrip, Tabs, TabsContent } from "@/components/patterns/tabbed-page";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, downloadBlob, type JSONPayload, postJSON } from "@/lib/api";
import { type TraceDetail, traceDetailSchema } from "@/lib/api/schemas";
import { harnessBadgeLabel, harnessTooltip } from "@/lib/harness";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatDuration, formatEndpointTag, formatProviderTag, formatTokenRate, projectName } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";

// The old page stays available as its own chunk until Task 3.8 deletes it, so
// a `?ui=next` reader never downloads 3,000 lines of legacy view code.
const LegacyTraceDetail = lazy(() => import("./LegacyTraceDetail").then((module) => ({ default: module.LegacyTraceDetail })));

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

  const activeTab = normalizeTab(searchParams.get("tab"));
  const activeDefinition = traceTabs.find((tab) => tab.value === activeTab) ?? conversationTab;
  const ActiveTab = activeDefinition.Component;

  const header = detail.data?.header.meta;
  const usage = detail.data?.header.usage;
  const sessionID = detail.data?.session?.session_id || "";
  const project = detail.data?.project;
  const statusCode = header?.status_code ?? 0;
  const statusTone: InlineTagTone = statusCode === 0 ? "default" : statusCode >= 200 && statusCode < 300 ? "green" : "danger";
  const routeLabel = header?.selected_upstream_provider_preset || header?.selected_upstream_id || header?.routing_policy || "";
  const harnessLabel = harnessBadgeLabel(header);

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
    // A reparse can change every derived reading of this trace, so the whole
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
    <div className="flex flex-wrap items-center gap-2">
      <Button asChild variant="default" size="icon">
        <Link to={backLink} title={t("traceDetail.backToList")} aria-label={t("traceDetail.backToList")}>
          <Home size={16} aria-hidden="true" />
        </Link>
      </Button>
      <Button
        variant="default"
        size="icon"
        onClick={downloadTrace}
        disabled={!detail.data}
        title={t("traceDetail.downloadHttp")}
        aria-label={t("requests.downloadTrace")}
      >
        <Download size={16} aria-hidden="true" />
      </Button>
      <Button variant="primary" onClick={() => reanalyze.mutate()} disabled={!detail.data || reanalyze.isPending}>
        {reanalyze.isPending ? t("traceDetail.reanalyzing") : t("traceDetail.reanalyze")}
      </Button>
    </div>
  );

  return (
    <div className="shell shell-detail flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader title={header?.model || t("traceDetail.traceFallback")} actions={actions} />

      {detail.error ? <EmptyState title={t("traceDetail.loadError")} detail={detail.error} tone="danger" /> : null}
      {detail.loading && !detail.data ? (
        <div className="rounded-lg border border-border-subtle bg-card p-4">
          <SkeletonText lines={6} />
        </div>
      ) : null}

      {detail.data ? (
        <>
          {/*
            Request info, folded into the summary: identity on the first row,
            tokens on the second. The summary is deliberately outside the tab
            panel - it describes the exchange, not any one reading of it.
          */}
          <section className="flex flex-col gap-2" aria-label={t("traceDetail.traceFallback")}>
            <div className="flex min-w-0 flex-wrap items-center gap-2 detail-meta-strip">
              <InlineTag tone={statusTone}>{statusCode || "—"}</InlineTag>
              <InlineTag tone="accent">{formatEndpointTag(header?.endpoint || header?.operation)}</InlineTag>
              <InlineTag>{formatProviderTag(header?.provider)}</InlineTag>
              {harnessLabel ? (
                <span title={`${t("traceDetail.harness")} · ${harnessTooltip(header, t)}`}>
                  <InlineTag tone="accent">{harnessLabel}</InlineTag>
                </span>
              ) : null}
              {project?.root ? (
                <Link
                  to={`/traces?tab=sessions&project=${encodeURIComponent(project.root_key || "")}`}
                  title={[project.root, project.source || ""].filter(Boolean).join(" · ")}
                >
                  <InlineTag tone="green">{projectName(project.root)}</InlineTag>
                </Link>
              ) : null}
              {detail.data.header.layout.is_stream ? <InlineTag tone="gold">{t("routing.stream")}</InlineTag> : null}
            </div>
            <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
              {sessionID ? (
                <DetailMetaPill
                  label={t("traceDetail.metaSession")}
                  value={<Link to={`/sessions/${encodeURIComponent(sessionID)}`}>{sessionID}</Link>}
                  mono
                />
              ) : null}
              <DetailMetaPill label={t("traceDetail.metaTime")} value={formatDateTime(header?.time)} />
              <DetailMetaPill label={t("traceDetail.metaEndpoint")} value={header?.endpoint || header?.url || "-"} />
              <DetailMetaPill label={t("sessions.duration")} value={formatDuration(header?.duration_ms ?? 0, { precise: true })} />
              <DetailMetaPill label="ttft" value={formatDuration(header?.ttft_ms ?? 0, { precise: true })} />
              <DetailMetaPill
                label={t("traceDetail.metaRate")}
                value={formatTokenRate(usage?.total_tokens ?? 0, header?.duration_ms ?? 0)}
              />
              <DetailMetaPill label={t("traceDetail.metaRequestID")} value={header?.request_id || "-"} mono />
              {routeLabel ? <DetailMetaPill label={t("traceDetail.metaRouteTarget")} value={routeLabel} mono /> : null}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <TokenBadge label={t("metric.inputTokens")} value={usage?.prompt_tokens ?? 0} icon="input" />
              <TokenBadge label={t("metric.outputTokens")} value={usage?.completion_tokens ?? 0} icon="output" />
              <TokenBadge label={t("metric.cachedTokens")} value={usage?.prompt_tokens_details?.cached_tokens ?? 0} icon="cached" />
              <TokenBadge label={t("metric.totalTokens")} value={usage?.total_tokens ?? 0} icon="total" accent="token-badge-strong" />
            </div>
          </section>

          <Tabs value={activeTab} onValueChange={selectTab}>
            <div
              className="sticky top-[var(--sticky-offset,0px)] z-(--z-sticky) -mx-6 border-b border-border-subtle bg-background px-6 pt-1 pb-2 supports-[backdrop-filter]:bg-background/80 supports-[backdrop-filter]:backdrop-blur-[14px] trace-tabs [&_[role=tablist]]:mb-0"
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
                    <SkeletonText lines={4} />
                  </div>
                }
              >
                <ActiveTab traceID={traceID} detail={detail.data} />
              </Suspense>
            </TabsContent>
          </Tabs>
        </>
      ) : null}
    </div>
  );
}
