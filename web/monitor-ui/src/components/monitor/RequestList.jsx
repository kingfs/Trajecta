import React, { useMemo, useState } from "react";
import { Button } from "../ui/button";
import { Link, useLocation } from "react-router-dom";
import { DownloadIcon, InlineTag, StackIcon, ViewIcon } from "../common/Badges";
import { EmptyState } from "../common/EmptyState";
import { apiPaths } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { harnessBadgeLabel, harnessFilterHref, harnessTooltip } from "../../lib/harness";
import { buildTraceLink, formatCacheRate, formatDateTime, formatDuration, formatEndpointTag, formatRate, formatRawCacheRate, formatRawDuration, formatRawNumber, formatRawRate, formatProviderTag, formatTokenCount, generationTokensPerSecond, prefillTokensPerSecond } from "../../lib/monitor";

export function RequestList({ items, fromView = "", fromSessionID = "", focusFailures = false, groupSessionFailures = false }) {
  const { t } = useI18n();
  const [expandedGroups, setExpandedGroups] = useState(() => new Set());
  const rows = useMemo(() => buildRequestRows(items, groupSessionFailures), [items, groupSessionFailures]);

  if (!items.length) {
    return <EmptyState title={t("requests.noFound")} detail={t("requests.noFoundDetail")} />;
  }

  const toggleGroup = (key) => {
    setExpandedGroups((current) => {
      const next = new Set(current);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  };

  return (
    <div className="trace-table">
      <div className="trace-table-head items-center gap-3 xl:grid-cols-[minmax(0,1.7fr)_minmax(78px,0.5fr)_minmax(230px,1.75fr)_minmax(300px,1.4fr)_minmax(146px,0.75fr)]">
        <span>{t("requests.model")}</span>
        <span>{t("common.status")}</span>
        <span>{t("requests.speed")}</span>
        <span>{t("common.tokens")}</span>
        <span>{t("common.actions")}</span>
      </div>
      {rows.map((row) => {
        if (row.type === "group") {
          const isOpen = expandedGroups.has(row.key);
          return (
            <React.Fragment key={row.key}>
              <FailureGroupRow group={row} isOpen={isOpen} onToggle={() => toggleGroup(row.key)} />
              {isOpen ? row.items.map((item) => <RequestRowGroup key={item.id} item={item} fromView={fromView} fromSessionID={fromSessionID} focusFailures={focusFailures} groupedChild />) : null}
            </React.Fragment>
          );
        }
        return <RequestRowGroup key={row.item.id} item={row.item} fromView={fromView} fromSessionID={fromSessionID} focusFailures={focusFailures} />;
      })}
    </div>
  );
}

function RequestRowGroup({ item, fromView = "", fromSessionID = "", focusFailures = false, groupedChild = false }) {
  const children = fromView === "routing" ? [] : (Array.isArray(item.upstream_calls) ? item.upstream_calls : []);
  return (
    <React.Fragment>
      <RequestRow item={item} fromView={fromView} fromSessionID={fromSessionID} focusFailures={focusFailures} groupedChild={groupedChild} />
      {children.map((child) => (
        <RequestRow key={child.id || child.trace_id} item={child} fromView={fromView} fromSessionID={fromSessionID} focusFailures={focusFailures} groupedChild childRole="upstream" />
      ))}
    </React.Fragment>
  );
}

function RequestRow({ item, fromView = "", fromSessionID = "", focusFailures = false, groupedChild = false, childRole = "" }) {
  const { t } = useI18n();
  const failed = item.status_code < 200 || item.status_code >= 300;
  const focus = focusFailures && failed ? "failure" : "";
  const upstreamCallCount = Number(item.upstream_call_count || 0);
  // Computed once each: the chip shows the compacted rate and the tooltip the
  // raw one, and both must come from the same number.
  const prefillRate = prefillTokensPerSecond(item.prompt_tokens, item.ttft_ms, item.duration_ms, item.is_stream);
  const generationRate = generationTokensPerSecond(item.completion_tokens, item.duration_ms, item.ttft_ms, item.is_stream);

  return (
    <article className={`${failed ? "trace-row trace-row-failed" : "trace-row"}${groupedChild ? " trace-row-grouped-child" : ""} $xl:grid-cols-[minmax(0,1.7fr)_minmax(78px,0.5fr)_minmax(230px,1.75fr)_minmax(300px,1.4fr)_minmax(146px,0.75fr)]`}>
      <div className="trace-main">
        <div className="trace-title-row">
          {childRole === "upstream" ? <span className="trace-child-rail" aria-hidden="true" /> : null}
          <strong className="trace-model-name">{item.model || "unknown-model"}</strong>
          <div className="trace-tag-group">
            {/* Five tags per row was the old count and the row said the same
                thing three times: the provider and the upstream target it was
                routed to, the session that the subline already names and the
                row action already opens, and the observation status whose
                happy path is the default. What is left is the protocol, where
                it went, and the two exceptions worth interrupting a scan for -
                a stream, and a parse that did not land on "parsed". */}
            {childRole === "upstream" ? <InlineTag tone="gold">{t("requests.childTag")}</InlineTag> : null}
            {/* An upstream child exchange was sent by the proxy, not by a
                client harness, so the classification only belongs on the
                client row. */}
            {childRole === "upstream" ? null : <HarnessTag item={item} />}
            {noteworthyExchange(item) ? <ExchangeTag item={item} /> : null}
            <InlineTag tone="accent">{formatEndpointTag(item.endpoint || item.operation)}</InlineTag>
            <UpstreamTag item={item} />
            {!groupedChild && upstreamCallCount > 1 ? <InlineTag tone="gold">{upstreamCallCount} child</InlineTag> : null}
            {item.is_stream ? <InlineTag tone="gold">stream</InlineTag> : null}
            <AuditTag audit={item.audit} />
            {item.observation?.status && String(item.observation.status).toLowerCase() !== "parsed" ? (
              <InlineTag tone={observationTone(item.observation?.status)}>{formatObservationStatus(item.observation?.status, t)}</InlineTag>
            ) : null}
          </div>
        </div>
        <div className="trace-subline-group">
          <span className="trace-subline">{formatDateTime(item.recorded_at)}</span>
          {item.session_id ? <span className="trace-subline mono">{t("sessions.title")} {item.session_id}</span> : null}
        </div>
        {item.request_preview ? (
          <p className="trace-preview" title={item.request_preview}>{item.request_preview}</p>
        ) : null}
      </div>
      <div className="trace-metric-stack">
        <strong className={failed ? "status-err" : "status-ok"}>{item.status_code}</strong>
        <span>{item.method || "POST"}</span>
      </div>
      <div className="latency-metric-stack flex flex-row flex-wrap items-baseline gap-x-3 gap-y-1">
        <MetricText className="latency-metric" label={t("metric.totalDuration")} value={formatDuration(item.duration_ms)} raw={formatRawDuration(item.duration_ms)} />
        <MetricText className="latency-metric" label={t("metric.ttft")} value={formatDuration(item.ttft_ms)} raw={formatRawDuration(item.ttft_ms)} />
        <MetricText className="latency-metric" label={t("metric.prefillSpeed")} value={formatRate(prefillRate)} raw={formatRawRate(prefillRate)} />
        <MetricText className="latency-metric" label={t("metric.generationSpeed")} value={formatRate(generationRate)} raw={formatRawRate(generationRate)} />
      </div>
      <TokenMetrics item={item} />
      <RowActions item={item} fromView={fromView} fromSessionID={fromSessionID} focus={focus} />
    </article>
  );
}

// The client harness tag is the one chip in a row that navigates: filtering the
// list by the classification is the action the badge invites. The anchor wraps
// the pill so the whole tag is clickable, keeps the drawing from InlineTag, and
// is a real link, so the filtered view can be opened in a new tab or bookmarked.
// The visible label carries the display name and version; the canonical id,
// kind, confidence and capability tags that do not fit stay in the tooltip.
function HarnessTag({ item }) {
  const { t } = useI18n();
  const location = useLocation();
  const label = harnessBadgeLabel(item);
  if (!label) {
    return null;
  }
  return (
    <Link
      className="harness-tag-link"
      to={harnessFilterHref("/traces", location.search, item.client_harness)}
      title={harnessTooltip(item, t)}
      aria-label={`${label} · ${t("requests.harnessFilter")}`}
    >
      <InlineTag tone="accent">{label}</InlineTag>
    </Link>
  );
}

function AuditTag({ audit }) {
  const { t } = useI18n();
  const total = Number(audit?.total || 0);
  if (!total) {
    return null;
  }
  // Red only when the events include personal data or a credential. A trace
  // whose only findings are refusals or tool errors still gets the count, but
  // in the warning tone, so red stays a signal worth stopping on.
  const sensitive = Number(audit.sensitive || 0);
  const parts = [
    Number(audit.pii || 0) ? t("requests.auditPII", { count: audit.pii }) : "",
    Number(audit.credential || 0) ? t("requests.auditCredential", { count: audit.credential }) : "",
    Number(audit.other || 0) ? t("requests.auditOther", { count: audit.other }) : "",
    Number(audit.masked || 0) ? t("requests.auditMasked", { count: audit.masked }) : "",
    Number(audit.findings || 0) ? t("requests.auditFindings", { count: audit.findings }) : "",
  ].filter(Boolean);
  return (
    <span title={parts.join(" · ")}>
      <InlineTag tone={sensitive ? "danger" : "gold"}>{t("requests.auditTag", { count: total })}</InlineTag>
    </span>
  );
}

function ExchangeTag({ item }) {
  const kind = String(item.exchange_kind || "").trim();
  const role = String(item.exchange_role || "").trim();
  if (!kind && !role) {
    return <InlineTag>client</InlineTag>;
  }
  const label = exchangeLabel(role || kind);
  const tone = kind === "model" ? "gold" : kind === "entry" ? "green" : "default";
  return <InlineTag tone={tone}>{label}</InlineTag>;
}

function exchangeLabel(value = "") {
  switch (String(value || "").trim()) {
    case "primary_model_call":
      return "Model";
    case "client_request":
      return "Request";
    case "upstream_model_call":
    case "model_call":
      return "Model";
    case "model":
      return "Model";
    case "entry":
      return "Request";
    default:
      return value || "Request";
  }
}

// Where the request went, as one tag: the provider family and the upstream it
// was routed to were two tags that usually read the same word twice. The
// upstream is the more specific of the two, so it leads when it already names
// the provider ("openai-primary"), and the provider leads when it does not
// ("azure · eastus-2"). Both full values stay in the tooltip.
function UpstreamTag({ item }) {
  const id = String(item.selected_upstream_id || "").trim();
  const preset = String(item.selected_upstream_provider_preset || "").trim();
  const provider = formatProviderTag(item.provider);
  const upstream = preset || compactUpstreamID(id);
  if (!id) {
    return <InlineTag>{provider}</InlineTag>;
  }
  const title = [item.provider, id].filter(Boolean).join(" · ");
  const redundant = upstream.toLowerCase().startsWith(provider.toLowerCase());
  return <span title={title}><InlineTag tone="green">{redundant ? upstream : `${provider} · ${upstream}`}</InlineTag></span>;
}

// The exchange role only earns a tag when it is not the default one. Every row
// in this list is the client's request unless it is an upstream call shown
// underneath one, and those already carry the child tag and the rail.
function noteworthyExchange(item) {
  const kind = String(item.exchange_kind || "").trim();
  const role = String(item.exchange_role || "").trim();
  if (!kind && !role) {
    return false;
  }
  const label = exchangeLabel(role || kind);
  return label !== "Request" && label !== "client";
}

function compactUpstreamID(value = "") {
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value)) {
    return "upstream";
  }
  if (value.length > 18) {
    return `${value.slice(0, 10)}...`;
  }
  return value || "upstream";
}

