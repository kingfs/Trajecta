import { Download, Home, MoreHorizontal, RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { useI18n } from "@/lib/i18n";

/*
 * One primary action: reanalyse. Download and the way back live in the overflow
 * menu, so the header has one loud button instead of three equal ones. "Repair
 * statistics" is not rendered: its endpoint is retired in Task 3.47.
 */
export function TraceActions({
  backLink,
  disabled,
  pending,
  onReanalyze,
  onDownload,
}: {
  backLink: string;
  disabled: boolean;
  pending: boolean;
  onReanalyze: () => void;
  onDownload: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-2">
      <Button variant="primary" onClick={onReanalyze} disabled={disabled || pending} className="min-h-11">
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
          <DropdownMenuItem onSelect={onDownload} disabled={disabled}>
            <Download size={14} aria-hidden="true" />
            {t("traceDetail.downloadHttp")}
          </DropdownMenuItem>
          <DropdownMenuItem asChild>
            <Link to={backLink}>
              <Home size={14} aria-hidden="true" />
              {t("traceDetail.backToList")}
            </Link>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}
