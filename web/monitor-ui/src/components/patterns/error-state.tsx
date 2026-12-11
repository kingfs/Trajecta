import { CircleAlert, RotateCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/*
 * A read that failed. Until now every panel rendered the failure as an
 * EmptyState with a danger tone - a sentence in a dashed box - which looks like
 * "no data" and offers no way to try again. This is the same place in the
 * layout with three differences: it is a solid tinted row rather than a dashed
 * box, it is announced (`role="alert"`), and it carries the retry.
 *
 * `message` is what the server said. The console shows the server's message
 * rather than a dictionary entry for the same reason the write toasts do: it is
 * the specific one.
 */
export type ErrorStateProps = {
  title?: string;
  message?: React.ReactNode;
  onRetry?: () => void;
  className?: string;
};

export function ErrorState({ title, message, onRetry, className }: ErrorStateProps) {
  const { t } = useI18n();
  return (
    <div
      role="alert"
      data-slot="error-state"
      className={cn("flex items-start gap-3 rounded-lg border border-danger-border bg-danger-soft/50 px-3 py-2.5", className)}
    >
      <CircleAlert className="mt-0.5 size-4 shrink-0 text-danger" aria-hidden="true" />
      <div className="grid min-w-0 flex-1 gap-1">
        <strong className="font-sans text-sm font-medium text-danger-strong">{title ?? t("common.errorTitle")}</strong>
        {message ? <p className="text-xs leading-relaxed break-words text-muted-foreground">{message}</p> : null}
      </div>
      {onRetry ? (
        <Button variant="ghost" size="sm" onClick={onRetry} className="shrink-0">
          <RotateCw className="size-3.5" aria-hidden="true" />
          {t("common.retry")}
        </Button>
      ) : null}
    </div>
  );
}
