import { Download, Home, MoreHorizontal, RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { toast } from "@/components/ui/sonner";
import { apiPaths, downloadBlob, postJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";

/*
 * One primary action: export ATIF. The full streamed export, the analysis refresh
 * and the way back to the session list live in the overflow menu; a session
 * whose main job is "take this home" should not present three equal buttons.
 *
 * The behaviour is the pre-refactor page's verbatim: the complete export returns
 * the parsed payload so its warnings/truncation pick the toast, the full export
 * streams NDJSON, and a refresh queues the async reparse and then asks the page
 * to show its analysis tab.
 */

type AtifExport = {
  extra?: {
    warnings?: unknown[];
    truncated?: boolean;
    included_traces?: number;
    trace_count?: number;
  };
};

export type SessionActionsProps = {
  sessionID: string;
  backLink: string;
  /** The session detail read has not landed yet, so the export has nothing to build. */
  disabled?: boolean;
  /** Called after a refresh job is queued; the page switches to its analysis tab. */
  onAnalysisRefresh?: () => void;
};

export function SessionActions({ sessionID, backLink, disabled = false, onAnalysisRefresh }: SessionActionsProps) {
  const { t } = useI18n();

  const downloadSessionExport = async (path: string, extension: string) => {
    const blob = await downloadBlob(path);
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `session-${sessionID.replace(/[^a-zA-Z0-9_-]/g, "_")}${extension}`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    return blob;
  };

  // An export has three outcomes rather than two - the file can arrive complete,
  // with warnings, or truncated - so it picks its own toast from the result.
  const exportTrajectory = useWriteMutation({
    mutationFn: async () => {
      const blob = await downloadSessionExport(apiPaths.sessionTrajectory(sessionID), ".atif.jsonl");
      return JSON.parse(await blob.text());
    },
    error: "sessionDetail.exportError",
    onSuccess: (trajectory: AtifExport) => {
      const warnings = trajectory.extra?.warnings?.length || 0;
      if (trajectory.extra?.truncated) {
        toast.warning(
          t("sessionDetail.exportTruncated", {
            included: trajectory.extra?.included_traces ?? 0,
            total: trajectory.extra?.trace_count ?? 0,
          }),
        );
        return;
      }
      if (warnings) {
        toast.error(t("sessionDetail.exportWarnings", { count: warnings }));
        return;
      }
      toast.success(t("sessionDetail.exportDone"));
    },
  });

  const exportFullTrajectory = useWriteMutation({
    mutationFn: () => downloadSessionExport(apiPaths.sessionTrajectory(sessionID, { full: true, stream: true }), ".atif.ndjson"),
    success: "sessionDetail.exportFullDone",
    error: "sessionDetail.exportError",
  });

  const reanalyzeSession = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.sessionReanalyze(sessionID), { mode: "async", reparse: true, scan: true }),
    success: (response: { job?: { id?: string | number; status?: string } } | null) =>
      t("sessionDetail.refreshJobNotice", { id: response?.job?.id || "-", status: response?.job?.status || "queued" }),
    error: "sessionDetail.requestFailed",
    onSuccess: () => onAnalysisRefresh?.(),
  });

  const exporting = exportTrajectory.isPending || exportFullTrajectory.isPending;
  const exportDisabled = disabled || exporting;

  return (
    <div className="flex items-center gap-2">
      <Button variant="primary" type="button" className="min-h-11" disabled={exportDisabled} onClick={() => exportTrajectory.mutate()}>
        <Download size={15} aria-hidden="true" />
        {exportTrajectory.isPending ? t("sessionDetail.exporting") : t("sessionDetail.exportTrajectory")}
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="default" size="icon" className="min-h-11 min-w-11" aria-label={t("common.actions")}>
            <MoreHorizontal size={16} aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem disabled={exportDisabled} onSelect={() => exportFullTrajectory.mutate()}>
            <Download size={14} aria-hidden="true" />
            {exportFullTrajectory.isPending ? t("sessionDetail.exporting") : t("sessionDetail.exportTrajectoryFull")}
          </DropdownMenuItem>
          <DropdownMenuItem disabled={reanalyzeSession.isPending} onSelect={() => reanalyzeSession.mutate()}>
            <RefreshCw size={14} aria-hidden="true" />
            {reanalyzeSession.isPending ? t("analysis.queueing") : t("sessionDetail.refreshAnalysis")}
          </DropdownMenuItem>
          <DropdownMenuItem asChild>
            <Link to={backLink}>
              <Home size={14} aria-hidden="true" />
              {t("sessionDetail.backToSessions")}
            </Link>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}
