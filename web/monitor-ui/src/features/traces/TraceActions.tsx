import { Download, ExternalLink, Home, MoreHorizontal, RefreshCw, RotateCw } from "lucide-react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useI18n } from "@/lib/i18n";

/*
 * The trace page's actions, adopted from the rewrite: one primary button
 * (reanalyse) and the secondary actions in a menu, so the header no longer
 * presents three equal-weight buttons.
 *
 * The old toolbar's back and download buttons stay as icon controls beside the
 * primary action because they are the two things a reader reaches for on
 * arriving - "where did this come from" and "give me the cassette" - and the
 * same actions remain in the overflow menu for discoverability. Repair stats is
 * still an explicit action here even though the reference dropped it: it is one
 * of the trace capabilities this migration must preserve.
 */
export type TraceActionsProps = {
  backLink: string;
  backLabel: string;
  disabled: boolean;
  pending: boolean;
  repairPending: boolean;
  onReanalyze: () => void;
  onRepair: () => void;
  onDownload: () => void;
  responsesAuditLink?: string;
};

export function TraceActions({
  backLink,
  backLabel,
  disabled,
  pending,
  repairPending,
  onReanalyze,
  onRepair,
  onDownload,
  responsesAuditLink = "",
}: TraceActionsProps) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button asChild variant="default" size="icon" className="min-h-11 min-w-11">
        <Link to={backLink} title={backLabel} aria-label={backLabel}>
          <Home size={16} aria-hidden="true" />
        </Link>
      </Button>
      <Button
        variant="default"
        size="icon"
        type="button"
        className="min-h-11 min-w-11"
        disabled={disabled}
        onClick={onDownload}
        title={t("traceDetail.downloadHttp")}
        aria-label={t("requests.downloadTrace")}
      >
        <Download size={16} aria-hidden="true" />
      </Button>
      {responsesAuditLink ? (
        <Button asChild variant="default" className="min-h-11">
          <Link to={responsesAuditLink}>
            <ExternalLink size={15} aria-hidden="true" />
            {t("traceDetail.responsesAudit")}
          </Link>
        </Button>
      ) : null}
      <Button variant="primary" type="button" onClick={onReanalyze} disabled={disabled || pending} className="min-h-11">
        <RefreshCw size={15} aria-hidden="true" className={pending ? "animate-spin" : undefined} />
        {pending ? t("traceDetail.reanalyzing") : t("traceDetail.reanalyze")}
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="default" size="icon" className="min-h-11 min-w-11" aria-label={t("common.actions")} title={t("common.actions")}>
            <MoreHorizontal size={16} aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem onSelect={onRepair} disabled={disabled || repairPending}>
            <RotateCw size={14} aria-hidden="true" className={repairPending ? "animate-spin" : undefined} />
            {repairPending ? t("traceDetail.repairing") : t("traceDetail.repairStats")}
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={onDownload} disabled={disabled}>
            <Download size={14} aria-hidden="true" />
            {t("traceDetail.downloadHttp")}
          </DropdownMenuItem>
          {responsesAuditLink ? (
            <DropdownMenuItem asChild>
              <Link to={responsesAuditLink}>
                <ExternalLink size={14} aria-hidden="true" />
                {t("traceDetail.responsesAudit")}
              </Link>
            </DropdownMenuItem>
          ) : null}
          <DropdownMenuSeparator />
          <DropdownMenuItem asChild>
            <Link to={backLink}>
              <Home size={14} aria-hidden="true" />
              {backLabel}
            </Link>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}
