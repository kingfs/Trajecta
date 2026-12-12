/**
 * @deprecated The row is now `entities/trace/TraceRow` (Task 2.14). This list
 * keeps rendering the legacy grid until the pages adopt the entity in their
 * batch; it is deleted in Task 2.24.
 */
import { Download, Eye, Layers } from "lucide-react";
import { Fragment, useMemo, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { apiPaths } from "../../lib/api";
import type { TraceAudit, TraceListItem } from "../../lib/api/schemas";
import { harnessBadgeLabel, harnessFilterHref, harnessTooltip } from "../../lib/harness";
import { useI18n } from "../../lib/i18n";
import {
  buildTraceLink,
  formatCacheRate,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatRate,
  formatRawCacheRate,
  formatRawDuration,
  formatRawRate,
  generationTokensPerSecond,
  prefillTokensPerSecond,
} from "../../lib/monitor";
import { cn } from "../../lib/utils";
import { InlineTag, LatencyMetric, MiniToken } from "../patterns/badges";
import { EmptyState } from "../patterns/empty-state";
import { Button } from "../ui/button";

/** i18next's translate function, as the i18n provider hands it out. */
type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * The list's visual system, written as utilities so the rows keep their shape
 * once the legacy sheet is gone. The legacy tokens (`trace-table`, `trace-row`,
 * `latency-metric-stack`, ...) stay on their elements: the smoke suite queries
 * them and the overview's attention panels address the rows through them.
 *
 * The five-column template is a container query rather than a viewport
 * breakpoint because this same list is rendered both full-width and inside the
 * overview's half-width attention column. Below the threshold a row keeps its
 * own two-column reading: identity and status on top, the measuring chips
 * underneath, the actions in the bottom-right corner.
 */
const LIST = "trace-table @container grid min-w-0 gap-0 overflow-hidden rounded-xl border border-border-subtle bg-card";
const LIST_HEAD =
  "trace-table-head hidden grid-cols-[minmax(0,1.5fr)_72px_minmax(0,2fr)_minmax(0,1.2fr)_minmax(110px,0.6fr)] items-center gap-2.5 border-b border-border-subtle bg-secondary px-4 py-3 text-label font-semibold tracking-[0.08em] uppercase text-faint @sm:grid";
const ROW =
  "trace-row grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-2 border-t-0 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/40 [grid-template-areas:'main_status'_'metrics_metrics'_'tokens_actions'] @sm:grid-cols-[minmax(0,1.5fr)_72px_minmax(0,2fr)_minmax(0,1.2fr)_minmax(110px,0.6fr)] @sm:items-center @sm:gap-2.5 @sm:[grid-template-areas:none]";
const ROW_FAILED = "trace-row-failed bg-danger-soft/30";
/*
 * A grouped child is indented behind its parent and marked with a rail, the
 * same sign the `trace-child-rail` gives an upstream call inside a row.
 */
const ROW_GROUPED =
  "trace-row-grouped-child relative pl-10 before:absolute before:inset-y-0 before:left-4 before:w-0.5 before:bg-warning-border before:content-['']";
const MAIN = "trace-main min-w-0 [grid-area:main] @sm:[grid-area:auto]";
const TITLE_ROW = "trace-title-row flex min-w-0 flex-wrap items-center gap-2";
const MODEL_NAME = "trace-model-name block max-w-full min-w-0 truncate text-sm font-semibold text-foreground";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
const SUBLINE_GROUP = "trace-subline-group flex flex-wrap items-center gap-2.5";
const SUBLINE = "trace-subline inline-block text-xs leading-relaxed text-muted-foreground";
const SUBLINE_MONO = `${SUBLINE} mono font-mono`;
const PREVIEW = "trace-preview line-clamp-2 max-w-full overflow-hidden text-xs leading-relaxed text-faint @sm:line-clamp-1";
const METRIC_STACK =
  "trace-metric-stack flex flex-col items-end gap-0.5 text-right [grid-area:status] @sm:items-start @sm:text-left @sm:[grid-area:auto]";
const METRIC_VALUE = "text-sm font-semibold tabular-nums";
const METRIC_CAPTION = "text-xs text-faint";
const LATENCY_STACK =
  "latency-metric-stack flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1.5 [grid-area:metrics] @sm:[grid-area:auto]";
const TOKEN_STACK = "trace-token-stack min-w-0 [grid-area:tokens] @sm:[grid-area:auto]";
const TOKEN_ROW = "token-inline-row flex min-w-0 flex-wrap items-center gap-1.5";
const ACTIONS = "action-group trace-row-actions flex flex-wrap items-center justify-end gap-2 [grid-area:actions] @sm:[grid-area:auto]";
const CHILD_RAIL = "trace-child-rail h-3.5 w-3.5 shrink-0 rounded-bl-[5px] border-b-2 border-l-2 border-warning-border";

/**
 * One row of `GET /api/traces`, a session's `traces` and the `upstream_calls`
 * nested under a row.
 *
 * `trace_id` is read as an optional alias: the schema's identity is `id`, and
 * the child exchange rows were written against this second spelling, so it
 * stays here as the fallback key instead of being silently dropped. It is
 * optional because the payload does not have to carry it.
 */
type RequestRowItem = TraceListItem & { trace_id?: string };

/** The token counters a metrics row reads; a trace row and a failure group both carry them. */
type TokenCounts = {
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
  cached_tokens?: number;
};

/**
 * The failed requests of one session folded into one expandable row. Its
 * counters are the sum of the rows it holds, so `TokenMetrics` renders it the
 * same way it renders a trace.
 */
type FailureGroup = {
  type: "group";
  key: string;
  sessionID: string | undefined;
  statusCode: number;
  count: number;
  firstSeen: string;
  lastSeen: string;
  totalDuration: number;
  avgDuration: number;
  duration_ms: number;
  total_tokens: number;
  prompt_tokens: number;
  completion_tokens: number;
  cached_tokens: number;
  items: RequestRowItem[];
};

/** A rendered row: one trace, or the group of failures that replaced several of them. */
type RequestListRow = { type: "item"; item: RequestRowItem } | FailureGroup;

export type RequestListProps = {
  items: readonly RequestRowItem[];
  fromView?: string;
  fromSessionID?: string;
  focusFailures?: boolean;
  groupSessionFailures?: boolean;
};

export function RequestList({
  items,
  fromView = "",
  fromSessionID = "",
  focusFailures = false,
  groupSessionFailures = false,
}: RequestListProps) {
  const { t } = useI18n();
  const [expandedGroups, setExpandedGroups] = useState<Set<string>>(() => new Set());
  const rows = useMemo(() => buildRequestRows(items, groupSessionFailures), [items, groupSessionFailures]);

  if (!items.length) {
    return <EmptyState title={t("requests.noFound")} detail={t("requests.noFoundDetail")} icon={undefined} />;
  }

  const toggleGroup = (key: string) => {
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
    <div className={LIST}>
      <div className={LIST_HEAD}>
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
            <Fragment key={row.key}>
              <FailureGroupRow group={row} isOpen={isOpen} onToggle={() => toggleGroup(row.key)} />
              {isOpen
                ? row.items.map((item) => (
                    <RequestRowGroup
                      key={item.id}
                      item={item}
                      fromView={fromView}
                      fromSessionID={fromSessionID}
                      focusFailures={focusFailures}
                      groupedChild
                    />
                  ))
                : null}
            </Fragment>
          );
        }
        return (
          <RequestRowGroup
            key={row.item.id}
            item={row.item}
            fromView={fromView}
            fromSessionID={fromSessionID}
            focusFailures={focusFailures}
          />
        );
      })}
    </div>
  );
}

