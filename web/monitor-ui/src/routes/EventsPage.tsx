import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { CredentialMaskEventSection } from "@/components/monitor/CredentialMasks";
import { DetailMetaPill, InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { FilterBar } from "@/components/patterns/filter-bar";
import { PageHeader } from "@/components/patterns/page-header";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { PANEL, PANEL_BODY, PANEL_HEAD, PANEL_TITLE, TAG_ROW } from "@/components/patterns/surface";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, postJSON } from "@/lib/api";
import { type EventList, type EventSummary, eventListSchema, eventSummarySchema, type SystemEvent } from "@/lib/api/schemas";
import { isCredentialMaskedEvent, scopedEventActionPath } from "@/lib/credentialMasks";
import { useI18n } from "@/lib/i18n";
import { buildTraceLink, formatDateTime, setOrDeleteParam } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { cn } from "@/lib/utils";

const DEFAULT_EVENT_WINDOW = "all";
// The inbox opens on unread, which is the one status that is also a real filter
// token rather than "no filter". `all` is therefore a selected value of its own
// and must stay in the URL: deleting the parameter for it made the browser fall
// back to the unread default, so the reader could never reach the events they
// had already marked.
const DEFAULT_EVENT_STATUS = "unread";
const STATUS_OPTIONS = ["unread", "read", "resolved", "ignored", "all"];
const SEVERITY_OPTIONS = ["all", "critical", "error", "warning", "info"];
const SOURCE_OPTIONS = [
  "all",
  "parser",
  "analyzer",
  "router",
  "upstream",
  "proxy",
  "recorder",
  "monitor",
  "store",
  "auth",
  "mcp",
  "secretmask",
];

type EventAction = "read" | "resolve" | "ignore";
type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * The page's surfaces and rows, written once because the inbox uses each of
 * them in two places.
 *
 * `Card` supplies the frame, so `p-0` turns its uniform padding into the
 * header/body split below, `mb-0` drops the legacy sheet's stacked-card margin
 * (the page root owns the rhythm with `gap-4`), and the header and body carry
 * their own insets. The legacy tokens stay on their elements: they are the
 * Playwright hooks, and the smoke suite queries them.
 */
/*
 * A native select carries the same box as the `Input` primitive beside it. The
 * element rule that used to style it lives in the legacy sheet, and the picker
 * itself is the platform's - replacing it with the Radix `Select` would change
 * the DOM the page has always rendered - so the box is restated here.
 */
const SELECT =
  "filter-input h-8 min-w-[180px] cursor-pointer rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)]";