function formatObservationStatus(status = "", t = (key) => key) {
  switch (String(status || "").toLowerCase()) {
    case "parsed":
      return t("requests.parsed");
    case "failed":
      return t("requests.parseFailed");
    case "queued":
      return t("requests.parseQueued");
    case "running":
      return t("requests.parseRunning");
    default:
      return t("requests.unparsed");
  }
}

function observationTone(status = "") {
  switch (String(status || "").toLowerCase()) {
    case "parsed":
      return "green";
    case "failed":
      return "danger";
    case "queued":
    case "running":
      return "gold";
    default:
      return "default";
  }
}

function FailureGroupRow({ group, isOpen, onToggle }) {
  const { t } = useI18n();
  const first = group.items[0] || {};
  return (
    <article className="trace-row trace-row-failed trace-row-group items-center gap-3 xl:grid-cols-[minmax(0,1.7fr)_minmax(78px,0.5fr)_minmax(230px,1.75fr)_minmax(300px,1.4fr)_minmax(146px,0.75fr)]">
      <div className="trace-main">
        <div className="trace-title-row">
          <strong className="trace-model-name">{first.model || "unknown-model"}</strong>
          <div className="trace-tag-group">
            <InlineTag tone="danger">{t("requests.failures", { count: group.count })}</InlineTag>
            <InlineTag tone="accent">{formatEndpointTag(first.endpoint || first.operation)}</InlineTag>
            <InlineTag>{formatProviderTag(first.provider)}</InlineTag>
            {first.is_stream ? <InlineTag tone="gold">stream</InlineTag> : null}
          </div>
        </div>
        <div className="trace-subline-group">
          <span className="trace-subline">{formatDateTime(group.firstSeen)} - {formatDateTime(group.lastSeen)}</span>
          {group.sessionID ? <span className="trace-subline mono">{t("sessions.title")} {group.sessionID}</span> : null}
        </div>
      </div>
      <div className="trace-metric-stack">
        <strong className="status-err">{group.statusCode}</strong>
        <span>HTTP</span>
      </div>
      <div className="latency-metric-stack flex flex-row flex-wrap items-baseline gap-x-3 gap-y-1">
        <MetricText className="latency-metric" label={t("metric.combinedDuration")} value={formatDuration(group.totalDuration)} raw={formatRawDuration(group.totalDuration)} />
        <MetricText className="latency-metric" label={t("metric.averageDuration")} value={formatDuration(group.avgDuration)} raw={formatRawDuration(group.avgDuration)} />
      </div>
      <TokenMetrics item={group} />
      <div className="action-group trace-row-actions">
        <Button variant="ghost" type="button" onClick={onToggle}>
          {isOpen ? t("requests.collapse") : t("requests.expand")}
        </Button>
      </div>
    </article>
  );
}

