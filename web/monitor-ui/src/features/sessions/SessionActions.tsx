import { Download, MoreHorizontal, RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, downloadBlob, postJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";

/*
 * One primary action: export ATIF (Task 3.12). The full streamed export and the
 * analysis refresh moved into the overflow menu; a session whose main job is
 * "take this home" should not present three equal buttons.
 */
export function SessionActions({ sessionID, backLink }: { sessionID: string; backLink: string }) {
  const { t } = useI18n();

  const download = (extension: string, path: string) => {
    // A failed export is reported by the mutation beside this call; the click
    // must not also surface as an unhandled rejection.
    void downloadBlob(path)
      .then((blob) => {
        const url = URL.createObjectURL(blob);
        const link = document.createElement("a");
        link.href = url;
        link.download = `session-${sessionID.replace(/[^a-zA-Z0-9_-]/g, "_")}${extension}`;
        document.body.appendChild(link);
        link.click();
        link.remove();
        window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      })
      .catch(() => {});
  };

  const exportAtif = useWriteMutation<Blob, void>({
    mutationFn: () => downloadBlob(apiPaths.sessionTrajectory(sessionID)),
    success: "sessionDetail.exportDone",
    error: "sessionDetail.exportError",
  });
  const exportFull = useWriteMutation<Blob, void>({
    mutationFn: () => downloadBlob(apiPaths.sessionTrajectory(sessionID, { full: true, stream: true })),
    success: "sessionDetail.exportFullDone",
    error: "sessionDetail.exportError",
  });
  const reanalyze = useWriteMutation<unknown, void>({
    mutationFn: () => postJSON(apiPaths.sessionReanalyze(sessionID), { mode: "async", reparse: true, scan: true }),
    success: "sessionDetail.refreshJobNotice",
    error: "sessionDetail.requestFailed",
  });

  // Keep a single query alive so the export buttons can disable while the
  // session itself is still loading; the payload is otherwise unused.
  const detail = useJSON(apiPaths.session(sessionID), [sessionID]);
  const disabled = !detail.data;

  return (
    <div className="flex items-center gap-2">
      <Button
        variant="primary"
        className="min-h-11"
        disabled={disabled || exportAtif.isPending}
        onClick={() => {
          exportAtif.mutate();
          download(".atif.jsonl", apiPaths.sessionTrajectory(sessionID));
        }}
      >
        <Download size={15} aria-hidden="true" />
        {t("sessionDetail.exportAtif")}
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="default" size="icon" className="min-h-11 min-w-11" aria-label={t("common.actions")}>
            <MoreHorizontal size={16} aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            disabled={disabled}
            onSelect={() => {
              exportFull.mutate();
              download(".atif.ndjson", apiPaths.sessionTrajectory(sessionID, { full: true, stream: true }));
            }}
          >
            <Download size={14} aria-hidden="true" />
            {t("sessionDetail.exportFull")}
          </DropdownMenuItem>
          <DropdownMenuItem disabled={disabled} onSelect={() => reanalyze.mutate()}>
            <RefreshCw size={14} aria-hidden="true" />
            {t("sessionDetail.refreshAnalysis")}
          </DropdownMenuItem>
          <DropdownMenuItem asChild>
            <Link to={backLink}>{t("sessionDetail.backToSessions")}</Link>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}
