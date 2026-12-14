import { InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { SkeletonText } from "@/components/patterns/skeleton";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, postJSON } from "@/lib/api";
import { type ProjectDetection, projectDetectionSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";

/*
 * Project-detection health in System (Task 3.38): declared vs rejected, by
 * reason and by harness, plus the historical backfill trigger. The per-project
 * list keeps only its own actions; the drift alarm lives here now.
 */
export function ProjectsHealthPanel() {
  const { t } = useI18n();
  const detection = useJSON<ProjectDetection>(apiPaths.projectsDetection, [], { schema: projectDetectionSchema });
  const backfill = useWriteMutation<unknown, void>({
    mutationFn: () => postJSON(apiPaths.projectsBackfill, {}),
    success: "system.projectsBackfillStarted",
    error: "system.projectsBackfillFailed",
  });
  const data = detection.data;
  return (
    <Panel
      title={t("system.projectsHealth")}
      actions={
        <Button variant="primary" size="sm" className="min-h-9" disabled={backfill.isPending} onClick={() => backfill.mutate()}>
          {t("system.projectsBackfill")}
        </Button>
      }
    >
      {detection.loading && !data ? <SkeletonText lines={3} /> : null}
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
          ) : null}
        </div>
      ) : null}
    </Panel>
  );
}