function TokenMetrics({ item }) {
  const { t } = useI18n();
  return (
    <div className="trace-token-stack min-w-0">
      <div className="token-inline-row flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <TokenText prefix="In" metric={t("metric.inputTokens")} value={item.prompt_tokens} />
        <TokenText prefix="Out" metric={t("metric.outputTokens")} value={item.completion_tokens} />
        <TokenText prefix="Σ" metric={t("metric.totalTokens")} value={item.total_tokens} />
        <TokenText prefix="Cached" metric={t("metric.cachedTokens")} value={item.cached_tokens} />
        <TokenText prefix="Cache" metric={t("metric.cacheRate")} value={formatCacheRate(item.cached_tokens, item.total_tokens)} raw={formatRawCacheRate(item.cached_tokens, item.total_tokens)} />
      </div>
    </div>
  );
}

// Text-only metric: no pill, icon or chrome (removed pill spam) - just the
// mono tabular value, with the label + raw number kept in the tooltip.
// The legacy class hooks (`latency-metric` / `mini-token`) and the exact
// title text are preserved for the Playwright smoke suite, which locates
// metrics by title and asserts the titled span's text is the value alone.
// TokenText therefore puts its short visible prefix ("In", "Out", "Σ", ...)
// in a sibling span outside the titled MetricText: the row reads as
// "In 80 · Out 0 · Σ 80" instead of five bare numbers whose meaning only a
// hover tooltip explains, while the located span keeps its exact contract.
function MetricText({ className = "", label = "", value, raw = "" }) {
  const tooltip = [label, raw].filter((part) => part !== "" && part !== undefined && part !== null).join(" \u00b7 ");
  return (
    <span className={`inline-flex items-baseline border-0 bg-transparent p-0 align-baseline font-mono tabular-nums ${className}`.trim()} title={tooltip || undefined} aria-label={tooltip || undefined}>
      <span className="tabular-nums">{value}</span>
    </span>
  );
}