export function EventsPage() {
  const refresh = useRefresh();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [selectedID, setSelectedID] = useState("");
  const params = useMemo(() => eventQueryParams(searchParams), [searchParams]);
  const { loading, data, error } = useJSON<EventList>(apiURL(apiPaths.events, params), [params.toString()], {
    schema: eventListSchema,
  });
  const summaryWindow = params.get("window") || DEFAULT_EVENT_WINDOW;
  const { data: summary } = useJSON<EventSummary>(apiURL(apiPaths.eventsSummary, { window: summaryWindow }), [summaryWindow], {
    schema: eventSummarySchema,
  });
  const items = data?.items ?? [];
  const selected = items.find((item) => item.id === selectedID) ?? items[0] ?? null;
  const activeFilterCount = countActiveEventFilters(searchParams);

  const setFilter = (key: string, value: string) => {
    const next = new URLSearchParams(searchParams);
    // A value equal to the parameter's default is written as an absent
    // parameter; everything else, including status=all, has to survive in the
    // URL because it is a different filter from the default.
    const shouldDelete =
      key === "window" ? value === DEFAULT_EVENT_WINDOW : key === "status" ? value === DEFAULT_EVENT_STATUS : value === "all";
    setOrDeleteParam(next, key, shouldDelete ? "" : value);
    if (key !== "page") {
      next.delete("page");
    }
    setSearchParams(next);
  };

  // Success stays quiet here on purpose: the row and the badge change in front of
  // the reader, so a toast per click would be noise. Failure used to be quieter
  // still - the old `finally` only cleared the busy flag, so an action that the
  // server rejected did nothing visible at all.
  const announce = () => {
    refresh();
  };

  const mutateEvent = useWriteMutation({
    mutationFn: ({ path }: { key: string; path: string }) => postJSON(path, {}),
    error: "common.actionFailed",
    onSuccess: announce,
  });

  const markAllRead = useWriteMutation({
    mutationFn: () => postJSON(apiURL(apiPaths.eventsReadAll, params), {}),
    error: "common.actionFailed",
    onSuccess: announce,
  });

  const mutateEventAction = (event: SystemEvent, action: EventAction) => {
    const eventID = event.id;
    const path: string | undefined = {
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
    const scoped = scopedEventActionPath(event, path);
    if (!scoped) {
      return;
    }
    mutateEvent.mutate({ key: `${eventID}:${action}`, path: scoped });
  };

  const busyID = mutateEvent.isPending ? mutateEvent.variables?.key || "" : markAllRead.isPending ? "read-all" : "";

  return (
    <div className="flex w-full flex-col gap-4 px-6 pb-12 pt-2 shell shell-list">
      <PageHeader
        title={t("events.title")}
        actions={
          <>
            <Button variant="ghost" type="button" onClick={() => markAllRead.mutate()} disabled={busyID === "read-all"}>
              {t("events.markAllRead")}
            </Button>
            <WindowToggle
              value={currentFilter(searchParams, "window", DEFAULT_EVENT_WINDOW)}
              onChange={(next) => setFilter("window", next)}
              label={t("events.window")}
            />
          </>
        }
      />

      {error ? <EmptyState title={t("events.loadError")} detail={error} tone="danger" /> : null}
      {loading && !data ? <EmptyState title={t("events.loading")} detail={t("events.loadingDetail")} /> : null}

      <StatStrip aria-label={t("events.title")} className="mb-0">
        <Stat
          label={t("events.unread")}
          value={summary?.unread ?? 0}
          detail={t("events.totalEvents", { count: summary?.total ?? 0 })}
          tone={summary?.unread ? "danger" : "success"}
        />
        <Stat
          label={t("events.critical")}
          value={summary?.critical ?? 0}
          detail={t("events.criticalDetail")}
          tone={summary?.critical ? "danger" : "default"}
        />
        <Stat
          label={t("events.error")}
          value={summary?.error ?? 0}
          detail={t("events.errorDetail")}
          tone={summary?.error ? "danger" : "default"}
        />
        <Stat
          label={t("events.warning")}
          value={summary?.warning ?? 0}
          detail={t("events.warningDetail")}
          tone={summary?.warning ? "warning" : "default"}
        />
      </StatStrip>

      <Card as="section" className={PANEL}>
        <div className={PANEL_HEAD}>
          <div className="min-w-0">
            <h2 className={PANEL_TITLE}>{t("events.runtimeExceptions")}</h2>
          </div>
          <Badge className="badge h-[26px] rounded-pill px-2.5">{t("events.matching", { count: data?.total ?? 0 })}</Badge>
        </div>
        <div className={PANEL_BODY}>
          <FilterBar className="filter-bar event-filter-bar" activeCount={activeFilterCount}>
            <select
              className={SELECT}
              value={currentFilter(searchParams, "status", DEFAULT_EVENT_STATUS)}
              onChange={(event) => setFilter("status", event.target.value)}
              aria-label={t("events.status")}
            >
              {STATUS_OPTIONS.map((option) => (
                <option key={option} value={option}>
                  {formatEventOption(option, t)}
                </option>
              ))}
            </select>
            <select
              className={SELECT}
              value={currentFilter(searchParams, "severity", "all")}
              onChange={(event) => setFilter("severity", event.target.value)}
              aria-label={t("events.severity")}
            >
              {SEVERITY_OPTIONS.map((option) => (
                <option key={option} value={option}>
                  {formatEventOption(option, t)}
                </option>
              ))}
            </select>
            <select
              className={SELECT}
              value={currentFilter(searchParams, "source", "all")}
              onChange={(event) => setFilter("source", event.target.value)}
              aria-label={t("events.source")}
            >
              {SOURCE_OPTIONS.map((option) => (
                <option key={option} value={option}>
                  {formatEventOption(option, t)}
                </option>
              ))}
            </select>
            <Input
              className="min-w-[260px]"
              type="search"
              value={searchParams.get("q") || ""}
              onChange={(event) => setFilter("q", event.target.value)}
              placeholder={t("events.search")}
            />
          </FilterBar>
        </div>
      </Card>

      <div className="event-workspace grid items-start gap-4 lg:grid-cols-[minmax(0,0.92fr)_minmax(0,1.08fr)]">
        <Card as="section" className={cn(PANEL, "event-list-panel overflow-hidden lg:min-h-[32rem]")}>
          <div className="event-list flex flex-col gap-0">
            {items.length ? (
              items.map((item) => (
                <button
                  key={item.id}
                  className={cn(
                    "event-row grid w-full min-w-0 cursor-pointer grid-cols-[8px_minmax(0,1fr)] items-center gap-3 border-0 border-b border-border-subtle bg-transparent px-4 py-3 text-left text-foreground transition-colors last:border-0 hover:bg-accent/40 md:grid-cols-[8px_minmax(0,1fr)_auto]",
                    selected?.id === item.id && "event-row-active bg-accent hover:bg-accent",
                  )}
                  type="button"
                  onClick={() => setSelectedID(item.id)}
                >
                  <span
                    className={cn(
                      `event-severity event-severity-${item.severity || "info"}`,
                      "h-12 w-2 flex-none rounded-pill",
                      severityFill(item.severity),
                    )}
                  />
                  <span className="event-row-main grid min-w-0 gap-1.5">
                    <strong className="truncate text-sm font-semibold text-foreground">{item.title || item.fingerprint}</strong>
                    <span className="truncate text-xs leading-relaxed text-muted-foreground">{item.message || item.fingerprint}</span>
                  </span>
                  <span className="event-row-meta col-span-2 flex flex-wrap items-center gap-1.5 md:col-span-1 md:justify-end">
                    <InlineTag tone={severityTone(item.severity)}>{item.severity}</InlineTag>
                    <InlineTag>{item.status}</InlineTag>
                    <small className="text-label whitespace-nowrap text-faint">{formatDateTime(item.last_seen_at)}</small>
                  </span>
                </button>
              ))
            ) : (
              <div className="p-5">
                <EmptyState title={t("events.noMatch")} detail={t("events.noMatchDetail")} compact />
              </div>
            )}
          </div>
        </Card>

        <Card as="section" className={cn(PANEL, "event-detail-panel lg:min-h-[32rem]")}>
          {selected ? (
            <div className={PANEL_BODY}>
              <EventDetail event={selected} busyID={busyID} onAction={mutateEventAction} />
            </div>
          ) : (
            <div className={PANEL_BODY}>
              <EmptyState title={t("events.noSelected")} detail={t("events.noSelectedDetail")} />
            </div>
          )}
        </Card>
      </div>
    </div>
  );
}

function EventDetail({
  event,
  busyID,
  onAction,
}: {
  event: SystemEvent;
  busyID: string;
  onAction: (event: SystemEvent, action: EventAction) => void;
}) {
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
  return (
    <div className="event-detail grid gap-4">
      <div className="panel-head event-detail-head mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle pb-3">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold text-foreground">{event.title || event.fingerprint}</h2>
        </div>
        <div className={TAG_ROW}>
          <InlineTag tone={severityTone(event.severity)}>{event.severity}</InlineTag>
          <InlineTag>{event.status}</InlineTag>
        </div>
      </div>
      <p className="event-message m-0 text-sm leading-relaxed wrap-anywhere text-muted-foreground">{event.message || event.fingerprint}</p>
      <div className="detail-meta-strip event-meta-strip flex flex-wrap items-center gap-1.5">
        <DetailMetaPill label="occurrences" value={event.occurrence_count ?? 1} />
        <DetailMetaPill label="first seen" value={formatDateTime(event.first_seen_at) || "-"} />
        <DetailMetaPill label="last seen" value={formatDateTime(event.last_seen_at) || "-"} />
        {event.matched_trace_id ? <DetailMetaPill label={t("events.matchedTrace")} value={event.matched_trace_id} mono /> : null}
        <DetailMetaPill label="fingerprint" value={event.fingerprint || "-"} mono />
      </div>
      <div className={cn(TAG_ROW, "event-links")}>
        {traceLink ? (
          <Button asChild variant="ghost">
            <Link to={traceLink}>{t("events.trace")}</Link>
          </Button>
        ) : null}
        {event.session_id ? (
          <Button asChild variant="ghost">
            <Link to={`/sessions/${encodeURIComponent(event.session_id)}`}>{t("events.session")}</Link>
          </Button>
        ) : null}
        {event.upstream_id ? (
          <Button asChild variant="ghost">
            <Link to={`/upstreams/${encodeURIComponent(event.upstream_id)}`}>{t("events.upstream")}</Link>
          </Button>
        ) : null}
      </div>
      <div className="event-actions flex flex-wrap items-center gap-1.5">
        <Button
          variant="ghost"
          type="button"
          onClick={() => onAction(event, "read")}
          disabled={busyID === `${event.id}:read` || event.status === "read"}
        >
          {t("events.markRead")}
        </Button>
        <Button
          variant="ghost"
          type="button"
          onClick={() => onAction(event, "resolve")}
          disabled={busyID === `${event.id}:resolve` || event.status === "resolved"}
        >
          {t("events.resolve")}
        </Button>
        <Button
          variant="ghost"
          type="button"
          onClick={() => onAction(event, "ignore")}
          disabled={busyID === `${event.id}:ignore` || event.status === "ignored"}
        >
          {isCredentialMaskedEvent(event) ? t("events.ignoreCurrent") : t("events.ignore")}
        </Button>
      </div>
      {isCredentialMaskedEvent(event) ? <CredentialMaskEventSection event={event} t={t} InlineTag={InlineTag} /> : null}
      <pre className="code-block event-details-json m-0 max-h-[340px] overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-[1.6] whitespace-pre-wrap wrap-anywhere text-muted-foreground">
        {formatJSON(event.details_json)}
      </pre>
    </div>
  );
}

function formatEventOption(option: string, t: Translate): string {
  const map: Record<string, string> = {
    all: t("events.statusOption.all"),
    unread: t("events.statusOption.unread"),
    read: t("events.statusOption.read"),
    resolved: t("events.statusOption.resolved"),
    ignored: t("events.statusOption.ignored"),
    critical: t("events.severityOption.critical"),
    error: t("events.severityOption.error"),
    warning: t("events.severityOption.warning"),
    info: t("events.severityOption.info"),
    secretmask: t("masks.source"),
  };
  return map[option] || option;
}

function eventQueryParams(searchParams: URLSearchParams): URLSearchParams {
  const params = new URLSearchParams();
  params.set("window", currentFilter(searchParams, "window", DEFAULT_EVENT_WINDOW));
  params.set("status", currentFilter(searchParams, "status", DEFAULT_EVENT_STATUS));
  for (const key of ["severity", "source", "category", "q", "page"]) {
    const value = searchParams.get(key);
    if (value && value !== "all") {
      params.set(key, value);
    }
  }
  params.set("page_size", "50");
  return params;
}

function currentFilter(searchParams: URLSearchParams, key: string, fallback: string): string {
  return searchParams.get(key) || fallback;
}

function countActiveEventFilters(searchParams: URLSearchParams): number {
  let count = currentFilter(searchParams, "status", DEFAULT_EVENT_STATUS) === DEFAULT_EVENT_STATUS ? 0 : 1;
  for (const key of ["severity", "source", "q"]) {
    const value = searchParams.get(key);
    if (value && value !== "all") {
      count += 1;
    }
  }
  return count;
}

function severityTone(severity = ""): InlineTagTone {
  switch (severity) {
    case "critical":
    case "error":
      return "danger";
    case "warning":
      return "gold";
    default:
      return "default";
  }
}

/*
 * The fill of the severity bar. `event-severity-*` stays on the element as a
 * hook, but a legacy class cannot be the only thing that paints it, so the hue
 * is repeated as a utility the way the tone chips already carry their own.
 */
function severityFill(severity = ""): string {
  switch (severity) {
    case "critical":
    case "error":
      return "bg-danger";
    case "warning":
      return "bg-warning";
    default:
      return "bg-secondary";
  }
}

function formatJSON(value: unknown): string {
  if (!value) {
    return "{}";
  }
  try {
    return JSON.stringify(typeof value === "string" ? JSON.parse(value) : value, null, 2);
  } catch {
    return String(value);
  }
}
