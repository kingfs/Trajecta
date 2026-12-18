import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { AsyncBoundary } from "@/components/patterns/async-boundary";
import { MultiLineChart } from "@/components/patterns/charts";
import { EmptyState } from "@/components/patterns/empty-state";
import { PageHeader } from "@/components/patterns/page-header";
import { Panel } from "@/components/patterns/panel";
import { WindowToggle } from "@/components/patterns/window-toggle";

import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type Overview, overviewSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, normalizeAnalyticsWindow } from "@/lib/monitor";
import { setUrlParam } from "@/lib/url/param";
import { BreakdownSection } from "./BreakdownSection";
import { KpiRow } from "./KpiRow";
import { OverviewSkeleton } from "./OverviewSkeleton";
/*
 * The overview, rebuilt around four KPIs, two charts and the review queue
 * (Task 3.19). The review queue moved to the right column on desktop and
 * directly below the KPIs on mobile, because "what needs a human" is the reason
 * to open this page at all.
 */
export function OverviewPage() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const live = searchParams.get("live") === "1";
  const [dimension, setDimension] = useState<"tokens" | "rate">("tokens");
  const overview = useJSON<Overview>(apiURL(apiPaths.overview, { window: windowValue, sections: "traffic" }), [windowValue], {
    schema: overviewSchema,
    refetchInterval: live ? 5000 : false,
  });
  // The window is the page's own filter, so it sits in the header with the one
  // other whole-page control; `today` stays the implicit default and keeps the
  // address clean, the same rule every other windowed page follows.
  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setUrlParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };

  return (
    <div className="shell shell-page flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader
        title={t("nav.overview")}
        actions={
          <>
            <WindowToggle value={windowValue} onChange={setWindow} label={t("common.windowLabel")} />
            <Button
              variant={live ? "primary" : "ghost"}
              size="sm"
              onClick={() => {
                const next = new URLSearchParams(searchParams);
                if (live) {
                  next.delete("live");
                } else {
                  next.set("live", "1");
                }
                setSearchParams(next, { replace: true });
              }}
            >
              {t("overview.liveMode")}
            </Button>
          </>
        }
      />
      <AsyncBoundary
        loading={overview.loading}
        error={overview.error}
        data={overview.data}
        skeleton={<OverviewSkeleton />}
        isEmpty={(value) => value.summary.request_count === 0}
        errorTitle={t("overview.loadError")}
        empty={
          <EmptyState
            title={t("overview.emptyTitle")}
            detail={t("overview.emptyDetail")}
            action={
              <Button asChild variant="primary" className="min-h-11">
                <Link to="/channels">{t("overview.goToChannels")}</Link>
              </Button>
            }
          />
        }
      >
        {(value) => (
          <>
            <KpiRow summary={value.summary} />
            <div className="grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
              <div className="flex flex-col gap-4">
                <Panel
                  title={t("overview.requestsFailures")}
                  actions={
                    <div className="flex gap-1">
                      <Button variant={dimension === "tokens" ? "primary" : "ghost"} size="sm" onClick={() => setDimension("tokens")}>
                        {t("overview.tokens")}
                      </Button>
                      <Button variant={dimension === "rate" ? "primary" : "ghost"} size="sm" onClick={() => setDimension("rate")}>
                        {t("overview.rate")}
                      </Button>
                    </div>
                  }
                >
                  <MultiLineChart
                    items={value.timeline.map((item) => ({
                      time: item.time,
                      series:
                        dimension === "tokens"
                          ? { requests: { value: item.request_count }, failures: { value: item.failed_request } }
                          : { rpm: { value: Number(item.rpm ?? 0) }, tpm: { value: Number(item.tpm ?? 0) } },
                    }))}
                    series={
                      dimension === "tokens"
                        ? [
                            { key: "requests", name: t("overview.requests") },
                            { key: "failures", name: t("overview.failed") },
                          ]
                        : [
                            { key: "rpm", name: t("overview.rpm") },
                            { key: "tpm", name: t("overview.tpm") },
                          ]
                    }
                    metric="value"
                    height={240}
                  />
                </Panel>
                <Panel title={t("overview.latency")}>
                  <MultiLineChart
                    items={value.timeline.map((item) => ({
                      time: item.time,
                      series: {
                        ttft: { value: Number(item.avg_ttft_ms ?? 0) / 1000 },
                        latency: { value: Number(item.avg_duration_ms ?? 0) / 1000 },
                      },
                    }))}
                    series={[
                      { key: "ttft", name: "TTFT (s)" },
                      { key: "latency", name: t("overview.latency") },
                    ]}
                    metric="value"
                    height={200}
                  />
                </Panel>
              </div>
              <div className="flex flex-col gap-4">
                <Panel title={t("overview.needsReview")}>
                  {(value.attention?.recent_failures ?? []).length ? (
                    <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
                      {(value.attention?.recent_failures ?? []).map((item) => (
                        <li key={item.id} className="flex min-w-0 items-center gap-2">
                          <Link
                            className="truncate font-mono text-xs text-brand-strong underline"
                            to={`/traces/${encodeURIComponent(item.id)}`}
                          >
                            {item.id.slice(0, 12)}
                          </Link>
                          <span className="text-xs text-muted-foreground">{item.model || "—"}</span>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="m-0 text-sm text-muted-foreground">{t("overview.noRecentFailures")}</p>
                  )}
                </Panel>
                <BreakdownSection breakdown={value.breakdown} />
              </div>
            </div>
          </>
        )}
      </AsyncBoundary>
    </div>
  );
}
