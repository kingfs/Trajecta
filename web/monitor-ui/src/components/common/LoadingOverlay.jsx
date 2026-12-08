import React from "react";
import { useIsFetching } from "@tanstack/react-query";
import { LoaderCircle } from "lucide-react";
import { useDelayedFlag } from "../../hooks/useDelayedFlag";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";

// A 30-day list, a cold session trajectory or a database-backed audit table can
// take seconds, and a window or filter change keeps the previous response on
// screen while the next one is in flight. With nothing moving, "still loading"
// and "loaded, and this is the answer" looked identical - the reader could only
// wait and guess.
//
// The mask is driven by the query cache rather than by a flag each page has to
// remember to pass: every read in the console goes through useJSON, so one
// component here covers the events feed, traffic lists, audit panels and detail
// pages alike. It only counts a read that is still mounted and has nothing to
// show yet (`type: "active"` and `state.data === undefined`): a new key, an
// initial load or a filter change. A realtime push refetches a query that
// already has data on screen, and that refresh must not put the scrim back over
// content the reader is already using - that is what made a trace detail page
// flash "loading" as unrelated traffic was recorded. The delay in
// useDelayedFlag keeps it out of the way of the quick filter changes.
//
// The mask is positioned against the content column rather than the viewport,
// because the rail is the one region a page-level wait must never cover: the
// rail is still usable while a panel is being read.
export function PageLoadingMask() {
  const { t } = useI18n();
  const fetching = useIsFetching({ type: "active", predicate: (query) => query.state.data === undefined }) > 0;
  const visible = useDelayedFlag(fetching, 200);

  return (
    <div
      className={cn(
        "pointer-events-none absolute inset-0 z-[25] grid place-items-center bg-[color-mix(in_oklab,var(--bg-canvas)_62%,transparent)] p-6 backdrop-blur-[2px] transition-opacity duration-150",
        visible ? "visible opacity-100" : "invisible opacity-0",
      )}
      aria-hidden={visible ? "false" : "true"}
    >
      <div
        className="flex items-center gap-3 rounded-pill border border-border bg-card px-5 py-3 text-sm font-medium text-muted-foreground"
        role="status"
        aria-live="polite"
      >
        <LoaderCircle size={18} className="flex-none animate-spin text-brand" aria-hidden="true" />
        <span>{t("common.loading")}</span>
      </div>
    </div>
  );
}