function TokenText({ prefix = "", metric, value, raw = "" }) {
  const displayValue = typeof value === "number" ? formatTokenCount(value) : value || 0;
  const rawValue = raw || (typeof value === "number" ? formatRawNumber(value) : "");
  return (
    <span className="inline-flex items-baseline gap-1">
      {prefix ? <span className="token-metric-prefix text-[11px] text-muted-foreground" aria-hidden="true">{prefix}</span> : null}
      <MetricText className="mini-token" label={metric} value={displayValue} raw={rawValue} />
    </span>
  );
}

function RowActions({ item, fromView = "", fromSessionID = "", focus = "" }) {
  const { t } = useI18n();
  const itemID = item.id || item.trace_id;
  return (
    <div className="action-group trace-row-actions">
      {item.session_id ? (
        <Button asChild variant="default" size="icon">
          <Link to={`/sessions/${encodeURIComponent(item.session_id)}`} title={t("requests.viewSession")} aria-label={t("requests.viewSession")}>
            <StackIcon />
          </Link>
        </Button>
      ) : null}
      {fromSessionID ? (
        <Button asChild variant="ghost" to={buildTraceLink(itemID, fromView, fromSessionID, "request", focus === "failure" ? "timeline_error" : "timeline")}>
          <Link to={buildTraceLink(itemID, fromView, fromSessionID, "request", focus === "failure" ? "timeline_error" : "timeline")}>
            {t("requests.timeline")}
          </Link>
        </Button>
      ) : null}
      {fromSessionID ? (
        <Button asChild variant="ghost" to={buildTraceLink(itemID, fromView, fromSessionID, "raw", focus === "failure" ? "response" : focus)}>
          <Link to={buildTraceLink(itemID, fromView, fromSessionID, "raw", focus === "failure" ? "response" : focus)}>
            {t("requests.raw")}
          </Link>
        </Button>
      ) : null}
      <Button asChild variant="default" size="icon">
        <Link to={buildTraceLink(itemID, fromView, fromSessionID, "", focus)} title={t("requests.viewTrace")} aria-label={t("requests.viewTrace")}>
          <ViewIcon />
        </Link>
      </Button>
      <Button asChild variant="default" size="icon">
        <a href={apiPaths.traceDownload(itemID)} title={t("requests.downloadTrace")} aria-label={t("requests.downloadTrace")}>
          <DownloadIcon />
        </a>
      </Button>
    </div>
  );
}

