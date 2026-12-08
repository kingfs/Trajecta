import React from "react";
import { Button } from "../ui/button";
import { Badge } from "../ui/badge";
import { Surface } from "../ui/surface";
import { EmptyState } from "../common/EmptyState";
import { ResourceTree } from "./ResourceTree";

/*
 * The per-trace resources as directory trees: the local paths and URLs the
 * exchange carried, folded by the directories and hosts they share. No file
 * content is stored, and a value appears once however many times the trace
 * repeated it; the number on a row is the count of semantic steps in its
 * subtree.
 *
 * The refresh action runs a reparse, which is what fills the index for traces
 * recorded before the index existed. It is an explicit button rather than a
 * write on page load: opening a trace should not change the database.
 */
export function TraceResources({ data, loading, error, onRefresh, refreshing, onLocate, t }) {
  const items = Array.isArray(data?.items) ? data.items : [];
  const refreshAction = (
    <Button variant="primary" size="sm" type="button" disabled={refreshing} onClick={onRefresh}>
      {refreshing ? t("resources.refreshing") : t("resources.refresh")}
    </Button>
  );

  return (
    <Surface as="section" className="flex min-w-0 flex-col">
      <header className="flex shrink-0 flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2 className="text-sm font-semibold text-foreground">{t("resources.traceTitle")}</h2>
          <p className="text-label leading-relaxed text-faint">{t("resources.traceHint")}</p>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <Badge>{t("resources.count", { count: items.length })}</Badge>
          {refreshAction}
        </div>
      </header>

      <div className="flex min-w-0 flex-col gap-3 p-4">
        {error ? <EmptyState title={t("resources.loadError")} detail={error} tone="danger" /> : null}
        {loading && !data ? <EmptyState title={t("resources.loading")} detail={t("resources.loadingDetail")} /> : null}

        {items.length ? (
          <ResourceTree items={items} countKey="access_count" t={t} onLocate={onLocate} />
        ) : data && !error ? (
          <EmptyState title={t("resources.emptyTitle")} detail={t("resources.emptyDetail")} action={refreshAction} />
        ) : null}
      </div>
    </Surface>
  );
}
