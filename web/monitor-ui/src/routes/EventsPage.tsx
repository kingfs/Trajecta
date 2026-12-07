import { type ReactNode, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { CredentialMaskEventSection } from "@/components/monitor/CredentialMasks";
import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { StatCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { PageHeader } from "@/components/patterns/page-header";
import { WindowToggle } from "@/components/patterns/window-toggle";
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

export function EventsPage() {
  const refresh = useRefresh();
  const { language, t } = useI18n();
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
    let path: string | undefined = {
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

  return (
    <div className="shell shell-list">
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

      <section className="hero-grid">
        <StatCard
          label={t("events.unread")}
          value={summary?.unread ?? 0}
          detail={t("events.totalEvents", { count: summary?.total ?? 0 })}
          accent={(summary?.unread ?? 0) ? "accent-red" : "accent-green"}
        />
        <StatCard
          label={t("events.critical")}
          value={summary?.critical ?? 0}
          detail={t("events.criticalDetail")}
          accent={(summary?.critical ?? 0) ? "accent-red" : ""}
        />
        <StatCard
          label={t("events.error")}
          value={summary?.error ?? 0}
          detail={t("events.errorDetail")}
          accent={(summary?.error ?? 0) ? "accent-red" : ""}
        />
        <StatCard
          label={t("events.warning")}
          value={summary?.warning ?? 0}
          detail={t("events.warningDetail")}
          accent={(summary?.warning ?? 0) ? "accent-gold" : ""}
        />
      </section>

      <Card as="section">
        <div className="panel-head">
          <div>
            <h2>{t("events.runtimeExceptions")}</h2>
          </div>
          <span className="badge">{t("events.matching", { count: data?.total ?? 0 })}</span>
        </div>
        <div className="filter-bar event-filter-bar">
          <select
            className="filter-input"
            value={currentFilter(searchParams, "status", DEFAULT_EVENT_STATUS)}
            onChange={(event) => setFilter("status", event.target.value)}
            aria-label={t("events.status")}
          >
            {STATUS_OPTIONS.map((option) => (
              <option key={option} value={option}>
                {formatEventOption(option, t, language)}
              </option>
            ))}
          </select>
          <select
            className="filter-input"
            value={currentFilter(searchParams, "severity", "all")}
            onChange={(event) => setFilter("severity", event.target.value)}
            aria-label={t("events.severity")}
          >
            {SEVERITY_OPTIONS.map((option) => (
              <option key={option} value={option}>
                {formatEventOption(option, t, language)}
              </option>
            ))}
          </select>
          <select
            className="filter-input"
            value={currentFilter(searchParams, "source", "all")}
            onChange={(event) => setFilter("source", event.target.value)}
            aria-label={t("events.source")}
          >
            {SOURCE_OPTIONS.map((option) => (
              <option key={option} value={option}>
                {formatEventOption(option, t, language)}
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
        </div>
      </Card>

      <div className="event-workspace">
        <Card as="section" className="event-list-panel">
          <div className="event-list">
            {items.length ? (
              items.map((item) => (
                <button
                  key={item.id}
                  className={selected?.id === item.id ? "event-row event-row-active" : "event-row"}
                  type="button"
                  onClick={() => setSelectedID(item.id)}
                >
                  <span className={`event-severity event-severity-${item.severity || "info"}`} />
                  <span className="event-row-main">
                    <strong>{item.title || item.fingerprint}</strong>
                    <span>{item.message || item.fingerprint}</span>
                  </span>
                  <span className="event-row-meta">
                    <InlineTag tone={severityTone(item.severity)}>{item.severity}</InlineTag>
                    <InlineTag>{item.status}</InlineTag>
                    <small>{formatDateTime(item.last_seen_at)}</small>
                  </span>
                </button>
              ))
            ) : (
              <EmptyState title={t("events.noMatch")} detail={t("events.noMatchDetail")} compact />
            )}
          </div>
        </Card>

        <Card as="section" className="event-detail-panel">
          {selected ? (
            <EventDetail event={selected} busyID={busyID} onAction={mutateEventAction} />
          ) : (
            <EmptyState title={t("events.noSelected")} detail={t("events.noSelectedDetail")} />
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
    <div className="event-detail">
      <div className="panel-head event-detail-head">
        <div>
          <h2>{event.title || event.fingerprint}</h2>
        </div>
        <div className="trace-tag-group">
          <InlineTag tone={severityTone(event.severity)}>{event.severity}</InlineTag>
          <InlineTag>{event.status}</InlineTag>
        </div>
      </div>
      <p className="event-message">{event.message || event.fingerprint}</p>
      <div className="detail-meta-strip event-meta-strip">
        <Meta label="occurrences" value={event.occurrence_count ?? 1} />
        <Meta label="first seen" value={formatDateTime(event.first_seen_at)} />
        <Meta label="last seen" value={formatDateTime(event.last_seen_at)} />
        {event.matched_trace_id ? <Meta label={t("events.matchedTrace")} value={event.matched_trace_id} mono /> : null}
        <Meta label="fingerprint" value={event.fingerprint} mono />
      </div>
      <div className="trace-tag-group event-links">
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
      <div className="event-actions">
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
      <pre className="code-block event-details-json">{formatJSON(event.details_json)}</pre>
    </div>
  );
}

function Meta({ label, value, mono = false }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <span className="detail-meta-pill">
      <span className="detail-meta-label">{label}</span>
      <strong className={mono ? "mono" : ""}>{value || "-"}</strong>
    </span>
  );
}

function formatEventOption(option: string, t: Translate, language: string): string {
  if (language === "en") {
    return option;
  }
  const map: Record<string, string> = {
    all: "全部",
    unread: "未读",
    read: "已读",
    resolved: "已解决",
    ignored: "已忽略",
    critical: t("events.critical"),
    error: t("events.error"),
    warning: t("events.warning"),
    info: "信息",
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