type RequestRowGroupProps = {
  item: RequestRowItem;
  fromView?: string;
  fromSessionID?: string;
  focusFailures?: boolean;
  groupedChild?: boolean;
};

function RequestRowGroup({ item, fromView = "", fromSessionID = "", focusFailures = false, groupedChild = false }: RequestRowGroupProps) {
  // The child exchanges are the same row shape as their parent; a routing view
  // shows the routing decision alone, so it drops them.
  let children: RequestRowItem[] = [];
  if (fromView !== "routing" && Array.isArray(item.upstream_calls)) {
    children = item.upstream_calls;
  }
  return (
    <Fragment>
      <RequestRow item={item} fromView={fromView} fromSessionID={fromSessionID} focusFailures={focusFailures} groupedChild={groupedChild} />
      {children.map((child) => (
        <RequestRow
          key={child.id || child.trace_id}
          item={child}
          fromView={fromView}
          fromSessionID={fromSessionID}
          focusFailures={focusFailures}
          groupedChild
          childRole="upstream"
        />
      ))}
    </Fragment>
  );
}

type RequestRowProps = RequestRowGroupProps & { childRole?: string };

function RequestRow({
  item,
  fromView = "",
  fromSessionID = "",
  focusFailures = false,
  groupedChild = false,
  childRole = "",
}: RequestRowProps) {
  const { t } = useI18n();
  const failed = item.status_code < 200 || item.status_code >= 300;
  const focus = focusFailures && failed ? "failure" : "";
  const upstreamCallCount = Number(item.upstream_call_count || 0);
  // Computed once each: the chip shows the compacted rate and the tooltip the
  // raw one, and both must come from the same number.
  const prefillRate = prefillTokensPerSecond(item.prompt_tokens, item.ttft_ms, item.duration_ms, item.is_stream);
  const generationRate = generationTokensPerSecond(item.completion_tokens, item.duration_ms, item.ttft_ms, item.is_stream);

  return (
    <article className={cn(ROW, failed && ROW_FAILED, groupedChild && ROW_GROUPED)}>
      <div className={MAIN}>
        <div className={TITLE_ROW}>
          {childRole === "upstream" ? <span className={CHILD_RAIL} aria-hidden="true" /> : null}
          <strong className={MODEL_NAME}>{item.model || "unknown-model"}</strong>
          <div className={TAG_ROW}>
            {/* Five tags per row was the old count and the row said the same
                thing three times: the provider and the upstream target it was
                routed to, the session that the subline already names and the
                row action already opens, and the observation status whose
                happy path is the default. What is left is the protocol, where
                it went, and the two exceptions worth interrupting a scan for -
                a stream, and a parse that did not land on "parsed". */}
            {childRole === "upstream" ? (
              <InlineTag title={undefined} tone="gold">
                {t("requests.childTag")}
              </InlineTag>
            ) : null}
            {/* An upstream child exchange was sent by the proxy, not by a
                client harness, so the classification only belongs on the
                client row. */}
            {childRole === "upstream" ? null : <HarnessTag item={item} />}
            {noteworthyExchange(item) ? <ExchangeTag item={item} /> : null}
            <InlineTag title={undefined} tone="accent">
              {formatEndpointTag(item.endpoint || item.operation)}
            </InlineTag>
            <UpstreamTag item={item} />
            {!groupedChild && upstreamCallCount > 1 ? (
              <InlineTag title={undefined} tone="gold">
                {upstreamCallCount} child
              </InlineTag>
            ) : null}
            {item.is_stream ? (
              <InlineTag title={undefined} tone="gold">
                stream
              </InlineTag>
            ) : null}
            <AuditTag audit={item.audit} />
            {item.observation?.status && String(item.observation.status).toLowerCase() !== "parsed" ? (
              <InlineTag title={undefined} tone={observationTone(item.observation?.status)}>
                {formatObservationStatus(item.observation?.status, t)}
              </InlineTag>
            ) : null}
          </div>
        </div>
        <div className={SUBLINE_GROUP}>
          <span className={SUBLINE}>{formatDateTime(item.recorded_at)}</span>
          {item.session_id ? (
            <span className={SUBLINE_MONO}>
              {t("sessions.title")} {item.session_id}
            </span>
          ) : null}
        </div>
        {item.request_preview ? (
          <p className={PREVIEW} title={item.request_preview}>
            {item.request_preview}
          </p>
        ) : null}
      </div>
      <div className={METRIC_STACK}>
        <strong className={cn(METRIC_VALUE, failed ? "status-err text-danger" : "status-ok text-success")}>{item.status_code}</strong>
        <span className={METRIC_CAPTION}>{item.method || "POST"}</span>
      </div>
      <div className={LATENCY_STACK}>
        <LatencyMetric
          label={t("metric.totalDuration")}
          value={formatDuration(item.duration_ms)}
          raw={formatRawDuration(item.duration_ms)}
          icon="duration"
        />
        <LatencyMetric label={t("metric.ttft")} value={formatDuration(item.ttft_ms)} raw={formatRawDuration(item.ttft_ms)} icon="ttft" />
        <LatencyMetric label={t("metric.prefillSpeed")} value={formatRate(prefillRate)} raw={formatRawRate(prefillRate)} icon="pp" />
        <LatencyMetric
          label={t("metric.generationSpeed")}
          value={formatRate(generationRate)}
          raw={formatRawRate(generationRate)}
          icon="tg"
        />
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
function HarnessTag({ item }: { item: RequestRowItem }) {
  const { t } = useI18n();
  const location = useLocation();
  const label = harnessBadgeLabel(item);
  if (!label) {
    return null;
  }
  return (
    <Link
      className="harness-tag-link inline-flex max-w-full min-w-0"
      to={harnessFilterHref("/traces", location.search, item.client_harness)}
      title={harnessTooltip(item, t)}
      aria-label={`${label} · ${t("requests.harnessFilter")}`}
    >
      <InlineTag title={undefined} tone="accent">
        {label}
      </InlineTag>
    </Link>
  );
}

function AuditTag({ audit }: { audit?: TraceAudit }) {
  const { t } = useI18n();
  const total = Number(audit?.total || 0);
  // A row without audit events carries no tag; the guard also narrows `audit`
  // so the counters below are read off a present object.
  if (!total || !audit) {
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
    <span className="inline-flex min-w-0" title={parts.join(" · ")}>
      <InlineTag title={undefined} tone={sensitive ? "danger" : "gold"}>
        {t("requests.auditTag", { count: total })}
      </InlineTag>
    </span>
  );
}

function ExchangeTag({ item }: { item: RequestRowItem }) {
  const kind = String(item.exchange_kind || "").trim();
  const role = String(item.exchange_role || "").trim();
  if (!kind && !role) {
    return <InlineTag title={undefined}>client</InlineTag>;
  }
  const label = exchangeLabel(role || kind);
  const tone = kind === "model" ? "gold" : kind === "entry" ? "green" : "default";
  return (
    <InlineTag title={undefined} tone={tone}>
      {label}
    </InlineTag>
  );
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
function UpstreamTag({ item }: { item: RequestRowItem }) {
  const id = String(item.selected_upstream_id || "").trim();
  const preset = String(item.selected_upstream_provider_preset || "").trim();
  const provider = formatProviderTag(item.provider);
  const upstream = preset || compactUpstreamID(id);
  if (!id) {
    return <InlineTag title={undefined}>{provider}</InlineTag>;
  }
  const title = [item.provider, id].filter(Boolean).join(" · ");
  const redundant = upstream.toLowerCase().startsWith(provider.toLowerCase());
  return (
    <span className="inline-flex min-w-0" title={title}>
      <InlineTag title={undefined} tone="green">
        {redundant ? upstream : `${provider} · ${upstream}`}
      </InlineTag>
    </span>
  );
}

// The exchange role only earns a tag when it is not the default one. Every row
// in this list is the client's request unless it is an upstream call shown
// underneath one, and those already carry the child tag and the rail.
function noteworthyExchange(item: RequestRowItem) {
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

function formatObservationStatus(status = "", t: Translate = (key) => key) {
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

function FailureGroupRow({ group, isOpen, onToggle }: { group: FailureGroup; isOpen: boolean; onToggle: () => void }) {
  const { t } = useI18n();
  // `noUncheckedIndexedAccess`: the group is only built from at least two rows,
  // so the first one exists; it stays optional here rather than asserted.
  const first = group.items[0];
  return (
    <article className={cn(ROW, ROW_FAILED, "trace-row-group")}>
      <div className={MAIN}>
        <div className={TITLE_ROW}>
          <strong className={MODEL_NAME}>{first?.model || "unknown-model"}</strong>
          <div className={TAG_ROW}>
            <InlineTag title={undefined} tone="danger">
              {t("requests.failures", { count: group.count })}
            </InlineTag>
            <InlineTag title={undefined} tone="accent">
              {formatEndpointTag(first?.endpoint || first?.operation)}
            </InlineTag>
            <InlineTag title={undefined}>{formatProviderTag(first?.provider)}</InlineTag>
            {first?.is_stream ? (
              <InlineTag title={undefined} tone="gold">
                stream
              </InlineTag>
            ) : null}
          </div>
        </div>
        <div className={SUBLINE_GROUP}>
          <span className={SUBLINE}>
            {formatDateTime(group.firstSeen)} - {formatDateTime(group.lastSeen)}
          </span>
          {group.sessionID ? (
            <span className={SUBLINE_MONO}>
              {t("sessions.title")} {group.sessionID}
            </span>
          ) : null}
        </div>
      </div>
      <div className={METRIC_STACK}>
        <strong className={cn(METRIC_VALUE, "status-err text-danger")}>{group.statusCode}</strong>
        <span className={METRIC_CAPTION}>HTTP</span>
      </div>
      <div className={LATENCY_STACK}>
        <LatencyMetric
          label={t("metric.combinedDuration")}
          value={formatDuration(group.totalDuration)}
          raw={formatRawDuration(group.totalDuration)}
          icon="duration"
        />
        <LatencyMetric
          label={t("metric.averageDuration")}
          value={formatDuration(group.avgDuration)}
          raw={formatRawDuration(group.avgDuration)}
          icon="avg"
        />
      </div>
      <TokenMetrics item={group} />
      <div className={ACTIONS}>
        <Button variant="ghost" type="button" onClick={onToggle}>
          {isOpen ? t("requests.collapse") : t("requests.expand")}
        </Button>
      </div>
    </article>
  );
}

function TokenMetrics({ item }: { item: TokenCounts }) {
  const { t } = useI18n();
  return (
    <div className={TOKEN_STACK}>
      <div className={TOKEN_ROW}>
        <MiniToken metric={t("metric.inputTokens")} value={item.prompt_tokens ?? ""} tone="accent" icon="input" />
        <MiniToken metric={t("metric.outputTokens")} value={item.completion_tokens ?? ""} tone="green" icon="output" />
        <MiniToken metric={t("metric.totalTokens")} value={item.total_tokens ?? ""} tone="default" icon="total" />
        <MiniToken metric={t("metric.cachedTokens")} value={item.cached_tokens ?? ""} tone="gold" icon="cached" />
        <MiniToken
          metric={t("metric.cacheRate")}
          value={formatCacheRate(item.cached_tokens, item.total_tokens)}
          raw={formatRawCacheRate(item.cached_tokens, item.total_tokens)}
          tone="gold"
          icon="percent"
        />
      </div>
    </div>
  );
}

function RowActions({
  item,
  fromView = "",
  fromSessionID = "",
  focus = "",
}: {
  item: RequestRowItem;
  fromView?: string;
  fromSessionID?: string;
  focus?: string;
}) {
  const { t } = useI18n();
  const itemID = item.id || item.trace_id;
  return (
    <div className={ACTIONS}>
      {item.session_id ? (
        <Button asChild variant="default" size="icon">
          <Link
            to={`/sessions/${encodeURIComponent(item.session_id)}`}
            title={t("requests.viewSession")}
            aria-label={t("requests.viewSession")}
          >
            <Layers size={16} aria-hidden="true" />
          </Link>
        </Button>
      ) : null}
      {fromSessionID ? (
        <Button asChild variant="ghost">
          <Link to={buildTraceLink(itemID, fromView, fromSessionID, "request", focus === "failure" ? "timeline_error" : "timeline")}>
            {t("requests.timeline")}
          </Link>
        </Button>
      ) : null}
      {fromSessionID ? (
        <Button asChild variant="ghost">
          <Link to={buildTraceLink(itemID, fromView, fromSessionID, "raw", focus === "failure" ? "response" : focus)}>
            {t("requests.raw")}
          </Link>
        </Button>
      ) : null}
      <Button asChild variant="default" size="icon">
        <Link
          to={buildTraceLink(itemID, fromView, fromSessionID, "", focus)}
          title={t("requests.viewTrace")}
          aria-label={t("requests.viewTrace")}
        >
          <Eye size={16} aria-hidden="true" />
        </Link>
      </Button>
      <Button asChild variant="default" size="icon">
        <a href={apiPaths.traceDownload(itemID)} title={t("requests.downloadTrace")} aria-label={t("requests.downloadTrace")}>
          <Download size={16} aria-hidden="true" />
        </a>
      </Button>
    </div>
  );
}

function buildRequestRows(items: readonly RequestRowItem[], groupSessionFailures: boolean): RequestListRow[] {
  if (!groupSessionFailures) {
    return items.map((item) => ({ type: "item", item }));
  }
  const groups = new Map<string, RequestRowItem[]>();
  const itemToGroupKey = new Map<string, string>();
  for (const item of items) {
    if (!isFailed(item) || !item.session_id) {
      continue;
    }
    const key = `${item.session_id}:${item.status_code}`;
    const members = groups.get(key);
    if (members) {
      members.push(item);
    } else {
      groups.set(key, [item]);
    }
    itemToGroupKey.set(item.id, key);
  }
  const emittedGroups = new Set<string>();
  const rows: RequestListRow[] = [];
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

function buildFailureGroup(groupKey: string, items: RequestRowItem[]): FailureGroup {
  const first = items[0];
  const totalDuration = items.reduce((sum, item) => sum + Number(item.duration_ms || 0), 0);
  const totalTokens = items.reduce((sum, item) => sum + Number(item.total_tokens || 0), 0);
  return {
    type: "group",
    key: `failure-group:${groupKey}`,
    sessionID: first?.session_id,
    statusCode: first?.status_code ?? 0,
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

function isFailed(item: RequestRowItem) {
  return item.status_code < 200 || item.status_code >= 300;
}

function minRecordedAt(items: readonly RequestRowItem[]) {
  return items.reduce((min, item) => {
    if (!min || new Date(item.recorded_at) < new Date(min)) {
      return item.recorded_at;
    }
    return min;
  }, "");
}

function maxRecordedAt(items: readonly RequestRowItem[]) {
  return items.reduce((max, item) => {
    if (!max || new Date(item.recorded_at) > new Date(max)) {
      return item.recorded_at;
    }
    return max;
  }, "");
}
