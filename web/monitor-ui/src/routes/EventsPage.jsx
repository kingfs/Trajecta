import React, { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { Input } from "../components/ui/input";
import { Panel } from "../components/ui/surface";
import { SkeletonRows } from "../components/ui/skeleton";
import { EmptyRegion, ErrorRegion } from "../components/ui/states";
import { cn } from "../lib/utils";
import { PageHeader } from "../components/common/PageHeader";
import { WindowToggle } from "../components/common/Tabs";
import { StatCard, CodeBlock } from "../components/common/Display";
import { DetailMetaPill, InlineTag } from "../components/common/Badges";
import { Pager } from "../components/common/Pager";
import { CredentialMaskEventSection } from "../components/monitor/CredentialMasks";
import { isCredentialMaskedEvent, scopedEventActionPath } from "../lib/credentialMasks";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, apiURL, postJSON } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { useWriteMutation } from "../lib/mutations";
import { buildTraceLink, formatDateTime, setOrDeleteParam } from "../lib/monitor";
import {
  DEFAULT_EVENT_STATUS,
  DEFAULT_EVENT_WINDOW,
  EVENT_SEVERITY_OPTIONS,
  EVENT_SOURCE_OPTIONS,
  EVENT_STATUS_OPTIONS,
  buildEventQuery,
  currentEventFilter,
  eventActionDisabled,
  eventPage,
  eventSeverityTone,
  eventTotalPages,
  isDefaultEventFilterValue,
  selectedEvent,
} from "../lib/eventInbox";

const SEVERITY_BAR = {
  danger: "bg-danger",
  warning: "bg-warning",
  default: "bg-border-strong",
};

const FILTER_SELECT =
  "h-8 min-w-0 cursor-pointer rounded-md border border-border bg-secondary px-2 font-sans text-sm text-foreground outline-none transition-colors hover:border-border-strong focus-visible:ring-2 focus-visible:ring-ring";

/*
 * 事件 is an inbox, not a log viewer.
 *
 * The page opens on what nobody has looked at, keeps every filter and the page
 * in the URL, and shows one selected event beside the list so reading the
 * detail never loses the queue's scroll position. Pagination used to be the
 * missing half: the API has always accepted `page`/`page_size`, but the page
 * never sent a page, so row 51 of the runtime exceptions was unreachable. The
 * pager at the bottom of the list panel is that missing control.
 */
