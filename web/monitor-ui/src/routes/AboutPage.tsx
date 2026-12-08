import { ExternalLink, FileText, LifeBuoy, RefreshCw, Tag } from "lucide-react";
import { type ReactNode, useState } from "react";
import { EmptyState } from "@/components/patterns/empty-state";
import { GitHubMark } from "@/components/patterns/github-mark";
import { PageHeader } from "@/components/patterns/page-header";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { type About, aboutSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";
import { cn } from "@/lib/utils";
import { UpdateCheckDialog } from "./about/UpdateCheckDialog";
import { SystemFact } from "./system/format";

/*
 * The one card on the page and the two link shapes it carries.
 *
 * `Card` supplies the frame, so `p-0` lets the identity block and the link row
 * own their insets, and `mb-0` drops the legacy sheet's stacked-card margin
 * (the page root owns the rhythm with `gap-4`). Every legacy token stays on its
 * element: they are the Playwright hooks, and the smoke suite measures them.
 *
 * The mark reproduces the rail's brand gradient from AppShell so the page reads
 * as the same product; the pills keep the legacy sheet's `999px` radius as a
 * utility because a link whose shape depends on the sheet would be an oval
 * today and a rectangle once the sheet is gone.
 */
const PANEL = "mb-0 rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const MARK =
  "about-mark grid size-14 flex-none place-items-center rounded-[18px] bg-[linear-gradient(150deg,color-mix(in_srgb,var(--accent-solid)_78%,white),var(--accent-solid))] text-xl font-semibold tracking-[0.02em] text-primary-foreground";
const HEADER_LINK =
  "about-header-link inline-flex items-center gap-1.5 rounded-md border border-border-subtle bg-secondary px-3 py-1.5 text-sm font-medium text-muted-foreground transition-colors hover:border-border-strong hover:bg-accent hover:text-foreground";
const LINK =
  "about-link inline-flex items-center gap-1.5 rounded-pill border border-border-subtle px-3 py-1 text-sm text-muted-foreground transition-colors hover:border-border-strong hover:bg-accent hover:text-foreground";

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
 * the tagline; the four facts below it are version, commit, build date and tag,
 * which is everything the release check compares and everything a bug report
 * asks for. Branch, Go version, platform and license are not repeated here:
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
  const { loading, data, error } = useJSON<About>(apiPaths.about, [], { schema: aboutSchema });
  const [checkOpen, setCheckOpen] = useState(false);

  const version = data?.version || "";

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-col gap-4 px-6 pb-12 pt-2 shell shell-list">
      <PageHeader
        title={t("about.title")}
        actions={
          data?.repository ? (
            <a className={HEADER_LINK} href={data.repository} target="_blank" rel="noreferrer">
              <GitHubMark size={16} />
              <span>{t("about.openRepository")}</span>
              <ExternalLink size={13} aria-hidden="true" className="text-faint" />
            </a>
          ) : null
        }
      />

      {error ? <EmptyState tone="danger" title={t("about.loadFailed")} detail={error} /> : null}
      {!error && loading && !data ? <p className={cn("system-note m-0", MUTED)}>{t("system.loading")}</p> : null}

      {data ? (
        <>
          <Card as="section" className={cn(PANEL, "about-hero-card")}>
            <div className={PANEL_BODY}>
              <div className="about-hero mb-0 flex flex-wrap items-center gap-4">
                <span className={MARK} aria-hidden="true">
                  T
                </span>
                <div className="about-hero-copy min-w-0 flex-1">
                  <h2 className="m-0 text-xl leading-[1.15] font-semibold tracking-[-0.02em] text-foreground">{data.name || "Trajecta"}</h2>
                  <p className="about-tagline m-0 mt-1.5 text-sm leading-relaxed text-muted-foreground">{t("about.tagline")}</p>
                </div>
                {data.update_check_enabled ? (
                  <div className="about-hero-actions ml-0 flex-none sm:ml-auto">
                    <Button variant="primary" type="button" onClick={() => setCheckOpen(true)}>
                      <RefreshCw size={14} aria-hidden="true" />
                      {t("about.update.check")}
                    </Button>
                  </div>
                ) : null}
              </div>

              <div className="system-kv about-facts grid grid-cols-1 gap-x-4 gap-y-2 sm:grid-cols-2 xl:grid-cols-4">
                <SystemFact label={t("about.version")} value={version || t("about.versionUnknown")} />
                <SystemFact label={t("about.commit")} value={data.commit} />
                <SystemFact label={t("about.buildDate")} value={data.build_date ? formatDateTime(data.build_date) : ""} />
                <SystemFact label={t("about.baseVersion")} value={data.base_version} />
              </div>

              {/* Every link the project publishes, in one row. They are the reason
                  the page exists as much as the version is: an operator who wants
                  to report a bug or read the upgrade steps should not have to
                  search for the repository. */}
              <div className="about-links mt-0 flex flex-wrap items-center gap-2 border-t border-border-subtle pt-4">
                <AboutLink href={data.repository} icon={<GitHubMark size={15} />} label={t("about.repository")} />
                <AboutLink href={data.releases_url} icon={<Tag size={15} aria-hidden="true" />} label={t("about.releases")} />
                <AboutLink href={data.issues_url} icon={<LifeBuoy size={15} aria-hidden="true" />} label={t("about.issues")} />
                <AboutLink href={data.docs_url} icon={<FileText size={15} aria-hidden="true" />} label={t("about.docs")} />
              </div>
            </div>
          </Card>

          {checkOpen ? <UpdateCheckDialog about={data} onClose={() => setCheckOpen(false)} /> : null}
        </>
      ) : null}
    </div>
  );
}

function AboutLink({ href, icon, label }: { href?: string; icon: ReactNode; label: string }) {
  if (!href) {
    return null;
  }
  return (
    <a className={LINK} href={href} target="_blank" rel="noreferrer">
      {icon}
      <span>{label}</span>
      <ExternalLink size={12} aria-hidden="true" className="text-faint" />
    </a>
  );
}
