import React, { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ExternalLink, FileText, LifeBuoy, RefreshCw, Tag } from "lucide-react";
import { GitHubMark } from "../components/common/GitHubMark";
import { Button } from "../components/ui/button";
import { Panel } from "../components/ui/surface";
import { Skeleton } from "../components/ui/skeleton";
import { ErrorRegion } from "../components/ui/states";
import { PageHeader } from "../components/common/PageHeader";
import { useJSON } from "../hooks/useJSON";
import { apiPaths } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { formatDateTime } from "../lib/monitor";
import { UpdateCheckDialog } from "./about/UpdateCheckDialog";

/*
 * 关于: which build is running, where the project lives, and whether there is
 * something newer.
 *
 * It is deliberately not a tab of 系统. That page answers "is the machine
 * healthy", is admin-only, and reads process internals, database statistics and
 * statement text; this one answers "which build is this" and is the one page
 * every signed-in role may open. Merging them would have forced the build facts
 * behind the admin gate, or the process internals out of it.
 *
 * The page keeps one copy of the build identity. The hero states the name and
 * the tagline; the facts below it are version, commit, build date and tag,
 * which is everything the release check compares and everything a bug report
 * asks for. Branch, Go version, platform and licence are not repeated here:
 * 系统 already reports the runtime, and a second copy on this page made the two
 * screens look like they disagreed about the product.
 *
 * The version itself is not read from the frontend bundle: it is injected into
 * the Go binary at link time and read back from /api/about, so the number the
 * page prints is the number the server is running even when a stale asset
 * bundle is cached somewhere.
 */
export function AboutPage() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const { loading, data, error } = useJSON(apiPaths.about);
  const [checkOpen, setCheckOpen] = useState(false);

  return (
    <div className="flex min-w-0 flex-col gap-4 px-6 pb-10" style={{ "--page-pad-x": "1.5rem" }}>
      <PageHeader title={t("about.title")} />

      {error ? (
        <ErrorRegion
          title={t("about.loadFailed")}
          detail={error}
          onRetry={() => queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.about] })}
          retryLabel={t("common.refresh")}
        />
      ) : loading && !data ? (
        <div role="status" aria-busy="true" aria-label={t("about.loading")} className="flex flex-col gap-4">
          <Skeleton className="h-40 w-full" />
          <Skeleton className="h-24 w-full" />
        </div>
      ) : data ? (
        <>
          <Panel>
            <div className="flex flex-wrap items-center gap-3">
              <span
                aria-hidden="true"
                className="grid size-12 shrink-0 place-items-center rounded-lg border border-brand-border bg-brand-soft text-xl font-semibold text-brand-strong"
              >
                T
              </span>
              <div className="min-w-0 flex-1">
                <h2 className="m-0 text-lg font-semibold text-foreground">{data.name || "Trajecta"}</h2>
                <p className="m-0 mt-1 text-sm leading-relaxed text-muted-foreground">{t("about.tagline")}</p>
              </div>
              {data.update_check_enabled ? (
                <Button variant="primary" type="button" onClick={() => setCheckOpen(true)}>
                  <RefreshCw size={14} aria-hidden="true" />
                  {t("about.update.check")}
                </Button>
              ) : null}
            </div>

            <dl className="m-0 mt-4 grid grid-cols-[minmax(0,7rem)_minmax(0,1fr)] items-baseline gap-x-4 gap-y-2">
              <Fact label={t("about.version")} value={data.version || t("about.versionUnknown")} mono />
              <Fact label={t("about.commit")} value={data.commit} mono />
              <Fact label={t("about.buildDate")} value={data.build_date ? formatDateTime(data.build_date) : ""} />
              <Fact label={t("about.baseVersion")} value={data.base_version} mono />
            </dl>
          </Panel>

          <Panel header={t("about.links")}>
            <div className="flex flex-wrap items-center gap-2">
              <AboutLink href={data.repository} icon={<GitHubMark size={15} />} label={t("about.repository")} />
              <AboutLink href={data.releases_url} icon={<Tag size={15} aria-hidden="true" />} label={t("about.releases")} />
              <AboutLink href={data.issues_url} icon={<LifeBuoy size={15} aria-hidden="true" />} label={t("about.issues")} />
              <AboutLink href={data.docs_url} icon={<FileText size={15} aria-hidden="true" />} label={t("about.docs")} />
              {data.license_url ? (
                <AboutLink
                  href={data.license_url}
                  icon={<FileText size={15} aria-hidden="true" />}
                  label={`${data.license || "License"}`}
                />
              ) : null}
            </div>
            {data.repository ? (
              <p className="m-0 mt-3 text-xs text-muted-foreground">
                <a href={data.repository} target="_blank" rel="noreferrer" className="text-brand underline-offset-4 hover:underline">
                  {data.repository}
                </a>
              </p>
            ) : null}
          </Panel>

          {checkOpen ? <UpdateCheckDialog about={data} onClose={() => setCheckOpen(false)} /> : null}
        </>
      ) : null}
    </div>
  );
}

function Fact({ label, value, mono = false }) {
  return (
    <>
      <dt className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{label}</dt>
      <dd className={`m-0 truncate text-sm text-foreground ${mono ? "font-mono" : ""}`}>{value || "—"}</dd>
    </>
  );
}

function AboutLink({ href, icon, label }) {
  if (!href) {
    return null;
  }
  return (
    <Button asChild variant="ghost" size="sm">
      <a href={href} target="_blank" rel="noreferrer">
        {icon}
        <span>{label}</span>
        <ExternalLink size={12} aria-hidden="true" />
      </a>
    </Button>
  );
}