export function EventsPage() {
  const refresh = useRefresh();
  const queryClient = useQueryClient();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [selectedID, setSelectedID] = useState("");
  const params = useMemo(() => buildEventQuery(searchParams), [searchParams]);
  const { loading, data, error } = useJSON(apiURL(apiPaths.events, params), [params.toString()]);
  const summaryWindow = params.get("window") || DEFAULT_EVENT_WINDOW;
  const { data: summary, error: summaryError } = useJSON(apiURL(apiPaths.eventsSummary, { window: summaryWindow }), [summaryWindow]);

  const items = data?.items || [];
  const selected = selectedEvent(items, selectedID);
  // The server echoes the page it served; the URL is the request, the response
  // is the authority when the two differ after a filter shrank the set.
  const page = data?.page || eventPage(searchParams);
  const totalPages = eventTotalPages(data?.total ?? 0);

  const setFilter = (key, value) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, key, isDefaultEventFilterValue(key, value) ? "" : value);
    if (key !== "page") {
      next.delete("page");
    }
    setSearchParams(next);
  };

  const setPage = (nextPage) => {
    const next = new URLSearchParams(searchParams);
    if (nextPage <= 1) {
      next.delete("page");
    } else {
      next.set("page", String(nextPage));
    }
    setSearchParams(next);
  };

  // Success stays quiet here on purpose: the row and the badge change in front of
  // the reader, so a toast per click would be noise.
  const announce = () => {
    refresh();
  };

  const mutateEvent = useWriteMutation({
    mutationFn: ({ path }) => postJSON(path, {}),
    error: "common.actionFailed",
    onSuccess: announce,
  });

  const markAllRead = useWriteMutation({
    mutationFn: () => postJSON(apiURL(apiPaths.eventsReadAll, params), {}),
    error: "common.actionFailed",
    onSuccess: announce,
  });

  const mutateEventAction = (event, action) => {
    const eventID = event.id;
    let path = {
      read: apiPaths.eventRead(eventID),
      resolve: apiPaths.eventResolve(eventID),
      ignore: apiPaths.eventIgnore(eventID),
    }[action];
    if (!path) {
      return;
    }
    // A credential_masked action is scoped to one trace occurrence. The event
    // id stays the rule-level notification; trace_id tells the server which
    // occurrence the reader is acting on, so another trace is untouched.
    path = scopedEventActionPath(event, path);
    mutateEvent.mutate({ key: `${eventID}:${action}`, path });
  };

  const busyID = mutateEvent.isPending ? mutateEvent.variables?.key || "" : markAllRead.isPending ? "read-all" : "";
  const retry = () =>
    queryClient.invalidateQueries({
      predicate: (query) => String(query.queryKey?.[1] || "").startsWith(apiPaths.events),
    });

  return (
    <div className="flex min-w-0 flex-col gap-4 px-6 pb-10" style={{ "--page-pad-x": "1.5rem" }}>
      <PageHeader
        title={t("events.title")}
        actions={
          <>
            <Button variant="ghost" type="button" onClick={() => markAllRead.mutate()} disabled={busyID === "read-all"}>
              {t("events.markAllRead")}
            </Button>
            <WindowToggle value={currentEventFilter(searchParams, "window", DEFAULT_EVENT_WINDOW)} onChange={(next) => setFilter("window", next)} label={t("events.window")} />
          </>
        }
      />

      {summaryError ? (
        <ErrorRegion
          compact
          title={t("events.summaryError")}
          detail={summaryError}
          onRetry={() => queryClient.invalidateQueries({ predicate: (query) => String(query.queryKey?.[1] || "").startsWith(apiPaths.eventsSummary) })}
          retryLabel={t("events.retry")}
        />
      ) : null}
      <section className="grid grid-cols-2 gap-3 xl:grid-cols-4" aria-label={t("events.summaryLabel")}>
        <StatCard label={t("events.unread")} value={summary ? (summary.unread ?? 0) : "—"} detail={t("events.totalEvents", { count: summary?.total ?? 0 })} accent={(summary?.unread ?? 0) ? "accent-red" : "accent-green"} />
        <StatCard label={t("events.critical")} value={summary ? (summary.critical ?? 0) : "—"} detail={t("events.criticalDetail")} accent={(summary?.critical ?? 0) ? "accent-red" : ""} />
        <StatCard label={t("events.error")} value={summary ? (summary.error ?? 0) : "—"} detail={t("events.errorDetail")} accent={(summary?.error ?? 0) ? "accent-red" : ""} />
        <StatCard label={t("events.warning")} value={summary ? (summary.warning ?? 0) : "—"} detail={t("events.warningDetail")} accent={(summary?.warning ?? 0) ? "accent-gold" : ""} />
      </section>

      <div className="flex flex-wrap items-center gap-2">
        <select
          className={FILTER_SELECT}
          value={currentEventFilter(searchParams, "status", DEFAULT_EVENT_STATUS)}
          onChange={(event) => setFilter("status", event.target.value)}
          aria-label={t("events.status")}
        >
          {EVENT_STATUS_OPTIONS.map((option) => (
            <option key={option} value={option}>{t(`events.statusOption.${option}`)}</option>
          ))}
        </select>
        <select
          className={FILTER_SELECT}
          value={currentEventFilter(searchParams, "severity", "all")}
          onChange={(event) => setFilter("severity", event.target.value)}
          aria-label={t("events.severity")}
        >
          {EVENT_SEVERITY_OPTIONS.map((option) => (
            <option key={option} value={option}>{option === "all" ? t("events.statusOption.all") : t(`events.severityOption.${option}`)}</option>
          ))}
        </select>
        <select
          className={FILTER_SELECT}
          value={currentEventFilter(searchParams, "source", "all")}
          onChange={(event) => setFilter("source", event.target.value)}
          aria-label={t("events.source")}
        >
          {EVENT_SOURCE_OPTIONS.map((option) => (
            <option key={option} value={option}>{option}</option>
          ))}
        </select>
        <Input
          className="min-w-60 flex-1 sm:max-w-96"
          type="search"
          value={searchParams.get("q") || ""}
          onChange={(event) => setFilter("q", event.target.value)}
          placeholder={t("events.search")}
          aria-label={t("events.search")}
        />
      </div>

      {/* `grid-cols-1` (not the implicit `auto` track) and `min-w-0` on both
          panels: an auto track is sized by the widest unbreakable row, so a
          long fingerprint would push the whole page past a phone viewport. The
          list already scrolls inside its own panel. */}
      <div className="grid min-w-0 grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,26rem)_minmax(0,1fr)]">
        <Panel
          className="min-w-0"
          header={t("events.runtimeExceptions")}
          actions={<Badge>{t("events.matching", { count: data?.total ?? 0 })}</Badge>}
          flush
        >
          {error ? (
            <ErrorRegion title={t("events.loadError")} detail={error} onRetry={retry} retryLabel={t("events.retry")} />
          ) : loading && !data ? (
            <div role="status" aria-busy="true" aria-label={t("events.loading")} className="p-2">
              <SkeletonRows rows={8} columns={3} rowHeight={44} showHeader={false} />
            </div>
          ) : items.length ? (
            <div className="flex max-h-[calc(100vh-18rem)] min-h-40 flex-col overflow-auto">
              {items.map((item) => {
                const tone = eventSeverityTone(item.severity);
                const active = selected?.id === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setSelectedID(item.id)}
                    aria-pressed={active}
                    className={cn(
                      "grid w-full grid-cols-[3px_minmax(0,1fr)] items-stretch gap-3 border-b border-border-subtle px-3 py-2 text-left outline-none transition-colors last:border-b-0 hover:bg-accent/60 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
                      active && "bg-accent",
                    )}
                  >
                    <span aria-hidden="true" className={cn("h-full min-h-8 rounded-pill", SEVERITY_BAR[tone])} />
                    <span className="flex min-w-0 flex-col gap-1">
                      <span className="flex min-w-0 items-start justify-between gap-2">
                        <strong className="min-w-0 truncate text-sm font-medium text-foreground">{item.title || item.fingerprint}</strong>
                        <small className="shrink-0 text-xs text-faint tabular-nums">{formatDateTime(item.last_seen_at)}</small>
                      </span>
                      <span className="line-clamp-2 text-xs leading-relaxed text-muted-foreground">{item.message || item.fingerprint}</span>
                      <span className="flex flex-wrap items-center gap-1.5">
                        <Badge tone={tone} dot>{t(`events.severityOption.${item.severity || "info"}`, { defaultValue: item.severity || "info" })}</Badge>
                        <Badge>{t(`events.statusOption.${item.status || "unread"}`, { defaultValue: item.status || "unread" })}</Badge>
                        {item.occurrence_count > 1 ? (
                          <span className="text-xs text-faint tabular-nums">×{item.occurrence_count}</span>
                        ) : null}
                      </span>
                    </span>
                  </button>
                );
              })}
            </div>
          ) : (
            <EmptyRegion
              title={t("events.noMatch")}
              detail={page > 1 ? t("events.emptyPageDetail", { page }) : t("events.noMatchDetail")}
              compact
              action={
                page > 1 ? (
                  <Button variant="ghost" size="sm" type="button" onClick={() => setPage(1)}>
                    {t("events.firstPage")}
                  </Button>
                ) : null
              }
            />
          )}
          {items.length ? (
            <div className="flex items-center justify-end gap-2 border-t border-border-subtle px-3 py-2">
              <Pager page={page} totalPages={totalPages} onChange={setPage} />
            </div>
          ) : null}
        </Panel>

        <Panel className="min-w-0" flush>
          {selected ? (
            <EventDetail event={selected} busyID={busyID} onAction={mutateEventAction} />
          ) : (
            <EmptyRegion title={t("events.noSelected")} detail={t("events.noSelectedDetail")} />
          )}
        </Panel>
      </div>
    </div>
  );
}

