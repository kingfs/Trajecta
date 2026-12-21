import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, postJSON } from "@/lib/api";
import { type ProjectDetection, projectDetectionSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { SystemPanel } from "@/routes/system/format";

/*
 * Project-detection health in System, from the new dashboard (PR #147): declared
 * vs rejected declaration blocks and the harnesses they came from, plus the
 * historical backfill trigger. The per-project list, aliases, rejection reasons
 * and trace links keep their full home under Traffic -> Projects; this panel
 * links there instead of duplicating the table.
 */
export function ProjectsHealthPanel() {
  const { t } = useI18n();
  const detection = useJSON<ProjectDetection>(apiPaths.projectsDetection, [], { schema: projectDetectionSchema });
  const backfill = useWriteMutation<{ queued?: number }, void>({
    mutationFn: () => postJSON(apiPaths.projectsBackfill, {}),
    success: "system.projectsBackfillStarted",
    error: "system.projectsBackfillFailed",
  });
  const data = detection.data;
  return (
    <SystemPanel
      title={t("system.projectsHealth")}
      description={t("projects.detectionNote")}
      actions={
        <>
          <Button asChild variant="ghost">
            <Link to="/traces?tab=projects">{t("projects.title")}</Link>
          </Button>
          <Button variant="primary" size="sm" className="min-h-9" disabled={backfill.isPending} onClick={() => backfill.mutate()}>
            {t("system.projectsBackfill")}
          </Button>
        </>
      }
    >
      {detection.loading && !data ? (
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p>
      ) : null}
      {detection.error ? <EmptyState title={t("projects.detectionError")} detail={detection.error} tone="danger" compact /> : null}
      {data ? (
        <div className="flex flex-col gap-2 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <InlineTag tone="green">
              {t("system.projectDeclared")}: {data.declared}
            </InlineTag>
            <InlineTag tone={data.rejected > 0 ? "danger" : "default"}>
              {t("system.projectRejected")}: {data.rejected}
            </InlineTag>
          </div>
          {(data.by_harness ?? []).length ? (
            <ul className="m-0 flex list-none flex-col gap-1 p-0">
              {(data.by_harness ?? []).slice(0, 8).map((row) => (
                <li key={row.harness} className="flex items-center justify-between gap-3">
                  <span className="truncate text-xs text-muted-foreground">{row.harness || "—"}</span>
                  <span className="text-xs tabular-nums text-foreground">
                    {row.declared} / {row.rejected}
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="system-note m-0 text-xs leading-relaxed text-muted-foreground">{t("projects.detectionEmpty")}</p>
          )}
        </div>
      ) : null}
    </SystemPanel>
  );
}
