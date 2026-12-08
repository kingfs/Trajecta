import React from "react";
import { ChevronRight } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Sparkline } from "../../components/ui/sparkline";
import { ErrorRegion, LoadingRegion } from "../../components/ui/states";
import { Panel } from "../../components/ui/surface";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";

/*
 * One subsystem on the 系统 dashboard.
 *
 * The page used to be eight equal-weight form tabs; a reader had to open each
 * one to learn whether its subsystem was fine. A card answers that in place:
 * the state as words plus a tone (never colour alone), the one or two numbers
 * that decide it, a mini trend only where a real series exists, and exactly one
 * primary action - the way into that subsystem's detail sheet.
 *
 * The card never renders the detail itself. The form or table lives in the
 * sheet, so the same content is not drawn twice; and each card owns its read's
 * loading/error state, so a failed read cannot blank the other seven.
 */
const NUMBER_TONE = {
  default: "text-foreground",
  success: "text-success",
  warning: "text-warning",
  danger: "text-danger",
};

export function SystemCard({ title, stateLabel, tone = "default", numbers = [], detail = "", read, actionLabel, onOpen }) {
  const { t } = useI18n();
  const failed = Boolean(read?.error);
  const loading = Boolean(read?.loading) && !read?.data && !failed;

  return (
    <Panel
      className="min-h-[176px]"
      header={
        // The title is the card's second way in: a reader who aims at the
        // subsystem name rather than the action button still gets the sheet.
        <button
          type="button"
          onClick={onOpen}
          className="w-full min-w-0 cursor-pointer truncate rounded-sm text-left text-sm font-semibold text-foreground outline-none hover:text-brand focus-visible:ring-2 focus-visible:ring-ring"
        >
          {title}
        </button>
      }
      actions={
        <Badge tone={loading ? "default" : tone} dot>
          {loading ? t("common.loading") : stateLabel}
        </Badge>
      }
    >
      {failed ? (
        <ErrorRegion
          compact
          title={t("system.regionFailed")}
          detail={read.error}
          retryLabel={t("system.retry")}
          onRetry={read.retry}
        />
      ) : loading ? (
        <LoadingRegion label={title} rows={2} columns={2} rowHeight={28} className="p-0" />
      ) : (
        <div className="flex h-full min-h-0 flex-col gap-3">
          <div className="flex min-w-0 flex-wrap items-end gap-x-6 gap-y-2">
            {numbers.map((number) => (
              <div key={number.label} className="flex min-w-0 flex-col gap-1">
                <span className="truncate text-label font-semibold tracking-[0.08em] text-faint uppercase">{number.label}</span>
                <span className="flex items-end gap-2">
                  <strong
                    title={number.title}
                    className={cn("font-sans text-xl leading-none font-semibold tabular-nums", NUMBER_TONE[number.tone] || NUMBER_TONE.default)}
                  >
                    {number.value}
                  </strong>
                  {number.spark && number.spark.length > 1 ? (
                    <Sparkline values={number.spark} tone="data" width={60} height={18} />
                  ) : null}
                </span>
                {number.detail ? <span className="truncate text-xs text-muted-foreground tabular-nums">{number.detail}</span> : null}
              </div>
            ))}
          </div>
          {detail ? (
            <p className="line-clamp-2 text-xs break-words text-muted-foreground" title={detail}>
              {detail}
            </p>
          ) : null}
          <div className="mt-auto flex items-center justify-end">
            <Button variant="primary" size="sm" onClick={onOpen}>
              {actionLabel}
              <ChevronRight aria-hidden="true" className="size-3.5" />
            </Button>
          </div>
        </div>
      )}
    </Panel>
  );
}