function EventDetail({ event, busyID, onAction }) {
  const { t } = useI18n();
  // A credential_masked notice is the one event whose answer lives in the
  // trace's audit tab rather than in the protocol view: the replacement pair is
  // an audit row, not a recorded message. Every other event keeps the default
  // landing, where its own protocol evidence is.
  const traceTab = isCredentialMaskedEvent(event) ? "audit" : "protocol";
  // A trace-id search resolves this rule event to the trace the reader named.
  // The event row keeps the rule's newest trace_id, so the matched one has to
  // win here or the detail would open a different recording.
  const traceID = event.matched_trace_id || event.trace_id;
  const traceLink = traceID ? buildTraceLink(traceID, "events", event.session_id || "", traceTab, "observation") : "";
  const tone = eventSeverityTone(event.severity);
  return (
    <>
      <header className="flex shrink-0 flex-wrap items-start justify-between gap-2 border-b border-border-subtle px-4 py-3">
        <h2 className="m-0 min-w-0 text-sm font-semibold text-foreground">{event.title || event.fingerprint}</h2>
        <div className="flex shrink-0 items-center gap-1.5">
          <Badge tone={tone} dot>{t(`events.severityOption.${event.severity || "info"}`, { defaultValue: event.severity || "info" })}</Badge>
          <Badge>{t(`events.statusOption.${event.status || "unread"}`, { defaultValue: event.status || "unread" })}</Badge>
        </div>
      </header>
      <div className="flex min-w-0 flex-col gap-3 p-4">
        <p className="m-0 text-sm leading-relaxed text-foreground">{event.message || event.fingerprint}</p>
        <div className="flex flex-wrap items-center gap-1.5">
          <DetailMetaPill label={t("events.occurrences")} value={event.occurrence_count ?? 1} />
          <DetailMetaPill label={t("events.firstSeen")} value={formatDateTime(event.first_seen_at)} />
          <DetailMetaPill label={t("events.lastSeen")} value={formatDateTime(event.last_seen_at)} />
          {event.matched_trace_id ? <DetailMetaPill label={t("events.matchedTrace")} value={event.matched_trace_id} mono /> : null}
          <DetailMetaPill label={t("events.fingerprint")} value={event.fingerprint} mono />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {traceLink ? <Button asChild variant="ghost" size="sm"><Link to={traceLink}>{t("events.trace")}</Link></Button> : null}
          {event.session_id ? <Button asChild variant="ghost" size="sm"><Link to={`/sessions/${encodeURIComponent(event.session_id)}`}>{t("events.session")}</Link></Button> : null}
          {event.upstream_id ? <Button asChild variant="ghost" size="sm"><Link to={`/upstreams/${encodeURIComponent(event.upstream_id)}`}>{t("events.upstream")}</Link></Button> : null}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="ghost" size="sm" type="button" onClick={() => onAction(event, "read")} disabled={busyID === `${event.id}:read` || eventActionDisabled(event, "read")}>{t("events.markRead")}</Button>
          <Button variant="ghost" size="sm" type="button" onClick={() => onAction(event, "resolve")} disabled={busyID === `${event.id}:resolve` || eventActionDisabled(event, "resolve")}>{t("events.resolve")}</Button>
          <Button variant="ghost" size="sm" type="button" onClick={() => onAction(event, "ignore")} disabled={busyID === `${event.id}:ignore` || eventActionDisabled(event, "ignore")}>{isCredentialMaskedEvent(event) ? t("events.ignoreCurrent") : t("events.ignore")}</Button>
        </div>
        {isCredentialMaskedEvent(event) ? <CredentialMaskEventSection event={event} t={t} InlineTag={InlineTag} /> : null}
        <CodeBlock value={formatJSON(event.details_json)} />
      </div>
    </>
  );
}

function formatJSON(value) {
  if (!value) {
    return "{}";
  }
  try {
    return JSON.stringify(typeof value === "string" ? JSON.parse(value) : value, null, 2);
  } catch {
    return String(value);
  }
}
