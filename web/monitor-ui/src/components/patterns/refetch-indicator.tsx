import { useIsFetching } from "@tanstack/react-query";
import { useDelayedFlag } from "@/hooks/useDelayedFlag";
import { useI18n } from "@/lib/i18n";
import { m } from "@/lib/motion";

/*
 * A two-pixel line under the top edge of the window while any read is in
 * flight, including the background refetches a realtime push triggers.
 *
 * It answers the question the old mask could not: "is the page still
 * working?" without covering the page. A filter change that answers in a few
 * milliseconds never shows it (useDelayedFlag), a 30-day window that takes
 * seconds does.
 *
 * The line is decorative; the sentence for a screen reader is a separate live
 * region, and it too is delayed, because announcing "refreshing" on every
 * keystroke of a filter is noise.
 */
export function RefetchIndicator() {
  const { t } = useI18n();
  const fetching = useIsFetching() > 0;
  const visible = useDelayedFlag(fetching, 150);

  return (
    <>
      <div aria-hidden="true" className="pointer-events-none fixed inset-x-0 top-0 z-(--z-toast) h-0.5 overflow-hidden">
        <m.div
          className="h-full w-full origin-left bg-brand-solid"
          initial={{ scaleX: 0, opacity: 0 }}
          animate={{ scaleX: visible ? 1 : 0, opacity: visible ? 1 : 0 }}
          transition={{ duration: 0.25, ease: [0.22, 1, 0.36, 1] }}
        />
      </div>
      <span className="sr-only" role="status" aria-live="polite">
        {visible ? t("common.refreshing") : ""}
      </span>
    </>
  );
}