function buildRequestRows(items, groupSessionFailures) {
  if (!groupSessionFailures) {
    return items.map((item) => ({ type: "item", item }));
  }
  const groups = new Map();
  const itemToGroupKey = new Map();
  for (const item of items) {
    if (!isFailed(item) || !item.session_id) {
      continue;
    }
    const key = `${item.session_id}:${item.status_code}`;
    if (!groups.has(key)) {
      groups.set(key, []);
    }
    groups.get(key).push(item);
    itemToGroupKey.set(item.id, key);
  }
  const emittedGroups = new Set();
  const rows = [];
  for (const item of items) {
    const groupKey = itemToGroupKey.get(item.id);
    const groupItems = groupKey ? groups.get(groupKey) || [] : [];
    if (!groupKey || groupItems.length < 2) {
      rows.push({ type: "item", item });
      continue;
    }
    if (emittedGroups.has(groupKey)) {
      continue;
    }
    rows.push(buildFailureGroup(groupKey, groupItems));
    emittedGroups.add(groupKey);
  }
  return rows;
}

function buildFailureGroup(groupKey, items) {
  const first = items[0];
  const totalDuration = items.reduce((sum, item) => sum + Number(item.duration_ms || 0), 0);
  const totalTokens = items.reduce((sum, item) => sum + Number(item.total_tokens || 0), 0);
  return {
    type: "group",
    key: `failure-group:${groupKey}`,
    sessionID: first.session_id,
    statusCode: first.status_code,
    count: items.length,
    firstSeen: minRecordedAt(items),
    lastSeen: maxRecordedAt(items),
    totalDuration,
    avgDuration: Math.round(totalDuration / items.length),
    duration_ms: totalDuration,
    total_tokens: totalTokens,
    prompt_tokens: items.reduce((sum, item) => sum + Number(item.prompt_tokens || 0), 0),
    completion_tokens: items.reduce((sum, item) => sum + Number(item.completion_tokens || 0), 0),
    cached_tokens: items.reduce((sum, item) => sum + Number(item.cached_tokens || 0), 0),
    items,
  };
}

function isFailed(item) {
  return item.status_code < 200 || item.status_code >= 300;
}

function minRecordedAt(items) {
  return items.reduce((min, item) => {
    if (!min || new Date(item.recorded_at) < new Date(min)) {
      return item.recorded_at;
    }
    return min;
  }, "");
}

function maxRecordedAt(items) {
  return items.reduce((max, item) => {
    if (!max || new Date(item.recorded_at) > new Date(max)) {
      return item.recorded_at;
    }
    return max;
  }, "");
}
